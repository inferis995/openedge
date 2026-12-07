package fdd

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Fault is a fault a rule (or the learning detector) raised on a unit.
type Fault struct {
	ID           int64      `json:"id"`
	OrgID        int        `json:"org_id"`
	EquipmentID  int        `json:"equipment_id"`
	Equipment    string     `json:"equipment"`
	Template     string     `json:"template"`
	AssetID      *int       `json:"asset_id,omitempty"`
	SiteID       *int       `json:"site_id,omitempty"`
	RuleKey      string     `json:"rule_key"`
	NameIt       string     `json:"name_it"`
	NameEn       string     `json:"name_en"`
	DescIt       string     `json:"description_it"`
	DescEn       string     `json:"description_en"`
	ActionIt     string     `json:"action_it"`
	ActionEn     string     `json:"action_en"`
	Source       string     `json:"source"`
	Severity     string     `json:"severity"`
	Status       string     `json:"status"`
	StartedAt    time.Time  `json:"started_at"`
	ClearedAt    *time.Time `json:"cleared_at,omitempty"`
	WasteKW      float64    `json:"waste_kw"`
	PriceEURKWh  float64    `json:"price_eur_kwh"`
	CostPerHour  float64    `json:"cost_per_hour"`
	Currency     string     `json:"currency"`
	PriceSource  string     `json:"price_source"`
	Confidence   *float64   `json:"confidence,omitempty"`
	Message      string     `json:"message"`
	Evidence     Evidence   `json:"evidence"`
	AlarmEventID *int       `json:"alarm_event_id,omitempty"`
	WorkOrderID  *int64     `json:"work_order_id,omitempty"`
	// CostSoFar is the cost per hour over the hours it has been (was)
	// active.
	CostSoFar float64 `json:"cost_so_far"`
	// HoursActive is how long it has been (was) active.
	HoursActive float64 `json:"hours_active"`
}

// Evidence is what a fault rests on: the tags the rule read and the time
// window to look at them in.
type Evidence struct {
	Tags      []EvidenceTag `json:"tags"`
	WindowS   int           `json:"window_s"`
	From      time.Time     `json:"from"`
	Condition string        `json:"condition,omitempty"`
	// Finding is the learning detector's (expected, actual, z, the
	// contributions).
	Finding *Finding `json:"finding,omitempty"`
}

// EvidenceTag is one tag of the evidence.
type EvidenceTag struct {
	TagID int    `json:"tag_id"`
	Role  string `json:"role"`
	Alias string `json:"alias"`
	Unit  string `json:"unit"`
}

// PrimaryTag is the tag a fault's alarm is filed under: the first tag of
// its evidence.
func (f *Fault) PrimaryTag() int {
	if len(f.Evidence.Tags) == 0 {
		return 0
	}
	return f.Evidence.Tags[0].TagID
}

// Name is the fault's name in a language.
func (f *Fault) Name(lang string) string {
	if lang == "en" {
		return f.NameEn
	}
	return f.NameIt
}

const faultCols = `f.id, f.org_id, f.equipment_id, e.name, e.template, e.asset_id, e.site_id, f.rule_key, f.source, f.severity, f.status,
	f.started_at, f.cleared_at, f.waste_kw, f.price_eur_kwh, f.cost_per_hour, f.currency, f.price_source, f.confidence,
	f.message, f.evidence, f.alarm_event_id, f.work_order_id`

func scanFault(sc interface{ Scan(...interface{}) error }) (Fault, error) {
	var f Fault
	var asset, site, alarm sql.NullInt64
	var wo sql.NullInt64
	var cleared sql.NullTime
	var conf sql.NullFloat64
	var ev []byte
	if err := sc.Scan(&f.ID, &f.OrgID, &f.EquipmentID, &f.Equipment, &f.Template, &asset, &site, &f.RuleKey, &f.Source, &f.Severity,
		&f.Status, &f.StartedAt, &cleared, &f.WasteKW, &f.PriceEURKWh, &f.CostPerHour, &f.Currency, &f.PriceSource, &conf,
		&f.Message, &ev, &alarm, &wo); err != nil {
		return f, err
	}
	f.AssetID, f.SiteID, f.AlarmEventID = intPtr(asset), intPtr(site), intPtr(alarm)
	if wo.Valid {
		f.WorkOrderID = &wo.Int64
	}
	if cleared.Valid {
		t := cleared.Time
		f.ClearedAt = &t
	}
	if conf.Valid {
		f.Confidence = &conf.Float64
	}
	_ = json.Unmarshal(ev, &f.Evidence)
	f.describe()
	end := time.Now()
	if f.ClearedAt != nil {
		end = *f.ClearedAt
	}
	f.HoursActive = round(end.Sub(f.StartedAt).Hours(), 3)
	f.CostSoFar = round(f.CostPerHour*f.HoursActive, 2)
	return f, nil
}

