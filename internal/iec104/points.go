package iec104

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// PointRef is a tag's address: "CA/IOA[:type][>commandIOA]".
//
//	1/1001          whatever the station sends at common address 1, IOA 1001
//	1/1001:sp       a single point (M_SP_NA_1, M_SP_TB_1)
//	1/2001:me_nc    a short float measurand
//	1/3001:it       an integrated total
//	1/1001:dp>5001  a double point read at 1001, commanded at 5001 (C_DC_NA_1)
//	1/6001:se_nc    a set point (C_SE_NC_1) that is only commanded
//
// The type names the information the tag holds; a command type (sc, dc, rc,
// bc, se_na, se_nb, se_nc) names a tag that is only commanded. A write sends
// the command that goes with the type; with no type, the tag's data type
// decides (BOOL a single command, REAL a short float set point, INT and DINT
// a scaled one).
type PointRef struct {
	CA         uint16
	IOA        uint32
	Kind       string // "" or a key of kinds
	CommandIOA uint32 // 0: the IOA itself
}

// kind is a type of point: the information it is read from, the command that
// goes with it, and what a tag must be to hold it.
type kind struct {
	name    string
	sent    bool   // by the station; the others are only commanded
	command TypeID // 0 for one that takes no command
	holds   func(models.DataType) bool
	want    string
}

var (
	state    = func(dt models.DataType) bool { return dt.Kind != models.KindString }
	fraction = func(dt models.DataType) bool { return dt.Kind == models.KindFloat }
	scaled   = func(dt models.DataType) bool { return fraction(dt) || dt.Kind == models.KindSigned }
	total    = func(dt models.DataType) bool { return dt.Numeric() && dt.Bits >= 32 }
	bits     = func(dt models.DataType) bool {
		return dt.Kind == models.KindUnsigned && dt.Bits >= 32 || dt.Bits == 64 && dt.Numeric()
	}
)

const (
	wantState    = "BOOL, or a number to have its code"
	wantFraction = "REAL or LREAL"
	wantScaled   = "INT, DINT, LINT, REAL or LREAL"
	wantBits     = "UDINT, LINT, ULINT or LREAL"
)

var kinds = map[string]kind{
	"sp":    {"a single point", true, CScNa1, state, wantState},
	"dp":    {"a double point", true, CDcNa1, state, wantState},
	"st":    {"a step position", true, 0, scaled, wantScaled},
	"bo":    {"a bitstring", true, CBoNa1, bits, wantBits},
	"me_na": {"a normalized value", true, CSeNa1, fraction, wantFraction},
	"me_nb": {"a scaled value", true, CSeNb1, scaled, wantScaled},
	"me_nc": {"a short float", true, CSeNc1, fraction, wantFraction},
	"it":    {"an integrated total", true, 0, total, "DINT, UDINT, LINT, ULINT, REAL or LREAL"},
	"sc":    {"a single command", false, CScNa1, state, wantState},
	"dc":    {"a double command", false, CDcNa1, state, wantState},
	"rc":    {"a regulating step command", false, CRcNa1, state, wantState},
	"bc":    {"a bitstring command", false, CBoNa1, bits, wantBits},
	"se_na": {"a normalized set point", false, CSeNa1, fraction, wantFraction},
	"se_nb": {"a scaled set point", false, CSeNb1, scaled, wantScaled},
	"se_nc": {"a short float set point", false, CSeNc1, fraction, wantFraction},
}

const kindNames = "sp, dp, st, bo, me_na, me_nb, me_nc, it, or for a command sc, dc, rc, bc, se_na, se_nb, se_nc"

// ParsePointRef reads a tag's address.
func ParsePointRef(code string) (PointRef, error) {
	var r PointRef
	s, command, commanded := strings.Cut(strings.TrimSpace(code), ">")
	if commanded {
		n, err := strconv.ParseUint(strings.TrimSpace(command), 10, 32)
		if err != nil || n == 0 || n > 0xffffff {
			return r, fmt.Errorf("%q: after > goes the object address the command is sent to, 1 to 16777215, as in 1/1001:dp>5001", code)
		}
		r.CommandIOA = uint32(n)
	}
	s, name, typed := strings.Cut(s, ":")
	if typed {
		r.Kind = strings.ToLower(strings.TrimSpace(name))
		if _, ok := kinds[r.Kind]; !ok {
			return r, fmt.Errorf("%q: the type %q is not one of %s", code, r.Kind, kindNames)
		}
	}
	station, object, ok := strings.Cut(s, "/")
	if !ok {
		return r, fmt.Errorf("%q: an address is common address/object address, as in 1/1001 or 1/1001:sp", code)
	}
	ca, err := strconv.ParseUint(strings.TrimSpace(station), 10, 16)
	if err != nil || ca == 0 || ca == 0xffff {
		return r, fmt.Errorf("%q: the common address, before the /, is a number from 1 to 65534", code)
	}
	ioa, err := strconv.ParseUint(strings.TrimSpace(object), 10, 32)
	if err != nil || ioa > 0xffffff {
		return r, fmt.Errorf("%q: the object address, after the /, is a number from 0 to 16777215, in decimal", code)
	}
	r.CA, r.IOA = uint16(ca), uint32(ioa)
	if k := kinds[r.Kind]; commanded && typed {
		switch {
		case !k.sent:
			return r, fmt.Errorf("%q: %s is sent to the address before the >: write %d/%d:%s", code, k.name, r.CA, r.CommandIOA, r.Kind)
		case k.command == 0:
			return r, fmt.Errorf("%q: %s takes no command", code, k.name)
		}
	}
	return r, nil
}

