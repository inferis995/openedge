package utility

import (
	"context"
	"math"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history"
)

// The figures come from the historian's engine (internal/history), which
// counts time: a value holds, or goes straight, to the next one, and nothing
// is known after an outage has begun, or after now. A totalizer is spread over
// the time between its readings, whatever the line it is drawn with, and what
// it counted while nobody could read it is the difference of its registers.

// part is what a tag gave in a stretch of time: a rate times its hours, or
// what a totalizer counted, in the part of the stretch it is known for.
type part struct {
	quantity float64
	known    int64 // ms
	in       int64 // ms with the value in the band asked for
}

// meters reads tags of an organization over the windows. A tag that is not
// there has no answer: nothing is known of it.
func meters(ctx context.Context, h *history.Store, org int, ids []int, totalizers bool, windows []history.Window, bands map[int]history.Band) (map[int][]part, error) {
	out := map[int][]part{}
	if org <= 0 || len(ids) == 0 || len(windows) == 0 {
		return out, nil
	}
	tags, _, err := h.Tags(ctx, history.Caller{Org: org}, ids)
	if err != nil {
		return nil, err
	}
	numeric := make([]*history.Tag, 0, len(tags))
	for _, t := range tags {
		if !t.Text() {
			c := *t
			if totalizers {
				c.Line = history.Linear
			}
			numeric = append(numeric, &c)
		}
	}
	if totalizers {
		counted, merr := h.Meters(ctx, numeric, windows, nil)
		if merr != nil {
			return nil, merr
		}
		now := h.Now()
		for i, t := range numeric {
			ps, unread := make([]part, len(windows)), silent(counted[i], now)
			for k := range ps {
				m := &counted[i][k]
				if ms := m.CoveredMs() - common(windows[k], unread); ms > 0 && !math.IsNaN(m.Increase) {
					ps[k] = part{quantity: m.Increase, known: ms}
				}
			}
			out[t.ID] = ps
		}
		return out, nil
	}
	got, err := h.Windows(ctx, numeric, windows, bands)
	if err != nil {
		return nil, err
	}
	for i, t := range numeric {
		ps := make([]part, len(windows))
		for k := range ps {
			if b := &got[i][k]; b.GoodMs > 0 {
				ps[k] = part{quantity: b.Integral(), known: b.GoodMs, in: b.InMs}
			}
		}
		out[t.ID] = ps
	}
	return out, nil
}

// silent is the time after a totalizer's last reading, up to now: what it
// counted since will be in its next one. The windows are in time order. One
// that has said nothing for as long as a night waits for it stands still.
func silent(in []history.Meter, now time.Time) history.Window {
	for i := len(in) - 1; i >= 0; i-- {
		if last := in[i].End; last != nil {
			if now.Sub(last.At) < waitForOne {
				return history.Window{From: last.At, To: now}
			}
			break
		}
	}
	return history.Window{}
}

// common is for how long two windows are the same time, in ms.
func common(a, b history.Window) int64 {
	if b.From.After(a.From) {
		a.From = b.From
	}
	if b.To.Before(a.To) {
		a.To = b.To
	}
	return max(0, a.To.Sub(a.From).Milliseconds())
}

// cut cuts a period in stretches of width, short enough to tell for how long
// several tags are known together. They end where the buckets of a rollup do.
func cut(from, to time.Time, width time.Duration) []history.Window {
	var out []history.Window
	for a := from; a.Before(to); {
		b := a.Truncate(width).Add(width)
		if b.After(to) {
			b = to
		}
		out = append(out, history.Window{From: a, To: b})
		a = b
	}
	return out
}

// goneMs is how much of a window has gone by at now.
func goneMs(w history.Window, now time.Time) int64 {
	end := w.To
	if end.After(now) {
		end = now
	}
	return max(0, end.Sub(w.From).Milliseconds())
}

// known is for how long, out of the time gone by in it, all the tags are known
// in a window. One that has no answer is never known.
func known(list [][]part, k int, gone int64) int64 {
	for _, ps := range list {
		if ps == nil {
			return 0
		}
		gone = min(gone, ps[k].known)
	}
	return gone
}

// within is the part of a quantity that falls in ms of the time it is known.
func (p *part) within(ms int64) float64 {
	if p.known <= 0 {
		return 0
	}
	return p.quantity * float64(ms) / float64(p.known)
}

// coverage is known as a part, 0 to 1, of the time gone by.
func coverage(known, gone int64) float64 {
	if gone <= 0 {
		return 0
	}
	return math.Round(min(1, float64(known)/float64(gone))*1e4) / 1e4
}

// figure is a value for the answer, without the noise that sums of fractions
// leave in the last digits; nil when nothing is known.
func figure(v float64, some bool) *float64 {
	if !some || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	v = math.Round(v*1e6) / 1e6
	return &v
}
