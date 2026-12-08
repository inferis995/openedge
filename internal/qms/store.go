package qms

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/mes"
)

// Errors a handler turns into status codes.
var (
	ErrNotFound  = errors.New("not found")
	ErrForbidden = errors.New("forbidden")
)

// ValidationError is a request refused as invalid (400).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...interface{}) error {
	return &ValidationError{Msg: fmt.Sprintf(format, a...)}
}

// IsValidation reports a ValidationError.
func IsValidation(err error) bool {
	var v *ValidationError
	return errors.As(err, &v)
}

// ConflictError is a request that meets a record in the way (409).
type ConflictError struct {
	Msg string
	ID  int64
}

func (e *ConflictError) Error() string { return e.Msg }

// Settings are an organization's choices for its NCs.
type Settings struct {
	// Automatic NCs: from an SPC subgroup out of control, a sample out of
	// its specification, a lot put in quarantine.
	AutoSPC           bool `json:"auto_spc"`
	AutoSampleFailed  bool `json:"auto_sample_failed"`
	AutoLotQuarantine bool `json:"auto_lot_quarantine"`
	// QuarantineOnOpen: an NC that names a lot puts it in quarantine.
	QuarantineOnOpen bool `json:"quarantine_on_open"`
	// AutoSeverity of the automatic NCs.
	AutoSeverity string `json:"auto_severity"`
	// DueDays by severity: when an NC is due from its opening.
	DueDays map[string]int `json:"due_days"`
	// EscalateAfterDays: an NC, CAPA or action overdue this long goes to
	// the quality managers.
	EscalateAfterDays int `json:"escalate_after_days"`
	// TwoPerson: whoever proposed a disposition cannot approve it (also
	// without the Compliance pack).
	TwoPerson bool `json:"two_person"`
	// EffectivenessDays: when a CAPA's effectiveness is checked, by default.
	EffectivenessDays int    `json:"effectiveness_days"`
	Currency          string `json:"currency"`
	// AttachmentMaxKB: the largest photo or document.
	AttachmentMaxKB int `json:"attachment_max_kb"`
}

// DefaultSettings are an organization's settings until it changes them.
func DefaultSettings() Settings {
	return Settings{AutoSPC: true, AutoSampleFailed: true, AutoLotQuarantine: true, QuarantineOnOpen: true,
		AutoSeverity: "major", DueDays: map[string]int{"minor": 30, "major": 14, "critical": 3}, EscalateAfterDays: 3,
		EffectivenessDays: 30, Currency: "EUR", AttachmentMaxKB: 5120}
}

// Validate checks the settings.
func (s *Settings) Validate() error {
	if !validSeverity(s.AutoSeverity) {
		return invalid("auto_severity: minor, major or critical")
	}
	for k, v := range s.DueDays {
		if !validSeverity(k) || v < 0 || v > 365 {
			return invalid("due_days: per severity, 0 to 365 days")
		}
	}
	if s.EscalateAfterDays < 0 || s.EscalateAfterDays > 90 {
		return invalid("escalate_after_days: 0 to 90")
	}
	if s.EffectivenessDays < 0 || s.EffectivenessDays > 730 {
		return invalid("effectiveness_days: 0 to 730")
	}
	if s.AttachmentMaxKB < 64 || s.AttachmentMaxKB > 20480 {
		return invalid("attachment_max_kb: 64 to 20480")
	}
	s.Currency = strings.ToUpper(strings.TrimSpace(s.Currency))
	if len(s.Currency) != 3 {
		return invalid("currency: a three-letter code")
	}
	return nil
}

func validSeverity(s string) bool {
	for _, x := range Severities {
		if x == s {
			return true
		}
	}
	return false
}

// Store reads and writes the quality tables. Every method is scoped to one
// organization: an id of another organization is not found.
type Store struct {
	DB *sql.DB
	// Lots is the traceability's store: a disposition moves a lot through
	// it (nil: lots are left alone).
	Lots *mes.Store
	// Changed is told of every change of an NC (the namespace): event is
	// "create", "occurrence" or the action.
	Changed func(org int, nc *NC, event, previous string)
	// Notify reaches people (email and push): an assignment, an overdue
	// NC, CAPA or action, an escalation.
	Notify func(ctx context.Context, org int, userIDs []int, subject, body, link string)
	// Now is the clock (tests).
	Now    func() time.Time
	CF     *customfields.Service
	cfOnce sync.Once
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Fields is the custom fields service.
func (s *Store) Fields() *customfields.Service {
	s.cfOnce.Do(func() {
		if s.CF == nil {
			s.CF = customfields.For(s.DB)
		}
	})
	return s.CF
}

func actorOr(a customfields.Actor) customfields.Actor {
	if a.Role == "" {
		return customfields.SystemActor
	}
	return a
}

// GetSettings reads an organization's settings (the defaults when none).
func (s *Store) GetSettings(ctx context.Context, org int) (Settings, error) {
	st := DefaultSettings()
	var raw []byte
	err := s.DB.QueryRowContext(ctx, `SELECT settings FROM quality_nc_settings WHERE org_id = $1`, org).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	_ = json.Unmarshal(raw, &st)
	if st.DueDays == nil {
		st.DueDays = DefaultSettings().DueDays
	}
	return st, nil
}

// PutSettings stores an organization's settings.
func (s *Store) PutSettings(ctx context.Context, org int, st *Settings) error {
	if err := st.Validate(); err != nil {
		return err
	}
	raw, _ := json.Marshal(st)
	_, err := s.DB.ExecContext(ctx, `INSERT INTO quality_nc_settings (org_id, settings) VALUES ($1, $2)
		ON CONFLICT (org_id) DO UPDATE SET settings = EXCLUDED.settings, updated_at = NOW()`, org, raw)
	return err
}

// Person is a user of the organization, for an owner picker.
type Person struct {
	ID       int    `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name"`
}

// People lists the organization's users.
func (s *Store) People(ctx context.Context, org int) ([]Person, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, username, COALESCE(NULLIF(full_name, ''), username) FROM users WHERE org_id = $1 ORDER BY 3`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Person{}
	for rows.Next() {
		var p Person
		if err := rows.Scan(&p.ID, &p.Username, &p.Name); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// checkUser checks a user is the organization's.
func (s *Store) checkUser(ctx context.Context, org int, id *int) error {
	if id == nil {
		return nil
	}
	var ok bool
	if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1 AND org_id = $2)`, *id, org).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return invalid("user %d is not a user of this organization", *id)
	}
	return nil
}

func (s *Store) notify(ctx context.Context, org int, users []int, subject, body, link string) {
	if s.Notify == nil || len(users) == 0 {
		return
	}
	s.Notify(ctx, org, users, subject, body, link)
}

// nextNumber is the next record number of a kind in the organization's
// year (NC-2026-00001), taken under a lock in the transaction.
func nextNumber(ctx context.Context, tx *sql.Tx, table, prefix string, org int, at time.Time) (string, error) {
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), $2)`, table, org); err != nil {
		return "", err
	}
	head := fmt.Sprintf("%s-%d-", prefix, at.Year())
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(substr(number, length($2) + 1)::int), 0) FROM `+table+`
		WHERE org_id = $1 AND number LIKE $2 || '%' AND substr(number, length($2) + 1) ~ '^[0-9]+$'`, org, head).Scan(&n); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s%05d", head, n+1), nil
}

func nullTime(t *time.Time) interface{} {
	if t == nil || t.IsZero() {
		return nil
	}
	return *t
}

func timePtr(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}

func int64Ptr(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	x := v.Int64
	return &x
}

func intPtr(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	x := int(v.Int64)
	return &x
}
