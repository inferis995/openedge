package sequences

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// slowPlant is an engine as core-api runs it: the writes go beside the tick,
// and the device behind tag 1 answers when the test says so.
func slowPlant(t *testing.T) (*testPlant, *Engine, chan error) {
	t.Helper()
	p := newTestPlant(t)
	e := p.engine("a")
	device := make(chan error)
	write := e.Hooks.Write
	e.Hooks.Write = func(ctx context.Context, org, tag int, v float64, via, detail string) error {
		if tag == 1 {
			if err := <-device; err != nil {
				return err
			}
		}
		return write(ctx, org, tag, v, via, detail)
	}
	e.Go = func(_ string, fn func()) { go fn() }
	return p, e, device
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never happened: %s", what)
}

func (p *testPlant) set(tag int, v float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.values[tag] = v
}

// One device that does not answer must not hold the safe values of the
// others, and an unconfirmed safe value is an alarm of its own until the
// device takes it.
func TestASilentDeviceDoesNotHoldTheOtherInterlocks(t *testing.T) {
	p, e, device := slowPlant(t)
	ctx := context.Background()
	var raised []string
	var cleared []int
	e.Hooks.Alarm = func(_ context.Context, _, _ int, severity, message string, _ float64) (int, error) {
		p.mu.Lock()
		defer p.mu.Unlock()
		raised = append(raised, severity+": "+message)
		return len(raised), nil
	}
	e.Hooks.ClearAlarm = func(_ context.Context, _, id int) {
		p.mu.Lock()
		defer p.mu.Unlock()
		cleared = append(cleared, id)
	}
	p.set(3, 2) // frost
	var first int
	for tag := 1; tag <= 2; tag++ {
		in := &Interlock{OrgID: 1, Name: fmt.Sprintf("freeze %d", tag), TargetTagID: tag, Enabled: true, Latching: true, Severity: "warning",
			Trips: []Condition{{Name: "frost", Expression: "t3 < 5"}}}
		if err := in.Normalize(); err != nil {
			t.Fatal(err)
		}
		id, err := e.SaveInterlock(ctx, in, nil)
		if err != nil {
			t.Fatal(err)
		}
		if first == 0 {
			first = id
		}
	}
	e.Tick(ctx) // returns although the device of tag 1 says nothing
	eventually(t, "the other device's safe value", func() bool { return p.count(2) == 1 })
	state := func() InterlockState {
		v, err := e.GetInterlock(ctx, 1, first)
		if err != nil {
			t.Fatal(err)
		}
		return v.State
	}
	if st := state(); st.SafeWritten {
		t.Fatal("the safe value counts as written before the device confirmed it")
	}

	device <- errors.New("the device did not take the value")
	eventually(t, "an alarm for the safe value", func() bool { return state().WriteAlarmID != 0 })
	p.mu.Lock()
	last := raised[len(raised)-1]
	p.mu.Unlock()
	if !strings.HasPrefix(last, "critical: ") || !strings.Contains(last, "NON scritto") {
		t.Errorf("alarm: %q", last)
	}

	// The retry works: the alarm goes with it.
	alarm := state().WriteAlarmID
	e.Now = func() time.Time { return time.Now().Add(writeRetry) }
	e.Tick(ctx)
	device <- nil
	eventually(t, "the safe value written", func() bool { return state().SafeWritten })
	eventually(t, "the alarm cleared", func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return len(cleared) == 1 && cleared[0] == alarm
	})
	if st := state(); st.WriteAlarmID != 0 || st.LastWriteError != "" {
		t.Errorf("state after the retry: %+v", st)
	}
}

// A run waits for the devices of its step without holding the engine, and a
// step stops at the first value a device refuses.
func TestARunWaitsForItsDevices(t *testing.T) {
	p, e, device := slowPlant(t)
	ctx := context.Background()
	s := &Sequence{OrgID: 1, Name: "start", Enabled: true, Steps: []Step{
		{Name: "valve, then pump", Writes: []StepWrite{{TagID: 1, Value: 1}, {TagID: 2, Value: 1}}, WaitUntil: "t3 > 5"},
	}}
	if err := s.Normalize(); err != nil {
		t.Fatal(err)
	}
	if _, err := e.SaveSequence(ctx, s, nil); err != nil {
		t.Fatal(err)
	}
	run, err := e.Start(ctx, 1, s.ID, nil, "test")
	if err != nil {
		t.Fatal(err)
	}
	get := func() *Run {
		r, err := e.GetRun(ctx, 1, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	for i := 0; i < 3; i++ {
		e.Tick(ctx)
	}
	if r := get(); r.Phase != PhaseWriting || p.count(2) != 0 {
		t.Fatalf("the run did not wait for the valve: %+v", r)
	}
	device <- errors.New("the device did not take the value")
	eventually(t, "the run held", func() bool { return get().Status == RunHeld })
	r := get()
	if w := r.Steps[0].Writes; len(w) != 2 || w[0].OK || w[1].OK || p.count(2) != 0 {
		t.Fatalf("the pump was started with the valve closed: %+v", w)
	}

	if _, err := e.Command(ctx, 1, run.ID, CmdResume, nil); err != nil {
		t.Fatal(err)
	}
	e.Tick(ctx)
	device <- nil
	eventually(t, "the pump started", func() bool { return p.count(1) == 1 && p.count(2) == 1 })
	eventually(t, "the wait", func() bool { e.Tick(ctx); return get().Phase == PhaseWait })
	p.set(3, 6)
	eventually(t, "the run done", func() bool { e.Tick(ctx); return Final(get().Status) })
}
