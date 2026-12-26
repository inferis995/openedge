package history_test

import (
	"context"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
)

func TestSinceLast(t *testing.T) {
	d := historytest.New(t)
	ctx := context.Background()
	t0 := time.Date(2026, 5, 20, 10, 0, 0, 0, time.UTC)
	for i := range 10 {
		d.Put(1, t0.Add(time.Duration(i)*time.Minute+time.Microsecond), float64(i))
	}
	s := history.New(d.DB)
	tags, _, err := s.Tags(ctx, history.Caller{}, []int{1, 2})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		n    int
		from time.Time
		more bool
	}{
		{1, t0.Add(9 * time.Minute), true},
		{3, t0.Add(7 * time.Minute), true},
		{10, t0.Add(-time.Hour), false},
		{50, t0.Add(-time.Hour), false},
	} {
		from, more, err := s.SinceLast(ctx, tags[0], t0.Add(-time.Hour), t0.Add(time.Hour), c.n)
		if err != nil || !from.Equal(c.from) || more != c.more {
			t.Errorf("the last %d: %v %v %v, want %v %v", c.n, from, more, err, c.from, c.more)
		}
	}
	// A page before: up to where the last one began.
	if from, more, err := s.SinceLast(ctx, tags[0], t0, t0.Add(7*time.Minute), 3); err != nil || !from.Equal(t0.Add(4*time.Minute)) || !more {
		t.Errorf("the page before: %v %v %v", from, more, err)
	}
	if from, more, err := s.SinceLast(ctx, tags[1], t0, t0.Add(time.Hour), 3); err != nil || !from.Equal(t0) || more {
		t.Errorf("no readings: %v %v %v", from, more, err)
	}
}
