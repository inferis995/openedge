package snmp

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"net"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gosnmp/gosnmp"
)

// PointRef is what a tag reads. Two kinds:
//
//	1.3.6.1.2.1.33.1.2.4.0            an object instance, read by GET
//	1.3.6.1.2.1.33.1.3.3.1.3.1*0.1    … with a factor (the MIB's unit is 0.1 V)
//	1.3.6.1.4.1.318.1.1.4.4.2.1.3.1:int  … with the type a SET sends
//	trap:linkDown/3                   the state of a trap alarm (BOOL): true
//	                                  while raised, kept by the trap rules
type PointRef struct {
	OID     string  // ".1.3.6…" (gosnmp's form), "" for a trap point
	Factor  float64 // 1 when not given
	SetType string  // int, uint, string, bool01, or "" (from the tag's data type)
	Trap    string  // the trap alarm's key ("linkDown/3")
}

var (
	oidRE  = regexp.MustCompile(`^\.?[0-2](\.[0-9]{1,10})+$`)
	codeRE = regexp.MustCompile(`^\s*(\.?[0-9.]+)\s*(?:\*\s*([0-9.eE+-]+))?\s*(?::\s*([a-z0-9]+))?\s*$`)
)

// SetTypes are the SET types a code may name.
var SetTypes = map[string]bool{"int": true, "uint": true, "string": true, "bool01": true}

// NormalizeOID returns the OID with a leading dot ("1.3.6" → ".1.3.6").
func NormalizeOID(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !oidRE.MatchString(s) {
		return "", fmt.Errorf("%q is not an OID (dotted numbers, e.g. 1.3.6.1.2.1.1.3.0)", s)
	}
	if !strings.HasPrefix(s, ".") {
		s = "." + s
	}
	return s, nil
}

// ParsePointRef reads a tag code.
func ParsePointRef(code string) (PointRef, error) {
	c := strings.TrimSpace(code)
	if strings.HasPrefix(c, "trap:") {
		key := strings.TrimSpace(strings.TrimPrefix(c, "trap:"))
		if key == "" || strings.ContainsAny(key, " \t") {
			return PointRef{}, fmt.Errorf("tag code %q: trap:<rule>[/<instance>]", code)
		}
		return PointRef{Trap: key, Factor: 1}, nil
	}
	m := codeRE.FindStringSubmatch(c)
	if m == nil {
		return PointRef{}, fmt.Errorf("tag code %q: want an OID, e.g. 1.3.6.1.2.1.33.1.2.4.0, optionally *factor and :type", code)
	}
	oid, err := NormalizeOID(m[1])
	if err != nil {
		return PointRef{}, fmt.Errorf("tag code %q: %w", code, err)
	}
	r := PointRef{OID: oid, Factor: 1, SetType: m[3]}
	if m[2] != "" {
		f, ferr := strconv.ParseFloat(m[2], 64)
		if ferr != nil || f == 0 || math.IsInf(f, 0) || math.IsNaN(f) {
			return PointRef{}, fmt.Errorf("tag code %q: factor %q", code, m[2])
		}
		r.Factor = f
	}
	if r.SetType != "" && !SetTypes[r.SetType] {
		return PointRef{}, fmt.Errorf("tag code %q: type %q: int, uint, string or bool01", code, r.SetType)
	}
	return r, nil
}

// Code is the reference written back as a tag code.
func (r PointRef) Code() string {
	if r.Trap != "" {
		return "trap:" + r.Trap
	}
	s := strings.TrimPrefix(r.OID, ".")
	if r.Factor != 0 && r.Factor != 1 {
		s += "*" + strconv.FormatFloat(r.Factor, 'g', -1, 64)
	}
	if r.SetType != "" {
		s += ":" + r.SetType
	}
	return s
}

// ErrNoSuchObject: the agent has no such object or instance.
var ErrNoSuchObject = errors.New("the agent has no such object")

// Number is a PDU's numeric value, when it has one.
func Number(p gosnmp.SnmpPDU) (float64, bool) {
	switch p.Type {
	case gosnmp.Integer, gosnmp.Counter32, gosnmp.Gauge32, gosnmp.TimeTicks, gosnmp.Counter64, gosnmp.Uinteger32:
		f, _ := new(big.Float).SetInt(gosnmp.ToBigInt(p.Value)).Float64()
		return f, true
	case gosnmp.OpaqueFloat:
		if v, ok := p.Value.(float32); ok {
			return float64(v), true
		}
	case gosnmp.OpaqueDouble:
		if v, ok := p.Value.(float64); ok {
			return v, true
		}
	case gosnmp.OctetString:
		// Many devices (PDUs, panels) give readings as text: "230.4".
		if b, ok := p.Value.([]byte); ok {
			f, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
			return f, err == nil
		}
	}
	return 0, false
}

// Text is a PDU's value as text: strings as they are (hex for binary ones),
// OIDs, addresses and numbers as written.
func Text(p gosnmp.SnmpPDU) string {
	switch p.Type {
	case gosnmp.OctetString, gosnmp.BitString, gosnmp.Opaque:
		b, _ := p.Value.([]byte)
		if printable(b) {
			return strings.TrimRight(string(b), "\x00")
		}
		return hexString(b)
	case gosnmp.ObjectIdentifier:
		s, _ := p.Value.(string)
		return strings.TrimPrefix(s, ".")
	case gosnmp.IPAddress:
		if s, ok := p.Value.(string); ok {
			return s
		}
		if b, ok := p.Value.([]byte); ok && len(b) == 4 {
			return net.IP(b).String()
		}
	case gosnmp.NoSuchObject, gosnmp.NoSuchInstance, gosnmp.EndOfMibView, gosnmp.Null:
		return ""
	}
	if f, ok := Number(p); ok {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return fmt.Sprint(p.Value)
}

func printable(b []byte) bool {
	b = []byte(strings.TrimRight(string(b), "\x00"))
	if !utf8.Valid(b) {
		return false
	}
	for _, r := range string(b) {
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' {
			return false
		}
	}
	return true
}

