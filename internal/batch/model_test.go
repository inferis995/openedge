package batch

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func fp(f float64) *float64 { return &f }

// sample is a valid procedure: a unit procedure on class 1 with a confirm
// phase, then a heating phase and a mixing phase side by side, then a hold
// that waits for the temperature.
func sample() Procedure {
	return Procedure{
		Formula: []FormulaParam{{Key: "temp", Name: "Temperatura", Unit: "°C", Type: "number", Default: "80", Min: fp(60), Max: fp(90)},
			{Key: "hold_s", Name: "Mantenimento", Unit: "s", Default: "5", Min: fp(1), Max: fp(600)}},
		Materials: []Material{{Key: "milk", Name: "Latte", Article: "ART-M", Direction: "input", Quantity: 100, UOM: "kg", Phase: "load", TolerancePct: 5},
			{Key: "yog", Name: "Yogurt", Article: "ART-Y", Direction: "output", Quantity: 95, UOM: "kg"}},
		UnitProcedures: []UnitProcedure{{Key: "up1", Name: "Reattore", EquipmentClassID: 1, Operations: []Operation{
			{Key: "prep", Name: "Preparazione", Phases: []Phase{
				{Key: "load", Name: "Carico", Complete: Completion{Mode: CompleteConfirm, Prompt: "Carica il latte"},
					Record: []RecordField{{Key: "ph", Name: "pH", Min: fp(6), Max: fp(8), Required: true}}},
				{Key: "heat", Name: "Riscaldo", Parameters: []Write{{Tag: "sp", Value: "=temp"}, {Tag: "cmd", Value: "1"}},
					Complete: Completion{Mode: CompleteTag, Condition: &Condition{Tag: "done", Op: "==", Value: "1"}},
					OnHold:   []Write{{Tag: "cmd", Value: "0"}}, OnRestart: []Write{{Tag: "cmd", Value: "1"}}, OnAbort: []Write{{Tag: "cmd", Value: "0"}}},
				{Key: "mix", Name: "Agitazione", Parallel: true, Complete: Completion{Mode: CompleteTimer, Seconds: 2}},
			}},
			{Key: "keep", Name: "Mantenimento", Phases: []Phase{
				{Key: "hold", Name: "Mantenimento", Condition: &Condition{Tag: "pv", Op: ">=", Value: "=temp"},
					Complete: Completion{Mode: CompleteTimer, SecondsParam: "hold_s"}},
			}},
		}}},
	}
}

var classes = map[int]ClassInfo{1: {Name: "Reattore", TagKeys: []string{"sp", "cmd", "done", "pv"}}}

func TestStateMachine(t *testing.T) {
	cases := []struct{ from, cmd, to string }{
		{StateIdle, CmdStart, StateRunning}, {StateRunning, CmdHold, StateHeld}, {StateHeld, CmdRestart, StateRunning},
		{StateRunning, CmdPause, StatePaused}, {StatePaused, CmdResume, StateRunning}, {StatePaused, CmdHold, StateHeld},
		{StateRunning, CmdStop, StateStopping}, {StateHeld, CmdAbort, StateAborting}, {StateStopping, CmdAbort, StateAborting},
		{StateIdle, CmdAbort, StateAborted}, {StateIdle, CmdStop, StateStopped},
	}
	for _, c := range cases {
		if got, err := Transition(c.from, c.cmd); err != nil || got != c.to {
			t.Errorf("%s --%s--> %q, %v; want %s", c.from, c.cmd, got, err, c.to)
		}
	}
	for _, bad := range [][2]string{{StateIdle, CmdHold}, {StateRunning, CmdStart}, {StateHeld, CmdResume}, {StateComplete, CmdStart},
		{StateAborted, CmdRestart}, {StateRunning, "explode"}, {StateAborting, CmdStop}} {
		if _, err := Transition(bad[0], bad[1]); err == nil {
			t.Errorf("%s --%s--> accepted", bad[0], bad[1])
		}
	}
	if got := Allowed(StateRunning); !reflect.DeepEqual(got, []string{CmdHold, CmdPause, CmdStop, CmdAbort}) {
		t.Errorf("running allows %v", got)
	}
	if len(Allowed(StateComplete)) != 0 || !Final(StateAborted) || Final(StateHeld) || !Active(StateStopping) || Active(StateIdle) {
		t.Error("final/active")
	}
}

func TestVersionFlow(t *testing.T) {
	for _, c := range []struct{ from, act, to string }{{VersionDraft, ActSubmit, VersionReview}, {VersionReview, ActReject, VersionDraft},
		{VersionReview, ActApprove, VersionApproved}, {VersionApproved, ActObsolete, VersionObsolete}} {
		if got, err := VersionTransition(c.from, c.act); err != nil || got != c.to {
			t.Errorf("%s %s: %q %v", c.from, c.act, got, err)
		}
	}
	for _, bad := range [][2]string{{VersionDraft, ActApprove}, {VersionApproved, ActSubmit}, {VersionObsolete, ActApprove}, {VersionDraft, "x"}} {
		if _, err := VersionTransition(bad[0], bad[1]); err == nil {
			t.Errorf("%s %s accepted", bad[0], bad[1])
		}
	}
}

