package selfcheck

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/compliancetest"
	"github.com/ralph/industrial-edge-middleware/internal/db"
)

func level(l Level) Levels { return func(string) Level { return l } }

func TestDiskThresholds(t *testing.T) {
	const gb = 1 << 30
	for _, c := range []struct {
		free uint64
		open Level
		want Level
	}{
		{16 * gb, OK, OK},
		{14 * gb, OK, Warning},
		{16 * gb, Warning, Warning}, // not over until there is some margin
		{18 * gb, Warning, OK},
		{4 * gb, OK, Critical},
		{6 * gb, Critical, Critical},
		{8 * gb, Critical, Warning},
	} {
		s := diskState("disk:/", "/", 100*gb, c.free, c.open)
		if s.Level != c.want {
			t.Errorf("%d%% free after %s: %s, want %s", c.free/gb, c.open, s.Level, c.want)
		}
		if (s.Level > OK) != (s.Message != "") {
			t.Errorf("%d%% free: message %q", c.free/gb, s.Message)
		}
	}
	if s := diskState("disk:/", "/", 100*gb, 4*gb, OK); s.Value != "4% (4.0 GB)" {
		t.Errorf("value %q", s.Value)
	}
}

func TestDisksOnTheSameDeviceAreOne(t *testing.T) {
	cfg := &Config{Disks: []string{"/", "/", "/no/such/path"}}
	if got := cfg.disks(context.Background(), level(OK)); len(got) > 1 {
		t.Fatalf("%+v", got)
	}
}

func TestBackupState(t *testing.T) {
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	ago := func(h int) time.Time { return now.Add(-time.Duration(h) * time.Hour) }
	day := 24 * time.Hour
	for name, c := range map[string]struct {
		enabled         bool
		interval        time.Duration
		last, installed time.Time
		want            Level
	}{
		"yesterday's":                    {true, day, ago(24), ago(9000), OK},
		"two days old":                   {true, day, ago(48), ago(9000), Warning},
		"two days old, one a week":       {true, 7 * day, ago(48), ago(9000), OK},
		"two weeks old, one a week":      {true, 7 * day, ago(14 * 24), ago(9000), Warning},
		"never, on a new server":         {true, day, time.Time{}, ago(5), OK},
		"never, on an old server":        {true, day, time.Time{}, ago(48), Warning},
		"off":                            {false, day, ago(1), ago(9000), Warning},
		"a schedule that cannot be read": {true, 0, ago(9000), ago(9000), OK},
	} {
		if s := backupState(c.enabled, c.interval, c.last, c.installed, now); s.Level != c.want {
			t.Errorf("%s: %s, want %s (%s)", name, s.Level, c.want, s.Message)
		}
	}
}

func TestScheduleInterval(t *testing.T) {
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	for expr, want := range map[string]time.Duration{
		"0 3 * * *":   24 * time.Hour,
		"0 */6 * * *": 6 * time.Hour,
		"0 3 * * 1-5": 72 * time.Hour,
		"0 3 * * 0":   7 * 24 * time.Hour,
		"nonsense":    0,
		"":            0,
	} {
		if got := scheduleInterval(expr, now); got != want {
			t.Errorf("%q: %s, want %s", expr, got, want)
		}
	}
}

func TestHistorianLoss(t *testing.T) {
	at := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	l := &lossCheck{}
	for i, c := range []struct {
		total float64
		after time.Duration
		want  Level
		value string
	}{
		{500, 0, OK, "0"}, // lost before core-api started: nobody knows when
		{500, time.Minute, OK, "0"},
		{507, 2 * time.Minute, Critical, "7"},
		{520, 3 * time.Minute, Critical, "20"},
		{520, 12 * time.Minute, Critical, "20"},
		{520, 14 * time.Minute, OK, "0"},
		{521, 30 * time.Minute, Critical, "1"},
		{0, 60 * time.Minute, OK, "0"}, // restarted
		{3, 61 * time.Minute, Critical, "3"},
		{2, 80 * time.Minute, Critical, "2"}, // restarted, and already losing
	} {
		if s := l.judge(c.total, at.Add(c.after)); s.Level != c.want || s.Value != c.value {
			t.Errorf("step %d: %s %q, want %s %q", i, s.Level, s.Value, c.want, c.value)
		}
	}
}

// core-api restarts while the historian is losing values: the problem that is
// open is not over at the first look.
func TestHistorianLossAcrossARestart(t *testing.T) {
	dropped := 500
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, "openedge_historian_rows_dropped_total{reason=\"spool_full\"} %d\n", dropped)
	}))
	defer srv.Close()
	for open, want := range map[Level]Level{Critical: Critical, OK: OK} {
		l := &lossCheck{url: srv.URL}
		if s := l.look(context.Background(), level(open))[0]; s.Level != want {
			t.Errorf("with a %s problem open: %s", open, s.Level)
		}
	}
}

