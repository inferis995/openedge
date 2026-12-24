package airport

import (
	"context"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// Report sections of the Aeroporti pack (internal/reports, RegisterSection):
// the KPIs (energy per passenger, availability, response times), the ground
// equipment's chargeback per airline, the HVAC's savings per gate. The
// shipped template "airport-monthly" puts the three together.
const (
	SectionKPIs       = "airport_kpis"
	SectionChargeback = "airport_chargeback"
	SectionSavings    = "airport_hvac_savings"
)

func init() {
	for _, k := range []struct {
		typ, it, en string
		render      func(context.Context, *reports.SectionEnv, *reports.Section) (reports.Block, error)
	}{
		{SectionKPIs, "KPI aeroportuali (kWh per passeggero, disponibilità, tempi di risposta)",
			"Airport KPIs (kWh per passenger, availability, response times)", renderKPIs},
		{SectionChargeback, "Addebito PCA e 400 Hz per compagnia", "PCA and 400 Hz chargeback per airline", renderChargeback},
		{SectionSavings, "Risparmio della climatizzazione dei gate guidata dai voli", "Savings of the flight-driven gate HVAC", renderSavings},
	} {
		reports.RegisterSection(k.typ, reports.SectionKind{NameIt: k.it, NameEn: k.en, Validate: func(*reports.Section) error { return nil },
			Render: k.render})
	}
	reports.RegisterTemplate("airport-monthly", &reports.Definition{
		Title: "Aeroporto: report mensile", Language: "it", Vertical: modules.Airport,
		Header: reports.Header{ShowOrganization: true, ShowLogo: true},
		Sections: []reports.Section{
			{Type: reports.SectionText, Title: "Aeroporto", Text: "Organizzazione: {{organization}}. Periodo: {{period}}."},
			{Type: SectionKPIs, Title: "KPI"},
			{Type: SectionChargeback, Title: "PCA e 400 Hz per compagnia"},
			{Type: SectionSavings, Title: "Climatizzazione dei gate"},
		},
	})
}

// off is the block of a switched-off module, or of a source without a
// database.
func off(ctx context.Context, env *reports.SectionEnv) (reports.Block, bool) {
	if env.DB == nil {
		return reports.Block{Text: env.Word("Nessun dato.", "No data.")}, true
	}
	if !modules.Enabled(ctx, env.DB, env.OrgID, modules.Airport) {
		return reports.Block{Text: env.Word("Il modulo Aeroporto è disattivato per questa organizzazione.",
			"The Airport module is switched off for this organization.")}, true
	}
	return reports.Block{}, false
}

func cell(v float64, dec int, lang string) reports.Cell {
	x := v
	return reports.Cell{Text: reports.FormatNumber(v, dec, lang), Num: &x, Decimals: dec}
}

func tile(env *reports.SectionEnv, it, en string, v float64, dec int, unit string) reports.TileValue {
	x := v
	return reports.TileValue{Label: env.Word(it, en), Value: reports.FormatNumber(v, dec, env.Language), Num: &x, Unit: unit, Decimals: dec}
}

// energyTile is a figure of the energy, with how much of the period it is made
// of when that is less than nearly all of it.
func energyTile(env *reports.SectionEnv, k *KPIs, it, en string, v float64, dec int, unit string) reports.TileValue {
	t := tile(env, it, en, v, dec, unit)
	if c := k.EnergyCoverage; c != nil && reports.Partial(*c) {
		t.Note = reports.PartialText(*c, env.Language)
	}
	return t
}

// availabilityTable is each gate's availability, with the part of the period it
// is known for when some of it is missing.
func availabilityTable(env *reports.SectionEnv, k *KPIs) reports.Table {
	t := reports.Table{Caption: env.Word("Disponibilità per gate", "Availability per gate"),
		Columns: []string{"Gate", env.Word("Disponibilità %", "Availability %")}}
	whole := true
	for _, code := range sortedKeys(k.Availability) {
		t.Rows = append(t.Rows, []reports.Cell{{Text: code}, cell(k.Availability[code], 1, env.Language)})
		whole = whole && k.AvailabilityCoverage[code] >= 0.999
	}
	if whole {
		return t
	}
	t.Columns = append(t.Columns, env.Word("Dati %", "Data %"))
	for i, code := range sortedKeys(k.Availability) {
		c := k.AvailabilityCoverage[code]
		x := 100 * c
		t.Rows[i] = append(t.Rows[i], reports.Cell{Text: reports.FormatCoverage(c, env.Language), Num: &x, Decimals: 1})
		if reports.Partial(c) {
			t.Notes = append(t.Notes, reports.CoverageNote(code, c, env.Language))
		}
	}
	return t
}

func renderKPIs(ctx context.Context, env *reports.SectionEnv, s *reports.Section) (reports.Block, error) {
	if b, stop := off(ctx, env); stop {
		return b, nil
	}
	k, err := (&Store{DB: env.DB}).KPIsOver(ctx, env.OrgID, env.From, env.To)
	if err != nil {
		return reports.Block{}, err
	}
	tiles := []reports.TileValue{
		tile(env, "Movimenti", "Movements", float64(k.Movements), 0, ""),
		tile(env, "Passeggeri", "Passengers", float64(k.Passengers), 0, ""),
	}
	if k.EnergyKWh != nil {
		tiles = append(tiles, energyTile(env, k, "Energia", "Energy", *k.EnergyKWh, 0, "kWh"))
	}
	if k.KWhPerPax != nil {
		tiles = append(tiles, energyTile(env, k, "Energia per passeggero", "Energy per passenger", *k.KWhPerPax, 2, "kWh/pax"))
	}
	if k.AvailabilityMean != nil {
		tiles = append(tiles, tile(env, "Disponibilità pontili", "Bridge availability", *k.AvailabilityMean, 1, "%"))
	}
	if k.AckMinutes != nil {
		tiles = append(tiles, tile(env, "Tempo di presa in carico", "Time to acknowledge", *k.AckMinutes, 1, "min"))
	}
	if k.WOCompleteMinutes != nil {
		tiles = append(tiles, tile(env, "Tempo di risoluzione guasti", "Fault resolution time", *k.WOCompleteMinutes, 1, "min"))
	}
	b := reports.Block{Tiles: tiles}
	if len(k.Availability) > 0 {
		b.Tables = append(b.Tables, availabilityTable(env, k))
	}
	return b, nil
}

func renderChargeback(ctx context.Context, env *reports.SectionEnv, s *reports.Section) (reports.Block, error) {
	if b, stop := off(ctx, env); stop {
		return b, nil
	}
	rep, err := (&Store{DB: env.DB}).Chargeback(ctx, env.OrgID, env.From, env.To)
	if err != nil {
		return reports.Block{}, err
	}
	lang := env.Language
	tbl := reports.Table{Caption: env.Word("Per compagnia", "Per airline"), Columns: []string{env.Word("Compagnia", "Airline"),
		env.Word("Sessioni", "Sessions"), env.Word("PCA ore", "PCA hours"), "PCA kWh", env.Word("400 Hz ore", "400 Hz hours"), "400 Hz kWh",
		env.Word("Energia €", "Energy €"), env.Word("Tempo €", "Time €"), env.Word("Totale €", "Total €")}}
	var total float64
	for _, c := range rep.ByAirline {
		name := c.Airline
		if name == "" {
			name = env.Word("Non attribuito", "Unattributed")
		}
		tbl.Rows = append(tbl.Rows, []reports.Cell{{Text: name}, cell(float64(c.Sessions), 0, lang), cell(c.PCAHours, 2, lang),
			cell(c.PCAKWh, 1, lang), cell(c.GPUHours, 2, lang), cell(c.GPUKWh, 1, lang), cell(c.EnergyCost, 2, lang),
			cell(c.TimeCost, 2, lang), cell(c.Total, 2, lang)})
		total += c.Total
	}
	tiles := []reports.TileValue{tile(env, "Sessioni", "Sessions", float64(len(rep.Sessions)), 0, ""),
		tile(env, "Totale addebitato", "Total charged", total, 2, "€"),
		tile(env, "Prezzo dell'energia", "Energy price", rep.Rates.EURPerKWh, 4, "€/kWh")}
	if len(rep.ByAirline) == 0 {
		return reports.Block{Tiles: tiles, Text: env.Word("Nessun uso di PCA o 400 Hz nel periodo.", "No PCA or 400 Hz use in the period.")}, nil
	}
	return reports.Block{Tiles: tiles, Tables: []reports.Table{tbl}}, nil
}

func renderSavings(ctx context.Context, env *reports.SectionEnv, s *reports.Section) (reports.Block, error) {
	if b, stop := off(ctx, env); stop {
		return b, nil
	}
	rep, err := (&Store{DB: env.DB}).SavingsOver(ctx, env.OrgID, env.From, env.To)
	if err != nil {
		return reports.Block{}, err
	}
	lang := env.Language
	t := rep.Total
	tiles := []reports.TileValue{
		tile(env, "Ore con i voli", "Hours with the flights", t.FlightHours, 1, "h"),
		tile(env, "Ore a orario fisso", "Hours on the fixed schedule", t.FixedHours, 1, "h"),
		tile(env, "Energia risparmiata", "Energy saved", t.SavedKWh, 0, "kWh"),
		tile(env, "Risparmio", "Saving", t.SavedCost, 2, "€"),
		tile(env, "Risparmio %", "Saving %", t.SavedPct, 1, "%"),
	}
	tbl := reports.Table{Caption: env.Word("Per gate", "Per gate"), Columns: []string{"Gate", env.Word("Ore voli", "Flight hours"),
		env.Word("Ore fisse", "Fixed hours"), "kWh", "€", "%", env.Word("Base", "Basis")}}
	for _, g := range rep.Gates {
		tbl.Rows = append(tbl.Rows, []reports.Cell{{Text: g.Gate}, cell(g.FlightHours, 1, lang), cell(g.FixedHours, 1, lang),
			cell(g.SavedKWh, 0, lang), cell(g.SavedCost, 2, lang), cell(g.SavedPct, 1, lang), {Text: g.Basis}})
	}
	return reports.Block{Tiles: tiles, Tables: []reports.Table{tbl}}, nil
}

func sortedKeys(m map[string]float64) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
