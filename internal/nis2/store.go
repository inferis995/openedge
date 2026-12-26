package nis2

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
)

// Actor is who calls, in the organization.
type Actor struct {
	UserID   int
	Username string
	Name     string
	Role     string
	Global   bool
	// Manager: handles the organization's incidents (an administrator of
	// the organization, a global administrator, a security officer of its
	// incident team). Set by Access.
	Manager bool
	// Member: reads the incidents and reports new ones (the
	// organization's users, the incident team). Set by Access.
	Member bool
}

// Store reads and writes the module's tables. Every method takes the
// organization and filters on it.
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

type scanner interface {
	Scan(dest ...interface{}) error
}

// Access works out what the actor may do in the organization: its
// administrators and the security officers of its incident team manage the
// incidents; its users read them and report new ones; a user assigned to
// the organization as assessor sees them only as a member of the team
// (incidents are confidential: an assessment does not open them).
func (s *Store) Access(ctx context.Context, org int, a *Actor, home *int) error {
	if a.Global {
		a.Manager, a.Member = true, true
		return nil
	}
	inHome := home != nil && *home == org
	if inHome {
		a.Member = true
		if a.Role == "admin" {
			a.Manager = true
			return nil
		}
	}
	var officer sql.NullBool
	err := s.DB.QueryRowContext(ctx, `SELECT officer FROM nis2_team WHERE org_id = $1 AND user_id = $2`, org, a.UserID).Scan(&officer)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if officer.Valid {
		a.Member = true
		if officer.Bool {
			a.Manager = true
		}
	}
	return nil
}

// Location is the organization's time zone (server's when none is set).
func (s *Store) Location(ctx context.Context, org int) *time.Location {
	return orgzone.Load(ctx, s.DB, org).Location(0, time.Local)
}

// ---- settings and team ------------------------------------------------------

// Settings are the organization's identity and the module's settings.
type Settings struct {
	OrgID        int    `json:"org_id"`
	OrgName      string `json:"org_name"`
	LegalName    string `json:"legal_name"`
	EntityType   string `json:"entity_type"` // essential | important | not_in_scope | ""
	Sector       string `json:"sector"`
	Subsector    string `json:"subsector"`
	ACNCode      string `json:"acn_code"`
	VATNumber    string `json:"vat_number"`
	ContactName  string `json:"contact_name"`
	ContactEmail string `json:"contact_email"`
	ContactPhone string `json:"contact_phone"`
	// The CSIRT referent: the person ACN asks each entity to name for the
	// contacts and the notifications with the CSIRT, with substitutes
	// (determinazione ACN 333017/2025).
	CSIRTName        string `json:"csirt_name"`
	CSIRTEmail       string `json:"csirt_email"`
	CSIRTPhone       string `json:"csirt_phone"`
	CSIRTSubstitutes string `json:"csirt_substitutes"`
	// DPOContact: whom the data protection authority asks (GDPR Art. 33(3)(b)).
	DPOContact string `json:"dpo_contact"`
	// ServiceLevels: what the organization expects of its services, and what
	// counts as an abnormal access (measure DE.CM-01): without them IS-3 and
	// IS-4 cannot be judged.
	ServiceLevels  []ServiceLevel `json:"service_levels"`
	Language       string         `json:"language"`
	AlertHours     []int          `json:"alert_hours"`
	AlertChannels  []string       `json:"alert_channels"`
	AlertOverdue   bool           `json:"alert_overdue"`
	Taxonomy       *Taxonomy      `json:"taxonomy"`
	TaxonomyCustom bool           `json:"taxonomy_custom"`
	UpdatedBy      string         `json:"updated_by,omitempty"`
	UpdatedAt      *time.Time     `json:"updated_at,omitempty"`
}

// ServiceLevel is a threshold the organization set in advance to say when an
// incident is significant.
type ServiceLevel struct {
	Kind      string `json:"kind"`      // service (IS-3) | access (IS-4)
	Name      string `json:"name"`      // the service, or whose access to what
	Measure   string `json:"measure"`   // what is measured: time stopped, queries in an hour…
	Threshold string `json:"threshold"` // beyond which it is a breach
}

func checkServiceLevels(list []ServiceLevel) ([]ServiceLevel, error) {
	if len(list) > 100 {
		return nil, invalid("service_levels: at most 100")
	}
	out := make([]ServiceLevel, 0, len(list))
	for i, l := range list {
		if l.Kind == "" {
			l.Kind = "service"
		}
		if !oneOf(l.Kind, []string{"service", "access"}) {
			return nil, invalid("service_levels[%d].kind: service or access", i)
		}
		l.Name, l.Measure, l.Threshold = strings.TrimSpace(l.Name), strings.TrimSpace(l.Measure), strings.TrimSpace(l.Threshold)
		if l.Name == "" || l.Threshold == "" || len(l.Name) > 200 || len(l.Measure) > 200 || len(l.Threshold) > 200 {
			return nil, invalid("service_levels[%d]: name and threshold are required, 200 characters at most", i)
		}
		out = append(out, l)
	}
	return out, nil
}

// AlertChannelNames are the channels a deadline warning can take.
var AlertChannelNames = []string{"email", "push", "telegram", "slack", "teams", "pagerduty"}

// Name is the name the notifications carry: the legal name, else the
// organization's.
func (st *Settings) Name() string {
	if strings.TrimSpace(st.LegalName) != "" {
		return st.LegalName
	}
	return st.OrgName
}

