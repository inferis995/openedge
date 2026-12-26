package occupancy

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

func TestCombine(t *testing.T) {
	sp := &Space{CountMode: CountMax, Sources: []Source{
		{Kind: SourcePeopleCounter, TagID: 1, Scale: 1},
		{Kind: SourceWiFiCount, TagID: 2, Scale: 0.5},
		{Kind: SourcePresence, TagID: 3, Invert: true},
	}}
	cases := []struct {
		name   string
		vals   map[int]Value
		raw    bool
		count  int
		answer bool
	}{
		{"nobody", map[int]Value{1: {0, true}, 2: {0, true}, 3: {1, true}}, false, 0, true},
		{"the counter sees 4, the Wi-Fi 6 devices (3 people): the highest", map[int]Value{1: {4, true}, 2: {6, true}, 3: {1, true}}, true, 4, true},
		{"an inverted PIR at 0 is someone there", map[int]Value{1: {0, true}, 2: {0, true}, 3: {0, true}}, true, 0, true},
		{"a bad-quality counter is ignored", map[int]Value{1: {9, false}, 2: {4, true}}, true, 2, true},
		{"nothing answered", map[int]Value{}, false, 0, false},
	}
	for _, c := range cases {
		raw, n, ok := Combine(sp, c.vals, false)
		if raw != c.raw || n != c.count || ok != c.answer {
			t.Errorf("%s: raw %v count %d ok %v", c.name, raw, n, ok)
		}
	}
	sp.CountMode = CountSum
	if _, n, _ := Combine(sp, map[int]Value{1: {4, true}, 2: {6, true}}, false); n != 7 {
		t.Errorf("sum of two doors: %d", n)
	}
	room := &Space{}
	if raw, _, ok := Combine(room, nil, true); !raw || !ok {
		t.Error("a room without sensors is occupied while booked")
	}
	if raw, _, _ := Combine(sp, map[int]Value{1: {0, true}}, true); raw {
		t.Error("a booking does not make a space with sensors occupied (a no-show)")
	}
}

// The raw signal must hold for the on delay before "occupied" and for the
// off delay before "vacant"; a flicker shorter than either changes nothing.
func TestDebounce(t *testing.T) {
	t0 := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	on, off := time.Minute, 10*time.Minute
	var st State
	var changed bool
	steps := []struct {
		at       time.Duration
		raw      bool
		occupied bool
		changed  bool
	}{
		{0, false, false, false},
		{10 * time.Second, true, false, false},  // someone walks in
		{40 * time.Second, false, false, false}, // and out again: a flicker
		{50 * time.Second, true, false, false},
		{100 * time.Second, true, false, false}, // 50 s of presence: not yet
		{110 * time.Second, true, true, true},   // a minute: occupied
		{5 * time.Minute, false, true, false},   // sitting still: the PIR sees nobody
		{10 * time.Minute, true, true, false},   // moves again before the off delay
		{11 * time.Minute, false, true, false},
		{20 * time.Minute, false, true, false},
		{21 * time.Minute, false, false, true}, // ten minutes of nobody: vacant
		{22 * time.Minute, false, false, false},
	}
	for i, s := range steps {
		changed = Step(&st, s.raw, 0, false, t0.Add(s.at), on, off)
		if st.Occupied != s.occupied || changed != s.changed {
			t.Fatalf("step %d (%s): occupied %v changed %v, want %v %v", i, s.at, st.Occupied, changed, s.occupied, s.changed)
		}
	}
	if !st.Since.Equal(t0.Add(21 * time.Minute)) {
		t.Errorf("vacant since %s", st.Since)
	}
	// No delay: the first tick that sees someone.
	st = State{}
	changed = Step(&st, true, 3, false, t0, 0, 0)
	if !st.Occupied || !changed || st.Count != 3 {
		t.Errorf("immediate %+v %v", st, changed)
	}
}

