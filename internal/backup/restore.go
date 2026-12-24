package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"regexp"
	"strings"
	"time"

	"filippo.io/age"
	"github.com/lib/pq"
)

// Phases of a restore, in order, as the page shows them.
const (
	PhaseCheckFile = "check_file"
	PhaseSpace     = "check_space"
	PhaseCreate    = "create"
	PhaseData      = "data"
	PhaseIndexes   = "indexes"
	PhaseMigrate   = "migrate"
	PhaseCheck     = "check"
	PhaseSwap      = "swap"
	PhaseCleanup   = "cleanup"
)

// Names of the databases a restore makes, next to the live one.
const (
	restoreInfix = "_restore_"
	testInfix    = "_restoretest_"
	beforeInfix  = "_before_restore_"
)

// spaceMargin is left free on the database's disk on top of the estimate:
// the write-ahead log of the load goes there too, and a PostgreSQL whose disk
// is full stops, the live database with it.
const spaceMargin = 512 << 20

// Report is what a restore, or a restore test, found.
type Report struct {
	Info       *Info            `json:"file"`
	Counts     map[string]int64 `json:"counts"`      // rows after the restore
	Loaded     int64            `json:"rows_loaded"` // as counted by the server
	Upgraded   string           `json:"timescaledb_now,omitempty"`
	Previous   string           `json:"previous_database,omitempty"`
	Seconds    float64          `json:"seconds"`
	Downtime   float64          `json:"downtime_seconds,omitempty"`
	NeedBytes  int64            `json:"space_needed_bytes"`
	FreeBytes  int64            `json:"space_free_bytes,omitempty"`
	Warnings   []string         `json:"warnings,omitempty"`
	RestoredDB string           `json:"-"`
}

// target is a restore to be carried out.
type target struct {
	path string
	ids  []age.Identity
	name string // the new database
	test bool   // to be dropped, never put live
	// databaseBytes is the size of the database the file came from, when the
	// catalog knows it.
	databaseBytes int64
	progress      func(phase string, percent int)
}

// ErrNoSpace is a restore the database's disk cannot hold.
var ErrNoSpace = errors.New("not enough disk space")

