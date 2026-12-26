package knx

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os/exec"
	"slices"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/knx/knxtest"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

func payload(wire string) Payload {
	b, err := hex.DecodeString(wire)
	if err != nil {
		panic(err)
	}
	return Payload{Data: b}
}

func bits(n byte) Payload { return Payload{Small: true, Bits: n} }

func same(a, b Payload) bool {
	return a.Small == b.Small && a.Bits == b.Bits && slices.Equal(a.Data, b.Data)
}

// The values and their bytes are from the specification's document of the
// datapoint types.
func TestDatapointTypes(t *testing.T) {
	for _, c := range []struct {
		dpt   string
		value interface{}
		wire  Payload
	}{
		{"1.001", true, bits(1)}, {"1.001", false, bits(0)}, {"2.001", int64(3), bits(3)}, {"3.007", int64(9), bits(9)},
		{"5.001", 0.0, payload("00")}, {"5.001", 50.0, payload("80")}, {"5.001", 100.0, payload("ff")}, {"5.001", 0.4, payload("01")},
		{"5.003", 360.0, payload("ff")}, {"5.004", int64(255), payload("ff")}, {"5.010", int64(200), payload("c8")}, {"5.006", int64(4), payload("04")},
		{"6.001", int64(-128), payload("80")}, {"6.010", int64(-100), payload("9c")}, {"6.020", int64(0xF1), payload("f1")},
		{"7.001", int64(60000), payload("ea60")}, {"7.003", int64(0), payload("0000")}, {"7.003", 655350.0, payload("ffff")}, {"7.004", 100.0, payload("0001")},
		{"8.001", int64(-30000), payload("8ad0")}, {"8.003", -10.0, payload("ffff")}, {"8.010", 100.0, payload("2710")}, {"8.010", -327.68, payload("8000")},
		{"9.001", 21.5, payload("0c33")}, {"9.001", -5.2, payload("85f8")}, {"9.001", 0.0, payload("0000")}, {"9.001", -30.0, payload("8a24")},
		{"9.004", 1234.56, payload("3789")}, {"9.004", 670433.28, payload("7ffe")}, {"9.004", -671088.64, payload("f800")},
		{"10.001", "Mon 08:30:15", payload("281e0f")}, {"10.001", "23:59:59", payload("173b3b")},
		{"11.001", "2026-12-24", payload("180c1a")}, {"11.001", "1990-01-01", payload("01015a")},
		{"12.001", int64(4000000000), payload("ee6b2800")}, {"13.001", int64(-2000000000), payload("88ca6c00")}, {"13.002", 1.5, payload("00003a98")},
		{"14.056", float32(1234.5), payload("449a5000")}, {"16.000", "KNX is OK", payload("4b4e58206973204f4b0000000000")},
		{"16.001", "Caffè", payload("43616666e8000000000000000000")}, {"17.001", int64(5), payload("04")}, {"17.001", int64(64), payload("3f")},
		{"18.001", int64(1), payload("00")}, {"18.001", int64(129), payload("80")}, {"20.102", int64(3), payload("03")}, {"21.001", int64(5), payload("05")},
		{"22.101", int64(0x8001), payload("8001")}, {"29.010", int64(math.MinInt64 + 1), payload("8000000000000001")}, {"232.600", int64(0xFF8000), payload("ff8000")},
	} {
		d, err := ParseDPT(c.dpt)
		if err != nil {
			t.Error(err)
			continue
		}
		if step := d.format().step; step != 1 && c.value == int64(0) {
			c.value = 0.0
		}
		if p, err := d.Encode(c.value); err != nil || !same(p, c.wire) {
			t.Errorf("%s %v travels as %x/%x %v, want %x/%x", c.dpt, c.value, p.Bits, p.Data, err, c.wire.Bits, c.wire.Data)
		}
		if v, err := d.Decode(c.wire); err != nil || v != c.value {
			t.Errorf("%s %x/%x is %v (%T) %v, want %v (%T)", c.dpt, c.wire.Bits, c.wire.Data, v, v, err, c.value, c.value)
		}
	}
	// The date and time carries a day of the week, and flags of its own.
	moment := DPT{19, 1}
	if p, err := moment.Encode("2026-12-24 08:30:15"); err != nil || !same(p, payload("7e0c18881e0f2000")) {
		t.Errorf("date and time %x %v", p.Data, err)
	}
	if v, err := moment.Decode(payload("7e0c18881e0f2080")); err != nil || v != "2026-12-24 08:30:15" {
		t.Errorf("date and time %v %v", v, err)
	}
}

