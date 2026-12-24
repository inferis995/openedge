package nis2reg

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"fmt"
	"strconv"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/otassets"
)

// CSV of the registers. Exported like the platform's other lists: UTF-8 with
// BOM, semicolon in Italian and comma in English.

// Columns of an export.
const (
	// ColumnsACN: only what the authority's form asks.
	ColumnsACN = "acn"
	// ColumnsFull: everything the register holds; imported back as it is.
	ColumnsFull = "full"
)

// safeCell keeps a spreadsheet from reading a cell as a formula: these cells
// come from other people's lists and are opened in Excel. Any cell that
// starts like one gets an apostrophe, numbers included (a phone number starts
// with +): unsafeCell takes it away when the file comes back.
func safeCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func unsafeCell(s string) string {
	if len(s) > 1 && s[0] == '\'' && strings.ContainsRune("=+-@\t\r", rune(s[1])) {
		return s[1:]
	}
	return s
}

func writeCSV(lang string, head []string, rows [][]string) []byte {
	var buf bytes.Buffer
	buf.WriteString("\xef\xbb\xbf")
	w := csv.NewWriter(&buf)
	if lang != "en" {
		w.Comma = ';'
	}
	_ = w.Write(head)
	for _, r := range rows {
		for i := range r {
			r[i] = safeCell(r[i])
		}
		_ = w.Write(r)
	}
	w.Flush()
	return buf.Bytes()
}

func yesNo(b bool, lang string) string {
	switch {
	case b && lang == "en":
		return "yes"
	case b:
		return "sì"
	}
	return "no"
}

// column is a column of the suppliers' file: how it is written and, unless
// it is a result, how it is read back.
type column struct {
	key   string
	title Text
	acn   bool
	also  []string // other headers understood
	get   func(x *Supplier, lang string) string
	set   func(in *SupplierInput, v string) error
}

// named says whether a header, normalized, is the column's.
func (c *column) named(head string) bool {
	return head == c.key || head == normHead(c.title.It) || head == normHead(c.title.En) || oneOf(head, c.also...)
}

func strCol(key, it, en string, get func(x *Supplier) string, dst func(in *SupplierInput) *string, also ...string) column {
	return column{key: key, title: Text{It: it, En: en}, also: also,
		get: func(x *Supplier, _ string) string { return get(x) },
		set: func(in *SupplierInput, v string) error { *dst(in) = v; return nil }}
}

func parseYes(name, v string) (bool, error) {
	switch strings.ToLower(v) {
	case "", "no", "n", "0", "false", "falso":
		return false, nil
	case "sì", "si", "s", "yes", "y", "1", "x", "true", "vero":
		return true, nil
	}
	return false, invalid("%s: yes or no", name)
}

