package backup

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/ralph/industrial-edge-middleware/internal/db"
)

// The tests of this file need a server (OPENEDGE_TEST_DSN, a superuser) and
// PostgreSQL's client tools of its version. They make databases of their own,
// named oe_bk_…, and drop them. On a plain PostgreSQL the history is an
// ordinary table; on TimescaleDB a hypertable with a compressed chunk and a
// continuous aggregate, as in a plant.

const testSchema = `
CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT);
CREATE TABLE users (id SERIAL PRIMARY KEY, username TEXT, notes TEXT);
CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT REFERENCES organizations(id), name TEXT);
CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT REFERENCES sites(id), name TEXT);
CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT REFERENCES areas(id), name TEXT);
CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT NOT NULL REFERENCES gateways(id), alias TEXT);
CREATE TABLE alarm_definitions (id SERIAL PRIMARY KEY, tag_id INT REFERENCES tags(id));
CREATE TABLE audit_logs (id SERIAL PRIMARY KEY, user_id INT, username TEXT, action TEXT, ip_address TEXT, user_agent TEXT, details JSONB, success BOOLEAN);
CREATE TABLE global_settings (key VARCHAR(50) PRIMARY KEY, value TEXT NOT NULL, description TEXT, updated_at TIMESTAMPTZ DEFAULT NOW());
CREATE TABLE backup_catalog (id SERIAL PRIMARY KEY, filename TEXT NOT NULL UNIQUE, size_bytes BIGINT NOT NULL DEFAULT 0, sha256 TEXT,
	encrypted BOOLEAN NOT NULL DEFAULT FALSE, schema_version TEXT, storage TEXT NOT NULL DEFAULT 'local', s3_key TEXT,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), deleted_at TIMESTAMPTZ);
CREATE TABLE backup_audit (id BIGSERIAL PRIMARY KEY, action TEXT NOT NULL, filename TEXT, user_email TEXT, ip_addr TEXT, details TEXT,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW());
CREATE TABLE tag_history (time TIMESTAMPTZ NOT NULL, tag_id INT, value DOUBLE PRECISION);
INSERT INTO organizations (name) VALUES ('Plant');
-- What a text column may hold must not be taken for a statement or an end.
INSERT INTO users (username, notes) VALUES ('admin', E'DROP DATABASE industrial_edge;\n\\connect postgres\n\\.\nCOPY x FROM stdin;'), ('op', NULL);
INSERT INTO sites (org_id, name) VALUES (1, 'S'); INSERT INTO areas (site_id, name) VALUES (1, 'A');
INSERT INTO gateways (area_id, name) VALUES (1, 'G');
INSERT INTO tags (gateway_id, alias) SELECT 1, 'tag ' || i FROM generate_series(1, 50) i;
INSERT INTO alarm_definitions (tag_id) SELECT id FROM tags WHERE id <= 5;`

const testHistory = `INSERT INTO tag_history SELECT NOW() - (m || ' minutes')::interval, 1 + m % 50, m FROM generate_series(0, 30000) m;`

type rig struct {
	t         *testing.T
	e         *Engine
	db        *sql.DB
	timescale bool
	notices   []string
}

func newRig(t *testing.T) *rig { return newRigAt(t, "") }

