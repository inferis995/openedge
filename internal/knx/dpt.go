package knx

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// ErrNoValue is the code by which a device says that it has no valid value:
// its sensor is broken, or has not measured yet.
var ErrNoValue = errors.New("the device sends the code for invalid data (7FFF)")

// ErrOtherType is a value whose length is not that of the datapoint type.
var ErrOtherType = errors.New("the address carries another datapoint type")

// DPT is a datapoint type, main.sub: 9.001 is a temperature in °C. Sub 0 is
// the main type alone, as ETS gives it when the project says no more.
type DPT struct{ Main, Sub int }

// kind is a way to write a value in bits.
type kind int

const (
	boolean kind = iota
	unsigned
	signed
	float16
	float32bits
	scene    // the number of a scene, one less on the bus
	text     // 14 characters
	clock    // day of the week, hour, minute, second
	calendar // day, month, year
	moment   // both, with what of them is valid
)

// format is how the values of a type travel.
type format struct {
	kind kind
	// bits is how many. Up to 6 they share a byte with the telegram's service.
	bits int
	// step is what one unit is worth on the bus, when it is not 1.
	step float64
}

var byMain = map[int]format{
	1: {kind: boolean, bits: 1}, 2: {kind: unsigned, bits: 2}, 3: {kind: unsigned, bits: 4},
	5: {kind: unsigned, bits: 8}, 6: {kind: signed, bits: 8}, 7: {kind: unsigned, bits: 16},
	8: {kind: signed, bits: 16}, 9: {kind: float16, bits: 16}, 10: {kind: clock, bits: 24},
	11: {kind: calendar, bits: 24}, 12: {kind: unsigned, bits: 32}, 13: {kind: signed, bits: 32},
	14: {kind: float32bits, bits: 32}, 16: {kind: text, bits: 112}, 17: {kind: scene, bits: 8},
	18: {kind: scene, bits: 8}, 19: {kind: moment, bits: 64}, 20: {kind: unsigned, bits: 8},
	21: {kind: unsigned, bits: 8}, 22: {kind: unsigned, bits: 16}, 29: {kind: signed, bits: 64},
	232: {kind: unsigned, bits: 24},
}

// The types whose step is not that of their main type.
var steps = map[DPT]float64{
	{5, 1}: 100.0 / 255, {5, 3}: 360.0 / 255, {7, 3}: 10, {7, 4}: 100, {8, 3}: 10, {8, 4}: 100,
	{8, 10}: 0.01, {13, 2}: 0.0001,
}

func (d DPT) format() format {
	f := byMain[d.Main]
	if f.step = steps[d]; f.step == 0 {
		f.step = 1
	}
	if d == (DPT{6, 20}) {
		f.kind = unsigned // flags, not a number
	}
	return f
}

// ParseDPT reads "9.001", "9.1", "9", and as ETS exports them "DPST-9-1" and
// "DPT-9".
func ParseDPT(s string) (DPT, error) {
	t := strings.ToUpper(strings.TrimSpace(s))
	sep := "."
	for _, prefix := range []string{"DPST-", "DPT-"} {
		if rest, ok := strings.CutPrefix(t, prefix); ok {
			t, sep = rest, "-"
			break
		}
	}
	main, sub, hasSub := strings.Cut(t, sep)
	m, err := strconv.ParseUint(main, 10, 16)
	var n uint64
	if err == nil && hasSub {
		n, err = strconv.ParseUint(sub, 10, 16)
	}
	if err != nil {
		return DPT{}, fmt.Errorf("%q is not a datapoint type: write it as 9.001", s)
	}
	d := DPT{int(m), int(n)}
	if _, ok := byMain[d.Main]; !ok {
		return DPT{}, fmt.Errorf("datapoint type %s is not supported (the main types are 1-3, 5-14, 16-22, 29 and 232)", d)
	}
	return d, nil
}

// String is "9.001".
func (d DPT) String() string { return fmt.Sprintf("%d.%03d", d.Main, d.Sub) }

// limits are the least and the greatest value of a number.
func (d DPT) limits() (low, high float64) {
	switch f := d.format(); {
	case d == DPT{5, 6}:
		return 0, 254
	case d.Main == 17:
		return 1, 64
	case d.Main == 18:
		return 1, 192
	case f.kind == signed:
		return -math.Ldexp(f.step, f.bits-1), (math.Ldexp(1, f.bits-1) - 1) * f.step
	default:
		return 0, (math.Ldexp(1, f.bits) - 1) * f.step
	}
}

