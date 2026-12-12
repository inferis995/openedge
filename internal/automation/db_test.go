package automation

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

	"github.com/ralph/industrial-edge-middleware/internal/db"
)

// The engine against Postgres (OPENEDGE_TEST_DSN), in a schema of its own:
// organization 1 has a Modbus setpoint (REAL), a KNX light (BOOL) and a
// text display; organization 2 has a tag of its own.

type recorder struct {
	mu     sync.Mutex
	writes []string
	fail   map[int]bool
}

func (r *recorder) write(_ context.Context, org int, writes []TagWrite, via, _ string) []WriteResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]WriteResult, len(writes))
	for i, w := range writes {
		r.writes = append(r.writes, fmt.Sprintf("%s org%d tag%d=%v", via, org, w.TagID, w.Value))
		out[i] = WriteResult{TagID: w.TagID, Value: w.Value, OK: !r.fail[w.TagID]}
		if r.fail[w.TagID] {
			out[i].Error = "timeout: driver did not respond"
		}
	}
	return out
}

func (r *recorder) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.writes
	r.writes = nil
	return out
}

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
	schema := fmt.Sprintf("automation_test_%d", time.Now().UnixNano())
	if _, err = admin.ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(ctx, `DROP SCHEMA `+schema+` CASCADE`)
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
	conn.SetMaxOpenConns(8)
	t.Cleanup(func() { _ = conn.Close() })
	for _, q := range []string{
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT, timezone TEXT)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT, timezone TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, alias TEXT, code TEXT, data_type TEXT)`,
		`CREATE TABLE automation_rules (id SERIAL PRIMARY KEY, org_id INT, actions JSONB NOT NULL DEFAULT '[]')`,
		`INSERT INTO organizations (name, timezone) VALUES ('Acme', 'Europe/Rome'), ('Rival', NULL)`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'HQ'), (2, 'Rival')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'Floor'), (2, 'Floor')`,
		`INSERT INTO gateways (area_id, name) VALUES (1, 'modbus'), (2, 'rival')`,
		`INSERT INTO tags (gateway_id, alias, code, data_type) VALUES
			(1, 'setpoint', '40001', 'REAL'), (1, 'light', '1/1/1', 'BOOL'), (1, 'display', 'ns=2;s=msg', 'STRING'), (2, 'rival', 'x', 'REAL')`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.MigrateAutomation(ctx, conn)
	db.MigrateAutomation(ctx, conn) // idempotent
	return conn
}

func rome2(t *testing.T) *time.Location {
	t.Helper()
	return rome(t)
}

func comfort() Program {
	p := Program{ValueType: TypeNumber}
	for d := 0; d < 7; d++ {
		p.Weekly[d] = []Event{{Time: "07:00", Value: 21.0}, {Time: "19:00", Value: 16.0}}
	}
	return p
}

