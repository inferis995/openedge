package labor

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/mesroles"
	"github.com/ralph/industrial-edge-middleware/internal/qms/qmstest"
)

// Labor time against Postgres, on a clock the test moves: two operators on
// one operation, credited and costed; one operator on two machines at once
// under the split rule; the shift's end warns then stops an open entry; a
// supervisor's correction with its reason (the record append-only), and an
// operator who cannot correct; who sees whose time; efficiency against the
// routing's standard; the totals an ERP confirmation carries; another
// organization reaching none of it.

type laborFix struct {
	t        *testing.T
	ctx      context.Context
	db       *sql.DB
	st       *Store
	now      time.Time
	op1, op2 int64
	order    int64
	events   []string
	notified []string
}

func mustL(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func eq(t *testing.T, what string, got interface{}, want string) {
	t.Helper()
	if s := fmt.Sprint(got); s != want {
		t.Errorf("%s: %s, want %s", what, s, want)
	}
}

func (f *laborFix) advance(d time.Duration) { f.now = f.now.Add(d) }

func (f *laborFix) caller(uid int, name string, admin bool) *Caller {
	f.t.Helper()
	scope, err := mesroles.ScopeOf(f.ctx, f.db, 1, uid, mesroles.LaborSupervisor, admin)
	mustL(f.t, err)
	v := &Viewer{UserID: uid, Admin: admin, Supervisor: scope}
	if op, err := f.st.OperatorOfUser(f.ctx, 1, uid, false); err == nil {
		v.OperatorID = op.ID
	}
	return &Caller{UserID: uid, Name: name, Viewer: v}
}

func TestLaborTime(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Rome")
	f := &laborFix{t: t, ctx: context.Background(), db: qmstest.Open(t), now: time.Date(2026, 12, 7, 10, 0, 0, 0, loc)}
	f.st = &Store{DB: f.db, Now: func() time.Time { return f.now },
		Hooks: Hooks{Changed: func(org int, e *Entry, ev string) { f.events = append(f.events, ev) },
			Notify: func(_ context.Context, org int, users []int, subject, _, _ string) {
				f.notified = append(f.notified, fmt.Sprintf("%v %s", users, subject))
			}}}
	ctx := f.ctx
	// A shift 06:00–14:00 every day; an order on Pressa 1 with two
	// operations (setup 10 min, 60 s a piece; 10 pieces made of the first).
	_, err := f.db.ExecContext(ctx, `INSERT INTO shifts (org_id, name, start_time, end_time, weekdays, active) VALUES (1, 'Mattina', '06:00', '14:00', '{0,1,2,3,4,5,6}', true)`)
	mustL(t, err)
	mustL(t, f.db.QueryRowContext(ctx, `INSERT INTO production_orders (org_id, code, item, quantity, asset_id, status, good_qty, scrap_qty)
		VALUES (1, 'OP-77', 'ART-7', 10, 1, 'running', 9, 1) RETURNING id`).Scan(&f.order))
	mustL(t, f.db.QueryRowContext(ctx, `INSERT INTO production_order_operations (org_id, order_id, position, seq, stage, name, asset_id,
		setup_time_s, run_time_s, quantity, status, good_qty, scrap_qty) VALUES (1, $1, 1, 10, 1, 'Pressatura', 1, 600, 60, 10, 'running', 9, 1)
		RETURNING id`, f.order).Scan(&f.op1))
	mustL(t, f.db.QueryRowContext(ctx, `INSERT INTO production_order_operations (org_id, order_id, position, seq, stage, name, asset_id,
		setup_time_s, run_time_s, quantity, status) VALUES (1, $1, 2, 20, 2, 'Montaggio', 2, 0, 30, 10, 'ready') RETURNING id`, f.order).Scan(&f.op2))

	acts, err := f.st.ListActivities(ctx, 1, false)
	mustL(t, err)
	eq(t, "default activities", len(acts), "7")

	f.twoOperators()
	f.splitRule()
	f.shiftEnd()
	f.corrections()
	f.privacy()
	f.efficiencyAndTotals()
	f.isolation()
	f.workEnded()
	eq(t, "namespace events", len(f.events) > 6, "true")
}

// The operation completed: who was clocked on it is stopped; then the order
// completed: everything still open on it. Another organization stops none.
func (f *laborFix) workEnded() {
	t, ctx, st := f.t, f.ctx, f.st
	f.advance(time.Minute)
	_, err := st.Clock(ctx, 1, &ClockInput{Action: "in", OperationID: &f.op1}, f.caller(2, "bob", false))
	mustL(t, err)
	_, err = st.Clock(ctx, 1, &ClockInput{Action: "in", OperationID: &f.op2}, f.caller(3, "carla", false))
	mustL(t, err)
	n, err := st.StopOnWork(ctx, 2, f.order, 0)
	mustL(t, err)
	eq(t, "another organization stops nothing", n, "0")
	f.advance(10 * time.Minute)
	n, err = st.StopOnWork(ctx, 1, f.order, f.op1)
	mustL(t, err)
	eq(t, "the completed operation's crew stopped", n, "1")
	var reason string
	mustL(t, f.db.QueryRowContext(ctx, `SELECT stop_reason FROM labor_entries WHERE operation_id = $1 ORDER BY id DESC LIMIT 1`, f.op1).Scan(&reason))
	eq(t, "why", reason, StopOperationEnded)
	n, err = st.StopOnWork(ctx, 1, f.order, 0)
	mustL(t, err)
	eq(t, "the order's rest stopped when it ends", n, "1")
	var open int
	mustL(t, f.db.QueryRowContext(ctx, `SELECT count(*) FROM labor_entries WHERE order_id = $1 AND end_at IS NULL AND NOT voided`, f.order).Scan(&open))
	eq(t, "nobody left clocked on the order", open, "0")
}

func (f *laborFix) twoOperators() {
	t, ctx, st := f.t, f.ctx, f.st
	bob, carla := f.caller(2, "bob", false), f.caller(3, "carla", false)
	_, err := st.Clock(ctx, 1, &ClockInput{Action: "in", Activity: "production"}, bob)
	eq(t, "production needs an operation", IsValidation(err), "true")
	r, err := st.Clock(ctx, 1, &ClockInput{Action: "in", OperationID: &f.op1, Source: "panel"}, bob)
	mustL(t, err)
	eq(t, "bob's operator made on the first clocking", r.Operator.Name, "Bob Bianchi")
	e := r.Started[0]
	eq(t, "the operation's order, machine and area", fmt.Sprint(*e.OrderID == f.order, " ", *e.AssetID, " ", *e.AreaID), "true 1 1")
	eq(t, "shift end recorded", e.ShiftEnd != nil && e.ShiftEnd.Equal(time.Date(2026, 12, 7, 14, 0, 0, 0, f.now.Location())), "true")
	again, err := st.Clock(ctx, 1, &ClockInput{Action: "in", OperationID: &f.op1}, bob)
	mustL(t, err)
	eq(t, "clocking twice is the same entry", again.Started[0].ID == e.ID, "true")
	_, err = st.Clock(ctx, 1, &ClockInput{Action: "in", OperationID: &f.op1}, carla)
	mustL(t, err)
	crew, err := st.CrewOn(ctx, 1, 1, 0)
	mustL(t, err)
	eq(t, "two operators on the machine", len(crew), "2")
	f.advance(30 * time.Minute)
	bob = f.caller(2, "bob", false)
	r, err = st.Clock(ctx, 1, &ClockInput{Action: "out", OperationID: &f.op1}, bob)
	mustL(t, err)
	eq(t, "bob out: 30 min credited", r.Stopped[0].CreditedS, "1800")
	_, err = st.Clock(ctx, 1, &ClockInput{Action: "out"}, f.caller(3, "carla", false))
	mustL(t, err)
	_, err = st.Clock(ctx, 1, &ClockInput{Action: "out"}, bob)
	eq(t, "nothing open to clock out of", IsValidation(err), "true")
}

func (f *laborFix) splitRule() {
	t, ctx, st := f.t, f.ctx, f.st
	dario := f.caller(4, "dario", false)
	_, err := st.Clock(ctx, 1, &ClockInput{Action: "in", OperationID: &f.op1}, dario)
	mustL(t, err)
	f.advance(20 * time.Minute)
	_, err = st.Clock(ctx, 1, &ClockInput{Action: "in", OperationID: &f.op2}, f.caller(4, "dario", false))
	mustL(t, err)
	f.advance(40 * time.Minute)
	r, err := st.Clock(ctx, 1, &ClockInput{Action: "out"}, f.caller(4, "dario", false))
	mustL(t, err)
	got := map[int64]float64{}
	for i := range r.Stopped {
		got[*r.Stopped[i].OperationID] = r.Stopped[i].CreditedS
	}
	// 20 min alone on op1, then 40 min shared: op1 20+20, op2 20.
	eq(t, "split: one operator on two machines", fmt.Sprint(got[f.op1]/60, " ", got[f.op2]/60), "40 20")
	// Exclusive: clocking on the second stops the first.
	s, _ := st.GetSettings(ctx, 1)
	s.SplitRule = RuleExclusive
	mustL(t, st.PutSettings(ctx, 1, &s))
	_, err = st.Clock(ctx, 1, &ClockInput{Action: "in", Activity: "cleaning"}, f.caller(4, "dario", false))
	mustL(t, err)
	f.advance(5 * time.Minute)
	r, err = st.Clock(ctx, 1, &ClockInput{Action: "in", Activity: "training"}, f.caller(4, "dario", false))
	mustL(t, err)
	eq(t, "exclusive: the cleaning stopped", len(r.Stopped) == 1 && r.Stopped[0].Activity == "cleaning", "true")
	f.advance(5 * time.Minute)
	_, err = st.Clock(ctx, 1, &ClockInput{Action: "out"}, f.caller(4, "dario", false))
	mustL(t, err)
	s.SplitRule = RuleSplit
	mustL(t, st.PutSettings(ctx, 1, &s))
}

func (f *laborFix) shiftEnd() {
	t, ctx, st := f.t, f.ctx, f.st
	// 13:30: bob clocks in; the shift ends at 14:00.
	f.now = time.Date(2026, 12, 7, 13, 30, 0, 0, f.now.Location())
	r, err := st.Clock(ctx, 1, &ClockInput{Action: "in", OperationID: &f.op1}, f.caller(2, "bob", false))
	mustL(t, err)
	id := r.Started[0].ID
	f.advance(15 * time.Minute)
	rep, err := st.RunShiftEnd(ctx, nil)
	mustL(t, err)
	eq(t, "nothing yet at 13:45", rep.Stopped+rep.Warned, "0")
	f.advance(6 * time.Minute)
	rep, err = st.RunShiftEnd(ctx, nil)
	mustL(t, err)
	eq(t, "warned ten minutes before", fmt.Sprint(rep.Warned, " ", f.notified), "1 [[2] Fine turno]")
	rep, _ = st.RunShiftEnd(ctx, nil)
	eq(t, "warned once", rep.Warned, "0")
	f.advance(20 * time.Minute)
	rep, err = st.RunShiftEnd(ctx, map[int]bool{1: true})
	mustL(t, err)
	eq(t, "an organization without the module is skipped", rep.Stopped, "0")
	rep, err = st.RunShiftEnd(ctx, nil)
	mustL(t, err)
	eq(t, "stopped", rep.Stopped, "1")
	e, err := st.GetEntry(ctx, 1, id)
	mustL(t, err)
	eq(t, "at the shift's end, automatically", fmt.Sprint(e.EndAt.In(f.now.Location()).Format("15:04"), " ", e.AutoStopped, " ", e.StopReason, " ", e.CreditedS/60),
		"14:00 true shift_end 30")
}

func (f *laborFix) corrections() {
	t, ctx, st := f.t, f.ctx, f.st
	list, err := st.ListEntries(ctx, 1, &EntryFilter{}, &Viewer{Admin: true})
	mustL(t, err)
	var bobs *Entry
	for i := range list {
		if list[i].Operator == "Bob Bianchi" && list[i].AutoStopped {
			bobs = &list[i]
		}
	}
	if bobs == nil {
		t.Fatal("bob's auto-stopped entry")
	}
	end := bobs.StartAt.Add(20 * time.Minute)
	_, err = st.Correct(ctx, 1, bobs.ID, &CorrectInput{EndAt: &end, Reason: "ok"}, f.caller(3, "carla", false))
	eq(t, "a reason of at least 3 characters", IsValidation(err), "true")
	_, err = st.Correct(ctx, 1, bobs.ID, &CorrectInput{EndAt: &end, Reason: "uscito prima"}, f.caller(3, "carla", false))
	eq(t, "an operator cannot correct", errors.Is(err, ErrForbidden), "true")
	// Carla supervises area 2 only: not bob's machine (area 1).
	_, err = mesroles.Add(ctx, f.db, 1, 3, mesroles.LaborSupervisor, intp(2))
	mustL(t, err)
	_, err = st.Correct(ctx, 1, bobs.ID, &CorrectInput{EndAt: &end, Reason: "uscito prima"}, f.caller(3, "carla", false))
	eq(t, "a supervisor of another area cannot", errors.Is(err, ErrForbidden), "true")
	_, err = mesroles.Add(ctx, f.db, 1, 3, mesroles.LaborSupervisor, intp(1))
	mustL(t, err)
	e, err := st.Correct(ctx, 1, bobs.ID, &CorrectInput{EndAt: &end, Reason: "uscito prima per visita medica"}, f.caller(3, "carla", false))
	mustL(t, err)
	eq(t, "corrected to 20 min", fmt.Sprint(e.CreditedS/60, " ", e.Corrected), "20 true")
	ch, err := st.Changes(ctx, 1, bobs.ID)
	mustL(t, err)
	eq(t, "the correction kept with its reason, before and after", len(ch) == 1 && ch[0].Reason == "uscito prima per visita medica" &&
		strings.Contains(string(ch[0].Before), "credited_s") && ch[0].By == "carla", "true")
	_, err = f.db.ExecContext(ctx, `UPDATE labor_entry_changes SET reason = 'rewritten'`)
	eq(t, "corrections are append-only", err != nil && strings.Contains(err.Error(), "append-only"), "true")
	// A forgotten clocking added by the supervisor, then voided.
	s, en := f.now.Add(-3*time.Hour), f.now.Add(-2*time.Hour)
	bobOp, _ := st.OperatorOfUser(ctx, 1, 2, false)
	added, err := st.AddEntry(ctx, 1, &CorrectInput{OperatorID: bobOp.ID, Activity: "cleaning", AssetID: intp(1), StartAt: &s, EndAt: &en,
		Reason: "timbratura dimenticata"}, f.caller(3, "carla", false))
	mustL(t, err)
	eq(t, "added", fmt.Sprint(added.CreditedS/60, " ", added.Source), "60 supervisor")
	v, err := st.Correct(ctx, 1, added.ID, &CorrectInput{Void: true, Reason: "doppia"}, f.caller(1, "alice", true))
	mustL(t, err)
	eq(t, "voided", fmt.Sprint(v.Voided, " ", v.CreditedS), "true 0")
}

func intp(i int) *int { return &i }

func (f *laborFix) privacy() {
	t, ctx, st := f.t, f.ctx, f.st
	bob := f.caller(2, "bob", false)
	own, err := st.ListEntries(ctx, 1, &EntryFilter{}, bob.Viewer)
	mustL(t, err)
	others := 0
	for i := range own {
		e := &own[i]
		if e.Operator != "Bob Bianchi" {
			others++
		}
		if e.Cost != nil {
			t.Error("an operator sees no cost")
		}
	}
	eq(t, "bob sees only his own", fmt.Sprint(len(own) > 0, " ", others), "true 0")
	carla := f.caller(3, "carla", false)
	sup, err := st.ListEntries(ctx, 1, &EntryFilter{}, carla.Viewer)
	mustL(t, err)
	eq(t, "carla supervises areas 1 and 2: everyone's on those machines", len(sup) > len(own), "true")
	adm, err := st.ListEntries(ctx, 1, &EntryFilter{}, &Viewer{Admin: true})
	mustL(t, err)
	eq(t, "the administrator sees costs", adm[0].Cost != nil, "true")
	sum, err := st.Summary(ctx, 1, "operator", f.now.Add(-24*time.Hour), f.now.Add(time.Hour), bob.Viewer)
	mustL(t, err)
	eq(t, "bob's summary is his own", len(sum) == 1 && sum[0].Label == "Bob Bianchi" && sum[0].Cost == nil, "true")
	ops, err := st.ListOperators(ctx, 1, false)
	mustL(t, err)
	for i := range ops {
		if ops[i].Rate != nil || ops[i].HourlyRate != nil {
			t.Error("rates only for administrators")
		}
	}
}

func (f *laborFix) efficiencyAndTotals() {
	t, ctx, st := f.t, f.ctx, f.st
	// A rate: 30 €/h for the role of carla, 40 €/h of bob's own.
	r, err := st.SaveRole(ctx, 1, 0, &Role{Key: "operatore", Name: "Operatore", HourlyRate: floatp(30)})
	mustL(t, err)
	bobOp, _ := st.OperatorOfUser(ctx, 1, 2, false)
	carlaOp, _ := st.OperatorOfUser(ctx, 1, 3, false)
	bobOp.HourlyRate = floatp(40)
	_, err = st.SaveOperator(ctx, 1, bobOp.ID, bobOp)
	mustL(t, err)
	carlaOp.RoleID = &r.ID
	_, err = st.SaveOperator(ctx, 1, carlaOp.ID, carlaOp)
	mustL(t, err)
	e, err := st.Efficiency(ctx, 1, f.order, true)
	mustL(t, err)
	op := e.Operations[0]
	// Standard (600 + 60 × 10) × 1 = 1200 s; actual: bob 30 + 20 (corrected),
	// carla 30, dario 40 min = 120 min.
	eq(t, "operation 10: standard and actual", fmt.Sprint(op.StandardS, " ", op.ActualS/60, " ", op.Operators), "1200 120 3")
	eq(t, "efficiency", math.Round(*op.Efficiency*10)/10, "16.7")
	// Cost: bob 50 min × 40 + carla 30 × 30 + dario 40 × 0 (no rate) = 33.33 + 15 = 48.33.
	eq(t, "cost", *op.Cost, "48.33")
	noCost, _ := st.Efficiency(ctx, 1, f.order, false)
	eq(t, "no cost without the right", noCost.Cost == nil && noCost.Operations[0].Cost == nil, "true")
	tot, err := Totals(ctx, f.db, 1, f.order, f.op1)
	mustL(t, err)
	eq(t, "ERP totals of the operation", fmt.Sprint(tot.Hours, " ", tot.SetupHours, " ", tot.Operators), "2 0 3")
	all, err := Totals(ctx, f.db, 1, f.order, 0)
	mustL(t, err)
	eq(t, "of the order", all.Hours, "2.33")
	var b strings.Builder
	list, _ := st.ListEntries(ctx, 1, &EntryFilter{OrderID: f.order}, &Viewer{Admin: true})
	mustL(t, WriteCSV(&b, list, true, time.UTC, ';'))
	eq(t, "CSV with costs, Italian decimals", strings.Contains(b.String(), "costo") && strings.Contains(b.String(), ",00"), "true")
	b.Reset()
	mustL(t, WriteCSV(&b, list, false, time.UTC, ';'))
	eq(t, "CSV without costs", strings.Contains(b.String(), "costo"), "false")
}

func floatp(v float64) *float64 { return &v }

func (f *laborFix) isolation() {
	t, ctx, st := f.t, f.ctx, f.st
	eve := &Caller{UserID: 5, Name: "eve", Viewer: &Viewer{UserID: 5, Admin: true}}
	_, err := st.Clock(ctx, 2, &ClockInput{Action: "in", OperationID: &f.op1}, eve)
	eq(t, "another organization's operation", IsValidation(err), "true")
	_, err = st.Clock(ctx, 2, &ClockInput{Action: "in", Activity: "maintenance", WorkOrderID: int64p(1)}, eve)
	eq(t, "another organization's work order", IsValidation(err), "true")
	_, err = st.Clock(ctx, 2, &ClockInput{Action: "in", Activity: "cleaning", AssetID: intp(1)}, eve)
	eq(t, "another organization's machine", IsValidation(err), "true")
	list, err := st.ListEntries(ctx, 2, &EntryFilter{}, eve.Viewer)
	mustL(t, err)
	eq(t, "none of ours", len(list), "0")
	_, err = st.Efficiency(ctx, 2, f.order, true)
	eq(t, "another organization's order", errors.Is(err, ErrNotFound), "true")
	_, err = st.OperatorByBadge(ctx, 2, "x")
	eq(t, "unknown badge", IsValidation(err), "true")
	_, err = st.Clock(ctx, 1, &ClockInput{Action: "in", OperatorID: 999}, f.caller(2, "bob", false))
	eq(t, "an unknown operator", errors.Is(err, ErrNotFound), "true")
}

func int64p(v int64) *int64 { return &v }
