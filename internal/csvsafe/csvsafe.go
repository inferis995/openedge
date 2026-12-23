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

// Cell returns s, with a leading apostrophe when a spreadsheet would read it
// as a formula. A number stays a number, with either decimal separator.
func Cell(s string) string {
	if s == "" || !strings.ContainsRune("=+-@\t\r\n", rune(s[0])) {
		return s
	}
	if _, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", "."), 64); err == nil {
		return s
	}
	return "'" + s
}

// Raw undoes Cell: what an importer reads back from a file it wrote.
func Raw(s string) string {
	if len(s) > 1 && s[0] == '\'' && Cell(s[1:]) == s {
		return s[1:]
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
