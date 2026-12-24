package nis2reg

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/nis2"
)

// Actor is who calls, with its rights in the organization
// (nis2.Store.Access): a member reads, a manager writes.
type Actor = nis2.Actor

// Store reads and writes the registers. Every method takes the organization
// and filters on it; a row of another organization is ErrNotFound.
type Store struct {
	DB *sql.DB
	// Now is the clock (tests); time.Now when nil.
	Now func() time.Time
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// team is the incident module's store: the team, the contacts, the identity
// and the service levels are kept there.
func (s *Store) team() *nis2.Store { return &nis2.Store{DB: s.DB, Now: s.Now} }

// Today is the organization's calendar day.
func (s *Store) Today(ctx context.Context, org int) string {
	return s.now().In(s.team().Location(ctx, org)).Format(dayLayout)
}

type scanner interface {
	Scan(dest ...interface{}) error
}

type querier interface {
	QueryRowContext(ctx context.Context, q string, args ...interface{}) *sql.Row
	ExecContext(ctx context.Context, q string, args ...interface{}) (sql.Result, error)
}

func invalid(format string, a ...interface{}) error {
	return &nis2.ValidationError{Msg: fmt.Sprintf(format, a...)}
}

func state(format string, a ...interface{}) error {
	return &nis2.StateError{Msg: fmt.Sprintf(format, a...)}
}

func oneOf(v string, list ...string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// text trims a field and refuses one too long.
func text(p *string, max int, name string) error {
	*p = strings.TrimSpace(*p)
	if utf8.RuneCountInString(*p) > max {
		return invalid("%s: at most %d characters", name, max)
	}
	return nil
}

// optDay checks an optional day.
func optDay(p *string, name string) error {
	*p = strings.TrimSpace(*p)
	if *p == "" {
		return nil
	}
	if _, err := parseDay(*p); err != nil {
		return invalid("%s: a day, YYYY-MM-DD", name)
	}
	return nil
}

// day reads a date column as the store's text.
func day(col string) string { return "COALESCE(to_char(" + col + ", 'YYYY-MM-DD'), '')" }

func null(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}

func readable(a *Actor) error {
	if a == nil || !a.Member {
		return nis2.ErrForbidden
	}
	return nil
}

func writable(a *Actor) error {
	if a == nil || !a.Manager {
		return nis2.ErrForbidden
	}
	return nil
}

// checkOwner accepts a user of the organization or of its team.
func (s *Store) checkOwner(ctx context.Context, org int, uid *int) error {
	if uid != nil && *uid > 0 && !s.team().IsPerson(ctx, org, *uid) {
		return invalid("owner_id: not a user of this organization")
	}
	return nil
}

func ownerArg(uid *int) interface{} {
	if uid == nil || *uid <= 0 {
		return nil
	}
	return *uid
}

// tx runs fn in a transaction.
func (s *Store) tx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// found turns an UPDATE or DELETE that met no row into ErrNotFound.
func found(r sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return nis2.ErrNotFound
	}
	return nil
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return nis2.ErrNotFound
	}
	return err
}

// ---- settings ---------------------------------------------------------------

