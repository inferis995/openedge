package backup

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"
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
	r.exec(`UPDATE users SET notes = 'after the last backup' WHERE username = 'op'`)
	run(file, "--yes")
	run(file, "--yes")
	prev, err := r.e.PreviousDatabases(context.Background())
	if err != nil || len(prev) != 2 {
		t.Fatalf("previous databases: %+v, %v", prev, err)
	}
	// Back to the first one, not to the last replaced.
	run("--undo", prev[1].Name, "--yes")
	if n := r.count(`SELECT count(*) FROM users WHERE notes = 'after the last backup'`); n != 1 {
		t.Error("the database put back is not the one asked for")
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
