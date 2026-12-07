package cmms

import (
	"context"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// SectionMonthly is the report section of the maintenance (module cmms):
// the work orders of the period, the backlog, the hours and costs, MTBF and
// MTTR per asset.
const SectionMonthly = "cmms_summary"

func init() {
	reports.RegisterSection(SectionMonthly, reports.SectionKind{
		NameIt: "Manutenzione: ordini di lavoro, backlog, costi, MTBF e MTTR", NameEn: "Maintenance: work orders, backlog, costs, MTBF and MTTR",
		Validate: func(*reports.Section) error { return nil },
		Render:   renderMonthly,
	})
	reports.RegisterTemplate("cmms-monthly", &reports.Definition{
		Title: "Manutenzione mensile", Language: "it", Vertical: modules.CMMS,
		Header: reports.Header{ShowOrganization: true, ShowLogo: true},
		Sections: []reports.Section{
			{Type: reports.SectionText, Title: "Manutenzione", Text: "Organizzazione: {{organization}}. Periodo: {{period}}.\n" +
				"MTTR: tempo medio di riparazione degli ordini correttivi completati; MTBF: tempo di funzionamento fra due guasti."},
			{Type: SectionMonthly, Title: "Ordini di lavoro e affidabilità"},
		},
	})
}

func renderMonthly(ctx context.Context, env *reports.SectionEnv, s *reports.Section) (reports.Block, error) {
	if env.DB == nil {
		return reports.Block{Text: env.Word("Nessun dato.", "No data.")}, nil
	}
	if !modules.Enabled(ctx, env.DB, env.OrgID, modules.CMMS) {
		return reports.Block{Text: env.Word("Il modulo Manutenzione (CMMS) è disattivato per questa organizzazione.",
			"The Maintenance (CMMS) module is switched off for this organization.")}, nil
	}
	k, err := (&Store{DB: env.DB}).KPIsOver(ctx, env.OrgID, env.From, env.To)
	if err != nil {
		return reports.Block{}, err
	}
	lang := env.Language
	tile := func(it, en string, v float64, dec int, unit string) reports.TileValue {
		x := v
		return reports.TileValue{Label: env.Word(it, en), Value: reports.FormatNumber(v, dec, lang), Num: &x, Unit: unit, Decimals: dec}
	}
	num := func(p *float64, dec int) reports.Cell {
		if p == nil {
			return reports.Cell{Text: "—"}
		}
		x := *p
		return reports.Cell{Text: reports.FormatNumber(x, dec, lang), Num: &x, Decimals: dec}
	}
	tiles := []reports.TileValue{
		tile("Ordini aperti nel periodo", "Work orders opened", float64(k.Created), 0, ""),
		tile("Ordini completati", "Work orders completed", float64(k.Completed), 0, ""),
		tile("Preventivi sul totale", "Preventive share", k.PreventiveShare, 1, "%"),
		tile("Backlog", "Backlog", float64(k.Backlog.Open), 0, ""),
		tile("Scaduti", "Overdue", float64(k.Backlog.Overdue), 0, ""),
		tile("Ore di lavoro", "Labor hours", k.LaborHours, 1, "h"),
		tile("Costo manodopera", "Labor cost", k.LaborCost, 2, "€"),
		tile("Costo ricambi", "Parts cost", k.PartsCost, 2, "€"),
	}
	tbl := reports.Table{Caption: env.Word("Affidabilità per cespite", "Reliability per asset"), Columns: []string{
		env.Word("Cespite", "Asset"), env.Word("Guasti", "Failures"), env.Word("Ore di riparazione", "Repair hours"),
		"MTTR h", "MTBF h", env.Word("Disponibilità %", "Availability %")}}
	for i := range k.Reliability {
		r := &k.Reliability[i]
		hours, avail, failures := r.RepairHours, r.Availability, float64(r.Failures)
		tbl.Rows = append(tbl.Rows, []reports.Cell{{Text: r.Asset}, num(&failures, 0), num(&hours, 2), num(r.MTTRHours, 2),
			num(r.MTBFHours, 1), num(&avail, 2)})
	}
	if len(tbl.Rows) == 0 {
		return reports.Block{Tiles: tiles, Text: env.Word("Nessun guasto riparato nel periodo.", "No failure repaired in the period.")}, nil
	}
	return reports.Block{Tiles: tiles, Tables: []reports.Table{tbl}}, nil
}