// GetSettings reads the settings (defaults when never saved).
func (s *Store) GetSettings(ctx context.Context, org int) (*Settings, error) {
	st := &Settings{OrgID: org, Language: "it", AlertHours: []int{6, 1}, AlertChannels: []string{"email", "push"}, AlertOverdue: true,
		ServiceLevels: []ServiceLevel{}}
	if err := s.DB.QueryRowContext(ctx, `SELECT name FROM organizations WHERE id = $1`, org).Scan(&st.OrgName); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	var tax, levels []byte
	var hours pq.Int64Array
	var chans pq.StringArray
	var at time.Time
	err := s.DB.QueryRowContext(ctx, `SELECT legal_name, entity_type, sector, subsector, acn_code, vat_number, contact_name, contact_email,
		contact_phone, language, alert_hours, alert_channels, alert_overdue, taxonomy, updated_by, updated_at,
		csirt_name, csirt_email, csirt_phone, csirt_substitutes, dpo_contact, service_levels FROM nis2_settings WHERE org_id = $1`, org).
		Scan(&st.LegalName, &st.EntityType, &st.Sector, &st.Subsector, &st.ACNCode, &st.VATNumber, &st.ContactName, &st.ContactEmail,
			&st.ContactPhone, &st.Language, &hours, &chans, &st.AlertOverdue, &tax, &st.UpdatedBy, &at,
			&st.CSIRTName, &st.CSIRTEmail, &st.CSIRTPhone, &st.CSIRTSubstitutes, &st.DPOContact, &levels)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		st.Taxonomy = ParseTaxonomy(nil)
		return st, nil
	case err != nil:
		return nil, err
	}
	st.AlertHours = make([]int, 0, len(hours))
	for _, h := range hours {
		st.AlertHours = append(st.AlertHours, int(h))
	}
	st.AlertChannels = []string(chans)
	if json.Unmarshal(levels, &st.ServiceLevels) != nil || st.ServiceLevels == nil {
		st.ServiceLevels = []ServiceLevel{}
	}
	st.Taxonomy = ParseTaxonomy(tax)
	st.TaxonomyCustom = len(tax) > 0 && string(tax) != "null"
	st.UpdatedAt = &at
	return st, nil
}

// SettingsInput changes the settings: nil leaves a field as it is; a
// taxonomy of null goes back to the shipped one (ResetTaxonomy).
type SettingsInput struct {
	LegalName        *string         `json:"legal_name"`
	EntityType       *string         `json:"entity_type"`
	Sector           *string         `json:"sector"`
	Subsector        *string         `json:"subsector"`
	ACNCode          *string         `json:"acn_code"`
	VATNumber        *string         `json:"vat_number"`
	ContactName      *string         `json:"contact_name"`
	ContactEmail     *string         `json:"contact_email"`
	ContactPhone     *string         `json:"contact_phone"`
	CSIRTName        *string         `json:"csirt_name"`
	CSIRTEmail       *string         `json:"csirt_email"`
	CSIRTPhone       *string         `json:"csirt_phone"`
	CSIRTSubstitutes *string         `json:"csirt_substitutes"`
	DPOContact       *string         `json:"dpo_contact"`
	ServiceLevels    *[]ServiceLevel `json:"service_levels"`
	Language         *string         `json:"language"`
	AlertHours       *[]int          `json:"alert_hours"`
	AlertChannels    *[]string       `json:"alert_channels"`
	AlertOverdue     *bool           `json:"alert_overdue"`
	Taxonomy         *Taxonomy       `json:"taxonomy"`
	ResetTaxonomy    bool            `json:"reset_taxonomy"`
}

