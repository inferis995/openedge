package labor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/mesroles"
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

// Settings are an organization's choices for labor time.
type Settings struct {
	SplitRule string `json:"split_rule"`
	// ShiftEndStop: an entry still open at the end of its shift is stopped
	// there; WarnBeforeMin warns its operator that long before.
	ShiftEndStop  bool `json:"shift_end_stop"`
	WarnBeforeMin int  `json:"warn_before_min"`
	// MaxOpenHours stops an entry open that long (no shift, or overtime).
	MaxOpenHours float64 `json:"max_open_hours"`
	// DefaultRate is the hourly rate of an operator without one or a role
	// with one.
	DefaultRate float64 `json:"default_rate"`
	Currency    string  `json:"currency"`
	// DefaultCrew: how many operators an operation's standard counts on.
	DefaultCrew float64 `json:"default_crew"`
	// AllowKiosk: a shared panel clocks an operator in and out by badge.
	AllowKiosk bool `json:"allow_kiosk"`
	// PostToWorkOrders: the time clocked on a maintenance work order is
	// added to its labor (CMMS).
	PostToWorkOrders bool `json:"post_to_work_orders"`
}

// DefaultSettings are an organization's settings until it changes them.
func DefaultSettings() Settings {
	return Settings{SplitRule: RuleSplit, ShiftEndStop: true, WarnBeforeMin: 10, MaxOpenHours: 12, Currency: "EUR",
		DefaultCrew: 1, AllowKiosk: true, PostToWorkOrders: true}
}

// Validate checks the settings.
func (s *Settings) Validate() error {
	if s.SplitRule != RuleFull && s.SplitRule != RuleSplit && s.SplitRule != RuleExclusive {
		return invalid("split_rule: full, split or exclusive")
	}
	if s.WarnBeforeMin < 0 || s.WarnBeforeMin > 120 {
		return invalid("warn_before_min: 0 to 120")
	}
	if s.MaxOpenHours < 1 || s.MaxOpenHours > 24 {
		return invalid("max_open_hours: 1 to 24")
	}
	if s.DefaultRate < 0 || s.DefaultRate > 10000 || s.DefaultCrew <= 0 || s.DefaultCrew > 50 {
		return invalid("default_rate: 0 to 10000; default_crew: more than 0, at most 50")
	}
	s.Currency = strings.ToUpper(strings.TrimSpace(s.Currency))
	if len(s.Currency) != 3 {
		return invalid("currency: a three-letter code")
	}
	return nil
}

// Hooks are what the store tells the rest of core-api.
type Hooks struct {
	// Changed: an entry was clocked in, out, stopped automatically or
	// corrected (the namespace).
	Changed func(org int, e *Entry, event string)
	// Closed: an entry was closed with its credited time (the CMMS adds
	// the hours of a work order).
	Closed func(ctx context.Context, org int, e *Entry, st *Settings)
	// Notify reaches an operator's phone (the shift end warning).
	Notify func(ctx context.Context, org int, userIDs []int, subject, body, link string)
}

