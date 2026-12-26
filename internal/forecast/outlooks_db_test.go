package forecast_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/buildingstest"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/forecast"
	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
)

// The outlooks against a real Postgres (OPENEDGE_TEST_DSN) and the real
// migrations of the modules they read. Organization 1 has tags 1–20,
// organization 2 has tag 21.

var outlookClock = time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC) // a Wednesday

func outlookDB(t *testing.T) (*sql.DB, *forecast.Outlooks) {
	t.Helper()
	conn := buildingstest.Open(t)
	ctx := context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := conn.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	historytest.Extend(t, conn)
	exec(`ALTER TABLE organizations ADD COLUMN timezone TEXT`)
	exec(`ALTER TABLE sites ADD COLUMN timezone TEXT`)
	exec(`UPDATE organizations SET timezone = 'Europe/Rome'`)
	exec(`DELETE FROM organization_modules`)
	exec(`CREATE TABLE IF NOT EXISTS users (id SERIAL PRIMARY KEY, username TEXT, full_name TEXT)`)
	exec(`INSERT INTO users (username) VALUES ('anna')`)
	exec(`CREATE TABLE alarm_definitions (id SERIAL PRIMARY KEY, tag_id INT, alarm_type TEXT, threshold FLOAT8,
		severity TEXT, message TEXT, enabled BOOLEAN DEFAULT TRUE)`)
	exec(`CREATE TABLE tag_forecasts (tag_id INT PRIMARY KEY, status TEXT, kind TEXT, risks JSONB NOT NULL DEFAULT '[]')`)
	exec(`CREATE TABLE shifts (id SERIAL, org_id INT, name TEXT, start_time TIME, end_time TIME, weekdays INT[], active BOOLEAN)`)
	exec(`CREATE TABLE maintenance_windows (org_id INT, start_at TIMESTAMPTZ, end_at TIMESTAMPTZ)`)
	db.MigrateEnergy(ctx, conn)
	db.MigrateMES(ctx, conn)
	db.MigrateForecastOutlook(ctx, conn)
	db.MigrateForecastOutlook(ctx, conn) // idempotent
	exec(`INSERT INTO shifts (org_id, name, start_time, end_time, weekdays, active) VALUES (1, 'Giorno', '06:00', '22:00', '{1,2,3,4,5}', TRUE)`)
	return conn, &forecast.Outlooks{DB: conn, Now: func() time.Time { return outlookClock }}
}

// hourly writes days of an hourly history: v is given the hours from its start
// and the local time.
func hourly(t *testing.T, conn *sql.DB, tag, days int, v func(i int, local time.Time) float64) {
	t.Helper()
	rome, err := time.LoadLocation("Europe/Rome")
	if err != nil {
		t.Fatal(err)
	}
	samples := map[time.Time]float64{}
	n := days * 24
	for i := 0; i <= n; i++ {
		at := outlookClock.Add(-time.Duration(n-i) * time.Hour)
		samples[at] = v(i, at.In(rome))
	}
	buildingstest.History(t, conn, tag, samples)
}

func onShift(t time.Time) bool {
	return t.Weekday() != time.Sunday && t.Weekday() != time.Saturday && t.Hour() >= 6 && t.Hour() < 22
}

// counting is a counter that adds each while on shift.
func counting(each float64) func(int, time.Time) float64 {
	sum := 0.0
	return func(_ int, t time.Time) float64 {
		if onShift(t) {
			sum += each
		}
		return sum
	}
}

func num(v float64) *float64 { return &v }
func id(v int) *int          { return &v }

func inDays(at *time.Time) float64 {
	if at == nil {
		return math.Inf(1)
	}
	return at.Sub(outlookClock).Hours() / 24
}

func badQuestion(err error) bool {
	var q *forecast.QuestionError
	return errors.As(err, &q)
}