// SaveSettings writes the settings (managers only).
//
//nolint:gocyclo // one check per field
func (s *Store) SaveSettings(ctx context.Context, org int, in *SettingsInput, a *Actor) (*Settings, error) {
	if !a.Manager {
		return nil, ErrForbidden
	}
	cur, err := s.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	set := func(dst *string, src *string, max int, name string) error {
		if src == nil {
			return nil
		}
		v := strings.TrimSpace(*src)
		if len(v) > max {
			return invalid("%s: at most %d characters", name, max)
		}
		*dst = v
		return nil
	}
	for _, f := range []struct {
		dst  *string
		src  *string
		max  int
		name string
	}{{&cur.LegalName, in.LegalName, 200, "legal_name"}, {&cur.Sector, in.Sector, 120, "sector"}, {&cur.Subsector, in.Subsector, 120, "subsector"},
		{&cur.ACNCode, in.ACNCode, 80, "acn_code"}, {&cur.VATNumber, in.VATNumber, 40, "vat_number"}, {&cur.ContactName, in.ContactName, 120, "contact_name"},
		{&cur.ContactEmail, in.ContactEmail, 200, "contact_email"}, {&cur.ContactPhone, in.ContactPhone, 40, "contact_phone"},
		{&cur.CSIRTName, in.CSIRTName, 120, "csirt_name"}, {&cur.CSIRTEmail, in.CSIRTEmail, 200, "csirt_email"},
		{&cur.CSIRTPhone, in.CSIRTPhone, 40, "csirt_phone"}, {&cur.CSIRTSubstitutes, in.CSIRTSubstitutes, 400, "csirt_substitutes"},
		{&cur.DPOContact, in.DPOContact, 300, "dpo_contact"}} {
		if err := set(f.dst, f.src, f.max, f.name); err != nil {
			return nil, err
		}
	}
	if in.EntityType != nil {
		if !oneOf(*in.EntityType, []string{"", "essential", "important", "not_in_scope"}) {
			return nil, invalid("entity_type: essential, important or not_in_scope")
		}
		cur.EntityType = *in.EntityType
	}
	if in.Language != nil {
		if *in.Language != "it" && *in.Language != "en" {
			return nil, invalid("language: it or en")
		}
		cur.Language = *in.Language
	}
	if in.AlertHours != nil {
		if len(*in.AlertHours) > 6 {
			return nil, invalid("alert_hours: at most 6 thresholds")
		}
		for _, h := range *in.AlertHours {
			if h < 1 || h > 168 {
				return nil, invalid("alert_hours: hours before a deadline, 1 to 168")
			}
		}
		cur.AlertHours = *in.AlertHours
	}
	if in.AlertChannels != nil {
		for _, c := range *in.AlertChannels {
			if !oneOf(c, AlertChannelNames) {
				return nil, invalid("alert_channels: %s", strings.Join(AlertChannelNames, ", "))
			}
		}
		cur.AlertChannels = *in.AlertChannels
	}
	if in.AlertOverdue != nil {
		cur.AlertOverdue = *in.AlertOverdue
	}
	if in.ServiceLevels != nil {
		if cur.ServiceLevels, err = checkServiceLevels(*in.ServiceLevels); err != nil {
			return nil, err
		}
	}
	var tax interface{}
	if cur.TaxonomyCustom {
		raw, _ := json.Marshal(cur.Taxonomy)
		tax = raw
	}
	if in.Taxonomy != nil {
		if err := in.Taxonomy.Validate(); err != nil {
			return nil, invalid("%s", err.Error())
		}
		raw, _ := json.Marshal(in.Taxonomy)
		tax = raw
	}
	if in.ResetTaxonomy {
		tax = nil
	}
	hours := make(pq.Int64Array, 0, len(cur.AlertHours))
	for _, h := range cur.AlertHours {
		hours = append(hours, int64(h))
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO nis2_settings (org_id, legal_name, entity_type, sector, subsector, acn_code, vat_number,
		contact_name, contact_email, contact_phone, language, alert_hours, alert_channels, alert_overdue, taxonomy, updated_by, updated_at,
		csirt_name, csirt_email, csirt_phone, csirt_substitutes, dpo_contact, service_levels)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,NOW(),$17,$18,$19,$20,$21,$22)
		ON CONFLICT (org_id) DO UPDATE SET legal_name = EXCLUDED.legal_name, entity_type = EXCLUDED.entity_type, sector = EXCLUDED.sector,
		subsector = EXCLUDED.subsector, acn_code = EXCLUDED.acn_code, vat_number = EXCLUDED.vat_number, contact_name = EXCLUDED.contact_name,
		contact_email = EXCLUDED.contact_email, contact_phone = EXCLUDED.contact_phone, language = EXCLUDED.language,
		alert_hours = EXCLUDED.alert_hours, alert_channels = EXCLUDED.alert_channels, alert_overdue = EXCLUDED.alert_overdue,
		taxonomy = EXCLUDED.taxonomy, updated_by = EXCLUDED.updated_by, updated_at = NOW(), csirt_name = EXCLUDED.csirt_name,
		csirt_email = EXCLUDED.csirt_email, csirt_phone = EXCLUDED.csirt_phone, csirt_substitutes = EXCLUDED.csirt_substitutes,
		dpo_contact = EXCLUDED.dpo_contact, service_levels = EXCLUDED.service_levels`,
		org, cur.LegalName, cur.EntityType, cur.Sector, cur.Subsector, cur.ACNCode, cur.VATNumber, cur.ContactName, cur.ContactEmail,
		cur.ContactPhone, cur.Language, hours, pq.StringArray(cur.AlertChannels), cur.AlertOverdue, tax, a.Username,
		cur.CSIRTName, cur.CSIRTEmail, cur.CSIRTPhone, cur.CSIRTSubstitutes, cur.DPOContact, jsonOf(cur.ServiceLevels)); err != nil {
		return nil, err
	}
	return s.GetSettings(ctx, org)
}

// TeamMember is a user of the incident team.
type TeamMember struct {
	UserID   int    `json:"user_id"`
	Username string `json:"username"`
	FullName string `json:"full_name"`
	Email    string `json:"email"`
	Role     string `json:"role"`
	External bool   `json:"external"` // not a user of the organization (an assigned assessor)
	Officer  bool   `json:"officer"`
	Contact  bool   `json:"contact"`
}

// Team lists the incident team.
func (s *Store) Team(ctx context.Context, org int) ([]TeamMember, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT u.id, u.username, COALESCE(u.full_name, ''), COALESCE(u.email, ''), u.role,
		COALESCE(u.org_id, 0) <> $1, t.officer, t.contact FROM nis2_team t JOIN users u ON u.id = t.user_id WHERE t.org_id = $1 ORDER BY u.username`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []TeamMember{}
	for rows.Next() {
		var m TeamMember
		if err := rows.Scan(&m.UserID, &m.Username, &m.FullName, &m.Email, &m.Role, &m.External, &m.Officer, &m.Contact); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SetTeamMember adds or changes a member of the team: a user of the
// organization, or a user assigned to it as assessor (a consultant
// supporting the response). Managers only.
func (s *Store) SetTeamMember(ctx context.Context, org, userID int, officer, contact bool, a *Actor) error {
	if !a.Manager {
		return ErrForbidden
	}
	var ok bool
	if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1 AND (org_id = $2
		OR EXISTS (SELECT 1 FROM assessment_assignments x WHERE x.org_id = $2 AND x.user_id = $1)))`, userID, org).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO nis2_team (org_id, user_id, officer, contact, created_by) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (org_id, user_id) DO UPDATE SET officer = EXCLUDED.officer, contact = EXCLUDED.contact`, org, userID, officer, contact, a.Username)
	return err
}

