package fdd

import (
	"context"
	"encoding/json"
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
func TestEquipmentRulesAndFaults(t *testing.T) {
	conn := buildingstest.Open(t)
	ctx := context.Background()
	reloads := 0
	st := &Store{DB: conn, Reload: func() { reloads++ }}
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
	if reloads == 0 {
		t.Error("the engine was not asked to reload")
	}
	byKey := map[string]RuleInstance{}
	for _, r := range e.Rules {
		byKey[r.Key] = r
	}
	if r := byKey["simultaneous_heat_cool"]; r.Status != "ok" || r.AutomationRuleID == nil || !strings.Contains(r.Condition, "t4 > 10 && t5 > 10") {
		t.Fatalf("simultaneous heating and cooling: %+v", r)
	}
	if r := byKey["ahu_economizer_fault"]; !strings.HasPrefix(r.Status, "missing:") || r.AutomationRuleID != nil {
		t.Errorf("economizer without its roles: %+v", r)
	}
	if r := byKey["ahu_filter_dp_high"]; !strings.Contains(r.Condition, "t8 > 300") {
		t.Errorf("filter parameter: %q", r.Condition)
	}
	// The automation rule as the engine reads it: its template, bindings,
	// timing and the fdd action.
	var tmpl, actions string
	var forMs, clearMs int64
	var bindings []byte
	if err := conn.QueryRow(`SELECT template, actions::text, bindings, for_ms, clear_for_ms FROM automation_rules WHERE id = $1`,
		*byKey["simultaneous_heat_cool"].AutomationRuleID).Scan(&tmpl, &actions, &bindings, &forMs, &clearMs); err != nil {
		t.Fatal(err)
	}
	var b map[string]int
	_ = json.Unmarshal(bindings, &b)
	if tmpl != "fdd:"+strconv.Itoa(e.ID)+":simultaneous_heat_cool" || !strings.Contains(actions, `"fdd"`) || forMs != 600_000 || clearMs != 150_000 || b["t4"] != 4 {
		t.Errorf("automation rule %s %s %d %d %v", tmpl, actions, forMs, clearMs, b)
	}
	// Another organization's tag cannot be bound; a role the template has
	// not is refused.
	if _, err := st.SaveEquipment(ctx, 1, 0, &EquipmentInput{Name: "Spia", Template: TplAHU, Roles: map[string]int{"supply_temp": 21}}); !IsValidation(err) {
		t.Errorf("another organization's tag: %v", err)
	}
	if _, err := st.SaveEquipment(ctx, 1, 0, &EquipmentInput{Name: "X", Template: TplAHU, Roles: map[string]int{"zone_temp": 2}}); !IsValidation(err) {
		t.Errorf("unknown role: %v", err)
	}
	if _, err := st.GetEquipment(ctx, 2, e.ID); err != ErrNotFound {
		t.Errorf("rival reads our unit: %v", err)
	}
	// Disabling a rule takes it out of the engine.
	off := false
	e, err = st.UpdateRule(ctx, 1, e.ID, "fan_outside_schedule", RuleSettings{Enabled: &off})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range e.Rules {
		if r.Key == "fan_outside_schedule" && (r.Status != "disabled" || r.AutomationRuleID != nil) {
			t.Errorf("disabled rule %+v", r)
		}
	}

	// The engine says simultaneous heating and cooling is active.
	rule := *byKey["simultaneous_heat_cool"].AutomationRuleID
	at := time.Now().Add(-time.Minute).Truncate(time.Second)
	tr, err := st.OnRuleTransition(ctx, 1, rule, "active", at)
	if err != nil || tr.Action != "opened" {
		t.Fatalf("%v %+v", err, tr)
	}
	f := tr.Fault
	// 30 % of 40 kW at 0.25 €/kWh.
	if f.WasteKW != 12 || f.CostPerHour != 3 || f.PriceSource != "configured" || f.Severity != "critical" || f.AssetID == nil {
		t.Errorf("fault %+v", f)
	}
	if !f.StartedAt.Equal(at.Add(-10*time.Minute)) || f.PrimaryTag() != 1 || len(f.Evidence.Tags) != 3 || f.Evidence.Tags[1].Alias != "punto_4" {
		t.Errorf("evidence %+v started %v", f.Evidence, f.StartedAt)
	}
	if tr, _ = st.OnRuleTransition(ctx, 1, rule, "active", at); tr.Action != "kept" {
		t.Errorf("active again: %s", tr.Action)
	}
	if _, err := st.OnRuleTransition(ctx, 2, rule, "active", at); err != ErrNotFound {
		t.Errorf("rival's transition on our rule: %v", err)
	}
	// A second, cheaper fault: the list puts the costlier first.
	filter := *byKey["ahu_filter_dp_high"].AutomationRuleID
	if tr, err = st.OnRuleTransition(ctx, 1, filter, "active", at); err != nil || tr.Fault.CostPerHour != 0.1875 {
		t.Fatalf("filter fault %v %+v", err, tr.Fault)
	}
	list, err := st.ListFaults(ctx, 1, FaultFilter{Status: "active"})
	if err != nil || len(list) != 2 || list[0].RuleKey != "simultaneous_heat_cool" {
		t.Fatalf("by cost: %v %+v", err, list)
	}
	if sum, _ := st.ActiveByAsset(ctx, 1, 1); sum.Count != 2 || sum.CostPerHour != 3.19 {
		t.Errorf("summary %+v", sum)
	}
	if rl, _ := st.ListFaults(ctx, 2, FaultFilter{}); len(rl) != 0 {
		t.Errorf("rival sees %d faults", len(rl))
	}
	tr, err = st.OnRuleTransition(ctx, 1, rule, "cleared", at.Add(30*time.Minute))
	if err != nil || tr.Action != "cleared" || tr.Fault.Status != "cleared" || tr.Fault.HoursActive != 0.667 || tr.Fault.CostSoFar != 2 {
		t.Fatalf("cleared %v %+v", err, tr.Fault)
	}
	if err := st.SetWorkOrder(ctx, 2, tr.Fault.ID, 9); err != ErrNotFound {
		t.Errorf("rival links a work order: %v", err)
	}
	// Deleting the unit takes its rules out of the engine and answers its
	// open faults.
	open, err := st.DeleteEquipment(ctx, 1, e.ID)
	if err != nil || len(open) != 1 {
		t.Fatalf("delete %v %d", err, len(open))
	}
	var n int
	_ = conn.QueryRow(`SELECT count(*) FROM automation_rules WHERE template LIKE 'fdd:%'`).Scan(&n)
	if n != 0 {
		t.Errorf("%d automation rules left", n)
	}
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
	tx, _ := conn.Begin()
	stmt, _ := tx.Prepare(`INSERT INTO tag_history (time, tag_id, value) VALUES ($1, $2, $3)`)
	for at := start; !at.After(now); at = at.Add(time.Minute) {
		h := float64(at.Sub(start).Minutes()) / 60
		ta := 5 + 5*math.Sin(2*math.Pi*h/24) + 0.3*rng.NormFloat64()
		hv := math.Max(0, 45-3*ta+3*rng.NormFloat64())
		ts := 8 + 0.15*hv + 0.25*ta + 0.2*rng.NormFloat64()
		if now.Sub(at) < 20*time.Minute {
			ts += 3
		}
		for tag, v := range map[int]float64{11: 1, 12: ts, 13: hv, 14: ta} {
			if _, err := stmt.Exec(at, tag, v); err != nil {
				t.Fatal(err)
			}
		}
	}
	_ = tx.Commit()
	s, _ := st.GetSettings(ctx, 1)
	tr, f, err := st.Learn(ctx, e, s, now.Add(time.Second), LearnConfig{BucketS: 300})
	if err != nil {
		t.Fatal(err)
	}
	if e.Model == nil || !e.Model.Usable() || e.Model.Target != "supply_temp" || len(e.Model.Inputs) != 2 {
		t.Fatalf("model %+v", e.Model)
	}
	if f == nil || !f.Deviation || tr.Action != "opened" || tr.Fault.Source != "learned" || *tr.Fault.Confidence < 0.5 {
		t.Fatalf("finding %+v transition %+v", f, tr)
	}
	if tr.Fault.Evidence.Finding == nil || len(tr.Fault.Evidence.Tags) != 3 {
		t.Errorf("learned evidence %+v", tr.Fault.Evidence)
	}
	got, _ := st.GetEquipment(ctx, 1, e.ID)
	if got.Model == nil || got.ModelAt == nil {
		t.Error("the model is stored")
	}
}
