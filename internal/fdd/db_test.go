package fdd

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/buildingstest"
)

// An AHU of organization 1 on tags 1–10: its rules become automation rules
// of the engine, a rule's transition opens and clears a fault with its cost
// and evidence, a unit cannot bind another organization's tag, the faults
// list by cost, the learning detector trains on the history and flags a
// drift.

type fddFix struct {
	t     *testing.T
	ctx   context.Context
	conn  *sql.DB
	st    *Store
	e     *Equipment
	byKey map[string]RuleInstance
	at    time.Time
}

func expect(t *testing.T, what string, got interface{}, want string) {
	t.Helper()
	if s := fmt.Sprint(got); s != want {
		t.Errorf("%s: %s, want %s", what, s, want)
	}
}

func words(v ...interface{}) string { return strings.TrimSuffix(fmt.Sprintln(v...), "\n") }

func TestEquipmentRulesAndFaults(t *testing.T) {
	f := &fddFix{t: t, ctx: context.Background(), conn: buildingstest.Open(t)}
	reloads := 0
	f.st = &Store{DB: f.conn, Reload: func() { reloads++ }}
	f.unit()
	expect(t, "the engine was asked to reload", reloads > 0, "true")
	f.automationRule()
	f.refusals()
	f.faults()
	f.deleteUnit()
}

func (f *fddFix) unit() {
	t, ctx, st := f.t, f.ctx, f.st
	if err := st.PutSettings(ctx, 1, Settings{PriceEURKWh: 0.25, Currency: "EUR", LearningEnabled: true, LearningDays: 14}); err != nil {
		t.Fatal(err)
	}
	asset := 1
	in := &EquipmentInput{Name: "UTA 1", Template: TplAHU, AssetID: &asset, NominalKW: 40, FanKW: 5,
		Roles: map[string]int{"supply_fan": 1, "supply_temp": 2, "supply_temp_sp": 3, "heating_valve": 4, "cooling_valve": 5,
			"outdoor_temp": 6, "occupancy": 7, "filter_dp": 8},
		Rules: map[string]RuleSettings{"ahu_filter_dp_high": {Params: map[string]float64{"dp_max": 300}}}}
	e, err := st.SaveEquipment(ctx, 1, 0, in)
	if err != nil {
		t.Fatal(err)
	}
	f.e = e
	f.byKey = map[string]RuleInstance{}
	for i := range e.Rules {
		f.byKey[e.Rules[i].Key] = e.Rules[i]
	}
	r := f.byKey["simultaneous_heat_cool"]
	if r.AutomationRuleID == nil {
		t.Fatalf("simultaneous heating and cooling: %+v", r)
	}
	expect(t, "simultaneous heating and cooling", words(r.Status, strings.Contains(r.Condition, "t4 > 10 && t5 > 10")), "ok true")
	r = f.byKey["ahu_economizer_fault"]
	expect(t, "economizer without its roles", words(strings.HasPrefix(r.Status, "missing:"), r.AutomationRuleID == nil), "true true")
	expect(t, "filter parameter", strings.Contains(f.byKey["ahu_filter_dp_high"].Condition, "t8 > 300"), "true")
}

// automationRule reads the automation rule as the engine reads it: its
// template, bindings, timing and the fdd action.
func (f *fddFix) automationRule() {
	t := f.t
	var tmpl, actions string
	var forMs, clearMs int64
	var bindings []byte
	if err := f.conn.QueryRowContext(f.ctx, `SELECT template, actions::text, bindings, for_ms, clear_for_ms FROM automation_rules WHERE id = $1`,
		*f.byKey["simultaneous_heat_cool"].AutomationRuleID).Scan(&tmpl, &actions, &bindings, &forMs, &clearMs); err != nil {
		t.Fatal(err)
	}
	var b map[string]int
	_ = json.Unmarshal(bindings, &b)
	expect(t, "automation rule", words(tmpl, strings.Contains(actions, `"fdd"`), forMs, clearMs, b["t4"]),
		words("fdd:"+strconv.Itoa(f.e.ID)+":simultaneous_heat_cool", true, 600000, 150000, 4))
}

// refusals: another organization's tag, a role the template has not, the
// rival reading our unit; a disabled rule leaves the engine.
func (f *fddFix) refusals() {
	t, ctx, st := f.t, f.ctx, f.st
	_, err := st.SaveEquipment(ctx, 1, 0, &EquipmentInput{Name: "Spia", Template: TplAHU, Roles: map[string]int{"supply_temp": 21}})
	expect(t, "another organization's tag refused", IsValidation(err), "true")
	_, err = st.SaveEquipment(ctx, 1, 0, &EquipmentInput{Name: "X", Template: TplAHU, Roles: map[string]int{"zone_temp": 2}})
	expect(t, "unknown role refused", IsValidation(err), "true")
	_, err = st.GetEquipment(ctx, 2, f.e.ID)
	expect(t, "rival reads our unit", err, ErrNotFound.Error())
	off := false
	e, err := st.UpdateRule(ctx, 1, f.e.ID, "fan_outside_schedule", RuleSettings{Enabled: &off})
	if err != nil {
		t.Fatal(err)
	}
	for i := range e.Rules {
		if r := &e.Rules[i]; r.Key == "fan_outside_schedule" {
			expect(t, "disabled rule", words(r.Status, r.AutomationRuleID == nil), "disabled true")
		}
	}
}

