package snmp

import (
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gosnmp/gosnmp"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// PointRef is what a tag reads, as its address says:
//
//	1.3.6.1.2.1.33.1.2.3.0         an object of the agent
//	1.3.6.1.2.1.33.1.2.5.0*0.1     … times a factor
//	1.3.6.1.4.1.318.1.1.4.0:uint   … with the type it is written in
//	trap:linkDown/3                whether the alarm of a trap is raised
type PointRef struct {
	OID     string  // with the dot in front, "" for a trap
	Factor  float64 // 1 when there is none
	SetType string  // "" when it is written in the type the object has
	Trap    string  // the alarm's key
}

var codeRE = regexp.MustCompile(`^\s*([0-9.]+)\s*(?:\*\s*([0-9.eE+-]+))?\s*(?::\s*([a-z0-9]+))?\s*$`)

// NormalizeOID checks an OID and writes it with the dot in front.
func NormalizeOID(s string) (string, error) {
	oid := strings.TrimPrefix(strings.TrimSpace(s), ".")
	parts := strings.Split(oid, ".")
	bad := len(parts) < 2 || len(parts) > 128
	for i, p := range parts {
		n, err := strconv.ParseUint(p, 10, 32)
		bad = bad || err != nil || (i == 0 && n > 2) || (i == 1 && parts[0] != "2" && n > 39)
	}
	if bad {
		return "", fmt.Errorf("%q is not an OID: write the numbers with their dots, as 1.3.6.1.2.1.1.3.0", s)
	}
	return "." + oid, nil
}

// ParsePointRef reads a tag's address.
func ParsePointRef(code string) (PointRef, error) {
	if key, ok := strings.CutPrefix(strings.TrimSpace(code), "trap:"); ok {
		if key == "" || strings.ContainsAny(key, " \t") {
			return PointRef{}, fmt.Errorf("%q is not the alarm of a trap: write trap:rule or trap:rule/instance, as trap:linkDown/3", code)
		}
		return PointRef{Trap: key, Factor: 1}, nil
	}
	m := codeRE.FindStringSubmatch(code)
	if m == nil {
		return PointRef{}, fmt.Errorf("%q is not an address: write the OID, as 1.3.6.1.2.1.33.1.2.3.0, with *0.1 after it to multiply the value", code)
	}
	oid, err := NormalizeOID(m[1])
	if err != nil {
		return PointRef{}, err
	}
	r := PointRef{OID: oid, Factor: 1, SetType: m[3]}
	if m[2] != "" {
		if r.Factor, err = strconv.ParseFloat(m[2], 64); err != nil || r.Factor == 0 {
			return PointRef{}, fmt.Errorf("%q is not a factor: write a number, as *0.1", m[2])
		}
	}
	switch r.SetType {
	case "", "int", "uint", "string", "bool01":
		return r, nil
	}
	return PointRef{}, fmt.Errorf("an object is written as :int, :uint, :string or :bool01, not :%s", r.SetType)
}

// CheckAddress checks a tag's address against its data type.
func CheckAddress(address string, dt models.DataType) error {
	r, err := ParsePointRef(address)
	if err != nil {
		return err
	}
	return r.Check(dt)
}

// Check says whether a tag of this type can read the point.
func (r PointRef) Check(dt models.DataType) error {
	isBool, isText := dt.Kind == models.KindBool, dt.Kind == models.KindString
	if o, ok := Known[r.OID]; ok {
		if o.Column {
			return fmt.Errorf("%s is a column of a table: add the row, as %s.1", o.Name, r.OID[1:])
		}
		return fmt.Errorf("the value of %s is at %s.0: add .0", o.Name, r.OID[1:])
	}
	switch {
	case r.Trap != "" && !isBool:
		return fmt.Errorf("the alarm of a trap is on or off: the tag is a BOOL, not a %s", dt.Name)
	case isBool && r.Factor != 1:
		return errors.New("a BOOL has no factor")
	case isBool && (r.SetType == "int" || r.SetType == "uint"):
		return errors.New("a BOOL is written 1 for true and 2 for false, or 0 for false with :bool01")
	case !isBool && r.SetType == "bool01":
		return fmt.Errorf(":bool01 is how a BOOL is written, not a %s", dt.Name)
	case isText && (r.SetType == "int" || r.SetType == "uint"):
		return fmt.Errorf("a STRING is not written as a number (:%s)", r.SetType)
	}
	return nil
}

// Code writes the address.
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

// Why a point has no value: the agent does not have it, or says that its
// sensor has none to give.
var (
	ErrNoSuchObject = errors.New("the agent has no such object")
	ErrSensorFailed = errors.New("the agent says that the sensor does not work")
	ErrSensorRange  = errors.New("the agent says that the value is beyond what the sensor can measure")
)

// absent says whether an answer is that there is nothing at the OID.
func absent(p *gosnmp.SnmpPDU) bool {
	return p.Type == gosnmp.NoSuchObject || p.Type == gosnmp.NoSuchInstance || p.Type == gosnmp.EndOfMibView
}

// Value is what an agent answered, as the runtime takes it for a tag of type
// dt: whole numbers with all their digits, and the text of an object that
// sends its number as text. A BOOL is true for 1: TruthValue says 2 for false,
// and so do the states of the interfaces (up, down).
func Value(p *gosnmp.SnmpPDU, ref PointRef, dt models.DataType) (interface{}, error) {
	if absent(p) {
		return nil, ErrNoSuchObject
	}
	if p.Value == nil {
		return nil, errors.New("the agent answered without a value")
	}
	if p.Type == gosnmp.OctetString && dt.Kind == models.KindBool || dt.Kind == models.KindString && ref.Factor == 1 {
		return Text(p), nil
	}
	n, ok := exact(p)
	switch {
	case !ok:
		return Text(p), nil // the runtime says that it is not a number
	case dt.Kind == models.KindBool:
		return n.Cmp(big.NewRat(1, 1)) == 0, nil
	}
	n.Mul(n, decimal(ref.Factor))
	switch whole := n.Num(); {
	case !n.IsInt():
	case whole.IsInt64():
		return whole.Int64(), nil
	case whole.IsUint64():
		return whole.Uint64(), nil
	}
	f, _ := n.Float64()
	return f, nil
}

// exact is a number without what a float64 makes of it: 2304 times 0.1 is
// 230.4, and a counter keeps its last digits.
func exact(p *gosnmp.SnmpPDU) (*big.Rat, bool) {
	switch v := p.Value.(type) {
	case []byte:
		s := strings.TrimSpace(string(v))
		if f, err := strconv.ParseFloat(s, 64); err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, false
		}
		return new(big.Rat).SetString(s)
	case float32:
		return new(big.Rat).SetString(strconv.FormatFloat(float64(v), 'g', -1, 32))
	case float64:
		return new(big.Rat).SetString(strconv.FormatFloat(v, 'g', -1, 64))
	case string: // an address, an OID
		return nil, false
	}
	return new(big.Rat).SetInt(gosnmp.ToBigInt(p.Value)), true
}

