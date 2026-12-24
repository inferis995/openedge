package backup

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"github.com/lib/pq"
)

// Conn is how to reach the PostgreSQL server, for this package's own
// connections and for the tools it runs.
type Conn struct {
	Host     string
	Port     int
	User     string
	Password string
	Database string
}

// maintenanceDB is where one stands to create, rename and drop databases.
const maintenanceDB = "postgres"

// appName is what pg_stat_activity says of this package's sessions.
const appName = "openedge-backup"

// open connects to a database of the server, outside the application's pool:
// no statement timeout (creating a hypertable's index takes what it takes) and
// one connection, so that session settings stay.
func (c Conn) open(db string) (*sql.DB, error) {
	dsn := fmt.Sprintf("host=%s port=%d user=%s password=%s dbname=%s sslmode=disable connect_timeout=10 application_name=%s",
		dsnValue(c.Host), c.Port, dsnValue(c.User), dsnValue(c.Password), dsnValue(db), appName)
	d, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, err
	}
	d.SetMaxOpenConns(1)
	return d, nil
}

func dsnValue(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

// inDatabase runs fn on a fresh connection to db and closes it.
func (c Conn) inDatabase(ctx context.Context, db string, fn func(*sql.DB) error) error {
	d, err := c.open(db)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	if err := d.PingContext(ctx); err != nil {
		return fmt.Errorf("connecting to %s: %w", db, err)
	}
	return fn(d)
}

func quoteIdent(s string) string { return pq.QuoteIdentifier(s) }

// command prepares one of PostgreSQL's tools against db.
func (c Conn) command(ctx context.Context, db, tool string, args ...string) *exec.Cmd {
	// #nosec G204 -- one of the PostgreSQL tools, with the arguments of this package; no shell.
	cmd := exec.CommandContext(ctx, tool, append([]string{"-h", c.Host, "-p", strconv.Itoa(c.Port), "-U", c.User, "-d", db, "-w"}, args...)...)
	cmd.Env = append(os.Environ(), "PGPASSWORD="+c.Password, "PGAPPNAME="+appName)
	return cmd
}

// lastWords keeps the end of what a tool wrote on its standard error: the
// reason it failed is there, whatever it said before.
type lastWords struct{ b []byte }

func (l *lastWords) Write(p []byte) (int, error) {
	l.b = append(l.b, p...)
	if n := len(l.b) - 4096; n > 0 {
		l.b = append(l.b[:0], l.b[n:]...)
	}
	return len(p), nil
}

// reason is the message to show: the error lines if there are any, without
// the password should a tool ever repeat it.
func (l *lastWords) reason(password string) string {
	var errs []string
	all := strings.TrimSpace(string(l.b))
	for _, line := range strings.Split(all, "\n") {
		if strings.Contains(line, "ERROR:") || strings.Contains(line, "FATAL:") || strings.Contains(line, "error:") {
			errs = append(errs, strings.TrimSpace(line))
		}
	}
	msg := all
	if len(errs) > 0 {
		msg = strings.Join(errs, "; ")
	}
	if password != "" {
		msg = strings.ReplaceAll(msg, password, "****")
	}
	if len(msg) > 1000 {
		msg = msg[len(msg)-1000:]
	}
	return msg
}

var psqlVersion = regexp.MustCompile(`(\d+)\.(\d+)`)

// restrictSupported says whether this psql knows \restrict, which makes it
// refuse its own commands (\! runs a program) inside a file being replayed.
func restrictSupported(ctx context.Context) bool {
	out, err := exec.CommandContext(ctx, "psql", "--version").Output()
	if err != nil {
		return false
	}
	m := psqlVersion.FindSubmatch(out)
	if m == nil {
		return false
	}
	major, _ := strconv.Atoi(string(m[1]))
	minor, _ := strconv.Atoi(string(m[2]))
	return major >= 18 || minor >= map[int]int{17: 6, 16: 10, 15: 14, 14: 19, 13: 22}[major] && major >= 13
}

var copyTag = regexp.MustCompile(`^COPY (\d+)$`)

// replay runs the SQL of an opened backup in db and stops at the first error.
// Then it compares, table by table, the rows of the file with those the server
// says it loaded, and returns their number.
func (c Conn) replay(ctx context.Context, db string, src io.Reader, f *sqlFilter) (info *Info, rows int64, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := c.command(ctx, db, "psql", "-X", "-v", "ON_ERROR_STOP=1", "-f", "-")
	// One backend, no parallel index builds, commits not waited for: the
	// plant goes on working on the same machine, and this database is worth
	// nothing until it is complete anyway.
	cmd.Env = append(cmd.Env, "PGOPTIONS=-c statement_timeout=0 -c synchronous_commit=off -c max_parallel_maintenance_workers=0")
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, 0, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, 0, err
	}
	var words lastWords
	cmd.Stderr = &words
	if err := cmd.Start(); err != nil {
		return nil, 0, fmt.Errorf("psql: %w", err)
	}
	counted := make(chan []int64, 1)
	go func() {
		var n []int64
		sc := bufio.NewScanner(out)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			if m := copyTag.FindSubmatch(bytes.TrimSpace(sc.Bytes())); m != nil {
				k, _ := strconv.ParseInt(string(m[1]), 10, 64)
				n = append(n, k)
			}
		}
		_, _ = io.Copy(io.Discard, out)
		counted <- n
	}()

	w := bufio.NewWriterSize(in, 256<<10)
	f.src, f.dst = bufio.NewReaderSize(src, 256<<10), w
	fence := ""
	f.refuseCommands = !restrictSupported(ctx)
	if !f.refuseCommands {
		b := make([]byte, 24)
		_, _ = rand.Read(b)
		fence = hex.EncodeToString(b)
		_, _ = fmt.Fprintf(w, "\\restrict %s\n", fence)
	}
	info, ferr := f.Run()
	if ferr == nil {
		if fence != "" {
			_, _ = fmt.Fprintf(w, "\\unrestrict %s\n", fence)
		}
		ferr = w.Flush()
	}
	if ferr != nil {
		// Closing the input would make psql end as if the file were over.
		// (When psql stopped by itself the write fails here, and its own
		// message below is the reason.)
		if errors.Is(ferr, io.ErrClosedPipe) || strings.Contains(ferr.Error(), "broken pipe") {
			ferr = nil
		} else {
			cancel()
		}
	}
	_ = in.Close()
	loaded := <-counted
	werr := cmd.Wait()
	if ferr != nil {
		return nil, 0, ferr
	}
	if werr != nil {
		return nil, 0, fmt.Errorf("the database refused the backup: %s", words.reason(c.Password))
	}
	if info == nil || len(loaded) != len(f.blocks) {
		return nil, 0, errors.New("psql stopped before the end of the file")
	}
	for i, b := range f.blocks {
		// A trigger of the extension merges the rows of this one into those a
		// new database has already.
		if b.rows != loaded[i] && b.table != "_timescaledb_catalog.metadata" {
			return nil, 0, fmt.Errorf("the backup carries %d rows of %s and the database loaded %d", b.rows, b.table, loaded[i])
		}
		rows += loaded[i]
	}
	return info, rows, nil
}

