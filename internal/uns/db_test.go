package uns

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

// testDB makes, in a schema of its own on OPENEDGE_TEST_DSN, the tables the
// namespace reads.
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
	schema := fmt.Sprintf("uns_test_%d", time.Now().UnixNano())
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
	t.Cleanup(func() { _ = db.Close() })
	for _, q := range []string{
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT, driver_type TEXT DEFAULT 'MODBUS_TCP')`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, alias TEXT, code TEXT DEFAULT '', data_type TEXT DEFAULT 'REAL',
			eu_unit TEXT, historize BOOL DEFAULT true, historize_deadband FLOAT8, historize_mode TEXT DEFAULT 'change', historize_min_interval_ms INT DEFAULT 0, historize_max_interval_s INT, scan_rate_ms INT, publish_deadband FLOAT8,
			trend_line TEXT DEFAULT 'auto', value_labels JSONB,
			scaling_enabled BOOL,
			scaling_eu_min FLOAT8, scaling_eu_max FLOAT8, eu_decimals INT)`,
		`CREATE TABLE assets (id SERIAL PRIMARY KEY, org_id INT, name TEXT, description TEXT DEFAULT '',
			area_id INT, line TEXT NOT NULL DEFAULT '', equipment_type TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE asset_tags (asset_id INT, tag_id INT)`,
		`CREATE TABLE uns_topic_pins (tag_id INT PRIMARY KEY, topic TEXT NOT NULL)`,
		`INSERT INTO organizations (name) VALUES ('Acme'), ('Rival')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'Plant'), (2, 'Plant')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'Line'), (2, 'Line'), (1, 'Hall B')`,
		`INSERT INTO gateways (area_id, name) VALUES (1, 'GW 1'), (2, 'GW 1'), (3, 'GW 2')`,
		`INSERT INTO tags (gateway_id, alias) VALUES (1, 'Supply Temp'), (2, 'Supply Temp'), (1, 'Pressure')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return db
}

// A value counts only on its own tag's topic: another organization's tag id
// published under one's own tree is refused.
func TestDirectoryChecksTheTopicIsTheTags(t *testing.T) {
	db := testDB(t)
	d := NewDirectory(db)
	d.MissRetry = 0
	own := "uns/1/plant/line/_unassigned/gw-1/supply-temp"
	if tg, ok := d.Check(1, own); !ok || tg.OrgID != 1 {
		t.Fatalf("own tag: %+v %v", tg, ok)
	}
	if _, ok := d.Check(2, own); ok {
		t.Error("Rival's tag accepted on Acme's topic")
	}
	if _, ok := d.Check(2, "uns/1/plant/line/_unassigned/gw-1/supply-temp"); ok {
		t.Error("Rival's tag accepted under Acme's organization")
	}
	if _, ok := d.Check(99, own); ok {
		t.Error("a tag that does not exist accepted")
	}
	// Renamed: its new topic is taken (re-read on the miss).
	if _, err := db.ExecContext(context.Background(), `UPDATE tags SET alias = 'Mandata' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if _, ok := d.Check(1, "uns/1/plant/line/_unassigned/gw-1/mandata"); !ok {
		t.Error("the renamed tag's new topic refused")
	}
	// What was sent before is still its, for the history: whose it is depends
	// on the organization alone.
	if _, ok := d.Check(1, own); ok {
		t.Error("the topic it had taken for its own")
	}
	if tg, err := d.Owner(1, own); err != nil || tg == nil || tg.ID != 1 {
		t.Errorf("the owner of a value sent before the rename: %+v %v", tg, err)
	}
	if tg, err := d.Owner(2, own); err != nil || tg != nil {
		t.Errorf("Rival's tag owns a value of Acme's: %+v %v", tg, err)
	}
	if tg, ok := d.ByTopic("uns/1/plant/line/_unassigned/gw-1/mandata"); !ok || tg.ID != 1 {
		t.Errorf("by topic: %+v %v", tg, ok)
	}
}

