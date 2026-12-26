package dbtest

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"testing"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/db"
)

// AsDriver returns a connection to conn's database with the login the drivers
// have on a plant, so that a driver's test finds out what the driver may not
// do.
func AsDriver(t *testing.T, conn *sql.DB) *sql.DB {
	t.Helper()
	cfg := driverLogin(t, conn)
	cfg.SkipMigrations = true
	own, err := db.Connect(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = own.Close() })
	return own
}

// DriverEnv is what driver-manager tells a driver of conn's database.
func DriverEnv(t *testing.T, conn *sql.DB) []string {
	t.Helper()
	cfg := driverLogin(t, conn)
	return []string{"DB_HOST=" + cfg.Host, fmt.Sprintf("DB_PORT=%d", cfg.Port), "DB_USER=" + cfg.User, "DB_PASSWORD=" + cfg.Password, "DB_NAME=" + cfg.Database}
}

// driverLogin makes the login, dropped at the end of the test.
func driverLogin(t *testing.T, conn *sql.DB) db.Config {
	t.Helper()
	u, err := url.Parse(os.Getenv("OPENEDGE_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())
	cfg := db.Config{Host: u.Hostname(), Port: port, User: u.User.Username()}
	cfg.Password, _ = u.User.Password()
	if err = conn.QueryRowContext(t.Context(), `SELECT current_database()`).Scan(&cfg.Database); err != nil {
		t.Fatal(err)
	}
	if cfg.User, cfg.Password, err = db.DriverLogin(t.Context(), conn, cfg); err != nil {
		t.Fatal(err)
	}
	role := pq.QuoteIdentifier(cfg.User)
	t.Cleanup(func() { _, _ = conn.ExecContext(context.Background(), `DROP OWNED BY `+role+`; DROP ROLE `+role) })
	return cfg
}