// serverFree is the space left on the disk of the database server, which is
// not necessarily the one the backups are on. PostgreSQL has no function for
// it: df runs beside it, as its superuser may ask. ok is false when it may
// not (a managed database).
func serverFree(ctx context.Context, d *sql.DB) (free int64, ok bool) {
	conn, err := d.Conn(ctx)
	if err != nil {
		return 0, false
	}
	defer func() { _ = conn.Close() }()
	if _, err = conn.ExecContext(ctx, `CREATE TEMP TABLE oe_df (line text)`); err != nil {
		return 0, false
	}
	defer func() { _, _ = conn.ExecContext(context.WithoutCancel(ctx), `DROP TABLE IF EXISTS oe_df`) }()
	// The working directory of a backend is the data directory.
	if _, err = conn.ExecContext(ctx, `COPY oe_df FROM PROGRAM 'df -Pk .'`); err != nil {
		return 0, false
	}
	rows, err := conn.QueryContext(ctx, `SELECT line FROM oe_df`)
	if err != nil {
		return 0, false
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var line string
		if rows.Scan(&line) != nil {
			return 0, false
		}
		f := strings.Fields(line)
		if len(f) < 6 {
			continue
		}
		if kb, err := strconv.ParseInt(f[3], 10, 64); err == nil {
			free, ok = kb*1024, true
		}
	}
	return free, ok && rows.Err() == nil
}
