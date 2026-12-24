package record

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"log"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
)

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
	name := fmt.Sprintf("record_test_%d", time.Now().UnixNano())
	if _, err = admin.ExecContext(t.Context(), `CREATE SCHEMA ` + name); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(dsn)
	q := u.Query()
	q.Set("search_path", name)
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.Close()
		_, _ = admin.ExecContext(context.Background(), `DROP SCHEMA `+name+` CASCADE`)
		_ = admin.Close()
	})
	for _, q := range []string{
		`CREATE TABLE audit_logs (id SERIAL PRIMARY KEY, user_id INT, username VARCHAR(255), action VARCHAR(50) NOT NULL, ip_address VARCHAR(45),
			user_agent TEXT, details JSONB, success BOOLEAN DEFAULT true, created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP, org_id INT)`,
		`CREATE TABLE security_events (id BIGSERIAL, org_id INT, event_type VARCHAR(50), severity VARCHAR(10), actor TEXT, resource TEXT, detail JSONB)`,
	} {
		if _, err := db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func quickRetries(t *testing.T) {
	old := retryAfter
	retryAfter = []time.Duration{100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond, 800 * time.Millisecond}
	lastEvent.Store(0)
	t.Cleanup(func() { retryAfter = old })
}

// What a client sends decides nothing about whether there is a record.
func TestARecordFitsWhateverIsInIt(t *testing.T) {
	db := testDB(t)
	Write(db, Record{UserID: 3, Username: "al\x00ice\xff", Action: strings.Repeat("quality.nonconformities.", 4), IP: "10.0.0.1",
		UserAgent: "x\x00\xfe" + strings.Repeat("é", 5000), Details: []byte(`{"a": "b\u0000c", "s": "` + "\xff" + `"}`), Success: true, At: time.Now().Add(-time.Hour)})
	pending.Wait()
	var n, action int
	var age float64
	var a string
	if err := db.QueryRowContext(t.Context(), `SELECT count(*), max(length(action)), max(EXTRACT(EPOCH FROM LOCALTIMESTAMP - created_at)), max(details->>'a') FROM audit_logs`).Scan(&n, &action, &age, &a); err != nil {
		t.Fatal(err)
	}
	if n != 1 || action != 50 || age < 3590 || age > 3660 || a != "b\ufffdc" {
		t.Fatalf("%d records, action of %d, %f s old, detail %q", n, action, age, a)
	}
}

// The database is away for a moment: the record arrives when it is back.
func TestARecordSurvivesAnOutage(t *testing.T) {
	db := testDB(t)
	quickRetries(t)
	db.SetMaxOpenConns(1)
	tx, err := db.BeginTx(t.Context(), nil) // nobody else gets a connection, as when the server is down
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(t.Context(), `LOCK TABLE audit_logs`); err != nil {
		t.Fatal(err)
	}
	before := testutil.ToFloat64(failures)
	Write(db, Record{Username: "alice", Action: "tags.update", Success: true})
	time.Sleep(200 * time.Millisecond)
	_ = tx.Rollback()
	pending.Wait()
	var n int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM audit_logs`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d records (%v)", n, err)
	}
	if got := testutil.ToFloat64(failures); got != before {
		t.Fatalf("counted as failed: %f", got-before)
	}
}

// What cannot be stored is in the log whole, counted, and a security event.
// Until the upgrade that adds audit_logs.org_id has succeeded.
func TestARecordOfAnOrganizationWithoutTheColumn(t *testing.T) {
	db := testDB(t)
	if _, err := db.ExecContext(t.Context(), `ALTER TABLE audit_logs DROP COLUMN org_id`); err != nil {
		t.Fatal(err)
	}
	Write(db, Record{Username: "alice", Action: "alarm.ack", Details: []byte(`{"alarm": 5}`), Success: true, Org: 7})
	Write(db, Record{Username: "bob", Action: "login", Success: true, Org: 7})
	pending.Wait()
	var with, without string
	if err := db.QueryRowContext(t.Context(), `SELECT (SELECT details::text FROM audit_logs WHERE username = 'alice'), (SELECT details::text FROM audit_logs WHERE username = 'bob')`).Scan(&with, &without); err != nil {
		t.Fatal(err)
	}
	if with != `{"alarm": 5, "org_id": 7}` || without != `{"org_id": 7}` {
		t.Fatalf("got %s and %s", with, without)
	}
}

func TestARecordThatCannotBeStoredIsLoud(t *testing.T) {
	db := testDB(t)
	quickRetries(t)
	if _, err := db.ExecContext(t.Context(), `ALTER TABLE audit_logs DROP COLUMN success`); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	before := testutil.ToFloat64(failures)
	for i := 0; i < 3; i++ {
		Write(db, Record{UserID: 1, Username: "alice", Action: "users.delete", IP: "10.0.0.1", Details: []byte(`{"id":7}`), Success: true})
	}
	pending.Wait()
	if got := testutil.ToFloat64(failures) - before; got != 3 {
		t.Fatalf("%f failures counted, want 3", got)
	}
	if s := out.String(); strings.Count(s, "AUDIT RECORD NOT STORED") != 3 || !strings.Contains(s, `"details":{"id":7}`) || !strings.Contains(s, `"username":"alice"`) {
		t.Fatalf("log: %s", s)
	}
	var events int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM security_events WHERE event_type = 'audit_write_failed' AND severity = 'critical'`).Scan(&events); err != nil || events != 1 {
		t.Fatalf("%d security events, want 1 for the three (%v)", events, err)
	}
}
