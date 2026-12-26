package mes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"testing"
	"time"
)

// startedOrder is an order on a machine, started.
func startedOrder(t *testing.T, st *Store, in *OrderInput) *Order {
	t.Helper()
	ctx := context.Background()
	o, err := st.CreateOrder(ctx, 1, in, "tester", "", 0, "")
	must(t, err)
	o, err = st.ApplyAction(ctx, 1, o.ID, ActionStart, "op", "")
	must(t, err)
	return o
}

// routedOrder is a released order with a routing of its own, and its
// operations.
func routedOrder(t *testing.T, st *Store, in *OrderInput, routing string) (*Order, []Operation) {
	t.Helper()
	ctx := context.Background()
	raw := json.RawMessage(routing)
	in.Routing = &raw
	o, err := st.CreateOrder(ctx, 1, in, "tester", "", 0, "")
	must(t, err)
	o, err = st.ApplyAction(ctx, 1, o.ID, ActionRelease, "op", "")
	must(t, err)
	ops, err := st.Operations(ctx, 1, o.ID)
	must(t, err)
	return o, ops
}

// whileUncommitted runs first in a transaction, then second beside it, and
// commits first only once second has had the time to go wrong: what second
// answers with first not visible to it yet.
func whileUncommitted(t *testing.T, conn *sql.DB, first func(*sql.Tx) error, second func() error) error {
	t.Helper()
	tx, err := conn.BeginTx(context.Background(), nil)
	must(t, err)
	defer func() { _ = tx.Rollback() }()
	must(t, first(tx))
	done := make(chan error, 1)
	go func() { done <- second() }()
	select {
	case err := <-done:
		return err
	case <-time.After(400 * time.Millisecond):
	}
	must(t, tx.Commit())
	return <-done
}

// Two people press start on the same machine at the same moment: one job
// runs, whichever kind each of them is.
func TestOneJobPerMachineWhenStartedTogether(t *testing.T) {
	st, conn := testStore(t)
	ctx := context.Background()
	order := func(code string) int64 {
		o, err := st.CreateOrder(ctx, 1, &OrderInput{Code: strp(code), AssetID: intp(1)}, "t", "", 0, "")
		must(t, err)
		return o.ID
	}
	startOrder := func(id int64) func(*sql.Tx) error {
		return func(tx *sql.Tx) error {
			_, _, _, err := st.orderTransition(ctx, tx, 1, id, ActionStart, "op", "", "manual", time.Now())
			return err
		}
	}
	a, b := order("A"), order("B")
	_, ops := routedOrder(t, st, &OrderInput{Code: strp("R")}, `[{"operation":"taglio","asset_id":1}]`)
	var conflict *ConflictError
	if err := whileUncommitted(t, conn, startOrder(a), func() error {
		_, err := st.ApplyAction(ctx, 1, b, ActionStart, "op", "")
		return err
	}); !errors.As(err, &conflict) {
		t.Errorf("a second order started together with the first: %v", err)
	}
	_, err := st.ApplyAction(ctx, 1, a, ActionComplete, "op", "")
	must(t, err)
	if err := whileUncommitted(t, conn, startOrder(b), func() error {
		_, err := st.ApplyOperationAction(ctx, 1, ops[0].OrderID, ops[0].ID, ActionStart, "op", "")
		return err
	}); !errors.As(err, &conflict) {
		t.Errorf("an operation started together with an order: %v", err)
	}
}

// A communication glitch reads the counter as zero, then as it was: no
// piece is counted twice, on an order and on an operation.
func TestCounterGlitchCountsNothing(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	o := startedOrder(t, st, &OrderInput{Code: strp("G"), AssetID: intp(1), TotalTagID: intp(1)})
	for _, v := range []float64{1000, 1010, 0, 0, 1010, 1012} {
		_, err := st.ApplyCounter(ctx, CounterReading{OrderID: o.ID, Role: "total", TagID: 1, Value: v})
		must(t, err)
	}
	if o, _ = st.GetOrder(ctx, 1, o.ID); o.Good != 12 {
		t.Errorf("order after a glitch: %v good, want 12", o.Good)
	}
	r, ops := routedOrder(t, st, &OrderInput{Code: strp("GR"), Quantity: floatp(50)}, `[{"operation":"piega","asset_id":2,"total_tag_id":2}]`)
	_, err := st.ApplyOperationAction(ctx, 1, r.ID, ops[0].ID, ActionStart, "op", "")
	must(t, err)
	for _, v := range []float64{1000, 1010, 0, 0, 1010, 1012} {
		_, _, err := st.ApplyOperationCounter(ctx, OperationCounterReading{OperationID: ops[0].ID, Role: "total", TagID: 2, Value: v})
		must(t, err)
	}
	if op, _ := st.GetOperation(ctx, 1, r.ID, ops[0].ID); op.Good != 12 {
		t.Errorf("operation after a glitch: %v good, want 12", op.Good)
	}
}