func TestValidate(t *testing.T) {
	p := sample()
	if err := p.Validate(classes); err != nil {
		t.Fatalf("valid procedure refused: %v", err)
	}
	bad := sample()
	bad.Formula[0].Default = "95"                                            // above max
	bad.UnitProcedures[0].Operations[0].Phases[1].Parameters[0].Tag = "nope" // not a key of the class
	bad.UnitProcedures[0].Operations[0].Phases[2].Key = "load"               // duplicate
	bad.UnitProcedures[0].Operations[0].Phases[0].Record[0].Min = fp(9)
	bad.Materials[0].Phase = "ghost"
	bad.Materials[1].Direction = "sideways"
	bad.UnitProcedures[0].Operations[1].Phases[0].Complete = Completion{Mode: CompleteTimer, SecondsParam: "nothere"}
	bad.UnitProcedures[0].Operations[1].Phases[0].Condition.Op = "=~"
	err := bad.Validate(classes)
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("invalid procedure accepted: %v", err)
	}
	all := strings.Join(ve.Problems, "\n")
	for _, want := range []string{"above the maximum", `no tag "nope"`, `key "load" is used twice`, "min above max", `phase "ghost"`,
		"direction input or output", `timer's parameter "nothere"`, `operator "=~"`} {
		if !strings.Contains(all, want) {
			t.Errorf("missing problem %q in:\n%s", want, all)
		}
	}
	if err := (&Procedure{}).Validate(nil); err == nil {
		t.Error("an empty procedure accepted")
	}
	other := sample()
	if err := other.Validate(map[int]ClassInfo{2: {}}); err == nil || !strings.Contains(err.Error(), "equipment class 1") {
		t.Errorf("an unknown class: %v", err)
	}
}

func TestFlatten(t *testing.T) {
	p := sample()
	flat, err := p.Flatten()
	if err != nil {
		t.Fatal(err)
	}
	preds := map[string][]string{}
	for _, f := range flat {
		preds[f.Key] = f.Predecessors
	}
	want := map[string][]string{"load": nil, "heat": {"load"}, "mix": {"load"}, "hold": {"heat", "mix"}}
	for k, w := range want {
		if !reflect.DeepEqual(preds[k], w) && (len(w) != 0 || len(preds[k]) != 0) {
			t.Errorf("%s follows %v, want %v", k, preds[k], w)
		}
	}
	// Two unit procedures side by side, the second's first phase starting
	// with the procedure.
	p.UnitProcedures = append(p.UnitProcedures, UnitProcedure{Key: "up2", Name: "Riempitrice", EquipmentClassID: 1, Parallel: true,
		Operations: []Operation{{Key: "fill", Name: "Riempimento", Phases: []Phase{{Key: "fill1", Name: "Riempi", Complete: Completion{Mode: CompleteDownload}}}}}})
	flat, _ = p.Flatten()
	if f := flat[len(flat)-1]; f.Key != "fill1" || len(f.Predecessors) != 0 || f.UPKey != "up2" {
		t.Errorf("parallel unit procedure: %+v", f)
	}
	// after draws a graph; a cycle is refused.
	p.UnitProcedures[1].Operations[0].Phases[0].After = []string{"hold"}
	flat, _ = p.Flatten()
	if f := flat[len(flat)-1]; !reflect.DeepEqual(f.Predecessors, []string{"hold"}) {
		t.Errorf("after: %v", f.Predecessors)
	}
	p.UnitProcedures[0].Operations[0].Phases[0].After = []string{"fill1"}
	if _, err := p.Flatten(); err == nil || !strings.Contains(err.Error(), "circle") {
		t.Errorf("a cycle: %v", err)
	}
	p.UnitProcedures[0].Operations[0].Phases[0].After = []string{"nobody"}
	if _, err := p.Flatten(); err == nil {
		t.Error("after an unknown phase accepted")
	}
}

func TestResolveAndCompare(t *testing.T) {
	vals := map[string]string{"temp": "82.5"}
	if v, err := Resolve("=temp", vals); err != nil || v != "82.5" {
		t.Errorf("resolve: %q %v", v, err)
	}
	if v, _ := Resolve(" 12 ", vals); v != "12" {
		t.Errorf("literal: %q", v)
	}
	if _, err := Resolve("=missing", vals); err == nil {
		t.Error("a missing parameter resolved")
	}
	for _, c := range []struct {
		cur    float64
		op, to string
		want   bool
	}{{1, "==", "1", true}, {1, "==", "true", true}, {0, "!=", "1", true}, {80, ">=", "80", true}, {79.9, ">=", "80", false},
		{5, "<", "6", true}, {6, "<=", "6", true}, {7, ">", "7", false}} {
		if got, err := Compare(c.cur, c.op, c.to); err != nil || got != c.want {
			t.Errorf("%v %s %s = %v %v", c.cur, c.op, c.to, got, err)
		}
	}
	if _, err := Compare(1, "==", "abc"); err == nil {
		t.Error("compare with text")
	}
}

