package energy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// The pack's report sections and shipped templates (internal/reports): the
// report engine generates, schedules, archives and emails them like any
// other; these say what an energy section shows.

// Section types.
const (
	SectionBalance = "energy_balance" // the meter tree with bands, costs and the unmetered share
	SectionCost    = "energy_cost"    // cost centers × bands: energy and cost
	SectionEnPI    = "enpi"           // an EnPI (and its baseline: expected, CUSUM)
	SectionCO2     = "energy_co2"     // carriers: energy, primary, TEP, CO₂ by scope
	SectionYoY     = "energy_yoy"     // each root meter against the same period a year before
	SectionPeaks   = "energy_peaks"   // the highest quarter hours
)

// SectionParams are the settings of an energy section (Section.Params).
type SectionParams struct {
	SiteID     int    `json:"site_id,omitempty"`
	Carrier    string `json:"carrier,omitempty"`
	EnPIID     int    `json:"enpi_id,omitempty"`
	BaselineID int    `json:"baseline_id,omitempty"`
	MeterID    int    `json:"meter_id,omitempty"`
	Top        int    `json:"top,omitempty"`
}

func sectionParams(s *reports.Section) (SectionParams, error) {
	var p SectionParams
	if len(s.Params) == 0 {
		return p, nil
	}
	dec := json.NewDecoder(strings.NewReader(string(s.Params)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return p, fmt.Errorf("params: %v", err)
	}
	if p.Carrier != "" {
		if _, ok := CarrierByKey(p.Carrier); !ok {
			return p, fmt.Errorf("unknown carrier %q", p.Carrier)
		}
	}
	if p.SiteID < 0 || p.EnPIID < 0 || p.BaselineID < 0 || p.MeterID < 0 || p.Top < 0 || p.Top > 500 {
		return p, fmt.Errorf("params out of range")
	}
	return p, nil
}

func init() {
	validate := func(s *reports.Section) error {
		_, err := sectionParams(s)
		return err
	}
	render := func(f func(ctx context.Context, env *reports.SectionEnv, st *Store, p SectionParams, per Period) (reports.Block, error)) func(context.Context, *reports.SectionEnv, *reports.Section) (reports.Block, error) {
		return func(ctx context.Context, env *reports.SectionEnv, s *reports.Section) (reports.Block, error) {
			p, err := sectionParams(s)
			if err != nil {
				return reports.Block{}, err
			}
			if env.DB == nil {
				return textBlock(env.Word("Nessun dato energetico.", "No energy data.")), nil
			}
			if !modules.Enabled(ctx, env.DB, env.OrgID, modules.Energy) {
				return textBlock(env.Word("Il modulo Energia è disattivato per questa organizzazione.",
					"The Energy module is switched off for this organization.")), nil
			}
			if p.SiteID == 0 {
				p.SiteID = env.SiteID
			}
			per := reportPeriod(env)
			return f(ctx, env, &Store{DB: env.DB}, p, per)
		}
	}
	reports.RegisterSection(SectionBalance, reports.SectionKind{NameIt: "Bilancio energetico (albero dei contatori)",
		NameEn: "Energy balance (meter tree)", Validate: validate, Render: render(balanceBlock)})
	reports.RegisterSection(SectionCost, reports.SectionKind{NameIt: "Consumi e costi per centro di costo e fascia",
		NameEn: "Energy and cost by cost center and band", Validate: validate, Render: render(costBlock)})
	reports.RegisterSection(SectionEnPI, reports.SectionKind{NameIt: "EnPI e baseline (CUSUM)", NameEn: "EnPI and baseline (CUSUM)",
		Validate: func(s *reports.Section) error {
			p, err := sectionParams(s)
			if err == nil && p.EnPIID == 0 && p.BaselineID == 0 {
				err = fmt.Errorf("give enpi_id or baseline_id in params")
			}
			return err
		}, Render: render(enpiBlock)})
	reports.RegisterSection(SectionCO2, reports.SectionKind{NameIt: "Vettori, energia primaria, TEP e CO₂ (Scope 1 e 2)",
		NameEn: "Carriers, primary energy, TOE and CO₂ (Scope 1 and 2)", Validate: validate, Render: render(co2Block)})
	reports.RegisterSection(SectionYoY, reports.SectionKind{NameIt: "Confronto con l'anno precedente", NameEn: "Year over year",
		Validate: validate, Render: render(yoyBlock)})
	reports.RegisterSection(SectionPeaks, reports.SectionKind{NameIt: "Picchi di potenza al quarto d'ora", NameEn: "Quarter-hour power peaks",
		Validate: validate, Render: render(peaksBlock)})

	reports.RegisterTemplate("energy-monthly-cost-centers", &reports.Definition{
		Title: "Report energia mensile per centro di costo", Language: "it", Vertical: "energy",
		Header: reports.Header{ShowOrganization: true, ShowLogo: true},
		Sections: []reports.Section{
			{Type: SectionCost, Title: "Consumi e costi per centro di costo (F1/F2/F3)", Params: json.RawMessage(`{"carrier":"electricity"}`)},
			{Type: SectionBalance, Title: "Bilancio dei contatori e quota non misurata"},
			{Type: SectionCO2, Title: "Vettori energetici ed emissioni"},
			{Type: SectionPeaks, Title: "Picchi di potenza", Params: json.RawMessage(`{"top":10}`)},
		},
	})
	reports.RegisterTemplate("energy-diagnosis-102", &reports.Definition{
		Title: "Sintesi della diagnosi energetica (D.Lgs. 102/2014)", Language: "it", Vertical: "energy",
		Header: reports.Header{ShowOrganization: true, ShowLogo: true},
		Sections: []reports.Section{
			{Type: reports.SectionText, Title: "1. Dati generali", Text: "Organizzazione: {{organization}}. Sito: {{site}}. Periodo di riferimento: {{period}}.\n" +
				"Descrivere l'attività, i prodotti, gli orari e i giorni di lavoro, il referente e l'auditor (EGE / ESCo certificati)."},
			{Type: SectionCO2, Title: "2. Vettori energetici: consumi, energia primaria, TEP ed emissioni"},
			{Type: SectionBalance, Title: "3. Modello energetico: albero dei contatori e quote non misurate"},
			{Type: SectionCost, Title: "4. Ripartizione per centro di costo (attività principali, servizi ausiliari, servizi generali)"},
			{Type: SectionYoY, Title: "5. Andamento rispetto all'anno precedente"},
			{Type: SectionPeaks, Title: "6. Potenza: picchi al quarto d'ora", Params: json.RawMessage(`{"top":10}`)},
			{Type: reports.SectionText, Title: "7. Indicatori di prestazione energetica",
				Text: "Aggiungere qui una sezione «enpi» per ciascun EnPI dell'organizzazione (params: {\"enpi_id\": N}) con la sua baseline."},
			{Type: reports.SectionText, Title: "8. Interventi di miglioramento individuati",
				Text: "Per ciascun intervento: descrizione, risparmio atteso (kWh, TEP, €), investimento, tempo di ritorno, priorità."},
		},
	})
	reports.RegisterTemplate("energy-yoy", &reports.Definition{
		Title: "Energia: confronto con l'anno precedente", Language: "it", Vertical: "energy",
		Header:   reports.Header{ShowOrganization: true, ShowLogo: true},
		Sections: []reports.Section{{Type: SectionYoY, Title: "Contatori generali"}, {Type: SectionCO2, Title: "Vettori ed emissioni"}},
	})
}

// reportPeriod is the report's period as energy days in the report's zone.
func reportPeriod(env *reports.SectionEnv) Period {
	loc := env.Zone
	if loc == nil {
		loc = time.UTC
	}
	from := env.From.In(loc)
	to := env.To.In(loc)
	p := Period{From: from.Format("2006-01-02"), To: to.Format("2006-01-02")}
	if to.Hour() != 0 || to.Minute() != 0 { // a custom period ending mid-day: that day counts
		p.To = to.AddDate(0, 0, 1).Format("2006-01-02")
	}
	if p.To <= p.From {
		p.To = from.AddDate(0, 0, 1).Format("2006-01-02")
	}
	return p
}

func textBlock(s string) reports.Block { return reports.Block{Text: s} }

func num(v float64, dec int, lang string) reports.Cell {
	x := v
	return reports.Cell{Text: reports.FormatNumber(v, dec, lang), Num: &x, Decimals: dec}
}

func tile(label string, v float64, dec int, unit, lang string) reports.TileValue {
	x := v
	return reports.TileValue{Label: label, Value: reports.FormatNumber(v, dec, lang), Num: &x, Unit: unit, Decimals: dec}
}

// amountCell is a figure of an amount, a dash when nothing was measured.
func amountCell(a *Amount, v float64, dec int, lang string) reports.Cell {
	if a.Days == 0 {
		return reports.Cell{Text: "–"}
	}
	return num(v, dec, lang)
}

// partTile is a tile that says how much of the period its figure is made of,
// when it is not nearly all of it, and has no figure when it is none.
func partTile(label string, v float64, dec int, unit, lang string, c *Coverage) reports.TileValue {
	t := tile(label, v, dec, unit, lang)
	switch {
	case c.Part == nil:
	case c.KnownHours == 0:
		t.Value, t.Num = "–", nil
	case c.incomplete():
		t.Note = reports.PartialText(*c.Part, lang)
	}
	return t
}

// knownColumn is the last column of a table of totals: the part of the period
// each row is made of.
type knownColumn struct {
	lang  string
	cells []reports.Cell
	notes []string
	holes bool
}

// fewNotes is how many rows are named one by one under a table.
const fewNotes = 5

func (k *knownColumn) row(name string, c *Coverage) {
	if c.Part == nil {
		k.cells = append(k.cells, reports.Cell{Text: "–"})
		return
	}
	k.holes = k.holes || *c.Part < 0.999
	p := math.Floor(*c.Part*1000+1e-6) / 10
	k.cells = append(k.cells, reports.Cell{Text: reports.FormatCoverage(*c.Part, k.lang), Num: &p, Decimals: 1})
	if c.incomplete() {
		k.notes = append(k.notes, reports.CoverageNote(name, *c.Part, k.lang))
	}
}

// into adds the column to the table when a row has something missing.
func (k *knownColumn) into(t *reports.Table, heading string) {
	if !k.holes {
		return
	}
	t.Columns = append(t.Columns, heading)
	for i := range k.cells {
		t.Rows[i] = append(t.Rows[i], k.cells[i])
	}
	if n := len(k.notes); n > fewNotes {
		k.notes = []string{fmt.Sprintf("%d righe sono fatte con meno del 95 %% dei dati del periodo (colonna «%s»); il resto non è contato.", n, heading)}
		if k.lang == "en" {
			k.notes[0] = fmt.Sprintf("%d rows are made of less than 95 %% of the period's data (column “%s”); the rest is not counted.", n, heading)
		}
	}
	t.Notes = append(t.Notes, k.notes...)
}

func carrierName(k, lang string) string {
	c, ok := CarrierByKey(k)
	if !ok {
		return k
	}
	if lang == "en" {
		return c.En
	}
	return c.It
}

func unitOf(k string) string {
	if c, ok := CarrierByKey(k); ok {
		return c.Unit
	}
	return ""
}

func balanceBlock(ctx context.Context, env *reports.SectionEnv, st *Store, p SectionParams, per Period) (reports.Block, error) {
	b, err := st.Balance(ctx, env.OrgID, p.SiteID, per)
	if err != nil {
		return reports.Block{}, err
	}
	lang := env.Language
	t := reports.Table{Columns: []string{env.Word("Contatore", "Meter"), env.Word("Vettore", "Carrier"), env.Word("Unità", "Unit"),
		env.Word("Totale", "Total")}}
	t.Columns = append(t.Columns, b.Bands...)
	t.Columns = append(t.Columns, env.Word("Costo €", "Cost €"), env.Word("Non misurato", "Unmetered"), "%")
	known := knownColumn{lang: lang}
	var walk func(n *Node, depth int)
	walk = func(n *Node, depth int) {
		if p.Carrier != "" && n.Meter.Carrier != p.Carrier {
			return
		}
		row := []reports.Cell{{Text: strings.Repeat("· ", depth) + n.Meter.Name}, {Text: carrierName(n.Meter.Carrier, lang)},
			{Text: unitOf(n.Meter.Carrier)}, amountCell(&n.Amount, n.Amount.Quantity, 2, lang)}
		for _, bd := range b.Bands {
			row = append(row, amountCell(&n.Amount, n.Amount.ByBand[bd], 2, lang))
		}
		row = append(row, amountCell(&n.Amount, RoundCents(n.Amount.Cost), 2, lang))
		if n.Unmetered != nil {
			row = append(row, num(n.Unmetered.Quantity, 2, lang))
			if n.UnmeteredPct != nil {
				row = append(row, num(*n.UnmeteredPct, 1, lang))
			} else {
				row = append(row, reports.Cell{Text: "–"})
			}
		} else {
			row = append(row, reports.Cell{Text: ""}, reports.Cell{Text: ""})
		}
		t.Rows = append(t.Rows, row)
		known.row(n.Meter.Name, &n.Amount.Coverage)
		for _, c := range n.Children {
			walk(c, depth+1)
		}
	}
	for _, r := range b.Roots {
		walk(r, 0)
	}
	if len(t.Rows) == 0 {
		return textBlock(env.Word("Nessun contatore.", "No meters.")), nil
	}
	known.into(&t, env.Word("Dati %", "Data %"))
	return reports.Block{Tables: []reports.Table{t}}, nil
}

func costBlock(ctx context.Context, env *reports.SectionEnv, st *Store, p SectionParams, per Period) (reports.Block, error) {
	b, err := st.Balance(ctx, env.OrgID, p.SiteID, per)
	if err != nil {
		return reports.Block{}, err
	}
	lang := env.Language
	carrier := p.Carrier
	if carrier == "" {
		carrier = Electricity
	}
	unit := unitOf(carrier)
	t := reports.Table{Columns: []string{env.Word("Centro di costo", "Cost center")}}
	for _, bd := range b.Bands {
		t.Columns = append(t.Columns, unit+" "+bd)
	}
	t.Columns = append(t.Columns, unit+" "+env.Word("totale", "total"))
	for _, bd := range b.Bands {
		t.Columns = append(t.Columns, "€ "+bd)
	}
	t.Columns = append(t.Columns, "€ "+env.Word("totale", "total"))
	ccs := make([]string, 0, len(b.CostCenters))
	for cc, byC := range b.CostCenters {
		if _, ok := byC[carrier]; ok {
			ccs = append(ccs, cc)
		}
	}
	sort.Slice(ccs, func(i, j int) bool {
		if (ccs[i] == Unassigned) != (ccs[j] == Unassigned) {
			return ccs[j] == Unassigned
		}
		return ccs[i] < ccs[j]
	})
	known := knownColumn{lang: lang}
	add := func(name string, a *Amount) {
		row := []reports.Cell{{Text: name}}
		for _, bd := range b.Bands {
			row = append(row, amountCell(a, a.ByBand[bd], 2, lang))
		}
		row = append(row, amountCell(a, a.Quantity, 2, lang))
		for _, bd := range b.Bands {
			row = append(row, amountCell(a, RoundCents(a.Costs[bd]), 2, lang))
		}
		t.Rows = append(t.Rows, append(row, amountCell(a, RoundCents(a.Cost), 2, lang)))
		known.row(name, &a.Coverage)
	}
	var total Amount
	for _, cc := range ccs {
		a := b.CostCenters[cc][carrier]
		total = total.Plus(&a)
		if cc == Unassigned {
			cc = env.Word("Non assegnato", "Unassigned")
		}
		add(cc, &a)
	}
	add(env.Word("Totale", "Total"), &total)
	known.into(&t, env.Word("Dati %", "Data %"))
	tiles := []reports.TileValue{
		partTile(carrierName(carrier, lang), total.Quantity, 1, unit, lang, &total.Coverage),
		partTile(env.Word("Costo", "Cost"), RoundCents(total.Cost), 2, "€", lang, &total.Coverage),
	}
	if total.Quantity > 0 {
		tiles = append(tiles, tile(env.Word("Costo medio", "Average cost"), total.Cost/total.Quantity, 4, "€/"+unit, lang))
	}
	return reports.Block{Tiles: tiles, Tables: []reports.Table{t}}, nil
}

func co2Block(ctx context.Context, env *reports.SectionEnv, st *Store, p SectionParams, per Period) (reports.Block, error) {
	inv, err := st.CO2(ctx, env.OrgID, per)
	if err != nil {
		return reports.Block{}, err
	}
	if p.SiteID > 0 {
		inv = inv.of(p.SiteID)
	}
	lang := env.Language
	t := reports.Table{Columns: []string{env.Word("Sito", "Site"), env.Word("Vettore", "Carrier"), env.Word("Ambito", "Scope"),
		env.Word("Quantità", "Quantity"), env.Word("Unità", "Unit"), "kWh", env.Word("kWh primari", "Primary kWh"), env.Word("TEP", "TOE"),
		"t CO₂ (location)", "t CO₂ (market)"}}
	known := knownColumn{lang: lang}
	for i := range inv.Rows {
		r := &inv.Rows[i]
		cell := func(v float64, dec int) reports.Cell {
			if r.PeriodHours > 0 && r.KnownHours == 0 {
				return reports.Cell{Text: "–"}
			}
			return num(v, dec, lang)
		}
		t.Rows = append(t.Rows, []reports.Cell{{Text: r.Site}, {Text: carrierName(r.Carrier, lang)}, {Text: fmt.Sprint(r.Scope)},
			cell(r.Quantity, 2), {Text: r.Unit}, cell(r.KWh, 1), cell(r.PrimaryKWh, 1), cell(r.TEP, 3),
			cell(r.CO2Location/1000, 3), cell(r.CO2Market/1000, 3)})
		known.row(r.Site+", "+carrierName(r.Carrier, lang), &r.Coverage)
	}
	known.into(&t, env.Word("Dati %", "Data %"))
	tiles := []reports.TileValue{
		partTile("Scope 1", inv.Scope1, 2, "t CO₂", lang, &inv.Coverage),
		partTile("Scope 2 (location)", inv.Scope2Location, 2, "t CO₂", lang, &inv.Coverage),
		partTile("Scope 2 (market)", inv.Scope2Market, 2, "t CO₂", lang, &inv.Coverage),
		partTile(env.Word("Energia primaria", "Primary energy"), inv.PrimaryKWh/1000, 1, "MWh", lang, &inv.Coverage),
		partTile(env.Word("TEP", "TOE"), inv.TEP, 2, env.Word("tep", "toe"), lang, &inv.Coverage),
	}
	return reports.Block{Tiles: tiles, Tables: []reports.Table{t}}, nil
}

func yoyBlock(ctx context.Context, env *reports.SectionEnv, st *Store, p SectionParams, per Period) (reports.Block, error) {
	cur, err := st.Balance(ctx, env.OrgID, p.SiteID, per)
	if err != nil {
		return reports.Block{}, err
	}
	f, _ := time.Parse("2006-01-02", per.From)
	t2, _ := time.Parse("2006-01-02", per.To)
	prevP := Period{From: f.AddDate(-1, 0, 0).Format("2006-01-02"), To: t2.AddDate(-1, 0, 0).Format("2006-01-02")}
	prev, err := st.Balance(ctx, env.OrgID, p.SiteID, prevP)
	if err != nil {
		return reports.Block{}, err
	}
	lang := env.Language
	prevBy := map[int]Amount{}
	for _, n := range prev.Roots {
		prevBy[n.Meter.ID] = n.Amount
	}
	t := reports.Table{Columns: []string{env.Word("Contatore", "Meter"), env.Word("Unità", "Unit"), env.Word("Periodo", "Period"),
		env.Word("Anno prima", "Year before"), "Δ", "Δ %", env.Word("Costo €", "Cost €"), env.Word("Costo anno prima €", "Cost year before €")}}
	known, before := knownColumn{lang: lang}, knownColumn{lang: lang}
	for _, n := range cur.Roots {
		if p.Carrier != "" && n.Meter.Carrier != p.Carrier {
			continue
		}
		pa := prevBy[n.Meter.ID]
		delta, pct := reports.Cell{Text: "–"}, reports.Cell{Text: "–"}
		if n.Amount.Days > 0 && pa.Days > 0 {
			d := n.Amount.Quantity - pa.Quantity
			delta = num(d, 2, lang)
			if pa.Quantity != 0 {
				pct = num(d/pa.Quantity*100, 1, lang)
			}
		}
		t.Rows = append(t.Rows, []reports.Cell{{Text: n.Meter.Name}, {Text: unitOf(n.Meter.Carrier)}, amountCell(&n.Amount, n.Amount.Quantity, 2, lang),
			amountCell(&pa, pa.Quantity, 2, lang), delta, pct, amountCell(&n.Amount, RoundCents(n.Amount.Cost), 2, lang),
			amountCell(&pa, RoundCents(pa.Cost), 2, lang)})
		known.row(n.Meter.Name, &n.Amount.Coverage)
		before.row(n.Meter.Name+env.Word(", anno prima", ", year before"), &pa.Coverage)
	}
	if len(t.Rows) == 0 {
		return textBlock(env.Word("Nessun contatore.", "No meters.")), nil
	}
	known.into(&t, env.Word("Dati %", "Data %"))
	before.into(&t, env.Word("Dati % anno prima", "Data % year before"))
	return reports.Block{Tables: []reports.Table{t}}, nil
}

func peaksBlock(ctx context.Context, env *reports.SectionEnv, st *Store, p SectionParams, _ Period) (reports.Block, error) {
	top := p.Top
	if top == 0 {
		top = 10
	}
	peaks, err := st.Peaks(ctx, env.OrgID, p.MeterID, env.From, env.To, top)
	if err != nil {
		return reports.Block{}, err
	}
	lang := env.Language
	loc := env.Zone
	if loc == nil {
		loc = time.UTC
	}
	t := reports.Table{Columns: []string{env.Word("Contatore", "Meter"), env.Word("Quarto d'ora", "Quarter hour"),
		env.Word("Potenza media kW", "Average kW"), env.Word("Soglia kW", "Threshold kW"), env.Word("Superata", "Exceeded")}}
	for _, pk := range peaks {
		th := reports.Cell{Text: "–"}
		if pk.ThresholdKW != nil {
			th = num(*pk.ThresholdKW, 0, lang)
		}
		ex := env.Word("no", "no")
		if pk.Exceeded {
			ex = env.Word("sì", "yes")
		}
		t.Rows = append(t.Rows, []reports.Cell{{Text: pk.Meter}, {Text: pk.QuarterStart.In(loc).Format("02/01/2006 15:04")},
			num(pk.AverageKW, 1, lang), th, {Text: ex}})
	}
	if len(t.Rows) == 0 {
		return textBlock(env.Word("Nessun picco registrato nel periodo.", "No peaks recorded in the period.")), nil
	}
	return reports.Block{Tables: []reports.Table{t}}, nil
}

func enpiBlock(ctx context.Context, env *reports.SectionEnv, st *Store, p SectionParams, per Period) (reports.Block, error) {
	lang := env.Language
	var blk reports.Block
	baselineID := p.BaselineID
	if p.EnPIID > 0 {
		rep, err := st.EnPISeries(ctx, env.OrgID, p.EnPIID, per)
		if errors.Is(err, ErrNotFound) {
			return textBlock(env.Word("EnPI non trovato.", "EnPI not found.")), nil
		}
		if err != nil {
			return reports.Block{}, err
		}
		if rep.Value != nil {
			blk.Tiles = append(blk.Tiles, partTile(rep.EnPI.Name, *rep.Value, 4, rep.EnPI.Unit, lang, &rep.Coverage))
		}
		blk.Tiles = append(blk.Tiles, partTile(env.Word("Energia", "Energy"), rep.Energy, 1, rep.EnergyUnit, lang, &rep.Coverage))
		if rep.BaselineValue != nil {
			blk.Tiles = append(blk.Tiles, tile(env.Word("EnPI di baseline", "Baseline EnPI"), *rep.BaselineValue, 4, rep.EnPI.Unit, lang))
		}
		if rep.ImprovementPct != nil {
			blk.Tiles = append(blk.Tiles, tile(env.Word("Miglioramento", "Improvement"), *rep.ImprovementPct, 1, "%", lang))
		}
		ch := &reports.Chart{Kind: "line", Unit: rep.EnPI.Unit}
		s := reports.ChartSeries{Name: rep.EnPI.Name}
		for _, pt := range rep.Points {
			ch.Labels = append(ch.Labels, pt.Day[8:10]+"/"+pt.Day[5:7])
			s.Values = append(s.Values, pt.Value)
		}
		ch.Series = []reports.ChartSeries{s}
		if len(ch.Labels) > 0 {
			blk.Chart = ch
		}
		if baselineID == 0 && rep.EnPI.BaselineID != nil {
			baselineID = *rep.EnPI.BaselineID
		}
	}
	if baselineID > 0 {
		c, err := st.BaselineCusum(ctx, env.OrgID, baselineID, per)
		if err == nil {
			m := c.Baseline.Model
			blk.Tiles = append(blk.Tiles,
				tile(env.Word("Energia attesa", "Expected energy"), c.Expected, 1, c.Unit, lang),
				tile(env.Word("Energia misurata", "Measured energy"), c.Actual, 1, c.Unit, lang),
				tile(env.Word("Risparmio", "Savings"), c.Savings, 1, c.Unit, lang))
			if c.SavingsPct != nil {
				blk.Tiles = append(blk.Tiles, tile(env.Word("Risparmio %", "Savings %"), *c.SavingsPct, 1, "%", lang))
			}
			blk.Tiles = append(blk.Tiles, tile("R²", m.R2, 3, "", lang), tile("CV(RMSE)", m.CVRMSE*100, 1, "%", lang))
			t := reports.Table{Caption: env.Word("CUSUM rispetto alla baseline", "CUSUM against the baseline"),
				Columns: []string{env.Word("Giorno", "Day"), env.Word("Misurato", "Measured"), env.Word("Atteso", "Expected"),
					env.Word("Scostamento", "Deviation"), "CUSUM"}}
			for _, pt := range c.Points {
				t.Rows = append(t.Rows, []reports.Cell{{Text: pt.Day}, num(pt.Actual, 1, lang), num(pt.Expected, 1, lang),
					num(pt.Deviation, 1, lang), num(pt.Cusum, 1, lang)})
			}
			if c.SkippedDays > 0 {
				t.Notes = append(t.Notes, fmt.Sprintf(env.Word("Giorni non giudicati perché mancano dati dell'energia o di una variabile: %d.",
					"Days not judged because data of the energy or of a variable is missing: %d."), c.SkippedDays))
			}
			blk.Tables = append(blk.Tables, t)
			if blk.Chart == nil && len(c.Points) > 0 {
				ch := &reports.Chart{Kind: "line", Unit: c.Unit}
				cs := reports.ChartSeries{Name: "CUSUM"}
				for _, pt := range c.Points {
					v := pt.Cusum
					ch.Labels = append(ch.Labels, pt.Day[8:10]+"/"+pt.Day[5:7])
					cs.Values = append(cs.Values, &v)
				}
				ch.Series = []reports.ChartSeries{cs}
				blk.Chart = ch
			}
		} else {
			blk.Text = env.Word("Baseline senza modello: ", "Baseline without a model: ") + err.Error()
		}
	}
	return blk, nil
}
