package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/lib/pq"
)

// A counter that has to be accounted for: what it showed at the two ends of a
// period, what it counted in between, and every time it went back.
//
// Windows gives what a counter went up while it was read (Increase). A meter
// says more than that: what it counted while nobody could read it is the
// difference between the two readings around the outage, and a bill or an
// energy balance that leaves it out is short of it.

// Register is what a counter showed at an instant.
type Register struct {
	At    time.Time `json:"at"`
	Value float64   `json:"value"`
}

// Drop is a counter going back: it was replaced or set to zero, or it
// reached its largest value and began again.
type Drop struct {
	Since    time.Time `json:"since"` // the last reading before it
	At       time.Time `json:"at"`    // the first one after it
	From     float64   `json:"from"`
	To       float64   `json:"to"`
	Rollover bool      `json:"rollover"`
}

// Meter is what a counter did in a window.
type Meter struct {
	// Increase is how much it counted, NaN when nothing is known.
	Increase float64
	// Start and End are the registers at the two ends of the window. Between
	// two readings a counter with straight lines is taken to have gone on
	// evenly; At is then the end of the window, and otherwise the instant of
	// the reading the value comes from. Start is the first reading in the
	// window when there is none before it. nil: not known.
	Start, End *Register
	// Drops are the times it went back, at most MaxDrops of them.
	Drops []Drop

	// GoodMs and BadMs are as in Bucket. AcrossMs is the part of BadMs that
	// lies between two good readings: what was counted in it is in Increase,
	// and only how it was spread over that time is not known.
	GoodMs, BadMs, AcrossMs int64
	Count                   int64 // good readings in the window
}

// MaxDrops is how many times a tag may go back in one query and still have
// each of them listed. A quantity that does it more often is no counter.
const MaxDrops = 1000

// CoveredMs is for how long what the counter counted is known.
func (m *Meter) CoveredMs() int64 { return m.GoodMs + m.AcrossMs }

// Resets is how many times it was replaced or set to zero, Rollovers how many
// it began again after its largest value.
func (m *Meter) Resets() int { return len(m.Drops) - m.Rollovers() }

// Rollovers: see Resets.
func (m *Meter) Rollovers() int {
	n := 0
	for i := range m.Drops {
		if m.Drops[i].Rollover {
			n++
		}
	}
	return n
}

// AddMeters is what a counter did in several windows taken together, in time
// order.
func AddMeters(parts []Meter) Meter {
	out := Meter{Increase: math.NaN()}
	for i := range parts {
		p := &parts[i]
		if !math.IsNaN(p.Increase) {
			if math.IsNaN(out.Increase) {
				out.Increase = 0
			}
			out.Increase += p.Increase
		}
		if out.Start == nil {
			out.Start = p.Start
		}
		if p.End != nil {
			out.End = p.End
		}
		for _, d := range p.Drops { // one on the edge of two windows is in both
			if n := len(out.Drops); n == 0 || out.Drops[n-1].At.Before(d.At) {
				out.Drops = append(out.Drops, d)
			}
		}
		out.GoodMs, out.BadMs, out.AcrossMs = out.GoodMs+p.GoodMs, out.BadMs+p.BadMs, out.AcrossMs+p.AcrossMs
		out.Count += p.Count
	}
	return out
}

// Meters reads tags as counters over the windows, which may leave gaps
// between them or overlap: [i][j] is the i-th tag in the j-th window. A tag
// with straight lines is spread over the time between its readings; a meter
// read every eight hours has used something in each of them, whatever the line
// it is drawn with, and wants a copy of its Tag with Line set to Linear.
//
// largest, for the tags it names, is the highest value the counter can show
// (99999 for a meter of five digits). One that falls from below nine tenths of
// it was replaced or reset, not come to its end.
func (s *Store) Meters(ctx context.Context, tags []*Tag, windows []Window, largest map[int]float64) ([][]Meter, error) {
	out := make([][]Meter, len(tags))
	if len(windows) == 0 {
		return out, nil
	}
	bounds, err := boundsOf(windows)
	if err != nil {
		return nil, err
	}
	err = Each(ctx, tags, func(ctx context.Context, i int, t *Tag) error {
		m, merr := s.meter(ctx, t, bounds, largest[t.ID], calculationRows)
		if merr != nil {
			return fmt.Errorf("reading the history of %q: %w", t.Name, merr)
		}
		out[i] = make([]Meter, len(windows))
		for j, w := range windows {
			out[i][j] = m.window(w.From.UnixMilli(), w.To.UnixMilli())
		}
		return nil
	})
	return out, err
}

