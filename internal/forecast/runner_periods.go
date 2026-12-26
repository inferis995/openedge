package forecast

import (
	"context"
	"log"
	"math"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history"
)

// periods works out a reliable counter's or state's totals by the end of the
// shift, the day and the month: what was measured so far, and the forecast for
// the rest.
func (r *Runner) periods(ctx context.Context, res *Result, job *Job, now time.Time) []PeriodTotal {
	if res.Status != StatusOK || (res.Kind != KindCounter && res.Kind != KindState) {
		return nil
	}
	last := lastObserved(job.Series)
	if res.Kind == KindCounter && math.IsNaN(last) {
		return nil
	}
	windows := job.Calendar.Windows(now)
	so, err := r.soFar(ctx, res.TagID, res.Kind, windows, now)
	if err != nil {
		log.Printf("[FORECAST] tag %d: period history: %v", res.TagID, err)
		return nil
	}
	var out []PeriodTotal
	for i := range so {
		if math.IsNaN(so[i]) {
			continue
		}
		if t, ok := ProjectTotal(&res.Forecast, res.Kind, last, so[i], &windows[i]); ok {
			out = append(out, t)
		}
	}
	return out
}

// soFar is what a counter counted, resets included, or the hours a state was
// on, from the start of each window to now; NaN when nothing is known. What
// began to be measured later counts from there.
func (r *Runner) soFar(ctx context.Context, tagID int, kind Kind, windows []Window, now time.Time) ([]float64, error) {
	out := make([]float64, len(windows))
	past := make([]history.Window, 0, len(windows))
	at := make([]int, 0, len(windows))
	for i := range windows {
		if now.Sub(windows[i].Start) >= time.Millisecond {
			past, at = append(past, history.Window{From: windows[i].Start, To: now}), append(at, i)
			out[i] = math.NaN()
		}
	}
	if len(past) == 0 {
		return out, nil
	}
	if kind == KindState {
		b, err := r.state(ctx, tagID, past)
		if err != nil {
			return nil, err
		}
		for k := range b {
			if b[k].GoodMs > 0 {
				out[at[k]] = (time.Duration(b[k].InMs) * time.Millisecond).Hours()
			}
		}
		return out, nil
	}
	tags, _, err := r.Hist.Tags(ctx, history.Caller{}, []int{tagID})
	if err != nil || len(tags) == 0 {
		return nil, err
	}
	m, err := r.Hist.Meters(ctx, tags, past, nil)
	if err != nil {
		return nil, err
	}
	for k := range m[0] {
		out[at[k]] = m[0][k].Increase
	}
	return out, nil
}