// DataType is the tag data type that holds the type's values.
func (d DPT) DataType() string {
	for _, name := range []string{"BOOL", "STRING", "INT", "UINT", "DINT", "UDINT", "LINT"} {
		if dt, _ := models.ParseDataType(name); d.Check(dt) == nil {
			return name
		}
	}
	return "REAL"
}

// Check says whether a tag of a data type can hold the type's values.
func (d DPT) Check(dt models.DataType) error {
	var ok bool
	var want string
	switch f := d.format(); {
	case f.kind == boolean:
		ok, want = dt.Kind == models.KindBool, "is on or off: the tag's type is BOOL"
	case f.kind >= text:
		ok, want = dt.Kind == models.KindString, "is read as a text: the tag's type is STRING"
	case f.kind == float16, f.kind == float32bits, f.step != math.Trunc(f.step):
		ok, want = dt.Kind == models.KindFloat, "has decimals: the tag's type is REAL"
	default:
		low, high := d.limits()
		ok = dt.Kind == models.KindFloat || (dt.Integer() && dt.Min <= low && dt.Max >= high)
		want = fmt.Sprintf("goes from %.0f to %.0f: the tag's type is one that holds them, or REAL", low, high)
	}
	if !ok {
		return fmt.Errorf("datapoint type %s %s, not %s", d, want, dt.Name)
	}
	return nil
}

var units = map[DPT]string{
	{5, 1}: "%", {5, 3}: "°", {5, 4}: "%", {6, 1}: "%",
	{7, 2}: "ms", {7, 3}: "ms", {7, 4}: "ms", {7, 5}: "s", {7, 6}: "min", {7, 7}: "h",
	{7, 11}: "mm", {7, 12}: "mA", {7, 13}: "lx", {7, 600}: "K",
	{8, 2}: "ms", {8, 3}: "ms", {8, 4}: "ms", {8, 5}: "s", {8, 6}: "min", {8, 7}: "h", {8, 10}: "%", {8, 11}: "°", {8, 12}: "m",
	{9, 1}: "°C", {9, 2}: "K", {9, 3}: "K/h", {9, 4}: "lx", {9, 5}: "m/s", {9, 6}: "Pa", {9, 7}: "%", {9, 8}: "ppm",
	{9, 9}: "m³/h", {9, 10}: "s", {9, 11}: "ms", {9, 20}: "mV", {9, 21}: "mA", {9, 22}: "W/m²", {9, 23}: "K/%",
	{9, 24}: "kW", {9, 25}: "l/h", {9, 26}: "l/m²", {9, 27}: "°F", {9, 28}: "km/h", {9, 29}: "g/m³", {9, 30}: "µg/m³",
	{12, 100}: "s", {12, 101}: "min", {12, 102}: "h", {12, 1200}: "l", {12, 1201}: "m³",
	{13, 2}: "m³/h", {13, 10}: "Wh", {13, 11}: "VAh", {13, 12}: "varh", {13, 13}: "kWh", {13, 14}: "kVAh",
	{13, 15}: "kvarh", {13, 16}: "MWh", {13, 100}: "s", {13, 1200}: "l", {13, 1201}: "m³",
	{14, 7}: "°", {14, 10}: "m²", {14, 17}: "kg/m³", {14, 19}: "A", {14, 27}: "V", {14, 28}: "V", {14, 31}: "J", {14, 32}: "N",
	{14, 33}: "Hz", {14, 36}: "W", {14, 37}: "J", {14, 38}: "Ω", {14, 39}: "m", {14, 51}: "kg", {14, 52}: "kg/s", {14, 55}: "°",
	{14, 56}: "W", {14, 58}: "Pa", {14, 60}: "Ω", {14, 65}: "m/s", {14, 68}: "°C", {14, 69}: "K", {14, 70}: "K", {14, 74}: "s",
	{14, 75}: "Nm", {14, 76}: "m³", {14, 77}: "m³/s", {14, 79}: "J", {14, 80}: "VA", {14, 1200}: "m³/h", {14, 1201}: "l/s",
	{29, 10}: "Wh", {29, 11}: "VAh", {29, 12}: "varh",
}

// Unit is the engineering unit of the type, or "".
func (d DPT) Unit() string { return units[d] }

// Payload is a group telegram's data: up to six bits carried in the byte of
// the service itself (Small), or bytes after it.
type Payload struct {
	Small bool
	Bits  byte
	Data  []byte
}

// payload puts the low bits of a number in as many as the type has.
func (f format) payload(n uint64) Payload {
	b := binary.BigEndian.AppendUint64(nil, n)
	if f.bits <= 6 {
		return Payload{Small: true, Bits: b[7]}
	}
	return Payload{Data: b[8-f.bits/8:]}
}

