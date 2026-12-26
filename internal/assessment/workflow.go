package assessment

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Submit sends an assessment in progress to review: answers stop changing
// until it is reopened or frozen.
func (s *Store) Submit(ctx context.Context, org int, id int64, a *Actor) (*Assessment, error) {
	return s.move(ctx, org, id, a, StatusInProgress, StatusReview, "submitted")
}

// Reopen sends an assessment under review back to in progress.
func (s *Store) Reopen(ctx context.Context, org int, id int64, a *Actor) (*Assessment, error) {
	return s.move(ctx, org, id, a, StatusReview, StatusInProgress, "reopened")
}

func (s *Store) move(ctx context.Context, org int, id int64, a *Actor, from, to, ev string) (*Assessment, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	q := `UPDATE assessments SET status = $4, updated_at = NOW() WHERE id = $1 AND org_id = $2 AND status = $3`
	args := []interface{}{id, org, from, to}
	if to == StatusReview {
		q = `UPDATE assessments SET status = $4, submitted_at = NOW(), submitted_by = $5, updated_at = NOW() WHERE id = $1 AND org_id = $2 AND status = $3`
		args = append(args, a.Username)
	}
	res, err := s.DB.ExecContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		cur, err := s.Get(ctx, org, id, a)
		if err != nil {
			return nil, err
		}
		return nil, &StateError{Msg: fmt.Sprintf("the assessment is %s, not %s", cur.Status, from)}
	}
	s.changed(org, id, ev)
	return s.Get(ctx, org, id, a)
}

// Record is an assessment as its sign-off signs it: what was assessed, the
// SHA-256 of its answers in canonical form and the figures they give.
type Record struct {
	ID            int64    `json:"id"`
	Number        string   `json:"number"`
	Title         string   `json:"title"`
	Frameworks    []string `json:"frameworks"`
	Zones         []string `json:"zones"`
	AnswersSHA256 string   `json:"answers_sha256"`
	Compliance    *float64 `json:"compliance"`
	Gaps          int      `json:"gaps"`
}

// SignRecord is the content an electronic signature of the sign-off
// signs. The lead assessor is its author (two-person rule).
func (s *Store) SignRecord(ctx context.Context, org int, id int64) (*Record, int, error) {
	cur, err := s.Get(ctx, org, id, nil)
	if err != nil {
		return nil, 0, err
	}
	fws, zones, answers, err := s.Load(ctx, org, id)
	if err != nil {
		return nil, 0, err
	}
	r := Score(fws, zones, answers)
	list := make([]Answer, 0, len(answers))
	for _, x := range answers {
		y := *x
		y.Evidence, y.Comments, y.AnsweredAt, y.Version = 0, 0, nil, 0
		list = append(list, y)
	}
	c := SnapshotContent{Answers: list}
	raw, _ := c.Canonical()
	rec := &Record{ID: id, Number: cur.Number, Title: cur.Title, AnswersSHA256: HashOf("", raw), Compliance: r.Overall.Compliance, Gaps: len(r.Gaps)}
	for _, f := range fws {
		rec.Frameworks = append(rec.Frameworks, f.Key+"@"+f.Version)
	}
	for zi := range zones {
		z := &zones[zi]
		rec.Zones = append(rec.Zones, fmt.Sprintf("%s (SL-T %d)", z.Name, z.SLT))
	}
	author := 0
	if cur.LeadUserID != nil {
		author = *cur.LeadUserID
	}
	return rec, author, nil
}

// Evidence lists for the snapshot.
func (s *Store) evidenceRefs(ctx context.Context, org int, id int64) ([]EvidenceRef, error) {
	list, err := s.ListEvidence(ctx, org, id)
	if err != nil {
		return nil, err
	}
	out := make([]EvidenceRef, 0, len(list))
	for ei := range list {
		e := &list[ei]
		out = append(out, EvidenceRef{ID: e.ID, Framework: e.Framework, QuestionID: e.QuestionID, ZoneID: e.ZoneID, Filename: e.Filename,
			Size: e.Size, SHA256: e.SHA256, UploadedBy: e.UploadedBy})
	}
	return out, nil
}

