package push

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/db"
)

// testDB makes, in a schema of its own on OPENEDGE_TEST_DSN, the plant
// tables push reads and its own tables (the real migration).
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
	schema := fmt.Sprintf("push_test_%d", time.Now().UnixNano())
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
	d.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = d.Close() })
	for _, q := range []string{
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT)`,
		`CREATE TABLE users (id SERIAL PRIMARY KEY, username TEXT, role TEXT, org_id INT)`,
		`CREATE TABLE user_sites (user_id INT, site_id INT)`,
		`CREATE TABLE user_areas (user_id INT, area_id INT)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, alias TEXT)`,
		`CREATE TABLE assets (id SERIAL PRIMARY KEY)`,
		`CREATE TABLE alarm_events (id SERIAL PRIMARY KEY, tag_id INT, status TEXT)`,
		`INSERT INTO organizations (name) VALUES ('A'), ('B')`,
		`INSERT INTO users (username, role, org_id) VALUES ('op-a', 'user', 1), ('op-b', 'user', 2), ('root', 'admin', NULL), ('admin-a', 'admin', 1)`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'sa'), (2, 'sb')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'aa'), (2, 'ab')`,
		`INSERT INTO gateways (area_id, name) VALUES (1, 'ga'), (2, 'gb')`,
		`INSERT INTO tags (gateway_id, alias) VALUES (1, 'ta'), (2, 'tb')`,
		`INSERT INTO alarm_events (tag_id, status) VALUES (1, 'ACTIVE'), (2, 'ACTIVE')`,
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.MigrateMobile(ctx, d)
	return d
}

