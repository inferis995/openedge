package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Store reads the historian: the readings themselves (tag_history), or the
// 1-minute, 1-hour and 1-day rollups of them where there would be too many or
// where they are no longer kept.
type Store struct {
	db  *sql.DB
	now func() time.Time

	mu      sync.Mutex
	kept    kept
	checked time.Time
	minutes int64 // read of a tag at most, instead of its readings
}

// New makes a Store.
func New(db *sql.DB) *Store { return &Store{db: db, now: time.Now, minutes: minuteRows} }

// Tag is what the historian needs to know of a tag.
type Tag struct {
	ID          int                `json:"id"`
	OrgID       int                `json:"-"`
	SiteID      int                `json:"-"`
	Name        string             `json:"name"`
	Code        string             `json:"code"` // its address on the gateway
	Path        string             `json:"path"` // site / area / gateway
	DataType    string             `json:"data_type"`
	Unit        string             `json:"unit"`
	Decimals    int                `json:"decimals"`
	ValueLabels models.ValueLabels `json:"value_labels,omitempty"`
	Historize   bool               `json:"historize"`
	// Line is how the value goes from one reading to the next.
	Line Line `json:"line"`
	// The engineering range, when the tag is scaled.
	RangeMin *float64 `json:"range_min,omitempty"`
	RangeMax *float64 `json:"range_max,omitempty"`
}

// Text reports a tag whose values are texts.
func (t *Tag) Text() bool { return t.DataType == "STRING" }

// Discrete reports a tag whose values are states, not measurements: averages
// of them mean little.
func (t *Tag) Discrete() bool { return t.Text() || t.DataType == "BOOL" || len(t.ValueLabels) > 0 }

// LineOf is how a tag's value goes from one reading to the next: as it was
// set, or straight for a measured quantity and held for everything else.
func LineOf(setting, dataType string, labels models.ValueLabels) Line {
	switch {
	case dataType == "STRING" || dataType == "BOOL" || len(labels) > 0:
		return Step
	case setting == string(Linear), setting == string(Step):
		return Line(setting)
	case dataType == "REAL" || dataType == "LREAL":
		return Linear
	}
	return Step
}

// Caller is who asks: what they may see.
type Caller struct {
	Org  int // 0: every organization (a global administrator)
	User int // limited to their sites and areas, when they have some; 0: not limited
}

// Visible is the condition on a tag's area a and site s, given Org as $2 and
// User as $3.
const Visible = `($2 = 0 OR s.org_id = $2)
	AND ($3 = 0 OR (
		(NOT EXISTS (SELECT 1 FROM user_sites u WHERE u.user_id = $3) OR EXISTS (SELECT 1 FROM user_sites u WHERE u.user_id = $3 AND u.site_id = s.id))
		AND (NOT EXISTS (SELECT 1 FROM user_areas u WHERE u.user_id = $3) OR EXISTS (SELECT 1 FROM user_areas u WHERE u.user_id = $3 AND u.area_id = a.id))))`

