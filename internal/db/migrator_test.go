package db

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/version"
)

func TestSplitSQL(t *testing.T) {
	got := splitSQL(`-- a comment; with a semicolon
		CREATE TABLE a (x TEXT DEFAULT ';'); /* another; */
		CREATE FUNCTION f() RETURNS trigger AS $$ BEGIN; RETURN NEW; END $$ LANGUAGE plpgsql;
		SELECT $1, "a;b", 'it''s; fine';
	`)
	if len(got) != 3 || !strings.HasPrefix(got[1], "CREATE FUNCTION") || !strings.HasSuffix(got[1], "plpgsql") ||
		got[2] != `SELECT $1, "a;b", 'it''s; fine'` {
		t.Fatalf("%d statements: %q", len(got), got)
	}
	if got := splitTopLevel("ADD COLUMN IF NOT EXISTS a NUMERIC(10,2) DEFAULT 0, ADD COLUMN IF NOT EXISTS b TEXT CHECK (b IN ('x,y','z'))", ','); len(got) != 2 {
		t.Fatalf("clauses: %q", got)
	}
}

func TestParseDDL(t *testing.T) {
	c := &catalog{
		columns:     map[string]map[string]bool{"t": {"a": true, "b": false}},
		indexes:     map[string]bool{"ok": true, "halfway": false},
		constraints: map[string]bool{"t.t_check": true},
	}
	for stmt, want := range map[string]string{
		`CREATE TABLE IF NOT EXISTS t (a INT)`: "done",
		`CREATE TABLE IF NOT EXISTS u (a INT)`: "to do",
		`CREATE TABLE u (a INT)`:               "runs",
		`ALTER TABLE t ADD COLUMN IF NOT EXISTS a INT, ADD COLUMN IF NOT EXISTS b TEXT DEFAULT 'x,y'`: "done",
		`ALTER TABLE t ADD COLUMN IF NOT EXISTS a INT, ADD COLUMN IF NOT EXISTS c TEXT`:               "to do",
		`ALTER TABLE t ADD COLUMN IF NOT EXISTS a INT, ALTER COLUMN b SET DEFAULT 1`:                  "runs",
		`ALTER TABLE t DROP CONSTRAINT IF EXISTS t_check`:                                             "to do",
		`ALTER TABLE t DROP CONSTRAINT IF EXISTS other`:                                               "done",
		`ALTER TABLE t DROP COLUMN IF EXISTS z`:                                                       "done",
		`ALTER TABLE t ALTER COLUMN b DROP NOT NULL`:                                                  "done",
		`ALTER TABLE t ALTER COLUMN a DROP NOT NULL`:                                                  "to do",
		`ALTER TABLE missing ADD COLUMN IF NOT EXISTS a INT`:                                          "to do",
		`ALTER TABLE IF EXISTS missing ADD COLUMN IF NOT EXISTS a INT`:                                "done",
		`CREATE INDEX IF NOT EXISTS ok ON t (a)`:                                                      "done",
		`CREATE INDEX IF NOT EXISTS halfway ON t (a)`:                                                 "to do",
		`CREATE UNIQUE INDEX IF NOT EXISTS ok ON t (a) WHERE b IS NULL`:                               "done",
		`UPDATE t SET a = 1`: "runs",
		`INSERT INTO global_settings (key) VALUES ('CREATE TABLE IF NOT EXISTS t (') ON CONFLICT DO NOTHING`: "runs",
	} {
		got := "runs"
		if d, ok := parseDDL(stmt); ok {
			got = "to do"
			if d.done(c) {
				got = "done"
			}
		}
		if got != want {
			t.Errorf("%s: %s, want %s", stmt, got, want)
		}
	}
}

func TestMajor(t *testing.T) {
	for v, want := range map[string]int{"3.20.1": 3, "4.0.0-rc.1": 4, "3.20.1-315-gabc": 3, "v12.1.0": 12, "dev": 0, "": 0, "latest": 0} {
		if got := major(v); got != want {
			t.Errorf("major(%q) = %d, want %d", v, got, want)
		}
	}
}