// FreezeInfo is who freezes and from where, for the audit record.
type FreezeInfo struct {
	Approval  Approval
	IP        string
	UserAgent string
}

// Freeze signs an assessment under review off and freezes it: its
// content (answers, zones, frameworks, evidence hashes, scores, approval)
// becomes a snapshot whose hash chains to the organization's previous
// snapshot, an audit record (assessment.freeze) carries the hash into the
// audit trail's own chain, and nothing of it changes afterwards.
//
//nolint:gocyclo // one step after the other, in one transaction
func (s *Store) Freeze(ctx context.Context, org int, id int64, in *FreezeInfo, a *Actor) (*Assessment, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	cur, err := s.Get(ctx, org, id, a)
	if err != nil {
		return nil, err
	}
	if cur.Status != StatusReview {
		return nil, &StateError{Msg: "only an assessment under review is signed off and frozen (submit it first)"}
	}
	fws, zones, answers, err := s.Load(ctx, org, id)
	if err != nil {
		return nil, err
	}
	result := Score(fws, zones, answers)
	ev, err := s.evidenceRefs(ctx, org, id)
	if err != nil {
		return nil, err
	}
	content := &SnapshotContent{OrgID: org, AssessmentID: id, Number: cur.Number, Title: cur.Title, Scope: cur.Scope, Method: cur.Method,
		Lead: cur.Lead, Assessors: cur.Assessors, PreviousID: cur.PreviousID, Zones: zones, Evidence: ev, Result: result, Approval: in.Approval}
	for _, f := range fws {
		content.Frameworks = append(content.Frameworks, FrameworkRef{Key: f.Key, Version: f.Version, SHA256: CatalogHash(f)})
	}
	for _, x := range answers {
		if x.Value == "" && !x.Skipped && !x.Flagged && x.Notes == "" {
			continue // evidence or a comment only: named by the evidence list
		}
		y := *x
		y.Evidence, y.Comments = 0, 0
		content.Answers = append(content.Answers, y)
	}
	if content.Answers == nil {
		content.Answers = []Answer{}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	// One freeze at a time per organization: the chain has one head.
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('assessment_snapshots'), $1)`, org); err != nil {
		return nil, err
	}
	var st string
	if err = tx.QueryRowContext(ctx, `SELECT status FROM assessments WHERE id = $1 AND org_id = $2 FOR UPDATE`, id, org).Scan(&st); err != nil {
		return nil, err
	}
	if st != StatusReview {
		return nil, &StateError{Msg: "the assessment changed state meanwhile"}
	}
	prev := GenesisHash
	if err = tx.QueryRowContext(ctx, `SELECT hash FROM assessment_snapshots WHERE org_id = $1 ORDER BY id DESC LIMIT 1`, org).Scan(&prev); err != nil &&
		!errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	now := time.Now().UTC()
	content.FrozenAt = now.Format(time.RFC3339Nano)
	content.PrevHash = prev
	raw, err := content.Canonical()
	if err != nil {
		return nil, err
	}
	hash := HashOf(prev, raw)
	auditSeq, auditHash, err := auditFreeze(ctx, tx, org, a, in, map[string]interface{}{"org_id": org, "assessment_id": id, "number": cur.Number,
		"hash": hash, "prev_hash": prev, "compliance": result.Overall.Compliance, "approval": in.Approval.Kind})
	if err != nil {
		return nil, err
	}
	var snapID int64
	if err = tx.QueryRowContext(ctx, `INSERT INTO assessment_snapshots (assessment_id, org_id, content, hash, prev_hash, audit_seq, audit_hash, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`, id, org, string(raw), hash, prev, auditSeq, auditHash, a.Username).Scan(&snapID); err != nil {
		return nil, err
	}
	ap, _ := json.Marshal(in.Approval)
	sum, _ := json.Marshal(summarize(result))
	if _, err = tx.ExecContext(ctx, `UPDATE assessments SET summary = $3 WHERE id = $1 AND org_id = $2`, id, org, sum); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE assessments SET status = 'frozen', frozen_at = $3, frozen_by = $4, approval = $5, snapshot_id = $6,
		updated_at = NOW() WHERE id = $1 AND org_id = $2`, id, org, now, a.Username, ap, snapID); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	s.changed(org, id, "frozen")
	return s.Get(ctx, org, id, a)
}

