package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/lib/pq"
)

// Execer is what a migration step needs from the database. *sql.DB has it,
// and so does the migrator, which every step gets at start-up: the same
// statements, on one connection of its own, without the pool's
// statement_timeout, with the lock handling below, and with every failure
// recorded instead of only logged.
type Execer interface {
	Exec(query string, args ...any) (sql.Result, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error)
}

// Lock handling. An ALTER TABLE waiting for its lock makes everything that
// comes after it wait too, reads included, so a statement never waits long: it
// gives up, lets the queue drain, and tries again. A run spends at most
// lockBudget doing that (a pg_dump keeps its locks for as long as it runs);
// after that each statement gets one short try, and the run is repeated later.
var (
	lockTimeout  = 3 * time.Second
	lockBackoff  = time.Second
	lockBudget   = 2 * time.Minute
	bigTableSize = int64(64 << 20)
)

// StatementFailure is one statement of a run that did not go through.
type StatementFailure struct {
	Statement string `json:"statement"`
	Error     string `json:"error"`
	// Reason says why the failure does not stop the release; only on warnings.
	Reason string `json:"reason,omitempty"`
}

// migrationRun is one pass over the migrations.
type migrationRun struct {
	conn *sql.Conn
	// onStatement hears what is about to run, for the people waiting.
	onStatement func(string)

	cat        *catalog
	catCurrent bool
	lockWait   time.Duration

	executed, skipped int
	failed, warnings  []StatementFailure
	// later are the index builds that would have kept writers waiting.
	later []indexBuild
	jobs  []BackgroundJob
	// lost is set when the connection is gone: nothing after it can succeed.
	lost error
}

// migrator hands one migrationRun to the steps. Copies share the run.
type migrator struct {
	run *migrationRun
	// optional, when set, is why a failure here is only worth a warning.
	optional string
}

// optional marks the statements run through it as ones the release can do
// without, and says why. On a plain *sql.DB it changes nothing.
func optional(db Execer, why string) Execer {
	if m, ok := db.(*migrator); ok {
		return &migrator{run: m.run, optional: why}
	}
	return db
}

func (m *migrator) Exec(query string, args ...any) (sql.Result, error) {
	return m.ExecContext(context.Background(), query, args...)
}

func (m *migrator) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	r := m.run
	if r.lost != nil {
		return nil, r.lost
	}
	if len(args) == 0 {
		stmts := splitSQL(query)
		if r.present(ctx, stmts) {
			r.skipped++
			return driver.RowsAffected(0), nil
		}
		if rest, held := r.holdIndexes(ctx, stmts, m.optional); held {
			if len(rest) == 0 {
				return driver.RowsAffected(0), nil
			}
			query = strings.Join(rest, ";\n")
		}
	}
	if r.onStatement != nil {
		r.onStatement(query)
	}
	var res sql.Result
	err := r.withRetry(ctx, func() (err error) {
		res, err = r.conn.ExecContext(ctx, query, args...)
		return err
	})
	r.executed++
	r.catCurrent = false
	if reDrops.MatchString(query) {
		r.cat = nil
	}
	if err != nil {
		m.fail(query, err)
	}
	return res, err
}

func (m *migrator) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if m.run.lost != nil {
		return nil, m.run.lost
	}
	rows, err := m.run.conn.QueryContext(ctx, query, args...)
	if err != nil {
		m.fail(query, err)
	}
	return rows, err
}

func (m *migrator) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	row := m.run.conn.QueryRowContext(ctx, query, args...)
	if err := row.Err(); err != nil {
		m.fail(query, err)
	}
	return row
}

// BeginTx is for inTx: what fails inside a transaction is not seen here.
func (m *migrator) BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error) {
	if m.run.lost != nil {
		return nil, m.run.lost
	}
	return m.run.conn.BeginTx(ctx, opts)
}

// inTx runs fn in one transaction, committed when it returns nil. In a
// migration run it is repeated while a lock is in the way, and a failure is
// recorded under what.
func inTx(ctx context.Context, db Execer, what string, fn func(*sql.Tx) error) error {
	once := func() error {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		if err := fn(tx); err != nil {
			return err
		}
		return tx.Commit()
	}
	m, ok := db.(*migrator)
	if !ok {
		return once()
	}
	if m.run.lost != nil {
		return m.run.lost
	}
	if m.run.onStatement != nil {
		m.run.onStatement(what)
	}
	err := m.run.withRetry(ctx, once)
	m.run.executed++
	m.run.catCurrent = false
	if err != nil {
		m.fail(what, err)
	}
	return err
}

