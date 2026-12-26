// Package dbtest gives a test a database with the whole schema of the
// product: the base one and every migration, as a new installation has it.
// Test code only.
package dbtest

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/migrations"
)

var (
	once     sync.Once
	template string
	failed   error
)

// timescale matches the statements a plain PostgreSQL does not have; the
// migrations do without them too.
var timescale = regexp.MustCompile(`(?i)timescaledb|create_hypertable|add_\w+_policy|tag_history_1[mhd]\b`)

// Open returns a connection to a database of the test's own, dropped at its
// end. The test is skipped without OPENEDGE_TEST_DSN.
func Open(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	once.Do(func() { template, failed = build(admin, u) })
	if failed != nil {
		t.Fatal(failed)
	}
	name := fmt.Sprintf("oe_test_%d", time.Now().UnixNano())
	if _, err = admin.ExecContext(t.Context(), `CREATE DATABASE `+name+` TEMPLATE `+template); err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	conn, err := sql.Open("postgres", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = conn.Close()
		_, _ = admin.ExecContext(context.Background(), `DROP DATABASE `+name+` WITH (FORCE)`)
	})
	return conn
}

// build makes the database the others are copies of, once for each version of
// the schema: its name is the process's, and what earlier runs left goes.
func build(admin *sql.DB, u *url.URL) (string, error) {
	ctx := context.Background()
	name := fmt.Sprintf("oe_template_%d", os.Getpid())
	rows, err := admin.QueryContext(ctx, `SELECT datname FROM pg_database d WHERE datname LIKE 'oe\_template\_%'
		AND NOT EXISTS (SELECT 1 FROM pg_stat_activity a WHERE a.datname = d.datname)`)
	if err != nil {
		return "", err
	}
	var old []string
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil && !alive(n) {
			old = append(old, n)
		}
	}
	_ = rows.Close()
	if err = rows.Err(); err != nil {
		return "", err
	}
	for _, n := range old {
		_, _ = admin.ExecContext(ctx, `DROP DATABASE IF EXISTS `+n)
	}
	if _, err = admin.ExecContext(ctx, `CREATE DATABASE `+name); err != nil {
		return "", err
	}
	port, _ := strconv.Atoi(u.Port())
	pass, _ := u.User.Password()
	cfg := db.Config{Host: u.Hostname(), Port: port, User: u.User.Username(), Password: pass, Database: name}
	base := cfg
	base.SkipMigrations = true
	conn, err := db.Connect(base)
	if err != nil {
		return "", err
	}
	err = seed(ctx, conn)
	_ = conn.Close()
	if err != nil {
		return "", err
	}
	if conn, err = db.Connect(cfg); err != nil {
		return "", err
	}
	defer func() { _ = conn.Close() }()
	if ok, why := db.SchemaUsable(); !ok {
		return "", fmt.Errorf("the schema is not complete: %s %+v", why, db.Schema().Failed)
	}
	return name, nil
}

func alive(template string) bool {
	_, err := os.Stat("/proc/" + strings.TrimPrefix(template, "oe_template_"))
	return err == nil
}

func seed(ctx context.Context, conn *sql.DB) error {
	names, err := fs.Glob(migrations.Files, "*.sql")
	if err != nil {
		return err
	}
	for _, n := range names {
		text, err := migrations.Files.ReadFile(n)
		if err != nil {
			return err
		}
		pending := ""
		for _, stmt := range regexp.MustCompile(`;[ \t]*\n`).Split(string(text), -1) {
			// A function's body has semicolons of its own.
			if stmt = pending + stmt; strings.Count(stmt, "$$")%2 == 1 {
				pending = stmt + ";\n"
				continue
			}
			pending = ""
			var body bytes.Buffer
			for _, line := range strings.Split(stmt, "\n") {
				if !strings.HasPrefix(strings.TrimSpace(line), "--") {
					body.WriteString(line + "\n")
				}
			}
			if s := strings.TrimSpace(body.String()); s != "" && !timescale.MatchString(s) {
				if _, err := conn.ExecContext(ctx, s); err != nil {
					return fmt.Errorf("%s: %w\n%s", n, err, s)
				}
			}
		}
	}
	return nil
}

// Empty is Open without the organization and the users an installation starts
// with: the first ones a test adds are number 1.
func Empty(t *testing.T) *sql.DB {
	t.Helper()
	conn := Open(t)
	if _, err := conn.ExecContext(t.Context(), `TRUNCATE organizations, users RESTART IDENTITY CASCADE`); err != nil {
		t.Fatal(err)
	}
	return conn
}
