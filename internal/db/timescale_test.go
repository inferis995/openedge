package db

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/lib/pq"
)

// Against a real TimescaleDB image (OPENEDGE_TEST_DSN): a database created with an
// older version of the extension, as an installation has after its image moved.
func TestConnectUpdatesTheTimescaleExtension(t *testing.T) {
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	ctx := context.Background()

	var current, older sql.NullString
	if err = admin.QueryRowContext(ctx, `
		SELECT (SELECT default_version FROM pg_available_extensions WHERE name = 'timescaledb'),
		       (SELECT max(v.version) FROM pg_available_extension_versions v, pg_available_extensions e
		        WHERE v.name = 'timescaledb' AND e.name = 'timescaledb'
		          AND v.version ~ '^2\.3[0-9]\.[0-9]$' AND v.version < e.default_version)`).
		Scan(&current, &older); err != nil {
		t.Fatal(err)
	}
	if !older.Valid {
		t.Skip("this Postgres has no older TimescaleDB to update from")
	}

	const name = "openedge_test_timescale_update"
	for _, q := range []string{
		`DROP DATABASE IF EXISTS ` + name + ` WITH (FORCE)`,
		`CREATE DATABASE ` + name + ` TEMPLATE template0`,
	} {
		if _, err = admin.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _, _ = admin.ExecContext(ctx, `DROP DATABASE IF EXISTS `+name+` WITH (FORCE)`) })

	if strings.HasPrefix(dsn, "postgres") {
		if dsn, err = pq.ParseURL(dsn); err != nil { //nolint:staticcheck // Connect uses the key=value form
			t.Fatal(err)
		}
	}
	// The last value of a key wins.
	connStr := dsn + " dbname=" + name + " options='-c statement_timeout=30000'"
	setup, err := sql.Open("postgres", connStr)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		fmt.Sprintf(`CREATE EXTENSION timescaledb VERSION '%s'`, older.String),
		`CREATE TABLE h (time TIMESTAMPTZ NOT NULL, v INT)`,
		`SELECT create_hypertable('h', 'time')`,
		`INSERT INTO h VALUES (now(), 1)`,
	} {
		if _, err = setup.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	_ = setup.Close()

	updateTimescale(connStr)

	installed, available, err := timescaleVersions(ctx, connStr)
	if err != nil {
		t.Fatal(err)
	}
	if installed != current.String || available != current.String {
		t.Fatalf("the extension is at %s (image %s) after the update from %s, want %s", installed, available, older.String, current.String)
	}
	check, err := sql.Open("postgres", connStr)
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	var rows int
	if err := check.QueryRowContext(ctx, `SELECT count(*) FROM h`).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("the hypertable has %d rows after the update (%v), want 1", rows, err)
	}
	updateTimescale(connStr) // nothing to do
}
