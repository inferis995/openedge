package knx

import (
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// DPT is a datapoint type, main.sub: 9.001 is a temperature in °C.
type DPT struct{ Main, Sub int }

// ParseDPT reads "9.001", "9.1", "9", "DPT-9", "DPST-9-1" (the ETS forms).
func ParseDPT(s string) (DPT, error) {
	t := strings.ToUpper(strings.TrimSpace(s))
	var main, sub string
	switch {
	case strings.HasPrefix(t, "DPST-"):
		main, sub, _ = strings.Cut(t[5:], "-")
	case strings.HasPrefix(t, "DPT-"):
		main, sub, _ = strings.Cut(t[4:], "-")
	default:
		main, sub, _ = strings.Cut(t, ".")
	}
	m, err := strconv.Atoi(main)
	if err != nil || m <= 0 {
		return DPT{}, fmt.Errorf("datapoint type %q: want e.g. 9.001", s)
	}
	d := DPT{Main: m}
	if sub != "" {
		if d.Sub, err = strconv.Atoi(sub); err != nil || d.Sub < 0 {
			return DPT{}, fmt.Errorf("datapoint type %q: want e.g. 9.001", s)
		}
	}
	if !d.Supported() {
		return DPT{}, fmt.Errorf("datapoint type %s is not supported (1, 5, 6, 7, 8, 9, 12, 13, 14, 17, 20)", d)
	}
	return d, nil
}

// String is "9.001".
func (d DPT) String() string { return fmt.Sprintf("%d.%03d", d.Main, d.Sub) }

// Supported reports whether the type is one this package encodes.
func (d DPT) Supported() bool {
	switch d.Main {
	case 1, 5, 6, 7, 8, 9, 12, 13, 14, 17, 20:
		return true
	}
	return false
}

// DataType is the tag data type that holds the type's values.
func (d DPT) DataType() string {
	switch d.Main {
	case 1:
		return "BOOL"
	case 5:
		if d.Sub == 1 || d.Sub == 3 {
			return "REAL"
		}
		return "INT"
	case 6, 7, 8, 17, 20:
		return "INT"
	case 13:
		return "DINT"
	}
	return "REAL" // 9, 12 (to 4e9, beyond DINT) and 14
}

// units of the common subtypes.
var dptUnits = map[DPT]string{
	{5, 1}: "%", {5, 3}: "°", {7, 12}: "mA", {7, 13}: "lx", {8, 10}: "%",
	{9, 1}: "°C", {9, 2}: "K", {9, 4}: "lx", {9, 5}: "m/s", {9, 6}: "Pa", {9, 7}: "%",
	{9, 8}: "ppm", {9, 20}: "mV", {9, 21}: "mA", {9, 24}: "kW", {9, 27}: "°F", {9, 28}: "km/h",
	{12, 1}: "", {13, 10}: "Wh", {13, 13}: "kWh",
	{14, 19}: "A", {14, 27}: "V", {14, 33}: "Hz", {14, 56}: "W", {14, 68}: "°C", {14, 76}: "m³",
}

// Unit is the engineering unit of the type, or "".
func (d DPT) Unit() string { return dptUnits[d] }

// Payload is a group telegram's data: up to six bits carried in the APCI
// byte itself (Small), or bytes after it.
type Payload struct {
	Small bool
	Bits  byte
	Data  []byte
}

// Encode turns a value (bool or number) into the type's payload.
func (d DPT) Encode(v interface{}) (Payload, error) {
	if d.Main == 1 {
		b, err := boolOf(v)
		if err != nil {
			return Payload{}, err
		}
		p := Payload{Small: true}
		if b {
			p.Bits = 1
		}
		return p, nil
	}
	f, err := numberOf(v)
	if err != nil {
		return Payload{}, err
	}
	switch d.Main {
	case 5:
		return d.encode5(f)
	case 6:
		return intPayload(f, math.MinInt8, math.MaxInt8, 1)
	case 7:
		return intPayload(f, 0, math.MaxUint16, 2)
	case 8:
		return intPayload(f, math.MinInt16, math.MaxInt16, 2)
	case 9:
		b, err := encodeFloat16(f)
		return Payload{Data: b}, err
	case 12:
		return intPayload(f, 0, math.MaxUint32, 4)
	case 13:
		return intPayload(f, math.MinInt32, math.MaxInt32, 4)
	case 14:
		if f > math.MaxFloat32 || f < -math.MaxFloat32 {
			return Payload{}, fmt.Errorf("%v out of range of a 4-byte float", f)
		}
		b := make([]byte, 4)
		binary.BigEndian.PutUint32(b, math.Float32bits(float32(f)))
		return Payload{Data: b}, nil
	case 17:
		// Scenes 1-64 travel as 0-63.
		return intPayload(f-1, 0, 63, 1)
	case 20:
		return intPayload(f, 0, 255, 1)
	}
	return Payload{}, fmt.Errorf("datapoint type %s is not supported", d)
}

func (d DPT) encode5(f float64) (Payload, error) {
	switch d.Sub {
	case 1: // 0-100 %
		if f < 0 || f > 100 {
			return Payload{}, fmt.Errorf("%v out of 0-100 %%", f)
		}
		return Payload{Data: []byte{byte(math.Round(f * 255 / 100))}}, nil
	case 3: // 0-360 °
		if f < 0 || f > 360 {
			return Payload{}, fmt.Errorf("%v out of 0-360°", f)
		}
		return Payload{Data: []byte{byte(math.Round(f * 255 / 360))}}, nil
	}
	return intPayload(f, 0, 255, 1)
}

func intPayload(f, low, high float64, size int) (Payload, error) {
	if f != math.Trunc(f) || f < low || f > high {
		return Payload{}, fmt.Errorf("%v must be a whole number from %v to %v", f, low, high)
	}
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, uint64(int64(f)))
	return Payload{Data: b[8-size:]}, nil
}

