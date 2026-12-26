package backup

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/cluster"
)

// A backup that the power cut stopped half way did not succeed: said as the
// server comes back, and tried again.
func TestInterruptedBackupIsAFailedOne(t *testing.T) {
	r := newRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	began := time.Now().Add(-6 * time.Minute).Truncate(time.Second)
	if _, err := r.db.ExecContext(ctx, `INSERT INTO backup_runs (kind, status, started_at, finished_at) VALUES
		('scheduled', 'ok', $1::timestamptz - INTERVAL '1 day', $1::timestamptz - INTERVAL '1 day'), ('scheduled', 'running', $1, NULL),
		('restore', 'running', $1::timestamptz - INTERVAL '3 days', NULL)`, began); err != nil {
		t.Fatal(err)
	}
	r.exec(`UPDATE global_settings SET updated_at = NOW() - INTERVAL '7 days'`)
	r.leftover(testInfix, time.Now())
	notices := make(chan string, 10)
	r.e.Notify = func(sev, text string) { notices <- sev + ": " + text }

	// Not while another server is at work: that one is not interrupted.
	admin, err := r.e.Conn.open(maintenanceDB)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close() }()
	if _, err = cluster.Exclusive(ctx, admin, r.e.lockName(), func(ctx context.Context) {
		r.e.closeInterrupted(ctx)
		if n := r.count(`SELECT count(*) FROM backup_runs WHERE status = 'running'`); n != 2 {
			t.Errorf("with the lock elsewhere, %d still running, want 2", n)
		}
	}); err != nil {
		t.Fatal(err)
	}

	r.e.Start(ctx)
	if !r.eventually(30*time.Second, `SELECT count(*) = 1 FROM pg_database WHERE starts_with(datname, '`+r.e.Conn.Database+`')`) {
		t.Errorf("databases left: %q", r.databases())
	}
	o, err := r.e.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if o.LastBackup == nil || o.LastBackup.Status != StatusFailed || !strings.Contains(o.LastBackup.Message, "interrupted") {
		t.Errorf("last backup: %+v", o.LastBackup)
	}
	if want := began.Add(30 * time.Minute); o.NextRun == nil || o.NextRun.After(want) {
		t.Errorf("next backup at %v, want by %v", o.NextRun, want)
	}
	if o.LastRestore == nil || o.LastRestore.Status != StatusFailed {
		t.Errorf("last restore: %+v", o.LastRestore)
	}
	var said []string
	for len(notices) > 0 {
		said = append(said, <-notices)
	}
	if all := strings.Join(said, "\n"); len(said) != 2 || !strings.Contains(all, "critical: Backup automatico INTERROTTO") ||
		!strings.Contains(all, "critical: Ripristino INTERROTTO") {
		t.Errorf("notices: %q", said)
	}
}
