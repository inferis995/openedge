package resources

import (
	"context"
	"database/sql"
	"math"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/buildingstest"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/energy"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

func lost(t *testing.T, conn *sql.DB, tag int, at time.Time) {
	t.Helper()
	if _, err := conn.ExecContext(context.Background(), `INSERT INTO tag_history (time, tag_id, quality) VALUES ($1, $2, 2)`, at, tag); err != nil {
		t.Fatal(err)
	}
}

func close2(a, b, by float64) bool { return math.Abs(a-b) <= by }

// A counter read every eight hours, replaced in the middle of the day, and two
// resources: one that nobody has touched since the week before and one without
// communication for a quarter of the day.
func TestKPIsOfADay(t *testing.T) {
	f := newFix(t)
	st, conn, ctx := f.st, f.conn, f.ctx
	day := time.Date(2026, 6, 10, 0, 0, 0, 0, time.UTC)
	at := func(h float64) time.Time { return day.Add(time.Duration(h * float64(time.Hour))) }
	s := DefaultSettings()
	s.Timezone, s.EnergyTagID = "UTC", intp(5)
	f.must(st.PutSettings(ctx, 1, &s))
	for code, tag := range map[string]int{"A1": 4, "A2": 6, "A3": 7} {
		f.resource(&Resource{Code: code, AvailTagID: intp(tag)})
	}
	// 800 kWh between 20:00 and 04:00 (half of them in the day), 800 by noon,
	// then a new counter: 300 by 20:00, 400 by 04:00 (half in the day).
	buildingstest.History(t, conn, 5, map[time.Time]float64{at(-4): 1000, at(4): 1800, at(12): 2600, at(12.01): 0, at(20): 300, at(28): 700})
	buildingstest.History(t, conn, 4, map[time.Time]float64{at(-24 * 7): 1})
	buildingstest.History(t, conn, 6, map[time.Time]float64{at(-1): 1, at(12): 0, at(15): 1})
	lost(t, conn, 6, at(18))
	lost(t, conn, 7, at(-1)) // nothing is known of the third

	k, err := st.KPIsOver(ctx, 1, day, at(24))
	if err != nil {
		t.Fatal(err)
	}
	if k.EnergyKWh == nil || !close2(*k.EnergyKWh, 400+800+300+200, 0.5) || k.EnergyCoverage == nil || *k.EnergyCoverage != 1 {
		t.Errorf("energy %v, coverage %v, want 1700 and 1", k.EnergyKWh, k.EnergyCoverage)
	}
	// The second was available for 15 of the 18 hours known.
	expect(t, "availability", words(k.Availability["A1"], k.Availability["A2"], len(k.Availability)), "100 83.33 2")
	expect(t, "known for", words(k.AvailabilityCoverage["A1"], k.AvailabilityCoverage["A2"]), "1 0.75")
	expect(t, "on average", *k.AvailabilityMean, "91.67")

	tbl := perResource(&reports.SectionEnv{Language: "en"}, k)
	expect(t, "in the report", words(tbl.Rows[1][2].Text, tbl.Rows[2][2].Text, len(tbl.Notes)), "83.3 – 1")

	// A week in which nothing was ever read.
	k, err = st.KPIsOver(ctx, 1, at(-24*30), at(-24*23))
	if err != nil {
		t.Fatal(err)
	}
	if k.EnergyKWh != nil || k.AvailabilityMean != nil {
		t.Errorf("energy %v and availability %v of a week nothing is known of", k.EnergyKWh, k.AvailabilityMean)
	}
}

// Two general meters of the Energia pack, one of which has no readings: what
// was taken is known for half.
func TestGeneralMeterWithoutReadings(t *testing.T) {
	f := newFix(t)
	st, conn, ctx := f.st, f.conn, f.ctx
	db.MigrateReports(ctx, conn)
	db.MigrateEnergy(ctx, conn)
	if _, err := conn.ExecContext(ctx, `DELETE FROM organization_modules`); err != nil {
		t.Fatal(err)
	}
	energyOf := energy.NewAggregator(conn)
	for _, tag := range []int{5, 6} {
		if _, err := energyOf.Store.SaveMeter(ctx, 1, &energy.Meter{Name: words("cabin", tag), Kind: energy.KindGeneral, Carrier: energy.Electricity,
			SiteID: 1, TagID: intp(tag), Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	day := time.Date(2026, 6, 10, 0, 0, 0, 0, time.UTC)
	buildingstest.History(t, conn, 5, map[time.Time]float64{day.Add(-time.Hour): 0, day.Add(25 * time.Hour): 260})
	if _, err := energyOf.Compute(ctx, 1, "2026-06-10", "2026-06-10"); err != nil {
		t.Fatal(err)
	}
	k, err := st.KPIsOver(ctx, 1, day, day.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if k.EnergyKWh == nil || k.EnergyCoverage == nil {
		t.Fatalf("energy %v, coverage %v", k.EnergyKWh, k.EnergyCoverage)
	}
	expect(t, "energy", words(*k.EnergyKWh, k.EnergySource, *k.EnergyCoverage), "240 energy 0.5")
	expect(t, "the note", energyTile(&reports.SectionEnv{Language: "en"}, k, "Energia", "Energy", *k.EnergyKWh, 0).Note, "data for 50.0 % of the time")
}