// RemoveTeamMember removes a member.
func (s *Store) RemoveTeamMember(ctx context.Context, org, userID int, a *Actor) error {
	if !a.Manager {
		return ErrForbidden
	}
	res, err := s.DB.ExecContext(ctx, `DELETE FROM nis2_team WHERE org_id = $1 AND user_id = $2`, org, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Person is someone an incident or an action can be given to.
type Person struct {
	ID       int    `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name"`
}

// People are the organization's users and the team's external members.
func (s *Store) People(ctx context.Context, org int) ([]Person, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT u.id, u.username, COALESCE(NULLIF(u.full_name, ''), u.username) FROM users u
		WHERE u.org_id = $1 OR u.id IN (SELECT user_id FROM nis2_team WHERE org_id = $1) ORDER BY 3`, org)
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

func (s *Store) isPerson(ctx context.Context, org, uid int) bool {
	var ok bool
	_ = s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users u WHERE u.id = $1 AND (u.org_id = $2
		OR u.id IN (SELECT user_id FROM nis2_team WHERE org_id = $2)))`, uid, org).Scan(&ok)
	return ok
}

// ---- incidents ----------------------------------------------------------------

const incidentCols = `x.id, x.org_id, x.number, x.title, x.description, x.status, x.severity, x.category, x.subcategory, x.root_cause,
	x.significant, x.significance, x.significance_by, x.significance_at, x.drill, x.occurred_at, x.detected_at, x.aware_at, x.resolved_at,
	x.closed_at, x.intermediate_requested_at, x.intermediate_due_at, x.reporter_user_id, x.reporter_name, x.reporter_contact,
	x.handler_user_id, COALESCE(NULLIF(h.full_name, ''), h.username, ''), x.affected, x.impact, x.iocs, x.lessons, x.source, x.source_ref,
	x.alarm_event_id, x.assessment_id, COALESCE(asm.number, ''), x.created_by, x.created_at, x.updated_at`

const incidentFrom = ` FROM incidents x LEFT JOIN users h ON h.id = x.handler_user_id
	LEFT JOIN assessments asm ON asm.id = x.assessment_id AND asm.org_id = x.org_id `

func scanIncident(r scanner) (*Incident, error) {
	var x Incident
	var sig sql.NullBool
	var reporter, handler sql.NullInt64
	var alarm, asm sql.NullInt64
	var signif, affected, impact, iocs, lessons, src []byte
	if err := r.Scan(&x.ID, &x.OrgID, &x.Number, &x.Title, &x.Description, &x.Status, &x.Severity, &x.Category, &x.Subcategory, &x.RootCause,
		&sig, &signif, &x.SignificanceBy, &x.SignificanceAt, &x.Drill, &x.OccurredAt, &x.DetectedAt, &x.AwareAt, &x.ResolvedAt,
		&x.ClosedAt, &x.IntermediateRequestedAt, &x.IntermediateDueAt, &reporter, &x.Reporter, &x.ReporterContact,
		&handler, &x.Handler, &affected, &impact, &iocs, &lessons, &x.Source, &src,
		&alarm, &asm, &x.AssessmentNumber, &x.CreatedBy, &x.CreatedAt, &x.UpdatedAt); err != nil {
		return nil, err
	}
	if sig.Valid {
		v := sig.Bool
		x.Significant = &v
	}
	if reporter.Valid {
		v := int(reporter.Int64)
		x.ReporterID = &v
	}
	if handler.Valid {
		v := int(handler.Int64)
		x.HandlerID = &v
	}
	if alarm.Valid {
		x.AlarmEventID = &alarm.Int64
	}
	if asm.Valid {
		x.AssessmentID = &asm.Int64
	}
	_ = json.Unmarshal(signif, &x.Significance)
	_ = json.Unmarshal(affected, &x.Affected)
	_ = json.Unmarshal(impact, &x.Impact)
	_ = json.Unmarshal(iocs, &x.IOCs)
	_ = json.Unmarshal(lessons, &x.Lessons)
	_ = json.Unmarshal(src, &x.SourceRef)
	if x.IOCs == nil {
		x.IOCs = []IOC{}
	}
	if x.SourceRef == nil {
		x.SourceRef = map[string]interface{}{}
	}
	x.Assets = []Asset{}
	return &x, nil
}

// Filter narrows the list.
type Filter struct {
	Status   string // comma-separated; "open" means every status still handled
	Severity string
	Drill    *bool
	Search   string
	Limit    int
}

// complete fills the computed fields: the deadlines and the next one.
func (s *Store) complete(ctx context.Context, x *Incident, loc *time.Location) error {
	subs, err := s.submissions(ctx, x.OrgID, x.ID)
	if err != nil {
		return err
	}
	x.Deadlines = x.timeline(subs, loc, s.now())
	if x.Open() || x.owes() {
		x.Next = Next(x.Deadlines)
	}
	x.Timezone = loc.String()
	return nil
}

// owes tells that closing the incident does not end what has to be sent: it
// was significant, or it breached personal data.
func (x *Incident) owes() bool {
	return x.Status == StatusClosed && (x.Significant != nil && *x.Significant || x.Impact.PersonalData == AnsYes)
}

// timeline works the reporting deadlines of an incident out.
func (x *Incident) timeline(subs []Submission, loc *time.Location, now time.Time) []Deadline {
	if x.Status == StatusDismissed {
		return []Deadline{}
	}
	ds := Timeline(&TimelineInput{AwareAt: x.AwareAt, ResolvedAt: x.ResolvedAt, IntermediateDue: x.IntermediateDueAt,
		Submissions: subs, Significant: x.Significant, Loc: loc, Now: now})
	breach := x.AwareAt
	if x.Impact.PersonalDataAwareAt != nil {
		breach = *x.Impact.PersonalDataAwareAt
	}
	return append(ds, Duties(&DutiesInput{BreachAwareAt: breach, PersonalData: x.Impact.PersonalData, RecipientsNotice: x.Impact.RecipientsNotice,
		Significant: x.Significant, Submissions: subs, Now: now})...)
}

func (s *Store) submissions(ctx context.Context, org int, id int64) ([]Submission, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT stage, submitted_at FROM incident_reports WHERE org_id = $1 AND incident_id = $2`, org, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Submission{}
	for rows.Next() {
		var sb Submission
		if err := rows.Scan(&sb.Stage, &sb.At); err != nil {
			return nil, err
		}
		out = append(out, sb)
	}
	return out, rows.Err()
}

// List lists the organization's incidents, newest first, with their next
// deadline.
func (s *Store) List(ctx context.Context, org int, f Filter, a *Actor) ([]Incident, error) {
	if !a.Member {
		return nil, ErrForbidden
	}
	q := `SELECT ` + incidentCols + incidentFrom + ` WHERE x.org_id = $1`
	args := []interface{}{org}
	if f.Status != "" {
		if f.Status == "open" {
			q += ` AND x.status NOT IN ('closed','dismissed')`
		} else {
			args = append(args, f.Status)
			q += fmt.Sprintf(` AND x.status = ANY(string_to_array($%d, ','))`, len(args))
		}
	}
	if f.Severity != "" {
		args = append(args, f.Severity)
		q += fmt.Sprintf(` AND x.severity = ANY(string_to_array($%d, ','))`, len(args))
	}
	if f.Drill != nil {
		args = append(args, *f.Drill)
		q += fmt.Sprintf(` AND x.drill = $%d`, len(args))
	}
	if f.Search != "" {
		args = append(args, "%"+strings.ToLower(f.Search)+"%")
		q += fmt.Sprintf(` AND (lower(x.title) LIKE $%d OR lower(x.number) LIKE $%d)`, len(args), len(args))
	}
	lim := f.Limit
	if lim <= 0 || lim > 1000 {
		lim = 500
	}
	q += fmt.Sprintf(` ORDER BY x.created_at DESC, x.id DESC LIMIT %d`, lim)
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	out := []Incident{}
	for rows.Next() {
		x, err := scanIncident(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, *x)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	loc := s.Location(ctx, org)
	for i := range out {
		if err := s.complete(ctx, &out[i], loc); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Get returns an incident with its assets, deadlines and the reports sent.
func (s *Store) Get(ctx context.Context, org int, id int64, a *Actor) (*Incident, error) {
	if a != nil && !a.Member {
		return nil, ErrForbidden
	}
	x, err := scanIncident(s.DB.QueryRowContext(ctx, `SELECT `+incidentCols+incidentFrom+` WHERE x.id = $1 AND x.org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, kind, label, site_id, asset_id, note FROM incident_assets WHERE incident_id = $1 AND org_id = $2 ORDER BY id`, id, org)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var as Asset
		var site, asset sql.NullInt64
		if err = rows.Scan(&as.ID, &as.Kind, &as.Label, &site, &asset, &as.Note); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if site.Valid {
			v := int(site.Int64)
			as.SiteID = &v
		}
		if asset.Valid {
			as.AssetID = &asset.Int64
		}
		x.Assets = append(x.Assets, as)
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	if x.Reports, err = s.ListReports(ctx, org, id); err != nil {
		return nil, err
	}
	return x, s.complete(ctx, x, s.Location(ctx, org))
}

func jsonOf(v interface{}) []byte {
	raw, _ := json.Marshal(v)
	return raw
}

// nextNumber gives the next INC-YYYY-NNNN of the organization, inside tx.
func nextNumber(ctx context.Context, tx *sql.Tx, org int, year int) (string, error) {
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('nis2-incident-number'), $1)`, org); err != nil {
		return "", err
	}
	prefix := fmt.Sprintf("INC-%d-", year)
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(substring(number from '([0-9]+)$')::int), 0) + 1 FROM incidents
		WHERE org_id = $1 AND number LIKE $2`, org, prefix+"%").Scan(&n); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s%04d", prefix, n), nil
}

func (s *Store) addTimeline(ctx context.Context, q interface {
	ExecContext(context.Context, string, ...interface{}) (sql.Result, error)
}, org int, id int64, at time.Time, kind, text string, details map[string]interface{}, a *Actor) error {
	if details == nil {
		details = map[string]interface{}{}
	}
	var uid interface{}
	name := "system"
	if a != nil {
		if a.UserID > 0 {
			uid = a.UserID
		}
		name = a.Name
		if name == "" {
			name = a.Username
		}
	}
	if len(text) > 4000 {
		text = text[:4000]
	}
	_, err := q.ExecContext(ctx, `INSERT INTO incident_timeline (incident_id, org_id, at, kind, text, details, by_user_id, by_name)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, id, org, at, kind, text, jsonOf(details), uid, name)
	return err
}