// newRigAt makes the database with an older TimescaleDB of the image.
func newRigAt(t *testing.T, extension string) *rig {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	c := Conn{Host: u.Hostname(), Port: 5432, User: u.User.Username(), Database: fmt.Sprintf("oe_bk_%d", time.Now().UnixNano())}
	c.Password, _ = u.User.Password()
	if p := u.Port(); p != "" {
		c.Port, _ = strconv.Atoi(p)
	}
	ctx := context.Background()
	admin, err := c.open(maintenanceDB)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	var version int
	r := &rig{t: t}
	if err = admin.QueryRowContext(ctx, `SELECT current_setting('server_version_num')::int / 10000,
		EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = 'timescaledb')`).Scan(&version, &r.timescale); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"pg_dump", "psql"} {
		out, verr := exec.CommandContext(ctx, tool, "--version").Output()
		if verr != nil {
			t.Skipf("%s is not installed", tool)
		}
		if m := psqlVersion.FindSubmatch(out); len(m) < 2 || string(m[1]) < strconv.Itoa(version) {
			t.Skipf("%s is older than the server: %s", tool, out)
		}
	}
	if _, err = admin.ExecContext(ctx, `CREATE DATABASE `+c.Database+` TEMPLATE template0`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		rows, qerr := admin.QueryContext(ctx, `SELECT datname FROM pg_database WHERE starts_with(datname, $1)`, c.Database)
		if qerr != nil {
			t.Error(qerr)
			return
		}
		var names []string
		for rows.Next() {
			var n string
			_ = rows.Scan(&n)
			names = append(names, n)
		}
		_ = rows.Close()
		for _, n := range names {
			if _, err = admin.ExecContext(ctx, `DROP DATABASE `+quoteIdent(n)+` WITH (FORCE)`); err != nil {
				t.Error(err)
			}
		}
	})
	if r.db, err = c.open(c.Database); err != nil {
		t.Fatal(err)
	}
	r.db.SetMaxOpenConns(5)
	t.Cleanup(func() { _ = r.db.Close() })
	if r.timescale {
		if extension != "" {
			extension = ` VERSION '` + extension + `'`
		}
		r.exec(`CREATE EXTENSION timescaledb` + extension)
	}
	r.exec(testSchema)
	if r.timescale {
		r.exec(`SELECT create_hypertable('tag_history', 'time', chunk_time_interval => INTERVAL '1 day')`)
	}
	r.exec(testHistory)
	if r.timescale {
		r.exec(`CREATE MATERIALIZED VIEW tag_history_1h WITH (timescaledb.continuous) AS
			SELECT time_bucket('1 hour', time) AS bucket, tag_id, avg(value) FROM tag_history GROUP BY 1, 2`)
		r.exec(`ALTER TABLE tag_history SET (timescaledb.compress, timescaledb.compress_segmentby = 'tag_id')`)
		r.exec(`SELECT compress_chunk(c) FROM show_chunks('tag_history', older_than => INTERVAL '10 days') c`)
		r.exec(`SELECT add_retention_policy('tag_history', INTERVAL '365 days')`)
	}
	db.MigrateBackup(ctx, r.db)
	r.exec(`INSERT INTO global_settings (key, value) VALUES ('backup_enabled', 'true'), ('backup_schedule', '0 3 * * *'), ('backup_retention_days', '30')`)
	r.e = &Engine{DB: r.db, Conn: c, Dir: t.TempDir(), Notify: func(sev, text string) { r.notices = append(r.notices, sev+": "+text) }}
	return r
}

func (r *rig) exec(q string) {
	r.t.Helper()
	if _, err := r.db.ExecContext(context.Background(), q); err != nil {
		r.t.Fatalf("%.80s: %v", q, err)
	}
}

func (r *rig) count(q string) int64 {
	r.t.Helper()
	var n int64
	var err error
	// The pool may still hold connections the swap ended.
	for i := 0; i < 10; i++ {
		if err = r.db.QueryRowContext(context.Background(), q).Scan(&n); err == nil {
			return n
		}
		time.Sleep(50 * time.Millisecond)
	}
	r.t.Fatalf("%s: %v", q, err)
	return 0
}

// wait lets an operation finish and gives its result.
func (r *rig) wait(_ *Job, done <-chan struct{}, err error) *Job {
	r.t.Helper()
	if err != nil {
		r.t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Minute):
		r.t.Fatal("still running after five minutes")
	}
	return r.e.Current()
}

func (r *rig) databases() string {
	r.t.Helper()
	rows, err := r.db.QueryContext(context.Background(), `SELECT datname FROM pg_database WHERE starts_with(datname, $1) ORDER BY 1`, r.e.Conn.Database)
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var n string
		_ = rows.Scan(&n)
		out = append(out, strings.TrimPrefix(n, r.e.Conn.Database))
	}
	return strings.TrimSpace(strings.Join(out, " "))
}