func TestSumMetric(t *testing.T) {
	body := `# HELP openedge_historian_rows_dropped_total Rows.
# TYPE openedge_historian_rows_dropped_total counter
openedge_historian_rows_dropped_total{reason="queue_full"} 12
openedge_historian_rows_dropped_total{reason="a } b"} 1e+03
openedge_historian_rows_dropped_total{reason="rejected"} 7
openedge_historian_rows_dropped_total_created 99
openedge_historian_rows_written_total 5
`
	if got := sumMetric([]byte(body), "openedge_historian_rows_dropped_total", `reason="rejected"`); got != 1012 {
		t.Fatalf("%v", got)
	}
}

func TestHistorianHealth(t *testing.T) {
	code, body := 200, `{"status":"ok"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(code)
		_, _ = fmt.Fprint(w, body)
	}))
	cfg := &Config{HistorianURL: srv.URL}
	ctx := context.Background()
	look := func(l Level) State { return cfg.historian(ctx, level(l))[0] }

	if s := look(OK); s.Level != OK {
		t.Fatalf("healthy: %+v", s)
	}
	code, body = 503, `{"status":"unhealthy","reasons":["database: writes failing for 90s"]}`
	if s := look(OK); s.Level != Critical || !strings.Contains(s.Message, "writes failing for 90s") {
		t.Fatalf("unhealthy: %+v", s)
	}
	// The database is down: that is the news, not what follows from it.
	if s := look(Critical); s.Level != Unknown {
		t.Fatalf("with the database down: %+v", s)
	}
	cfg.Standby = func(context.Context) bool { return true }
	if s := look(OK); s.Level != Unknown {
		t.Fatalf("on the standby: %+v", s)
	}
	srv.Close()
	// Not answering at all is its own problem, whatever else is broken.
	if s := look(Critical); s.Level != Critical || s.Value != "connection refused" {
		t.Fatalf("stopped: %+v", s)
	}
}

func TestSkippedAndMissingChecks(t *testing.T) {
	names := func(cfg *Config) string {
		var out []string
		for _, c := range Checks(cfg) {
			out = append(out, c.Name)
		}
		return strings.Join(out, " ")
	}
	if got := names(&Config{}); got != "database disk backup clock" {
		t.Errorf("without broker, Redis and historian: %s", got)
	}
	all := &Config{Broker: func() bool { return true }, Redis: func() error { return nil }, HistorianURL: "http://x", Skip: []string{" Clock", "backup"}}
	if got := names(all); got != "database disk broker redis historian historian_loss" {
		t.Errorf("without clock and backup: %s", got)
	}
}

// Against Postgres: what is written is what is read back after a restart, by
// the same server only, and the backup schedule is the configured one.
func TestStoreAndBackupSettings(t *testing.T) {
	conn := compliancetest.Open(t, compliancetest.Options{})
	compliancetest.Exec(t, conn, `CREATE TABLE global_settings (key TEXT PRIMARY KEY, value TEXT)`,
		`INSERT INTO global_settings VALUES ('backup_enabled', 'false'), ('backup_schedule', '0 3 * * 0')`)
	ctx := context.Background()
	db.MigrateSelfcheck(ctx, conn)
	db.MigrateSelfcheck(ctx, conn)

	broken := errors.New("dial tcp 10.0.0.1:6379: connect: connection refused")
	cfg := &Config{DB: conn, Redis: func() error { return broken }, Skip: []string{"backup", "clock", "disk"}}
	s := &spy{}
	store := &DBStore{DB: conn, Node: "a"}
	w := New(Checks(cfg), store, s)
	for i := 0; i < 5; i++ {
		w.Scan(ctx, start.Add(time.Duration(i)*30*time.Second))
	}
	expect(t, s, "critical redis")

	other, err := (&DBStore{DB: conn, Node: "b"}).Open(ctx)
	if err != nil || len(other) != 0 {
		t.Fatalf("the other server sees %+v, %v", other, err)
	}
	again := &spy{}
	w = New(Checks(cfg), store, again)
	w.Scan(ctx, start.Add(time.Hour))
	broken = nil
	w.Scan(ctx, start.Add(2*time.Hour))
	w.Scan(ctx, start.Add(3*time.Hour))
	expect(t, again, "resolved redis")
	recent, err := store.Recent(ctx, 10)
	if err != nil || len(recent) != 1 || recent[0].Value != "connection refused" || recent[0].ResolvedAt == nil || !recent[0].StartedAt.Equal(start) {
		t.Fatalf("recent: %+v, %v", recent, err)
	}

	if got := cfg.backup(ctx, level(OK)); got[0].Level != Warning || !strings.Contains(got[0].Message, "disattivati") {
		t.Fatalf("backups off: %+v", got)
	}
	cfg.Standby = func(context.Context) bool { return true }
	if got := cfg.backup(ctx, level(OK)); len(got) != 0 {
		t.Fatalf("on the standby: %+v", got)
	}
}
