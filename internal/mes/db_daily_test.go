package mes

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

func isConflict(err error) bool {
	var c *ConflictError
	return errors.As(err, &c)
}

// A cancelled order leaves its machine free, says why, and can be taken back
// to where it was.
func TestOrderCancelledAndTakenBack(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	o := startedOrder(t, st, &OrderInput{Code: strp("C-1"), AssetID: intp(1), Quantity: floatp(10)})
	if _, err := st.ApplyAction(ctx, 1, o.ID, ActionCancel, "op", " "); ErrorCode(err) != "reason_required" {
		t.Fatalf("cancelled without a reason: %v", err)
	}
	o, err := st.ApplyAction(ctx, 1, o.ID, ActionCancel, "op", "cliente")
	must(t, err)
	if o.Status != StatusCancelled {
		t.Fatalf("status %s", o.Status)
	}
	if _, err = st.RecordQuantity(ctx, 1, o.ID, &QuantityInput{Good: 1}, "op"); !IsValidation(err) {
		t.Fatalf("pieces on a cancelled order: %v", err)
	}
	if _, err = st.UpdateOrder(ctx, 1, o.ID, &OrderInput{Quantity: floatp(5)}); !IsValidation(err) {
		t.Fatalf("a cancelled order changed: %v", err)
	}
	other := startedOrder(t, st, &OrderInput{Code: strp("C-2"), AssetID: intp(1)})
	if _, err = st.ApplyAction(ctx, 1, o.ID, ActionReopen, "op", ""); !isConflict(err) && !IsValidation(err) {
		t.Fatalf("taken back on a busy machine: %v", err)
	}
	_, err = st.ApplyAction(ctx, 1, other.ID, ActionComplete, "op", "")
	must(t, err)
	o, err = st.ApplyAction(ctx, 1, o.ID, ActionReopen, "op", "")
	must(t, err)
	if o.Status != StatusPaused {
		t.Fatalf("taken back: %s", o.Status)
	}
	// One never started goes back to the plan.
	p, err := st.CreateOrder(ctx, 1, &OrderInput{Code: strp("C-3")}, "t", "", 0, "")
	must(t, err)
	_, err = st.ApplyAction(ctx, 1, p.ID, ActionCancel, "op", "doppio")
	must(t, err)
	p, err = st.ApplyAction(ctx, 1, p.ID, ActionReopen, "op", "")
	must(t, err)
	if p.Status != StatusPlanned {
		t.Fatalf("never started, taken back: %s", p.Status)
	}
}

const twoSteps = `[{"name":"Taglio","asset_id":1},{"name":"Piega","asset_id":2}]`

// An operation completed too early is taken back while nothing after it has
// begun; the order cancelled with one in hand frees that machine too.
func TestOperationTakenBack(t *testing.T) {
	st, conn := testStore(t)
	ctx := context.Background()
	db.MigrateScheduling(ctx, conn)
	o, ops := routedOrder(t, st, &OrderInput{Code: strp("R-1"), AssetID: intp(1), Quantity: floatp(10)}, twoSteps)
	act := func(op int64, a, reason string) error {
		_, err := st.ApplyOperationAction(ctx, 1, o.ID, op, a, "op", reason)
		return err
	}
	status := func(i int) string {
		t.Helper()
		l, err := st.Operations(ctx, 1, o.ID)
		must(t, err)
		return l[i].Status
	}
	must(t, act(ops[0].ID, ActionStart, ""))
	must(t, act(ops[0].ID, ActionComplete, ""))
	if status(1) != OpReady {
		t.Fatalf("second %s", status(1))
	}
	must(t, act(ops[0].ID, ActionReopen, "mancano pezzi"))
	if status(0) != OpPaused || status(1) != OpPending {
		t.Fatalf("taken back: %s, %s", status(0), status(1))
	}
	must(t, act(ops[0].ID, ActionResume, ""))
	must(t, act(ops[0].ID, ActionComplete, ""))
	must(t, act(ops[1].ID, ActionStart, ""))
	if err := act(ops[0].ID, ActionReopen, "x"); !isConflict(err) {
		t.Fatalf("taken back with the next one running: %v", err)
	}
	// The last one completes the order; taking it back opens it again.
	must(t, act(ops[1].ID, ActionComplete, ""))
	got, err := st.GetOrder(ctx, 1, o.ID)
	must(t, err)
	if got.Status != StatusCompleted {
		t.Fatalf("order %s", got.Status)
	}
	must(t, act(ops[1].ID, ActionReopen, "x"))
	got, _ = st.GetOrder(ctx, 1, o.ID)
	if !Active(got.Status) || got.CompletedAt != nil {
		t.Fatalf("order after: %s %v", got.Status, got.CompletedAt)
	}
	_, err = st.ApplyAction(ctx, 1, o.ID, ActionCancel, "op", "basta")
	must(t, err)
	startedOrder(t, st, &OrderInput{Code: strp("R-2"), AssetID: intp(2)})
	if _, err = st.ApplyAction(ctx, 1, o.ID, ActionReopen, "op", ""); !isConflict(err) && !IsValidation(err) {
		t.Fatalf("taken back with its machine busy: %v", err)
	}
}