// encodeFloat16 is the KNX two-byte float: 0.01·M·2^E, M 12-bit two's
// complement, E 0-15.
func encodeFloat16(f float64) ([]byte, error) {
	if f < -671088.64 || f > 670760.96 {
		return nil, fmt.Errorf("%v out of range of a 2-byte float", f)
	}
	v := f * 100
	exp := 0
	for v < -2048 || v > 2047 {
		v /= 2
		exp++
	}
	m := int(math.Round(v))
	if m > 2047 { // rounding pushed it over: one more halving
		m = int(math.Round(v / 2))
		exp++
	}
	msb := byte(exp<<3) | byte((m>>8)&0x07)
	if f < 0 {
		msb |= 0x80
	}
	return []byte{msb, byte(m)}, nil
}

func decodeFloat16(b []byte) float64 {
	exp := int(b[0]>>3) & 0x0F
	m := int(b[0]&0x07)<<8 | int(b[1])
	if b[0]&0x80 != 0 {
		m -= 2048
	}
	v := 0.01 * float64(m) * math.Pow(2, float64(exp))
	return math.Round(v*100) / 100
}

// Decode reads a payload in the type: bool for 1.x, float64 for 5.001,
// 5.003, 9.x, 12.x and 14.x, int64 otherwise.
func (d DPT) Decode(p Payload) (interface{}, error) {
	if d.Main == 1 {
		if p.Small {
			return p.Bits&0x01 != 0, nil
		}
		if len(p.Data) == 1 {
			return p.Data[0]&0x01 != 0, nil
		}
		return nil, fmt.Errorf("%w: %s wants one bit", ErrMalformed, d)
	}
	sizes := map[int]int{5: 1, 6: 1, 7: 2, 8: 2, 9: 2, 12: 4, 13: 4, 14: 4, 17: 1, 20: 1}
	size, ok := sizes[d.Main]
	if !ok {
		return nil, fmt.Errorf("datapoint type %s is not supported", d)
	}
	if len(p.Data) != size {
		return nil, fmt.Errorf("%w: %s wants %d bytes, got %d", ErrMalformed, d, size, len(p.Data))
	}
	b := p.Data
	switch d.Main {
	case 5:
		switch d.Sub {
		case 1:
			return math.Round(float64(b[0]) * 100 / 255), nil
		case 3:
			return math.Round(float64(b[0]) * 360 / 255), nil
		}
		return int64(b[0]), nil
	case 6:
		return int64(int8(b[0])), nil
	case 7:
		return int64(binary.BigEndian.Uint16(b)), nil
	case 8:
		return int64(int16(binary.BigEndian.Uint16(b))), nil
	case 9:
		return decodeFloat16(b), nil
	case 12:
		return float64(binary.BigEndian.Uint32(b)), nil
	case 13:
		return int64(int32(binary.BigEndian.Uint32(b))), nil
	case 14:
		f := math.Float32frombits(binary.BigEndian.Uint32(b))
		// The shortest decimal that is this float32.
		v, _ := strconv.ParseFloat(strconv.FormatFloat(float64(f), 'g', -1, 32), 64)
		return v, nil
	case 17:
		return int64(b[0]&0x3F) + 1, nil
	}
	return int64(b[0]), nil // 20
}

func boolOf(v interface{}) (bool, error) {
	switch x := v.(type) {
	case bool:
		return x, nil
	case float64:
		return x != 0, nil
	case int:
		return x != 0, nil
	case int64:
		return x != 0, nil
	case string:
		b, err := strconv.ParseBool(x)
		if err != nil {
			return false, fmt.Errorf("%q is not true/false", x)
		}
		return b, nil
	}
	return false, fmt.Errorf("%v is not true/false", v)
}

func numberOf(v interface{}) (float64, error) {
	var f float64
	switch x := v.(type) {
	case float64:
		f = x
	case float32:
		f = float64(x)
	case int:
		f = float64(x)
	case int64:
		f = float64(x)
	case bool:
		if x {
			f = 1
		}
	case string:
		var err error
		if f, err = strconv.ParseFloat(strings.TrimSpace(x), 64); err != nil {
			return 0, fmt.Errorf("%q is not a number", x)
		}
	default:
		return 0, fmt.Errorf("%v is not a number", v)
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("%v is not a number", v)
	}
	return f, nil
}
