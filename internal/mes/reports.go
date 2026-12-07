package mes

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/mes/spc"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// Report sections of the MES (internal/reports, RegisterSection): the shift
// and production report (OEE, orders, downtime Pareto, SPC summary) and the
// evidence of interconnection for the Industria 4.0/5.0 tax credit.
const (
	SectionOEE             = "mes_oee"
	SectionOrders          = "mes_orders"
	SectionDowntime        = "mes_downtime"
	SectionSPC             = "mes_spc"
	SectionInterconnection = "mes_interconnection"
	// SectionEnergySavings is the tax credit's energy-savings part (the 5.0
	// credit). It is a hook: the Energy pack registers EnergySavingsSection
	// to fill it; without it the section says what to attach.
	SectionEnergySavings = "mes_energy_savings"
	// EnergySavingsSection is the section type the Energy pack registers.
	EnergySavingsSection = "energy_savings"
)

func init() {
	reports.RegisterSection(SectionOEE, provider{kind: SectionOEE, module: modules.OEE})
	reports.RegisterSection(SectionOrders, provider{kind: SectionOrders, module: modules.ProductionOrders})
	reports.RegisterSection(SectionDowntime, provider{kind: SectionDowntime, module: modules.Downtime})
	reports.RegisterSection(SectionSPC, provider{kind: SectionSPC, module: modules.Quality})
	reports.RegisterSection(SectionInterconnection, provider{kind: SectionInterconnection})
	reports.RegisterSection(SectionEnergySavings, provider{kind: SectionEnergySavings})

	reports.ShippedTemplates["mes-shift-production"] = reports.Definition{
		Title: "Report di turno e produzione", Language: "it", Vertical: "production", Orientation: "landscape",
		Header: reports.Header{ShowOrganization: true, ShowLogo: true},
		Sections: []reports.Section{
			{Type: SectionOEE, Title: "OEE"},
			{Type: SectionOrders, Title: "Ordini di produzione"},
			{Type: SectionDowntime, Title: "Fermi: Pareto delle causali", Top: 10},
			{Type: SectionSPC, Title: "Controllo statistico di processo"},
			{Type: reports.SectionAlarms, Title: "Allarmi", Top: 10},
		},
	}
	reports.ShippedTemplates["tax-credit-interconnection"] = reports.Definition{
		Title: "Credito d'imposta Industria 4.0 / Transizione 5.0: evidenza di interconnessione", Language: "it",
		Vertical: "production", Orientation: "landscape",
		Header: reports.Header{ShowOrganization: true, ShowLogo: true},
		Sections: []reports.Section{
			{Type: reports.SectionText, Title: "Oggetto", Text: "Evidenza dell'interconnessione dei beni strumentali al sistema " +
				"informativo di fabbrica nel periodo {{period}} (L. 232/2016 all. A; DL 19/2024 art. 38): scambio di dati con i " +
				"macchinari, ricezione degli ordini dal gestionale e restituzione dei consuntivi, con le date e le ore."},
			{Type: SectionInterconnection, Title: "Macchine interconnesse"},
			{Type: SectionOrders, Title: "Ordini ricevuti dal gestionale e consuntivati"},
			{Type: SectionEnergySavings, Title: "Risparmio energetico (Transizione 5.0)"},
			{Type: reports.SectionText, Title: "Dichiarazione", Text: "Il legale rappresentante: ____________________    " +
				"Il perito / ente di certificazione: ____________________"},
		},
	}
}

type provider struct {
	kind   string
	module string
}

func (p provider) Validate(s *reports.Section, n int) error {
	if len(s.Machines) > 200 || len(s.Characteristics) > 200 {
		return fmt.Errorf("section %d: at most 200 machines or characteristics", n)
	}
	if s.Top < 0 || s.Top > 100 {
		return fmt.Errorf("section %d: top is 0 to 100", n)
	}
	return nil
}

