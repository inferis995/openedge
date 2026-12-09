package otassets

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/xuri/excelize/v2"
)

// CSV and XLSX import (docs/modules/OT_ASSETS.md, "CSV/XLSX import"): a file is
// read, its columns are mapped to the inventory's fields (a suggestion from
// the header, in Italian or English, that a person corrects in the
// preview), then each row becomes an observation of source csv.

// Target is a field a column can be mapped to.
type Target struct {
	Key      string   `json:"key"`
	It       string   `json:"it"`
	En       string   `json:"en"`
	Synonyms []string `json:"-"`
}

// Targets lists the fields of the import, in the order the preview shows them.
var Targets = []Target{
	{"name", "Nome", "Name", []string{"name", "nome", "asset", "device", "dispositivo", "tag", "asset name", "device name", "nome asset"}},
	{"vendor", "Produttore", "Vendor", []string{"vendor", "produttore", "manufacturer", "costruttore", "marca", "brand", "make", "fornitore"}},
	{"model", "Modello", "Model", []string{"model", "modello", "product", "prodotto", "product name", "type", "tipo", "device type"}},
	{"product_family", "Famiglia", "Product family", []string{"family", "famiglia", "product family", "serie", "series", "product line"}},
	{"order_number", "Codice d'ordine", "Order number", []string{"order number", "order no", "codice ordine", "codice d'ordine", "mlfb", "article number", "part number", "codice articolo", "catalog number", "sku", "p/n", "pn"}},
	{"firmware_version", "Firmware", "Firmware", []string{"firmware", "fw", "firmware version", "versione firmware", "software version", "versione software", "version", "versione", "os version"}},
	{"hardware_version", "Hardware", "Hardware", []string{"hardware", "hw", "hardware version", "versione hardware", "hw version", "revision", "revisione"}},
	{"serial", "Numero di serie", "Serial number", []string{"serial", "serial number", "s/n", "sn", "numero di serie", "matricola", "seriale"}},
	{"cpe", "CPE", "CPE", []string{"cpe"}},
	{"ip", "Indirizzo IP", "IP address", []string{"ip", "ip address", "indirizzo ip", "ipv4", "address", "indirizzo", "ip addr"}},
	{"mac", "MAC", "MAC", []string{"mac", "mac address", "indirizzo mac", "hw address"}},
	{"hostname", "Hostname", "Hostname", []string{"hostname", "host", "host name", "dns", "nome host"}},
	{"role", "Ruolo", "Role", []string{"role", "ruolo", "category", "categoria", "function", "funzione", "asset type", "tipo asset", "class"}},
	{"criticality", "Criticità", "Criticality", []string{"criticality", "criticità", "criticita", "importance", "importanza", "priority", "priorità"}},
	{"zone", "Zona", "Zone", []string{"zone", "zona", "security zone", "zona di sicurezza", "segment", "segmento", "vlan"}},
	{"site", "Sito", "Site", []string{"site", "sito", "plant", "stabilimento"}},
	{"area", "Area", "Area", []string{"area", "reparto", "department", "cell", "cella"}},
	{"line", "Linea", "Line", []string{"line", "linea", "production line", "linea di produzione", "machine", "macchina"}},
	{"lifecycle", "Ciclo di vita", "Lifecycle", []string{"lifecycle", "ciclo di vita", "status", "stato", "state"}},
	{"end_of_support", "Fine supporto", "End of support", []string{"end of support", "eos", "end of life", "eol", "fine supporto", "fine vita"}},
	{"protocols", "Protocolli", "Protocols", []string{"protocols", "protocolli", "protocol", "protocollo"}},
	{"ports", "Porte", "Ports", []string{"ports", "porte", "port", "porta", "open ports", "porte aperte"}},
	{"notes", "Note", "Notes", []string{"notes", "note", "comment", "commento", "description", "descrizione", "remarks"}},
}

// Table is a file read into rows.
type Table struct {
	Headers []string   `json:"headers"`
	Rows    [][]string `json:"rows"`
}

// MaxTableRows bounds an import.
const MaxTableRows = 50000

// ReadTable reads a CSV (comma, semicolon or tab; UTF-8 with or without
// BOM) or the first sheet of an XLSX workbook.
func ReadTable(name string, data []byte) (*Table, string, error) {
	ext := strings.ToLower(filepath.Ext(name))
	if ext == ".xlsx" || ext == ".xlsm" || bytes.HasPrefix(data, []byte("PK\x03\x04")) {
		t, err := readXLSX(data)
		return t, "xlsx", err
	}
	t, err := readCSV(data)
	return t, "csv", err
}

