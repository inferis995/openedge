package handlers

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/calc"
	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
)

// A formula tried from the page is worked out over its whole window, however
// many readings are in it, with the live value on top.
func TestTriedFormulaCoversItsWholeWindow(t *testing.T) {
	d := historytest.New(t)
	now := time.Now().Truncate(time.Second)
	// Twelve hours at 10, then twelve at 30, four readings a second: 345,600.
	d.Exec(`INSERT INTO tag_history (time, tag_id, value) SELECT $1::timestamptz - i * interval '250 milliseconds', 1,
		CASE WHEN i > 172800 THEN 10 ELSE 30 END FROM generate_series(1, 345600) i`, now)
	src := &liveSource{ctx: context.Background(), db: d.DB, current: func(id int) (calc.Sample, bool) {
		return calc.Sample{Ts: now.UnixMilli() - 100, V: 55}, id == 1
	}}
	for expression, want := range map[string]float64{
		`avg(t1, "24h")`:      20,
		`integral(t1, "24h")`: 480,
		`min(t1, "24h")`:      10,
		`max(t1, "24h")`:      55,
		`delta(t1, "24h")`:    45,
		`avg(t1, "1h")`:       30,
	} {
		p, err := calc.Compile(expression, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if r := p.Eval(src, now.UnixMilli()); r.Q != calc.Good || math.Abs(r.V-want) > want/1000 {
			t.Errorf("%s: %+v, want %v", expression, r, want)
		}
	}
	// A tag that has been read for an hour only: the figure is of that hour,
	// and uncertain.
	d.Exec(`INSERT INTO tag_history (time, tag_id, value) VALUES ($1, 2, 8)`, now.Add(-time.Hour))
	p, err := calc.Compile(`avg(t2, "2h")`, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r := p.Eval(src, now.UnixMilli()); r.Q != calc.Uncertain || r.V != 8 {
		t.Errorf("half known: %+v", r)
	}
	if src.err != nil {
		t.Fatal(src.err)
	}
}