func TestInvalidValues(t *testing.T) {
	// The code of a broken sensor is not 670760.96 °C.
	for _, d := range []DPT{{9, 1}, {9, 4}, {8, 10}} {
		if v, err := d.Decode(payload("7fff")); !errors.Is(err, ErrNoValue) {
			t.Errorf("%s 7FFF is %v %v", d, v, err)
		}
	}
	if v, err := (DPT{7, 1}).Decode(payload("7fff")); err != nil || v != int64(0x7FFF) {
		t.Errorf("7.001 7FFF is %v %v", v, err)
	}
	for _, c := range []struct {
		dpt  DPT
		wire Payload
	}{{DPT{5, 10}, payload("0102")}, {DPT{5, 10}, bits(1)}, {DPT{1, 1}, payload("01")}, {DPT{9, 1}, payload("0c")}, {DPT{14, 56}, payload("0c33")}} {
		if v, err := c.dpt.Decode(c.wire); !errors.Is(err, ErrOtherType) {
			t.Errorf("%s from %x/%x is %v %v", c.dpt, c.wire.Bits, c.wire.Data, v, err)
		}
	}
	for _, c := range []struct {
		dpt  DPT
		wire string
	}{{DPT{5, 6}, "ff"}, {DPT{10, 1}, "1f0000"}, {DPT{11, 1}, "1f021a"}, {DPT{19, 1}, "7e0c18881e0f8000"}, {DPT{19, 1}, "7e0c18881e0f1000"}} {
		if v, err := c.dpt.Decode(payload(c.wire)); err == nil {
			t.Errorf("%s from %s is %v", c.dpt, c.wire, v)
		}
	}
	for _, c := range []struct {
		dpt   DPT
		value interface{}
	}{
		{DPT{9, 1}, 670760.96}, {DPT{9, 1}, "x"}, {DPT{9, 1}, nil}, {DPT{9, 1}, math.NaN()}, {DPT{5, 1}, 101.0}, {DPT{5, 1}, -1.0}, {DPT{5, 10}, 1.5},
		{DPT{5, 10}, 256.0}, {DPT{17, 1}, 0.0}, {DPT{17, 1}, 65.0}, {DPT{18, 1}, 100.0}, {DPT{1, 1}, 1.0}, {DPT{14, 0}, 1e39}, {DPT{8, 10}, 327.68},
		{DPT{16, 0}, "Caffè"}, {DPT{16, 1}, "fifteen letters"}, {DPT{10, 1}, "25:00:00"}, {DPT{10, 1}, "Dom 08:00:00"}, {DPT{11, 1}, "24/12/2026"}, {DPT{11, 1}, "2099-01-01"},
	} {
		if p, err := c.dpt.Encode(c.value); err == nil {
			t.Errorf("%s %v travels as %x", c.dpt, c.value, p.Data)
		}
	}
}

// Every value of the two-byte float comes back, and what is between two of
// them goes to the nearest one.
func TestTwoByteFloat(t *testing.T) {
	for n := range uint16(0xFFFF) {
		if n == 0x7FFF {
			continue
		}
		v := decodeFloat16(n)
		if back, err := encodeFloat16(v); err != nil || decodeFloat16(back) != v {
			t.Fatalf("%04x is %v, that travels as %04x %v", n, v, back, err)
		}
	}
	for _, x := range []float64{-0.001, 0.004, 20.474, 20.476, -20.484, -20.49, 1234.567, -99999} {
		n, err := encodeFloat16(x)
		if off := math.Abs(decodeFloat16(n) - x); err != nil || off > 0.005001 && off > math.Abs(x)/2000 {
			t.Errorf("%v travels as %04x, that is %v (%v)", x, n, decodeFloat16(n), err)
		}
	}
}

const numbers = `
import json, math
from xknx.dpt import DPTArray, DPTBase, DPTNumeric
from xknx.exceptions import ConversionError
def all(c):
    for s in c.__subclasses__():
        yield s
        yield from all(s)
for c in all(DPTBase):
    if not issubclass(c, DPTNumeric) or not c.dpt_main_number or c.dpt_sub_number is None or c.dpt_sub_number >= 60000:
        continue
    for i in range(52):
        wire = ((256 ** c.payload_length - 1) * i // 51).to_bytes(c.payload_length, "big")
        try:
            value = c.from_knx(DPTArray(wire))
        except ConversionError:
            continue
        if math.isfinite(value):
            print(json.dumps({"main": c.dpt_main_number, "sub": c.dpt_sub_number, "value": value, "wire": wire.hex()}))
`

// Every numeric type of xknx, over all its range.
func TestNumbersAgainstXKNX(t *testing.T) {
	out, err := exec.CommandContext(t.Context(), knxtest.Python(t), "-c", numbers).Output()
	if err != nil {
		t.Fatal(err)
	}
	// Where xknx and the specification differ: 13.002 has steps of 0.0001 m³/h,
	// xknx makes them of 1.
	tested := map[DPT]bool{}
	for dec := json.NewDecoder(bytes.NewReader(out)); dec.More(); {
		var x struct {
			Main, Sub int
			Value     float64
			Wire      string
		}
		if err := dec.Decode(&x); err != nil {
			t.Fatal(err)
		}
		d := DPT{x.Main, x.Sub}
		if d == (DPT{13, 2}) {
			continue
		}
		v, err := d.Decode(payload(x.Wire))
		if errors.Is(err, ErrNoValue) {
			continue
		}
		got, _ := models.Number(v)
		near := 1e-6 * math.Abs(x.Value)
		if x.Main == 5 {
			near = 1 // xknx rounds a percentage and an angle to a whole number
		}
		if err != nil || math.Abs(got-x.Value) > near {
			t.Errorf("%s %s is %v %v, xknx says %v", d, x.Wire, v, err, x.Value)
		}
		if p, err := d.Encode(v); err != nil || (!same(p, payload(x.Wire)) && x.Main != 9) { // a two-byte float has several forms
			t.Errorf("%s %v travels as %x %v, xknx reads it from %s", d, v, p.Data, err, x.Wire)
		}
		tested[d] = true
	}
	if len(tested) < 130 {
		t.Errorf("only %d types tested", len(tested))
	}
}
