package forecast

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

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
)

// The runner against a real Postgres. Set OPENEDGE_TEST_DSN to a database
// that may be wiped, e.g.
//
//	OPENEDGE_TEST_DSN='postgres://test@127.0.0.1:55432/postgres?sslmode=disable'
//
// It builds the few tables it needs itself and uses no TimescaleDB, so it also
// covers the path without continuous aggregates.
func testDB(t *testing.T) *sql.DB {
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
	name := fmt.Sprintf("forecast_test_%d", time.Now().UnixNano())
	if _, err = admin.ExecContext(ctx, `CREATE SCHEMA `+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.ExecContext(ctx, `DROP SCHEMA `+name+` CASCADE`) })
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	db, err := sql.Open("postgres", dsn+sep+"search_path="+name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, q := range schema {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	historytest.Extend(t, db)
	return db
}

var schema = []string{
	`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT, timezone TEXT)`,
	`CREATE TABLE users (id SERIAL PRIMARY KEY)`,
	`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT REFERENCES organizations(id), name TEXT, timezone TEXT)`,
	`CREATE TABLE shifts (id SERIAL PRIMARY KEY, name TEXT, start_time TIME, end_time TIME, weekdays INT[], active BOOL DEFAULT true, org_id INT)`,
	`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT REFERENCES sites(id), name TEXT)`,
	`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT REFERENCES areas(id), name TEXT)`,
	`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT REFERENCES gateways(id) ON DELETE CASCADE,
		alias TEXT, data_type TEXT, historize BOOLEAN)`,
	`CREATE TABLE tag_history (time TIMESTAMPTZ NOT NULL, tag_id INT REFERENCES tags(id) ON DELETE CASCADE, value FLOAT8)`,
	// As in internal/db/db.go.
	`CREATE TABLE forecast_profiles (
		id SERIAL PRIMARY KEY,
		org_id INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		scope TEXT NOT NULL CHECK (scope IN ('org','site','area','gateway','tag')),
		scope_id INT NOT NULL, settings JSONB NOT NULL DEFAULT '{}',
		updated_by INT REFERENCES users(id) ON DELETE SET NULL,
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), UNIQUE (scope, scope_id))`,
	`CREATE TABLE tag_forecasts (
		tag_id INT PRIMARY KEY REFERENCES tags(id) ON DELETE CASCADE,
		status TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '', kind TEXT NOT NULL DEFAULT '',
		engine TEXT NOT NULL DEFAULT '', step_seconds INT NOT NULL DEFAULT 0, start_at TIMESTAMPTZ,
		quantiles JSONB, skill DOUBLE PRECISION, coverage DOUBLE PRECISION,
		details JSONB NOT NULL DEFAULT '{}', generated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		next_run_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		risks JSONB NOT NULL DEFAULT '[]', anomaly JSONB, periods JSONB NOT NULL DEFAULT '[]')`,
	`CREATE TABLE alarm_definitions (id SERIAL PRIMARY KEY, tag_id INT REFERENCES tags(id) ON DELETE CASCADE,
		alarm_type TEXT, threshold DOUBLE PRECISION, severity TEXT, message TEXT, enabled BOOLEAN DEFAULT TRUE)`,
	`CREATE TABLE assets (id SERIAL PRIMARY KEY, org_id INT, name TEXT, state_tag_id INT REFERENCES tags(id))`,
	`CREATE TABLE asset_tags (asset_id INT REFERENCES assets(id) ON DELETE CASCADE, tag_id INT REFERENCES tags(id) ON DELETE CASCADE)`,
	`INSERT INTO organizations (name) VALUES ('A')`,
	`INSERT INTO sites (org_id, name) VALUES (1, 'S')`,
	`INSERT INTO areas (site_id, name) VALUES (1, 'Ar')`,
	`INSERT INTO gateways (area_id, name) VALUES (1, 'G1'), (1, 'G2')`,
	`INSERT INTO tags (gateway_id, alias, data_type, historize) VALUES
		(1, 'cycle',   'REAL', true),   -- 1: three weeks of a daily cycle
		(1, 'young',   'REAL', true),   -- 2: five values
		(1, 'running', 'BOOL', true),   -- 3: on in the day
		(1, 'notkept', 'REAL', false),  -- 4: not historized: never forecast
		(2, 'off',     'REAL', true),   -- 5: on a gateway switched off
		(1, 'mach',    'REAL', true),   -- 6: 60 while running, 20 stopped
		(1, 'energy',  'REAL', true)    -- 7: a kWh counter, 10 kWh an hour
	`,
	// In the 12 h after noon the daily cycle falls to 7 at 18:00: a low limit
	// at 7.5 is crossed this evening, one at 4 never.
	`INSERT INTO alarm_definitions (tag_id, alarm_type, threshold, severity, message) VALUES
		(1, 'low', 7.5, 'warning', 'cycle low'), (1, 'low', 4, 'critical', 'never')`,
	// Tag 5 belongs to a machine whose running state is tag 3.
	`INSERT INTO assets (org_id, name, state_tag_id) VALUES (1, 'M', 3)`,
	`INSERT INTO asset_tags (asset_id, tag_id) VALUES (1, 5), (1, 3), (1, 6)`,
	`INSERT INTO forecast_profiles (org_id, scope, scope_id, settings)
		VALUES (1, 'gateway', 2, '{"enabled": false}'), (1, 'org', 1, '{"horizon_hours": 12}')`,
}

var dbNow = time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)

