// Package tagsheet reads and writes the tag list of a gateway as a
// spreadsheet: CSV or Excel (.xlsx).
//
// The only import there was took the IEC 61131 declaration syntax,
// "Alias : DINT AT 40001;", pasted into a text box. That is what a TIA Portal
// or Codesys export looks like, and nothing else is: an engineer with a list of
// signals in Excel — which is where signal lists live — had to rewrite it by
// hand into a syntax the error messages then complained about.
//
// A sheet has one row per tag and a header row naming the columns. The header
// is matched loosely (case, accents, spaces and underscores do not matter) in
// Italian or English, so a sheet exported in one language imports in the
// other. Only alias, address and type are required. A column that is absent is
// left alone on an existing tag rather than reset to a default: a sheet with
// just three columns renames tags, it does not switch off their scaling.
//
// Problems are reported per row, as codes with the field they concern, so the
// web UI can say them in the user's language and point at the cell.
package tagsheet

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/ralph/industrial-edge-middleware/internal/csvsafe"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// MaxRows bounds one import. A gateway with more tags than this is not a
// gateway, and a file with more rows than this is a mistake.
const MaxRows = 20000

// Problem is one thing wrong with a row, or with the sheet when Line is 0.
type Problem struct {
	Line  int    `json:"line"`
	Field Field  `json:"field,omitempty"`
	Code  string `json:"code"`
	// Value is what the cell held, for the message; for a tag that cannot be
	// as the row says, why (Refusal).
	Value string `json:"value,omitempty"`
	// Min and Max are the limits the value broke.
	Min *float64 `json:"min,omitempty"`
	Max *float64 `json:"max,omitempty"`
}

// Refusal is the problem of a row whose tag was refused with err.
func Refusal(line int, err error) Problem {
	p := Problem{Line: line, Code: CodeInvalid, Value: err.Error()}
	if e := models.AsFieldError(err); e != nil {
		p.Field, p.Code, p.Min, p.Max = Field(e.Field), e.Code, e.Min, e.Max
	}
	return p
}

// Problem codes, with those of models.FieldError. The web UI has a sentence
// for each.
const (
	CodeRequired         = "required"
	CodeBadNumber        = "bad_number"
	CodeAmbiguousNumber  = "ambiguous_number"
	CodeBadBool          = "bad_bool"
	CodeBadChoice        = "bad_choice"
	CodeBadPairs         = "bad_pairs"
	CodeDuplicate        = "duplicate_address"
	CodeDuplicateName    = "duplicate_alias"
	CodeAmbiguousAddress = "ambiguous_address"
	// CodeInvalid is a tag that cannot be as the row says; Value says why.
	CodeInvalid        = "invalid"
	CodeUnknownColumn  = "unknown_column"
	CodeMissingColumn  = "missing_column"
	CodeNoRows         = "no_rows"
	CodeTooManyRows    = "too_many_rows"
	CodeUnreadableFile = "unreadable_file"
)

// Row is what a source says of one tag: a line of a sheet, or a point made by
// bulk engineering (internal/engineering).
type Row struct {
	Line int
	// Tag has the values, and Set the columns of it that were given; the
	// others are not the row's to say.
	Tag models.Tag
	Set map[Field]bool
}

// Give marks columns of Tag as given.
func (r *Row) Give(fields ...Field) {
	if r.Set == nil {
		r.Set = make(map[Field]bool, len(fields))
	}
	for _, f := range fields {
		r.Set[f] = true
	}
}

// Apply writes what the row says on a tag.
func (r *Row) Apply(t *models.Tag) error {
	names := make([]string, 0, len(r.Set))
	for f := range r.Set {
		names = append(names, string(f))
	}
	return models.CopyTagColumns(t, &r.Tag, names)
}

// Key identifies a tag within a gateway's sheet: its address, plus its JSON
// path when it has one. Several tags can read one MQTT topic — the fields of
// a decoded frame, the keys of a JSON message — so the address alone is not
// enough. A tag without a path is keyed by its address alone.
func Key(address, jsonPath string) string {
	jsonPath = strings.TrimSpace(jsonPath)
	if jsonPath == "" {
		return address
	}
	return address + "\x00" + jsonPath
}

// TagKey is Key for a tag.
func TagKey(t *models.Tag) string {
	if t.JsonPath == nil {
		return Key(t.Code, "")
	}
	return Key(t.Code, *t.JsonPath)
}

