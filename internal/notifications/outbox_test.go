package notifications

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/textproto"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/db"
)

// fakeChannel answers what fn says and keeps what it was given.
type fakeChannel struct {
	name string
	fn   func(ctx context.Context, n int) error
	mu   sync.Mutex
	got  []Event
}

func (f *fakeChannel) Name() string  { return f.name }
func (f *fakeChannel) Enabled() bool { return true }
func (f *fakeChannel) Send(ctx context.Context, e *Event) error {
	f.mu.Lock()
	f.got = append(f.got, *e)
	n := len(f.got)
	f.mu.Unlock()
	if f.fn == nil {
		return nil
	}
	return f.fn(ctx, n)
}

func (f *fakeChannel) events() []Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Event(nil), f.got...)
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never happened: %s", what)
}

func dispatcher(conn *sql.DB, ch ...Channel) *Dispatcher {
	return &Dispatcher{db: conn, rateLimit: newRateLimiter(1000, time.Minute), channels: ch, notifyOnCleared: true}
}

var deadRelay = func(ctx context.Context, _ int) error { <-ctx.Done(); return ctx.Err() }

func TestADeadChannelDoesNotDelayTheOthers(t *testing.T) {
	dead, ok := &fakeChannel{name: "email", fn: deadRelay}, &fakeChannel{name: "slack"}
	d := dispatcher(nil, dead, ok)
	started := time.Now()
	for i := 0; i < 5; i++ {
		d.Dispatch(Event{AlarmID: i + 1, DefinitionID: i + 1, Severity: "critical", Status: "ACTIVE"})
	}
	eventually(t, "slack hears of the five alarms", func() bool { return len(ok.events()) == 5 })
	if took := time.Since(started); took > 3*time.Second {
		t.Errorf("slack waited %s for the mail relay", took)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := d.Escalate(ctx, &Event{AlarmID: 9, Severity: "critical", Status: "ACTIVE", Channels: []string{"email", "slack", "teams"}})
	if len(ok.events()) != 6 {
		t.Error("an escalation did not reach slack because the relay before it is dead")
	}
	if err == nil || !strings.HasPrefix(err.Error(), "email: ") || strings.Contains(err.Error(), "slack") {
		t.Errorf("escalation error: %v", err)
	}
}

func TestTransientFailuresAreTriedAgain(t *testing.T) {
	f := &fakeChannel{name: "teams", fn: func(_ context.Context, n int) error {
		if n < 3 {
			return refused(503, "teams returned 503")
		}
		return nil
	}}
	d := dispatcher(nil, f)
	d.retryAfter = 50 * time.Millisecond
	d.Dispatch(Event{AlarmID: 1, Severity: "critical", Status: "ACTIVE"})
	eventually(t, "third attempt", func() bool { return len(f.events()) == 3 })

	no := &fakeChannel{name: "slack", fn: func(context.Context, int) error { return refused(404, "slack returned 404") }}
	d = dispatcher(nil, no)
	d.retryAfter = 50 * time.Millisecond
	d.Dispatch(Event{AlarmID: 1, Severity: "critical", Status: "ACTIVE"})
	time.Sleep(400 * time.Millisecond)
	if n := len(no.events()); n != 1 {
		t.Errorf("a refusal was tried %d times", n)
	}
}

func TestTransient(t *testing.T) {
	for _, c := range []struct {
		err  error
		want bool
	}{
		{errors.New("connection reset"), true},
		{context.DeadlineExceeded, true},
		{refused(500, "x"), true}, {refused(429, "x"), true}, {refused(408, "x"), true},
		{refused(400, "x"), false}, {refused(401, "x"), false}, {refused(404, "x"), false},
		{fmt.Errorf("smtp auth: %w", &textproto.Error{Code: 535}), false},
		{&textproto.Error{Code: 421}, true}, {&textproto.Error{Code: 550}, false},
		{ErrSMTPNotConfigured, false},
	} {
		if got := transient(c.err); got != c.want {
			t.Errorf("transient(%v) = %v", c.err, got)
		}
	}
}

// Telegram's address holds the bot's token, a webhook's address is its key.
func TestErrorsDoNotCarryTheAddress(t *testing.T) {
	err := withoutURL(&url.Error{Op: "Post", URL: "https://hooks.example.com/services/SECRET", Err: errors.New("no route to host")})
	if strings.Contains(err.Error(), "SECRET") || !strings.Contains(err.Error(), "no route to host") {
		t.Errorf("%v", err)
	}
}

func TestRateLimitIsPerOrganizationAndCriticalOnesHaveTheirOwn(t *testing.T) {
	f := &fakeChannel{name: "slack"}
	d := dispatcher(nil, f)
	d.rateLimit.setMax(2)
	for i := 0; i < 10; i++ {
		d.Dispatch(Event{AlarmID: i, DefinitionID: i + 1, Severity: "warning", Status: "ACTIVE", OrgID: 1})
	}
	d.Dispatch(Event{AlarmID: 100, DefinitionID: 100, Severity: "critical", Status: "ACTIVE", OrgID: 1})
	d.Dispatch(Event{AlarmID: 200, DefinitionID: 200, Severity: "warning", Status: "ACTIVE", OrgID: 2})
	eventually(t, "two warnings, the critical one and the other organization's", func() bool { return len(f.events()) == 4 })
}

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("notif_test_%d", time.Now().UnixNano())
	if _, err = admin.ExecContext(context.Background(), `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(context.Background(), `DROP SCHEMA `+schema+` CASCADE`)
		_ = admin.Close()
	})
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	conn, err := sql.Open("postgres", dsn+sep+"search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	for _, q := range []string{
		`CREATE TABLE global_settings (key TEXT PRIMARY KEY, value TEXT)`,
		`CREATE TABLE alarm_events (id SERIAL PRIMARY KEY, status TEXT)`,
		`INSERT INTO alarm_events (status) VALUES ('ACTIVE')`,
	} {
		if _, err := conn.ExecContext(context.Background(), q); err != nil {
			t.Fatal(err)
		}
	}
	db.MigrateNotifications(context.Background(), conn)
	db.MigrateNotifications(context.Background(), conn) // again, as at every start
	return conn
}

// What was queued when the process stopped is delivered by the next one, in
// order; what an upgrade finds in alarm_events is not notified again.
func TestTheQueueSurvivesARestart(t *testing.T) {
	conn := testDB(t)
	var attended bool
	if err := conn.QueryRowContext(context.Background(), `SELECT attended_at IS NOT NULL FROM alarm_events WHERE id = 1`).Scan(&attended); err != nil || !attended {
		t.Errorf("an alarm from before the upgrade counts as not notified: %v %v", attended, err)
	}
	if err := conn.QueryRowContext(context.Background(), `INSERT INTO alarm_events (status) VALUES ('ACTIVE') RETURNING attended_at IS NOT NULL`).Scan(&attended); err != nil || attended {
		t.Errorf("a new alarm counts as notified: %v %v", attended, err)
	}

	stopped := dispatcher(conn) // stores and never delivers
	for _, st := range []string{"ACTIVE", "CLEARED"} {
		kept, err := stopped.persist(&Event{AlarmID: 7, DefinitionID: 70, Severity: "critical", Status: st, OrgID: 3}, []string{"slack"}, 0, 0)
		if err != nil || !kept["slack"] {
			t.Fatal(kept, err)
		}
	}
	f := &fakeChannel{name: "slack"}
	next := dispatcher(conn, f)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go next.watchOutbox(ctx)
	eventually(t, "the two notifications", func() bool { return len(f.events()) == 2 })
	if got := f.events(); got[0].Status != "ACTIVE" || got[1].Status != "CLEARED" || got[0].OrgID != 3 {
		t.Errorf("delivered: %+v", got)
	}
	eventually(t, "the rows are done", func() bool {
		var n int
		return conn.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM notification_outbox WHERE status = 'sent' AND attempts = 1`).Scan(&n) == nil && n == 2
	})
	st, err := next.Status(ctx)
	if err != nil || len(st) != 1 || st[0].Pending != 0 || st[0].Sent24h != 2 || st[0].LastSent == nil {
		t.Errorf("status: %+v %v", st, err)
	}
}