func readXLSX(data []byte) (*Table, error) {
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return nil, invalid("not an XLSX workbook: %v", err)
	}
	defer func() { _ = f.Close() }()
	sheets := f.GetSheetList()
	if len(sheets) == 0 {
		return nil, invalid("the workbook has no sheet")
	}
	rows, err := f.GetRows(sheets[0])
	if err != nil {
		return nil, invalid("sheet %s: %v", sheets[0], err)
	}
	return toTable(rows)
}

func readCSV(data []byte) (*Table, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	first := string(data)
	if i := strings.IndexByte(first, '\n'); i >= 0 {
		first = first[:i]
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	switch {
	case strings.Count(first, "\t") > strings.Count(first, ";") && strings.Count(first, "\t") > strings.Count(first, ","):
		r.Comma = '\t'
	case strings.Count(first, ";") > strings.Count(first, ","):
		r.Comma = ';'
	}
	rows, err := r.ReadAll()
	if err != nil {
		return nil, invalid("CSV: %v", err)
	}
	return toTable(rows)
}

func toTable(rows [][]string) (*Table, error) {
	// The header is the first row with at least two cells filled in.
	start := -1
	for i, r := range rows {
		n := 0
		for _, c := range r {
			if strings.TrimSpace(c) != "" {
				n++
			}
		}
		if n >= 2 {
			start = i
			break
		}
		if i > 20 {
			break
		}
	}
	if start < 0 {
		return nil, invalid("the file has no header row")
	}
	t := &Table{}
	for _, h := range rows[start] {
		t.Headers = append(t.Headers, strings.TrimSpace(h))
	}
	for _, r := range rows[start+1:] {
		empty := true
		row := make([]string, len(t.Headers))
		for i := range row {
			if i < len(r) {
				row[i] = strings.TrimSpace(r[i])
				if row[i] != "" {
					empty = false
				}
			}
		}
		if empty {
			continue
		}
		t.Rows = append(t.Rows, row)
		if len(t.Rows) > MaxTableRows {
			return nil, invalid("more than %d rows: split the file", MaxTableRows)
		}
	}
	return t, nil
}

func normHeader(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '/' || r == '\'' {
			return r
		}
		return ' '
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// SuggestMapping maps each column to a field by its header: an exact
// synonym first, then a header that contains one. A field is taken once.
func SuggestMapping(headers []string) map[string]string {
	out := map[string]string{}
	used := map[string]bool{}
	for pass := 0; pass < 2; pass++ {
		for i, h := range headers {
			col := strconv.Itoa(i)
			if _, done := out[col]; done {
				continue
			}
			nh := normHeader(h)
			if nh == "" {
				continue
			}
			for _, t := range Targets {
				if used[t.Key] {
					continue
				}
				hit := false
				for _, syn := range t.Synonyms {
					if nh == syn || pass == 1 && len(syn) >= 4 && strings.Contains(nh, syn) {
						hit = true
						break
					}
				}
				if hit {
					out[col] = t.Key
					used[t.Key] = true
					break
				}
			}
		}
	}
	return out
}

// RowInput is a row of a file mapped to the fields.
type RowInput struct {
	Row   int
	Obs   Observation
	Extra map[string]string
}

// ParsePorts reads "502, 102/tcp, 47808/udp, 161/udp (snmp)".
func ParsePorts(s string) []Port {
	var out []Port
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' }) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		svc := ""
		if i := strings.IndexByte(part, '('); i > 0 && strings.HasSuffix(part, ")") {
			svc = strings.TrimSpace(part[i+1 : len(part)-1])
			part = strings.TrimSpace(part[:i])
		}
		transport := "tcp"
		if i := strings.IndexByte(part, '/'); i > 0 {
			transport = strings.ToLower(strings.TrimSpace(part[i+1:]))
			part = part[:i]
		}
		n, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || n <= 0 || n > 65535 || (transport != "tcp" && transport != "udp") {
			continue
		}
		if svc == "" {
			svc = wellKnownPort[fmt.Sprintf("%s/%d", transport, n)]
		}
		out = append(out, Port{Port: n, Transport: transport, Service: svc})
	}
	return out
}

// MapRows turns the rows into observations with the mapping (column index
// → field). Values of a person's fields (criticality, zone, site, area,
// lifecycle, end of support, notes) go in Extra; rows without any value
// that identifies an asset are reported back.
//
//nolint:gocyclo // one case per field of the file
func MapRows(t *Table, mapping map[string]string, ref string, now time.Time) ([]RowInput, []RowError) {
	var out []RowInput
	var errs []RowError
	for i, r := range t.Rows {
		ri := RowInput{Row: i + 1, Extra: map[string]string{},
			Obs: Observation{Source: SourceCSV, SourceRef: ref, At: now, Fields: map[string]string{}}}
		for col, field := range mapping {
			c, err := strconv.Atoi(col)
			if err != nil || c < 0 || c >= len(r) || field == "" {
				continue
			}
			v := strings.TrimSpace(r[c])
			if v == "" {
				continue
			}
			switch field {
			case "protocols":
				for _, p := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ';' || r == '/' || r == '|' }) {
					if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
						ri.Obs.Protocols = append(ri.Obs.Protocols, p)
					}
				}
			case "ports":
				ri.Obs.Ports = append(ri.Obs.Ports, ParsePorts(v)...)
			case "criticality", "zone", "site", "area", "lifecycle", "end_of_support", "notes":
				ri.Extra[field] = v
			case "role":
				if role := NormalizeRole(v); role != "" {
					ri.Obs.Fields["role"] = role
				} else {
					errs = append(errs, RowError{Row: i + 1, Error: fmt.Sprintf("role %q is not one of the list: left out", v)})
				}
			case "ip":
				if ip := NormalizeIP(v); ip != "" {
					ri.Obs.Fields["ip"] = ip
				} else {
					errs = append(errs, RowError{Row: i + 1, Error: fmt.Sprintf("%q is not an IP address: left out", v)})
				}
			case "mac":
				if m := NormalizeMAC(v); m != "" {
					ri.Obs.Fields["mac"] = m
				} else {
					errs = append(errs, RowError{Row: i + 1, Error: fmt.Sprintf("%q is not a MAC address: left out", v)})
				}
			default:
				if isMergeField(field) {
					ri.Obs.Fields[field] = v
				}
			}
		}
		if ri.Obs.Fields["name"] == "" && ri.Obs.Fields["ip"] == "" && ri.Obs.Fields["mac"] == "" && ri.Obs.Fields["serial"] == "" &&
			ri.Obs.Fields["hostname"] == "" {
			errs = append(errs, RowError{Row: i + 1, Error: "no name, IP, MAC, hostname or serial number: skipped"})
			continue
		}
		out = append(out, ri)
	}
	return out, errs
}