// testDatabase is a new, empty database on the server of OPENEDGE_TEST_DSN,
// and the DSN to connect to it again.
func testDatabase(t *testing.T) (*sql.DB, string) {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("mig_test_%d", time.Now().UnixNano())
	if _, err = admin.ExecContext(t.Context(), `CREATE DATABASE `+name); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	db, err := sql.Open("postgres", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.Close()
		if _, err := admin.ExecContext(context.Background(), `DROP DATABASE `+name+` WITH (FORCE)`); err != nil {
			t.Logf("drop: %v", err)
		}
		_ = admin.Close()
	})
	return db, u.String()
}

// testRole is a role for one test, without any right but to sign in.
func testRole(t *testing.T, db *sql.DB) string {
	t.Helper()
	name := fmt.Sprintf("mig_role_%d", time.Now().UnixNano())
	mustExec(t, db, `CREATE ROLE `+name+` LOGIN PASSWORD 'test'`)
	t.Cleanup(func() {
		if _, err := db.ExecContext(context.Background(), `DROP OWNED BY `+name+`; DROP ROLE `+name); err != nil {
			t.Logf("drop: %v", err)
		}
	})
	return name
}

func mustExec(t *testing.T, db interface {
	Exec(string, ...any) (sql.Result, error)
}, stmts ...string) {
	t.Helper()
	for _, q := range stmts {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", shortSQL(q), err)
		}
	}
}

// newRun is a run on its own connection, as migrateOnce prepares it.
func newRun(t *testing.T, db *sql.DB) *migrator {
	t.Helper()
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { discard(conn) })
	if err := prepareSession(context.Background(), conn, lockTimeout); err != nil {
		t.Fatal(err)
	}
	return &migrator{run: &migrationRun{conn: conn}}
}

// shortWaits makes the lock handling quick enough for a test.
func shortWaits(t *testing.T, budget time.Duration) {
	t.Helper()
	a, b, c := lockTimeout, lockBackoff, lockBudget
	lockTimeout, lockBackoff, lockBudget = 200*time.Millisecond, 100*time.Millisecond, budget
	t.Cleanup(func() { lockTimeout, lockBackoff, lockBudget = a, b, c })
}

// hold opens a transaction that has read table, as pg_dump does.
func hold(t *testing.T, db *sql.DB, table string) *sql.Tx {
	t.Helper()
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(t.Context(), `SELECT * FROM `+table+` LIMIT 1`); err != nil {
		t.Fatal(err)
	}
	return tx
}

func TestAMigrationWaitsForALockAndGoesOn(t *testing.T) {
	db, _ := testDatabase(t)
	shortWaits(t, time.Minute)
	mustExec(t, db, `CREATE TABLE a (id INT)`)
	tx := hold(t, db, "a")
	go func() { time.Sleep(1500 * time.Millisecond); _ = tx.Rollback() }()
	m := newRun(t, db)
	mustExec(t, m, `ALTER TABLE a ADD COLUMN IF NOT EXISTS b INT`)
	if len(m.run.failed) != 0 || m.run.lockWait == 0 {
		t.Fatalf("failed %v, waited %s", m.run.failed, m.run.lockWait)
	}
}

// A lock that never goes away stops the statement behind it, not the others,
// and nobody who only reads waits behind the migration for longer than a try.
func TestALockThatStaysIsReported(t *testing.T) {
	db, _ := testDatabase(t)
	shortWaits(t, time.Second)
	mustExec(t, db, `CREATE TABLE a (id INT)`, `CREATE TABLE b (id INT)`)
	tx := hold(t, db, "a")
	defer func() { _ = tx.Rollback() }()
	m := newRun(t, db)
	if _, err := m.Exec(`ALTER TABLE a ADD COLUMN IF NOT EXISTS x INT`); err == nil {
		t.Fatal("altered a table that another session is reading")
	}
	mustExec(t, m, `ALTER TABLE b ADD COLUMN IF NOT EXISTS x INT`)
	if len(m.run.failed) != 1 || !strings.Contains(m.run.failed[0].Error, "oldest open transaction") {
		t.Fatalf("failed: %+v", m.run.failed)
	}
}

