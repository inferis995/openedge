package history

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"sync"
	"time"
)

// Column is a series of values; one that is not there (NaN) is null in JSON.
type Column []float64

// MarshalJSON writes the shortest form that reads back as the same number.
func (c Column) MarshalJSON() ([]byte, error) {
	b := make([]byte, 0, 2+len(c)*8)
	b = append(b, '[')
	for i, v := range c {
		if i > 0 {
			b = append(b, ',')
		}
		b = appendNumber(b, v)
	}
	return append(b, ']'), nil
}

func appendNumber(b []byte, v float64) []byte {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return append(b, "null"...)
	}
	if a := math.Abs(v); a != 0 && (a < 1e-6 || a >= 1e21) {
		return strconv.AppendFloat(b, v, 'e', -1, 64)
	}
	return strconv.AppendFloat(b, v, 'f', -1, 64)
}

// Number is a value that may be missing.
type Number float64

// None is no value.
var None = Number(math.NaN())

// MarshalJSON writes null for a missing value.
func (n Number) MarshalJSON() ([]byte, error) { return appendNumber(nil, float64(n)), nil }

// Reading is one stored reading.
type Reading struct {
	Time    int64  `json:"time"` // epoch ms
	Value   Number `json:"value"`
	Quality int    `json:"quality"` // 0 good, 1 uncertain, 2 bad
}

// Mode is what a query returns.
type Mode string

const (
	// Auto is what a chart needs: the readings when they are few enough to
	// draw, otherwise intervals with the extremes of each.
	Auto Mode = "auto"
	// Raw is the readings as they were stored.
	Raw Mode = "raw"
	// Intervals is one row per interval, with the functions asked for.
	Intervals Mode = "interval"
)

// Function is what is calculated over an interval.
type Function string

// The functions. All of those that depend on it count time, not readings.
const (
	Average       Function = "average"        // weighted by time
	Min           Function = "min"            //
	Max           Function = "max"            //
	Range         Function = "range"          // max - min
	StdDev        Function = "stddev"         // weighted by time
	First         Function = "first"          // the value when the interval begins
	Last          Function = "last"           // the value when it ends
	Delta         Function = "delta"          // last - first
	Increase      Function = "increase"       // how much a counter went up, resets included
	Integral      Function = "integral"       // value × hours
	Count         Function = "count"          // good readings
	PercentGood   Function = "percent_good"   // of the time, with a usable value
	SampleAverage Function = "sample_average" // of the readings, whatever the time between them
)

// Functions are all of them.
var Functions = []Function{Average, Min, Max, Range, StdDev, First, Last, Delta, Increase, Integral, Count, PercentGood, SampleAverage}

// forTexts are the ones that mean something for a STRING tag.
var forTexts = map[Function]bool{First: true, Last: true, Count: true, PercentGood: true}

// Of is the function's value over an interval.
func (f Function) Of(b *Bucket) float64 { return tidy(f.of(b)) }

// tidy drops the noise that sums of fractions leave in the last digits.
func tidy(v float64) float64 {
	if v == 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return v
	}
	r, err := strconv.ParseFloat(strconv.FormatFloat(v, 'e', 12, 64), 64)
	if err != nil {
		return v
	}
	return r
}

func (f Function) of(b *Bucket) float64 {
	switch f {
	case Average:
		return b.Avg()
	case Min:
		return b.Min
	case Max:
		return b.Max
	case Range:
		return b.Max - b.Min
	case StdDev:
		return b.StdDev()
	case First:
		return b.first()
	case Last:
		return b.Last
	case Delta:
		return b.Last - b.first()
	case Increase:
		if b.GoodMs == 0 && b.Count == 0 {
			return math.NaN()
		}
		return b.Counter
	case Integral:
		if b.GoodMs == 0 {
			return math.NaN()
		}
		return b.Integral()
	case Count:
		return float64(b.Count)
	case PercentGood:
		return b.PercentGood()
	case SampleAverage:
		return b.SampleAvg()
	}
	return math.NaN()
}

// Unit is the unit of the function's values for a tag measured in unit.
func (f Function) Unit(unit string) string {
	switch f {
	case Count:
		return ""
	case PercentGood:
		return "%"
	case Integral:
		if unit == "" {
			return "h"
		}
		return unit + "·h"
	}
	return unit
}

// Query is a question about some tags over a window.
type Query struct {
	Start, End time.Time
	Mode       Mode
	// Points is about how many values a chart can show.
	Points int
	// Interval of Intervals; when it is not given, one that makes about
	// Points of them.
	Interval  Interval
	Functions []Function
	Loc       *time.Location
	// Limit bounds the readings of Raw.
	Limit int
	// Line, when set, replaces the tags' own.
	Line Line
}