// An order that knows no tag counts with its machine's.
func TestOrderTakesTheMachineCounters(t *testing.T) {
	st, conn := testStore(t)
	_, err := conn.ExecContext(context.Background(), `INSERT INTO machine_counters (org_id, asset_id, good_tag_id, scrap_tag_id, counter_max) VALUES (1, 1, 1, 2, 65535)`)
	must(t, err)
	o := startedOrder(t, st, &OrderInput{Code: strp("ERP-1"), AssetID: intp(1)})
	if o.GoodTagID == nil || *o.GoodTagID != 1 || o.ScrapTagID == nil || *o.ScrapTagID != 2 || o.CounterMax != 65535 {
		t.Fatalf("counters %+v", o)
	}
	o = startedOrder(t, st, &OrderInput{Code: strp("OWN-1"), AssetID: intp(2), GoodTagID: intp(3)})
	if *o.GoodTagID != 3 {
		t.Fatalf("its own tag replaced: %v", *o.GoodTagID)
	}
}

// The report adds up counters and entries by shift, order, item, machine,
// operator and reason; a routing's good pieces are its last stage's.
func TestProductionReport(t *testing.T) { //nolint:gocyclo // one story, told in order
	st, conn := testStore(t)
	ctx := context.Background()
	at := time.Now().UTC().Truncate(time.Hour).Add(-3 * time.Hour)
	st.Now = func() time.Time { return at }
	var burr int
	must(t, conn.QueryRowContext(context.Background(), `INSERT INTO quality_defect_codes (org_id, code, name) VALUES (1, 'BAVA', 'Bava') RETURNING id`).Scan(&burr))
	var foreign int
	must(t, conn.QueryRowContext(context.Background(), `INSERT INTO quality_defect_codes (org_id, code, name) VALUES (2, 'X', 'X') RETURNING id`).Scan(&foreign))
	o := startedOrder(t, st, &OrderInput{Code: strp("A"), Item: strp("ART"), AssetID: intp(1), Quantity: floatp(100), GoodTagID: intp(1), ScrapTagID: intp(2)})
	for _, r := range []struct {
		tag  int
		role string
		v    float64
	}{{1, "good", 0}, {2, "scrap", 0}, {1, "good", 40}, {2, "scrap", 3}} {
		_, err := st.ApplyCounter(ctx, CounterReading{OrderID: o.ID, Role: r.role, TagID: r.tag, Value: r.v})
		must(t, err)
	}
	at = at.Add(time.Hour)
	if _, err := st.RecordQuantity(ctx, 1, o.ID, &QuantityInput{Scrap: 1, DefectID: foreign}, "anna"); !IsValidation(err) {
		t.Fatalf("another organization's reason: %v", err)
	}
	_, err := st.RecordQuantity(ctx, 1, o.ID, &QuantityInput{Good: 5, Scrap: 2, Rework: 4, DefectID: burr}, "anna")
	must(t, err)
	r, ops := routedOrder(t, st, &OrderInput{Code: strp("B"), Item: strp("ART"), Quantity: floatp(20)}, `[{"name":"Taglio","asset_id":2},{"name":"Fine"}]`)
	for i, op := range ops {
		_, err = st.ApplyOperationAction(ctx, 1, r.ID, op.ID, ActionStart, "op", "")
		must(t, err)
		_, err = st.RecordOperationQuantity(ctx, 1, r.ID, op.ID, &QuantityInput{Good: 10 - float64(i), Scrap: 1}, "bruno")
		must(t, err)
		_, err = st.ApplyOperationAction(ctx, 1, r.ID, op.ID, ActionComplete, "op", "")
		must(t, err)
	}
	rep := func(by string) map[string]ProductionRow {
		t.Helper()
		p, perr := st.Production(ctx, 1, &ProductionQuery{GroupBy: by, From: at.Add(-5 * time.Hour), To: at.Add(time.Hour)})
		must(t, perr)
		if p.Total.Good != 54 || p.Total.Scrap != 7 || p.Total.Rework != 4 {
			t.Fatalf("%s: total %+v", by, p.Total)
		}
		out := map[string]ProductionRow{}
		for _, x := range p.Rows {
			out[x.Label+"|"+x.Key] = x
		}
		return out
	}
	if m := rep("shift"); len(m) != 1 && len(m) != 2 {
		t.Fatalf("shift %+v", m)
	}
	if m := rep("hour"); len(m) != 2 {
		t.Fatalf("hour %+v", m)
	}
	rep("day")
	if m := rep("item"); m["|ART"].Good != 54 || *m["|ART"].Planned != 120 || *m["|ART"].Made != 54 {
		t.Fatalf("item %+v", m)
	}
	if m := rep("machine"); m["Pressa 1|1"].Good != 45 || m["Pressa 2|2"].Good != 10 || m["|0"].Good != 9 {
		t.Fatalf("machine %+v", m)
	}
	if m := rep("operator"); m["|anna"].Good != 5 || m["|bruno"].Good != 9 || m["|bruno"].Scrap != 2 {
		t.Fatalf("operator %+v", m)
	}
	if m := rep("reason"); m["Bava|BAVA"].Scrap != 2 || m["|"].Scrap != 5 {
		t.Fatalf("reason %+v", m)
	}
	if len(rep("order")) != 2 {
		t.Fatal("orders")
	}
	// The same in a scheduled report: the shifts, then the reasons.
	b, err := renderSection(ctx, &reports.SectionEnv{DB: conn, OrgID: 1, From: at.Add(-5 * time.Hour), To: at.Add(time.Hour), Language: "it"},
		&reports.Section{Type: SectionProduction}, SectionProduction, "")
	must(t, err)
	if len(b.Tables) != 2 || len(b.Tiles) != 5 || *b.Tiles[0].Num != 54 || len(b.Tables[1].Rows) != 2 {
		t.Fatalf("section %+v", b)
	}
	if _, err = st.Production(ctx, 1, &ProductionQuery{GroupBy: "size"}); !IsValidation(err) {
		t.Fatalf("group_by: %v", err)
	}
	other, err := st.Production(ctx, 2, &ProductionQuery{GroupBy: "order", From: at.Add(-5 * time.Hour), To: at.Add(time.Hour)})
	must(t, err)
	if len(other.Rows) != 0 {
		t.Fatalf("another organization sees %+v", other.Rows)
	}
	evs, err := st.OrderEvents(ctx, 1, o.ID)
	must(t, err)
	found := false
	for i := range evs {
		found = found || (evs[i].ReworkDelta == 4 && evs[i].Defect != "")
	}
	if !found {
		t.Fatalf("events %+v", evs)
	}
}