// Create records an incident. A member who is not a manager reports it:
// it starts open, undecided, with what the reporter knows. Detection and
// awareness default to now; awareness is never before detection.
//
//nolint:gocyclo // one default per field
func (s *Store) Create(ctx context.Context, org int, in *Input, a *Actor) (*Incident, error) {
	if !a.Member {
		return nil, ErrForbidden
	}
	st, err := s.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	if in.Title == nil {
		return nil, invalid("title is required")
	}
	if err = in.validate(st.Taxonomy); err != nil {
		return nil, err
	}
	now := s.now()
	detected := now
	if in.DetectedAt != nil {
		detected = *in.DetectedAt
	}
	aware := now
	if in.AwareAt != nil {
		aware = *in.AwareAt
	}
	if aware.Before(detected) {
		return nil, invalid("aware_at is before detected_at: the organization becomes aware of an incident once it is detected")
	}
	if in.OccurredAt != nil && in.OccurredAt.After(detected) {
		return nil, invalid("occurred_at is after detected_at")
	}
	str := func(p *string, def string) string {
		if p == nil {
			return def
		}
		return *p
	}
	status := StatusOpen
	if a.Manager && in.Status != nil {
		status = *in.Status
	}
	severity := str(in.Severity, "medium")
	source := str(in.Source, "manual")
	drill := in.Drill != nil && *in.Drill
	affected, impact, iocs, lessons := Affected{}, Impact{}, []IOC{}, Lessons{}
	if in.Affected != nil {
		affected = *in.Affected
	}
	if in.Impact != nil {
		impact = *in.Impact
	}
	if in.IOCs != nil {
		iocs = *in.IOCs
	}
	if in.Lessons != nil && a.Manager {
		lessons = *in.Lessons
	}
	srcRef := map[string]interface{}{}
	if in.SourceRef != nil {
		srcRef = *in.SourceRef
	}
	var handler interface{}
	if in.HandlerID != nil && a.Manager {
		if !s.isPerson(ctx, org, *in.HandlerID) {
			return nil, invalid("handler_user_id is not a user of the organization")
		}
		handler = *in.HandlerID
	}
	var asm interface{}
	if in.AssessmentID != nil && *in.AssessmentID > 0 {
		if err = s.checkAssessment(ctx, org, *in.AssessmentID); err != nil {
			return nil, err
		}
		asm = *in.AssessmentID
	}
	var uid interface{}
	if a.UserID > 0 {
		uid = a.UserID
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	number, err := nextNumber(ctx, tx, org, now.Year())
	if err != nil {
		return nil, err
	}
	var id int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO incidents (org_id, number, title, description, status, severity, category, subcategory,
		root_cause, drill, occurred_at, detected_at, aware_at, reporter_user_id, reporter_name, reporter_contact, handler_user_id, affected,
		impact, iocs, lessons, source, source_ref, alarm_event_id, assessment_id, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26) RETURNING id`,
		org, number, *in.Title, str(in.Description, ""), status, severity, str(in.Category, ""), str(in.Subcategory, ""), str(in.RootCause, ""),
		drill, in.OccurredAt, detected, aware, uid, a.Name, str(in.ReporterContact, ""), handler, jsonOf(affected), jsonOf(impact),
		jsonOf(iocs), jsonOf(lessons), source, jsonOf(srcRef), alarmRef(srcRef), asm, a.Username).Scan(&id); err != nil {
		var pe *pq.Error
		if errors.As(err, &pe) && pe.Code == "23505" && strings.Contains(pe.Constraint, "alarm") {
			return nil, &StateError{Msg: "this alarm already opened an incident"}
		}
		return nil, err
	}
	if in.Assets != nil {
		if err := replaceAssets(ctx, tx, org, id, *in.Assets); err != nil {
			return nil, err
		}
	}
	text := "Incidente registrato"
	if drill {
		text += " (esercitazione)"
	}
	if err := s.addTimeline(ctx, tx, org, id, detected, "detected", text, map[string]interface{}{"source": source}, a); err != nil {
		return nil, err
	}
	if !aware.Equal(detected) {
		if err := s.addTimeline(ctx, tx, org, id, aware, "aware", "Venuti a conoscenza dell'incidente", nil, a); err != nil {
			return nil, err
		}
	}
	if strings.TrimSpace(in.Note) != "" {
		if err := s.addTimeline(ctx, tx, org, id, now, "note", in.Note, nil, a); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Get(ctx, org, id, nil)
}

// alarmRef is the alarm event an incident opened from an alarm names.
func alarmRef(ref map[string]interface{}) interface{} {
	switch v := ref["alarm_event_id"].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	case int:
		return int64(v)
	}
	return nil
}

func (s *Store) checkAssessment(ctx context.Context, org int, id int64) error {
	var ok bool
	if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM assessments WHERE id = $1 AND org_id = $2)`, id, org).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return invalid("assessment_id is not an assessment of this organization")
	}
	return nil
}

