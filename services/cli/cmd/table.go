package cmd

import (
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

// table prints rows in columns as wide as their widest cell. Width is counted
// in characters, and colours have none: text/tabwriter counts both, and a red
// "bad" or a "°C" pushes the rest of the line aside.
type table struct {
	head  []string
	right []bool
	rows  [][]string
}

// newTable names the columns; those that begin with ">" are aligned right.
func newTable(head ...string) *table {
	t := &table{right: make([]bool, len(head))}
	for i, h := range head {
		name := strings.TrimPrefix(h, ">")
		t.right[i] = name != h
		t.head = append(t.head, name)
	}
	return t
}

func (t *table) row(cells ...string) { t.rows = append(t.rows, cells) }

var colours = regexp.MustCompile("\033\\[[0-9;]*m")

func textWidth(s string) int { return utf8.RuneCountInString(colours.ReplaceAllString(s, "")) }

// write prints the table, every line after the indent.
func (t *table) write(w io.Writer, indent string) {
	width := make([]int, len(t.head))
	for _, cells := range append([][]string{t.head}, t.rows...) {
		for i, c := range cells {
			width[i] = max(width[i], textWidth(c))
		}
	}
	line := func(cells []string) string {
		var b strings.Builder
		for i, c := range cells {
			pad := strings.Repeat(" ", width[i]-textWidth(c))
			if i > 0 {
				b.WriteString("  ")
			}
			if t.right[i] {
				c, pad = pad+c, ""
			}
			b.WriteString(c + pad)
		}
		return strings.TrimRight(b.String(), " ")
	}
	if head := line(t.head); head != "" {
		_, _ = fmt.Fprintln(w, indent+ColorBold+head+ColorReset)
	}
	for _, r := range t.rows {
		_, _ = fmt.Fprintln(w, indent+line(r))
	}
}