func hexString(b []byte) string {
	parts := make([]string, len(b))
	for i, x := range b {
		parts[i] = fmt.Sprintf("%02X", x)
	}
	return strings.Join(parts, ":")
}

// TypeName is the SNMP type as the MIBs write it.
func TypeName(t gosnmp.Asn1BER) string {
	switch t {
	case gosnmp.Integer:
		return "INTEGER"
	case gosnmp.OctetString:
		return "OCTET STRING"
	case gosnmp.ObjectIdentifier:
		return "OBJECT IDENTIFIER"
	case gosnmp.IPAddress:
		return "IpAddress"
	case gosnmp.Counter32:
		return "Counter32"
	case gosnmp.Gauge32:
		return "Gauge32"
	case gosnmp.TimeTicks:
		return "TimeTicks"
	case gosnmp.Counter64:
		return "Counter64"
	case gosnmp.Uinteger32:
		return "UInteger32"
	case gosnmp.OpaqueFloat, gosnmp.OpaqueDouble, gosnmp.Opaque:
		return "Opaque"
	case gosnmp.BitString:
		return "BITS"
	}
	return t.String()
}

// Value converts what the agent answered into the tag's type, with the
// code's factor: numbers (INT and DINT rounded), BOOL (1 is true: the
// TruthValue and ifOperStatus convention, 2 and anything else false),
// STRING as text.
func Value(p gosnmp.SnmpPDU, ref PointRef, dataType string) (interface{}, error) {
	switch p.Type {
	case gosnmp.NoSuchObject, gosnmp.NoSuchInstance, gosnmp.EndOfMibView:
		return nil, ErrNoSuchObject
	case gosnmp.Null:
		return nil, fmt.Errorf("the agent answered no value")
	}
	if strings.EqualFold(dataType, "STRING") {
		if ref.Factor != 1 {
			if f, ok := Number(p); ok {
				return strconv.FormatFloat(f*ref.Factor, 'f', -1, 64), nil
			}
		}
		return Text(p), nil
	}
	f, ok := Number(p)
	if !ok {
		return nil, fmt.Errorf("a %s is not a number (%q): make the tag a STRING", TypeName(p.Type), Text(p))
	}
	switch strings.ToUpper(dataType) {
	case "BOOL":
		return f == 1, nil
	case "INT", "DINT":
		return math.Round(f * ref.Factor), nil
	}
	v := f * ref.Factor
	// 0.1 × 2304 is 230.40000000000003: keep the digits the factor gives.
	if ref.Factor != 1 {
		v = roundTo(v, decimalsOf(ref.Factor))
	}
	return v, nil
}

func decimalsOf(f float64) int {
	s := strconv.FormatFloat(math.Abs(f), 'f', -1, 64)
	if i := strings.IndexByte(s, '.'); i >= 0 {
		return len(s) - i - 1
	}
	return 0
}

func roundTo(v float64, d int) float64 {
	p := math.Pow(10, float64(d))
	return math.Round(v*p) / p
}

// SetPDU is the PDU a SET of value to the tag sends: the code's type, else
// one from the tag's data type and the value (INTEGER for numbers, BOOL as
// TruthValue 1/2, OCTET STRING for text). The factor is undone.
func SetPDU(ref PointRef, dataType string, value interface{}) (gosnmp.SnmpPDU, error) {
	pdu := gosnmp.SnmpPDU{Name: ref.OID}
	if ref.OID == "" {
		return pdu, fmt.Errorf("a trap alarm is not written")
	}
	kind := ref.SetType
	if kind == "" {
		switch strings.ToUpper(dataType) {
		case "STRING":
			kind = "string"
		case "BOOL":
			kind = "truth"
		default:
			kind = "int"
		}
	}
	if kind == "string" {
		pdu.Type, pdu.Value = gosnmp.OctetString, fmt.Sprint(value)
		if f, ok := value.(float64); ok {
			pdu.Value = strconv.FormatFloat(f, 'f', -1, 64)
		}
		return pdu, nil
	}
	f, err := toFloat(value)
	if err != nil {
		return pdu, err
	}
	switch kind {
	case "truth":
		pdu.Type, pdu.Value = gosnmp.Integer, 2
		if f != 0 {
			pdu.Value = 1
		}
		return pdu, nil
	case "bool01":
		pdu.Type, pdu.Value = gosnmp.Integer, 0
		if f != 0 {
			pdu.Value = 1
		}
		return pdu, nil
	}
	raw := math.Round(f / ref.Factor)
	switch kind {
	case "uint":
		if raw < 0 || raw > math.MaxUint32 {
			return pdu, fmt.Errorf("%v is out of a Gauge32's range", value)
		}
		pdu.Type, pdu.Value = gosnmp.Gauge32, uint(raw)
	default:
		if raw < math.MinInt32 || raw > math.MaxInt32 {
			return pdu, fmt.Errorf("%v is out of an INTEGER's range", value)
		}
		pdu.Type, pdu.Value = gosnmp.Integer, int(raw)
	}
	return pdu, nil
}

func toFloat(v interface{}) (float64, error) {
	switch x := v.(type) {
	case float64:
		return x, nil
	case float32:
		return float64(x), nil
	case int:
		return float64(x), nil
	case int64:
		return float64(x), nil
	case bool:
		if x {
			return 1, nil
		}
		return 0, nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return 0, fmt.Errorf("%q is not a number", x)
		}
		return f, nil
	}
	return 0, fmt.Errorf("%v is not a number", v)
}