//nolint:gocyclo // one space's hours, figure by figure
func TestAnalyze(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Rome")
	if err != nil {
		t.Skip("no tzdata")
	}
	sp := &Space{ID: 1, Name: "Sala A", Capacity: 10, UnderusedPct: 30}
	// Monday 14 December 2026, 09:00–11:00 local: occupied by 5 then 8
	// people; 11:00–12:00 observed and empty but booked (a no-show);
	// Saturday 10:00 observed and empty.
	mon := time.Date(2026, 12, 14, 9, 0, 0, 0, loc)
	rows := []HourRow{
		{Hour: mon, ObservedS: 3600, OccupiedS: 3600, CountS: 5 * 3600, MaxCount: 6},
		{Hour: mon.Add(time.Hour), ObservedS: 3600, OccupiedS: 3600, CountS: 8 * 3600, MaxCount: 9},
		{Hour: mon.Add(2 * time.Hour), ObservedS: 3600, BookedS: 3600, BookedVacantS: 3600},
		{Hour: time.Date(2026, 12, 19, 10, 0, 0, 0, loc), ObservedS: 3600},
	}
	u := Analyze(sp, rows, loc)
	if u.OccupiedH != 2 || u.ObservedH != 4 || u.OccupancyPct != 50 || u.WorkOccupancyPct != 66.7 {
		t.Errorf("hours %+v", u)
	}
	if u.AvgCount != 6.5 || u.PeakCount != 9 || *u.PeakUtilPct != 90 || *u.AvgUtilPct != 65 || u.PersonHours != 13 {
		t.Errorf("counts %+v", u)
	}
	if u.NoShowH != 1 || u.BookedH != 1 || u.Underused {
		t.Errorf("bookings %+v", u)
	}
	// A sensor that says only whether somebody is there: how full it was is unknown, not 0%.
	if p := Analyze(sp, []HourRow{{Hour: mon, ObservedS: 3600, OccupiedS: 3600}}, loc); p.OccupancyPct != 100 || p.PeakUtilPct != nil || p.AvgUtilPct != nil {
		t.Errorf("presence only %+v", p)
	}
	if v := u.Heatmap[0][9]; v == nil || *v != 100 {
		t.Errorf("Monday 09:00 %v", v)
	}
	if v := u.Heatmap[0][11]; v == nil || *v != 0 {
		t.Errorf("Monday 11:00 %v", v)
	}
	if u.Heatmap[5][10] == nil || u.Heatmap[2][9] != nil {
		t.Error("Saturday observed, Wednesday not")
	}
	u.WithEnergy(26)
	if *u.KWhPerOccupant != 4 || *u.KWhPerPersonHour != 2 {
		t.Errorf("energy %+v", u)
	}
	// Mostly empty working hours: under-used.
	rows = append(rows, HourRow{Hour: mon.Add(3 * time.Hour), ObservedS: 3600}, HourRow{Hour: mon.Add(4 * time.Hour), ObservedS: 3600},
		HourRow{Hour: mon.Add(5 * time.Hour), ObservedS: 3600}, HourRow{Hour: mon.Add(6 * time.Hour), ObservedS: 3600})
	if u = Analyze(sp, rows, loc); !u.Underused || u.WorkOccupancyPct != 28.6 {
		t.Errorf("under-used %+v", u)
	}
}