// decimal is a number as it was written: 0.1 is one tenth.
func decimal(f float64) *big.Rat {
	r, _ := new(big.Rat).SetString(strconv.FormatFloat(f, 'g', -1, 64))
	return r
}

// Text is a value as text: a string as it is, bytes as 00:1B:2C.
func Text(p *gosnmp.SnmpPDU) string {
	switch v := p.Value.(type) {
	case nil:
		return ""
	case []byte:
		if printable(v) {
			return strings.TrimRight(string(v), "\x00")
		}
		return hexString(v)
	case string:
		return strings.TrimPrefix(v, ".")
	case float32:
		return strconv.FormatFloat(float64(v), 'f', -1, 32)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return fmt.Sprint(p.Value)
}

func printable(b []byte) bool {
	s := strings.TrimRight(string(b), "\x00")
	return utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return r < ' ' && r != '\t' && r != '\n' && r != '\r' })
}

func hexString(b []byte) string {
	return strings.ReplaceAll(strings.TrimSpace(fmt.Sprintf("% X", b)), " ", ":")
}

// TypeName is the type of an object, as the MIBs write it.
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
	case gosnmp.Uinteger32:
		return "UInteger32"
	case gosnmp.OpaqueFloat, gosnmp.OpaqueDouble, gosnmp.Opaque:
		return "Opaque"
	}
	return t.String() // Counter32, Gauge32, TimeTicks, Counter64
}

