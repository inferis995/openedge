package assessment

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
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

// StateError is an action the assessment's state does not allow (409).
type StateError struct{ Msg string }

func (e *StateError) Error() string { return e.Msg }

// IsState reports a StateError.
func IsState(err error) bool {
	var v *StateError
	return errors.As(err, &v)
}

// Statuses of an assessment.
const (
	StatusInProgress = "in_progress"
	StatusReview     = "review"
	StatusFrozen     = "frozen"
)

// Role of a user that runs assessments in the organizations it is
// assigned to.
const RoleAssessor = "assessor"

// Actor is who acts.
type Actor struct {
	UserID   int
	Username string
	Name     string
	Role     string
	// Writer: may run the organization's assessments (an administrator, or
	// an assessor assigned to it). Set by Access.
	Writer bool
}

// Store reads and writes the module's tables. Every method takes the
// organization and filters on it.
type Store struct {
	DB *sql.DB
	// Changed is called after an assessment changes (optional): the
	// namespace, notifications.
	Changed func(org int, id int64, event string)
}

func (s *Store) changed(org int, id int64, ev string) {
	if s.Changed != nil {
		s.Changed(org, id, ev)
	}
}

// Access works out whether the actor may write the organization's
// assessments: administrators (of the organization, or global), users
// assigned to it as assessors, and an assessor in its own organization.
// Everybody else in the organization reads.
func (s *Store) Access(ctx context.Context, org int, a *Actor, homeOrg *int) error {
	if a.Role == "admin" {
		a.Writer = true
		return nil
	}
	if a.Role == RoleAssessor && homeOrg != nil && *homeOrg == org {
		a.Writer = true
		return nil
	}
	var ok bool
	if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM assessment_assignments WHERE org_id = $1 AND user_id = $2)`,
		org, a.UserID).Scan(&ok); err != nil {
		return err
	}
	a.Writer = ok
	return nil
}

// AssignedOrgs are the organizations a user is assigned to as assessor.
func (s *Store) AssignedOrgs(ctx context.Context, userID int) ([]OrgRef, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT o.id, o.name FROM assessment_assignments x JOIN organizations o ON o.id = x.org_id
		WHERE x.user_id = $1 ORDER BY o.name`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []OrgRef{}
	for rows.Next() {
		var o OrgRef
		if err := rows.Scan(&o.ID, &o.Name); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// IsAssigned reports whether a user is assigned to an organization.
func (s *Store) IsAssigned(ctx context.Context, org, userID int) bool {
	var ok bool
	_ = s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM assessment_assignments WHERE org_id = $1 AND user_id = $2)`, org, userID).Scan(&ok)
	return ok
}

// OrgRef names an organization.
type OrgRef struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// Assignment is a user assigned to an organization.
type Assignment struct {
	UserID    int       `json:"user_id"`
	Username  string    `json:"username"`
	FullName  string    `json:"full_name"`
	Role      string    `json:"role"`
	HomeOrg   string    `json:"home_org,omitempty"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

// ListAssignments lists the organization's assessors.
func (s *Store) ListAssignments(ctx context.Context, org int) ([]Assignment, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT u.id, u.username, COALESCE(u.full_name, ''), u.role, COALESCE(o.name, ''), x.created_by, x.created_at
		FROM assessment_assignments x JOIN users u ON u.id = x.user_id LEFT JOIN organizations o ON o.id = u.org_id
		WHERE x.org_id = $1 ORDER BY u.username`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Assignment{}
	for rows.Next() {
		var a Assignment
		if err := rows.Scan(&a.UserID, &a.Username, &a.FullName, &a.Role, &a.HomeOrg, &a.CreatedBy, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Assign makes a user an assessor of the organization. sameOrgOnly: an
// organization's administrator assigns only its own users (a global
// administrator anybody).
func (s *Store) Assign(ctx context.Context, org, userID int, sameOrgOnly bool, by string) error {
	var role string
	var home sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT role, org_id FROM users WHERE id = $1`, userID).Scan(&role, &home)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if sameOrgOnly && (!home.Valid || int(home.Int64) != org) {
		return ErrNotFound
	}
	if role == "admin" && !home.Valid {
		return invalid("a global administrator needs no assignment")
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO assessment_assignments (org_id, user_id, created_by) VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING`, org, userID, by)
	return err
}

// Unassign removes a user from the organization's assessors.
func (s *Store) Unassign(ctx context.Context, org, userID int) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM assessment_assignments WHERE org_id = $1 AND user_id = $2`, org, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- custom questions ------------------------------------------------------

// CustomQuestion is an organization's question for a framework.
type CustomQuestion struct {
	ID        int       `json:"id"`
	Framework string    `json:"framework"`
	Active    bool      `json:"active"`
	Question  Question  `json:"question"`
	CreatedBy string    `json:"created_by"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ListCustom lists the organization's questions (all frameworks when fw is
// empty; only active ones when activeOnly).
func (s *Store) ListCustom(ctx context.Context, org int, fw string, activeOnly bool) ([]CustomQuestion, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, framework, active, definition, created_by, updated_at FROM assessment_custom_questions
		WHERE org_id = $1 AND ($2 = '' OR framework = $2) AND (NOT $3 OR active) ORDER BY framework, qid`, org, fw, activeOnly)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []CustomQuestion{}
	for rows.Next() {
		var c CustomQuestion
		var raw []byte
		if err := rows.Scan(&c.ID, &c.Framework, &c.Active, &raw, &c.CreatedBy, &c.UpdatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &c.Question); err != nil {
			return nil, err
		}
		c.Question.Custom = true
		out = append(out, c)
	}
	return out, rows.Err()
}

// SaveCustom creates (id 0) or replaces an organization's question.
func (s *Store) SaveCustom(ctx context.Context, org, id int, fw string, active bool, q *Question, by string) (*CustomQuestion, error) {
	f, ok := Get(fw)
	if !ok {
		return nil, invalid("unknown framework %q", fw)
	}
	if err := ValidateCustom(f, q); err != nil {
		return nil, invalid("%v", err)
	}
	raw, _ := json.Marshal(q)
	var err error
	if id == 0 {
		err = s.DB.QueryRowContext(ctx, `INSERT INTO assessment_custom_questions (org_id, framework, qid, definition, active, created_by)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, org, fw, q.ID, raw, active, by).Scan(&id)
		if err != nil && strings.Contains(err.Error(), "duplicate key") {
			return nil, invalid("question %s exists already", q.ID)
		}
	} else {
		var res sql.Result
		res, err = s.DB.ExecContext(ctx, `UPDATE assessment_custom_questions SET framework = $3, qid = $4, definition = $5, active = $6, updated_at = NOW()
			WHERE id = $1 AND org_id = $2`, id, org, fw, q.ID, raw, active)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return nil, ErrNotFound
			}
		}
	}
	if err != nil {
		return nil, err
	}
	return &CustomQuestion{ID: id, Framework: fw, Active: active, Question: *q, CreatedBy: by, UpdatedAt: time.Now()}, nil
}

// DeleteCustom removes an organization's question (assessments made with
// it keep their copy).
func (s *Store) DeleteCustom(ctx context.Context, org, id int) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM assessment_custom_questions WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// FrameworkFor is the shipped framework with the organization's active
// questions added: what a new assessment copies.
func (s *Store) FrameworkFor(ctx context.Context, org int, key string) (*Framework, error) {
	f, ok := Get(key)
	if !ok {
		return nil, invalid("unknown framework %q", key)
	}
	custom, err := s.ListCustom(ctx, org, key, true)
	if err != nil {
		return nil, err
	}
	c := f.Clone()
	qs := make([]Question, 0, len(custom))
	for xi := range custom {
		x := &custom[xi]
		qs = append(qs, x.Question)
	}
	c.AddCustom(qs)
	return c, nil
}

// EntityType is the organization's entity type as its NIS2 profile records
// it (nis2_settings, module nis2_incidents): important or essential, empty
// when nobody recorded it or the organization is out of scope.
func (s *Store) EntityType(ctx context.Context, org int) (string, error) {
	var there bool
	if err := s.DB.QueryRowContext(ctx, `SELECT to_regclass('nis2_settings') IS NOT NULL`).Scan(&there); err != nil || !there {
		return "", err
	}
	var t string
	err := s.DB.QueryRowContext(ctx, `SELECT entity_type FROM nis2_settings WHERE org_id = $1`, org).Scan(&t)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !ValidEntity(t) {
		return "", nil
	}
	return t, err
}

// ---- assessments -----------------------------------------------------------

// FrameworkInfo is a framework as an assessment uses it.
type FrameworkInfo struct {
	Key        string `json:"key"`
	Version    string `json:"version"`
	Name       Text   `json:"name"`
	ZoneScoped bool   `json:"zone_scoped"`
	Questions  int    `json:"questions"`
	// EntityType the questions were chosen for (a catalog whose questions
	// depend on it: acn_base).
	EntityType string `json:"entity_type,omitempty"`
	// Measures counts the measures of a baseline (acn_base); 0 elsewhere.
	Measures int `json:"measures,omitempty"`
	// ScoreNote: what the framework's score does not measure.
	ScoreNote Text `json:"score_note,omitzero"`
	// Latest is the version shipped now (a re-assessment uses it).
	Latest string `json:"latest"`
}

// Summary figures kept on the assessment row for lists and dashboards.
type SummaryFigures struct {
	Compliance *float64            `json:"compliance"`
	Maturity   *float64            `json:"maturity"`
	Coverage   float64             `json:"coverage"`
	Answered   int                 `json:"answered"`
	Applicable int                 `json:"applicable"`
	Unanswered int                 `json:"unanswered"`
	Gaps       int                 `json:"gaps"`
	HighGaps   int                 `json:"high_gaps"`
	EffortDays float64             `json:"effort_days"`
	Frameworks map[string]*float64 `json:"frameworks"`
}

func summarize(r *Result) SummaryFigures {
	f := SummaryFigures{Compliance: r.Overall.Compliance, Maturity: r.Overall.Maturity, Coverage: r.Overall.Coverage,
		Answered: r.Overall.Answered, Applicable: r.Overall.Applicable, Unanswered: r.Unanswered, Gaps: len(r.Gaps),
		EffortDays: r.EffortDays, Frameworks: map[string]*float64{}}
	for gi := range r.Gaps {
		g := &r.Gaps[gi]
		if g.Level == "high" {
			f.HighGaps++
		}
	}
	for fwi := range r.Frameworks {
		fw := &r.Frameworks[fwi]
		f.Frameworks[fw.Key] = fw.Compliance
	}
	return f
}

// Assessment is one assessment.
type Assessment struct {
	ID             int64           `json:"id"`
	OrgID          int             `json:"org_id"`
	Organization   string          `json:"organization"`
	Number         string          `json:"number"`
	Title          string          `json:"title"`
	Status         string          `json:"status"`
	Scope          Scope           `json:"scope"`
	Method         string          `json:"method"`
	Language       string          `json:"language"`
	LeadUserID     *int            `json:"lead_user_id,omitempty"`
	Lead           string          `json:"lead"`
	Assessors      []string        `json:"assessors"`
	PreviousID     *int64          `json:"previous_id,omitempty"`
	PreviousNumber string          `json:"previous_number,omitempty"`
	StartedAt      time.Time       `json:"started_at"`
	SubmittedAt    *time.Time      `json:"submitted_at,omitempty"`
	SubmittedBy    string          `json:"submitted_by,omitempty"`
	FrozenAt       *time.Time      `json:"frozen_at,omitempty"`
	FrozenBy       string          `json:"frozen_by,omitempty"`
	Approval       *Approval       `json:"approval,omitempty"`
	SnapshotID     *int64          `json:"snapshot_id,omitempty"`
	SnapshotHash   string          `json:"snapshot_hash,omitempty"`
	Summary        SummaryFigures  `json:"summary"`
	Frameworks     []FrameworkInfo `json:"frameworks"`
	Zones          []Zone          `json:"zones"`
	CreatedBy      string          `json:"created_by"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
	// CanWrite: the caller may answer, comment, upload and move it.
	CanWrite bool `json:"can_write"`
}

// ZoneInput is a zone of a new or changed assessment.
type ZoneInput struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	SLT         int    `json:"sl_target"`
	Scope       Scope  `json:"scope"`
	ZoneRef     *int64 `json:"zone_ref"`
}

// CreateInput is a new assessment.
type CreateInput struct {
	Title      string      `json:"title"`
	Frameworks []string    `json:"frameworks"`
	Zones      []ZoneInput `json:"zones"`
	// SLTarget is the level of the default zone when a zone-scoped
	// framework is chosen without zones.
	SLTarget int `json:"sl_target"`
	// EntityType (important, essential) picks the questions of a framework
	// that depends on it (acn_base). Empty: the organization's own
	// (EntityType), important when that is not recorded either.
	EntityType string   `json:"entity_type"`
	Scope      Scope    `json:"scope"`
	Method     string   `json:"method"`
	Language   string   `json:"language"`
	LeadUserID *int     `json:"lead_user_id"`
	Assessors  []string `json:"assessors"`
}

// DefaultMethod describes how an assessment is run, unless the assessor
// writes otherwise.
const DefaultMethod = "Interviste strutturate con il personale (direzione, IT, produzione, manutenzione), sopralluogo e verifica a campione delle evidenze documentali e tecniche. Ogni domanda è valutata sì/parziale/no/non applicabile o per livello di maturità 0–5; i punteggi sono calcolati come descritto nell'allegato metodologico."

func (in *CreateInput) normalize() error {
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" || len(in.Title) > 200 {
		return invalid("title: 1 to 200 characters")
	}
	if len(in.Frameworks) == 0 {
		return invalid("choose at least one framework")
	}
	seen := map[string]bool{}
	for _, k := range in.Frameworks {
		if _, ok := Get(k); !ok {
			return invalid("unknown framework %q", k)
		}
		if seen[k] {
			return invalid("framework %q twice", k)
		}
		seen[k] = true
	}
	if in.EntityType != "" && !ValidEntity(in.EntityType) {
		return invalid("entity_type: important or essential")
	}
	if in.Language != "en" {
		in.Language = "it"
	}
	if strings.TrimSpace(in.Method) == "" {
		in.Method = DefaultMethod
	}
	if in.SLTarget == 0 {
		in.SLTarget = 2
	}
	if in.SLTarget < 1 || in.SLTarget > 4 {
		return invalid("sl_target: 1 to 4")
	}
	names := map[string]bool{}
	for i := range in.Zones {
		z := &in.Zones[i]
		z.Name = strings.TrimSpace(z.Name)
		if z.Name == "" || len(z.Name) > 120 {
			return invalid("zone %d: a name, 1 to 120 characters", i+1)
		}
		if names[strings.ToLower(z.Name)] {
			return invalid("zone %q twice", z.Name)
		}
		names[strings.ToLower(z.Name)] = true
		if z.SLT < 1 || z.SLT > 4 {
			return invalid("zone %q: sl_target 1 to 4", z.Name)
		}
	}
	if len(in.Zones) > 50 {
		return invalid("at most 50 zones")
	}
	return nil
}

// checkScope keeps the sites and areas of the organization.
func (s *Store) checkScope(ctx context.Context, tx *sql.Tx, org int, sc *Scope) error {
	for _, id := range sc.SiteIDs {
		var ok bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sites WHERE id = $1 AND org_id = $2)`, id, org).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return invalid("site %d is not a site of this organization", id)
		}
	}
	for _, id := range sc.AreaIDs {
		var ok bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM areas a JOIN sites s ON s.id = a.site_id WHERE a.id = $1 AND s.org_id = $2)`,
			id, org).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return invalid("area %d is not an area of this organization", id)
		}
	}
	if sc.SiteIDs == nil {
		sc.SiteIDs = []int{}
	}
	if sc.AreaIDs == nil {
		sc.AreaIDs = []int{}
	}
	if sc.Lines == nil {
		sc.Lines = []string{}
	}
	return nil
}