// Encode turns a tag's value into the type's payload.
func (d DPT) Encode(v interface{}) (Payload, error) {
	f := d.format()
	switch f.kind {
	case boolean:
		b, ok := v.(bool)
		if !ok {
			return Payload{}, fmt.Errorf("%v is not true or false", v)
		}
		if b {
			return f.payload(1), nil
		}
		return f.payload(0), nil
	case text, clock, calendar, moment:
		data, err := d.encodeText(fmt.Sprint(v))
		return Payload{Data: data}, err
	}
	x, ok := models.Number(v)
	if !ok || math.IsNaN(x) || math.IsInf(x, 0) {
		return Payload{}, fmt.Errorf("%v is not a number", v)
	}
	switch f.kind {
	case float16:
		n, err := encodeFloat16(x)
		return f.payload(uint64(n)), err
	case float32bits:
		if math.Abs(x) > math.MaxFloat32 {
			return Payload{}, fmt.Errorf("%v is too large for datapoint type %s", v, d)
		}
		return f.payload(uint64(math.Float32bits(float32(x)))), nil
	}
	if f.step == 1 && x != math.Trunc(x) {
		return Payload{}, fmt.Errorf("%v: datapoint type %s holds whole numbers", v, d)
	}
	if low, high := d.limits(); x < low || x > high || (d.Main == 18 && x > 64 && x < 129) {
		return Payload{}, fmt.Errorf("%v: datapoint type %s goes from %v to %v", v, d, low, high)
	}
	n, whole := v.(int64) // beyond 2^53 a float64 has not all the digits
	if !whole || f.step != 1 {
		n = int64(math.Round(x / f.step))
	}
	if f.kind == scene {
		n--
	}
	return f.payload(uint64(n)), nil
}

// encodeFloat16 is the KNX two-byte float: 0.01·M·2^E, M in 12 bits with its
// sign, E from 0 to 15. 7FFF is not a value: it says that there is none.
func encodeFloat16(x float64) (uint16, error) {
	const low, high = -671088.64, 670433.28
	if x < low || x > high {
		return 0, fmt.Errorf("%v: a two-byte float goes from %v to %v", x, low, high)
	}
	exp := 0
	m := math.Round(x * 100)
	for ; m < -2048 || m > 2047; m = math.Round(math.Ldexp(x*100, -exp)) {
		exp++
	}
	n := uint16(exp<<11) | uint16(int(m))&0x07FF
	if m < 0 { // not x: -0.001 is zero, and zero with this bit is -20.48
		n |= 0x8000
	}
	return n, nil
}

func decodeFloat16(n uint16) float64 {
	m := int(n & 0x07FF)
	if n&0x8000 != 0 {
		m -= 2048
	}
	return float64(m<<(n>>11&0x0F)) / 100
}

// Decode reads a payload in the type: a bool, an int64, a float64 (float32 for
// main type 14) or a string.
func (d DPT) Decode(p Payload) (interface{}, error) {
	f := d.format()
	if got := len(p.Data); p.Small != (f.bits <= 6) || (!p.Small && got != f.bits/8) {
		if p.Small {
			return nil, fmt.Errorf("%w: it sends up to 6 bits, and %s is %d bytes", ErrOtherType, d, f.bits/8)
		}
		return nil, fmt.Errorf("%w: it sends %d bytes, and %s is %s", ErrOtherType, got, d, size(f.bits))
	}
	switch f.kind {
	case boolean:
		return p.Bits&1 != 0, nil
	case text, clock, calendar, moment:
		return d.decodeText(p.Data)
	}
	n := uint64(p.Bits) & (1<<f.bits - 1)
	if !p.Small {
		n = binary.BigEndian.Uint64(append(make([]byte, 8-len(p.Data)), p.Data...))
	}
	switch {
	case (f.kind == float16 || d == DPT{8, 10}) && n == 0x7FFF:
		return nil, ErrNoValue
	case d == DPT{5, 6} && n == 255:
		return nil, errors.New("the device sends 255, which is not a tariff")
	case f.kind == float16:
		return decodeFloat16(uint16(n)), nil
	case f.kind == float32bits:
		return math.Float32frombits(uint32(n)), nil
	case d.Main == 17:
		return int64(n&0x3F) + 1, nil
	case d.Main == 18:
		return int64(n&0xBF) + 1, nil // the first bit: learn it, do not recall it
	}
	x := int64(n)
	if f.kind == signed {
		x = x << (64 - f.bits) >> (64 - f.bits)
	}
	if f.step == 1 {
		return x, nil
	}
	return f.shortest(x), nil
}

