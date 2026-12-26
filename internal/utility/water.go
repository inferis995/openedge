package utility

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history"
)

// Balance is a district's water balance over a window. It is made of the time
// in which every meter is known: a loss worked out from an input of a whole day
// and an output of half of it is not a loss. nil is what is not known.
type Balance struct {
	InputM3  *float64 `json:"input_m3"`
	OutputM3 *float64 `json:"output_m3"`
	LossM3   *float64 `json:"loss_m3"`
	LossPct  *float64 `json:"loss_pct"`
	// Coverage is the part of the window gone by that every meter is known
	// for, 0 to 1.
	Coverage float64      `json:"coverage"`
	Meters   []MeterShare `json:"meters"`
}

// MeterShare is one meter of a balance: all it is known to have measured, and
// for how much of the window.
type MeterShare struct {
	TagID    int      `json:"tag_id"`
	Role     string   `json:"role"` // input, output
	M3       *float64 `json:"m3"`
	Coverage float64  `json:"coverage"`
}

const measureVolume = "volume"

// readMeters reads the district's meters over the windows: flows in m³/h, or
// totalizers in m³. inputs first, then outputs.
func (d *District) readMeters(ctx context.Context, h *history.Store, windows []history.Window) ([][]part, error) {
	ids := append(append([]int{}, d.Inputs...), d.Outputs...)
	got, err := meters(ctx, h, d.OrgID, ids, d.Measure == measureVolume, windows, nil)
	if err != nil {
		return nil, err
	}
	out := make([][]part, len(ids))
	for i, id := range ids {
		out[i] = got[id]
	}
	return out, nil
}

// Balance is the district's water balance over [from, to).
func (d *District) Balance(ctx context.Context, h *history.Store, from, to time.Time) (Balance, error) {
	width := 24 * time.Hour
	switch long := to.Sub(from); {
	case long <= 48*time.Hour:
		width = 5 * time.Minute
	case long <= 62*24*time.Hour:
		width = time.Hour
	}
	windows := cut(from, to, width)
	list, err := d.readMeters(ctx, h, windows)
	if err != nil {
		return Balance{}, err
	}
	var in, out float64
	var all, gone int64
	now := h.Now()
	for k, w := range windows {
		g := goneMs(w, now)
		ms := known(list, k, g)
		gone, all = gone+g, all+ms
		if ms == 0 {
			continue
		}
		for i := range list {
			if v := list[i][k].within(ms); i < len(d.Inputs) {
				in += v
			} else {
				out += v
			}
		}
	}
	b := Balance{InputM3: figure(in, all > 0), OutputM3: figure(out, all > 0), LossM3: figure(in-out, all > 0),
		LossPct: figure(100*(in-out)/in, all > 0 && in > 0), Coverage: coverage(all, gone), Meters: []MeterShare{}}
	for i, ps := range list {
		m := MeterShare{Role: "input"}
		if i < len(d.Inputs) {
			m.TagID = d.Inputs[i]
		} else {
			m.TagID, m.Role = d.Outputs[i-len(d.Inputs)], "output"
		}
		var sum float64
		var ms int64
		for k := range ps {
			sum, ms = sum+ps[k].quantity, ms+ps[k].known
		}
		m.M3, m.Coverage = figure(sum, ms > 0), coverage(ms, gone)
		b.Meters = append(b.Meters, m)
	}
	return b, nil
}

// NightFlow is a district's minimum night flow for one night.
type NightFlow struct {
	MNF float64   `json:"mnf_m3h"`
	At  time.Time `json:"at"`
	Avg float64   `json:"avg_m3h"`
	// Buckets is in how many of the night's intervals every meter is known,
	// out of Expected.
	Buckets  int `json:"buckets"`
	Expected int `json:"buckets_expected"`
}

// Enough reports whether the night is known well enough to judge it by: the
// lowest flow of a few minutes is not the lowest of the night.
func (n *NightFlow) Enough() bool { return 2*n.Buckets >= n.Expected }

// Why a night has no figure.
var (
	// ErrNightNotIn: a meter has been heard of last before the night ended.
	// What it showed in the evening is not what flowed at three.
	ErrNightNotIn = errors.New("the meters have not sent the night's readings yet")
	// ErrNoNightData: no interval of the night has every meter known.
	ErrNoNightData = errors.New("no complete night data: every meter needs values through the night window")
)

// NightWindow is the night of a local date: [start, end) on that date, by the
// clock on the wall.
func (d *District) NightWindow(night time.Time) (time.Time, time.Time) {
	at := func(minute int) time.Time {
		return time.Date(night.Year(), night.Month(), night.Day(), 0, minute, 0, 0, d.Location())
	}
	return at(d.NightStart), at(d.NightEnd)
}

// NightBuckets is how many intervals a night is cut into.
func (d *District) NightBuckets(night time.Time) int {
	from, to := d.NightWindow(night)
	return len(d.nightWindows(from, to))
}