func TestEnsureVAPIDStoresTheKeyEncrypted(t *testing.T) {
	d := testDB(t)
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	ctx := context.Background()
	v1, err := EnsureVAPID(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := EnsureVAPID(ctx, d)
	if err != nil || v2.Public != v1.Public || v2.Private != v1.Private {
		t.Fatalf("a second start must keep the pair: %v", err)
	}
	var stored string
	_ = d.QueryRowContext(ctx, `SELECT private_key FROM push_vapid`).Scan(&stored)
	if !strings.HasPrefix(stored, sealedPrefix) || strings.Contains(stored, v1.Private) {
		t.Fatalf("private key stored in the clear: %q", stored)
	}
	t.Setenv("ENCRYPTION_KEY", "fedcba9876543210fedcba9876543210")
	if _, err := EnsureVAPID(ctx, d); err == nil || !strings.Contains(err.Error(), "ENCRYPTION_KEY") {
		t.Fatalf("another key must fail loudly, got %v", err)
	}
}

func newTestService(t *testing.T, d *sql.DB) (*Service, *fakePushService) {
	t.Helper()
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	v, err := EnsureVAPID(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	f := newFakePushService(t, v.Public)
	t.Setenv("OPENEDGE_PUSH_ALLOWED_ENDPOINTS", f.srv.URL+"/")
	return NewServiceWithKeys(d, v, nil), f
}

func TestSubscriptionsAreTheUsersOwn(t *testing.T) {
	d := testDB(t)
	s, f := newTestService(t, d)
	ctx := context.Background()
	phone := f.subscription(t, "phone")
	id, err := s.Subscribe(ctx, 1, phone)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := s.Subscribe(ctx, 1, phone); err != nil || again != id {
		t.Fatalf("subscribing twice must refresh the row: %d %v", again, err)
	}
	if list, _ := s.List(ctx, 2); len(list) != 0 {
		t.Fatal("another user sees the device")
	}
	if ok, _ := s.Unsubscribe(ctx, 2, id); ok {
		t.Fatal("another user removed the device")
	}
	// The same phone signs in as user 2: the subscription moves.
	if _, err := s.Subscribe(ctx, 2, phone); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.List(ctx, 1); len(list) != 0 {
		t.Fatal("the previous user still holds the device")
	}
	if ok, _ := s.UnsubscribeEndpoint(ctx, 2, phone.Endpoint); !ok {
		t.Fatal("unsubscribe by endpoint")
	}
	if _, err := s.Subscribe(ctx, 1, &Subscription{Endpoint: "https://evil.example.com/x", P256dh: phone.P256dh, Auth: phone.Auth}); err == nil {
		t.Fatal("an endpoint that is no push service was stored")
	}
	for i := 0; i < MaxDevicesPerUser; i++ {
		if _, err := s.Subscribe(ctx, 3, f.subscription(t, fmt.Sprintf("d%d", i))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Subscribe(ctx, 3, f.subscription(t, "one-too-many")); err != ErrTooManyDevices {
		t.Fatalf("device limit: %v", err)
	}
}

func TestDeliverHonoursOrganizationsPreferencesAndExpiry(t *testing.T) {
	d := testDB(t)
	s, f := newTestService(t, d)
	ctx := context.Background()
	must := func(_ int64, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.Subscribe(ctx, 1, f.subscription(t, "op-a")))    // org A
	must(s.Subscribe(ctx, 2, f.subscription(t, "op-b")))    // org B
	must(s.Subscribe(ctx, 3, f.subscription(t, "root")))    // global admin
	must(s.Subscribe(ctx, 4, f.subscription(t, "admin-a"))) // org A admin
	gone := f.subscription(t, "gone")                       // org A, expired
	must(s.Subscribe(ctx, 1, gone))
	if _, err := s.SetPreferences(ctx, 4, &Preferences{Enabled: true, MinSeverity: "critical"}); err != nil {
		t.Fatal(err)
	}

	// Alarm 1 is org A's; the event does not say so (OrgID 0): the service
	// finds it from the alarm row.
	rep, err := s.Deliver(ctx, &Alert{AlarmID: 1, TagAlias: "ta", Severity: "warning", Status: "ACTIVE", Description: "high"})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Sent != 2 || rep.Removed != 1 || rep.Skipped != 1 {
		t.Fatalf("report %+v: want op-a and root sent, gone removed, admin-a filtered", rep)
	}
	paths := map[string]Payload{}
	for _, r := range f.received() {
		paths[r.path] = r.payload
	}
	if _, ok := paths["/push/op-b"]; ok {
		t.Fatal("org B's user received org A's alarm")
	}
	if p, ok := paths["/push/op-a"]; !ok || p.URL != "/alarms/1" || p.AlarmID != 1 {
		t.Fatalf("op-a got %+v", paths)
	}
	if _, ok := paths["/push/root"]; !ok {
		t.Fatal("the global administrator sees every organization's alarms")
	}
	var left int
	_ = d.QueryRowContext(ctx, `SELECT count(*) FROM push_subscriptions WHERE endpoint = $1`, gone.Endpoint).Scan(&left)
	if left != 0 {
		t.Fatal("a 410 must delete the subscription")
	}
	var lastOK sql.NullTime
	_ = d.QueryRowContext(ctx, `SELECT last_success_at FROM push_subscriptions WHERE user_id = 1`).Scan(&lastOK)
	if !lastOK.Valid {
		t.Fatal("a delivered push records its success")
	}
}

// An escalation of the alarm workflow names its users: their devices get it
// whatever their preferences, nobody else's do, never another organization's.
func TestDeliverToTheUsersOfAnEscalation(t *testing.T) {
	d := testDB(t)
	s, f := newTestService(t, d)
	ctx := context.Background()
	for uid, name := range map[int]string{1: "op-a", 2: "op-b", 4: "admin-a"} {
		if _, err := s.Subscribe(ctx, uid, f.subscription(t, name)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.SetPreferences(ctx, 4, &Preferences{Enabled: true, MinSeverity: "critical"}); err != nil {
		t.Fatal(err)
	}
	rep, err := s.Deliver(ctx, &Alert{AlarmID: 1, TagAlias: "ta", Severity: "warning", Status: "ACTIVE", UserIDs: []int{4, 2}})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, r := range f.received() {
		got[r.path] = true
	}
	if rep.Sent != 1 || !got["/push/admin-a"] || got["/push/op-a"] || got["/push/op-b"] {
		t.Fatalf("report %+v, received %v: want admin-a only", rep, got)
	}
}

// Who is limited to some sites or areas is told of the alarms of those, also
// when an escalation names them.
func TestDeliverWithinTheUsersOwnAreas(t *testing.T) {
	d := testDB(t)
	s, f := newTestService(t, d)
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO areas (id, site_id, name) VALUES (30, 1, 'other')`,
		`INSERT INTO sites (id, org_id, name) VALUES (30, 1, 'other')`,
		`INSERT INTO users (id, username, role, org_id) VALUES (11, 'site', 'user', 1), (12, 'other-site', 'user', 1),
			(13, 'area', 'user', 1), (14, 'other-area', 'user', 1), (15, 'neither', 'user', 1)`,
		`INSERT INTO user_sites VALUES (11, 1), (12, 30), (15, 30)`,
		`INSERT INTO user_areas VALUES (13, 1), (14, 30), (15, 1)`,
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	for uid, name := range map[int]string{1: "everything", 11: "site", 12: "other-site", 13: "area", 14: "other-area", 15: "neither"} {
		if _, err := s.Subscribe(ctx, uid, f.subscription(t, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		alert Alert
		want  string
	}{
		{Alert{AlarmID: 1, TagAlias: "ta", Severity: "critical", Status: "ACTIVE"}, "/push/area /push/everything /push/site"},
		{Alert{AlarmID: 1, TagAlias: "ta", Severity: "critical", Status: "ACTIVE", UserIDs: []int{13, 14}}, "/push/area"},
		{Alert{OrgID: 1, TagAlias: "about no place", Severity: "critical", Status: "ACTIVE"}, "/push/everything"},
	} {
		before := len(f.received())
		if _, err := s.Deliver(ctx, &tc.alert); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range f.received()[before:] {
			got = append(got, r.path)
		}
		slices.Sort(got)
		if strings.Join(got, " ") != tc.want {
			t.Errorf("%+v went to %v, want %s", tc.alert, got, tc.want)
		}
	}
}

// A platform event (a gateway down, the database in trouble) has no
// organization: global administrators only. The test button reaches the
// caller's devices whatever their preferences.
func TestPlatformEventsAndTestPush(t *testing.T) {
	d := testDB(t)
	s, f := newTestService(t, d)
	ctx := context.Background()
	for uid, name := range map[int]string{1: "op-a", 3: "root", 4: "admin-a"} {
		if _, err := s.Subscribe(ctx, uid, f.subscription(t, name)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.SetPreferences(ctx, 4, &Preferences{Enabled: true, MinSeverity: "critical"}); err != nil {
		t.Fatal(err)
	}
	rep, err := s.Deliver(ctx, &Alert{TagAlias: "sistema/database/x", Severity: "critical", Status: "ACTIVE"})
	if err != nil || rep.Sent != 1 {
		t.Fatalf("platform event: %+v %v", rep, err)
	}
	if got := f.received(); len(got) != 1 || got[0].path != "/push/root" {
		t.Fatalf("platform event went to %+v", got)
	}
	res, err := s.SendTest(ctx, 4, 0)
	if err != nil || len(res) != 1 || !res[0].OK {
		t.Fatalf("test push: %+v %v", res, err)
	}
}