var supplierColumns = func() []column {
	cat := MustCatalog()
	acn := func(c column) column { c.acn = true; return c }
	cols := []column{
		acn(strCol("name", "Denominazione", "Name", func(x *Supplier) string { return x.Name }, func(in *SupplierInput) *string { return &in.Name }, "nome", "fornitore", "supplier", "ragione sociale")),
		acn(strCol("tax_code", "Codice fiscale", "Tax code", func(x *Supplier) string { return x.TaxCode }, func(in *SupplierInput) *string { return &in.TaxCode }, "cf")),
		acn(strCol("country", "Paese sede legale", "Country of registered office", func(x *Supplier) string { return x.Country }, func(in *SupplierInput) *string { return &in.Country }, "paese", "country")),
		acn(column{key: "cpv_codes", title: Text{It: "Codici CPV", En: "CPV codes"}, also: []string{"cpv", "codice cpv"},
			get: func(x *Supplier, _ string) string { return strings.Join(x.CPVCodes, " ") },
			set: func(in *SupplierInput, v string) error {
				in.CPVCodes = strings.FieldsFunc(v, func(r rune) bool { return r == ' ' || r == ',' || r == ';' || r == '|' || r == '\n' })
				return nil
			}}),
		acn(column{key: "relevance", title: Text{It: "Criterio di rilevanza", En: "Relevance criterion"}, also: []string{"rilevanza"},
			get: func(x *Supplier, lang string) string {
				if x.Relevance == "" {
					return ""
				}
				return itemTitle(cat.Relevance, x.Relevance, lang)
			},
			set: func(in *SupplierInput, v string) error {
				in.Relevance = ""
				if v == "" {
					return nil
				}
				for _, r := range cat.Relevance {
					if strings.EqualFold(v, r.Key) || strings.EqualFold(v, r.Title.It) || strings.EqualFold(v, r.Title.En) {
						in.Relevance = r.Key
						return nil
					}
				}
				return invalid("relevance: %q is not one of the criteria", v)
			}}),
		strCol("relevance_reason", "Motivo della rilevanza", "Reason", func(x *Supplier) string { return x.RelevanceReason }, func(in *SupplierInput) *string { return &in.RelevanceReason }, "motivo"),
		strCol("vat_number", "Partita IVA", "VAT number", func(x *Supplier) string { return x.VATNumber }, func(in *SupplierInput) *string { return &in.VATNumber }, "p.iva", "piva", "vat"),
		strCol("services", "Servizi forniti", "Services provided", func(x *Supplier) string { return x.Services }, func(in *SupplierInput) *string { return &in.Services }, "servizi", "services", "forniture"),
		{key: "remote_access", title: Text{It: "Accesso remoto", En: "Remote access"},
			get: func(x *Supplier, lang string) string { return yesNo(x.RemoteAccess, lang) },
			set: func(in *SupplierInput, v string) (err error) {
				in.RemoteAccess, err = parseYes("remote_access", v)
				return
			}},
		strCol("remote_note", "Descrizione dell'accesso remoto", "Remote access description", func(x *Supplier) string { return x.RemoteNote }, func(in *SupplierInput) *string { return &in.RemoteNote }),
		strCol("contact_name", "Referente per la sicurezza", "Security contact", func(x *Supplier) string { return x.ContactName }, func(in *SupplierInput) *string { return &in.ContactName }, "referente", "contact"),
		strCol("contact_email", "Email del referente", "Contact email", func(x *Supplier) string { return x.ContactEmail }, func(in *SupplierInput) *string { return &in.ContactEmail }, "email", "e-mail"),
		strCol("contact_phone", "Telefono del referente", "Contact phone", func(x *Supplier) string { return x.ContactPhone }, func(in *SupplierInput) *string { return &in.ContactPhone }, "telefono", "phone"),
		strCol("contract_ref", "Contratto", "Contract", func(x *Supplier) string { return x.ContractRef }, func(in *SupplierInput) *string { return &in.ContractRef }),
		strCol("contract_end", "Fine contratto", "Contract end", func(x *Supplier) string { return x.ContractEnd }, func(in *SupplierInput) *string { return &in.ContractEnd }),
	}
	for _, cl := range cat.Clauses {
		key := cl.Key
		cols = append(cols, column{key: "clause_" + key, title: Text{It: "Clausola: " + cl.Title.It, En: "Clause: " + cl.Title.En},
			get: func(x *Supplier, lang string) string {
				switch x.Clauses[key] {
				case ClauseYes:
					return yesNo(true, lang)
				case ClauseNo:
					return "no"
				case ClauseNA:
					return "n/a"
				}
				return ""
			},
			set: func(in *SupplierInput, v string) error {
				if in.Clauses == nil {
					in.Clauses = map[string]string{}
				}
				switch strings.ToLower(v) {
				case "":
					delete(in.Clauses, key)
				case "n/a", "na", "n.a.":
					in.Clauses[key] = ClauseNA
				default:
					b, err := parseYes("clause_"+key, v)
					if err != nil {
						return err
					}
					in.Clauses[key] = map[bool]string{true: ClauseYes, false: ClauseNo}[b]
				}
				return nil
			}})
	}
	return append(cols,
		column{key: "last_review", title: Text{It: "Ultimo riesame", En: "Last review"}, get: func(x *Supplier, _ string) string {
			if x.LastReview == nil {
				return ""
			}
			return x.LastReview.ReviewedOn
		}},
		column{key: "last_outcome", title: Text{It: "Esito dell'ultimo riesame", En: "Last review outcome"}, get: func(x *Supplier, lang string) string {
			if x.LastReview == nil {
				return ""
			}
			return outcomeName(x.LastReview.Outcome, lang)
		}},
		strCol("next_review_on", "Prossimo riesame", "Next review", func(x *Supplier) string { return x.NextReviewOn }, func(in *SupplierInput) *string { return &in.NextReviewOn }),
		column{key: "ended", title: Text{It: "Cessato", En: "Ended"},
			get: func(x *Supplier, lang string) string { return yesNo(x.Ended, lang) },
			set: func(in *SupplierInput, v string) (err error) { in.Ended, err = parseYes("ended", v); return }},
		strCol("note", "Note", "Notes", func(x *Supplier) string { return x.Note }, func(in *SupplierInput) *string { return &in.Note }),
	)
}()

