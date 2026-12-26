package knx

import (
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// ETSAddress is a group address as an ETS project exports it.
type ETSAddress struct {
	Address     GroupAddress `json:"-"`
	GA          string       `json:"address"`
	Name        string       `json:"name"`
	Path        string       `json:"path"` // main and middle group names, "Floor 1 / Lights"
	Description string       `json:"description,omitempty"`
	DPT         string       `json:"dpt,omitempty"` // "9.001"; empty when ETS has none or it is not supported
	RawDPT      string       `json:"raw_dpt,omitempty"`
	DataType    string       `json:"data_type,omitempty"`
	Unit        string       `json:"unit,omitempty"`
}

// ParseETSExport reads ETS's "Export group addresses" file: the XML export
// or a CSV one (3/1 or 1/1 format, comma, semicolon or tab separated,
// UTF-8, UTF-16 or Latin-1).
func ParseETSExport(raw []byte) ([]ETSAddress, error) {
	text := decodeText(raw)
	if strings.HasPrefix(strings.TrimSpace(text), "<") {
		return parseETSXML(text)
	}
	return parseETSCSV(text)
}

func decodeText(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}):
		return string(b[3:])
	case bytes.HasPrefix(b, []byte{0xFF, 0xFE}), bytes.HasPrefix(b, []byte{0xFE, 0xFF}):
		big := b[0] == 0xFE
		u := make([]uint16, 0, len(b)/2)
		for i := 2; i+1 < len(b); i += 2 {
			if big {
				u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
			} else {
				u = append(u, uint16(b[i+1])<<8|uint16(b[i]))
			}
		}
		return string(utf16.Decode(u))
	}
	if utf8.Valid(b) {
		return string(b)
	}
	r := make([]rune, len(b)) // Latin-1
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

func etsEntry(ga, name, path, desc, dpt string) (ETSAddress, bool) {
	ga = strings.TrimSpace(ga)
	if ga == "" || strings.Contains(ga, "-") {
		return ETSAddress{}, false // a main or middle group, "1/-/-"
	}
	g, err := ParseGroupAddress(ga)
	if err != nil {
		return ETSAddress{}, false
	}
	e := ETSAddress{Address: g, GA: g.String(), Name: strings.TrimSpace(name), Path: path,
		Description: strings.TrimSpace(desc), RawDPT: strings.TrimSpace(dpt)}
	if e.Name == "" {
		e.Name = e.GA
	}
	// ETS may list several types ("DPST-1-1,DPST-1-8"): the first.
	first, _, _ := strings.Cut(e.RawDPT, ",")
	if d, err := ParseDPT(first); err == nil {
		e.DPT, e.DataType, e.Unit = d.String(), d.DataType(), d.Unit()
	}
	return e, true
}

func parseETSCSV(text string) ([]ETSAddress, error) {
	first, _, _ := strings.Cut(text, "\n")
	sep := ','
	switch {
	case strings.Count(first, "\t") > strings.Count(first, string(sep)):
		sep = '\t'
	case strings.Count(first, ";") > strings.Count(first, string(sep)):
		sep = ';'
	}
	r := csv.NewReader(strings.NewReader(text))
	r.Comma, r.FieldsPerRecord, r.LazyQuotes = sep, -1, true
	rows, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("ETS export: %w", err)
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("ETS export: empty file")
	}
	col := map[string]int{}
	header := false
	for i, h := range rows[0] {
		k := strings.ToLower(strings.TrimSpace(h))
		col[k] = i
		if k == "address" || k == "indirizzo" {
			header = true
		}
	}
	get := func(row []string, keys ...string) string {
		for _, k := range keys {
			if i, ok := col[k]; ok && i < len(row) {
				return row[i]
			}
		}
		return ""
	}
	if !header {
		// The 3/1 format: main, middle, sub, address, central, unfiltered,
		// description, type.
		return csvByLevel(rows, 3), nil
	}
	if named := []string{"group name", "name", "nome", "nome gruppo"}; get(rows[0], named...) == "" {
		at, ok := col["address"]
		if !ok {
			at = col["indirizzo"]
		}
		return csvByLevel(rows[1:], at), nil
	}
	var out []ETSAddress
	var mainName, midName string
	for _, row := range rows[1:] {
		ga := get(row, "address", "indirizzo")
		name := get(row, "group name", "name", "nome", "nome gruppo")
		switch {
		case strings.HasSuffix(strings.TrimSpace(ga), "/-/-"):
			mainName, midName = strings.TrimSpace(name), ""
			continue
		case strings.HasSuffix(strings.TrimSpace(ga), "/-"):
			midName = strings.TrimSpace(name)
			continue
		}
		e, ok := etsEntry(ga, name, joinPath(mainName, midName), get(row, "description", "descrizione"),
			get(row, "datapointtype", "datapoint type", "dpt", "tipo di punto dati"))
		if ok {
			out = append(out, e)
		}
	}
	return out, nil
}

// csvByLevel reads the exports with one column of names for each level of the
// groups, whatever its header calls them: main, middle and sub group before the
// address, which is at a position, and after it central, unfiltered,
// description and type. A group has a row of its own, or its name is repeated
// in those of its addresses.
func csvByLevel(rows [][]string, address int) []ETSAddress {
	if address == 0 {
		return nil
	}
	var out []ETSAddress
	path := make([]string, address-1)
	for _, row := range rows {
		at := func(i int) string {
			if i < len(row) {
				return strings.TrimSpace(row[i])
			}
			return ""
		}
		for level := range path {
			if at(level) != "" {
				path[level] = at(level)
				clear(path[level+1:])
			}
		}
		if e, ok := etsEntry(at(address), at(address-1), joinPath(path...), at(address+3), at(address+4)); ok {
			out = append(out, e)
		}
	}
	return out
}

func joinPath(parts ...string) string {
	var keep []string
	for _, p := range parts {
		if p != "" {
			keep = append(keep, p)
		}
	}
	return strings.Join(keep, " / ")
}

type etsRange struct {
	Name      string       `xml:"Name,attr"`
	Ranges    []etsRange   `xml:"GroupRange"`
	Addresses []etsXMLAddr `xml:"GroupAddress"`
}

type etsXMLAddr struct {
	Name        string `xml:"Name,attr"`
	Address     string `xml:"Address,attr"`
	Description string `xml:"Description,attr"`
	DPTs        string `xml:"DPTs,attr"`
}

func parseETSXML(text string) ([]ETSAddress, error) {
	var root struct {
		Ranges    []etsRange   `xml:"GroupRange"`
		Addresses []etsXMLAddr `xml:"GroupAddress"`
	}
	dec := xml.NewDecoder(strings.NewReader(text))
	// The text is already decoded: whatever the declaration says.
	dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	if err := dec.Decode(&root); err != nil {
		return nil, fmt.Errorf("ETS export: %w", err)
	}
	var out []ETSAddress
	var walk func(r *etsRange, path []string)
	add := func(a etsXMLAddr, path []string) {
		if e, ok := etsEntry(a.Address, a.Name, joinPath(path...), a.Description, a.DPTs); ok {
			out = append(out, e)
		}
	}
	walk = func(r *etsRange, path []string) {
		path = append(append([]string(nil), path...), r.Name)
		for _, a := range r.Addresses {
			add(a, path)
		}
		for i := range r.Ranges {
			walk(&r.Ranges[i], path)
		}
	}
	for _, a := range root.Addresses {
		add(a, nil)
	}
	for i := range root.Ranges {
		walk(&root.Ranges[i], nil)
	}
	return out, nil
}
