package fdd

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/calc"
)

// Store reads and writes the FDD tables and the automation rules the units'
// rules become. Every method takes the organization; every query is scoped
// by it.
type Store struct {
	DB *sql.DB
	// Reload asks the rules engine to read the rules again (core-api wires
	// it to calc.ReloadTopic); nil in tests.
	Reload func()
	// Current is a tag's live value (core-api: Redis), for the metered
	// power of a unit; nil leaves the nominal power.
	Current func(tagID int) (float64, bool)
}

// Errors of the store.
var (
	ErrNotFound = errors.New("not found")
)

// ValidationError is a request the store refuses (400).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...interface{}) error {
	return &ValidationError{Msg: fmt.Sprintf(format, a...)}
}

// IsValidation says whether err is a refused request.
func IsValidation(err error) bool {
	var v *ValidationError
	return errors.As(err, &v)
}

// RuleTemplatePrefix marks the automation rules the FDD module owns:
// "fdd:{equipment id}:{rule key}". The rules API refuses to change them.
const RuleTemplatePrefix = "fdd:"

// ---- settings ---------------------------------------------------------------

// Settings are an organization's FDD settings.
type Settings struct {
	PriceEURKWh     float64 `json:"price_eur_kwh"`
	Currency        string  `json:"currency"`
	LearningEnabled bool    `json:"learning_enabled"`
	LearningDays    int     `json:"learning_days"`
}

// DefaultSettings are the settings of an organization that saved none.
func DefaultSettings() Settings {
	return Settings{PriceEURKWh: 0.20, Currency: "EUR", LearningEnabled: true, LearningDays: 14}
}

// GetSettings reads the settings.
func (st *Store) GetSettings(ctx context.Context, org int) (Settings, error) {
	s := DefaultSettings()
	err := st.DB.QueryRowContext(ctx, `SELECT price_eur_kwh, currency, learning_enabled, learning_days FROM fdd_settings WHERE org_id = $1`, org).
		Scan(&s.PriceEURKWh, &s.Currency, &s.LearningEnabled, &s.LearningDays)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	return s, err
}

// PutSettings saves the settings.
func (st *Store) PutSettings(ctx context.Context, org int, s Settings) error {
	if s.PriceEURKWh < 0 || s.PriceEURKWh > 100 || math.IsNaN(s.PriceEURKWh) {
		return invalid("price_eur_kwh is 0 to 100")
	}
	if s.LearningDays < 1 || s.LearningDays > 90 {
		return invalid("learning_days is 1 to 90")
	}
	if s.Currency == "" {
		s.Currency = "EUR"
	}
	if len(s.Currency) > 8 {
		return invalid("currency is at most 8 characters")
	}
	_, err := st.DB.ExecContext(ctx, `
		INSERT INTO fdd_settings (org_id, price_eur_kwh, currency, learning_enabled, learning_days, updated_at)
		VALUES ($1, $2, $3, $4, $5, now())
		ON CONFLICT (org_id) DO UPDATE SET price_eur_kwh = $2, currency = $3, learning_enabled = $4, learning_days = $5, updated_at = now()`,
		org, s.PriceEURKWh, s.Currency, s.LearningEnabled, s.LearningDays)
	return err
}

// ---- equipment --------------------------------------------------------------

// Equipment is a unit the rules watch.
type Equipment struct {
	ID        int                `json:"id"`
	OrgID     int                `json:"org_id"`
	Name      string             `json:"name"`
	Template  string             `json:"template"`
	SiteID    *int               `json:"site_id"`
	AssetID   *int               `json:"asset_id"`
	Roles     map[string]int     `json:"roles"`
	Params    map[string]float64 `json:"params"`
	NominalKW float64            `json:"nominal_kw"`
	FanKW     float64            `json:"fan_kw"`
	MeterID   *int               `json:"meter_id"`
	Learning  bool               `json:"learning"`
	Enabled   bool               `json:"enabled"`
	Model     *Model             `json:"model,omitempty"`
	ModelAt   *time.Time         `json:"model_at,omitempty"`
	Rules     []RuleInstance     `json:"rules,omitempty"`
	// Faults is the number of active faults and their hourly cost.
	ActiveFaults int     `json:"active_faults"`
	CostPerHour  float64 `json:"cost_per_hour"`
}