// boundsOf are the instants at which the windows begin and end, each once.
func boundsOf(windows []Window) ([]int64, error) {
	bounds := make([]int64, 0, 2*len(windows))
	for _, w := range windows {
		if w.To.UnixMilli() <= w.From.UnixMilli() {
			return nil, errors.New("the end of a window must be after its start")
		}
		bounds = append(bounds, w.From.UnixMilli(), w.To.UnixMilli())
	}
	slices.Sort(bounds)
	if bounds = slices.Compact(bounds); len(bounds) > MaxIntervals {
		return nil, ErrTooManyIntervals
	}
	return bounds, nil
}

// shown is a good reading of a counter.
type shown struct {
	t int64
	v float64
}

// metered follows a counter from one good reading to the next, over the
// intervals between consecutive bounds.
type metered struct {
	line    Line
	largest float64
	bounds  []int64
	buckets []Bucket

	up       []float64  // counted in each interval
	across   []int64    // ms of each interval between two good readings with a bad one in between
	away     []int64    // for each bound inside such a time, when that began; 0: none
	at       []Register // at each bound; At zero: not known
	first    []*shown   // the first and the last good reading in each interval
	last     []*shown
	drops    []Drop
	prev     *shown
	broken   int64 // since when the value has been bad; -1: it is not
	head     *shown
	headFrom int64   // broken when head was read
	again    []group // buckets of a rollup in which it went back
}

func (m *metered) find(t int64) int { // the interval holding t
	i, ok := slices.BinarySearch(m.bounds, t)
	if ok {
		return i
	}
	return i - 1
}

// take is one more group of readings, in time order.
func (m *metered) take(g *group) {
	if g.n == 0 {
		if m.broken < 0 {
			m.broken = g.t0
		}
		return
	}
	first, last := g.first, g.last
	if math.IsNaN(first) { // the bucket of a rollup that begins or ends with a bad reading
		first = g.min
	}
	if math.IsNaN(last) {
		last = g.max
	}
	here := &shown{g.t0, first}
	if m.prev == nil { // what came before is looked for at the end
		m.head, m.headFrom = here, m.broken
	} else {
		m.connect(m.prev, here, m.broken)
	}
	m.broken = -1
	i := m.find(g.t0)
	if m.prev == nil && g.t0 == m.bounds[i] {
		m.at[i] = Register{ts(g.t0), first}
	}
	end := &shown{g.t1, last}
	if i < len(m.up) {
		if g.t1 > g.t0 {
			if last < g.max || g.min < first {
				m.again = append(m.again, *g)
			} else {
				m.up[i] += last - first
			}
		}
		if m.first[i] == nil {
			m.first[i] = here
		}
		m.last[i] = end
	}
	m.prev = end
	if math.IsNaN(g.last) {
		m.broken = g.t1
	}
}

// step is how much a counter went up between two readings, and the drop
// there was between them, if there was one.
func (m *metered) step(a, b *shown) (float64, *Drop) {
	up := Advance(a.v, b.v, m.largest)
	if fell := a.v - b.v; fell <= 0 || fell < math.Abs(a.v)/100 {
		return up, nil
	}
	reset := max(b.v, 0)
	if a.v < 0.9*m.largest {
		up = reset
	}
	return up, &Drop{Since: ts(a.t), At: ts(b.t), From: a.v, To: b.v, Rollover: up != reset}
}

func (m *metered) drop(d *Drop) {
	if d != nil && len(m.drops) < MaxDrops {
		m.drops = append(m.drops, *d)
	}
}

