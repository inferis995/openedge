// Package erp is the generic side of the ERP connectors (docs/modules/MES.md): a
// field mapping between an ERP's records and OpenEdge's orders and
// confirmations, CSV in and out, JSON documents in and out. No transport and
// no database: internal/mes runs the connectors.
//
// An SAP connector (OData, docs/modules/MES.md "Adding SAP") is the same mapping on
// another transport: ItemsPath "d.results" reads an OData v2 entity set.
package erp

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Order fields an ERP record can fill.
const (
	FieldCode            = "code"
	FieldExternalRef     = "external_ref"
	FieldItem            = "item"
	FieldItemDescription = "item_description"
	FieldQuantity        = "quantity"
	FieldUOM             = "uom"
	FieldMachine         = "machine"
	FieldLine            = "line"
	FieldPlannedStart    = "planned_start"
	FieldPlannedEnd      = "planned_end"
	FieldIdealCycle      = "ideal_cycle_s"
	FieldNotes           = "notes"
)

// OrderFields are the order fields, in CSV column order.
var OrderFields = []string{FieldCode, FieldExternalRef, FieldItem, FieldItemDescription, FieldQuantity, FieldUOM,
	FieldMachine, FieldLine, FieldPlannedStart, FieldPlannedEnd, FieldIdealCycle, FieldNotes}

// Confirmation fields an export writes.
const (
	ConfCode        = "code"
	ConfExternalRef = "external_ref"
	ConfItem        = "item"
	ConfStatus      = "status"
	ConfGood        = "good"
	ConfScrap       = "scrap"
	ConfUOM         = "uom"
	ConfMachine     = "machine"
	ConfStartedAt   = "started_at"
	ConfCompletedAt = "completed_at"
	ConfClosedAt    = "closed_at"
	// ConfKind (partial, final, correction): written when the mapping names it.
	ConfKind = "kind"
)

// ConfirmationFields are the confirmation fields, in CSV column order.
var ConfirmationFields = []string{ConfCode, ConfExternalRef, ConfItem, ConfStatus, ConfGood, ConfScrap, ConfUOM,
	ConfMachine, ConfStartedAt, ConfCompletedAt, ConfClosedAt}

// Mapping names, for each OpenEdge field, the ERP's field (a CSV column
// header or a JSON key; a dotted path reads nested JSON). A field left out
// maps to the column of its own name.
type Mapping struct {
	Orders        map[string]string `json:"orders"`
	Confirmations map[string]string `json:"confirmations"`
	// Operations: the fields of each operation of an imported routing
	// (orders.operations says where the routing is).
	Operations map[string]string `json:"operations,omitempty"`
	// OperationConfirmations: the fields of the confirmation of each
	// operation completed (connectors that confirm operations).
	OperationConfirmations map[string]string `json:"operation_confirmations,omitempty"`
}

// Validate checks the mapping names only known fields.
func (m *Mapping) Validate() error {
	known := func(list []string, k string) bool {
		for _, f := range list {
			if f == k {
				return true
			}
		}
		return false
	}
	for k, v := range m.Orders {
		if !known(OrderFields, k) && k != FieldOperations && !IsCustomField(k) {
			return fmt.Errorf("mapping.orders: unknown field %q (%s)", k, strings.Join(OrderFields, ", "))
		}
		if strings.TrimSpace(v) == "" || len(v) > 120 {
			return fmt.Errorf("mapping.orders.%s: 1 to 120 characters", k)
		}
	}
	for k, v := range m.Confirmations {
		if !known(ConfirmationFields, k) && k != ConfKind && !IsCustomField(k) && !IsLaborField(k) {
			return fmt.Errorf("mapping.confirmations: unknown field %q (%s)", k, strings.Join(ConfirmationFields, ", "))
		}
		if strings.TrimSpace(v) == "" || len(v) > 120 {
			return fmt.Errorf("mapping.confirmations.%s: 1 to 120 characters", k)
		}
	}
	for _, sec := range []struct {
		name   string
		m      map[string]string
		fields []string
	}{{"operations", m.Operations, OperationFields}, {"operation_confirmations", m.OperationConfirmations, OperationConfirmationFields}} {
		for k, v := range sec.m {
			if !known(sec.fields, k) && !IsCustomField(k) && (sec.name != "operation_confirmations" || (!IsLaborField(k) && k != ConfKind)) {
				return fmt.Errorf("mapping.%s: unknown field %q (%s)", sec.name, k, strings.Join(sec.fields, ", "))
			}
			if strings.TrimSpace(v) == "" || len(v) > 120 {
				return fmt.Errorf("mapping.%s.%s: 1 to 120 characters", sec.name, k)
			}
		}
	}
	return nil
}

