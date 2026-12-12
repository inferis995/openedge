package sequences

import (
	"errors"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/calc"
)

// plant is a fake value provider and write path for the state machines.
type plant struct {
	values map[int]float64
	bad    map[int]bool
	writes []StepWrite
	refuse map[int]string
	progs  programs
}

func newPlant() *plant {
	return &plant{values: map[int]float64{}, bad: map[int]bool{}, refuse: map[int]string{}}
}

func (p *plant) value(id int) (calc.Sample, bool) {
	v, ok := p.values[id]
	if !ok {
		return calc.Sample{}, false
	}
	q := calc.Good
	if p.bad[id] {
		q = calc.Bad
	}
	return calc.Sample{V: v, Q: q}, true
}

func (p *plant) write(tag int, v float64) error {
	if why, ok := p.refuse[tag]; ok {
		return errors.New(why)
	}
	p.writes = append(p.writes, StepWrite{TagID: tag, Value: v})
	p.values[tag] = v
	return nil
}

func (p *plant) eval(list []Condition, now time.Time) []CondResult {
	return p.progs.evalAll(list, nil, p.value, now)
}

// step evaluates the interlock and does what it says, as the engine does.
func (p *plant) step(in *Interlock, st *InterlockState, now time.Time) Effects {
	fx := in.Advance(st, p.eval(in.Permissives, now), p.eval(in.Trips, now), now)
	if fx.WriteSafe {
		st.RecordWrite(p.write(in.TargetTagID, in.SafeValue))
	}
	return fx
}

// The fan (t10) of an AHU: it may start only with the damper open (t1 = 1),
// and stops when the freeze thermostat (t2) is below 5 °C for 3 s.
func ahuFan(latching bool) *Interlock {
	in := &Interlock{ID: 1, Name: "fan", TargetTagID: 10, SafeValue: 0, Latching: latching, Enabled: true,
		Permissives: []Condition{{Name: "damper open", Expression: "t1 == 1"}},
		Trips:       []Condition{{Name: "freeze", Expression: "t2 < 5", DelayMs: 3000}}}
	if err := in.Normalize(); err != nil {
		panic(err)
	}
	return in
}

func TestPermissiveBlocksAWrite(t *testing.T) {
	p := newPlant()
	in, st := ahuFan(true), &InterlockState{}
	now := time.Unix(1000, 0)
	p.values[1], p.values[2] = 0, 20
	b := in.Check(st, p.eval(in.Permissives, now), 1, now)
	if b == nil || b.Condition != "damper open" {
		t.Fatalf("a start with the damper closed: %v", b)
	}
	if b.Error() == "" || b.InterlockID != 1 {
		t.Fatalf("the refusal names the interlock: %+v", b)
	}
	// The safe value is always allowed.
	if b := in.Check(st, p.eval(in.Permissives, now), 0, now); b != nil {
		t.Fatalf("stopping the fan was refused: %v", b)
	}
	p.values[1] = 1
	if b := in.Check(st, p.eval(in.Permissives, now), 1, now); b != nil {
		t.Fatalf("damper open, the start was refused: %v", b)
	}
	// Fail closed: a permissive that cannot be told refuses.
	p.bad[1] = true
	if b := in.Check(st, p.eval(in.Permissives, now), 1, now); b == nil {
		t.Fatal("a permissive with bad quality allowed the write")
	}
}

func TestTripWritesTheSafeValueAfterItsDelay(t *testing.T) {
	p := newPlant()
	in, st := ahuFan(false), &InterlockState{}
	t0 := time.Unix(1000, 0)
	p.values[1], p.values[2], p.values[10] = 1, 3, 1
	if fx := p.step(in, st, t0); fx.Trip != "" || len(p.writes) != 0 {
		t.Fatalf("tripped before its delay: %+v", fx)
	}
	fx := p.step(in, st, t0.Add(3*time.Second))
	if fx.Trip != "freeze" || st.Status != StatusTripped {
		t.Fatalf("no trip after the delay: %+v %+v", fx, st)
	}
	if len(p.writes) != 1 || p.writes[0] != (StepWrite{TagID: 10, Value: 0}) || !st.SafeWritten {
		t.Fatalf("the safe value was not written once: %+v", p.writes)
	}
	// Tripped: the fan may not be started again, the next ticks write nothing.
	if b := in.Check(st, p.eval(in.Permissives, t0), 1, t0); b == nil || b.Condition != "freeze" {
		t.Fatalf("a tripped interlock allowed a start: %v", b)
	}
	p.step(in, st, t0.Add(20*time.Second))
	if len(p.writes) != 1 {
		t.Fatalf("the safe value was written again: %+v", p.writes)
	}
	// Non-latching: clears by itself when the trip goes away.
	p.values[2] = 8
	if fx := p.step(in, st, t0.Add(21*time.Second)); !fx.Cleared || st.Status != StatusHealthy {
		t.Fatalf("a non-latching trip did not clear: %+v", st)
	}
}

func TestTripThatGoesAwayBeforeItsDelayDoesNotTrip(t *testing.T) {
	p := newPlant()
	in, st := ahuFan(true), &InterlockState{}
	t0 := time.Unix(1000, 0)
	p.values[1], p.values[2] = 1, 3
	p.step(in, st, t0)
	p.values[2] = 6
	p.step(in, st, t0.Add(2*time.Second))
	p.values[2] = 3
	p.step(in, st, t0.Add(4*time.Second)) // true again since 4 s: the delay starts over
	if st.Status != StatusHealthy || len(p.writes) != 0 {
		t.Fatalf("debounce: %+v", st)
	}
}