func (m *migrator) fail(statement string, err error) {
	r := m.run
	if r.lost != nil {
		return
	}
	if connectionLost(err) {
		r.lost = fmt.Errorf("the connection to the database was lost: %w", err)
		return
	}
	f := StatementFailure{Statement: shortSQL(statement), Error: err.Error(), Reason: m.optional}
	if f.Reason == "" && len(splitSQL(statement)) == 1 {
		if ix := parseIndex(statement); ix != nil && !ix.unique {
			f.Reason = "queries are slower without this index, nothing else"
		}
	}
	if isLockTimeout(err) {
		f.Error += r.oldestTransaction()
		f.Reason = m.optional // an index that lost a race for its lock is tried again like the rest
	}
	if f.Reason != "" {
		r.warnings = append(r.warnings, f)
		return
	}
	log.Printf("[DB] migration statement failed: %s: %s", f.Statement, f.Error)
	r.failed = append(r.failed, f)
}

// withRetry repeats do while the only thing wrong is a lock held by someone
// else, or another process creating the same object at the same moment.
func (r *migrationRun) withRetry(ctx context.Context, do func() error) error {
	wait := lockBackoff
	for raced := 0; ; {
		began := time.Now()
		err := do()
		switch {
		case err == nil:
			return nil
		case isLockTimeout(err):
			if r.lockWait >= lockBudget {
				return err
			}
			if r.lockWait == 0 {
				log.Printf("[DB] migrations are waiting for a lock%s", r.oldestTransaction())
			}
			r.sleep(ctx, wait)
			r.lockWait += time.Since(began)
			wait = min(2*wait, 10*time.Second)
			if r.lockWait >= lockBudget {
				log.Printf("[DB] migrations waited %s for locks; the statements still blocked are left for the next attempt",
					r.lockWait.Round(time.Second))
				_, _ = r.conn.ExecContext(ctx, fmt.Sprintf(`SET lock_timeout = %d`, min(lockTimeout, 300*time.Millisecond).Milliseconds()))
			}
		case raced < 3 && isCreationRace(err):
			raced++
			r.sleep(ctx, 200*time.Millisecond)
		default:
			return err
		}
		if ctx.Err() != nil {
			return err
		}
	}
}

func (r *migrationRun) sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// oldestTransaction names the session that has been in a transaction for the
// longest: nearly always the one whose lock is in the way.
func (r *migrationRun) oldestTransaction() string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var app, state string
	var pid int
	var age float64
	err := r.conn.QueryRowContext(ctx, `
		SELECT pid, COALESCE(NULLIF(application_name, ''), backend_type), COALESCE(state, ''),
		       EXTRACT(EPOCH FROM now() - xact_start)
		FROM pg_stat_activity
		WHERE datname = current_database() AND pid <> pg_backend_pid() AND xact_start IS NOT NULL
		ORDER BY xact_start LIMIT 1`).Scan(&pid, &app, &state, &age)
	if err != nil {
		return ""
	}
	return fmt.Sprintf(" (oldest open transaction: %s, pid %d, %s, for %s)",
		app, pid, state, (time.Duration(age) * time.Second).String())
}

func pgCode(err error) string {
	var pe *pq.Error
	if errors.As(err, &pe) {
		return string(pe.Code)
	}
	return ""
}

func isLockTimeout(err error) bool {
	c := pgCode(err)
	return c == "55P03" || c == "40P01" // lock_not_available, deadlock_detected
}

// isCreationRace: IF NOT EXISTS does not hold against another session creating
// the same thing at the same time (engine-historian creates tables too).
func isCreationRace(err error) bool {
	switch pgCode(err) {
	case "42P07", "42701", "42710", "42723": // duplicate table, column, object, function
		return true
	case "23505":
		return strings.Contains(err.Error(), "pg_")
	case "XX000":
		return strings.Contains(err.Error(), "tuple concurrently updated")
	}
	return false
}

func connectionLost(err error) bool {
	if errors.Is(err, driver.ErrBadConn) || errors.Is(err, sql.ErrConnDone) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && !errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	c := pgCode(err)
	return strings.HasPrefix(c, "57P") || strings.HasPrefix(c, "08")
}

// ── What is already there ─────────────────────────────────────────────────

// catalog is what the current schema holds. A statement whose whole effect is
// already in it is not sent: ALTER TABLE takes the strongest lock before it
// finds out that there is nothing to do, so a restart during a backup used to
// wait on every table, and fail on the ones the backup had already read.
//
// The catalog, and not a "this version already ran" mark, decides: a backup of
// an older release restored under a newer binary brings the older schema back
// but may leave the mark.
type catalog struct {
	columns     map[string]map[string]bool // table → column → NOT NULL
	indexes     map[string]bool            // name → valid
	constraints map[string]bool            // table.constraint
}

