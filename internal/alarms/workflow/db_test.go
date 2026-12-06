package workflow

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	oedb "github.com/ralph/industrial-edge-middleware/internal/db"
)

// testDB makes, in a schema of its own on OPENEDGE_TEST_DSN, the tables the
// workflow reads (as the base schema has them) and runs the workflow's
// migration on them. Organization 1 has tags 1 (on machine 1) and 2;
// organization 2 has tag 3.
func testDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("alarmwf_test_%d", time.Now().UnixNano())
	if _, cerr := admin.ExecContext(ctx, `CREATE SCHEMA `+schema); cerr != nil {
		t.Fatal(cerr)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(ctx, `DROP SCHEMA `+schema+` CASCADE`)
		_ = admin.Close()
	})
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	db, err := sql.Open("postgres", dsn+sep+"search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = db.Close() })
	for _, q := range []string{
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT)`,
		`CREATE TABLE users (id SERIAL PRIMARY KEY, username TEXT, full_name TEXT, email TEXT, org_id INT)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, alias TEXT)`,
		`CREATE TABLE assets (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
		`CREATE TABLE asset_tags (asset_id INT, tag_id INT, PRIMARY KEY (asset_id, tag_id))`,
		`CREATE TABLE automation_rules (id SERIAL PRIMARY KEY, org_id INT NOT NULL, name TEXT NOT NULL)`,
		`CREATE TABLE rule_state (rule_id INT PRIMARY KEY, state TEXT NOT NULL DEFAULT 'inactive')`,
		`CREATE TABLE alarm_definitions (id SERIAL PRIMARY KEY, tag_id INT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
			alarm_type VARCHAR(20) NOT NULL, threshold DOUBLE PRECISION, deadband DOUBLE PRECISION DEFAULT 0, delay_seconds INT DEFAULT 0,
			severity VARCHAR(20) DEFAULT 'warning', message TEXT, enabled BOOLEAN DEFAULT TRUE,
			created_at TIMESTAMPTZ DEFAULT NOW(), updated_at TIMESTAMPTZ DEFAULT NOW())`,
		`CREATE TABLE alarm_events (id SERIAL, tag_id INT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
			definition_id INT REFERENCES alarm_definitions(id) ON DELETE SET NULL, status VARCHAR(50) NOT NULL,
			alarm_type VARCHAR(50) NOT NULL, severity VARCHAR(50) NOT NULL, message TEXT, value_at_trigger DOUBLE PRECISION,
			trigger_time TIMESTAMPTZ NOT NULL DEFAULT NOW(), clear_time TIMESTAMPTZ, bg_ack_user VARCHAR(100), ack_time TIMESTAMPTZ)`,
		`INSERT INTO organizations (name) VALUES ('Acme'), ('Rival')`,
		`INSERT INTO users (username, full_name, email, org_id) VALUES
			('anna', 'Anna', 'anna@acme.test', 1), ('bruno', 'Bruno', 'bruno@acme.test', 1), ('rita', 'Rita', 'rita@rival.test', 2)`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'Plant'), (2, 'Plant')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'Line'), (2, 'Line')`,
		`INSERT INTO gateways (area_id, name) VALUES (1, 'PLC'), (2, 'PLC')`,
		`INSERT INTO tags (gateway_id, alias) VALUES (1, 'temp'), (1, 'pressure'), (2, 'rival_temp')`,
		`INSERT INTO assets (org_id, name) VALUES (1, 'Pressa')`,
		`INSERT INTO asset_tags VALUES (1, 1)`,
		// An alarm finished under the old rules: back to normal, never
		// acknowledged. The migration must not put it back on the console.
		`INSERT INTO alarm_events (tag_id, status, alarm_type, severity, message, trigger_time, clear_time)
			VALUES (2, 'CLEARED', 'high', 'critical', 'old', NOW() - INTERVAL '2 days', NOW() - INTERVAL '2 days' + INTERVAL '1 minute')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	oedb.MigrateAlarmWorkflow(ctx, db)
	oedb.MigrateAlarmWorkflow(ctx, db) // idempotent
	return db
}