// RuleInstance is a library rule on one unit.
type RuleInstance struct {
	ID          int                `json:"id"`
	EquipmentID int                `json:"equipment_id"`
	Key         string             `json:"rule_key"`
	NameIt      string             `json:"name_it"`
	NameEn      string             `json:"name_en"`
	Enabled     bool               `json:"enabled"`
	Severity    string             `json:"severity"`
	ForS        int                `json:"for_s"`
	Params      map[string]float64 `json:"params"`
	// Status: "ok" (running in the rules engine), "missing: role, …",
	// "disabled".
	Status           string `json:"status"`
	Condition        string `json:"condition,omitempty"`
	AutomationRuleID *int   `json:"automation_rule_id,omitempty"`
	// State is where the rule stands in the engine (inactive, pending,
	// active, cleared).
	State string `json:"state,omitempty"`
}

const equipmentCols = `e.id, e.org_id, e.name, e.template, e.site_id, e.asset_id, e.roles, e.params, e.nominal_kw, e.fan_kw,
	e.meter_id, e.learning, e.enabled, e.model, e.model_at`

func scanEquipment(sc interface{ Scan(...interface{}) error }) (Equipment, error) {
	var e Equipment
	var roles, params, model []byte
	var site, asset, meter sql.NullInt64
	var modelAt sql.NullTime
	if err := sc.Scan(&e.ID, &e.OrgID, &e.Name, &e.Template, &site, &asset, &roles, &params, &e.NominalKW, &e.FanKW,
		&meter, &e.Learning, &e.Enabled, &model, &modelAt); err != nil {
		return e, err
	}
	e.SiteID, e.AssetID, e.MeterID = intPtr(site), intPtr(asset), intPtr(meter)
	_ = json.Unmarshal(roles, &e.Roles)
	_ = json.Unmarshal(params, &e.Params)
	if len(model) > 0 {
		var m Model
		if json.Unmarshal(model, &m) == nil && len(m.Coef) > 0 {
			e.Model = &m
		}
	}
	if modelAt.Valid {
		t := modelAt.Time
		e.ModelAt = &t
	}
	if e.Roles == nil {
		e.Roles = map[string]int{}
	}
	if e.Params == nil {
		e.Params = map[string]float64{}
	}
	return e, nil
}

func intPtr(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	i := int(v.Int64)
	return &i
}

// ListEquipment lists the organization's units with their active faults.
func (st *Store) ListEquipment(ctx context.Context, org int) ([]Equipment, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT `+equipmentCols+`,
		(SELECT count(*) FROM fdd_faults f WHERE f.equipment_id = e.id AND f.status = 'active'),
		(SELECT COALESCE(sum(cost_per_hour), 0) FROM fdd_faults f WHERE f.equipment_id = e.id AND f.status = 'active')
		FROM fdd_equipment e WHERE e.org_id = $1 ORDER BY e.name`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Equipment{}
	for rows.Next() {
		var e Equipment
		var n int
		var cost float64
		scan := func(dest ...interface{}) error {
			return rows.Scan(append(dest, &n, &cost)...)
		}
		if e, err = scanEquipment(scanFunc(scan)); err != nil {
			return nil, err
		}
		e.ActiveFaults, e.CostPerHour = n, round(cost, 2)
		e.Model = nil
		out = append(out, e)
	}
	return out, rows.Err()
}

type scanFunc func(dest ...interface{}) error

func (f scanFunc) Scan(dest ...interface{}) error { return f(dest...) }

// GetEquipment reads one unit with its rules.
func (st *Store) GetEquipment(ctx context.Context, org, id int) (*Equipment, error) {
	e, err := scanEquipment(st.DB.QueryRowContext(ctx, `SELECT `+equipmentCols+` FROM fdd_equipment e WHERE e.id = $1 AND e.org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if e.Rules, err = st.ruleInstances(ctx, org, id); err != nil {
		return nil, err
	}
	return &e, nil
}

