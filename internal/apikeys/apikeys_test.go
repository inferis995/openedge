package apikeys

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

	"github.com/ralph/industrial-edge-middleware/internal/db"
)

// testDB has the tables as they were before keys had scopes, with two keys of
// that time: a box's (1) and one with no box behind it (2).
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
	schema := fmt.Sprintf("apikeys_test_%d", time.Now().UnixNano())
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
	d, err := sql.Open("postgres", dsn+sep+"search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	for _, q := range []string{
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT)`,
		`CREATE TABLE users (id SERIAL PRIMARY KEY, org_id INT REFERENCES organizations(id), role TEXT)`,
		`CREATE TABLE edge_agents (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
		`CREATE TABLE org_api_keys (id SERIAL PRIMARY KEY, org_id INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name TEXT NOT NULL DEFAULT 'default', key_prefix TEXT NOT NULL, key_hash TEXT NOT NULL, created_at TIMESTAMPTZ DEFAULT NOW(),
			last_used_at TIMESTAMPTZ, revoked_at TIMESTAMPTZ, edge_agent_id INT REFERENCES edge_agents(id) ON DELETE SET NULL)`,
		`INSERT INTO organizations (name) VALUES ('One'), ('Two')`,
		`INSERT INTO users (org_id, role) VALUES (NULL, 'admin'), (1, 'admin'), (1, 'user'), (1, 'admin')`,
		`INSERT INTO edge_agents (org_id, name) VALUES (1, 'Hall box')`,
		`INSERT INTO org_api_keys (org_id, name, key_prefix, key_hash, edge_agent_id) VALUES (1, 'old box', 'oe_1', '` + hash("oe_1_a") + `', 1),
			(1, 'old key', 'oe_2', '` + hash("oe_2_b") + `', NULL)`,
	} {
		if _, err := d.ExecContext(context.Background(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.MigrateAPIKeys(context.Background(), d)
	db.MigrateAPIKeys(context.Background(), d)
	return d
}

func TestKeysOpenOnlyWhatTheyAreFor(t *testing.T) {
	d := testDB(t)
	ctx := t.Context()
	k := &Key{OrgID: 2, Name: "  Calendar ", Scopes: []string{Occupancy, Occupancy}, CreatedBy: "anna"}
	text, err := Create(ctx, d, k)
	if err != nil || k.ID == 0 || k.Name != "Calendar" || len(k.Scopes) != 1 || !strings.HasPrefix(text, k.Prefix+"_") {
		t.Fatalf("%q %+v %v", text, k, err)
	}
	opens := func(text, scope string) error {
		_, err := Check(ctx, d, text, scope)
		return err
	}
	var wrong *ScopeError
	if got, err := Check(ctx, d, text, Occupancy); err != nil || got.OrgID != 2 || got.AgentID != 0 {
		t.Errorf("%+v %v", got, err)
	}
	// A calendar's key must not read a box's configuration, which has passwords.
	if err := opens(text, Edge); !errors.As(err, &wrong) || !strings.Contains(err.Error(), "occupancy") {
		t.Errorf("a calendar's key on a box's routes: %v", err)
	}
	for _, not := range []string{"", "x", "oe_1", k.Prefix, text + "0", strings.Replace(text, "oe_", "xx_", 1), k.Prefix + "_" + strings.Repeat("0", 32)} {
		if err := opens(not, Occupancy); !errors.Is(err, ErrUnknown) {
			t.Errorf("%q: %v", not, err)
		}
	}

	// Somebody else's key is not there to revoke.
	if _, err := Revoke(ctx, d, 1, k.ID); !errors.Is(err, ErrUnknown) {
		t.Errorf("another organization's key: %v", err)
	}
	if got, err := Revoke(ctx, d, 2, k.ID); err != nil || got.Name != "Calendar" || got.Prefix != k.Prefix {
		t.Errorf("%+v %v", got, err)
	}
	if err := opens(text, Occupancy); !errors.Is(err, ErrUnknown) {
		t.Errorf("a revoked key: %v", err)
	}
	if list, err := List(ctx, d, 2); err != nil || len(list) != 0 {
		t.Errorf("%+v %v", list, err)
	}
}

// The keys made before there were scopes: a box's opens what a box needs, the
// others what they opened.
func TestKeysFromBefore(t *testing.T) {
	d := testDB(t)
	ctx := t.Context()
	if got, err := Check(ctx, d, "oe_1_a", Edge); err != nil || got.AgentID != 1 {
		t.Errorf("a box's: %+v %v", got, err)
	}
	var wrong *ScopeError
	if _, err := Check(ctx, d, "oe_1_a", Occupancy); !errors.As(err, &wrong) {
		t.Errorf("a box's on a calendar's route: %v", err)
	}
	for _, scope := range Scopes {
		if _, err := Check(ctx, d, "oe_2_b", scope); err != nil {
			t.Errorf("without a box, %s: %v", scope, err)
		}
	}
}

func TestKeysThatCannotBeMade(t *testing.T) {
	d := testDB(t)
	past := time.Now().Add(-time.Minute)
	for name, k := range map[string]*Key{
		"no name":     {OrgID: 1, Name: " ", Scopes: []string{Edge}},
		"long name":   {OrgID: 1, Name: strings.Repeat("x", 101), Scopes: []string{Edge}},
		"no scope":    {OrgID: 1, Name: "x"},
		"odd scope":   {OrgID: 1, Name: "x", Scopes: []string{Edge, "everything"}},
		"in the past": {OrgID: 1, Name: "x", Scopes: []string{Edge}, ExpiresAt: &past},
	} {
		var bad *InvalidError
		if text, err := Create(t.Context(), d, k); !errors.As(err, &bad) || text != "" {
			t.Errorf("%s: %v", name, err)
		}
	}
}

const day = 24 * time.Hour

// expiring is an organization's key with the notices about its end.
type expiring struct {
	t       *testing.T
	d       *sql.DB
	k       *Key
	text    string
	notices []*Notice
	fail    error
}

func newExpiring(t *testing.T) *expiring {
	end := time.Now().AddDate(1, 0, 0)
	e := &expiring{t: t, d: testDB(t), k: &Key{OrgID: 1, Name: "Panel", Scopes: []string{SpecialSystems}, ExpiresAt: &end}}
	var err error
	if e.text, err = Create(t.Context(), e.d, e.k); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *expiring) exec(q string, args ...any) {
	e.t.Helper()
	if _, err := e.d.ExecContext(e.t.Context(), q, args...); err != nil {
		e.t.Fatal(err)
	}
}

// move has the key made and ending at these times from now.
func (e *expiring) move(created, ends time.Duration) {
	e.t.Helper()
	e.exec(`UPDATE org_api_keys SET created_at = $2, expires_at = $3 WHERE id = $1`, e.k.ID, time.Now().Add(created), time.Now().Add(ends))
}

func (e *expiring) warn(want int) {
	e.t.Helper()
	e.notices = nil
	_, err := Warn(e.t.Context(), e.d, func(context.Context, int) *time.Location { return time.UTC }, func(_ context.Context, n *Notice) error {
		if e.fail == nil {
			e.notices = append(e.notices, n)
		}
		return e.fail
	})
	if !errors.Is(err, e.fail) || len(e.notices) != want {
		e.t.Fatalf("%d notices, want %d (%v)", len(e.notices), want, err)
	}
}

func TestNoticeOfTheEnd(t *testing.T) {
	e := newExpiring(t)
	e.warn(0) // a year to go

	e.move(-300*day, 13*day)
	e.fail = errors.New("no mail today")
	e.warn(0)
	e.fail = nil
	e.warn(1) // what could not be sent is sent later
	n := e.notices[0]
	if n.OrgID != 1 || fmt.Sprint(n.UserIDs) != "[2 4]" || len(n.Keys) != 1 || !strings.Contains(n.Subject(), "«Panel» scade il ") {
		t.Errorf("%+v\n%s", n, n.Subject())
	}
	if b := n.Body(); !strings.Contains(b, e.k.Prefix) || !strings.Contains(b, "mai usata") || strings.Contains(b, e.text) {
		t.Error(b)
	}
	e.warn(0) // once

	// The last call; a server that was off for the first one sends only this.
	e.move(-300*day, 36*time.Hour)
	e.warn(1)
	e.warn(0)
	e.exec(`UPDATE org_api_keys SET warned_days = NULL`)
	e.warn(1)
	e.warn(0)
	e.move(-300*day, -time.Minute)
	e.warn(0)

	// A key for a week was made knowing it; an organization without an
	// administrator has the platform's.
	week := time.Now().Add(7 * day)
	if _, err := Create(t.Context(), e.d, &Key{OrgID: 2, Name: "Trial", Scopes: []string{Edge}, ExpiresAt: &week}); err != nil {
		t.Fatal(err)
	}
	e.warn(0)
	e.exec(`UPDATE org_api_keys SET created_at = NOW() - INTERVAL '5 days', expires_at = NOW() + INTERVAL '1 day' WHERE org_id = 2`)
	e.warn(1)
	if fmt.Sprint(e.notices[0].UserIDs) != "[1]" {
		t.Errorf("told %v", e.notices[0].UserIDs)
	}
}

func TestKeysEnd(t *testing.T) {
	e := newExpiring(t)
	ctx := t.Context()
	e.move(-300*day, 13*day)
	if _, err := Check(ctx, e.d, e.text, SpecialSystems); err != nil {
		t.Errorf("before the end: %v", err)
	}
	if list, err := List(ctx, e.d, 1); err != nil || !list[2].ExpiresSoon || list[0].ExpiresSoon || list[2].Expired {
		t.Errorf("%+v %v", list, err)
	}
	e.move(-300*day, -time.Minute)
	var expired *ExpiredError
	if _, err := Check(ctx, e.d, e.text, SpecialSystems); !errors.As(err, &expired) {
		t.Errorf("after the end: %v", err)
	}
	list, err := List(ctx, e.d, 1)
	if err != nil || len(list) != 3 {
		t.Fatalf("%+v %v", list, err)
	}
	for i := range list {
		if l := &list[i]; l.Expired != (l.ID == e.k.ID) || (l.LastUsedAt != nil) != (l.ID == e.k.ID) || (l.AgentName == "Hall box") != (l.ID == 1) {
			t.Errorf("%+v", l)
		}
	}
}