// CheckAddress says what is wrong with a tag's address, or with its type for
// that address, or nil.
func CheckAddress(address string, dt models.DataType) error {
	r, err := ParsePointRef(address)
	if err != nil {
		return err
	}
	return r.Check(dt)
}

// Check says whether a tag of a type can hold the point.
func (r PointRef) Check(dt models.DataType) error {
	if dt.Kind == models.KindString {
		return fmt.Errorf("%s: IEC 60870-5-104 has no text: choose BOOL or a number", r.Code())
	}
	if k, ok := kinds[r.Kind]; ok && !k.holds(dt) {
		return fmt.Errorf("%s is %s: its tag is %s, not %s", r.Code(), k.name, k.want, dt.Name)
	}
	return nil
}

// Code writes the address back.
func (r PointRef) Code() string {
	s := fmt.Sprintf("%d/%d", r.CA, r.IOA)
	if r.Kind != "" {
		s += ":" + r.Kind
	}
	if r.CommandIOA != 0 {
		s += fmt.Sprintf(">%d", r.CommandIOA)
	}
	return s
}

// Key is the point a received object updates: CA and IOA.
func (r PointRef) Key() uint64 { return ObjectKey(r.CA, r.IOA) }

// ObjectKey is Key for a received object.
func ObjectKey(ca uint16, ioa uint32) uint64 { return uint64(ca)<<32 | uint64(ioa) }

// IsCommand says that the point is only commanded: the station never sends it.
func (r PointRef) IsCommand() bool { return r.Kind != "" && !kinds[r.Kind].sent }

// Accepts says why an object of a type is not the point's, or nil.
func (r PointRef) Accepts(t TypeID, dt models.DataType) error {
	sent := PointRef{CA: r.CA, IOA: r.IOA, Kind: KindOf(t), CommandIOA: r.CommandIOA}
	if r.Kind != "" && r.Kind != sent.Kind {
		return fmt.Errorf("the station sends %d/%d as %s (%s): write %s", r.CA, r.IOA, kinds[sent.Kind].name, t, sent.Code())
	}
	return sent.Check(dt)
}

// Commandable says why the point takes no command, or nil.
func (r PointRef) Commandable() error {
	if k, ok := kinds[r.Kind]; ok && k.command == 0 {
		return fmt.Errorf("%s is %s: it takes no command", r.Code(), k.name)
	}
	return nil
}

// Command is the command a write sends, and to which IOA.
func (r PointRef) Command(dt models.DataType) (t TypeID, ioa uint32, err error) {
	ioa = r.IOA
	if r.CommandIOA != 0 {
		ioa = r.CommandIOA
	}
	if err := r.Commandable(); err != nil {
		return 0, 0, err
	}
	if r.Kind != "" {
		return kinds[r.Kind].command, ioa, nil
	}
	switch dt.Kind {
	case models.KindBool:
		return CScNa1, ioa, nil
	case models.KindFloat:
		return CSeNc1, ioa, nil
	case models.KindSigned:
		return CSeNb1, ioa, nil
	}
	return 0, 0, fmt.Errorf("%s does not say which command it takes: give it a type, as in %d/%d:me_nb", r.Code(), r.CA, r.IOA)
}

// CommandValue is the value a command carries: 0 or 1 for a single command,
// 1 (off, lower) or 2 (on, higher) for a double and a step command, the number
// for a set point.
//
//nolint:gocyclo // one command after the other
func CommandValue(t TypeID, v interface{}) (float64, error) {
	f, ok := models.Number(v)
	if !ok {
		return 0, fmt.Errorf("%v is not a value to command", v)
	}
	_, isBool := v.(bool)
	switch t {
	case CScNa1:
		if f != 0 && f != 1 {
			return 0, fmt.Errorf("a single command is 0 (off) or 1 (on), not %v", v)
		}
	case CDcNa1, CRcNa1:
		if isBool {
			f++
		}
		if f != 1 && f != 2 {
			return 0, fmt.Errorf("%s is 1 (off, lower) or 2 (on, higher), not %v", t, v)
		}
	case CSeNa1:
		if f < -1 || f >= 1 {
			return 0, fmt.Errorf("a normalized set point goes from -1 to less than 1, not %v", v)
		}
	case CSeNb1:
		if f != math.Trunc(f) || f < math.MinInt16 || f > math.MaxInt16 {
			return 0, fmt.Errorf("a scaled set point is a whole number from -32768 to 32767, not %v", v)
		}
	case CSeNc1:
		if math.Abs(f) > math.MaxFloat32 {
			return 0, fmt.Errorf("%v does not fit a short float", v)
		}
	case CBoNa1:
		if f != math.Trunc(f) || f < 0 || f > math.MaxUint32 {
			return 0, fmt.Errorf("a bitstring is a whole number from 0 to 4294967295, not %v", v)
		}
	default:
		return 0, fmt.Errorf("%s is not a command", t)
	}
	return f, nil
}