// describe fills the names, description and action from the library.
func (f *Fault) describe() {
	if f.RuleKey == LearnedRule {
		f.NameIt, f.NameEn = "Comportamento anomalo (appreso)", "Abnormal behavior (learned)"
		f.DescIt = "Il valore misurato si scosta da quello che il modello appreso dalla storia dell'apparecchio prevede."
		f.DescEn = "The measured value departs from what the model learned from the unit's history expects."
		f.ActionIt = "Confrontare le evidenze (valore atteso e contributi) e verificare sonda, valvole e serrande coinvolte."
		f.ActionEn = "Compare the evidence (expected value and contributions) and check the sensor, valves and dampers involved."
		return
	}
	if r, ok := RuleByKey(f.RuleKey); ok {
		f.NameIt, f.NameEn, f.DescIt, f.DescEn, f.ActionIt, f.ActionEn = r.NameIt, r.NameEn, r.DescIt, r.DescEn, r.ActionIt, r.ActionEn
	}
}

// FaultFilter narrows a list of faults.
type FaultFilter struct {
	Status      string
	EquipmentID int
	From, To    *time.Time
	Limit       int
}

// ListFaults lists faults: the active ones by cost (highest first), the
// others newest first.
func (st *Store) ListFaults(ctx context.Context, org int, f FaultFilter) ([]Fault, error) {
	where := ""
	args := []interface{}{}
	add := func(cond string, v interface{}) {
		args = append(args, v)
		where += fmt.Sprintf(cond, len(args)+1)
	}
	if f.Status != "" {
		add(" AND f.status = $%d", f.Status)
	}
	if f.EquipmentID > 0 {
		add(" AND f.equipment_id = $%d", f.EquipmentID)
	}
	if f.From != nil {
		add(" AND COALESCE(f.cleared_at, now()) >= $%d", *f.From)
	}
	if f.To != nil {
		add(" AND f.started_at < $%d", *f.To)
	}
	limit := f.Limit
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	where += fmt.Sprintf(" ORDER BY (f.status = 'active') DESC, CASE WHEN f.status = 'active' THEN f.cost_per_hour END DESC NULLS LAST, f.started_at DESC LIMIT %d", limit)
	return st.listFaults(ctx, org, where, args...)
}

