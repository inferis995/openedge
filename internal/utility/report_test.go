package utility

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

func TestPVSectionIsRegistered(t *testing.T) {
	k, ok := reports.Registered(SectionPV)
	if !ok {
		t.Fatal("pv_performance is not registered")
	}
	if err := k.Validate(&reports.Section{Type: SectionPV}); err == nil {
		t.Error("a section without a plant validated")
	}
	if err := k.Validate(&reports.Section{Type: SectionPV, Params: json.RawMessage(`{"plant_id":3}`)}); err != nil {
		t.Errorf("a plant: %v", err)
	}
	found := false
	for _, typ := range reports.SectionTypes() {
		found = found || typ == SectionPV
	}
	if !found {
		t.Error("pv_performance not among the section types")
	}
	b, err := k.Render(context.Background(), &reports.SectionEnv{Language: "en"},
		&reports.Section{Type: SectionPV, Params: json.RawMessage(`{"plant_id":3}`)})
	if err != nil || b.Text != "No data." {
		t.Fatalf("without a database: %+v %v", b, err)
	}
}

func TestPVBlock(t *testing.T) {
	v := func(x float64) *float64 { return &x }
	d := PVPerformance{EnergyKWh: v(480), IrradiationKWhM2: v(6), FinalYieldKWhKWp: v(4.8), PerformanceRatio: v(0.8), AvailabilityPct: v(75),
		Coverage: v(1), EnergyCoverage: v(1), IrradiationCoverage: v(1)}
	word := func(it, _ string) string { return it }
	tiles, tables := PVBlock(word, "it", &d, []PlantDay{{Day: "2026-03-10", PVPerformance: d}})
	if len(tiles) != 6 || tiles[3].Label != "Performance Ratio" || *tiles[3].Num != 80 || tiles[3].Note != "" {
		t.Fatalf("tiles %+v", tiles)
	}
	if tiles[5].Value != "—" || tiles[5].Num != nil {
		t.Errorf("a plant without an export counter: %+v", tiles[5])
	}
	if len(tables) != 1 || len(tables[0].Rows) != 1 || tables[0].Rows[0][0].Text != "2026-03-10" || *tables[0].Rows[0][4].Num != 80 || len(tables[0].Columns) != 6 {
		t.Fatalf("table %+v", tables)
	}
	// Three hours nobody knows the sun of: said on the tile, and day by day.
	d.Coverage, d.IrradiationCoverage = v(0.875), v(0.875)
	tiles, tables = PVBlock(word, "it", &d, []PlantDay{{Day: "2026-03-10", PVPerformance: d}, {Day: "2026-03-11"}})
	if tiles[3].Note != "dati noti: 87,5 % del tempo" || tiles[0].Note != "" {
		t.Errorf("notes %q and %q", tiles[3].Note, tiles[0].Note)
	}
	if len(tables[0].Columns) != 7 || tables[0].Rows[0][6].Text != "87,5" || tables[0].Rows[1][1].Text != "—" || tables[0].Rows[1][6].Text != "—" || len(tables[0].Notes) != 1 {
		t.Errorf("table %+v", tables[0])
	}
}
