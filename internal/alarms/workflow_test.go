package alarms

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// The ISA-18.2 lifecycle: every state reachable by the transitions the
// standard draws, and the ones it does not draw refused.
func TestLifecycleStateMachine(t *testing.T) {
	type step struct {
		action string
		want   string
		err    error
	}
	cases := []struct {
		name        string
		ackRequired bool
		steps       []step
	}{
		{"acknowledged then cleared", true, []step{
			{ActRaise, StateUnacked, nil}, {ActAck, StateAcked, nil}, {ActClear, StateNormal, nil}}},
		{"cleared then acknowledged", true, []step{
			{ActRaise, StateUnacked, nil}, {ActClear, StateRTNUnacked, nil}, {ActAck, StateNormal, nil}}},
		{"no acknowledgement needed once back to normal", false, []step{
			{ActRaise, StateUnacked, nil}, {ActClear, StateNormal, nil}, {ActAck, StateNormal, ErrNothingToAck}}},
		{"acknowledged twice", true, []step{
			{ActRaise, StateUnacked, nil}, {ActAck, StateAcked, nil}, {ActAck, StateAcked, ErrNothingToAck}}},
		{"raised twice", true, []step{{ActRaise, StateUnacked, nil}, {ActRaise, StateUnacked, ErrAlreadyActive}}},
		{"cleared twice", true, []step{
			{ActRaise, StateUnacked, nil}, {ActClear, StateRTNUnacked, nil}, {ActClear, StateRTNUnacked, ErrNotActive}}},
		{"closed by an operator", true, []step{
			{ActRaise, StateUnacked, nil}, {ActClose, StateNormal, nil}, {ActClose, StateNormal, ErrClosed}}},
		{"closed while waiting for its acknowledgement", true, []step{
			{ActRaise, StateUnacked, nil}, {ActClear, StateRTNUnacked, nil}, {ActClose, StateNormal, nil}}},
	}
	for _, c := range cases {
		o := Occurrence{AckRequired: c.ackRequired}
		for i, s := range c.steps {
			next, err := Apply(o, s.action)
			if !errors.Is(err, s.err) {
				t.Fatalf("%s, step %d (%s): error %v, want %v", c.name, i, s.action, err, s.err)
			}
			if err == nil {
				o = next
			}
			if got := o.State(); got != s.want {
				t.Fatalf("%s, step %d (%s): state %s, want %s", c.name, i, s.action, got, s.want)
			}
		}
	}
}

func TestOverlayHidesTheCoreState(t *testing.T) {
	o := Occurrence{Active: true, AckRequired: true}
	for _, c := range []struct {
		oos, shelved, design bool
		want                 string
	}{
		{false, false, false, StateUnacked},
		{false, false, true, StateSuppressed},
		{false, true, true, StateShelved},
		{true, true, true, StateOutOfService},
	} {
		o.Hidden = Overlay(c.oos, c.shelved, c.design)
		if got := o.State(); got != c.want {
			t.Errorf("%+v: %s, want %s", c, got, c.want)
		}
		if o.CoreState() != StateUnacked {
			t.Errorf("the core state changed under the overlay: %s", o.CoreState())
		}
	}
	// Out of service cannot be acknowledged from the console.
	o.Hidden = HiddenOutOfService
	if _, err := Apply(o, ActAck); !errors.Is(err, ErrOutOfService) {
		t.Errorf("ack out of service: %v", err)
	}
	// A shelved alarm can be.
	o.Hidden = HiddenShelved
	if n, err := Apply(o, ActAck); err != nil || n.CoreState() != StateAcked {
		t.Errorf("ack shelved: %v %s", err, n.CoreState())
	}
}

func TestPriorityAndSettings(t *testing.T) {
	for sev, p := range map[string]int{"critical": 1, "high": 2, "warning": 3, "medium": 3, "info": 4, "low": 4, "": 4} {
		if got := PriorityFromSeverity(sev); got != p {
			t.Errorf("%q: %d, want %d", sev, got, p)
		}
	}
	s := Settings{AckCommentPriorities: []int{1}}
	s.Normalize()
	if !s.CommentRequired(1, false) || s.CommentRequired(2, false) || !s.CommentRequired(4, true) {
		t.Error("comment requirement")
	}
	if s.ResponseTarget(1, nil) != 5*time.Minute {
		t.Errorf("default target of priority 1: %s", s.ResponseTarget(1, nil))
	}
	own := 30
	if s.ResponseTarget(1, &own) != 30*time.Second {
		t.Error("a definition's own target wins")
	}
	if err := s.CheckShelve(1, 61*time.Minute, "lavori"); !errors.Is(err, ErrShelveTooLong) {
		t.Errorf("priority 1 shelved 61 min: %v", err)
	}
	if err := s.CheckShelve(4, 23*time.Hour, "lavori"); err != nil {
		t.Errorf("priority 4 shelved 23 h: %v", err)
	}
	if err := s.CheckShelve(4, time.Hour, " "); !errors.Is(err, ErrReasonMissing) {
		t.Errorf("no reason: %v", err)
	}
	bad := Settings{AckCommentPriorities: []int{5}}
	if bad.Validate() == nil {
		t.Error("priority 5 accepted")
	}
}