// Two servers on one database deliver each notification once.
func TestTwoServersDeliverOnce(t *testing.T) {
	conn := testDB(t)
	a, b := &fakeChannel{name: "slack"}, &fakeChannel{name: "slack"}
	da, db2 := dispatcher(conn, a), dispatcher(conn, b)
	for i := 1; i <= 40; i++ {
		if _, err := da.persist(&Event{AlarmID: i, DefinitionID: i, Severity: "critical", Status: "ACTIVE"}, []string{"slack"}, 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	da.kick("slack")
	db2.kick("slack")
	eventually(t, "forty deliveries", func() bool { return len(a.events())+len(b.events()) >= 40 })
	time.Sleep(200 * time.Millisecond)
	if n := len(a.events()) + len(b.events()); n != 40 {
		t.Errorf("%d deliveries of 40", n)
	}
}

func TestARetryIsVisible(t *testing.T) {
	conn := testDB(t)
	f := &fakeChannel{name: "teams", fn: func(context.Context, int) error { return refused(503, "teams returned 503") }}
	d := dispatcher(conn, f)
	d.Dispatch(Event{AlarmID: 1, Severity: "critical", Status: "ACTIVE"})
	eventually(t, "the failure in the status", func() bool {
		st, err := d.Status(context.Background())
		return err == nil && len(st) == 1 && st[0].Pending == 1 && st[0].LastError == "teams returned 503" && st[0].LastErrorAt != nil
	})
}

// The settings API stores the relay's password encrypted; the relay must get
// the password. A read that fails keeps the channels there are.
func TestSettings(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	conn := testDB(t)
	enc, err := crypto.Encrypt("relay-secret")
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"notif_email_enabled": "true", "notif_email_smtp_host": "h", "notif_email_from": "a@b.c",
		"notif_email_to": "d@e.f", "notif_email_password": enc} {
		if _, err := conn.ExecContext(context.Background(), `INSERT INTO global_settings VALUES ($1, $2)`, k, v); err != nil {
			t.Fatal(err)
		}
	}
	d := &Dispatcher{db: conn, rateLimit: newRateLimiter(60, time.Minute)}
	d.reload()
	email, ok := d.channel("email").(*emailChannel)
	if !ok || !email.Enabled() || email.password != "relay-secret" {
		t.Fatalf("email channel: %+v", email)
	}
	if c, err := readSMTPCfg(conn); err != nil || c.password != "relay-secret" {
		t.Errorf("SendMail's relay: %+v %v", c, err)
	}
	if _, err := conn.ExecContext(context.Background(), `ALTER TABLE global_settings RENAME TO gone`); err != nil {
		t.Fatal(err)
	}
	d.reload()
	if c := d.channel("email"); c == nil || !c.Enabled() {
		t.Error("a failed read of the settings switched the channels off")
	}
}

// OpenEdge's own checks repeat a problem nobody was told about: they have to
// know that nobody was.
func TestTellSaysWhetherSomebodyIsTold(t *testing.T) {
	event := &Event{OrgID: 1, Severity: "critical", Status: "ACTIVE"}
	if dispatcher(nil).Tell(event) {
		t.Error("told without a channel")
	}
	slack := &fakeChannel{name: "slack"}
	d := dispatcher(nil, slack)
	maintenance := true
	d.MaintenanceCheck = func(int) bool { return maintenance }
	if d.Tell(event) {
		t.Error("told during a maintenance window")
	}
	maintenance = false
	d.unread = true
	if d.Tell(event) {
		t.Error("told before the channels are known")
	}
	d.unread = false
	if !d.Tell(event) {
		t.Error("not told, with a channel ready")
	}
	eventually(t, "slack hears of it once", func() bool { return len(slack.events()) == 1 })
}