func (r *migrationRun) loadCatalog(ctx context.Context) *catalog {
	c := &catalog{columns: map[string]map[string]bool{}, indexes: map[string]bool{}, constraints: map[string]bool{}}
	rows, err := r.conn.QueryContext(ctx, `
		SELECT 'c', c.relname, a.attname, a.attnotnull
		FROM pg_class c JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
		WHERE c.relnamespace = current_schema()::regnamespace AND c.relkind IN ('r', 'p')
		UNION ALL
		SELECT 'i', c.relname, '', i.indisvalid AND i.indisready
		FROM pg_class c JOIN pg_index i ON i.indexrelid = c.oid
		WHERE c.relnamespace = current_schema()::regnamespace
		UNION ALL
		SELECT 'k', c.relname, k.conname, true
		FROM pg_constraint k JOIN pg_class c ON c.oid = k.conrelid
		WHERE c.relnamespace = current_schema()::regnamespace`)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var kind, rel, name string
		var flag bool
		if err := rows.Scan(&kind, &rel, &name, &flag); err != nil {
			return nil
		}
		switch kind {
		case "c":
			if c.columns[rel] == nil {
				c.columns[rel] = map[string]bool{}
			}
			c.columns[rel][name] = flag
		case "i":
			c.indexes[rel] = flag
		case "k":
			c.constraints[rel+"."+name] = true
		}
	}
	if rows.Err() != nil {
		return nil
	}
	return c
}

// present reports whether every one of stmts would find its work done.
func (r *migrationRun) present(ctx context.Context, stmts []string) bool {
	if len(stmts) == 0 {
		return true
	}
	for i := range stmts {
		does, ok := parseDDL(stmts[i])
		if !ok {
			return false
		}
		// What the catalog holds stays true while nothing is dropped (see
		// ExecContext); what it does not hold may have been created since.
		if r.cat == nil || (does.absence && !r.catCurrent) {
			if r.cat = r.loadCatalog(ctx); r.cat == nil {
				return false
			}
			r.catCurrent = true
		}
		if !does.done(r.cat) {
			return false
		}
	}
	return true
}

type ddl struct {
	// absence is set when the statement removes something.
	absence bool
	done    func(*catalog) bool
}

const ident = `"?([A-Za-z_][A-Za-z0-9_]*)"?`

var (
	reCreateTable = regexp.MustCompile(`(?is)^CREATE\s+TABLE\s+IF\s+NOT\s+EXISTS\s+(?:public\.)?` + ident + `\s*\(`)
	reCreateIndex = regexp.MustCompile(`(?is)^CREATE\s+(UNIQUE\s+)?INDEX\s+IF\s+NOT\s+EXISTS\s+` + ident + `\s+ON\s+(?:ONLY\s+)?(?:public\.)?` + ident + `(.*)$`)
	reDropIndex   = regexp.MustCompile(`(?is)^DROP\s+INDEX\s+IF\s+EXISTS\s+(?:public\.)?` + ident + `$`)
	reAlterTable  = regexp.MustCompile(`(?is)^ALTER\s+TABLE\s+(IF\s+EXISTS\s+)?(?:ONLY\s+)?(?:public\.)?` + ident + `\s+(.*)$`)
	reAddColumn   = regexp.MustCompile(`(?is)^ADD\s+COLUMN\s+IF\s+NOT\s+EXISTS\s+` + ident + `\s`)
	reDropColumn  = regexp.MustCompile(`(?is)^DROP\s+COLUMN\s+IF\s+EXISTS\s+` + ident + `(?:\s+CASCADE)?$`)
	reDropConstr  = regexp.MustCompile(`(?is)^DROP\s+CONSTRAINT\s+IF\s+EXISTS\s+` + ident + `$`)
	reDropNotNull = regexp.MustCompile(`(?is)^ALTER\s+(?:COLUMN\s+)?` + ident + `\s+DROP\s+NOT\s+NULL$`)
	reDrops       = regexp.MustCompile(`(?i)\b(DROP|RENAME|DO)\b`)
)