// Tags loads tags in the order asked for. missing are the ones there are not,
// or that are not for the caller: the two are not told apart.
func (s *Store) Tags(ctx context.Context, who Caller, ids []int) (tags []*Tag, missing []int, err error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT t.id, s.org_id, s.id, COALESCE(NULLIF(t.alias, ''), t.code), t.code, s.name || ' / ' || a.name || ' / ' || g.name,
		       t.data_type, COALESCE(t.eu_unit, ''), COALESCE(t.eu_decimals, 2), t.value_labels, COALESCE(t.historize, false),
		       t.trend_line, t.scaling_enabled, t.scaling_eu_min, t.scaling_eu_max
		FROM tags t
		JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id
		WHERE t.id = ANY($1) AND `+Visible, pq.Array(ids), who.Org, who.User)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	byID := make(map[int]*Tag, len(ids))
	for rows.Next() {
		var (
			t      Tag
			line   string
			scaled bool
			lo, hi float64
		)
		if err := rows.Scan(&t.ID, &t.OrgID, &t.SiteID, &t.Name, &t.Code, &t.Path, &t.DataType, &t.Unit, &t.Decimals, &t.ValueLabels,
			&t.Historize, &line, &scaled, &lo, &hi); err != nil {
			return nil, nil, err
		}
		t.DataType = strings.ToUpper(t.DataType)
		t.Line = LineOf(line, t.DataType, t.ValueLabels)
		if scaled && hi != lo {
			lo, hi = min(lo, hi), max(lo, hi)
			t.RangeMin, t.RangeMax = &lo, &hi
		}
		byID[t.ID] = &t
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	seen := make(map[int]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if t := byID[id]; t != nil {
			tags = append(tags, t)
		} else {
			missing = append(missing, id)
		}
	}
	return tags, missing, nil
}

// level is where readings are taken from, finest first.
type level int

const (
	raw level = iota
	minute
	hour
	dayLevel
)

var levels = [...]struct {
	name  string
	view  string
	width int64 // ms
}{
	raw:      {"raw", "tag_history", 0},
	minute:   {"1m", "tag_history_1m", 60_000},
	hour:     {"1h", "tag_history_1h", msPerHour},
	dayLevel: {"1d", "tag_history_1d", 24 * msPerHour},
}

func (l level) String() string { return levels[l].name }

// kept is what the installation has: the rollups, and since when each level
// is complete (epoch ms, 0: since ever).
type kept struct {
	rollups bool
	since   [4]int64
}

// retentionFactor is how many times longer than the readings each level is
// kept (internal/db, rollupRetention); 0: for ever.
var retentionFactor = [...]int{raw: 1, minute: 1, hour: 3, dayLevel: 0}

func (s *Store) keeps(ctx context.Context) (kept, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if !s.checked.IsZero() && now.Sub(s.checked) < time.Minute && now.Sub(s.checked) >= 0 {
		return s.kept, nil
	}
	var k kept
	var days sql.NullString
	if err := s.db.QueryRowContext(ctx, `
		SELECT (SELECT count(*) = 3 FROM pg_attribute WHERE attname = 'good_count' AND attrelid IN
		          (to_regclass('tag_history_1m'), to_regclass('tag_history_1h'), to_regclass('tag_history_1d'))),
		       (SELECT value FROM global_settings WHERE key = 'historian_retention_days')`).Scan(&k.rollups, &days); err != nil {
		return kept{}, err
	}
	n := 365
	if days.Valid {
		if _, err := fmt.Sscanf(strings.TrimSpace(days.String), "%d", &n); err != nil {
			return kept{}, fmt.Errorf("historian_retention_days is %q", days.String)
		}
	}
	for l, f := range retentionFactor {
		if n > 0 && f > 0 && k.rollups {
			// Rounded to a day, so that no bucket of any level is cut there.
			k.since[l] = ceil(now.Add(-time.Duration(n*f)*day).UnixMilli(), levels[dayLevel].width)
		}
	}
	s.kept, s.checked = k, now
	return k, nil
}

// segment is a stretch of a window read from one level.
type segment struct {
	from   level
	lo, hi int64
}

// maxBroken is how many hours with bad readings among the good ones are read
// reading by reading, where a rollup would not say for how long the value was
// bad.
const maxBroken = 60

// plan decides where a tag's window is read from: the readings if there are no
// more than budget, or else the minutes if there are no more than s.minutes,
// and so on, and a coarser level only where its buckets fit into the intervals
// asked for. A rollup takes the readings of a bucket as evenly spaced, which
// for a tag stored on change they are not: inside a minute that is nothing, in
// an hour of which ten minutes were busy the average is of those. The estimate
// comes from the 1-hour rollup's counts, so a tag with few readings is always
// read exactly.
func (s *Store) plan(ctx context.Context, tag *Tag, bounds []int64, budget int64) ([]segment, error) {
	lo, hi := bounds[0], bounds[len(bounds)-1]
	k, err := s.keeps(ctx)
	if err != nil {
		return nil, err
	}
	if !k.rollups || tag.Text() { // a rollup knows nothing of texts
		return []segment{{raw, lo, hi}}, nil
	}
	var (
		readings int64
		broken   pq.Int64Array
	)
	if err := s.db.QueryRowContext(ctx, `
		SELECT COALESCE(sum(sample_count), 0)::bigint,
		       array_agg((date_part('epoch', bucket) * 1000)::bigint ORDER BY bucket) FILTER (WHERE sample_count > good_count AND good_count > 0)
		FROM tag_history_1h WHERE tag_id = $1 AND bucket >= $2 AND bucket < $3`,
		tag.ID, ts(floor(max(lo, k.since[raw]), msPerHour)), ts(hi)).Scan(&readings, &broken); err != nil {
		return nil, err
	}
	best := raw
	for l := minute; l <= dayLevel; l++ {
		rows := readings
		if w := levels[best].width; w > 0 {
			rows = min(rows, (hi-lo)/w+1)
		}
		if rows <= budget || !fits(bounds, levels[l].width) {
			break
		}
		best, budget = l, max(budget, s.minutes)
	}
	segs := k.segments(best, lo, hi)
	if len(broken) <= maxBroken {
		segs = exactly(segs, broken)
	}
	return segs, nil
}

// segments covers [lo, hi) with the level best where that is kept, and with
// coarser ones before. The two ends of the window, where a bucket would be
// cut, come from the readings.
func (k *kept) segments(best level, lo, hi int64) []segment {
	var out []segment // last first
	end := hi
	if w := levels[best].width; w > 0 {
		if cut := max(floor(hi, w), lo); cut >= k.since[raw] {
			if cut < hi {
				out = append(out, segment{raw, cut, hi})
			}
			end = cut
		} else {
			end = ceil(hi, w)
		}
	}
	for l := best; l <= dayLevel && end > lo; l++ {
		from, w := max(lo, k.since[l]), levels[l].width
		if w > 0 && from == lo && lo >= k.since[raw] {
			first := min(ceil(lo, w), end)
			if first < end {
				out = append(out, segment{l, first, end})
			}
			if lo < first {
				out = append(out, segment{raw, lo, first})
			}
			break
		}
		if from = floor(from, w); from < end {
			out = append(out, segment{l, from, end})
			end = from
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// exactly takes the given hours out of the minute and hour segments, to be
// read reading by reading.
func exactly(segs []segment, hours []int64) []segment {
	if len(hours) == 0 {
		return segs
	}
	var out []segment
	add := func(s segment) {
		if s.hi <= s.lo {
			return
		}
		if n := len(out); n > 0 && out[n-1].from == s.from && out[n-1].hi == s.lo {
			out[n-1].hi = s.hi
			return
		}
		out = append(out, s)
	}
	for _, s := range segs {
		if s.from == minute || s.from == hour {
			for _, h := range hours {
				if h+msPerHour <= s.lo || h >= s.hi {
					continue
				}
				add(segment{s.from, s.lo, h})
				add(segment{raw, max(h, s.lo), min(h+msPerHour, s.hi)})
				s.lo = min(h+msPerHour, s.hi)
			}
		}
		add(s)
	}
	return out
}

// fits: every bucket of this width falls into one interval.
func fits(bounds []int64, width int64) bool {
	for i := 1; i+1 < len(bounds); i++ {
		if bounds[i]%width != 0 {
			return false
		}
	}
	return true
}

func floor(t, w int64) int64 {
	if w == 0 {
		return t
	}
	r := t % w
	if r < 0 {
		r += w
	}
	return t - r
}

func ceil(t, w int64) int64 {
	if f := floor(t, w); f < t {
		return f + w
	}
	return t
}

func ts(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

// Quality of a reading.
const (
	Good      = 0
	Uncertain = 1
	Bad       = 2
)

// texts gives the values of a STRING tag numbers, in order of appearance.
type texts struct {
	index map[string]float64
	names []string
}

func (x *texts) of(s string) float64 {
	if i, ok := x.index[s]; ok {
		return i
	}
	if x.index == nil {
		x.index = map[string]float64{}
	}
	i := float64(len(x.names))
	x.index[s] = i
	x.names = append(x.names, s)
	return i
}

const rawColumns = `round(date_part('epoch', time) * 1000)::bigint, value, quality, text_value`

// scanReading reads one row of rawColumns.
func scanReading(rows interface{ Scan(...any) error }, tag *Tag, x *texts) (group, error) {
	var (
		t       int64
		v       sql.NullFloat64
		quality int
		text    sql.NullString
	)
	if err := rows.Scan(&t, &v, &quality, &text); err != nil {
		return group{}, err
	}
	return asGroup(tag, t, v, quality, text, x), nil
}

func asGroup(tag *Tag, t int64, v sql.NullFloat64, quality int, text sql.NullString, x *texts) group {
	switch {
	case quality >= Bad:
	case tag.Text() && text.Valid:
		return reading(t, x.of(text.String), quality == Uncertain)
	case !tag.Text() && v.Valid && !math.IsNaN(v.Float64) && !math.IsInf(v.Float64, 0):
		return reading(t, v.Float64, quality == Uncertain)
	}
	return badReading(t)
}

const rollupColumns = `
	round(date_part('epoch', first_time) * 1000)::bigint, round(date_part('epoch', last_time) * 1000)::bigint,
	first_value, last_value, avg_value, min_value, max_value, COALESCE(sum_sq, 0), sample_count, good_count, uncertain_count`

func scanBucket(rows interface{ Scan(...any) error }) (group, error) {
	var (
		g                        group
		first, last, avg, lo, hi sql.NullFloat64
		n                        int64
		orNaN                    = func(v sql.NullFloat64) float64 {
			if !v.Valid {
				return math.NaN()
			}
			return v.Float64
		}
	)
	if err := rows.Scan(&g.t0, &g.t1, &first, &last, &avg, &lo, &hi, &g.sumSq, &n, &g.n, &g.uncertain); err != nil {
		return g, err
	}
	g.first, g.last, g.min, g.max = orNaN(first), orNaN(last), orNaN(lo), orNaN(hi)
	g.bad = n - g.n
	if g.n > 0 {
		g.sum = avg.Float64 * float64(g.n)
		g.deltas = increase(g.first, g.last, g.min, g.max)
	}
	return g, nil
}

// increase is how much a counter went up in a stretch of which only the ends
// and the extremes are known. A counter that was reset has its highest value
// before the end, or its lowest after the start.
func increase(first, last, lo, hi float64) float64 {
	switch {
	case math.IsNaN(first) || math.IsNaN(last):
		return hi - lo
	case last < hi: // up to the highest, then again from the start
		return hi - first + Advance(hi, last, 0)
	case lo < first: // reset, and past where it was
		return Advance(first, lo, 0) + last - lo
	}
	return last - first
}

// MaxReadings bounds what one query reads of a tag where there is no rollup
// to turn to.
const MaxReadings = 5_000_000

// ErrTooMuch: the window holds more readings than one query may read.
var ErrTooMuch = errors.New("too many readings in this window: ask for a shorter one")

// read hands a segment's readings, in time order, to each.
func (s *Store) read(ctx context.Context, tag *Tag, seg segment, x *texts, each func(*group) error) error {
	var q string
	if seg.from == raw {
		q = `SELECT ` + rawColumns + ` FROM tag_history WHERE tag_id = $1 AND time >= $2 AND time < $3 ORDER BY time`
	} else {
		q = `SELECT ` + rollupColumns + ` FROM ` + levels[seg.from].view + ` WHERE tag_id = $1 AND bucket >= $2 AND bucket < $3 ORDER BY bucket`
	}
	rows, err := s.db.QueryContext(ctx, q, tag.ID, ts(seg.lo), ts(seg.hi))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for n := 0; rows.Next(); n++ {
		if n >= MaxReadings {
			return ErrTooMuch
		}
		var g group
		if seg.from == raw {
			g, err = scanReading(rows, tag, x)
		} else {
			g, err = scanBucket(rows)
		}
		if err != nil {
			return err
		}
		if err := each(&g); err != nil {
			return err
		}
	}
	return rows.Err()
}

// before is the last reading before t, whatever it is worth.
func (s *Store) before(ctx context.Context, tag *Tag, t int64, x *texts) (*group, error) {
	return s.one(ctx, tag, x, `SELECT `+rawColumns+` FROM tag_history WHERE tag_id = $1 AND time < $2 ORDER BY time DESC LIMIT 1`,
		`SELECT `+rollupColumns+` FROM tag_history_1d WHERE tag_id = $1 AND bucket < $2 AND last_time < $2 ORDER BY bucket DESC LIMIT 1`, t)
}

// after is the first reading at or after t.
func (s *Store) after(ctx context.Context, tag *Tag, t int64, x *texts) (*group, error) {
	return s.one(ctx, tag, x, `SELECT `+rawColumns+` FROM tag_history WHERE tag_id = $1 AND time >= $2 ORDER BY time LIMIT 1`, "", t)
}

func (s *Store) one(ctx context.Context, tag *Tag, x *texts, readings, days string, t int64) (*group, error) {
	g, err := scanReading(s.db.QueryRowContext(ctx, readings, tag.ID, ts(t)), tag, x)
	if err == nil {
		return &g, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if days == "" || tag.Text() {
		return nil, nil
	}
	k, err := s.keeps(ctx)
	if err != nil || !k.rollups {
		return nil, err
	}
	g, err = scanBucket(s.db.QueryRowContext(ctx, days, tag.ID, ts(t)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	g.t0, g.first = g.t1, g.last
	return &g, nil
}

// walked is a finished walk over a window.
type walked struct {
	*walker
	from  level  // the coarsest level that was read
	first *group // the last reading before the window
	next  *group // the first one after it, for a straight line
	texts texts
}

// walk goes through a tag's readings between the first and the last bound.
func (s *Store) walk(ctx context.Context, tag *Tag, bounds []int64, budget int64, prepare func(*walker)) (*walked, error) {
	w := &walked{walker: newWalker(tag.Line, bounds, s.now().UnixMilli())}
	if prepare != nil {
		prepare(w.walker)
	}
	segs, err := s.plan(ctx, tag, bounds, budget)
	if err != nil {
		return nil, err
	}
	first := bounds[0]
	if len(segs) > 0 {
		first = min(first, segs[0].lo)
	}
	b, err := s.before(ctx, tag, first, &w.texts)
	if err != nil {
		return nil, err
	}
	if b != nil {
		w.first = b
		w.before(b.t1, b.last)
	}
	for _, seg := range segs {
		w.from = max(w.from, seg.from)
		if err = s.read(ctx, tag, seg, &w.texts, func(g *group) error { w.add(g); return nil }); err != nil {
			return nil, err
		}
	}
	if tag.Line == Linear && w.end() <= w.now {
		if w.next, err = s.after(ctx, tag, w.end(), &w.texts); err != nil {
			return nil, err
		}
	}
	w.after(w.next)
	return w, nil
}
