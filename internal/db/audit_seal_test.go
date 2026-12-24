package db

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/chain"
)

// oldTrail is a database of a release without the chain, with n audit records
// of the platform and of organizations 1 and 2.
func oldTrail(t *testing.T, n int) *sql.DB {
	t.Helper()
	db, _ := testDatabase(t)
	mustExec(t, db,
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT)`,
		`CREATE TABLE users (id SERIAL PRIMARY KEY, username TEXT, password_hash TEXT, org_id INT)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT)`, `CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT)`, `CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT)`,
		`CREATE TABLE recipes (id SERIAL PRIMARY KEY)`,
		`CREATE TABLE audit_logs (id SERIAL PRIMARY KEY, user_id INTEGER REFERENCES users(id) ON DELETE SET NULL, username VARCHAR(255),
			action VARCHAR(50) NOT NULL, ip_address VARCHAR(45), user_agent TEXT, details JSONB, success BOOLEAN DEFAULT true,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP)`,
		`INSERT INTO organizations (name) VALUES ('Acme'), ('Rival')`,
		`INSERT INTO users (username, org_id) VALUES ('alice', 1), ('eve', 2), ('root', NULL)`,
		`INSERT INTO audit_logs (user_id, username, action, details)
			SELECT 1 + i % 3, 'user' || i % 3, 'login', CASE i % 4 WHEN 0 THEN '{"n": 1.50}'::jsonb END FROM generate_series(1, `+strconv.Itoa(n)+`) i`)
	return db
}

func smallBatches(t *testing.T, batch, now int) {
	t.Helper()
	a, b := auditSealBatch, auditSealNow
	auditSealBatch, auditSealNow = batch, now
	t.Cleanup(func() { auditSealBatch, auditSealNow = a, b })
}

// intact checks every chain, that every record is in one, and that the order
// is the one promised: the genesis, the old records by id, the new ones (two
// written at the same moment may have their ids the other way round).
func intact(t *testing.T, db *sql.DB, records int) {
	t.Helper()
	for org := 0; org <= 2; org++ {
		res, err := chain.VerifyOrg(context.Background(), db, org, "test")
		if err != nil || !res.OK || res.Unsealed != 0 {
			t.Fatalf("org %d: %+v %+v %v", org, res, res.Broken, err)
		}
	}
	var got, misplaced int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM audit_logs WHERE action <> 'audit.genesis'`).Scan(&got); err != nil || got != records {
		t.Fatalf("%d records, want %d (%v)", got, records, err)
	}
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM (
			SELECT id, action, pre_existing, chain_seq, lag(id) OVER w AS before, lag(pre_existing) OVER w AS old_before
			FROM audit_logs WINDOW w AS (PARTITION BY COALESCE(org_id, 0) ORDER BY chain_seq)) t
		WHERE (chain_seq = 1) <> (action = 'audit.genesis') OR (chain_seq > 2 AND pre_existing AND (before > id OR NOT old_before))`).Scan(&misplaced); err != nil || misplaced != 0 {
		t.Fatalf("%d records out of order (%v)", misplaced, err)
	}
}

// A long history is sealed after start-up, in batches, while people go on
// working: nothing they do is lost or waits, and what they did comes after the
// old records.
func TestALongTrailIsSealedWhilePeopleWork(t *testing.T) {
	db := oldTrail(t, 1000)
	smallBatches(t, 50, 100)
	ctx := context.Background()
	m := newRun(t, db)
	MigrateCompliance(ctx, m)
	if len(m.run.failed) != 0 || len(m.run.jobs) != 1 {
		t.Fatalf("failed %+v, jobs %+v", m.run.failed, m.run.jobs)
	}
	mustExec(t, db, `INSERT INTO audit_logs (user_id, username, action) VALUES (1, 'alice', 'before the sealer')`)
	if res, err := chain.VerifyOrg(ctx, db, 1, "test"); err != nil || !res.OK || !res.Sealing {
		t.Fatalf("a chain being sealed is not a broken one: %+v %+v %v", res, res.Broken, err)
	}

	// It is interrupted twice (the service is restarted) and goes on.
	seal := func(times int) {
		for i := 0; i < times; i++ {
			mustExec(t, db, `SELECT audit_seal_batch(50, false)`)
		}
	}
	seal(4)
	again := newRun(t, db)
	if !auditChainInstalled(ctx, again) {
		t.Fatal("a restart installs the chain again")
	}
	MigrateCompliance(ctx, again)
	if len(again.run.jobs) != 1 {
		t.Fatalf("a restart forgets the records still to be sealed: %+v", again.run.jobs)
	}
	seal(4)

	var wg sync.WaitGroup
	stop := make(chan struct{})
	written := make([]int, 4)
	for w := range written {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				if _, err := db.ExecContext(t.Context(), `INSERT INTO audit_logs (user_id, username, action) VALUES ($1, 'x', 'meanwhile')`, 1+w%3); err != nil {
					t.Errorf("a record was refused while sealing: %v", err)
					return
				}
				written[w]++
			}
		}()
	}
	if err := again.run.jobs[0].run(ctx, again.run.conn, func(string) {}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	close(stop)
	wg.Wait()
	mustExec(t, db, `INSERT INTO audit_logs (user_id, username, action) VALUES (1, 'alice', 'after')`)
	total := 1000 + 2
	for _, n := range written {
		total += n
	}
	intact(t, db, total)
	if _, err := db.ExecContext(t.Context(), `UPDATE audit_seal_state SET done = false`); err == nil {
		t.Fatal("the sealed trail can be opened again")
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE audit_logs SET username = 'nobody' WHERE id = 7`); err == nil {
		t.Fatal("a sealed record can be changed")
	}

	third := newRun(t, db)
	MigrateCompliance(ctx, third)
	if len(third.run.failed) != 0 || len(third.run.jobs) != 0 {
		t.Fatalf("a start on a sealed trail: failed %+v, jobs %+v", third.run.failed, third.run.jobs)
	}
}

