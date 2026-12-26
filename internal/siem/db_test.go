package siem

import (
	"bufio"
	"context"
	"database/sql"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/compliancetest"
	"github.com/ralph/industrial-edge-middleware/internal/db"
)

// The SIEM export against Postgres: the triggers queue the audit trail,
// the lockouts and the alarms for the destinations that want them (their
// organization, a platform-wide one, categories, severity, the module off),
// a drain delivers them to a syslog TCP listener and to an HTTP sink, a
// failure keeps them queued with a backoff and they are delivered when the
// sink comes back, two senders sharing the database send each event once,
// a full queue drops and counts.

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	conn := compliancetest.Open(t, compliancetest.Options{})
	compliancetest.Exec(t, conn,
		`ALTER TABLE security_events ADD COLUMN created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`,
		`CREATE TABLE alarm_events (id SERIAL, tag_id INT, definition_id INT, status TEXT, alarm_type TEXT, severity TEXT, message TEXT,
			value_at_trigger FLOAT8, trigger_time TIMESTAMPTZ DEFAULT now(), clear_time TIMESTAMPTZ, bg_ack_user TEXT, ack_time TIMESTAMPTZ, priority SMALLINT)`)
	ctx := context.Background()
	db.MigrateAssessment(ctx, conn)
	for i := 0; i < 2; i++ {
		db.MigrateNIS2Incidents(ctx, conn)
		db.MigrateSIEM(ctx, conn)
	}
	return conn
}

func queued(t *testing.T, conn *sql.DB, dest int64) []string {
	t.Helper()
	rows, err := conn.QueryContext(context.Background(), `SELECT uid || ' ' || category || ' ' || severity FROM siem_queue WHERE destination_id = $1 ORDER BY id`, dest)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		out = append(out, s)
	}
	return out
}