// connect accounts for the time between two good readings. broken is since
// when nothing could be read before the second, -1 when it always could.
func (m *metered) connect(a, b *shown, broken int64) {
	up, d := m.step(a, b)
	m.drop(d)
	if m.line == Step {
		if b.t >= m.bounds[0] && b.t < m.bounds[len(m.bounds)-1] {
			m.up[m.find(b.t)] += up
		}
	}
	i, _ := slices.BinarySearch(m.bounds, a.t)
	for k := max(i-1, 0); k < len(m.bounds) && m.bounds[k] <= b.t; k++ {
		if at := m.bounds[k]; at > a.t {
			switch {
			case m.line == Linear && at == b.t:
				m.at[k] = Register{ts(b.t), b.v}
			case m.line == Linear && d == nil:
				m.at[k] = Register{ts(at), a.v + up*float64(at-a.t)/float64(b.t-a.t)}
			default: // what was read before the bound: the step to b is counted after it
				m.at[k] = Register{ts(a.t), a.v}
			}
			if broken >= 0 && at > broken {
				m.away[k] = max(broken, a.t)
			}
		}
		if k == len(m.up) {
			break
		}
		if m.line == Linear {
			m.up[k] += up * float64(max(0, min(b.t, m.bounds[k+1])-max(a.t, m.bounds[k]))) / float64(b.t-a.t)
		}
		if broken >= 0 {
			m.across[k] += max(0, min(b.t, m.bounds[k+1])-max(broken, a.t, m.bounds[k]))
		}
	}
}

// hold keeps the last register to the end.
func (m *metered) hold(a *shown) {
	for k := range m.bounds {
		if m.bounds[k] >= a.t && m.at[k].At.IsZero() {
			m.at[k] = Register{ts(a.t), a.v}
		}
	}
}

// window is what the counter did between two of the bounds.
func (m *metered) window(from, to int64) Meter {
	i, _ := slices.BinarySearch(m.bounds, from)
	j, _ := slices.BinarySearch(m.bounds, to)
	out := Meter{Increase: math.NaN()}
	var up float64
	for k := i; k < j; k++ {
		b := &m.buckets[k]
		up += m.up[k]
		out.GoodMs, out.BadMs, out.AcrossMs = out.GoodMs+b.GoodMs, out.BadMs+b.BadMs, out.AcrossMs+min(m.across[k], b.BadMs)
		out.Count += b.Count
		if out.Start == nil && m.first[k] != nil {
			out.Start = &Register{ts(m.first[k].t), m.first[k].v}
		}
		if m.last[k] != nil {
			out.End = &Register{ts(m.last[k].t), m.last[k].v}
		}
	}
	if m.line == Step && m.away[j] > 0 { // counted when it is back, after this window
		out.AcrossMs = max(0, out.AcrossMs-(to-max(from, m.away[j])))
	}
	if out.CoveredMs() > 0 || out.Count > 0 {
		out.Increase = tidy(up)
	}
	if r := m.at[i]; !r.At.IsZero() {
		out.Start = &r
	}
	if r := m.at[j]; !r.At.IsZero() {
		out.End = &r
	}
	for _, d := range m.drops {
		at := d.At.UnixMilli()
		if m.line == Step && at >= from && at < to || m.line == Linear && at > from && d.Since.UnixMilli() < to {
			out.Drops = append(out.Drops, d)
		}
	}
	return out
}

func newMetered(line Line, bounds []int64, largest float64) *metered {
	n := len(bounds) - 1
	return &metered{line: line, largest: largest, bounds: bounds, broken: -1, headFrom: -1,
		up: make([]float64, n), across: make([]int64, n), away: make([]int64, n+1), at: make([]Register, n+1), first: make([]*shown, n), last: make([]*shown, n)}
}

// meter goes through a counter's readings between the first and the last
// bound.
func (s *Store) meter(ctx context.Context, tag *Tag, bounds []int64, largest float64, budget int64) (*metered, error) {
	if tag.Text() {
		return nil, errors.New("it is a text, not a counter")
	}
	m := newMetered(tag.Line, bounds, largest)
	w, err := s.walk(ctx, tag, bounds, budget, func(w *walker) { w.onGroup = m.take })
	if err != nil {
		return nil, err
	}
	m.buckets = w.buckets
	if err := s.enter(ctx, tag, m, w); err != nil {
		return nil, err
	}
	if err := s.leave(ctx, tag, m, w); err != nil {
		return nil, err
	}
	if err := s.goThrough(ctx, tag, m); err != nil {
		return nil, err
	}
	slices.SortStableFunc(m.drops, func(a, b Drop) int { return a.At.Compare(b.At) })
	return m, nil
}