// A tag created just after the organization was loaded is found at once,
// however recent the load: its first values must not be refused (a value
// that rarely changes would not come again). A tag id that does not exist
// is refused without a reload.
func TestANewTagIsFoundAtOnce(t *testing.T) {
	db := testDB(t)
	d := NewDirectory(db)
	d.MissRetry = time.Hour // the general retry never fires here
	if _, ok := d.Check(1, "uns/1/plant/line/_unassigned/gw-1/supply-temp"); !ok {
		t.Fatal("own tag refused")
	}
	var id int
	if err := db.QueryRowContext(context.Background(),
		`INSERT INTO tags (gateway_id, alias) VALUES (1, 'Spare 400') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, ok := d.Check(id, "uns/1/plant/line/_unassigned/gw-1/spare-400"); !ok {
		t.Error("a tag created after the load was refused until the next reload")
	}
	if _, ok := d.Check(2, "uns/1/plant/line/_unassigned/gw-1/supply-temp"); ok {
		t.Error("another organization's tag id accepted")
	}
}

// A reload that was reading when a tag changed read it as it was before: it does
// not take the place of what is read after.
func TestAReloadFromBeforeAChangeDoesNotCount(t *testing.T) {
	db := testDB(t)
	d := NewDirectory(db)
	d.TTL = 0
	unit := func() string {
		tg, _ := d.Tag(1, 1)
		if tg == nil {
			t.Fatal("no tag")
		}
		return tg.Unit
	}
	exec := func(q string) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE tags SET eu_unit = 'before' WHERE id = 1`)
	unit()
	o := d.orgs[1]
	o.mu.Lock()
	stale := map[int]*Tag{1: {ID: 1, OrgID: 1, Unit: "before"}}
	asked := o.asked
	o.mu.Unlock()
	exec(`UPDATE tags SET eu_unit = 'after' WHERE id = 1`)
	d.Invalidate(1)
	d.TTL = time.Hour
	d.refreshed(o, 1, asked, stale, nil)
	if got := unit(); got != "after" {
		t.Errorf("the tag as it was %q the change", got)
	}
}

// A machine's tag keeps its topic when it moves to another gateway, even one
// in another area; a tag of no machine follows its gateway.
func TestAMachinesTagStaysPutAcrossGateways(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO assets (org_id, name, area_id, line) VALUES (1, 'Pressa 1', 1, 'Linea A')`,
		`INSERT INTO asset_tags (asset_id, tag_id) VALUES (1, 3)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	topicOf := func(id int) string {
		m, err := OrgTopics(ctx, db, 1)
		if err != nil {
			t.Fatal(err)
		}
		return m[id]
	}
	want := "uns/1/plant/line/linea-a/pressa-1/pressure"
	if got := topicOf(3); got != want {
		t.Fatalf("machine tag: %s", got)
	}
	if _, err := db.ExecContext(ctx, `UPDATE tags SET gateway_id = 3 WHERE id = 3`); err != nil {
		t.Fatal(err)
	}
	if got := topicOf(3); got != want {
		t.Errorf("moved to a gateway in another area, the machine's tag moved too: %s", got)
	}
	if _, err := db.ExecContext(ctx, `UPDATE tags SET gateway_id = 3 WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if got := topicOf(1); got != "uns/1/plant/hall-b/_unassigned/gw-2/supply-temp" {
		t.Errorf("a tag of no machine follows its gateway: %s", got)
	}
	// A box: the pinned topic wins over anything computed.
	if _, err := db.ExecContext(ctx, `INSERT INTO uns_topic_pins VALUES (1, 'uns/1/x/y/_default/z/w')`); err != nil {
		t.Fatal(err)
	}
	if got := topicOf(1); got != "uns/1/x/y/_default/z/w" {
		t.Errorf("pinned: %s", got)
	}
	gw, err := GatewayTopics(ctx, db, 3)
	if err != nil || len(gw) != 2 {
		t.Errorf("gateway 3's topics: %v %v", gw, err)
	}
}
