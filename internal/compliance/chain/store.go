package chain

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/signer"
)

// recordColumns are the stored values the canonical form is made of, as
// text exactly as the database's audit_canonical() reads them.
const recordColumns = `id, chain_seq, COALESCE(org_id, 0),
	to_char(created_at, 'YYYY-MM-DD"T"HH24:MI:SS.US'), user_id::text, username::text, action::text,
	ip_address::text, user_agent, CASE success WHEN true THEN 'true' WHEN false THEN 'false' END,
	pre_existing, details::text, COALESCE(prev_hash, ''), COALESCE(hash, '')`

func scanRecord(sc interface{ Scan(...interface{}) error }) (Record, error) {
	var r Record
	var seq sql.NullInt64
	var t, uid, uname, act, ip, ua, ok, det sql.NullString
	if err := sc.Scan(&r.ID, &seq, &r.Org, &t, &uid, &uname, &act, &ip, &ua, &ok, &r.PreExisting, &det, &r.PrevHash, &r.Hash); err != nil {
		return r, err
	}
	r.Seq = seq.Int64
	ns := func(n sql.NullString) *string {
		if !n.Valid {
			return nil
		}
		s := n.String
		return &s
	}
	r.Time, r.UserID, r.Username, r.Action = ns(t), ns(uid), ns(uname), ns(act)
	r.IP, r.UserAgent, r.Success, r.Details = ns(ip), ns(ua), ns(ok), ns(det)
	return r, nil
}

// Head is the state of one organization's chain as the database recorded it.
type Head struct {
	Org               int    `json:"org_id"`
	Seq               int64  `json:"seq"`
	Hash              string `json:"hash"`
	PurgedThroughSeq  int64  `json:"purged_through_seq"`
	PurgedThroughHash string `json:"purged_through_hash,omitempty"`
}

// ReadHead reads a chain's head; a chain never written is empty.
func ReadHead(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...interface{}) *sql.Row
}, org int) (Head, error) {
	h := Head{Org: org, Hash: GenesisHash}
	err := q.QueryRowContext(ctx, `SELECT seq, hash, purged_through_seq, purged_through_hash FROM audit_chain_heads WHERE chain_org = $1`, org).
		Scan(&h.Seq, &h.Hash, &h.PurgedThroughSeq, &h.PurgedThroughHash)
	if errors.Is(err, sql.ErrNoRows) {
		return h, nil
	}
	return h, err
}

// Result is a verification of one chain.
type Result struct {
	Org              int    `json:"org_id"`
	OK               bool   `json:"ok"`
	Checked          int64  `json:"checked"`
	HeadSeq          int64  `json:"head_seq"`
	HeadHash         string `json:"head_hash"`
	PurgedThroughSeq int64  `json:"purged_through_seq"`
	Unsealed         int64  `json:"unsealed"`
	// Sealing: an upgrade is still adding the records of before the chain to
	// it (internal/db/audit_seal.go). Not all of those still to come are in
	// Unsealed: which organization an old record belongs to is worked out then.
	Sealing    bool      `json:"sealing,omitempty"`
	Broken     *Break    `json:"broken,omitempty"`
	VerifiedAt time.Time `json:"verified_at"`
	// Anchors are the stored anchors checked against the chain.
	Anchors []AnchorCheck `json:"anchors,omitempty"`
}

// batch is how many records a verification reads at a time.
const batch = 5000