func nextNumber(ctx context.Context, tx *sql.Tx, org int, now time.Time) (string, error) {
	prefix := fmt.Sprintf("VA-%d-", now.Year())
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM assessments WHERE org_id = $1 AND number LIKE $2`, org, prefix+"%").Scan(&n); err != nil {
		return "", err
	}
	for {
		n++
		num := fmt.Sprintf("%s%03d", prefix, n)
		var taken bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM assessments WHERE org_id = $1 AND number = $2)`, org, num).Scan(&taken); err != nil {
			return "", err
		}
		if !taken {
			return num, nil
		}
	}
}

// Create makes an assessment: the frameworks are copied as they are now
// (shipped catalog plus the organization's questions).
func (s *Store) Create(ctx context.Context, org int, in *CreateInput, a *Actor) (*Assessment, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	if err := in.normalize(); err != nil {
		return nil, err
	}
	fws := make([]*Framework, 0, len(in.Frameworks))
	zoneScoped := false
	for _, k := range in.Frameworks {
		f, err := s.FrameworkFor(ctx, org, k)
		if err != nil {
			return nil, err
		}
		if f.EntityScoped() {
			if in.EntityType == "" {
				if in.EntityType, err = s.EntityType(ctx, org); err != nil {
					return nil, err
				}
			}
			if in.EntityType == "" {
				in.EntityType = EntityImportant
			}
			f = f.ForEntity(in.EntityType)
		}
		zoneScoped = zoneScoped || f.ZoneScoped
		fws = append(fws, f)
	}
	if zoneScoped && len(in.Zones) == 0 {
		name := map[string]string{"it": "Sistema di controllo", "en": "Control system"}[in.Language]
		in.Zones = []ZoneInput{{Name: name, SLT: in.SLTarget}}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	if err = s.checkScope(ctx, tx, org, &in.Scope); err != nil {
		return nil, err
	}
	lead := a.Name
	if in.LeadUserID != nil {
		if err = tx.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(full_name, ''), username) FROM users WHERE id = $1
			AND (org_id = $2 OR id IN (SELECT user_id FROM assessment_assignments WHERE org_id = $2) OR (role = 'admin' AND org_id IS NULL))`,
			*in.LeadUserID, org).Scan(&lead); err != nil {
			return nil, invalid("the lead assessor is not a user of this organization or one of its assessors")
		}
	} else if a.UserID > 0 {
		uid := a.UserID
		in.LeadUserID = &uid
	}
	assessors := cleanNames(in.Assessors)
	if len(assessors) == 0 {
		assessors = []string{lead}
	}
	num, err := nextNumber(ctx, tx, org, time.Now())
	if err != nil {
		return nil, err
	}
	scope, _ := json.Marshal(in.Scope)
	as, _ := json.Marshal(assessors)
	var id int64
	if err = tx.QueryRowContext(ctx, `INSERT INTO assessments (org_id, number, title, scope, method, language, lead_user_id, lead_name, assessors, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`,
		org, num, in.Title, scope, in.Method, in.Language, in.LeadUserID, lead, as, a.Username).Scan(&id); err != nil {
		return nil, err
	}
	if err = insertFrameworks(ctx, tx, org, id, fws); err != nil {
		return nil, err
	}
	if zoneScoped {
		if _, err = insertZones(ctx, tx, org, id, in.Zones); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	_ = s.refreshSummary(ctx, org, id)
	s.changed(org, id, "created")
	return s.Get(ctx, org, id, a)
}

func cleanNames(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, n := range in {
		n = strings.TrimSpace(n)
		if n != "" && !seen[n] && len(n) <= 120 {
			seen[n] = true
			out = append(out, n)
		}
	}
	if len(out) > 20 {
		out = out[:20]
	}
	return out
}

func insertFrameworks(ctx context.Context, tx *sql.Tx, org int, id int64, fws []*Framework) error {
	for i, f := range fws {
		raw, err := json.Marshal(f)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO assessment_frameworks (assessment_id, org_id, framework, version, catalog, position)
			VALUES ($1, $2, $3, $4, $5, $6)`, id, org, f.Key, f.Version, raw, i); err != nil {
			return err
		}
	}
	return nil
}

