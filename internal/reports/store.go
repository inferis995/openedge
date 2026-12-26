package reports

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
)

// ErrNotFound is what every lookup answers for a row of another
// organization: the same answer as for one that does not exist, so an id
// says nothing about another tenant.
var ErrNotFound = errors.New("not found")

// ValidationError is a refusal the caller can show as it is (HTTP 400).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...interface{}) error {
	return &ValidationError{Msg: fmt.Sprintf(format, a...)}
}

// Store is the reports' tables, always used with an organization.
type Store struct {
	DB *sql.DB
}

// Formats a report can be generated in.
var Formats = []string{"pdf", "xlsx"}

// Template is a stored report template.
type Template struct {
	ID          int        `json:"id"`
	OrgID       int        `json:"org_id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Definition  Definition `json:"definition"`
	CreatedBy   string     `json:"created_by"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// Recipients of a scheduled report: users of the organization (by id; their
// address is read when the report is sent) and other addresses.
type Recipients struct {
	UserIDs []int    `json:"user_ids"`
	Emails  []string `json:"emails"`
}

// Schedule runs a template on a cron.
type Schedule struct {
	ID           int        `json:"id"`
	OrgID        int        `json:"org_id"`
	TemplateID   int        `json:"template_id"`
	TemplateName string     `json:"template_name,omitempty"`
	Name         string     `json:"name"`
	Cron         string     `json:"cron"`
	Timezone     string     `json:"timezone"`
	Period       PeriodSpec `json:"period"`
	Formats      []string   `json:"formats"`
	Recipients   Recipients `json:"recipients"`
	Enabled      bool       `json:"enabled"`
	NextRunAt    *time.Time `json:"next_run_at"`
	LastRunAt    *time.Time `json:"last_run_at"`
	LastStatus   string     `json:"last_status"`
	CreatedBy    string     `json:"created_by"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// CalendarRow is an organization's band calendar.
type CalendarRow struct {
	ID         int       `json:"id"`
	OrgID      int       `json:"org_id"`
	Name       string    `json:"name"`
	Definition Calendar  `json:"definition"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// Settings are an organization's report settings.
type Settings struct {
	// Timezone of the organization's reports (IANA, e.g. Europe/Rome); the
	// server's zone when empty.
	Timezone string `json:"timezone"`
	// SiteTimezones overrides it for a site: a template whose header names
	// the site is computed in the site's zone.
	SiteTimezones map[string]string `json:"site_timezones"`
	// RetentionDays: generated reports older than this leave the archive.
	RetentionDays int `json:"retention_days"`
	// LinkThresholdKB: above this total size an email carries a signed
	// download link instead of the files.
	LinkThresholdKB int `json:"link_threshold_kb"`
	// LinkTTLHours: how long such a link works.
	LinkTTLHours int `json:"link_ttl_hours"`
}

// DefaultSettings are the settings of an organization that never changed
// them.
func DefaultSettings() Settings {
	return Settings{SiteTimezones: map[string]string{}, RetentionDays: 365, LinkThresholdKB: 5120, LinkTTLHours: 168}
}

// Validate checks the settings.
func (s *Settings) Validate() error {
	if _, err := LoadZone(s.Timezone); err != nil {
		return invalid("%v", err)
	}
	for site, z := range s.SiteTimezones {
		if _, err := strconv.Atoi(site); err != nil {
			return invalid("site_timezones: %q is not a site id", site)
		}
		if _, err := LoadZone(z); err != nil {
			return invalid("site %s: %v", site, err)
		}
	}
	if s.RetentionDays < 1 || s.RetentionDays > 3650 {
		return invalid("retention_days is 1 to 3650")
	}
	if s.LinkThresholdKB < 0 || s.LinkThresholdKB > 50*1024 {
		return invalid("link_threshold_kb is 0 to 51200 (0: always a link)")
	}
	if s.LinkTTLHours < 1 || s.LinkTTLHours > 24*90 {
		return invalid("link_ttl_hours is 1 to 2160")
	}
	return nil
}

// ---- settings ---------------------------------------------------------------

// GetSettings reads the organization's settings (defaults when none stored).
func (st *Store) GetSettings(ctx context.Context, orgID int) (Settings, error) {
	s := DefaultSettings()
	var sites []byte
	err := st.DB.QueryRowContext(ctx, `SELECT timezone, site_timezones, retention_days, link_threshold_kb, link_ttl_hours
		FROM report_settings WHERE org_id = $1`, orgID).Scan(&s.Timezone, &sites, &s.RetentionDays, &s.LinkThresholdKB, &s.LinkTTLHours)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	_ = json.Unmarshal(sites, &s.SiteTimezones)
	if s.SiteTimezones == nil {
		s.SiteTimezones = map[string]string{}
	}
	return s, nil
}

// PutSettings stores the organization's settings.
func (st *Store) PutSettings(ctx context.Context, orgID int, s Settings) error {
	if s.SiteTimezones == nil {
		s.SiteTimezones = map[string]string{}
	}
	if err := s.Validate(); err != nil {
		return err
	}
	for site := range s.SiteTimezones {
		id, _ := strconv.Atoi(site)
		if err := st.checkSite(ctx, orgID, id); err != nil {
			return err
		}
	}
	sites, _ := json.Marshal(s.SiteTimezones)
	_, err := st.DB.ExecContext(ctx, `
		INSERT INTO report_settings (org_id, timezone, site_timezones, retention_days, link_threshold_kb, link_ttl_hours, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, NOW())
		ON CONFLICT (org_id) DO UPDATE SET timezone = EXCLUDED.timezone, site_timezones = EXCLUDED.site_timezones,
			retention_days = EXCLUDED.retention_days, link_threshold_kb = EXCLUDED.link_threshold_kb,
			link_ttl_hours = EXCLUDED.link_ttl_hours, updated_at = NOW()`,
		orgID, s.Timezone, sites, s.RetentionDays, s.LinkThresholdKB, s.LinkTTLHours)
	return err
}

// Zone is the time zone a report of the organization runs in: the
// schedule's own, else the header site's, else the organization's, else the
// server's.
func (s Settings) Zone(scheduleZone string, siteID int) (*time.Location, error) {
	return s.ZoneOr(scheduleZone, siteID)
}

// ZoneOr is Zone with more names to try, in order, before the server's
// zone: the site's and the organization's own time zone (orgzone.Zones.Names),
// which apply when the report settings name none. Unset everywhere, it is
// the server's zone, as before.
func (s Settings) ZoneOr(scheduleZone string, siteID int, fallback ...string) (*time.Location, error) {
	for _, z := range append([]string{scheduleZone, s.SiteTimezones[strconv.Itoa(siteID)], s.Timezone}, fallback...) {
		if strings.TrimSpace(z) != "" {
			return LoadZone(z)
		}
	}
	return ServerZone(), nil
}

// ServerZone is the server's own zone, by name (TZ, Europe/Rome in the
// shipped containers; without it the one the system is set to) so that a
// report says "Europe/Rome", not "Local", which is no zone to a browser either.
func ServerZone() *time.Location {
	tz, set := os.LookupEnv("TZ")
	if !set {
		if at, err := os.Readlink("/etc/localtime"); err == nil {
			_, tz, _ = strings.Cut(at, "zoneinfo/")
		}
	}
	if tz = strings.TrimSpace(tz); tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			return loc
		}
	}
	return time.Local
}

