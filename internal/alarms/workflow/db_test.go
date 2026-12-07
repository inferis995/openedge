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
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, alias TEXT, code TEXT NOT NULL DEFAULT '', eu_unit TEXT)`,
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
	pushed [][]int
}

func (f *fakeNotifier) Email(_ context.Context, to []string, subject, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.emails = append(f.emails, to)
	f.subs = append(f.subs, subject)
	return nil
}

func (f *fakeNotifier) Channels(_ context.Context, ch []string, _ *EscalationMessage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.chans = append(f.chans, ch)
	return nil
}

func (f *fakeNotifier) Push(_ context.Context, ids []int, _ *EscalationMessage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pushed = append(f.pushed, ids)
	return nil
}

// sent is every email so far, as "address subject-level".
func (f *fakeNotifier) sent() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for i, to := range f.emails {
		lvl := "?"
		if j := strings.Index(f.subs[i], "Escalation level "); j >= 0 {
			lvl = f.subs[i][j+17 : j+18]
		}
		out = append(out, to[0]+" L"+lvl)
	}
	return out
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

type harness struct {
	t        *testing.T
	ctx      context.Context
	db       *sql.DB
	s        *Service
	w        *Worker
	clk      *clock
	notify   *fakeNotifier
	announce []Announcement
	machine  string
	mu       sync.Mutex
}

func newHarness(t *testing.T) *harness {
	h := &harness{t: t, ctx: context.Background(), db: testDB(t), clk: &clock{t: time.Now().Truncate(time.Second)},
		notify: &fakeNotifier{}, machine: "running"}
	h.s = New(h.db)
	h.s.Now = h.clk.now
	h.s.Notify = h.notify
	h.s.Announce = func(a Announcement) { h.mu.Lock(); h.announce = append(h.announce, a); h.mu.Unlock() }
	h.s.MachineState = func(org, asset int) (string, bool) { return h.machine, org == 1 && asset == 1 }
	h.w = &Worker{Service: h.s}
	return h
}

// expect compares as text: one line per check keeps a scenario readable.
func expect(t *testing.T, what string, got, want interface{}) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

func (h *harness) exec(q string, args ...interface{}) {
	h.t.Helper()
	if _, err := h.db.ExecContext(h.ctx, q, args...); err != nil {
		h.t.Fatalf("%s: %v", q, err)
	}
}

func (h *harness) value(q string, args ...interface{}) string {
	h.t.Helper()
	var v sql.NullString
	if err := h.db.QueryRowContext(h.ctx, q, args...).Scan(&v); err != nil {
		h.t.Fatalf("%s: %v", q, err)
	}
	return v.String
}

func (h *harness) def(tag int, severity, extra string) int {
	h.t.Helper()
	var id int
	if err := h.db.QueryRowContext(h.ctx, `INSERT INTO alarm_definitions (tag_id, alarm_type, threshold, severity, message)
		VALUES ($1, 'high', 50, $2, 'troppo alto') RETURNING id`, tag, severity).Scan(&id); err != nil {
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
	if err := h.db.QueryRowContext(h.ctx, `INSERT INTO alarm_events (tag_id, definition_id, status, alarm_type, severity, message, value_at_trigger, trigger_time)
		SELECT $1, $2, 'ACTIVE', alarm_type, severity, message, 60, $3 FROM alarm_definitions WHERE id = $2 RETURNING id`,
		tag, def, h.clk.t).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.s.OnRaised(h.ctx, id); err != nil {
		h.t.Fatal(err)
	}
	return id
}

func (h *harness) clear(id int) {
	h.t.Helper()
	h.exec(`UPDATE alarm_events SET status = 'CLEARED', clear_time = $2 WHERE id = $1`, id, h.clk.t)
	if _, err := h.s.OnCleared(h.ctx, id); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) get(org, id int) *Detail {
	h.t.Helper()
	d, err := h.s.Get(h.ctx, org, id)
	if err != nil {
		h.t.Fatalf("get %d: %v", id, err)
	}
	return d
}

func (h *harness) state(id int) string { return h.get(1, id).State }

func (h *harness) actions(id int) string {
	var out []string
	tr := h.get(1, id).Transitions
	for i := range tr {
		out = append(out, tr[i].Action+":"+tr[i].To)
	}
	return strings.Join(out, " ")
}

func (h *harness) ack(org, id int, comment string) AckResult {
	h.t.Helper()
	res, _, err := h.s.Ack(h.ctx, org, []int{id}, "anna", comment)
	if err != nil {
		h.t.Fatal(err)
	}
	return res[0]
}

func (h *harness) shelve(org, id int, kind string, d time.Duration, reason string) ShelfResult {
	h.t.Helper()
	r, err := h.s.Shelve(h.ctx, org, []Target{{EventID: id}}, kind, d, nil, reason, "anna")
	if err != nil {
		h.t.Fatal(err)
	}
	return r[0]
}

func (h *harness) console(org int, f *Filter) []int {
	h.t.Helper()
	list, err := h.s.Console(h.ctx, org, f)
	if err != nil {
		h.t.Fatal(err)
	}
	ids := []int{}
	for i := range list {
		ids = append(ids, list[i].ID)
	}
	return ids
}

func TestMigrationMapsExistingRows(t *testing.T) {
	h := newHarness(t)
	expect(t, "an old cleared alarm: ack_required, priority", h.value(`SELECT ack_required::text || ' ' || priority FROM alarm_events WHERE message = 'old'`), "false 1")
	expect(t, "old alarms on the console", h.console(1, &Filter{}), []int{})
	expect(t, "the log of the existing alarm", h.value(`SELECT string_agg(action, ' ' ORDER BY id) FROM alarm_transitions WHERE event_id IS NOT NULL`), "raise clear")
}

func TestLifecycleAckComment(t *testing.T) {
	h := newHarness(t)
	d := h.def(2, "critical", "ack_comment_required = TRUE")
	id := h.raise(2, d)
	expect(t, "raised", h.state(id), alarms.StateUnacked)
	expect(t, "priority from severity critical", h.value(`SELECT priority FROM alarm_events WHERE id = $1`, id), 1)
	expect(t, "ack without a comment", h.ack(1, id, "  ").Code, "comment_required")
	r := h.ack(1, id, "valvola chiusa a mano")
	expect(t, "ack", line(r.OK, r.State), "true ACKED")
	expect(t, "ack twice", h.ack(1, id, "again").Code, "nothing_to_acknowledge")
	h.clear(id)
	expect(t, "acknowledged then cleared", h.state(id), alarms.StateNormal)
	expect(t, "log", h.actions(id), "raise:UNACK ack:ACKED clear:NORM")
	ack := h.get(1, id).Transitions[1]
	expect(t, "who and why", ack.By+" "+ack.Comment, "anna valvola chiusa a mano")

	// Cleared first: RTNUN until acknowledged, on the console meanwhile.
	id2 := h.raise(2, d)
	h.clear(id2)
	expect(t, "cleared unacknowledged", h.state(id2), alarms.StateRTNUnacked)
	expect(t, "RTNUN on the console", h.console(1, &Filter{States: []string{alarms.StateRTNUnacked}}), []int{id2})
	expect(t, "ack RTNUN", h.ack(1, id2, "visto").State, alarms.StateNormal)

	// An administrator closes one the process will not clear.
	id3 := h.raise(2, d)
	_, err := h.s.Close(h.ctx, 1, id3, "admin", "")
	expect(t, "closed without a note", CodeOf(err), "note_required")
	st, err := h.s.Close(h.ctx, 1, id3, "admin", "regola cancellata")
	expect(t, "close", line(st, err), "NORM <nil>")
	expect(t, "close log", h.actions(id3), "raise:UNACK close:NORM")
}

func TestOtherOrganizationSeesNothing(t *testing.T) {
	h := newHarness(t)
	id := h.raise(2, h.def(2, "critical", ""))
	_, err := h.s.Get(h.ctx, 2, id)
	expect(t, "org 2 reads org 1's alarm", errors.Is(err, ErrNotFound), true)
	expect(t, "org 2 acknowledges org 1's alarm", h.ack(2, id, "mine").Code, "not_found")
	expect(t, "org 2's console", h.console(2, &Filter{IncludeHidden: true}), []int{})
	expect(t, "org 2 shelves org 1's alarm", h.shelve(2, id, alarms.HiddenShelved, time.Minute, "x").Code, "not_found")
	err = h.s.Note(h.ctx, 2, id, "rita", "x")
	expect(t, "org 2 writes a note", errors.Is(err, ErrNotFound), true)
	_, err = h.s.Close(h.ctx, 2, id, "rita", "x")
	expect(t, "org 2 closes it", errors.Is(err, ErrNotFound), true)
	expect(t, "still unacknowledged", h.state(id), alarms.StateUnacked)
}

func TestShelveExpiresAndMaxDuration(t *testing.T) {
	h := newHarness(t)
	d := h.def(2, "warning", "")
	id := h.raise(2, d)
	expect(t, "priority 3 shelved for 9 h", h.shelve(1, id, alarms.HiddenShelved, 9*time.Hour, "manutenzione").Code, "shelve_too_long")
	expect(t, "no reason", h.shelve(1, id, alarms.HiddenShelved, time.Hour, "").Code, "reason_required")
	expect(t, "shelve", h.shelve(1, id, alarms.HiddenShelved, 90*time.Second, "sensore in taratura").OK, true)
	expect(t, "shelved", h.state(id), alarms.StateShelved)
	expect(t, "a shelved alarm on the default console", h.console(1, &Filter{}), []int{})
	expect(t, "shown on request", h.console(1, &Filter{IncludeHidden: true}), []int{id})
	expect(t, "with its reason", h.get(1, id).Shelf.Reason, "sensore in taratura")
	// A new occurrence of the shelved point is raised hidden, not annunciated.
	h.clear(id)
	h.ack(1, id, "")
	id2 := h.raise(2, d)
	expect(t, "raised on a shelved point", h.state(id2)+" "+h.value(`SELECT annunciated::text FROM alarm_events WHERE id = $1`, id2), "SHLVD false")
	h.clk.t = h.clk.t.Add(89 * time.Second)
	h.w.Once(h.ctx, false)
	expect(t, "after 89 s", h.state(id2), alarms.StateShelved)
	h.clk.t = h.clk.t.Add(2 * time.Second)
	h.w.Once(h.ctx, false)
	expect(t, "unshelved at its end", h.state(id2), alarms.StateUnacked)
	tr := h.get(1, id2).Transitions
	last := tr[len(tr)-1]
	expect(t, "unshelve recorded", last.Action+" "+last.By+" "+last.Comment, "unshelve system expired")
	expect(t, "the alarm still active is announced", len(h.announce) == 1 && h.announce[0].EventID == id2, true)
}

func TestOutOfService(t *testing.T) {
	h := newHarness(t)
	d := h.def(2, "warning", "")
	id := h.raise(2, d)
	expect(t, "out of service", h.shelve(1, id, alarms.HiddenOutOfService, 0, "sostituzione sensore").OK, true)
	expect(t, "state", h.state(id), alarms.StateOutOfService)
	expect(t, "ack out of service", h.ack(1, id, "x").Code, "out_of_service")
	expect(t, "shelve out of service", h.shelve(1, id, alarms.HiddenShelved, time.Minute, "x").Code, "out_of_service")
	r, err := h.s.Unshelve(h.ctx, 1, nil, []Target{{EventID: id}}, alarms.HiddenOutOfService, "admin", "fatto")
	expect(t, "return to service", line(len(r), r[0].OK, err), "1 true <nil>")
	expect(t, "back in service", h.state(id), alarms.StateUnacked)
	// A point with nothing open can be shelved too (by tag and definition).
	h.clear(id)
	h.ack(1, id, "")
	r, _ = h.s.Shelve(h.ctx, 1, []Target{{TagID: 2, DefinitionID: &d}}, alarms.HiddenShelved, time.Minute, nil, "prova", "anna")
	expect(t, "shelve a quiet point", r[0].OK, true)
	sh, _ := h.s.Shelves(h.ctx, 1)
	expect(t, "shelves", len(sh) == 1 && sh[0].Point == alarms.PointKey(2, &d, "high"), true)
	sh, _ = h.s.Shelves(h.ctx, 2)
	expect(t, "org 2 sees org 1's shelves", len(sh), 0)
}

func TestSuppressionByMachineState(t *testing.T) {
	h := newHarness(t)
	d := h.def(1, "critical", "suppress_when_not_running = TRUE")
	h.exec(`INSERT INTO alarm_escalation_policies (org_id, name, levels) VALUES (1, 'P', '[{"delay_s":0,"user_ids":[1]}]')`)
	h.machine = "setup"
	id := h.raise(1, d)
	expect(t, "raised while its machine is in setup", h.state(id), alarms.StateSuppressed)
	expect(t, "a suppressed alarm escalates", h.value(`SELECT COUNT(*) FROM alarm_escalations WHERE event_id = $1`, id), 0)
	h.machine = "running"
	h.w.Once(h.ctx, true)
	expect(t, "machine running again", h.state(id), alarms.StateUnacked)
	expect(t, "announced when no longer suppressed", len(h.announce), 1)
	h.w.Once(h.ctx, false)
	expect(t, "escalated once on screen", h.notify.sent(), []string{"anna@acme.test L1"})
	expect(t, "log", strings.HasPrefix(h.actions(id), "raise:UNACK suppress:DSUPR unsuppress:UNACK escalate:UNACK"), true)
	// A rule can suppress too.
	h.exec(`INSERT INTO automation_rules (org_id, name) VALUES (1, 'avviamento')`)
	h.exec(`INSERT INTO rule_state (rule_id, state) VALUES (1, 'active')`)
	id2 := h.raise(2, h.def(2, "warning", "suppress_rule_id = 1"))
	expect(t, "suppressed by an active rule", h.state(id2), alarms.StateSuppressed)
	expect(t, "reason", h.get(1, id2).SuppressedReason, `rule "avviamento" active`)
}

func TestEscalationTimingAndStopOnAck(t *testing.T) {
	h := newHarness(t)
	p, err := h.s.SavePolicy(h.ctx, 1, &alarms.EscalationPolicy{Name: "Critici", Enabled: true, Priorities: []int{1}, StopOnClear: true,
		RepeatCount: 1, RepeatIntervalS: 30, Levels: []alarms.EscalationLevel{
			{DelayS: 0, UserIDs: []int{1}},
			{DelayS: 60, Emails: []string{"capoturno@acme.test"}, Channels: []string{"slack"}},
		}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.s.SavePolicy(h.ctx, 1, &alarms.EscalationPolicy{Name: "x", Enabled: true, Levels: []alarms.EscalationLevel{{UserIDs: []int{3}}}})
	expect(t, "a policy naming another organization's user", CodeOf(err), "invalid_policy")
	_, err = h.s.Policy(h.ctx, 2, p.ID)
	expect(t, "org 2 reads org 1's policy", errors.Is(err, ErrNotFound), true)
	d := h.def(2, "critical", "")
	t0 := h.clk.t
	id := h.raise(2, d)
	h.raise(2, h.def(2, "info", "")) // priority 4: no policy covers it
	at := func(s int) {
		h.clk.t = t0.Add(time.Duration(s) * time.Second)
		h.w.Once(h.ctx, false)
	}
	at(0)
	expect(t, "level 1 at once", h.notify.sent(), []string{"anna@acme.test L1"})
	expect(t, "and to anna's phones", h.notify.pushed, [][]int{{1}})
	at(59)
	expect(t, "level 2 early", len(h.notify.sent()), 1)
	at(60)
	expect(t, "level 2 after its delay", h.notify.sent(), []string{"anna@acme.test L1", "capoturno@acme.test L2"})
	expect(t, "and to its channel", h.notify.chans, [][]string{{"slack"}})
	esc := h.get(1, id).Escalation
	expect(t, "escalation state", line(esc.Level, esc.NextAt.Equal(t0.Add(90*time.Second))), "2 true")
	expect(t, "ack", h.ack(1, id, "").OK, true)
	at(600)
	expect(t, "escalated after the acknowledgement", len(h.notify.sent()), 2)
	expect(t, "stop reason", h.get(1, id).Escalation.StopReason, "acknowledged")

	// Not acknowledged: the policy repeats once, 30 s after the last level,
	// then it is through.
	t0 = t0.Add(time.Hour)
	h.clk.t = t0
	id2 := h.raise(2, d)
	for _, s := range []int{0, 60, 90, 150, 400} {
		at(s)
	}
	expect(t, "sent: two levels, repeated once", len(h.notify.sent()), 6)
	expect(t, "a policy through", h.get(1, id2).Escalation.StopReason, "completed")
}

func TestOnCallFromTheDatabase(t *testing.T) {
	h := newHarness(t)
	sc, err := h.s.SaveSchedule(h.ctx, 1, &Schedule{Name: "Reperibilità", Enabled: true, OnCallSchedule: alarms.OnCallSchedule{
		Timezone: "Europe/Rome", Rotation: "weekly", HandoffWeekday: 1, HandoffTime: "08:00", StartDate: "2026-11-02", Participants: []int{1, 2}}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.s.SaveSchedule(h.ctx, 1, &Schedule{Name: "x", OnCallSchedule: alarms.OnCallSchedule{Timezone: "Europe/Rome",
		Rotation: "daily", HandoffTime: "08:00", StartDate: "2026-11-02", Participants: []int{3}}})
	expect(t, "another organization's user on call", CodeOf(err), "invalid_schedule")
	rome, _ := time.LoadLocation("Europe/Rome")
	at := time.Date(2026, 11, 10, 12, 0, 0, 0, rome) // second week: bruno
	who := func(id int, at time.Time) string {
		now, werr := h.s.WhoIsOnCall(h.ctx, 1, id, at)
		if werr != nil || len(now) != 1 {
			return fmt.Sprint(now, werr)
		}
		return line(now[0].Username, now[0].Email, now[0].Override)
	}
	expect(t, "on call", who(0, at), "bruno bruno@acme.test false")
	_, err = h.s.AddOverride(h.ctx, 1, sc.ID, &Override{UserID: 1, StartsAt: at.Add(-time.Hour), EndsAt: at.Add(time.Hour)}, "admin")
	expect(t, "override added", err, nil)
	expect(t, "override", who(sc.ID, at), "anna anna@acme.test true")
	_, err = h.s.WhoIsOnCall(h.ctx, 2, sc.ID, at)
	expect(t, "org 2 reads org 1's schedule", errors.Is(err, ErrNotFound), true)
	// An escalation to the schedule reaches whoever is on call.
	_, err = h.s.SavePolicy(h.ctx, 1, &alarms.EscalationPolicy{Name: "Reperibile", Enabled: true,
		Levels: []alarms.EscalationLevel{{DelayS: 0, ScheduleIDs: []int{sc.ID}}}})
	expect(t, "policy", err, nil)
	h.clk.t = at.Add(2 * time.Hour) // the override is over: bruno
	h.raise(2, h.def(2, "warning", ""))
	h.w.Once(h.ctx, false)
	expect(t, "escalated to the one on call", h.notify.sent(), []string{"bruno@acme.test L1"})
}

func TestKPIFromTheDatabase(t *testing.T) {
	h := newHarness(t)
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
	r, err := h.s.KPI(h.ctx, 1, from, from.Add(time.Hour), KPIFilter{})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "kpi", line(r.Total, r.FloodIntervals, r.PercentTimeInFlood, r.MaxPer10Min, r.Top[0].Count, len(r.Chattering),
		r.Chattering[0].Tag, r.FleetingCount, *r.MTTAS, *r.MTTRS), "20 1 16.67 19 15 1 pressure 4 120 45.2")
	r2, _ := h.s.KPI(h.ctx, 2, from, from.Add(time.Hour), KPIFilter{})
	expect(t, "org 2 counts only its own", r2.Total, 1)
}

// line is its arguments separated by spaces, whatever their types.
func line(a ...interface{}) string { return strings.TrimSuffix(fmt.Sprintln(a...), "\n") }