func (st *Store) ruleInstances(ctx context.Context, org, equipmentID int) ([]RuleInstance, error) {
	rows, err := st.DB.QueryContext(ctx, `
		SELECT r.id, r.equipment_id, r.rule_key, r.enabled, r.severity, r.for_s, r.params, r.status, r.automation_rule_id,
			COALESCE(a.condition, ''), COALESCE(s.state, '')
		FROM fdd_rules r
		LEFT JOIN automation_rules a ON a.id = r.automation_rule_id AND a.org_id = r.org_id
		LEFT JOIN rule_state s ON s.rule_id = a.id
		WHERE r.org_id = $1 AND r.equipment_id = $2 ORDER BY r.id`, org, equipmentID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []RuleInstance{}
	for rows.Next() {
		var ri RuleInstance
		var params []byte
		var auto sql.NullInt64
		if err := rows.Scan(&ri.ID, &ri.EquipmentID, &ri.Key, &ri.Enabled, &ri.Severity, &ri.ForS, &params, &ri.Status, &auto,
			&ri.Condition, &ri.State); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(params, &ri.Params)
		ri.AutomationRuleID = intPtr(auto)
		if r, ok := RuleByKey(ri.Key); ok {
			ri.NameIt, ri.NameEn = r.NameIt, r.NameEn
		}
		out = append(out, ri)
	}
	return out, rows.Err()
}

// EquipmentInput is a unit as created or changed.
type EquipmentInput struct {
	Name      string             `json:"name"`
	Template  string             `json:"template"`
	SiteID    *int               `json:"site_id"`
	AssetID   *int               `json:"asset_id"`
	Roles     map[string]int     `json:"roles"`
	Params    map[string]float64 `json:"params"`
	NominalKW float64            `json:"nominal_kw"`
	FanKW     float64            `json:"fan_kw"`
	MeterID   *int               `json:"meter_id"`
	Learning  *bool              `json:"learning"`
	Enabled   *bool              `json:"enabled"`
	// Rules optionally sets rules' enabled, severity, for_s and params by key.
	Rules map[string]RuleSettings `json:"rules"`
}

// RuleSettings change one rule of a unit.
type RuleSettings struct {
	Enabled  *bool              `json:"enabled"`
	Severity string             `json:"severity"`
	ForS     *int               `json:"for_s"`
	Params   map[string]float64 `json:"params"`
}

func (in *EquipmentInput) validate() error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 120 {
		return invalid("a unit needs a name of 1 to 120 characters")
	}
	t, ok := Template(in.Template)
	if !ok {
		return invalid("unknown template %q (%s)", in.Template, strings.Join(TemplateIDs, ", "))
	}
	known := map[string]bool{}
	for _, r := range t.Roles {
		known[r.ID] = true
	}
	for role, id := range in.Roles {
		if !known[role] {
			return invalid("the %s template has no role %q", in.Template, role)
		}
		if id <= 0 {
			delete(in.Roles, role)
		}
	}
	for _, v := range []float64{in.NominalKW, in.FanKW} {
		if v < 0 || v > 1e5 || math.IsNaN(v) {
			return invalid("nominal_kw and fan_kw are 0 to 100000")
		}
	}
	for k, v := range in.Params {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return invalid("parameter %s is not a number", k)
		}
	}
	for key, rs := range in.Rules {
		r, ok := RuleByKey(key)
		if !ok || !r.AppliesTo(in.Template) {
			return invalid("rule %q is not a rule of the %s template", key, in.Template)
		}
		if err := rs.validate(&r); err != nil {
			return err
		}
	}
	return nil
}

func (rs *RuleSettings) validate(r *Rule) error {
	if rs.Severity != "" && !calc.Severities[rs.Severity] {
		return invalid("unknown severity %q", rs.Severity)
	}
	if rs.ForS != nil && (*rs.ForS < 0 || int64(*rs.ForS) > int64(calc.MaxRuleFor.Seconds())) {
		return invalid("for_s of %s is 0 to %d", r.Key, int64(calc.MaxRuleFor.Seconds()))
	}
	known := r.Defaults()
	for k, v := range rs.Params {
		if _, ok := known[k]; !ok {
			return invalid("rule %s has no parameter %q", r.Key, k)
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return invalid("parameter %s of %s is not a number", k, r.Key)
		}
		if strings.HasSuffix(k, "_s") && (v < 1 || v > 86400) {
			return invalid("window %s of %s is 1 to 86400 seconds", k, r.Key)
		}
	}
	return nil
}