// Judge is what the station says of a value beside the value: the quality it
// deserves, the reason of the platform for it, and why in words.
func Judge(t TypeID, o *InfoObject) (quality int, reason, message string) {
	q := o.Quality
	if t.Base() == MItNa1 {
		switch {
		case q&BcrIV != 0:
			return models.QualityBad, models.ReasonDevice, "the station says that the reading is not valid (IV)"
		case q&BcrCA != 0:
			return models.QualityUncertain, models.ReasonDevice, "the counter was adjusted since the last reading (CA)"
		case q&BcrCY != 0:
			return models.QualityUncertain, models.ReasonRange, "the counter overflowed since the last reading (CY)"
		}
		return models.QualityGood, "", ""
	}
	switch {
	case q&QualIV != 0:
		return models.QualityBad, models.ReasonDevice, "the station says that the value is not valid (IV)"
	case t.Base() == MDpNa1 && o.Value == 0:
		return models.QualityUncertain, models.ReasonDevice, "intermediate: neither off nor on"
	case t.Base() == MDpNa1 && o.Value == 3:
		return models.QualityUncertain, models.ReasonDevice, "indeterminate: off and on together"
	case q&QualSB != 0:
		return models.QualityUncertain, models.ReasonManual, "the value is substituted at the station (SB)"
	case q&QualNT != 0:
		return models.QualityUncertain, models.ReasonStale, "the value is not topical: the station did not get it lately (NT)"
	case q&QualBL != 0:
		return models.QualityUncertain, models.ReasonStale, "the value is blocked at the station (BL)"
	case q&QualOV != 0:
		return models.QualityUncertain, models.ReasonRange, "the value is beyond what the station can measure (OV)"
	case o.Moving:
		return models.QualityUncertain, models.ReasonDevice, "between two steps"
	}
	return models.QualityGood, "", ""
}

// Flags spells the quality descriptor out, for the list of the points.
func Flags(t TypeID, o *InfoObject) string {
	names := []struct {
		bit  byte
		name string
	}{{QualIV, "IV"}, {QualNT, "NT"}, {QualSB, "SB"}, {QualBL, "BL"}, {QualOV, "OV"}}
	if t.Base() == MItNa1 {
		names = names[:3]
		names[1].name, names[2].name = "CA", "CY"
	}
	var f []string
	for _, x := range names {
		if o.Quality&x.bit != 0 {
			f = append(f, x.name)
		}
	}
	switch {
	case t.Base() == MItNa1:
		f = append(f, fmt.Sprintf("SQ=%d", o.Seq))
	case t.Base() == MDpNa1 && o.Value == 0:
		f = append(f, "intermediate")
	case t.Base() == MDpNa1 && o.Value == 3:
		f = append(f, "indeterminate")
	case o.Moving:
		f = append(f, "transient")
	}
	return strings.Join(f, ",")
}

// KindOf is the type, in an address, of the points a type carries: "" when the
// driver does not read it.
func KindOf(t TypeID) string {
	switch t.Base() {
	case MSpNa1:
		return "sp"
	case MDpNa1:
		return "dp"
	case MStNa1:
		return "st"
	case MBoNa1:
		return "bo"
	case MMeNa1, MMeNd1:
		return "me_na"
	case MMeNb1:
		return "me_nb"
	case MMeNc1:
		return "me_nc"
	case MItNa1:
		return "it"
	}
	return ""
}

// DataTypeFor is the data type a tag of a kind has when nobody chose one.
func DataTypeFor(kind string) string {
	switch kind {
	case "sp", "dp", "sc", "dc", "rc":
		return "BOOL"
	case "st", "me_nb", "se_nb":
		return "INT"
	case "bo", "bc":
		return "UDINT"
	case "it":
		return "DINT"
	}
	return "REAL"
}

// TagValue is the value a tag of a type has for an object: a double point is
// true when it is on, a short float has the digits it was sent with.
func TagValue(t TypeID, o *InfoObject, dt models.DataType) (interface{}, error) {
	switch t.Base() {
	case MDpNa1:
		if dt.Kind != models.KindBool {
			break
		}
		if o.Value == 0 || o.Value == 3 {
			_, _, why := Judge(t, &InfoObject{Value: o.Value})
			return nil, fmt.Errorf("%s (a tag of type INT has the code: 0 to 3)", why)
		}
		return o.Value == 2, nil
	case MMeNc1:
		return float32(o.Value), nil
	}
	return o.Value, nil
}