// Limits of a query.
const (
	MaxPoints       = 10_000
	DefaultPoints   = 1_000
	MaxRaw          = 100_000
	DefaultRaw      = 10_000
	chartRows       = 20_000  // readings of a tag read for a chart
	calculationRows = 600_000 // and for figures
	minuteRows      = 600_000 // minutes, for both: more than a year
)

// Check fills in what was left out and refuses what cannot be answered.
func (q *Query) Check() error {
	if !q.End.After(q.Start) {
		return fmt.Errorf("the end must be after the start")
	}
	if q.Loc == nil {
		q.Loc = time.UTC
	}
	switch q.Mode {
	case "":
		q.Mode = Auto
		if !q.Interval.IsZero() || len(q.Functions) > 0 {
			q.Mode = Intervals
		}
	case Auto, Raw, Intervals:
	default:
		return fmt.Errorf("unknown mode %q: use auto, raw or interval", q.Mode)
	}
	if q.Points < 0 || q.Points > MaxPoints {
		return fmt.Errorf("points must be between 1 and %d", MaxPoints)
	}
	if q.Points == 0 {
		q.Points = DefaultPoints
	}
	if q.Limit < 0 || q.Limit > MaxRaw {
		return fmt.Errorf("limit must be between 1 and %d", MaxRaw)
	}
	if q.Limit == 0 {
		q.Limit = DefaultRaw
	}
	for _, f := range q.Functions {
		if !known(f) {
			return fmt.Errorf("unknown function %q: use %v", f, Functions)
		}
	}
	if q.Mode == Intervals && len(q.Functions) == 0 {
		q.Functions = []Function{Average, Min, Max}
	}
	if q.Interval.IsZero() {
		q.Interval = Nice(q.Start, q.End, q.Points)
	}
	switch q.Line {
	case "", Linear, Step:
	default:
		return fmt.Errorf("unknown line %q: use linear or step", q.Line)
	}
	return nil
}

func known(f Function) bool {
	for _, g := range Functions {
		if f == g {
			return true
		}
	}
	return false
}

// Series is one tag's answer.
type Series struct {
	*Tag
	Mode Mode `json:"mode"` // raw or interval
	// Source is what was read: "raw", or the coarsest rollup ("1m", "1h",
	// "1d"), whose figures are close but not to the last reading.
	Source   string `json:"source"`
	Interval string `json:"interval,omitempty"`
	// Times are the instants of the readings, or the beginnings of the
	// intervals (epoch ms).
	Times []int64 `json:"times"`
	// Columns: "value" for readings; "value", "min" and "max" for a chart's
	// intervals; the functions asked for otherwise. null: no usable value.
	Columns map[string]Column `json:"columns"`
	// Quality of the readings: 0 good, 1 uncertain, 2 bad. Left out when all
	// are good.
	Quality []int `json:"quality,omitempty"`
	// Texts are the values of a STRING tag: a value is an index in it.
	Texts []string `json:"texts,omitempty"`

	// Before is the last reading before the window: the value it begins with.
	Before *Reading `json:"before,omitempty"`
	// After is the first reading after the window, towards which a straight
	// line goes.
	After *Reading `json:"after,omitempty"`
	// KnownUntil is the instant up to which the last value holds: the end of
	// the window, or now.
	KnownUntil int64 `json:"known_until,omitempty"`
	// Truncated: there are more readings than the limit; the next page
	// begins at Next.
	Truncated bool  `json:"truncated,omitempty"`
	Next      int64 `json:"next,omitempty"`
}

// parallel is how many tags are read at once, out of the pool's connections.
const parallel = 4

// Each runs f for every tag, some at once, and returns the first error.
func Each(ctx context.Context, tags []*Tag, f func(ctx context.Context, i int, t *Tag) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		wg    sync.WaitGroup
		once  sync.Once
		first error
		slots = make(chan struct{}, parallel)
	)
	for i, t := range tags {
		slots <- struct{}{}
		if ctx.Err() != nil {
			<-slots
			break
		}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			if err := f(ctx, i, t); err != nil {
				once.Do(func() { first = err; cancel() })
			}
		}()
	}
	wg.Wait()
	if first == nil {
		return ctx.Err()
	}
	return first
}