// The engine against Postgres: a space whose PIR turns on, with the hooks
// called once per change and the hours accounted.
//nolint:gocyclo // one scenario against Postgres, step by step
func TestEngineTicks(t *testing.T) {
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("occupancy_test_%d", time.Now().UnixNano())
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
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, alias TEXT)`,
		`CREATE TABLE automation_scenes (id SERIAL PRIMARY KEY, org_id INT)`,
		`CREATE TABLE automation_schedules (id SERIAL PRIMARY KEY, org_id INT)`,
		`CREATE TABLE energy_meters (id SERIAL PRIMARY KEY, org_id INT)`,
		`INSERT INTO organizations (name) VALUES ('A'), ('B')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'HQ'), (2, 'R')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'a'), (2, 'b')`,
		`INSERT INTO gateways (area_id, name) VALUES (1, 'knx'), (2, 'r')`,
		`INSERT INTO tags (gateway_id, alias) VALUES (1, 'pir_sala'), (2, 'rival')`,
		`INSERT INTO automation_scenes (org_id) VALUES (1), (2)`,
	} {
		if _, err = conn.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.MigrateOccupancy(ctx, conn)
	db.MigrateOccupancy(ctx, conn)
	st := &Store{DB: conn}
	one, two := 1, 2
	if _, err = st.SaveSpace(ctx, 1, &Space{SiteID: 1, Name: "x", Sources: []Source{{Kind: SourcePresence, TagID: 2}}}); err == nil {
		t.Fatal("another organization's tag accepted")
	}
	if _, err = st.SaveSpace(ctx, 1, &Space{SiteID: 1, Name: "x", SceneOccupiedID: &two}); err == nil {
		t.Fatal("another organization's scene accepted")
	}
	sp, err := st.SaveSpace(ctx, 1, &Space{SiteID: 1, Name: "Sala riunioni", Capacity: 8, OnDelayS: 60, OffDelayS: 600, Enabled: true,
		SceneOccupiedID: &one, Sources: []Source{{Kind: SourcePresence, TagID: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	pir := 0.0
	var hooks []string
	e := &Engine{Store: st, Current: func(int) (float64, bool) { return pir, true },
		Hook: func(_ context.Context, s *Space, occupied bool, _ time.Time) string {
			hooks = append(hooks, fmt.Sprintf("%s %v", s.Name, occupied))
			return "scene 1: ok"
		}}
	t0 := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	for i := 0; i <= 40; i++ { // every 30 s for 20 minutes
		now := t0.Add(time.Duration(i) * 30 * time.Second)
		pir = 0
		if i >= 2 && i < 10 {
			pir = 1 // 4 minutes of presence from 09:01
		}
		e.Tick(ctx, now)
	}
	if strings.Join(hooks, ",") != "Sala riunioni true,Sala riunioni false" {
		t.Fatalf("hooks %v", hooks)
	}
	got, _ := st.GetSpace(ctx, 1, sp.ID)
	if got.State == nil || got.State.Occupied {
		t.Fatalf("state %+v", got.State)
	}
	evs, _ := st.Events(ctx, 1, 0, 10)
	if len(evs) != 2 || evs[0].Occupied || !evs[1].Occupied || evs[1].Detail != "scene 1: ok" {
		t.Fatalf("events %+v", evs)
	}
	if evs, _ = st.Events(ctx, 2, 0, 10); len(evs) != 0 {
		t.Fatal("another organization sees the events")
	}
	hours, err := st.Hours(ctx, 1, []int{sp.ID}, t0, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	h := hours[sp.ID]
	// Occupied from 09:02 (one minute after the PIR) to 09:15 (ten minutes
	// after it went off at 09:05): 13 minutes of the 20 observed.
	if len(h) != 1 || h[0].ObservedS != 1200 || h[0].OccupiedS != 780 {
		t.Fatalf("hours %+v", h)
	}
	// A booking pushed twice by a calendar is one booking.
	for i := 0; i < 2; i++ {
		if _, err = st.SaveBooking(ctx, 1, &Booking{SpaceID: sp.ID, ExternalID: "evt-1", Source: "exchange", Title: fmt.Sprint("Riunione ", i),
			StartsAt: t0.Add(time.Hour), EndsAt: t0.Add(2 * time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	bs, _ := st.Bookings(ctx, 1, 0, t0, t0.Add(3*time.Hour))
	if len(bs) != 1 || bs[0].Title != "Riunione 1" {
		t.Fatalf("bookings %+v", bs)
	}
	if _, err = st.SaveBooking(ctx, 2, &Booking{SpaceID: sp.ID, StartsAt: t0, EndsAt: t0.Add(time.Hour)}); err == nil {
		t.Fatal("a booking on another organization's space accepted")
	}
	raw, _ := json.Marshal(sp)
	if !strings.Contains(string(raw), `"sources"`) {
		t.Error("space JSON")
	}
}