// Settings are the registers' own; identity, team, channels and service
// levels are the incident module's.
type Settings struct {
	OrgID int `json:"org_id"`
	// ListedOn is the day of the notice of the first inclusion in the list
	// of NIS entities (Art. 7(3)(a) of the decree): the one-off terms run
	// from it.
	ListedOn string `json:"listed_on"`
	// ACNModel is the categorisation model of the entity: 1, 2, 0 not set.
	ACNModel int `json:"acn_model"`
	// Reminders: nil follows the kind of entity (on for essential and
	// important ones), so an organization that has nothing to do with NIS2
	// is not reminded of the ACN calendar only because the module is there.
	Reminders    *bool `json:"reminders"`
	RemindersOn  bool  `json:"reminders_on"`
	AlertDays    []int `json:"alert_days"`
	AlertOverdue bool  `json:"alert_overdue"`

	// Read from the incident module's settings.
	EntityType    string              `json:"entity_type"`
	Language      string              `json:"language"`
	Channels      []string            `json:"alert_channels"`
	CSIRTName     string              `json:"csirt_name"`
	ServiceLevels []nis2.ServiceLevel `json:"service_levels"`
	EntityName    string              `json:"entity_name"`

	StartedAt time.Time  `json:"started_at"`
	UpdatedBy string     `json:"updated_by,omitempty"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}

// inScope: the ACN calendar concerns the organization unless it said it is
// not a NIS entity.
func (st *Settings) inScope() bool { return st.EntityType != "not_in_scope" }

func (st *Settings) remindersOn() bool {
	if st.Reminders != nil {
		return *st.Reminders
	}
	return st.EntityType == "essential" || st.EntityType == "important"
}

// GetSettings reads the settings (defaults when never saved).
func (s *Store) GetSettings(ctx context.Context, org int) (*Settings, error) {
	in, err := s.team().GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	st := &Settings{OrgID: org, AlertDays: []int{30, 7, 1}, AlertOverdue: true, EntityType: in.EntityType, Language: in.Language,
		Channels: in.AlertChannels, CSIRTName: in.CSIRTName, ServiceLevels: in.ServiceLevels, EntityName: in.Name(), StartedAt: s.now()}
	var days pq.Int64Array
	var rem sql.NullBool
	var at time.Time
	err = s.DB.QueryRowContext(ctx, `SELECT `+day("listed_on")+`, acn_model, reminders, alert_days, alert_overdue, started_at, updated_by, updated_at
		FROM nis2_register_settings WHERE org_id = $1`, org).
		Scan(&st.ListedOn, &st.ACNModel, &rem, &days, &st.AlertOverdue, &st.StartedAt, &st.UpdatedBy, &at)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return nil, err
	default:
		st.UpdatedAt = &at
		st.AlertDays = make([]int, 0, len(days))
		for _, d := range days {
			st.AlertDays = append(st.AlertDays, int(d))
		}
		if rem.Valid {
			st.Reminders = &rem.Bool
		}
	}
	st.RemindersOn = st.remindersOn()
	return st, nil
}

// SettingsInput changes the settings; nil leaves a field as it is.
type SettingsInput struct {
	ListedOn     *string `json:"listed_on"`
	ACNModel     *int    `json:"acn_model"`
	Reminders    *bool   `json:"reminders"`
	AlertDays    *[]int  `json:"alert_days"`
	AlertOverdue *bool   `json:"alert_overdue"`
}

// SaveSettings writes the settings (managers).
func (s *Store) SaveSettings(ctx context.Context, org int, in *SettingsInput, a *Actor) (*Settings, error) {
	if err := writable(a); err != nil {
		return nil, err
	}
	cur, err := s.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	if in.ListedOn != nil {
		if err := optDay(in.ListedOn, "listed_on"); err != nil {
			return nil, err
		}
		if *in.ListedOn > s.Today(ctx, org) {
			return nil, invalid("listed_on: the notice has already arrived, the day cannot be in the future")
		}
		cur.ListedOn = *in.ListedOn
	}
	if in.ACNModel != nil {
		if *in.ACNModel < 0 || *in.ACNModel > 2 {
			return nil, invalid("acn_model: 1, 2 or 0 (not set)")
		}
		cur.ACNModel = *in.ACNModel
	}
	if in.Reminders != nil {
		cur.Reminders = in.Reminders
	}
	if in.AlertDays != nil {
		if len(*in.AlertDays) > 6 {
			return nil, invalid("alert_days: at most 6 thresholds")
		}
		for _, d := range *in.AlertDays {
			if d < 1 || d > 365 {
				return nil, invalid("alert_days: days before the end of a term, 1 to 365")
			}
		}
		cur.AlertDays = *in.AlertDays
	}
	if in.AlertOverdue != nil {
		cur.AlertOverdue = *in.AlertOverdue
	}
	days := make(pq.Int64Array, 0, len(cur.AlertDays))
	for _, d := range cur.AlertDays {
		days = append(days, int64(d))
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO nis2_register_settings (org_id, listed_on, acn_model, reminders, alert_days, alert_overdue, started_at, updated_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT (org_id) DO UPDATE SET listed_on = EXCLUDED.listed_on, acn_model = EXCLUDED.acn_model,
		reminders = EXCLUDED.reminders, alert_days = EXCLUDED.alert_days, alert_overdue = EXCLUDED.alert_overdue,
		updated_by = EXCLUDED.updated_by, updated_at = NOW()`,
		org, null(cur.ListedOn), cur.ACNModel, cur.Reminders, days, cur.AlertOverdue, s.now(), a.Username); err != nil {
		return nil, err
	}
	return s.GetSettings(ctx, org)
}

