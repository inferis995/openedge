package sequences

import (
	"encoding/json"
	"testing"
	"time"
)

// AHU start: open the dampers, wait for their feedback, start the fan, wait
// for the airflow, enable the heating.
func ahuStart(onTimeout string) *Sequence {
	s := &Sequence{ID: 3, OrgID: 1, Name: "AHU start", Enabled: true,
		Steps: []Step{
			{Name: "open dampers", Writes: []StepWrite{{TagID: 20, Value: 1}}, WaitUntil: "t21 == 1", TimeoutMs: 60_000, OnTimeout: onTimeout},
			{Name: "start fan", Writes: []StepWrite{{TagID: 22, Value: 1}}, DelayMs: 5000, WaitUntil: "t23 > 0.5", TimeoutMs: 30_000},
			{Name: "enable heating", Writes: []StepWrite{{TagID: 24, Value: 1}}, Confirm: true},
		},
		AbortWrites: []StepWrite{{TagID: 22, Value: 0}, {TagID: 20, Value: 0}},
	}
	if err := s.Normalize(); err != nil {
		panic(err)
	}
	return s
}

// tick advances a run and does its plan as the engine does after the commit.
func (p *plant) tick(r *Run, now time.Time) *Plan {
	plan := r.Advance(func(expr string) CondResult { return p.progs.evaluate(expr, nil, p.value, now) }, now)
	p.do(r, plan, now)
	if plan.WritesFor == WritesStep && r.Status == RunRunning {
		// The engine kicks itself once the writes are recorded.
		next := p.tick(r, now)
		plan.merge(next)
	}
	return plan
}

func (p *plant) do(r *Run, plan *Plan, now time.Time) {
	if len(plan.Writes) == 0 {
		return
	}
	var res []WriteResult
	for _, w := range plan.Writes {
		wr := WriteResult{TagID: w.TagID, Value: w.Value, OK: true}
		if err := p.write(w.TagID, w.Value); err != nil {
			wr.OK, wr.Error = false, err.Error()
		}
		res = append(res, wr)
	}
	if plan.WritesFor == WritesStep {
		next := r.RecordWrites(res, now)
		p.do(r, next, now)
	}
}

func TestSequenceHappyPath(t *testing.T) {
	p := newPlant()
	t0 := time.Unix(1000, 0)
	r, _ := NewRun(ahuStart(""), nil, "test", t0)
	p.tick(r, t0)
	if len(p.writes) != 1 || p.writes[0].TagID != 20 || r.Phase != PhaseWait {
		t.Fatalf("step 1 did not write and wait: %+v %s", p.writes, r.Phase)
	}
	p.tick(r, t0.Add(time.Second))
	if r.Step != 0 {
		t.Fatal("went on without the damper's feedback")
	}
	p.values[21] = 1
	p.tick(r, t0.Add(2*time.Second))
	if r.Step != 1 || r.Steps[0].Status != StepDone || len(p.writes) != 2 || r.Phase != PhaseDelay {
		t.Fatalf("step 2 did not start the fan: step %d %+v", r.Step, p.writes)
	}
	p.values[23] = 1
	p.tick(r, t0.Add(4*time.Second))
	if r.Step != 1 {
		t.Fatal("the delay was not waited")
	}
	p.tick(r, t0.Add(7*time.Second))
	if r.Step != 2 || r.Phase != PhaseConfirm {
		t.Fatalf("the last step does not wait for the operator: step %d %s", r.Step, r.Phase)
	}
	p.tick(r, t0.Add(8*time.Second))
	if len(p.writes) != 2 {
		t.Fatal("wrote before the confirmation")
	}
	if _, err := r.Command(CmdConfirm, t0.Add(9*time.Second)); err != nil {
		t.Fatal(err)
	}
	plan := p.tick(r, t0.Add(9*time.Second))
	checkCompleted(t, r, plan, len(p.writes))
}

func checkCompleted(t *testing.T, r *Run, plan *Plan, writes int) {
	t.Helper()
	if r.Status != RunCompleted || writes != 3 || !plan.ClearAlarm {
		t.Fatalf("not completed: %s, %d writes", r.Status, writes)
	}
	for i, s := range r.Steps {
		if s.Status != StepDone || s.StartedAt == nil || s.EndedAt == nil || len(s.Writes) != 1 {
			t.Errorf("step %d not recorded: %+v", i, s)
		}
	}
	if _, err := r.Command(CmdHold, r.StartedAt); err == nil {
		t.Fatal("a completed run accepted hold")
	}
}

func TestTimeoutHoldsThenResumes(t *testing.T) {
	p := newPlant()
	t0 := time.Unix(1000, 0)
	r, _ := NewRun(ahuStart(OnTimeoutHold), nil, "test", t0)
	p.tick(r, t0)
	plan := p.tick(r, t0.Add(61*time.Second))
	if r.Status != RunHeld || r.Steps[0].Status != StepTimeout || plan.Alarm == "" {
		t.Fatalf("timeout did not hold with an alarm: %s %+v", r.Status, plan)
	}
	p.tick(r, t0.Add(70*time.Second))
	if r.Status != RunHeld {
		t.Fatal("a held run moved")
	}
	rp, err := r.Command(CmdResume, t0.Add(80*time.Second))
	if err != nil || !rp.ClearAlarm {
		t.Fatalf("resume: %v", err)
	}
	p.tick(r, t0.Add(81*time.Second)) // the timeout starts over at the resume
	if r.Status != RunRunning || r.Step != 0 {
		t.Fatalf("resumed run: %s step %d", r.Status, r.Step)
	}
	p.values[21] = 1
	p.tick(r, t0.Add(82*time.Second))
	if r.Step != 1 {
		t.Fatal("did not go on after the resume")
	}
}