// enter connects the first good reading in the bounds, or the whole of them
// when there is none, with the last good one before.
func (s *Store) enter(ctx context.Context, tag *Tag, m *metered, w *walked) error {
	if w.first == nil {
		return nil
	}
	before, broken := &shown{w.first.t1, w.first.last}, m.headFrom
	if math.IsNaN(before.v) {
		broken = w.first.t1
		var err error
		if before, err = s.goodBefore(ctx, tag, w.first.t1); err != nil || before == nil {
			return err
		}
	}
	if m.head != nil {
		m.connect(before, m.head, broken)
		return nil
	}
	m.prev = before
	if broken >= 0 {
		m.broken = broken
	}
	return nil
}

// leave connects the last good reading with the first good one after the
// bounds, or holds it.
func (s *Store) leave(ctx context.Context, tag *Tag, m *metered, w *walked) error {
	if m.prev == nil {
		return nil
	}
	if w.next != nil {
		next, broken := &shown{w.next.t0, w.next.first}, m.broken
		if math.IsNaN(next.v) {
			var err error
			if next, err = s.goodAfter(ctx, tag, w.next.t0); err != nil {
				return err
			}
			if broken < 0 {
				broken = w.next.t0
			}
		}
		if next != nil {
			m.connect(m.prev, next, broken)
		}
	}
	m.hold(m.prev)
	return nil
}

// goodBefore is the last good reading before t. The daily rollup says in which
// day to look: a gateway that has been away for a month may have left a month
// of bad readings.
func (s *Store) goodBefore(ctx context.Context, tag *Tag, t int64) (*shown, error) {
	k, err := s.keeps(ctx)
	if err != nil {
		return nil, err
	}
	const good = `SELECT round(date_part('epoch', time) * 1000)::bigint, value FROM tag_history
		WHERE tag_id = $1 AND time < $2 AND time >= $3 AND quality < 2 AND value IS NOT NULL ORDER BY time DESC LIMIT 1`
	if !k.rollups {
		return scanShown(s.db.QueryRowContext(ctx, good, tag.ID, ts(t), time.Unix(0, 0)))
	}
	rows, err := s.goodDays(ctx, `SELECT bucket, round(date_part('epoch', last_time) * 1000)::bigint, max_value FROM tag_history_1d
		WHERE tag_id = $1 AND bucket < $2 AND good_count > 0 ORDER BY bucket DESC LIMIT 2`, tag.ID, ts(t))
	if err != nil {
		return nil, err
	}
	for _, d := range rows {
		r, err := scanShown(s.db.QueryRowContext(ctx, good, tag.ID, ts(min(t, d.day.Add(day).UnixMilli())), d.day))
		if err != nil || r != nil {
			return r, err
		}
		if d.at < t { // only the rollup is left of it
			return &shown{d.at, d.v}, nil
		}
	}
	return nil, nil
}

// goodAfter is the first good reading at or after t.
func (s *Store) goodAfter(ctx context.Context, tag *Tag, t int64) (*shown, error) {
	k, err := s.keeps(ctx)
	if err != nil {
		return nil, err
	}
	const good = `SELECT round(date_part('epoch', time) * 1000)::bigint, value FROM tag_history
		WHERE tag_id = $1 AND time >= $2 AND time < $3 AND quality < 2 AND value IS NOT NULL ORDER BY time LIMIT 1`
	if !k.rollups {
		return scanShown(s.db.QueryRowContext(ctx, good, tag.ID, ts(t), s.now().Add(time.Minute)))
	}
	rows, err := s.goodDays(ctx, `SELECT bucket, round(date_part('epoch', first_time) * 1000)::bigint, min_value FROM tag_history_1d
		WHERE tag_id = $1 AND bucket >= $2 AND good_count > 0 ORDER BY bucket LIMIT 2`, tag.ID, ts(floor(t, levels[dayLevel].width)))
	if err != nil {
		return nil, err
	}
	for _, d := range rows {
		r, err := scanShown(s.db.QueryRowContext(ctx, good, tag.ID, ts(max(t, d.day.UnixMilli())), d.day.Add(day)))
		if err != nil || r != nil {
			return r, err
		}
	}
	return nil, nil
}

// goodDay is a day with good readings: a rollup's bucket.
type goodDay struct {
	day time.Time
	at  int64
	v   float64
}

