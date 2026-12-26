package backup

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/cluster"
)

// notesOf reads a database a restore replaced: it is closed to connections.
func (r *rig) notesOf(t *testing.T, name string) string {
	t.Helper()
	ctx := context.Background()
	admin, err := r.e.Conn.open(maintenanceDB)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close() }()
	if _, err = admin.ExecContext(ctx, `ALTER DATABASE `+quoteIdent(name)+` ALLOW_CONNECTIONS true`); err != nil {
		t.Fatal(err)
	}
	var s string
	if err = r.e.Conn.inDatabase(ctx, name, func(d *sql.DB) error {
		return d.QueryRowContext(ctx, `SELECT string_agg(notes, ',') FROM users WHERE username = 'op'`).Scan(&s)
	}); err != nil {
		t.Fatal(err)
	}
	return s
}

// The wrong backup, then the right one: what was written after both is in the
// first database replaced, and only there.
func TestASecondRestoreKeepsTheFirstDatabase(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	file := r.wait(r.e.Backup(KindManual, "")).Filename
	r.exec(`UPDATE users SET notes = 'after the last backup' WHERE username = 'op'`)
	for i := 0; i < 2; i++ {
		if j := r.wait(r.e.Restore(Source{File: file}, "", "")); j.Status != StatusOK {
			t.Fatalf("%+v", j)
		}
		time.Sleep(time.Second) // another name
	}
	prev, err := r.e.PreviousDatabases(ctx)
	if err != nil || len(prev) != 2 || prev[0].SizeBytes == 0 || prev[1].SizeBytes == 0 {
		t.Fatalf("previous databases: %+v, %v", prev, err)
	}
	if got := r.notesOf(t, prev[1].Name); got != "after the last backup" {
		t.Errorf("the first database holds %q", got)
	}

	// They take space, and a restore that does not fit says so.
	r.exec(`UPDATE backup_catalog SET db_bytes = 1::bigint << 60`)
	j := r.wait(r.e.Restore(Source{File: file}, "", ""))
	if j.Report.FreeBytes == 0 {
		t.Log("the free space of this server is not readable")
	} else if j.Status != StatusFailed || !strings.Contains(j.Message, "2 databases of before earlier restores") {
		t.Errorf("%+v", j)
	}
	if err := r.e.DropPrevious(ctx, prev[0].Name); err != nil {
		t.Fatal(err)
	}
	if left, err := r.e.PreviousDatabases(ctx); err != nil || len(left) != 1 || left[0].Name != prev[1].Name {
		t.Errorf("left: %+v, %v", left, err)
	}
}

func TestRestoreScriptKeepsThePreviousDatabases(t *testing.T) {
	r := newRig(t)
	if !r.timescale {
		t.Skip("scripts/restore.sh needs TimescaleDB")
	}
	run := func(args ...string) {
		t.Helper()
		if cmd, out := r.script(t, "restore.sh", args...); cmd.Run() != nil {
			t.Fatalf("restore.sh %v:\n%s", args, out)
		}
		time.Sleep(time.Second) // another name
	}
	file := r.wait(r.e.Backup(KindManual, "")).Filename
	// A database set aside by a restore from the page has that restore under
	// way, as the dump has its own backup.
	r.exec(`UPDATE users SET notes = 'after the last backup' WHERE username = 'op'`)
	r.exec(`INSERT INTO backup_runs (kind, status, started_at) VALUES ('restore', 'running', NOW())`)
	run(file, "--yes")
	run(file, "--yes")
	const ended = `SELECT count(*) FROM backup_runs WHERE status = 'ok' AND finished_at IS NOT NULL`
	if n := r.count(ended); n != 1 {
		t.Error("the restored database takes its backup for an interrupted one")
	}
	prev, err := r.e.PreviousDatabases(context.Background())
	if err != nil || len(prev) != 2 {
		t.Fatalf("previous databases: %+v, %v", prev, err)
	}
	// Back to the first one, not to the last replaced.
	run("--undo", prev[1].Name, "--yes")
	if n := r.count(`SELECT count(*) FROM users WHERE notes = 'after the last backup'`); n != 1 {
		t.Error("the database put back is not the one asked for")
	}
	if n := r.count(ended); n != 2 {
		t.Error("the database put back takes the restore that replaced it for an interrupted one")
	}
	run("--drop-previous", prev[0].Name)
	left, err := r.e.PreviousDatabases(context.Background())
	if err != nil || len(left) != 1 || left[0].Name == prev[0].Name {
		t.Errorf("left: %+v, %v", left, err)
	}
	if cmd, out := r.script(t, "restore.sh", "--drop-previous", r.e.Conn.Database); cmd.Run() == nil {
		t.Errorf("deleting the live database: %s", out)
	}
	run("--drop-previous")
	if got := r.databases(); got != "" {
		t.Errorf("databases left: %q", got)
	}
}

