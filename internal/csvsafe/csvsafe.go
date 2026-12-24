// Package csvsafe writes text cells that a spreadsheet shows and never runs.
// Names, notes and values in an export come from people and from devices: a
// cell that begins like a formula would be evaluated by whoever opens the file.
package csvsafe

import (
	"encoding/csv"
	"io"
	"strconv"
	"strings"
)

// Cell returns s, with an apostrophe where a spreadsheet would read a formula:
// at the start, and after a character that separates cells, because a file
// opened with another separator than its own (a comma file where the system
// uses the semicolon) is cut there. A number stays a number, with either
// decimal separator.
func Cell(s string) string {
	if !strings.ContainsAny(s, "=+-@\t\r\n") || isNumber(s) {
		return s
	}
	var b strings.Builder
	if strings.ContainsRune("\t\r\n", rune(s[0])) {
		b.WriteByte('\'')
	}
	start := 0
	for i := 0; i <= len(s); i++ {
		if i < len(s) && !isSeparator(s[i]) {
			continue
		}
		part := s[start:i]
		first := part
		if start > 0 {
			// The quotes of the value are doubled in the file: two of them
			// at the start of a cell are an empty text, and what follows
			// counts as its beginning.
			first = strings.TrimLeft(part, `"`)
		}
		if first != "" && strings.ContainsRune("=+-@", rune(first[0])) && !isNumber(part) {
			b.WriteByte('\'')
		}
		b.WriteString(part)
		if i < len(s) {
			b.WriteByte(s[i])
		}
		start = i + 1
	}
	return b.String()
}

func isSeparator(c byte) bool { return strings.IndexByte(";,\t\r\n", c) >= 0 }

func isNumber(s string) bool {
	_, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", "."), 64)
	return err == nil
}

// Raw undoes Cell: what an importer reads back from a file it wrote.
func Raw(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\'' && (i == 0 || isSeparator(s[i-1])) {
			continue
		}
		b.WriteByte(s[i])
	}
	if raw := b.String(); raw != s && Cell(raw) == s {
		return raw
	}
	return s
}

// Row returns a copy of the record with every cell made safe.
func Row(rec []string) []string {
	out := make([]string, len(rec))
	for i, s := range rec {
		out[i] = Cell(s)
	}
	return out
}

// Writer is a csv.Writer whose cells are all safe.
type Writer struct{ *csv.Writer }

// NewWriter returns a Writer to w.
func NewWriter(w io.Writer) *Writer { return &Writer{csv.NewWriter(w)} }

// Write writes one record.
func (w *Writer) Write(rec []string) error { return w.Writer.Write(Row(rec)) }

// WriteAll writes the records and flushes.
func (w *Writer) WriteAll(recs [][]string) error {
	for _, r := range recs {
		if err := w.Write(r); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}