// What the first release with the chain left on a large trail: its one
// transaction rolled back, the rest of the pack there, records refused since.
func TestAFailedChainUpgradeIsRepaired(t *testing.T) {
	db := oldTrail(t, 300)
	mustExec(t, db, `CREATE TABLE esign_signatures (id BIGSERIAL PRIMARY KEY, org_id INT NOT NULL, user_id INT NOT NULL, username TEXT NOT NULL,
		printed_name TEXT NOT NULL, action TEXT NOT NULL, record_type TEXT NOT NULL, record_id TEXT NOT NULL, record_hash TEXT NOT NULL,
		meaning TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '', signed_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`)
	if _, err := db.ExecContext(t.Context(), `INSERT INTO audit_logs (username, action, org_id) VALUES ('alice', 'tag.write', 1)`); err == nil {
		t.Fatal("the fixture accepts records: it is not the failed upgrade")
	}
	// The first attempt to repair it is blocked in turn: what happened stays known.
	shortWaits(t, 300*time.Millisecond)
	tx := hold(t, db, "audit_logs")
	blocked := newRun(t, db)
	MigrateCompliance(context.Background(), blocked)
	_ = tx.Rollback()
	if len(blocked.run.failed) == 0 {
		t.Fatal("the chain was installed under a lock")
	}
	m := newRun(t, db)
	MigrateCompliance(context.Background(), m)
	if len(m.run.failed) != 0 {
		t.Fatalf("%+v", m.run.failed)
	}
	mustExec(t, db, `INSERT INTO audit_logs (username, action, org_id) VALUES ('alice', 'tag.write', 1)`)
	intact(t, db, 300+3+1)
	var gaps int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM audit_logs WHERE action = 'audit.gap' AND NOT success AND NOT pre_existing`).Scan(&gaps); err != nil || gaps != 3 {
		t.Fatalf("%d audit.gap records, want one for the platform and one for each organization (%v)", gaps, err)
	}
}

// The chain cannot be installed while somebody reads audit_logs for longer than
// an attempt waits, and the rest of the pack is created all the same. Nothing
// is missing then: the server stores its records without the chain meanwhile.
func TestAnAttemptBlockedByALockIsNotAGap(t *testing.T) {
	db := oldTrail(t, 10)
	ctx := context.Background()
	shortWaits(t, 300*time.Millisecond)
	tx := hold(t, db, "audit_logs")
	first := newRun(t, db)
	MigrateCompliance(ctx, first)
	_ = tx.Rollback()
	if len(first.run.failed) == 0 {
		t.Fatal("the chain was installed under a lock: the test proves nothing")
	}
	mustExec(t, db, `INSERT INTO audit_logs (username, action) VALUES ('alice', 'meanwhile')`, `SELECT 1 FROM esign_signatures`)
	second := newRun(t, db)
	MigrateCompliance(ctx, second)
	if len(second.run.failed) != 0 {
		t.Fatalf("%+v", second.run.failed)
	}
	intact(t, db, 11) // ten, one, and no audit.gap
}

// The server may be a role that does not own the tables, granted its rights
// under an earlier release: what the trigger uses is newer than those.
func TestAServerRoleKeepsWritingItsRecords(t *testing.T) {
	db := oldTrail(t, 10)
	role := testRole(t, db)
	mustExec(t, db, `GRANT SELECT, INSERT ON ALL TABLES IN SCHEMA public TO `+role, `GRANT USAGE ON ALL SEQUENCES IN SCHEMA public TO `+role)
	smallBatches(t, 5, 5) // the first record is written while the old ones wait
	m := newRun(t, db)
	MigrateCompliance(context.Background(), m)
	if len(m.run.failed) != 0 || len(m.run.jobs) != 1 {
		t.Fatalf("failed %+v, jobs %+v", m.run.failed, m.run.jobs)
	}
	write := `SET ROLE ` + role + `; INSERT INTO audit_logs (username, action, org_id) VALUES ('alice', 'tag.write', 1); RESET ROLE`
	mustExec(t, db, write)
	if err := m.run.jobs[0].run(context.Background(), m.run.conn, func(string) {}); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, write)
	intact(t, db, 12)
}

// An older release started on the database puts its own functions back; this
// one notices and installs its own again.
func TestTheChainIsReinstalledWhenSomeoneElseChangedIt(t *testing.T) {
	db := oldTrail(t, 10)
	ctx := context.Background()
	MigrateCompliance(ctx, newRun(t, db))
	mustExec(t, db, strings.Replace(auditInsertBody(t), "NEW.created_at := CURRENT_TIMESTAMP", "NEW.created_at := now()", 1))
	m := newRun(t, db)
	if auditChainInstalled(ctx, m) {
		t.Fatal("a changed function went unnoticed")
	}
	MigrateCompliance(ctx, m)
	if !auditChainInstalled(ctx, m) {
		t.Fatal("the chain was not installed again")
	}
	intact(t, db, 10)
}

func auditInsertBody(t *testing.T) string {
	for _, q := range auditChainDDL {
		if strings.HasPrefix(q, "CREATE OR REPLACE FUNCTION audit_chain_insert") {
			return q
		}
	}
	t.Fatal("no audit_chain_insert")
	return ""
}

// Two starts, the second after a crash in the middle: a column added without
// its values would stay without them.
func TestAlarmsOfBeforeTheWorkflow(t *testing.T) {
	db := oldTrail(t, 1)
	mustExec(t, db, `CREATE TABLE automation_rules (id SERIAL PRIMARY KEY)`,
		`CREATE TABLE alarm_definitions (id SERIAL PRIMARY KEY, tag_id INT)`,
		`CREATE TABLE alarm_events (id SERIAL, tag_id INT, definition_id INT, status TEXT, alarm_type TEXT, severity TEXT, trigger_time TIMESTAMPTZ DEFAULT now(),
			clear_time TIMESTAMPTZ, bg_ack_user TEXT, ack_time TIMESTAMPTZ)`,
		`INSERT INTO sites (org_id) VALUES (1)`, `INSERT INTO areas (site_id) VALUES (1)`, `INSERT INTO gateways (area_id) VALUES (1)`, `INSERT INTO tags (gateway_id) VALUES (1)`,
		`INSERT INTO alarm_events (tag_id, status, alarm_type, severity, clear_time) VALUES (1, 'CLEARED', 'HIGH', 'critical', now()), (1, 'ACTIVE', 'HIGH', 'low', NULL)`)
	MigrateAlarmWorkflow(context.Background(), newRun(t, db))
	mustExec(t, db, `INSERT INTO alarm_events (tag_id, status, alarm_type, severity) VALUES (1, 'ACTIVE', 'LOW', 'high')`)
	var got string
	if err := db.QueryRowContext(t.Context(), `SELECT string_agg(priority || ':' || ack_required, ' ' ORDER BY id) FROM alarm_events`).Scan(&got); err != nil || got != "1:false 4:true 2:true" {
		t.Fatalf("priority:ack_required %q (%v)", got, err)
	}
	var log int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM alarm_transitions`).Scan(&log); err != nil || log != 4 {
		t.Fatalf("%d transitions, want raise+clear, raise, raise (%v)", log, err)
	}
	m := newRun(t, db)
	MigrateAlarmWorkflow(context.Background(), m)
	if len(m.run.failed) != 0 {
		t.Fatalf("%+v", m.run.failed)
	}
}