// Store reads and writes the labor tables. Every method is scoped to one
// organization.
type Store struct {
	DB    *sql.DB
	Hooks Hooks
	Now   func() time.Time
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// GetSettings reads an organization's settings (the defaults when none).
func (s *Store) GetSettings(ctx context.Context, org int) (Settings, error) {
	st := DefaultSettings()
	var raw []byte
	err := s.DB.QueryRowContext(ctx, `SELECT settings FROM labor_settings WHERE org_id = $1`, org).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	_ = json.Unmarshal(raw, &st)
	return st, nil
}

// PutSettings stores an organization's settings.
func (s *Store) PutSettings(ctx context.Context, org int, st *Settings) error {
	if err := st.Validate(); err != nil {
		return err
	}
	raw, _ := json.Marshal(st)
	_, err := s.DB.ExecContext(ctx, `INSERT INTO labor_settings (org_id, settings) VALUES ($1, $2)
		ON CONFLICT (org_id) DO UPDATE SET settings = EXCLUDED.settings, updated_at = NOW()`, org, raw)
	return err
}

var keyRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

// ---- activities -------------------------------------------------------------

// Activity is what an operator clocks on.
type Activity struct {
	ID   int    `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
	// Kind: direct (production), setup (an operation's setup), indirect.
	Kind string `json:"kind"`
	// Target: what the activity is clocked on (operation, order,
	// work_order) or nothing.
	Target   string `json:"target"`
	Active   bool   `json:"active"`
	Position int    `json:"position"`
}

// defaultActivities are every organization's to begin with.
var defaultActivities = []Activity{
	{Code: "production", Name: "Produzione", Kind: "direct", Target: "operation"},
	{Code: "setup", Name: "Attrezzaggio", Kind: "setup", Target: "operation"},
	{Code: "rework", Name: "Rilavorazione", Kind: "direct", Target: "order"},
	{Code: "cleaning", Name: "Pulizia", Kind: "indirect", Target: "none"},
	{Code: "training", Name: "Formazione", Kind: "indirect", Target: "none"},
	{Code: "waiting", Name: "Attesa (materiale, istruzioni)", Kind: "indirect", Target: "none"},
	{Code: "maintenance", Name: "Manutenzione", Kind: "indirect", Target: "work_order"},
}

// ensureActivities gives an organization the default activities once.
func (s *Store) ensureActivities(ctx context.Context, org int) error {
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM labor_activities WHERE org_id = $1`, org).Scan(&n); err != nil || n > 0 {
		return err
	}
	for i, a := range defaultActivities {
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO labor_activities (org_id, code, name, kind, target, position) VALUES ($1,$2,$3,$4,$5,$6)
			ON CONFLICT (org_id, code) DO NOTHING`, org, a.Code, a.Name, a.Kind, a.Target, i*10); err != nil {
			return err
		}
	}
	return nil
}

// ListActivities lists the activities (the inactive ones too with all).
func (s *Store) ListActivities(ctx context.Context, org int, all bool) ([]Activity, error) {
	if err := s.ensureActivities(ctx, org); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, code, name, kind, target, active, position FROM labor_activities
		WHERE org_id = $1 AND ($2 OR active) ORDER BY position, code`, org, all)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Activity{}
	for rows.Next() {
		var a Activity
		if err := rows.Scan(&a.ID, &a.Code, &a.Name, &a.Kind, &a.Target, &a.Active, &a.Position); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// activity reads one activity by id or code.
func (s *Store) activity(ctx context.Context, org, id int, code string) (*Activity, error) {
	if err := s.ensureActivities(ctx, org); err != nil {
		return nil, err
	}
	var a Activity
	err := s.DB.QueryRowContext(ctx, `SELECT id, code, name, kind, target, active, position FROM labor_activities
		WHERE org_id = $1 AND (id = $2 OR ($2 = 0 AND code = $3))`, org, id, code).
		Scan(&a.ID, &a.Code, &a.Name, &a.Kind, &a.Target, &a.Active, &a.Position)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, invalid("activity %q is not an activity of this organization", firstNonEmpty(code, fmt.Sprint(id)))
	}
	return &a, err
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if x != "" && x != "0" {
			return x
		}
	}
	return ""
}

// SaveActivity creates (id 0) or changes an activity.
func (s *Store) SaveActivity(ctx context.Context, org, id int, a *Activity) (*Activity, error) {
	a.Code, a.Name = strings.TrimSpace(a.Code), strings.TrimSpace(a.Name)
	if !keyRe.MatchString(a.Code) {
		return nil, invalid("code: lowercase letters, digits and _, starting with a letter (at most 40)")
	}
	if a.Name == "" || len(a.Name) > 80 {
		return nil, invalid("name: 1 to 80 characters")
	}
	if a.Kind != "direct" && a.Kind != "setup" && a.Kind != "indirect" {
		return nil, invalid("kind: direct, setup or indirect")
	}
	if a.Target == "" {
		a.Target = "none"
	}
	if a.Target != "operation" && a.Target != "order" && a.Target != "work_order" && a.Target != "none" {
		return nil, invalid("target: operation, order, work_order or none")
	}
	var err error
	if id == 0 {
		a.Active = true
		err = s.DB.QueryRowContext(ctx, `INSERT INTO labor_activities (org_id, code, name, kind, target, position, active)
			VALUES ($1,$2,$3,$4,$5,$6,true) RETURNING id`, org, a.Code, a.Name, a.Kind, a.Target, a.Position).Scan(&id)
	} else {
		var res sql.Result
		res, err = s.DB.ExecContext(ctx, `UPDATE labor_activities SET code=$3, name=$4, kind=$5, target=$6, position=$7, active=$8
			WHERE id = $1 AND org_id = $2`, id, org, a.Code, a.Name, a.Kind, a.Target, a.Position, a.Active)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return nil, ErrNotFound
			}
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return nil, invalid("an activity with code %q exists already", a.Code)
		}
		return nil, err
	}
	a.ID = id
	return a, nil
}