// seed writes three weeks every 15 minutes for tags 1, 3, 4, 5 and five
// hourly values for tag 2.
func seed(t *testing.T, db *sql.DB) {
	ctx := context.Background()
	ins, err := db.PrepareContext(ctx, `INSERT INTO tag_history (time, tag_id, value) VALUES ($1, $2, $3)`)
	if err != nil {
		t.Fatal(err)
	}
	defer ins.Close()
	put := func(ts time.Time, tag int, v float64) {
		if _, err := ins.ExecContext(ctx, ts, tag, v); err != nil {
			t.Fatal(err)
		}
	}
	for ts := dbNow.Add(-21 * 24 * time.Hour); ts.Before(dbNow); ts = ts.Add(15 * time.Minute) {
		h := float64(ts.Hour()) + float64(ts.Minute())/60
		put(ts, 1, 10+3*math.Sin(2*math.Pi*h/24))
		running := 0.0
		if ts.Hour() >= 8 && ts.Hour() < 18 {
			running = 1
		}
		put(ts, 3, running)
		put(ts, 6, 20+40*running)
		put(ts, 4, 1)
		put(ts, 5, 2)
		put(ts, 7, 2.5*float64(ts.Sub(dbNow.Add(-21*24*time.Hour))/(15*time.Minute)))
	}
	for i := 0; i < 5; i++ {
		put(dbNow.Add(-time.Duration(i)*time.Hour), 2, float64(i))
	}
}

type storedForecast struct {
	status, kind, engine string
	step                 int
	start                sql.NullTime
	q                    []byte
	next                 time.Time
}

func stored(t *testing.T, db *sql.DB, tag int) storedForecast {
	t.Helper()
	var x storedForecast
	if err := db.QueryRowContext(context.Background(), `
		SELECT status, kind, engine, step_seconds, start_at, quantiles, next_run_at
		FROM tag_forecasts WHERE tag_id = $1`, tag).Scan(
		&x.status, &x.kind, &x.engine, &x.step, &x.start, &x.q, &x.next); err != nil {
		t.Fatalf("tag %d: %v", tag, err)
	}
	return x
}

// runnerAt is one for which it is now.
func runnerAt(db *sql.DB, now time.Time) *Runner {
	r := NewRunner(db, "")
	r.Now = func() time.Time { return now }
	r.Hist = history.NewAt(db, r.Now)
	return r
}

