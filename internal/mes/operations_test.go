package mes

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

func TestParseRoutingAndStages(t *testing.T) {
	steps, err := ParseRouting(json.RawMessage(`[
		{"step":30,"operation":"collaudo"},
		{"step":10,"operation":"taglio","setup_s":600,"run_s":2.5},
		{"operation":"sbavatura","parallel":true},
		{"step":20,"operation":"piega"},
		{"step":20,"operation":"foratura"}]`))
	if err != nil {
		t.Fatal(err)
	}
	// Unnumbered after 10 and parallel: 10; sorted by step, stable.
	var names []string
	var nums []int
	for _, s := range steps {
		names = append(names, s.Operation)
		nums = append(nums, s.Step)
	}
	if !reflect.DeepEqual(names, []string{"taglio", "sbavatura", "piega", "foratura", "collaudo"}) || !reflect.DeepEqual(nums, []int{10, 10, 20, 20, 30}) {
		t.Fatalf("order %v %v", names, nums)
	}
	if got := Stages(steps); !reflect.DeepEqual(got, []int{0, 0, 1, 1, 2}) {
		t.Fatalf("stages %v", got)
	}
	// The old shape (step, operation, asset_id) still reads; numbers given
	// when missing; a parallel step with a number of its own joins the one
	// before.
	old, err := ParseRouting(json.RawMessage(`[{"operation":"a"},{"operation":"b"},{"step":25,"operation":"c","parallel":true}]`))
	if err != nil || old[0].Step != 10 || old[1].Step != 20 || !reflect.DeepEqual(Stages(old), []int{0, 1, 1}) {
		t.Fatalf("old shape %+v %v", old, err)
	}
	if s, err := ParseRouting(json.RawMessage(`[]`)); err != nil || len(s) != 0 {
		t.Fatalf("empty %v %v", s, err)
	}
	for _, bad := range []string{`{}`, `[{"step":-1}]`, `[{"step":10,"run_s":-1}]`, `[{"step":10,"quantity":-2}]`} {
		if _, err := ParseRouting(json.RawMessage(bad)); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	long := make([]RoutingStep, MaxRoutingSteps+1)
	b, _ := json.Marshal(long)
	if _, err := ParseRouting(b); err == nil {
		t.Error("too many steps accepted")
	}
}

func TestOperationTransitions(t *testing.T) {
	for _, c := range []struct{ from, action, to string }{
		{OpReady, ActionStart, OpRunning}, {OpRunning, ActionPause, OpPaused}, {OpPaused, ActionResume, OpRunning},
		{OpRunning, ActionComplete, OpCompleted}, {OpPaused, ActionComplete, OpCompleted},
	} {
		if got, err := OpTransition(c.from, c.action); err != nil || got != c.to {
			t.Errorf("%s from %s: %s %v", c.action, c.from, got, err)
		}
	}
	for _, c := range [][2]string{{OpPending, ActionStart}, {OpCompleted, ActionStart}, {OpReady, ActionComplete}, {OpRunning, ActionResume}} {
		if _, err := OpTransition(c[0], c[1]); !errors.Is(err, ErrTransition) {
			t.Errorf("%s from %s allowed: %v", c[1], c[0], err)
		}
	}
	if _, err := OpTransition(OpReady, "close"); err == nil {
		t.Error("an order's action on an operation")
	}
}

func TestStagesBecomeReadyInTurn(t *testing.T) {
	ops := []OpState{{ID: 1, Stage: 0, Status: OpPending}, {ID: 2, Stage: 1, Status: OpPending}, {ID: 3, Stage: 1, Status: OpPending},
		{ID: 4, Stage: 2, Status: OpPending}}
	if got := ToMakeReady(ops); !reflect.DeepEqual(got, []int64{1}) {
		t.Fatalf("first %v", got)
	}
	ops[0].Status = OpCompleted
	if got := ToMakeReady(ops); !reflect.DeepEqual(got, []int64{2, 3}) {
		t.Fatalf("parallel stage %v", got)
	}
	ops[1].Status, ops[2].Status = OpCompleted, OpRunning
	if got := ToMakeReady(ops); got != nil {
		t.Fatalf("a stage not finished: %v", got)
	}
	ops[2].Status = OpCompleted
	if got := ToMakeReady(ops); !reflect.DeepEqual(got, []int64{4}) || AllCompleted(ops) {
		t.Fatalf("last %v", got)
	}
	ops[3].Status = OpCompleted
	if ToMakeReady(ops) != nil || !AllCompleted(ops) || AllCompleted(nil) {
		t.Fatal("all completed")
	}
}

func TestOrderQuantitiesFromOperations(t *testing.T) {
	q := OrderFromOperations([]OpState{{Stage: 0, Good: 10, Scrap: 2}, {Stage: 1, Good: 9, Scrap: 1}, {Stage: 1, Good: 8, Scrap: 0}})
	if q.Good != 8 || q.Scrap != 3 || q.Total != 11 {
		t.Fatalf("quantities %+v", q)
	}
	if q := OrderFromOperations(nil); q.Good != 0 || q.Scrap != 0 {
		t.Fatalf("none %+v", q)
	}
}

func TestRoutingOEEAddsTheOperations(t *testing.T) {
	ops := []OperationSummary{
		{Operation: Operation{RunS: 1, Good: 50, Scrap: 0}, ActiveSeconds: 100, OEE: OrderOEE{PlannedSeconds: 100, DowntimeSeconds: 20}},
		{Operation: Operation{RunS: 2, Good: 20, Scrap: 0}, ActiveSeconds: 60, OEE: OrderOEE{PlannedSeconds: 50, DowntimeSeconds: 0}},
	}
	o := routingOEE(ops, Quantities{Good: 20, Scrap: 0, Total: 20})
	// Planned: 160 - 10; run 150 - 20 = 130; ideal 50 + 40 = 90.
	if o.PlannedSeconds != 150 || o.RunSeconds != 130 || o.Performance == nil || *o.Performance < 69.2 || *o.Performance > 69.3 {
		t.Fatalf("routing OEE %+v", o)
	}
	ops[1].RunS = 0
	if o := routingOEE(ops, Quantities{Good: 1, Total: 1}); o.Performance != nil {
		t.Fatal("performance without every operation's standard")
	}
}
