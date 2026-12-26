package calc

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

// testDB makes, in a schema of its own on OPENEDGE_TEST_DSN, the tables the
// engine reads and writes (as internal/db's migrateCalc makes them).
func testDB(t *testing.T) *sql.DB {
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
	schema := fmt.Sprintf("calc_test_%d", time.Now().UnixNano())
	if _, cerr := admin.ExecContext(ctx, `CREATE SCHEMA `+schema); cerr != nil {
		t.Fatal(cerr)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(ctx, `DROP SCHEMA `+schema+` CASCADE`)
		_ = admin.Close()
	})
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	db, err := sql.Open("postgres", dsn+sep+"search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, q := range []string{
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT)`,
		`CREATE TABLE users (id SERIAL PRIMARY KEY)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT, driver_type TEXT)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, alias TEXT)`,
		`CREATE TABLE tag_history (time TIMESTAMPTZ NOT NULL, tag_id INT, value FLOAT8, quality SMALLINT)`,
		`CREATE TABLE calculated_tags (
			tag_id INT PRIMARY KEY REFERENCES tags(id) ON DELETE CASCADE, org_id INT NOT NULL REFERENCES organizations(id),
			expression TEXT NOT NULL, inputs INT[] NOT NULL DEFAULT '{}', bindings JSONB NOT NULL DEFAULT '{}',
			trigger TEXT NOT NULL DEFAULT 'on_change', period_ms INT NOT NULL DEFAULT 0, enabled BOOLEAN NOT NULL DEFAULT TRUE,
			description TEXT NOT NULL DEFAULT '', created_by INT, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
		`CREATE TABLE calc_status (tag_id INT PRIMARY KEY REFERENCES tags(id) ON DELETE CASCADE, last_value DOUBLE PRECISION,
			last_quality INT, last_eval_at TIMESTAMPTZ, last_error TEXT NOT NULL DEFAULT '', evaluations BIGINT NOT NULL DEFAULT 0,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
		`CREATE TABLE automation_rules (id SERIAL PRIMARY KEY, org_id INT NOT NULL, name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '', condition TEXT NOT NULL, clear_condition TEXT NOT NULL DEFAULT '',
			inputs INT[] NOT NULL DEFAULT '{}', bindings JSONB NOT NULL DEFAULT '{}', for_ms INT NOT NULL DEFAULT 0,
			clear_for_ms INT NOT NULL DEFAULT 0, throttle_ms INT NOT NULL DEFAULT 0, severity TEXT NOT NULL DEFAULT 'warning',
			actions JSONB NOT NULL DEFAULT '[]', enabled BOOLEAN NOT NULL DEFAULT TRUE, template TEXT NOT NULL DEFAULT '',
			created_by INT, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
		`CREATE TABLE rule_state (rule_id INT PRIMARY KEY REFERENCES automation_rules(id) ON DELETE CASCADE,
			state TEXT NOT NULL DEFAULT 'inactive', since TIMESTAMPTZ, last_fired_at TIMESTAMPTZ,
			active_fired BOOLEAN NOT NULL DEFAULT FALSE, last_value DOUBLE PRECISION, last_eval_at TIMESTAMPTZ,
			last_error TEXT NOT NULL DEFAULT '', alarm_event_id INT, updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
		`CREATE TABLE rule_events (id BIGSERIAL PRIMARY KEY, rule_id INT NOT NULL REFERENCES automation_rules(id) ON DELETE CASCADE,
			org_id INT NOT NULL, from_state TEXT NOT NULL, to_state TEXT NOT NULL, fired BOOLEAN NOT NULL DEFAULT FALSE,
			value DOUBLE PRECISION, at TIMESTAMPTZ NOT NULL, handled_at TIMESTAMPTZ, outcome JSONB,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
		`INSERT INTO organizations (name) VALUES ('Acme'), ('Rival')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'Plant'), (2, 'Plant')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'Line'), (2, 'Line')`,
		`INSERT INTO gateways (area_id, name, driver_type) VALUES (1, 'PLC', 'S7'), (1, 'calculated', 'CALCULATED'), (2, 'PLC', 'S7')`,
		// 1, 2: Acme's; 3: Acme's calculated; 4: Rival's; 5: on Acme's calculated gateway but defined for Rival.
		`INSERT INTO tags (gateway_id, alias) VALUES (1, 'power'), (1, 'flow'), (2, 'energy'), (3, 'power'), (2, 'stolen')`,
		`INSERT INTO calculated_tags (tag_id, org_id, expression, inputs, bindings, trigger, period_ms)
			VALUES (3, 1, 'integral(power, "15m")', '{1}', '{"power":1}', 'periodic', 60000),
			       (5, 2, 'power', '{4}', '{"power":4}', 'on_change', 0)`,
		`INSERT INTO automation_rules (org_id, name, condition, inputs, bindings, for_ms)
			VALUES (1, 'hot', 'flow > 3', '{2}', '{"flow":2}', 5000)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return db
}

func TestDBStoreLoad(t *testing.T) {
	db := testDB(t)
	st := &DBStore{DB: db}
	defs, rules, sets, err := st.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Tag 5 lives on Acme's gateway: a definition of Rival's for it is not loaded.
	if len(defs) != 1 || defs[0].TagID != 3 || defs[0].Bindings["power"] != 1 || defs[0].PeriodMs != 60000 {
		t.Fatalf("defs %+v", defs)
	}
	if len(rules) != 1 || rules[0].Timing.For != 5000 {
		t.Fatalf("rules %+v", rules)
	}
	if !sets[1].Has(1) || sets[1].Has(4) {
		t.Fatal("an organization's tag set holds its own tags only")
	}
	if id, aerr := sets[1].ByAlias("POWER"); aerr != nil || id != 1 {
		t.Fatalf("alias: %d %v", id, aerr)
	}
	set, err := OrgTags(context.Background(), db, 2)
	if err != nil || set.Has(1) || !set.Has(4) {
		t.Fatalf("OrgTags: %v", err)
	}
	deps, err := OrgDependencies(context.Background(), db, 1)
	if err != nil || len(deps) != 1 || deps[3][0] != 1 {
		t.Fatalf("deps %v %v", deps, err)
	}
}

func TestDBStoreHistory(t *testing.T) {
	db := testDB(t)
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for i, v := range []interface{}{10.0, 20.0, nil, 40.0} {
		if _, err := db.ExecContext(context.Background(), `INSERT INTO tag_history (time, tag_id, value) VALUES ($1, 1, $2)`,
			base.Add(time.Duration(i)*10*time.Minute), v); err != nil {
			t.Fatal(err)
		}
	}
	from := base.Add(15 * time.Minute).UnixMilli()
	to := base.Add(time.Hour).UnixMilli()
	s, err := History(context.Background(), db, 1, from, to, 100)
	if err != nil {
		t.Fatal(err)
	}
	// The one held at from (20 at 10:10), then 10:20 (a gap) and 10:30.
	if len(s) != 3 || s[0].V != 20 || s[1].Q != Bad || s[2].V != 40 {
		t.Fatalf("history %+v", s)
	}
	v, _, ok := WindowAvg(s, from, to)
	if !ok || v <= 20 || v >= 40 {
		t.Fatalf("avg over the stored history: %v", v)
	}
}

// Of a period with more samples than asked for, the list still covers all.
func TestHistoryOfALongPeriodIsThinnedNotCut(t *testing.T) {
	db := testDB(t)
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if _, err := db.ExecContext(context.Background(), `INSERT INTO tag_history (time, tag_id, value, quality)
		SELECT $1::timestamptz + i * interval '1 second', 1, i / 100, CASE WHEN i >= 9000 THEN 1 ELSE 0 END
		FROM generate_series(-86400, 9999) i WHERE i = -86400 OR i >= 0`, base); err != nil {
		t.Fatal(err)
	}
	from, to := base.Add(-time.Minute).UnixMilli(), base.Add(10_000*time.Second).UnixMilli()
	s, err := History(context.Background(), db, 1, from, to, 500)
	if err != nil {
		t.Fatal(err)
	}
	if len(s) > 500 || len(s) < 250 || s[0].V != -864 || s[1].Ts > base.Add(time.Minute).UnixMilli() {
		t.Fatalf("%d samples, from %+v %+v", len(s), s[0], s[1])
	}
	if last := s[len(s)-1]; last.V != 99 || last.Q != Uncertain || last.Ts != base.Add(9999*time.Second).UnixMilli() {
		t.Fatalf("the latest is %+v", last)
	}
	for i := 2; i < len(s); i++ {
		if d := s[i].Ts - s[i-1].Ts; d > 80_000 {
			t.Fatalf("a hole of %d ms at %d", d, s[i].Ts)
		}
	}
}

func TestDBStoreStatusAndTransitions(t *testing.T) {
	db := testDB(t)
	st := &DBStore{DB: db}
	ctx := context.Background()
	now := time.Now()
	if err := st.SaveStatus(ctx, []CalcStatus{
		{TagID: 3, Sample: Sample{V: 12.5}, EvalAt: now, Evaluations: 4},
		{TagID: 999, Sample: Sample{V: 1}, EvalAt: now}, // deleted since: skipped
	}, []RuleStatus{{RuleID: 1, Value: 1, EvalAt: now, Error: ""}}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveStatus(ctx, []CalcStatus{{TagID: 3, Sample: Sample{V: 13, Q: Bad}, EvalAt: now, Error: "boom", Evaluations: 5}}, nil); err != nil {
		t.Fatal(err)
	}
	var v float64
	var q int
	var e string
	var n int64
	if err := db.QueryRowContext(ctx, `SELECT last_value, last_quality, last_error, evaluations FROM calc_status WHERE tag_id = 3`).Scan(&v, &q, &e, &n); err != nil {
		t.Fatal(err)
	}
	if v != 13 || q != Bad || e != "boom" || n != 5 {
		t.Fatalf("status %v %v %q %v", v, q, e, n)
	}

	ev := RuleEvent{RuleID: 1, OrgID: 1, From: StatePending, To: StateActive, Fired: true, Value: 1, At: now.UnixMilli(),
		State: RuleState{State: StateActive, Since: now.UnixMilli(), LastFired: now.UnixMilli(), ActiveFired: true}}
	id, err := st.RecordTransition(ctx, &ev)
	if err != nil || id <= 0 {
		t.Fatalf("record: %d %v", id, err)
	}
	// The organization must be the rule's.
	ev.OrgID = 2
	if _, err = st.RecordTransition(ctx, &ev); err == nil {
		t.Fatal("a transition recorded for another organization's rule")
	}
	states, err := st.RuleStates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s := states[1]; s.State != StateActive || !s.ActiveFired || s.Since/1000 != now.UnixMilli()/1000 {
		t.Fatalf("state %+v", s)
	}
}