func TestFailedSafeWriteIsRetried(t *testing.T) {
	p := newPlant()
	in, st := ahuFan(true), &InterlockState{}
	in.Trips[0].DelayMs = 0
	t0 := time.Unix(1000, 0)
	p.values[1], p.values[2] = 1, 3
	p.refuse[10] = "driver offline"
	p.step(in, st, t0)
	if st.SafeWritten || st.LastWriteError != "driver offline" {
		t.Fatalf("the failed write is not kept: %+v", st)
	}
	delete(p.refuse, 10)
	p.step(in, st, t0.Add(time.Second))
	if len(p.writes) != 0 {
		t.Fatal("retried before the retry interval")
	}
	p.step(in, st, t0.Add(writeRetry))
	if len(p.writes) != 1 || !st.SafeWritten {
		t.Fatalf("not retried: %+v", st)
	}
}

func TestLatchingNeedsAResetWithTheTripGone(t *testing.T) {
	p := newPlant()
	in, st := ahuFan(true), &InterlockState{}
	in.Trips[0].DelayMs = 0
	t0 := time.Unix(1000, 0)
	p.values[1], p.values[2] = 1, 3
	p.step(in, st, t0)
	if !st.Latched {
		t.Fatal("not latched")
	}
	if _, err := in.Reset(st); !errors.Is(err, ErrTripActive) {
		t.Fatalf("reset with the trip still true: %v", err)
	}
	p.values[2] = 10
	p.step(in, st, t0.Add(time.Second))
	if st.Status != StatusTripped {
		t.Fatal("a latched trip cleared by itself")
	}
	if b := in.Check(st, p.eval(in.Permissives, t0), 1, t0); b == nil {
		t.Fatal("a latched interlock allowed a start")
	}
	st.TripAlarmID = 77
	fx, err := in.Reset(st)
	if err != nil || !fx.Cleared || fx.ClearAlarm != 77 || st.Status != StatusHealthy {
		t.Fatalf("reset: %v %+v %+v", err, fx, st)
	}
	if b := in.Check(st, p.eval(in.Permissives, t0), 1, t0); b != nil {
		t.Fatalf("after the reset the start is refused: %v", b)
	}
	if _, err := in.Reset(st); !errors.Is(err, ErrNotTripped) {
		t.Fatal("reset of a healthy interlock")
	}
}

func TestBypassSuspendsAndExpires(t *testing.T) {
	p := newPlant()
	in, st := ahuFan(true), &InterlockState{}
	in.Trips[0].DelayMs = 0
	t0 := time.Unix(1000, 0)
	p.values[1], p.values[2] = 0, 20
	if err := in.Bypass(st, 30*time.Second, "test", nil, t0); err == nil {
		t.Fatal("a bypass shorter than a minute")
	}
	if err := in.Bypass(st, 9*time.Hour, "commissioning", nil, t0); err == nil {
		t.Fatal("a bypass longer than the interlock allows")
	}
	if err := in.Bypass(st, time.Hour, "", nil, t0); err == nil {
		t.Fatal("a bypass without a reason")
	}
	if err := in.Bypass(st, time.Hour, "commissioning the damper", nil, t0); err != nil {
		t.Fatal(err)
	}
	st.BypassAlarmID = 5
	if b := in.Check(st, p.eval(in.Permissives, t0), 1, t0); b != nil {
		t.Fatalf("bypassed, a write was refused: %v", b)
	}
	p.values[2] = 2
	p.step(in, st, t0.Add(time.Minute))
	if st.Status != StatusHealthy || len(p.writes) != 0 {
		t.Fatal("bypassed, the interlock tripped")
	}
	fx := p.step(in, st, t0.Add(time.Hour))
	if !fx.BypassEnded || fx.BypassAlarm != 5 || st.BypassUntil != nil {
		t.Fatalf("the bypass did not expire: %+v", fx)
	}
	if fx.Trip != "freeze" || len(p.writes) != 1 {
		t.Fatalf("once the bypass ends the trip acts: %+v %+v", fx, p.writes)
	}
}

func TestTripOnBadQuality(t *testing.T) {
	p := newPlant()
	in, st := ahuFan(false), &InterlockState{}
	in.Trips[0].DelayMs = 0
	t0 := time.Unix(1000, 0)
	p.values[1], p.values[2] = 1, 20
	p.bad[2] = true
	p.step(in, st, t0)
	if st.Status != StatusHealthy {
		t.Fatal("bad quality tripped by default")
	}
	in.TripOnBadQuality = true
	p.step(in, st, t0.Add(time.Second))
	if st.Status != StatusTripped {
		t.Fatal("trip_on_bad_quality did not trip")
	}
}

func TestDefinitionsAreChecked(t *testing.T) {
	bad := []Interlock{
		{Name: "", TargetTagID: 1, Trips: []Condition{{Name: "a", Expression: "t1 > 1"}}},
		{Name: "x", TargetTagID: 0, Trips: []Condition{{Name: "a", Expression: "t1 > 1"}}},
		{Name: "x", TargetTagID: 1},
		{Name: "x", TargetTagID: 1, Trips: []Condition{{Name: "a", Expression: "t1 > 1"}, {Name: "A", Expression: "t2 > 1"}}},
		{Name: "x", TargetTagID: 1, Permissives: []Condition{{Name: "a", Expression: "t1 > 1", DelayMs: 10}}},
	}
	for i := range bad {
		if err := bad[i].Normalize(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%d: %v", i, err)
		}
	}
	set := calc.NewTagSet()
	set.Add(1, "damper")
	if _, err := Compile(set, []string{`avg(damper, "5m") > 1`}); err == nil {
		t.Error("a window function was accepted in a condition")
	}
	b, err := Compile(set, []string{"damper == 1"})
	if err != nil || b["damper"] != 1 {
		t.Errorf("bindings: %v %v", b, err)
	}
}
