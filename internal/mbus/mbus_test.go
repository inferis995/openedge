package mbus

import (
	"encoding/hex"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func answer(t *testing.T, raw string) (tg *Telegram, more bool) {
	t.Helper()
	f, err := parseFrame(unhex(t, raw))
	if err != nil {
		t.Fatal(err)
	}
	tg, more, err = parseAnswer(f.ci, f.data)
	if err != nil {
		t.Fatal(err)
	}
	return tg, more
}

// The requests as pyMeterBus sends them.
func TestRequests(t *testing.T) {
	one, err := selectFrame("12345678")
	if err != nil {
		t.Fatal(err)
	}
	some, err := selectFrame("12FFFFFF")
	if err != nil {
		t.Fatal(err)
	}
	for want, got := range map[string][]byte{
		"1040054516":                         shortFrame(cSndNKE, 5),
		"105b056016":                         shortFrame(cReqUD2, 5),
		"107b058016":                         shortFrame(cReqUD2|fcb, 5),
		"680b0b6873fd5278563412ffffffffd216": one,
		"680b0b6873fd52ffffff12ffffffffcd16": some,
	} {
		if h := hex.EncodeToString(got); h != want {
			t.Errorf("%s, want %s", h, want)
		}
	}
}

// The example telegram of EN 13757-3, annex E.
func TestStandardExample(t *testing.T) {
	tg, more := answer(t, "68 1F 1F 68 08 02 72 78 56 34 12 24 40 01 07 55 00 00 00 03 13 15 31 00 DA 02 3B 13 01 8B 60 04 37 18 02 18 16")
	if h := tg.Header; h.ID != "12345678" || h.Manufacturer != "PAD" || h.Version != 1 || h.MediumName != "water" || h.Access != 0x55 || more {
		t.Errorf("header %+v, more %v", h, more)
	}
	check(t, tg.Records, []Record{
		{Key: "0313", Quantity: "volume", Unit: "m³", Value: 12.565},
		{Key: "DA023B", Quantity: "volume_flow", Unit: "m³/h", Value: 0.113, Function: "maximum", Storage: 5},
		{Key: "8B6004", Quantity: "energy", Unit: "kWh", Value: 218.37, Tariff: 2, Subunit: 1},
	})
}

const heatMeter = "68656568080572785634122d2c19042a000000040640e20100041306120f00022bc43b023bd204025a8c02025ea501026106090422e11000000c06785634004406c0d4010084100688130000052e0000484102fd480109046d1e0e453c026c453c0b5a5206f00f01025716"

// A heat meter's answer, read as pyMeterBus reads it (it says the energy in Wh
// and the time in seconds).
func TestHeatMeter(t *testing.T) {
	tg, _ := answer(t, heatMeter)
	check(t, tg.Records, []Record{
		{Quantity: "energy", Unit: "kWh", Value: int64(123456)},
		{Quantity: "volume", Unit: "m³", Value: 987.654},
		{Quantity: "power", Unit: "W", Value: int64(15300)},
		{Quantity: "volume_flow", Unit: "m³/h", Value: 1.234},
		{Quantity: "flow_temperature", Unit: "°C", Value: 65.2},
		{Quantity: "return_temperature", Unit: "°C", Value: 42.1},
		{Quantity: "temperature_difference", Unit: "K", Value: 23.1},
		{Quantity: "on_time", Unit: "h", Value: int64(4321)},
		{Quantity: "energy", Unit: "kWh", Value: int64(345678)},
		{Quantity: "energy", Unit: "kWh", Value: int64(120000), Storage: 1},
		{Quantity: "energy", Unit: "kWh", Value: int64(5000), Tariff: 1},
		{Quantity: "power", Unit: "W", Value: int64(12500)},
		{Quantity: "voltage", Unit: "V", Value: 230.5},
		{Quantity: "datetime", Value: "2026-12-05T14:30", DataType: "STRING"},
		{Quantity: "date", Value: "2026-12-05", DataType: "STRING"},
		{Quantity: "flow_temperature", Unit: "°C", Value: -65.2},
	})
}

// check compares what is set in want.
func check(t *testing.T, got, want []Record) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d records, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		w, r := want[i], got[i]
		if w.Function == "" {
			w.Function = "instantaneous"
		}
		if r.Index != i || (w.Key != "" && r.Key != w.Key) || r.Quantity != w.Quantity || r.Unit != w.Unit || r.Value != w.Value ||
			r.Function != w.Function || r.Storage != w.Storage || r.Tariff != w.Tariff || r.Subunit != w.Subunit ||
			(w.DataType != "" && r.DataType != w.DataType) || (w.Error != "") != (r.Error != "") || !strings.Contains(r.Error, w.Error) {
			t.Errorf("record %d: %+v, want %+v", i, r, w)
		}
	}
}