// load restores a backup into a new database and proves that it is good. The
// live database is only read. On error the new database is dropped.
//
//nolint:gocyclo // the steps of docs/deploy/BACKUP.md, one after the other
func (e *Engine) load(ctx context.Context, t *target) (rep *Report, err error) {
	start := e.now()
	report := t.progress
	if report == nil {
		report = func(string, int) {}
	}

	// 1. The file, to its last byte.
	report(PhaseCheckFile, 0)
	info, err := inspect(t.path, t.ids, nil, func(pct int) { report(PhaseCheckFile, pct) })
	if err != nil {
		return nil, err
	}
	info.DatabaseBytes = t.databaseBytes
	rep = &Report{Info: info}

	admin, err := e.Conn.open(maintenanceDB)
	if err != nil {
		return rep, err
	}
	defer func() { _ = admin.Close() }()

	// 2. What this server can take. What an interrupted restore left goes
	// first: it is the size of the database, and this one needs the room.
	report(PhaseSpace, 0)
	installed, err := e.checkServer(ctx, admin, info)
	if err != nil {
		return rep, err
	}
	if err = e.dropLeftovers(ctx, admin); err != nil {
		return rep, err
	}
	rep.NeedBytes = info.restoredBytes() + spaceMargin
	if free, ok := serverFree(ctx, admin); ok {
		rep.FreeBytes = free
		if free < rep.NeedBytes {
			return rep, fmt.Errorf("%w on the database server: the restore needs about %s and %s are free%s",
				ErrNoSpace, HumanBytes(uint64(rep.NeedBytes)), HumanBytes(uint64(free)), e.keptSpace(ctx, admin))
		}
	} else {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf(
			"the free space of the database server is not readable: the restore needs about %s", HumanBytes(uint64(rep.NeedBytes))))
	}

	// 3. A new, empty database.
	report(PhaseCreate, 0)
	if err = e.createLike(ctx, admin, t.name); err != nil {
		return rep, fmt.Errorf("creating the new database: %w", err)
	}
	defer func() {
		if err != nil {
			e.drop(context.WithoutCancel(ctx), admin, t.name)
		}
	}()
	if info.HasTimescale {
		err = e.Conn.inDatabase(ctx, t.name, func(d *sql.DB) error {
			// The version the dump was taken with: its catalog rows fit no
			// other. template0 has no extension, so nothing gets in the way.
			if _, xerr := d.ExecContext(ctx, fmt.Sprintf(`CREATE EXTENSION timescaledb VERSION %s`, pq.QuoteLiteral(info.TimescaleVersion))); xerr != nil {
				return xerr
			}
			_, xerr := d.ExecContext(ctx, `SELECT timescaledb_pre_restore()`)
			return xerr
		})
		if err != nil {
			return rep, fmt.Errorf("preparing TimescaleDB %s: %w", info.TimescaleVersion, err)
		}
	}

	// 4. The data.
	report(PhaseData, 0)
	o, err := openBackup(t.path, t.ids, nil)
	if err != nil {
		return rep, err
	}
	roles, err := roleNames(ctx, admin)
	if err != nil {
		_ = o.Close()
		return rep, err
	}
	f := newSQLFilter(nil, nil)
	f.roles, f.owner = roles, e.Conn.User
	f.OnIndexes = func() { report(PhaseIndexes, 0) }
	seen := &meter{r: o, total: info.RawBytes, on: func(pct int) {
		if !f.indexes {
			report(PhaseData, pct)
		}
	}}
	loadedInfo, loaded, err := e.Conn.replay(ctx, t.name, seen, f)
	_ = o.Close()
	if err != nil {
		return rep, err
	}
	rep.Loaded = loaded
	if loadedInfo.Dropped > 0 {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("%d permissions of users this database server does not have were left out", loadedInfo.Dropped))
	}

	if info.HasTimescale {
		if err = e.finishTimescale(ctx, t.name); err != nil {
			return rep, err
		}
		if installed != info.TimescaleVersion {
			// A session of its own: the update must be its first statement.
			err = e.Conn.inDatabase(ctx, t.name, func(d *sql.DB) error {
				_, xerr := d.ExecContext(ctx, `ALTER EXTENSION timescaledb UPDATE`)
				return xerr
			})
			if err != nil {
				return rep, fmt.Errorf("updating TimescaleDB from %s to %s: %w", info.TimescaleVersion, installed, err)
			}
			rep.Upgraded = installed
		}
	}

	// 5. Is it good?
	report(PhaseCheck, 0)
	if rep.Counts, err = e.checkRestored(ctx, t.name, info); err != nil {
		return rep, err
	}

	// 6. The schema of this release: the backup may be of an older one, and
	// the services that are running expect today's.
	if !t.test {
		if e.Migrate != nil {
			report(PhaseMigrate, 0)
			c := e.Conn
			c.Database = t.name
			if err = e.Migrate(ctx, c); err != nil {
				return rep, fmt.Errorf("bringing the restored database to this release: %w", err)
			}
		}
		if err = e.analyze(ctx, t.name); err != nil {
			return rep, err
		}
	}
	rep.RestoredDB = t.name
	rep.Seconds = e.now().Sub(start).Seconds()
	return rep, nil
}

// Inspect reads a backup from its first byte to its last and says what it is.
// A damaged, truncated or foreign file ends here, before anything is touched.
// identity is the age private key of an encrypted one.
func Inspect(path, identity string) (*Info, error) {
	ids, err := parseIdentity(identity)
	if err != nil {
		return nil, err
	}
	return inspect(path, ids, nil, nil)
}

// inspect reads the backup; tee sees the bytes of the file, onPct how far it
// is.
func inspect(path string, ids []age.Identity, tee io.Writer, onPct func(int)) (*Info, error) {
	if onPct != nil {
		if st, err := os.Stat(path); err == nil {
			m := &meter{total: st.Size(), on: onPct}
			if tee != nil {
				tee = io.MultiWriter(tee, m)
			} else {
				tee = m
			}
		}
	}
	o, err := openBackup(path, ids, tee)
	if err != nil {
		return nil, err
	}
	defer func() { _ = o.Close() }()
	info, err := newSQLFilter(o, nil).Run()
	if err != nil {
		// Garbage in the text may be a damaged file, and the checksum that
		// says so comes at its end.
		if _, derr := io.Copy(io.Discard, o); derr != nil {
			return nil, fmt.Errorf("the file is damaged: %w", derr)
		}
		return nil, err
	}
	info.Encrypted = o.Encrypted
	return info, checkContent(info)
}

