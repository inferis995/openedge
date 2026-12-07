package customfields

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
)

// FormatNumber writes a number the language's way: 1.234,5 in Italian,
// 1,234.5 in English; decimals < 0 keeps what the number has.
func FormatNumber(v float64, decimals int, lang string) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return ""
	}
	s := strconv.FormatFloat(math.Abs(v), 'f', decimals, 64)
	intPart, frac := s, ""
	if i := strings.IndexByte(s, '.'); i >= 0 {
		intPart, frac = s[:i], s[i+1:]
	}
	thousands, decimal := ".", ","
	if lang == "en" {
		thousands, decimal = ",", "."
	}
	var b strings.Builder
	if v < 0 && strings.Trim(s, "0.") != "" {
		b.WriteByte('-')
	}
	for i, r := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteString(thousands)
		}
		b.WriteRune(r)
	}
	if frac != "" {
		b.WriteString(decimal)
		b.WriteString(frac)
	}
	return b.String()
}

// Format writes a stored value as a person reads it, in a language: the
// option's label, the number with its unit, the link's code (labels: the
// codes of the records links point at, by id).
func (d *Definition) Format(v interface{}, lang string, labels map[int64]string, withUnit bool) string { //nolint:gocyclo // one case per field type
	if v == nil {
		return ""
	}
	switch d.Type {
	case TypeNumber, TypeInteger:
		f, ok := toFloat(v)
		if !ok {
			return fmt.Sprint(v)
		}
		dec := -1
		if d.Type == TypeInteger {
			dec = 0
		} else if d.Decimals != nil {
			dec = *d.Decimals
		}
		s := FormatNumber(f, dec, lang)
		if withUnit && d.Unit != "" {
			s += " " + d.Unit
		}
		return s
	case TypeBoolean:
		if b, ok := v.(bool); ok {
			if b {
				return pick(lang, "sì", "yes")
			}
			return "no"
		}
	case TypeDate:
		if s, ok := v.(string); ok && lang != "en" {
			if t, err := time.Parse("2006-01-02", s); err == nil {
				return t.Format("02/01/2006")
			}
		}
	case TypeDateTime:
		if s, ok := v.(string); ok {
			if t, err := time.Parse(time.RFC3339, s); err == nil {
				if lang == "en" {
					return t.UTC().Format("2006-01-02 15:04 UTC")
				}
				return t.UTC().Format("02/01/2006 15:04 UTC")
			}
		}
	case TypeChoice:
		if s, ok := v.(string); ok {
			if o := d.Option(s); o != nil {
				return o.labelIn(lang)
			}
		}
	case TypeMultiChoice:
		if list, ok := v.([]interface{}); ok {
			parts := make([]string, 0, len(list))
			for _, it := range list {
				s := fmt.Sprint(it)
				if o := d.Option(s); o != nil {
					s = o.labelIn(lang)
				}
				parts = append(parts, s)
			}
			return strings.Join(parts, " | ")
		}
	case TypeLink:
		if f, ok := toFloat(v); ok {
			if l, ok := labels[int64(f)]; ok {
				return l
			}
			return "#" + strconv.FormatInt(int64(f), 10)
		}
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func (o *Option) labelIn(lang string) string {
	if lang == "en" && o.LabelEn != "" {
		return o.LabelEn
	}
	return o.Label
}

func pick(lang, it, en string) string {
	if lang == "en" {
		return en
	}
	return it
}

func toFloat(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int64:
		return float64(x), true
	case int:
		return float64(x), true
	}
	return 0, false
}

// LinkLabels finds the codes of the records the link fields of some
// documents point at, by entity and id.
func (s *Service) LinkLabels(ctx context.Context, org int, defs []Definition, docs []map[string]interface{}) map[string]map[int64]string {
	want := map[string][]int64{}
	for i := range defs {
		d := &defs[i]
		if d.Type != TypeLink {
			continue
		}
		for _, doc := range docs {
			if f, ok := toFloat(doc[d.Key]); ok {
				want[d.LinkEntity] = append(want[d.LinkEntity], int64(f))
			}
		}
	}
	out := map[string]map[int64]string{}
	for ent, ids := range want {
		e := Lookup(ent)
		m := map[int64]string{}
		rows, err := s.DB.QueryContext(ctx, `SELECT id, `+e.LabelColumn+`::text FROM `+e.Table+` WHERE org_id = $1 AND id = ANY($2)`, org, pq.Array(ids))
		if err == nil {
			for rows.Next() {
				var id int64
				var l string
				if rows.Scan(&id, &l) == nil {
					m[id] = l
				}
			}
			_ = rows.Close()
		}
		out[ent] = m
	}
	return out
}

// SafeCell keeps a cell from being read as a formula by a spreadsheet.
func SafeCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		if _, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", "."), 64); err != nil {
			return "'" + s
		}
	}
	return s
}