// Sheet is what a file contained.
type Sheet struct {
	Rows []Row
	// Problems holds sheet-level problems (Line 0) and row problems.
	Problems []Problem
	// Present lists the columns the sheet has.
	Present map[Field]bool

	lines map[string]int // by TagKey
}

// Add appends a row, and reports a second one about the same tag.
func (s *Sheet) Add(r Row) { //nolint:gocritic // hugeParam: it is kept
	if s.lines == nil {
		s.lines = map[string]int{}
	}
	if r.Set[FAddress] {
		key := TagKey(&r.Tag)
		if first, dup := s.lines[key]; dup {
			s.Problems = append(s.Problems, Problem{Line: r.Line, Field: FAddress, Code: CodeDuplicate, Value: strconv.Itoa(first)})
		} else {
			s.lines[key] = r.Line
		}
	}
	s.Rows = append(s.Rows, r)
}

// RowProblems returns the problems of one line.
func (s *Sheet) RowProblems(line int) []Problem {
	var out []Problem
	for _, p := range s.Problems {
		if p.Line == line {
			out = append(out, p)
		}
	}
	return out
}

// Blocking reports whether anything prevents the import. An unknown column is
// only a warning: it is ignored, and the user is told so.
func (s *Sheet) Blocking() bool {
	for _, p := range s.Problems {
		if p.Code != CodeUnknownColumn {
			return true
		}
	}
	return false
}

// table is the cells of a file, one record per line of the spreadsheet, blank
// ones kept, so that record i is line i+1.
type table struct {
	rows [][]string
	// raw is what the cells of a workbook hold, where rows is how they are
	// shown ("27.648"); nil for a CSV.
	raw [][]string
	// isNumber says that a cell of the workbook holds a number, not text.
	isNumber func(line, col int) bool
}

// Parse reads a CSV or XLSX file. The format is taken from the content, not
// the name: an .xlsx is a ZIP archive and starts with "PK".
func Parse(data []byte) *Sheet {
	var t *table
	var err error
	if isXLSX(data) {
		t, err = readXLSX(data)
	} else {
		t = &table{}
		t.rows, err = readCSV(data)
	}
	if err != nil {
		return &Sheet{Problems: []Problem{{Code: CodeUnreadableFile, Value: err.Error()}}}
	}
	return t.sheet()
}

func isXLSX(data []byte) bool { return bytes.HasPrefix(data, []byte("PK\x03\x04")) }

// ReadRecords reads the cells of a CSV (any of the usual separators) or XLSX
// file, one record per spreadsheet row, blank rows kept so that record i is
// line i+1. Other importers (internal/engineering) read their sheets with it.
func ReadRecords(data []byte) ([][]string, error) {
	if isXLSX(data) {
		t, err := readXLSX(data)
		if err != nil {
			return nil, err
		}
		return t.rows, nil
	}
	return readCSV(data)
}

// findHeader returns the index of the header row, or -1 for a sheet with
// nothing in it.
//
// It is the first row that names at least two columns this understands, within
// the first few. Sheets made by hand often have a title, a date or blank rows
// above the table. Failing that, the first non-blank row, so that its columns
// are reported as unknown or missing.
func findHeader(records [][]string) int {
	for i, r := range records {
		if i >= 10 {
			break
		}
		known := 0
		for _, c := range r {
			if col, _ := find(c); col != nil {
				known++
			}
		}
		if known >= 2 {
			return i
		}
	}
	for i, r := range records {
		if !blank(r) {
			return i
		}
	}
	return -1
}