// auditFreeze writes the assessment.freeze record in the freezing
// transaction and returns the sequence number and hash the audit chain
// gave it (none on a database without the chain).
func auditFreeze(ctx context.Context, tx *sql.Tx, org int, a *Actor, in *FreezeInfo, details map[string]interface{}) (interface{}, interface{}, error) {
	var has bool
	if err := tx.QueryRowContext(ctx, `SELECT to_regclass('audit_logs') IS NOT NULL`).Scan(&has); err != nil || !has {
		return nil, nil, err
	}
	raw, _ := json.Marshal(details)
	var uid interface{}
	if a.UserID > 0 {
		uid = a.UserID
	}
	ip := in.IP
	if ip == "" {
		ip = "0.0.0.0"
	}
	var auditID int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO audit_logs (user_id, username, action, ip_address, user_agent, details, success, org_id)
		VALUES ($1, $2, 'assessment.freeze', $3, $4, $5, true, $6) RETURNING id`, uid, a.Username, ip, in.UserAgent, raw, org).Scan(&auditID); err != nil {
		return nil, nil, err
	}
	var chained bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema()
		AND table_name = 'audit_logs' AND column_name = 'chain_seq')`).Scan(&chained); err != nil || !chained {
		return nil, nil, err
	}
	var seq sql.NullInt64
	var h sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT chain_seq, hash FROM audit_logs WHERE id = $1`, auditID).Scan(&seq, &h); err != nil {
		return nil, nil, err
	}
	var sv, hv interface{}
	if seq.Valid {
		sv = seq.Int64
	}
	if h.Valid {
		hv = h.String
	}
	return sv, hv, nil
}

// Snapshot is a frozen assessment's snapshot as the API shows it.
type Snapshot struct {
	ID           int64           `json:"id"`
	AssessmentID int64           `json:"assessment_id"`
	Hash         string          `json:"hash"`
	PrevHash     string          `json:"prev_hash"`
	AuditSeq     *int64          `json:"audit_seq,omitempty"`
	AuditHash    string          `json:"audit_hash,omitempty"`
	CreatedBy    string          `json:"created_by"`
	CreatedAt    time.Time       `json:"created_at"`
	Valid        bool            `json:"valid"`
	Content      json.RawMessage `json:"content"`
}

// GetSnapshot returns an assessment's snapshot and checks its own hash.
func (s *Store) GetSnapshot(ctx context.Context, org int, id int64) (*Snapshot, error) {
	var x Snapshot
	var content string
	var seq sql.NullInt64
	var ah sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT id, assessment_id, content, hash, prev_hash, audit_seq, audit_hash, created_by, created_at
		FROM assessment_snapshots WHERE assessment_id = $1 AND org_id = $2`, id, org).
		Scan(&x.ID, &x.AssessmentID, &content, &x.Hash, &x.PrevHash, &seq, &ah, &x.CreatedBy, &x.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if seq.Valid {
		x.AuditSeq = &seq.Int64
	}
	x.AuditHash = ah.String
	x.Content = json.RawMessage(content)
	x.Valid = HashOf(x.PrevHash, []byte(content)) == x.Hash
	return &x, nil
}