func (m *Mapping) order(field string) string {
	if v, ok := m.Orders[field]; ok && v != "" {
		return v
	}
	return field
}

func (m *Mapping) confirmation(field string) string {
	if v, ok := m.Confirmations[field]; ok && v != "" {
		return v
	}
	return field
}

// CustomPrefix marks a custom field in a mapping: "custom.colore" is the
// organization's field colore (docs/modules/CUSTOM_FIELDS.md).
const CustomPrefix = "custom."

var customKeyRe = regexp.MustCompile(`^custom\.[a-z][a-z0-9_]{0,39}$`)

// IsCustomField says whether a mapping key names a custom field.
func IsCustomField(k string) bool { return customKeyRe.MatchString(k) }

// customKeys are the custom fields a mapping section names, sorted.
func customKeys(sec map[string]string) []string {
	var out []string
	for k := range sec {
		if IsCustomField(k) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// CustomOf takes the custom fields out of a record (by key, without the
// prefix).
func CustomOf(r map[string]string) map[string]string {
	var out map[string]string
	for k, v := range r {
		if IsCustomField(k) {
			if out == nil {
				out = map[string]string{}
			}
			out[strings.TrimPrefix(k, CustomPrefix)] = v
		}
	}
	return out
}

// Record is one ERP order, by OpenEdge field.
type Record map[string]string

// Hash is a digest of the record's content: the same record imported twice
// is recognized, a changed one is not.
func (r Record) Hash() string {
	keys := make([]string, 0, len(r))
	for k := range r {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		_, _ = fmt.Fprintf(h, "%s=%s\x00", k, r[k])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Ref is the record's identity in the ERP: its external reference, or its
// code.
func (r Record) Ref() string {
	if v := strings.TrimSpace(r[FieldExternalRef]); v != "" {
		return v
	}
	return strings.TrimSpace(r[FieldCode])
}

// MaxRecords is the most records one import reads.
const MaxRecords = 10000

// Delimiter reads a configured delimiter: ";" (the default, what an Italian
// Excel writes), ",", "\t" or "|".
func Delimiter(s string) (rune, error) {
	switch s {
	case "", ";":
		return ';', nil
	case ",":
		return ',', nil
	case "\t", "tab":
		return '\t', nil
	case "|":
		return '|', nil
	}
	return 0, fmt.Errorf("delimiter: ; , tab or |")
}

// ParseCSV reads orders from a CSV with a header row.
func ParseCSV(r io.Reader, delim rune, m *Mapping) ([]Record, error) {
	cr := csv.NewReader(r)
	cr.Comma = delim
	cr.FieldsPerRecord = -1
	// Between tabs, a cell that starts with one is an empty cell.
	cr.TrimLeadingSpace = delim != '\t'
	header, err := cr.Read()
	if err != nil {
		return nil, fmt.Errorf("reading the header: %w", err)
	}
	col := map[string]int{}
	for i, h := range header {
		h = strings.TrimSpace(strings.TrimPrefix(h, "\ufeff"))
		col[strings.ToLower(h)] = i
	}
	codeCol := strings.ToLower(m.order(FieldCode))
	if _, ok := col[codeCol]; !ok {
		return nil, fmt.Errorf("the header has no %q column (the order code)", m.order(FieldCode))
	}
	customCols := map[string]int{}
	for h, i := range col {
		if IsCustomField(h) {
			customCols[h] = i
		}
	}
	for _, f := range customKeys(m.Orders) {
		if i, ok := col[strings.ToLower(m.Orders[f])]; ok {
			customCols[f] = i
		}
	}
	var out []Record
	for line := 2; ; line++ {
		row, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return out, fmt.Errorf("line %d: %w", line, err)
		}
		if len(out) >= MaxRecords {
			return out, fmt.Errorf("more than %d records", MaxRecords)
		}
		rec := Record{}
		empty := true
		for _, f := range OrderFields {
			if i, ok := col[strings.ToLower(m.order(f))]; ok && i < len(row) {
				v := strings.TrimSpace(row[i])
				if v != "" {
					rec[f] = v
					empty = false
				}
			}
		}
		// Custom fields: the columns the mapping names, and any column
		// headed custom.<key>.
		for f, i := range customCols {
			if i < len(row) {
				if v := strings.TrimSpace(row[i]); v != "" {
					rec[f] = v
					empty = false
				}
			}
		}
		// A column holding the routing as a JSON array of operations.
		if i, ok := col[strings.ToLower(m.order(FieldOperations))]; ok && i < len(row) && strings.TrimSpace(row[i]) != "" {
			var v interface{}
			if err := json.Unmarshal([]byte(row[i]), &v); err != nil {
				return out, fmt.Errorf("line %d: operations: not a JSON list", line)
			}
			ops, err := readOperations(v, m)
			if err != nil {
				return out, fmt.Errorf("line %d: %w", line, err)
			}
			if ops != "" {
				rec[FieldOperations] = ops
			}
		}
		if !empty {
			out = append(out, rec)
		}
	}
	return out, nil
}

// lookup reads a dotted path from a JSON value. A key holding dots
// ("@odata.nextLink") is read whole; a number indexes a list ("results.0",
// "product_id.1": the name of an Odoo many2one); name[key=value] picks the
// element of the list at name whose key is value ("links[rel=next].href").
func lookup(v interface{}, path string) (interface{}, bool) {
	if path == "" {
		return v, true
	}
	if obj, ok := v.(map[string]interface{}); ok {
		if x, ok := obj[path]; ok {
			return x, true
		}
	}
	cur := v
	for _, p := range strings.Split(path, ".") {
		sel := ""
		if i := strings.IndexByte(p, '['); i > 0 && strings.HasSuffix(p, "]") {
			p, sel = p[:i], p[i+1:len(p)-1]
		}
		switch x := cur.(type) {
		case map[string]interface{}:
			var ok bool
			if cur, ok = x[p]; !ok {
				return nil, false
			}
		case []interface{}:
			n, err := strconv.Atoi(p)
			if err != nil || n < 0 || n >= len(x) {
				return nil, false
			}
			cur = x[n]
		default:
			return nil, false
		}
		if sel != "" {
			k, want, _ := strings.Cut(sel, "=")
			list, ok := cur.([]interface{})
			if !ok {
				return nil, false
			}
			cur = nil
			for _, it := range list {
				if obj, ok := it.(map[string]interface{}); ok && scalar(obj[k]) == want {
					cur = it
					break
				}
			}
			if cur == nil {
				return nil, false
			}
		}
	}
	return cur, true
}

// Lookup reads a path (as lookup) from a decoded JSON value.
func Lookup(v interface{}, path string) (interface{}, bool) { return lookup(v, path) }

// Scalar is a JSON value as text ("" for null).
func Scalar(v interface{}) string { return scalar(v) }

func scalar(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case json.Number:
		return x.String()
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// ParseJSON reads orders from a JSON document: the array at itemsPath (""
// the document itself; "d.results" for OData v2, "value" for OData v4).
func ParseJSON(doc []byte, itemsPath string, m *Mapping) ([]Record, error) {
	var v interface{}
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("not JSON: %w", err)
	}
	items, ok := lookup(v, itemsPath)
	if !ok {
		return nil, fmt.Errorf("no %q in the answer", itemsPath)
	}
	list, ok := items.([]interface{})
	if !ok {
		return nil, fmt.Errorf("%q is not a list", itemsPath)
	}
	if len(list) > MaxRecords {
		return nil, fmt.Errorf("more than %d records", MaxRecords)
	}
	return ParseItems(list, m)
}

// ParseItems reads orders from a decoded JSON list (one page of an OData
// entity set): each order's fields by the mapping, its routing from the
// array at orders.operations.
func ParseItems(list []interface{}, m *Mapping) ([]Record, error) {
	var out []Record
	for _, it := range list {
		rec := Record{}
		for _, f := range append(append([]string{}, OrderFields...), customKeys(m.Orders)...) {
			if x, ok := lookup(it, m.order(f)); ok {
				if s := strings.TrimSpace(scalar(x)); s != "" {
					rec[f] = s
				}
			}
		}
		if x, ok := lookup(it, m.order(FieldOperations)); ok {
			ops, err := readOperations(x, m)
			if err != nil {
				return out, fmt.Errorf("order %s: %w", rec[FieldCode], err)
			}
			if ops != "" {
				rec[FieldOperations] = ops
			}
		}
		if len(rec) > 0 {
			out = append(out, rec)
		}
	}
	return out, nil
}

// Order is a record read into typed fields.
type Order struct {
	Code            string
	ExternalRef     string
	Item            string
	ItemDescription string
	Quantity        *float64
	UOM             string
	Machine         string
	Line            string
	PlannedStart    *time.Time
	PlannedEnd      *time.Time
	IdealCycleS     *float64
	Notes           string
	// Operations is the order's routing, when the ERP sends one.
	Operations []OrderOperation
	// Custom are the custom fields the record carries, by key, as text:
	// the custom fields engine reads them (numbers 1.234,5, dates
	// DD/MM/YYYY, an option by its label).
	Custom map[string]string
}

// TimeLayouts are the date formats an import understands, after the
// connector's own.
var TimeLayouts = []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04",
	"2006-01-02", "02/01/2006 15:04:05", "02/01/2006 15:04", "02/01/2006"}

// ParseNumber reads 1234.5, 1234,5 and 1.234,5.
func ParseNumber(s string) (float64, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, " ", ""))
	if strings.Contains(s, ",") {
		if strings.Contains(s, ".") {
			s = strings.ReplaceAll(s, ".", "")
		}
		s = strings.ReplaceAll(s, ",", ".")
	}
	return strconv.ParseFloat(s, 64)
}

