package enip

import (
	"encoding/binary"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// PointRef is what a tag reads:
//
//	Motor_Speed                    a tag of the controller
//	Program:Main.Counter           a tag of a program
//	Local:1:I.Data                 a tag of an I/O module
//	Recipe.Steps[3].Temperature    a member of a structure, an element of an array
//	Matrix[1,2]                    an element of an array of two dimensions
//	Status.5                       bit 5 of a whole number
//	@1/1/7:SHORT_STRING            a CIP attribute (class/instance/attribute,
//	                               decimal or 0x hexadecimal) of any device
type PointRef struct {
	Segments []Segment
	Bit      int  // -1, or the bit of a whole number
	Type     Type // 0 when the address does not say: a controller does

	Generic                    bool
	Class, Instance, Attribute uint32
}

// Segment is a name and its array indexes.
type Segment struct {
	Name    string
	Indexes []uint32
}

var (
	// A program, a tag, or the data of an I/O module ("Local:1:I", "Drive:O1").
	firstRE   = regexp.MustCompile(`(?i)^(Program:[a-z_]\w*|[a-z_]\w*((:\d+)?:S?[IOCS]\d*)?)$`)
	nameRE    = regexp.MustCompile(`^[A-Za-z_]\w*$`)
	segmentRE = regexp.MustCompile(`^([^\[\]]+)(?:\[([0-9, ]+)\])?$`)
	bitRE     = regexp.MustCompile(`^(.+)\.([0-9]+)$`)
)

// ParsePointRef reads the address of a tag.
func ParsePointRef(address string) (PointRef, error) {
	s := strings.TrimSpace(address)
	r := PointRef{Bit: -1}
	if i := strings.LastIndexByte(s, ':'); i > 0 {
		if t, ok := TypeByName(strings.ToUpper(strings.TrimSpace(s[i+1:]))); ok {
			r.Type, s = t, strings.TrimSpace(s[:i])
		}
	}
	var err error
	if rest, ok := strings.CutPrefix(s, "@"); ok {
		err = r.parseAttribute(rest)
	} else {
		err = r.parseSymbol(s)
	}
	if err != nil {
		return PointRef{}, fmt.Errorf("%q is not an EtherNet/IP address: %w", address, err)
	}
	return r, nil
}

func (r *PointRef) parseAttribute(s string) error {
	parts := strings.Split(s, "/")
	if len(parts) != 3 {
		return fmt.Errorf("an attribute is @class/instance/attribute, as @1/1/7")
	}
	r.Generic = true
	for i, f := range []struct {
		to   *uint32
		name string
		bits int
	}{{&r.Class, "class", 16}, {&r.Instance, "instance", 32}, {&r.Attribute, "attribute", 16}} {
		n, err := strconv.ParseUint(strings.TrimSpace(parts[i]), 0, f.bits)
		if err != nil {
			return fmt.Errorf("the %s must be a number of %d bits, not %q", f.name, f.bits, parts[i])
		}
		*f.to = uint32(n)
	}
	return nil
}

func (r *PointRef) parseSymbol(s string) error {
	if m := bitRE.FindStringSubmatch(s); m != nil {
		bit, err := strconv.Atoi(m[2])
		if err != nil || bit > 63 {
			return fmt.Errorf("the bits of a whole number are 0 to 63")
		}
		r.Bit, s = bit, m[1]
	}
	for i, part := range splitDots(s) {
		m := segmentRE.FindStringSubmatch(part)
		if m == nil {
			return fmt.Errorf("write it as Motor.Speed, Levels[3], Program:Main.Counter or Status.5")
		}
		re := nameRE
		if i == 0 {
			re = firstRE
		}
		seg := Segment{Name: strings.TrimSpace(m[1])}
		if !re.MatchString(seg.Name) {
			return fmt.Errorf("%q is not the name of a tag or of a member", seg.Name)
		}
		if m[2] != "" {
			for _, ix := range strings.Split(m[2], ",") {
				n, err := strconv.ParseUint(strings.TrimSpace(ix), 10, 32)
				if err != nil {
					return fmt.Errorf("%q is not an index", ix)
				}
				seg.Indexes = append(seg.Indexes, uint32(n))
			}
			if len(seg.Indexes) > 3 {
				return fmt.Errorf("an array has at most three dimensions")
			}
		}
		r.Segments = append(r.Segments, seg)
	}
	if strings.HasPrefix(strings.ToLower(r.Segments[0].Name), "program:") && len(r.Segments) == 1 {
		return fmt.Errorf("add the tag of the program, as Program:Main.Counter")
	}
	return nil
}

// splitDots splits at the dots outside brackets.
func splitDots(s string) []string {
	var parts []string
	depth, from := 0, 0
	for i, c := range s {
		switch c {
		case '[':
			depth++
		case ']':
			depth--
		case '.':
			if depth == 0 {
				parts, from = append(parts, s[from:i]), i+1
			}
		}
	}
	return append(parts, s[from:])
}

// Symbol is the name without the bit and the type.
func (r *PointRef) Symbol() string {
	var b strings.Builder
	for i, s := range r.Segments {
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(s.Name)
		for j, ix := range s.Indexes {
			b.WriteString(map[bool]string{true: "[", false: ","}[j == 0])
			b.WriteString(strconv.FormatUint(uint64(ix), 10))
		}
		if len(s.Indexes) > 0 {
			b.WriteByte(']')
		}
	}
	return b.String()
}

// Code is the reference written as an address.
func (r *PointRef) Code() string {
	s := fmt.Sprintf("@%d/%d/%d", r.Class, r.Instance, r.Attribute)
	if !r.Generic {
		s = r.Symbol()
		if r.Bit >= 0 {
			s += "." + strconv.Itoa(r.Bit)
		}
	}
	if r.Type != 0 {
		s += ":" + r.Type.String()
	}
	return s
}

// Check says whether the address can give a value of a data type. What a
// controller's tag holds only the controller knows: it is checked when it is
// read.
func (r *PointRef) Check(dt models.DataType) error {
	if r.Bit >= 0 {
		if dt.Kind != models.KindBool {
			return fmt.Errorf("a bit is a BOOL, not a %s", dt.Name)
		}
		if r.Type != 0 && r.Type != TypeBOOL && (r.Type.holds().Kind == models.KindFloat || r.Bit >= r.Type.Size()*8) {
			return fmt.Errorf("a %s has no bit %d", r.Type, r.Bit)
		}
		return nil
	}
	if r.Type == 0 {
		return nil
	}
	has := r.Type.holds()
	ok := has.Kind == dt.Kind
	if has.Numeric() {
		ok = dt.Kind == models.KindFloat || (has.Integer() && dt.Integer() && dt.Min <= has.Min && dt.Max >= has.Max)
	}
	if !ok {
		return fmt.Errorf("a %s does not fit a %s tag: make the tag a %s", r.Type, dt.Name, DataTypeFor(r.Type))
	}
	return nil
}

// CheckAddress checks a tag's address against its type, for whoever is
// configuring it.
func CheckAddress(address string, dt models.DataType) error {
	r, err := ParsePointRef(address)
	if err != nil {
		return err
	}
	return r.Check(dt)
}

// symbolPath writes names and indexes as a CIP path.
func symbolPath(segs []Segment) []byte {
	var b []byte
	for _, s := range segs {
		b = append(b, 0x91, byte(len(s.Name)))
		b = append(b, s.Name...)
		if len(s.Name)%2 == 1 {
			b = append(b, 0)
		}
		for _, ix := range s.Indexes {
			b = appendLogical(b, 0x28, ix)
		}
	}
	return b
}

// attributePath writes class, instance and attribute as a CIP path.
func attributePath(class, instance, attribute uint32) []byte {
	return appendLogical(instancePath(class, instance), 0x30, attribute)
}

func instancePath(class, instance uint32) []byte {
	return appendLogical(appendLogical(nil, 0x20, class), 0x24, instance)
}

// appendLogical adds a logical segment, in the shortest form the number fits.
func appendLogical(b []byte, kind byte, n uint32) []byte {
	switch {
	case n <= 0xFF:
		return append(b, kind, byte(n))
	case n <= 0xFFFF:
		return binary.LittleEndian.AppendUint16(append(b, kind|1, 0), uint16(n))
	}
	return binary.LittleEndian.AppendUint32(append(b, kind|2, 0), n)
}

// with is a copy of the names whose last one has other indexes, or that go on
// with a member.
func with(segs []Segment, index []uint32, members ...Segment) []Segment {
	out := slices.Clone(segs)
	if index != nil {
		out[len(out)-1].Indexes = index
	}
	return append(out, members...)
}