// ChainStatus is the verification of an organization's snapshots.
type ChainStatus struct {
	Snapshots int    `json:"snapshots"`
	Head      string `json:"head"`
	Valid     bool   `json:"valid"`
	Break     *Break `json:"break,omitempty"`
	// AuditMissing lists snapshots whose hash the audit trail does not
	// carry (an assessment.freeze record with it).
	AuditMissing []int64 `json:"audit_missing,omitempty"`
}

// VerifySnapshots walks the organization's snapshot chain and checks that
// each hash is in the audit trail.
func (s *Store) VerifySnapshots(ctx context.Context, org int) (*ChainStatus, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, assessment_id, content, hash, prev_hash FROM assessment_snapshots WHERE org_id = $1 ORDER BY id`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var snaps []StoredSnapshot
	for rows.Next() {
		var x StoredSnapshot
		var c string
		if err := rows.Scan(&x.ID, &x.AssessmentID, &c, &x.Hash, &x.PrevHash); err != nil {
			return nil, err
		}
		x.Content = []byte(c)
		snaps = append(snaps, x)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	st := &ChainStatus{Snapshots: len(snaps), Head: GenesisHash, Valid: true}
	if len(snaps) > 0 {
		st.Head = snaps[len(snaps)-1].Hash
	}
	if b := VerifyChain(snaps); b != nil {
		st.Valid, st.Break = false, b
	}
	var hasAudit bool
	_ = s.DB.QueryRowContext(ctx, `SELECT to_regclass('audit_logs') IS NOT NULL`).Scan(&hasAudit)
	if hasAudit {
		for _, x := range snaps {
			var ok bool
			if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM audit_logs WHERE org_id = $1 AND action = 'assessment.freeze'
				AND details->>'hash' = $2)`, org, x.Hash).Scan(&ok); err != nil {
				return nil, err
			}
			if !ok {
				st.AuditMissing = append(st.AuditMissing, x.ID)
				st.Valid = false
			}
		}
	}
	return st, nil
}

// Reassess starts a new assessment from a previous one: the same title,
// scope, zones and frameworks (at the version shipped now, with the
// organization's questions), the previous answers carried over as a
// starting point (marked carried until answered again). Its delta shows
// what changed.
//
//nolint:gocyclo // one step after the other, in one transaction
func (s *Store) Reassess(ctx context.Context, org int, id int64, a *Actor) (*Assessment, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	prev, err := s.Get(ctx, org, id, a)
	if err != nil {
		return nil, err
	}
	oldFws, oldZones, oldAnswers, err := s.Load(ctx, org, id)
	if err != nil {
		return nil, err
	}
	in := &CreateInput{Title: reassessTitle(prev.Title, prev.Language), Scope: prev.Scope, Method: prev.Method, Language: prev.Language,
		Assessors: prev.Assessors, LeadUserID: prev.LeadUserID}
	// The entity type is the one the organization records now (it may have
	// been classified again since); without one, the previous assessment's.
	if in.EntityType, err = s.EntityType(ctx, org); err != nil {
		return nil, err
	}
	for _, f := range oldFws {
		if _, ok := Get(f.Key); ok {
			in.Frameworks = append(in.Frameworks, f.Key)
		}
		if in.EntityType == "" {
			in.EntityType = f.EntityType
		}
	}
	for zi := range oldZones {
		z := &oldZones[zi]
		in.Zones = append(in.Zones, ZoneInput{Name: z.Name, Description: z.Description, SLT: z.SLT, Scope: z.Scope, ZoneRef: z.ZoneRef})
	}
	if in.LeadUserID != nil {
		// The previous lead may no longer be one of the organization's.
		var ok bool
		_ = s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1)`, *in.LeadUserID).Scan(&ok)
		if !ok {
			in.LeadUserID = nil
		}
	}
	x, err := s.Create(ctx, org, in, a)
	if err != nil {
		return nil, err
	}
	if _, err = s.DB.ExecContext(ctx, `UPDATE assessments SET previous_id = $3 WHERE id = $1 AND org_id = $2`, x.ID, org, id); err != nil {
		return nil, err
	}
	newFws, err := s.Frameworks(ctx, org, x.ID)
	if err != nil {
		return nil, err
	}
	zoneByName := map[string]int64{}
	for zi := range x.Zones {
		z := &x.Zones[zi]
		zoneByName[strings.ToLower(z.Name)] = z.ID
	}
	oldZoneName := map[int64]string{}
	for zi := range oldZones {
		z := &oldZones[zi]
		oldZoneName[z.ID] = strings.ToLower(z.Name)
	}
	oldByFw := map[string]bool{}
	for _, f := range oldFws {
		oldByFw[f.Key] = true
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	for _, f := range newFws {
		if !oldByFw[f.Key] {
			continue
		}
		for _, oa := range oldAnswers {
			if oa.Framework != f.Key || (oa.Value == "" && oa.Notes == "") {
				continue
			}
			q := carriedTo(f, oa.QuestionID)
			if q == nil {
				continue
			}
			zone := int64(0)
			if f.ZoneScoped {
				zone = zoneByName[oldZoneName[oa.ZoneID]]
				if zone == 0 {
					continue
				}
			}
			var mat interface{}
			if oa.Maturity != nil {
				mat = *oa.Maturity
			}
			lk, _ := json.Marshal(oa.Links)
			if oa.Links == nil {
				lk = []byte("{}")
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO assessment_answers (assessment_id, org_id, framework, question_id, zone_id, value, maturity,
				notes, carried, links, answered_by, answered_at, version) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, true, $9, $10, $11, 1)
				ON CONFLICT DO NOTHING`, x.ID, org, f.Key, q.ID, zone, oa.Value, mat, oa.Notes, lk, oa.AnsweredBy, oa.AnsweredAt); err != nil {
				return nil, err
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	_ = s.refreshSummary(ctx, org, x.ID)
	s.changed(org, x.ID, "reassessment")
	return s.Get(ctx, org, x.ID, a)
}

