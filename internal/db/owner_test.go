package db

import (
	"database/sql"
	"io/fs"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/version"
	"github.com/ralph/industrial-edge-middleware/migrations"
)

var timescaleOnly = regexp.MustCompile(`(?i)timescaledb|create_hypertable|add_compression_policy|` +
	`add_continuous_aggregate_policy|add_retention_policy|tag_history_1[mhd]\b`)

// baseSchemaIn creates in db what PostgreSQL creates from migrations/*.sql on a
// new installation, without the parts that need TimescaleDB.
func baseSchemaIn(t *testing.T, db *sql.DB) {
	t.Helper()
	files, err := fs.Glob(migrations.Files, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		text, err := migrations.Files.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, stmt := range splitSQL(string(text)) {
			if !timescaleOnly.MatchString(stmt) {
				mustExec(t, db, stmt)
			}
		}
	}
}

// The server that signs in as a role without rights on the tables but to read
// and write them, the way docs/modules/COMPLIANCE.md splits the two.
func TestAServerThatDoesNotOwnTheTables(t *testing.T) {
	owner, dsn := testDatabase(t)
	baseSchemaIn(t, owner)
	server := testRole(t, owner)
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())
	pass, _ := u.User.Password()
	was := version.Version
	version.Version = "4.0.0"
	t.Cleanup(func() {
		version.Version = was
		schema.mu.Lock()
		defer schema.mu.Unlock()
		if schema.owner != nil {
			_ = schema.owner.Close()
		}
		schema.owner, schema.server, schema.st = nil, "", SchemaStatus{State: SchemaUnmanaged}
	})
	// start is the service at its start; the state must be the one expected.
	start := func(migrationUser, password, state string) *sql.DB {
		t.Helper()
		t.Setenv("DB_MIGRATION_USER", migrationUser)
		t.Setenv("DB_MIGRATION_PASSWORD", password)
		db, err := Connect(Config{Host: u.Hostname(), Port: port, User: server, Password: "test", Database: strings.TrimPrefix(u.Path, "/")})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if st := Schema(); st.State != state {
			t.Fatalf("state %s, want %s: %s %+v", st.State, state, st.Reason, st.Failed)
		}
		return db
	}
	// says checks what /ready and the page of the state tell.
	says := func(reason, statement, detail string) {
		t.Helper()
		st := Schema()
		if !strings.Contains(st.Reason, reason) || len(st.Failed) == 0 || st.Failed[0].Statement != statement || !strings.Contains(st.Failed[0].Error, detail) {
			t.Fatalf("%q %+v", st.Reason, st.Failed)
		}
	}

	_ = start("", "", SchemaIncomplete).Close()
	says("the role that owns the tables has not completed the migrations of 4.0.0", "role "+server, "DB_MIGRATION_USER")

	_ = start("nobody_"+server, "wrong", SchemaIncomplete).Close()
	says("has not completed the migrations", "DB_MIGRATION_USER", "nobody_"+server)

	db := start(u.User.Username(), pass, SchemaReady)
	var seq int
	if err := db.QueryRowContext(t.Context(), `INSERT INTO audit_logs (action) VALUES ('login') RETURNING chain_seq`).Scan(&seq); err != nil || seq == 0 {
		t.Fatalf("audit record: seq %d: %v", seq, err)
	}
	for _, q := range []string{`UPDATE audit_logs SET action = 'other'`, `ALTER TABLE audit_logs DISABLE TRIGGER ALL`, `DROP TABLE tags`} {
		if _, err := db.ExecContext(t.Context(), q); pgCode(err) != "42501" {
			t.Errorf("%s: %v", q, err)
		}
	}
	_ = db.Close()

	// The owner's password is not needed until the next release.
	_ = start("", "", SchemaReady).Close()
	version.Version = "4.1.0"
	_ = start("", "", SchemaIncomplete).Close()
	says("has not completed the migrations of 4.1.0", "role "+server, u.User.Username())
	version.Version = "4.0.0"

	mustExec(t, owner, `CREATE TABLE added_later (id int)`)
	_ = start("", "", SchemaIncomplete).Close()
	says("no access to part of the tables", "role "+server, "added_later")
	db = start(u.User.Username(), pass, SchemaReady)
	mustExec(t, db, `INSERT INTO added_later VALUES (1)`)
}

// A backup on its way to the place of the database: whoever loaded it is the
// owner, and nobody else has rights on it.
func TestARestoredDatabaseIsOpenToTheServersRole(t *testing.T) {
	loaded, dsn := testDatabase(t)
	baseSchemaIn(t, loaded)
	server := testRole(t, loaded)
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())
	pass, _ := u.User.Password()
	t.Setenv("DB_MIGRATION_USER", u.User.Username())
	t.Setenv("DB_MIGRATION_PASSWORD", pass)
	cfg := Config{Host: u.Hostname(), Port: port, User: server, Password: "test", Database: strings.TrimPrefix(u.Path, "/"), SkipMigrations: true}
	if err = MigrateOther(cfg); err != nil {
		t.Fatal(err)
	}
	restored, err := Connect(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = restored.Close() }()
	mustExec(t, restored, `INSERT INTO organizations (name) VALUES ('Prova')`)
	if _, err = restored.ExecContext(t.Context(), `DROP TABLE tags`); pgCode(err) != "42501" {
		t.Errorf("the server's role owns the tables of a restored database: %v", err)
	}
}