// parseDDL recognizes the idempotent statements the migrations are made of.
// Anything else is not ok, and simply runs.
func parseDDL(stmt string) (ddl, bool) {
	if m := reCreateTable.FindStringSubmatch(stmt); m != nil {
		t := strings.ToLower(m[1])
		return ddl{done: func(c *catalog) bool { return c.columns[t] != nil }}, true
	}
	if ix := parseIndex(stmt); ix != nil {
		return ddl{done: func(c *catalog) bool { return c.indexes[ix.name] }}, true
	}
	if m := reDropIndex.FindStringSubmatch(stmt); m != nil {
		i := strings.ToLower(m[1])
		return ddl{absence: true, done: func(c *catalog) bool { _, there := c.indexes[i]; return !there }}, true
	}
	m := reAlterTable.FindStringSubmatch(stmt)
	if m == nil {
		return ddl{}, false
	}
	table, ifExists := strings.ToLower(m[2]), m[1] != ""
	var parts []func(map[string]bool, *catalog) bool
	absence := ifExists
	for _, clause := range splitTopLevel(m[3], ',') {
		if a := reAddColumn.FindStringSubmatch(clause + " "); a != nil {
			col := strings.ToLower(a[1])
			parts = append(parts, func(cols map[string]bool, _ *catalog) bool { _, there := cols[col]; return there })
		} else if a := reDropColumn.FindStringSubmatch(clause); a != nil {
			col := strings.ToLower(a[1])
			absence = true
			parts = append(parts, func(cols map[string]bool, _ *catalog) bool { _, there := cols[col]; return !there })
		} else if a := reDropConstr.FindStringSubmatch(clause); a != nil {
			key := table + "." + strings.ToLower(a[1])
			absence = true
			parts = append(parts, func(_ map[string]bool, c *catalog) bool { return !c.constraints[key] })
		} else if a := reDropNotNull.FindStringSubmatch(clause); a != nil {
			col := strings.ToLower(a[1])
			absence = true
			parts = append(parts, func(cols map[string]bool, _ *catalog) bool {
				notNull, there := cols[col]
				return there && !notNull
			})
		} else {
			return ddl{}, false
		}
	}
	return ddl{absence: absence, done: func(c *catalog) bool {
		cols := c.columns[table]
		if cols == nil {
			return ifExists
		}
		for _, there := range parts {
			if !there(cols, c) {
				return false
			}
		}
		return true
	}}, true
}

// ── Indexes on large tables ───────────────────────────────────────────────

// indexBuild is one CREATE INDEX.
type indexBuild struct {
	name, table string
	unique      bool
	rest        string // from the column list on
	why         string // optional()'s reason, if any
}

func parseIndex(stmt string) *indexBuild {
	m := reCreateIndex.FindStringSubmatch(strings.TrimSpace(stmt))
	if m == nil {
		return nil
	}
	return &indexBuild{name: strings.ToLower(m[2]), table: strings.ToLower(m[3]), unique: m[1] != "", rest: m[4]}
}

// holdIndexes takes out of stmts the index builds that would block writers for
// long: a plain CREATE INDEX locks the table against writes until it is done,
// which on a year of history is minutes. They are built after start-up, without
// that lock (buildIndex). A unique index is what an ON CONFLICT relies on, so
// it is built before the release starts working, only without the lock.
func (r *migrationRun) holdIndexes(ctx context.Context, stmts []string, why string) (rest []string, held bool) {
	for _, stmt := range stmts {
		ix := parseIndex(stmt)
		if ix == nil || !r.mustHold(ctx, ix) {
			rest = append(rest, stmt)
			continue
		}
		held = true
		ix.why = why
		r.later = append(r.later, *ix)
	}
	return rest, held
}

func (r *migrationRun) mustHold(ctx context.Context, ix *indexBuild) bool {
	if r.cat == nil {
		if r.cat = r.loadCatalog(ctx); r.cat == nil {
			return false
		}
		r.catCurrent = true
	}
	valid, there := r.cat.indexes[ix.name]
	if valid {
		return false
	}
	if there {
		return true // left behind by an interrupted build, or being built right now
	}
	var size int64
	err := r.conn.QueryRowContext(ctx, `
		SELECT COALESCE(sum(pg_relation_size(rel)), 0) FROM (
			SELECT to_regclass($1)::oid AS rel
			UNION ALL SELECT inhrelid FROM pg_inherits WHERE inhparent = to_regclass($1)) t`,
		ix.table).Scan(&size)
	return err == nil && size >= bigTableSize
}

