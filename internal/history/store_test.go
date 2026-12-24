package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"

	appdb "github.com/ralph/industrial-edge-middleware/internal/db"
)

// now of the tests: a Wednesday, in a schema of its own.
var testNow = time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

type fixture struct {
	t  *testing.T
	db *sql.DB
	*Store
	timescale bool
}

// testStore is a historian of two organizations. The tags: 1 a REAL, 2 a
// laboratory value, 3 a BOOL, 4 a counter, 5 a STRING, all of the first
// organization; 6 of the second.
func testStore(t *testing.T) *fixture {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	schema := fmt.Sprintf("hist_test_%d", time.Now().UnixNano())
	if _, err := admin.ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.ExecContext(ctx, `DROP SCHEMA `+schema+` CASCADE`) })
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	db, err := sql.Open("postgres", dsn+sep+"search_path="+schema+",public")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	f := &fixture{t: t, db: db, Store: New(db)}
	f.now = func() time.Time { return testNow }
	f.exec(`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT)`)
	f.exec(`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`)
	f.exec(`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`)
	f.exec(`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT)`)
	f.exec(`CREATE TABLE user_sites (user_id INT, site_id INT)`)
	f.exec(`CREATE TABLE user_areas (user_id INT, area_id INT)`)
	f.exec(`CREATE TABLE global_settings (key TEXT PRIMARY KEY, value TEXT NOT NULL, description TEXT)`)
	f.exec(`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, code TEXT, alias TEXT, data_type TEXT, historize BOOL DEFAULT true,
		eu_unit TEXT NOT NULL DEFAULT '', eu_decimals INT NOT NULL DEFAULT 2, value_labels JSONB, scaling_enabled BOOL NOT NULL DEFAULT false,
		scaling_eu_min FLOAT8 NOT NULL DEFAULT 0, scaling_eu_max FLOAT8 NOT NULL DEFAULT 100)`)
	f.exec(`CREATE TABLE tag_history (id BIGSERIAL, time TIMESTAMPTZ NOT NULL, tag_id INT NOT NULL, value FLOAT8, source TEXT, PRIMARY KEY (time, id))`)
	f.exec(`CREATE INDEX ON tag_history (tag_id, time DESC)`)
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'timescaledb')`).Scan(&f.timescale); err != nil {
		t.Fatal(err)
	}
	if f.timescale {
		f.exec(`SELECT create_hypertable('tag_history', 'time', chunk_time_interval => INTERVAL '1 day')`)
	}
	appdb.MigrateHistory(ctx, db)
	f.exec(`INSERT INTO organizations (name) VALUES ('Acme'), ('Rival')`)
	f.exec(`INSERT INTO sites (org_id, name) VALUES (1, 'Plant'), (2, 'Plant')`)
	f.exec(`INSERT INTO areas (site_id, name) VALUES (1, 'Line'), (2, 'Line')`)
	f.exec(`INSERT INTO gateways (area_id, name) VALUES (1, 'PLC'), (2, 'PLC')`)
	f.exec(`INSERT INTO tags (gateway_id, code, alias, data_type, eu_unit) VALUES (1, '1', 'level', 'REAL', '%'), (1, '2', 'lab', 'REAL', 'g/l'),
		(1, '3', 'pump', 'BOOL', ''), (1, '4', 'energy', 'DINT', 'kWh'), (1, '5', 'recipe', 'STRING', ''), (2, '6', 'level', 'REAL', '%')`)
	return f
}

func (f *fixture) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.db.ExecContext(context.Background(), q, args...); err != nil {
		f.t.Fatalf("%s: %v", q, err)
	}
}

// refresh brings the rollups up to date, as their policies do every few
// minutes.
func (f *fixture) refresh() {
	f.t.Helper()
	for _, l := range levels[minute:] {
		f.exec(`CALL refresh_continuous_aggregate('` + l.view + `', NULL, NULL)`)
	}
}

func (f *fixture) tag(id int) *Tag {
	f.t.Helper()
	tags, missing, err := f.Tags(context.Background(), Caller{Org: 1}, []int{id})
	if err != nil || len(missing) > 0 {
		f.t.Fatalf("tag %d: %v %v", id, missing, err)
	}
	return tags[0]
}

func (f *fixture) ask(id int, q Query) *Series {
	f.t.Helper()
	out, err := f.Query(context.Background(), []*Tag{f.tag(id)}, q)
	if err != nil {
		f.t.Fatal(err)
	}
	return out[0]
}

func within(a, b, tol float64) bool {
	return math.IsNaN(a) && math.IsNaN(b) || math.Abs(a-b) <= tol
}

func TestTagsAreTheCallersOnly(t *testing.T) {
	f := testStore(t)
	tags, missing, err := f.Tags(context.Background(), Caller{Org: 1}, []int{6, 3, 1, 3, 99})
	if err != nil {
		t.Fatal(err)
	}
	if len(tags) != 2 || tags[0].ID != 3 || tags[1].ID != 1 || fmt.Sprint(missing) != "[6 99]" {
		t.Fatalf("tags %v, missing %v", tags, missing)
	}
	if tags[0].Line != Step || tags[1].Line != Linear || tags[1].Path != "Plant / Line / PLC" {
		t.Fatalf("%+v %+v", tags[0], tags[1])
	}
	if all, _, _ := f.Tags(context.Background(), Caller{}, []int{6, 1}); len(all) != 2 {
		t.Fatal("a global administrator sees both")
	}
	// A user of the first organization's other site.
	f.exec(`INSERT INTO sites (org_id, name) VALUES (1, 'Other')`)
	f.exec(`INSERT INTO user_sites (user_id, site_id) VALUES (7, 3)`)
	if none, _, err := f.Tags(context.Background(), Caller{Org: 1, User: 7}, []int{1}); err != nil || len(none) != 0 {
		t.Fatalf("a user limited to a site sees %v (%v)", none, err)
	}
	if one, _, _ := f.Tags(context.Background(), Caller{Org: 1, User: 8}, []int{1}); len(one) != 1 {
		t.Fatal("a user without limits sees the organization's")
	}
}

// The case the whole engine is for: a value that comes every eight hours.
func TestAReadingEveryEightHours(t *testing.T) {
	f := testStore(t)
	// 02:00, 10:00 and 18:00 for 60 days; the last one is now (10:00).
	f.exec(`INSERT INTO tag_history (time, tag_id, value) SELECT $1::timestamptz - make_interval(hours => 8 * g), 2, 100 - g FROM generate_series(0, 180) g`, testNow)

	// One hour in which nothing came: the value is still known.
	hour := f.ask(2, Query{Start: testNow.Add(-5 * time.Hour), End: testNow.Add(-4 * time.Hour), Mode: Intervals, Interval: Every(15 * time.Minute),
		Functions: []Function{Average, Count, PercentGood}, Line: Step})
	if len(hour.Times) != 4 {
		t.Fatalf("%d intervals", len(hour.Times))
	}
	for i := range hour.Times {
		if hour.Columns["average"][i] != 99 || hour.Columns["count"][i] != 0 || hour.Columns["percent_good"][i] != 100 {
			t.Fatalf("interval %d: %v", i, hour.Columns)
		}
	}
	// The same hour on a chart: no reading in it, the one before and the one after.
	chart := f.ask(2, Query{Start: testNow.Add(-5 * time.Hour), End: testNow.Add(-4 * time.Hour)})
	if chart.Mode != Raw || len(chart.Times) != 0 || chart.Before == nil || chart.Before.Value != 99 || chart.After == nil || chart.After.Value != 100 {
		t.Fatalf("%+v", chart)
	}
	if chart.Before.Time != testNow.Add(-8*time.Hour).UnixMilli() || chart.KnownUntil != testNow.Add(-4*time.Hour).UnixMilli() {
		t.Fatalf("%+v %d", chart.Before, chart.KnownUntil)
	}
	// A month: every reading, at its own time, whatever the width of the chart.
	month := f.ask(2, Query{Start: testNow.Add(-30 * day), End: testNow.Add(time.Minute), Points: 100})
	if month.Mode != Raw || len(month.Times) != 91 || month.Source != "raw" {
		t.Fatalf("%s from %s: %d", month.Mode, month.Source, len(month.Times))
	}
	// A day of straight lines between the readings: exact.
	d := f.ask(2, Query{Start: testNow.Add(-24 * time.Hour), End: testNow, Mode: Intervals, Interval: Every(24 * time.Hour)})
	if fmt.Sprint(d.Times) != fmt.Sprint([]int64{testNow.Add(-24 * time.Hour).UnixMilli(), testNow.Add(-10 * time.Hour).UnixMilli()}) ||
		fmt.Sprint(d.Columns["average"]) != "[97.875 99.375]" || fmt.Sprint(d.Columns["max"]) != "[98.75 100]" {
		t.Fatalf("%v %v", d.Times, d.Columns)
	}
	a, err := f.Analyze(context.Background(), []*Tag{f.tag(2)}, AnalysisQuery{Start: testNow.Add(-24 * time.Hour), End: testNow})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Tags[0]
	if !within(float64(s.Average), 98.5, 1e-9) || s.Min != 97 || s.Max != 100 || !within(float64(s.Slope), 0.125, 1e-9) || !within(float64(s.R2), 1, 1e-9) ||
		!within(float64(s.Percentiles["p50"]), 98.5, 1e-9) || !within(float64(s.Percentiles["p5"]), 97.15, 1e-9) ||
		s.LongestSilence != 8*3600 || s.PercentGood != 100 || s.Readings != 3 || s.First.Value != 97 || s.Last.Value != 99 {
		b, _ := json.Marshal(s)
		t.Fatalf("%s", b)
	}
}

// A pump on change with an outage in the middle.
func TestStatesAndOutages(t *testing.T) {
	f := testStore(t)
	at := func(h float64) time.Time { return testNow.Add(-10*time.Hour + time.Duration(h*float64(time.Hour))) }
	for _, r := range []struct {
		h float64
		v any
		q int
	}{{0, 0.0, 0}, {1, 1.0, 0}, {3, 0.0, 0}, {4, 1.0, 1}, {5, nil, 2}, {7, 1.0, 0}, {9, 0.0, 0}} {
		f.exec(`INSERT INTO tag_history (time, tag_id, value, quality) VALUES ($1, 3, $2, $3)`, at(r.h), r.v, r.q)
	}
	rep, err := f.Analyze(context.Background(), []*Tag{f.tag(3)}, AnalysisQuery{Start: at(0), End: at(12)})
	if err != nil {
		t.Fatal(err)
	}
	s := rep.Tags[0]
	if s.GoodSeconds != 8*3600 || s.BadSeconds != 2*3600 || s.PercentGood != 80 || s.Integral != 5 || s.Average != 0.625 ||
		s.Readings != 6 || s.BadReadings != 1 || s.Uncertain != 1 {
		b, _ := json.Marshal(s)
		t.Fatalf("%s", b)
	}
	if len(s.States) != 2 || s.States[0].Value != 1 || s.States[0].Seconds != 5*3600 || s.States[0].Entries != 3 || s.States[0].Longest != 2*3600 ||
		!within(s.States[0].Percent, 62.5, 1e-9) || s.States[1].Entries != 3 {
		t.Fatalf("%+v", s.States)
	}
	c := f.ask(3, Query{Start: at(4.5), End: at(8)})
	if c.Mode != Raw || len(c.Times) != 2 || c.Quality[0] != Bad || !math.IsNaN(c.Columns["value"][0]) || c.Before.Quality != Uncertain {
		t.Fatalf("%+v", c)
	}
	if b, _ := json.Marshal(c); !strings.Contains(string(b), `"value":[null,1]`) || !strings.Contains(string(b), `"quality":[2,0]`) {
		t.Fatalf("%s", b)
	}
}

func TestTexts(t *testing.T) {
	f := testStore(t)
	for i, v := range []string{"Red 12", "Blue 3", "Red 12"} {
		f.exec(`INSERT INTO tag_history (time, tag_id, text_value) VALUES ($1, 5, $2)`, testNow.Add(time.Duration(i-3)*time.Hour), v)
	}
	s := f.ask(5, Query{Start: testNow.Add(-150 * time.Minute), End: testNow})
	if fmt.Sprint(s.Texts) != "[Red 12 Blue 3]" || fmt.Sprint(s.Columns["value"]) != "[1 0]" || s.Before.Value != 0 {
		t.Fatalf("%+v", s)
	}
	rep, err := f.Analyze(context.Background(), []*Tag{f.tag(5)}, AnalysisQuery{Start: testNow.Add(-3 * time.Hour), End: testNow})
	if err != nil {
		t.Fatal(err)
	}
	st := rep.Tags[0].States
	if len(st) != 2 || st[0].Label != "Red 12" || st[0].Seconds != 7200 || st[0].Entries != 2 || st[1].Label != "Blue 3" {
		t.Fatalf("%+v", st)
	}
	if _, err := json.Marshal(rep); err != nil {
		t.Fatal(err)
	}
}

// Rollups must say what the readings say.
func TestRollupsAgreeWithTheReadings(t *testing.T) {
	f := testStore(t)
	if !f.timescale {
		t.Skip("no rollups without TimescaleDB")
	}
	// 12 days: a wave every 10 s, and a counter that goes up 1 a minute and
	// is reset once; an outage of 5 h 20 min of both.
	from := testNow.Add(-12 * day)
	f.exec(`INSERT INTO tag_history (time, tag_id, value, quality)
		SELECT $1::timestamptz + make_interval(secs => 10 * g), 1, 50 + 20 * sin(g / 700.0) + (g % 7), 0 FROM generate_series(0, 103679) g
		WHERE NOT g BETWEEN 30000 AND 31920`, from)
	f.exec(`INSERT INTO tag_history (time, tag_id, value, quality) SELECT $1::timestamptz + make_interval(mins => g), 4, CASE WHEN g < 9000 THEN g ELSE g - 9000 END, 0
		FROM generate_series(0, 17279) g WHERE NOT g BETWEEN 5000 AND 5320`, from)
	f.exec(`INSERT INTO tag_history (time, tag_id, value, quality) VALUES ($1::timestamptz + interval '300005 seconds', 1, NULL, 2),
		($1::timestamptz + interval '299980 seconds', 4, NULL, 2)`, from)

	f.refresh()

	for _, c := range []struct {
		name       string
		start, end time.Duration
		iv         string
		coarsest   level
	}{
		{"half days", 0, 12 * day, "12h", hour},
		{"quarters from an odd minute", 7*time.Minute + 13*time.Second, 11*day + 3*time.Hour + 41*time.Minute, "15m", minute},
		{"three days with the outage", 3 * day, 6 * day, "1h", hour},
	} {
		iv, _ := ParseInterval(c.iv)
		b, err := iv.Bounds(from.Add(c.start), from.Add(c.end), time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []int{1, 4} {
			exact, err := f.walk(context.Background(), f.tag(id), b, 1<<40, nil)
			if err != nil {
				t.Fatal(err)
			}
			if exact.from != raw {
				t.Fatalf("read from %s", exact.from)
			}
			quick, err := f.walk(context.Background(), f.tag(id), b, 100, nil)
			if err != nil {
				t.Fatal(err)
			}
			if quick.from != c.coarsest {
				t.Fatalf("%s: read from %s, not %s", c.name, quick.from, c.coarsest)
			}
			for i := range exact.buckets {
				e, q := &exact.buckets[i], &quick.buckets[i]
				if e.Count != q.Count || e.Bad != q.Bad || !within(e.Min, q.Min, 1e-9) || !within(e.Max, q.Max, 1e-9) || !within(e.Last, q.Last, 1e-9) ||
					e.GoodMs != q.GoodMs || e.BadMs != q.BadMs || !within(e.Counter, q.Counter, 1e-6) && id == 4 ||
					!within(e.Avg(), q.Avg(), 0.02*math.Max(1, e.Max-e.Min)) {
					t.Fatalf("%s, tag %d, interval %d:\n%+v\n%+v", c.name, id, i, *e, *q)
				}
			}
		}
	}
}

// What is no longer kept as readings comes from the rollups, without a seam.
func TestWhereReadingsAreNoLongerKept(t *testing.T) {
	d := func(n int64) int64 { return n * 24 * msPerHour }
	k := &kept{rollups: true, since: [4]int64{d(100), d(100), d(50), 0}}
	for _, c := range []struct {
		best   level
		lo, hi int64
		want   string
	}{
		{raw, d(120), d(121), "[{raw 2880 2904}]"},
		{raw, d(99), d(101), "[{1h 2376 2400} {raw 2400 2424}]"},
		{hour, d(49), d(101) + msPerHour/2, "[{1d 1176 1200} {1h 1200 2424} {raw 2424 2424.5}]"},
		{hour, d(110) + msPerHour/2, d(111), "[{raw 2640.5 2641} {1h 2641 2664}]"},
		{hour, d(60) + msPerHour/2, d(61) + msPerHour/2, "[{1h 1440 1465}]"},
		{minute, d(110) + 1000, d(110) + 2000, "[{raw 2640 2640.001}]"},
		{dayLevel, d(10), d(12), "[{1d 240 288}]"},
	} {
		var got []string
		for _, s := range k.segments(c.best, c.lo, c.hi) {
			got = append(got, fmt.Sprintf("{%s %.7g %.7g}", s.from, float64(s.lo)/msPerHour, float64(s.hi)/msPerHour))
		}
		if g := "[" + strings.Join(got, " ") + "]"; g != c.want {
			t.Errorf("%s over %d-%d: %s, want %s", c.best, c.lo, c.hi, g, c.want)
		}
	}
	got := exactly([]segment{{raw, 0, 10}, {hour, 0, 5 * msPerHour}}, []int64{msPerHour, 2 * msPerHour, 9 * msPerHour})
	if fmt.Sprint(got) != fmt.Sprint([]segment{{raw, 0, 10}, {hour, 0, msPerHour}, {raw, msPerHour, 3 * msPerHour}, {hour, 3 * msPerHour, 5 * msPerHour}}) {
		t.Errorf("%v", got)
	}
}

func TestQueriesThatCannotBeAnswered(t *testing.T) {
	good := Query{Start: testNow, End: testNow.Add(time.Hour)}
	for name, change := range map[string]func(*Query){
		"backwards": func(q *Query) { q.End = q.Start },
		"mode":      func(q *Query) { q.Mode = "median" },
		"function":  func(q *Query) { q.Functions = []Function{"avg; DROP TABLE"} },
		"points":    func(q *Query) { q.Points = 1e6 },
		"limit":     func(q *Query) { q.Limit = -1 },
		"line":      func(q *Query) { q.Line = "smooth" },
	} {
		q := good
		change(&q)
		if err := q.Check(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := good.Check(); err != nil || good.Mode != Auto || good.Interval.String() != "5s" {
		t.Errorf("%+v %v", good, err)
	}
}

func TestDistribution(t *testing.T) {
	c := &collector{tag: &Tag{}}
	// 1 h at 10, then 1 h straight up to 20, then 2 h at 30.
	c.piece(piece{0, msPerHour, 10, 10})
	c.piece(piece{msPerHour, 2 * msPerHour, 10, 20})
	c.piece(piece{2 * msPerHour, 4 * msPerHour, 30, 30})
	p := c.percentiles()
	if p["p10"] != 10 || p["p25"] != 10 || !within(float64(p["p50"]), 20, 1e-6) || p["p75"] != 30 {
		t.Errorf("%v", p)
	}
	h := c.histogram(10, 30, 4)
	if fmt.Sprint(h.Edges) != "[10 15 20 25 30 35]" || fmt.Sprint(h.Hours) != "[1.5 0.5 0 0 2]" {
		t.Errorf("%v %v", h.Edges, h.Hours)
	}
	b := c.beyond([]Limit{{Name: "high", Value: 15, Above: true}, {Name: "low", Value: 15}}, 4*msPerHour)
	if b[0].Seconds != 2.5*3600 || b[0].Times != 1 || b[0].Longest != 2.5*3600 || b[1].Seconds != 1.5*3600 || b[1].Percent != 37.5 {
		t.Errorf("%+v", b)
	}
}

func TestCorrelationFindsTheDelay(t *testing.T) {
	a, b := make(Column, 200), make(Column, 200)
	for i := range a {
		a[i] = 1e6 + math.Sin(float64(i)/9)
		b[i] = 5 - 3*math.Sin(float64(i-12)/9)
	}
	a[50] = math.NaN()
	c := correlate(&Analysis{Tag: &Tag{ID: 1}, Trace: a}, &Analysis{Tag: &Tag{ID: 2}, Trace: b}, 60)
	if c.BestLag != 720 && c.BestR > -0.999 || !within(float64(c.BestR), -1, 1e-3) {
		t.Errorf("%+v", c)
	}
}