// Shelving expires: the decision of the worker is "until is past", tested
// here on the shelf's own arithmetic with a fake clock.
func TestShelvingExpiry(t *testing.T) {
	s := DefaultSettings()
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	d := 90 * time.Second
	if err := s.CheckShelve(3, d, "sensore in taratura"); err != nil {
		t.Fatal(err)
	}
	until := now.Add(d)
	expired := func(at time.Time) bool { return !at.Before(until) }
	if expired(now.Add(89 * time.Second)) {
		t.Error("expired early")
	}
	if !expired(now.Add(90 * time.Second)) {
		t.Error("not expired at its end")
	}
}

func TestEscalationTiming(t *testing.T) {
	p := EscalationPolicy{Name: "Linea 1", Enabled: true, Priorities: []int{1, 2}, RepeatCount: 1, RepeatIntervalS: 60,
		Levels: []EscalationLevel{
			{DelayS: 0, UserIDs: []int{1}},
			{DelayS: 300, ScheduleIDs: []int{2}},
			{DelayS: 900, Channels: []string{"slack"}, Emails: []string{"capo@example.com"}},
		}}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if !p.Covers(1) || p.Covers(3) {
		t.Error("covers")
	}
	start := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	// A fake clock, ticking every second like the worker: what is sent when.
	type sent struct {
		at   time.Duration
		step EscalationStep
	}
	var got []sent
	done := EscalationStep{}
	nextAt := start
	for now := start; now.Before(start.Add(2 * time.Hour)); now = now.Add(time.Second) {
		if nextAt.IsZero() || now.Before(nextAt) {
			continue
		}
		fire, ok, _, at := p.Due(start, now, done)
		if ok {
			got = append(got, sent{now.Sub(start), fire})
			done = fire
		}
		nextAt = at
	}
	want := []sent{
		{0, EscalationStep{0, 1}}, {5 * time.Minute, EscalationStep{0, 2}}, {15 * time.Minute, EscalationStep{0, 3}},
		// repeated once, 60 s after the last level: period 960 s
		{16 * time.Minute, EscalationStep{1, 1}}, {21 * time.Minute, EscalationStep{1, 2}}, {31 * time.Minute, EscalationStep{1, 3}},
	}
	if len(got) != len(want) {
		t.Fatalf("sent %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("send %d: %v, want %v", i, got[i], want[i])
		}
	}
	// A server down for ten minutes sends where the escalation stands, not
	// every level it missed.
	fire, ok, next, at := p.Due(start, start.Add(10*time.Minute), EscalationStep{})
	if !ok || fire != (EscalationStep{0, 2}) || next != (EscalationStep{0, 3}) || !at.Equal(start.Add(15*time.Minute)) {
		t.Errorf("catch-up: %v %v %v %v", fire, ok, next, at)
	}
	// Through: nothing more.
	if _, ok, _, at := p.Due(start, start.Add(time.Hour), EscalationStep{1, 3}); ok || !at.IsZero() {
		t.Error("a finished policy sends again")
	}
	for _, bad := range []EscalationPolicy{
		{Name: "x", Levels: nil},
		{Name: "x", Levels: []EscalationLevel{{DelayS: 0}}},
		{Name: "x", Levels: []EscalationLevel{{DelayS: 60, UserIDs: []int{1}}, {DelayS: 60, UserIDs: []int{2}}}},
		{Name: "x", Levels: []EscalationLevel{{DelayS: 0, Channels: []string{"fax"}}}},
		{Name: "x", Levels: []EscalationLevel{{DelayS: 0, Emails: []string{"not an address"}}}},
		{Name: "x", RepeatCount: 2, Levels: []EscalationLevel{{DelayS: 0, UserIDs: []int{1}}}},
	} {
		b := bad
		if b.Validate() == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

// same compares as text: one line per check keeps a scenario readable.
func same(t *testing.T, what string, got, want interface{}) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

// onCall says who is on call at when, as "user from–until" in the zone.
func onCall(s *OnCallSchedule, when time.Time, ov []OnCallOverride) string {
	oc, ok := s.At(when, ov)
	if !ok {
		return "nobody"
	}
	loc, _ := time.LoadLocation(s.Timezone)
	return fmt.Sprintf("%d %s–%s %v", oc.UserID, oc.From.In(loc).Format("02/01 15:04"), oc.Until.In(loc).Format("02/01 15:04"), oc.Override)
}

func TestOnCallRotationAcrossDST(t *testing.T) {
	rome, _ := time.LoadLocation("Europe/Rome")
	s := &OnCallSchedule{Timezone: "Europe/Rome", Rotation: "daily", HandoffTime: "08:00", StartDate: "2026-03-27",
		Participants: []int{10, 20, 30}}
	same(t, "valid", s.Validate(), nil)
	at := func(m time.Month, d, h, min int) time.Time { return time.Date(2026, m, d, h, min, 0, 0, rome) }
	same(t, "before the schedule starts", onCall(s, at(3, 27, 7, 59), nil), "nobody")
	same(t, "first shift", onCall(s, at(3, 27, 8, 0), nil), "10 27/03 08:00–28/03 08:00 false")
	// The night of 29 March the clocks go forward: the shift of the 28th is
	// 23 hours long and the handover stays at 08:00.
	same(t, "the shift with the spring change", onCall(s, at(3, 29, 7, 59), nil), "20 28/03 08:00–29/03 08:00 false")
	same(t, "it lasts 23 h", at(3, 29, 8, 0).Sub(at(3, 28, 8, 0)), 23*time.Hour)
	same(t, "after it", onCall(s, at(3, 29, 8, 0), nil), "30 29/03 08:00–30/03 08:00 false")
	same(t, "the rotation goes round", onCall(s, at(3, 30, 9, 0), nil), "10 30/03 08:00–31/03 08:00 false")
	// 25 October the clocks go back: a 25-hour shift.
	user := s.Participants[(civil(2026, 10, 24)-civil(2026, 3, 27))%3]
	same(t, "the shift with the autumn change", onCall(s, at(10, 25, 7, 30), nil), fmt.Sprintf("%d 24/10 08:00–25/10 08:00 false", user))
	same(t, "it lasts 25 h", at(10, 25, 8, 0).Sub(at(10, 24, 8, 0)), 25*time.Hour)

	// A handover inside the hour the clocks skip (02:30 on 29 March) is one
	// boundary: the shift before ends where the shift after begins.
	n := &OnCallSchedule{Timezone: "Europe/Rome", Rotation: "daily", HandoffTime: "02:30", StartDate: "2026-03-01", Participants: []int{1, 2}}
	before, _ := n.At(time.Date(2026, 3, 29, 0, 59, 0, 0, time.UTC), nil) // 01:59 CET
	after, _ := n.At(time.Date(2026, 3, 29, 2, 0, 0, 0, time.UTC), nil)   // 04:00 CEST
	same(t, "skipped handover", before.UserID != after.UserID && before.Until.Equal(after.From), true)

	// Overrides beat the rotation, the latest one given first.
	ov := []OnCallOverride{
		{UserID: 99, Start: at(3, 29, 0, 0), End: at(3, 30, 0, 0)},
		{UserID: 98, Start: at(3, 29, 12, 0), End: at(3, 29, 14, 0)},
	}
	same(t, "the latest override", onCall(s, at(3, 29, 13, 0), ov), "98 29/03 12:00–29/03 14:00 true")
	same(t, "the earlier override", onCall(s, at(3, 29, 15, 0), ov), "99 29/03 00:00–30/03 00:00 true")
	same(t, "after the overrides", onCall(s, at(3, 30, 0, 0), ov), "30 29/03 08:00–30/03 08:00 false")
}

func TestOnCallWeekly(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	// New York, weekly on Monday 09:00, from a Wednesday: the first handover
	// is the Monday after.
	w := &OnCallSchedule{Timezone: "America/New_York", Rotation: "weekly", HandoffWeekday: 1, HandoffTime: "09:00",
		StartDate: "2026-11-04", Participants: []int{7, 8}}
	at := func(m time.Month, d, h, min int) time.Time { return time.Date(2026, m, d, h, min, 0, 0, ny) }
	same(t, "before the first handover", onCall(w, at(11, 8, 12, 0), nil), "nobody")
	same(t, "first week", onCall(w, at(11, 9, 9, 0), nil), "7 09/11 09:00–16/11 09:00 false")
	same(t, "end of the first week", onCall(w, at(11, 16, 8, 59), nil), "7 09/11 09:00–16/11 09:00 false")
	same(t, "second week", onCall(w, at(11, 16, 9, 0), nil), "8 16/11 09:00–23/11 09:00 false")
	// Across the US change (1 November 2026) a weekly shift is 7 local days.
	w.StartDate = "2026-10-26"
	a, _ := w.At(at(10, 28, 12, 0), nil)
	same(t, "the week of the change", a.Until.Sub(a.From), 7*24*time.Hour+time.Hour)
}

// A scripted burst: the figures of ISA-18.2 worked out by hand.
func TestKPIComputation(t *testing.T) {
	from := time.Date(2026, 12, 4, 3, 0, 0, 0, time.UTC)
	to := from.Add(time.Hour)
	tm := func(d time.Duration) *time.Time { x := from.Add(d); return &x }
	var occ []KPIOccurrence
	// Point A: 15 alarms 35 s apart, 20 s each: a flood in the first ten
	// minutes, the bad actor, not chattering (at most 2 in a minute).
	for i := 0; i < 15; i++ {
		at := time.Duration(i) * 35 * time.Second
		occ = append(occ, KPIOccurrence{Point: "dA", TagID: 1, Tag: "a", Priority: 3, Raised: from.Add(at), Cleared: tm(at + 20*time.Second), Annunciated: true})
	}
	// Point B: 4 alarms within 50 s, 1 s each: chattering and fleeting.
	for i := 0; i < 4; i++ {
		at := 2*time.Minute + time.Duration(i)*15*time.Second
		occ = append(occ, KPIOccurrence{Point: "dB", TagID: 2, Tag: "b", Priority: 2, Raised: from.Add(at), Cleared: tm(at + time.Second), Annunciated: true})
	}
	// Point C: one alarm half an hour in, acknowledged after 2 minutes,
	// back to normal after 10. Not counted: shelved when raised, and one
	// outside the period.
	occ = append(occ,
		KPIOccurrence{Point: "dC", TagID: 3, Tag: "c", Priority: 1, Raised: from.Add(30 * time.Minute),
			Acked: tm(32 * time.Minute), Cleared: tm(40 * time.Minute), Annunciated: true, Target: 5 * time.Minute},
		KPIOccurrence{Point: "dD", Priority: 4, Raised: from.Add(time.Minute), Annunciated: false},
		KPIOccurrence{Point: "dA", Priority: 3, Raised: to, Annunciated: true})
	now := to.Add(48 * time.Hour)
	open := []KPIOccurrence{{Point: "dE", TagID: 5, Tag: "e", Raised: now.Add(-25 * time.Hour)}, {Point: "dF", Raised: now.Add(-time.Hour)}}
	r := ComputeKPI(occ, open, from, to, now, nil)
	same(t, "total and by priority", line(r.Total, r.ByPriority), "20 map[1:1 2:4 3:15 4:0]")
	same(t, "flood", line(r.FloodIntervals, r.Intervals, r.PercentTimeInFlood, r.MaxPer10Min), "1 6 16.67 19")
	same(t, "rates", line(r.AvgPer10Min, r.AvgPerHour, r.AvgPerDay, r.MaxPerHour), "3.33 20 480 20")
	same(t, "bad actors", line(len(r.Top), r.Top[0].Point, r.Top[0].Count, r.Top[0].Percent, r.TopTenPercent), "3 dA 15 75 100")
	same(t, "chattering", line(len(r.Chattering), r.Chattering[0].Point, r.Chattering[0].MaxInWindow), "1 dB 4")
	same(t, "fleeting", line(r.FleetingCount, len(r.Fleeting), r.Fleeting[0].Point), "4 1 dB")
	same(t, "MTTA and on target", line(*r.MTTAS, *r.AckedWithinTarget), "120 100")
	same(t, "MTTR: (15×20 + 4×1 + 600) / 20", *r.MTTRS, 45.2)
	same(t, "standing and stale", line(r.StandingCount, r.StaleCount, r.Stale[0].Point), "2 1 dE")
	// Two operator positions halve the rates.
	s := DefaultSettings()
	s.OperatorPositions = 2
	same(t, "per operator", ComputeKPI(occ, nil, from, to, now, &s).AvgPerHour, 10)
	e := ComputeKPI(nil, nil, from, to, now, nil)
	same(t, "empty", line(e.Total, e.MTTAS == nil, e.PercentTimeInFlood), "0 true 0")
}

// line is its arguments separated by spaces, whatever their types.
func line(a ...interface{}) string { return strings.TrimSuffix(fmt.Sprintln(a...), "\n") }