// DeleteActivity deletes an activity no entry uses; one in use is
// deactivated.
func (s *Store) DeleteActivity(ctx context.Context, org, id int) (bool, error) {
	var used bool
	if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM labor_entries WHERE activity_id = $1 AND org_id = $2)`, id, org).Scan(&used); err != nil {
		return false, err
	}
	q := `DELETE FROM labor_activities WHERE id = $1 AND org_id = $2`
	if used {
		q = `UPDATE labor_activities SET active = false WHERE id = $1 AND org_id = $2`
	}
	res, err := s.DB.ExecContext(ctx, q, id, org)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, ErrNotFound
	}
	return used, nil
}

// ---- roles and operators ----------------------------------------------------

// Role is a labor role with its hourly rate.
type Role struct {
	ID         int      `json:"id"`
	Key        string   `json:"key"`
	Name       string   `json:"name"`
	HourlyRate *float64 `json:"hourly_rate,omitempty"`
}

// ListRoles lists the roles; withRates: the rates (administrators only).
func (s *Store) ListRoles(ctx context.Context, org int, withRates bool) ([]Role, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, key, name, hourly_rate FROM labor_roles WHERE org_id = $1 ORDER BY name`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Role{}
	for rows.Next() {
		var r Role
		var rate float64
		if err := rows.Scan(&r.ID, &r.Key, &r.Name, &rate); err != nil {
			return nil, err
		}
		if withRates {
			r.HourlyRate = &rate
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SaveRole creates (id 0) or changes a role.
func (s *Store) SaveRole(ctx context.Context, org, id int, r *Role) (*Role, error) {
	r.Key, r.Name = strings.TrimSpace(r.Key), strings.TrimSpace(r.Name)
	if !keyRe.MatchString(r.Key) || r.Name == "" || len(r.Name) > 80 {
		return nil, invalid("key: lowercase letters, digits and _; name: 1 to 80 characters")
	}
	rate := 0.0
	if r.HourlyRate != nil {
		rate = *r.HourlyRate
	}
	if rate < 0 || rate > 10000 || math.IsNaN(rate) {
		return nil, invalid("hourly_rate: 0 to 10000")
	}
	var err error
	if id == 0 {
		err = s.DB.QueryRowContext(ctx, `INSERT INTO labor_roles (org_id, key, name, hourly_rate) VALUES ($1,$2,$3,$4) RETURNING id`,
			org, r.Key, r.Name, rate).Scan(&id)
	} else {
		var res sql.Result
		res, err = s.DB.ExecContext(ctx, `UPDATE labor_roles SET key=$3, name=$4, hourly_rate=$5 WHERE id = $1 AND org_id = $2`, id, org, r.Key, r.Name, rate)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return nil, ErrNotFound
			}
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return nil, invalid("a role with key %q exists already", r.Key)
		}
		return nil, err
	}
	r.ID, r.HourlyRate = id, &rate
	return r, nil
}

// DeleteRole deletes a role (its operators keep no role).
func (s *Store) DeleteRole(ctx context.Context, org, id int) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM labor_roles WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Operator is a person who clocks: a user of the organization or a badge.
type Operator struct {
	ID       int     `json:"id"`
	UserID   *int    `json:"user_id,omitempty"`
	Username string  `json:"username,omitempty"`
	Name     string  `json:"name"`
	Badge    *string `json:"badge,omitempty"`
	RoleID   *int    `json:"role_id,omitempty"`
	Role     string  `json:"role,omitempty"`
	AreaID   *int    `json:"area_id,omitempty"`
	Area     string  `json:"area,omitempty"`
	// HourlyRate is the operator's own rate; Rate the one that applies
	// (own, the role's, the default). Administrators only.
	HourlyRate *float64 `json:"hourly_rate,omitempty"`
	Rate       *float64 `json:"rate,omitempty"`
	Active     bool     `json:"active"`
}