func size(bits int) string {
	if bits <= 6 {
		return "up to 6 bits"
	}
	return fmt.Sprintf("%d bytes", bits/8)
}

// shortest is the number with the fewest decimals among those that travel as
// n: 50 % travels as 128, which is 50.196 %.
func (f format) shortest(n int64) float64 {
	x := float64(n) * f.step
	for p := 1.0; ; p *= 10 {
		if r := math.Round(x*p) / p; math.Round(r/f.step) == float64(n) {
			return r
		}
	}
}

var weekdays = []string{"", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}

// decodeText reads the types that are shown as a text: "Boiler 2",
// "Mon 08:30:00", "2026-12-24", "2026-12-24 08:30:00".
func (d DPT) decodeText(b []byte) (string, error) {
	if d.Main == 16 {
		var s strings.Builder
		for _, c := range b {
			if c == 0 {
				break
			}
			s.WriteRune(rune(c)) // the first 256 characters of Unicode are ISO 8859-1
		}
		return s.String(), nil
	}
	date := func(year, month, day byte, from int) (string, error) {
		t := time.Date(from+int(year), time.Month(month), int(day), 0, 0, 0, 0, time.UTC)
		if t.Month() != time.Month(month) || t.Day() != int(day) {
			return "", fmt.Errorf("the device sends a date that does not exist (% x)", b)
		}
		return t.Format(time.DateOnly), nil
	}
	hour := func(h, m, s byte) (string, error) {
		if h > 24 || m > 59 || s > 59 || (h == 24 && m+s > 0) {
			return "", fmt.Errorf("the device sends a time that does not exist (% x)", b)
		}
		return fmt.Sprintf("%02d:%02d:%02d", h, m, s), nil
	}
	switch d.Main {
	case 10:
		s, err := hour(b[0]&0x1F, b[1]&0x3F, b[2]&0x3F)
		return strings.TrimSpace(weekdays[b[0]>>5] + " " + s), err
	case 11:
		century := 2000
		if b[2]&0x7F >= 90 {
			century = 1900
		}
		return date(b[2]&0x7F, b[1]&0x0F, b[0]&0x1F, century)
	}
	const fault, noYear, noDate, noTime = 0x80, 0x10, 0x08, 0x02
	if b[6]&(fault|noYear|noDate|noTime) != 0 {
		return "", errors.New("the clock says that its time is not valid")
	}
	day, err := date(b[0], b[1]&0x0F, b[2]&0x1F, 1900)
	if err != nil {
		return "", err
	}
	s, err := hour(b[3]&0x1F, b[4]&0x3F, b[5]&0x3F)
	return day + " " + s, err
}

func (d DPT) encodeText(s string) ([]byte, error) {
	bad := func(want string) ([]byte, error) {
		return nil, fmt.Errorf("%q: datapoint type %s is written as %s", s, d, want)
	}
	switch d.Main {
	case 16:
		b := make([]byte, 0, 14)
		last := rune(0x7F)
		if d.Sub == 1 {
			last = 0xFF
		}
		for _, r := range s {
			if r == 0 || r > last || len(b) == cap(b) {
				return bad("at most 14 characters, without those its alphabet does not have")
			}
			b = append(b, byte(r))
		}
		return b[:14], nil
	case 10:
		day, at, ok := strings.Cut(s, " ")
		if !ok {
			day, at = "", s
		}
		for i, name := range weekdays {
			if t, err := time.Parse(time.TimeOnly, at); err == nil && strings.EqualFold(day, name) {
				return []byte{byte(i<<5 | t.Hour()), byte(t.Minute()), byte(t.Second())}, nil
			}
		}
		return bad("08:30:00 or Mon 08:30:00")
	case 11:
		t, err := time.Parse(time.DateOnly, s)
		if err != nil || t.Year() < 1990 || t.Year() > 2089 {
			return bad("2026-12-24, from 1990 to 2089")
		}
		return []byte{byte(t.Day()), byte(t.Month()), byte(t.Year() % 100)}, nil
	}
	t, err := time.Parse(time.DateTime, s)
	if err != nil || t.Year() < 1900 || t.Year() > 2155 {
		return bad("2026-12-24 08:30:00")
	}
	const noWorkingDay = 0x20
	weekday := (int(t.Weekday())+6)%7 + 1 // Monday is 1
	return []byte{byte(t.Year() - 1900), byte(t.Month()), byte(t.Day()), byte(weekday<<5 | t.Hour()), byte(t.Minute()), byte(t.Second()),
		noWorkingDay, 0}, nil
}
