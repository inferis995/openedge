package shiftlog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/chain"
	"github.com/ralph/industrial-edge-middleware/internal/db"
)

// testDB is a schema of its own on OPENEDGE_TEST_DSN with organization 1,
// its site 1 and a tag, and a shift running all day every day.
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
	schema := fmt.Sprintf("shiftlog_test_%d", time.Now().UnixNano())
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
	t.Cleanup(func() { _ = conn.Close() })
	for _, q := range []string{
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT, timezone TEXT)`,
		`CREATE TABLE organization_modules (org_id INT, module_key TEXT, enabled BOOLEAN)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT, timezone TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT, driver_type TEXT)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, alias TEXT, code TEXT, data_type TEXT)`,
		`CREATE TABLE shifts (id SERIAL PRIMARY KEY, org_id INT, name TEXT, start_time TIME, end_time TIME, weekdays INT[], active BOOLEAN)`,
		`INSERT INTO organizations (name, timezone) VALUES ('plant', 'Europe/Rome'), ('rival', 'Europe/Rome')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'centrale'), (2, 'altra')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'sala')`,
		`INSERT INTO gateways (area_id, name, driver_type) VALUES (1, 'rtu', 'iec104')`,
		`INSERT INTO tags (gateway_id, alias) VALUES (1, 'interruttore')`,
		`INSERT INTO shifts (org_id, name, start_time, end_time, weekdays, active) VALUES (1, 'Giorno', '00:00', '23:59:59', '{0,1,2,3,4,5,6}', true)`,
	} {
		if _, err = conn.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	db.MigrateShiftLogSOE(ctx, conn)
	db.MigrateShiftLogSOE(ctx, conn) // idempotent
	return conn
}

func intp(v int) *int { return &v }

//nolint:gocyclo // one scenario against Postgres, step by step
func TestLogbookAppendOnlyCorrectionsAndHandover(t *testing.T) {
	conn := testDB(t)
	ctx := context.Background()
	s := &Store{DB: conn}
	mario, luigi := intp(10), intp(11)

	note, err := s.Append(ctx, 1, &NewEntry{Kind: KindNote, Category: "manutenzione", Text: "Sostituito filtro pompa P2",
		SiteID: intp(1), Links: []Link{{Type: "tag", ID: 1}}, AuthorID: mario, Author: "mario", Via: "web"})
	if err != nil {
		t.Fatal(err)
	}
	if note.Seq != 1 || note.PrevHash != chain.GenesisHash || note.ShiftName != "Giorno" {
		t.Fatalf("first entry: seq %d prev %s shift %q", note.Seq, note.PrevHash, note.ShiftName)
	}
	// Another organization's tag cannot be linked; another organization's site neither.
	if _, err = s.Append(ctx, 2, &NewEntry{Kind: KindNote, Text: "x", Links: []Link{{Type: "tag", ID: 1}}, Author: "x"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("foreign link: %v", err)
	}

	// Append-only: the database refuses a change and a removal.
	if _, err = conn.ExecContext(ctx, `UPDATE shift_log_entries SET text = 'nulla' WHERE id = $1`, note.ID); err == nil {
		t.Fatal("an UPDATE went through")
	}
	if _, err = conn.ExecContext(ctx, `DELETE FROM shift_log_entries WHERE id = $1`, note.ID); err == nil {
		t.Fatal("a DELETE went through")
	}

	// A correction is a new entry linked to the one it corrects.
	ref := note.ID
	corr, err := s.Append(ctx, 1, &NewEntry{Kind: KindCorrection, Category: "manutenzione", Text: "Era la pompa P3", RefID: &ref,
		AuthorID: mario, Author: "mario", Via: "web"})
	if err != nil {
		t.Fatal(err)
	}
	if corr.Seq != 2 || corr.PrevHash != note.Hash || corr.SiteID == nil || *corr.SiteID != 1 {
		t.Fatalf("correction: seq %d, linked %v, site %v", corr.Seq, corr.PrevHash == note.Hash, corr.SiteID)
	}
	thread, err := s.Thread(ctx, 1, note.ID)
	if err != nil || len(thread) != 2 || len(thread[0].CorrectedBy) != 1 || thread[0].CorrectedBy[0] != corr.ID {
		t.Fatalf("thread: %v %+v", err, thread)
	}
	if _, err = s.Append(ctx, 1, &NewEntry{Kind: KindCorrection, Text: "x", Author: "mario"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a correction without ref: %v", err)
	}

	// Handover: Mario hands over, he cannot acknowledge it himself, Luigi does, once.
	ho, err := s.Append(ctx, 1, &NewEntry{Kind: KindHandover, Text: "Turno tranquillo", OpenItems: []string{" Verificare P3 ", ""},
		SiteID: intp(1), AuthorID: mario, Author: "mario", Via: "web"})
	if err != nil {
		t.Fatal(err)
	}
	if ho.Category != "consegna" || len(ho.OpenItems) != 1 || ho.OpenItems[0] != "Verificare P3" {
		t.Fatalf("handover: %+v", ho)
	}
	pending, _ := s.List(ctx, 1, &Filter{PendingOnly: true})
	if len(pending) != 1 || pending[0].ID != ho.ID {
		t.Fatalf("pending: %+v", pending)
	}
	hid := ho.ID
	if _, err = s.Append(ctx, 1, &NewEntry{Kind: KindAck, RefID: &hid, AuthorID: mario, Author: "mario"}); !errors.Is(err, ErrSelfAck) {
		t.Fatalf("self acknowledgement: %v", err)
	}
	ack, err := s.Append(ctx, 1, &NewEntry{Kind: KindAck, RefID: &hid, Text: "Preso in carico", AuthorID: luigi, Author: "luigi", Via: "web"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Append(ctx, 1, &NewEntry{Kind: KindAck, RefID: &hid, AuthorID: intp(12), Author: "anna"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("second acknowledgement: %v", err)
	}
	// Acknowledging something that is not a handover.
	if _, err = s.Append(ctx, 1, &NewEntry{Kind: KindAck, RefID: &ref, AuthorID: luigi, Author: "luigi"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("ack of a note: %v", err)
	}
	got, err := s.Get(ctx, 1, ho.ID)
	if err != nil || got.Ack == nil || got.Ack.By != "luigi" || got.Ack.EntryID != ack.ID {
		t.Fatalf("handover read back: %v %+v", err, got)
	}
	if pending, _ = s.List(ctx, 1, &Filter{PendingOnly: true}); len(pending) != 0 {
		t.Fatalf("still pending: %+v", pending)
	}
	// Search reads the open items too.
	if found, _ := s.List(ctx, 1, &Filter{Text: "verificare"}); len(found) != 1 || found[0].ID != ho.ID {
		t.Fatalf("search: %+v", found)
	}

	// The same automatic event is written once.
	auto := &NewEntry{Kind: KindAuto, Category: "allarme", Text: "Allarme critico", Source: "alarm:7:raise", Author: "system", Via: "system"}
	a1, err := s.Append(ctx, 1, auto)
	if err != nil {
		t.Fatal(err)
	}
	a2, err := s.Append(ctx, 1, &NewEntry{Kind: KindAuto, Category: "allarme", Text: "Allarme critico", Source: "alarm:7:raise", Author: "system"})
	if err != nil || a2.ID != a1.ID {
		t.Fatalf("duplicate automatic entry: %v %d %d", err, a1.ID, a2.ID)
	}

	// The chain holds; altering a row behind the trigger's back is found.
	res, err := s.Verify(ctx, 1)
	if err != nil || !res.OK || res.Checked != 5 || res.HeadSeq != 5 {
		t.Fatalf("verify: %v %+v", err, res)
	}
	if _, err = conn.ExecContext(ctx, `ALTER TABLE shift_log_entries DISABLE TRIGGER shift_log_entries_append_only`); err != nil {
		t.Fatal(err)
	}
	if _, err = conn.ExecContext(ctx, `UPDATE shift_log_entries SET text = 'Turno pessimo' WHERE id = $1`, ho.ID); err != nil {
		t.Fatal(err)
	}
	res, err = s.Verify(ctx, 1)
	if err != nil || res.OK || res.Broken == nil || res.Broken.Kind != chain.BrokenHash || res.Broken.ID != ho.ID {
		t.Fatalf("tampered: %v %+v", err, res)
	}
	if _, err = conn.ExecContext(ctx, `DELETE FROM shift_log_entries WHERE id = $1`, corr.ID); err != nil {
		t.Fatal(err)
	}
	res, _ = s.Verify(ctx, 1)
	if res.OK || res.Broken.Kind != chain.BrokenSequence || res.Broken.Seq != 3 {
		t.Fatalf("removed entry: %+v", res.Broken)
	}
}

func TestAutoEntriesFromAuditAndAlarms(t *testing.T) {
	st := DefaultSettings()
	uid := 3
	in := AutoFromAudit(&st, &AuditRecord{Seq: 42, At: time.Now(), UserID: &uid, Username: "mario", Action: "tag.write",
		Details: map[string]interface{}{"tag_id": 5.0, "code": "SP1", "value": 12.5}})
	if in == nil || in.Source != "audit:42" || in.Category != "evento" || len(in.Links) != 1 || in.Text != "Scrittura manuale: SP1, valore 12,5 (mario)" {
		t.Fatalf("manual write: %+v", in)
	}
	// A rule's write (no user) is not a manual write.
	if in = AutoFromAudit(&st, &AuditRecord{Seq: 43, Action: "tag.write", Username: "rule:org-1"}); in != nil {
		t.Fatalf("rule write: %+v", in)
	}
	st.AutoInterlocks = false
	if in = AutoFromAudit(&st, &AuditRecord{Seq: 44, Action: "interlock.bypass", UserID: &uid}); in != nil {
		t.Fatal("bypass with interlocks off")
	}
	if in = AutoFromAlarm(&st, &AlarmRecord{ID: 9, TagID: 5, Type: "high", Severity: "critical", Transition: "raise", Alias: "P1", Message: "pressione alta"}); in == nil || in.Source != "alarm:9:raise" || in.Text != "Allarme critico: P1, pressione alta" {
		t.Fatalf("critical: %+v", in)
	}
	if in = AutoFromAlarm(&st, &AlarmRecord{ID: 9, Severity: "warning", Transition: "raise"}); in != nil {
		t.Fatal("a warning is not logged")
	}
	if in = AutoFromAlarm(&st, &AlarmRecord{ID: 9, Severity: "warning", Transition: "ack", By: "luigi"}); in == nil || in.Source != "alarm:9:ack" {
		t.Fatalf("ack: %+v", in)
	}
}

func TestFollowerWritesAutomaticEntriesOnce(t *testing.T) {
	conn := testDB(t)
	ctx := context.Background()
	for _, q := range []string{
		`CREATE TABLE audit_logs (id SERIAL PRIMARY KEY, org_id INT, chain_seq BIGINT, pre_existing BOOLEAN NOT NULL DEFAULT false, created_at TIMESTAMPTZ DEFAULT NOW(),
			user_id INT, username TEXT, action TEXT, details JSONB, success BOOLEAN)`,
		`CREATE TABLE alarm_events (id SERIAL, tag_id INT, alarm_type TEXT, severity TEXT, message TEXT, trigger_time TIMESTAMPTZ,
			clear_time TIMESTAMPTZ, ack_time TIMESTAMPTZ, bg_ack_user TEXT, ack_comment TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE interlocks (id INT PRIMARY KEY, name TEXT)`,
		`INSERT INTO interlocks VALUES (2, 'Blocco pompa')`,
		`INSERT INTO audit_logs (org_id, chain_seq, user_id, username, action, details, success) VALUES (1, 1, 3, 'mario', 'tag.write', '{"tag_id": 1}', true)`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	t0 := time.Now().Add(-time.Hour).Truncate(time.Second)
	clock := t0
	s := &Store{DB: conn, Now: func() time.Time { return clock }}
	f := &Follower{Store: s}
	// The first pass starts from here: the write already audited is not back-filled.
	if err := f.Follow(ctx, 1); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO audit_logs (org_id, chain_seq, user_id, username, action, details, success) VALUES
			(1, 2, 3, 'mario', 'tag.write', '{"tag_id": 1, "code": "SP1", "value": 42}', true),
			(1, 3, NULL, 'rule:org-1', 'tag.write', '{"tag_id": 1}', true),
			(1, 4, 3, 'mario', 'interlock.bypass', '{"interlock_id": 2, "reason": "taratura"}', true),
			(1, 5, 3, 'mario', 'user.login', '{}', true)`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO alarm_events (tag_id, alarm_type, severity, message, trigger_time, ack_time, bg_ack_user, ack_comment)
		VALUES (1, 'high', 'critical', 'Pressione alta', $1, $2, 'luigi', 'visto'), (1, 'high', 'warning', 'lieve', $1, NULL, NULL, '')`,
		t0.Add(time.Second), t0.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	clock = t0.Add(10 * time.Second)
	for i := 0; i < 2; i++ { // twice: nothing written again
		if err := f.Follow(ctx, 1); err != nil {
			t.Fatal(err)
		}
	}
	list, err := s.List(ctx, 1, &Filter{Kind: KindAuto, From: &time.Time{}, Ascending: true})
	if err != nil {
		t.Fatal(err)
	}
	var sources []string
	for _, e := range list {
		sources = append(sources, e.Source)
	}
	want := "alarm:1:raise alarm:1:ack audit:2 audit:4" // in the order they happened
	if strings.Join(sources, " ") != want {
		t.Fatalf("automatic entries %v, want %s", sources, want)
	}
	if got := list[1].Text; !strings.HasPrefix(got, "Allarme confermato: ") {
		t.Errorf("confirmation: %q", got)
	}
	if got, want := list[3].Text, "Bypass interblocco: Blocco pompa, motivo: taratura (mario)"; got != want {
		t.Errorf("bypass %q, want %q", got, want)
	}
	if res, _ := s.Verify(ctx, 1); !res.OK {
		t.Fatalf("chain: %+v", res)
	}
}