const opCols = `o.id, o.user_id, COALESCE(u.username, ''), o.name, o.badge, o.role_id, COALESCE(r.name, ''), o.area_id, COALESCE(a.name, ''),
	o.hourly_rate, COALESCE(o.hourly_rate, NULLIF(r.hourly_rate, 0)), o.active`

const opFrom = ` FROM labor_operators o LEFT JOIN users u ON u.id = o.user_id LEFT JOIN labor_roles r ON r.id = o.role_id
	LEFT JOIN areas a ON a.id = o.area_id`

func scanOperator(sc interface{ Scan(...interface{}) error }, def float64, withRates bool) (*Operator, error) {
	var o Operator
	var user, role, area sql.NullInt64
	var badge sql.NullString
	var own, rate sql.NullFloat64
	if err := sc.Scan(&o.ID, &user, &o.Username, &o.Name, &badge, &role, &o.Role, &area, &o.Area, &own, &rate, &o.Active); err != nil {
		return nil, err
	}
	if user.Valid {
		v := int(user.Int64)
		o.UserID = &v
	}
	if role.Valid {
		v := int(role.Int64)
		o.RoleID = &v
	}
	if area.Valid {
		v := int(area.Int64)
		o.AreaID = &v
	}
	if badge.Valid {
		v := badge.String
		o.Badge = &v
	}
	if withRates {
		if own.Valid {
			v := own.Float64
			o.HourlyRate = &v
		}
		r := def
		if rate.Valid {
			r = rate.Float64
		}
		o.Rate = &r
	}
	return &o, nil
}

// ListOperators lists the operators; withRates: their rates
// (administrators only).
func (s *Store) ListOperators(ctx context.Context, org int, withRates bool) ([]Operator, error) {
	st, err := s.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+opCols+opFrom+` WHERE o.org_id = $1 ORDER BY o.active DESC, o.name`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Operator{}
	for rows.Next() {
		o, err := scanOperator(rows, st.DefaultRate, withRates)
		if err != nil {
			return nil, err
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

// GetOperator reads one operator.
func (s *Store) GetOperator(ctx context.Context, org, id int, withRates bool) (*Operator, error) {
	st, err := s.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	o, err := scanOperator(s.DB.QueryRowContext(ctx, `SELECT `+opCols+opFrom+` WHERE o.org_id = $1 AND o.id = $2`, org, id), st.DefaultRate, withRates)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return o, err
}

// SaveOperator creates (id 0) or changes an operator.
//
//nolint:gocyclo // one check per field
func (s *Store) SaveOperator(ctx context.Context, org, id int, o *Operator) (*Operator, error) {
	o.Name = strings.TrimSpace(o.Name)
	if o.Badge != nil {
		b := strings.TrimSpace(*o.Badge)
		switch {
		case b == "":
			o.Badge = nil
		case len(b) > 64:
			return nil, invalid("badge: at most 64 characters")
		default:
			o.Badge = &b
		}
	}
	if o.UserID != nil {
		var name string
		if err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(full_name, ''), username) FROM users WHERE id = $1 AND org_id = $2`,
			*o.UserID, org).Scan(&name); err != nil {
			return nil, invalid("user %d is not a user of this organization", *o.UserID)
		}
		if o.Name == "" {
			o.Name = name
		}
	}
	if o.Name == "" || len(o.Name) > 120 {
		return nil, invalid("name: 1 to 120 characters")
	}
	if o.UserID == nil && o.Badge == nil {
		return nil, invalid("an operator is a user of the organization or has a badge")
	}
	if o.RoleID != nil {
		var ok bool
		if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM labor_roles WHERE id = $1 AND org_id = $2)`, *o.RoleID, org).Scan(&ok); err != nil || !ok {
			return nil, invalid("role %d is not a role of this organization", *o.RoleID)
		}
	}
	if o.AreaID != nil {
		var ok bool
		if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM areas a JOIN sites s ON s.id = a.site_id WHERE a.id = $1 AND s.org_id = $2)`,
			*o.AreaID, org).Scan(&ok); err != nil || !ok {
			return nil, invalid("area %d is not an area of this organization", *o.AreaID)
		}
	}
	if o.HourlyRate != nil && (*o.HourlyRate < 0 || *o.HourlyRate > 10000) {
		return nil, invalid("hourly_rate: 0 to 10000")
	}
	var err error
	if id == 0 {
		o.Active = true
		err = s.DB.QueryRowContext(ctx, `INSERT INTO labor_operators (org_id, user_id, name, badge, role_id, area_id, hourly_rate)
			VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`, org, o.UserID, o.Name, o.Badge, o.RoleID, o.AreaID, o.HourlyRate).Scan(&id)
	} else {
		var res sql.Result
		res, err = s.DB.ExecContext(ctx, `UPDATE labor_operators SET user_id=$3, name=$4, badge=$5, role_id=$6, area_id=$7, hourly_rate=$8, active=$9
			WHERE id = $1 AND org_id = $2`, id, org, o.UserID, o.Name, o.Badge, o.RoleID, o.AreaID, o.HourlyRate, o.Active)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return nil, ErrNotFound
			}
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return nil, invalid("the user or the badge belongs to another operator already")
		}
		return nil, err
	}
	return s.GetOperator(ctx, org, id, true)
}

// DeleteOperator deletes an operator without entries; one with entries is
// deactivated (their time is kept).
func (s *Store) DeleteOperator(ctx context.Context, org, id int) (bool, error) {
	var used bool
	if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM labor_entries WHERE operator_id = $1 AND org_id = $2)`, id, org).Scan(&used); err != nil {
		return false, err
	}
	q := `DELETE FROM labor_operators WHERE id = $1 AND org_id = $2`
	if used {
		q = `UPDATE labor_operators SET active = false WHERE id = $1 AND org_id = $2`
	}
	res, err := s.DB.ExecContext(ctx, q, id, org)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, ErrNotFound
	}
	return used, nil
}