// A PLC restarted just before the end: the pieces it shows are the job's,
// though no later reading confirmed the restart. A pause settles them too,
// and the resume starts afresh.
func TestCounterRestartSettledWhenTheJobStops(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	for _, action := range []string{ActionComplete, ActionPause} {
		o := startedOrder(t, st, &OrderInput{Code: strp("S-" + action), AssetID: intp(1), TotalTagID: intp(1)})
		for _, v := range []float64{1000, 1010, 4} {
			_, err := st.ApplyCounter(ctx, CounterReading{OrderID: o.ID, Role: "total", TagID: 1, Value: v})
			must(t, err)
		}
		o, err := st.ApplyAction(ctx, 1, o.ID, action, "op", "")
		must(t, err)
		if o.Good != 14 {
			t.Errorf("order after %s: %v good, want 14", action, o.Good)
		}
	}
	paused, err := st.ListOrders(ctx, 1, OrderFilter{Status: []string{StatusPaused}})
	must(t, err)
	_, err = st.ApplyAction(ctx, 1, paused[0].ID, ActionResume, "op", "")
	must(t, err)
	for _, v := range []float64{50, 52} {
		_, err = st.ApplyCounter(ctx, CounterReading{OrderID: paused[0].ID, Role: "total", TagID: 1, Value: v})
		must(t, err)
	}
	if o, _ := st.GetOrder(ctx, 1, paused[0].ID); o.Good != 16 {
		t.Errorf("order after the resume: %v good, want 16", o.Good)
	}

	r, ops := routedOrder(t, st, &OrderInput{Code: strp("SR"), Quantity: floatp(50)}, `[{"operation":"piega","asset_id":2,"total_tag_id":2}]`)
	_, err = st.ApplyOperationAction(ctx, 1, r.ID, ops[0].ID, ActionStart, "op", "")
	must(t, err)
	reading := func(v float64) {
		_, _, failed := st.ApplyOperationCounter(ctx, OperationCounterReading{OperationID: ops[0].ID, Role: "total", TagID: 2, Value: v})
		must(t, failed)
	}
	reading(1000)
	reading(1010)
	reading(4)
	// The order paused pauses its operation.
	_, err = st.ApplyAction(ctx, 1, r.ID, ActionPause, "op", "")
	must(t, err)
	if op, _ := st.GetOperation(ctx, 1, r.ID, ops[0].ID); op.Good != 14 {
		t.Errorf("operation after the order's pause: %v good, want 14", op.Good)
	}
	_, err = st.ApplyOperationAction(ctx, 1, r.ID, ops[0].ID, ActionResume, "op", "")
	must(t, err)
	reading(30)
	reading(32)
	reading(3)
	_, err = st.ApplyOperationAction(ctx, 1, r.ID, ops[0].ID, ActionComplete, "op", "")
	must(t, err)
	if r, _ = st.GetOrder(ctx, 1, r.ID); r.Good != 19 || r.Status != StatusCompleted {
		t.Errorf("order of the operation completed: %s with %v good, want completed with 19", r.Status, r.Good)
	}
}