func TestAMigrationMayTakeLongerThanTheirPoolAllows(t *testing.T) {
	_, dsn := testDatabase(t)
	db, err := sql.Open("postgres", dsn+"&statement_timeout=300")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(t.Context(), `SELECT pg_sleep(1)`); err == nil {
		t.Fatal("the pool has no statement_timeout: the test proves nothing")
	}
	mustExec(t, newRun(t, db), `SELECT pg_sleep(1)`)
}

func TestFailuresAreSortedByWhatTheyMean(t *testing.T) {
	db, _ := testDatabase(t)
	ctx := context.Background()
	m := newRun(t, db)
	_, _ = m.Exec(`ALTER TABLE missing ADD COLUMN IF NOT EXISTS a INT`)
	_, _ = optional(m, "nobody needs it").Exec(`CREATE EXTENSION no_such_extension`)
	_, _ = m.Exec(`CREATE INDEX IF NOT EXISTS i ON missing (a)`)
	_, _ = m.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS u ON missing (a)`)
	_ = m.QueryRowContext(ctx, `SELECT nothing FROM missing`).Err()
	_ = inTx(ctx, m, "two steps", func(tx *sql.Tx) error { _, err := tx.ExecContext(t.Context(), `SELECT nothing`); return err })
	if len(m.run.failed) != 4 || len(m.run.warnings) != 2 {
		t.Fatalf("failed %d %+v\nwarnings %d %+v", len(m.run.failed), m.run.failed, len(m.run.warnings), m.run.warnings)
	}
}

// pg_trgm comes with a package of its own, and creating it takes a right on the
// database: without it the search reads the values one by one.
func TestTheTrigramExtensionIsOptional(t *testing.T) {
	db, _ := testDatabase(t)
	role := testRole(t, db)
	mustExec(t, db, `GRANT ALL ON SCHEMA public TO `+role)
	m := newRun(t, db)
	mustExec(t, m, `SET ROLE `+role, `CREATE TABLE organizations (id SERIAL PRIMARY KEY)`)
	MigrateCustomFields(t.Context(), m)
	if len(m.run.failed) != 0 || len(m.run.warnings) != 1 || !strings.Contains(m.run.warnings[0].Statement, "pg_trgm") {
		t.Fatalf("failed %+v\nwarnings %+v", m.run.failed, m.run.warnings)
	}
}

// The second start finds everything in place and asks for no lock: it goes
// through in the middle of a backup, which the first releases did not.
func TestAnUnchangedSchemaNeedsNoLock(t *testing.T) {
	db, _ := testDatabase(t)
	shortWaits(t, time.Second)
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS a (id SERIAL PRIMARY KEY, name TEXT);
		 CREATE INDEX IF NOT EXISTS a_name ON a (name)`,
		`ALTER TABLE a ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'x' CHECK (kind IN ('x', 'y'))`,
		`ALTER TABLE a DROP CONSTRAINT IF EXISTS a_old`,
	}
	mustExec(t, newRun(t, db), stmts...)
	tx := hold(t, db, "a")
	defer func() { _ = tx.Rollback() }()
	m := newRun(t, db)
	mustExec(t, m, stmts...)
	if m.run.executed != 0 || m.run.skipped != len(stmts) {
		t.Fatalf("executed %d, skipped %d", m.run.executed, m.run.skipped)
	}
}