// checkZoneRef checks that a zone's reference names a zone of the
// organization's OT inventory (docs/modules/OT_ASSETS.md); none is fine.
func checkZoneRef(ctx context.Context, tx *sql.Tx, org int, ref *int64) error {
	if ref == nil || *ref == 0 {
		return nil
	}
	var ok bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM ot_zones WHERE id = $1 AND org_id = $2)`, *ref, org).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return invalid("zone_ref %d is not a zone of this organization's inventory", *ref)
	}
	return nil
}

func insertZones(ctx context.Context, tx *sql.Tx, org int, id int64, zones []ZoneInput) (map[string]int64, error) {
	ids := map[string]int64{}
	for i := range zones {
		z := &zones[i]
		if err := checkZoneRef(ctx, tx, org, z.ZoneRef); err != nil {
			return nil, err
		}
		sc, _ := json.Marshal(z.Scope)
		var zid int64
		if err := tx.QueryRowContext(ctx, `INSERT INTO assessment_zones (assessment_id, org_id, name, description, sl_target, scope, zone_ref, position)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`, id, org, z.Name, z.Description, z.SLT, sc, z.ZoneRef, i).Scan(&zid); err != nil {
			return nil, err
		}
		ids[strings.ToLower(z.Name)] = zid
	}
	return ids, nil
}

const assessmentCols = `a.id, a.org_id, COALESCE(o.name, ''), a.number, a.title, a.status, a.scope, a.method, a.language, a.lead_user_id, a.lead_name,
	a.assessors, a.previous_id, COALESCE(p.number, ''), a.started_at, a.submitted_at, a.submitted_by, a.frozen_at, a.frozen_by, a.approval,
	a.snapshot_id, COALESCE(sn.hash, ''), a.summary, a.created_by, a.created_at, a.updated_at`

const assessmentFrom = ` FROM assessments a LEFT JOIN organizations o ON o.id = a.org_id
	LEFT JOIN assessments p ON p.id = a.previous_id AND p.org_id = a.org_id
	LEFT JOIN assessment_snapshots sn ON sn.id = a.snapshot_id `

type scanner interface{ Scan(...interface{}) error }

func scanAssessment(r scanner) (*Assessment, error) {
	var x Assessment
	var scope, assessors, approval, summary []byte
	var lead sql.NullInt64
	var prev, snap sql.NullInt64
	if err := r.Scan(&x.ID, &x.OrgID, &x.Organization, &x.Number, &x.Title, &x.Status, &scope, &x.Method, &x.Language, &lead, &x.Lead,
		&assessors, &prev, &x.PreviousNumber, &x.StartedAt, &x.SubmittedAt, &x.SubmittedBy, &x.FrozenAt, &x.FrozenBy, &approval,
		&snap, &x.SnapshotHash, &summary, &x.CreatedBy, &x.CreatedAt, &x.UpdatedAt); err != nil {
		return nil, err
	}
	_ = json.Unmarshal(scope, &x.Scope)
	_ = json.Unmarshal(assessors, &x.Assessors)
	_ = json.Unmarshal(summary, &x.Summary)
	if len(approval) > 0 {
		var ap Approval
		if json.Unmarshal(approval, &ap) == nil {
			x.Approval = &ap
		}
	}
	if lead.Valid {
		v := int(lead.Int64)
		x.LeadUserID = &v
	}
	if prev.Valid {
		x.PreviousID = &prev.Int64
	}
	if snap.Valid {
		x.SnapshotID = &snap.Int64
	}
	if x.Assessors == nil {
		x.Assessors = []string{}
	}
	return &x, nil
}

// ListFilter narrows the list.
type ListFilter struct {
	Status string
	Q      string
	Limit  int
}

// List lists the organization's assessments, newest first.
func (s *Store) List(ctx context.Context, org int, f ListFilter, a *Actor) ([]Assessment, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 200
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+assessmentCols+assessmentFrom+`
		WHERE a.org_id = $1 AND ($2 = '' OR a.status = ANY(string_to_array($2, ',')))
		AND ($3 = '' OR a.title ILIKE '%' || $3 || '%' OR a.number ILIKE '%' || $3 || '%')
		ORDER BY a.created_at DESC, a.id DESC LIMIT $4`, org, f.Status, f.Q, f.Limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Assessment{}
	for rows.Next() {
		x, err := scanAssessment(rows)
		if err != nil {
			return nil, err
		}
		x.CanWrite = a.Writer && x.Status != StatusFrozen
		out = append(out, *x)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		fws, err := s.frameworkInfos(ctx, org, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Frameworks = fws
	}
	return out, nil
}

func (s *Store) frameworkInfos(ctx context.Context, org int, id int64) ([]FrameworkInfo, error) {
	fws, err := s.Frameworks(ctx, org, id)
	if err != nil {
		return nil, err
	}
	out := make([]FrameworkInfo, 0, len(fws))
	for _, f := range fws {
		fi := FrameworkInfo{Key: f.Key, Version: f.Version, Name: f.Name, ZoneScoped: f.ZoneScoped, Questions: len(f.Questions),
			EntityType: f.EntityType, Measures: len(f.Measures), ScoreNote: f.ScoreNoteNow()}
		if cur, ok := Get(f.Key); ok {
			fi.Latest = cur.Version
		}
		out = append(out, fi)
	}
	return out, nil
}

// Get returns one assessment with its frameworks and zones.
func (s *Store) Get(ctx context.Context, org int, id int64, a *Actor) (*Assessment, error) {
	x, err := scanAssessment(s.DB.QueryRowContext(ctx, `SELECT `+assessmentCols+assessmentFrom+` WHERE a.id = $1 AND a.org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if x.Frameworks, err = s.frameworkInfos(ctx, org, id); err != nil {
		return nil, err
	}
	if x.Zones, err = s.Zones(ctx, org, id); err != nil {
		return nil, err
	}
	x.CanWrite = a != nil && a.Writer && x.Status != StatusFrozen
	return x, nil
}

