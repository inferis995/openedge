package fdd

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// SectionFaults is the report section of the faults by cost (module fdd):
// the faults active at some time in the period, the costliest first, with
// what each cost over the period. Params: {"equipment_id": N} (optional).
const SectionFaults = "fdd_faults"

// FaultsSectionParams are the section's settings.
type FaultsSectionParams struct {
	EquipmentID int `json:"equipment_id"`
}

func faultsParams(s *reports.Section) (FaultsSectionParams, error) {
	var p FaultsSectionParams
	if len(s.Params) > 0 {
		if err := json.Unmarshal(s.Params, &p); err != nil {
			return p, fmt.Errorf("params: %v", err)
		}
	}
	return p, nil
}

func init() {
	reports.RegisterSection(SectionFaults, reports.SectionKind{
		NameIt: "Guasti HVAC per costo (FDD)", NameEn: "HVAC faults by cost (FDD)",
		Validate: func(s *reports.Section) error {
			_, err := faultsParams(s)
			return err
		},
		Check: func(ctx context.Context, db *sql.DB, orgID int, s *reports.Section) error {
			p, err := faultsParams(s)
			if err != nil || p.EquipmentID <= 0 {
				return err
			}
			var one int
			if db.QueryRowContext(ctx, `SELECT 1 FROM fdd_equipment WHERE id = $1 AND org_id = $2`, p.EquipmentID, orgID).Scan(&one) != nil {
				return fmt.Errorf("unit %d is not one of this organization's", p.EquipmentID)
			}
			return nil
		},
		Render: renderFaults,
	})
	reports.RegisterTemplate("fdd-faults-by-cost", &reports.Definition{
		Title: "Guasti HVAC per costo", Language: "it", Vertical: modules.FDD,
		Header: reports.Header{ShowOrganization: true, ShowLogo: true},
		Sections: []reports.Section{
			{Type: reports.SectionText, Title: "Diagnostica", Text: "Organizzazione: {{organization}}. Periodo: {{period}}.\n" +
				"Costo stimato: potenza sprecata dalla regola × prezzo dell'energia (tariffa del pacchetto Energia o prezzo configurato)."},
			{Type: SectionFaults, Title: "Guasti per costo"},
		},
	})
}

// PeriodCost is what a fault cost over [from, to).
func PeriodCost(f *Fault, from, to, now time.Time) (float64, float64) {
	start := f.StartedAt
	end := now
	if f.ClearedAt != nil {
		end = *f.ClearedAt
	}
	if start.Before(from) {
		start = from
	}
	if end.After(to) {
		end = to
	}
	if !end.After(start) {
		return 0, 0
	}
	h := end.Sub(start).Hours()
	return round(h, 3), round(h*f.CostPerHour, 2)
}

func renderFaults(ctx context.Context, env *reports.SectionEnv, s *reports.Section) (reports.Block, error) {
	p, err := faultsParams(s)
	if err != nil {
		return reports.Block{}, err
	}
	if env.DB == nil {
		return reports.Block{Text: env.Word("Nessun dato.", "No data.")}, nil
	}
	if !modules.Enabled(ctx, env.DB, env.OrgID, modules.FDD) {
		return reports.Block{Text: env.Word("Il modulo FDD è disattivato per questa organizzazione.",
			"The FDD module is switched off for this organization.")}, nil
	}
	st := &Store{DB: env.DB}
	from, to := env.From, env.To
	list, err := st.ListFaults(ctx, env.OrgID, FaultFilter{EquipmentID: p.EquipmentID, From: &from, To: &to, Limit: 1000})
	if err != nil {
		return reports.Block{}, err
	}
	type line struct {
		f           Fault
		hours, cost float64
	}
	now := time.Now()
	var lines []line
	var total, perHour float64
	active := 0
	for i := range list {
		h, c := PeriodCost(&list[i], from, to, now)
		if h == 0 {
			continue
		}
		lines = append(lines, line{list[i], h, c})
		total += c
		if list[i].Status == "active" {
			active++
			perHour += list[i].CostPerHour
		}
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].cost > lines[j].cost })
	lang := env.Language
	num := func(v float64, dec int) reports.Cell {
		x := v
		return reports.Cell{Text: reports.FormatNumber(v, dec, lang), Num: &x, Decimals: dec}
	}
	tile := func(it, en string, v float64, dec int, unit string) reports.TileValue {
		x := v
		return reports.TileValue{Label: env.Word(it, en), Value: reports.FormatNumber(v, dec, lang), Num: &x, Unit: unit, Decimals: dec}
	}
	tiles := []reports.TileValue{
		tile("Guasti nel periodo", "Faults in the period", float64(len(lines)), 0, ""),
		tile("Attivi ora", "Active now", float64(active), 0, ""),
		tile("Costo stimato nel periodo", "Estimated cost in the period", total, 2, "€"),
		tile("Costo orario dei guasti attivi", "Hourly cost of the active faults", perHour, 2, "€/h"),
	}
	tbl := reports.Table{Caption: env.Word("Dal più costoso", "Costliest first"), Columns: []string{
		env.Word("Apparecchio", "Unit"), env.Word("Guasto", "Fault"), env.Word("Inizio", "Start"),
		env.Word("Ore", "Hours"), "€/h", "€"}}
	actions := reports.Table{Caption: env.Word("Azioni consigliate", "Recommended actions"), Text: true,
		Columns: []string{env.Word("Guasto", "Fault"), env.Word("Azione", "Action")}}
	seen := map[string]bool{}
	for i := range lines {
		l := &lines[i]
		start := l.f.StartedAt.In(env.Zone).Format("02/01 15:04")
		if lang == "en" {
			start = l.f.StartedAt.In(env.Zone).Format("01/02 15:04")
		}
		tbl.Rows = append(tbl.Rows, []reports.Cell{{Text: l.f.Equipment}, {Text: l.f.Name(lang)}, {Text: start},
			num(l.hours, 2), num(l.f.CostPerHour, 2), num(l.cost, 2)})
		if !seen[l.f.RuleKey] {
			seen[l.f.RuleKey] = true
			action := l.f.ActionIt
			if lang == "en" {
				action = l.f.ActionEn
			}
			actions.Rows = append(actions.Rows, []reports.Cell{{Text: l.f.Name(lang)}, {Text: action}})
		}
	}
	if len(lines) == 0 {
		return reports.Block{Tiles: tiles, Text: env.Word("Nessun guasto nel periodo.", "No fault in the period.")}, nil
	}
	return reports.Block{Tiles: tiles, Tables: []reports.Table{tbl, actions}}, nil
}