func TestTimeoutAbortsWithTheAbortWrites(t *testing.T) {
	p := newPlant()
	t0 := time.Unix(1000, 0)
	r, _ := NewRun(ahuStart(OnTimeoutAbort), nil, "test", t0)
	p.tick(r, t0)
	plan := p.tick(r, t0.Add(61*time.Second))
	if r.Status != RunFailed || r.EndedAt == nil || plan.WritesFor != WritesAbort {
		t.Fatalf("timeout did not abort: %s %+v", r.Status, plan)
	}
	if n := len(p.writes); n != 3 || p.writes[1] != (StepWrite{TagID: 22, Value: 0}) || p.writes[2] != (StepWrite{TagID: 20, Value: 0}) {
		t.Fatalf("abort writes: %+v", p.writes)
	}
}

func TestTimeoutContinues(t *testing.T) {
	p := newPlant()
	t0 := time.Unix(1000, 0)
	r, _ := NewRun(ahuStart(OnTimeoutContinue), nil, "test", t0)
	p.tick(r, t0)
	plan := p.tick(r, t0.Add(61*time.Second))
	timeouts := 0
	for _, e := range plan.Events {
		if e.Kind == "step_"+StepTimeout {
			timeouts++
		}
	}
	if timeouts != 1 {
		t.Errorf("the timeout is logged %d times: %+v", timeouts, plan.Events)
	}
	if r.Status != RunRunning || r.Step != 1 || r.Steps[0].Status != StepTimeout {
		t.Fatalf("continue: %s step %d %+v", r.Status, r.Step, r.Steps[0])
	}
}

func TestRefusedWriteHoldsAndResumeSendsAgain(t *testing.T) {
	p := newPlant()
	t0 := time.Unix(1000, 0)
	p.refuse[20] = "interlock_blocked: interlock \"damper\": permissive: permissive is false"
	r, _ := NewRun(ahuStart(OnTimeoutHold), nil, "test", t0)
	p.tick(r, t0)
	if r.Status != RunHeld || r.Steps[0].Status != StepFailed || r.Phase != PhaseWrite {
		t.Fatalf("refused write: %s %s %+v", r.Status, r.Phase, r.Steps[0])
	}
	delete(p.refuse, 20)
	if _, err := r.Command(CmdResume, t0.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	p.tick(r, t0.Add(time.Second))
	if len(p.writes) != 1 || r.Phase != PhaseWait {
		t.Fatalf("resume did not send the writes again: %+v", p.writes)
	}
}

// A restart: the run as persisted is read back by another engine, which
// applies on_restart.
func TestResumeAfterRestart(t *testing.T) {
	t0 := time.Unix(1000, 0)
	for _, tc := range []struct {
		policy string
		status string
	}{{OnRestartResume, RunRunning}, {OnRestartHold, RunHeld}, {OnRestartAbort, RunAborted}} {
		p := newPlant()
		s := ahuStart("")
		s.OnRestart = tc.policy
		r, _ := NewRun(s, nil, "test", t0)
		p.tick(r, t0)
		// The engine claimed the writes of step 2 and stopped before recording them.
		p.values[21] = 1
		r.Advance(func(expr string) CondResult { return p.progs.evaluate(expr, nil, p.value, t0) }, t0.Add(time.Second))
		if r.Phase != PhaseWriting || r.Step != 1 {
			t.Fatalf("%s: setup: %s step %d", tc.policy, r.Phase, r.Step)
		}
		b, _ := json.Marshal(r)
		var back Run
		if err := json.Unmarshal(b, &back); err != nil {
			t.Fatal(err)
		}
		now := t0.Add(2 * time.Minute)
		plan := back.Takeover(now)
		p.do(&back, plan, now)
		if back.Status != tc.status {
			t.Fatalf("%s: %s", tc.policy, back.Status)
		}
		switch tc.policy {
		case OnRestartResume:
			p.values[23] = 1
			p.tick(&back, now)
			p.tick(&back, now.Add(6*time.Second))
			if back.Step != 2 || len(p.writes) != 1 {
				t.Fatalf("resume: step %d, writes %+v (the claimed writes are not sent again)", back.Step, p.writes)
			}
		case OnRestartAbort:
			if len(p.writes) != 3 {
				t.Fatalf("abort: the abort writes were not written: %+v", p.writes)
			}
		}
	}
}

func TestSequenceDefinitionsAreChecked(t *testing.T) {
	bad := []Sequence{
		{Name: "x"},
		{Name: "x", Steps: []Step{{Name: "nothing"}}},
		{Name: "x", Steps: []Step{{Name: "a", Writes: []StepWrite{{TagID: 1}}, TimeoutMs: 10}}},
		{Name: "x", Steps: []Step{{Name: "a", Writes: []StepWrite{{TagID: 1}}, OnTimeout: "explode"}}},
		{Name: "x", Steps: []Step{{Name: "a", Writes: []StepWrite{{TagID: 0}}}}},
		{Name: "x", Steps: []Step{{Name: "a", Writes: []StepWrite{{TagID: 1}}}}, OnRestart: "maybe"},
	}
	for i := range bad {
		if err := bad[i].Normalize(); err == nil {
			t.Errorf("%d accepted", i)
		}
	}
	s := ahuStart("")
	if s.OnRestart != OnRestartHold || s.Steps[1].OnTimeout != OnTimeoutHold || s.alarmTag() != 20 {
		t.Fatalf("defaults: %+v", s)
	}
}
