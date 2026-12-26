package db

import (
	"fmt"
	"os"
	"strings"
)

// The role that owns the tables, for a server that connects as another one,
// without the right to change them (docs/modules/COMPLIANCE.md). It is used for
// the migrations and the other things PostgreSQL leaves to the owner of a
// table (how long the history is kept), and for nothing else.
const (
	EnvMigrationUser     = "DB_MIGRATION_USER"
	EnvMigrationPassword = "DB_MIGRATION_PASSWORD" //nolint:gosec // G101: the name of a variable
)

// Config holds the PostgreSQL connection configuration
type Config struct {
	Host     string
	Port     int
	User     string
	Password string
	Database string

	// Pool bounds; zero means the defaults (25 open, 10 idle). The
	// DB_MAX_OPEN_CONNS and DB_MAX_IDLE_CONNS environment variables override
	// them either way.
	MaxOpenConns int
	MaxIdleConns int

	// SkipMigrations leaves the schema to the services that own it (core-api,
	// driver-manager). Set for drivers: one per gateway, so a site with a
	// hundred devices would otherwise run a hundred migration passes at once
	// on every restart.
	SkipMigrations bool
}

// ForDriver is the configuration a driver connects with. A driver writes a
// handful of values at a time, so it needs a couple of connections, not 25:
// Postgres admits a fixed number in total, and with one driver per device the
// default pool would exhaust it long before the machine ran out of anything
// else.
func ForDriver(cfg *Config) Config {
	c := *cfg
	c.MaxOpenConns = 2
	c.MaxIdleConns = 1
	c.SkipMigrations = true
	return c
}

// Owner is the configuration the tables' owner connects with: c itself, unless
// DB_MIGRATION_USER names another role.
func (c Config) Owner() Config { //nolint:gocritic // a copy is the result
	if user := os.Getenv(EnvMigrationUser); user != "" {
		c.User, c.Password = user, os.Getenv(EnvMigrationPassword)
	}
	return c
}

// dsn is the connection string.
//
// statement_timeout=30s: any query running longer than 30 seconds is
// automatically cancelled by PostgreSQL. This protects the connection pool
// from slow/hung queries without requiring context plumbing in every handler.
func (c *Config) dsn() string {
	quote := func(s string) string {
		return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
	}
	return fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=%s sslmode=disable options='-c statement_timeout=30000'",
		quote(c.Host), c.Port, quote(c.User), quote(c.Password), quote(c.Database))
}