func TestTagBandsAreLearnedPerTag(t *testing.T) {
	db := oldTrail(t, 1)
	mustExec(t, db, tagBandsTable, `CREATE TABLE tag_history (time TIMESTAMPTZ, tag_id INT, value FLOAT8)`,
		`CREATE TABLE alarm_events (tag_id INT, trigger_time TIMESTAMPTZ, clear_time TIMESTAMPTZ)`,
		`INSERT INTO tags (gateway_id) VALUES (1), (1)`,
		// Tag 1: 10 to 11, and a day in alarm at 0. Tag 2: too little.
		`INSERT INTO tag_history SELECT now() - i * interval '1 minute', 1, 10 + (i % 11) / 10.0 FROM generate_series(1, 1000) i`,
		`INSERT INTO tag_history SELECT now() - interval '3 days' - i * interval '1 minute', 1, 0 FROM generate_series(1, 1000) i`,
		`INSERT INTO alarm_events VALUES (1, now() - interval '4 days', now() - interval '2 days')`,
		// Cleared before it was raised, by a clock that was set back: no time at all.
		`INSERT INTO alarm_events VALUES (1, now(), now() - interval '1 day')`,
		`INSERT INTO tag_history SELECT now(), 2, 5 FROM generate_series(1, 10)`)
	if err := learnTagBands(context.Background(), db, map[int]time.Time{}, false); err != nil {
		t.Fatal(err)
	}
	var tags, samples int
	var low, high float64
	if err := db.QueryRowContext(t.Context(), `SELECT count(*), max(samples), max(band_low), max(band_high) FROM tag_bands`).Scan(&tags, &samples, &low, &high); err != nil {
		t.Fatal(err)
	}
	if tags != 1 || samples != 1000 || low < 9 || low > 10 || high < 11 || high > 12 {
		t.Fatalf("%d tags, %d samples, band %g to %g", tags, samples, low, high)
	}
}

