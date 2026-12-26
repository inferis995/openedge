package resources

import (
	"context"
	"sort"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// Report sections of the module (internal/reports, RegisterSection): the
// KPIs (bookings, use, availability, energy per person), the services
// charged to each customer, the saving of each resource run by its bookings.
// The shipped template "resources-monthly" puts the three together.
const (
	SectionKPIs    = "resource_kpis"
	SectionCharges = "resource_charges"
	SectionSavings = "resource_savings"
)

func init() {
	for _, k := range []struct {
		typ, it, en string
		render      func(context.Context, *reports.SectionEnv, *Store) (reports.Block, error)
	}{
		{SectionKPIs, "KPI delle risorse (prenotazioni, utilizzo, disponibilità, kWh per persona)",
			"Resource KPIs (bookings, utilization, availability, kWh per person)", renderKPIs},
		{SectionCharges, "Servizi delle risorse addebitati per cliente", "Resource services charged per customer", renderCharges},
		{SectionSavings, "Risparmio delle risorse guidate dalle prenotazioni", "Savings of the booking-driven resources", renderSavings},
	} {
		render := k.render
		reports.RegisterSection(k.typ, reports.SectionKind{NameIt: k.it, NameEn: k.en, Validate: func(*reports.Section) error { return nil },
			Render: func(ctx context.Context, env *reports.SectionEnv, _ *reports.Section) (reports.Block, error) {
				if env.DB == nil {
					return reports.Block{Text: env.Word("Nessun dato.", "No data.")}, nil
				}
				if !modules.Enabled(ctx, env.DB, env.OrgID, modules.Resources) {
					return reports.Block{Text: env.Word("Il modulo Risorse e prenotazioni è disattivato per questa organizzazione.",
						"The Resources and bookings module is switched off for this organization.")}, nil
				}
				return render(ctx, env, &Store{DB: env.DB})
			}})
	}
	reports.RegisterTemplate("resources-monthly", &reports.Definition{
		Title: "Risorse e prenotazioni: report mensile", Language: "it", Vertical: modules.Resources,
		Header: reports.Header{ShowOrganization: true, ShowLogo: true},
		Sections: []reports.Section{
			{Type: reports.SectionText, Title: "Risorse e prenotazioni", Text: "Organizzazione: {{organization}}. Periodo: {{period}}."},
			{Type: SectionKPIs, Title: "KPI"},
			{Type: SectionCharges, Title: "Servizi per cliente"},
			{Type: SectionSavings, Title: "Risparmio"},
		},
	})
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
func energyTile(env *reports.SectionEnv, k *KPIs, it, en string, v float64, dec int) reports.TileValue {
	t := tile(env, it, en, v, dec, "kWh")
	if c := k.EnergyCoverage; c != nil && reports.Partial(*c) {
		t.Note = reports.PartialText(*c, env.Language)
	}
	return t
}

// perResource is the table of the resources: how much each was booked and
// available, with a note under it for those known for part of the period.
func perResource(env *reports.SectionEnv, k *KPIs) reports.Table {
	tbl := reports.Table{Caption: env.Word("Per risorsa", "Per resource"),
		Columns: []string{env.Word("Risorsa", "Resource"), env.Word("Utilizzo %", "Utilization %"), env.Word("Disponibilità %", "Availability %")}}
	codes := map[string]bool{}
	for _, m := range []map[string]float64{k.Utilization, k.Availability} {
		for c := range m {
			codes[c] = true
		}
	}
	for _, code := range sorted(codes) {
		row := []reports.Cell{{Text: code}}
		for _, m := range []map[string]float64{k.Utilization, k.Availability} {
			if v, ok := m[code]; ok {
				row = append(row, cell(v, 1, env.Language))
			} else {
				row = append(row, reports.Cell{Text: "–"})
			}
		}
		tbl.Rows = append(tbl.Rows, row)
		if c, ok := k.AvailabilityCoverage[code]; ok && reports.Partial(c) {
			tbl.Notes = append(tbl.Notes, reports.CoverageNote(code, c, env.Language))
		}
	}
	return tbl
}

func renderKPIs(ctx context.Context, env *reports.SectionEnv, st *Store) (reports.Block, error) {
	k, err := st.KPIsOver(ctx, env.OrgID, env.From, env.To)
	if err != nil {
		return reports.Block{}, err
	}
	b := reports.Block{Tiles: []reports.TileValue{
		tile(env, "Prenotazioni", "Bookings", float64(k.Bookings), 0, ""),
		tile(env, "Annullate", "Cancelled", float64(k.Cancelled), 0, ""),
		tile(env, "Persone", "People", float64(k.People), 0, ""),
	}}
	for _, t := range []struct {
		it, en string
		v      *float64
	}{
		{"Utilizzo medio", "Mean utilization", k.UtilizationMean},
		{"Disponibilità media", "Mean availability", k.AvailabilityMean},
	} {
		if t.v != nil {
			b.Tiles = append(b.Tiles, tile(env, t.it, t.en, *t.v, 1, "%"))
		}
	}
	if k.EnergyKWh != nil {
		b.Tiles = append(b.Tiles, energyTile(env, k, "Energia", "Energy", *k.EnergyKWh, 0))
	}
	if k.KWhPerPerson != nil {
		b.Tiles = append(b.Tiles, energyTile(env, k, "Energia per persona", "Energy per person", *k.KWhPerPerson, 2))
	}
	if len(k.Utilization)+len(k.Availability) > 0 {
		b.Tables = append(b.Tables, perResource(env, k))
	}
	return b, nil
}

func sorted(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func renderCharges(ctx context.Context, env *reports.SectionEnv, st *Store) (reports.Block, error) {
	rep, err := st.ChargesOver(ctx, env.OrgID, env.From, env.To)
	if err != nil {
		return reports.Block{}, err
	}
	lang, cur := env.Language, rep.Currency
	b := reports.Block{Tiles: []reports.TileValue{tile(env, "Sessioni", "Sessions", float64(len(rep.Sessions)), 0, ""),
		tile(env, "Costo dei servizi", "Cost of the services", rep.Total, 2, cur),
		tile(env, "Prezzo dell'energia", "Energy price", rep.PriceKWh, 4, cur+"/kWh")}}
	if len(rep.ByCustomer) == 0 {
		b.Text = env.Word("Nessun servizio usato nel periodo.", "No service used in the period.")
		return b, nil
	}
	money := func(it, en string) string { return env.Word(it, en) + " (" + cur + ")" }
	tbl := reports.Table{Caption: env.Word("Per cliente e servizio", "Per customer and service"), Columns: []string{env.Word("Cliente", "Customer"),
		env.Word("Servizio", "Service"), env.Word("Sessioni", "Sessions"), env.Word("Ore", "Hours"), "kWh",
		money("Energia", "Energy"), money("Tempo", "Time"), money("Totale", "Total")}}
	row := func(customer, service string, u *Usage) []reports.Cell {
		return []reports.Cell{{Text: customer}, {Text: service}, cell(float64(u.Sessions), 0, lang), cell(u.Hours, 2, lang), cell(u.KWh, 1, lang),
			cell(u.EnergyCost, 2, lang), cell(u.TimeCost, 2, lang), cell(u.Total, 2, lang)}
	}
	for i := range rep.ByCustomer {
		c := &rep.ByCustomer[i]
		name := c.Customer
		if name == "" {
			name = env.Word("Non attribuito", "Unattributed")
		}
		for j := range c.Lines {
			tbl.Rows = append(tbl.Rows, row(name, c.Lines[j].Name, &c.Lines[j].Usage))
		}
		if len(c.Lines) > 1 {
			tbl.Rows = append(tbl.Rows, row(name, env.Word("Totale", "Total"), &c.Usage))
		}
	}
	b.Tables = []reports.Table{tbl}
	return b, nil
}

func renderSavings(ctx context.Context, env *reports.SectionEnv, st *Store) (reports.Block, error) {
	rep, err := st.SavingsOver(ctx, env.OrgID, env.From, env.To)
	if err != nil {
		return reports.Block{}, err
	}
	lang, cur, t := env.Language, rep.Currency, rep.Total
	tiles := []reports.TileValue{
		tile(env, "Ore con le prenotazioni", "Hours with the bookings", t.RunHours, 1, "h"),
		tile(env, "Ore a orario fisso", "Hours on the fixed schedule", t.FixedHours, 1, "h"),
		tile(env, "Energia risparmiata", "Energy saved", t.SavedKWh, 0, "kWh"),
		tile(env, "Risparmio", "Saving", t.SavedCost, 2, cur),
		tile(env, "Risparmio %", "Saving %", t.SavedPct, 1, "%"),
	}
	tbl := reports.Table{Caption: env.Word("Per risorsa", "Per resource"), Columns: []string{env.Word("Risorsa", "Resource"),
		env.Word("Ore di marcia", "Hours run"), env.Word("Ore fisse", "Fixed hours"), "kWh", cur, "%", env.Word("Base", "Basis")}}
	basis := map[string]string{"commands": env.Word("comandi inviati", "commands sent"), "plan": env.Word("prenotazioni", "bookings")}
	for _, r := range rep.Resources {
		tbl.Rows = append(tbl.Rows, []reports.Cell{{Text: r.Resource}, cell(r.RunHours, 1, lang), cell(r.FixedHours, 1, lang),
			cell(r.SavedKWh, 0, lang), cell(r.SavedCost, 2, lang), cell(r.SavedPct, 1, lang), {Text: basis[r.Basis]}})
	}
	return reports.Block{Tiles: tiles, Tables: []reports.Table{tbl}}, nil
}