// Query answers for each tag, in the order given.
//
//nolint:gocritic // a copy: what is missing in the request is filled in here
func (s *Store) Query(ctx context.Context, tags []*Tag, q Query) ([]*Series, error) {
	if err := q.Check(); err != nil {
		return nil, err
	}
	out := make([]*Series, len(tags))
	err := Each(ctx, tags, func(ctx context.Context, i int, t *Tag) error {
		if q.Line != "" && !t.Text() {
			c := *t
			c.Line = q.Line
			t = &c
		}
		var err error
		if q.Mode == Raw {
			out[i], err = s.raw(ctx, t, &q)
		} else {
			out[i], err = s.series(ctx, t, &q)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func asReading(g *group) *Reading {
	if g == nil {
		return nil
	}
	r := &Reading{Time: g.t1, Value: Number(g.last)}
	switch {
	case math.IsNaN(g.last):
		r.Quality = Bad
	case g.uncertain > 0:
		r.Quality = Uncertain
	}
	return r
}

// readings collects single readings up to a limit.
type readings struct {
	limit   int
	over    bool
	times   []int64
	values  Column
	quality []int
	marked  bool // some are not good
}

func (r *readings) add(g *group) {
	if r.over {
		return
	}
	if len(r.times) >= r.limit || g.n+g.bad != 1 {
		r.over = true
		return
	}
	a := asReading(g)
	r.times, r.values, r.quality = append(r.times, a.Time), append(r.values, float64(a.Value)), append(r.quality, a.Quality)
	r.marked = r.marked || a.Quality != Good
}

func (r *readings) into(s *Series) {
	s.Mode, s.Interval = Raw, ""
	s.Times, s.Columns = r.times, map[string]Column{"value": r.values}
	if s.Times == nil {
		s.Times, s.Columns["value"] = []int64{}, Column{}
	}
	if r.marked {
		s.Quality = r.quality
	}
}

// raw returns the readings as they are.
func (s *Store) raw(ctx context.Context, t *Tag, q *Query) (*Series, error) {
	lo, hi := q.Start.UnixMilli(), q.End.UnixMilli()
	out := &Series{Tag: t, Source: raw.String()}
	var x texts
	b, err := s.before(ctx, t, lo, &x)
	if err != nil {
		return nil, err
	}
	out.Before = asReading(b)
	r := readings{limit: q.Limit}
	rows, err := s.db.QueryContext(ctx, `SELECT `+rawColumns+`
		FROM tag_history WHERE tag_id = $1 AND time >= $2 AND time < $3 ORDER BY time LIMIT $4`, t.ID, ts(lo), ts(hi), q.Limit+1)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		g, err := scanReading(rows, t, &x)
		if err != nil {
			return nil, err
		}
		if len(r.times) == q.Limit {
			out.Truncated, out.Next = true, g.t0
			break
		}
		r.add(&g)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	r.into(out)
	out.Texts = x.names
	out.KnownUntil = min(hi, s.now().UnixMilli())
	return out, nil
}

// series returns intervals, or the readings when a chart can show them all.
func (s *Store) series(ctx context.Context, t *Tag, q *Query) (*Series, error) {
	bounds, err := q.Interval.Bounds(q.Start, q.End, q.Loc)
	if err != nil {
		return nil, err
	}
	budget, r := int64(calculationRows), readings{limit: -1}
	if q.Mode == Auto {
		budget = chartRows
		r.limit = max(2*q.Points, 500)
	}
	w, err := s.walk(ctx, t, bounds, budget, func(w *walker) {
		if q.Mode == Auto {
			w.onGroup = r.add
		}
	})
	if err != nil {
		return nil, err
	}
	out := &Series{
		Tag: t, Mode: Intervals, Source: w.from.String(), Interval: q.Interval.String(),
		Before: asReading(w.first), After: asReading(w.next), Texts: w.texts.names,
	}
	if w.started {
		out.KnownUntil = min(w.end(), w.now)
	}
	if q.Mode == Auto && !r.over {
		r.into(out)
		out.Source = raw.String()
		return out, nil
	}

	// What is after now has not happened.
	n := len(w.buckets)
	for n > 0 && w.buckets[n-1].Start >= w.now && w.buckets[n-1].Count == 0 {
		n--
	}
	out.Times, out.Columns = make([]int64, n), map[string]Column{}
	for i := range out.Times {
		out.Times[i] = w.buckets[i].Start
	}
	column := func(name string, f Function) {
		c := make(Column, n)
		for i := range c {
			c[i] = f.Of(&w.buckets[i])
		}
		out.Columns[name] = c
	}
	if q.Mode == Auto {
		// A held value is worth what it is, not the average of two states.
		if t.Line == Linear {
			column("value", Average)
		} else {
			column("value", Last)
		}
		if !t.Text() {
			column("min", Min)
			column("max", Max)
		}
		return out, nil
	}
	for _, f := range q.Functions {
		if t.Text() && !forTexts[f] {
			continue
		}
		column(string(f), f)
	}
	return out, nil
}