// A stop corrected, split, voided: no minute twice, all of it written down,
// the losses following.
func TestDowntimeCorrected(t *testing.T) { //nolint:gocyclo // one story, told in order
	st, conn := testStore(t)
	ctx := context.Background()
	base := time.Now().UTC().Truncate(time.Second).Add(-100 * time.Hour)
	h := func(n float64) time.Time { return base.Add(time.Duration(n * float64(time.Hour))) }
	tp := func(v time.Time) *time.Time { return &v }
	e, err := st.RecordDowntime(ctx, 1, 1, h(0), h(2), 0, "", "op")
	must(t, err)
	if _, err = st.RecordDowntime(ctx, 1, 1, h(1), h(3), 0, "", "op"); !isConflict(err) {
		t.Fatalf("a stop over another: %v", err)
	}
	next, err := st.RecordDowntime(ctx, 1, 1, h(3), h(4), 0, "", "op")
	must(t, err)
	if _, err = st.EditDowntime(ctx, 1, e.ID, &DowntimeEdit{EndAt: tp(h(1))}, "capo"); ErrorCode(err) != "reason_required" {
		t.Fatalf("corrected without a reason: %v", err)
	}
	for _, bad := range []DowntimeEdit{{EndAt: tp(h(3.5))}, {EndAt: tp(h(-1))}, {StartAt: tp(time.Now().Add(time.Hour))}, {}} {
		bad.Reason = "x"
		if _, err = st.EditDowntime(ctx, 1, e.ID, &bad, "capo"); !isConflict(err) && !IsValidation(err) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	if _, err = st.EditDowntime(ctx, 2, e.ID, &DowntimeEdit{EndAt: tp(h(1)), Reason: "x"}, "capo"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another organization: %v", err)
	}
	loss := func(id int64) (n int, minutes float64) {
		t.Helper()
		must(t, conn.QueryRowContext(context.Background(), `SELECT COUNT(*), COALESCE(SUM(duration_min), 0) FROM oee_loss_events WHERE source = 'downtime' AND source_ref = $1`, id).Scan(&n, &minutes))
		return n, minutes
	}
	e, err = st.EditDowntime(ctx, 1, e.ID, &DowntimeEdit{StartAt: tp(h(0.5)), EndAt: tp(h(2.5)), Reason: "orologio"}, "capo")
	must(t, err)
	if e.Seconds != 7200 {
		t.Fatalf("corrected %+v", e)
	}
	first, second, err := st.SplitDowntime(ctx, 1, e.ID, h(1), "", "capo")
	must(t, err)
	if !first.EndAt.Equal(h(1)) || !second.StartAt.Equal(h(1)) || !second.EndAt.Equal(h(2.5)) || second.Justified {
		t.Fatalf("split %+v %+v", first, second)
	}
	if _, _, err = st.SplitDowntime(ctx, 1, e.ID, h(2), "", "capo"); !IsValidation(err) {
		t.Fatalf("split outside: %v", err)
	}
	if n, m := loss(second.ID); n != 1 || m != 90 {
		t.Fatalf("losses of an old stop: %d, %v min", n, m)
	}
	must(t, st.VoidDowntime(ctx, 1, next.ID, "mai avvenuto", "capo"))
	if _, err = st.GetDowntime(ctx, 1, next.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("voided still there: %v", err)
	}
	if n, _ := loss(next.ID); n != 0 {
		t.Fatal("losses of a voided stop")
	}
	open, err := st.OpenStop(ctx, 1, 2, h(98), "off")
	must(t, err)
	if err = st.VoidDowntime(ctx, 1, open, "x", "capo"); !IsValidation(err) {
		t.Fatalf("open voided: %v", err)
	}
	a, b, err := st.SplitDowntime(ctx, 1, open, h(99), "", "capo")
	must(t, err)
	if a.EndAt == nil || b.EndAt != nil {
		t.Fatalf("open split %+v %+v", a, b)
	}
	list, err := st.DowntimeChanges(ctx, 1, &ChangeFilter{AssetID: 1})
	must(t, err)
	if len(list) != 3 || list[0].Action != StopVoided || list[0].After != nil || list[0].Before.Seconds != 3600 ||
		list[2].Action != StopCorrected || list[2].Reason != "orologio" || list[2].After == nil {
		raw, _ := json.Marshal(list)
		t.Fatalf("changes %s", raw)
	}
	if l, _ := st.DowntimeChanges(ctx, 2, &ChangeFilter{}); len(l) != 0 {
		t.Fatal("another organization sees the changes")
	}
}

func TestMicroStopsCountedOnce(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	at := time.Now().UTC().Truncate(time.Hour).Add(-time.Hour)
	for _, s := range []time.Duration{0, 200 * time.Millisecond, time.Minute} {
		must(t, st.RecordMicroStop(ctx, 1, 1, at.Add(s), at.Add(s+10*time.Second)))
	}
	l, err := st.ListMicroStops(ctx, 1, 0, at, at.Add(time.Hour), nil)
	must(t, err)
	if len(l) != 1 || l[0].Stops != 2 || l[0].Seconds != 20 {
		t.Fatalf("%+v", l)
	}
}