func TestRecords(t *testing.T) {
	for _, c := range []struct {
		name, raw   string
		value       interface{}
		unit, dt    string
		description string // contained
		fails       string // contained in the error
	}{
		{"48 bits", "06 06 FF FF FF FF FF 7F", int64(140737488355327), "kWh", "LREAL", "", ""},
		{"64 bits", "07 06 FF FF FF FF FF FF FF 7F", int64(math.MaxInt64), "kWh", "LINT", "", ""},
		{"64 bits, not all of the digits before the point", "07 03 15 CD 5B 07 00 00 00 00", 123456.789, "kWh", "LREAL", "", ""},
		{"64 bits without a sign", "07 FD 17 FF FF FF FF FF FF FF FF", uint64(math.MaxUint64), "", "ULINT", "Error flags", ""},
		{"twelve digits", "0E 13 21 43 65 87 09 21", 210987654.321, "m³", "LREAL", "", ""},
		{"a negative integer", "01 5B FB", int64(-5), "°C", "REAL", "", ""},
		{"24 bits, negative", "03 5A 9C FF FF", int64(-10), "°C", "REAL", "", ""},
		{"a float", "05 5B 33 33 AB 41", 21.4, "°C", "REAL", "", ""},
		{"a float that is not a number", "05 5B 00 00 C0 7F", nil, "°C", "REAL", "", NotANumber},
		{"no value: the most negative number", "02 5A 00 80", nil, "°C", "REAL", "", "not valid"},
		{"no data", "00 13", nil, "m³", "REAL", "", ""},
		{"a selection", "08 13", nil, "m³", "REAL", "", ""},
		{"digits with a minus", "0A 5A 32 F1", -13.2, "°C", "REAL", "", ""},
		{"digits: an error code", "0C 13 01 00 00 E0", nil, "m³", "LREAL", "", "E0000001"},
		{"digits: all of them F", "0B 5A FF FF FF", nil, "°C", "REAL", "", "FFFFFF"},
		{"the meter has no value", "0C 93 15 00 00 00 00", nil, "m³", "LREAL", "", "no data available"},
		{"overflow", "0C 93 16 99 99 99 99", nil, "m³", "LREAL", "", "data overflow"},
		{"a multiplier", "04 93 73 E8 03 00 00", 0.001, "m³", "LREAL", "", ""},
		{"a thousand times", "04 86 7D 05 00 00 00", int64(5000), "kWh", "LREAL", "", ""},
		{"consumption per day", "02 93 A3 72 E8 03", 0.0001, "m³/d", "REAL", "", ""},
		{"a phase", "02 FD C8 FC 01 01 09", 230.5, "V", "REAL", "Voltage, L1", ""},
		{"backwards", "04 93 3C 10 27 00 00", int64(10), "m³", "LREAL", "Volume, reverse", ""},
		{"a letter unit", "02 FC 03 48 52 25 74 E9 01", 4.89, "%RH", "REAL", "%RH", ""},
		{"a letter unit alone", "01 7C 03 72 61 62 07", int64(7), "bar", "REAL", "bar", ""},
		{"power in MW", "02 FB 29 02 00", int64(2000000), "W", "REAL", "", ""},
		{"reactive energy", "04 FB 82 75 10 27 00 00", int64(1000), "kvarh", "LREAL", "", ""},
		{"frequency", "02 FB 2E 88 13", int64(500), "Hz", "REAL", "", ""},
		{"minutes", "02 71 1E 00", 0.5, "h", "REAL", "", ""},
		{"battery", "02 FD 74 E8 03", int64(1000), "d", "REAL", "", ""},
		{"a text", "0D FD 11 05 41 56 45 4C 43", "CLEVA", "", "STRING", "Customer", ""},
		{"a text that is not plain ASCII", "0D FD 11 04 00 FC 6C 42", "Blü", "", "STRING", "", ""},
		{"digits with a length", "0D 13 C3 56 34 12", 123.456, "m³", "LREAL", "", ""},
		{"negative digits with a length", "0D 13 D2 34 12", -1.234, "m³", "LREAL", "", ""},
		{"a binary with a length", "0D 13 E3 01 00 80", nil, "m³", "LREAL", "", ""},
		{"a fabrication number", "0C 78 78 56 34 02", "02345678", "", "STRING", "", ""},
		{"a code of nobody", "02 6F 34 12", int64(0x1234), "", "REAL", "6F", ""},
		{"of the manufacturer", "02 FF 21 34 12", int64(0x1234), "", "REAL", "Manufacturer", ""},
		{"a multiplier after the manufacturer's code is not one", "02 93 FF 70 34 12", int64(0x1234), "", "REAL", "Manufacturer", ""},
		{"date and time", "04 6D 1E 0E 45 3C", "2026-12-05T14:30", "", "STRING", "", ""},
		{"date and time: not valid", "04 6D 9E 0E 45 3C", nil, "", "STRING", "", "not valid"},
		{"the thirty-first of February", "02 6C 5F 32", nil, "", "STRING", "", "date"},
		{"of every year", "02 6C FF FC", "--12-31", "", "STRING", "", ""},
		{"a century said by the meter", "04 6D 00 20 01 C1", "2096-01-01T00:00", "", "STRING", "", ""},
		{"with seconds", "06 6D 0F 1E 0E 45 3C 00", "2026-12-05T14:30:15", "", "STRING", "", ""},
		{"a time", "03 6D 0F 1E 0E", "14:30:15", "", "STRING", "", ""},
		{"when a maximum was", "04 AB 7E 00 00 00 00", int64(0), "W", "LREAL", "future", ""},
		{"when a limit was exceeded", "02 AB 4A 45 3C", "2026-12-05", "", "STRING", "upper limit", ""},
		{"how long", "01 AB 59 1E", 0.5, "h", "REAL", "duration of first upper limit", ""},
	} {
		// Every record has a good one behind it: what it is must not matter.
		got, _ := ParseRecords(append(unhex(t, c.raw), 0x01, 0x5B, 0x15))
		if len(got) != 2 || got[1].Value != int64(21) || got[1].Index != 1 {
			t.Errorf("%s: the next record is lost: %+v", c.name, got)
			continue
		}
		r := got[0]
		if c.name == "a binary with a length" {
			c.value = float64(-8388607) / 1000
		}
		if r.Value != c.value || r.Unit != c.unit || r.DataType != c.dt || !strings.Contains(r.Description, c.description) ||
			(c.fails != "") != (r.Error != "") || !strings.Contains(r.Error, c.fails) {
			t.Errorf("%s: %#v", c.name, r)
		}
		if _, err := json.Marshal(r); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestEndOfRecords(t *testing.T) {
	got, more := ParseRecords(unhex(t, "2F 2F 01 5B 15 2F 0F 01 02 03"))
	if len(got) != 1 || more {
		t.Errorf("manufacturer's data: %+v %v", got, more)
	}
	if got, more = ParseRecords(unhex(t, "01 5B 15 1F")); len(got) != 1 || !more {
		t.Errorf("more to come: %+v %v", got, more)
	}
	for _, cut := range []string{"04", "04 13 01 02", "84", "04 93", "0D 13 05 41", "0D 13 FB", "04 FD"} {
		got, _ := ParseRecords(append(unhex(t, "01 5B 15"), unhex(t, cut)...))
		if len(got) != 2 || got[0].Value != int64(21) || got[1].Error == "" || got[1].Value != nil {
			t.Errorf("%s: %+v", cut, got)
		}
	}
}

func FuzzParseRecords(f *testing.F) {
	raw, _ := hex.DecodeString(heatMeter)
	f.Add(raw[19:])
	f.Fuzz(func(t *testing.T, b []byte) {
		records, _ := ParseRecords(b)
		if _, err := json.Marshal(records); err != nil {
			t.Error(err)
		}
	})
}

func TestReading(t *testing.T) {
	records := "01 5B 15" + "31 5B 16" + "01 DB 15 00" + "0C 13 00 00 00 E0" + "05 5B 00 00 C0 7F"
	read := func(status byte, ref string) Reading {
		t.Helper()
		tg, _, err := parseAnswer(0x7A, append([]byte{1, status, 0, 0}, unhex(t, records)...))
		if err != nil {
			t.Fatal(err)
		}
		p, err := ParsePointRef(ref)
		if err != nil {
			t.Fatal(err)
		}
		return tg.Read(&p, time.UTC)
	}
	for _, c := range []struct {
		status  byte
		ref     string
		value   interface{}
		quality int
		reason  string
	}{
		{0x00, "5/0", int64(21), models.QualityGood, ""},
		{0x00, "5/015B", int64(21), models.QualityGood, ""},
		{0x01, "5/0", int64(21), models.QualityUncertain, models.ReasonDevice}, // busy
		{0x02, "5/0", int64(21), models.QualityUncertain, models.ReasonDevice}, // an error
		{0x03, "5/0", int64(21), models.QualityGood, ""},                       // an alarm
		{0x04, "5/0", int64(21), models.QualityUncertain, models.ReasonDevice}, // battery
		{0x10, "5/0", int64(21), models.QualityUncertain, models.ReasonDevice}, // temporary error
		{0x08, "5/0", nil, 0, models.ReasonDevice},                             // permanent error
		{0x00, "5/1", int64(22), models.QualityUncertain, models.ReasonDevice}, // a value of an error state
		{0x00, "5/2", nil, 0, models.ReasonDevice},                             // no data available
		{0x00, "5/3", nil, 0, models.ReasonDevice},                             // an error code
		{0x00, "5/4", nil, 0, models.ReasonSensor},                             // not a number
		{0x00, "5/5", nil, 0, models.ReasonConfig},                             // there is none
		{0x00, "5/0413", nil, 0, models.ReasonConfig},
	} {
		r := read(c.status, c.ref)
		if r.Value != c.value || r.Quality != c.quality || r.Reason != c.reason || (r.Err != nil) != (c.value == nil) {
			t.Errorf("status %02X, %s: %+v", c.status, c.ref, r)
		}
	}
}

func TestOwnTime(t *testing.T) {
	rome, err := ParseZone("Europe/Rome")
	if err != nil {
		t.Fatal(err)
	}
	// Type F: an hour ago on the meter's clock, in standard time and in summer
	// time.
	now := time.Now().UTC().Truncate(time.Minute)
	point := func(at time.Time, summer bool) []byte {
		w := at.In(time.FixedZone("", 3600))
		b := []byte{0x04, 0x6D, byte(w.Minute()), byte(w.Hour()), byte(w.Day() | (w.Year()-2000)&7<<5), byte(int(w.Month()) | (w.Year()-2000)>>3<<4)}
		if summer {
			w = at.In(time.FixedZone("", 7200))
			b = []byte{0x04, 0x6D, byte(w.Minute()), byte(w.Hour() | 0x80), byte(w.Day() | (w.Year()-2000)&7<<5), byte(int(w.Month()) | (w.Year()-2000)>>3<<4)}
		}
		return b
	}
	for name, c := range map[string]struct {
		record string
		time   []byte
		want   int64
	}{
		"now":            {"01 5B 15", point(now, false), now.UnixMicro()},
		"summer time":    {"01 5B 15", point(now, true), now.UnixMicro()},
		"in the future":  {"01 5B 15", point(now.Add(2*time.Hour), false), 0},
		"never set":      {"01 5B 15", point(now.AddDate(-3, 0, 0), false), 0},
		"of another one": {"41 5B 15", point(now, false), 0},
	} {
		raw := append(unhex(t, c.record), c.time...)
		tg := Telegram{}
		tg.Records, _ = ParseRecords(raw)
		if r := tg.Read(&PointRef{}, rome); r.SourceUs != c.want || r.Value != int64(21) {
			t.Errorf("%s: %+v, want %d", name, r, c.want)
		}
	}
}

func TestAnswersThatAreNotRead(t *testing.T) {
	for _, c := range []struct {
		ci         byte
		data, want string
	}{
		{0x70, "08", "busy"},
		{0x73, "01", "fixed data structure"},
		{0x76, "01", "0x76"},
		{0x72, "0102", "header"},
		{0x72, "78563412 2D2C 01 07 2A 00 1005 59C95AAA26D1B2E7493B013EC4A6F6D3", "security mode 5"},
		{0x7A, "2A 00 1005 59C95AAA26D1B2E7493B013EC4A6F6D3", "security mode 5"},
	} {
		if _, _, err := parseAnswer(c.ci, unhex(t, c.data)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("CI %02X: %v", c.ci, err)
		}
	}
}

func TestAddresses(t *testing.T) {
	real4, _ := models.ParseDataType("REAL")
	text, _ := models.ParseDataType("STRING")
	for address, c := range map[string]struct {
		dt    models.DataType
		want  PointRef
		fails string
	}{
		"5/0":             {dt: real4, want: PointRef{Meter: Meter{Primary: 5}}},
		" 250 / 12 ":      {dt: text, want: PointRef{Meter: Meter{Primary: 250}, Record: 12}}, //nolint:gocritic // a space left in by a person
		"12345678/3":      {dt: real4, want: PointRef{Meter: Meter{Primary: -1, Secondary: "12345678"}, Record: 3}},
		"5/0413":          {dt: real4, want: PointRef{Meter: Meter{Primary: 5}, Key: "0413"}},
		"5/8c1006":        {dt: real4, want: PointRef{Meter: Meter{Primary: 5}, Key: "8C1006"}},
		"5/046D":          {dt: text, want: PointRef{Meter: Meter{Primary: 5}, Key: "046D"}},
		"5/0DFD11":        {dt: text, want: PointRef{Meter: Meter{Primary: 5}, Key: "0DFD11"}},
		"5":               {dt: real4, fails: "meter/record"},
		"1234567/0":       {dt: real4, fails: "meter/record"},
		"5/-1":            {dt: real4, fails: "meter/record"},
		"251/0":           {dt: real4, fails: "0 to 250"},
		"5/04130":         {dt: real4, fails: "hexadecimal"},
		"5/041300":        {dt: real4, fails: "hexadecimal"}, // the value too
		"5/8410":          {dt: real4, fails: "hexadecimal"}, // the VIF is missing
		"5/0F00":          {dt: real4, fails: "hexadecimal"},
		"5/0013":          {dt: real4, fails: "no value"},
		"5/0C78":          {dt: real4, fails: "STRING"},
		"12345678/046D":   {dt: real4, fails: "STRING"},
		"12345678/07FD17": {dt: text, fails: "ULINT"},
	} {
		err := CheckAddress(address, c.dt)
		if c.fails != "" {
			if err == nil || !strings.Contains(err.Error(), c.fails) {
				t.Errorf("%s: %v, want %q", address, err, c.fails)
			}
			continue
		}
		if ref, _ := ParsePointRef(address); err != nil || ref != c.want {
			t.Errorf("%s: %+v, %v", address, ref, err)
		}
	}
}

func TestConfig(t *testing.T) {
	type m = map[string]interface{}
	c, err := ParseGatewayConfig(m{"host": " 10.0.0.9 ", "transport": "tcp"})
	if err != nil || c.address() != "10.0.0.9:10001" || c.Baud != 2400 || c.Timeout != time.Second || c.Zone != time.UTC {
		t.Errorf("%+v %v", c, err)
	}
	c, err = ParseGatewayConfig(m{"transport": "serial", "device": "/dev/ttyUSB0", "baud": "300", "time_zone": "Europe/Rome"})
	if err != nil || c.Device != "/dev/ttyUSB0" || c.Baud != 300 || c.Timeout != 1650*time.Millisecond || c.Zone.String() != "Europe/Rome" {
		t.Errorf("%+v %v", c, err)
	}
	for want, bad := range map[string]m{
		"(host)": {}, "(device)": {"transport": "serial", "host": "10.0.0.9"}, "transport must": {"transport": "usb", "host": "x"},
		"port must": {"host": "x", "port": 0.0}, "baud must": {"host": "x", "baud": 1234.0}, "timeout_ms must": {"host": "x", "timeout_ms": 50.0},
		"without the port": {"host": "10.0.0.9:10001"}, "time zone": {"host": "x", "time_zone": "Rome"},
	} {
		if _, err := ParseGatewayConfig(bad); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v, want %q", bad, err, want)
		}
	}
}