func TestEventsAreWrittenOnceAcrossServers(t *testing.T) {
	conn := testDB(t)
	ctx := context.Background()
	st := &Store{DB: conn}
	rec := &recorder{}
	s, err := st.SaveSchedule(ctx, 1, &Schedule{Name: "Uffici", Enabled: true, Timezone: "Europe/Rome", TagIDs: []int{1}, Program: comfort()}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	// The other organization sees nothing of it.
	if _, err = st.GetSchedule(ctx, 2, s.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rival reads the schedule: %v", err)
	}
	if _, err = st.SaveSchedule(ctx, 1, &Schedule{Name: "Cross", Enabled: true, TagIDs: []int{4}, Program: comfort()}, "admin"); err == nil || !IsValidation(err) {
		t.Fatalf("another organization's tag accepted: %v", err)
	}
	if _, err = st.SaveSchedule(ctx, 1, &Schedule{Name: "Type", Enabled: true, TagIDs: []int{3}, Program: comfort()}, "admin"); err == nil {
		t.Fatal("a number program on a text tag accepted")
	}

	// Wednesday 14 January 2026, 06:59:55 local: the last tick was 10 s ago.
	before := time.Date(2026, 1, 14, 6, 59, 55, 0, rome2(t))
	if _, err = conn.ExecContext(ctx, `UPDATE automation_schedules SET last_fired_at = $1`, before); err != nil {
		t.Fatal(err)
	}
	if _, err = st.Heartbeat(ctx, before); err != nil {
		t.Fatal(err)
	}
	// Four servers tick at 07:00:05 at once, with no lock: one writes.
	at := time.Date(2026, 1, 14, 7, 0, 5, 0, rome2(t))
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e := &Engine{Store: st, Write: rec.write}
			e.Tick(ctx, at)
		}()
	}
	wg.Wait()
	if got := rec.take(); len(got) != 1 || got[0] != "schedule org1 tag1=21" {
		t.Fatalf("writes: %v", got)
	}
	// The same tick again: nothing more.
	(&Engine{Store: st, Write: rec.write}).Tick(ctx, at.Add(10*time.Second))
	if got := rec.take(); len(got) != 0 {
		t.Fatalf("written twice: %v", got)
	}
	runs, err := st.ListRuns(ctx, 1, RunFilter{Kind: KindSchedule, RefID: s.ID})
	if err != nil || len(runs) != 1 || runs[0].Trigger != TriggerSchedule || runs[0].Status != StatusOK || runs[0].ScheduledAt == nil {
		t.Fatalf("log: %+v %v", runs, err)
	}
	if other, _ := st.ListRuns(ctx, 2, RunFilter{}); len(other) != 0 {
		t.Fatalf("rival log: %+v", other)
	}
}

