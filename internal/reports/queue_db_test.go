package reports

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
	"github.com/ralph/industrial-edge-middleware/internal/notifications"
)

// testDB makes, in a schema of its own on OPENEDGE_TEST_DSN, the plant tables
// reports read and the reports' own tables (the real migration).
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
	schema := fmt.Sprintf("reports_test_%d", time.Now().UnixNano())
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
	d, err := sql.Open("postgres", dsn+sep+"search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	for _, q := range []string{
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT, logo BYTEA)`,
		`CREATE TABLE users (id SERIAL PRIMARY KEY, org_id INT, email TEXT)`,
		`CREATE TABLE role_permissions (user_id INT PRIMARY KEY)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, alias TEXT, eu_unit TEXT DEFAULT '', eu_decimals INT DEFAULT 2)`,
		`CREATE TABLE tag_history (time TIMESTAMPTZ NOT NULL, tag_id INT, value FLOAT8)`,
		`CREATE TABLE alarm_events (id SERIAL, tag_id INT, severity TEXT, message TEXT, value_at_trigger FLOAT8,
			trigger_time TIMESTAMPTZ, clear_time TIMESTAMPTZ, ack_time TIMESTAMPTZ)`,
		`INSERT INTO organizations (name) VALUES ('A'), ('B')`,
		`INSERT INTO users (org_id, email) VALUES (1, 'a@example.test'), (2, 'b@example.test')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'SA'), (2, 'SB')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'a'), (2, 'b')`,
		`INSERT INTO gateways (area_id, name) VALUES (1, 'ga'), (2, 'gb')`,
		`INSERT INTO tags (gateway_id, alias) VALUES (1, 'energia_a'), (2, 'energia_b')`,
	} {
		if _, qerr := d.ExecContext(ctx, q); qerr != nil {
			t.Fatalf("%s: %v", q, qerr)
		}
	}
	historytest.Extend(t, d)
	db.MigrateReports(ctx, d)
	return d
}

func newTestService(d *sql.DB, node string, now func() time.Time, mail MailFunc) *Service {
	return &Service{DB: d, Store: &Store{DB: d}, NodeName: node, LinkKey: LinkKey([]byte("k")), Now: now, Mail: mail,
		MailConfigured: func() bool { return true }}
}

func mustTemplate(t *testing.T, st *Store, org, tag int) *Template {
	t.Helper()
	tpl, err := st.SaveTemplate(context.Background(), org, &Template{Name: "T", Definition: Definition{
		Title: "Energia", Sections: []Section{{Type: SectionTable, Tags: []int{tag}, Aggregates: []string{AggAvg, AggDelta}}}}}, "test")
	if err != nil {
		t.Fatal(err)
	}
	return tpl
}

// Two servers on one database: every job runs once, and every due schedule
// is queued once.
func TestQueueTwoServersEachJobOnce(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	now := func() time.Time { return time.Date(2026, 12, 6, 7, 0, 0, 0, time.UTC) }
	var sent atomic.Int32
	mail := func(context.Context, []string, string, string, []notifications.Attachment) error {
		sent.Add(1)
		return nil
	}
	a, b := newTestService(d, "a", now, mail), newTestService(d, "b", now, mail)
	tpl := mustTemplate(t, a.Store, 1, 1)
	for i := 0; i < 8; i++ {
		if _, err := a.EnqueueTemplate(ctx, 1, tpl.ID, PeriodSpec{Kind: PeriodDay, Offset: -1}, "UTC", []string{"pdf"},
			Recipients{UserIDs: []int{1}}, "test"); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	for _, s := range []*Service{a, b} {
		wg.Add(1)
		go func(s *Service) {
			defer wg.Done()
			for {
				did, err := s.RunOne(ctx)
				if err != nil {
					t.Error(err)
					return
				}
				if !did {
					return
				}
			}
		}(s)
	}
	wg.Wait()
	var done, archived int
	_ = d.QueryRowContext(ctx, `SELECT COUNT(*) FROM report_jobs WHERE status = 'done' AND attempts = 1`).Scan(&done)
	_ = d.QueryRowContext(ctx, `SELECT COUNT(*) FROM report_archive`).Scan(&archived)
	if done != 8 || archived != 8 || sent.Load() != 8 {
		t.Errorf("done %d, archived %d, sent %d: want 8 each", done, archived, sent.Load())
	}

	// A schedule due now, two servers scheduling at once: one job.
	sc, err := a.Store.SaveSchedule(ctx, 1, &Schedule{TemplateID: tpl.ID, Name: "S", Cron: "0 6 * * *",
		Period: PeriodSpec{Kind: PeriodDay, Offset: -1}, Enabled: true}, "test", now().Add(-24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var queued atomic.Int32
	for _, s := range []*Service{a, b} {
		wg.Add(1)
		go func(s *Service) {
			defer wg.Done()
			n, err := s.EnqueueDue(ctx)
			if err != nil {
				t.Error(err)
			}
			queued.Add(int32(n))
		}(s)
	}
	wg.Wait()
	if queued.Load() != 1 {
		t.Errorf("a due schedule queued %d times", queued.Load())
	}
	got, _ := a.Store.GetSchedule(ctx, 1, sc.ID)
	if got.NextRunAt == nil || !got.NextRunAt.Equal(time.Date(2026, 12, 7, 6, 0, 0, 0, time.UTC)) {
		t.Errorf("next run %v", got.NextRunAt)
	}
}

// A delivery that fails is retried with backoff, from the archived files —
// the report is generated once — and fails for good after the attempts.
func TestQueueRetryBackoff(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	clock := time.Date(2026, 12, 6, 7, 0, 0, 0, time.UTC)
	now := func() time.Time { return clock }
	fail := true
	mail := func(context.Context, []string, string, string, []notifications.Attachment) error {
		if fail {
			return errors.New("relay down")
		}
		return nil
	}
	s := newTestService(d, "a", now, mail)
	tpl := mustTemplate(t, s.Store, 1, 1)
	j, err := s.EnqueueTemplate(ctx, 1, tpl.ID, PeriodSpec{Kind: PeriodDay, Offset: -1}, "", nil, Recipients{Emails: []string{"x@example.test"}}, "t")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunOne(ctx); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Store.GetJob(ctx, 1, j.ID)
	if got.Status != "queued" || !got.RunAfter.Equal(clock.Add(time.Minute)) || !strings.Contains(got.LastError, "relay down") {
		t.Fatalf("after a failed delivery: %+v", got)
	}
	if did, _ := s.RunOne(ctx); did {
		t.Fatal("ran again before its backoff")
	}
	clock = clock.Add(time.Minute)
	if _, err := s.RunOne(ctx); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Store.GetJob(ctx, 1, j.ID)
	if got.Attempts != 2 || !got.RunAfter.Equal(clock.Add(2*time.Minute)) {
		t.Fatalf("second failure: attempts %d run_after %v", got.Attempts, got.RunAfter)
	}
	fail = false
	clock = clock.Add(2 * time.Minute)
	if _, err := s.RunOne(ctx); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Store.GetJob(ctx, 1, j.ID)
	var archived int
	_ = d.QueryRowContext(ctx, `SELECT COUNT(*) FROM report_archive`).Scan(&archived)
	a, _ := s.Store.GetArchive(ctx, 1, *got.ArchiveID)
	if got.Status != "done" || archived != 1 || a.DeliveryStatus != "sent" {
		t.Errorf("after the relay came back: %s, %d archived, delivery %s", got.Status, archived, a.DeliveryStatus)
	}

	// A job that never gets through stops after max_attempts.
	fail = true
	j2, _ := s.EnqueueTemplate(ctx, 1, tpl.ID, PeriodSpec{Kind: PeriodDay, Offset: -1}, "", nil, Recipients{Emails: []string{"x@example.test"}}, "t")
	for i := 0; i < 10; i++ {
		clock = clock.Add(2 * time.Hour)
		_, _ = s.RunOne(ctx)
	}
	got, _ = s.Store.GetJob(ctx, 1, j2.ID)
	if got.Status != "failed" || got.Attempts != 5 {
		t.Errorf("after five failures: %s, %d attempts", got.Status, got.Attempts)
	}
}

// Organization B sees nothing of A's and cannot use A's tags.
func TestStoreScopedByOrganization(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	s := newTestService(d, "a", time.Now, func(context.Context, []string, string, string, []notifications.Attachment) error { return nil })
	tpl := mustTemplate(t, s.Store, 1, 1)
	if _, err := s.Store.GetTemplate(ctx, 2, tpl.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("B reads A's template: %v", err)
	}
	if _, err := s.Store.SaveTemplate(ctx, 2, &Template{ID: tpl.ID, Name: "x", Definition: tpl.Definition}, "b"); err == nil {
		t.Error("B overwrote A's template")
	}
	var ve *ValidationError
	if _, err := s.Store.SaveTemplate(ctx, 2, &Template{Name: "spy", Definition: Definition{Title: "x",
		Sections: []Section{{Type: SectionTable, Tags: []int{1}}}}}, "b"); !errors.As(err, &ve) {
		t.Errorf("B used A's tag: %v", err)
	}
	if _, err := s.Store.SaveSchedule(ctx, 2, &Schedule{TemplateID: tpl.ID, Name: "x", Cron: "@daily",
		Period: PeriodSpec{Kind: PeriodDay, Offset: -1}}, "b", time.Now()); err == nil {
		t.Error("B scheduled A's template")
	}
	if _, err := s.Store.SaveSchedule(ctx, 1, &Schedule{TemplateID: tpl.ID, Name: "x", Cron: "@daily",
		Period: PeriodSpec{Kind: PeriodDay, Offset: -1}, Recipients: Recipients{UserIDs: []int{2}}}, "a", time.Now()); err == nil {
		t.Error("A sent its report to B's user")
	}
	j, err := s.EnqueueTemplate(ctx, 1, tpl.ID, PeriodSpec{Kind: PeriodDay, Offset: -1}, "", nil, Recipients{}, "a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.RunOne(ctx); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Store.GetJob(ctx, 1, j.ID)
	if _, _, ferr := s.Store.File(ctx, 2, *j.ArchiveID, "pdf"); !errors.Is(ferr, ErrNotFound) {
		t.Errorf("B downloads A's report: %v", ferr)
	}
	if list, _ := s.Store.ListArchive(ctx, 2, 0, 0); len(list) != 0 {
		t.Errorf("B's archive lists %d reports", len(list))
	}
	if _, _, lerr := s.Link(ctx, 2, *j.ArchiveID, "pdf", time.Hour); !errors.Is(lerr, ErrNotFound) {
		t.Errorf("B made a link to A's report: %v", lerr)
	}
	// A's own link works, and stops working when it expires.
	path, _, err := s.Link(ctx, 1, *j.ArchiveID, "pdf", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	token := strings.TrimPrefix(path, "/api/reports/download/")
	if data, _, _, err := s.LinkFile(ctx, token); err != nil || !strings.HasPrefix(string(data), "%PDF-") {
		t.Errorf("link: %v", err)
	}
	s.Now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	if _, _, _, err := s.LinkFile(ctx, token); !errors.Is(err, ErrBadLink) {
		t.Errorf("expired link: %v", err)
	}
}