func replaceAssets(ctx context.Context, tx *sql.Tx, org int, id int64, assets []Asset) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM incident_assets WHERE incident_id = $1 AND org_id = $2`, id, org); err != nil {
		return err
	}
	for _, as := range assets {
		if as.SiteID != nil {
			var ok bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sites WHERE id = $1 AND org_id = $2)`, *as.SiteID, org).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return invalid("site %d is not a site of this organization", *as.SiteID)
			}
		}
		if as.AssetID != nil {
			var ok bool
			if err := tx.QueryRowContext(ctx, `SELECT to_regclass('ot_assets') IS NOT NULL AND EXISTS (SELECT 1 FROM ot_assets WHERE id = $1 AND org_id = $2)`,
				*as.AssetID, org).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return invalid("asset %d is not an OT asset of this organization", *as.AssetID)
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO incident_assets (incident_id, org_id, kind, label, site_id, asset_id, note)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, id, org, as.Kind, as.Label, as.SiteID, as.AssetID, as.Note); err != nil {
			return err
		}
	}
	return nil
}

// Update changes an incident (managers). A status change goes to the
// timeline; recovered stamps the end of handling, closed the closing time.
// A dismissed incident (not an incident after all) keeps a reason.
//
//nolint:gocyclo // one block per field
func (s *Store) Update(ctx context.Context, org int, id int64, in *Input, a *Actor) (*Incident, []string, error) {
	if !a.Manager {
		return nil, nil, ErrForbidden
	}
	cur, err := s.Get(ctx, org, id, a)
	if err != nil {
		return nil, nil, err
	}
	st, err := s.GetSettings(ctx, org)
	if err != nil {
		return nil, nil, err
	}
	if err = in.validate(st.Taxonomy); err != nil {
		return nil, nil, err
	}
	now := s.now()
	x := *cur
	var changed []string
	setS := func(dst *string, src *string, name string) {
		if src != nil && *src != *dst {
			*dst = *src
			changed = append(changed, name)
		}
	}
	setS(&x.Title, in.Title, "title")
	setS(&x.Description, in.Description, "description")
	setS(&x.Severity, in.Severity, "severity")
	setS(&x.Category, in.Category, "category")
	setS(&x.Subcategory, in.Subcategory, "subcategory")
	setS(&x.RootCause, in.RootCause, "root_cause")
	setS(&x.ReporterContact, in.ReporterContact, "reporter_contact")
	if in.Drill != nil && *in.Drill != x.Drill {
		if len(cur.Reports) > 0 {
			return nil, nil, &StateError{Msg: "reports were already recorded for this incident: whether it is a drill cannot change"}
		}
		x.Drill = *in.Drill
		changed = append(changed, "drill")
	}
	setT := func(dst **time.Time, src *time.Time, name string) {
		if src != nil && (*dst == nil || !(*dst).Equal(*src)) {
			v := *src
			*dst = &v
			changed = append(changed, name)
		}
	}
	setT(&x.OccurredAt, in.OccurredAt, "occurred_at")
	if in.DetectedAt != nil && !in.DetectedAt.Equal(x.DetectedAt) {
		x.DetectedAt = *in.DetectedAt
		changed = append(changed, "detected_at")
	}
	if in.AwareAt != nil && !in.AwareAt.Equal(x.AwareAt) {
		if len(cur.Reports) > 0 {
			return nil, nil, &StateError{Msg: "reports were already recorded counting from this awareness time: it cannot change"}
		}
		x.AwareAt = *in.AwareAt
		changed = append(changed, "aware_at")
	}
	if x.AwareAt.Before(x.DetectedAt) {
		return nil, nil, invalid("aware_at is before detected_at")
	}
	setT(&x.ResolvedAt, in.ResolvedAt, "resolved_at")
	if in.Status != nil && *in.Status != x.Status {
		if *in.Status == StatusDismissed && strings.TrimSpace(in.Note) == "" {
			return nil, nil, invalid("say why the incident is dismissed (note)")
		}
		// Back to work after the recovery: it was not over, and the monthly
		// reports and the final one count from the end that is still to come.
		if ended := x.Status == StatusRecovered || x.Status == StatusClosed; ended && *in.Status != StatusRecovered &&
			*in.Status != StatusClosed && *in.Status != StatusDismissed && in.ResolvedAt == nil && x.ResolvedAt != nil {
			x.ResolvedAt = nil
			changed = append(changed, "resolved_at")
		}
		x.Status = *in.Status
		changed = append(changed, "status")
		switch x.Status {
		case StatusRecovered:
			if x.ResolvedAt == nil {
				x.ResolvedAt = &now
				changed = append(changed, "resolved_at")
			}
		case StatusClosed:
			x.ClosedAt = &now
			if x.ResolvedAt == nil {
				x.ResolvedAt = &now
				changed = append(changed, "resolved_at")
			}
		default:
			x.ClosedAt = nil
		}
	}
	if in.HandlerID != nil {
		if *in.HandlerID == 0 {
			x.HandlerID = nil
		} else {
			if !s.isPerson(ctx, org, *in.HandlerID) {
				return nil, nil, invalid("handler_user_id is not a user of the organization")
			}
			x.HandlerID = in.HandlerID
		}
		changed = append(changed, "handler")
	}
	if in.Affected != nil {
		x.Affected = *in.Affected
		changed = append(changed, "affected")
	}
	if in.Impact != nil {
		if pd := x.Impact; pd.PersonalData != "" && notified(cur.Reports, StageGDPR) && (in.Impact.PersonalData != pd.PersonalData ||
			!sameTime(in.Impact.PersonalDataAwareAt, pd.PersonalDataAwareAt)) {
			return nil, nil, &StateError{Msg: "the personal data breach was already notified counting from this: it cannot change"}
		}
		x.Impact = *in.Impact
		changed = append(changed, "impact")
	}
	if in.IOCs != nil {
		x.IOCs = *in.IOCs
		changed = append(changed, "iocs")
	}
	if in.Lessons != nil {
		x.Lessons = *in.Lessons
		changed = append(changed, "lessons")
	}
	if in.AssessmentID != nil {
		if *in.AssessmentID == 0 {
			x.AssessmentID = nil
		} else {
			if err = s.checkAssessment(ctx, org, *in.AssessmentID); err != nil {
				return nil, nil, err
			}
			x.AssessmentID = in.AssessmentID
		}
		changed = append(changed, "assessment")
	}
	if in.Assets != nil {
		changed = append(changed, "assets")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `UPDATE incidents SET title = $3, description = $4, status = $5, severity = $6, category = $7,
		subcategory = $8, root_cause = $9, drill = $10, occurred_at = $11, detected_at = $12, aware_at = $13, resolved_at = $14, closed_at = $15,
		reporter_contact = $16, handler_user_id = $17, affected = $18, impact = $19, iocs = $20, lessons = $21, assessment_id = $22,
		updated_at = NOW() WHERE id = $1 AND org_id = $2`, id, org, x.Title, x.Description, x.Status, x.Severity, x.Category, x.Subcategory,
		x.RootCause, x.Drill, x.OccurredAt, x.DetectedAt, x.AwareAt, x.ResolvedAt, x.ClosedAt, x.ReporterContact, x.HandlerID,
		jsonOf(x.Affected), jsonOf(x.Impact), jsonOf(x.IOCs), jsonOf(x.Lessons), x.AssessmentID); err != nil {
		return nil, nil, err
	}
	if in.Assets != nil {
		if err = replaceAssets(ctx, tx, org, id, *in.Assets); err != nil {
			return nil, nil, err
		}
	}
	if x.Status != cur.Status {
		if err = s.addTimeline(ctx, tx, org, id, now, "status", strings.TrimSpace(in.Note),
			map[string]interface{}{"from": cur.Status, "to": x.Status}, a); err != nil {
			return nil, nil, err
		}
	} else if strings.TrimSpace(in.Note) != "" {
		if err = s.addTimeline(ctx, tx, org, id, now, "note", in.Note, nil, a); err != nil {
			return nil, nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, nil, err
	}
	out, err := s.Get(ctx, org, id, a)
	return out, changed, err
}

func notified(reports []ReportRef, stage string) bool {
	for i := range reports {
		if reports[i].Stage == stage {
			return true
		}
	}
	return false
}

// reportedToCSIRT says whether a report went to the CSIRT: an incident the
// organization reported is one it judged significant.
func reportedToCSIRT(reports []ReportRef) bool {
	for i := range reports {
		if ToCSIRT(reports[i].Stage) {
			return true
		}
	}
	return false
}

func sameTime(a, b *time.Time) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Equal(*b)
}