func TestStartAndFailover(t *testing.T) {
	conn := testDB(t)
	ctx := context.Background()
	st := &Store{DB: conn}
	rec := &recorder{}
	resync, err := st.SaveSchedule(ctx, 1, &Schedule{Name: "Resync", Enabled: true, Timezone: "Europe/Rome", TagIDs: []int{1},
		ResyncOnStart: true, Program: comfort()}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := st.SaveSchedule(ctx, 1, &Schedule{Name: "Plain", Enabled: true, Timezone: "Europe/Rome", TagIDs: []int{1},
		Program: comfort()}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	// Both servers were down from 06:00 to 10:00: the 07:00 event passed.
	down := time.Date(2026, 1, 14, 6, 0, 0, 0, rome2(t))
	_, _ = conn.ExecContext(ctx, `UPDATE automation_schedules SET last_fired_at = $1`, down)
	_, _ = st.Heartbeat(ctx, down)
	up := time.Date(2026, 1, 14, 10, 0, 0, 0, rome2(t))
	e := &Engine{Store: st, Write: rec.write}
	e.Tick(ctx, up)
	// The resync schedule writes the value in force; the other logs the miss.
	if got := rec.take(); len(got) != 1 || got[0] != "schedule org1 tag1=21" {
		t.Fatalf("writes at start: %v", got)
	}
	runs, _ := st.ListRuns(ctx, 1, RunFilter{RefID: resync.ID})
	if len(runs) != 1 || runs[0].Trigger != TriggerResync {
		t.Fatalf("resync log: %+v", runs)
	}
	runs, _ = st.ListRuns(ctx, 1, RunFilter{RefID: plain.ID})
	if len(runs) != 1 || runs[0].Status != StatusMissed {
		t.Fatalf("missed log: %+v", runs)
	}
	// A second server starting 30 s later (the first still ticking) does
	// not resync again.
	(&Engine{Store: st, Write: rec.write}).Tick(ctx, up.Add(30*time.Second))
	if got := rec.take(); len(got) != 0 {
		t.Fatalf("resync repeated: %v", got)
	}
}

func TestOverrideHoldsAndResumes(t *testing.T) {
	conn := testDB(t)
	ctx := context.Background()
	st := &Store{DB: conn}
	rec := &recorder{}
	e := &Engine{Store: st, Write: rec.write}
	s, err := st.SaveSchedule(ctx, 1, &Schedule{Name: "Sala", Enabled: true, Timezone: "Europe/Rome", TagIDs: []int{1}, Program: comfort()}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 14, 18, 30, 0, 0, rome2(t))
	_, _ = conn.ExecContext(ctx, `UPDATE automation_schedules SET last_fired_at = $1`, now)
	_, _ = st.Heartbeat(ctx, now)
	// Until the next event (19:00): 23 °C now.
	got, run, err := e.SetOverride(ctx, 1, s.ID, &OverrideRequest{Value: 23.0, UntilNext: true, Reason: "riunione"}, "mario", now)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Override.Until.Equal(time.Date(2026, 1, 14, 19, 0, 0, 0, rome2(t))) || run.Trigger != TriggerOverride || run.Actor != "mario" {
		t.Fatalf("override: %+v %+v", got.Override, run)
	}
	if w := rec.take(); len(w) != 1 || w[0] != "schedule org1 tag1=23" {
		t.Fatalf("override write: %v", w)
	}
	if _, _, err := e.SetOverride(ctx, 2, s.ID, &OverrideRequest{Value: 1.0, Minutes: 5}, "rival", now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rival override: %v", err)
	}
	// Ending at 19:00 exactly, it resumes the program (16) once.
	e.Tick(ctx, now.Add(30*time.Minute+5*time.Second))
	e.Tick(ctx, now.Add(30*time.Minute+15*time.Second))
	if w := rec.take(); len(w) != 1 || w[0] != "schedule org1 tag1=16" {
		t.Fatalf("resume: %v", w)
	}
	overrideHeldBack(t, e, rec, s.ID)
}

// overrideHeldBack: for 3 hours from 18:30 the 19:00 event is held back
// and logged; cancelled, the program's value is back at once.
func overrideHeldBack(t *testing.T, e *Engine, rec *recorder, id int) {
	t.Helper()
	ctx := context.Background()
	st, conn := e.Store, e.Store.DB
	s := &Schedule{ID: id}
	now2 := time.Date(2026, 1, 15, 18, 30, 0, 0, rome2(t))
	_, _ = conn.ExecContext(ctx, `UPDATE automation_schedules SET last_fired_at = $1`, now2)
	_, _ = st.Heartbeat(ctx, now2)
	if _, _, err := e.SetOverride(ctx, 1, s.ID, &OverrideRequest{Value: 22.0, Minutes: 180}, "mario", now2); err != nil {
		t.Fatal(err)
	}
	e.Tick(ctx, now2.Add(30*time.Minute+5*time.Second))
	if w := rec.take(); len(w) != 1 || w[0] != "schedule org1 tag1=22" {
		t.Fatalf("held back: %v", w)
	}
	runs, _ := st.ListRuns(ctx, 1, RunFilter{RefID: s.ID, Limit: 1})
	if len(runs) != 1 || runs[0].Status != StatusSkipped {
		t.Fatalf("skipped log: %+v", runs)
	}
	// Cancelled by the operator: back to 16 at once.
	if _, run, err := e.CancelOverride(ctx, 1, s.ID, "mario", now2.Add(time.Hour)); err != nil || run == nil || run.Trigger != TriggerResume {
		t.Fatalf("cancel: %+v %v", run, err)
	}
	if w := rec.take(); len(w) != 1 || w[0] != "schedule org1 tag1=16" {
		t.Fatalf("cancel write: %v", w)
	}
}

func TestScenesRestoreAndRules(t *testing.T) {
	conn := testDB(t)
	ctx := context.Background()
	st := &Store{DB: conn}
	rec := &recorder{fail: map[int]bool{3: true}}
	notified := 0
	e := &Engine{Store: st, Write: rec.write,
		Current: func(tagID int) (interface{}, bool) {
			return map[int]interface{}{1: 19.5, 2: false, 3: "Benvenuti"}[tagID], tagID <= 3
		},
		Notify: func(org int, _, _, _ string) { notified += org }}
	sc, err := st.SaveScene(ctx, 1, &Scene{Name: "Riunione", RestoreOnDeactivate: true, Steps: []SceneStep{
		{TagID: 2, Value: true}, {TagID: 1, Value: 22.0, DelayMs: 20}, {TagID: 3, Value: "Riunione in corso"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.SaveScene(ctx, 1, &Scene{Name: "Bad", Steps: []SceneStep{{TagID: 2, Value: "on"}}}); err == nil {
		t.Fatal("a text value for a BOOL tag accepted")
	}
	if _, err = st.SaveScene(ctx, 1, &Scene{Name: "Cross", Steps: []SceneStep{{TagID: 4, Value: 1.0}}}); err == nil {
		t.Fatal("another organization's tag accepted")
	}
	if SceneOfOrg(ctx, conn, 2, sc.ID) || !SceneOfOrg(ctx, conn, 1, sc.ID) {
		t.Fatal("SceneOfOrg")
	}
	run, err := e.ActivateScene(ctx, 1, sc.ID, TriggerManual, "mario")
	if err != nil {
		t.Fatal(err)
	}
	if w := rec.take(); strings.Join(w, ",") != "scene org1 tag2=true,scene org1 tag1=22,scene org1 tag3=Riunione in corso" {
		t.Fatalf("activation writes: %v", w)
	}
	if run.Status != StatusPartial || notified != 1 {
		t.Fatalf("a failed step: %s, notified %d", run.Status, notified)
	}
	got, _ := st.GetScene(ctx, 1, sc.ID)
	if !got.Active || got.SavedValues[1] != 19.5 || got.Steps[0].Alias != "light" {
		t.Fatalf("scene state: %+v", got)
	}
	if _, err := e.DeactivateScene(ctx, 1, sc.ID, TriggerManual, "mario"); err != nil {
		t.Fatal(err)
	}
	if w := rec.take(); strings.Join(w, ",") != "scene org1 tag2=false,scene org1 tag1=19.5,scene org1 tag3=Benvenuti" {
		t.Fatalf("restore writes: %v", w)
	}
	// A schedule drives the scene; a rule uses it: it cannot be deleted.
	if _, err := st.SaveSchedule(ctx, 1, &Schedule{Name: "Scena", Enabled: true, SceneID: &sc.ID, Program: comfort()}, "admin"); err == nil {
		t.Fatal("a number program driving a scene accepted")
	}
	_, _ = conn.ExecContext(ctx, `INSERT INTO automation_rules (org_id, actions) VALUES (1, $1)`, fmt.Sprintf(`[{"type":"scene","scene_id":%d}]`, sc.ID))
	var ce *ConflictError
	if err := st.DeleteScene(ctx, 1, sc.ID); !errors.As(err, &ce) {
		t.Fatalf("delete a scene in use: %v", err)
	}
	if err := st.DeleteScene(ctx, 2, sc.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rival delete: %v", err)
	}
}

func TestCalendarsInUse(t *testing.T) {
	conn := testDB(t)
	ctx := context.Background()
	st := &Store{DB: conn}
	cal, err := st.SaveCalendar(ctx, 1, &Calendar{Name: "Festività", Entries: Presets()[0].Entries})
	if err != nil {
		t.Fatal(err)
	}
	p := comfort()
	p.Exceptions = []Exception{{Name: "Festivi", CalendarID: cal.ID, Priority: 1}}
	if _, err := st.SaveSchedule(ctx, 2, &Schedule{Name: "Rival", Enabled: true, TagIDs: []int{4}, Program: p}, "x"); err == nil {
		t.Fatal("another organization's calendar accepted")
	}
	if _, err := st.SaveSchedule(ctx, 1, &Schedule{Name: "Uffici", Enabled: true, TagIDs: []int{1}, Program: p}, "x"); err != nil {
		t.Fatal(err)
	}
	got, _ := st.GetCalendar(ctx, 1, cal.ID)
	if got.UsedBy != 1 {
		t.Fatalf("used by %d", got.UsedBy)
	}
	var ce *ConflictError
	if err := st.DeleteCalendar(ctx, 1, cal.ID); !errors.As(err, &ce) {
		t.Fatalf("delete a calendar in use: %v", err)
	}
}
