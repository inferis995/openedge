package utility

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// SectionPV is the report section of a photovoltaic plant's performance
// (renewables): the period's figures as tiles, then a row per day.
// Params: {"plant_id": 3}.
const SectionPV = "pv_performance"

// PVSectionParams are the section's settings.
type PVSectionParams struct {
	PlantID int `json:"plant_id"`
}

func pvParams(s *reports.Section) (PVSectionParams, error) {
	var p PVSectionParams
	if len(s.Params) > 0 {
		if err := json.Unmarshal(s.Params, &p); err != nil {
			return p, fmt.Errorf("params: %v", err)
		}
	}
	if p.PlantID <= 0 {
		return p, errors.New("pick a plant: params {\"plant_id\": N}")
	}
	return p, nil
}

func init() {
	reports.RegisterSection(SectionPV, reports.SectionKind{
		NameIt: "Prestazioni dell'impianto fotovoltaico (PR, produzione specifica, disponibilità)",
		NameEn: "Photovoltaic plant performance (PR, specific yield, availability)",
		Validate: func(s *reports.Section) error {
			_, err := pvParams(s)
			return err
		},
		Check: func(ctx context.Context, db *sql.DB, orgID int, s *reports.Section) error {
			p, err := pvParams(s)
			if err != nil {
				return err
			}
			if _, err := LoadPlant(ctx, db, orgID, p.PlantID); err != nil || orgID <= 0 {
				return fmt.Errorf("plant %d is not one of this organization's", p.PlantID)
			}
			return nil
		},
		Render: renderPV,
	})
	reports.RegisterTemplate("pv-monthly", &reports.Definition{
		Title: "Produzione fotovoltaica mensile", Language: "it", Vertical: "renewables",
		Header: reports.Header{ShowOrganization: true, ShowLogo: true},
		Sections: []reports.Section{
			{Type: reports.SectionText, Title: "Impianto", Text: "Organizzazione: {{organization}}. Periodo: {{period}}.\n" +
				"Performance Ratio secondo IEC 61724-1 (non corretto in temperatura)."},
			{Type: SectionPV, Title: "Prestazioni", Params: json.RawMessage(`{"plant_id":1}`)},
		},
	})
}

func renderPV(ctx context.Context, env *reports.SectionEnv, s *reports.Section) (reports.Block, error) {
	p, err := pvParams(s)
	if err != nil {
		return reports.Block{}, err
	}
	if env.DB == nil {
		return reports.Block{Text: env.Word("Nessun dato.", "No data.")}, nil
	}
	if !modules.Enabled(ctx, env.DB, env.OrgID, modules.Renewables) {
		return reports.Block{Text: env.Word("Il modulo Rinnovabili è disattivato per questa organizzazione.",
			"The Renewables module is switched off for this organization.")}, nil
	}
	plant, err := LoadPlant(ctx, env.DB, env.OrgID, p.PlantID)
	if errors.Is(err, sql.ErrNoRows) {
		return reports.Block{Text: env.Word("Impianto non trovato.", "Plant not found.")}, nil
	}
	if err != nil {
		return reports.Block{}, err
	}
	h := history.New(env.DB)
	if !env.Now.IsZero() {
		h = history.NewAt(env.DB, func() time.Time { return env.Now })
	}
	total, days, err := plant.ByDay(ctx, h, env.From, env.To, env.Zone)
	if err != nil {
		return reports.Block{}, err
	}
	tiles, tables := PVBlock(env.Word, env.Language, &total, days)
	return reports.Block{Title: plant.Name, Tiles: tiles, Tables: tables}, nil
}

// PVBlock lays the figures out as the report draws them: a dash is what is not
// known, and a figure made of less than its period says so.
func PVBlock(word func(it, en string) string, lang string, t *PVPerformance, days []PlantDay) ([]reports.TileValue, []reports.Table) {
	tile := func(it, en string, v *float64, dec int, unit string, cover *float64) reports.TileValue {
		c := cell(v, dec, lang)
		x := reports.TileValue{Label: word(it, en), Value: c.Text, Num: c.Num, Unit: unit, Decimals: dec}
		if v != nil && cover != nil && reports.Partial(*cover) {
			x.Note = reports.PartialText(*cover, lang)
		}
		return x
	}
	tiles := []reports.TileValue{
		tile("Energia prodotta", "Energy produced", t.EnergyKWh, 1, "kWh", t.EnergyCoverage),
		tile("Irraggiamento", "Irradiation", t.IrradiationKWhM2, 2, "kWh/m²", t.IrradiationCoverage),
		tile("Produzione specifica", "Specific yield", t.FinalYieldKWhKWp, 2, "kWh/kWp", t.EnergyCoverage),
		tile("Performance Ratio", "Performance Ratio", percent(t.PerformanceRatio), 1, "%", t.Coverage),
		tile("Disponibilità", "Availability", t.AvailabilityPct, 1, "%", t.IrradiationCoverage),
		tile("Energia immessa", "Energy exported", t.ExportKWh, 1, "kWh", t.ExportCoverage),
	}
	tbl := reports.Table{Caption: word("Giorno per giorno", "Day by day"),
		Columns: []string{word("Giorno", "Day"), "kWh", "kWh/m²", "kWh/kWp", "PR %", word("Disponibilità %", "Availability %")}}
	whole := true
	for i := range days {
		d := &days[i]
		tbl.Rows = append(tbl.Rows, []reports.Cell{{Text: d.Day}, cell(d.EnergyKWh, 1, lang), cell(d.IrradiationKWhM2, 2, lang),
			cell(d.FinalYieldKWhKWp, 2, lang), cell(percent(d.PerformanceRatio), 1, lang), cell(d.AvailabilityPct, 1, lang)})
		whole = whole && (d.least() == nil || *d.least() >= 1)
	}
	if !whole {
		tbl.Columns = append(tbl.Columns, word("Dati %", "Data %"))
		for i := range days {
			tbl.Rows[i] = append(tbl.Rows[i], cell(percent(days[i].least()), 1, lang))
		}
		tbl.Notes = []string{word("Dati %: la parte del giorno in cui energia e irraggiamento sono noti entrambi; il Performance Ratio è calcolato su quella.",
			"Data %: the part of the day in which the energy and the irradiance are both known; the Performance Ratio is worked out over it.")}
	}
	return tiles, []reports.Table{tbl}
}

// least is the coverage of the figures of a day: that of the performance
// ratio, or of the energy alone.
func (p *PVPerformance) least() *float64 {
	if p.Coverage != nil {
		return p.Coverage
	}
	return p.EnergyCoverage
}

func percent(v *float64) *float64 {
	if v == nil {
		return nil
	}
	x := 100 * *v
	return &x
}

func cell(v *float64, dec int, lang string) reports.Cell {
	if v == nil {
		return reports.Cell{Text: "—"}
	}
	return reports.Cell{Text: reports.FormatNumber(*v, dec, lang), Num: v, Decimals: dec}
}