// VerifyOrg walks an organization's chain from its first remaining record
// to its head, then checks its recent signed anchors, and records the
// outcome (audit_verifications). trigger says who asked: "job" or "api".
func VerifyOrg(ctx context.Context, db *sql.DB, org int, trigger string) (*Result, error) {
	head, err := ReadHead(ctx, db, org)
	if err != nil {
		return nil, err
	}
	res := &Result{Org: org, HeadSeq: head.Seq, HeadHash: head.Hash, PurgedThroughSeq: head.PurgedThroughSeq, VerifiedAt: time.Now().UTC()}
	startHash := GenesisHash
	if head.PurgedThroughSeq > 0 {
		startHash = head.PurgedThroughHash
	}
	w := NewWalker(head.PurgedThroughSeq, startHash)
	after := head.PurgedThroughSeq
	for {
		rows, qerr := db.QueryContext(ctx, `SELECT `+recordColumns+` FROM audit_logs
			WHERE COALESCE(org_id, 0) = $1 AND chain_seq > $2 AND chain_seq <= $3 ORDER BY chain_seq LIMIT `+strconv.Itoa(batch), org, after, head.Seq)
		if qerr != nil {
			return nil, qerr
		}
		n := 0
		for rows.Next() {
			r, serr := scanRecord(rows)
			if serr != nil {
				_ = rows.Close()
				return nil, serr
			}
			n++
			after = r.Seq
			if !w.Next(&r) {
				break
			}
		}
		cerr := rows.Err()
		_ = rows.Close()
		if cerr != nil {
			return nil, cerr
		}
		if w.Broken != nil || n < batch {
			break
		}
	}
	w.Finish(head.Seq, head.Hash)
	res.Checked, res.Broken = w.Checked, w.Broken
	_ = db.QueryRowContext(ctx, `SELECT count(*) FROM audit_logs WHERE COALESCE(org_id, 0) = $1 AND hash IS NULL`, org).Scan(&res.Unsealed)
	res.Sealing = Sealing(ctx, db)
	if res.Broken == nil && res.Unsealed > 0 && !res.Sealing {
		res.Broken = &Break{Kind: "unsealed", Found: strconv.FormatInt(res.Unsealed, 10)}
	}
	if res.Broken == nil {
		res.Anchors, err = checkStoredAnchors(ctx, db, org, head)
		if err != nil {
			return nil, err
		}
		for _, a := range res.Anchors {
			if !a.OK {
				res.Broken = &Break{Seq: a.Seq, Kind: BrokenAnchor, Expected: a.Hash, Found: a.Found}
				break
			}
		}
	}
	res.OK = res.Broken == nil
	var bseq, bid sql.NullInt64
	reason := ""
	if res.Broken != nil {
		bseq = sql.NullInt64{Int64: res.Broken.Seq, Valid: res.Broken.Seq > 0}
		bid = sql.NullInt64{Int64: res.Broken.ID, Valid: res.Broken.ID > 0}
		reason = res.Broken.Kind
	}
	_, _ = db.ExecContext(ctx, `INSERT INTO audit_verifications (chain_org, ok, checked, head_seq, first_broken_seq, first_broken_id, reason, trigger)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, org, res.OK, res.Checked, res.HeadSeq, bseq, bid, reason, trigger)
	return res, nil
}

// Sealing reports whether an upgrade is still sealing the records written
// before the chain. Until it is done the newest records have no place in it.
func Sealing(ctx context.Context, db *sql.DB) bool {
	var going bool
	err := db.QueryRowContext(ctx, `SELECT NOT done FROM audit_seal_state`).Scan(&going)
	return err == nil && going
}

// LastVerification is the latest recorded verification of a chain.
type LastVerification struct {
	VerifiedAt     time.Time `json:"verified_at"`
	OK             bool      `json:"ok"`
	Checked        int64     `json:"checked"`
	HeadSeq        int64     `json:"head_seq"`
	FirstBrokenSeq *int64    `json:"first_broken_seq,omitempty"`
	FirstBrokenID  *int64    `json:"first_broken_id,omitempty"`
	Reason         string    `json:"reason,omitempty"`
	Trigger        string    `json:"trigger"`
}

// LastVerified reads the latest verification of a chain (nil: never).
func LastVerified(ctx context.Context, db *sql.DB, org int) (*LastVerification, error) {
	var v LastVerification
	var bs, bi sql.NullInt64
	err := db.QueryRowContext(ctx, `SELECT verified_at, ok, checked, head_seq, first_broken_seq, first_broken_id, reason, trigger
		FROM audit_verifications WHERE chain_org = $1 ORDER BY verified_at DESC, id DESC LIMIT 1`, org).
		Scan(&v.VerifiedAt, &v.OK, &v.Checked, &v.HeadSeq, &bs, &bi, &v.Reason, &v.Trigger)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if bs.Valid {
		v.FirstBrokenSeq = &bs.Int64
	}
	if bi.Valid {
		v.FirstBrokenID = &bi.Int64
	}
	return &v, nil
}

// Chains lists the organizations that have a chain (0 is the platform's).
func Chains(ctx context.Context, db *sql.DB) ([]int, error) {
	rows, err := db.QueryContext(ctx, `SELECT chain_org FROM audit_chain_heads ORDER BY chain_org`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []int
	for rows.Next() {
		var o int
		if err := rows.Scan(&o); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// ---- anchors -----------------------------------------------------------

// AnchorFormat names an anchor's digest.
const AnchorFormat = "openedge-audit-anchor-v1"

// Digest is what an anchor signs: a chain's head at a moment.
type Digest struct {
	Format         string `json:"format"`
	Org            int    `json:"org_id"`
	Seq            int64  `json:"seq"`
	Hash           string `json:"hash"`
	Records        int64  `json:"records"`
	AnchoredAt     string `json:"anchored_at"`
	PublicKey      string `json:"public_key"`
	KeyFingerprint string `json:"key_fingerprint"`
}

// Anchor is a signed digest, as exported: keep it outside the database.
type Anchor struct {
	ID         int64  `json:"id,omitempty"`
	Digest     Digest `json:"digest"`
	Signature  string `json:"signature"`
	ExportedTo string `json:"exported_to,omitempty"`
}

// Bytes is the exact byte string the signature covers.
func (d *Digest) Bytes() []byte {
	b, _ := json.Marshal(d)
	return b
}

// MakeAnchor signs the chain's current head, stores the anchor and, when
// dir is not empty, writes it to dir/org-N/ as a JSON file: the copy kept
// outside the database (a mounted volume, a WORM share, an off-site sync).
func MakeAnchor(ctx context.Context, db *sql.DB, org int, dir string) (*Anchor, error) {
	head, err := ReadHead(ctx, db, org)
	if err != nil {
		return nil, err
	}
	if head.Seq == 0 {
		return nil, errors.New("this organization's audit trail is empty")
	}
	d := Digest{Format: AnchorFormat, Org: org, Seq: head.Seq, Hash: head.Hash, Records: head.Seq - head.PurgedThroughSeq,
		AnchoredAt: time.Now().UTC().Format(time.RFC3339), PublicKey: signer.PublicKey(), KeyFingerprint: signer.Fingerprint()}
	sig, err := signer.Sign(d.Bytes())
	if err != nil {
		return nil, err
	}
	a := &Anchor{Digest: d, Signature: sig}
	if dir != "" {
		sub := filepath.Join(dir, fmt.Sprintf("org-%d", org))
		if err := os.MkdirAll(sub, 0o750); err != nil {
			return nil, fmt.Errorf("anchor directory: %w", err)
		}
		name := filepath.Join(sub, fmt.Sprintf("%s-seq%d.json", time.Now().UTC().Format("20060102T150405Z"), head.Seq))
		body, _ := json.MarshalIndent(a, "", "  ")
		if err := os.WriteFile(name, append(body, '\n'), 0o640); err != nil {
			return nil, fmt.Errorf("anchor file: %w", err)
		}
		a.ExportedTo = name
	}
	raw, _ := json.Marshal(d)
	if err := db.QueryRowContext(ctx, `INSERT INTO audit_anchors (chain_org, seq, hash, digest, signature, public_key, exported_to)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`, org, d.Seq, d.Hash, raw, sig, d.PublicKey, a.ExportedTo).Scan(&a.ID); err != nil {
		return nil, err
	}
	return a, nil
}

// ListAnchors lists a chain's stored anchors, newest first.
func ListAnchors(ctx context.Context, db *sql.DB, org, limit int) ([]Anchor, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, digest, signature, exported_to FROM audit_anchors
		WHERE chain_org = $1 ORDER BY anchored_at DESC, id DESC LIMIT $2`, org, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Anchor{}
	for rows.Next() {
		var a Anchor
		var raw []byte
		if err := rows.Scan(&a.ID, &raw, &a.Signature, &a.ExportedTo); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &a.Digest); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AnchorCheck is an anchor compared with the chain.
type AnchorCheck struct {
	ID             int64  `json:"id,omitempty"`
	Seq            int64  `json:"seq"`
	Hash           string `json:"hash"`
	AnchoredAt     string `json:"anchored_at"`
	SignatureValid bool   `json:"signature_valid"`
	CurrentKey     bool   `json:"current_key"`
	// Purged: the anchored record was archived and removed; the chain
	// cannot be compared with it any more (the archive can).
	Purged bool   `json:"purged,omitempty"`
	Found  string `json:"found,omitempty"`
	OK     bool   `json:"ok"`
	Reason string `json:"reason,omitempty"`
}

// CheckAnchor compares an anchor (from the database or from outside it)
// with the chain: its signature, and the hash the chain has at its
// sequence number now.
func CheckAnchor(ctx context.Context, db *sql.DB, a *Anchor) (AnchorCheck, error) {
	c := AnchorCheck{ID: a.ID, Seq: a.Digest.Seq, Hash: a.Digest.Hash, AnchoredAt: a.Digest.AnchoredAt}
	c.SignatureValid = signer.Verify(a.Digest.PublicKey, a.Digest.Bytes(), a.Signature)
	c.CurrentKey = a.Digest.PublicKey == signer.PublicKey()
	if a.Digest.Format != AnchorFormat {
		c.Reason = "unknown format"
		return c, nil
	}
	if !c.SignatureValid {
		c.Reason = "the signature does not match the digest"
		return c, nil
	}
	head, err := ReadHead(ctx, db, a.Digest.Org)
	if err != nil {
		return c, err
	}
	if a.Digest.Seq <= head.PurgedThroughSeq {
		c.Purged, c.OK = true, true
		c.Reason = "the anchored record was archived and purged"
		if a.Digest.Seq == head.PurgedThroughSeq {
			c.OK = head.PurgedThroughHash == a.Digest.Hash
			c.Found = head.PurgedThroughHash
		}
		return c, nil
	}
	var h sql.NullString
	err = db.QueryRowContext(ctx, `SELECT hash FROM audit_logs WHERE COALESCE(org_id, 0) = $1 AND chain_seq = $2`, a.Digest.Org, a.Digest.Seq).Scan(&h)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		c.Reason = "the chain no longer has this record"
	case err != nil:
		return c, err
	default:
		c.Found = h.String
		c.OK = h.String == a.Digest.Hash
		if !c.OK {
			c.Reason = "the chain has another hash at this sequence number"
		}
	}
	return c, nil
}

// checkStoredAnchors checks the latest stored anchors of a chain.
func checkStoredAnchors(ctx context.Context, db *sql.DB, org int, _ Head) ([]AnchorCheck, error) {
	list, err := ListAnchors(ctx, db, org, 10)
	if err != nil {
		return nil, err
	}
	out := make([]AnchorCheck, 0, len(list))
	for i := range list {
		c, err := CheckAnchor(ctx, db, &list[i])
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// ---- reading the trail ---------------------------------------------------

// Entry is one audit record for the viewer.
type Entry struct {
	ID          int64           `json:"id"`
	Seq         int64           `json:"seq"`
	Org         int             `json:"org_id"`
	At          time.Time       `json:"at"`
	UserID      *int            `json:"user_id,omitempty"`
	Username    string          `json:"username"`
	Action      string          `json:"action"`
	IP          string          `json:"ip_address"`
	Success     bool            `json:"success"`
	PreExisting bool            `json:"pre_existing"`
	Details     json.RawMessage `json:"details,omitempty"`
	PrevHash    string          `json:"prev_hash"`
	Hash        string          `json:"hash"`
}

// Filter narrows the viewer's list.
type Filter struct {
	Action    string // prefix: "tag." lists every tag action
	Username  string
	From, To  *time.Time
	Success   *bool
	Text      string // in the details
	BeforeSeq int64  // paging: records before this sequence number
	Limit     int
}

// List reads an organization's trail, newest first.
func List(ctx context.Context, db *sql.DB, org int, f *Filter) ([]Entry, error) {
	where := []string{"COALESCE(org_id, 0) = $1"}
	args := []interface{}{org}
	add := func(cond string, v interface{}) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args))))
	}
	if f.Action != "" {
		add("action LIKE ? ESCAPE '\\'", escapeLike(f.Action)+"%")
	}
	if f.Username != "" {
		add("username = ?", f.Username)
	}
	if f.From != nil {
		add("created_at >= (?::timestamptz AT TIME ZONE current_setting('TimeZone'))", *f.From)
	}
	if f.To != nil {
		add("created_at < (?::timestamptz AT TIME ZONE current_setting('TimeZone'))", *f.To)
	}
	if f.Success != nil {
		add("success = ?", *f.Success)
	}
	if f.Text != "" {
		add("details::text ILIKE ? ESCAPE '\\'", "%"+escapeLike(f.Text)+"%")
	}
	if f.BeforeSeq > 0 {
		add("chain_seq < ?", f.BeforeSeq)
	}
	limit := f.Limit
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := db.QueryContext(ctx, `SELECT id, COALESCE(chain_seq, 0), COALESCE(org_id, 0),
		(created_at AT TIME ZONE current_setting('TimeZone')), user_id, COALESCE(username, ''), action, COALESCE(ip_address, ''),
		COALESCE(success, false), pre_existing, details, COALESCE(prev_hash, ''), COALESCE(hash, '')
		FROM audit_logs WHERE `+strings.Join(where, " AND ")+` ORDER BY chain_seq DESC NULLS FIRST, id DESC LIMIT `+strconv.Itoa(limit), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Entry{}
	for rows.Next() {
		var e Entry
		var uid sql.NullInt64
		var det []byte
		if err := rows.Scan(&e.ID, &e.Seq, &e.Org, &e.At, &uid, &e.Username, &e.Action, &e.IP, &e.Success, &e.PreExisting, &det, &e.PrevHash, &e.Hash); err != nil {
			return nil, err
		}
		if uid.Valid {
			v := int(uid.Int64)
			e.UserID = &v
		}
		if len(det) > 0 {
			e.Details = det
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// ---- purge ---------------------------------------------------------------

// Purge removes an organization's records up to throughSeq, which the
// caller has archived (archiveID, sha256 of the archive), and leaves a
// record of it in the chain. The chain stays verifiable: its first
// remaining record links to the purged record's hash, kept in the head.
func Purge(ctx context.Context, db *sql.DB, org int, throughSeq, archiveID int64, archiveSHA string) (int64, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var headSeq, purged int64
	if err = tx.QueryRowContext(ctx, `SELECT seq, purged_through_seq FROM audit_chain_heads WHERE chain_org = $1 FOR UPDATE`, org).
		Scan(&headSeq, &purged); err != nil {
		return 0, err
	}
	if throughSeq <= purged {
		return 0, nil
	}
	if throughSeq >= headSeq {
		return 0, errors.New("the head of a chain is never purged")
	}
	var hash string
	if err = tx.QueryRowContext(ctx, `SELECT hash FROM audit_logs WHERE COALESCE(org_id, 0) = $1 AND chain_seq = $2`, org, throughSeq).Scan(&hash); err != nil {
		return 0, fmt.Errorf("record %d of the chain: %w", throughSeq, err)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE audit_chain_heads SET purged_through_seq = $2, purged_through_hash = $3 WHERE chain_org = $1`,
		org, throughSeq, hash); err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `SELECT set_config('openedge.audit_purge', 'on', true)`); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM audit_logs WHERE COALESCE(org_id, 0) = $1 AND chain_seq <= $2`, org, throughSeq)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	details, _ := json.Marshal(map[string]interface{}{"org_id": org, "purged_through_seq": throughSeq, "purged_through_hash": hash,
		"deleted": n, "archive_id": archiveID, "archive_sha256": archiveSHA})
	var orgArg interface{}
	if org > 0 {
		orgArg = org
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit_logs (org_id, username, action, ip_address, user_agent, details, success)
		VALUES ($1, 'system', 'audit.purge', '0.0.0.0', 'openedge/retention', $2, true)`, orgArg, details); err != nil {
		return 0, err
	}
	return n, tx.Commit()
}