// ── The records' values as a CSV ──────────────────────────────────────────

// ExportCSV writes every record of an entity with its code and the values
// of the fields the role sees: a header row of labels, ";" between cells
// (what an Italian spreadsheet reads), a BOM so it reads the accents.
// q narrows the records as a list's query does.
func (s *Service) ExportCSV(ctx context.Context, org int, entity, role, lang string, q Query, w io.Writer) (int, error) { //nolint:gocyclo // the export reads, formats and writes in one pass
	e := Lookup(entity)
	if e == nil {
		return 0, defErr("entity: unknown %q", entity)
	}
	if err := s.EntityEnabled(ctx, org, e); err != nil {
		return 0, err
	}
	all, err := s.Definitions(ctx, org, entity, false)
	if err != nil {
		return 0, err
	}
	var defs []Definition
	for i := range all {
		if all[i].VisibleTo(role) {
			defs = append(defs, all[i])
		}
	}
	cl, err := Build(all, role, entity, "r", "$1", 2, q)
	if err != nil {
		return 0, err
	}
	where := cl.Where
	if cl.Search != "" {
		where += " AND (" + e.LabelColumn + "::text ILIKE '%' || $" + strconv.Itoa(2+len(cl.Args)) + " || '%' OR " + cl.Search + ")"
		cl.Args = append(cl.Args, likeEscape(q.Search))
	}
	order := "r.id"
	if cl.Order != "" {
		order = cl.Order + ", r.id"
	}
	args := append([]interface{}{org}, cl.Args...)
	rows, err := s.DB.QueryContext(ctx, `SELECT r.id, r.`+e.LabelColumn+`::text, r.custom FROM `+e.Table+` r WHERE r.org_id = $1`+where+
		` ORDER BY `+order+` LIMIT 100000`, args...)
	if err != nil {
		return 0, err
	}
	type rec struct {
		id    int64
		label string
		doc   map[string]interface{}
	}
	var recs []rec
	for rows.Next() {
		var r rec
		var raw []byte
		if err := rows.Scan(&r.id, &r.label, &raw); err != nil {
			_ = rows.Close()
			return 0, err
		}
		r.doc = Decode(raw)
		recs = append(recs, r)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	docs := make([]map[string]interface{}, len(recs))
	for i := range recs {
		docs[i] = recs[i].doc
	}
	labels := s.LinkLabels(ctx, org, defs, docs)
	if _, err := io.WriteString(w, "\ufeff"); err != nil {
		return 0, err
	}
	cw := csv.NewWriter(w)
	cw.Comma = ';'
	head := []string{"id", e.LabelColumn}
	seen := map[string]bool{}
	for i := range defs {
		l := defs[i].LabelIn(lang)
		if seen[strings.ToLower(l)] {
			l = defs[i].Key
		}
		seen[strings.ToLower(l)] = true
		head = append(head, l)
	}
	if err := cw.Write(head); err != nil {
		return 0, err
	}
	for _, r := range recs {
		row := []string{strconv.FormatInt(r.id, 10), SafeCell(r.label)}
		for i := range defs {
			d := &defs[i]
			row = append(row, SafeCell(d.Format(r.doc[d.Key], lang, labels[d.LinkEntity], false)))
		}
		if err := cw.Write(row); err != nil {
			return 0, err
		}
	}
	cw.Flush()
	return len(recs), cw.Error()
}

// ImportResult says what a CSV import did, line by line.
type ImportResult struct {
	Updated int           `json:"updated"`
	Created int           `json:"created"`
	Skipped int           `json:"skipped"`
	Errors  []ImportError `json:"errors"`
}

// ImportError is a line the import refused.
type ImportError struct {
	Line   int          `json:"line"`
	Record string       `json:"record,omitempty"`
	Error  string       `json:"error"`
	Fields []FieldError `json:"fields,omitempty"`
}

// Creator makes a record a CSV names and the organization does not have
// (an article): nil when the entity's records are not made by a CSV.
type Creator func(ctx context.Context, code string, cells map[string]string, custom map[string]interface{}) (int64, error)

// MaxImportRows is the most rows one import reads.
const MaxImportRows = 20000

// ImportCSV sets the custom values of an entity's records from a CSV: the
// first column that is "id" or the entity's code names the record, every
// other column whose header is a field's key or label (in either language)
// is that field; other columns are left to create (cells). An empty cell
// clears the value, a column left out leaves it alone. Each line is checked
// and written on its own: a refused line is reported and the others go on.
func (s *Service) ImportCSV(ctx context.Context, org int, entity string, actor Actor, r io.Reader, create Creator) (*ImportResult, error) { //nolint:gocyclo // the header, then one line at a time, each case reported
	e := Lookup(entity)
	if e == nil {
		return nil, defErr("entity: unknown %q", entity)
	}
	if err := s.EntityEnabled(ctx, org, e); err != nil {
		return nil, err
	}
	defs, err := s.Definitions(ctx, org, entity, false)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(io.LimitReader(r, 32<<20))
	if err != nil {
		return nil, err
	}
	text := strings.TrimPrefix(string(body), "\ufeff")
	first := text
	if i := strings.IndexAny(text, "\r\n"); i >= 0 {
		first = text[:i]
	}
	cr := csv.NewReader(strings.NewReader(text))
	cr.Comma = ';'
	if strings.Count(first, ",") > strings.Count(first, ";") {
		cr.Comma = ','
	}
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true
	header, err := cr.Read()
	if err != nil {
		return nil, &QueryError{Msg: "the CSV has no header row"}
	}
	idCol, codeCol := -1, -1
	fieldCol := map[int]*Definition{}
	cellCol := map[int]string{}
	codeNames := map[string]bool{strings.ToLower(e.LabelColumn): true, "codice": true, "code": true}
	if e.LabelColumn == "name" {
		codeNames["nome"] = true
	}
	if e.LabelColumn == "number" {
		codeNames["numero"] = true
	}
	for i, h := range header {
		h = strings.TrimSpace(h)
		lh := strings.ToLower(h)
		switch {
		case lh == "id" && idCol < 0:
			idCol = i
		case codeNames[lh] && codeCol < 0:
			codeCol = i
		default:
			if d := matchColumn(defs, h); d != nil {
				fieldCol[i] = d
			} else {
				cellCol[i] = lh
			}
		}
	}
	if idCol < 0 && codeCol < 0 {
		return nil, &QueryError{Msg: fmt.Sprintf("the header needs an \"id\" or a %q column", e.LabelColumn)}
	}
	res := &ImportResult{Errors: []ImportError{}}
	for line := 2; ; line++ {
		row, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			res.Errors = append(res.Errors, ImportError{Line: line, Error: err.Error()})
			break
		}
		if line-1 > MaxImportRows {
			res.Errors = append(res.Errors, ImportError{Line: line, Error: fmt.Sprintf("more than %d rows: the rest is not read", MaxImportRows)})
			break
		}
		cell := func(i int) string {
			if i >= 0 && i < len(row) {
				return strings.TrimSpace(row[i])
			}
			return ""
		}
		ref := cell(codeCol)
		if ref == "" {
			ref = cell(idCol)
		}
		if ref == "" {
			res.Skipped++
			continue
		}
		input := map[string]interface{}{}
		for i, d := range fieldCol {
			v := cell(i)
			if v == "" {
				input[d.Key] = nil
			} else {
				input[d.Key] = v
			}
		}
		id := s.findRecord(ctx, org, e, cell(idCol), cell(codeCol))
		if id == 0 {
			if create == nil || cell(codeCol) == "" {
				res.Errors = append(res.Errors, ImportError{Line: line, Record: ref, Error: "no such record"})
				continue
			}
			cells := map[string]string{}
			for i, name := range cellCol {
				cells[name] = cell(i)
			}
			vals, err := Apply(defs, Write{Actor: actor, Creating: true, Input: input}, s.Resolver(ctx, org))
			if err != nil {
				res.Errors = append(res.Errors, importError(line, ref, err))
				continue
			}
			if _, err := create(ctx, cell(codeCol), cells, vals); err != nil {
				res.Errors = append(res.Errors, importError(line, ref, err))
				continue
			}
			res.Created++
			continue
		}
		if len(input) == 0 {
			res.Skipped++
			continue
		}
		if _, err := s.Set(ctx, org, entity, actor, id, input); err != nil {
			res.Errors = append(res.Errors, importError(line, ref, err))
			continue
		}
		res.Updated++
	}
	return res, nil
}

