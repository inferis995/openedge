package haystack

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ---- Zinc reader -------------------------------------------------------------

// ParseZinc reads one Zinc grid:
//
//	ver:"3.0" meta…
//	col1 colmeta…, col2, …
//	val, val, …
//
// Blank lines end the grid; a stream of several grids is not supported.
func ParseZinc(text string) (*Grid, error) {
	text = strings.TrimPrefix(text, "\xef\xbb\xbf")
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	i := 0
	for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
		i++
	}
	if i >= len(lines) {
		return nil, fmt.Errorf("zinc: empty document")
	}
	g := &Grid{Meta: Dict{}}
	hdr := &zscan{s: lines[i], line: i + 1}
	if err := hdr.header(g); err != nil {
		return nil, err
	}
	i++
	if i >= len(lines) || strings.TrimSpace(lines[i]) == "" {
		return nil, fmt.Errorf("zinc: line %d: the grid has no column line", i+1)
	}
	cols := &zscan{s: lines[i], line: i + 1}
	if err := cols.columns(g); err != nil {
		return nil, err
	}
	for i++; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "" {
			// A blank line ends the grid; anything after it is a second grid.
			for j := i + 1; j < len(lines); j++ {
				if strings.TrimSpace(lines[j]) != "" {
					return nil, &ErrUnsupported{What: "a stream of several grids", Where: fmt.Sprintf("line %d", j+1)}
				}
			}
			break
		}
		r := &zscan{s: lines[i], line: i + 1}
		row, err := r.row(g.Cols)
		if err != nil {
			return nil, err
		}
		g.Rows = append(g.Rows, row)
	}
	return g, nil
}

type zscan struct {
	s    string
	pos  int
	line int
}

func (z *zscan) errf(format string, a ...interface{}) error {
	return fmt.Errorf("zinc: line %d, column %d: %s", z.line, z.pos+1, fmt.Sprintf(format, a...))
}

func (z *zscan) where() string { return fmt.Sprintf("line %d, column %d", z.line, z.pos+1) }

func (z *zscan) eof() bool { return z.pos >= len(z.s) }

func (z *zscan) peek() byte {
	if z.eof() {
		return 0
	}
	return z.s[z.pos]
}

func (z *zscan) spaces() {
	for !z.eof() && (z.s[z.pos] == ' ' || z.s[z.pos] == '\t') {
		z.pos++
	}
}

func (z *zscan) ident() string {
	start := z.pos
	for !z.eof() && (isAlnum(z.s[z.pos]) || z.s[z.pos] == '_') {
		z.pos++
	}
	return z.s[start:z.pos]
}

func (z *zscan) header(g *Grid) error {
	z.spaces()
	if !strings.HasPrefix(z.s[z.pos:], "ver:") {
		return z.errf(`a grid starts with ver:"3.0"`)
	}
	z.pos += 4
	v, err := z.value()
	if err != nil {
		return err
	}
	ver, ok := v.(string)
	if !ok || (ver != "3.0" && ver != "2.0") {
		return z.errf(`unknown version %v (expected "3.0")`, v)
	}
	g.Meta["ver"] = ver
	return z.meta(g.Meta, false)
}

// meta reads "name" and "name:value" pairs separated by spaces, until the
// end of the line (or a comma, for a column's metadata).
func (z *zscan) meta(d Dict, stopAtComma bool) error {
	for {
		z.spaces()
		if z.eof() || (stopAtComma && z.peek() == ',') {
			return nil
		}
		name := z.ident()
		if !ValidName(name) {
			return z.errf("expected a tag name")
		}
		if z.peek() == ':' {
			z.pos++
			v, err := z.value()
			if err != nil {
				return err
			}
			d[name] = v
		} else {
			d[name] = Marker{}
		}
	}
}

func (z *zscan) columns(g *Grid) error {
	seen := map[string]bool{}
	for {
		z.spaces()
		name := z.ident()
		if !ValidName(name) {
			return z.errf("expected a column name")
		}
		if seen[name] {
			return z.errf("column %q twice", name)
		}
		seen[name] = true
		col := Col{Name: name, Meta: Dict{}}
		if err := z.meta(col.Meta, true); err != nil {
			return err
		}
		g.Cols = append(g.Cols, col)
		z.spaces()
		if z.eof() {
			return nil
		}
		if z.peek() != ',' {
			return z.errf("expected a comma between columns")
		}
		z.pos++
	}
}