func TestIndexesOnLargeTablesAreBuiltAfterwards(t *testing.T) {
	db, _ := testDatabase(t)
	size := bigTableSize
	bigTableSize = 1
	t.Cleanup(func() { bigTableSize = size })
	var timescale bool
	_ = db.QueryRowContext(t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = 'timescaledb')`).Scan(&timescale)
	mustExec(t, db, `CREATE TABLE plain (id INT, at TIMESTAMPTZ NOT NULL)`, `INSERT INTO plain SELECT i, now() - i * interval '1 hour' FROM generate_series(1, 2000) i`)
	tables := []string{"plain"}
	if timescale {
		tables = append(tables, "hyper")
		mustExec(t, db, `CREATE EXTENSION IF NOT EXISTS timescaledb`, `CREATE TABLE hyper (id INT, at TIMESTAMPTZ NOT NULL)`,
			`SELECT create_hypertable('hyper', 'at')`, `INSERT INTO hyper SELECT * FROM plain`)
	}
	ctx := context.Background()
	for _, table := range tables {
		m := newRun(t, db)
		mustExec(t, m, `CREATE INDEX IF NOT EXISTS `+table+`_id ON `+table+` (id, at DESC) WHERE id > 5`,
			`CREATE UNIQUE INDEX IF NOT EXISTS `+table+`_u ON `+table+` (id, at)`)
		if len(m.run.later) != 2 || m.run.executed != 0 {
			t.Fatalf("%s: held back %+v", table, m.run.later)
		}
		// Left behind by a build that was interrupted: it is there, and useless.
		if table == "plain" {
			mustExec(t, db, `CREATE INDEX plain_id ON plain (id)`, `UPDATE pg_index SET indisvalid = false WHERE indexrelid = 'plain_id'::regclass`)
		}
		m.run.onStatement = func(string) {}
		buildUniqueIndexes(ctx, m)
		if len(m.run.jobs) != 1 || len(m.run.failed) != 0 {
			t.Fatalf("%s: jobs %+v, failed %+v", table, m.run.jobs, m.run.failed)
		}
		if err := m.run.jobs[0].run(ctx, m.run.conn, func(string) {}); err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		for _, name := range []string{table + "_id", table + "_u"} {
			var valid bool
			var def string
			if err := db.QueryRowContext(t.Context(), `SELECT indisvalid, pg_get_indexdef(indexrelid) FROM pg_index WHERE indexrelid = to_regclass($1)`, name).Scan(&valid, &def); err != nil || !valid {
				t.Fatalf("%s: valid %v, %v", name, valid, err)
			}
			if strings.HasSuffix(name, "_id") && !strings.Contains(def, "WHERE (id > 5)") {
				t.Fatalf("%s was not rebuilt: %s", name, def)
			}
		}
	}
}

// migrateOnce on databases that are not what it expects.
//
//nolint:gocyclo // one subtest per kind of database
func TestMigrateOnce(t *testing.T) {
	release := func(t *testing.T, v string) {
		old := version.Version
		version.Version = v
		t.Cleanup(func() {
			version.Version = old
			schema.update(func(st *SchemaStatus) { *st = SchemaStatus{State: SchemaUnmanaged} })
		})
	}
	results := func(t *testing.T, db *sql.DB) (out []string) {
		rows, err := db.QueryContext(t.Context(), `SELECT version || ' ' || result FROM schema_migrations ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out = append(out, s)
		}
		return out
	}

	t.Run("without the base schema", func(t *testing.T) {
		release(t, "3.21.0")
		db, _ := testDatabase(t)
		if got := schema.migrateOnce(db); got != SchemaIncomplete {
			t.Fatalf("state %s", got)
		}
		ok, reason := SchemaUsable()
		if ok || !strings.Contains(reason, "no OpenEdge schema") || len(Schema().Failed) != 1 {
			t.Fatalf("usable %v: %q %+v", ok, reason, Schema().Failed)
		}
		t.Setenv(EnvAllowIncompleteSchema, "true")
		schema.migrateOnce(db)
		if ok, _ := SchemaUsable(); !ok {
			t.Fatal("the operator's override is ignored")
		}
		if got := results(t, db); !reflect.DeepEqual(got, []string{"3.21.0 incomplete", "3.21.0 incomplete"}) {
			t.Fatalf("recorded %q", got)
		}
	})

	t.Run("migrated by a newer major release", func(t *testing.T) {
		release(t, "4.1.0")
		db, _ := testDatabase(t)
		schema.migrateOnce(db)
		version.Version = "3.99.0"
		if got := schema.migrateOnce(db); got != SchemaNewer {
			t.Fatalf("state %s", got)
		}
		if _, reason := SchemaUsable(); !strings.Contains(reason, "4.1.0") || !strings.Contains(reason, "3.99.0") {
			t.Fatalf("reason %q", reason)
		}
		if got := results(t, db); len(got) != 1 {
			t.Fatalf("an older release touched the database: %q", got)
		}
		t.Setenv(EnvAllowNewerSchema, "true")
		if got := schema.migrateOnce(db); got == SchemaNewer {
			t.Fatal("the operator's override is ignored")
		}
		version.Version = "4.0.3" // a minor back is what a rollback is
		t.Setenv(EnvAllowNewerSchema, "")
		if got := schema.migrateOnce(db); got == SchemaNewer {
			t.Fatal("refused within the same major")
		}
	})

	// A backup being restored next to the live database.
	t.Run("another database than the process's", func(t *testing.T) {
		release(t, "4.1.0")
		db, dsn := testDatabase(t)
		u, err := url.Parse(dsn)
		if err != nil {
			t.Fatal(err)
		}
		port, _ := strconv.Atoi(u.Port())
		pass, _ := u.User.Password()
		other := Config{Host: u.Hostname(), Port: port, User: u.User.Username(), Password: pass, Database: strings.TrimPrefix(u.Path, "/")}
		schema.update(func(st *SchemaStatus) { *st = SchemaStatus{State: SchemaReady} })
		if err := MigrateOther(other); err == nil || !strings.Contains(err.Error(), "no OpenEdge schema") {
			t.Fatalf("a database without the base schema: %v", err)
		}
		schema.migrateOnce(db)
		schema.update(func(st *SchemaStatus) { *st = SchemaStatus{State: SchemaReady} })
		version.Version = "3.99.0"
		if err := MigrateOther(other); err == nil || !strings.Contains(err.Error(), "4.1.0") {
			t.Fatalf("a backup of a newer major release: %v", err)
		}
		if ok, reason := SchemaUsable(); !ok || Schema().State != SchemaReady {
			t.Fatalf("the state of the process moved: %s", reason)
		}
	})

	t.Run("two services at once", func(t *testing.T) {
		release(t, "3.21.0")
		db, _ := testDatabase(t)
		conn, err := db.Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if err := schema.takeLock(context.Background(), conn, migrationLock, ""); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Add(1)
		go func() { defer wg.Done(); schema.migrateOnce(db) }()
		time.Sleep(time.Second)
		if st := Schema(); st.FinishedAt != nil || !strings.Contains(st.Statement, "another OpenEdge service") {
			t.Errorf("did not wait for the other service: %+v", st)
		}
		discard(conn) // the other one dies: its lock goes with its connection
		wg.Wait()
		if st := Schema(); st.FinishedAt == nil {
			t.Error("did not go on after the other service")
		}
	})
}

// A service that reconnects starts over with another pool while the job it had
// in the background goes on, on the connection it has, and reports.
func TestAReconnectionDuringABackgroundJob(t *testing.T) {
	db, dsn := testDatabase(t)
	t.Cleanup(func() { schema.update(func(st *SchemaStatus) { *st = SchemaStatus{State: SchemaUnmanaged} }) })
	began, goOn := make(chan struct{}), make(chan struct{})
	startBackground(db, &migrationRun{jobs: []BackgroundJob{{Name: "long", State: "waiting",
		run: func(_ context.Context, _ *sql.Conn, progress func(string)) error {
			close(began)
			<-goOn
			progress("half way")
			return nil
		}}}})
	<-began
	_ = db.Close()
	again, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = again.Close() }()
	migrate(again, nil, "")
	close(goOn)
	for range 100 {
		if jobs := Schema().Background; len(jobs) == 1 && jobs[0].State == "done" && jobs[0].Detail == "half way" {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("the job is lost: %+v", Schema().Background)
}