func importError(line int, ref string, err error) ImportError {
	var fe Errors
	if errors.As(err, &fe) {
		return ImportError{Line: line, Record: ref, Error: "invalid values", Fields: fe}
	}
	return ImportError{Line: line, Record: ref, Error: err.Error()}
}

// matchColumn finds the field a CSV column is: its key, or its label in
// either language.
func matchColumn(defs []Definition, h string) *Definition {
	h = strings.TrimSpace(h)
	h = strings.TrimPrefix(h, "custom.")
	for i := range defs {
		if strings.EqualFold(defs[i].Key, h) {
			return &defs[i]
		}
	}
	for i := range defs {
		if strings.EqualFold(defs[i].Label, h) || defs[i].LabelEn != "" && strings.EqualFold(defs[i].LabelEn, h) {
			return &defs[i]
		}
	}
	return nil
}

func (s *Service) findRecord(ctx context.Context, org int, e *Entity, id, code string) int64 {
	var out int64
	if code != "" && e.LabelColumn != "id" {
		if err := s.DB.QueryRowContext(ctx, `SELECT id FROM `+e.Table+` WHERE org_id = $1 AND `+e.LabelColumn+`::text = $2 ORDER BY id LIMIT 1`,
			org, code).Scan(&out); err == nil {
			return out
		}
		if err := s.DB.QueryRowContext(ctx, `SELECT id FROM `+e.Table+` WHERE org_id = $1 AND lower(`+e.LabelColumn+`::text) = lower($2) ORDER BY id LIMIT 1`,
			org, code).Scan(&out); err == nil {
			return out
		}
	}
	if n, err := strconv.ParseInt(id, 10, 64); err == nil && n > 0 {
		if err := s.DB.QueryRowContext(ctx, `SELECT id FROM `+e.Table+` WHERE org_id = $1 AND id = $2`, org, n).Scan(&out); err == nil {
			return out
		}
	}
	if e.LabelColumn == "id" {
		if n, err := strconv.ParseInt(code, 10, 64); err == nil && n > 0 {
			if err := s.DB.QueryRowContext(ctx, `SELECT id FROM `+e.Table+` WHERE org_id = $1 AND id = $2`, org, n).Scan(&out); err == nil {
				return out
			}
		}
	}
	return 0
}

// RawText writes a stored value for a machine (an ERP): a number with a
// point, a date as stored, an option's value, a multiple choice joined by
// "|", a link's id.
func RawText(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case []interface{}:
		parts := make([]string, len(x))
		for i, it := range x {
			parts[i] = RawText(it)
		}
		return strings.Join(parts, "|")
	}
	return fmt.Sprint(v)
}

// RawTexts writes a document's values for a machine, by key.
func RawTexts(doc map[string]interface{}) map[string]string {
	if len(doc) == 0 {
		return nil
	}
	out := make(map[string]string, len(doc))
	for k, v := range doc {
		out[k] = RawText(v)
	}
	return out
}