func (s *Store) goodDays(ctx context.Context, q string, args ...any) ([]goodDay, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []goodDay
	for rows.Next() {
		var d goodDay
		if err := rows.Scan(&d.day, &d.at, &d.v); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func scanShown(row *sql.Row) (*shown, error) {
	var r shown
	if err := row.Scan(&r.t, &r.v); errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return &r, nil
}

// goThrough reads again, reading by reading, the buckets of a rollup in which
// the counter went back: the rollup knows its ends and its extremes, which is
// not enough when it was reset twice or went past where it was. The first
// maxBroken of them, while the readings are kept.
func (s *Store) goThrough(ctx context.Context, tag *Tag, m *metered) error {
	if len(m.again) == 0 {
		return nil
	}
	k, err := s.keeps(ctx)
	if err != nil {
		return err
	}
	for n := range m.again {
		g := &m.again[n]
		i := m.find(g.t0)
		if n >= maxBroken || g.t0 < k.since[raw] {
			m.up[i] += m.guess(g)
			continue
		}
		var (
			prev *shown
			x    texts
		)
		if err := s.read(ctx, tag, segment{raw, g.t0, g.t1 + 1}, &x, func(r *group) error {
			if r.n == 0 {
				return nil
			}
			here := &shown{r.t0, r.first}
			if prev != nil {
				up, d := m.step(prev, here)
				m.up[i] += up
				m.drop(d)
			}
			prev = here
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

// guess is increase, with a drop to show for it.
func (m *metered) guess(g *group) float64 {
	first, last := g.first, g.last
	if math.IsNaN(first) || math.IsNaN(last) {
		return g.max - g.min
	}
	from, to, rest := &shown{g.t0, g.max}, &shown{g.t1, last}, g.max-first
	if last >= g.max { // reset, and past where it was
		from, to, rest = &shown{g.t0, first}, &shown{g.t1, g.min}, last-g.min
	}
	up, d := m.step(from, to)
	m.drop(d)
	return up + rest
}

// DayMark tells whether a day of a tag's history has changed: how many
// readings it holds, and what they add up to.
type DayMark struct {
	Day      time.Time // midnight UTC
	Readings int64
	Sum      float64
}

// Same reports whether the day is as it was; a sum of many readings is not
// always added up in the same order.
func (d DayMark) Same(o DayMark) bool {
	return d.Readings == o.Readings && math.Abs(d.Sum-o.Sum) <= 1e-9*max(math.Abs(d.Sum), 1)
}

// DayMarks are the marks of the UTC days from since on, for the tags that have
// readings in them. A day whose mark is not what it was has got late readings,
// or lost some: whatever was worked out from it can be worked out again. They
// come from the hourly rollup where there is one, so a change shows when the
// rollups the figures are made of have it too.
func (s *Store) DayMarks(ctx context.Context, tagIDs []int, since time.Time) (map[int][]DayMark, error) {
	k, err := s.keeps(ctx)
	if err != nil {
		return nil, err
	}
	q := `SELECT tag_id, date_trunc('day', time AT TIME ZONE 'UTC') AT TIME ZONE 'UTC', count(*), COALESCE(sum(value), 0)
		FROM tag_history WHERE tag_id = ANY($1) AND time >= $2 GROUP BY 1, 2 ORDER BY 1, 2`
	if k.rollups {
		q = `SELECT tag_id, date_trunc('day', bucket AT TIME ZONE 'UTC') AT TIME ZONE 'UTC', sum(sample_count)::bigint, COALESCE(sum(avg_value * good_count), 0)
			FROM tag_history_1h WHERE tag_id = ANY($1) AND bucket >= $2 GROUP BY 1, 2 ORDER BY 1, 2`
	}
	rows, err := s.db.QueryContext(ctx, q, pq.Array(tagIDs), ts(floor(since.UnixMilli(), levels[dayLevel].width)))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int][]DayMark{}
	for rows.Next() {
		var (
			id int
			d  DayMark
		)
		if err := rows.Scan(&id, &d.Day, &d.Readings, &d.Sum); err != nil {
			return nil, err
		}
		d.Day = d.Day.UTC()
		out[id] = append(out[id], d)
	}
	return out, rows.Err()
}