// What was measured so far of a state and of a counter that are stored when
// they change, on the clock of a plant that is not the server's.
func TestSoFar(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`UPDATE organizations SET timezone = 'Asia/Tokyo'`)
	exec(`UPDATE tags SET data_type = 'DINT' WHERE id = 7`)
	exec(`INSERT INTO shifts (name, start_time, end_time, weekdays, org_id) VALUES
		('Giorno', '08:00', '20:00', '{0,1,2,3,4,5,6}', 1), ('Piattaforma', '00:00', '23:59', '{0,1,2,3,4,5,6}', NULL)`)
	tokyo, zoneErr := time.LoadLocation("Asia/Tokyo")
	if zoneErr != nil {
		t.Fatal(zoneErr)
	}
	at := func(d, h, m int) time.Time { return time.Date(2026, 10, d, h, m, 0, 0, tokyo) }
	now := at(22, 14, 0)
	put := func(tag int, at time.Time, v float64) {
		exec(`INSERT INTO tag_history (time, tag_id, value) VALUES ($1, $2, $3)`, at, tag, v)
	}
	// On since the day before, off for an hour and a half, away for one.
	put(3, at(21, 23, 0), 1)
	put(3, at(22, 9, 0), 0)
	put(3, at(22, 10, 30), 1)
	exec(`INSERT INTO tag_history (time, tag_id, quality) VALUES ($1, 3, 2)`, at(22, 12, 0))
	put(3, at(22, 13, 0), 1)
	// 100 from midnight to eight, 40 from there to a reset, and 25 since.
	put(7, at(21, 23, 59), 900)
	put(7, at(22, 7, 59), 1000)
	put(7, at(22, 9, 0), 1040)
	put(7, at(22, 9, 30), 0)
	put(7, at(22, 13, 0), 25)

	r := runnerAt(db, now)
	cal := r.calendars(ctx, []int{1}, now)[1]
	windows := cal.Windows(now)
	if len(windows) != 3 || windows[0].Name != "Giorno" || !windows[0].Start.Equal(at(22, 8, 0)) || !windows[1].Start.Equal(at(22, 0, 0)) {
		t.Fatalf("%+v", windows)
	}
	for _, c := range []struct {
		tag  int
		kind Kind
		want [3]float64 // the shift, the day, the month
	}{
		{3, KindState, [3]float64{3.5, 11.5, 12.5}},
		{7, KindCounter, [3]float64{65, 165, 165}},
	} {
		so, err := r.soFar(ctx, c.tag, c.kind, windows, now)
		if err != nil || len(so) != 3 {
			t.Fatalf("%s: %v %v", c.kind, so, err)
		}
		for i, want := range c.want {
			if math.Abs(so[i]-want) > 1e-6 {
				t.Errorf("%s, %s: %v, want %v", c.kind, windows[i].Period, so[i], want)
			}
		}
	}
	duty, err := r.dutyAt(ctx, 3, time.Hour, 24, now)
	if err != nil {
		t.Fatal(err)
	}
	want := []float64{1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 0, 0.5, 1, math.NaN(), 1} // from 23 to 14
	if !duty.Start.Equal(at(21, 23, 0)) || len(duty.Values) != len(want) {
		t.Fatalf("%+v", duty)
	}
	for i, w := range want {
		if v := duty.Values[i]; math.IsNaN(v) != math.IsNaN(w) || math.Abs(v-w) > 1e-6 {
			t.Errorf("at %s: %v, want %v", duty.Start.Add(time.Duration(i)*time.Hour).In(tokyo).Format("15:04"), v, w)
		}
	}
}

