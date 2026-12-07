package enip

import (
	"encoding/binary"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// PointRef is what a tag reads. Two kinds:
//
//	Motor_Speed                    a controller-scope Logix tag
//	Program:Main.Counter           a program-scope one
//	Recipe.Steps[3].Temperature    a member of a structure (UDT), an array element
//	Matrix[1,2]                    an element of a two-dimensional array
//	Status.5                       bit 5 of an integer tag (a BOOL)
//	Line_Name:STRING               the CIP type, when the tag's own data type
//	                               does not say it (SINT, UINT, LREAL, …)
//	@1/1/7:SHORT_STRING            a generic CIP attribute (class/instance/attribute,
//	                               decimal or 0x hex), Get/Set_Attribute_Single:
//	                               any EtherNet/IP device, not only a Logix
type PointRef struct {
	Symbol   string    // the symbolic path without the bit: "Program:Main.Counter"
	Segments []Segment // the symbolic path, parsed
	Bit      int       // -1, or the bit of an integer
	Type     Type      // 0 when the code does not name one

	Generic                    bool
	Class, Instance, Attribute uint32
}

// Segment is a name and its array indexes.
type Segment struct {
	Name    string
	Indexes []uint32
}

var (
	nameRE    = regexp.MustCompile(`^(Program:)?[A-Za-z_][A-Za-z0-9_]*$`)
	segmentRE = regexp.MustCompile(`^([A-Za-z_:][A-Za-z0-9_:]*)(?:\[([0-9 ,]+)\])?$`)
	genericRE = regexp.MustCompile(`^@\s*(0x[0-9a-fA-F]+|[0-9]+)\s*/\s*(0x[0-9a-fA-F]+|[0-9]+)\s*/\s*(0x[0-9a-fA-F]+|[0-9]+)$`)
)

func parseNumber(s string) (uint32, error) {
	v, err := strconv.ParseUint(strings.TrimSpace(s), 0, 32)
	return uint32(v), err
}

// ParsePointRef reads a tag code.
func ParsePointRef(code string) (PointRef, error) {
	c := strings.TrimSpace(code)
	r := PointRef{Bit: -1}
	if i := strings.LastIndexByte(c, ':'); i >= 0 {
		if t, ok := TypeByName(strings.ToUpper(strings.TrimSpace(c[i+1:]))); ok {
			r.Type = t
			c = strings.TrimSpace(c[:i])
		}
	}
	var err error
	switch {
	case c == "":
		err = fmt.Errorf("empty")
	case strings.HasPrefix(c, "@"):
		err = r.parseGeneric(c)
	default:
		err = r.parseSymbol(c)
	}
	if err != nil {
		return r, fmt.Errorf("tag code %q: %w", code, err)
	}
	return r, nil
}

func (r *PointRef) parseGeneric(c string) error {
	m := genericRE.FindStringSubmatch(c)
	if m == nil {
		return fmt.Errorf("a CIP attribute is @class/instance/attribute, e.g. @1/1/7")
	}
	var err error
	r.Generic = true
	if r.Class, err = parseNumber(m[1]); err == nil {
		if r.Instance, err = parseNumber(m[2]); err == nil {
			r.Attribute, err = parseNumber(m[3])
		}
	}
	if err != nil || r.Class == 0 || r.Class > 0xFFFF || r.Attribute > 0xFFFF {
		return fmt.Errorf("class 1-65535, attribute 0-65535")
	}
	return nil
}

func (r *PointRef) parseSymbol(c string) error {
	parts, err := splitSymbol(c)
	if err != nil {
		return err
	}
	// A last part that is a number is a bit of the integer before it.
	if n := len(parts); n > 1 && isDigits(parts[n-1]) {
		b, _ := strconv.Atoi(parts[n-1])
		if b > 63 {
			return fmt.Errorf("bit %d: 0-63", b)
		}
		r.Bit = b
		parts = parts[:n-1]
	}
	for i, p := range parts {
		s, perr := parseSegment(p, i == 0)
		if perr != nil {
			return perr
		}
		r.Segments = append(r.Segments, s)
	}
	r.Symbol = joinSegments(r.Segments)
	if r.Bit >= 0 && r.Type == 0 {
		r.Type = TypeBOOL
	}
	return nil
}

// parseSegment reads "Name" or "Name[1,2]"; only the first may be
// "Program:X".
func parseSegment(p string, first bool) (Segment, error) {
	m := segmentRE.FindStringSubmatch(p)
	if len(m) < 3 || !nameRE.MatchString(m[1]) || (!first && strings.HasPrefix(m[1], "Program:")) {
		return Segment{}, fmt.Errorf("%q is not a tag or member name", p)
	}
	s := Segment{Name: m[1]}
	if m[2] == "" {
		return s, nil
	}
	for _, ix := range strings.Split(m[2], ",") {
		v, err := parseNumber(ix)
		if err != nil {
			return s, fmt.Errorf("index %q", ix)
		}
		s.Indexes = append(s.Indexes, v)
	}
	if len(s.Indexes) > 3 {
		return s, fmt.Errorf("at most three dimensions")
	}
	return s, nil
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// splitSymbol splits at the dots outside brackets, keeping "Program:X" as
// one part.
func splitSymbol(s string) ([]string, error) {
	var out []string
	depth, start := 0, 0
	for i, c := range s {
		switch c {
		case '[':
			depth++
		case ']':
			depth--
			if depth < 0 {
				return nil, fmt.Errorf("unbalanced ]")
			}
		case '.':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	if depth != 0 {
		return nil, fmt.Errorf("unbalanced [")
	}
	out = append(out, strings.TrimSpace(s[start:]))
	for _, p := range out {
		if p == "" {
			return nil, fmt.Errorf("an empty name")
		}
	}
	return out, nil
}

func joinSegments(segs []Segment) string {
	parts := make([]string, len(segs))
	for i, s := range segs {
		parts[i] = s.Name
		if len(s.Indexes) > 0 {
			ix := make([]string, len(s.Indexes))
			for j, v := range s.Indexes {
				ix[j] = strconv.FormatUint(uint64(v), 10)
			}
			parts[i] += "[" + strings.Join(ix, ",") + "]"
		}
	}
	return strings.Join(parts, ".")
}

// Code is the reference written as a tag code.
func (r *PointRef) Code() string {
	var s string
	if r.Generic {
		s = fmt.Sprintf("@%d/%d/%d", r.Class, r.Instance, r.Attribute)
	} else {
		s = r.Symbol
		if r.Bit >= 0 {
			s += "." + strconv.Itoa(r.Bit)
		}
	}
	if r.Type != 0 && (r.Bit < 0 || r.Type != TypeBOOL) {
		s += ":" + r.Type.String()
	}
	return s
}

// Path is the request path: ANSI extended symbol segments and element
// segments, or the class/instance/attribute of a generic attribute.
func (r *PointRef) Path() []byte {
	if r.Generic {
		return LogicalPath(r.Class, r.Instance, r.Attribute, true)
	}
	return SymbolPath(r.Segments)
}

// SymbolPath encodes a symbolic path (1756-PM020, "IOI").
func SymbolPath(segs []Segment) []byte {
	var b []byte
	for _, s := range segs {
		b = append(b, 0x91, byte(len(s.Name)))
		b = append(b, s.Name...)
		if len(s.Name)%2 == 1 {
			b = append(b, 0)
		}
		for _, ix := range s.Indexes {
			switch {
			case ix <= 0xFF:
				b = append(b, 0x28, byte(ix))
			case ix <= 0xFFFF:
				b = append(b, 0x29, 0)
				b = binary.LittleEndian.AppendUint16(b, uint16(ix))
			default:
				b = append(b, 0x2A, 0)
				b = binary.LittleEndian.AppendUint32(b, ix)
			}
		}
	}
	return b
}

// LogicalPath encodes class/instance[/attribute] logical segments.
func LogicalPath(class, instance, attribute uint32, withAttribute bool) []byte {
	var b []byte
	if class <= 0xFF {
		b = append(b, 0x20, byte(class))
	} else {
		b = append(b, 0x21, 0)
		b = binary.LittleEndian.AppendUint16(b, uint16(class))
	}
	switch {
	case instance <= 0xFF:
		b = append(b, 0x24, byte(instance))
	case instance <= 0xFFFF:
		b = append(b, 0x25, 0)
		b = binary.LittleEndian.AppendUint16(b, uint16(instance))
	default:
		b = append(b, 0x26, 0)
		b = binary.LittleEndian.AppendUint32(b, instance)
	}
	if withAttribute {
		if attribute <= 0xFF {
			b = append(b, 0x30, byte(attribute))
		} else {
			b = append(b, 0x31, 0)
			b = binary.LittleEndian.AppendUint16(b, uint16(attribute))
		}
	}
	return b
}
