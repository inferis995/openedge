package labor

import (
	"context"
	"database/sql"
	"encoding/csv"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/mes"
	"github.com/ralph/industrial-edge-middleware/internal/mes/erp"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// creditedSQL is an entry's credited seconds: its allocation once closed,
// the clock time while open (until $now).
const creditedSQL = `CASE WHEN e.voided THEN 0 WHEN e.end_at IS NULL THEN GREATEST(EXTRACT(EPOCH FROM $NOW - e.start_at), 0)
	ELSE COALESCE(e.allocated_s, EXTRACT(EPOCH FROM e.end_at - e.start_at)) END`

func credited(nowArg string) string { return strings.ReplaceAll(creditedSQL, "$NOW", nowArg) }

// OpEfficiency is the labor of one operation (or of an order without a
// routing) against its standard.
type OpEfficiency struct {
	OperationID *int64   `json:"operation_id,omitempty"`
	Seq         int      `json:"seq,omitempty"`
	Name        string   `json:"name"`
	Status      string   `json:"status"`
	Machine     string   `json:"machine,omitempty"`
	Qty         float64  `json:"qty"`
	StandardS   float64  `json:"standard_s"`
	ActualS     float64  `json:"actual_s"`
	SetupS      float64  `json:"setup_s"`
	Operators   int      `json:"operators"`
	Efficiency  *float64 `json:"efficiency"`
	Cost        *float64 `json:"cost,omitempty"`
}

// OrderEfficiency is an order's labor, operation by operation.
type OrderEfficiency struct {
	OrderID    int64          `json:"order_id"`
	Code       string         `json:"code"`
	Item       string         `json:"item"`
	Status     string         `json:"status"`
	Crew       float64        `json:"crew"`
	Operations []OpEfficiency `json:"operations"`
	StandardS  float64        `json:"standard_s"`
	ActualS    float64        `json:"actual_s"`
	Efficiency *float64       `json:"efficiency"`
	Cost       *float64       `json:"cost,omitempty"`
	Currency   string         `json:"currency,omitempty"`
}

type laborRow struct {
	actual, setup, cost float64
	operators           int
}

// laborBy sums the credited time (and its cost) of an order's entries by
// operation (0: on the order itself).
func (s *Store) laborBy(ctx context.Context, org int, orders []int64, def float64) (map[int64]map[int64]*laborRow, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT e.order_id, COALESCE(e.operation_id, 0),
		SUM(`+credited("$3")+`) FILTER (WHERE e.kind IN ('direct','setup')),
		SUM(`+credited("$3")+`) FILTER (WHERE e.kind = 'setup'),
		SUM(`+credited("$3")+` / 3600 * COALESCE(o.hourly_rate, NULLIF(r.hourly_rate, 0), $4)) FILTER (WHERE e.kind IN ('direct','setup')),
		COUNT(DISTINCT e.operator_id)
		FROM labor_entries e JOIN labor_operators o ON o.id = e.operator_id LEFT JOIN labor_roles r ON r.id = o.role_id
		WHERE e.org_id = $1 AND e.order_id = ANY($2) AND NOT e.voided GROUP BY 1, 2`, org, pq.Array(orders), s.now(), def)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int64]map[int64]*laborRow{}
	for rows.Next() {
		var order, op int64
		var actual, setup, cost sql.NullFloat64
		var n int
		if err := rows.Scan(&order, &op, &actual, &setup, &cost, &n); err != nil {
			return nil, err
		}
		if out[order] == nil {
			out[order] = map[int64]*laborRow{}
		}
		out[order][op] = &laborRow{actual: actual.Float64, setup: setup.Float64, cost: cost.Float64, operators: n}
	}
	return out, rows.Err()
}

// Efficiency is an order's labor against its standard: per operation,
// the setup and the run time per unit over the quantity made (good and
// scrap) times the crew, against the time credited to it; for an order
// without a routing, its ideal cycle. withCost: the cost too
// (administrators).
func (s *Store) Efficiency(ctx context.Context, org int, orderID int64, withCost bool) (*OrderEfficiency, error) {
	list, err := s.efficiencies(ctx, org, []int64{orderID}, withCost)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return &list[0], nil
}

func (s *Store) efficiencies(ctx context.Context, org int, ids []int64, withCost bool) ([]OrderEfficiency, error) {
	st, err := s.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, code, item, status, ideal_cycle_s, good_qty + scrap_qty FROM production_orders
		WHERE org_id = $1 AND id = ANY($2) ORDER BY created_at DESC, id DESC`, org, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	type orderRow struct {
		e     OrderEfficiency
		cycle float64
		qty   float64
	}
	var orders []orderRow
	for rows.Next() {
		var o orderRow
		if err = rows.Scan(&o.e.OrderID, &o.e.Code, &o.e.Item, &o.e.Status, &o.cycle, &o.qty); err != nil {
			_ = rows.Close()
			return nil, err
		}
		orders = append(orders, o)
	}
	_ = rows.Close()
	if len(orders) == 0 {
		return []OrderEfficiency{}, nil
	}
	labor, err := s.laborBy(ctx, org, ids, st.DefaultRate)
	if err != nil {
		return nil, err
	}
	opRows, err := s.DB.QueryContext(ctx, `SELECT op.order_id, op.id, op.seq, op.name, op.status, COALESCE(a.name, ''), op.setup_time_s, op.run_time_s,
		op.good_qty + op.scrap_qty FROM production_order_operations op LEFT JOIN assets a ON a.id = op.asset_id
		WHERE op.org_id = $1 AND op.order_id = ANY($2) ORDER BY op.position`, org, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	ops := map[int64][]OpEfficiency{}
	type std struct{ setup, run float64 }
	stds := map[int64]std{}
	for opRows.Next() {
		var order, id int64
		var e OpEfficiency
		var setup, run float64
		if err = opRows.Scan(&order, &id, &e.Seq, &e.Name, &e.Status, &e.Machine, &setup, &run, &e.Qty); err != nil {
			_ = opRows.Close()
			return nil, err
		}
		x := id
		e.OperationID = &x
		ops[order] = append(ops[order], e)
		stds[id] = std{setup, run}
	}
	_ = opRows.Close()
	out := make([]OrderEfficiency, 0, len(orders))
	for i := range orders {
		o := &orders[i]
		e := o.e
		e.Crew = st.DefaultCrew
		lab := labor[e.OrderID]
		get := func(op int64) *laborRow {
			if r := lab[op]; r != nil {
				return r
			}
			return &laborRow{}
		}
		var cost float64
		if list := ops[e.OrderID]; len(list) > 0 {
			for i := range list {
				op := &list[i]
				sd := stds[*op.OperationID]
				op.StandardS = StandardS(sd.setup, sd.run, op.Qty, st.DefaultCrew)
				r := get(*op.OperationID)
				op.ActualS, op.SetupS, op.Operators = r.actual, r.setup, r.operators
				op.Efficiency = Efficiency(op.StandardS, op.ActualS)
				if withCost {
					c := round2(r.cost)
					op.Cost = &c
				}
				e.StandardS += op.StandardS
				e.ActualS += op.ActualS
				cost += r.cost
			}
			// Time clocked on the order itself (rework, an operation not named).
			if r := lab[0]; r != nil && r.actual > 0 {
				x := OpEfficiency{Name: "—", Status: e.Status, ActualS: r.actual, SetupS: r.setup, Operators: r.operators}
				if withCost {
					c := round2(r.cost)
					x.Cost = &c
				}
				list = append(list, x)
				e.ActualS += r.actual
				cost += r.cost
			}
			e.Operations = list
		} else {
			r := get(0)
			x := OpEfficiency{Name: e.Code, Status: e.Status, Qty: o.qty, StandardS: StandardS(0, o.cycle, o.qty, st.DefaultCrew),
				ActualS: r.actual, SetupS: r.setup, Operators: r.operators}
			x.Efficiency = Efficiency(x.StandardS, x.ActualS)
			if withCost {
				c := round2(r.cost)
				x.Cost = &c
			}
			e.Operations = []OpEfficiency{x}
			e.StandardS, e.ActualS, cost = x.StandardS, x.ActualS, r.cost
		}
		e.Efficiency = Efficiency(e.StandardS, e.ActualS)
		if withCost {
			c := round2(cost)
			e.Cost, e.Currency = &c, st.Currency
		}
		out = append(out, e)
	}
	return out, nil
}

// EfficiencyOver lists the efficiency of the orders with labor in a
// period.
func (s *Store) EfficiencyOver(ctx context.Context, org int, from, to time.Time, withCost bool) ([]OrderEfficiency, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT order_id FROM labor_entries WHERE org_id = $1 AND order_id IS NOT NULL AND NOT voided
		AND start_at < $3 AND COALESCE(end_at, 'infinity') > $2 LIMIT 500`, org, from, to)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	_ = rows.Close()
	if len(ids) == 0 {
		return []OrderEfficiency{}, nil
	}
	return s.efficiencies(ctx, org, ids, withCost)
}

// SummaryRow is the labor of one group over a period.
type SummaryRow struct {
	Key       string   `json:"key"`
	Label     string   `json:"label"`
	DirectS   float64  `json:"direct_s"`
	SetupS    float64  `json:"setup_s"`
	IndirectS float64  `json:"indirect_s"`
	TotalS    float64  `json:"total_s"`
	Entries   int      `json:"entries"`
	Cost      *float64 `json:"cost,omitempty"`
}

// SummaryGroups are what a summary groups by.
var SummaryGroups = []string{"operator", "activity", "order", "machine", "area", "day"}

// Summary sums the credited time a viewer sees over [from, to) by a group
// (entries clipped to the period).
func (s *Store) Summary(ctx context.Context, org int, group string, from, to time.Time, v *Viewer) ([]SummaryRow, error) {
	key := map[string][2]string{
		"operator": {"e.operator_id::text", "MIN(o.name)"},
		"activity": {"act.code", "MIN(act.name)"},
		"order":    {"COALESCE(e.order_id::text, '')", "COALESCE(MIN(po.code), '')"},
		"machine":  {"COALESCE(e.asset_id::text, '')", "COALESCE(MIN(a.name), '')"},
		"area":     {"COALESCE(e.area_id::text, '')", "COALESCE(MIN(ar.name), '')"},
		"day":      {"to_char(e.start_at AT TIME ZONE $6, 'YYYY-MM-DD')", "to_char(MIN(e.start_at) AT TIME ZONE $6, 'YYYY-MM-DD')"},
	}[group]
	if key[0] == "" {
		return nil, invalid("group_by: %s", strings.Join(SummaryGroups, ", "))
	}
	st, err := s.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	zone := "UTC"
	if loc := zoneOf(ctx, s.DB, org); loc != nil {
		zone = loc.String()
	}
	// The share of an entry inside the period: its credited time scaled by
	// the part of its clock time that falls in it.
	part := `(` + credited("$4") + `) * CASE WHEN COALESCE(e.end_at, $4) <= e.start_at THEN 1 ELSE
		GREATEST(EXTRACT(EPOCH FROM LEAST(COALESCE(e.end_at, $4), $3) - GREATEST(e.start_at, $2)), 0)
		/ EXTRACT(EPOCH FROM COALESCE(e.end_at, $4) - e.start_at) END`
	args := []interface{}{org, from, to, s.now(), st.DefaultRate, zone}
	where := `e.org_id = $1 AND NOT e.voided AND e.start_at < $3 AND COALESCE(e.end_at, $4) > $2 AND $6::text <> ''`
	if !v.SeesAll() {
		args = append(args, v.OperatorID, pq.Array(v.Supervisor.Areas))
		where += ` AND (e.operator_id = $7 OR e.area_id = ANY($8))`
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+key[0]+`, `+key[1]+`,
		COALESCE(SUM(`+part+`) FILTER (WHERE e.kind = 'direct'), 0), COALESCE(SUM(`+part+`) FILTER (WHERE e.kind = 'setup'), 0),
		COALESCE(SUM(`+part+`) FILTER (WHERE e.kind = 'indirect'), 0), COUNT(*),
		COALESCE(SUM(`+part+` / 3600 * COALESCE(o.hourly_rate, NULLIF(r.hourly_rate, 0), $5)), 0)
		FROM labor_entries e JOIN labor_operators o ON o.id = e.operator_id JOIN labor_activities act ON act.id = e.activity_id
		LEFT JOIN labor_roles r ON r.id = o.role_id LEFT JOIN production_orders po ON po.id = e.order_id
		LEFT JOIN assets a ON a.id = e.asset_id LEFT JOIN areas ar ON ar.id = e.area_id
		WHERE `+where+` GROUP BY 1 ORDER BY 1`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []SummaryRow{}
	for rows.Next() {
		var r SummaryRow
		var cost float64
		if err := rows.Scan(&r.Key, &r.Label, &r.DirectS, &r.SetupS, &r.IndirectS, &r.Entries, &cost); err != nil {
			return nil, err
		}
		r.TotalS = r.DirectS + r.SetupS + r.IndirectS
		if v.Admin {
			c := round2(cost)
			r.Cost = &c
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if group != "day" {
		sort.SliceStable(out, func(i, j int) bool { return out[i].TotalS > out[j].TotalS })
	}
	return out, nil
}

func zoneOf(ctx context.Context, db *sql.DB, org int) *time.Location {
	return orgzone.Load(ctx, db, org).Location(0, time.UTC)
}

// WriteCSV writes entries as CSV (";" and Italian decimals by default, as
// the ERP exports): cost columns only when costs are there.
func WriteCSV(w io.Writer, entries []Entry, withCost bool, loc *time.Location, comma rune) error {
	cw := csv.NewWriter(w)
	cw.Comma = comma
	dec := func(f float64) string {
		s := strconv.FormatFloat(f, 'f', 2, 64)
		if comma == ';' {
			s = strings.Replace(s, ".", ",", 1)
		}
		return s
	}
	head := []string{"id", "operatore", "attivita", "tipo", "ordine", "fase", "ordine_lavoro", "macchina", "reparto", "inizio", "fine",
		"ore_orologio", "ore_attribuite", "fonte", "fermata_automatica", "corretta", "nota"}
	if withCost {
		head = append(head, "costo")
	}
	if err := cw.Write(head); err != nil {
		return err
	}
	safe := func(s string) string {
		if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
			return "'" + s
		}
		return s
	}
	for i := range entries {
		e := &entries[i]
		end := ""
		if e.EndAt != nil {
			end = e.EndAt.In(loc).Format("2006-01-02 15:04:05")
		}
		row := []string{strconv.FormatInt(e.ID, 10), safe(e.Operator), safe(e.Activity), e.Kind, safe(e.OrderCode), safe(e.OperationName),
			safe(e.WorkOrder), safe(e.Asset), safe(e.Area), e.StartAt.In(loc).Format("2006-01-02 15:04:05"), end,
			dec(e.ElapsedS / 3600), dec(e.CreditedS / 3600), e.Source, strconv.FormatBool(e.AutoStopped), strconv.FormatBool(e.Corrected), safe(e.Note)}
		if withCost {
			c := 0.0
			if e.Cost != nil {
				c = *e.Cost
			}
			row = append(row, dec(c))
		}
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// Totals is the labor credited to an order or one of its operations, for
// the ERP's confirmations (labor_hours, setup_labor_hours,
// labor_operators).
func Totals(ctx context.Context, db *sql.DB, org int, orderID, operationID int64) (*erp.Labor, error) {
	q := `SELECT COALESCE(SUM(` + credited("NOW()") + `) FILTER (WHERE e.kind IN ('direct','setup')), 0),
		COALESCE(SUM(` + credited("NOW()") + `) FILTER (WHERE e.kind = 'setup'), 0), COUNT(DISTINCT e.operator_id)
		FROM labor_entries e WHERE e.org_id = $1 AND e.order_id = $2 AND NOT e.voided`
	args := []interface{}{org, orderID}
	if operationID > 0 {
		q += ` AND e.operation_id = $3`
		args = append(args, operationID)
	}
	var all, setup float64
	var n int
	if err := db.QueryRowContext(ctx, q, args...).Scan(&all, &setup, &n); err != nil {
		return nil, err
	}
	return &erp.Labor{Hours: round2(all / 3600), SetupHours: round2(setup / 3600), Operators: n}, nil
}

func init() {
	// The ERP's confirmations carry the labor time when the connector's
	// mapping names it.
	mes.LaborTotals = func(ctx context.Context, db *sql.DB, org int, orderID, operationID int64) *erp.Labor {
		if !modules.Enabled(ctx, db, org, modules.Labor) {
			return nil
		}
		t, err := Totals(ctx, db, org, orderID, operationID)
		if err != nil {
			return nil
		}
		return t
	}
	reports.RegisterSection(SectionSummary, reports.SectionKind{
		NameIt: "Ore operatore: per operatore e attività, efficienza degli ordini", NameEn: "Operator labor: by operator and activity, order efficiency",
		Validate: func(*reports.Section) error { return nil },
		Render:   renderSummary,
	})
}

// SectionSummary is the report section of the module.
const SectionSummary = "labor_summary"

func renderSummary(ctx context.Context, env *reports.SectionEnv, _ *reports.Section) (reports.Block, error) {
	if env.DB == nil {
		return reports.Block{Text: env.Word("Nessun dato.", "No data.")}, nil
	}
	if !modules.Enabled(ctx, env.DB, env.OrgID, modules.Labor) {
		return reports.Block{Text: env.Word("Il modulo Ore operatore è disattivato per questa organizzazione.",
			"The Operator labor time module is switched off for this organization.")}, nil
	}
	st := &Store{DB: env.DB}
	// A report is the organization's: the administrators' view (costs too).
	v := &Viewer{Admin: true}
	rows, err := st.Summary(ctx, env.OrgID, "activity", env.From, env.To, v)
	if err != nil {
		return reports.Block{}, err
	}
	lang := env.Language
	num := func(x float64, dec int) reports.Cell {
		y := x
		return reports.Cell{Text: reports.FormatNumber(x, dec, lang), Num: &y, Decimals: dec}
	}
	t := reports.Table{Caption: env.Word("Ore per attività", "Hours by activity"), Columns: []string{env.Word("Attività", "Activity"),
		env.Word("Dirette h", "Direct h"), env.Word("Attrezzaggio h", "Setup h"), env.Word("Indirette h", "Indirect h"), env.Word("Totale h", "Total h")}}
	var direct, setup, indirect float64
	for _, r := range rows {
		t.Rows = append(t.Rows, []reports.Cell{{Text: r.Label}, num(r.DirectS/3600, 1), num(r.SetupS/3600, 1), num(r.IndirectS/3600, 1), num(r.TotalS/3600, 1)})
		direct, setup, indirect = direct+r.DirectS, setup+r.SetupS, indirect+r.IndirectS
	}
	eff, err := st.EfficiencyOver(ctx, env.OrgID, env.From, env.To, false)
	if err != nil {
		return reports.Block{}, err
	}
	et := reports.Table{Caption: env.Word("Efficienza degli ordini", "Order efficiency"), Columns: []string{env.Word("Ordine", "Order"),
		env.Word("Articolo", "Item"), env.Word("Standard h", "Standard h"), env.Word("Effettive h", "Actual h"), env.Word("Efficienza %", "Efficiency %")}}
	var std, act float64
	for i := range eff {
		e := &eff[i]
		c := reports.Cell{Text: "—"}
		if e.Efficiency != nil {
			c = num(*e.Efficiency, 1)
		}
		et.Rows = append(et.Rows, []reports.Cell{{Text: e.Code}, {Text: e.Item}, num(e.StandardS/3600, 2), num(e.ActualS/3600, 2), c})
		std, act = std+e.StandardS, act+e.ActualS
	}
	tile := func(it, en string, v float64, dec int, unit string) reports.TileValue {
		x := v
		return reports.TileValue{Label: env.Word(it, en), Value: reports.FormatNumber(v, dec, lang), Num: &x, Unit: unit, Decimals: dec}
	}
	tiles := []reports.TileValue{tile("Ore dirette", "Direct hours", direct/3600, 1, "h"), tile("Ore di attrezzaggio", "Setup hours", setup/3600, 1, "h"),
		tile("Ore indirette", "Indirect hours", indirect/3600, 1, "h")}
	if e := Efficiency(std, act); e != nil {
		tiles = append(tiles, tile("Efficienza", "Efficiency", *e, 1, "%"))
	}
	b := reports.Block{Tiles: tiles}
	if len(t.Rows) > 0 {
		b.Tables = append(b.Tables, t)
	}
	if len(et.Rows) > 0 {
		b.Tables = append(b.Tables, et)
	}
	if len(b.Tables) == 0 {
		b.Text = env.Word("Nessuna timbratura nel periodo.", "No clocking in the period.")
	}
	return b, nil
}