// ParseTime reads a date in the connector's layout, the usual ones, or an
// OData v2 /Date(ms)/.
func ParseTime(s, layout string, loc *time.Location) (time.Time, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "/Date(") {
		inner := strings.TrimSuffix(strings.TrimPrefix(s, "/Date("), ")/")
		if inner == "" {
			return time.Time{}, fmt.Errorf("unreadable date %q", s)
		}
		if i := strings.IndexAny(inner[1:], "+-"); i >= 0 {
			inner = inner[:i+1]
		}
		ms, err := strconv.ParseInt(inner, 10, 64)
		if err != nil {
			return time.Time{}, err
		}
		return time.UnixMilli(ms).UTC(), nil
	}
	layouts := TimeLayouts
	if layout != "" {
		layouts = append([]string{layout}, layouts...)
	}
	for _, l := range layouts {
		if t, err := time.ParseInLocation(l, s, loc); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unreadable date %q", s)
}

// ToOrder reads a record into an order.
func (r Record) ToOrder(layout string, loc *time.Location) (*Order, error) {
	o := &Order{Code: strings.TrimSpace(r[FieldCode]), ExternalRef: r.Ref(), Item: r[FieldItem],
		ItemDescription: r[FieldItemDescription], UOM: r[FieldUOM], Machine: r[FieldMachine], Line: r[FieldLine], Notes: r[FieldNotes]}
	if o.Code == "" {
		return nil, fmt.Errorf("no order code")
	}
	if len(o.Code) > 80 || !utf8.ValidString(o.Code) {
		return nil, fmt.Errorf("order code %q: at most 80 characters", o.Code)
	}
	if v := r[FieldQuantity]; v != "" {
		q, err := ParseNumber(v)
		if err != nil || q < 0 {
			return nil, fmt.Errorf("order %s: quantity %q", o.Code, v)
		}
		o.Quantity = &q
	}
	if v := r[FieldIdealCycle]; v != "" {
		c, err := ParseNumber(v)
		if err != nil || c < 0 {
			return nil, fmt.Errorf("order %s: ideal cycle %q", o.Code, v)
		}
		o.IdealCycleS = &c
	}
	for _, f := range []struct {
		k   string
		dst **time.Time
	}{{FieldPlannedStart, &o.PlannedStart}, {FieldPlannedEnd, &o.PlannedEnd}} {
		if v := r[f.k]; v != "" {
			t, err := ParseTime(v, layout, loc)
			if err != nil {
				return nil, fmt.Errorf("order %s: %s: %w", o.Code, f.k, err)
			}
			*f.dst = &t
		}
	}
	ops, err := r.operations(o.Code)
	if err != nil {
		return nil, err
	}
	o.Operations = ops
	o.Custom = CustomOf(r)
	return o, nil
}