// encode makes the variable that sets the object to value: in the type the
// address names, else in the one the object has now.
//
//nolint:gocyclo // one type after the other
func (r PointRef) encode(dt models.DataType, now *gosnmp.SnmpPDU, value interface{}) (gosnmp.SnmpPDU, error) {
	p := gosnmp.SnmpPDU{Name: r.OID, Type: now.Type}
	switch r.SetType {
	case "int":
		p.Type = gosnmp.Integer
	case "uint":
		p.Type = gosnmp.Gauge32
	case "string":
		p.Type = gosnmp.OctetString
	}
	if on, ok := value.(bool); ok {
		if p.Type == gosnmp.OctetString {
			return p, errors.New("the object is text: write it with a STRING tag")
		}
		value = 2
		if r.SetType == "bool01" {
			value = 0
		}
		if on {
			value = 1
		}
	}
	switch p.Type {
	case gosnmp.OctetString:
		return r.encodeText(p, now, value)
	case gosnmp.IPAddress, gosnmp.ObjectIdentifier:
		p.Value = fmt.Sprint(value)
		return p, nil
	}
	n, ok := models.Number(value)
	if !ok || math.IsNaN(n) || math.IsInf(n, 0) {
		return p, fmt.Errorf("the object is a number (%s), and %q is not", TypeName(p.Type), value)
	}
	n = r.divide(n)
	whole := math.Round(n)
	fits := func(lo, hi float64) error {
		// The scaling of the tag may have left its rounding in the value.
		if math.Abs(n-whole) > 1e-6*math.Max(1, math.Abs(n)) {
			return fmt.Errorf("the object holds whole numbers: %v is between two of them", value)
		}
		if whole < lo || whole > hi {
			return fmt.Errorf("%v does not fit the object, a %s", value, TypeName(p.Type))
		}
		return nil
	}
	switch p.Type {
	case gosnmp.Integer:
		p.Value = int(whole)
		return p, fits(math.MinInt32, math.MaxInt32)
	case gosnmp.Gauge32, gosnmp.TimeTicks, gosnmp.Uinteger32:
		err := fits(0, math.MaxUint32)
		if err == nil {
			p.Value = uint32(whole)
		}
		return p, err
	case gosnmp.OpaqueFloat:
		p.Value = float32(n)
		return p, nil
	case gosnmp.OpaqueDouble:
		p.Value = n
		return p, nil
	}
	return p, fmt.Errorf("an object of type %s is not written", TypeName(p.Type))
}

// divide undoes the factor: 49.9 divided by 0.1 is 499.
func (r PointRef) divide(n float64) float64 {
	f, _ := new(big.Rat).Quo(decimal(n), decimal(r.Factor)).Float64()
	return f
}

func (r PointRef) encodeText(p gosnmp.SnmpPDU, now *gosnmp.SnmpPDU, value interface{}) (gosnmp.SnmpPDU, error) {
	s, isText := value.(string)
	if !isText {
		n, _ := models.Number(value)
		s = strconv.FormatFloat(r.divide(n), 'f', -1, 64)
	}
	p.Value = s
	if b, ok := now.Value.([]byte); ok && !printable(b) {
		// What is read as 00:1B:2C is written as such.
		bytes, err := hex.DecodeString(strings.ReplaceAll(s, ":", ""))
		if err != nil {
			return p, fmt.Errorf("the object holds bytes: write them as %s", hexString(b))
		}
		p.Value = bytes
	}
	return p, nil
}
