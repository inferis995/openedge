package esign

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/auth"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// Service signs records. DB and Auth are required; Now is for tests.
type Service struct {
	DB   *sql.DB
	Auth *auth.Service
	Now  func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// ---- settings ------------------------------------------------------------

type scopeJSON struct {
	TagIDs         []int `json:"tag_ids,omitempty"`
	RequireRelease bool  `json:"require_release,omitempty"`
}

// Settings returns every action's setting for an organization.
func (s *Service) Settings(ctx context.Context, org int) ([]Setting, error) {
	stored := map[string]Setting{}
	rows, err := s.DB.QueryContext(ctx, `SELECT action, required, two_person, meanings, scope, updated_by
		FROM esign_action_settings WHERE org_id = $1`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var st Setting
		var raw []byte
		if err := rows.Scan(&st.Action, &st.Required, &st.TwoPerson, pq.Array(&st.Meanings), &raw, &st.UpdatedBy); err != nil {
			return nil, err
		}
		var sc scopeJSON
		_ = json.Unmarshal(raw, &sc)
		st.TagIDs, st.RequireRelease, st.Stored = sc.TagIDs, sc.RequireRelease, true
		if st.TagIDs == nil {
			st.TagIDs = []int{}
		}
		stored[st.Action] = st
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]Setting, 0, len(Actions))
	for i := range Actions {
		a := &Actions[i]
		if st, ok := stored[a.Key]; ok {
			if len(st.Meanings) == 0 {
				st.Meanings = append([]string(nil), a.Meanings...)
			}
			out = append(out, st)
		} else {
			out = append(out, DefaultSetting(a))
		}
	}
	return out, nil
}

// SettingFor returns one action's setting.
func (s *Service) SettingFor(ctx context.Context, org int, action string) (Setting, error) {
	list, err := s.Settings(ctx, org)
	if err != nil {
		return Setting{}, err
	}
	for _, st := range list {
		if st.Action == action {
			return st, nil
		}
	}
	return Setting{}, fmt.Errorf("unknown action %q", action)
}

// ErrInvalid is a setting or a request the caller must correct.
var ErrInvalid = errors.New("invalid")

