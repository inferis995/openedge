package mes

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// A routing executed step by step: operations made ready stage by stage
// (sequential, then two in parallel), started and completed one at a time
// per machine, quantities from the counters and by hand, a stop attributed
// to the operation running on its machine, the order started by its first
// operation and completed by its last, and another organization seeing
// none of it.
//
//nolint:gocyclo // one scenario, operation by operation
func TestRoutingExecutedStepByStep(t *testing.T) {
	st, conn := testStore(t)
	ctx := context.Background()
	var opEvents []string
	var orderEvents []string
	st.Hooks.OperationChanged = func(org int, o *Order, op *Operation, ev, prev string) {
		opEvents = append(opEvents, op.Name+":"+ev+":"+op.Status)
	}
	st.Hooks.OrderChanged = func(org int, o *Order, ev, prev string) { orderEvents = append(orderEvents, ev+":"+o.Status) }
	routing := json.RawMessage(`[
		{"step":10,"operation":"taglio","asset_id":1,"setup_s":60,"run_s":1},
		{"step":20,"operation":"piega","machine":"Pressa 2","run_s":2},
		{"operation":"verniciatura","parallel":true,"quantity":10},
		{"step":30,"operation":"collaudo","asset_id":1,"external_ref":"0030"}]`)
	o, err := st.CreateOrder(ctx, 1, &OrderInput{Code: strp("R-1"), Item: strp("ART"), Quantity: floatp(10), AssetID: intp(1),
		TotalTagID: intp(1), ScrapTagID: intp(2), Routing: &routing}, "tester", "", 0, "")
	must(t, err)
	if o.Operations != 4 {
		t.Fatalf("operations %d, want 4", o.Operations)
	}
	ops, err := st.Operations(ctx, 1, o.ID)
	must(t, err)
	byName := map[string]*Operation{}
	for i := range ops {
		byName[ops[i].Name] = &ops[i]
	}
	if got := []int{ops[0].Stage, ops[1].Stage, ops[2].Stage, ops[3].Stage}; got[0] != 0 || got[1] != 1 || got[2] != 1 || got[3] != 2 {
		t.Fatalf("stages %v", got)
	}
	if p := byName["piega"]; p.AssetID == nil || *p.AssetID != 2 || p.RunS != 2 || p.Seq != 20 {
		t.Fatalf("piega %+v", p)
	}
	if v := byName["verniciatura"]; v.Seq != 20 || v.AssetID != nil || v.Quantity != 10 {
		t.Fatalf("verniciatura %+v", v)
	}
	// The cutting operation on the order's machine reads the order's counters.
	if c := byName["taglio"]; c.TotalTagID == nil || *c.TotalTagID != 1 || c.ScrapTagID == nil || *c.ScrapTagID != 2 {
		t.Fatalf("taglio's counters %+v", c)
	}
	bad := json.RawMessage(`[{"step":10,"operation":"x","machine":"Nessuna"}]`)
	if _, err = st.CreateOrder(ctx, 1, &OrderInput{Code: strp("R-X"), Routing: &bad}, "tester", "", 0, ""); !IsValidation(err) {
		t.Fatalf("an unknown machine: %v", err)
	}
	rival := json.RawMessage(`[{"step":10,"operation":"x","asset_id":3}]`)
	if _, err = st.CreateOrder(ctx, 1, &OrderInput{Code: strp("R-Y"), Routing: &rival}, "tester", "", 0, ""); !IsValidation(err) {
		t.Fatalf("another organization's machine in a routing: %v", err)
	}

	act := func(name, action string) (*Operation, error) {
		t.Helper()
		return st.ApplyOperationAction(ctx, 1, o.ID, byName[name].ID, action, "op", "")
	}
	status := func(name string) string {
		t.Helper()
		op, gerr := st.GetOperation(ctx, 1, o.ID, byName[name].ID)
		must(t, gerr)
		return op.Status
	}
	if _, err = act("taglio", ActionStart); !IsValidation(err) {
		t.Fatalf("a pending operation started: %v", err)
	}
	_, err = st.ApplyAction(ctx, 1, o.ID, ActionRelease, "op", "")
	must(t, err)
	if status("taglio") != OpReady || status("piega") != OpPending {
		t.Fatalf("after release: %s %s", status("taglio"), status("piega"))
	}
	if _, err = act("piega", ActionStart); !IsValidation(err) {
		t.Fatalf("the second stage started before the first: %v", err)
	}
	// The first operation starts the order.
	_, err = act("taglio", ActionStart)
	must(t, err)
	cur, _ := st.GetOrder(ctx, 1, o.ID)
	if cur.Status != StatusRunning || cur.CurrentOperation == nil || cur.CurrentOperation.Name != "taglio" {
		t.Fatalf("order %s, current %+v", cur.Status, cur.CurrentOperation)
	}
	// Its counters: 100 → 110 pieces, 5 → 7 scrap.
	for _, r := range []OperationCounterReading{{Role: "total", TagID: 1, Value: 100}, {Role: "scrap", TagID: 2, Value: 5},
		{Role: "total", TagID: 1, Value: 110}, {Role: "scrap", TagID: 2, Value: 7}} {
		r.OperationID = byName["taglio"].ID
		_, _, err = st.ApplyOperationCounter(ctx, r)
		must(t, err)
	}
	op, _ := st.GetOperation(ctx, 1, o.ID, byName["taglio"].ID)
	if op.Good != 8 || op.Scrap != 2 {
		t.Fatalf("taglio from its counters: %v good %v scrap, want 8 and 2", op.Good, op.Scrap)
	}
	cur, _ = st.GetOrder(ctx, 1, o.ID)
	if cur.Good != 0 || cur.Scrap != 2 {
		t.Fatalf("order from its operations: %v good %v scrap, want 0 (the last stage made none yet) and 2", cur.Good, cur.Scrap)
	}
	if _, err = st.ApplyAction(ctx, 1, o.ID, ActionComplete, "op", ""); !IsValidation(err) {
		t.Fatalf("the order completed by hand with operations to do: %v", err)
	}
	routing2 := json.RawMessage(`[{"step":10,"operation":"altro"}]`)
	if _, err = st.UpdateOrder(ctx, 1, o.ID, &OrderInput{Routing: &routing2}); !IsValidation(err) {
		t.Fatalf("the routing changed while executed: %v", err)
	}
	_, err = act("taglio", ActionComplete)
	must(t, err)
	if status("piega") != OpReady || status("verniciatura") != OpReady || status("collaudo") != OpPending {
		t.Fatalf("second stage: %s %s %s", status("piega"), status("verniciatura"), status("collaudo"))
	}
	// The two parallel operations run side by side; another order cannot
	// take the bending press meanwhile.
	_, err = act("piega", ActionStart)
	must(t, err)
	_, err = act("verniciatura", ActionStart)
	must(t, err)
	other, err := st.CreateOrder(ctx, 1, &OrderInput{Code: strp("OP-2"), AssetID: intp(2)}, "tester", "", 0, "")
	must(t, err)
	var conflict *ConflictError
	if _, err = st.ApplyAction(ctx, 1, other.ID, ActionStart, "op", ""); !errors.As(err, &conflict) {
		t.Fatalf("an order on a machine running an operation: %v", err)
	}
	// A stop of the bending press is the bending's.
	stopID, err := st.OpenStop(ctx, 1, 2, time.Now(), "stopped")
	must(t, err)
	time.Sleep(30 * time.Millisecond)
	must(t, st.CloseStop(ctx, 2, time.Now()))
	ev, err := st.GetDowntime(ctx, 1, stopID)
	must(t, err)
	if ev.OperationID == nil || *ev.OperationID != byName["piega"].ID || ev.OrderID == nil || *ev.OrderID != o.ID || ev.OperationName != "piega" {
		t.Fatalf("the stop's operation %+v", ev)
	}
	// Pausing the order pauses its running operations.
	_, err = st.ApplyAction(ctx, 1, o.ID, ActionPause, "op", "")
	must(t, err)
	if status("piega") != OpPaused || status("verniciatura") != OpPaused {
		t.Fatalf("after the order's pause: %s %s", status("piega"), status("verniciatura"))
	}
	// Resuming an operation resumes the order.
	_, err = act("piega", ActionResume)
	must(t, err)
	if cur, _ = st.GetOrder(ctx, 1, o.ID); cur.Status != StatusRunning {
		t.Fatalf("order after an operation resumed: %s", cur.Status)
	}
	_, err = st.AddOperationQuantity(ctx, 1, o.ID, byName["piega"].ID, 8, 0, "", "op")
	must(t, err)
	_, err = st.AddOperationQuantity(ctx, 1, o.ID, byName["verniciatura"].ID, 7, 1, "", "op")
	must(t, err)
	_, err = act("piega", ActionComplete)
	must(t, err)
	if status("collaudo") != OpPending {
		t.Fatal("the last stage ready before its parallel stage completed")
	}
	_, err = act("verniciatura", ActionComplete)
	must(t, err)
	if status("collaudo") != OpReady {
		t.Fatalf("collaudo %s", status("collaudo"))
	}
	_, err = act("collaudo", ActionStart)
	must(t, err)
	// A quantity entered on the order goes to its active operation.
	_, err = st.AddQuantity(ctx, 1, o.ID, 7, 0, "", "op")
	must(t, err)
	if _, err = st.AddOperationQuantity(ctx, 1, o.ID, byName["taglio"].ID, -100, 0, "", "op"); !IsValidation(err) {
		t.Fatalf("below zero: %v", err)
	}
	// The last operation completes the order.
	_, err = act("collaudo", ActionComplete)
	must(t, err)
	cur, _ = st.GetOrder(ctx, 1, o.ID)
	if cur.Status != StatusCompleted || cur.Good != 7 || cur.Scrap != 3 || cur.CompletedAt == nil {
		t.Fatalf("order at the end: %s %v good %v scrap", cur.Status, cur.Good, cur.Scrap)
	}
	sum, err := st.Summary(ctx, 1, o.ID)
	must(t, err)
	if len(sum.Operations) != 4 || len(sum.Operations[1].Downtime) != 1 || sum.Operations[1].ActiveSeconds <= 0 {
		t.Fatalf("summary operations %+v", sum.Operations)
	}
	if sum.OEE.Quality == nil || len(sum.Downtime) != 1 {
		t.Fatalf("summary oee %+v downtime %d", sum.OEE, len(sum.Downtime))
	}
	checkBatchOEE(ctx, t, st, sum)
	joined := strings.Join(opEvents, " ")
	for _, want := range []string{"taglio:ready:ready", "taglio:start:running", "piega:ready:ready", "verniciatura:ready:ready",
		"piega:pause:paused", "collaudo:complete:completed"} {
		if !strings.Contains(joined, want) {
			t.Errorf("operation events %v: no %s", opEvents, want)
		}
	}
	if j := strings.Join(orderEvents, " "); !strings.Contains(j, "start:running") || !strings.Contains(j, "complete:completed") {
		t.Errorf("order events %v", orderEvents)
	}
	var n int
	must(t, conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM order_events WHERE order_id = $1 AND kind = 'operation'`, o.ID).Scan(&n))
	if n < 12 {
		t.Fatalf("operation events recorded: %d", n)
	}
	// Another organization sees none of it.
	if _, err = st.GetOperation(ctx, 2, o.ID, byName["taglio"].ID); err != ErrNotFound {
		t.Fatalf("rival reads an operation: %v", err)
	}
	if _, err = st.ApplyOperationAction(ctx, 2, o.ID, byName["taglio"].ID, ActionStart, "rival", ""); err != ErrNotFound {
		t.Fatalf("rival moves an operation: %v", err)
	}
	if list, _ := st.Operations(ctx, 2, o.ID); len(list) != 0 {
		t.Fatalf("rival lists %d operations", len(list))
	}
}

// An order whose routing has one operation without a machine and counters
// still runs: started and completed by hand.
func TestRoutingSingleManualOperation(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	routing := json.RawMessage(`[{"operation":"montaggio"}]`)
	o, err := st.CreateOrder(ctx, 1, &OrderInput{Code: strp("M-1"), Quantity: floatp(5), Routing: &routing}, "tester", "", 0, "")
	must(t, err)
	// Started directly: its first operation becomes ready.
	_, err = st.ApplyAction(ctx, 1, o.ID, ActionStart, "op", "")
	must(t, err)
	ops, _ := st.Operations(ctx, 1, o.ID)
	if len(ops) != 1 || ops[0].Status != OpReady || ops[0].Seq != 10 || !ops[0].Last {
		t.Fatalf("operations %+v", ops)
	}
	_, err = st.ApplyOperationAction(ctx, 1, o.ID, ops[0].ID, ActionStart, "op", "")
	must(t, err)
	_, err = st.AddQuantity(ctx, 1, o.ID, 5, 0, "", "op")
	must(t, err)
	_, err = st.ApplyOperationAction(ctx, 1, o.ID, ops[0].ID, ActionComplete, "op", "")
	must(t, err)
	cur, _ := st.GetOrder(ctx, 1, o.ID)
	if cur.Status != StatusCompleted || cur.Good != 5 || cur.Progress != 100 {
		t.Fatalf("order %+v", cur)
	}
	// Reopened to fix a quantity: it goes to the last operation.
	_, err = st.ApplyAction(ctx, 1, o.ID, ActionReopen, "op", "")
	must(t, err)
	cur, _ = st.GetOrder(ctx, 1, o.ID)
	if cur.Status != StatusPaused {
		t.Fatalf("reopened %s", cur.Status)
	}
}
