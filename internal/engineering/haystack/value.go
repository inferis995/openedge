// Package haystack reads and writes the subset of Project Haystack 4 that
// bulk engineering needs: grids of dicts whose values are markers, strings,
// numbers with a unit, refs, booleans, URIs and null, in the two encodings a
// building tool exchanges them in, Zinc (text) and Hayson (JSON). It also
// evaluates simple filters ("equip and ahu", "point and siteRef==@s.1").
//
// Anything outside that subset — dates, times, coordinates, lists, dicts and
// grids nested in a cell, XStr, NA, Remove — is refused with an error that
// names it and says where it is, rather than being read as something it is
// not. docs/modules/ENGINEERING.md lists what is supported.
package haystack

import (
	"fmt"
	"math"
	"sort"
	"strconv"
)

// Value is one cell: Marker, string, Number, Ref, bool, Uri, or nil (null).
type Value interface{}

// Marker is the marker value: the tag is present.
type Marker struct{}

// Number is a number with an optional unit ("°C", "%", "kW").
type Number struct {
	Val  float64
	Unit string
}

// Ref is a reference to an entity, with an optional display name.
type Ref struct {
	ID  string
	Dis string
}

// Uri is a URI value.
type Uri string //nolint:revive // the Haystack type name

// Dict is a set of name/value pairs: an entity, or a grid's metadata.
type Dict map[string]Value

// Has reports whether the dict carries a non-null tag.
func (d Dict) Has(name string) bool {
	v, ok := d[name]
	return ok && v != nil
}

// Str is the tag as a string ("" for a missing or non-string tag).
func (d Dict) Str(name string) string {
	if s, ok := d[name].(string); ok {
		return s
	}
	return ""
}

// Names lists the dict's tag names, sorted.
func (d Dict) Names() []string {
	out := make([]string, 0, len(d))
	for k := range d {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Col is a grid column.
type Col struct {
	Name string
	Meta Dict
}

// Grid is a table of dicts.
type Grid struct {
	Meta Dict
	Cols []Col
	Rows []Dict
}

// NewGrid makes a grid of rows, with the union of their tag names as columns
// (id and dis first, then alphabetical: the order a person reads them in).
func NewGrid(meta Dict, rows []Dict) *Grid {
	seen := map[string]bool{}
	var names []string
	for _, r := range rows {
		for k, v := range r {
			if v != nil && !seen[k] {
				seen[k] = true
				names = append(names, k)
			}
		}
	}
	sort.Slice(names, func(i, j int) bool {
		ri, rj := colRank(names[i]), colRank(names[j])
		if ri != rj {
			return ri < rj
		}
		return names[i] < names[j]
	})
	g := &Grid{Meta: meta, Rows: rows}
	if g.Meta == nil {
		g.Meta = Dict{}
	}
	for _, n := range names {
		g.Cols = append(g.Cols, Col{Name: n})
	}
	return g
}

func colRank(n string) int {
	switch n {
	case "id":
		return 0
	case "dis":
		return 1
	}
	return 2
}

// ValidName reports whether s is a Haystack tag name: a lower-case ASCII
// letter, then letters, digits and underscores.
func ValidName(s string) bool {
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !isAlnum(c) && c != '_' {
			return false
		}
	}
	return true
}

func isAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// ValidRefID reports whether s can be written as a ref: letters, digits and
// the characters "_:-.~".
func ValidRefID(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !refChar(s[i]) {
			return false
		}
	}
	return true
}

func refChar(c byte) bool {
	return isAlnum(c) || c == '_' || c == ':' || c == '-' || c == '.' || c == '~'
}

// formatNumber writes a number the way both encodings do.
func formatNumber(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "INF"
	case math.IsInf(f, -1):
		return "-INF"
	case math.IsNaN(f):
		return "NaN"
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// Equal compares two values.
func Equal(a, b Value) bool {
	switch x := a.(type) {
	case Ref:
		y, ok := b.(Ref)
		return ok && x.ID == y.ID
	case Number:
		y, ok := b.(Number)
		return ok && (x.Val == y.Val || (math.IsNaN(x.Val) && math.IsNaN(y.Val))) && x.Unit == y.Unit
	}
	return a == b
}

// ErrUnsupported is a value outside the subset.
type ErrUnsupported struct {
	What  string
	Where string
}

func (e *ErrUnsupported) Error() string {
	return fmt.Sprintf("haystack: %s is not supported (%s)", e.What, e.Where)
}