// leftover makes a database as a restore that was interrupted leaves it.
func (r *rig) leftover(infix string, at time.Time) string {
	r.t.Helper()
	name := r.e.dbName(infix, at)
	r.exec(`CREATE DATABASE ` + quoteIdent(name) + ` TEMPLATE template0`)
	return strings.TrimPrefix(name, r.e.Conn.Database)
}

// What an interrupted restore left takes the space the next one needs: it goes
// before the space is measured, not after.
func TestLeftoversGoBeforeTheSpaceIsMeasured(t *testing.T) {
	r := newRig(t)
	file := r.wait(r.e.Backup(KindManual, "")).Filename
	r.exec(`UPDATE backup_catalog SET db_bytes = 1::bigint << 60`)
	r.leftover(restoreInfix, time.Now().Add(-time.Hour))
	r.leftover(testInfix, time.Now().Add(-time.Hour))
	j := r.wait(r.e.Restore(Source{File: file}, "", ""))
	if j.Report.FreeBytes == 0 {
		t.Skip("the free space of this server is not readable")
	}
	if j.Status != StatusFailed || !strings.Contains(j.Message, ErrNoSpace.Error()) {
		t.Fatalf("%+v", j)
	}
	if got := r.databases(); got != "" {
		t.Errorf("databases left: %q", got)
	}

	if !r.timescale {
		return
	}
	r.leftover(restoreInfix, time.Now().Add(-time.Hour))
	cmd, out := r.script(t, "restore.sh", file, "--yes")
	cmd.Env = append(cmd.Env, "FAKE_FREE_KB=1000")
	if cmd.Run() == nil || !strings.Contains(out.String(), "the restore needs about") {
		t.Fatalf("%s", out)
	}
	if got := r.databases(); got != "" {
		t.Errorf("databases left by scripts/restore.sh: %q", got)
	}
}

// A restore done by hand, or by a scripts/restore.sh of before the lock, works
// in a database with the same kind of name.
func TestLeftoversInUseStay(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.wait(r.e.Backup(KindManual, ""))
	used := r.leftover(restoreInfix, time.Now())
	r.leftover(restoreInfix, time.Now().Add(-time.Hour))
	somebody, err := r.e.Conn.open(r.e.Conn.Database + used)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = somebody.Close() }()
	for _, q := range []string{`SET application_name = 'psql'`, `CREATE TABLE half_loaded (x INT)`} {
		if _, err = somebody.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if j := r.wait(r.e.Test("")); j.Status != StatusOK {
		t.Fatalf("%+v", j)
	}
	if got := r.databases(); got != used {
		t.Errorf("databases left: %q, want %q", got, used)
	}
	if _, err = somebody.ExecContext(ctx, `INSERT INTO half_loaded VALUES (1)`); err != nil {
		t.Errorf("who was loading it: %v", err)
	}
}

// One at a time, whoever starts it.
func TestRestoreScriptAndEngineTakeTurns(t *testing.T) {
	r := newRig(t)
	if !r.timescale {
		t.Skip("scripts/restore.sh needs TimescaleDB")
	}
	file := r.wait(r.e.Backup(KindManual, "")).Filename
	cmd, out := r.script(t, "restore.sh", file, "--test")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	started := false
	for end := time.Now().Add(30 * time.Second); !started && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		started = strings.HasPrefix(r.databases(), restoreInfix)
	}
	if _, _, err := r.e.Test(""); !started || !errors.Is(err, ErrBusy) {
		t.Errorf("a restore test while scripts/restore.sh restores (it started: %v): %v", started, err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	admin, err := r.e.Conn.open(maintenanceDB)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close() }()
	// Its session ends a moment after the script.
	var waiting *exec.Cmd
	var waited *bytes.Buffer
	got := false
	for end := time.Now().Add(10 * time.Second); !got && time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		got, err = cluster.Exclusive(context.Background(), admin, r.e.lockName(), func(context.Context) {
			cmd, out := r.script(t, "restore.sh", file, "--test")
			cmd.Env = append(cmd.Env, "RESTORE_WAIT_SECONDS=6")
			if cmd.Run() == nil || !strings.Contains(out.String(), "right now") || !strings.Contains(out.String(), "has not ended") {
				t.Errorf("scripts/restore.sh while the engine works: %s", out)
			}
			waiting, waited = r.script(t, "restore.sh", file, "--test")
			if serr := waiting.Start(); serr != nil {
				t.Error(serr)
			}
			time.Sleep(3 * time.Second)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if !got {
		t.Fatal("scripts/restore.sh did not give the lock back")
	}
	if err := waiting.Wait(); err != nil {
		t.Errorf("scripts/restore.sh after the engine: %v\n%s", err, waited)
	}
}