// checkContent refuses a good dump of something else.
func checkContent(info *Info) error {
	for _, t := range []string{"organizations", "users", "gateways", "tags", "global_settings"} {
		if _, ok := info.Tables[t]; !ok {
			return fmt.Errorf("%w: it is a PostgreSQL dump without the table %q", ErrNotABackup, t)
		}
	}
	return nil
}

// checkServer says whether this server can restore the backup, and which
// TimescaleDB it installs by default.
func (e *Engine) checkServer(ctx context.Context, admin *sql.DB, info *Info) (string, error) {
	if !info.HasTimescale {
		return "", nil
	}
	var def sql.NullString
	var available bool
	err := admin.QueryRowContext(ctx, `
		SELECT (SELECT default_version FROM pg_available_extensions WHERE name = 'timescaledb'),
		       EXISTS (SELECT 1 FROM pg_available_extension_versions WHERE name = 'timescaledb' AND version = $1)`,
		info.TimescaleVersion).Scan(&def, &available)
	if err != nil {
		return "", err
	}
	if !def.Valid {
		return "", errors.New("the database server has no TimescaleDB: use the image of docker-compose.yml")
	}
	if !available {
		return "", fmt.Errorf("the backup was taken with TimescaleDB %s, which this database server does not include (it has %s). "+
			"Set the postgres image to one that includes it, for example timescale/timescaledb:%s-pg16, and restore again",
			info.TimescaleVersion, def.String, info.TimescaleVersion)
	}
	return def.String, nil
}

func roleNames(ctx context.Context, admin *sql.DB) (map[string]bool, error) {
	rows, err := admin.QueryContext(ctx, `SELECT rolname FROM pg_roles`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out[n] = true
	}
	return out, rows.Err()
}

// createLike creates an empty database with the live one's encoding, locale
// and own settings.
func (e *Engine) createLike(ctx context.Context, admin *sql.DB, name string) error {
	var enc, collate, ctype, provider string
	var config pq.StringArray
	err := admin.QueryRowContext(ctx, `
		SELECT pg_encoding_to_char(d.encoding), d.datcollate, d.datctype, d.datlocprovider::text,
		       COALESCE((SELECT setconfig FROM pg_db_role_setting WHERE setdatabase = d.oid AND setrole = 0), '{}')
		FROM pg_database d WHERE d.datname = $1`, e.Conn.Database).Scan(&enc, &collate, &ctype, &provider, &config)
	if err != nil {
		return err
	}
	q := fmt.Sprintf(`CREATE DATABASE %s TEMPLATE template0 ENCODING %s`, quoteIdent(name), pq.QuoteLiteral(enc))
	if provider == "c" {
		q += fmt.Sprintf(` LC_COLLATE %s LC_CTYPE %s`, pq.QuoteLiteral(collate), pq.QuoteLiteral(ctype))
	}
	if _, err := admin.ExecContext(ctx, q); err != nil {
		return err
	}
	for _, kv := range config {
		k, v, _ := strings.Cut(kv, "=")
		if k == "timescaledb.restoring" || !plainSetting.MatchString(k) {
			continue
		}
		if _, err := admin.ExecContext(ctx, fmt.Sprintf(`ALTER DATABASE %s SET %s = %s`, quoteIdent(name), k, pq.QuoteLiteral(v))); err != nil {
			log.Printf("[BACKUP] the setting %s of the database was not copied: %v", k, err)
		}
	}
	return nil
}

var plainSetting = regexp.MustCompile(`^[A-Za-z_][\w.]*$`)

// finishTimescale takes the new database out of restore mode, with its
// background jobs stopped: a retention or refresh job that starts by itself
// here would work against the checks and hold the database when it is renamed.
func (e *Engine) finishTimescale(ctx context.Context, name string) error {
	return e.Conn.inDatabase(ctx, name, func(d *sql.DB) error {
		if _, err := d.ExecContext(ctx, `SELECT timescaledb_post_restore()`); err != nil {
			return fmt.Errorf("finishing the restore of TimescaleDB: %w", err)
		}
		setWorkers(ctx, d, false)
		return nil
	})
}