func (d *District) nightWindows(from, to time.Time) []history.Window {
	width := max(time.Duration(d.BucketMin)*time.Minute, time.Minute)
	var out []history.Window
	for a := from; a.Before(to); a = a.Add(width) {
		w := history.Window{From: a, To: a.Add(width)}
		if w.To.After(to) {
			w.To = to
		}
		out = append(out, w)
	}
	return out
}

// How long a night waits for the readings of a meter that is silent. One whose
// value is stored only when it changes says nothing as long as it stands still,
// a closed valve for weeks: the others are heard of, and after a day it is
// taken to have stood still. When none is heard of the site is away, and only
// after a week nobody will send its night any more.
const (
	waitForOne = 24 * time.Hour
	waitForAll = 7 * 24 * time.Hour
)

// Night is the minimum night flow of a local date: the lowest average net
// inflow (inputs − outputs, in m³/h) of an interval of the night. What flows in
// while nobody draws water is mostly leakage. The flow of a totalizer is what
// it counted in the interval over its hours.
func (d *District) Night(ctx context.Context, h *history.Store, night time.Time) (NightFlow, error) {
	from, to := d.NightWindow(night)
	windows := d.nightWindows(from, to)
	if len(windows) == 0 {
		return NightFlow{}, ErrNoNightData
	}
	heard, of, err := d.heard(ctx, h, windows[len(windows)-1].From)
	if err != nil {
		return NightFlow{}, err
	}
	wait := waitForOne
	if heard == 0 {
		wait = waitForAll
	}
	if heard < of && h.Now().Sub(to) < wait {
		return NightFlow{}, ErrNightNotIn
	}
	list, err := d.readMeters(ctx, h, windows)
	if err != nil {
		return NightFlow{}, err
	}
	nf := NightFlow{MNF: math.Inf(1), Expected: len(windows)}
	var sum float64
	for k, w := range windows {
		length := w.To.Sub(w.From).Milliseconds()
		if known(list, k, length) < length-1000 {
			continue
		}
		var net float64
		for i := range list {
			// The average over the time it is known, whatever milliseconds of
			// it are missing.
			v := list[i][k].within(3_600_000)
			if i >= len(d.Inputs) {
				v = -v
			}
			net += v
		}
		nf.Buckets++
		sum += net
		if net < nf.MNF {
			nf.MNF, nf.At = net, w.From
		}
	}
	if nf.Buckets == 0 {
		return NightFlow{}, ErrNoNightData
	}
	nf.MNF, nf.Avg = *figure(nf.MNF, true), *figure(sum/float64(nf.Buckets), true)
	return nf, nil
}

// heard is how many of the meters have been heard of since an instant, good
// news or bad.
func (d *District) heard(ctx context.Context, h *history.Store, since time.Time) (n, of int, err error) {
	ids := append(append([]int{}, d.Inputs...), d.Outputs...)
	tags, missing, err := h.Tags(ctx, history.Caller{Org: d.OrgID}, ids)
	if err != nil {
		return 0, 0, err
	}
	if len(missing) > 0 || len(tags) == 0 {
		return 0, 0, ErrNoNightData
	}
	spans, err := h.Spans(ctx, tags)
	if err != nil {
		return 0, 0, err
	}
	for _, s := range spans {
		if s.Last != nil && s.Last.Time >= since.UnixMilli() {
			n++
		}
	}
	return n, len(spans), nil
}

// Recorded is a night that was worked out and stored.
type Recorded struct {
	NightFlow
	Over bool
	// Again: it was stored as over the threshold already.
	Again bool
	// Latest: no later night of the district is stored. Only that one says
	// how the district is.
	Latest bool
}

// Record works out a night and stores it. A night that has no figure is left
// as it is stored.
func (d *District) Record(ctx context.Context, db *sql.DB, h *history.Store, night time.Time) (Recorded, error) {
	nf, err := d.Night(ctx, h, night)
	if err != nil {
		return Recorded{}, err
	}
	r := Recorded{NightFlow: nf, Over: d.Threshold != nil && nf.MNF > *d.Threshold}
	date := night.Format(dayFormat)
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM water_mnf WHERE district_id = $1 AND night = $2::date AND over)`,
		d.ID, date).Scan(&r.Again); err != nil {
		return r, err
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO water_mnf (district_id, night, mnf_m3h, mnf_at, avg_m3h, buckets, over, computed_at)
		VALUES ($1, $2::date, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (district_id, night) DO UPDATE SET mnf_m3h = EXCLUDED.mnf_m3h, mnf_at = EXCLUDED.mnf_at,
			avg_m3h = EXCLUDED.avg_m3h, buckets = EXCLUDED.buckets, over = EXCLUDED.over, computed_at = EXCLUDED.computed_at`,
		d.ID, date, nf.MNF, nf.At, nf.Avg, nf.Buckets, r.Over, h.Now()); err != nil {
		return r, fmt.Errorf("storing the night: %w", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT NOT EXISTS (SELECT 1 FROM water_mnf WHERE district_id = $1 AND night > $2::date)`,
		d.ID, date).Scan(&r.Latest); err != nil {
		return r, err
	}
	return r, nil
}

const dayFormat = "2006-01-02"
