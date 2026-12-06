package calc

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// discardOut publishes nowhere.
type discardOut struct{}

func (discardOut) PublishValue(_, _ int, _ Sample) error { return nil }
func (discardOut) RuleEvent(*RuleEvent)                  {}

// What the engine costs per value of a tag a calculated tag reads: the
// handover to its worker and the evaluation (the load test's mix: one in ten
// an integral, one in four an average, the rest linear), publication aside.
//
//	go test -run - -bench Engine ./internal/calc/
func BenchmarkEngineObserve(b *testing.B) {
	const n = 10000
	set := NewTagSet()
	st := &fakeStore{sets: map[int]*TagSet{1: set}, states: map[int]RuleState{}, hist: map[int][]Sample{},
		calcSt: map[int]CalcStatus{}, ruleSt: map[int]RuleStatus{}}
	for i := 1; i <= n; i++ {
		set.Add(i, fmt.Sprintf("in%d", i))
		set.Add(n+i, fmt.Sprintf("calc%d", i))
		expr, trig, period := fmt.Sprintf("t%d * 2 + 1", i), OnChange, int64(0)
		switch {
		case i%10 == 0:
			expr, trig, period = fmt.Sprintf(`integral(t%d, "15m")`, i), Periodic, 60_000
		case i%4 == 0:
			expr = fmt.Sprintf(`avg(t%d, "5m")`, i)
		}
		st.defs = append(st.defs, Definition{TagID: n + i, OrgID: 1, Expression: expr, Trigger: trig, PeriodMs: period,
			Enabled: true, UpdatedAt: time.Unix(1, 0)})
	}
	e := &Engine{Store: st, Out: discardOut{}, Workers: 4, Logf: func(string, ...any) {}, FlushEvery: time.Hour}
	e.SetActive(true)
	e.Start(context.Background())
	defer e.Stop()
	b.ResetTimer()
	ts := time.Now().UnixMilli()
	for i := 0; i < b.N; i++ {
		e.Observe(i%n+1, float64(i%1000), ts+int64(i), Good)
	}
	// Wait for the workers to finish what was handed over.
	for _, sh := range e.shards {
		for len(sh.ch) > 0 {
			time.Sleep(time.Millisecond)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(e.evaluations.Load())/float64(b.N), "evals/op")
}

// What a value of a tag nothing reads costs: one map lookup.
func BenchmarkEngineObserveUnread(b *testing.B) {
	set := NewTagSet()
	set.Add(1, "x")
	set.Add(2, "y")
	st := &fakeStore{sets: map[int]*TagSet{1: set}, states: map[int]RuleState{}, hist: map[int][]Sample{},
		calcSt: map[int]CalcStatus{}, ruleSt: map[int]RuleStatus{},
		defs: []Definition{{TagID: 2, OrgID: 1, Expression: "x + 1", Trigger: OnChange, Enabled: true}}}
	e := &Engine{Store: st, Out: discardOut{}, Workers: 4, Logf: func(string, ...any) {}, FlushEvery: time.Hour}
	e.SetActive(true)
	e.Start(context.Background())
	defer e.Stop()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		e.Observe(1000+i%100000, 1.0, 1, Good)
	}
}
