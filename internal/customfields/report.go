package customfields

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// SectionRecords is the report section that lists an entity's records with
// their custom fields as columns, narrowed by custom-field filters.
const SectionRecords = "custom_records"

// ReportParams are the settings of a custom_records section, and of the
// custom columns other sections add (mes_orders).
type ReportParams struct {
	Entity string `json:"entity,omitempty"`
	// Columns are field keys, in order (none: every field everybody sees).
	Columns []string `json:"columns,omitempty"`
	// Filters as a list's query string has them, without "cf.":
	// {"colore": "rosso", "peso.min": "10", "cliente.has": "1"}.
	Filters map[string]string `json:"filters,omitempty"`
	// Sort is a field key ("-key" descending).
	Sort  string `json:"sort,omitempty"`
	Limit int    `json:"limit,omitempty"`
	// AllTime lists the records whatever their date (else those of the period).
	AllTime bool `json:"all_time,omitempty"`
}

func init() {
	reports.RegisterSection(SectionRecords, reports.SectionKind{
		NameIt: "Elenco con campi personalizzati", NameEn: "List with custom fields",
		Validate: func(s *reports.Section) error {
			p, err := ReadReportParams(s.Params)
			if err != nil {
				return err
			}
			if Lookup(p.Entity) == nil {
				return fmt.Errorf("params.entity: one of the entity types (production_order, lot, …)")
			}
			return p.check()
		},
		Check: func(ctx context.Context, db *sql.DB, org int, s *reports.Section) error {
			p, err := ReadReportParams(s.Params)
			if err != nil {
				return err
			}
			return For(db).CheckReportParams(ctx, org, p.Entity, &p)
		},
		Render: renderRecords,
	})
}

// ReadReportParams reads a section's params strictly.
func ReadReportParams(raw json.RawMessage) (ReportParams, error) {
	var p ReportParams
	if len(raw) == 0 {
		return p, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return p, fmt.Errorf("params: %v", err)
	}
	err := p.check()
	return p, err
}

func (p *ReportParams) check() error {
	if len(p.Columns) > 30 || len(p.Filters) > 20 {
		return fmt.Errorf("params: at most 30 columns and 20 filters")
	}
	if p.Limit < 0 || p.Limit > 2000 {
		return fmt.Errorf("params.limit: 0 to 2000")
	}
	return nil
}

// Query is the filters and sort as a list query.
func (p *ReportParams) Query() Query {
	v := url.Values{}
	for k, val := range p.Filters {
		v.Set("cf."+k, val)
	}
	if p.Sort != "" {
		if strings.HasPrefix(p.Sort, "-") {
			v.Set("sort", "-cf."+strings.TrimPrefix(p.Sort, "-"))
		} else {
			v.Set("sort", "cf."+p.Sort)
		}
	}
	return ParseQuery(v, "")
}

// CheckReportParams checks the columns and filters name fields of the
// organization's entity that everybody sees (a report is read by whoever
// receives it).
func (s *Service) CheckReportParams(ctx context.Context, org int, entity string, p *ReportParams) error {
	if len(p.Columns) == 0 && len(p.Filters) == 0 && p.Sort == "" {
		return nil
	}
	defs, err := s.Definitions(ctx, org, entity, false)
	if err != nil {
		return err
	}
	public := publicDefs(defs)
	for _, k := range p.Columns {
		if findDef(public, k) == nil {
			return fmt.Errorf("column %q is not a field of %s everybody sees", k, entity)
		}
	}
	if _, err := Build(public, RoleUser, entity, "r", "$1", 2, p.Query()); err != nil {
		return err
	}
	return nil
}

func publicDefs(defs []Definition) []Definition {
	var out []Definition
	for i := range defs {
		if defs[i].Public() {
			out = append(out, defs[i])
		}
	}
	return out
}

func findDef(defs []Definition, key string) *Definition {
	for i := range defs {
		if defs[i].Key == key {
			return &defs[i]
		}
	}
	return nil
}

// ReportColumns are the fields a report shows as columns: those named, or
// every field everybody sees.
func ReportColumns(defs []Definition, keys []string) []Definition {
	public := publicDefs(defs)
	if len(keys) == 0 {
		return public
	}
	var out []Definition
	for _, k := range keys {
		if d := findDef(public, k); d != nil {
			out = append(out, *d)
		}
	}
	return out
}

// Cell is a value as a report cell (the number behind a number, for Excel).
func (d *Definition) Cell(v interface{}, lang string, labels map[int64]string) reports.Cell {
	text := d.Format(v, lang, labels, true)
	if text == "" {
		text = "—"
	}
	c := reports.Cell{Text: text}
	if d.Type == TypeNumber || d.Type == TypeInteger {
		if f, ok := toFloat(v); ok {
			c.Num = &f
			if d.Decimals != nil {
				c.Decimals = *d.Decimals
			}
		}
	}
	return c
}