//nolint:gocyclo // one scenario against Postgres, step by step
func TestBackupAndRestore(t *testing.T) {
	r := newRig(t)
	j := r.wait(r.e.Backup(KindManual, "admin"))
	if j.Status != StatusOK || j.Filename == "" || j.SizeBytes == 0 {
		t.Fatalf("backup: %+v", j)
	}
	path := filepath.Join(r.e.Dir, j.Filename)
	sum, err := Checksum(path)
	if err != nil || sum != readChecksum(path) {
		t.Errorf("the sidecar does not have the checksum of the file (%v)", err)
	}
	list, err := r.e.List(context.Background())
	if err != nil || len(list) != 1 || list[0].Filename != j.Filename || list[0].SHA256 != sum || list[0].Rows == 0 {
		t.Fatalf("catalog: %+v, %v", list, err)
	}

	history := r.count(`SELECT count(*) FROM tag_history`)
	note := func() string {
		var s string
		if err = r.db.QueryRowContext(context.Background(), `SELECT notes FROM users WHERE username = 'admin'`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	was := note()

	// The disaster: the tags are gone and somebody made a new one.
	r.exec(`DELETE FROM alarm_definitions; DELETE FROM tags; INSERT INTO tags (gateway_id, alias) VALUES (1, 'after the backup')`)
	migrated := ""
	r.e.Migrate = func(_ context.Context, c Conn) error { migrated = c.Database; return nil }
	told := false
	r.e.Restored = func() { told = true }

	j = r.wait(r.e.Restore(Source{File: j.Filename}, "", "admin"))
	if j.Status != StatusOK {
		t.Fatalf("restore: %+v", j)
	}
	if n := r.count(`SELECT count(*) FROM tags`); n != 50 {
		t.Errorf("%d tags after the restore, want 50", n)
	}
	if n := r.count(`SELECT count(*) FROM tag_history`); n != history {
		t.Errorf("%d rows of history after the restore, want %d", n, history)
	}
	if note() != was {
		t.Errorf("a text came back different: %q", note())
	}
	if !strings.Contains(migrated, restoreInfix) || !told {
		t.Errorf("migrated %q before the swap, services told: %v", migrated, told)
	}
	// The dump holds the record of its own backup, still running.
	if last, lerr := r.e.lastRun(context.Background(), `kind = 'manual'`); lerr != nil || last == nil || last.Status != StatusOK || last.Filename != list[0].Filename {
		t.Errorf("after the restore the backup it came from is %+v (%v)", last, lerr)
	}
	if n := r.count(`SELECT count(*) FROM backup_runs WHERE kind = 'restore' AND status = 'ok' AND requested_by = 'admin'`); n != 1 {
		t.Error("the restore is not recorded in the restored database")
	}
	// The sequences go on from where they were.
	r.exec(`INSERT INTO tags (gateway_id, alias) VALUES (1, 'new')`)
	if r.timescale {
		if n := r.count(`SELECT count(*) FROM timescaledb_information.chunks WHERE hypertable_name = 'tag_history' AND is_compressed`); n == 0 {
			t.Error("no compressed chunk after the restore")
		}
		if n := r.count(`SELECT count(*) FROM tag_history_1h`); n == 0 {
			t.Error("the continuous aggregate is empty")
		}
		if n := r.count(`SELECT count(*) FROM timescaledb_information.jobs WHERE proc_name = 'policy_retention' AND scheduled`); n != 1 {
			t.Error("the retention policy did not come back")
		}
	}
	// The way back.
	prev, err := r.e.PreviousDatabases(context.Background())
	if err != nil || len(prev) != 1 || prev[0].Name != j.Report.Previous || prev[0].SizeBytes == 0 {
		t.Fatalf("previous databases: %+v, %v", prev, err)
	}
	if err := r.e.DropPrevious(context.Background(), r.e.Conn.Database); !errors.Is(err, ErrNoSuchPrevious) {
		t.Errorf("dropping the live database: %v", err)
	}
	if err := r.e.DropPrevious(context.Background(), prev[0].Name); err != nil {
		t.Error(err)
	}
	if got := r.databases(); got != "" {
		t.Errorf("databases left: %q", got)
	}
}

// A backup of last year, taken with the TimescaleDB of then, restored on the
// image of today: the extension is created at the backup's version and updated
// afterwards.
func TestRestoreFromAnOlderTimescale(t *testing.T) {
	first := newRig(t)
	if !first.timescale {
		t.Skip("this PostgreSQL has no TimescaleDB")
	}
	rows, err := first.db.QueryContext(context.Background(), `
		SELECT version FROM (
			SELECT DISTINCT ON (v[1], v[2]) version, v FROM (
				SELECT version, string_to_array(version, '.')::int[] v FROM pg_available_extension_versions
				WHERE name = 'timescaledb' AND version ~ '^2\.[0-9]+\.[0-9]+$') a
			ORDER BY v[1], v[2], v[3] DESC) b
		WHERE version <> (SELECT default_version FROM pg_available_extensions WHERE name = 'timescaledb') AND v[2] >= 15 ORDER BY v`)
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for rows.Next() {
		var v string
		_ = rows.Scan(&v)
		all = append(all, v)
	}
	_ = rows.Close()
	if len(all) == 0 {
		t.Skip("the image has one version only")
	}
	for _, v := range []string{all[0], all[len(all)/2], all[len(all)-1]} {
		t.Run(v, func(t *testing.T) {
			r := newRigAt(t, v)
			history := r.count(`SELECT count(*) FROM tag_history`)
			b := r.wait(r.e.Backup(KindManual, ""))
			if b.Status != StatusOK {
				t.Fatalf("%+v", b)
			}
			r.exec(`DELETE FROM alarm_definitions; DELETE FROM tags`)
			j := r.wait(r.e.Restore(Source{File: b.Filename}, "", ""))
			if j.Status != StatusOK || j.Report.Info.TimescaleVersion != v || j.Report.Upgraded == "" {
				t.Fatalf("%+v %+v", j, j.Report)
			}
			if n := r.count(`SELECT count(*) FROM tag_history`); n != history {
				t.Errorf("%d rows of history, want %d", n, history)
			}
			if n := r.count(`SELECT count(*) FROM tags`); n != 50 {
				t.Errorf("%d tags", n)
			}
			// It goes on living: a new value, a new chunk, the old ones
			// compressed.
			r.exec(`INSERT INTO tag_history VALUES (NOW() + INTERVAL '3 days', 1, 1)`)
			r.exec(`SELECT compress_chunk(c, if_not_compressed => true) FROM show_chunks('tag_history', older_than => INTERVAL '5 days') c`)
			r.exec(`CALL refresh_continuous_aggregate('tag_history_1h', NULL, NULL)`)
		})
	}
}

// What the application made until now: a zip whose dump begins by dropping the
// live database and connects to it by name. Taken here on a server where the
// jobs of TimescaleDB belonged to another role.
func TestRestoreAZipOfAnEarlierRelease(t *testing.T) {
	r := newRig(t)
	cmd := r.e.Conn.command(context.Background(), r.e.Conn.Database, "pg_dump", "-F", "p", "--create", "--clean", "--if-exists", "--no-owner", "--no-acl")
	dump, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(dump, []byte("DROP DATABASE IF EXISTS "+r.e.Conn.Database)) {
		t.Fatal("this is not the dump the test is about")
	}
	if r.timescale {
		was := bytes.Count(dump, []byte("\t"+r.e.Conn.User+"\t"))
		dump = bytes.ReplaceAll(dump, []byte("\t"+r.e.Conn.User+"\t"), []byte("\toe_nobody_has_this_role\t"))
		if was == 0 {
			t.Fatal("no job with an owner in the dump")
		}
	}
	name := "full-backup-20260101-030000.zip"
	f, err := os.Create(filepath.Join(r.e.Dir, name))
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	w, _ := z.Create("full_backup.sql")
	if _, err := w.Write(dump); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(z.Close(), f.Close()); err != nil {
		t.Fatal(err)
	}
	r.exec(`DELETE FROM alarm_definitions; DELETE FROM tags`)
	if j := r.wait(r.e.Restore(Source{File: name}, "", "")); j.Status != StatusOK {
		t.Fatalf("%+v", j)
	}
	if n := r.count(`SELECT count(*) FROM tags`); n != 50 {
		t.Errorf("%d tags", n)
	}
	if n := r.count(`SELECT count(*) FROM tag_history`); n != 30001 {
		t.Errorf("%d rows of history", n)
	}
	if r.timescale {
		if n := r.count(`SELECT count(*) FROM timescaledb_information.jobs WHERE owner::text = '` + r.e.Conn.User + `' AND proc_name = 'policy_retention'`); n == 0 {
			t.Error("the retention job did not find an owner")
		}
	}
	if got := r.databases(); !strings.HasPrefix(got, beforeInfix) || strings.Contains(got, " ") {
		t.Errorf("databases: %q", got)
	}
}

func TestDamagedFilesLeaveTheLiveDatabaseAlone(t *testing.T) {
	r := newRig(t)
	j := r.wait(r.e.Backup(KindManual, ""))
	good, err := os.ReadFile(filepath.Join(r.e.Dir, j.Filename))
	if err != nil {
		t.Fatal(err)
	}
	sql := gunzip(t, good)
	flipped := bytes.Clone(good)
	flipped[len(flipped)/2] ^= 0xff
	for name, c := range map[string]struct {
		file []byte
		want string
	}{
		"truncated":           {good[:len(good)/2], "damaged"},
		"a bit changed":       {flipped, "damaged"},
		"stopped dump":        {gz(t, sql[:len(sql)*3/4]), "incomplete"},
		"not a backup":        {[]byte("%PDF-1.7 the manual of the pump"), "not an OpenEdge backup"},
		"another database":    {gz(t, []byte("--\n-- PostgreSQL database dump\n--\nCREATE TABLE public.x ();\n-- PostgreSQL database dump complete\n")), "without the table"},
		"a row that is wrong": {gz(t, bytes.Replace(sql, []byte("\t1\ttag 7\n"), []byte("\tX\ttag 7\n"), 1)), "refused the backup"},
	} {
		t.Run(name, func(t *testing.T) {
			up := filepath.Join(r.e.Dir, ".upload.partial")
			if err := os.WriteFile(up, c.file, 0o600); err != nil {
				t.Fatal(err)
			}
			job, done, err := r.e.Restore(Source{Upload: up, Name: "mine.sql.gz"}, "", "")
			said := ""
			if err != nil {
				said = err.Error()
			} else if j := r.wait(job, done, nil); j.Status == StatusFailed && j.Filename == "mine.sql.gz" {
				said = j.Message
			}
			if !strings.Contains(said, c.want) {
				t.Fatalf("%q, want %q", said, c.want)
			}
			if n := r.count(`SELECT count(*) FROM tags`); n != 50 {
				t.Errorf("%d tags, want 50", n)
			}
			if got := r.databases(); got != "" {
				t.Errorf("databases left: %q", got)
			}
			if _, serr := os.Stat(up); err == nil && serr == nil {
				t.Error("the uploaded file is still there")
			}
		})
	}
}

func TestEncryptedBackup(t *testing.T) {
	r := newRig(t)
	// A clock that stands still: two backups in one second get two names.
	at := time.Now()
	r.e.Now = func() time.Time { return at }
	id, err := age.GenerateX25519Identity() //nolint:staticcheck // what age-keygen makes
	if err != nil {
		t.Fatal(err)
	}
	other, _ := age.GenerateX25519Identity() //nolint:staticcheck // what age-keygen makes
	r.exec(`INSERT INTO global_settings (key, value) VALUES ('backup_age_recipient', '` + id.Recipient().String() + `')
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`)
	j := r.wait(r.e.Backup(KindManual, ""))
	if j.Status != StatusOK || !strings.HasSuffix(j.Filename, ".sql.gz.age") {
		t.Fatalf("%+v", j)
	}
	b, _ := os.ReadFile(filepath.Join(r.e.Dir, j.Filename))
	if bytes.Contains(b, []byte("PostgreSQL")) || !bytes.HasPrefix(b, []byte("age-encryption.org/v1")) {
		t.Error("the file is not encrypted")
	}
	// This process made it, and can prove it restores.
	name := j.Filename
	if j = r.wait(r.e.Test("")); j.Status != StatusOK || j.Filename != name {
		t.Fatalf("test: %+v", j)
	}
	if n := r.count(`SELECT count(*) FROM backup_catalog WHERE tested_at IS NOT NULL AND filename = '` + name + `'`); n != 1 {
		t.Error("the catalog does not say that the file was tested")
	}
	for key, want := range map[string]error{"": ErrNeedsIdentity, other.String(): ErrWrongIdentity, "hunter2": ErrBadIdentity} {
		if _, _, err := r.e.Restore(Source{File: name}, key, ""); !errors.Is(err, want) {
			t.Errorf("restore with the key %q: %v", key, err)
		}
	}
	if j = r.wait(r.e.Restore(Source{File: name}, "# my key\n"+id.String()+"\n", "")); j.Status != StatusOK {
		t.Fatalf("restore: %+v", j)
	}
	// Another process has forgotten its key: it tests a backup of its own.
	r.e.verifyName = ""
	if j = r.wait(r.e.Test("")); j.Status != StatusOK || j.Filename == name {
		t.Fatalf("test after a restart: %+v", j)
	}
	if got := r.databases(); !strings.HasPrefix(got, beforeInfix) || strings.Contains(got, " ") {
		t.Errorf("databases left: %q", got)
	}
}

// The plant does not stop for a restore: twenty clients keep connecting,
// reading and writing while the databases change places.
func TestSwapWhileInUse(t *testing.T) {
	r := newRig(t)
	b := r.wait(r.e.Backup(KindManual, ""))
	stop := make(chan struct{})
	var wg sync.WaitGroup
	var after atomic.Int64
	var swapped atomic.Bool
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, err := r.e.Conn.open(r.e.Conn.Database)
			if err != nil {
				t.Error(err)
				return
			}
			defer func() { _ = d.Close() }()
			for {
				select {
				case <-stop:
					return
				default:
				}
				_, err := d.ExecContext(context.Background(), `INSERT INTO tag_history VALUES (NOW(), 1, 1)`)
				if err == nil && swapped.Load() {
					after.Add(1)
				}
				if err != nil {
					time.Sleep(5 * time.Millisecond)
				}
			}
		}()
	}
	j := r.wait(r.e.Restore(Source{File: b.Filename}, "", ""))
	swapped.Store(true)
	time.Sleep(time.Second)
	close(stop)
	wg.Wait()
	if j.Status != StatusOK {
		t.Fatalf("%+v", j)
	}
	if after.Load() == 0 {
		t.Error("no client came back after the restore")
	}
	t.Logf("%.2f s without the database, %d writes afterwards", j.Report.Downtime, after.Load())
	if n := r.count(`SELECT count(*) FROM tags`); n != 50 {
		t.Errorf("%d tags", n)
	}
}

