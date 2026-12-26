package reports

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/db"
)

// The chain: schedule → report site → report organization → site's own →
// organization's own → server. Without the last two, it is what it was.
func TestZoneOrChain(t *testing.T) {
	s := Settings{Timezone: "", SiteTimezones: map[string]string{"7": "Asia/Tokyo"}}
	for _, tc := range []struct {
		name     string
		schedule string
		site     int
		fallback []string
		want     string
	}{
		{"schedule wins", "America/New_York", 7, []string{"Europe/London", "Europe/Rome"}, "America/New_York"},
		{"report site", "", 7, []string{"Europe/London", "Europe/Rome"}, "Asia/Tokyo"},
		{"site's own zone", "", 8, []string{"Europe/London", "Europe/Rome"}, "Europe/London"},
		{"organization's own zone", "", 8, []string{"Europe/Rome"}, "Europe/Rome"},
		{"nothing set: the server's", "", 8, nil, ServerZone().String()},
	} {
		loc, err := s.ZoneOr(tc.schedule, tc.site, tc.fallback...)
		if err != nil || loc.String() != tc.want {
			t.Errorf("%s: %v, %v; want %s", tc.name, loc, err, tc.want)
		}
	}
	// The report organization's zone comes before the site's and org's own.
	s.Timezone = "Europe/Paris"
	if loc, _ := s.ZoneOr("", 8, "Europe/London", "Europe/Rome"); loc.String() != "Europe/Paris" {
		t.Errorf("report organization zone: %v", loc)
	}
	// Zone is ZoneOr without fallbacks.
	if a, _ := s.Zone("", 8); a.String() != "Europe/Paris" {
		t.Errorf("Zone: %v", a)
	}
}

// The server's zone has a name, also where nobody has set TZ.
func TestServerZone(t *testing.T) {
	t.Setenv("TZ", "Asia/Tokyo") // put back at the end
	if got := ServerZone().String(); got != "Asia/Tokyo" {
		t.Errorf("TZ: %s", got)
	}
	at, err := os.Readlink("/etc/localtime")
	_, want, ok := strings.Cut(at, "zoneinfo/")
	if err != nil || !ok {
		t.Skip("the system does not say its zone")
	}
	if err := os.Unsetenv("TZ"); err != nil {
		t.Fatal(err)
	}
	if got := ServerZone().String(); got != want {
		t.Errorf("without TZ: %s, want %s", got, want)
	}
}

// Service.Zone reads the organization's and the site's own zone.
func TestServiceZoneFallsBackToOrgAndSite(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	svc := &Service{DB: d, Store: &Store{DB: d}}
	def := &Definition{}
	def.Header.SiteID = 1

	// Columns not there yet (an older database): the server's zone.
	if loc, err := svc.Zone(ctx, 1, "", def); err != nil || loc.String() != ServerZone().String() {
		t.Fatalf("before the migration: %v, %v", loc, err)
	}
	db.MigrateZones(ctx, d)
	if loc, err := svc.Zone(ctx, 1, "", def); err != nil || loc.String() != ServerZone().String() {
		t.Fatalf("nothing set: %v, %v", loc, err)
	}
	if _, err := d.ExecContext(ctx, `UPDATE organizations SET timezone = 'Europe/Rome' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if loc, _ := svc.Zone(ctx, 1, "", def); loc.String() != "Europe/Rome" {
		t.Fatalf("organization's zone: %v", loc)
	}
	if _, err := d.ExecContext(ctx, `UPDATE sites SET timezone = 'America/New_York' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if loc, _ := svc.Zone(ctx, 1, "", def); loc.String() != "America/New_York" {
		t.Fatalf("site's zone: %v", loc)
	}
	// A schedule's first run is on that clock too.
	tpl := mustTemplate(t, svc.Store, 1, 1)
	tpl.Definition.Header = def.Header
	if _, err := svc.Store.SaveTemplate(ctx, 1, tpl, "a"); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	sc, err := svc.Store.SaveSchedule(ctx, 1, &Schedule{TemplateID: tpl.ID, Name: "S", Cron: "0 6 * * *",
		Period: PeriodSpec{Kind: PeriodDay, Offset: -1}, Enabled: true}, "a", at)
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 3, 3, 11, 0, 0, 0, time.UTC); sc.NextRunAt == nil || !sc.NextRunAt.Equal(want) {
		t.Errorf("six in New York is %v, the first run is at %v", want, sc.NextRunAt)
	}
	// Org 2 is not touched by org 1's zones.
	def.Header.SiteID = 2
	if loc, _ := svc.Zone(ctx, 2, "", def); loc.String() != ServerZone().String() {
		t.Fatalf("org 2: %v", loc)
	}
	// The report settings still come first.
	def.Header.SiteID = 1
	if err := svc.Store.PutSettings(ctx, 1, Settings{Timezone: "Asia/Tokyo", RetentionDays: 30, LinkTTLHours: 1}); err != nil {
		t.Fatal(err)
	}
	if loc, _ := svc.Zone(ctx, 1, "", def); loc.String() != "Asia/Tokyo" {
		t.Fatalf("report settings: %v", loc)
	}
}