func (z *zscan) row(cols []Col) (Dict, error) {
	row := Dict{}
	for i := range cols {
		z.spaces()
		if !z.eof() && z.peek() != ',' {
			v, err := z.value()
			if err != nil {
				return nil, err
			}
			if v != nil {
				row[cols[i].Name] = v
			}
			z.spaces()
		}
		if i < len(cols)-1 {
			if z.eof() {
				break // a short row: the remaining cells are null
			}
			if z.peek() != ',' {
				return nil, z.errf("expected a comma")
			}
			z.pos++
		}
	}
	z.spaces()
	if !z.eof() {
		return nil, z.errf("more cells than columns")
	}
	return row, nil
}

// value reads one scalar.
func (z *zscan) value() (Value, error) {
	z.spaces()
	if z.eof() {
		return nil, z.errf("expected a value")
	}
	c := z.peek()
	switch {
	case c == '"':
		return z.str()
	case c == '@':
		return z.ref()
	case c == '`':
		return z.uri()
	case c == '-' || (c >= '0' && c <= '9'):
		return z.number()
	case c == '[' || c == '{' || c == '<':
		return nil, &ErrUnsupported{What: "a list, dict or nested grid", Where: z.where()}
	case c == '^':
		return nil, &ErrUnsupported{What: "a symbol", Where: z.where()}
	}
	return z.word()
}

// word reads a value written as a word: M, N, T, F, INF, NaN.
func (z *zscan) word() (Value, error) {
	c := z.peek()
	word := z.ident()
	switch word {
	case "M":
		return Marker{}, nil
	case "N":
		return nil, nil
	case "T":
		return true, nil
	case "F":
		return false, nil
	case "INF":
		return Number{Val: math.Inf(1)}, nil
	case "NaN":
		return Number{Val: math.NaN()}, nil
	case "R", "NA":
		return nil, &ErrUnsupported{What: "the value " + word, Where: z.where()}
	case "":
		return nil, z.errf("unexpected %q", string(c))
	}
	if z.peek() == '(' {
		return nil, &ErrUnsupported{What: word + "(…) values", Where: z.where()}
	}
	return nil, z.errf("unknown value %q", word)
}

func (z *zscan) str() (string, error) {
	z.pos++ // opening quote
	var b strings.Builder
	for {
		if z.eof() {
			return "", z.errf("unterminated string")
		}
		c := z.s[z.pos]
		switch c {
		case '"':
			z.pos++
			return b.String(), nil
		case '\\':
			z.pos++
			if z.eof() {
				return "", z.errf("unterminated string")
			}
			e := z.s[z.pos]
			z.pos++
			switch e {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			case 'b':
				b.WriteByte('\b')
			case 'f':
				b.WriteByte('\f')
			case '"', '\\', '$', '`', '/':
				b.WriteByte(e)
			case 'u':
				if z.pos+4 > len(z.s) {
					return "", z.errf("bad unicode escape")
				}
				n, err := strconv.ParseUint(z.s[z.pos:z.pos+4], 16, 32)
				if err != nil {
					return "", z.errf("bad unicode escape")
				}
				b.WriteRune(rune(n))
				z.pos += 4
			default:
				return "", z.errf("bad escape \\%c", e)
			}
		default:
			r, size := utf8.DecodeRuneInString(z.s[z.pos:])
			b.WriteRune(r)
			z.pos += size
		}
	}
}

func (z *zscan) ref() (Value, error) {
	z.pos++ // @
	start := z.pos
	for !z.eof() && refChar(z.s[z.pos]) {
		z.pos++
	}
	if z.pos == start {
		return nil, z.errf("empty ref")
	}
	r := Ref{ID: z.s[start:z.pos]}
	// An optional display name: @id "Name".
	save := z.pos
	z.spaces()
	if z.peek() == '"' {
		dis, err := z.str()
		if err != nil {
			return nil, err
		}
		r.Dis = dis
	} else {
		z.pos = save
	}
	return r, nil
}

func (z *zscan) uri() (Value, error) {
	z.pos++
	var b strings.Builder
	for {
		if z.eof() {
			return nil, z.errf("unterminated uri")
		}
		c := z.s[z.pos]
		z.pos++
		switch c {
		case '`':
			return Uri(b.String()), nil
		case '\\':
			if z.eof() {
				return nil, z.errf("unterminated uri")
			}
			b.WriteByte(z.s[z.pos])
			z.pos++
		default:
			b.WriteByte(c)
		}
	}
}