// Frameworks are the assessment's framework copies, in order.
func (s *Store) Frameworks(ctx context.Context, org int, id int64) ([]*Framework, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT catalog FROM assessment_frameworks WHERE assessment_id = $1 AND org_id = $2 ORDER BY position`, id, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []*Framework
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var f Framework
		if err := json.Unmarshal(raw, &f); err != nil {
			return nil, err
		}
		out = append(out, &f)
	}
	return out, rows.Err()
}

// Zones are the assessment's zones, in order.
func (s *Store) Zones(ctx context.Context, org int, id int64) ([]Zone, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, name, description, sl_target, scope, zone_ref FROM assessment_zones
		WHERE assessment_id = $1 AND org_id = $2 ORDER BY position, id`, id, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Zone{}
	for rows.Next() {
		var z Zone
		var sc []byte
		var ref sql.NullInt64
		if err := rows.Scan(&z.ID, &z.Name, &z.Description, &z.SLT, &sc, &ref); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(sc, &z.Scope)
		if ref.Valid {
			z.ZoneRef = &ref.Int64
		}
		out = append(out, z)
	}
	return out, rows.Err()
}

// UpdateInput changes an assessment in progress.
type UpdateInput struct {
	Title      *string      `json:"title"`
	Scope      *Scope       `json:"scope"`
	Method     *string      `json:"method"`
	Language   *string      `json:"language"`
	LeadUserID *int         `json:"lead_user_id"`
	Assessors  *[]string    `json:"assessors"`
	Zones      *[]ZoneInput `json:"zones"`
}