// Delete removes an incident (administrators). An incident with reports
// recorded as sent is kept: it is evidence of what was notified.
func (s *Store) Delete(ctx context.Context, org int, id int64, a *Actor) error {
	if !a.Manager {
		return ErrForbidden
	}
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM incident_reports WHERE org_id = $1 AND incident_id = $2`, org, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return &StateError{Msg: "reports were recorded as sent for this incident: it is kept (dismiss or close it instead)"}
	}
	res, err := s.DB.ExecContext(ctx, `DELETE FROM incidents WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return ErrNotFound
	}
	return nil
}

// SignificanceInput records the significance assessment: the helper's
// answers, and the decision when there is one.
type SignificanceInput struct {
	Answers     map[string]string `json:"answers"`
	Significant *bool             `json:"significant"`
	Rationale   string            `json:"rationale"`
}

// SetSignificance records the answers and the decision (managers). The
// helper's suggestion is stored with them; the decision is the person's.
func (s *Store) SetSignificance(ctx context.Context, org int, id int64, in *SignificanceInput, a *Actor) (*Incident, error) {
	if !a.Manager {
		return nil, ErrForbidden
	}
	cur, err := s.Get(ctx, org, id, a)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, c := range Criteria {
		known[c.Key] = true
	}
	for k, v := range in.Answers {
		if !known[k] {
			return nil, invalid("answers: unknown criterion %q", k)
		}
		if !oneOf(v, []string{AnsYes, AnsNo, AnsUnknown}) {
			return nil, invalid("answers.%s: yes, no or unknown", k)
		}
	}
	if len(in.Rationale) > 4000 {
		return nil, invalid("rationale: at most 4000 characters")
	}
	if in.Significant != nil && !*in.Significant && reportedToCSIRT(cur.Reports) {
		return nil, &StateError{Msg: "reports were already recorded as sent: the incident cannot be judged not significant now"}
	}
	st, err := s.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	sug := Suggest(in.Answers, st.EntityType == "essential")
	rec := Significance{Answers: in.Answers, Rationale: strings.TrimSpace(in.Rationale), Suggestion: &sug}
	now := s.now()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if in.Significant != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE incidents SET significance = $3, significant = $4, significance_by = $5, significance_at = $6,
			updated_at = NOW() WHERE id = $1 AND org_id = $2`, id, org, jsonOf(rec), *in.Significant, a.Name, now); err != nil {
			return nil, err
		}
		word := "Valutato significativo"
		if !*in.Significant {
			word = "Valutato non significativo"
		}
		if rec.Rationale != "" {
			word += ": " + rec.Rationale
		}
		if err := s.addTimeline(ctx, tx, org, id, now, "significance", word,
			map[string]interface{}{"significant": *in.Significant, "suggestion": sug.Verdict}, a); err != nil {
			return nil, err
		}
	} else if _, err := tx.ExecContext(ctx, `UPDATE incidents SET significance = $3, updated_at = NOW() WHERE id = $1 AND org_id = $2`,
		id, org, jsonOf(rec)); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Get(ctx, org, id, a)
}

// RequestIntermediate records that the CSIRT (or the authority) asked an
// intermediate report, and by when.
func (s *Store) RequestIntermediate(ctx context.Context, org int, id int64, requestedAt, dueAt time.Time, note string, a *Actor) (*Incident, error) {
	if !a.Manager {
		return nil, ErrForbidden
	}
	if dueAt.Before(requestedAt) {
		return nil, invalid("due_at is before requested_at")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `UPDATE incidents SET intermediate_requested_at = $3, intermediate_due_at = $4, updated_at = NOW()
		WHERE id = $1 AND org_id = $2`, id, org, requestedAt, dueAt)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	if err := s.addTimeline(ctx, tx, org, id, requestedAt, "request", strings.TrimSpace("Relazione intermedia richiesta dal CSIRT. "+note),
		map[string]interface{}{"due_at": dueAt}, a); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Get(ctx, org, id, a)
}

// ---- timeline ----------------------------------------------------------------

// Event is an entry of the incident's timeline.
type Event struct {
	ID      int64                  `json:"id"`
	At      time.Time              `json:"at"`
	Kind    string                 `json:"kind"`
	Text    string                 `json:"text"`
	Details map[string]interface{} `json:"details"`
	By      string                 `json:"by"`
}

// Timeline lists the incident's timeline in time order.
func (s *Store) Timeline(ctx context.Context, org int, id int64, a *Actor) ([]Event, error) {
	if _, err := s.Get(ctx, org, id, a); err != nil {
		return nil, err
	}
	return s.events(ctx, org, id)
}

func (s *Store) events(ctx context.Context, org int, id int64) ([]Event, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, at, kind, text, details, by_name FROM incident_timeline WHERE incident_id = $1 AND org_id = $2
		ORDER BY at, id`, id, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Event{}
	for rows.Next() {
		var e Event
		var d []byte
		if err := rows.Scan(&e.ID, &e.At, &e.Kind, &e.Text, &d, &e.By); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(d, &e.Details)
		out = append(out, e)
	}
	return out, rows.Err()
}