// Confirmation is a completed or closed order reported to the ERP.
type Confirmation struct {
	Code        string
	ExternalRef string
	Item        string
	Status      string
	Good        float64
	Scrap       float64
	UOM         string
	Machine     string
	StartedAt   *time.Time
	CompletedAt *time.Time
	ClosedAt    *time.Time
	Kind        string
	// Custom are the order's custom fields, by key, as text: those the
	// mapping names (custom.<key>) are written.
	Custom map[string]string
	// Labor is the labor clocked on the order (module labor): written
	// when the mapping names its fields.
	Labor *Labor
}

func (c *Confirmation) values(layout string) map[string]string {
	t := func(p *time.Time) string {
		if p == nil {
			return ""
		}
		if layout == "" {
			return p.UTC().Format(time.RFC3339)
		}
		return p.Format(layout)
	}
	num := func(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }
	out := map[string]string{ConfCode: c.Code, ConfExternalRef: c.ExternalRef, ConfItem: c.Item, ConfStatus: c.Status,
		ConfGood: num(c.Good), ConfScrap: num(c.Scrap), ConfUOM: c.UOM, ConfMachine: c.Machine,
		ConfStartedAt: t(c.StartedAt), ConfCompletedAt: t(c.CompletedAt), ConfClosedAt: t(c.ClosedAt), ConfKind: c.Kind}
	for k, v := range c.Custom {
		out[CustomPrefix+k] = v
	}
	for k, v := range c.Labor.texts() {
		out[k] = v
	}
	return out
}