func (p provider) Check(ctx context.Context, db *sql.DB, orgID int, s *reports.Section) error {
	check := func(table string, ids []int) error {
		if len(ids) == 0 {
			return nil
		}
		var n int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE org_id = $1 AND id = ANY($2)`, orgID, pq.Array(ids)).Scan(&n); err != nil {
			return err
		}
		if n != len(uniq(ids)) {
			return fmt.Errorf("a machine or characteristic is not one of this organization's")
		}
		return nil
	}
	if err := check("assets", s.Machines); err != nil {
		return err
	}
	return check("quality_characteristics", s.Characteristics)
}

func uniq(ids []int) []int {
	seen := map[int]bool{}
	var out []int
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func (p provider) Build(ctx context.Context, db *sql.DB, orgID int, s *reports.Section, doc *reports.Document) (reports.Block, error) {
	b := reports.Block{Type: s.Type, Title: s.Title}
	if p.module != "" && !modules.Enabled(ctx, db, orgID, p.module) {
		b.Type, b.Text = reports.SectionText, doc.Word("Modulo non attivo per questa organizzazione.", "Module switched off for this organization.")
		return b, nil
	}
	st := &Store{DB: db}
	var err error
	switch p.kind {
	case SectionOEE:
		err = oeeBlock(ctx, db, orgID, doc, &b)
	case SectionOrders:
		err = ordersBlock(ctx, st, orgID, s, doc, &b)
	case SectionDowntime:
		err = downtimeBlock(ctx, st, orgID, s, doc, &b)
	case SectionSPC:
		err = spcBlock(ctx, st, orgID, s, doc, &b)
	case SectionInterconnection:
		err = interconnectionBlock(ctx, db, orgID, s, doc, &b)
	case SectionEnergySavings:
		if ep, ok := reports.Provider(EnergySavingsSection); ok {
			return ep.Build(ctx, db, orgID, s, doc)
		}
		b.Type = reports.SectionText
		b.Text = doc.Word("Sezione riservata al risparmio energetico (riduzione dei consumi della struttura produttiva o "+
			"dei processi interessati, certificazione ex ante ed ex post): sarà compilata dal pacchetto Energia quando attivo; "+
			"in alternativa allegare le certificazioni del valutatore indipendente.",
			"Reserved for the energy savings (reduction of the consumption of the production site or of the processes concerned, "+
				"ex-ante and ex-post certification): filled in by the Energy pack when it is active; otherwise attach the "+
				"independent assessor's certifications.")
	}
	return b, err
}

func num(v float64, dec int, lang string) reports.Cell {
	f := v
	return reports.Cell{Text: reports.FormatNumber(v, dec, lang), Num: &f, Decimals: dec}
}

func text(s string) reports.Cell { return reports.Cell{Text: s} }

func pct(p *float64, lang string) reports.Cell {
	if p == nil {
		return text("—")
	}
	return num(*p, 1, lang)
}

func when(t *time.Time, doc *reports.Document) string {
	if t == nil {
		return "—"
	}
	loc, err := time.LoadLocation(doc.Zone)
	if err != nil {
		loc = time.UTC
	}
	return t.In(loc).Format("02/01/2006 15:04")
}

func tile(label string, v float64, dec int, unit, lang string) reports.TileValue {
	f := v
	return reports.TileValue{Label: label, Value: reports.FormatNumber(v, dec, lang), Num: &f, Unit: unit, Decimals: dec}
}

// oeeBlock: the plant's OEE over the period from the hourly snapshots, and
// each profile's.
func oeeBlock(ctx context.Context, db *sql.DB, org int, doc *reports.Document, b *reports.Block) error {
	lang := doc.Language
	var o, a, p, q sql.NullFloat64
	var good, produced float64
	_ = db.QueryRowContext(ctx, `SELECT AVG(oee), AVG(availability), AVG(performance), AVG(quality), COALESCE(SUM(pieces_good), 0),
		COALESCE(SUM(pieces_produced), 0) FROM oee_history WHERE profile_id IS NULL AND org_id = $1 AND bucket_size = 'hour'
		AND bucket_start >= $2 AND bucket_start < $3`, org, doc.From, doc.To).Scan(&o, &a, &p, &q, &good, &produced)
	if o.Valid {
		b.Tiles = []reports.TileValue{tile("OEE", o.Float64, 1, "%", lang), tile(doc.Word("Disponibilità", "Availability"), a.Float64, 1, "%", lang),
			tile(doc.Word("Prestazioni", "Performance"), p.Float64, 1, "%", lang), tile(doc.Word("Qualità", "Quality"), q.Float64, 1, "%", lang)}
	}
	rows, err := db.QueryContext(ctx, `SELECT p.name, AVG(h.oee), AVG(h.availability), AVG(h.performance), AVG(h.quality),
		COALESCE(SUM(h.planned_min), 0), COALESCE(SUM(h.pieces_produced), 0), COALESCE(SUM(h.pieces_good), 0)
		FROM oee_history h JOIN oee_profiles p ON p.id = h.profile_id
		WHERE p.org_id = $1 AND h.bucket_size = 'hour' AND h.bucket_start >= $2 AND h.bucket_start < $3
		GROUP BY p.name ORDER BY p.name`, org, doc.From, doc.To)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	t := reports.Table{Columns: []string{doc.Word("Profilo", "Profile"), "OEE %", doc.Word("Disp. %", "Avail. %"), doc.Word("Prest. %", "Perf. %"),
		doc.Word("Qual. %", "Qual. %"), doc.Word("Tempo pianificato (h)", "Planned time (h)"), doc.Word("Prodotti", "Produced"), doc.Word("Buoni", "Good")}}
	for rows.Next() {
		var name string
		var vo, va, vp, vq, planned, prod, gd float64
		if err := rows.Scan(&name, &vo, &va, &vp, &vq, &planned, &prod, &gd); err != nil {
			return err
		}
		t.Rows = append(t.Rows, []reports.Cell{text(name), num(vo, 1, lang), num(va, 1, lang), num(vp, 1, lang), num(vq, 1, lang),
			num(planned/60, 1, lang), num(prod, 0, lang), num(gd, 0, lang)})
	}
	if len(t.Rows) == 0 && !o.Valid {
		b.Type, b.Text = reports.SectionText, doc.Word("Nessuno snapshot OEE nel periodo.", "No OEE snapshot in the period.")
		return rows.Err()
	}
	b.Tables = []reports.Table{t}
	return rows.Err()
}

// ordersBlock: the orders that were active in the period.
func ordersBlock(ctx context.Context, st *Store, org int, s *reports.Section, doc *reports.Document, b *reports.Block) error {
	lang := doc.Language
	all, err := st.ListOrders(ctx, org, OrderFilter{Limit: 1000})
	if err != nil {
		return err
	}
	machines := map[int]bool{}
	for _, m := range s.Machines {
		machines[m] = true
	}
	t := reports.Table{Columns: []string{doc.Word("Ordine", "Order"), doc.Word("Articolo", "Item"), doc.Word("Macchina", "Machine"),
		doc.Word("Stato", "Status"), doc.Word("Origine", "Source"), doc.Word("Inizio", "Start"), doc.Word("Fine", "End"),
		doc.Word("Ordinati", "Ordered"), doc.Word("Buoni", "Good"), doc.Word("Scarti", "Scrap"), "OEE %"}}
	var totGood, totScrap float64
	count := 0
	for i := range all {
		o := &all[i]
		if o.StartedAt == nil || o.StartedAt.After(doc.To) || (o.CompletedAt != nil && o.CompletedAt.Before(doc.From)) {
			continue
		}
		if len(machines) > 0 && (o.AssetID == nil || !machines[*o.AssetID]) {
			continue
		}
		sum, err := st.Summary(ctx, org, o.ID)
		if err != nil {
			return err
		}
		count++
		totGood += o.Good
		totScrap += o.Scrap
		t.Rows = append(t.Rows, []reports.Cell{text(o.Code), text(o.Item), text(o.AssetName), text(o.Status), text(o.Source),
			text(when(o.StartedAt, doc)), text(when(o.CompletedAt, doc)), num(o.Quantity, 0, lang), num(o.Good, 0, lang),
			num(o.Scrap, 0, lang), pct(sum.OEE.OEE, lang)})
	}
	if count == 0 {
		b.Type, b.Text = reports.SectionText, doc.Word("Nessun ordine nel periodo.", "No order in the period.")
		return nil
	}
	b.Tiles = []reports.TileValue{tile(doc.Word("Ordini", "Orders"), float64(count), 0, "", lang),
		tile(doc.Word("Pezzi buoni", "Good pieces"), totGood, 0, "", lang), tile(doc.Word("Scarti", "Scrap"), totScrap, 0, "", lang)}
	b.Tables = []reports.Table{t}
	return nil
}

// downtimeBlock: the Pareto of the reasons, MTBF/MTTR and a bar chart.
func downtimeBlock(ctx context.Context, st *Store, org int, s *reports.Section, doc *reports.Document, b *reports.Block) error {
	lang := doc.Language
	q := ParetoQuery{GroupBy: "reason", From: doc.From, To: doc.To}
	if len(s.Machines) == 1 {
		q.AssetID = s.Machines[0]
	}
	res, err := st.DowntimePareto(ctx, org, &q)
	if err != nil {
		return err
	}
	planned := st.PlannedSeconds(ctx, org, doc.From, doc.To)
	rel, err := st.MachineReliability(ctx, org, &q, planned)
	if err != nil {
		return err
	}
	b.Tiles = []reports.TileValue{
		tile(doc.Word("Fermi", "Stops"), float64(res.Stops), 0, "", lang),
		tile(doc.Word("Durata fermi", "Downtime"), res.Seconds/60, 0, "min", lang),
		tile(doc.Word("Non giustificati", "Not justified"), float64(res.UnjustifiedStops), 0, "", lang),
		tile("MTBF", rel.MTBFSeconds/60, 0, "min", lang),
		tile("MTTR", rel.MTTRSeconds/60, 1, "min", lang),
	}
	top := s.Top
	if top <= 0 {
		top = 10
	}
	t := reports.Table{Columns: []string{doc.Word("Causale", "Reason"), doc.Word("Fermi", "Stops"), doc.Word("Minuti", "Minutes"),
		doc.Word("Quota %", "Share %"), doc.Word("Cumulata %", "Cumulative %")}}
	ch := &reports.Chart{Kind: "bar", Unit: "min", Series: []reports.ChartSeries{{Name: doc.Word("Minuti", "Minutes")}}}
	for i, bar := range res.Bars {
		if i >= top {
			break
		}
		label := bar.Label
		if bar.Key == "unjustified" {
			label = doc.Word("Non giustificato", "Not justified")
		}
		t.Rows = append(t.Rows, []reports.Cell{text(label), num(float64(bar.Count), 0, lang), num(bar.Seconds/60, 1, lang),
			num(bar.Share, 1, lang), num(bar.Cumulative, 1, lang)})
		v := bar.Seconds / 60
		ch.Labels = append(ch.Labels, label)
		ch.Series[0].Values = append(ch.Series[0].Values, &v)
	}
	if len(t.Rows) > 0 {
		b.Tables = []reports.Table{t}
		b.Chart = ch
	}
	return nil
}

// spcBlock: each characteristic's subgroups, violations and capability.
func spcBlock(ctx context.Context, st *Store, org int, s *reports.Section, doc *reports.Document, b *reports.Block) error {
	lang := doc.Language
	list, err := st.ListCharacteristics(ctx, org)
	if err != nil {
		return err
	}
	want := map[int]bool{}
	for _, id := range s.Characteristics {
		want[id] = true
	}
	t := reports.Table{Columns: []string{doc.Word("Caratteristica", "Characteristic"), doc.Word("Carta", "Chart"), doc.Word("Sottogruppi", "Subgroups"),
		doc.Word("Fuori controllo", "Out of control"), doc.Word("Media", "Mean"), "Cp", "Cpk", "Pp", "Ppk"}}
	for i := range list {
		c := &list[i]
		if len(want) > 0 && !want[c.ID] {
			continue
		}
		d, err := st.Chart(ctx, org, c.ID, doc.From, doc.To, 5000)
		if err != nil {
			return err
		}
		out := 0
		for _, p := range d.Points {
			if len(p.Violations) > 0 {
				out++
			}
		}
		row := []reports.Cell{text(c.Name), text(c.Chart), num(float64(len(d.Points)), 0, lang), num(float64(out), 0, lang)}
		cp := d.Capability
		if cp != nil && spc.Variables(c.Chart) {
			row = append(row, num(cp.Mean, c.Decimals, lang), pct2(cp.Cp, lang), pct2(cp.Cpk, lang), pct2(cp.Pp, lang), pct2(cp.Ppk, lang))
		} else {
			row = append(row, text("—"), text("—"), text("—"), text("—"), text("—"))
		}
		t.Rows = append(t.Rows, row)
	}
	if len(t.Rows) == 0 {
		b.Type, b.Text = reports.SectionText, doc.Word("Nessuna caratteristica.", "No characteristic.")
		return nil
	}
	b.Tables = []reports.Table{t}
	return nil
}

func pct2(p *float64, lang string) reports.Cell {
	if p == nil {
		return text("—")
	}
	return num(*p, 2, lang)
}

// interconnectionBlock: for each machine, the evidence that it exchanges
// data with the factory's information system: the tags read from it and
// their protocol, the first and last value of the period and how many, the
// orders that reached it from the ERP and the confirmations returned, the
// setpoints and recipes sent to it.
func interconnectionBlock(ctx context.Context, db *sql.DB, org int, s *reports.Section, doc *reports.Document, b *reports.Block) error {
	lang := doc.Language
	rows, err := db.QueryContext(ctx, `
		SELECT a.id, a.name, COALESCE(a.equipment_type, ''),
			COUNT(DISTINCT t.id),
			COALESCE(string_agg(DISTINCT g.driver_type, ', '), ''),
			(SELECT MIN(h.time) FROM tag_history h WHERE h.tag_id IN (SELECT tag_id FROM asset_tags WHERE asset_id = a.id) AND h.time >= $2 AND h.time < $3),
			(SELECT MAX(h.time) FROM tag_history h WHERE h.tag_id IN (SELECT tag_id FROM asset_tags WHERE asset_id = a.id) AND h.time >= $2 AND h.time < $3),
			(SELECT COUNT(*) FROM tag_history h WHERE h.tag_id IN (SELECT tag_id FROM asset_tags WHERE asset_id = a.id) AND h.time >= $2 AND h.time < $3)
		FROM assets a
		LEFT JOIN asset_tags at ON at.asset_id = a.id
		LEFT JOIN tags t ON t.id = at.tag_id
		LEFT JOIN gateways g ON g.id = t.gateway_id
		WHERE a.org_id = $1 AND (COALESCE(cardinality($4::int[]), 0) = 0 OR a.id = ANY($4))
		GROUP BY a.id, a.name, a.equipment_type ORDER BY a.name`, org, doc.From, doc.To, pq.Array(s.Machines))
	if err != nil {
		return err
	}
	type machine struct {
		id                       int
		name, kind, protocols    string
		tags                     int
		first, last              sql.NullTime
		samples                  int64
		ordersIn, confirmations  int
		lastOrderIn, lastConfirm sql.NullTime
		writes                   int
	}
	var list []machine
	for rows.Next() {
		var m machine
		if err := rows.Scan(&m.id, &m.name, &m.kind, &m.tags, &m.protocols, &m.first, &m.last, &m.samples); err != nil {
			_ = rows.Close()
			return err
		}
		list = append(list, m)
	}
	_ = rows.Close()
	for i := range list {
		m := &list[i]
		_ = db.QueryRowContext(ctx, `SELECT COUNT(*), MAX(i.imported_at) FROM erp_imports i JOIN production_orders o ON o.id = i.order_id
			WHERE i.org_id = $1 AND o.asset_id = $2 AND i.imported_at >= $3 AND i.imported_at < $4`, org, m.id, doc.From, doc.To).
			Scan(&m.ordersIn, &m.lastOrderIn)
		_ = db.QueryRowContext(ctx, `SELECT COUNT(*), MAX(c.sent_at) FROM erp_confirmations c JOIN production_orders o ON o.id = c.order_id
			WHERE c.org_id = $1 AND o.asset_id = $2 AND c.sent_at >= $3 AND c.sent_at < $4`, org, m.id, doc.From, doc.To).
			Scan(&m.confirmations, &m.lastConfirm)
		_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_logs l WHERE l.action IN ('tag.write', 'recipe.load')
			AND l.success AND l.created_at >= $2 AND l.created_at < $3
			AND (l.details->>'tag_id') ~ '^[0-9]+$' AND (l.details->>'tag_id')::int IN (SELECT tag_id FROM asset_tags WHERE asset_id = $1)`,
			m.id, doc.From, doc.To).Scan(&m.writes)
	}
	nt := func(t sql.NullTime) string {
		if !t.Valid {
			return "—"
		}
		return when(&t.Time, doc)
	}
	yes := doc.Word("sì", "yes")
	no := doc.Word("no", "no")
	t := reports.Table{Columns: []string{doc.Word("Macchina", "Machine"), doc.Word("Tipo", "Type"), doc.Word("Protocollo", "Protocol"),
		"Tag", doc.Word("Interconnessa", "Connected"), doc.Word("Primo dato", "First value"), doc.Word("Ultimo dato", "Last value"),
		doc.Word("Valori", "Values"), doc.Word("Ordini da ERP", "Orders from ERP"), doc.Word("Ultimo ordine", "Last order"),
		doc.Word("Consuntivi a ERP", "Confirmations to ERP"), doc.Word("Ultimo consuntivo", "Last confirmation"),
		doc.Word("Comandi inviati", "Commands sent")}}
	connected := 0
	for i := range list {
		m := &list[i]
		ok := no
		if m.samples > 0 {
			ok = yes
			connected++
		}
		t.Rows = append(t.Rows, []reports.Cell{text(m.name), text(m.kind), text(m.protocols), num(float64(m.tags), 0, lang), text(ok),
			text(nt(m.first)), text(nt(m.last)), num(float64(m.samples), 0, lang), num(float64(m.ordersIn), 0, lang), text(nt(m.lastOrderIn)),
			num(float64(m.confirmations), 0, lang), text(nt(m.lastConfirm)), num(float64(m.writes), 0, lang)})
	}
	if len(list) == 0 {
		b.Type, b.Text = reports.SectionText, doc.Word("Nessuna macchina censita.", "No machine on record.")
		return nil
	}
	b.Tiles = []reports.TileValue{tile(doc.Word("Macchine", "Machines"), float64(len(list)), 0, "", lang),
		tile(doc.Word("Con dati nel periodo", "With data in the period"), float64(connected), 0, "", lang)}
	b.Tables = []reports.Table{t}
	b.Text = strings.TrimSpace(doc.Word("Fonte: storico dei tag (acquisizione automatica), registro degli scambi con il gestionale "+
		"(import ordini, consuntivi), registro di audit dei comandi. Orari nel fuso "+doc.Zone+".",
		"Source: the tags' history (automatic acquisition), the record of the exchanges with the ERP (orders in, confirmations out), "+
			"the audit log of the commands. Times in the "+doc.Zone+" zone."))
	return nil
}