// setWorkers stops or starts TimescaleDB's background jobs in the database d
// is connected to. The functions changed schema with the releases.
func setWorkers(ctx context.Context, d *sql.DB, on bool) {
	fn := "stop_background_workers"
	if on {
		fn = "start_background_workers"
	}
	var schema string
	if err := d.QueryRowContext(ctx, `SELECT n.nspname FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		WHERE p.proname = $1 AND n.nspname IN ('_timescaledb_functions', '_timescaledb_internal') ORDER BY 1 LIMIT 1`, fn).Scan(&schema); err != nil {
		return
	}
	// #nosec G202 -- one of two function names, in the schema the catalog gives.
	if _, err := d.ExecContext(ctx, `SELECT `+quoteIdent(schema)+`.`+quoteIdent(fn)+`()`); err != nil {
		log.Printf("[BACKUP] %s: %v", fn, err)
	}
}

// keyTables must come back with exactly the rows the backup carries.
var keyTables = []string{"organizations", "users", "sites", "areas", "gateways", "tags", "alarm_definitions"}

// checkRestored proves the restored database: the configuration row by row
// counted, the history a hypertable and readable. (That every row of the file
// was loaded is known already: the server counts them.)
func (e *Engine) checkRestored(ctx context.Context, name string, info *Info) (map[string]int64, error) {
	counts := map[string]int64{}
	err := e.Conn.inDatabase(ctx, name, func(d *sql.DB) error {
		for _, t := range keyTables {
			want, in := info.Tables[t]
			if !in {
				continue
			}
			var n int64
			// The names are the literals above.
			if err := d.QueryRowContext(ctx, `SELECT count(*) FROM public.`+t).Scan(&n); err != nil {
				return fmt.Errorf("the restored table %s cannot be read: %w", t, err)
			}
			if n != want {
				return fmt.Errorf("the restored table %s has %d rows, the backup %d", t, n, want)
			}
			counts[t] = n
		}
		if counts["users"] == 0 {
			return errors.New("the restored database has no users: nobody could log in")
		}
		if info.HasTimescale {
			var hyper int64
			var history bool
			if err := d.QueryRowContext(ctx, `SELECT count(*), COALESCE(bool_or(hypertable_name = 'tag_history'), false)
				FROM timescaledb_information.hypertables WHERE hypertable_schema = 'public'`).Scan(&hyper, &history); err != nil {
				return fmt.Errorf("reading the restored hypertables: %w", err)
			}
			if !history || hyper != info.Hypertables {
				return fmt.Errorf("the history did not come back as it was: %d hypertables of %d, tag_history among them: %v",
					hyper, info.Hypertables, history)
			}
			var chunks int64
			if err := d.QueryRowContext(ctx, `SELECT count(*) FROM timescaledb_information.chunks
				WHERE hypertable_schema = 'public' AND hypertable_name = 'tag_history'`).Scan(&chunks); err != nil {
				return fmt.Errorf("reading the restored chunks: %w", err)
			}
			counts["tag_history_chunks"] = chunks
		}
		if _, in := info.Tables["tag_history"]; !in {
			return nil
		}
		// The two ends of the history are read for real: an old chunk is a
		// compressed one.
		var oldest, newest sql.NullTime
		if err := d.QueryRowContext(ctx, `SELECT (SELECT time FROM tag_history WHERE value IS NOT NULL ORDER BY time LIMIT 1),
			(SELECT time FROM tag_history WHERE value IS NOT NULL ORDER BY time DESC LIMIT 1)`).Scan(&oldest, &newest); err != nil {
			return fmt.Errorf("reading the restored history: %w", err)
		}
		return nil
	})
	return counts, err
}