// Update changes title, scope, method, assessors, zones of an assessment in
// progress. Zones are matched by id: a zone left out is removed with its
// answers; a new one (id 0) is added.
//
//nolint:gocyclo // one block per field
func (s *Store) Update(ctx context.Context, org int, id int64, in *UpdateInput, a *Actor) (*Assessment, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	cur, err := s.Get(ctx, org, id, a)
	if err != nil {
		return nil, err
	}
	if cur.Status != StatusInProgress {
		return nil, &StateError{Msg: "only an assessment in progress changes"}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	if in.Title != nil {
		t := strings.TrimSpace(*in.Title)
		if t == "" || len(t) > 200 {
			return nil, invalid("title: 1 to 200 characters")
		}
		if _, err = tx.ExecContext(ctx, `UPDATE assessments SET title = $3 WHERE id = $1 AND org_id = $2`, id, org, t); err != nil {
			return nil, err
		}
	}
	if in.Scope != nil {
		if err = s.checkScope(ctx, tx, org, in.Scope); err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(in.Scope)
		if _, err = tx.ExecContext(ctx, `UPDATE assessments SET scope = $3 WHERE id = $1 AND org_id = $2`, id, org, raw); err != nil {
			return nil, err
		}
	}
	if in.Method != nil {
		if _, err = tx.ExecContext(ctx, `UPDATE assessments SET method = $3 WHERE id = $1 AND org_id = $2`, id, org, strings.TrimSpace(*in.Method)); err != nil {
			return nil, err
		}
	}
	if in.Language != nil {
		l := *in.Language
		if l != "en" {
			l = "it"
		}
		if _, err = tx.ExecContext(ctx, `UPDATE assessments SET language = $3 WHERE id = $1 AND org_id = $2`, id, org, l); err != nil {
			return nil, err
		}
	}
	if in.Assessors != nil {
		raw, _ := json.Marshal(cleanNames(*in.Assessors))
		if _, err = tx.ExecContext(ctx, `UPDATE assessments SET assessors = $3 WHERE id = $1 AND org_id = $2`, id, org, raw); err != nil {
			return nil, err
		}
	}
	if in.LeadUserID != nil {
		var name string
		if err = tx.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(full_name, ''), username) FROM users WHERE id = $1
			AND (org_id = $2 OR id IN (SELECT user_id FROM assessment_assignments WHERE org_id = $2) OR (role = 'admin' AND org_id IS NULL))`,
			*in.LeadUserID, org).Scan(&name); err != nil {
			return nil, invalid("the lead assessor is not a user of this organization or one of its assessors")
		}
		if _, err = tx.ExecContext(ctx, `UPDATE assessments SET lead_user_id = $3, lead_name = $4 WHERE id = $1 AND org_id = $2`,
			id, org, *in.LeadUserID, name); err != nil {
			return nil, err
		}
	}
	if in.Zones != nil {
		if err = s.updateZones(ctx, tx, org, id, cur, *in.Zones); err != nil {
			return nil, err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE assessments SET updated_at = NOW() WHERE id = $1 AND org_id = $2`, id, org); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	_ = s.refreshSummary(ctx, org, id)
	s.changed(org, id, "updated")
	return s.Get(ctx, org, id, a)
}

