package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/version"
)

// Where a process stands with the schema of its database.
const (
	// SchemaUnmanaged: this process leaves the schema to others (drivers).
	SchemaUnmanaged = "unmanaged"
	// SchemaMigrating: the first run has not finished yet.
	SchemaMigrating = "migrating"
	// SchemaReady: every statement the release needs went through.
	SchemaReady = "ready"
	// SchemaIncomplete: at least one did not. It is tried again by itself.
	SchemaIncomplete = "incomplete"
	// SchemaStandby: the database is a read-only replica; its primary's
	// schema arrives with the replication.
	SchemaStandby = "standby"
	// SchemaNewer: a newer major release has already migrated this database.
	SchemaNewer = "newer"
)

// The two ways an operator can overrule what is below. Both are meant for the
// time it takes to solve the problem, not for good.
const (
	EnvAllowIncompleteSchema = "OPENEDGE_ALLOW_INCOMPLETE_SCHEMA"
	EnvAllowNewerSchema      = "OPENEDGE_ALLOW_NEWER_SCHEMA"
)

// BackgroundJob is a part of an upgrade that is done after start-up, because
// it is long and nothing waits for it: indexes on large tables, the sealing of
// a long audit history.
type BackgroundJob struct {
	Name       string     `json:"name"`
	State      string     `json:"state"` // waiting, running, done, failed (tried again)
	Detail     string     `json:"detail,omitempty"`
	Error      string     `json:"error,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`

	run func(ctx context.Context, conn *sql.Conn, progress func(string)) error
}

