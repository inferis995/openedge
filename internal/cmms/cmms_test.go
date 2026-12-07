package cmms

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestWorkOrderStateMachine(t *testing.T) {
	// The technician's day: assigned, started, on hold for a part, resumed,
	// completed, closed by the supervisor.
	path := []struct{ action, to string }{
		{ActAssign, StatusAssigned}, {ActStart, StatusInProgress}, {ActHold, StatusOnHold}, {ActResume, StatusInProgress},
		{ActComplete, StatusCompleted}, {ActReopen, StatusInProgress}, {ActComplete, StatusCompleted}, {ActClose, StatusClosed},
	}
	s := StatusOpen
	for _, p := range path {
		to, err := Next(s, p.action)
		if err != nil || to != p.to {
			t.Fatalf("%s from %s: %s %v, want %s", p.action, s, to, err, p.to)
		}
		s = to
	}
	// What a state refuses.
	for _, c := range []struct{ from, action string }{
		{StatusOpen, ActComplete}, {StatusOpen, ActHold}, {StatusOnHold, ActComplete}, {StatusClosed, ActReopen},
		{StatusCompleted, ActCancel}, {StatusInProgress, ActCancel}, {StatusCancelled, ActStart}, {StatusClosed, ActAssign},
	} {
		_, err := Next(c.from, c.action)
		var te *TransitionError
		if !errors.As(err, &te) {
			t.Errorf("%s from %s allowed (%v)", c.action, c.from, err)
		}
	}
	if _, err := Next(StatusOpen, "teleport"); err == nil {
		t.Error("unknown action accepted")
	}
	if got := Allowed(StatusOpen); !reflect.DeepEqual(got, []string{ActAssign, ActStart, ActCancel}) {
		t.Errorf("allowed from open %v", got)
	}
	if got := Allowed(StatusClosed); got != nil {
		t.Errorf("allowed from closed %v", got)
	}
	// Stamps: started once, completion cleared by a reopen.
	t1, t2, t3 := time.Unix(100, 0), time.Unix(200, 0), time.Unix(300, 0)
	st := Stamps{}.Apply(ActStart, t1).Apply(ActHold, t2).Apply(ActStart, t3)
	if !st.StartedAt.Equal(t1) {
		t.Errorf("started %v", st.StartedAt)
	}
	st = st.Apply(ActComplete, t2)
	if st.CompletedAt == nil || st.Apply(ActReopen, t3).CompletedAt != nil {
		t.Error("completed and reopened")
	}
	if PriorityFromSeverity("critical") != "urgent" || PriorityFromSeverity("warning") != "high" || PriorityFromSeverity("info") != "medium" {
		t.Error("priority from severity")
	}
}

func TestMTBFAndMTTR(t *testing.T) {
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 0, 30) // 720 h
	h := func(x float64) time.Time { return from.Add(time.Duration(x * float64(time.Hour))) }
	ptr := func(x float64) *time.Time { t := h(x); return &t }
	repairs := []Repair{
		// Pump: three failures, repairs of 2 h, 4 h and 3 h (the third
		// never started in the app: from its opening).
		{AssetID: 1, Asset: "Pompa", Opened: h(10), Started: ptr(11), Completed: h(13)},
		{AssetID: 1, Asset: "Pompa", Opened: h(100), Started: ptr(100), Completed: h(104)},
		{AssetID: 1, Asset: "Pompa", Opened: h(500), Completed: h(503)},
		// UTA: one failure that began before the period: counted from its start.
		{AssetID: 2, Asset: "UTA", Opened: h(-10), Started: ptr(-5), Completed: h(1)},
		// Completed after the period: not counted.
		{AssetID: 2, Asset: "UTA", Opened: h(700), Completed: h(730)},
	}
	rel := ReliabilityOf(repairs, from, to)
	if len(rel) != 2 || rel[0].Asset != "Pompa" {
		t.Fatalf("%+v", rel)
	}
	p := rel[0]
	// MTTR = 9/3 = 3 h; MTBF = (720 − 9)/3 = 237 h; availability 98.75 %.
	if p.Failures != 3 || *p.MTTRHours != 3 || *p.MTBFHours != 237 || p.RepairHours != 9 || p.Availability != 98.75 {
		t.Errorf("pump %+v mttr %v mtbf %v", p, *p.MTTRHours, *p.MTBFHours)
	}
	u := rel[1]
	if u.Failures != 1 || *u.MTTRHours != 1 || *u.MTBFHours != 719 {
		t.Errorf("uta %+v", u)
	}
	now := h(600)
	b := BacklogOf([]BacklogItem{
		{Status: StatusOpen, Priority: "urgent", Created: h(576), Due: ptr(590)},
		{Status: StatusInProgress, Priority: "high", Created: h(552)},
		{Status: StatusClosed, Priority: "low", Created: h(0)},
	}, now)
	if b.Open != 2 || b.Overdue != 1 || b.ByPriority["urgent"] != 1 || b.AgeDays != 1.5 {
		t.Errorf("backlog %+v", b)
	}
}

func TestPlanEvaluation(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	days := 30
	cal := Plan{Kind: PlanCalendar, IntervalDays: &days, CreatedAt: now.AddDate(0, 0, -31)}
	cal.Evaluate(now, nil)
	if !cal.Due {
		t.Error("calendar plan created 31 days ago is due")
	}
	done := now.AddDate(0, 0, -10)
	cal.LastDoneAt = &done
	cal.Evaluate(now, nil)
	if cal.Due || !cal.DueAt.Equal(done.AddDate(0, 0, 30)) {
		t.Errorf("done 10 days ago: due %v at %v", cal.Due, cal.DueAt)
	}
	tag, every, last := 7, 500.0, 1200.0
	cur := 1650.0
	read := func(id int) (float64, bool) { return cur, id == tag }
	rh := Plan{Kind: PlanRunHours, IntervalValue: &every, LastValue: &last, tagID: &tag}
	rh.Evaluate(now, read)
	if rh.Due || *rh.Remaining != 50 {
		t.Errorf("450 of 500 hours: due %v remaining %v", rh.Due, *rh.Remaining)
	}
	cur = 1700
	rh.Evaluate(now, read)
	if !rh.Due {
		t.Error("500 hours run: due")
	}
	// The counter was reset to 520: counted from zero.
	cur = 520
	rh.Evaluate(now, read)
	if !rh.Due {
		t.Errorf("after a reset 520 ≥ 500: due (remaining %v)", *rh.Remaining)
	}
	// No reading yet: nothing due.
	first := Plan{Kind: PlanCycles, IntervalValue: &every, tagID: &tag}
	first.Evaluate(now, read)
	if first.Due || first.Reading == nil {
		t.Error("the first reading starts the count")
	}
}
