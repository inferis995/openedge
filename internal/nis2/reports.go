package nis2

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// ReportRef is a report recorded as sent.
type ReportRef struct {
	ID          int64     `json:"id"`
	Stage       string    `json:"stage"`
	Language    string    `json:"language"`
	SHA256      string    `json:"sha256"`
	SubmittedAt time.Time `json:"submitted_at"`
	SubmittedBy string    `json:"submitted_by"`
	Channel     string    `json:"channel"`
	Protocol    string    `json:"protocol"`
	Recipient   string    `json:"recipient"`
	Note        string    `json:"note"`
	Drill       bool      `json:"drill"`
	AuditSeq    *int64    `json:"audit_seq,omitempty"`
	AuditHash   string    `json:"audit_hash,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// Snapshot is what was sent, as kept: the draft and how it was submitted.
type Snapshot struct {
	Format     string    `json:"format"`
	Draft      *Draft    `json:"draft"`
	Submission Submitted `json:"submission"`
}

// Submitted is how a report was submitted.
type Submitted struct {
	At        time.Time `json:"at"`
	By        string    `json:"by"`
	Channel   string    `json:"channel"`
	Protocol  string    `json:"protocol"`
	Recipient string    `json:"recipient"`
	Note      string    `json:"note,omitempty"`
}

// HashReport is the SHA-256 a snapshot is kept with: over the format line
// and the canonical bytes.
func HashReport(content []byte) string {
	h := sha256.New()
	h.Write([]byte(DraftFormat + "\n"))
	h.Write(content)
	return hex.EncodeToString(h.Sum(nil))
}

const reportCols = `id, stage, language, sha256, submitted_at, submitted_by, channel, protocol, recipient, note, drill, audit_seq, COALESCE(audit_hash, ''), created_at`

func scanReport(r scanner) (*ReportRef, error) {
	var x ReportRef
	var seq sql.NullInt64
	if err := r.Scan(&x.ID, &x.Stage, &x.Language, &x.SHA256, &x.SubmittedAt, &x.SubmittedBy, &x.Channel, &x.Protocol, &x.Recipient, &x.Note,
		&x.Drill, &seq, &x.AuditHash, &x.CreatedAt); err != nil {
		return nil, err
	}
	if seq.Valid {
		x.AuditSeq = &seq.Int64
	}
	return &x, nil
}

// ListReports lists the reports recorded as sent for an incident.
func (s *Store) ListReports(ctx context.Context, org int, id int64) ([]ReportRef, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+reportCols+` FROM incident_reports WHERE org_id = $1 AND incident_id = $2 ORDER BY submitted_at, id`, org, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []ReportRef{}
	for rows.Next() {
		x, err := scanReport(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *x)
	}
	return out, rows.Err()
}

// DraftOf builds a stage's draft of an incident from the database.
func (s *Store) DraftOf(ctx context.Context, org int, id int64, stage, lang string, a *Actor) (*Draft, error) {
	return s.draft(ctx, org, id, stage, lang, a, nil)
}

// draft is DraftOf, for a report already sent at sentAt when it is not nil:
// recorded the day after, a notice sent in time was still in time.
func (s *Store) draft(ctx context.Context, org int, id int64, stage, lang string, a *Actor, sentAt *time.Time) (*Draft, error) {
	if !ValidStage(stage) {
		return nil, invalid("stage: %s", strings.Join(Stages, ", "))
	}
	x, err := s.Get(ctx, org, id, a)
	if err != nil {
		return nil, err
	}
	st, err := s.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	if lang != "it" && lang != "en" {
		lang = st.Language
	}
	actions, err := s.ListActions(ctx, org, id, nil)
	if err != nil {
		return nil, err
	}
	events, err := s.events(ctx, org, id)
	if err != nil {
		return nil, err
	}
	ev, err := s.ListEvidence(ctx, org, id, nil)
	if err != nil {
		return nil, err
	}
	return BuildDraft(&DraftInput{Incident: x, Settings: st, Actions: actions, Events: events, Evidence: ev, Reports: x.Reports,
		Stage: stage, Lang: lang, Loc: s.Location(ctx, org), Now: s.now(), SentAt: sentAt}), nil
}

// SubmitInput records that a report was submitted to the authority.
type SubmitInput struct {
	Stage       string     `json:"stage"`
	Language    string     `json:"language"`
	SubmittedAt *time.Time `json:"submitted_at"`
	Protocol    string     `json:"protocol"`
	Channel     string     `json:"channel"`
	Recipient   string     `json:"recipient"`
	Note        string     `json:"note"`
	IP          string     `json:"-"`
	UserAgent   string     `json:"-"`
}

// Channels a report is sent through.
var Channels = []string{"acn_portal", "garante_portal", "pec", "email", "phone", "other"}

// Submit records that a person submitted a stage's report: the draft as it
// is now is frozen (canonical JSON and SHA-256), an audit record naming the
// hash is written in the same transaction (so the hash enters the audit
// trail's chain), and the timeline says so. An undecided incident becomes
// significant: reporting it to the CSIRT is treating it so. The other
// notices (personal data, recipients) say nothing about that.
//
//nolint:gocyclo // checks, then one transaction
func (s *Store) Submit(ctx context.Context, org int, id int64, in *SubmitInput, a *Actor) (*ReportRef, error) {
	if !a.Manager {
		return nil, ErrForbidden
	}
	in.Protocol = strings.TrimSpace(in.Protocol)
	in.Note = strings.TrimSpace(in.Note)
	if in.Channel == "" {
		in.Channel = map[string]string{StageGDPR: "garante_portal", StageRecipients: "email"}[in.Stage]
		if in.Channel == "" {
			in.Channel = "acn_portal"
		}
	}
	if !oneOf(in.Channel, Channels) {
		return nil, invalid("channel: %s", strings.Join(Channels, ", "))
	}
	if len(in.Protocol) > 120 || len(in.Note) > 2000 || len(in.Recipient) > 200 {
		return nil, invalid("protocol (120), recipient (200), note (2000 characters) too long")
	}
	x, err := s.Get(ctx, org, id, a)
	if err != nil {
		return nil, err
	}
	if x.Status == StatusDismissed {
		return nil, &StateError{Msg: "the incident is dismissed"}
	}
	if x.Significant != nil && !*x.Significant && in.Stage != StageGDPR {
		return nil, &StateError{Msg: "the incident was judged not significant: change the assessment first"}
	}
	now := s.now()
	at := now
	if in.SubmittedAt != nil {
		at = *in.SubmittedAt
	}
	if at.After(now.Add(5 * time.Minute)) {
		return nil, invalid("submitted_at is in the future")
	}
	if at.Before(x.AwareAt) && (in.Stage != StageGDPR || x.Impact.PersonalDataAwareAt == nil || at.Before(*x.Impact.PersonalDataAwareAt)) {
		return nil, invalid("submitted_at is before the incident's awareness time")
	}
	d, err := s.draft(ctx, org, id, in.Stage, in.Language, a, &at)
	if err != nil {
		return nil, err
	}
	recipient := strings.TrimSpace(in.Recipient)
	if recipient == "" {
		recipient = d.Recipient
	}
	snap := Snapshot{Format: DraftFormat, Draft: d, Submission: Submitted{At: at.UTC(), By: a.Name, Channel: in.Channel, Protocol: in.Protocol,
		Recipient: recipient, Note: in.Note}}
	content, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	hash := HashReport(content)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	seq, ah, err := auditInTx(ctx, tx, org, a, in.IP, in.UserAgent, "incident.report.submit", map[string]interface{}{
		"org_id": org, "incident_id": id, "number": x.Number, "stage": in.Stage, "sha256": hash, "protocol": in.Protocol,
		"channel": in.Channel, "submitted_at": at.UTC(), "drill": x.Drill, "severity": x.Severity, "complete": d.Complete})
	if err != nil {
		return nil, err
	}
	var rid int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO incident_reports (incident_id, org_id, stage, language, content, sha256, submitted_at,
		submitted_by, channel, protocol, recipient, note, drill, audit_seq, audit_hash)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15) RETURNING id`, id, org, in.Stage, d.Language, string(content), hash, at,
		a.Name, in.Channel, in.Protocol, recipient, in.Note, x.Drill, seq, ah).Scan(&rid); err != nil {
		return nil, err
	}
	if x.Significant == nil && ToCSIRT(in.Stage) {
		if _, err := tx.ExecContext(ctx, `UPDATE incidents SET significant = TRUE, significance_by = $3, significance_at = $4 WHERE id = $1 AND org_id = $2`,
			id, org, a.Name, now); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE incidents SET updated_at = NOW() WHERE id = $1 AND org_id = $2`, id, org); err != nil {
		return nil, err
	}
	text := d.StageName + " inviata"
	if in.Protocol != "" {
		text += " — protocollo " + in.Protocol
	}
	if err := s.addTimeline(ctx, tx, org, id, at, "report", text, map[string]interface{}{"report_id": rid, "stage": in.Stage, "sha256": hash}, a); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return scanReport(s.DB.QueryRowContext(ctx, `SELECT `+reportCols+` FROM incident_reports WHERE id = $1`, rid))
}

// auditInTx writes an audit record in the caller's transaction and returns
// the chain's sequence number and hash it got (none on a database without
// the chain).
func auditInTx(ctx context.Context, tx *sql.Tx, org int, a *Actor, ip, ua, action string, details map[string]interface{}) (interface{}, interface{}, error) {
	var has bool
	if err := tx.QueryRowContext(ctx, `SELECT to_regclass('audit_logs') IS NOT NULL`).Scan(&has); err != nil || !has {
		return nil, nil, err
	}
	raw, _ := json.Marshal(details)
	var uid interface{}
	if a.UserID > 0 {
		uid = a.UserID
	}
	if ip == "" {
		ip = "0.0.0.0"
	}
	var auditID int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO audit_logs (user_id, username, action, ip_address, user_agent, details, success, org_id)
		VALUES ($1, $2, $3, $4, $5, $6, true, $7) RETURNING id`, uid, a.Username, action, ip, ua, raw, org).Scan(&auditID); err != nil {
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

// StoredReport is a report as kept, with whether its content still gives
// its hash and whether the audit trail names it.
type StoredReport struct {
	ReportRef
	Snapshot   *Snapshot `json:"snapshot"`
	Valid      bool      `json:"valid"`
	InAudit    bool      `json:"in_audit"`
	ContentRaw string    `json:"-"`
}

// GetReport returns a report recorded as sent, checked.
func (s *Store) GetReport(ctx context.Context, org int, id, rid int64, a *Actor) (*StoredReport, error) {
	if a != nil && !a.Member {
		return nil, ErrForbidden
	}
	var content string
	row := s.DB.QueryRowContext(ctx, `SELECT `+reportCols+`, content FROM incident_reports WHERE id = $1 AND incident_id = $2 AND org_id = $3`, rid, id, org)
	var x ReportRef
	var seq sql.NullInt64
	err := row.Scan(&x.ID, &x.Stage, &x.Language, &x.SHA256, &x.SubmittedAt, &x.SubmittedBy, &x.Channel, &x.Protocol, &x.Recipient, &x.Note,
		&x.Drill, &seq, &x.AuditHash, &x.CreatedAt, &content)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if seq.Valid {
		x.AuditSeq = &seq.Int64
	}
	out := &StoredReport{ReportRef: x, ContentRaw: content}
	out.Valid = HashReport([]byte(content)) == x.SHA256
	var snap Snapshot
	if json.Unmarshal([]byte(content), &snap) == nil {
		out.Snapshot = &snap
	}
	_ = s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM audit_logs WHERE org_id = $1 AND action = 'incident.report.submit'
		AND details->>'sha256' = $2)`, org, x.SHA256).Scan(&out.InAudit)
	return out, nil
}