func TestOneAtATime(t *testing.T) {
	r := newRig(t)
	other := &Engine{DB: r.db, Conn: r.e.Conn, Dir: r.e.Dir, Node: "b"}
	// A lock of the table keeps pg_dump waiting.
	tx, err := r.db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.ExecContext(context.Background(), `LOCK TABLE users IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	_, done, err := r.e.Backup(KindManual, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.e.Test(""); !errors.Is(err, ErrBusy) {
		t.Errorf("the same server: %v", err)
	}
	if _, _, err := other.Backup(KindManual, ""); !errors.Is(err, ErrBusy) {
		t.Errorf("the other server: %v", err)
	}
	_ = tx.Rollback()
	<-done
	if j := r.e.Current(); j.Status != StatusOK {
		t.Errorf("%+v", j)
	}
}

//nolint:gocyclo // one scenario against Postgres, step by step
func TestRetentionAndCatalog(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	touch := func(name string) {
		if err := os.WriteFile(filepath.Join(r.e.Dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().AddDate(0, 0, -40)
	oldName, zipName := FileName("industrial_edge", old, false), "full-backup-"+old.Format("20060102-150405")+".zip"
	hostName := "openedge_" + time.Now().AddDate(0, 0, -5).Format(stampLayout) + ".sql.gz"
	touch(oldName)
	touch(oldName + extChecksum)
	touch(zipName)
	touch(hostName)
	touch("notes.txt")

	// A failed backup deletes nothing.
	r.exec(`UPDATE global_settings SET value = 'not a key' WHERE key = 'backup_age_recipient'`)
	r.exec(`INSERT INTO global_settings (key, value) VALUES ('backup_age_recipient', 'not a key') ON CONFLICT (key) DO UPDATE SET value = 'not a key'`)
	if j := r.wait(r.e.Backup(KindScheduled, "")); j.Status != StatusFailed || !strings.Contains(j.Message, "encryption key") {
		t.Fatalf("%+v", j)
	}
	if _, err := os.Stat(filepath.Join(r.e.Dir, oldName)); err != nil {
		t.Error("a failed backup removed an old one")
	}
	r.exec(`UPDATE global_settings SET value = '' WHERE key = 'backup_age_recipient'`)

	j := r.wait(r.e.Backup(KindScheduled, ""))
	if j.Status != StatusOK {
		t.Fatalf("%+v", j)
	}
	entries, _ := os.ReadDir(r.e.Dir)
	got := map[string]bool{}
	for _, d := range entries {
		got[d.Name()] = true
	}
	if got[oldName] || got[oldName+extChecksum] || got[zipName] {
		t.Errorf("files past the retention are still there: %v", got)
	}
	if !got[hostName] || !got["notes.txt"] || !got[j.Filename] {
		t.Errorf("something was removed that should not: %v", got)
	}
	list, err := r.e.List(ctx)
	if err != nil || len(list) != 2 || list[0].Filename != j.Filename || list[1].Filename != hostName || list[1].Kind != "file" {
		t.Errorf("catalog: %+v, %v", list, err)
	}
	// Deleted by hand: the catalog follows, and the last one stays.
	if err := os.Remove(filepath.Join(r.e.Dir, hostName)); err != nil {
		t.Fatal(err)
	}
	if err := r.e.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if list, _ = r.e.List(ctx); len(list) != 1 {
		t.Errorf("catalog: %+v", list)
	}
	if err := r.e.Delete(ctx, j.Filename); !errors.Is(err, ErrLastBackup) {
		t.Errorf("deleting the last backup: %v", err)
	}
	for _, bad := range []string{"notes.txt", "../x.sql.gz", "/etc/passwd", ""} {
		if err := r.e.Delete(ctx, bad); !errors.Is(err, ErrBadName) {
			t.Errorf("Delete(%q): %v", bad, err)
		}
	}
}

// On a replica the databases change names under connections that stay open.
func TestFollowRestore(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	previous := r.e.dbName(beforeInfix, time.Now())
	admin, err := r.e.Conn.open(maintenanceDB)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close() }()
	if _, err = admin.ExecContext(ctx, `CREATE DATABASE `+quoteIdent(previous)+` TEMPLATE template0`); err != nil {
		t.Fatal(err)
	}
	service, err := r.e.Conn.open(previous)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = service.Close() }()
	var before, after int
	pid := func(d *sql.DB, to *int) {
		t.Helper()
		if err := d.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(to); err != nil {
			t.Fatal(err)
		}
	}
	live := 0
	pid(service, &before)
	pid(r.db, &live)
	told := 0
	r.e.Restored = func() { told++ }

	r.e.followRestore(ctx) // a single server: nothing of its business
	if told != 0 {
		t.Error("a server without a pair followed a restore")
	}
	r.e.Node = "b"
	r.e.followRestore(ctx)
	r.e.followRestore(ctx) // nobody there any more
	if told != 1 {
		t.Errorf("told %d times, want 1", told)
	}
	var alive int
	if err := admin.QueryRowContext(ctx, `SELECT count(*) FROM pg_stat_activity WHERE pid = $1`, before).Scan(&alive); err != nil || alive != 0 {
		t.Errorf("the connection to the previous database is still open (%v)", err)
	}
	if pid(r.db, &after); after != live {
		t.Error("a connection to the live database was closed")
	}
}
