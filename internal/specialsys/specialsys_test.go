package specialsys

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/db"
)

func TestNormalize(t *testing.T) {
	fireRules := []StateRule{{Match: "2", State: StateAlarm, Text: "Allarme zona"}, {Match: "3", State: StateFault}, {Match: "bit:7", State: StateIsolated}}
	cases := []struct {
		name  string
		v     interface{}
		rules [][]StateRule
		state string
	}{
		{"a rule by value", 2.0, [][]StateRule{fireRules}, StateAlarm},
		{"a rule by bit (bit 7 of 130)", 130.0, [][]StateRule{{{Match: "bit:7", State: StateIsolated}}}, StateIsolated},
		{"the point's rules before the system's", 3.0, [][]StateRule{{{Match: "3", State: StateTest}}, fireRules}, StateTest},
		{"a plain contact at 0", 0.0, nil, StateNormal},
		{"a plain contact at 1", true, nil, StateAlarm},
		{"Italian alarm", "ALLARME INCENDIO", nil, StateAlarm},
		{"a fault of the fire system is a fault", "Guasto allarme incendio loop 2", nil, StateFault},
		{"a restore is normal", "Allarme rientrato", nil, StateNormal},
		{"a test of the alarm is a test", "Fire alarm test", nil, StateTest},
		{"excluded zone", "Zona esclusa", nil, StateDisabled},
		{"isolated", "ISOLATED", nil, StateIsolated},
		{"door forced", "Door forced open", nil, StateAlarm},
		{"camera video loss", "video loss", nil, StateFault},
		{"ok is a word", "OK", nil, StateNormal},
		{"ok inside another word is not", "broken", nil, StateUnknown},
		{"wildcard", "whatever", [][]StateRule{{{Match: "*", State: StateFault}}}, StateFault},
		{"nothing", "", nil, StateUnknown},
	}
	for _, c := range cases {
		if got, _ := Normalize(c.v, c.rules...); got != c.state {
			t.Errorf("%s: %s, want %s", c.name, got, c.state)
		}
	}
	if _, text := Normalize(2.0, fireRules); text != "Allarme zona" {
		t.Errorf("rule text %q", text)
	}
}

// Fire before intrusion before faults; a test raises nothing.
func TestSeverityAndAlarmActions(t *testing.T) {
	if Severity(KindFire, StateAlarm) != "critical" || Severity(KindIntrusion, StateAlarm) != "high" || Severity(KindAccess, StateAlarm) != "medium" {
		t.Error("alarm priorities")
	}
	if Severity(KindFire, StateFault) != "medium" || Severity(KindCCTV, StateFault) != "low" || Severity(KindFire, StateIsolated) != "medium" {
		t.Error("fault and exclusion priorities")
	}
	if Severity(KindFire, StateTest) != "" || Severity(KindFire, StateNormal) != "" {
		t.Error("test and normal raise nothing")
	}
	prio := map[string]int{"critical": 1, "high": 2, "medium": 3, "low": 4}
	if prio[Severity(KindFire, StateAlarm)] >= prio[Severity(KindIntrusion, StateAlarm)] ||
		prio[Severity(KindIntrusion, StateAlarm)] >= prio[Severity(KindIntrusion, StateFault)] {
		t.Error("fire > intrusion > fault")
	}
	for _, c := range []struct {
		prev, next string
		open       bool
		want       Action
	}{
		{StateNormal, StateAlarm, false, ActOpen},
		{StateAlarm, StateNormal, true, ActClear},
		{StateAlarm, StateFault, true, ActReplace},
		{StateAlarm, StateTest, true, ActClear},
		{StateNormal, StateTest, false, ActNone},
		{StateAlarm, StateAlarm, true, ActNone},
		{StateUnknown, StateNormal, false, ActNone},
	} {
		if got := AlarmAction(KindFire, c.prev, c.next, c.open); got != c.want {
			t.Errorf("%s → %s (open %v): %v, want %v", c.prev, c.next, c.open, got, c.want)
		}
	}
}