func outcomeName(o, lang string) string {
	t := map[string]Text{"acceptable": {It: "accettabile", En: "acceptable"}, "actions": {It: "accettabile con azioni", En: "acceptable with actions"},
		"not_acceptable": {It: "non accettabile", En: "not acceptable"}}
	if x, ok := t[o]; ok {
		return x.In(lang)
	}
	return o
}

// SuppliersCSV is the register as a file: with ColumnsACN the relevant
// suppliers in use and the five data of the annual update, otherwise all.
func (s *Store) SuppliersCSV(ctx context.Context, org int, columns, lang string, a *Actor) ([]byte, int, error) {
	list, err := s.Suppliers(ctx, org, a)
	if err != nil {
		return nil, 0, err
	}
	b, n := suppliersCSV(list, columns, lang)
	return b, n, nil
}

func suppliersCSV(list []Supplier, columns, lang string) ([]byte, int) {
	var cols []column
	var head []string
	for _, c := range supplierColumns {
		if columns != ColumnsACN || c.acn {
			cols = append(cols, c)
			head = append(head, c.title.In(lang))
		}
	}
	rows := [][]string{}
	for i := range list {
		x := &list[i]
		if columns == ColumnsACN && (!x.Relevant() || x.Ended) {
			continue
		}
		r := make([]string, 0, len(cols))
		for _, c := range cols {
			r = append(r, c.get(x, lang))
		}
		rows = append(rows, r)
	}
	return writeCSV(lang, head, rows), len(rows)
}

// MaxImportRows bounds a suppliers' file.
const MaxImportRows = 5000

// ImportResult says what a suppliers' file does.
type ImportResult struct {
	DryRun  bool     `json:"dry_run"`
	Rows    int      `json:"rows"`
	Created int      `json:"created"`
	Updated int      `json:"updated"`
	Columns []string `json:"columns"` // understood
	Ignored []string `json:"ignored"` // headers not understood
	// Errors, by line of the file: with any, nothing is written.
	Errors []RowError `json:"errors"`
}

// RowError is a row the import refuses.
type RowError struct {
	Row   int    `json:"row"`
	Name  string `json:"name"`
	Error string `json:"error"`
}