// EventKinds a user may add.
var EventKinds = []string{"note", "detection", "analysis", "containment", "eradication", "recovery", "communication", "decision"}

// AddEvent adds an entry to the timeline: any member (an operator adds
// what it saw), at a time it gives (not in the future).
func (s *Store) AddEvent(ctx context.Context, org int, id int64, at *time.Time, kind, text string, a *Actor) (*Event, error) {
	if _, err := s.Get(ctx, org, id, a); err != nil {
		return nil, err
	}
	if kind == "" {
		kind = "note"
	}
	if !oneOf(kind, EventKinds) {
		return nil, invalid("kind: %s", strings.Join(EventKinds, ", "))
	}
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 4000 {
		return nil, invalid("text: 1 to 4000 characters")
	}
	when := s.now()
	if at != nil {
		if at.After(when.Add(5 * time.Minute)) {
			return nil, invalid("at is in the future")
		}
		when = *at
	}
	if err := s.addTimeline(ctx, s.DB, org, id, when, kind, text, nil, a); err != nil {
		return nil, err
	}
	_, _ = s.DB.ExecContext(ctx, `UPDATE incidents SET updated_at = NOW() WHERE id = $1 AND org_id = $2`, id, org)
	evs, err := s.events(ctx, org, id)
	if err != nil {
		return nil, err
	}
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Kind == kind && evs[i].Text == text {
			return &evs[i], nil
		}
	}
	return nil, ErrNotFound
}