// carriedTo is the question of the new catalog an old answer goes to: the
// same id, or the one that replaces it.
func carriedTo(f *Framework, oldID string) *Question {
	if q, ok := f.Question(oldID); ok {
		return q
	}
	for i := range f.Questions {
		for _, r := range f.Questions[i].Replaces {
			if r == oldID {
				return &f.Questions[i]
			}
		}
	}
	return nil
}

func reassessTitle(t, lang string) string {
	suffix := map[string]string{"it": ", rivalutazione ", "en": ", re-assessment "}[lang]
	if suffix == "" {
		suffix = ", rivalutazione "
	}
	for _, s := range []string{suffix, strings.Replace(suffix, ", ", " — ", 1)} { // the dash was the first form
		if i := strings.Index(t, s); i > 0 {
			t = t[:i]
		}
	}
	out := t + suffix + time.Now().Format("2006-01")
	if len(out) > 200 {
		out = out[:200]
	}
	return out
}

// DeltaOf compares an assessment with the one it re-assesses.
func (s *Store) DeltaOf(ctx context.Context, org int, id int64) (*Delta, error) {
	cur, err := s.Get(ctx, org, id, nil)
	if err != nil {
		return nil, err
	}
	if cur.PreviousID == nil {
		return nil, ErrNotFound
	}
	prevID := *cur.PreviousID
	pf, pz, pa, err := s.Load(ctx, org, prevID)
	if err != nil {
		return nil, err
	}
	prevRes, err := s.Score(ctx, org, prevID)
	if err != nil {
		return nil, err
	}
	cf, cz, ca, err := s.Load(ctx, org, id)
	if err != nil {
		return nil, err
	}
	curRes, err := s.Score(ctx, org, id)
	if err != nil {
		return nil, err
	}
	d := Compare(prevRes, curRes, Views(pf, pz, pa), Views(cf, cz, ca))
	d.PreviousID, d.PreviousNumber = prevID, cur.PreviousNumber
	return d, nil
}