// start writes the settings row, with today as the registers' first day, when
// there is none: the calendar shows the years from there on.
func (s *Store) start(ctx context.Context, org int) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO nis2_register_settings (org_id, started_at) VALUES ($1, $2) ON CONFLICT DO NOTHING`, org, s.now())
	return err
}

// ---- files --------------------------------------------------------------------

// File is a receipt, a document or a certificate kept with its fingerprint.
type File struct {
	ID          int64     `json:"id"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"content_type"`
	Size        int       `json:"size"`
	SHA256      string    `json:"sha256"`
	UploadedBy  string    `json:"uploaded_by"`
	UploadedAt  time.Time `json:"uploaded_at"`
}

// Owners of a file: the columns of nis2_register_files.
const (
	ownerDuty     = "duty_id"
	ownerVersion  = "version_id"
	ownerTraining = "training_id"
)

const fileCols = `f.id, f.filename, f.content_type, f.size, f.sha256, f.uploaded_by, f.uploaded_at`

func scanFile(r scanner, f *File, more ...interface{}) error {
	return r.Scan(append([]interface{}{&f.ID, &f.Filename, &f.ContentType, &f.Size, &f.SHA256, &f.UploadedBy, &f.UploadedAt}, more...)...)
}

// addFile stores a file of a row: the kinds and the size the incident
// evidence accepts.
func addFile(ctx context.Context, q querier, org int, owner string, id int64, filename string, data []byte, a *Actor) (*File, error) {
	if len(data) > nis2.MaxEvidenceBytes {
		return nil, nis2.ErrTooLarge
	}
	if len(data) == 0 {
		return nil, invalid("empty file")
	}
	ct, ok := nis2.EvidenceType(filename, data)
	if !ok {
		return nil, invalid("this kind of file is not accepted (photos, PDF, Office documents, zip, text, CSV)")
	}
	sum := sha256.Sum256(data)
	f := &File{}
	return f, scanFile(q.QueryRowContext(ctx, `INSERT INTO nis2_register_files AS f (org_id, `+owner+`, filename, content_type, size, sha256, data, uploaded_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING `+fileCols,
		org, id, nis2.CleanName(filename), ct, len(data), hex.EncodeToString(sum[:]), data, a.Username), f)
}

// filesOf reads the files of the rows of a kind, by row.
func (s *Store) filesOf(ctx context.Context, org int, owner string) (map[int64][]File, error) {
	//nolint:gosec // G202: fixed column names, no text from outside
	rows, err := s.DB.QueryContext(ctx, `SELECT `+fileCols+`, f.`+owner+` FROM nis2_register_files f
		WHERE f.org_id = $1 AND f.`+owner+` IS NOT NULL ORDER BY f.id`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int64][]File{}
	for rows.Next() {
		var f File
		var id int64
		if err := scanFile(rows, &f, &id); err != nil {
			return nil, err
		}
		out[id] = append(out[id], f)
	}
	return out, rows.Err()
}

// readFile reads a file of a row with its content.
func (s *Store) readFile(ctx context.Context, org int, owner string, ownerID, id int64) (*File, []byte, error) {
	f := &File{}
	var data []byte
	err := scanFile(s.DB.QueryRowContext(ctx, `SELECT `+fileCols+`, f.data FROM nis2_register_files f
		WHERE f.org_id = $1 AND f.`+owner+` = $2 AND f.id = $3`, org, ownerID, id), f, &data)
	return f, data, notFound(err)
}

// ---- measure codes and lists -----------------------------------------------------

// cleanCodes normalizes measure codes: upper case, no "p. 1" suffix, once
// each, in order.
func cleanCodes(in []string) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, c := range in {
		c = strings.ToUpper(strings.TrimSpace(c))
		if c == "" {
			continue
		}
		if !CodePattern.MatchString(c) {
			return nil, invalid("measure_codes: %q is not the code of a measure (for example GV.PO-01)", c)
		}
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	if len(out) > 30 {
		return nil, invalid("measure_codes: at most 30")
	}
	sort.Strings(out)
	return out, nil
}
