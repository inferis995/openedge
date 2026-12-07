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
	day := PlantDay{Day: "2026-03-10", PVPerformance: PVPerformance{EnergyKWh: 480, IrradiationKWhM2: 6, AvailabilityPct: 75}}
	day.Ratios(100)
	word := func(it, _ string) string { return it }
	tiles, tables := PVBlock(word, "it", &day.PVPerformance, []PlantDay{day})
	if len(tiles) != 6 || tiles[3].Label != "Performance Ratio" || *tiles[3].Num != 80 {
		t.Fatalf("tiles %+v", tiles)
	}
	if len(tables) != 1 || len(tables[0].Rows) != 1 || tables[0].Rows[0][0].Text != "2026-03-10" || *tables[0].Rows[0][4].Num != 80 {
		t.Fatalf("table %+v", tables)
	}
}