// OperatorOfUser is a user's operator, made the first time they clock.
func (s *Store) OperatorOfUser(ctx context.Context, org, userID int, create bool) (*Operator, error) {
	var id int
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM labor_operators WHERE org_id = $1 AND user_id = $2`, org, userID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		if !create {
			return nil, ErrNotFound
		}
		var name string
		if err = s.DB.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(full_name, ''), username) FROM users WHERE id = $1 AND org_id = $2`,
			userID, org).Scan(&name); err != nil {
			return nil, invalid("only a user of the organization clocks")
		}
		err = s.DB.QueryRowContext(ctx, `INSERT INTO labor_operators (org_id, user_id, name) VALUES ($1,$2,$3)
			ON CONFLICT (org_id, user_id) WHERE user_id IS NOT NULL DO UPDATE SET name = labor_operators.name RETURNING id`,
			org, userID, name).Scan(&id)
	}
	if err != nil {
		return nil, err
	}
	return s.GetOperator(ctx, org, id, false)
}

// OperatorByBadge finds an operator by their badge.
func (s *Store) OperatorByBadge(ctx context.Context, org int, badge string) (*Operator, error) {
	var id int
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM labor_operators WHERE org_id = $1 AND badge = $2 AND active`, org, strings.TrimSpace(badge)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, invalid("badge %q is not an operator's badge", strings.TrimSpace(badge))
	}
	if err != nil {
		return nil, err
	}
	return s.GetOperator(ctx, org, id, false)
}

// Viewer is who reads labor entries, and so what they see.
type Viewer struct {
	UserID int
	Admin  bool
	// Supervisor is the supervisor's scope (areas, or the whole
	// organization).
	Supervisor mesroles.Scope
	// OperatorID is the viewer's own operator (0: none yet).
	OperatorID int
}

// SeesAll: the viewer sees every entry of the organization.
func (v *Viewer) SeesAll() bool { return v.Admin || v.Supervisor.All }

// CanCorrect: the viewer may correct an entry of this operator and area.
func (v *Viewer) CanCorrect(area *int) bool {
	return v.Admin || v.Supervisor.Covers(area)
}

// Sees: the viewer may read an entry.
func (v *Viewer) Sees(operator int, area *int) bool {
	return v.SeesAll() || (v.OperatorID > 0 && operator == v.OperatorID) || v.Supervisor.Covers(area)
}