// A system none of the named kinds describes: listed last, an alarm of
// middle priority, a fault or an exclusion of the lowest.
func TestOtherSystem(t *testing.T) {
	sys := System{SiteID: 1, Kind: KindOther, Name: "Nastro 4"}
	if err := sys.Validate(); err != nil {
		t.Fatal(err)
	}
	if Severity(KindOther, StateAlarm) != "medium" || Severity(KindOther, StateFault) != "low" || Severity(KindOther, StateIsolated) != "low" ||
		Severity(KindOther, StateTest) != "" {
		t.Error("priorities")
	}
	for _, k := range Kinds {
		if kindIt[k] == "" {
			t.Errorf("%s has no name for its alarms", k)
		}
		if k != KindOther && KindRank(k) <= KindRank(KindOther) {
			t.Errorf("%s listed after the other systems", k)
		}
	}
}

func TestMappingRead(t *testing.T) {
	m := EventMapping{PointPath: "zone.id", StatePath: "event.state", TextPath: "event.desc", TimePath: "ts"}
	var doc interface{}
	_ = json.Unmarshal([]byte(`[{"zone":{"id":12},"event":{"state":"ALARM","desc":"Rivelatore 1.34"},"ts":"2026-12-12T08:00:00Z"},
		{"zone":{"id":"D-03"},"event":{"state":"FORCED"},"ts":1765526400000}]`), &doc)
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	got, err := m.Read(doc, now)
	if err != nil || len(got) != 2 {
		t.Fatal(err)
	}
	if got[0].Code != "12" || got[0].Text != "Rivelatore 1.34" || !got[0].At.Equal(time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)) {
		t.Errorf("first %+v", got[0])
	}
	if got[1].Code != "D-03" || got[1].At.UnixMilli() != 1765526400000 {
		t.Errorf("second %+v", got[1])
	}
	if _, err = (&EventMapping{}).Read(doc, now); err == nil {
		t.Error("no mapping accepted")
	}
	if v, ok := Lookup(map[string]interface{}{"a": []interface{}{map[string]interface{}{"b": 1.0}}}, "a.0.b"); !ok || v != 1.0 {
		t.Error("lookup through an array")
	}
}

type fakeAlarms struct {
	next   int
	log    []string
	tagged []int
}

func (f *fakeAlarms) Open(_ context.Context, tag int, typ, sev, msg string, _ time.Time) (int, error) {
	f.next++
	f.log = append(f.log, fmt.Sprintf("open %d %s %s", f.next, typ, sev))
	f.tagged = append(f.tagged, tag)
	return f.next, nil
}

func (f *fakeAlarms) Clear(_ context.Context, id int, _ string, _ time.Time) error {
	f.log = append(f.log, fmt.Sprintf("clear %d", id))
	return nil
}