func normHead(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// ImportSuppliers reads a CSV or XLSX of suppliers (managers): the export of
// this register, or any list with a name column. A supplier is recognized by
// its tax code, then its VAT number, then its name; the columns missing from
// the file leave its data as they are. All or nothing: with a wrong row
// nothing is written. dryRun only says what would happen.
//
//nolint:gocyclo // columns, match, check, write
func (s *Store) ImportSuppliers(ctx context.Context, org int, filename string, data []byte, dryRun bool, a *Actor) (*ImportResult, error) {
	if err := writable(a); err != nil {
		return nil, err
	}
	t, _, err := otassets.ReadTable(filename, data)
	if err != nil {
		return nil, invalid("%s", err.Error())
	}
	if len(t.Rows) > MaxImportRows {
		return nil, invalid("more than %d rows: split the file", MaxImportRows)
	}
	res := &ImportResult{DryRun: dryRun, Rows: len(t.Rows), Columns: []string{}, Ignored: []string{}, Errors: []RowError{}}
	cols := make([]*column, len(t.Headers))
	taken := map[string]bool{}
	for i, h := range t.Headers {
		n := normHead(unsafeCell(h))
		for j := range supplierColumns {
			c := &supplierColumns[j]
			if n == "" || taken[c.key] || !c.named(n) {
				continue
			}
			cols[i], taken[c.key] = c, true
			break
		}
		switch {
		case cols[i] != nil && cols[i].set != nil:
			res.Columns = append(res.Columns, cols[i].key)
		case h != "":
			res.Ignored = append(res.Ignored, h)
		}
	}
	if !taken["name"] {
		return nil, invalid("the file has no name column (Denominazione, Name)")
	}
	existing, err := s.suppliers(ctx, org, 0)
	if err != nil {
		return nil, err
	}
	type write struct {
		id int64
		in *SupplierInput
	}
	var writes []write
	seen := map[string]int{}
	for i, r := range t.Rows {
		line := i + 2
		var probe SupplierInput
		read := func(in *SupplierInput) error {
			for j, c := range cols {
				if c != nil && c.set != nil && j < len(r) {
					if err := c.set(in, unsafeCell(r[j])); err != nil {
						return err
					}
				}
			}
			return in.check()
		}
		if err := read(&probe); err != nil {
			res.Errors = append(res.Errors, RowError{line, probe.Name, err.Error()})
			continue
		}
		w := write{in: &probe}
		match, err := matchSupplier(existing, &probe)
		if err != nil {
			res.Errors = append(res.Errors, RowError{line, probe.Name, err.Error()})
			continue
		}
		key := "name:" + strings.ToLower(probe.Name)
		if probe.TaxCode != "" {
			key = "tax:" + probe.TaxCode
		}
		if match != nil {
			key = "id:" + strconv.FormatInt(match.ID, 10)
			w.id, w.in = match.ID, match.Input()
			if err := read(w.in); err != nil {
				res.Errors = append(res.Errors, RowError{line, probe.Name, err.Error()})
				continue
			}
		}
		if first, dup := seen[key]; dup {
			res.Errors = append(res.Errors, RowError{line, probe.Name, fmt.Sprintf("the same supplier as row %d", first)})
			continue
		}
		seen[key] = line
		if w.id == 0 {
			res.Created++
		} else {
			res.Updated++
		}
		writes = append(writes, w)
	}
	if dryRun || len(res.Errors) > 0 {
		return res, nil
	}
	return res, s.tx(ctx, func(tx *sql.Tx) error {
		for _, w := range writes {
			if _, err := writeSupplier(ctx, tx, org, w.id, w.in, a); err != nil {
				return err
			}
		}
		return nil
	})
}

// matchSupplier finds the supplier a row is about. Two that match are an
// error: a file must not choose between them.
func matchSupplier(list []Supplier, in *SupplierInput) (*Supplier, error) {
	find := func(ok func(x *Supplier) bool) (*Supplier, error) {
		var hit *Supplier
		for i := range list {
			if ok(&list[i]) {
				if hit != nil {
					return nil, invalid("two suppliers of the register match this row: correct them first")
				}
				hit = &list[i]
			}
		}
		return hit, nil
	}
	if in.TaxCode != "" {
		if x, err := find(func(x *Supplier) bool { return x.TaxCode == in.TaxCode }); x != nil || err != nil {
			return x, err
		}
	}
	if in.VATNumber != "" {
		if x, err := find(func(x *Supplier) bool { return x.VATNumber == in.VATNumber }); x != nil || err != nil {
			return x, err
		}
	}
	// By name only when the codes do not say they are two companies.
	return find(func(x *Supplier) bool {
		return strings.EqualFold(x.Name, in.Name) && (x.TaxCode == "" || in.TaxCode == "" || x.TaxCode == in.TaxCode)
	})
}

// Input is the supplier as an input: what a partial change starts from. The
// links to the assets are left out (nil: as they are).
func (x *Supplier) Input() *SupplierInput {
	clauses := map[string]string{}
	for k, v := range x.Clauses {
		clauses[k] = v
	}
	return &SupplierInput{Name: x.Name, TaxCode: x.TaxCode, VATNumber: x.VATNumber, Country: x.Country, CPVCodes: append([]string{}, x.CPVCodes...),
		Relevance: x.Relevance, RelevanceReason: x.RelevanceReason, Services: x.Services, RemoteAccess: x.RemoteAccess, RemoteNote: x.RemoteNote,
		ContactName: x.ContactName, ContactEmail: x.ContactEmail, ContactPhone: x.ContactPhone, ContractRef: x.ContractRef, ContractEnd: x.ContractEnd,
		Clauses: clauses, OwnerID: x.OwnerID, NextReviewOn: x.NextReviewOn, Note: x.Note, Ended: x.Ended}
}

// ServicesCSV is the list of the categorisation: with ColumnsACN macro-area,
// activity, description and category, otherwise all.
func (s *Store) ServicesCSV(ctx context.Context, org int, columns, lang string, a *Actor) ([]byte, int, error) {
	list, err := s.Services(ctx, org, a)
	if err != nil {
		return nil, 0, err
	}
	return servicesCSV(list, columns, lang), len(list), nil
}

func servicesCSV(list []Service, columns, lang string) []byte {
	w := func(it, en string) string { return Text{It: it, En: en}.In(lang) }
	head := []string{w("Macro-area", "Macro-area"), w("Attività o servizio", "Activity or service"), w("Descrizione", "Description"),
		w("Categoria di rilevanza", "Relevance category")}
	full := columns != ColumnsACN
	if full {
		head = append(head, w("Categoria preassegnata", "Pre-assigned category"), w("Motivo della categoria", "Reason of the category"), w("Siti", "Sites"),
			"RTO (h)", "RPO (h)", w("Livello atteso: cosa si misura", "Expected level: what is measured"), w("Livello atteso: soglia", "Expected level: threshold"),
			w("Note", "Notes"))
	}
	cat := MustCatalog()
	rows := make([][]string, 0, len(list))
	for i := range list {
		x := &list[i]
		r := []string{x.MacroTitle(lang), x.Name, x.Description, itemTitle(cat.Categories, x.Category, lang)}
		if full {
			pre, measure, threshold := "", "", ""
			if x.Preassigned != "" {
				pre = itemTitle(cat.Categories, x.Preassigned, lang)
			}
			if x.Level != nil {
				measure, threshold = x.Level.Measure, x.Level.Threshold
			}
			sites := make([]string, 0, len(x.Sites))
			for _, st := range x.Sites {
				sites = append(sites, st.Name)
			}
			r = append(r, pre, x.CategoryReason, strings.Join(sites, ", "), hours(x.RTOHours, lang), hours(x.RPOHours, lang), measure, threshold, x.Note)
		}
		rows = append(rows, r)
	}
	return writeCSV(lang, head, rows)
}

func hours(v *float64, lang string) string {
	if v == nil {
		return ""
	}
	s := strconv.FormatFloat(*v, 'f', -1, 64)
	if lang != "en" {
		s = strings.Replace(s, ".", ",", 1)
	}
	return s
}