func (s *Store) updateZones(ctx context.Context, tx *sql.Tx, org int, id int64, cur *Assessment, zones []ZoneInput) error {
	zoneScoped := false
	for _, f := range cur.Frameworks {
		zoneScoped = zoneScoped || f.ZoneScoped
	}
	ci := CreateInput{Title: "x", Frameworks: []string{"quickcheck"}, Zones: zones}
	if err := ci.normalize(); err != nil {
		return err
	}
	zones = ci.Zones
	if zoneScoped && len(zones) == 0 {
		return invalid("a zone-scoped framework needs at least one zone")
	}
	keep := map[int64]bool{}
	for i := range zones {
		z := &zones[i]
		if err := checkZoneRef(ctx, tx, org, z.ZoneRef); err != nil {
			return err
		}
		sc, _ := json.Marshal(z.Scope)
		if z.ID > 0 {
			res, err := tx.ExecContext(ctx, `UPDATE assessment_zones SET name = $4, description = $5, sl_target = $6, scope = $7, zone_ref = CASE WHEN $8::bigint IS NULL THEN zone_ref WHEN $8 = 0 THEN NULL ELSE $8 END, position = $9
				WHERE id = $1 AND assessment_id = $2 AND org_id = $3`, z.ID, id, org, z.Name, z.Description, z.SLT, sc, z.ZoneRef, i)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return invalid("zone %d is not a zone of this assessment", z.ID)
			}
			keep[z.ID] = true
			continue
		}
		var zid int64
		if err := tx.QueryRowContext(ctx, `INSERT INTO assessment_zones (assessment_id, org_id, name, description, sl_target, scope, zone_ref, position)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`, id, org, z.Name, z.Description, z.SLT, sc, z.ZoneRef, i).Scan(&zid); err != nil {
			return err
		}
		keep[zid] = true
	}
	for zi := range cur.Zones {
		z := &cur.Zones[zi]
		if keep[z.ID] {
			continue
		}
		for _, q := range []string{
			`DELETE FROM assessment_answers WHERE assessment_id = $1 AND org_id = $2 AND zone_id = $3`,
			`DELETE FROM assessment_comments WHERE assessment_id = $1 AND org_id = $2 AND zone_id = $3`,
			`DELETE FROM assessment_evidence WHERE assessment_id = $1 AND org_id = $2 AND zone_id = $3`,
			`DELETE FROM assessment_zones WHERE assessment_id = $1 AND org_id = $2 AND id = $3`,
		} {
			if _, err := tx.ExecContext(ctx, q, id, org, z.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// Delete removes an assessment that is not frozen.
func (s *Store) Delete(ctx context.Context, org int, id int64) error {
	var st string
	err := s.DB.QueryRowContext(ctx, `SELECT status FROM assessments WHERE id = $1 AND org_id = $2`, id, org).Scan(&st)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if st == StatusFrozen {
		return &StateError{Msg: "a frozen assessment is kept: it cannot be deleted"}
	}
	if _, err = s.DB.ExecContext(ctx, `DELETE FROM assessments WHERE id = $1 AND org_id = $2`, id, org); err != nil {
		return err
	}
	s.changed(org, id, "deleted")
	return nil
}

// ---- answers ---------------------------------------------------------------

// Answers are the assessment's answers by AnswerKey, with their evidence
// and comment counts.
func (s *Store) Answers(ctx context.Context, org int, id int64) (map[string]*Answer, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT x.framework, x.question_id, x.zone_id, x.value, x.maturity, x.notes, x.flagged, x.skipped, x.carried,
		x.links, x.answered_by, x.answered_at, x.version,
		(SELECT COUNT(*) FROM assessment_evidence e WHERE e.assessment_id = x.assessment_id AND e.framework = x.framework
			AND e.question_id = x.question_id AND e.zone_id = x.zone_id),
		(SELECT COUNT(*) FROM assessment_comments c WHERE c.assessment_id = x.assessment_id AND c.framework = x.framework
			AND c.question_id = x.question_id AND c.zone_id = x.zone_id)
		FROM assessment_answers x WHERE x.assessment_id = $1 AND x.org_id = $2`, id, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]*Answer{}
	for rows.Next() {
		var a Answer
		var m sql.NullInt64
		var links []byte
		if err = rows.Scan(&a.Framework, &a.QuestionID, &a.ZoneID, &a.Value, &m, &a.Notes, &a.Flagged, &a.Skipped, &a.Carried,
			&links, &a.AnsweredBy, &a.AnsweredAt, &a.Version, &a.Evidence, &a.Comments); err != nil {
			return nil, err
		}
		if m.Valid {
			v := int(m.Int64)
			a.Maturity = &v
		}
		_ = json.Unmarshal(links, &a.Links)
		if len(a.Links) == 0 {
			a.Links = nil
		}
		out[a.Key()] = &a
	}
	// Evidence and comments on a question nobody answered yet count too.
	if err = rows.Err(); err != nil {
		return nil, err
	}
	extra, err := s.DB.QueryContext(ctx, `SELECT framework, question_id, zone_id, 'e', COUNT(*) FROM assessment_evidence
		WHERE assessment_id = $1 AND org_id = $2 AND question_id <> '' GROUP BY 1, 2, 3
		UNION ALL SELECT framework, question_id, zone_id, 'c', COUNT(*) FROM assessment_comments
		WHERE assessment_id = $1 AND org_id = $2 AND question_id <> '' GROUP BY 1, 2, 3`, id, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = extra.Close() }()
	for extra.Next() {
		var fw, qid, kind string
		var zone int64
		var n int
		if err := extra.Scan(&fw, &qid, &zone, &kind, &n); err != nil {
			return nil, err
		}
		k := AnswerKey(fw, qid, zone)
		if _, ok := out[k]; !ok {
			out[k] = &Answer{Framework: fw, QuestionID: qid, ZoneID: zone}
			if kind == "e" {
				out[k].Evidence = n
			} else {
				out[k].Comments = n
			}
		}
	}
	return out, extra.Err()
}

// AnswerInput is one answer to save. Nil fields are left as they are.
type AnswerInput struct {
	Framework  string  `json:"framework"`
	QuestionID string  `json:"question_id"`
	ZoneID     int64   `json:"zone_id"`
	Value      *string `json:"value"`
	// Maturity 0–5; -1 clears it.
	Maturity *int                    `json:"maturity"`
	Notes    *string                 `json:"notes"`
	Flagged  *bool                   `json:"flagged"`
	Skipped  *bool                   `json:"skipped"`
	Links    *map[string]interface{} `json:"links"`
	// ClientAt is when the answer was given on the device (offline
	// queue): an older answer than the stored one is not applied.
	ClientAt *time.Time `json:"client_at"`
}

// Conflict is an answer not applied: the stored one is newer.
type Conflict struct {
	Key    string  `json:"key"`
	Stored *Answer `json:"stored"`
}

// SaveResult is what SaveAnswers did.
type SaveResult struct {
	Saved     []Answer       `json:"saved"`
	Conflicts []Conflict     `json:"conflicts"`
	Summary   SummaryFigures `json:"summary"`
}

// MaxBatch is the most answers saved in one call.
const MaxBatch = 500

// SaveAnswers saves answers in one transaction: every question must be one
// of the assessment's (in a zone where it applies); the assessment must be
// in progress. An answer older than the stored one (ClientAt) is reported
// as a conflict and not applied: the last answer given wins.
//
//nolint:gocyclo // one check per field
func (s *Store) SaveAnswers(ctx context.Context, org int, id int64, in []AnswerInput, a *Actor) (*SaveResult, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	if len(in) == 0 || len(in) > MaxBatch {
		return nil, invalid("1 to %d answers", MaxBatch)
	}
	cur, err := s.Get(ctx, org, id, a)
	if err != nil {
		return nil, err
	}
	if cur.Status != StatusInProgress {
		return nil, &StateError{Msg: "the assessment is " + cur.Status + ": answers change only while it is in progress"}
	}
	fws, err := s.Frameworks(ctx, org, id)
	if err != nil {
		return nil, err
	}
	byKey := map[string]*Framework{}
	for _, f := range fws {
		byKey[f.Key] = f
	}
	zones := map[int64]*Zone{}
	for i := range cur.Zones {
		zones[cur.Zones[i].ID] = &cur.Zones[i]
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	res := &SaveResult{Saved: []Answer{}, Conflicts: []Conflict{}}
	for i := range in {
		x := &in[i]
		f := byKey[x.Framework]
		if f == nil {
			return nil, invalid("answer %d: framework %q is not in this assessment", i+1, x.Framework)
		}
		q, ok := f.Question(x.QuestionID)
		if !ok {
			return nil, invalid("answer %d: question %q is not in %s", i+1, x.QuestionID, f.Key)
		}
		if f.ZoneScoped {
			z := zones[x.ZoneID]
			if z == nil {
				return nil, invalid("answer %d: %s is answered per zone: zone_id %d is not a zone of this assessment", i+1, q.ID, x.ZoneID)
			}
			if q.SL > z.SLT {
				return nil, invalid("answer %d: %s applies from SL %d, zone %q targets SL %d", i+1, q.ID, q.SL, z.Name, z.SLT)
			}
		} else if x.ZoneID != 0 {
			return nil, invalid("answer %d: %s is not answered per zone", i+1, f.Key)
		}
		if x.Value != nil && !ValidValue(*x.Value) {
			return nil, invalid("answer %d: value %q: yes, partial, no, na or empty", i+1, *x.Value)
		}
		if x.Maturity != nil && (*x.Maturity < -1 || *x.Maturity > 5) {
			return nil, invalid("answer %d: maturity 0 to 5 (-1 clears it)", i+1)
		}
		if x.Notes != nil && len(*x.Notes) > 8000 {
			return nil, invalid("answer %d: notes too long", i+1)
		}
		saved, conflict, serr := saveAnswer(ctx, tx, org, id, q, x, a)
		if serr != nil {
			return nil, serr
		}
		if conflict != nil {
			res.Conflicts = append(res.Conflicts, *conflict)
			continue
		}
		res.Saved = append(res.Saved, *saved)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE assessments SET updated_at = NOW() WHERE id = $1 AND org_id = $2`, id, org); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if err = s.refreshSummary(ctx, org, id); err != nil {
		return nil, err
	}
	var sum []byte
	_ = s.DB.QueryRowContext(ctx, `SELECT summary FROM assessments WHERE id = $1 AND org_id = $2`, id, org).Scan(&sum)
	_ = json.Unmarshal(sum, &res.Summary)
	s.changed(org, id, "answered")
	return res, nil
}

//nolint:gocyclo // one block per field
func saveAnswer(ctx context.Context, tx *sql.Tx, org int, id int64, q *Question, x *AnswerInput, a *Actor) (*Answer, *Conflict, error) {
	var cur Answer
	var m sql.NullInt64
	var links []byte
	var clientAt sql.NullTime
	err := tx.QueryRowContext(ctx, `SELECT value, maturity, notes, flagged, skipped, carried, links, answered_by, answered_at, client_at, version
		FROM assessment_answers WHERE assessment_id = $1 AND framework = $2 AND question_id = $3 AND zone_id = $4 FOR UPDATE`,
		id, x.Framework, x.QuestionID, x.ZoneID).Scan(&cur.Value, &m, &cur.Notes, &cur.Flagged, &cur.Skipped, &cur.Carried, &links,
		&cur.AnsweredBy, &cur.AnsweredAt, &clientAt, &cur.Version)
	exists := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, nil, err
	}
	cur.Framework, cur.QuestionID, cur.ZoneID = x.Framework, x.QuestionID, x.ZoneID
	if m.Valid {
		v := int(m.Int64)
		cur.Maturity = &v
	}
	_ = json.Unmarshal(links, &cur.Links)
	if exists && x.ClientAt != nil && clientAt.Valid && x.ClientAt.Before(clientAt.Time) {
		c := cur
		return nil, &Conflict{Key: cur.Key(), Stored: &c}, nil
	}
	answered := false
	if x.Value != nil && *x.Value != cur.Value {
		cur.Value = *x.Value
		answered = true
	}
	if x.Maturity != nil {
		if *x.Maturity < 0 {
			cur.Maturity = nil
		} else {
			v := *x.Maturity
			cur.Maturity = &v
		}
		answered = true
	}
	// A maturity question's value follows its level: 4–5 yes, 1–3
	// partial, 0 no (not applicable stays).
	if q.Answer == AnswerMaturity && cur.Value != ValueNA {
		switch {
		case cur.Maturity == nil:
			cur.Value = ""
		case *cur.Maturity >= 4:
			cur.Value = ValueYes
		case *cur.Maturity >= 1:
			cur.Value = ValuePartial
		default:
			cur.Value = ValueNo
		}
	}
	if x.Notes != nil {
		cur.Notes = strings.TrimSpace(*x.Notes)
	}
	if x.Flagged != nil {
		cur.Flagged = *x.Flagged
	}
	if x.Skipped != nil {
		cur.Skipped = *x.Skipped
	}
	if answered && cur.Value != "" {
		cur.Skipped = false
	}
	if x.Links != nil {
		cur.Links = *x.Links
	}
	if answered {
		now := time.Now()
		cur.AnsweredBy, cur.AnsweredAt = a.Username, &now
		cur.Carried = false
	}
	cur.Version++
	if !exists {
		cur.Version = 1
	}
	var mat interface{}
	if cur.Maturity != nil {
		mat = *cur.Maturity
	}
	lk, _ := json.Marshal(cur.Links)
	if cur.Links == nil {
		lk = []byte("{}")
	}
	var ca interface{}
	if x.ClientAt != nil {
		ca = *x.ClientAt
	} else {
		ca = time.Now()
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO assessment_answers (assessment_id, org_id, framework, question_id, zone_id, value, maturity, notes,
		flagged, skipped, carried, links, answered_by, answered_at, client_at, version)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
		ON CONFLICT (assessment_id, framework, question_id, zone_id) DO UPDATE SET value = EXCLUDED.value, maturity = EXCLUDED.maturity,
		notes = EXCLUDED.notes, flagged = EXCLUDED.flagged, skipped = EXCLUDED.skipped, carried = EXCLUDED.carried, links = EXCLUDED.links,
		answered_by = EXCLUDED.answered_by, answered_at = EXCLUDED.answered_at, client_at = EXCLUDED.client_at, version = EXCLUDED.version`,
		id, org, x.Framework, x.QuestionID, x.ZoneID, cur.Value, mat, cur.Notes, cur.Flagged, cur.Skipped, cur.Carried, lk,
		cur.AnsweredBy, cur.AnsweredAt, ca, cur.Version)
	if err != nil {
		return nil, nil, err
	}
	return &cur, nil, nil
}

// Load reads what scoring needs: frameworks, zones and answers.
func (s *Store) Load(ctx context.Context, org int, id int64) ([]*Framework, []Zone, map[string]*Answer, error) {
	fws, err := s.Frameworks(ctx, org, id)
	if err != nil {
		return nil, nil, nil, err
	}
	zones, err := s.Zones(ctx, org, id)
	if err != nil {
		return nil, nil, nil, err
	}
	answers, err := s.Answers(ctx, org, id)
	if err != nil {
		return nil, nil, nil, err
	}
	return fws, zones, answers, nil
}

// Score works the assessment's figures out now (a frozen one: from its
// snapshot, which the scores were frozen with).
func (s *Store) Score(ctx context.Context, org int, id int64) (*Result, error) {
	var content sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT sn.content FROM assessments a LEFT JOIN assessment_snapshots sn ON sn.id = a.snapshot_id
		WHERE a.id = $1 AND a.org_id = $2`, id, org).Scan(&content)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if content.Valid {
		var c SnapshotContent
		if err = json.Unmarshal([]byte(content.String), &c); err == nil && c.Result != nil {
			return c.Result, nil
		}
	}
	fws, zones, answers, err := s.Load(ctx, org, id)
	if err != nil {
		return nil, err
	}
	return Score(fws, zones, answers), nil
}

func (s *Store) refreshSummary(ctx context.Context, org int, id int64) error {
	fws, zones, answers, err := s.Load(ctx, org, id)
	if err != nil {
		return err
	}
	sum, _ := json.Marshal(summarize(Score(fws, zones, answers)))
	_, err = s.DB.ExecContext(ctx, `UPDATE assessments SET summary = $3 WHERE id = $1 AND org_id = $2 AND status <> 'frozen'`, id, org, sum)
	return err
}

// ---- comments --------------------------------------------------------------

// Comment is a note of an assessor on a question (or on the assessment).
type Comment struct {
	ID         int64     `json:"id"`
	Framework  string    `json:"framework"`
	QuestionID string    `json:"question_id"`
	ZoneID     int64     `json:"zone_id"`
	Body       string    `json:"body"`
	By         string    `json:"by"`
	At         time.Time `json:"at"`
}

// Comments lists the comments of a question (all of them when qid is
// empty).
func (s *Store) Comments(ctx context.Context, org int, id int64, fw, qid string, zone int64) ([]Comment, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, framework, question_id, zone_id, body, by_name, at FROM assessment_comments
		WHERE assessment_id = $1 AND org_id = $2 AND ($3 = '' OR (framework = $3 AND question_id = $4 AND zone_id = $5)) ORDER BY at, id`,
		id, org, fw, qid, zone)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Comment{}
	for rows.Next() {
		var c Comment
		if err := rows.Scan(&c.ID, &c.Framework, &c.QuestionID, &c.ZoneID, &c.Body, &c.By, &c.At); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// AddComment adds a comment. Anyone who reads the assessment may comment
// while it is not frozen: a customer's reply to a question is useful.
func (s *Store) AddComment(ctx context.Context, org int, id int64, c *Comment, a *Actor) (*Comment, error) {
	c.Body = strings.TrimSpace(c.Body)
	if c.Body == "" || len(c.Body) > 4000 {
		return nil, invalid("comment: 1 to 4000 characters")
	}
	cur, err := s.Get(ctx, org, id, a)
	if err != nil {
		return nil, err
	}
	if cur.Status == StatusFrozen {
		return nil, &StateError{Msg: "the assessment is frozen"}
	}
	if c.QuestionID != "" {
		if err := s.checkKey(ctx, org, id, cur, c.Framework, c.QuestionID, c.ZoneID); err != nil {
			return nil, err
		}
	}
	name := a.Name
	if name == "" {
		name = a.Username
	}
	var uid interface{}
	if a.UserID > 0 {
		uid = a.UserID
	}
	if err := s.DB.QueryRowContext(ctx, `INSERT INTO assessment_comments (assessment_id, org_id, framework, question_id, zone_id, body, by_user_id, by_name)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id, at`, id, org, c.Framework, c.QuestionID, c.ZoneID, c.Body, uid, name).Scan(&c.ID, &c.At); err != nil {
		return nil, err
	}
	c.By = name
	s.changed(org, id, "commented")
	return c, nil
}

// checkKey: the framework, question and zone are the assessment's.
func (s *Store) checkKey(ctx context.Context, org int, id int64, cur *Assessment, fw, qid string, zone int64) error {
	fws, err := s.Frameworks(ctx, org, id)
	if err != nil {
		return err
	}
	for _, f := range fws {
		if f.Key != fw {
			continue
		}
		if _, ok := f.Question(qid); !ok {
			return invalid("question %q is not in %s", qid, fw)
		}
		if !f.ZoneScoped {
			if zone != 0 {
				return invalid("%s is not answered per zone", fw)
			}
			return nil
		}
		for zi := range cur.Zones {
			z := &cur.Zones[zi]
			if z.ID == zone {
				return nil
			}
		}
		return invalid("zone %d is not a zone of this assessment", zone)
	}
	return invalid("framework %q is not in this assessment", fw)
}

// ---- dashboard ----------------------------------------------------------

// OrgOverview is one organization's assessments at a glance.
type OrgOverview struct {
	OrgID       int                 `json:"org_id"`
	Name        string              `json:"name"`
	Assessments int                 `json:"assessments"`
	InProgress  int                 `json:"in_progress"`
	Latest      *Assessment         `json:"latest,omitempty"`
	Trend       []TrendPoint        `json:"trend"`
	OpenActions int                 `json:"open_actions"`
	Overdue     int                 `json:"overdue_actions"`
	OpenGaps    int                 `json:"open_gaps"`
	HighGaps    int                 `json:"high_gaps"`
	ByFramework map[string]*float64 `json:"by_framework"`
}

// TrendPoint is a frozen assessment's compliance at its date.
type TrendPoint struct {
	ID         int64               `json:"id"`
	Number     string              `json:"number"`
	At         time.Time           `json:"at"`
	Compliance *float64            `json:"compliance"`
	Frameworks map[string]*float64 `json:"frameworks"`
}

// Dashboard summarizes the organizations given: assessments per customer,
// the trend of the frozen ones, open gaps (of the latest assessment) and
// open remediation actions.
func (s *Store) Dashboard(ctx context.Context, orgs []int) ([]OrgOverview, error) {
	out := []OrgOverview{}
	for _, org := range orgs {
		o := OrgOverview{OrgID: org, Trend: []TrendPoint{}}
		if err := s.DB.QueryRowContext(ctx, `SELECT name FROM organizations WHERE id = $1`, org).Scan(&o.Name); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			return nil, err
		}
		list, err := s.List(ctx, org, ListFilter{Limit: 500}, &Actor{})
		if err != nil {
			return nil, err
		}
		o.Assessments = len(list)
		for i := len(list) - 1; i >= 0; i-- {
			x := &list[i]
			if x.Status != StatusFrozen {
				o.InProgress++
				continue
			}
			at := x.CreatedAt
			if x.FrozenAt != nil {
				at = *x.FrozenAt
			}
			o.Trend = append(o.Trend, TrendPoint{ID: x.ID, Number: x.Number, At: at, Compliance: x.Summary.Compliance, Frameworks: x.Summary.Frameworks})
		}
		sort.Slice(o.Trend, func(i, j int) bool { return o.Trend[i].At.Before(o.Trend[j].At) })
		if len(list) > 0 {
			latest := list[0]
			o.Latest = &latest
			o.OpenGaps, o.HighGaps, o.ByFramework = latest.Summary.Gaps, latest.Summary.HighGaps, latest.Summary.Frameworks
		}
		if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FILTER (WHERE status IN ('open','in_progress')),
			COUNT(*) FILTER (WHERE status IN ('open','in_progress') AND due_at < CURRENT_DATE) FROM remediation_actions
			WHERE org_id = $1 AND source <> 'incident'`, org).
			Scan(&o.OpenActions, &o.Overdue); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, nil
}

// EvidenceModules lists the modules, among those the frameworks' evidence
// links name, that are on for the organization. A key this build does not
// know is off: Enabled would answer true for it.
func (s *Store) EvidenceModules(ctx context.Context, org int, fws []*Framework) []string {
	on := map[string]bool{}
	out := []string{}
	for _, f := range fws {
		for i := range f.Questions {
			for _, e := range f.Questions[i].OpenEdgeEvidence {
				if _, seen := on[e.Module]; seen || e.Module == "" {
					continue
				}
				on[e.Module] = modules.Valid(e.Module) && modules.Enabled(ctx, s.DB, org, e.Module)
				if on[e.Module] {
					out = append(out, e.Module)
				}
			}
		}
	}
	return out
}