func (t *table) sheet() *Sheet {
	s := &Sheet{Present: map[Field]bool{}}
	head := findHeader(t.rows)
	if head < 0 {
		s.Problems = append(s.Problems, Problem{Code: CodeNoRows})
		return s
	}
	cols, lang := s.mapColumns(t.rows[head])
	if !s.Present[FAlias] || !s.Present[FAddress] || !s.Present[FDataType] {
		return s
	}
	for i := head + 1; i < len(t.rows); i++ {
		if blank(t.rows[i]) {
			continue
		}
		line := i + 1 // 1-based, as a spreadsheet numbers its rows
		if len(s.Rows) >= MaxRows {
			s.Problems = append(s.Problems, Problem{Line: line, Code: CodeTooManyRows, Value: strconv.Itoa(MaxRows)})
			break
		}
		row := Row{Line: line}
		for j, c := range cols {
			if c == nil {
				continue
			}
			cell, l := t.cell(i, j, c, lang)
			set, code := c.read(cell, l, &row.Tag)
			switch {
			case code != "":
				s.Problems = append(s.Problems, Problem{Line: line, Field: c.field, Code: code, Value: cell})
			case cell == "" && (c.field == FAlias || c.field == FAddress || c.field == FDataType):
				s.Problems = append(s.Problems, Problem{Line: line, Field: c.field, Code: CodeRequired})
			case set:
				row.Give(c.field)
			}
		}
		s.Add(row)
	}
	if len(s.Rows) == 0 && !s.Blocking() {
		s.Problems = append(s.Problems, Problem{Code: CodeNoRows})
	}
	return s
}

// cell is a cell to read, and the language its numbers are written in.
func (t *table) cell(line, col int, c *column, lang string) (cell, numbers string) {
	if col < len(t.rows[line]) {
		cell = t.rows[line][col]
	}
	if c.kind.numeric() && line < len(t.raw) && col < len(t.raw[line]) && t.isNumber(line, col) {
		return t.raw[line][col], numbersExact
	}
	return csvsafe.Raw(strings.TrimSpace(cell)), lang
}

// mapColumns matches the header's titles to columns, noting unknown columns
// and missing required ones, and tells the language of the header, which is
// the one its numbers are written in ("" when the titles do not say).
func (s *Sheet) mapColumns(header []string) (cols []*column, lang string) {
	cols = make([]*column, len(header))
	it, en := 0, 0
	for i, title := range header {
		c, l := find(title)
		if c == nil {
			if strings.TrimSpace(title) != "" {
				s.Problems = append(s.Problems, Problem{Code: CodeUnknownColumn, Value: title})
			}
			continue
		}
		if s.Present[c.field] { // a second column with the same meaning
			s.Problems = append(s.Problems, Problem{Code: CodeUnknownColumn, Value: title})
			continue
		}
		cols[i] = c
		s.Present[c.field] = true
		switch l {
		case "it":
			it++
		case "en":
			en++
		}
	}
	for _, f := range []Field{FAlias, FAddress, FDataType} {
		if !s.Present[f] {
			s.Problems = append(s.Problems, Problem{Field: f, Code: CodeMissingColumn})
		}
	}
	switch {
	case it > en:
		lang = "it"
	case en > it:
		lang = "en"
	}
	return cols, lang
}

// find matches a title to its column, and tells the language it is written in,
// "" for a name that is of none.
func find(title string) (c *column, lang string) {
	k := key(title)
	if k == "" {
		return nil, ""
	}
	for i := range columns {
		c := &columns[i]
		it, en := key(c.it.name) == k, key(c.en.name) == k
		switch {
		case it && en:
			return c, ""
		case it:
			return c, "it"
		case en:
			return c, "en"
		case key(string(c.field)) == k:
			return c, ""
		}
		for _, n := range c.names {
			if key(n) == k {
				return c, ""
			}
		}
	}
	return nil, ""
}

// key folds a title for comparison: lower case, no accents, no spaces,
// underscores, dots or hyphens.
func key(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(strings.TrimSpace(s))) {
		if unicode.Is(unicode.Mn, r) || r == ' ' || r == '_' || r == '-' || r == '.' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func blank(r []string) bool {
	for _, c := range r {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

// readCSV reads a CSV whatever its separator. Excel in Italian writes ";",
// most other tools ",", and a copy from a table often gives tabs; the one that
// splits the header into the most columns wins.
func readCSV(data []byte) ([][]string, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")) // Excel's UTF-8 BOM
	firstLine := data
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		firstLine = data[:i]
	}
	sep := ','
	best := 0
	for _, c := range []rune{';', ',', '\t'} {
		if n := bytes.Count(firstLine, []byte(string(c))); n > best {
			best, sep = n, c
		}
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma = sep
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	var out [][]string
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("csv: %w", err)
		}
		// encoding/csv skips blank lines. Keep them as empty records, or every
		// row after one is reported on the wrong spreadsheet line.
		line, _ := r.FieldPos(0)
		for len(out) < line-1 {
			out = append(out, nil)
		}
		out = append(out, rec)
	}
	return out, nil
}