// WriteCSV writes confirmations with a header row, the columns named by
// the mapping.
func WriteCSV(w io.Writer, delim rune, m *Mapping, layout string, list []Confirmation) error {
	cw := csv.NewWriter(w)
	cw.Comma = delim
	fields := append(append(append([]string{}, ConfirmationFields...), extraKeys(m.Confirmations)...), customKeys(m.Confirmations)...)
	head := make([]string, len(fields))
	for i, f := range fields {
		head[i] = m.confirmation(f)
	}
	if err := cw.Write(head); err != nil {
		return err
	}
	for i := range list {
		v := list[i].values(layout)
		row := make([]string, len(fields))
		for j, f := range fields {
			row[j] = SafeCell(v[f])
		}
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

func writeRows(w io.Writer, delim rune, rows [][]string) error {
	cw := csv.NewWriter(w)
	cw.Comma = delim
	if err := cw.WriteAll(rows); err != nil {
		return err
	}
	return cw.Error()
}

// SafeCell keeps a cell from being read as a formula by a spreadsheet.
func SafeCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		if _, err := strconv.ParseFloat(s, 64); err != nil {
			return "'" + s
		}
	}
	return s
}

// JSON is a confirmation as a JSON object, the keys named by the mapping
// (a dotted name nests).
func (c *Confirmation) JSON(m *Mapping, layout string) map[string]interface{} {
	out := map[string]interface{}{}
	v := c.values(layout)
	for _, f := range append(append(append([]string{}, ConfirmationFields...), extraKeys(m.Confirmations)...), customKeys(m.Confirmations)...) {
		var val interface{} = v[f]
		if f == ConfGood || f == ConfScrap {
			val = map[string]float64{ConfGood: c.Good, ConfScrap: c.Scrap}[f]
		}
		if IsLaborField(f) {
			val = c.Labor.numbers()[f]
		}
		if v[f] == "" {
			continue
		}
		setPath(out, m.confirmation(f), val)
	}
	return out
}

// JSONMapped is JSON with only the fields the mapping names (all of them
// when it names none): what an ERP that refuses unknown properties (an
// OData entity) accepts.
func (c *Confirmation) JSONMapped(m *Mapping, layout string) map[string]interface{} {
	all := c.JSON(m, layout)
	if len(m.Confirmations) == 0 {
		return all
	}
	out := map[string]interface{}{}
	for _, name := range m.Confirmations {
		if v, ok := lookup(all, name); ok && name != "" {
			setPath(out, name, v)
		}
	}
	return out
}

// SetPath sets a dotted path in a JSON object.
func SetPath(obj map[string]interface{}, path string, v interface{}) { setPath(obj, path, v) }

func setPath(obj map[string]interface{}, path string, v interface{}) {
	parts := strings.Split(path, ".")
	cur := obj
	for _, p := range parts[:len(parts)-1] {
		next, ok := cur[p].(map[string]interface{})
		if !ok {
			next = map[string]interface{}{}
			cur[p] = next
		}
		cur = next
	}
	cur[parts[len(parts)-1]] = v
}
