package mbus

import (
	"encoding/hex"
	"testing"
)

// Vectors from pyMeterBus (an independent implementation): the requests it
// sends, and its reading of a heat meter's answer.

func TestRequestVectors(t *testing.T) {
	check := func(name string, got []byte, want string) {
		t.Helper()
		if h := hex.EncodeToString(got); h != want {
			t.Errorf("%s: %s, want %s", name, h, want)
		}
	}
	check("SND_NKE", SndNKE(5), "1040054516")
	check("REQ_UD2", ReqUD2(5, false), "105b056016")
	check("REQ_UD2 FCB", ReqUD2(5, true), "107b058016")
	sel, err := SelectSecondary("12345678", 0xFFFF, 0xFF, 0xFF)
	if err != nil {
		t.Fatal(err)
	}
	check("select", sel, "680b0b6873fd5278563412ffffffffd216")
	sel, _ = SelectSecondary("12FFFFFF", 0xFFFF, 0xFF, 0xFF)
	check("select with wildcards", sel, "680b0b6873fd52ffffff12ffffffffcd16")
	if _, err := SelectSecondary("1234", 0xFFFF, 0xFF, 0xFF); err == nil {
		t.Error("a short secondary address accepted")
	}
}

const heatMeter = "68656568080572785634122d2c19042a000000040640e20100041306120f00022bc43b023bd204025a8c02025ea501026106090422e11000000c06785634004406c0d4010084100688130000052e0000484102fd480109046d1e0e453c026c453c0b5a5206f00f01025716"

func TestHeatMeterAsPyMeterBus(t *testing.T) {
	raw, _ := hex.DecodeString(heatMeter)
	f, err := ParseFrame(raw)
	if err != nil || f.Length != len(raw) || f.A != 5 || f.CI != 0x72 {
		t.Fatalf("frame %+v %v", f, err)
	}
	tg, err := ParseRSPUD(f.CI, f.Data)
	if err != nil {
		t.Fatal(err)
	}
	h := tg.Header
	if h.ID != "12345678" || h.Manufacturer != "KAM" || h.Version != 0x19 || h.Medium != 4 || h.Access != 42 {
		t.Errorf("header %+v", h)
	}
	// pyMeterBus gives energy in Wh (123456000) and on time in seconds
	// (15555600): here kWh and hours.
	want := []wantRecord{
		{"energy", "kWh", 123456.0, 0, 0},
		{"volume", "m³", 987.654, 0, 0},
		{"power", "W", 15300.0, 0, 0},
		{"volume_flow", "m³/h", 1.234, 0, 0},
		{"flow_temperature", "°C", 65.2, 0, 0},
		{"return_temperature", "°C", 42.1, 0, 0},
		{"temperature_difference", "K", 23.1, 0, 0},
		{"on_time", "h", 4321.0, 0, 0},
		{"energy", "kWh", 345678.0, 0, 0},
		{"energy", "kWh", 120000.0, 1, 0},
		{"energy", "kWh", 5000.0, 0, 1},
		{"power", "W", 12500.0, 0, 0},
		{"voltage", "V", 230.5, 0, 0},
		{"datetime", "", "2026-12-05T14:30", 0, 0},
		{"date", "", "2026-12-05", 0, 0},
		{"flow_temperature", "°C", -65.2, 0, 0},
	}
	if len(tg.Records) != len(want) || tg.MoreFollows {
		t.Fatalf("%d records (more %v)", len(tg.Records), tg.MoreFollows)
	}
	checkRecords(t, tg.Records, want)
	if tg.Records[13].DataType != "STRING" || tg.Records[0].DataType != "REAL" {
		t.Error("data types")
	}
}

type wantRecord struct {
	quantity string
	unit     string
	value    interface{}
	storage  uint64
	tariff   uint64
}

func checkRecords(t *testing.T, recs []Record, want []wantRecord) {
	t.Helper()
	for i, w := range want {
		r := recs[i]
		if r.Index != i || r.Quantity != w.quantity || r.Unit != w.unit || r.Value != w.value || r.Storage != w.storage || r.Tariff != w.tariff {
			t.Errorf("record %d: %+v, want %+v", i, r, w)
		}
	}
}

func TestFrameErrors(t *testing.T) {
	raw, _ := hex.DecodeString(heatMeter)
	if _, err := ParseFrame(raw[:20]); err != errNeedMore {
		t.Errorf("part of a frame: %v", err)
	}
	bad := append([]byte(nil), raw...)
	bad[len(bad)-2]++
	if _, err := ParseFrame(bad); err == nil {
		t.Error("a bad checksum accepted")
	}
	if f, err := ParseFrame([]byte{0xE5}); err != nil || !f.Ack {
		t.Errorf("ack %+v %v", f, err)
	}
	// More records follow (DIF 0x1F).
	tg, err := ParseRSPUD(0x78, []byte{0x04, 0x06, 1, 0, 0, 0, 0x1F})
	if err != nil || !tg.MoreFollows || len(tg.Records) != 1 || tg.Records[0].Value != 1.0 {
		t.Errorf("more follows %+v %v", tg, err)
	}
	if _, err := ParseRSPUD(0x72, []byte{1, 2, 3}); err == nil {
		t.Error("a short header accepted")
	}
}

func TestPointRefAndConfig(t *testing.T) {
	r, err := ParsePointRef("5/0")
	if err != nil || r.Primary != 5 || r.Record != 0 || r.Meter() != "5" {
		t.Errorf("%+v %v", r, err)
	}
	r, err = ParsePointRef("12345678/3")
	if err != nil || r.Primary != -1 || r.Secondary != "12345678" || r.Record != 3 || r.Meter() != "12345678" {
		t.Errorf("%+v %v", r, err)
	}
	for _, bad := range []string{"251/0", "5", "1234567/0", "a/b", "5/x"} {
		if _, perr := ParsePointRef(bad); perr == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	checkConfig(t)
}

func checkConfig(t *testing.T) {
	t.Helper()
	c, err := ParseGatewayConfig(map[string]interface{}{"host": "10.0.0.9"})
	if err != nil || c.Port != 10001 || c.Baud != 2400 || c.ClientConfig().Address != "10.0.0.9:10001" {
		t.Errorf("defaults %+v %v", c, err)
	}
	c, err = ParseGatewayConfig(map[string]interface{}{"transport": "serial", "device": "/dev/ttyUSB0", "baud": 9600.0})
	if err != nil || !c.ClientConfig().Serial || c.Baud != 9600 {
		t.Errorf("serial %+v %v", c, err)
	}
	for _, bad := range []map[string]interface{}{
		{}, {"host": "x", "port": 0.0}, {"transport": "serial"}, {"host": "x", "baud": 1234.0},
		{"host": "x", "timeout_ms": 50.0}, {"transport": "usb", "host": "x"},
	} {
		if _, err := ParseGatewayConfig(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