// The machine counts every piece and nothing says which are bad: a scrap
// entered by hand is one of the pieces counted, not one more.
func TestManualScrapOutOfTheTotalCounter(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	check := func(what string, good, scrap, wantGood, wantScrap float64) {
		t.Helper()
		if good != wantGood || scrap != wantScrap {
			t.Errorf("%s: %v good %v scrap, want %v and %v", what, good, scrap, wantGood, wantScrap)
		}
	}
	o := startedOrder(t, st, &OrderInput{Code: strp("T"), AssetID: intp(1), TotalTagID: intp(1)})
	count := func(v float64) {
		_, err := st.ApplyCounter(ctx, CounterReading{OrderID: o.ID, Role: "total", TagID: 1, Value: v})
		must(t, err)
	}
	count(100)
	count(110)
	o, err := st.AddQuantity(ctx, 1, o.ID, 0, 2, "", "op")
	must(t, err)
	check("10 made, 2 scrapped", o.Good, o.Scrap, 8, 2)
	count(115)
	o, _ = st.GetOrder(ctx, 1, o.ID)
	check("5 more made", o.Good, o.Scrap, 13, 2)
	o, err = st.AddQuantity(ctx, 1, o.ID, 0, -1, "era buono", "op")
	must(t, err)
	check("one of the scrap was good", o.Good, o.Scrap, 14, 1)
	o, err = st.AddQuantity(ctx, 1, o.ID, 3, 1, "fatti a mano", "op")
	must(t, err)
	check("good and scrap given together are as given", o.Good, o.Scrap, 17, 2)

	r, ops := routedOrder(t, st, &OrderInput{Code: strp("TR"), Quantity: floatp(50)}, `[{"operation":"piega","asset_id":2,"total_tag_id":2}]`)
	_, err = st.ApplyOperationAction(ctx, 1, r.ID, ops[0].ID, ActionStart, "op", "")
	must(t, err)
	for _, v := range []float64{100, 110} {
		_, _, err = st.ApplyOperationCounter(ctx, OperationCounterReading{OperationID: ops[0].ID, Role: "total", TagID: 2, Value: v})
		must(t, err)
	}
	op, err := st.AddOperationQuantity(ctx, 1, r.ID, ops[0].ID, 0, 2, "", "op")
	must(t, err)
	check("operation: 10 made, 2 scrapped", op.Good, op.Scrap, 8, 2)

	// More scrap than the counter has counted yet (it is read every few
	// seconds): what it counted is scrap, the good pieces stay at zero.
	late := startedOrder(t, st, &OrderInput{Code: strp("L"), Quantity: floatp(5), TotalTagID: intp(3)})
	late, err = st.AddQuantity(ctx, 1, late.ID, 0, 2, "", "op")
	must(t, err)
	check("scrap before the first count", late.Good, late.Scrap, 0, 2)
	for _, v := range []float64{100, 102, 105} {
		_, err = st.ApplyCounter(ctx, CounterReading{OrderID: late.ID, Role: "total", TagID: 3, Value: v})
		must(t, err)
	}
	late, _ = st.GetOrder(ctx, 1, late.ID)
	check("5 made with those 2", late.Good, late.Scrap, 3, 2)
	// 50 typed for 5, then corrected: the pieces made stay the pieces made.
	for _, scrap := range []float64{50, -45} {
		late, err = st.AddQuantity(ctx, 1, late.ID, 0, scrap, "", "op")
		must(t, err)
	}
	check("a scrap corrected", late.Good, late.Scrap, 0, 7)
	late, err = st.AddQuantity(ctx, 1, late.ID, 0, -7, "", "op")
	must(t, err)
	check("no scrap after all", late.Good, late.Scrap, 5, 0)
	// Good pieces are added to the ones the operator sees, not to what the
	// scrap in excess took beyond them.
	for i, want := range []float64{1, 2} {
		if i == 0 {
			_, err = st.AddQuantity(ctx, 1, late.ID, 0, 7, "", "op")
			must(t, err)
		}
		in := &QuantityInput{Good: 1, ClientID: "over-" + strconv.Itoa(i)}
		for n := 0; n < 2; n++ { // sent again: recorded once
			late, err = st.RecordQuantity(ctx, 1, late.ID, in, "op")
			must(t, err)
			check("good made by hand after 7 scrapped of 5", late.Good, late.Scrap, want, 7)
		}
	}
	late, err = st.AddQuantity(ctx, 1, late.ID, -2, -7, "", "op")
	must(t, err)
	check("scrap taken back with the good: as given", late.Good, late.Scrap, 0, 0)
	late, err = st.AddQuantity(ctx, 1, late.ID, 0, 500, "", "op")
	must(t, err)
	late, err = st.AddQuantity(ctx, 1, late.ID, 95, -495, "", "op")
	must(t, err)
	check("500 typed for 5, both corrected", late.Good, late.Scrap, 95, 5)
	late, err = st.AddQuantity(ctx, 1, late.ID, -90, -5, "", "op")
	must(t, err)
	if _, err = st.AddQuantity(ctx, 1, late.ID, 0, -1, "", "op"); !IsValidation(err) {
		t.Errorf("scrap below zero: %v", err)
	}
	if _, err = st.AddQuantity(ctx, 1, late.ID, -6, 0, "", "op"); !IsValidation(err) {
		t.Errorf("good below zero: %v", err)
	}
}