// SaveSetting stores an organization's decision about an action.
func (s *Service) SaveSetting(ctx context.Context, org int, st *Setting, by string) error {
	def, ok := Action(st.Action)
	if !ok {
		return fmt.Errorf("%w: unknown action %q", ErrInvalid, st.Action)
	}
	if len(st.Meanings) == 0 {
		st.Meanings = append([]string(nil), def.Meanings...)
	}
	for _, m := range st.Meanings {
		if !ValidMeaning(m) {
			return fmt.Errorf("%w: unknown meaning %q", ErrInvalid, m)
		}
	}
	if !def.TwoPersonApplies {
		st.TwoPerson = false
	}
	if !def.Scoped {
		st.TagIDs = nil
	}
	if st.Action != ActionRecipeLoad {
		st.RequireRelease = false
	}
	if len(st.TagIDs) > 0 {
		var n int
		if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM tags t JOIN gateways g ON g.id = t.gateway_id
			JOIN areas a ON a.id = g.area_id JOIN sites si ON si.id = a.site_id
			WHERE si.org_id = $1 AND t.id = ANY($2)`, org, pq.Array(st.TagIDs)).Scan(&n); err != nil {
			return err
		}
		if n != len(uniq(st.TagIDs)) {
			return fmt.Errorf("%w: every tag must belong to the organization", ErrInvalid)
		}
	}
	scope, _ := json.Marshal(scopeJSON{TagIDs: st.TagIDs, RequireRelease: st.RequireRelease})
	_, err := s.DB.ExecContext(ctx, `INSERT INTO esign_action_settings (org_id, action, required, two_person, meanings, scope, updated_by, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NOW())
		ON CONFLICT (org_id, action) DO UPDATE SET required = EXCLUDED.required, two_person = EXCLUDED.two_person,
			meanings = EXCLUDED.meanings, scope = EXCLUDED.scope, updated_by = EXCLUDED.updated_by, updated_at = NOW()`,
		org, st.Action, st.Required, st.TwoPerson, pq.Array(st.Meanings), scope, by)
	return err
}

func uniq(xs []int) []int {
	seen := map[int]bool{}
	var out []int
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

// Enabled reports whether an organization uses electronic signatures.
func (s *Service) Enabled(ctx context.Context, org int) bool {
	return s != nil && s.DB != nil && org > 0 && modules.Enabled(ctx, s.DB, org, modules.ESignature)
}

// Needed returns the setting of an action and whether it needs a signature
// for this organization (and this tag, for tag.write).
func (s *Service) Needed(ctx context.Context, org int, action string, tagID int) (Setting, bool) {
	if !s.Enabled(ctx, org) {
		return Setting{}, false
	}
	st, err := s.SettingFor(ctx, org, action)
	if err != nil || !st.Required {
		return st, false
	}
	if action == ActionTagWrite && tagID > 0 && !st.CoversTag(tagID) {
		return st, false
	}
	return st, true
}

// ---- signing ---------------------------------------------------------------

// Target is what is being signed.
type Target struct {
	Action     string
	RecordType string
	RecordID   string
	// Content is the record as signed; its hash links the signature to it.
	Content interface{}
	// AuthorID is the record's author for the two-person rule (0: none).
	AuthorID int
	// TagID scopes tag.write.
	TagID int
}

// Signer is who signs, from the session.
type Signer struct {
	UserID      int
	Username    string
	IP          string
	UserAgent   string
	Interactive bool
}

// Input is what the signer entered in the signature dialog.
type Input struct {
	Password string `json:"password"`
	TOTP     string `json:"totp"`
	Meaning  string `json:"meaning"`
	Reason   string `json:"reason"`
}

// Signature is a signature as stored and shown (§11.50: printed name, date
// and time, meaning).
type Signature struct {
	ID           int64     `json:"id"`
	OrgID        int       `json:"org_id"`
	UserID       int       `json:"user_id"`
	Username     string    `json:"username"`
	PrintedName  string    `json:"printed_name"`
	Action       string    `json:"action"`
	RecordType   string    `json:"record_type"`
	RecordID     string    `json:"record_id"`
	RecordHash   string    `json:"record_hash"`
	Meaning      string    `json:"meaning"`
	Reason       string    `json:"reason,omitempty"`
	SignedAt     time.Time `json:"signed_at"`
	TimeZone     string    `json:"time_zone"`
	LocalTime    string    `json:"local_time"`
	AuthorUserID *int      `json:"author_user_id,omitempty"`
	MFA          bool      `json:"mfa"`
	ManifestHash string    `json:"manifest_hash"`
	// Current is filled by Verify: whether the record still has the content
	// that was signed.
	Current *bool `json:"current,omitempty"`
}

// Manifest is the signature's human-readable line, as printed on exports. Its
// hash is stored with the signature: the format never changes.
func (g *Signature) Manifest() string {
	return fmt.Sprintf("%s (%s) — %s — %s UTC / %s %s — record %s:%s sha256:%s",
		g.PrintedName, g.Username, g.Meaning, g.SignedAt.UTC().Format("2006-01-02 15:04:05"),
		g.LocalTime, g.TimeZone, g.RecordType, g.RecordID, g.RecordHash)
}

// Sign runs the signing flow and, when it passes, stores the signature
// with its audit record in one transaction.
func (s *Service) Sign(ctx context.Context, org int, who Signer, t *Target, in *Input) (*Signature, *Refusal, error) {
	st, err := s.SettingFor(ctx, org, t.Action)
	if err != nil {
		return nil, nil, err
	}
	var shared bool
	var forbid = true
	_ = s.DB.QueryRowContext(ctx, `SELECT COALESCE(shared_account, false) FROM users WHERE id = $1`, who.UserID).Scan(&shared)
	_ = s.DB.QueryRowContext(ctx, `SELECT forbid_shared_accounts FROM compliance_account_policy WHERE org_id = $1`, org).Scan(&forbid)
	a := &Attempt{Setting: st, SignerID: who.UserID, AuthorID: t.AuthorID, Meaning: strings.TrimSpace(in.Meaning),
		Interactive: who.Interactive, SharedAccount: shared, ForbidShared: forbid}
	var re *auth.Reauthenticated
	_, refusal := Evaluate(a, func() error {
		var rerr error
		re, rerr = s.Auth.Reauthenticate(ctx, who.UserID, in.Password, strings.TrimSpace(in.TOTP), who.IP, who.UserAgent, t.Action)
		return rerr
	})
	if refusal != nil {
		return nil, refusal, nil
	}
	if len(in.Reason) > 1000 {
		return nil, &Refusal{Status: 400, Code: CodeMeaning, Message: "the reason is at most 1000 characters"}, nil
	}
	sig := &Signature{OrgID: org, UserID: re.UserID, Username: re.Username, PrintedName: re.FullName, Action: t.Action,
		RecordType: t.RecordType, RecordID: t.RecordID, RecordHash: RecordHash(t.Content), Meaning: a.Meaning,
		Reason: strings.TrimSpace(in.Reason), SignedAt: s.now().UTC().Truncate(time.Microsecond), MFA: re.MFA}
	if sig.PrintedName == "" {
		sig.PrintedName = re.Username
	}
	if t.AuthorID > 0 {
		v := t.AuthorID
		sig.AuthorUserID = &v
	}
	loc := s.orgZone(ctx, org)
	sig.TimeZone = loc.String()
	sig.LocalTime = sig.SignedAt.In(loc).Format("2006-01-02 15:04:05 -07:00")
	mh := sha256.Sum256([]byte(sig.Manifest()))
	sig.ManifestHash = hex.EncodeToString(mh[:])

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var author interface{}
	if sig.AuthorUserID != nil {
		author = *sig.AuthorUserID
	}
	if err := tx.QueryRowContext(ctx, `INSERT INTO esign_signatures (org_id, user_id, username, printed_name, action, record_type,
			record_id, record_hash, meaning, reason, signed_at, time_zone, local_time, author_user_id, mfa, ip_address, user_agent, manifest_hash)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18) RETURNING id`,
		org, sig.UserID, sig.Username, sig.PrintedName, sig.Action, sig.RecordType, sig.RecordID, sig.RecordHash, sig.Meaning,
		sig.Reason, sig.SignedAt, sig.TimeZone, sig.LocalTime, author, sig.MFA, who.IP, who.UserAgent, sig.ManifestHash).Scan(&sig.ID); err != nil {
		return nil, nil, err
	}
	details, _ := json.Marshal(map[string]interface{}{"org_id": org, "signature_id": sig.ID, "action": sig.Action,
		"record_type": sig.RecordType, "record_id": sig.RecordID, "record_hash": sig.RecordHash, "meaning": sig.Meaning,
		"reason": sig.Reason, "printed_name": sig.PrintedName, "signed_at_utc": sig.SignedAt.Format(time.RFC3339Nano),
		"local_time": sig.LocalTime, "time_zone": sig.TimeZone, "mfa": sig.MFA, "manifest_hash": sig.ManifestHash})
	ip := who.IP
	if ip == "" {
		ip = "0.0.0.0"
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit_logs (user_id, username, action, ip_address, user_agent, details, success, org_id)
		VALUES ($1, $2, 'esign.sign', $3, $4, $5, true, $6)`, sig.UserID, sig.Username, ip, who.UserAgent, details, org); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return sig, nil, nil
}