type fakeNotifier struct {
	mu     sync.Mutex
	emails [][]string
	subs   []string
	chans  [][]string
}

func (f *fakeNotifier) Email(_ context.Context, to []string, subject, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.emails = append(f.emails, to)
	f.subs = append(f.subs, subject)
	return nil
}

func (f *fakeNotifier) Channels(_ context.Context, ch []string, _ EscalationMessage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.chans = append(f.chans, ch)
	return nil
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

type harness struct {
	t        *testing.T
	db       *sql.DB
	s        *Service
	clk      *clock
	notify   *fakeNotifier
	pub      []Transition
	announce []Announcement
	machine  string
	mu       sync.Mutex
}

func newHarness(t *testing.T) *harness {
	h := &harness{t: t, db: testDB(t), clk: &clock{t: time.Now().Truncate(time.Second)}, notify: &fakeNotifier{}, machine: "running"}
	h.s = New(h.db)
	h.s.Now = h.clk.now
	h.s.Notify = h.notify
	h.s.Publish = func(tr Transition) { h.mu.Lock(); h.pub = append(h.pub, tr); h.mu.Unlock() }
	h.s.Announce = func(a Announcement) { h.mu.Lock(); h.announce = append(h.announce, a); h.mu.Unlock() }
	h.s.MachineState = func(org, asset int) (string, bool) { return h.machine, org == 1 && asset == 1 }
	return h
}

func (h *harness) exec(q string, args ...interface{}) {
	h.t.Helper()
	if _, err := h.db.Exec(q, args...); err != nil {
		h.t.Fatalf("%s: %v", q, err)
	}
}

func (h *harness) def(tag int, severity string, extra string) int {
	h.t.Helper()
	var id int
	if err := h.db.QueryRow(`INSERT INTO alarm_definitions (tag_id, alarm_type, threshold, severity, message) VALUES ($1, 'high', 50, $2, 'troppo alto') RETURNING id`,
		tag, severity).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	if extra != "" {
		h.exec(`UPDATE alarm_definitions SET `+extra+` WHERE id = $1`, id)
	}
	return id
}

// raise inserts an occurrence as a driver does and tells the workflow, as
// core-api's pipeline does.
func (h *harness) raise(tag, def int) int {
	h.t.Helper()
	var id int
	if err := h.db.QueryRow(`INSERT INTO alarm_events (tag_id, definition_id, status, alarm_type, severity, message, value_at_trigger, trigger_time)
		SELECT $1, $2, 'ACTIVE', alarm_type, severity, message, 60, $3 FROM alarm_definitions WHERE id = $2 RETURNING id`,
		tag, def, h.clk.t).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.s.OnRaised(context.Background(), id); err != nil {
		h.t.Fatal(err)
	}
	return id
}

func (h *harness) clear(id int) {
	h.t.Helper()
	h.exec(`UPDATE alarm_events SET status = 'CLEARED', clear_time = $2 WHERE id = $1`, id, h.clk.t)
	if _, err := h.s.OnCleared(context.Background(), id); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) state(org, id int) string {
	h.t.Helper()
	d, err := h.s.Get(context.Background(), org, id)
	if err != nil {
		h.t.Fatalf("get %d: %v", id, err)
	}
	return d.State
}

func (h *harness) actions(org, id int) string {
	d, err := h.s.Get(context.Background(), org, id)
	if err != nil {
		h.t.Fatal(err)
	}
	var out []string
	for _, tr := range d.Transitions {
		out = append(out, tr.Action+":"+tr.To)
	}
	return strings.Join(out, " ")
}

func TestMigrationMapsExistingRows(t *testing.T) {
	h := newHarness(t)
	var ackRequired bool
	var prio int
	if err := h.db.QueryRow(`SELECT ack_required, priority FROM alarm_events WHERE message = 'old'`).Scan(&ackRequired, &prio); err != nil {
		t.Fatal(err)
	}
	if ackRequired || prio != 1 {
		t.Errorf("an old cleared alarm: ack_required %v priority %d", ackRequired, prio)
	}
	list, err := h.s.Console(context.Background(), 1, Filter{})
	if err != nil || len(list) != 0 {
		t.Errorf("old alarms on the console: %v %v", list, err)
	}
	var n int
	_ = h.db.QueryRow(`SELECT COUNT(*) FROM alarm_transitions WHERE event_id IS NOT NULL`).Scan(&n)
	if n != 2 {
		t.Errorf("the log of the existing alarm: %d transitions, want raise and clear", n)
	}
}

func TestLifecycleAckCommentAndIsolation(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	d := h.def(2, "critical", "ack_comment_required = TRUE")
	id := h.raise(2, d)
	if st := h.state(1, id); st != alarms.StateUnacked {
		t.Fatalf("raised: %s", st)
	}
	var prio int
	_ = h.db.QueryRow(`SELECT priority FROM alarm_events WHERE id = $1`, id).Scan(&prio)
	if prio != 1 {
		t.Errorf("priority from severity critical: %d", prio)
	}
	// Organization 2 neither sees nor acknowledges it.
	if _, err := h.s.Get(ctx, 2, id); !errors.Is(err, ErrNotFound) {
		t.Errorf("org 2 reads org 1's alarm: %v", err)
	}
	res, _, _ := h.s.Ack(ctx, 2, []int{id}, "rita", "mine")
	if res[0].OK || res[0].Code != "not_found" {
		t.Errorf("org 2 acknowledges org 1's alarm: %+v", res[0])
	}
	if list, _ := h.s.Console(ctx, 2, Filter{}); len(list) != 0 {
		t.Errorf("org 2's console: %+v", list)
	}
	if r, _ := h.s.Shelve(ctx, 2, []Target{{EventID: id}}, alarms.HiddenShelved, time.Minute, nil, "x", "rita"); r[0].OK {
		t.Error("org 2 shelves org 1's alarm")
	}
	// The comment is required.
	res, _, _ = h.s.Ack(ctx, 1, []int{id}, "anna", "  ")
	if res[0].OK || res[0].Code != "comment_required" {
		t.Fatalf("ack without a comment: %+v", res[0])
	}
	res, done, err := h.s.Ack(ctx, 1, []int{id}, "anna", "valvola chiusa a mano")
	if err != nil || !res[0].OK || res[0].State != alarms.StateAcked || len(done) != 1 {
		t.Fatalf("ack: %+v %v", res, err)
	}
	res, _, _ = h.s.Ack(ctx, 1, []int{id}, "anna", "again")
	if res[0].Code != "nothing_to_acknowledge" {
		t.Errorf("ack twice: %+v", res[0])
	}
	h.clear(id)
	if st := h.state(1, id); st != alarms.StateNormal {
		t.Errorf("acknowledged then cleared: %s", st)
	}
	got := h.actions(1, id)
	if got != "raise:UNACK ack:ACKED clear:NORM" {
		t.Errorf("log: %s", got)
	}
	dt, _ := h.s.Get(ctx, 1, id)
	if dt.Transitions[1].By != "anna" || dt.Transitions[1].Comment != "valvola chiusa a mano" {
		t.Errorf("who and why: %+v", dt.Transitions[1])
	}

	// Cleared first: RTNUN until acknowledged, on the console meanwhile.
	id2 := h.raise(2, d)
	h.clear(id2)
	if st := h.state(1, id2); st != alarms.StateRTNUnacked {
		t.Fatalf("cleared unacknowledged: %s", st)
	}
	if list, _ := h.s.Console(ctx, 1, Filter{States: []string{alarms.StateRTNUnacked}}); len(list) != 1 || list[0].ID != id2 {
		t.Errorf("RTNUN on the console: %+v", list)
	}
	res, _, _ = h.s.Ack(ctx, 1, []int{id2}, "anna", "visto")
	if !res[0].OK || res[0].State != alarms.StateNormal {
		t.Errorf("ack RTNUN: %+v", res[0])
	}
	// An administrator closes one the process will not clear.
	id3 := h.raise(2, d)
	if _, err := h.s.Close(ctx, 1, id3, "admin", ""); err == nil {
		t.Error("closed without a note")
	}
	if st, err := h.s.Close(ctx, 1, id3, "admin", "regola cancellata"); err != nil || st != alarms.StateNormal {
		t.Errorf("close: %s %v", st, err)
	}
	if got := h.actions(1, id3); got != "raise:UNACK close:NORM" {
		t.Errorf("close log: %s", got)
	}
}

func TestShelveExpiresAndMaxDuration(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	d := h.def(2, "warning", "")
	id := h.raise(2, d)
	if r, _ := h.s.Shelve(ctx, 1, []Target{{EventID: id}}, alarms.HiddenShelved, 9*time.Hour, nil, "manutenzione", "anna"); r[0].OK || r[0].Code != "shelve_too_long" {
		t.Errorf("priority 3 shelved for 9 h: %+v", r[0])
	}
	if r, _ := h.s.Shelve(ctx, 1, []Target{{EventID: id}}, alarms.HiddenShelved, time.Hour, nil, "", "anna"); r[0].Code != "reason_required" {
		t.Errorf("no reason: %+v", r[0])
	}
	r, err := h.s.Shelve(ctx, 1, []Target{{EventID: id}}, alarms.HiddenShelved, 90*time.Second, nil, "sensore in taratura", "anna")
	if err != nil || !r[0].OK {
		t.Fatalf("shelve: %+v %v", r, err)
	}
	if st := h.state(1, id); st != alarms.StateShelved {
		t.Fatalf("shelved: %s", st)
	}
	if list, _ := h.s.Console(ctx, 1, Filter{}); len(list) != 0 {
		t.Error("a shelved alarm on the default console")
	}
	if list, _ := h.s.Console(ctx, 1, Filter{IncludeHidden: true}); len(list) != 1 || list[0].Shelf == nil || list[0].Shelf.Reason != "sensore in taratura" {
		t.Errorf("shelved, shown on request: %+v", list)
	}
	// A new occurrence of the shelved point is raised hidden and not
	// annunciated.
	h.clear(id)
	_, _, _ = h.s.Ack(ctx, 1, []int{id}, "anna", "")
	id2 := h.raise(2, d)
	var ann bool
	_ = h.db.QueryRow(`SELECT annunciated FROM alarm_events WHERE id = $1`, id2).Scan(&ann)
	if st := h.state(1, id2); st != alarms.StateShelved || ann {
		t.Errorf("raised on a shelved point: %s annunciated %v", st, ann)
	}
	w := &Worker{Service: h.s}
	h.clk.t = h.clk.t.Add(89 * time.Second)
	w.Once(ctx, false)
	if st := h.state(1, id2); st != alarms.StateShelved {
		t.Errorf("unshelved early: %s", st)
	}
	h.clk.t = h.clk.t.Add(2 * time.Second)
	w.Once(ctx, false)
	if st := h.state(1, id2); st != alarms.StateUnacked {
		t.Fatalf("not unshelved at its end: %s", st)
	}
	dt, _ := h.s.Get(ctx, 1, id2)
	last := dt.Transitions[len(dt.Transitions)-1]
	if last.Action != alarms.ActUnshelve || last.By != "system" || last.Comment != "expired" {
		t.Errorf("unshelve recorded: %+v", last)
	}
	if len(h.announce) != 1 || h.announce[0].EventID != id2 {
		t.Errorf("the alarm still active is announced when unshelved: %+v", h.announce)
	}
	// Out of service: a shelf cannot override it.
	if r, _ := h.s.Shelve(ctx, 1, []Target{{EventID: id2}}, alarms.HiddenOutOfService, 0, nil, "sostituzione sensore", "admin"); !r[0].OK {
		t.Fatalf("out of service: %+v", r[0])
	}
	if st := h.state(1, id2); st != alarms.StateOutOfService {
		t.Errorf("out of service: %s", st)
	}
	if res, _, _ := h.s.Ack(ctx, 1, []int{id2}, "anna", "x"); res[0].Code != "out_of_service" {
		t.Errorf("ack out of service: %+v", res[0])
	}
	if r, _ := h.s.Shelve(ctx, 1, []Target{{EventID: id2}}, alarms.HiddenShelved, time.Minute, nil, "x", "anna"); r[0].Code != "out_of_service" {
		t.Errorf("shelve out of service: %+v", r[0])
	}
	if r, _ := h.s.Unshelve(ctx, 1, nil, []Target{{EventID: id2}}, alarms.HiddenOutOfService, "admin", "fatto"); len(r) != 1 || !r[0].OK {
		t.Fatalf("return to service: %+v", r)
	}
	if st := h.state(1, id2); st != alarms.StateUnacked {
		t.Errorf("back in service: %s", st)
	}
	// A point with nothing open can be shelved too (by tag and definition).
	h.clear(id2)
	_, _, _ = h.s.Ack(ctx, 1, []int{id2}, "anna", "")
	if r, _ := h.s.Shelve(ctx, 1, []Target{{TagID: 2, DefinitionID: &d}}, alarms.HiddenShelved, time.Minute, nil, "prova", "anna"); !r[0].OK {
		t.Errorf("shelve a quiet point: %+v", r[0])
	}
	if sh, _ := h.s.Shelves(ctx, 1); len(sh) != 1 || sh[0].Point != alarms.PointKey(2, &d, "high") {
		t.Errorf("shelves: %+v", sh)
	}
	if sh, _ := h.s.Shelves(ctx, 2); len(sh) != 0 {
		t.Errorf("org 2 sees org 1's shelves: %+v", sh)
	}
}

func TestSuppressionByMachineState(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	d := h.def(1, "critical", "suppress_when_not_running = TRUE")
	h.exec(`INSERT INTO alarm_escalation_policies (org_id, name, levels) VALUES (1, 'P', '[{"delay_s":0,"user_ids":[1]}]')`)
	h.machine = "setup"
	id := h.raise(1, d)
	if st := h.state(1, id); st != alarms.StateSuppressed {
		t.Fatalf("raised while its machine is in setup: %s", st)
	}
	var esc int
	_ = h.db.QueryRow(`SELECT COUNT(*) FROM alarm_escalations WHERE event_id = $1`, id).Scan(&esc)
	if esc != 0 {
		t.Error("a suppressed alarm escalates")
	}
	h.machine = "running"
	w := &Worker{Service: h.s}
	w.Once(ctx, true)
	if st := h.state(1, id); st != alarms.StateUnacked {
		t.Fatalf("machine running again: %s", st)
	}
	if len(h.announce) != 1 {
		t.Errorf("announced when no longer suppressed: %+v", h.announce)
	}
	w.Once(ctx, false)
	if len(h.notify.emails) != 1 || h.notify.emails[0][0] != "anna@acme.test" {
		t.Errorf("escalated once on screen: %v", h.notify.emails)
	}
	if got := h.actions(1, id); !strings.HasPrefix(got, "raise:UNACK suppress:DSUPR unsuppress:UNACK escalate:UNACK") {
		t.Errorf("log: %s", got)
	}
	// A rule can suppress too.
	h.exec(`INSERT INTO automation_rules (org_id, name) VALUES (1, 'avviamento')`)
	h.exec(`INSERT INTO rule_state (rule_id, state) VALUES (1, 'active')`)
	d2 := h.def(2, "warning", "suppress_rule_id = 1")
	id2 := h.raise(2, d2)
	if st := h.state(1, id2); st != alarms.StateSuppressed {
		t.Errorf("suppressed by an active rule: %s", st)
	}
	dt, _ := h.s.Get(ctx, 1, id2)
	if !strings.Contains(dt.SuppressedReason, "avviamento") {
		t.Errorf("reason: %q", dt.SuppressedReason)
	}
}

func TestEscalationTimingAndStopOnAck(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	p, err := h.s.SavePolicy(ctx, 1, alarms.EscalationPolicy{Name: "Critici", Enabled: true, Priorities: []int{1}, StopOnClear: true,
		RepeatCount: 1, RepeatIntervalS: 30, Levels: []alarms.EscalationLevel{
			{DelayS: 0, UserIDs: []int{1}},
			{DelayS: 60, Emails: []string{"capoturno@acme.test"}, Channels: []string{"slack"}},
		}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.SavePolicy(ctx, 1, alarms.EscalationPolicy{Name: "x", Enabled: true, Levels: []alarms.EscalationLevel{{UserIDs: []int{3}}}}); CodeOf(err) != "invalid_policy" {
		t.Errorf("a policy naming another organization's user: %v", err)
	}
	if _, err := h.s.Policy(ctx, 2, p.ID); !errors.Is(err, ErrNotFound) {
		t.Error("org 2 reads org 1's policy")
	}
	d := h.def(2, "critical", "")
	low := h.def(2, "info", "")
	w := &Worker{Service: h.s}
	t0 := h.clk.t
	id := h.raise(2, d)
	h.raise(2, low) // priority 4: no policy covers it
	w.Once(ctx, false)
	if len(h.notify.emails) != 1 || h.notify.emails[0][0] != "anna@acme.test" || !strings.Contains(h.notify.subs[0], "Escalation level 1") {
		t.Fatalf("level 1 at once: %v %v", h.notify.emails, h.notify.subs)
	}
	h.clk.t = t0.Add(59 * time.Second)
	w.Once(ctx, false)
	if len(h.notify.emails) != 1 {
		t.Fatalf("level 2 early: %v", h.notify.emails)
	}
	h.clk.t = t0.Add(60 * time.Second)
	w.Once(ctx, false)
	if len(h.notify.emails) != 2 || h.notify.emails[1][0] != "capoturno@acme.test" || len(h.notify.chans) != 1 {
		t.Fatalf("level 2 after its delay: %v %v", h.notify.emails, h.notify.chans)
	}
	dt, _ := h.s.Get(ctx, 1, id)
	if dt.Escalation == nil || dt.Escalation.Level != 2 || dt.Escalation.NextAt == nil || !dt.Escalation.NextAt.Equal(t0.Add(90*time.Second)) {
		t.Errorf("escalation state: %+v", dt.Escalation)
	}
	if res, _, _ := h.s.Ack(ctx, 1, []int{id}, "bruno", ""); !res[0].OK {
		t.Fatal(res[0])
	}
	h.clk.t = t0.Add(10 * time.Minute)
	w.Once(ctx, false)
	if len(h.notify.emails) != 2 {
		t.Errorf("escalated after the acknowledgement: %v", h.notify.emails)
	}
	dt, _ = h.s.Get(ctx, 1, id)
	if dt.Escalation.StopReason != "acknowledged" {
		t.Errorf("stop reason: %+v", dt.Escalation)
	}

	// Not acknowledged: the policy repeats once, 30 s after the last level,
	// then it is through.
	h.clk.t = t0.Add(time.Hour)
	t1 := h.clk.t
	id2 := h.raise(2, d)
	for _, s := range []int{0, 60, 90, 150, 400} {
		h.clk.t = t1.Add(time.Duration(s) * time.Second)
		w.Once(ctx, false)
	}
	if n := len(h.notify.emails); n != 6 {
		t.Errorf("sent %d, want 2 + 4 (two levels, repeated once)", n)
	}
	dt, _ = h.s.Get(ctx, 1, id2)
	if dt.Escalation.StopReason != "completed" {
		t.Errorf("a policy through: %+v", dt.Escalation)
	}
}

func TestOnCallFromTheDatabase(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	sc, err := h.s.SaveSchedule(ctx, 1, Schedule{Name: "Reperibilità", Enabled: true, OnCallSchedule: alarms.OnCallSchedule{
		Timezone: "Europe/Rome", Rotation: "weekly", HandoffWeekday: 1, HandoffTime: "08:00", StartDate: "2026-11-02", Participants: []int{1, 2}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.SaveSchedule(ctx, 1, Schedule{Name: "x", OnCallSchedule: alarms.OnCallSchedule{Timezone: "Europe/Rome",
		Rotation: "daily", HandoffTime: "08:00", StartDate: "2026-11-02", Participants: []int{3}}}); CodeOf(err) != "invalid_schedule" {
		t.Errorf("another organization's user on call: %v", err)
	}
	rome, _ := time.LoadLocation("Europe/Rome")
	at := time.Date(2026, 11, 10, 12, 0, 0, 0, rome) // second week: bruno
	now, err := h.s.WhoIsOnCall(ctx, 1, 0, at)
	if err != nil || len(now) != 1 || now[0].Username != "bruno" || now[0].Email != "bruno@acme.test" {
		t.Fatalf("on call: %+v %v", now, err)
	}
	if _, err := h.s.AddOverride(ctx, 1, sc.ID, Override{UserID: 1, StartsAt: at.Add(-time.Hour), EndsAt: at.Add(time.Hour)}, "admin"); err != nil {
		t.Fatal(err)
	}
	now, _ = h.s.WhoIsOnCall(ctx, 1, sc.ID, at)
	if now[0].Username != "anna" || !now[0].Override {
		t.Errorf("override: %+v", now[0])
	}
	if _, err := h.s.WhoIsOnCall(ctx, 2, sc.ID, at); !errors.Is(err, ErrNotFound) {
		t.Errorf("org 2 reads org 1's schedule: %v", err)
	}
	// An escalation to the schedule reaches whoever is on call.
	if _, err := h.s.SavePolicy(ctx, 1, alarms.EscalationPolicy{Name: "Reperibile", Enabled: true,
		Levels: []alarms.EscalationLevel{{DelayS: 0, ScheduleIDs: []int{sc.ID}}}}); err != nil {
		t.Fatal(err)
	}
	h.clk.t = at.Add(2 * time.Hour) // the override is over: bruno
	d := h.def(2, "warning", "")
	h.raise(2, d)
	(&Worker{Service: h.s}).Once(ctx, false)
	if len(h.notify.emails) != 1 || h.notify.emails[0][0] != "bruno@acme.test" {
		t.Errorf("escalated to the one on call: %v", h.notify.emails)
	}
}

func TestKPIFromTheDatabase(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	from := time.Date(2026, 12, 4, 3, 0, 0, 0, time.UTC)
	// The burst of internal/alarms' TestKPIComputation, as rows.
	h.exec(`INSERT INTO alarm_events (tag_id, status, alarm_type, severity, message, trigger_time, clear_time, ack_required)
		SELECT 1, 'CLEARED', 'flood', 'warning', 'A', $1::timestamptz + make_interval(secs => i * 35), $1::timestamptz + make_interval(secs => i * 35 + 20), FALSE
		FROM generate_series(0, 14) i`, from)
	h.exec(`INSERT INTO alarm_events (tag_id, status, alarm_type, severity, message, trigger_time, clear_time, ack_required)
		SELECT 2, 'CLEARED', 'chatter', 'high', 'B', $1::timestamptz + make_interval(secs => 120 + i * 15), $1::timestamptz + make_interval(secs => 121 + i * 15), FALSE
		FROM generate_series(0, 3) i`, from)
	h.exec(`INSERT INTO alarm_events (tag_id, status, alarm_type, severity, message, trigger_time, ack_time, bg_ack_user, clear_time)
		VALUES (2, 'CLEARED', 'c', 'critical', 'C', $1::timestamptz + INTERVAL '30 minutes', $1::timestamptz + INTERVAL '32 minutes', 'anna',
		$1::timestamptz + INTERVAL '40 minutes')`, from)
	h.exec(`INSERT INTO alarm_events (tag_id, status, alarm_type, severity, message, trigger_time) VALUES (3, 'ACTIVE', 'x', 'critical', 'rival', $1)`, from.Add(time.Minute))
	r, err := h.s.KPI(ctx, 1, from, from.Add(time.Hour), KPIFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if r.Total != 20 || r.FloodIntervals != 1 || r.PercentTimeInFlood != 16.67 || r.MaxPer10Min != 19 ||
		r.Top[0].Count != 15 || len(r.Chattering) != 1 || r.Chattering[0].Tag != "pressure" || r.FleetingCount != 4 ||
		r.MTTAS == nil || *r.MTTAS != 120 || r.MTTRS == nil || *r.MTTRS != 45.2 {
		t.Errorf("kpi: %+v", r)
	}
	if r2, _ := h.s.KPI(ctx, 2, from, from.Add(time.Hour), KPIFilter{}); r2.Total != 1 {
		t.Errorf("org 2 counts org 1's alarms: %d", r2.Total)
	}
}
