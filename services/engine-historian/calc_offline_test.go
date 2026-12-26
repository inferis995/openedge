package main

import (
	"context"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/calc"
)

// oneCalc is a store with one calculated tag, 100 = level * 2.
type oneCalc struct{}

func (oneCalc) Load(context.Context) ([]calc.Definition, []calc.RuleDef, map[int]*calc.TagSet, error) {
	set := calc.NewTagSet()
	set.Add(42, "level")
	set.Add(100, "double")
	return []calc.Definition{{TagID: 100, OrgID: 1, Expression: "level * 2", Trigger: calc.OnChange, Enabled: true, UpdatedAt: time.Unix(1, 0)}},
		nil, map[int]*calc.TagSet{1: set}, nil
}
func (oneCalc) RuleStates(context.Context) (map[int]calc.RuleState, error)             { return nil, nil }
func (oneCalc) Samples(context.Context, int, int64, int64, func(calc.Sample)) error    { return nil }
func (oneCalc) SaveStatus(context.Context, []calc.CalcStatus, []calc.RuleStatus) error { return nil }
func (oneCalc) RecordTransition(context.Context, *calc.RuleEvent) (int64, error)       { return 0, nil }

type published chan calc.Sample

func (p published) PublishValue(_, _ int, s calc.Sample) error { p <- s; return nil }
func (published) RuleEvent(*calc.RuleEvent)                    {}

// A calculated tag that reads a tag of a gateway that went away is not good
// any more: its inputs send nothing that would say so.
func TestACalculatedTagSeesItsInputGoAway(t *testing.T) {
	s, out := offline(t), make(published, 10)
	s.calc = &calcService{s: s, engine: &calc.Engine{Store: oneCalc{}, Out: out, FlushEvery: 20 * time.Millisecond, Logf: t.Logf}}
	s.calc.engine.SetActive(true)
	s.calc.engine.Start(context.Background())
	t.Cleanup(s.calc.engine.Stop)
	next := func(what string) calc.Sample {
		t.Helper()
		select {
		case smp := <-out:
			return smp
		case <-time.After(5 * time.Second):
			t.Fatalf("nothing published: %s", what)
			return calc.Sample{}
		}
	}
	now := time.Now().UnixMilli()
	s.calc.observe(42, 21.0, now, 0)
	if smp := next("the value"); smp.V != 42 || smp.Q != 0 {
		t.Fatalf("21 * 2 = %+v", smp)
	}
	s.endValues([]TagInfo{{ID: 42}}, time.UnixMilli(now+1000))
	if smp := next("its input is gone"); smp.Q != 2 {
		t.Errorf("published as %+v, want bad quality", smp)
	}
}