func TestRecordAndFormula(t *testing.T) {
	f := RecordField{Key: "ph", Name: "pH", Min: fp(6), Max: fp(8), Required: true}
	if out, err := f.CheckRecord("7", true); err != nil || out {
		t.Errorf("7: %v %v", out, err)
	}
	if out, err := f.CheckRecord("9.1", true); err != nil || !out {
		t.Errorf("9.1: %v %v", out, err)
	}
	if _, err := f.CheckRecord("", false); err == nil {
		t.Error("a required value missing accepted")
	}
	if _, err := f.CheckRecord("acid", true); err == nil {
		t.Error("text for a number accepted")
	}
	p := sample()
	if _, err := formulaValues(&p, map[string]string{"temp": "95"}); err == nil || !strings.Contains(err.Error(), "above the maximum") {
		t.Errorf("override above max: %v", err)
	}
	if _, err := formulaValues(&p, map[string]string{"nope": "1"}); err == nil {
		t.Error("unknown parameter accepted")
	}
	vals, err := formulaValues(&p, map[string]string{"temp": "85"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, v := range vals {
		got[v.Key] = v.Value + "/" + v.Source
	}
	if !reflect.DeepEqual(got, map[string]string{"temp": "85/override", "hold_s": "5/default"}) {
		t.Errorf("values: %v", got)
	}
	p.Formula[0].Fixed = true
	if _, err := formulaValues(&p, map[string]string{"temp": "85"}); err == nil {
		t.Error("a fixed parameter changed")
	}
}

func TestDiff(t *testing.T) {
	a := sample()
	b := sample()
	b.Formula[0].Max = fp(95)
	b.UnitProcedures[0].Operations[0].Phases = append(b.UnitProcedures[0].Operations[0].Phases, Phase{Key: "cool", Name: "Raffreddamento",
		Complete: Completion{Mode: CompleteDownload}})
	b.Materials = b.Materials[:1]
	changes := Diff(&VersionContent{BatchSize: 100, UOM: "kg", Procedure: a}, &VersionContent{BatchSize: 120, UOM: "kg", Procedure: b})
	got := map[string]string{}
	for _, c := range changes {
		got[c.Path] = c.Kind
	}
	for path, kind := range map[string]string{"batch_size": "changed", "procedure.formula.temp.max": "changed",
		"procedure.unit_procedures.up1.operations.prep.phases.cool": "added", "procedure.materials.yog": "removed"} {
		if got[path] != kind {
			t.Errorf("%s: %q, want %s (all: %v)", path, got[path], kind, got)
		}
	}
	if len(Diff(&VersionContent{Procedure: a}, &VersionContent{Procedure: sample()})) != 0 {
		t.Error("the same content differs")
	}
	// Order changed: reported.
	c := sample()
	ph := c.UnitProcedures[0].Operations[0].Phases
	ph[1], ph[2] = ph[2], ph[1]
	found := false
	for _, x := range Diff(&VersionContent{Procedure: a}, &VersionContent{Procedure: c}) {
		found = found || strings.HasSuffix(x.Path, "(order)")
	}
	if !found {
		t.Error("a change of order not reported")
	}
}

func TestEventHash(t *testing.T) {
	at := time.Date(2026, 12, 8, 10, 0, 0, 123456000, time.UTC)
	d1, _ := canonicalData(map[string]interface{}{"b": 2, "a": []int{1, 2}, "x": 80.5})
	d2, _ := canonicalData(map[string]interface{}{"x": 80.5, "a": []interface{}{1.0, 2.0}, "b": 2.0})
	if !bytes.Equal(d1, d2) {
		t.Fatalf("canonical forms differ: %s %s", d1, d2)
	}
	// What the database gives back reads the same.
	var back map[string]interface{}
	_ = json.Unmarshal(d1, &back)
	d3, _ := canonicalData(back)
	h1 := EventHash(GenesisHash, 7, 1, "created", "", "admin", at, d1)
	if h1 != EventHash(GenesisHash, 7, 1, "created", "", "admin", at.In(time.FixedZone("CET", 3600)), d3) {
		t.Error("the hash depends on the zone or the round trip")
	}
	for _, other := range []string{
		EventHash(GenesisHash, 8, 1, "created", "", "admin", at, d1),
		EventHash(GenesisHash, 7, 2, "created", "", "admin", at, d1),
		EventHash(GenesisHash, 7, 1, "state", "", "admin", at, d1),
		EventHash(GenesisHash, 7, 1, "created", "", "eve", at, d1),
		EventHash(GenesisHash, 7, 1, "created", "", "admin", at.Add(time.Microsecond), d1),
		EventHash(h1, 7, 1, "created", "", "admin", at, d1),
	} {
		if other == h1 {
			t.Error("a different event has the same hash")
		}
	}
}