func (st *Store) listFaults(ctx context.Context, org int, where string, args ...interface{}) ([]Fault, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT `+faultCols+` FROM fdd_faults f JOIN fdd_equipment e ON e.id = f.equipment_id
		WHERE f.org_id = $1`+where, append([]interface{}{org}, args...)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Fault{}
	for rows.Next() {
		f, err := scanFault(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// GetFault reads one fault.
func (st *Store) GetFault(ctx context.Context, org int, id int64) (*Fault, error) {
	f, err := scanFault(st.DB.QueryRowContext(ctx, `SELECT `+faultCols+` FROM fdd_faults f JOIN fdd_equipment e ON e.id = f.equipment_id
		WHERE f.org_id = $1 AND f.id = $2`, org, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// SetAlarm records the alarm a fault holds open.
func (st *Store) SetAlarm(ctx context.Context, org int, faultID int64, alarmID int) error {
	_, err := st.DB.ExecContext(ctx, `UPDATE fdd_faults SET alarm_event_id = $3 WHERE id = $2 AND org_id = $1`, org, faultID, alarmID)
	return err
}

// SetWorkOrder records the work order opened for a fault.
func (st *Store) SetWorkOrder(ctx context.Context, org int, faultID, woID int64) error {
	res, err := st.DB.ExecContext(ctx, `UPDATE fdd_faults SET work_order_id = $3 WHERE id = $2 AND org_id = $1`, org, faultID, woID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Transition is what a rule's change of state did to the faults.
type Transition struct {
	Fault *Fault
	// Action: "opened", "kept" (already active), "cleared", "none".
	Action string
}

// OnRuleTransition opens or clears the fault of the rule instance whose
// automation rule changed state (to "active" or "cleared").
func (st *Store) OnRuleTransition(ctx context.Context, org, automationRuleID int, to string, at time.Time) (Transition, error) {
	var equipmentID int
	var key, severity string
	var forS int
	err := st.DB.QueryRowContext(ctx, `SELECT equipment_id, rule_key, severity, for_s FROM fdd_rules
		WHERE org_id = $1 AND automation_rule_id = $2`, org, automationRuleID).Scan(&equipmentID, &key, &severity, &forS)
	if errors.Is(err, sql.ErrNoRows) {
		return Transition{Action: "none"}, ErrNotFound
	}
	if err != nil {
		return Transition{}, err
	}
	switch to {
	case "active":
		r, ok := RuleByKey(key)
		if !ok {
			return Transition{Action: "none"}, ErrNotFound
		}
		e, err := st.GetEquipment(ctx, org, equipmentID)
		if err != nil {
			return Transition{}, err
		}
		params := r.Defaults()
		for i := range e.Rules {
			if ri := &e.Rules[i]; ri.Key == key {
				for k, v := range ri.Params {
					params[k] = v
				}
			}
		}
		cond, _ := Build(&r, e.Template, e.Roles, params)
		ev := Evidence{Condition: cond, WindowS: int(params["window_s"])}
		start := at.Add(-time.Duration(forS) * time.Second)
		ev.From = start.Add(-time.Duration(ev.WindowS) * time.Second)
		ev.Tags = st.evidenceTags(ctx, org, r.Roles, EvidenceRoles(&r, e.Roles))
		msg := fmt.Sprintf("%s: %s", e.Name, r.NameIt)
		return st.open(ctx, e, key, "rule", severity, start, r.Waste, &ev, nil, msg)
	case "cleared":
		return st.clear(ctx, org, equipmentID, key, at)
	}
	return Transition{Action: "none"}, nil
}

// evidenceTags names the evidence's tags in the rule's role order.
func (st *Store) evidenceTags(ctx context.Context, org int, order []string, roles map[string]int) []EvidenceTag {
	var out []EvidenceTag
	seen := map[string]bool{}
	addRole := func(role string, id int) {
		if seen[role] {
			return
		}
		seen[role] = true
		et := EvidenceTag{TagID: id, Role: role}
		_ = st.DB.QueryRowContext(ctx, `SELECT t.alias, COALESCE(t.eu_unit, '') FROM tags t JOIN gateways g ON g.id = t.gateway_id
			JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE t.id = $1 AND s.org_id = $2`, id, org).
			Scan(&et.Alias, &et.Unit)
		out = append(out, et)
	}
	for _, spec := range order {
		for _, role := range strings.Split(spec, "|") {
			if id, ok := roles[role]; ok {
				addRole(role, id)
			}
		}
	}
	for role, id := range roles {
		addRole(role, id)
	}
	return out
}

// open inserts a fault unless one is already active for the unit and rule.
func (st *Store) open(ctx context.Context, e *Equipment, key, source, severity string, start time.Time, w Waste, ev *Evidence,
	confidence *float64, msg string) (Transition, error) {
	var existing int64
	if err := st.DB.QueryRowContext(ctx, `SELECT id FROM fdd_faults WHERE org_id = $1 AND equipment_id = $2 AND rule_key = $3 AND status = 'active'
		ORDER BY id DESC LIMIT 1`, e.OrgID, e.ID, key).Scan(&existing); err == nil {
		f, gerr := st.GetFault(ctx, e.OrgID, existing)
		return Transition{Fault: f, Action: "kept"}, gerr
	}
	settings, err := st.GetSettings(ctx, e.OrgID)
	if err != nil {
		return Transition{}, err
	}
	site := 0
	if e.SiteID != nil {
		site = *e.SiteID
	}
	price := PriceAt(ctx, st.DB, e.OrgID, site, time.Now(), settings)
	power := Power{NominalKW: e.NominalKW, FanKW: e.FanKW}
	if e.MeterID != nil {
		power.MeasuredKW = MeteredPower(ctx, st.DB, e.OrgID, *e.MeterID, st.Current)
	}
	cost := Estimate(w, power, price)
	evJSON, _ := json.Marshal(ev)
	var id int64
	if err = st.DB.QueryRowContext(ctx, `
		INSERT INTO fdd_faults (org_id, equipment_id, rule_key, source, severity, status, started_at, waste_kw, price_eur_kwh,
			cost_per_hour, currency, price_source, confidence, message, evidence)
		VALUES ($1, $2, $3, $4, $5, 'active', $6, $7, $8, $9, $10, $11, $12, $13, $14) RETURNING id`,
		e.OrgID, e.ID, key, source, severity, start, cost.WasteKW, price.EURPerKWh, cost.CostPerHour, price.Currency, price.Source,
		confidence, msg, evJSON).Scan(&id); err != nil {
		return Transition{}, err
	}
	f, err := st.GetFault(ctx, e.OrgID, id)
	return Transition{Fault: f, Action: "opened"}, err
}

// clear clears the unit's active fault of a rule.
func (st *Store) clear(ctx context.Context, org, equipmentID int, key string, at time.Time) (Transition, error) {
	var id int64
	err := st.DB.QueryRowContext(ctx, `UPDATE fdd_faults SET status = 'cleared', cleared_at = $4
		WHERE id = (SELECT id FROM fdd_faults WHERE org_id = $1 AND equipment_id = $2 AND rule_key = $3 AND status = 'active'
			ORDER BY id DESC LIMIT 1) RETURNING id`, org, equipmentID, key, at).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Transition{Action: "none"}, nil
	}
	if err != nil {
		return Transition{}, err
	}
	f, err := st.GetFault(ctx, org, id)
	return Transition{Fault: f, Action: "cleared"}, err
}

// OpenLearned opens (or keeps) the learning detector's fault on a unit.
func (st *Store) OpenLearned(ctx context.Context, e *Equipment, f Finding, at time.Time) (Transition, error) {
	tags := map[string]int{}
	if e.Model != nil {
		if id := e.Roles[e.Model.Target]; id > 0 {
			tags[e.Model.Target] = id
		}
		for _, in := range e.Model.Inputs {
			if id := e.Roles[in]; id > 0 {
				tags[in] = id
			}
		}
	}
	order := []string{}
	if e.Model != nil {
		order = append([]string{e.Model.Target}, e.Model.Inputs...)
	}
	ev := Evidence{Tags: st.evidenceTags(ctx, e.OrgID, order, tags), WindowS: MinRun * DefaultBucket, Finding: &f}
	ev.From = at.Add(-time.Duration(ev.WindowS) * time.Second)
	conf := f.Confidence
	msg := fmt.Sprintf("%s: %s %.1f, atteso %.1f (%.1f σ)", e.Name, e.Model.Target, f.Actual, f.Expected, f.Z)
	severity := "warning"
	if conf < 0.5 {
		severity = "info"
	}
	waste := Waste{Nominal: 0.05}
	return st.open(ctx, e, LearnedRule, "learned", severity, ev.From, waste, &ev, &conf, msg)
}

// ClearLearned clears the learning detector's fault on a unit.
func (st *Store) ClearLearned(ctx context.Context, org, equipmentID int, at time.Time) (Transition, error) {
	return st.clear(ctx, org, equipmentID, LearnedRule, at)
}

// SaveModel stores a unit's learned model.
func (st *Store) SaveModel(ctx context.Context, org, equipmentID int, m *Model) error {
	b, _ := json.Marshal(m)
	_, err := st.DB.ExecContext(ctx, `UPDATE fdd_equipment SET model = $3, model_at = now() WHERE id = $1 AND org_id = $2`, equipmentID, org, b)
	return err
}

// ActiveSummary is what the namespace says about a machine's faults.
type ActiveSummary struct {
	Count       int            `json:"count"`
	CostPerHour float64        `json:"cost_per_hour"`
	Currency    string         `json:"currency"`
	Faults      []SummaryFault `json:"faults"`
}

// SummaryFault is one active fault in the summary.
type SummaryFault struct {
	ID          int64   `json:"id"`
	Equipment   string  `json:"equipment"`
	Rule        string  `json:"rule"`
	Name        string  `json:"name"`
	Severity    string  `json:"severity"`
	Since       int64   `json:"since"`
	CostPerHour float64 `json:"cost_per_hour"`
}

// ActiveByAsset summarizes the active faults of the units bound to a
// machine.
func (st *Store) ActiveByAsset(ctx context.Context, org, assetID int) (ActiveSummary, error) {
	list, err := st.listFaults(ctx, org, ` AND e.asset_id = $2 AND f.status = 'active' ORDER BY f.cost_per_hour DESC`, assetID)
	if err != nil {
		return ActiveSummary{}, err
	}
	s := ActiveSummary{Faults: []SummaryFault{}, Currency: "EUR"}
	for i := range list {
		f := &list[i]
		s.Count++
		s.CostPerHour += f.CostPerHour
		s.Currency = f.Currency
		s.Faults = append(s.Faults, SummaryFault{ID: f.ID, Equipment: f.Equipment, Rule: f.RuleKey, Name: f.NameIt,
			Severity: f.Severity, Since: f.StartedAt.UnixMilli(), CostPerHour: f.CostPerHour})
	}
	s.CostPerHour = round(s.CostPerHour, 2)
	return s, nil
}

// AssetsWithUnits lists the machines that have units, by organization.
func (st *Store) AssetsWithUnits(ctx context.Context) (map[int][]int, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT DISTINCT org_id, asset_id FROM fdd_equipment WHERE asset_id IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int][]int{}
	for rows.Next() {
		var org, asset int
		if err := rows.Scan(&org, &asset); err != nil {
			return nil, err
		}
		out[org] = append(out[org], asset)
	}
	return out, rows.Err()
}

// LearningUnits lists every enabled unit with learning on, of every
// organization (the job filters the organizations).
func (st *Store) LearningUnits(ctx context.Context) ([]Equipment, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT `+equipmentCols+` FROM fdd_equipment e WHERE e.enabled AND e.learning ORDER BY e.id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Equipment
	for rows.Next() {
		e, err := scanEquipment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