// orgZone is the organization's time zone: the reports' setting, else the
// organization's own (orgzone), else the server's.
func (s *Service) orgZone(ctx context.Context, org int) *time.Location {
	set, err := (&reports.Store{DB: s.DB}).GetSettings(ctx, org)
	if err != nil {
		return time.UTC
	}
	loc, err := set.ZoneOr("", 0, orgzone.Load(ctx, s.DB, org).Names(0)...)
	if err != nil || loc == nil {
		return time.UTC
	}
	return loc
}

// ---- reading -------------------------------------------------------------

const signatureColumns = `id, org_id, user_id, username, printed_name, action, record_type, record_id, record_hash, meaning,
	reason, signed_at, time_zone, local_time, author_user_id, mfa, manifest_hash`

func scanSignature(sc interface{ Scan(...interface{}) error }) (Signature, error) {
	var g Signature
	var author sql.NullInt64
	err := sc.Scan(&g.ID, &g.OrgID, &g.UserID, &g.Username, &g.PrintedName, &g.Action, &g.RecordType, &g.RecordID,
		&g.RecordHash, &g.Meaning, &g.Reason, &g.SignedAt, &g.TimeZone, &g.LocalTime, &author, &g.MFA, &g.ManifestHash)
	if author.Valid {
		v := int(author.Int64)
		g.AuthorUserID = &v
	}
	g.SignedAt = g.SignedAt.UTC()
	return g, err
}