// SchemaStatus is the state of the schema as this process knows it.
type SchemaStatus struct {
	State string `json:"state"`
	// Reason is one sentence for whoever looks at /ready.
	Reason     string     `json:"reason,omitempty"`
	Version    string     `json:"version"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	// Statement is the one running now.
	Statement   string             `json:"statement,omitempty"`
	NextAttempt *time.Time         `json:"next_attempt,omitempty"`
	Failed      []StatementFailure `json:"failed"`
	Warnings    []StatementFailure `json:"warnings"`
	Background  []BackgroundJob    `json:"background"`
	// Overridden is set when the operator accepted an incomplete schema.
	Overridden bool `json:"overridden,omitempty"`
}

// Ready reports whether the release can work with the schema as it is.
func (s *SchemaStatus) Ready() bool {
	switch s.State {
	case SchemaMigrating, SchemaNewer:
		return false
	case SchemaIncomplete:
		return s.Overridden
	}
	return true
}

// schemaTracker keeps the status of the process's database.
type schemaTracker struct {
	mu        sync.Mutex
	st        SchemaStatus
	whenReady []func()
	// worker is the database a goroutine is doing the background jobs on.
	worker *sql.DB
	// owner is the pool of the role that owns the tables (DB_MIGRATION_USER),
	// when server, the role this service works with, is another one.
	owner  *sql.DB
	server string
}

var schema = &schemaTracker{st: SchemaStatus{State: SchemaUnmanaged}}

// Schema is where this process stands with the schema of its database.
func Schema() SchemaStatus {
	schema.mu.Lock()
	defer schema.mu.Unlock()
	st := schema.st
	st.Version = version.Get().Version
	st.Failed = append([]StatementFailure{}, st.Failed...)
	st.Warnings = append([]StatementFailure{}, st.Warnings...)
	st.Background = append([]BackgroundJob{}, st.Background...)
	return st
}

// SchemaUsable is Schema().Ready() with the reason, cheap enough for every
// request.
func SchemaUsable() (ok bool, reason string) {
	schema.mu.Lock()
	defer schema.mu.Unlock()
	return schema.st.Ready(), schema.st.Reason
}

// WhenSchemaReady runs fn now and, if the schema is not complete yet, once more
// when a later attempt completes it. Start-up work that needs what a failed
// upgrade did not create goes through it, so that nobody has to restart the
// service.
func WhenSchemaReady(fn func()) {
	schema.mu.Lock()
	if s := schema.st.State; s != SchemaReady && s != SchemaUnmanaged {
		schema.whenReady = append(schema.whenReady, fn)
	}
	schema.mu.Unlock()
	fn()
}

func (t *schemaTracker) update(fn func(*SchemaStatus)) {
	t.mu.Lock()
	fn(&t.st)
	t.mu.Unlock()
}

// The advisory locks of the migrations: one for the run, one for the work done
// after it, so that a long index build does not hold up another server.
const (
	migrationLock  int64 = 0x0E_DB_5C_01
	backgroundLock int64 = 0x0E_DB_5C_02
)

// baseTables come from migrations/*.sql, which PostgreSQL runs once on an
// empty data directory. Without them nothing here can work.
const baseSchema = "base schema"

var baseTables = []string{"organizations", "sites", "areas", "gateways", "tags", "users", "global_settings"}

// migrate brings the schema to this release: one attempt now, more in the
// background until one succeeds. owner, when there is one, is the pool of the
// role that owns the tables, and server the role this service works with.
func migrate(db, owner *sql.DB, server string) {
	schema.mu.Lock()
	if schema.owner != nil {
		_ = schema.owner.Close() // of the connection this one replaces
	}
	schema.owner, schema.server = owner, server
	// The background jobs stay: the goroutine that is on one of them outlives
	// the pool it started with, and reports on it.
	schema.st = SchemaStatus{State: SchemaMigrating, Reason: "the database is being upgraded", Background: schema.st.Background}
	schema.mu.Unlock()
	state := schema.attempt(db, owner)
	if state == SchemaIncomplete || state == SchemaStandby {
		go migrateUntilDone(db, owner, state)
	}
}

// attempt is one run as the owner of the tables or, when that role cannot sign
// in, as the service's own, which may do as well.
func (t *schemaTracker) attempt(db, owner *sql.DB) string {
	if owner == nil {
		return t.migrateOnce(db)
	}
	err := owner.PingContext(context.Background())
	if err == nil {
		return t.migrateOnce(owner)
	}
	log.Printf("[DB] the role of %s cannot connect, the service's own is used for the migrations: %v", EnvMigrationUser, err)
	state := t.migrateOnce(db)
	if state == SchemaIncomplete {
		t.update(func(st *SchemaStatus) {
			st.Failed = append([]StatementFailure{{Statement: EnvMigrationUser, Error: err.Error()}}, st.Failed...)
		})
	}
	return state
}

func migrateUntilDone(db, owner *sql.DB, state string) {
	wait := retryFirst
	for {
		if state == SchemaStandby {
			wait = retryFirst
		}
		next := time.Now().Add(wait)
		schema.update(func(st *SchemaStatus) { st.NextAttempt = &next })
		time.Sleep(wait)
		if closed(db) {
			return
		}
		if state == SchemaStandby && inRecovery(db) {
			continue
		}
		state = schema.attempt(db, owner)
		if state != SchemaIncomplete && state != SchemaStandby {
			return
		}
		wait = min(2*wait, retryMax)
	}
}

var (
	retryFirst = 30 * time.Second
	retryMax   = 5 * time.Minute
)

func inRecovery(db *sql.DB) bool {
	var standby bool
	return db.QueryRowContext(context.Background(), `SELECT pg_is_in_recovery()`).Scan(&standby) == nil && standby
}

// MigrateOther brings another database than this process's to this release, in
// one attempt: a backup that has just been loaded and is not in use yet. The
// state of the process (Schema, /ready) is not about it and does not move. What
// a run leaves for the background is done by the service that will open the
// database, at its start. cfg is the service's own: the migrations run as the
// owner of the tables, and a role that is not gets its rights, which a backup
// does not have in it.
func MigrateOther(cfg Config) error { //nolint:gocritic // a copy is wanted: the caller's is not changed
	owner := cfg.Owner()
	owner.SkipMigrations = true
	other, err := Connect(owner)
	if err != nil {
		return err
	}
	defer func() { _ = other.Close() }()
	t := &schemaTracker{}
	if t.migrateOnce(other) == SchemaReady {
		if cfg.User != owner.User {
			grantServer(context.Background(), other, cfg.User)
		}
		return nil
	}
	if len(t.st.Failed) > 0 {
		return fmt.Errorf("%s: %s: %s", t.st.Reason, t.st.Failed[0].Statement, t.st.Failed[0].Error)
	}
	return errors.New(t.st.Reason)
}

// grantDriversHere gives the drivers' role of this database its rights.
func grantDriversHere(ctx context.Context, conn *sql.Conn) {
	var database string
	if err := conn.QueryRowContext(ctx, `SELECT current_database()`).Scan(&database); err != nil {
		return
	}
	if err := grantDrivers(ctx, conn, DriverRole(database)); err != nil {
		log.Printf("[DB] the rights of the drivers: %v", err)
	}
}

// migrateOnce is one run, start to end, and answers the state it leaves.
func (t *schemaTracker) migrateOnce(db *sql.DB) string {
	started := time.Now()
	finish := func(state, reason string, run *migrationRun) string {
		now := time.Now()
		t.mu.Lock()
		jobs := t.st.Background
		t.st = SchemaStatus{State: state, Reason: reason, StartedAt: &started, FinishedAt: &now, Background: jobs,
			Overridden: state == SchemaIncomplete && envTrue(EnvAllowIncompleteSchema)}
		if run != nil {
			t.st.Failed, t.st.Warnings = run.failed, run.warnings
		}
		var ready []func()
		if state == SchemaReady {
			ready, t.whenReady = t.whenReady, nil
		}
		t.mu.Unlock()
		for _, fn := range ready {
			fn()
		}
		return state
	}

	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		log.Printf("[DB] migrations: no connection: %v", err)
		return finish(SchemaIncomplete, "the database could not be reached to upgrade its schema", nil)
	}
	// Closed for good, not given back to the pool: that is what releases the
	// advisory lock and leaves the pool's connections with their own timeouts.
	defer discard(conn)

	if inRecovery(db) {
		log.Println("[DB] the database is a read-only replica: its schema is the primary's, no migration to run")
		return finish(SchemaStandby, "", nil)
	}
	if err := prepareSession(ctx, conn, lockTimeout); err != nil {
		log.Printf("[DB] migrations: preparing the session: %v", err)
		return finish(SchemaIncomplete, "the database could not be prepared for the schema upgrade", nil)
	}
	if err := t.takeLock(ctx, conn, migrationLock, "another OpenEdge service is upgrading the schema"); err != nil {
		log.Printf("[DB] migrations: waiting for the other service: %v", err)
		return finish(SchemaIncomplete, "the database could not be reached to upgrade its schema", nil)
	}

	if newer := newerSchema(ctx, conn); newer != "" {
		if !envTrue(EnvAllowNewerSchema) {
			reason := fmt.Sprintf("the database was migrated by OpenEdge %s and this is %s", newer, version.Get().Version)
			log.Printf("[DB] %s: the migrations were not run", reason)
			return finish(SchemaNewer, reason, nil)
		}
		log.Printf("Warning: %s is set: working on a database that OpenEdge %s has already migrated", EnvAllowNewerSchema, newer)
	}
	if role, owner := notTheOwner(ctx, conn); role != "" {
		reason, detail := migratedFor(ctx, conn, role, owner)
		if reason == "" {
			log.Printf("[DB] %s does not own the tables: their owner, %s, has run the migrations of %s", role, owner, version.Get().Version)
			return finish(SchemaReady, "", nil)
		}
		log.Printf("[DB] %s: %s", reason, detail)
		return finish(SchemaIncomplete, reason, &migrationRun{failed: []StatementFailure{{Statement: "role " + role, Error: detail}}})
	}

	run := &migrationRun{conn: conn, onStatement: func(stmt string) {
		t.update(func(st *SchemaStatus) { st.Statement = shortSQL(stmt) })
	}}
	m := &migrator{run: run}
	stopWatch := t.watchLongStatement()
	id := recordStart(ctx, m, started)
	if missing := missingTables(ctx, conn, baseTables); len(missing) > 0 {
		run.failed = append(run.failed, StatementFailure{
			Statement: baseSchema,
			Error: "missing tables: " + strings.Join(missing, ", ") +
				". PostgreSQL creates them from migrations/*.sql when it initializes an empty data directory; " +
				"on a database created another way, run those files once with psql",
		})
		log.Printf("[DB] %s", run.failed[0].Error)
	} else {
		runAutoMigrations(m)
		buildUniqueIndexes(ctx, m)
		if server := t.serverOf(db); server != "" {
			grantServer(ctx, m, server)
		}
		grantDriversHere(ctx, conn)
		sealSecrets(ctx, conn)
	}
	stopWatch()

	if run.lost != nil {
		log.Printf("[DB] migrations interrupted: %v", run.lost)
		return finish(SchemaIncomplete, "the connection to the database was lost during the schema upgrade", run)
	}
	state, reason := run.outcome()
	recordEnd(ctx, conn, id, state, run)
	took := time.Since(started).Round(time.Millisecond)
	for _, w := range run.warnings {
		log.Printf("[DB] migration statement skipped (%s): %s: %s", w.Reason, w.Statement, w.Error)
	}
	if state == SchemaReady {
		log.Printf("[DB] Auto-migrations completed successfully in %s (%d statements run, %d already in place)", took, run.executed, run.skipped)
	} else {
		log.Printf("[DB] AUTO-MIGRATIONS INCOMPLETE after %s: %d statement(s) failed. They are tried again by themselves; "+
			"the schema_migrations table has the details", took, len(run.failed))
	}
	finish(state, reason, run)
	if t == schema {
		startBackground(db, run)
	}
	return state
}

// outcome is the state a run that got to its end leaves the schema in.
func (r *migrationRun) outcome() (state, reason string) {
	switch n := len(r.failed); {
	case n == 0:
		return SchemaReady, ""
	case r.failed[0].Statement == baseSchema:
		return SchemaIncomplete, "the database has no OpenEdge schema"
	default:
		return SchemaIncomplete, fmt.Sprintf("the upgrade of the database to %s is incomplete (%d statements failed)", version.Get().Version, n)
	}
}

// ── A service that does not own the tables ────────────────────────────────

// serverOf is the role the service works with, when pool is its owner's.
func (t *schemaTracker) serverOf(pool *sql.DB) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if pool != t.owner {
		return ""
	}
	return t.server
}

// ownerOf is the pool for what PostgreSQL leaves to the owner of a table.
func ownerOf(db *sql.DB) *sql.DB {
	schema.mu.Lock()
	owner := schema.owner
	schema.mu.Unlock()
	if owner == nil || owner.PingContext(context.Background()) != nil {
		return db
	}
	return owner
}

// notTheOwner names the role of conn and the owner of the tables when the
// first has none of the second's rights: it cannot change a table, whatever it
// has been granted. On a database without tables there is no owner to ask for.
func notTheOwner(ctx context.Context, conn *sql.Conn) (role, owner string) {
	_ = conn.QueryRowContext(ctx, `
		SELECT current_user, min(pg_get_userbyid(relowner)) FROM pg_class
		WHERE oid IN (SELECT to_regclass(t) FROM unnest($1::text[]) t)
		HAVING NOT bool_or(pg_has_role(relowner, 'USAGE'))`, pq.Array(baseTables)).Scan(&role, &owner)
	return role, owner
}

// migratedFor is what a role that cannot run the migrations needs to know:
// that the owner has run them, for this very release, and that it may use what
// they created. The reason, when there is one, is for everybody; the detail,
// with the names and what to do, for the administrator.
func migratedFor(ctx context.Context, conn *sql.Conn, role, owner string) (reason, detail string) {
	v := version.Get()
	var ready bool
	var closed []string
	err := conn.QueryRowContext(ctx, `
		SELECT result = 'ready' FROM schema_migrations
		WHERE version = $1 AND commit_id = $2 AND finished_at IS NOT NULL ORDER BY id DESC LIMIT 1`, v.Version, v.Commit).Scan(&ready)
	if pgCode(err) != "42501" && !ready {
		return "the role that owns the tables has not completed the migrations of " + v.Version,
			fmt.Sprintf("%s does not own the tables, %s does: give its name and password to this service in %s and %s, "+
				"or start another service of this release with it (docs/modules/COMPLIANCE.md)", role, owner, EnvMigrationUser, EnvMigrationPassword)
	}
	if err := conn.QueryRowContext(ctx, `
		SELECT COALESCE(array_agg(relname::text ORDER BY relname), '{}') FROM pg_class
		WHERE relnamespace = current_schema()::regnamespace AND relkind IN ('r', 'p', 'v', 'm', 'S') AND pg_get_userbyid(relowner) = $1
		AND NOT CASE relkind WHEN 'S' THEN has_sequence_privilege(oid, 'USAGE') ELSE has_table_privilege(oid, 'SELECT') END`, owner).Scan(pq.Array(&closed)); err != nil {
		return "the database could not be read to check its schema", err.Error()
	}
	if n := len(closed); n > 0 {
		names := strings.Join(closed[:min(n, 10)], ", ")
		if n > 10 {
			names += ", …"
		}
		return "the database role of this service has no access to part of the tables of " + v.Version,
			fmt.Sprintf("%s has no access to %d of the tables and sequences of %s (%s): give %s to this service, or repeat the GRANT of docs/modules/COMPLIANCE.md",
				role, n, owner, names, EnvMigrationUser)
	}
	return "", ""
}

// appendOnly are the tables nobody changes a record of: the triggers refuse it
// (compliance.go), and the server's role is not given the right to begin with.
var appendOnly = []string{"audit_logs", "esign_signatures", "haccp_records", "haccp_corrective_actions", "haccp_verifications", "audit_anchors"}

// grantServer gives the role the service works with its rights on the tables,
// views and sequences it has none on: all of them the first time, the new ones
// after an upgrade. What an administrator gave or took away on the others
// stays.
func grantServer(ctx context.Context, db Execer, role string) {
	var grants string
	if err := db.QueryRowContext(ctx, `
		SELECT concat_ws('; ',
			CASE WHEN NOT has_schema_privilege($1::name, current_schema(), 'USAGE') THEN format('GRANT USAGE ON SCHEMA %I TO %I', current_schema(), $1::text) END,
			(SELECT string_agg(format('GRANT %s ON %s %s TO %I', CASE
					WHEN relkind = 'S' THEN 'USAGE, SELECT, UPDATE'
					WHEN relname = ANY($2::text[]) THEN 'SELECT, INSERT, DELETE'
					ELSE 'SELECT, INSERT, UPDATE, DELETE' END,
				CASE relkind WHEN 'S' THEN 'SEQUENCE' ELSE 'TABLE' END, oid::regclass, $1::text), '; ')
			FROM pg_class
			WHERE relnamespace = current_schema()::regnamespace AND relkind IN ('r', 'p', 'v', 'm', 'S') AND pg_has_role(relowner, 'USAGE')
			AND NOT CASE relkind WHEN 'S' THEN has_sequence_privilege($1::name, oid, 'SELECT') ELSE has_table_privilege($1::name, oid, 'SELECT') END))`,
		role, pq.Array(appendOnly)).Scan(&grants); err != nil {
		log.Printf("[DB] the rights of %s: %v", role, err)
		return
	}
	if grants == "" {
		return
	}
	if _, err := db.ExecContext(ctx, grants); err != nil {
		log.Printf("[DB] the rights of %s: %v", role, err)
		return
	}
	log.Printf("[DB] %s was given its rights on the new tables", role)
}

func envTrue(name string) bool {
	on, err := strconv.ParseBool(os.Getenv(name))
	return err == nil && on
}

func discard(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	_ = conn.Close()
}

// prepareSession lifts the pool's 30 s limit: a migration takes as long as it
// takes, and it is the wait for a lock that has to be short.
func prepareSession(ctx context.Context, conn *sql.Conn, lockWait time.Duration) error {
	_, err := conn.ExecContext(ctx, fmt.Sprintf(`
		SET statement_timeout = 0;
		SET idle_in_transaction_session_timeout = 0;
		SET lock_timeout = %d;
		SET client_min_messages = warning;
		SET application_name = 'openedge-migrations'`, lockWait.Milliseconds()))
	return err
}

// longSession is a connection for work that takes longer than the pool lets a
// statement run. Give it back with discard.
func longSession(ctx context.Context, db *sql.DB) (*sql.Conn, error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	if err := prepareSession(ctx, conn, 0); err != nil {
		discard(conn)
		return nil, err
	}
	return conn, nil
}

// takeLock waits for an advisory lock for as long as another service holds it.
// It asks again and again instead of queueing, which lock_timeout would end.
func (t *schemaTracker) takeLock(ctx context.Context, conn *sql.Conn, key int64, waiting string) error {
	for said := false; ; {
		var got bool
		if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, key).Scan(&got); err != nil {
			return err
		}
		if got {
			return nil
		}
		if !said {
			said = true
			log.Printf("[DB] waiting: %s", waiting)
			if key == migrationLock {
				t.update(func(st *SchemaStatus) { st.Statement = "waiting: " + waiting })
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func missingTables(ctx context.Context, conn *sql.Conn, tables []string) []string {
	var missing []string
	_ = conn.QueryRowContext(ctx, `SELECT COALESCE(array_agg(t), '{}') FROM unnest($1::text[]) t WHERE to_regclass(t) IS NULL`,
		pq.Array(tables)).Scan(pq.Array(&missing))
	return missing
}

// watchLongStatement writes to the log, once a minute, what a long migration is
// doing: silence is what makes people switch the machine off half way.
func (t *schemaTracker) watchLongStatement() (stop func()) {
	done := make(chan struct{})
	go func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for began := time.Now(); ; {
			select {
			case <-done:
				return
			case <-tick.C:
				t.mu.Lock()
				doing := t.st.Statement
				t.mu.Unlock()
				log.Printf("[DB] the schema upgrade is still running after %s: %s", time.Since(began).Round(time.Second), doing)
			}
		}
	}()
	return func() { close(done) }
}

// ── What ran, in the database ─────────────────────────────────────────────

// recordStart opens this run's row in schema_migrations, which is where the
// history of an installation is read: which release touched the database, when,
// how long it took and what failed.
func recordStart(ctx context.Context, m *migrator, started time.Time) int64 {
	_, _ = m.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			id          BIGSERIAL PRIMARY KEY,
			app         TEXT NOT NULL,
			version     TEXT NOT NULL,
			major       INT  NOT NULL DEFAULT 0,
			commit_id   TEXT NOT NULL DEFAULT '',
			host        TEXT NOT NULL DEFAULT '',
			started_at  TIMESTAMPTZ NOT NULL,
			finished_at TIMESTAMPTZ,
			result      TEXT NOT NULL DEFAULT 'running',
			executed    INT  NOT NULL DEFAULT 0,
			failed      JSONB NOT NULL DEFAULT '[]',
			warnings    JSONB NOT NULL DEFAULT '[]'
		)`)
	v := version.Get()
	host, _ := os.Hostname()
	var id int64
	if err := m.run.conn.QueryRowContext(ctx, `
		INSERT INTO schema_migrations (app, version, major, commit_id, host, started_at)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		filepath.Base(os.Args[0]), v.Version, major(v.Version), v.Commit, host, started).Scan(&id); err != nil {
		m.fail("INSERT INTO schema_migrations", err)
	}
	return id
}

func recordEnd(ctx context.Context, conn *sql.Conn, id int64, result string, run *migrationRun) {
	failed, _ := json.Marshal(nonNil(run.failed))
	warnings, _ := json.Marshal(nonNil(run.warnings))
	if _, err := conn.ExecContext(ctx, `
		UPDATE schema_migrations SET finished_at = NOW(), result = $2, executed = $3, failed = $4, warnings = $5 WHERE id = $1`,
		id, result, run.executed, failed, warnings); err != nil {
		log.Printf("[DB] schema_migrations: %v", err)
	}
	// One row per start: keep the recent ones, and those of a newer release
	// (newerSchema reads them).
	_, _ = conn.ExecContext(ctx, `DELETE FROM schema_migrations WHERE id <= $1 - 200 AND major <= $2`, id, major(version.Get().Version))
}

func nonNil(f []StatementFailure) []StatementFailure {
	if f == nil {
		return []StatementFailure{}
	}
	return f
}

// newerSchema answers the newest release that has migrated this database, if
// its major version is above this binary's: a major release may have changed
// what a column means, so an older binary would not fail, it would write the
// wrong thing. A build without a version (a developer's) is not held to it.
func newerSchema(ctx context.Context, conn *sql.Conn) string {
	mine := major(version.Get().Version)
	if mine == 0 || len(missingTables(ctx, conn, []string{"schema_migrations"})) > 0 {
		return ""
	}
	var v string
	err := conn.QueryRowContext(ctx,
		`SELECT version FROM schema_migrations WHERE major > $1 ORDER BY major DESC, id DESC LIMIT 1`, mine).Scan(&v)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		log.Printf("[DB] schema_migrations: %v", err)
	}
	return v
}

var reMajor = regexp.MustCompile(`^v?(\d+)\.\d+`)

func major(v string) int {
	m := reMajor.FindStringSubmatch(v)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// ── What is left for after start-up ───────────────────────────────────────

// inBackground leaves fn for after start-up. On a plain *sql.DB (tests) there
// is no afterwards: it runs now.
func inBackground(ctx context.Context, db Execer, name string, fn func(ctx context.Context, conn *sql.Conn, progress func(string)) error) error {
	switch x := db.(type) {
	case *migrator:
		x.run.jobs = append(x.run.jobs, BackgroundJob{Name: name, State: "waiting", run: fn})
		return nil
	case *sql.DB:
		conn, err := longSession(ctx, x)
		if err != nil {
			return err
		}
		defer discard(conn)
		return fn(ctx, conn, func(string) {})
	}
	return fmt.Errorf("inBackground: unexpected %T", db)
}

// buildUniqueIndexes builds the unique indexes holdIndexes kept back.
func buildUniqueIndexes(ctx context.Context, m *migrator) {
	r := m.run
	for i := range r.later {
		ix := r.later[i]
		if !ix.unique {
			r.jobs = append(r.jobs, BackgroundJob{Name: "index " + ix.name, State: "waiting",
				run: func(ctx context.Context, conn *sql.Conn, _ func(string)) error { return buildIndex(ctx, conn, &ix) }})
			continue
		}
		if r.lost != nil {
			return
		}
		r.onStatement("CREATE UNIQUE INDEX " + ix.name)
		err := r.withRetry(ctx, func() error { return buildIndex(ctx, r.conn, &ix) })
		r.executed++
		if err != nil {
			(&migrator{run: r, optional: ix.why}).fail("CREATE UNIQUE INDEX "+ix.name+" ON "+ix.table+ix.rest, err)
		}
	}
}

// startBackground does the jobs of a run one after the other, on one
// connection, on one server at a time, and repeats the ones that fail.
func startBackground(db *sql.DB, run *migrationRun) {
	if len(run.jobs) == 0 {
		return
	}
	schema.mu.Lock()
	defer schema.mu.Unlock()
next:
	for i := range run.jobs {
		for j := range schema.st.Background {
			if schema.st.Background[j].Name == run.jobs[i].Name {
				if schema.st.Background[j].State == "done" {
					schema.st.Background[j] = run.jobs[i]
				}
				continue next
			}
		}
		schema.st.Background = append(schema.st.Background, run.jobs[i])
	}
	if schema.worker == db {
		return
	}
	schema.worker = db // a service that reconnects comes here with a new one
	go func() {
		wait := time.Minute
		for !runBackground(db) {
			time.Sleep(wait)
			if closed(db) {
				break
			}
			wait = min(2*wait, time.Hour)
		}
		schema.mu.Lock()
		if schema.worker == db {
			schema.worker = nil
		}
		schema.mu.Unlock()
	}()
}

func closed(db *sql.DB) bool {
	err := db.PingContext(context.Background())
	return err != nil && strings.Contains(err.Error(), "database is closed")
}

// runBackground makes one pass over the jobs and reports whether all are done.
func runBackground(db *sql.DB) bool {
	ctx := context.Background()
	conn, err := longSession(ctx, db)
	if err != nil {
		return false
	}
	defer discard(conn)
	if schema.takeLock(ctx, conn, backgroundLock, "another OpenEdge service is finishing the upgrade in the background") != nil {
		return false
	}
	all := true
	for i := 0; i < len(Schema().Background); i++ {
		set := func(fn func(*BackgroundJob)) {
			schema.update(func(st *SchemaStatus) { fn(&st.Background[i]) })
		}
		var job BackgroundJob
		now := time.Now()
		set(func(j *BackgroundJob) {
			if j.State != "done" {
				j.State, j.StartedAt, j.Error = "running", &now, ""
			}
			job = *j
		})
		if job.State != "running" {
			continue
		}
		log.Printf("[DB] in the background: %s", job.Name)
		err := job.run(ctx, conn, func(detail string) { set(func(j *BackgroundJob) { j.Detail = detail }) })
		end := time.Now()
		set(func(j *BackgroundJob) {
			j.FinishedAt = &end
			if err != nil {
				j.State, j.Error = "failed", err.Error()
			} else {
				j.State = "done"
			}
		})
		if err != nil {
			all = false
			log.Printf("[DB] in the background: %s: failed, will be tried again: %v", job.Name, err)
			if connectionLost(err) {
				return false
			}
			continue
		}
		log.Printf("[DB] in the background: %s: done in %s", job.Name, end.Sub(now).Round(time.Millisecond))
	}
	return all
}