// buildIndex builds ix without keeping writers out: CONCURRENTLY, or chunk by
// chunk on a hypertable, which does not support CONCURRENTLY.
func buildIndex(ctx context.Context, conn *sql.Conn, ix *indexBuild) error {
	var valid sql.NullBool
	err := conn.QueryRowContext(ctx,
		`SELECT indisvalid AND indisready FROM pg_index WHERE indexrelid = to_regclass($1)`, ix.name).Scan(&valid)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if valid.Bool {
		return nil
	}
	hyper := isHypertable(connExecer{conn}, ix.table)
	if hyper && ix.unique {
		_, err = conn.ExecContext(ctx, "CREATE UNIQUE INDEX IF NOT EXISTS "+ix.name+" ON "+ix.table+ix.rest)
		return err
	}
	if valid.Valid { // an earlier build was interrupted
		// #nosec G202 -- an index of the list in this package.
		drop := "DROP INDEX CONCURRENTLY IF EXISTS " + ix.name
		if hyper {
			drop = "DROP INDEX IF EXISTS " + ix.name
		}
		if _, err = conn.ExecContext(ctx, drop); err != nil {
			return err
		}
	}
	unique := ""
	if ix.unique {
		unique = "UNIQUE "
	}
	// #nosec G202 -- an index of the list in this package.
	stmt := "CREATE " + unique + "INDEX CONCURRENTLY IF NOT EXISTS " + ix.name + " ON " + ix.table + ix.rest
	if hyper {
		cols, where := splitWhere(ix.rest)
		stmt = "CREATE INDEX IF NOT EXISTS " + ix.name + " ON " + ix.table + cols +
			" WITH (timescaledb.transaction_per_chunk) " + where
	}
	_, err = conn.ExecContext(ctx, stmt)
	return err
}

// connExecer lets a plain connection stand where an Execer is wanted.
type connExecer struct{ *sql.Conn }

func (c connExecer) Exec(query string, args ...any) (sql.Result, error) {
	return c.ExecContext(context.Background(), query, args...)
}

// ── Reading SQL ───────────────────────────────────────────────────────────

// splitSQL separates the statements of a script and drops its comments.
// Quoted text and dollar-quoted bodies are left alone.
func splitSQL(script string) []string { return splitOutside(script, ';', false) }

// splitTopLevel splits at sep outside quotes and parentheses.
func splitTopLevel(s string, sep byte) []string { return splitOutside(s, sep, true) }

//nolint:gocyclo // one case per kind of token
func splitOutside(s string, sep byte, parens bool) []string {
	var out []string
	var b strings.Builder
	flush := func() {
		if t := strings.TrimSpace(b.String()); t != "" {
			out = append(out, t)
		}
		b.Reset()
	}
	depth := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case strings.HasPrefix(s[i:], "--"):
			for i < len(s) && s[i] != '\n' {
				i++
			}
			b.WriteByte('\n')
		case strings.HasPrefix(s[i:], "/*"):
			end := strings.Index(s[i:], "*/")
			if end < 0 {
				i = len(s)
				break
			}
			i += end + 1
			b.WriteByte(' ')
		case c == '\'' || c == '"':
			j := i + 1
			for j < len(s) && s[j] != c {
				j++ // a doubled quote ends one literal and starts the next: same result
			}
			j = min(j, len(s)-1)
			b.WriteString(s[i : j+1])
			i = j
		case c == '$':
			tag := dollarTag(s[i:])
			if tag == "" {
				b.WriteByte(c)
				break
			}
			end := strings.Index(s[i+len(tag):], tag)
			if end < 0 {
				b.WriteString(s[i:])
				i = len(s)
				break
			}
			j := i + len(tag) + end + len(tag)
			b.WriteString(s[i:j])
			i = j - 1
		case parens && c == '(':
			depth++
			b.WriteByte(c)
		case parens && c == ')':
			depth--
			b.WriteByte(c)
		case c == sep && depth == 0:
			flush()
		default:
			b.WriteByte(c)
		}
	}
	flush()
	return out
}

var reDollarTag = regexp.MustCompile(`^\$([A-Za-z_][A-Za-z0-9_]*)?\$`)

func dollarTag(s string) string { return reDollarTag.FindString(s) }

// splitWhere separates an index's column list from its WHERE clause.
func splitWhere(rest string) (cols, where string) {
	depth := 0
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				if at := reWhere.FindStringIndex(rest[i+1:]); at != nil {
					return rest[:i+1+at[0]], rest[i+1+at[0]:]
				}
				return rest, ""
			}
		}
	}
	return rest, ""
}

var (
	reWhere = regexp.MustCompile(`(?i)\bWHERE\b`)
	reSpace = regexp.MustCompile(`\s+`)
)

// shortSQL is a statement cut to one readable line.
func shortSQL(s string) string {
	s = strings.TrimSpace(reSpace.ReplaceAllString(strings.Join(splitSQL(s), "; "), " "))
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300]) + "…"
	}
	return s
}