// ---- checks -----------------------------------------------------------------

func (st *Store) checkSite(ctx context.Context, orgID, siteID int) error {
	if siteID == 0 {
		return nil
	}
	var n int
	if err := st.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sites WHERE id = $1 AND org_id = $2`, siteID, orgID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return invalid("site %d is not one of this organization's", siteID)
	}
	return nil
}

func (st *Store) CheckDefinition(ctx context.Context, orgID int, d *Definition) error {
	d.Normalize()
	if err := d.Validate(); err != nil {
		return invalid("%v", err)
	}
	if ids := d.TagIDs(); len(ids) > 0 {
		rows, err := st.DB.QueryContext(ctx, `SELECT t.id FROM tags t`+orgTagJoin+` WHERE s.org_id = $1 AND t.id = ANY($2)`, orgID, pq.Array(ids))
		if err != nil {
			return err
		}
		ok := map[int]bool{}
		for rows.Next() {
			var id int
			if rows.Scan(&id) == nil {
				ok[id] = true
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		_ = rows.Close()
		for _, id := range ids {
			if !ok[id] {
				return invalid("tag %d is not one of this organization's", id)
			}
		}
	}
	if err := st.checkSite(ctx, orgID, d.Header.SiteID); err != nil {
		return err
	}
	if err := checkProviders(ctx, st.DB, orgID, d); err != nil {
		return err
	}
	if strings.HasPrefix(d.Calendar, "calendar:") {
		id, err := strconv.Atoi(strings.TrimPrefix(d.Calendar, "calendar:"))
		if err != nil {
			return invalid("calendar %q: want calendar:<id>", d.Calendar)
		}
		if _, err := st.GetCalendar(ctx, orgID, id); err != nil {
			return invalid("calendar %d is not one of this organization's", id)
		}
	}
	return nil
}

// ResolveCalendar gives the calendar a definition names (nil for none).
func (st *Store) ResolveCalendar(ctx context.Context, orgID int, ref string) (*Calendar, error) {
	if ref == "" {
		return nil, nil
	}
	if p, ok := Presets[ref]; ok {
		c := p.Calendar
		return &c, nil
	}
	id, err := strconv.Atoi(strings.TrimPrefix(ref, "calendar:"))
	if err != nil {
		return nil, fmt.Errorf("unknown calendar %q", ref)
	}
	row, err := st.GetCalendar(ctx, orgID, id)
	if err != nil {
		return nil, fmt.Errorf("calendar %q: %w", ref, err)
	}
	return &row.Definition, nil
}

// ---- templates ----------------------------------------------------------------

const templateCols = `id, org_id, name, description, definition, created_by, created_at, updated_at`

func scanTemplate(sc interface{ Scan(...interface{}) error }) (*Template, error) {
	var t Template
	var def []byte
	if err := sc.Scan(&t.ID, &t.OrgID, &t.Name, &t.Description, &def, &t.CreatedBy, &t.CreatedAt, &t.UpdatedAt); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(def, &t.Definition); err != nil {
		return nil, fmt.Errorf("template %d: %w", t.ID, err)
	}
	return &t, nil
}

// ListTemplates lists the organization's templates.
func (st *Store) ListTemplates(ctx context.Context, orgID int) ([]Template, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT `+templateCols+` FROM report_templates WHERE org_id = $1 ORDER BY name`, orgID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Template{}
	for rows.Next() {
		t, err := scanTemplate(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// GetTemplate reads one template of the organization.
func (st *Store) GetTemplate(ctx context.Context, orgID, id int) (*Template, error) {
	t, err := scanTemplate(st.DB.QueryRowContext(ctx, `SELECT `+templateCols+` FROM report_templates WHERE id = $1 AND org_id = $2`, id, orgID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return t, err
}

func uniqueViolation(err error) bool {
	var pqErr *pq.Error
	return errors.As(err, &pqErr) && pqErr.Code == "23505"
}

// SaveTemplate creates (ID 0) or updates a template.
func (st *Store) SaveTemplate(ctx context.Context, orgID int, t *Template, user string) (*Template, error) {
	t.Name = strings.TrimSpace(t.Name)
	if t.Name == "" || len(t.Name) > 200 {
		return nil, invalid("the name is 1 to 200 characters")
	}
	if err := st.CheckDefinition(ctx, orgID, &t.Definition); err != nil {
		return nil, err
	}
	def, _ := json.Marshal(t.Definition)
	var row *sql.Row
	if t.ID == 0 {
		row = st.DB.QueryRowContext(ctx, `INSERT INTO report_templates (org_id, name, description, definition, created_by)
			VALUES ($1, $2, $3, $4, $5) RETURNING `+templateCols, orgID, t.Name, t.Description, def, user)
	} else {
		row = st.DB.QueryRowContext(ctx, `UPDATE report_templates SET name = $3, description = $4, definition = $5, updated_at = NOW()
			WHERE id = $1 AND org_id = $2 RETURNING `+templateCols, t.ID, orgID, t.Name, t.Description, def)
	}
	saved, err := scanTemplate(row)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, ErrNotFound
	case uniqueViolation(err):
		return nil, invalid("a template called %q exists already", t.Name)
	}
	return saved, err
}

// DeleteTemplate deletes a template and its schedules; its archived reports
// stay.
func (st *Store) DeleteTemplate(ctx context.Context, orgID, id int) error {
	res, err := st.DB.ExecContext(ctx, `DELETE FROM report_templates WHERE id = $1 AND org_id = $2`, id, orgID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- calendars ----------------------------------------------------------------

// ListCalendars lists the organization's calendars.
func (st *Store) ListCalendars(ctx context.Context, orgID int) ([]CalendarRow, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT id, org_id, name, definition, created_at, updated_at
		FROM report_calendars WHERE org_id = $1 ORDER BY name`, orgID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []CalendarRow{}
	for rows.Next() {
		var c CalendarRow
		var def []byte
		if err := rows.Scan(&c.ID, &c.OrgID, &c.Name, &def, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(def, &c.Definition)
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetCalendar reads one calendar of the organization.
func (st *Store) GetCalendar(ctx context.Context, orgID, id int) (*CalendarRow, error) {
	var c CalendarRow
	var def []byte
	err := st.DB.QueryRowContext(ctx, `SELECT id, org_id, name, definition, created_at, updated_at
		FROM report_calendars WHERE id = $1 AND org_id = $2`, id, orgID).Scan(&c.ID, &c.OrgID, &c.Name, &def, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(def, &c.Definition); err != nil {
		return nil, err
	}
	return &c, nil
}

// SaveCalendar creates (ID 0) or updates a calendar.
func (st *Store) SaveCalendar(ctx context.Context, orgID int, c *CalendarRow) (*CalendarRow, error) {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || len(c.Name) > 200 {
		return nil, invalid("the name is 1 to 200 characters")
	}
	if err := c.Definition.Validate(); err != nil {
		return nil, invalid("%v", err)
	}
	def, _ := json.Marshal(c.Definition)
	var err error
	if c.ID == 0 {
		err = st.DB.QueryRowContext(ctx, `INSERT INTO report_calendars (org_id, name, definition) VALUES ($1, $2, $3) RETURNING id`,
			orgID, c.Name, def).Scan(&c.ID)
	} else {
		var id int
		err = st.DB.QueryRowContext(ctx, `UPDATE report_calendars SET name = $3, definition = $4, updated_at = NOW()
			WHERE id = $1 AND org_id = $2 RETURNING id`, c.ID, orgID, c.Name, def).Scan(&id)
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, ErrNotFound
	case uniqueViolation(err):
		return nil, invalid("a calendar called %q exists already", c.Name)
	case err != nil:
		return nil, err
	}
	return st.GetCalendar(ctx, orgID, c.ID)
}

// DeleteCalendar deletes a calendar no template uses.
func (st *Store) DeleteCalendar(ctx context.Context, orgID, id int) error {
	var used int
	if err := st.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM report_templates WHERE org_id = $1 AND definition->>'calendar' = $2`,
		orgID, fmt.Sprintf("calendar:%d", id)).Scan(&used); err != nil {
		return err
	}
	if used > 0 {
		return invalid("%d template(s) use this calendar", used)
	}
	res, err := st.DB.ExecContext(ctx, `DELETE FROM report_calendars WHERE id = $1 AND org_id = $2`, id, orgID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- schedules ----------------------------------------------------------------

const scheduleCols = `s.id, s.org_id, s.template_id, t.name, s.name, s.cron, s.timezone, s.period, s.formats, s.recipients,
	s.enabled, s.next_run_at, s.last_run_at, s.last_status, s.created_by, s.created_at, s.updated_at`

func scanSchedule(sc interface{ Scan(...interface{}) error }) (*Schedule, error) {
	var s Schedule
	var period, recips []byte
	var next, last sql.NullTime
	if err := sc.Scan(&s.ID, &s.OrgID, &s.TemplateID, &s.TemplateName, &s.Name, &s.Cron, &s.Timezone, &period,
		pq.Array(&s.Formats), &recips, &s.Enabled, &next, &last, &s.LastStatus, &s.CreatedBy, &s.CreatedAt, &s.UpdatedAt); err != nil {
		return nil, err
	}
	_ = json.Unmarshal(period, &s.Period)
	_ = json.Unmarshal(recips, &s.Recipients)
	if s.Recipients.UserIDs == nil {
		s.Recipients.UserIDs = []int{}
	}
	if s.Recipients.Emails == nil {
		s.Recipients.Emails = []string{}
	}
	if next.Valid {
		s.NextRunAt = &next.Time
	}
	if last.Valid {
		s.LastRunAt = &last.Time
	}
	return &s, nil
}

// ListSchedules lists the organization's schedules (of one template when
// templateID > 0).
func (st *Store) ListSchedules(ctx context.Context, orgID, templateID int) ([]Schedule, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT `+scheduleCols+`
		FROM report_schedules s JOIN report_templates t ON t.id = s.template_id
		WHERE s.org_id = $1 AND ($2 = 0 OR s.template_id = $2) ORDER BY s.name`, orgID, templateID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Schedule{}
	for rows.Next() {
		s, err := scanSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, rows.Err()
}

// GetSchedule reads one schedule of the organization.
func (st *Store) GetSchedule(ctx context.Context, orgID, id int) (*Schedule, error) {
	s, err := scanSchedule(st.DB.QueryRowContext(ctx, `SELECT `+scheduleCols+`
		FROM report_schedules s JOIN report_templates t ON t.id = s.template_id
		WHERE s.id = $1 AND s.org_id = $2`, id, orgID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return s, err
}

func normalizeFormats(in []string) ([]string, error) {
	if len(in) == 0 {
		return []string{"pdf", "xlsx"}, nil
	}
	seen := map[string]bool{}
	var out []string
	for _, f := range in {
		f = strings.ToLower(strings.TrimSpace(f))
		if f != "pdf" && f != "xlsx" {
			return nil, invalid("format %q: pdf or xlsx", f)
		}
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out, nil
}

func (st *Store) checkRecipients(ctx context.Context, orgID int, r *Recipients) error {
	if len(r.UserIDs)+len(r.Emails) > 100 {
		return invalid("at most 100 recipients")
	}
	clean := []string{}
	for _, e := range r.Emails {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		a, err := mail.ParseAddress(e)
		if err != nil || a.Address != e || strings.ContainsAny(e, "\r\n,;") {
			return invalid("%q is not an email address", e)
		}
		clean = append(clean, e)
	}
	r.Emails = clean
	if r.UserIDs == nil {
		r.UserIDs = []int{}
	}
	if len(r.UserIDs) > 0 {
		var n int
		if err := st.DB.QueryRowContext(ctx, `SELECT COUNT(DISTINCT id) FROM users WHERE org_id = $1 AND id = ANY($2)`,
			orgID, pq.Array(r.UserIDs)).Scan(&n); err != nil {
			return err
		}
		if n != len(uniqueInts(r.UserIDs)) {
			return invalid("every recipient user must belong to this organization")
		}
	}
	return nil
}

func uniqueInts(in []int) []int {
	seen := map[int]bool{}
	var out []int
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// SaveSchedule creates (ID 0) or updates a schedule, and works out its next
// run.
func (st *Store) SaveSchedule(ctx context.Context, orgID int, s *Schedule, user string, now time.Time) (*Schedule, error) {
	s.Name = strings.TrimSpace(s.Name)
	if s.Name == "" || len(s.Name) > 200 {
		return nil, invalid("the name is 1 to 200 characters")
	}
	cr, err := ParseCron(s.Cron)
	if err != nil {
		return nil, invalid("%v", err)
	}
	if err = s.Period.Validate(); err != nil {
		return nil, invalid("%v", err)
	}
	if _, err = LoadZone(s.Timezone); err != nil {
		return nil, invalid("%v", err)
	}
	if s.Formats, err = normalizeFormats(s.Formats); err != nil {
		return nil, err
	}
	if err = st.checkRecipients(ctx, orgID, &s.Recipients); err != nil {
		return nil, err
	}
	tpl, err := st.GetTemplate(ctx, orgID, s.TemplateID)
	if err != nil {
		return nil, invalid("template %d is not one of this organization's", s.TemplateID)
	}
	settings, err := st.GetSettings(ctx, orgID)
	if err != nil {
		return nil, err
	}
	site := tpl.Definition.Header.SiteID
	loc, err := settings.ZoneOr(s.Timezone, site, orgzone.Load(ctx, st.DB, orgID).Names(site)...)
	if err != nil {
		return nil, invalid("%v", err)
	}
	var next interface{}
	if s.Enabled {
		n := cr.Next(now, loc)
		if n.IsZero() {
			return nil, invalid("cron %q never runs", s.Cron)
		}
		next = n
	}
	period, _ := json.Marshal(s.Period)
	recips, _ := json.Marshal(s.Recipients)
	var id int
	if s.ID == 0 {
		err = st.DB.QueryRowContext(ctx, `INSERT INTO report_schedules
			(org_id, template_id, name, cron, timezone, period, formats, recipients, enabled, next_run_at, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING id`,
			orgID, s.TemplateID, s.Name, cr.String(), s.Timezone, period, pq.Array(s.Formats), recips, s.Enabled, next, user).Scan(&id)
	} else {
		err = st.DB.QueryRowContext(ctx, `UPDATE report_schedules SET template_id = $3, name = $4, cron = $5, timezone = $6,
			period = $7, formats = $8, recipients = $9, enabled = $10, next_run_at = $11, updated_at = NOW()
			WHERE id = $1 AND org_id = $2 RETURNING id`,
			s.ID, orgID, s.TemplateID, s.Name, cr.String(), s.Timezone, period, pq.Array(s.Formats), recips, s.Enabled, next).Scan(&id)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return st.GetSchedule(ctx, orgID, id)
}

// DeleteSchedule deletes a schedule; its archived reports stay.
func (st *Store) DeleteSchedule(ctx context.Context, orgID, id int) error {
	res, err := st.DB.ExecContext(ctx, `DELETE FROM report_schedules WHERE id = $1 AND org_id = $2`, id, orgID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- archive ------------------------------------------------------------------

// ArchiveEntry is a generated report.
type ArchiveEntry struct {
	ID             int64           `json:"id"`
	OrgID          int             `json:"org_id"`
	JobID          *int64          `json:"job_id"`
	ScheduleID     *int            `json:"schedule_id"`
	TemplateID     *int            `json:"template_id"`
	Title          string          `json:"title"`
	PeriodKind     string          `json:"period_kind"`
	PeriodFrom     time.Time       `json:"period_from"`
	PeriodTo       time.Time       `json:"period_to"`
	Timezone       string          `json:"timezone"`
	CreatedAt      time.Time       `json:"created_at"`
	ExpiresAt      *time.Time      `json:"expires_at"`
	DeliveryStatus string          `json:"delivery_status"`
	Delivery       json.RawMessage `json:"delivery"`
	Files          []FileInfo      `json:"files"`
}

// FileInfo describes an archived file.
type FileInfo struct {
	Format string `json:"format"`
	Size   int    `json:"size"`
	SHA256 string `json:"sha256"`
}

const archiveCols = `a.id, a.org_id, a.job_id, a.schedule_id, a.template_id, a.title, a.period_kind, a.period_from, a.period_to,
	a.timezone, a.created_at, a.expires_at, a.delivery_status, a.delivery,
	COALESCE((SELECT json_agg(json_build_object('format', f.format, 'size', f.size, 'sha256', f.sha256) ORDER BY f.format)
	          FROM report_files f WHERE f.archive_id = a.id), '[]')`

func scanArchive(sc interface{ Scan(...interface{}) error }) (*ArchiveEntry, error) {
	var a ArchiveEntry
	var job sql.NullInt64
	var sched, tpl sql.NullInt32
	var exp sql.NullTime
	var files []byte
	if err := sc.Scan(&a.ID, &a.OrgID, &job, &sched, &tpl, &a.Title, &a.PeriodKind, &a.PeriodFrom, &a.PeriodTo,
		&a.Timezone, &a.CreatedAt, &exp, &a.DeliveryStatus, &a.Delivery, &files); err != nil {
		return nil, err
	}
	if job.Valid {
		a.JobID = &job.Int64
	}
	if sched.Valid {
		v := int(sched.Int32)
		a.ScheduleID = &v
	}
	if tpl.Valid {
		v := int(tpl.Int32)
		a.TemplateID = &v
	}
	if exp.Valid {
		a.ExpiresAt = &exp.Time
	}
	_ = json.Unmarshal(files, &a.Files)
	if a.Files == nil {
		a.Files = []FileInfo{}
	}
	return &a, nil
}

// ListArchive lists the organization's generated reports, newest first.
func (st *Store) ListArchive(ctx context.Context, orgID, scheduleID, limit int) ([]ArchiveEntry, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := st.DB.QueryContext(ctx, `SELECT `+archiveCols+` FROM report_archive a
		WHERE a.org_id = $1 AND ($2 = 0 OR a.schedule_id = $2) ORDER BY a.created_at DESC, a.id DESC LIMIT $3`, orgID, scheduleID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []ArchiveEntry{}
	for rows.Next() {
		a, err := scanArchive(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// GetArchive reads one archived report of the organization.
func (st *Store) GetArchive(ctx context.Context, orgID int, id int64) (*ArchiveEntry, error) {
	a, err := scanArchive(st.DB.QueryRowContext(ctx, `SELECT `+archiveCols+` FROM report_archive a WHERE a.id = $1 AND a.org_id = $2`, id, orgID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return a, err
}

// File reads an archived file of the organization.
func (st *Store) File(ctx context.Context, orgID int, id int64, format string) ([]byte, *ArchiveEntry, error) {
	a, err := st.GetArchive(ctx, orgID, id)
	if err != nil {
		return nil, nil, err
	}
	var content []byte
	err = st.DB.QueryRowContext(ctx, `SELECT content FROM report_files WHERE archive_id = $1 AND format = $2`, id, format).Scan(&content)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	return content, a, err
}

// DeleteArchive removes an archived report and its files.
func (st *Store) DeleteArchive(ctx context.Context, orgID int, id int64) error {
	res, err := st.DB.ExecContext(ctx, `DELETE FROM report_archive WHERE id = $1 AND org_id = $2`, id, orgID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- jobs ---------------------------------------------------------------------

// Job is one run of a template.
type Job struct {
	ID          int64      `json:"id"`
	OrgID       int        `json:"org_id"`
	ScheduleID  *int       `json:"schedule_id"`
	TemplateID  int        `json:"template_id"`
	PeriodKind  string     `json:"period_kind"`
	PeriodFrom  time.Time  `json:"period_from"`
	PeriodTo    time.Time  `json:"period_to"`
	Timezone    string     `json:"timezone"`
	Formats     []string   `json:"formats"`
	Recipients  Recipients `json:"recipients"`
	Status      string     `json:"status"`
	Attempts    int        `json:"attempts"`
	MaxAttempts int        `json:"max_attempts"`
	RunAfter    time.Time  `json:"run_after"`
	LastError   string     `json:"last_error"`
	ArchiveID   *int64     `json:"archive_id"`
	RequestedBy string     `json:"requested_by"`
	CreatedAt   time.Time  `json:"created_at"`
	FinishedAt  *time.Time `json:"finished_at"`
}

const jobCols = `id, org_id, schedule_id, template_id, period_kind, period_from, period_to, timezone, formats, recipients,
	status, attempts, max_attempts, run_after, last_error, archive_id, requested_by, created_at, finished_at`

func scanJob(sc interface{ Scan(...interface{}) error }) (*Job, error) {
	var j Job
	var sched sql.NullInt32
	var arch sql.NullInt64
	var fin sql.NullTime
	var recips []byte
	if err := sc.Scan(&j.ID, &j.OrgID, &sched, &j.TemplateID, &j.PeriodKind, &j.PeriodFrom, &j.PeriodTo, &j.Timezone,
		pq.Array(&j.Formats), &recips, &j.Status, &j.Attempts, &j.MaxAttempts, &j.RunAfter, &j.LastError, &arch,
		&j.RequestedBy, &j.CreatedAt, &fin); err != nil {
		return nil, err
	}
	if sched.Valid {
		v := int(sched.Int32)
		j.ScheduleID = &v
	}
	if arch.Valid {
		j.ArchiveID = &arch.Int64
	}
	if fin.Valid {
		j.FinishedAt = &fin.Time
	}
	_ = json.Unmarshal(recips, &j.Recipients)
	return &j, nil
}

type execer interface {
	QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row
}

// Enqueue adds a run of a template to the queue.
func (st *Store) enqueue(ctx context.Context, q execer, j *Job) (int64, error) {
	recips, _ := json.Marshal(j.Recipients)
	var id int64
	if j.RunAfter.IsZero() {
		j.RunAfter = time.Now()
	}
	err := q.QueryRowContext(ctx, `INSERT INTO report_jobs (org_id, schedule_id, template_id, period_kind, period_from, period_to,
			timezone, formats, recipients, requested_by, run_after)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING id`,
		j.OrgID, j.ScheduleID, j.TemplateID, j.PeriodKind, j.PeriodFrom, j.PeriodTo, j.Timezone, pq.Array(j.Formats), recips,
		j.RequestedBy, j.RunAfter).Scan(&id)
	return id, err
}

// GetJob reads one job of the organization.
func (st *Store) GetJob(ctx context.Context, orgID int, id int64) (*Job, error) {
	j, err := scanJob(st.DB.QueryRowContext(ctx, `SELECT `+jobCols+` FROM report_jobs WHERE id = $1 AND org_id = $2`, id, orgID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return j, err
}

// ListJobs lists the organization's recent jobs.
func (st *Store) ListJobs(ctx context.Context, orgID, scheduleID, limit int) ([]Job, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := st.DB.QueryContext(ctx, `SELECT `+jobCols+` FROM report_jobs
		WHERE org_id = $1 AND ($2 = 0 OR schedule_id = $2) ORDER BY created_at DESC, id DESC LIMIT $3`, orgID, scheduleID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *j)
	}
	return out, rows.Err()
}

// RecipientUser is a user of the organization a report can be sent to.
type RecipientUser struct {
	ID       int    `json:"id"`
	Username string `json:"username"`
	FullName string `json:"full_name"`
	Email    string `json:"email"`
}

// RecipientUsers lists the organization's users with their address (empty
// when they have none: an invited user has one).
func (st *Store) RecipientUsers(ctx context.Context, orgID int) ([]RecipientUser, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT id, username, COALESCE(full_name, ''), COALESCE(email, '')
		FROM users WHERE org_id = $1 ORDER BY username`, orgID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []RecipientUser{}
	for rows.Next() {
		var u RecipientUser
		if err := rows.Scan(&u.ID, &u.Username, &u.FullName, &u.Email); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
