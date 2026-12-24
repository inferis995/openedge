package db

import (
	"context"
	"database/sql"
	"log"
	"strings"
	"time"
)

// updateTimescale brings the timescaledb extension inside the database to the
// version of the server's image.
//
// The extension is created once, at the version of the day of the install. A
// newer image ships the older libraries too, so a database keeps working on the
// old version and nobody notices: the fixes of the new one never apply, and a
// backup taken there only restores where that old version still exists.
// scripts/update-onprem.sh does the same update; this is for who only runs
// `docker compose pull && docker compose up -d`.
//
// A failure is logged and is not fatal: the database works as it is, and the next
// start tries again.
func updateTimescale(connStr string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	installed, available, err := timescaleVersions(ctx, connStr)
	if err != nil {
		log.Printf("[DB] Warning: could not read the TimescaleDB version: %v", err)
		return
	}
	if installed == "" || installed == available {
		return
	}

	// The update must be the first statement of its connection: any other one
	// loads the old version's library, which then refuses to be replaced. And it
	// can take longer than the 30 s given to the application's queries. If another
	// service holds a table for more than a minute, this start goes on without.
	conn, err := sql.Open("postgres", strings.Replace(connStr,
		"-c statement_timeout=30000", "-c statement_timeout=0 -c lock_timeout=60000", 1))
	if err != nil {
		// #nosec G706 -- versions out of the catalog.
		log.Printf("[DB] Warning: TimescaleDB stays at %s: %v", installed, err)
		return
	}
	defer func() { _ = conn.Close() }()
	// #nosec G706 -- versions out of the catalog.
	log.Printf("[DB] Updating the TimescaleDB extension: %s -> %s", installed, available)
	if _, err := conn.ExecContext(ctx, `ALTER EXTENSION timescaledb UPDATE`); err != nil {
		// #nosec G706 -- versions out of the catalog.
		log.Printf("[DB] Warning: TimescaleDB stays at %s (the image has %s): %v. By hand: "+
			"docker compose exec postgres psql -X -U <user> -d <database> -c 'ALTER EXTENSION timescaledb UPDATE'",
			installed, available, err)
		return
	}
	// #nosec G706 -- versions out of the catalog.
	log.Printf("[DB] TimescaleDB is now %s", available)
}

// timescaleVersions reads the version in the database ("" when the extension is
// not there, or the server is a read-only standby, which gets the update from its
// primary) and the one of the image, on a connection of its own.
func timescaleVersions(ctx context.Context, connStr string) (installed, available string, err error) {
	conn, err := sql.Open("postgres", connStr)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = conn.Close() }()
	err = conn.QueryRowContext(ctx, `
		SELECT installed_version, default_version FROM pg_available_extensions
		WHERE name = 'timescaledb' AND installed_version IS NOT NULL AND NOT pg_is_in_recovery()`).
		Scan(&installed, &available)
	if err == sql.ErrNoRows {
		return "", "", nil
	}
	return installed, available, err
}