// RowError is a row (1-based, after the header) the import could not take whole.
type RowError struct {
	Row   int    `json:"row"`
	Error string `json:"error"`
}

// ParseCriticality reads 1–5 or a word (alta, high, critica…).
func ParseCriticality(s string) (int, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if n, err := strconv.Atoi(s); err == nil && n >= 1 && n <= 5 {
		return n, true
	}
	switch s {
	case "very low", "molto bassa", "minima":
		return 1, true
	case "low", "bassa":
		return 2, true
	case "medium", "media", "normal", "normale":
		return 3, true
	case "high", "alta", "elevata":
		return 4, true
	case "critical", "critica", "very high", "molto alta", "massima":
		return 5, true
	}
	return 0, false
}

// ParseLifecycle reads a lifecycle state in Italian or English.
func ParseLifecycle(s string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "in_service", "in service", "in servizio", "active", "attivo", "operativo", "production", "in produzione":
		return InService, true
	case "spare", "ricambio", "scorta", "magazzino", "stock":
		return Spare, true
	case "decommissioned", "dismesso", "retired", "fuori servizio", "removed", "rimosso":
		return Decommissioned, true
	}
	return "", false
}

// ParseDate reads 2027-12-31, 31/12/2027 or 31.12.2027.
func ParseDate(s string) (string, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2006-01-02", "02/01/2006", "2/1/2006", "02.01.2006", "2006/01/02", "01/2006", "2006-01"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format("2006-01-02"), true
		}
	}
	if len(s) >= 10 {
		if t, err := time.Parse("2006-01-02", s[:10]); err == nil {
			return t.Format("2006-01-02"), true
		}
	}
	return "", false
}