// The machines with the most alarms are the ones that need a band.
func TestATagWithManyAlarmsGetsItsBand(t *testing.T) {
	db := oldTrail(t, 1)
	limit := tagBandsTimeout
	tagBandsTimeout = 3 * time.Second
	t.Cleanup(func() { tagBandsTimeout = limit })
	mustExec(t, db, tagBandsTable, `CREATE TABLE tag_history (time TIMESTAMPTZ, tag_id INT, value FLOAT8)`,
		`CREATE TABLE alarm_events (tag_id INT, trigger_time TIMESTAMPTZ, clear_time TIMESTAMPTZ)`, `INSERT INTO tags (gateway_id) VALUES (1)`,
		// Twenty days, one sample every 10 s; an alarm of a minute every 10,
		// with the value at 0, and one open now.
		`INSERT INTO tag_history SELECT now() - i * interval '10 seconds', 1, CASE WHEN i % 60 < 6 THEN 0 ELSE 10 END FROM generate_series(60, 172800) i`,
		`INSERT INTO tag_history SELECT now() - i * interval '1 second', 1, 0 FROM generate_series(1, 200) i`,
		`INSERT INTO alarm_events SELECT 1, now() - i * interval '10 minutes' - interval '55 seconds', now() - i * interval '10 minutes' + interval '1 second' FROM generate_series(1, 2880) i`,
		`INSERT INTO alarm_events VALUES (1, now() - interval '5 minutes', NULL)`)
	if err := learnTagBands(context.Background(), db, map[int]time.Time{}, false); err != nil {
		t.Fatal(err)
	}
	var low float64
	if err := db.QueryRowContext(t.Context(), `SELECT band_low FROM tag_bands`).Scan(&low); err != nil || low < 9 {
		t.Fatalf("band from %g (%v)", low, err)
	}
}
