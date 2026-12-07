package iec104

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// PointRef is a tag's code: "CA/IOA[:type][>commandIOA]".
//
//	1/1001          whatever the station sends at common address 1, IOA 1001
//	1/1001:sp       a single point (M_SP_NA_1, M_SP_TB_1)
//	1/2001:me_nc    a short float measurand
//	1/3001:it       an integrated total
//	1/1001:dp>5001  a double point read at 1001, commanded at 5001 (C_DC_NA_1)
//	1/6001:se_nc    a set point (C_SE_NC_1), read back from the same IOA
//
// The type names the information the tag holds; a command type (sc, dc,
// se_na, se_nb, se_nc) names a command-only tag. A write sends the command
// that goes with the type: sp → C_SC_NA_1, dp → C_DC_NA_1, me_na → C_SE_NA_1,
// me_nb → C_SE_NB_1, me_nc → C_SE_NC_1; with no type, the tag's data type
// decides (BOOL a single command, REAL a short float set point, INT and
// DINT a scaled one).
type PointRef struct {
	CA         uint16
	IOA        uint32
	Kind       string // "", sp, dp, me_na, me_nb, me_nc, it, sc, dc, se_na, se_nb, se_nc
	CommandIOA uint32 // 0: the IOA itself
}

var kinds = map[string]bool{"sp": true, "dp": true, "me_na": true, "me_nb": true, "me_nc": true, "it": true,
	"sc": true, "dc": true, "se_na": true, "se_nb": true, "se_nc": true}

// ParsePointRef reads a tag code.
func ParsePointRef(code string) (PointRef, error) {
	var r PointRef
	s := strings.TrimSpace(code)
	if i := strings.IndexByte(s, '>'); i >= 0 {
		n, err := strconv.ParseUint(strings.TrimSpace(s[i+1:]), 10, 32)
		if err != nil || n == 0 || n > 0xffffff {
			return r, fmt.Errorf("%q: the command IOA after > is 1-16777215", code)
		}
		r.CommandIOA = uint32(n)
		s = s[:i]
	}
	if i := strings.IndexByte(s, ':'); i >= 0 {
		r.Kind = strings.ToLower(strings.TrimSpace(s[i+1:]))
		if !kinds[r.Kind] {
			return r, fmt.Errorf("%q: type %q is not sp, dp, me_na, me_nb, me_nc, it, sc, dc, se_na, se_nb or se_nc", code, r.Kind)
		}
		s = s[:i]
	}
	parts := strings.Split(s, "/")
	if len(parts) != 2 {
		return r, fmt.Errorf("%q: the code is CA/IOA, e.g. 1/1001 or 1/1001:sp", code)
	}
	ca, err := strconv.ParseUint(strings.TrimSpace(parts[0]), 10, 16)
	if err != nil || ca == 0 || ca == 0xffff {
		return r, fmt.Errorf("%q: common address 1-65534", code)
	}
	ioa, err := strconv.ParseUint(strings.TrimSpace(parts[1]), 10, 32)
	if err != nil || ioa > 0xffffff {
		return r, fmt.Errorf("%q: IOA 0-16777215", code)
	}
	r.CA, r.IOA = uint16(ca), uint32(ioa)
	if r.CommandIOA != 0 && r.IsCommand() {
		return r, fmt.Errorf("%q: a command type names the IOA it commands; > is for a monitored point", code)
	}
	if r.Kind == "it" && r.CommandIOA != 0 {
		return r, fmt.Errorf("%q: an integrated total takes no command", code)
	}
	return r, nil
}

// Code writes the ref back.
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
func (r PointRef) Key() uint64 { return uint64(r.CA)<<32 | uint64(r.IOA) }

// ObjectKey is Key for a received object.
func ObjectKey(ca uint16, ioa uint32) uint64 { return uint64(ca)<<32 | uint64(ioa) }

// IsCommand says the code names a command-only point.
func (r PointRef) IsCommand() bool {
	switch r.Kind {
	case "sc", "dc", "se_na", "se_nb", "se_nc":
		return true
	}
	return false
}

// Accepts says a received type belongs to the point.
func (r PointRef) Accepts(t TypeID) bool {
	b := t.Base()
	switch r.Kind {
	case "":
		return t.Monitor()
	case "sp":
		return b == MSpNa1
	case "dp":
		return b == MDpNa1
	case "me_na":
		return b == MMeNa1
	case "me_nb":
		return b == MMeNb1
	case "me_nc":
		return b == MMeNc1
	case "it":
		return b == MItNa1
	case "sc":
		return t == CScNa1
	case "dc":
		return t == CDcNa1
	case "se_na":
		return t == CSeNa1
	case "se_nb":
		return t == CSeNb1
	case "se_nc":
		return t == CSeNc1
	}
	return false
}

// CommandType is the command a write sends, and to which IOA.
func (r PointRef) CommandType(dataType string) (TypeID, uint32, error) {
	ioa := r.IOA
	if r.CommandIOA != 0 {
		ioa = r.CommandIOA
	}
	switch r.Kind {
	case "sp", "sc":
		return CScNa1, ioa, nil
	case "dp", "dc":
		return CDcNa1, ioa, nil
	case "me_na", "se_na":
		return CSeNa1, ioa, nil
	case "me_nb", "se_nb":
		return CSeNb1, ioa, nil
	case "me_nc", "se_nc":
		return CSeNc1, ioa, nil
	case "it":
		return 0, 0, fmt.Errorf("%s is an integrated total: it takes no command", r.Code())
	}
	switch strings.ToUpper(dataType) {
	case "BOOL":
		return CScNa1, ioa, nil
	case "REAL":
		return CSeNc1, ioa, nil
	case "INT", "DINT":
		return CSeNb1, ioa, nil
	}
	return 0, 0, fmt.Errorf("a %s tag takes no command: give the code a type (:sc, :dc, :se_nc…)", dataType)
}