func TestRunnerAgainstPostgres(t *testing.T) {
	db := testDB(t)
	seed(t, db)
	r := runnerAt(db, dbNow)
	var notices []RiskNotice
	r.OnRisk = func(n RiskNotice) { notices = append(notices, n) }
	n, err := r.RunDue(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if n != 6 {
		t.Fatalf("%d tags forecast, want 6 (not the one that is not historized)", n)
	}

	t.Run("daily cycle", func(t *testing.T) {
		cyc := stored(t, db, 1)
		if cyc.status != StatusOK || cyc.kind != string(KindCyclic) || cyc.engine != "statistical" {
			t.Errorf("%+v", cyc)
		}
		if cyc.step != 900 {
			t.Errorf("step %ds, want 900 (measured every 15 min)", cyc.step)
		}
		var q Quantiles
		if err := json.Unmarshal(cyc.q, &q); err != nil {
			t.Fatal(err)
		}
		if len(q.Q50) != 12*4 {
			t.Errorf("%d steps, want 48 (12 h from the org profile at 15 min)", len(q.Q50))
		}
		if !cyc.start.Valid || !cyc.start.Time.Equal(dbNow) {
			t.Errorf("starts %v, want %v", cyc.start.Time, dbNow)
		}
		if !cyc.next.Equal(dbNow.Add(time.Hour)) {
			t.Errorf("next run %v, want in 1 h (4 steps)", cyc.next)
		}
	})

	t.Run("statuses", func(t *testing.T) {
		if y := stored(t, db, 2); y.status != StatusLearning {
			t.Errorf("young: %+v", y)
		}
		if s := stored(t, db, 3); s.kind != string(KindState) {
			t.Errorf("running: %+v", s)
		}
		if o := stored(t, db, 5); o.status != StatusDisabled {
			t.Errorf("off: %+v", o)
		}
		// Tag 5 is off (its gateway's profile), so its machine's state is not
		// read for it; the state tag itself is never conditioned on itself.
		var d string
		_ = db.QueryRowContext(context.Background(), `SELECT details::text FROM tag_forecasts WHERE tag_id = 3`).Scan(&d)
		if strings.Contains(d, "state_tag_id") {
			t.Errorf("the state tag was conditioned on itself: %s", d)
		}
		var none int
		_ = db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM tag_forecasts WHERE tag_id = 4`).Scan(&none)
		if none != 0 {
			t.Error("a tag that is not historized was forecast")
		}
	})

	t.Run("predicted alarm", func(t *testing.T) {
		var raw []byte
		if err := db.QueryRowContext(context.Background(), `SELECT risks FROM tag_forecasts WHERE tag_id = 1`).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var risks []Risk
		_ = json.Unmarshal(raw, &risks)
		if len(risks) != 1 || risks[0].Value != 7.5 || risks[0].Likelihood == "" {
			t.Fatalf("risks %s: the 7.5 limit, not the 4 one", raw)
		}
		if h := risks[0].At.Sub(dbNow).Hours(); h < 3 || h > 7 {
			t.Errorf("crossed %.1f h from now, want this evening", h)
		}
		if len(notices) != 1 || notices[0].TagID != 1 || notices[0].Alias != "cycle" || notices[0].OrgID != 1 {
			t.Errorf("notices %+v", notices)
		}
	})

	t.Run("machine running state", func(t *testing.T) {
		m := stored(t, db, 6)
		var d struct {
			StateTagID int `json:"state_tag_id"`
		}
		var raw []byte
		_ = db.QueryRowContext(context.Background(), `SELECT details FROM tag_forecasts WHERE tag_id = 6`).Scan(&raw)
		_ = json.Unmarshal(raw, &d)
		if d.StateTagID != 3 {
			t.Fatalf("details %s: conditioned on tag 3", raw)
		}
		var q Quantiles
		_ = json.Unmarshal(m.q, &q)
		for i, v := range q.Q50 {
			if !math.IsNaN(v) && math.Abs(v-60) > 1 {
				t.Fatalf("step %d: %.1f — forecast from running time only should stay at 60, not mix in the stops", i, v)
			}
		}
	})

	t.Run("period totals", func(t *testing.T) {
		var raw []byte
		_ = db.QueryRowContext(context.Background(), `SELECT periods FROM tag_forecasts WHERE tag_id = 7`).Scan(&raw)
		var ps []PeriodTotal
		_ = json.Unmarshal(raw, &ps)
		got := map[string]PeriodTotal{}
		for _, p := range ps {
			got[p.Period] = p
		}
		first := dbNow.Add(-21 * 24 * time.Hour)
		for _, name := range []string{PeriodDay, PeriodMonth} {
			p, ok := got[name]
			if !ok {
				t.Fatalf("periods %s: no %s", raw, name)
			}
			from := p.Start
			if from.Before(first) {
				from = first // no data before
			}
			want := 10 * p.End.Sub(from).Hours()
			if math.Abs(p.Q50-want) > 0.03*want || p.Q10 > p.Q50 || p.Q90 < p.Q50 {
				t.Errorf("%s: %.0f (%.0f–%.0f) kWh, want about %.0f", name, p.Q50, p.Q10, p.Q90, want)
			}
			if so := 10 * dbNow.Sub(from).Hours(); math.Abs(p.SoFar-so) > 0.03*so {
				t.Errorf("%s so far: %.0f, want about %.0f", name, p.SoFar, so)
			}
		}
		if !got[PeriodMonth].Extrapolated || got[PeriodDay].Extrapolated {
			t.Errorf("the month is past the 12 h horizon, the day is not: %s", raw)
		}
		var none []byte
		_ = db.QueryRowContext(context.Background(), `SELECT periods FROM tag_forecasts WHERE tag_id = 1`).Scan(&none)
		if string(none) != "[]" {
			t.Errorf("a process value has no total: %s", none)
		}
	})

	t.Run("scheduling", func(t *testing.T) { scheduling(t, db, r) })
}

func scheduling(t *testing.T, db *sql.DB, r *Runner) {
	ctx := context.Background()
	// Nothing is due until next_run_at.
	if n, err := r.RunDue(ctx); err != nil || n != 0 {
		t.Errorf("second run: %d tags, %v", n, err)
	}
	// RunTags does it anyway.
	if err := r.RunTags(ctx, []int{1}); err != nil {
		t.Fatal(err)
	}

	// Due again, but no reading newer than the ones each forecast was made
	// from: reliable and unreliable forecasts stand and go back in the queue;
	// only the others (learning, disabled) run, and the states, which go on
	// without a reading.
	if _, err := db.ExecContext(ctx, `UPDATE tag_forecasts SET next_run_at = $1`, dbNow.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	var others int
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tag_forecasts WHERE status NOT IN ('ok', 'unreliable') OR kind = 'state'`).Scan(&others)
	if n, err := r.RunDue(ctx); err != nil || n != others {
		t.Errorf("nothing new: %d tags forecast, want %d, %v", n, others, err)
	}
	var next time.Time
	_ = db.QueryRowContext(ctx, `SELECT next_run_at FROM tag_forecasts WHERE tag_id = 1`).Scan(&next)
	if !next.After(dbNow) {
		t.Errorf("tag 1 not put back in the queue: next run %v", next)
	}
	// A total whose period is over: forecast again.
	if _, err := db.ExecContext(ctx, `UPDATE tag_forecasts SET next_run_at = $1, periods = CASE tag_id WHEN 7
		THEN jsonb_build_array(jsonb_build_object('period', 'day', 'end', $2::text)) ELSE periods END`,
		dbNow.Add(-time.Hour), dbNow.Add(-time.Minute).Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if n, err := r.RunDue(ctx); err != nil || n != others+1 {
		t.Errorf("a day that is over: %d tags forecast, want %d, %v", n, others+1, err)
	}
	// A new reading: forecast again.
	if _, err := db.ExecContext(ctx, `INSERT INTO tag_history (time, tag_id, value) VALUES ($1, 1, 10)`, dbNow.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE tag_forecasts SET next_run_at = $1`, dbNow.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tag_forecasts WHERE status NOT IN ('ok', 'unreliable') OR kind = 'state'`).Scan(&others)
	if n, err := r.RunDue(ctx); err != nil || n != others+1 {
		t.Errorf("after a new reading on tag 1: %d tags forecast, want %d, %v", n, others+1, err)
	}
	// Another replica holding the lock: this one does nothing.
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, advisoryLockKey); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = conn.ExecContext(ctx, `SELECT pg_advisory_unlock($1)`, advisoryLockKey) }()
	if _, err := db.ExecContext(ctx, `UPDATE tag_forecasts SET next_run_at = $1`, dbNow.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n, err := r.RunDue(ctx); err != nil || n != 0 {
		t.Errorf("while locked: %d tags, %v", n, err)
	}
}
