package haccp

import (
	"testing"
	"time"
)

func f(v float64) *float64 { return &v }

// Critical limits: a value on the limit is within it.
func TestEvaluate(t *testing.T) {
	cold := &CCP{LimitMax: f(4)}
	cooking := &CCP{LimitMin: f(75)}
	holding := &CCP{LimitMin: f(0), LimitMax: f(4)}
	cases := []struct {
		c    *CCP
		v    float64
		want string
	}{
		{cold, 3.9, Within}, {cold, 4, Within}, {cold, 4.01, High}, {cold, -30, Within},
		{cooking, 75, Within}, {cooking, 74.9, Low}, {cooking, 200, Within},
		{holding, -0.1, Low}, {holding, 0, Within}, {holding, 4.5, High},
	}
	for _, c := range cases {
		if got := Evaluate(c.c, c.v); got != c.want {
			t.Errorf("%v: %s, want %s", c.v, got, c.want)
		}
	}
}

// Monitoring frequency: spans longer than the interval (plus a tenth)
// without a record, including the period's edges.
func TestGaps(t *testing.T) {
	t0 := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	every := 15 * time.Minute
	recs := []time.Time{at(10), at(25), at(41), at(100), at(115)}
	gaps := Gaps(1, recs, every, t0, at(150))
	// 41 → 100 (59 min) and 115 → 150 (35 min); 25 → 41 is 16, within the
	// tolerance; 0 → 10 too.
	if len(gaps) != 2 || !gaps[0].From.Equal(at(41)) || !gaps[0].To.Equal(at(100)) || gaps[0].Minutes != 59 ||
		!gaps[1].From.Equal(at(115)) || gaps[1].Minutes != 35 {
		t.Fatalf("%+v", gaps)
	}
	if g := Gaps(1, nil, every, t0, at(10)); len(g) != 0 {
		t.Fatalf("a period shorter than the interval: %+v", g)
	}
	if g := Gaps(1, nil, every, t0, at(60)); len(g) != 1 || g[0].Minutes != 60 {
		t.Fatalf("no record at all: %+v", g)
	}
	// Records outside the period are ignored, unordered ones sorted.
	if g := Gaps(1, []time.Time{at(30), at(-5), at(15), at(45)}, every, t0, at(60)); len(g) != 0 {
		t.Fatalf("%+v", g)
	}
}

func TestDueAndDelay(t *testing.T) {
	c := &CCP{IntervalMinutes: 15, DeviationDelayS: 300}
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	last := now.Add(-14 * time.Minute)
	if Due(c, &last, now) || !Due(c, nil, now) {
		t.Error("due")
	}
	last = now.Add(-15 * time.Minute)
	if !Due(c, &last, now) {
		t.Error("due at the interval")
	}
	if DeviationStarts(c, now.Add(-299*time.Second), now) || !DeviationStarts(c, now.Add(-300*time.Second), now) {
		t.Error("deviation delay")
	}
	in := ActionInput{ActionTaken: "  ", ProductDisposition: "discarded"}
	if in.Validate() == nil {
		t.Error("an empty corrective action")
	}
	in = ActionInput{ActionTaken: "porta chiusa", ProductDisposition: "eaten"}
	if in.Validate() == nil {
		t.Error("an unknown disposition")
	}
}