// CommandValue is the value a command carries: 0/1 for a single command,
// 1 (off) or 2 (on) for a double command, the number for a set point.
//
//nolint:gocyclo // one rule per command type
func CommandValue(t TypeID, v interface{}) (float64, error) {
	f, isBool, err := number(v)
	if err != nil {
		return 0, err
	}
	switch t {
	case CScNa1:
		if f != 0 && f != 1 {
			return 0, fmt.Errorf("a single command is on (1, true) or off (0, false), not %v", v)
		}
		return f, nil
	case CDcNa1:
		switch {
		case isBool && f == 1, !isBool && f == 2:
			return 2, nil
		case isBool && f == 0, !isBool && (f == 1 || f == 0):
			return 1, nil
		}
		return 0, fmt.Errorf("a double command is on (true, 2) or off (false, 1), not %v", v)
	case CSeNa1:
		if f < -1 || f >= 1 {
			return 0, fmt.Errorf("a normalized set point is -1 to <1, not %v", v)
		}
		return f, nil
	case CSeNb1:
		if f != math.Trunc(f) || f < math.MinInt16 || f > math.MaxInt16 {
			return 0, fmt.Errorf("a scaled set point is an integer -32768 to 32767, not %v", v)
		}
		return f, nil
	case CSeNc1:
		if math.Abs(f) > math.MaxFloat32 || math.IsNaN(f) {
			return 0, fmt.Errorf("%v does not fit a short float", v)
		}
		return f, nil
	}
	return 0, fmt.Errorf("%s is not a command", t)
}

func number(v interface{}) (float64, bool, error) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, true, nil
		}
		return 0, true, nil
	case float64:
		return x, false, nil
	case float32:
		return float64(x), false, nil
	case int:
		return float64(x), false, nil
	case int64:
		return float64(x), false, nil
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "true", "on":
			return 1, true, nil
		case "false", "off":
			return 0, true, nil
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return 0, false, fmt.Errorf("%q is not a number", x)
		}
		return f, false, nil
	}
	return 0, false, fmt.Errorf("a %T is not a command value", v)
}

// Quality, as every driver publishes it.
const (
	QualityGood      = 0
	QualityUncertain = 1
	QualityBad       = 2
)

// QualityOf maps an object's quality descriptor to OpenEdge's: invalid is
// bad; not topical, substituted, blocked, overflow (and a counter adjusted
// or carried) are uncertain; a double point's indeterminate state (0 or 3)
// is bad.
func QualityOf(t TypeID, o *InfoObject) int {
	if t.Base() == MItNa1 {
		switch {
		case o.Quality&BcrIV != 0:
			return QualityBad
		case o.Quality&(BcrCA|BcrCY) != 0:
			return QualityUncertain
		}
		return QualityGood
	}
	if o.Quality&QualIV != 0 {
		return QualityBad
	}
	if t.Base() == MDpNa1 && (o.Value == 0 || o.Value == 3) {
		return QualityBad
	}
	if o.Quality&(QualNT|QualSB|QualBL|QualOV) != 0 {
		return QualityUncertain
	}
	return QualityGood
}

// QualityFlags spells the descriptor out (for the point list).
func QualityFlags(t TypeID, o *InfoObject) string {
	var f []string
	if t.Base() == MItNa1 {
		for _, x := range []struct {
			bit  byte
			name string
		}{{BcrIV, "IV"}, {BcrCA, "CA"}, {BcrCY, "CY"}} {
			if o.Quality&x.bit != 0 {
				f = append(f, x.name)
			}
		}
		return strings.Join(f, ",")
	}
	for _, x := range []struct {
		bit  byte
		name string
	}{{QualIV, "IV"}, {QualNT, "NT"}, {QualSB, "SB"}, {QualBL, "BL"}, {QualOV, "OV"}} {
		if o.Quality&x.bit != 0 {
			f = append(f, x.name)
		}
	}
	if t.Base() == MDpNa1 && (o.Value == 0 || o.Value == 3) {
		f = append(f, "indeterminate")
	}
	return strings.Join(f, ",")
}

// KindOf is the code type for a received monitor type.
func KindOf(t TypeID) string {
	switch t.Base() {
	case MSpNa1:
		return "sp"
	case MDpNa1:
		return "dp"
	case MMeNa1:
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

// DataTypeFor is the OpenEdge data type that holds a monitor type.
func DataTypeFor(t TypeID) string {
	switch t.Base() {
	case MSpNa1, MDpNa1:
		return "BOOL"
	case MMeNb1:
		return "INT"
	case MItNa1:
		return "DINT"
	}
	return "REAL"
}

// TagValue is the value a tag of dataType holds for a received object: a
// double point is true when on (2) as BOOL, its DPI otherwise.
func TagValue(t TypeID, o *InfoObject, dataType string) interface{} {
	switch strings.ToUpper(dataType) {
	case "BOOL":
		if t.Base() == MDpNa1 {
			return o.Value == 2
		}
		return o.Value != 0
	case "STRING":
		return strconv.FormatFloat(o.Value, 'f', -1, 64)
	}
	return o.Value
}