// Paused and resumed while the counter still reads a false zero: when it
// comes back, it does not count all it shows.
func TestResumeOnAFalseZero(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	now := 1000.0
	st.Hooks.CurrentValue = func(int) (float64, bool) { return now, true }
	o := startedOrder(t, st, &OrderInput{Code: strp("Z"), AssetID: intp(1), TotalTagID: intp(1)})
	reads := func(values ...float64) {
		t.Helper()
		for _, v := range values {
			now = v
			_, err := st.ApplyCounter(ctx, CounterReading{OrderID: o.ID, Role: "total", TagID: 1, Value: v})
			must(t, err)
		}
	}
	act := func(action string) {
		t.Helper()
		_, err := st.ApplyAction(ctx, 1, o.ID, action, "op", "")
		must(t, err)
	}
	good := func(when string, want float64) {
		t.Helper()
		if got, _ := st.GetOrder(ctx, 1, o.ID); got.Good != want {
			t.Errorf("%s: %v good, want %v", when, got.Good, want)
		}
	}
	reads(1010, 0)
	act(ActionPause)
	act(ActionResume)
	reads(1010, 1013)
	good("the zero read before the pause", 13)
	// It drops during the pause.
	act(ActionPause)
	now = 0
	act(ActionResume)
	reads(1013, 1014)
	good("the zero read during the pause", 14)
	// Switched off during the pause, it starts from zero.
	act(ActionPause)
	now = 0
	act(ActionResume)
	reads(0, 2, 5)
	good("a real restart", 19)
}

// The ordered quantity changed while the order runs reaches the
// operations still to finish; one with a quantity of its own keeps it.
func TestQuantityChangeReachesOpenOperations(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	r, ops := routedOrder(t, st, &OrderInput{Code: strp("Q"), Quantity: floatp(10)},
		`[{"step":10,"operation":"taglio"},{"step":20,"operation":"piega"},{"step":30,"operation":"prova","quantity":2}]`)
	for _, a := range []string{ActionStart, ActionComplete} {
		_, err := st.ApplyOperationAction(ctx, 1, r.ID, ops[0].ID, a, "op", "")
		must(t, err)
	}
	_, err := st.UpdateOrder(ctx, 1, r.ID, &OrderInput{Quantity: floatp(25)})
	must(t, err)
	ops, err = st.Operations(ctx, 1, r.ID)
	must(t, err)
	if ops[0].Quantity != 10 || ops[1].Quantity != 25 || ops[2].Quantity != 2 {
		t.Errorf("quantities %v %v %v, want 10 (completed), 25 and 2 (its own)", ops[0].Quantity, ops[1].Quantity, ops[2].Quantity)
	}
}

