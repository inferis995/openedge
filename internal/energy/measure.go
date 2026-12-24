package energy

import (
	"context"
	"math"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// How a tag's history becomes a quantity, for the daily rows, the profile and
// the quarter-hour peaks.
//
// A counter is spread over the time between its readings, whatever the line
// its tag is drawn with: a meter read every eight hours has used something in
// each of them. What it counted while its gateway was away is the difference
// between the registers around the outage, and is counted. A rate (a power) is
// integrated over the time its value is known, and over no other.

// gauge is a tag and how it is read.
type gauge struct {
	tag     int
	counter bool
}

func (m *Meter) gauge() gauge { return gauge{tag: *m.TagID, counter: m.Mode != ModePower} }

// measured is what a gauge gave in a stretch of time.
type measured struct {
	quantity float64 // in the tag's unit (a rate's × hours); NaN when nothing is known
	// known is for how long the quantity is known, read the part of it before
	// the last reading: a counter that has not been read since says nothing
	// yet of what came after.
	known, read time.Duration
	// value is the last one: the rate, or the register.
	value float64
	last  time.Time // of a counter, when it was read last, at most the end
	count int64     // good readings
	drops []history.Drop
}

func nothing() measured { return measured{quantity: math.NaN(), value: math.NaN()} }

func (m *measured) add(o *measured) {
	if math.IsNaN(o.quantity) {
		return
	}
	if math.IsNaN(m.quantity) {
		m.quantity = 0
	}
	m.quantity += o.quantity
	m.known, m.read, m.count = m.known+o.known, m.read+o.read, m.count+o.count
	m.value, m.last, m.drops = o.value, o.last, append(m.drops, o.drops...)
}

func ms(v int64) time.Duration { return time.Duration(v) * time.Millisecond }

// measure reads the gauges over the windows: one pass over each tag's history,
// however many windows there are. A tag that is not the organization's is not
// in the answer.
func measure(ctx context.Context, st *history.Store, org int, gauges []gauge, windows []history.Window) (map[gauge][]measured, error) {
	out := map[gauge][]measured{}
	if org <= 0 || len(gauges) == 0 || len(windows) == 0 {
		return out, nil
	}
	ids := make([]int, len(gauges))
	for i, g := range gauges {
		ids[i] = g.tag
	}
	tags, _, err := st.Tags(ctx, history.Caller{Org: org}, uniq(ids))
	if err != nil {
		return nil, err
	}
	byID := map[int]*history.Tag{}
	for _, t := range tags {
		if !t.Text() {
			byID[t.ID] = t
		}
	}
	var counters, rates []*history.Tag
	for _, g := range gauges {
		t := byID[g.tag]
		if _, done := out[g]; done || t == nil {
			continue
		}
		out[g] = nil
		if g.counter {
			counter := *t
			counter.Line = history.Linear
			counters = append(counters, &counter)
		} else {
			rates = append(rates, t)
		}
	}
	meters, err := st.Meters(ctx, counters, windows, nil)
	if err != nil {
		return nil, err
	}
	now := st.Now()
	for i, t := range counters {
		fs := make([]measured, len(windows))
		for j := range windows {
			fs[j] = ofCounter(&meters[i][j], windows[j], now)
		}
		out[gauge{t.ID, true}] = fs
	}
	buckets, err := st.Windows(ctx, rates, windows, nil)
	if err != nil {
		return nil, err
	}
	for i, t := range rates {
		fs := make([]measured, len(windows))
		for j := range windows {
			b := &buckets[i][j]
			fs[j] = measured{quantity: history.Integral.Of(b), known: ms(b.GoodMs), read: ms(b.GoodMs), value: history.Last.Of(b), count: b.Count}
		}
		out[gauge{t.ID, false}] = fs
	}
	return out, nil
}

func ofCounter(m *history.Meter, w history.Window, now time.Time) measured {
	out := measured{quantity: m.Increase, known: ms(m.CoveredMs()), value: math.NaN(), count: m.Count, drops: m.Drops}
	out.read = out.known
	if m.End == nil {
		return out
	}
	out.value, out.last = m.End.Value, m.End.At
	end := w.To
	if end.After(now) {
		end = now
	}
	if tail := end.Sub(later(m.End.At, w.From)); tail > 0 {
		out.read = max(0, out.known-tail)
	}
	return out
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// windowSet collects windows, each once.
type windowSet struct {
	list []history.Window
	at   map[[2]int64]int
}

func (s *windowSet) add(iv reports.Interval) int {
	k := [2]int64{iv.From.UnixMilli(), iv.To.UnixMilli()}
	if i, ok := s.at[k]; ok {
		return i
	}
	if s.at == nil {
		s.at = map[[2]int64]int{}
	}
	s.at[k] = len(s.list)
	s.list = append(s.list, history.Window{From: iv.From, To: iv.To})
	return len(s.list) - 1
}