// checkRefs checks that the tags, site, machine and meter are the
// organization's.
func (st *Store) checkRefs(ctx context.Context, org int, in *EquipmentInput) error {
	ids := []int64{}
	for _, id := range in.Roles {
		ids = append(ids, int64(id))
	}
	if len(ids) > 0 {
		var n int
		if err := st.DB.QueryRowContext(ctx, `SELECT count(DISTINCT t.id) FROM tags t JOIN gateways g ON g.id = t.gateway_id
			JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE s.org_id = $1 AND t.id = ANY($2)`,
			org, pq.Array(ids)).Scan(&n); err != nil {
			return err
		}
		distinct := map[int64]bool{}
		for _, id := range ids {
			distinct[id] = true
		}
		if n != len(distinct) {
			return invalid("a bound tag is not a tag of this organization")
		}
	}
	checks := []struct {
		id    *int
		query string
		what  string
	}{
		{in.SiteID, `SELECT 1 FROM sites WHERE id = $1 AND org_id = $2`, "site"},
		{in.AssetID, `SELECT 1 FROM assets WHERE id = $1 AND org_id = $2`, "machine"},
		{in.MeterID, `SELECT 1 FROM energy_meters WHERE id = $1 AND org_id = $2`, "energy meter"},
	}
	for _, c := range checks {
		if c.id == nil || *c.id <= 0 {
			continue
		}
		var one int
		if err := st.DB.QueryRowContext(ctx, c.query, *c.id, org).Scan(&one); err != nil {
			return invalid("%s %d is not one of this organization's", c.what, *c.id)
		}
	}
	return nil
}

// siteOfTags is the site of the unit's first bound tag.
func (st *Store) siteOfTags(ctx context.Context, org int, roles map[string]int) *int {
	for _, id := range sortedIDs(roles) {
		var site int
		if st.DB.QueryRowContext(ctx, `SELECT s.id FROM tags t JOIN gateways g ON g.id = t.gateway_id
			JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE t.id = $1 AND s.org_id = $2`, id, org).Scan(&site) == nil {
			return &site
		}
	}
	return nil
}

func sortedIDs(roles map[string]int) []int {
	out := make([]int, 0, len(roles))
	for _, id := range roles {
		out = append(out, id)
	}
	sort.Ints(out)
	return out
}

func nullInt(p *int) interface{} {
	if p == nil || *p <= 0 {
		return nil
	}
	return *p
}

// SaveEquipment creates (id 0) or replaces a unit, then writes its rules
// into the rules engine.
func (st *Store) SaveEquipment(ctx context.Context, org, id int, in *EquipmentInput) (*Equipment, error) {
	if in.Roles == nil {
		in.Roles = map[string]int{}
	}
	if in.Params == nil {
		in.Params = map[string]float64{}
	}
	if err := in.validate(); err != nil {
		return nil, err
	}
	if err := st.checkRefs(ctx, org, in); err != nil {
		return nil, err
	}
	if in.SiteID == nil {
		in.SiteID = st.siteOfTags(ctx, org, in.Roles)
	}
	roles, _ := json.Marshal(in.Roles)
	params, _ := json.Marshal(in.Params)
	learning := in.Learning == nil || *in.Learning
	enabled := in.Enabled == nil || *in.Enabled
	var err error
	if id == 0 {
		err = st.DB.QueryRowContext(ctx, `
			INSERT INTO fdd_equipment (org_id, name, template, site_id, asset_id, roles, params, nominal_kw, fan_kw, meter_id, learning, enabled)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) RETURNING id`,
			org, in.Name, in.Template, nullInt(in.SiteID), nullInt(in.AssetID), roles, params, in.NominalKW, in.FanKW,
			nullInt(in.MeterID), learning, enabled).Scan(&id)
	} else {
		var res sql.Result
		res, err = st.DB.ExecContext(ctx, `
			UPDATE fdd_equipment SET name = $3, template = $4, site_id = $5, asset_id = $6, roles = $7, params = $8,
				nominal_kw = $9, fan_kw = $10, meter_id = $11, learning = $12, enabled = $13, updated_at = now(),
				model = CASE WHEN template = $4 AND roles = $7 THEN model END
			WHERE id = $1 AND org_id = $2`,
			id, org, in.Name, in.Template, nullInt(in.SiteID), nullInt(in.AssetID), roles, params, in.NominalKW, in.FanKW,
			nullInt(in.MeterID), learning, enabled)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return nil, ErrNotFound
			}
		}
	}
	if err != nil {
		if pe, ok := err.(*pq.Error); ok && pe.Code == "23505" {
			return nil, invalid("a unit named %q exists already", in.Name)
		}
		return nil, err
	}
	if err := st.syncRules(ctx, org, id, in.Rules); err != nil {
		return nil, err
	}
	return st.GetEquipment(ctx, org, id)
}