// An entry sent twice with the same client id (a retry after a lost answer) is
// recorded once; the same id with other numbers is refused.
func TestQuantityEntryOncePerClientID(t *testing.T) {
	st, conn := testStore(t)
	ctx := context.Background()
	o := startedOrder(t, st, &OrderInput{Code: strp("K"), AssetID: intp(1)})
	for i := 0; i < 2; i++ {
		got, err := st.RecordQuantity(ctx, 1, o.ID, &QuantityInput{Good: 5, Scrap: 1, ClientID: "k-1"}, "op")
		must(t, err)
		if got.Good != 5 || got.Scrap != 1 {
			t.Errorf("entry sent %d times: %v good %v scrap", i+1, got.Good, got.Scrap)
		}
	}
	// Closed meanwhile: what is recorded is answered, not refused.
	done := startedOrder(t, st, &OrderInput{Code: strp("KD")})
	in := &QuantityInput{Good: 5, ClientID: "k-d"}
	_, err := st.RecordQuantity(ctx, 1, done.ID, in, "op")
	must(t, err)
	for _, a := range []string{ActionComplete, ActionClose} {
		_, err = st.ApplyAction(ctx, 1, done.ID, a, "op", "")
		must(t, err)
	}
	if again, failed := st.RecordQuantity(ctx, 1, done.ID, in, "op"); failed != nil || again.Good != 5 {
		t.Errorf("sent again after the close: %v %+v", failed, again)
	}
	if _, err = st.RecordQuantity(ctx, 1, done.ID, &QuantityInput{Good: 1, ClientID: "k-e"}, "op"); !IsValidation(err) {
		t.Errorf("a new entry on a closed order: %v", err)
	}
	var conflict *ConflictError
	if _, err = st.RecordQuantity(ctx, 1, o.ID, &QuantityInput{Good: 6, ClientID: "k-1"}, "op"); !errors.As(err, &conflict) {
		t.Errorf("the id of another entry: %v", err)
	}
	if _, err = st.RecordQuantity(ctx, 1, o.ID, &QuantityInput{Good: 1, ClientID: string(make([]byte, 200))}, "op"); !IsValidation(err) {
		t.Errorf("an id too long: %v", err)
	}
	r, ops := routedOrder(t, st, &OrderInput{Code: strp("KR")}, `[{"operation":"piega","asset_id":2}]`)
	_, err = st.ApplyOperationAction(ctx, 1, r.ID, ops[0].ID, ActionStart, "op", "")
	must(t, err)
	for i := 0; i < 2; i++ {
		op, failed := st.RecordOperationQuantity(ctx, 1, r.ID, ops[0].ID, &QuantityInput{Good: 3, ClientID: "k-2"}, "op")
		must(t, failed)
		if op.Good != 3 {
			t.Errorf("operation entry sent %d times: %v good", i+1, op.Good)
		}
	}
	// Sent on the order, it reaches the operation, once too.
	for i := 0; i < 2; i++ {
		got, failed := st.RecordQuantity(ctx, 1, r.ID, &QuantityInput{Good: 4, ClientID: "k-3"}, "op")
		must(t, failed)
		if got.Good != 7 {
			t.Errorf("entry on the routed order sent %d times: %v good, want 7", i+1, got.Good)
		}
	}
	// The same id in another organization is another entry.
	other, err := st.CreateOrder(ctx, 2, &OrderInput{Code: strp("K")}, "tester", "", 0, "")
	must(t, err)
	_, err = st.ApplyAction(ctx, 2, other.ID, ActionStart, "op", "")
	must(t, err)
	if other, err = st.RecordQuantity(ctx, 2, other.ID, &QuantityInput{Good: 9, ClientID: "k-1"}, "op"); err != nil || other.Good != 9 {
		t.Errorf("the other organization's entry: %+v %v", other, err)
	}
	var n int
	must(t, conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM order_events WHERE kind = 'quantity'`).Scan(&n))
	if n != 5 {
		t.Errorf("%d entries recorded, want 5", n)
	}
}

// Two corrections at once cannot take the quantities below zero together.
func TestCorrectionsTogetherStayAboveZero(t *testing.T) {
	st, conn := testStore(t)
	ctx := context.Background()
	o := startedOrder(t, st, &OrderInput{Code: strp("Z"), AssetID: intp(1)})
	_, err := st.AddQuantity(ctx, 1, o.ID, 5, 0, "", "op")
	must(t, err)
	err = whileUncommitted(t, conn, func(tx *sql.Tx) error {
		_, failed := tx.ExecContext(ctx, `UPDATE production_orders SET good_qty = good_qty - 4 WHERE id = $1`, o.ID)
		return failed
	}, func() error {
		_, failed := st.AddQuantity(ctx, 1, o.ID, -4, 0, "", "op")
		return failed
	})
	if !IsValidation(err) {
		t.Errorf("a second correction of 4 out of 5: %v", err)
	}
	if o, _ = st.GetOrder(ctx, 1, o.ID); o.Good != 1 {
		t.Errorf("good %v, want 1", o.Good)
	}
}

// Counting on an operation and moving it take the order first, both: the
// two never wait for each other.
func TestOperationCounterWaitsOnTheOrderFirst(t *testing.T) {
	st, conn := testStore(t)
	ctx := context.Background()
	r, ops := routedOrder(t, st, &OrderInput{Code: strp("W")}, `[{"operation":"piega","asset_id":2,"total_tag_id":2}]`)
	_, err := st.ApplyOperationAction(ctx, 1, r.ID, ops[0].ID, ActionStart, "op", "")
	must(t, err)
	reading := func(v float64) error {
		_, _, failed := st.ApplyOperationCounter(ctx, OperationCounterReading{OperationID: ops[0].ID, Role: "total", TagID: 2, Value: v})
		return failed
	}
	must(t, reading(10))
	tx, err := conn.BeginTx(ctx, nil)
	must(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `SELECT 1 FROM production_orders WHERE id = $1 FOR UPDATE`, r.ID)
	must(t, err)
	done := make(chan error, 1)
	go func() { done <- reading(12) }()
	time.Sleep(200 * time.Millisecond)
	if _, err = tx.ExecContext(ctx, `SELECT 1 FROM production_order_operations WHERE id = $1 FOR UPDATE NOWAIT`, ops[0].ID); err != nil {
		t.Errorf("the reading holds the operation while it waits for the order: %v", err)
	}
	must(t, tx.Rollback())
	must(t, <-done)
}