func (f *fddFix) faults() {
	t, ctx, st := f.t, f.ctx, f.st
	rule := *f.byKey["simultaneous_heat_cool"].AutomationRuleID
	f.at = time.Now().Add(-time.Minute).Truncate(time.Second)
	tr, err := st.OnRuleTransition(ctx, 1, rule, "active", f.at)
	if err != nil || tr.Action != "opened" {
		t.Fatalf("%v %+v", err, tr)
	}
	ft := tr.Fault
	// 30 % of 40 kW at 0.25 €/kWh.
	expect(t, "fault", words(ft.WasteKW, ft.CostPerHour, ft.PriceSource, ft.Severity, ft.AssetID != nil), "12 3 configured critical true")
	expect(t, "evidence", words(ft.StartedAt.Equal(f.at.Add(-10*time.Minute)), ft.PrimaryTag(), len(ft.Evidence.Tags), ft.Evidence.Tags[1].Alias),
		"true 1 3 punto_4")
	tr, _ = st.OnRuleTransition(ctx, 1, rule, "active", f.at)
	expect(t, "active again", tr.Action, "kept")
	_, err = st.OnRuleTransition(ctx, 2, rule, "active", f.at)
	expect(t, "rival's transition on our rule", err, ErrNotFound.Error())
	// A second, cheaper fault: the list puts the costlier first.
	if tr, err = st.OnRuleTransition(ctx, 1, *f.byKey["ahu_filter_dp_high"].AutomationRuleID, "active", f.at); err != nil {
		t.Fatal(err)
	}
	expect(t, "filter fault cost", tr.Fault.CostPerHour, "0.1875")
	list, err := st.ListFaults(ctx, 1, FaultFilter{Status: "active"})
	if err != nil || len(list) != 2 {
		t.Fatalf("by cost: %v %+v", err, list)
	}
	expect(t, "costliest first", list[0].RuleKey, "simultaneous_heat_cool")
	sum, _ := st.ActiveByAsset(ctx, 1, 1)
	expect(t, "summary", words(sum.Count, sum.CostPerHour), "2 3.19")
	rl, _ := st.ListFaults(ctx, 2, FaultFilter{})
	expect(t, "faults the rival sees", len(rl), "0")
	tr, err = st.OnRuleTransition(ctx, 1, rule, "cleared", f.at.Add(30*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "cleared", words(tr.Action, tr.Fault.Status, tr.Fault.HoursActive, tr.Fault.CostSoFar), "cleared cleared 0.667 2")
	expect(t, "rival links a work order", st.SetWorkOrder(ctx, 2, tr.Fault.ID, 9), ErrNotFound.Error())
}

// deleteUnit: deleting the unit takes its rules out of the engine and
// answers its open faults.
func (f *fddFix) deleteUnit() {
	t := f.t
	open, err := f.st.DeleteEquipment(f.ctx, 1, f.e.ID)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "open faults answered", len(open), "1")
	var n int
	_ = f.conn.QueryRowContext(f.ctx, `SELECT count(*) FROM automation_rules WHERE template LIKE 'fdd:%'`).Scan(&n)
	expect(t, "automation rules left", n, "0")
}

// The learning detector trains on the unit's own history and flags a
// sensor drift with a learned fault.
func TestLearningOnHistory(t *testing.T) {
	conn := buildingstest.Open(t)
	ctx := context.Background()
	st := &Store{DB: conn}
	e, err := st.SaveEquipment(ctx, 1, 0, &EquipmentInput{Name: "UTA 2", Template: TplAHU, NominalKW: 30,
		Roles: map[string]int{"supply_fan": 11, "supply_temp": 12, "heating_valve": 13, "outdoor_temp": 14}})
	if err != nil {
		t.Fatal(err)
	}
	// Three days of minutes; the last 20 minutes the supply sensor reads
	// 3 °C high.
	rng := rand.New(rand.NewSource(3))
	now := time.Now().Truncate(time.Minute)
	start := now.Add(-72 * time.Hour)
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO tag_history (time, tag_id, value) VALUES ($1, $2, $3)`)
	if err != nil {
		t.Fatal(err)
	}
	for at := start; !at.After(now); at = at.Add(time.Minute) {
		h := at.Sub(start).Minutes() / 60
		ta := 5 + 5*math.Sin(2*math.Pi*h/24) + 0.3*rng.NormFloat64()
		hv := math.Max(0, 45-3*ta+3*rng.NormFloat64())
		ts := 8 + 0.15*hv + 0.25*ta + 0.2*rng.NormFloat64()
		if now.Sub(at) < 20*time.Minute {
			ts += 3
		}
		for tag, v := range map[int]float64{11: 1, 12: ts, 13: hv, 14: ta} {
			if _, err = stmt.ExecContext(ctx, at, tag, v); err != nil {
				t.Fatal(err)
			}
		}
	}
	_ = tx.Commit()
	s, _ := st.GetSettings(ctx, 1)
	tr, fi, err := st.Learn(ctx, e, s, now.Add(time.Second), LearnConfig{BucketS: 300})
	if err != nil {
		t.Fatal(err)
	}
	if e.Model == nil || fi == nil || tr.Fault == nil {
		t.Fatalf("model %+v finding %+v transition %+v", e.Model, fi, tr)
	}
	expect(t, "model", words(e.Model.Usable(), e.Model.Target, len(e.Model.Inputs)), "true supply_temp 2")
	expect(t, "finding", words(fi.Deviation, tr.Action, tr.Fault.Source, *tr.Fault.Confidence >= 0.5), "true opened learned true")
	expect(t, "learned evidence", words(tr.Fault.Evidence.Finding != nil, len(tr.Fault.Evidence.Tags)), "true 3")
	got, _ := st.GetEquipment(ctx, 1, e.ID)
	expect(t, "the model is stored", got.Model != nil && got.ModelAt != nil, "true")
}