// UpdateRule changes one rule of a unit.
func (st *Store) UpdateRule(ctx context.Context, org, equipmentID int, key string, rs RuleSettings) (*Equipment, error) {
	e, err := st.GetEquipment(ctx, org, equipmentID)
	if err != nil {
		return nil, err
	}
	r, ok := RuleByKey(key)
	if !ok || !r.AppliesTo(e.Template) {
		return nil, invalid("rule %q is not a rule of the %s template", key, e.Template)
	}
	if err := rs.validate(&r); err != nil {
		return nil, err
	}
	if err := st.syncRules(ctx, org, equipmentID, map[string]RuleSettings{key: rs}); err != nil {
		return nil, err
	}
	return st.GetEquipment(ctx, org, equipmentID)
}

// DeleteEquipment deletes a unit, its rules in the engine, and clears the
// alarms its faults hold open (returned, for the fan-out).
func (st *Store) DeleteEquipment(ctx context.Context, org, id int) ([]Fault, error) {
	open, err := st.listFaults(ctx, org, ` AND f.equipment_id = $2 AND f.status = 'active'`, id)
	if err != nil {
		return nil, err
	}
	tx, err := st.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `DELETE FROM automation_rules WHERE org_id = $1 AND id IN
		(SELECT automation_rule_id FROM fdd_rules WHERE org_id = $1 AND equipment_id = $2 AND automation_rule_id IS NOT NULL)`, org, id); err != nil {
		return nil, err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM fdd_equipment WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	st.reload()
	return open, nil
}

func (st *Store) reload() {
	if st.Reload != nil {
		st.Reload()
	}
}

// syncRules makes the unit's rule instances and their automation rules
// match the library, the unit's bindings and the settings given.
func (st *Store) syncRules(ctx context.Context, org, equipmentID int, settings map[string]RuleSettings) error {
	e, err := scanEquipment(st.DB.QueryRowContext(ctx, `SELECT `+equipmentCols+` FROM fdd_equipment e WHERE e.id = $1 AND e.org_id = $2`, equipmentID, org))
	if err != nil {
		return err
	}
	existing, err := st.ruleInstances(ctx, org, equipmentID)
	if err != nil {
		return err
	}
	byKey := map[string]RuleInstance{}
	for i := range existing {
		byKey[existing[i].Key] = existing[i]
	}
	for i := range library {
		r := &library[i]
		if !r.AppliesTo(e.Template) {
			continue
		}
		ri, had := byKey[r.Key]
		delete(byKey, r.Key)
		if !had {
			ri = RuleInstance{Key: r.Key, Enabled: true, Severity: r.Severity, ForS: r.ForS, Params: map[string]float64{}}
		}
		if s, ok := settings[r.Key]; ok {
			if s.Enabled != nil {
				ri.Enabled = *s.Enabled
			}
			if s.Severity != "" {
				ri.Severity = s.Severity
			}
			if s.ForS != nil {
				ri.ForS = *s.ForS
			}
			if s.Params != nil {
				ri.Params = s.Params
			}
		}
		if err := st.syncRule(ctx, &e, r, &ri, had); err != nil {
			return err
		}
	}
	// Rules of another template (the unit's template changed).
	for k := range byKey {
		ri := byKey[k]
		if ri.AutomationRuleID != nil {
			_, _ = st.DB.ExecContext(ctx, `DELETE FROM automation_rules WHERE id = $1 AND org_id = $2`, *ri.AutomationRuleID, org)
		}
		_, _ = st.DB.ExecContext(ctx, `DELETE FROM fdd_rules WHERE id = $1 AND org_id = $2`, ri.ID, org)
	}
	st.reload()
	return nil
}