func TestQuestions(t *testing.T) {
	conn, a := outlookDB(t)
	ctx := context.Background()
	if _, err := conn.ExecContext(ctx, `UPDATE tags SET eu_unit = CASE id WHEN 1 THEN '%' WHEN 2 THEN 'kW' WHEN 3 THEN 'h' END WHERE id <= 3`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `UPDATE tags SET historize = FALSE WHERE id = 6`); err != nil {
		t.Fatal(err)
	}
	hourly(t, conn, 1, 30, func(i int, _ time.Time) float64 { return 92 - 0.1*float64(i) }) // 2.4 a day, 20 now
	hourly(t, conn, 2, 40, func(_ int, l time.Time) float64 {                               // 10 kW on shift
		if onShift(l) {
			return 10
		}
		return 0
	})
	hourly(t, conn, 21, 30, func(i int, _ time.Time) float64 { return float64(i) })

	q := &forecast.Question{OrgID: 1, Kind: forecast.AskReach, TagID: id(1), Target: num(8), Notify: true, NotifyDays: 3, CreatedBy: id(1)}
	saved, err := a.Save(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Direction != forecast.Down || saved.Subject != "punto_1" || saved.Unit != "%" || saved.Place != "Sede" || saved.Author != "anna" {
		t.Errorf("saved: %+v", saved)
	}
	if o := saved.Answer; o == nil || o.State != forecast.OutlookExpected || math.Abs(inDays(o.P50)-5) > 0.3 {
		t.Fatalf("8 %% in five days: %+v", o)
	}

	// 21 workdays in November 2026, 16 hours of 10 kW each.
	total := &forecast.Question{OrgID: 1, Kind: forecast.AskTotal, TagID: id(2), Target: num(3000)}
	if err := a.Ask(ctx, total); err != nil {
		t.Fatal(err)
	}
	if o := total.Answer; total.Unit != "kWh" || o.State != forecast.OutlookExpected || math.Abs(*o.Q50-21*160) > 40 {
		t.Errorf("November: %s %v %s", total.Answer.State, *total.Answer.Q50, total.Unit)
	}

	for name, bad := range map[string]*forecast.Question{
		"another organization's tag": {OrgID: 1, Kind: forecast.AskReach, TagID: id(21), Target: num(8)},
		"no target":                  {OrgID: 1, Kind: forecast.AskReach, TagID: id(1)},
		"a total of a level":         {OrgID: 1, Kind: forecast.AskTotal, TagID: id(1)},
		"not recorded":               {OrgID: 1, Kind: forecast.AskReach, TagID: id(6), Target: num(1)},
		"tag and meter":              {OrgID: 1, Kind: forecast.AskTotal, TagID: id(1), MeterID: id(1)},
		"no such meter":              {OrgID: 1, Kind: forecast.AskTotal, MeterID: id(9)},
		"too far ahead":              {OrgID: 1, Kind: forecast.AskTotal, TagID: id(2), Period: "custom", From: "2028-01-01", To: "2028-02-01"},
		"backwards period":           {OrgID: 1, Kind: forecast.AskTotal, TagID: id(2), Period: "custom", From: "2026-11-10", To: "2026-11-01"},
	} {
		if err := a.Ask(ctx, bad); !badQuestion(err) {
			t.Errorf("%s: %v", name, err)
		}
	}

	belongsToItsOrganization(t, a, saved)
	tellsOnce(t, conn, a, saved)
	if err := a.Delete(ctx, 1, saved.ID); err != nil {
		t.Error(err)
	}
}

// Another organization neither sees nor touches a question.
func belongsToItsOrganization(t *testing.T, a *forecast.Outlooks, saved *forecast.Question) {
	t.Helper()
	ctx := context.Background()
	if qs, err := a.Questions(ctx, 2); err != nil || len(qs) != 0 {
		t.Errorf("organization 2 sees %v, %v", qs, err)
	}
	if err := a.Delete(ctx, 2, saved.ID); !errors.Is(err, forecast.ErrNoQuestion) {
		t.Errorf("organization 2 deleted it: %v", err)
	}
	theirs := *saved
	theirs.OrgID, theirs.TagID = 2, id(21)
	if _, err := a.Save(ctx, &theirs); !errors.Is(err, forecast.ErrNoQuestion) {
		t.Errorf("organization 2 rewrote it: %v", err)
	}

}

// A question is told once, when the date is within three days.
func tellsOnce(t *testing.T, conn *sql.DB, a *forecast.Outlooks, saved *forecast.Question) {
	t.Helper()
	ctx := context.Background()
	run := func(at time.Time) []forecast.OutlookNotice {
		t.Helper()
		a.Now = func() time.Time { return at }
		if _, err := conn.ExecContext(ctx, `UPDATE forecast_questions SET next_run_at = $1`, at); err != nil {
			t.Fatal(err)
		}
		n, err := a.RunDue(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := run(outlookClock); len(n) != 0 {
		t.Errorf("told five days ahead: %+v", n)
	}
	later := outlookClock.Add(60 * time.Hour)
	for i := 1; i <= 60; i++ {
		buildingstest.History(t, conn, 1, map[time.Time]float64{outlookClock.Add(time.Duration(i) * time.Hour): 20 - 0.1*float64(i)})
	}
	if n := run(later); len(n) != 1 || n[0].OrgID != 1 || n[0].Question.ID != saved.ID {
		t.Errorf("two and a half days ahead: %+v", n)
	}
	if n := run(later.Add(time.Minute)); len(n) != 0 {
		t.Errorf("told twice: %+v", n)
	}
	if n, err := a.RunDue(ctx, map[int]bool{1: true}); err != nil || len(n) != 0 {
		t.Errorf("module off: %v %v", n, err)
	}
}

func TestSuggest(t *testing.T) {
	conn, a := outlookDB(t)
	ctx := context.Background()
	hourly(t, conn, 1, 20, func(i int, _ time.Time) float64 { return 90 - 0.1*float64(i) })
	hourly(t, conn, 3, 20, counting(1))
	for _, q := range []string{
		`UPDATE tags SET eu_unit = '%' WHERE id = 1`,
		`INSERT INTO alarm_definitions (tag_id, alarm_type, threshold, severity, message, enabled) VALUES
			(1, 'low', 15, 'warning', 'quasi vuoto', TRUE), (1, 'low_low', 5, 'critical', '', FALSE), (1, 'high', 95, 'warning', '', TRUE)`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	b, err := a.Suggest(ctx, 1, id(1), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := ""
	for _, s := range b.Suggestions {
		got += fmt.Sprintf("%s %s %g; ", s.Why, s.Direction, *s.Target)
	}
	if want := "alarm down 15; alarm up 95; empty down 0; full up 100; "; got != want {
		t.Errorf("suggested %q, want %q", got, want)
	}
	if !b.CanReach || b.CanTotal || b.Current == nil || b.HistoryDays != 20 {
		t.Errorf("about: %+v", b)
	}
	if b, err = a.Suggest(ctx, 1, id(3), nil); err != nil || !b.CanTotal || b.Kind != forecast.KindCounter || len(b.Suggestions) != 2 {
		t.Errorf("a counter: %+v, %v", b, err)
	}
	if _, err := a.Suggest(ctx, 2, id(1), nil); !badQuestion(err) {
		t.Errorf("another organization's tag: %v", err)
	}
}

// find is the automatic prediction of a source and reference.
func find(all []forecast.Coming, source string, ref int64) *forecast.Coming {
	for i := range all {
		if all[i].Source == source && all[i].RefID == ref {
			return &all[i]
		}
	}
	return nil
}

// working fills the plant with things whose dates can be worked out by hand.
func working(t *testing.T, conn *sql.DB) {
	t.Helper()
	ctx := context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := conn.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	// 45 days: 32 or 33 shifts of 16 hours; the counter says where it is.
	hourly(t, conn, 3, 45, counting(1))
	hourly(t, conn, 4, 45, counting(20)) // 320 pieces a day
	var hours, pieces float64
	if err := conn.QueryRowContext(ctx, `SELECT max(value) FILTER (WHERE tag_id = 3), max(value) FILTER (WHERE tag_id = 4) FROM tag_history`).
		Scan(&hours, &pieces); err != nil {
		t.Fatal(err)
	}
	// Maintenance: 80 more hours, five shifts from Wednesday at 10: next Wednesday.
	exec(`INSERT INTO cmms_assets (org_id, code, name, run_hours_tag_id) VALUES (1, 'P1', 'Pompa 1', 3)`)
	exec(`INSERT INTO cmms_plans (org_id, asset_id, title, kind, interval_value, last_value) VALUES
		(1, 1, 'Cambio olio', 'run_hours', 500, $1), (1, 1, 'Già scaduta', 'run_hours', 10, 0)`, hours+80-500)
	// Parts: two filters every ten days, 13 in stock, minimum 5: four more times.
	exec(`INSERT INTO cmms_parts (org_id, code, name, stock, min_stock) VALUES (1, 'F7', 'Filtro F7', 13, 5), (1, 'V1', 'Vite', 100, 10)`)
	exec(`INSERT INTO cmms_work_orders (org_id, number, title) VALUES (1, 'WO-1', 'x')`)
	for i := 1; i <= 12; i++ {
		exec(`INSERT INTO cmms_wo_parts (wo_id, part_id, qty, at) VALUES (1, 1, 2, $1)`, outlookClock.AddDate(0, 0, -10*i+3))
	}
	exec(`INSERT INTO cmms_wo_parts (wo_id, part_id, qty, at) VALUES (1, 2, 5, $1)`, outlookClock.AddDate(0, 0, -5))
	// Orders: 640 pieces to go on the counter: two shifts, against a plan of
	// one; one with no counter, half done in 32 working hours; one planned.
	started := outlookClock.AddDate(0, 0, -1)
	exec(`INSERT INTO production_orders (org_id, code, item, quantity, good_qty, status, good_tag_id, started_at, planned_end) VALUES
		(1, 'OP-1', 'Viti', 960, 320, 'running', 4, $1, $2), (1, 'OP-2', 'Dadi', 200, 100, 'running', NULL, $3, NULL),
		(1, 'OP-3', 'Rondelle', 100, 0, 'planned', NULL, NULL, NULL)`,
		started, outlookClock.AddDate(0, 0, 1), outlookClock.AddDate(0, 0, -2))
	// Energy: 100 kWh a day at 0.2, since September.
	exec(`INSERT INTO energy_meters (org_id, site_id, name, tag_id) VALUES (1, 1, 'Generale', 5)`)
	exec(`INSERT INTO energy_daily (org_id, meter_id, day, carrier, quantity, cost, buckets)
		SELECT 1, 1, d::date, 'electricity', 100, 20, 1 FROM generate_series('2026-09-15'::date, '2026-11-17'::date, '1 day') d`)
	// Before the meter was read, a backfill wrote empty days.
	exec(`INSERT INTO energy_daily (org_id, meter_id, day, carrier, quantity, cost, buckets)
		SELECT 1, 1, d::date, 'electricity', 0, 0, 0 FROM generate_series('2026-06-01'::date, '2026-09-14'::date, '1 day') d`)
	exec(`INSERT INTO tag_forecasts VALUES (7, 'ok', 'process', jsonb_build_array(jsonb_build_object('rule_id', 9, 'type', 'high',
		'threshold', 80, 'severity', 'critical', 'message', 'Troppo caldo', 'likelihood', 'likely', 'at', '2026-11-18T15:00:00Z')))`)
}

func TestAutomaticPredictions(t *testing.T) {
	conn, a := outlookDB(t)
	ctx := context.Background()
	working(t, conn)
	if err := a.RunAutomatic(ctx, nil); err != nil {
		t.Fatal(err)
	}
	all, err := a.Upcoming(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	near := func(source string, ref int64, days, within float64) *forecast.Coming {
		t.Helper()
		c := find(all, source, ref)
		if c == nil {
			t.Errorf("%s %d missing", source, ref)
			return &forecast.Coming{}
		}
		if got := inDays(c.Due); math.Abs(got-days) > within {
			t.Errorf("%s %d in %.2f days, want about %.2f (%s, %v)", source, ref, got, days, c.State, c.Facts)
		}
		return c
	}
	if c := near(forecast.SourceMaintenance, 1, 7, 0.5); c.Title != "Cambio olio" || c.Subject != "Pompa 1" || c.Unit != "h" {
		t.Errorf("maintenance: %+v", c)
	}
	near(forecast.SourcePart, 1, 37, 14)
	if c := near(forecast.SourceOrder, 1, 2, 0.3); !c.Attention || c.Facts["basis"] != "counter" {
		t.Errorf("late order: %+v", c)
	}
	// Half of it took 32 working hours: as many again, two shifts.
	if c := near(forecast.SourceOrder, 2, 2, 0.1); c.Trust != forecast.TrustLow || c.Facts["basis"] != "pace" {
		t.Errorf("order without a counter: %+v", c)
	}
	for _, not := range []struct {
		why, source string
		ref         int64
	}{
		{"a plan already due", forecast.SourceMaintenance, 2},
		{"a part taken once", forecast.SourcePart, 2},
		{"a planned order", forecast.SourceOrder, 3},
	} {
		if find(all, not.source, not.ref) != nil {
			t.Errorf("%s is listed as coming", not.why)
		}
	}
	if c := near(forecast.SourceAlarm, 9, 0.25, 0.01); !c.Attention || c.Title != "Troppo caldo" {
		t.Errorf("alarm: %+v", c)
	}
	if !sort.SliceIsSorted(all, func(i, j int) bool {
		return all[i].Due != nil && (all[j].Due == nil || all[i].Due.Before(*all[j].Due))
	}) {
		t.Error("not soonest first")
	}
	monthOfEnergy(t, find(all, forecast.SourceEnergy, 1))
}

// monthOfEnergy: 100 kWh a day at 0.2, November after an October of 31 days.
func monthOfEnergy(t *testing.T, e *forecast.Coming) {
	t.Helper()
	if e == nil || math.Abs(*e.Answer.Q50-3000) > 5 || e.Unit != "kWh" || *e.Answer.Previous != 3100 {
		t.Fatalf("energy: %+v", e)
	}
	if cost, ok := e.Facts["cost"].(map[string]any); !ok || math.Abs(cost["q50"].(float64)-600) > 1 {
		t.Errorf("energy cost: %v", e.Facts)
	}
}

// What is gone is gone at once; a module switched off has none.
func TestPredictionsGoAway(t *testing.T) {
	conn, a := outlookDB(t)
	ctx := context.Background()
	working(t, conn)
	if err := a.RunAutomatic(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if all, err := a.Upcoming(ctx, 1); err != nil || find(all, forecast.SourceOrder, 1) == nil || find(all, forecast.SourcePart, 1) == nil {
		t.Fatalf("%v, %v", all, err)
	}
	for _, q := range []string{
		`UPDATE production_orders SET status = 'completed' WHERE id = 1`,
		`INSERT INTO organization_modules VALUES (1, 'cmms', FALSE)`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.RunAutomatic(ctx, map[int]bool{2: true}); err != nil {
		t.Fatal(err)
	}
	all, err := a.Upcoming(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if find(all, forecast.SourceOrder, 1) != nil || find(all, forecast.SourceMaintenance, 1) != nil || find(all, forecast.SourcePart, 1) != nil {
		t.Errorf("still there: %+v", all)
	}
	if other, err := a.Upcoming(ctx, 2); err != nil || len(other) != 0 {
		t.Errorf("organization 2 sees %v, %v", other, err)
	}
}

// A counter that moves once in a while (hours counted whole, a pulse every
// m³) is one, whatever its forecast made of it minute by minute.
func TestSlowCounters(t *testing.T) {
	conn, a := outlookDB(t)
	ctx := context.Background()
	hourly(t, conn, 3, 40, func(i int, _ time.Time) float64 { return math.Floor(float64(i) / 12) }) // 2 a day
	if _, err := conn.ExecContext(ctx, `INSERT INTO tag_forecasts (tag_id, status, kind) VALUES (3, 'ok', 'degradation')`); err != nil {
		t.Fatal(err)
	}
	q := &forecast.Question{OrgID: 1, Kind: forecast.AskTotal, TagID: id(3)}
	if err := a.Ask(ctx, q); err != nil || math.Abs(*q.Answer.Q50-60) > 3 {
		t.Errorf("November: %+v, %v", q.Answer, err)
	}
	// Three readings of a new one are too few to answer, not to ask.
	hourly(t, conn, 4, 0, func(int, time.Time) float64 { return 5 })
	if q = (&forecast.Question{OrgID: 1, Kind: forecast.AskTotal, TagID: id(4)}); a.Ask(ctx, q) != nil || q.Answer.State != forecast.OutlookLearning {
		t.Errorf("a new tag: %+v", q.Answer)
	}
}

// question saves one and puts it first in the queue.
func question(t *testing.T, conn *sql.DB, a *forecast.Outlooks, q *forecast.Question) *forecast.Question {
	t.Helper()
	saved, err := a.Save(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	due(t, conn)
	return saved
}

func due(t *testing.T, conn *sql.DB) {
	t.Helper()
	if _, err := conn.ExecContext(context.Background(), `UPDATE forecast_questions SET next_run_at = '2026-01-01'`); err != nil {
		t.Fatal(err)
	}
}

func runDue(t *testing.T, conn *sql.DB, a *forecast.Outlooks) []forecast.OutlookNotice {
	t.Helper()
	due(t, conn)
	n, err := a.RunDue(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// Told once: not again after a silence of the readings, not in a maintenance
// window but after it, and not for a period that is over within its limit.
func TestToldOnceAndInTime(t *testing.T) {
	conn, a := outlookDB(t)
	hourly(t, conn, 3, 40, counting(1))
	q := question(t, conn, a, &forecast.Question{OrgID: 1, Kind: forecast.AskTotal, TagID: id(3), Target: num(100), Notify: true})
	if q.Answer.State != forecast.OutlookReached {
		t.Fatalf("%+v", q.Answer)
	}
	a.Quiet = func(org int) bool { return org == 1 }
	if n := runDue(t, conn, a); len(n) != 0 {
		t.Errorf("told in a maintenance window: %+v", n)
	}
	a.Quiet = nil
	if n := runDue(t, conn, a); len(n) != 1 {
		t.Errorf("after the window: %+v", n)
	}
	a.Now = func() time.Time { return outlookClock.Add(60 * time.Hour) } // no readings since
	if n := runDue(t, conn, a); len(n) != 0 {
		t.Errorf("stale: %+v", n)
	}
	a.Now = func() time.Time { return outlookClock }
	if n := runDue(t, conn, a); len(n) != 0 {
		t.Errorf("told again after a silence: %+v", n)
	}
	// 1 to 10 October: eight shifts of 16 hours.
	past := question(t, conn, a, &forecast.Question{OrgID: 1, Kind: forecast.AskTotal, TagID: id(3), Target: num(200), Notify: true,
		Period: forecast.PeriodCustom, From: "2026-10-12", To: "2026-10-18"})
	if o := past.Answer; o.State != forecast.OutlookNotExpected || math.Abs(*o.Q50-80) > 1 {
		t.Errorf("a week of October: %s %v", o.State, *o.Q50)
	}
	if n := runDue(t, conn, a); len(n) != 0 {
		t.Errorf("a period over within its limit: %+v", n)
	}
	all, err := a.Upcoming(context.Background(), 1)
	if err != nil || find(all, forecast.SourceQuestion, int64(past.ID)) != nil {
		t.Errorf("listed as coming: %+v, %v", all, err)
	}
}

// One question that fails does not hold up the others; one that no longer fits
// its tag says so; one changed while it was being answered keeps the change.
func TestOneQuestionDoesNotStopTheOthers(t *testing.T) {
	conn, a := outlookDB(t)
	ctx := context.Background()
	hourly(t, conn, 1, 30, func(i int, _ time.Time) float64 { return 92 - 0.1*float64(i) })
	hourly(t, conn, 2, 30, func(i int, _ time.Time) float64 { return 92 - 0.1*float64(i) })
	changed := question(t, conn, a, &forecast.Question{OrgID: 1, Kind: forecast.AskReach, TagID: id(1), Target: num(8)})
	other := question(t, conn, a, &forecast.Question{OrgID: 1, Kind: forecast.AskReach, TagID: id(2), Target: num(8)})
	if _, err := conn.ExecContext(ctx, `UPDATE tags SET data_type = 'STRING' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `UPDATE forecast_questions SET answer = NULL WHERE id = $1`, other.ID); err != nil {
		t.Fatal(err)
	}
	runDue(t, conn, a)
	if q, err := a.Question(ctx, 1, changed.ID); err != nil || q.Answer.State != forecast.OutlookLearning || q.Answer.Reason != forecast.ReasonChanged {
		t.Errorf("a tag that became a text: %+v, %v", q.Answer, err)
	}
	if q, err := a.Question(ctx, 1, other.ID); err != nil || q.Answer == nil || q.Answer.State != forecast.OutlookExpected {
		t.Errorf("the other: %+v, %v", q.Answer, err)
	}

	// Changed by somebody between the reading and the writing of the answer:
	// the clock is asked in between.
	due(t, conn)
	edited := false
	a.Now = func() time.Time {
		if !edited {
			edited = true
			return outlookClock
		}
		_, _ = conn.ExecContext(ctx, `UPDATE forecast_questions SET target = 1, answer = NULL, updated_at = NOW() WHERE id = $1`, other.ID)
		return outlookClock
	}
	if _, err := a.RunDue(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if q, err := a.Question(ctx, 1, other.ID); err != nil || q.Answer != nil || *q.Target != 1 {
		t.Errorf("the old answer over the new question: %+v, %v", q, err)
	}
}

// A value counts for as long as it lasts, however few its readings are.
func TestFewReadings(t *testing.T) {
	conn, a := outlookDB(t)
	ctx := context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := conn.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`UPDATE tags SET eu_unit = CASE id WHEN 1 THEN '%' WHEN 2 THEN 'kW' ELSE '' END WHERE id <= 3`)
	exec(`UPDATE tags SET data_type = 'BOOL' WHERE id = 3`)
	exec(`UPDATE tags SET trend_line = 'step', historize_max_interval_s = 0 WHERE id IN (2, 3)`)
	start := outlookClock.AddDate(0, 0, -40)
	pump, power, level := map[time.Time]float64{}, map[time.Time]float64{}, map[time.Time]float64{}
	for d := 0; d < 40; d++ { // stored when they change: 18 hours a day on, from 10 to 4
		day := start.AddDate(0, 0, d).Truncate(24 * time.Hour)
		pump[day.Add(10*time.Hour)], pump[day.Add(28*time.Hour)] = 1, 0
		power[day.Add(10*time.Hour)], power[day.Add(28*time.Hour)] = 10, 0
	}
	for i := 0; i <= 120; i++ { // sent three times a day: down 2.4 a day, 20 four hours ago
		level[outlookClock.Add(-4*time.Hour-time.Duration(i)*8*time.Hour)] = 20 + 0.8*float64(i)
	}
	buildingstest.History(t, conn, 3, pump)
	buildingstest.History(t, conn, 2, power)
	buildingstest.History(t, conn, 1, level)

	for tag, each := range map[int]float64{3: 18, 2: 180} {
		q := &forecast.Question{OrgID: 1, Kind: forecast.AskTotal, TagID: id(tag), Period: "custom", From: "2026-10-19", To: "2026-11-18"}
		if err := a.Ask(ctx, q); err != nil {
			t.Fatal(err)
		}
		if o := q.Answer; o.Q50 == nil || math.Abs(*o.Q50-31*each) > each/2 || o.Partial {
			t.Errorf("tag %d: %+v, want %v", tag, o, 31*each)
		}
	}
	q := &forecast.Question{OrgID: 1, Kind: forecast.AskReach, TagID: id(1), Target: num(8)}
	if err := a.Ask(ctx, q); err != nil {
		t.Fatal(err)
	}
	if o := q.Answer; math.Abs(inDays(o.P50)-5) > 0.4 || o.Current == nil || *o.Current != 20 {
		t.Errorf("8 %% in five days: %+v", o)
	}
}