// analyze gives the planner its statistics: it knows nothing of a new
// database, and the first minutes after a restore would be spent in full
// scans. The configuration here; the history's chunks are autovacuum's.
func (e *Engine) analyze(ctx context.Context, name string) error {
	return e.Conn.inDatabase(ctx, name, func(d *sql.DB) error {
		rows, err := d.QueryContext(ctx, `SELECT format('%I.%I', schemaname, relname) FROM pg_stat_user_tables
			WHERE schemaname = 'public' AND relname NOT IN ('tag_history', 'alarm_events', 'system_events')`)
		if err != nil {
			return err
		}
		var tables []string
		for rows.Next() {
			var t string
			if err := rows.Scan(&t); err != nil {
				_ = rows.Close()
				return err
			}
			tables = append(tables, t)
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, t := range tables {
			if _, err := d.ExecContext(ctx, `ANALYZE `+t); err != nil {
				return fmt.Errorf("analyzing %s: %w", t, err)
			}
		}
		return nil
	})
}

// swap puts the restored database in the live one's place, whose name becomes
// prev. Everything happens in one transaction: until it commits the live
// database is where it was, whatever dies in the meantime, and there is no
// half way to come back from.
//
// A database can only be renamed while nobody is connected to it, and ten
// services keep reconnecting. The first rename holds an exclusive lock on the
// database, which makes every new connection wait; a second session ends the
// ones that are there. PostgreSQL allows five seconds for them to go.
func (e *Engine) swap(ctx context.Context, restored, prev string) (down time.Duration, err error) {
	live := e.Conn.Database
	// Our own connections and TimescaleDB's scheduler first, politely. The
	// scheduler of the old database is not to come back: its retention would
	// go on deleting from a copy kept to go back to.
	hadWorkers := e.Conn.inDatabase(ctx, live, func(d *sql.DB) error { setWorkers(ctx, d, false); return nil }) == nil
	defer func() {
		if err != nil && hadWorkers {
			_ = e.Conn.inDatabase(context.WithoutCancel(ctx), live, func(d *sql.DB) error { setWorkers(ctx, d, true); return nil })
		}
	}()

	admin, err := e.Conn.open(maintenanceDB)
	if err != nil {
		return 0, err
	}
	defer func() { _ = admin.Close() }()
	killer, err := e.Conn.open(maintenanceDB)
	if err != nil {
		return 0, err
	}
	defer func() { _ = killer.Close() }()

	// Past this point the outcome must be known: no cancellation half way.
	ctx = context.WithoutCancel(ctx)
	stop, done := make(chan struct{}), make(chan struct{})
	begin := e.now()
	go func() {
		defer close(done)
		for {
			if _, kerr := killer.ExecContext(ctx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname IN ($1, $2)`, live, restored); kerr != nil {
				log.Printf("[BACKUP] ending the connections to %s: %v", live, kerr)
			}
			select {
			case <-stop:
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
	}()
	defer func() { close(stop); <-done }()

	for attempt := 1; ; attempt++ {
		if err = renameBoth(ctx, admin, live, restored, prev); err == nil {
			return e.now().Sub(begin), nil
		}
		if attempt == 4 {
			return 0, fmt.Errorf("putting the restored database in place: %w (the live database is as it was)", err)
		}
		log.Printf("[BACKUP] putting the restored database in place, attempt %d: %v", attempt, err)
	}
}

func renameBoth(ctx context.Context, admin *sql.DB, live, restored, prev string) error {
	tx, err := admin.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range []string{
		`SET LOCAL lock_timeout = '10s'`,
		fmt.Sprintf(`ALTER DATABASE %s RENAME TO %s`, quoteIdent(live), quoteIdent(prev)),
		fmt.Sprintf(`ALTER DATABASE %s RENAME TO %s`, quoteIdent(restored), quoteIdent(live)),
		// Kept, not used: nothing connects to it by mistake, and TimescaleDB
		// runs no jobs in it.
		fmt.Sprintf(`ALTER DATABASE %s WITH ALLOW_CONNECTIONS false`, quoteIdent(prev)),
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Previous is a database a restore replaced.
type Previous struct {
	Name       string    `json:"name"`
	SizeBytes  int64     `json:"size_bytes"`
	ReplacedAt time.Time `json:"replaced_at"`
}

// PreviousDatabases lists the databases restores have replaced, the newest
// first.
func (e *Engine) PreviousDatabases(ctx context.Context) ([]Previous, error) {
	admin, err := e.Conn.open(maintenanceDB)
	if err != nil {
		return nil, err
	}
	defer func() { _ = admin.Close() }()
	return e.previous(ctx, admin)
}

func (e *Engine) previous(ctx context.Context, admin *sql.DB) ([]Previous, error) {
	names, err := databasesLike(ctx, admin, e.dbPrefix(beforeInfix))
	if err != nil {
		return nil, err
	}
	out := make([]Previous, 0, len(names))
	for i := len(names) - 1; i >= 0; i-- {
		p := Previous{Name: names[i]}
		_ = admin.QueryRowContext(ctx, `SELECT pg_database_size($1::text)`, p.Name).Scan(&p.SizeBytes)
		if at, err := time.ParseInLocation(stampLayout, strings.TrimPrefix(p.Name, e.dbPrefix(beforeInfix)), Location()); err == nil {
			p.ReplacedAt = at
		}
		out = append(out, p)
	}
	return out, nil
}

// keptSpace says what the databases of before earlier restores take: who has
// no room for a restore can delete those.
func (e *Engine) keptSpace(ctx context.Context, admin *sql.DB) string {
	olds, err := e.previous(ctx, admin)
	if err != nil || len(olds) == 0 {
		return ""
	}
	var n int64
	for _, p := range olds {
		n += p.SizeBytes
	}
	return fmt.Sprintf("; %d databases of before earlier restores take %s: delete those that are not needed any more", len(olds), HumanBytes(uint64(n)))
}

var stamp = regexp.MustCompile(`^\d{8}_\d{6}$`)

// databasesLike lists the databases named prefix followed by a date, in the
// order of the date. Nothing else is ever dropped by this package.
func databasesLike(ctx context.Context, admin *sql.DB, prefix string) ([]string, error) {
	rows, err := admin.QueryContext(ctx, `SELECT datname FROM pg_database WHERE starts_with(datname, $1) ORDER BY datname`, prefix)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		if stamp.MatchString(strings.TrimPrefix(n, prefix)) {
			out = append(out, n)
		}
	}
	return out, rows.Err()
}

// ErrNoSuchPrevious is a database that is not one a restore replaced.
var ErrNoSuchPrevious = errors.New("no such previous database")

// DropPrevious deletes one of the databases restores have replaced.
func (e *Engine) DropPrevious(ctx context.Context, name string) error {
	admin, err := e.Conn.open(maintenanceDB)
	if err != nil {
		return err
	}
	defer func() { _ = admin.Close() }()
	names, err := databasesLike(ctx, admin, e.dbPrefix(beforeInfix))
	if err != nil {
		return err
	}
	for _, n := range names {
		if n == name {
			_, err := admin.ExecContext(ctx, `DROP DATABASE `+quoteIdent(n)+` WITH (FORCE)`)
			return err
		}
	}
	return ErrNoSuchPrevious
}

// dropLeftovers removes what an interrupted restore or restore test left. The
// caller holds the lock, which scripts/restore.sh takes too: a session of ours
// in one of them is a dead one. Anybody else's is a person at work, or a
// restore.sh of before it took the lock.
func (e *Engine) dropLeftovers(ctx context.Context, admin *sql.DB) error {
	for _, infix := range []string{restoreInfix, testInfix} {
		names, err := databasesLike(ctx, admin, e.dbPrefix(infix))
		if err != nil {
			return err
		}
		for _, n := range names {
			var used bool
			if err := admin.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
				WHERE datname = $1 AND backend_type = 'client backend' AND application_name <> $2)`, n, appName).Scan(&used); err != nil {
				return err
			}
			if used {
				log.Printf("[BACKUP] %s looks left by an interrupted restore, but somebody is connected to it: not removed", n)
				continue
			}
			log.Printf("[BACKUP] removing %s, left by an interrupted restore", n)
			e.drop(ctx, admin, n)
		}
	}
	return nil
}

func (e *Engine) drop(ctx context.Context, admin *sql.DB, name string) {
	// TimescaleDB's scheduler may be connected: DROP waits for nobody.
	if _, err := admin.ExecContext(ctx, `DROP DATABASE IF EXISTS `+quoteIdent(name)+` WITH (FORCE)`); err != nil {
		log.Printf("[BACKUP] dropping %s: %v", name, err)
	}
}

// dbPrefix begins the name of a database next to the live one; a date
// follows, within PostgreSQL's 63 characters.
func (e *Engine) dbPrefix(infix string) string {
	base := e.Conn.Database
	if n := 63 - len(infix) - len(stampLayout); len(base) > n {
		base = base[:n]
	}
	return base + infix
}

func (e *Engine) dbName(infix string, t time.Time) string {
	return e.dbPrefix(infix) + t.Format(stampLayout)
}