// ColumnName is a column's header: the label and its unit.
func (d *Definition) ColumnName(lang string) string {
	if d.Unit != "" {
		return d.LabelIn(lang) + " (" + d.Unit + ")"
	}
	return d.LabelIn(lang)
}

func renderRecords(ctx context.Context, env *reports.SectionEnv, sec *reports.Section) (reports.Block, error) { //nolint:gocyclo // the query, then the table
	word := env.Word
	b := reports.Block{Type: sec.Type, Title: sec.Title}
	if env.DB == nil {
		b.Text = word("Nessun dato.", "No data.")
		return b, nil
	}
	p, err := ReadReportParams(sec.Params)
	if err != nil {
		return b, err
	}
	e := Lookup(p.Entity)
	if e == nil {
		return b, fmt.Errorf("unknown entity %q", p.Entity)
	}
	s := For(env.DB)
	if err = s.EntityEnabled(ctx, env.OrgID, e); err != nil {
		b.Text = word("Modulo non attivo per questa organizzazione.", "Module switched off for this organization.")
		return b, nil
	}
	defs, err := s.Definitions(ctx, env.OrgID, p.Entity, false)
	if err != nil {
		return b, err
	}
	public := publicDefs(defs)
	cols := ReportColumns(defs, p.Columns)
	cl, err := Build(public, RoleUser, p.Entity, "r", "$1", 2, p.Query())
	if err != nil {
		return b, err
	}
	args := append([]interface{}{env.OrgID}, cl.Args...)
	where := cl.Where
	if !p.AllTime {
		n := len(args)
		where += fmt.Sprintf(" AND r.%s >= $%d AND r.%s < $%d", e.TimeColumn, n+1, e.TimeColumn, n+2)
		args = append(args, env.From, env.To)
	}
	order := "r." + e.TimeColumn + " DESC, r.id DESC"
	if cl.Order != "" {
		order = cl.Order + ", " + order
	}
	limit := p.Limit
	if limit == 0 {
		limit = 200
	}
	rows, err := env.DB.QueryContext(ctx, `SELECT r.id, r.`+e.LabelColumn+`::text, r.`+e.TimeColumn+`, r.custom FROM `+e.Table+` r
		WHERE r.org_id = $1`+where+` ORDER BY `+order+` LIMIT `+strconv.Itoa(limit+1), args...)
	if err != nil {
		return b, err
	}
	defer func() { _ = rows.Close() }()
	type rec struct {
		label, when string
		doc         map[string]interface{}
	}
	var recs []rec
	loc := env.Zone
	for rows.Next() {
		var id int64
		var r rec
		var raw []byte
		var t sql.NullTime
		if err := rows.Scan(&id, &r.label, &t, &raw); err != nil {
			return b, err
		}
		if t.Valid {
			if loc != nil {
				r.when = t.Time.In(loc).Format("02/01/2006 15:04")
			} else {
				r.when = t.Time.Format("02/01/2006 15:04")
			}
		}
		if e.LabelColumn == "id" {
			r.label = "#" + r.label
		}
		r.doc = Decode(raw)
		recs = append(recs, r)
	}
	if err := rows.Err(); err != nil {
		return b, err
	}
	more := len(recs) > limit
	if more {
		recs = recs[:limit]
	}
	docs := make([]map[string]interface{}, len(recs))
	for i := range recs {
		docs[i] = recs[i].doc
	}
	labels := s.LinkLabels(ctx, env.OrgID, cols, docs)
	t := reports.Table{Columns: []string{word(codeWord(e.LabelColumn)), word("Data", "Date")}}
	for i := range cols {
		t.Columns = append(t.Columns, cols[i].ColumnName(env.Language))
	}
	for _, r := range recs {
		row := []reports.Cell{{Text: r.label}, {Text: r.when}}
		for i := range cols {
			d := &cols[i]
			row = append(row, d.Cell(r.doc[d.Key], env.Language, labels[d.LinkEntity]))
		}
		t.Rows = append(t.Rows, row)
	}
	if len(t.Rows) == 0 {
		b.Text = word("Nessun record nel periodo con questi filtri.", "No records in the period with these filters.")
		return b, nil
	}
	if more {
		t.Caption = word(fmt.Sprintf("I primi %d record.", limit), fmt.Sprintf("The first %d records.", limit))
	}
	b.Tables = []reports.Table{t}
	return b, nil
}

func codeWord(col string) (string, string) {
	switch col {
	case "name":
		return "Nome", "Name"
	case "number":
		return "Numero", "Number"
	case "id":
		return "N.", "No."
	}
	return "Codice", "Code"
}