//nolint:gocyclo // one scenario, step by step
func TestQueueAndDelivery(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	conn := openDB(t)
	ctx := context.Background()
	st := &Store{DB: conn, Guard: loopback}

	// A syslog TCP receiver that keeps what it reads.
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	var mu sync.Mutex
	var got []string
	go func() {
		for {
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			go func(c net.Conn) {
				r := bufio.NewReader(c)
				for {
					m, rerr := readOctet(r)
					if rerr != nil {
						return
					}
					mu.Lock()
					got = append(got, m)
					mu.Unlock()
				}
			}(c)
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port

	if _, err = st.Save(ctx, 1, 0, &Input{Name: sp("x"), Transport: sp("syslog_tcp"), Host: sp("127.0.0.1"), Port: &port, Format: sp("xml")}, "alice"); !IsValidation(err) {
		t.Errorf("unknown format: %v", err)
	}
	if _, err = (&Store{DB: conn}).Save(ctx, 1, 0, &Input{Name: sp("x"), Transport: sp("syslog_tcp"), Host: sp("127.0.0.1"), Port: &port}, "alice"); !IsValidation(err) {
		t.Errorf("loopback accepted by the outbound policy: %v", err)
	}
	cats := []string{"auth", "command", "alarm"}
	sys, err := st.Save(ctx, 1, 0, &Input{Name: sp("QRadar"), Transport: sp("syslog_tcp"), Host: sp("127.0.0.1"), Port: &port, Format: sp("cef"),
		Categories: &cats}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if sys.Status.State != "idle" || sys.Framing != "octet" || sys.BatchSize != 200 {
		t.Errorf("new destination: %+v", sys)
	}
	minSev := 6
	plat, err := st.Save(ctx, 0, 0, &Input{Name: sp("SOC"), Transport: sp("syslog_tcp"), Host: sp("127.0.0.1"), Port: &port, MinSeverity: &minSev}, "root")
	if err != nil {
		t.Fatal(err)
	}
	if list, _ := st.List(ctx, 2); len(list) != 0 {
		t.Errorf("organization 2 sees %d destinations", len(list))
	}
	if _, err = st.Get(ctx, 1, plat.ID); err != ErrNotFound {
		t.Errorf("an organization reads a platform destination: %v", err)
	}

	// Events: a failed and a good sign-in, a write to the plant, a
	// configuration change (filtered out by category), a lockout, an
	// alarm raised and acknowledged, and organization 2's write.
	compliancetest.Exec(t, conn,
		`INSERT INTO audit_logs (user_id, username, action, ip_address, details, success) VALUES (2, 'bob', 'login', '192.0.2.7', '{}', false)`,
		`INSERT INTO audit_logs (user_id, username, action, ip_address, details, success) VALUES (2, 'bob', 'login', '192.0.2.7', '{}', true)`,
		`INSERT INTO audit_logs (user_id, username, action, ip_address, details, success, org_id) VALUES (1, 'alice', 'tag.write', '192.0.2.8', '{"tag_id":1,"value":5}', true, 1)`,
		`INSERT INTO audit_logs (user_id, username, action, details, success, org_id) VALUES (1, 'alice', 'recipes.update', '{}', true, 1)`,
		`INSERT INTO security_events (org_id, event_type, severity, actor, resource, detail) VALUES (1, 'account_locked', 'high', 'bob', '192.0.2.7', '{}')`,
		`INSERT INTO alarm_events (tag_id, status, alarm_type, severity, message) VALUES (1, 'ACTIVE', 'HIGH', 'critical', 'cella calda')`,
		`UPDATE alarm_events SET status = 'ACKNOWLEDGED', bg_ack_user = 'bob' WHERE id = 1`,
		`UPDATE alarm_events SET message = 'x' WHERE id = 1`,
		`INSERT INTO audit_logs (user_id, username, action, details, success, org_id) VALUES (3, 'eve', 'tag.write', '{}', true, 2)`,
	)
	q := queued(t, conn, sys.ID)
	want := []string{"auth 5", "auth 2", "command 6", "auth 8", "alarm 9", "alarm 9"}
	if len(q) != len(want) {
		t.Fatalf("organization 1's queue: %v", q)
	}
	for i, w := range want {
		if !strings.HasSuffix(q[i], w) {
			t.Errorf("queue[%d] = %s, want … %s", i, q[i], w)
		}
	}
	if !strings.HasPrefix(q[4], "alarm:1:ACTIVE") || !strings.HasPrefix(q[5], "alarm:1:ACKNOWLEDGED") {
		t.Errorf("alarm uids: %v", q[4:])
	}
	// The platform destination takes both organizations, from severity 6.
	if pq := queued(t, conn, plat.ID); len(pq) != 5 {
		t.Errorf("platform queue: %v", pq)
	}

	// Delivered: the queue empties, the receiver has CEF.
	s := &Sender{DB: conn, Guard: loopback, Hostname: "edge", Version: "1"}
	res, err := s.Drain(ctx, sys.ID)
	if err != nil || !res.Ran || res.Sent != 6 {
		t.Fatalf("drain: %+v %v", res, err)
	}
	if q := queued(t, conn, sys.ID); len(q) != 0 {
		t.Errorf("left in the queue: %v", q)
	}
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(got) == 6 })
	mu.Lock()
	if !strings.Contains(got[0], "CEF:0|OpenEdge|OpenEdge|1|login|login_failed by bob from 192.0.2.7") || !strings.Contains(got[0], "outcome=failure") {
		t.Errorf("first event: %s", got[0])
	}
	if !strings.Contains(got[4], "cs5=cella1") {
		t.Errorf("alarm event: %s", got[4])
	}
	mu.Unlock()
	d, _ := st.Get(ctx, 1, sys.ID)
	if d.Status.State != "ok" || d.Status.SentTotal != 6 || d.Status.Queued != 0 {
		t.Errorf("status: %+v", d.Status)
	}

	// An HTTP sink down, then back: the events wait, then arrive, once.
	var hmu sync.Mutex
	up := false
	var lines []string
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hmu.Lock()
		defer hmu.Unlock()
		if !up {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		b, _ := io.ReadAll(r.Body)
		lines = append(lines, strings.Split(strings.TrimSpace(string(b)), "\n")...)
	}))
	defer sink.Close()
	auth := "secret-token"
	hd, err := st.Save(ctx, 1, 0, &Input{Name: sp("Webhook"), Transport: sp("https"), URL: sp(sink.URL + "/ingest"), Format: sp("json_lines"),
		AuthHeader: sp("X-Token"), AuthValue: &auth}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if !hd.HasAuth {
		t.Error("credential not kept")
	}
	compliancetest.Exec(t, conn, `INSERT INTO audit_logs (user_id, username, action, details, success, org_id) VALUES (1, 'alice', 'users.update', '{"user":2}', true, 1)`)
	if _, err = s.Drain(ctx, hd.ID); err != nil {
		t.Fatal(err)
	}
	d, _ = st.Get(ctx, 1, hd.ID)
	if d.Status.State != "retrying" || d.Status.Queued != 1 || !strings.Contains(d.Status.LastError, "503") || !d.Status.NextAttemptAt.After(time.Now()) {
		t.Fatalf("after a failure: %+v", d.Status)
	}
	// Within the backoff nothing is attempted.
	if r, _ := s.Drain(ctx, hd.ID); r.Sent != 0 {
		t.Error("sent during the backoff")
	}
	hmu.Lock()
	up = true
	hmu.Unlock()
	compliancetest.Exec(t, conn, `UPDATE siem_destinations SET next_attempt_at = NOW() WHERE id = `+strconv.FormatInt(hd.ID, 10))
	if r, derr := s.Drain(ctx, hd.ID); derr != nil || r.Sent != 1 {
		t.Fatalf("after the sink came back: %+v %v", r, derr)
	}
	if len(lines) != 1 || !strings.Contains(lines[0], `"action":"users.update"`) || !strings.Contains(lines[0], `"category":"access"`) {
		t.Errorf("sink: %v", lines)
	}
	d, _ = st.Get(ctx, 1, hd.ID)
	if d.Status.State != "ok" || d.Status.ConsecutiveFailures != 0 {
		t.Errorf("recovered: %+v", d.Status)
	}

	// Two senders sharing the database: every event once.
	for i := 0; i < 300; i++ {
		compliancetest.Exec(t, conn, `INSERT INTO audit_logs (user_id, username, action, details, success, org_id) VALUES (1, 'alice', 'tag.write', '{"n":`+strconv.Itoa(i)+`}', true, 1)`)
	}
	mu.Lock()
	got = nil
	mu.Unlock()
	small := 25
	if _, err = st.Save(ctx, 1, sys.ID, &Input{BatchSize: &small}, "alice"); err != nil {
		t.Fatal(err)
	}
	a, b := &Sender{DB: conn, Guard: loopback}, &Sender{DB: conn, Guard: loopback}
	var wg sync.WaitGroup
	for _, x := range []*Sender{a, b, a, b} {
		wg.Add(1)
		go func(x *Sender) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				_, _ = x.Drain(ctx, sys.ID)
			}
		}(x)
	}
	wg.Wait()
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(got) >= 300 })
	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	seen := map[string]int{}
	for _, m := range got {
		i := strings.Index(m, "externalId=")
		seen[strings.Fields(m[i:])[0]]++
	}
	mu.Unlock()
	if len(seen) != 300 {
		t.Errorf("%d distinct events of 300", len(seen))
	}
	for k, n := range seen {
		if n > 1 {
			t.Errorf("%s delivered %d times", k, n)
		}
	}

	// Backpressure: past max_queue new events are dropped and counted.
	cap100 := 100
	if _, err = st.Save(ctx, 1, sys.ID, &Input{MaxQueue: &cap100}, "alice"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 105; i++ {
		compliancetest.Exec(t, conn, `INSERT INTO audit_logs (user_id, username, action, details, success, org_id) VALUES (1, 'alice', 'tag.write', '{}', true, 1)`)
	}
	if err = s.Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	compliancetest.Exec(t, conn, `INSERT INTO audit_logs (user_id, username, action, details, success, org_id) VALUES (1, 'alice', 'tag.write', '{}', true, 1)`)
	d, _ = st.Get(ctx, 1, sys.ID)
	if d.Status.State != "overflow" || d.Status.DroppedTotal != 1 || d.Status.Queued != 105 {
		t.Errorf("overflow: %+v", d.Status)
	}
	if n, perr := st.Purge(ctx, 1, sys.ID); perr != nil || n != 105 {
		t.Errorf("purge: %d %v", n, perr)
	}

	// The module off for the organization: its destinations get nothing;
	// the platform's still do.
	compliancetest.Exec(t, conn, `INSERT INTO organization_modules VALUES (1, 'siem_export', false)`)
	before := len(queued(t, conn, plat.ID))
	compliancetest.Exec(t, conn, `INSERT INTO audit_logs (user_id, username, action, details, success, org_id) VALUES (1, 'alice', 'tag.write', '{}', true, 1)`)
	if q := queued(t, conn, sys.ID); len(q) != 0 {
		t.Errorf("module off, queued %v", q)
	}
	if len(queued(t, conn, plat.ID)) != before+1 {
		t.Error("the platform destination misses an event of an organization with the module off")
	}

	// Enqueue from Go (an OT finding of a later module).
	n, err := Enqueue(ctx, conn, 2, "finding:1", "ot_finding", 7, time.Now(), map[string]interface{}{"event": "ot.finding", "asset": "PLC"})
	if err != nil || n != 1 {
		t.Errorf("enqueue: %d %v", n, err)
	}
	// Deleting a destination takes its queue, also while a batch of it is
	// being sent: the sender holds the rows, then writes the status.
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.ExecContext(ctx, `SELECT 1 FROM siem_queue WHERE destination_id = $1 FOR UPDATE`, plat.ID); err != nil {
		t.Fatal(err)
	}
	deleted := make(chan error, 1)
	go func() { deleted <- st.Delete(ctx, 0, plat.ID) }()
	time.Sleep(200 * time.Millisecond)
	if _, err = tx.ExecContext(ctx, `UPDATE siem_destinations SET last_attempt_at = NOW() WHERE id = $1`, plat.ID); err != nil {
		t.Errorf("the sender cannot write the status: %v", err)
	}
	if err = tx.Commit(); err != nil {
		t.Error(err)
	}
	if err = <-deleted; err != nil {
		t.Fatal(err)
	}
	var left int
	_ = conn.QueryRowContext(context.Background(), `SELECT count(*) FROM siem_queue WHERE destination_id = $1`, plat.ID).Scan(&left)
	if left != 0 {
		t.Errorf("%d rows left of a deleted destination", left)
	}
}

func sp(s string) *string { return &s }

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("timed out")
}