// syncRule writes one rule instance and its automation rule.
func (st *Store) syncRule(ctx context.Context, e *Equipment, r *Rule, ri *RuleInstance, had bool) error {
	params := map[string]float64{}
	for k, v := range e.Params {
		params[k] = v
	}
	for k, v := range ri.Params {
		params[k] = v
	}
	cond, missing := Build(r, e.Template, e.Roles, params)
	status := "ok"
	switch {
	case len(missing) > 0:
		status = "missing: " + strings.Join(missing, ", ")
	case !ri.Enabled || !e.Enabled:
		status = "disabled"
	}
	if cond != "" {
		if _, err := Compile(cond, e.Roles); err != nil {
			status = "invalid: " + err.Error()
			cond = ""
		}
	}
	auto := ri.AutomationRuleID
	if status == "ok" {
		id, err := st.writeAutomationRule(ctx, e, r, ri, cond, auto)
		if err != nil {
			return err
		}
		auto = &id
	} else if auto != nil {
		_, _ = st.DB.ExecContext(ctx, `DELETE FROM automation_rules WHERE id = $1 AND org_id = $2`, *auto, e.OrgID)
		auto = nil
	}
	p, _ := json.Marshal(ri.Params)
	if had {
		_, err := st.DB.ExecContext(ctx, `UPDATE fdd_rules SET enabled = $3, severity = $4, for_s = $5, params = $6,
			automation_rule_id = $7, status = $8, updated_at = now() WHERE id = $1 AND org_id = $2`,
			ri.ID, e.OrgID, ri.Enabled, ri.Severity, ri.ForS, p, nullInt(auto), status)
		return err
	}
	_, err := st.DB.ExecContext(ctx, `INSERT INTO fdd_rules (org_id, equipment_id, rule_key, enabled, severity, for_s, params, automation_rule_id, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (equipment_id, rule_key) DO UPDATE SET enabled = $4, severity = $5, for_s = $6, params = $7,
			automation_rule_id = $8, status = $9, updated_at = now()`,
		e.OrgID, e.ID, r.Key, ri.Enabled, ri.Severity, ri.ForS, p, nullInt(auto), status)
	return err
}

// writeAutomationRule inserts or replaces the automation rule of a rule
// instance: the condition, its bindings and inputs, the persistence, one
// action of type fdd.
func (st *Store) writeAutomationRule(ctx context.Context, e *Equipment, r *Rule, ri *RuleInstance, cond string, id *int) (int, error) {
	prog, err := Compile(cond, e.Roles)
	if err != nil {
		return 0, err
	}
	bindings, _ := json.Marshal(prog.Bindings)
	inputs := make([]int64, 0, len(prog.Inputs))
	for _, in := range prog.Inputs {
		inputs = append(inputs, int64(in))
	}
	timing := Timing(ri.ForS)
	actions, _ := json.Marshal([]calc.Action{{Type: calc.ActionFDD}})
	name := truncate(fmt.Sprintf("FDD · %s · %s", e.Name, r.NameIt), 200)
	tmpl := fmt.Sprintf("%s%d:%s", RuleTemplatePrefix, e.ID, r.Key)
	desc := truncate(r.DescIt, 2000)
	if id != nil {
		res, uerr := st.DB.ExecContext(ctx, `
			UPDATE automation_rules SET name = $3, description = $4, condition = $5, clear_condition = '', inputs = $6, bindings = $7,
				for_ms = $8, clear_for_ms = $9, throttle_ms = 0, severity = $10, actions = $11, enabled = TRUE, template = $12,
				updated_at = now()
			WHERE id = $1 AND org_id = $2`, *id, e.OrgID, name, desc, cond, pq.Array(inputs), bindings, timing.For, timing.ClearFor,
			ri.Severity, actions, tmpl)
		if uerr != nil {
			return 0, uerr
		}
		if n, _ := res.RowsAffected(); n == 1 {
			return *id, nil
		}
	}
	var newID int
	err = st.DB.QueryRowContext(ctx, `
		INSERT INTO automation_rules (org_id, name, description, condition, clear_condition, inputs, bindings, for_ms,
			clear_for_ms, throttle_ms, severity, actions, enabled, template)
		VALUES ($1, $2, $3, $4, '', $5, $6, $7, $8, 0, $9, $10, TRUE, $11) RETURNING id`,
		e.OrgID, name, desc, cond, pq.Array(inputs), bindings, timing.For, timing.ClearFor, ri.Severity, actions, tmpl).Scan(&newID)
	return newID, err
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	for len(string(r)) > n {
		r = r[:len(r)-1]
	}
	return string(r)
}