func (z *zscan) number() (Value, error) {
	start := z.pos
	if z.peek() == '-' {
		z.pos++
		if strings.HasPrefix(z.s[z.pos:], "INF") {
			z.pos += 3
			return Number{Val: math.Inf(-1)}, nil
		}
	}
	n := z.digits()
	// A date (2024-01-31) or a time (12:30) starts like a number.
	if !z.eof() && ((n == 4 && z.peek() == '-') || (n == 2 && z.peek() == ':')) {
		return nil, &ErrUnsupported{What: "dates and times", Where: z.where()}
	}
	if z.peek() == '.' && z.pos+1 < len(z.s) && isDigit(z.s[z.pos+1]) {
		z.pos++
		z.digits()
	}
	z.exponent()
	f, err := strconv.ParseFloat(strings.ReplaceAll(z.s[start:z.pos], "_", ""), 64)
	if err != nil {
		return nil, z.errf("bad number %q", z.s[start:z.pos])
	}
	unitStart := z.pos
	for !z.eof() {
		r, size := utf8.DecodeRuneInString(z.s[z.pos:])
		if !unitRune(r) {
			break
		}
		z.pos += size
	}
	return Number{Val: f, Unit: z.s[unitStart:z.pos]}, nil
}

// digits skips digits (and _ separators) and says how many characters.
func (z *zscan) digits() int {
	start := z.pos
	for !z.eof() && (isDigit(z.s[z.pos]) || z.s[z.pos] == '_') {
		z.pos++
	}
	return z.pos - start
}

// exponent skips an exponent (e-3, E+10) if there is one.
func (z *zscan) exponent() {
	if c := z.peek(); c != 'e' && c != 'E' {
		return
	}
	nx := z.pos + 1
	if nx < len(z.s) && (z.s[nx] == '+' || z.s[nx] == '-') {
		nx++
	}
	if nx < len(z.s) && isDigit(z.s[nx]) {
		z.pos = nx
		for !z.eof() && isDigit(z.s[z.pos]) {
			z.pos++
		}
	}
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func unitRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_' || r == '$' || r == '%' || r == '/' || r > 127
}

// ---- Zinc writer -------------------------------------------------------------

// WriteZinc writes a grid as Zinc.
func WriteZinc(g *Grid) (string, error) {
	var b strings.Builder
	b.WriteString(`ver:"3.0"`)
	if err := writeMeta(&b, g.Meta, "ver"); err != nil {
		return "", err
	}
	b.WriteByte('\n')
	if len(g.Cols) == 0 {
		b.WriteString("empty\n")
		return b.String(), nil
	}
	for i, c := range g.Cols {
		if i > 0 {
			b.WriteByte(',')
		}
		if !ValidName(c.Name) {
			return "", fmt.Errorf("zinc: invalid column name %q", c.Name)
		}
		b.WriteString(c.Name)
		if err := writeMeta(&b, c.Meta, ""); err != nil {
			return "", err
		}
	}
	b.WriteByte('\n')
	for _, r := range g.Rows {
		for i, c := range g.Cols {
			if i > 0 {
				b.WriteByte(',')
			}
			v, ok := r[c.Name]
			if !ok || v == nil {
				continue
			}
			s, err := zincValue(v)
			if err != nil {
				return "", err
			}
			b.WriteString(s)
		}
		b.WriteByte('\n')
	}
	return b.String(), nil
}

func writeMeta(b *strings.Builder, d Dict, skip string) error {
	for _, k := range d.Names() {
		if k == skip || d[k] == nil {
			continue
		}
		if !ValidName(k) {
			return fmt.Errorf("zinc: invalid tag name %q", k)
		}
		b.WriteByte(' ')
		b.WriteString(k)
		if _, isMarker := d[k].(Marker); isMarker {
			continue
		}
		s, err := zincValue(d[k])
		if err != nil {
			return err
		}
		b.WriteByte(':')
		b.WriteString(s)
	}
	return nil
}

func zincValue(v Value) (string, error) {
	switch x := v.(type) {
	case nil:
		return "N", nil
	case Marker:
		return "M", nil
	case bool:
		if x {
			return "T", nil
		}
		return "F", nil
	case string:
		return zincStr(x), nil
	case Number:
		s := formatNumber(x.Val)
		if x.Unit != "" && !math.IsInf(x.Val, 0) && !math.IsNaN(x.Val) {
			for _, r := range x.Unit {
				if !unitRune(r) {
					return "", fmt.Errorf("zinc: unit %q cannot be written", x.Unit)
				}
			}
			s += x.Unit
		}
		return s, nil
	case Ref:
		if !ValidRefID(x.ID) {
			return "", fmt.Errorf("zinc: invalid ref id %q", x.ID)
		}
		if x.Dis != "" {
			return "@" + x.ID + " " + zincStr(x.Dis), nil
		}
		return "@" + x.ID, nil
	case Uri:
		return "`" + strings.ReplaceAll(strings.ReplaceAll(string(x), `\`, `\\`), "`", "\\`") + "`", nil
	case float64:
		return zincValue(Number{Val: x})
	case int:
		return zincValue(Number{Val: float64(x)})
	}
	return "", fmt.Errorf("zinc: cannot write a %T", v)
}

func zincStr(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '$':
			b.WriteString(`\$`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