//nolint:gocyclo // one scenario against Postgres, step by step
func TestIngestAndWatch(t *testing.T) {
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("special_test_%d", time.Now().UnixNano())
	if _, err = admin.ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = admin.ExecContext(ctx, `DROP SCHEMA `+schema+` CASCADE`)
		_ = admin.Close()
	}()
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	conn, err := sql.Open("postgres", dsn+sep+"search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	for _, q := range []string{
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT, driver_type TEXT, connection_config TEXT, scan_rate_ms INT, enabled BOOLEAN)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, alias TEXT, code TEXT, data_type TEXT, historize BOOLEAN)`,
		`INSERT INTO organizations (name) VALUES ('A'), ('B')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'HQ'), (2, 'R')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'a'), (2, 'b')`,
		`INSERT INTO gateways (area_id, name, driver_type) VALUES (1, 'modbus', 'MODBUS'), (2, 'r', 'MODBUS')`,
		`INSERT INTO tags (gateway_id, alias, code, data_type) VALUES (1, 'zona_1_stato', '40001', 'INT'), (2, 'rival', 'x', 'INT')`,
	} {
		if _, err = conn.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.MigrateSpecialSystems(ctx, conn)
	db.MigrateSpecialSystems(ctx, conn)
	al := &fakeAlarms{}
	st := &Store{DB: conn, Alarms: al}
	fire, err := st.SaveSystem(ctx, 1, &System{SiteID: 1, Kind: KindFire, Name: "Centrale incendio", Enabled: true, IngestKey: "notifier-1",
		AutoCreate: true, Mapping: EventMapping{PointPath: "zone", StatePath: "state", StateMap: []StateRule{{Match: "PRE", State: StateAlarm, Text: "Preallarme"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.SaveSystem(ctx, 1, &System{SiteID: 1, Kind: KindFire, Name: "x", Commands: []Command{{Key: "reset", TagID: 2, Value: json.RawMessage("1")}}}); err == nil {
		t.Fatal("a command on another organization's tag accepted")
	}
	one := 1
	zone1, err := st.SavePoint(ctx, 1, &Point{SystemID: fire.ID, Code: "Z1", Name: "Zona 1 piano terra", TagID: &one,
		StateMap: []StateRule{{Match: "1", State: StateNormal}, {Match: "2", State: StateAlarm}, {Match: "4", State: StateFault}, {Match: "8", State: StateIsolated}}})
	if err != nil {
		t.Fatal(err)
	}
	two := 2
	if _, err = st.SavePoint(ctx, 1, &Point{SystemID: fire.ID, Code: "Z9", TagID: &two}); err == nil {
		t.Fatal("another organization's tag accepted on a point")
	}
	// The zone's register: normal, alarm, fault (the alarm becomes a fault
	// alarm), normal again.
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	val := 1.0
	cur := func(int) (interface{}, bool) { return val, true }
	for _, v := range []float64{1, 2, 2, 4, 1} {
		val = v
		st.Watch(ctx, cur, nil, now)
		now = now.Add(5 * time.Second)
	}
	if got := strings.Join(al.log, ","); got != "open 1 special_fire critical,clear 1,open 2 special_fire medium,clear 2" {
		t.Fatalf("alarms %s", got)
	}
	if al.tagged[0] != 1 {
		t.Errorf("a tag point's alarm is filed under its tag, got %v", al.tagged)
	}
	// Pushed events: a known zone and a new one (auto-created), filed under
	// the system's own tag in the calculated gateway.
	var doc interface{}
	_ = json.Unmarshal([]byte(`[{"zone":"Z7","state":"PRE"},{"zone":"Z1","state":"Zona isolata"}]`), &doc)
	res, err := st.Ingest(ctx, fire, doc, "webhook", now)
	if err != nil || res.Events != 2 || res.Created != 1 {
		t.Fatalf("ingest %v %+v", err, res)
	}
	if al.tagged[len(al.tagged)-2] == 1 || fire.AlarmTagID == nil {
		t.Errorf("an event point's alarm needs the system's tag: %v %v", al.tagged, fire.AlarmTagID)
	}
	var drv string
	if err = conn.QueryRowContext(ctx, `SELECT g.driver_type FROM tags t JOIN gateways g ON g.id = t.gateway_id WHERE t.id = $1`, *fire.AlarmTagID).Scan(&drv); err != nil || drv != "CALCULATED" {
		t.Fatalf("anchor tag %v %s", err, drv)
	}
	res, _ = st.Ingest(ctx, fire, doc, "webhook", now)
	if res.Unchanged != 2 || res.Events != 0 {
		t.Errorf("the same events twice: %+v", res)
	}
	d, err := st.Dashboard(ctx, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Active) != 1 || d.Active[0].Code != "Z7" || d.Active[0].Severity != "critical" || len(d.Excluded) != 1 || d.Systems[0].Worst != StateAlarm {
		t.Fatalf("dashboard %+v", d)
	}
	if d, _ = st.Dashboard(ctx, 2, 0); len(d.Systems) != 0 || len(d.Active) != 0 {
		t.Fatal("another organization sees the systems")
	}
	evs, _ := st.Events(ctx, 1, &EventFilter{PointID: zone1.ID})
	if len(evs) != 5 || evs[0].State != StateIsolated || evs[len(evs)-1].Prev != StateUnknown {
		t.Fatalf("events %+v", evs)
	}
	if _, err = st.SystemByKey(ctx, 2, "notifier-1"); err == nil {
		t.Fatal("another organization finds the system by its key")
	}
	if err = st.DeleteSystem(ctx, 1, fire.ID); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(strings.Join(al.log, ","), "clear 4") {
		t.Errorf("deleting the system clears its alarms: %v", al.log)
	}
}