// ListFilter narrows List.
type ListFilter struct {
	RecordType, RecordID, Action, Username string
	Limit                                  int
}

// List reads an organization's signatures, newest first.
func (s *Service) List(ctx context.Context, org int, f ListFilter) ([]Signature, error) {
	where := []string{"org_id = $1"}
	args := []interface{}{org}
	add := func(col, v string) {
		if v == "" {
			return
		}
		args = append(args, v)
		where = append(where, col+" = $"+strconv.Itoa(len(args)))
	}
	add("record_type", f.RecordType)
	add("record_id", f.RecordID)
	add("action", f.Action)
	add("username", f.Username)
	limit := f.Limit
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+signatureColumns+` FROM esign_signatures WHERE `+
		strings.Join(where, " AND ")+` ORDER BY signed_at DESC, id DESC LIMIT `+strconv.Itoa(limit), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Signature{}
	for rows.Next() {
		g, err := scanSignature(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// ErrNotFound is a signature or a record the organization does not have.
var ErrNotFound = errors.New("not found")

// Get reads one signature and checks whether its record still has the
// content that was signed (when the record type can be read back).
func (s *Service) Get(ctx context.Context, org int, id int64) (*Signature, error) {
	g, err := scanSignature(s.DB.QueryRowContext(ctx, `SELECT `+signatureColumns+` FROM esign_signatures WHERE org_id = $1 AND id = $2`, org, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if r, ok := resolvers[g.RecordType]; ok {
		if content, _, rerr := r(ctx, s.DB, org, g.RecordID); rerr == nil {
			cur := RecordHash(content) == g.RecordHash
			g.Current = &cur
		}
	}
	return &g, nil
}

// ---- records -------------------------------------------------------------

// Resolver reads a record of a type: its content as signed and its author.
type Resolver func(ctx context.Context, db *sql.DB, org int, id string) (content interface{}, authorID int, err error)

var resolvers = map[string]Resolver{}

// RegisterRecord adds a record type that can be approved (record.approve)
// and whose signatures can be checked against the record's current content.
// Called from init functions.
func RegisterRecord(recordType string, r Resolver) {
	resolvers[recordType] = r
}

// Record reads a record of a registered type.
func Record(ctx context.Context, db *sql.DB, org int, recordType, id string) (interface{}, int, error) {
	r, ok := resolvers[recordType]
	if !ok {
		return nil, 0, fmt.Errorf("%w: records of type %q cannot be signed", ErrInvalid, recordType)
	}
	return r(ctx, db, org, id)
}

// RecordTypes lists the registered record types.
func RecordTypes() []string {
	out := make([]string, 0, len(resolvers))
	for k := range resolvers {
		out = append(out, k)
	}
	return out
}

// Released reports whether a recipe's current content carries a
// recipe.release signature.
func (s *Service) Released(ctx context.Context, org int, recipeID int, contentHash string) bool {
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT count(*) FROM esign_signatures WHERE org_id = $1 AND action = $2
		AND record_type = 'recipe' AND record_id = $3 AND record_hash = $4`,
		org, ActionRecipeRelease, strconv.Itoa(recipeID), contentHash).Scan(&n)
	return n > 0
}
