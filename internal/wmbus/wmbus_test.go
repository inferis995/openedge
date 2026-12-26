package wmbus

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/wmbus/wmbussim"
)

func TestConfig(t *testing.T) {
	type m = map[string]interface{}
	c, err := ParseGatewayConfig(m{"device": "/dev/ttyUSB0"})
	if err != nil || c.Mode != "T1" || c.Baud != 57600 || c.MaxMeters != 500 || c.address() != "/dev/ttyUSB0" {
		t.Errorf("%+v %v", c, err)
	}
	c, err = ParseGatewayConfig(m{"transport": "tcp", "host": "10.0.0.4", "port": 4001.0, "mode": "c1", "stick": "im871a", "max_meters": "20"})
	if err != nil || c.Mode != "C1" || c.MaxMeters != 20 || c.address() != "10.0.0.4:4001" {
		t.Errorf("%+v %v", c, err)
	}
	for want, bad := range map[string]m{
		"(device)": {}, "mode must": {"device": "/dev/x", "mode": "N1"}, "stick must": {"device": "/dev/x", "stick": "cul"},
		"(host and port)": {"transport": "tcp", "host": "h"}, "baud must": {"device": "/dev/x", "baud": 1}, "transport must": {"transport": "usb"},
		"max_meters must": {"device": "/dev/x", "max_meters": 0}, "time zone": {"device": "/dev/x", "time_zone": "Milan"},
	} {
		if _, err := ParseGatewayConfig(bad); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v, want %q", bad, err, want)
		}
	}
}

func TestAddresses(t *testing.T) {
	number, _ := models.ParseDataType("REAL")
	for address, want := range map[string]string{
		"12345678/0": "", " 12345678 / 0C13 ": "", "5/0": "eight digits", "12345678": "eight digits", "12345678/x": "write meter/record", //nolint:gocritic // a space left in by a person
		"12345678/046D": "STRING",
	} {
		if err := CheckAddress(address, number); (err == nil) != (want == "") || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v, want %q", address, err, want)
		}
	}
	if r, _ := ParsePointRef("12345678/3"); r.Secondary != "12345678" || r.Record != 3 {
		t.Errorf("%+v", r)
	}
}

func TestParseKey(t *testing.T) {
	k, err := ParseKey("00112233-44556677 8899AABB:CCDDEEFF")
	if err != nil || hex.EncodeToString(k) != "00112233445566778899aabbccddeeff" {
		t.Errorf("%x %v", k, err)
	}
	for _, bad := range []string{"", "0011", strings.Repeat("g", 32)} {
		if _, err := ParseKey(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestCRC(t *testing.T) {
	if c := CRC([]byte("123456789")); c != 0xC2B7 { // the check value of CRC-16/EN-13757
		t.Errorf("%04X", c)
	}
}

const omsKey = "0102030405060708090A0B0C0D0E0F11"

func keys(m map[string]string) func(string) []byte {
	return func(id string) []byte {
		k, err := ParseKey(m[id])
		if err != nil {
			return nil
		}
		return k
	}
}

// A gas meter in security mode 5: the example of the OMS specification, volume
// 2, annex N.
func TestOMSExample(t *testing.T) {
	raw, _ := hex.DecodeString("2E4493157856341233037A2A0020255923C95AAA26D1B2E7493B013EC4A6F6D3529B520EDFF0EA6DEFC99D6D69EBF3")
	tg, err := Decode(raw, keys(map[string]string{"12345678": omsKey}))
	if err != nil || tg.Header.ID != "12345678" || tg.Header.Manufacturer != "ELS" || tg.Header.MediumName != "gas" || tg.Security != 5 {
		t.Fatalf("%+v %v", tg, err)
	}
	if r := tg.Records[0]; r.Value != 28504.27 || r.Unit != "m³" {
		t.Errorf("volume %+v", r)
	}
	if r := tg.Records[1]; r.Value != "2008-05-31T23:50" {
		t.Errorf("date %+v", r)
	}
	if r := tg.Records[2]; r.Quantity != "error_flags" || r.Value != int64(0) {
		t.Errorf("flags %+v", r)
	}
	if tg, err = Decode(raw, keys(nil)); !errors.Is(err, ErrNoKey) || tg.Header.ID != "12345678" {
		t.Errorf("without a key: %+v %v", tg, err)
	}
	if _, err = Decode(raw, keys(map[string]string{"12345678": strings.Repeat("07", 16)})); !errors.Is(err, ErrDecrypt) {
		t.Errorf("with another key: %v", err)
	}
}

const (
	key    = "000102030405060708090A0B0C0D0E0F"
	volume = "0C13 67452301" // 1234.567 m³
)

func frame(telegram []byte) []byte { return append([]byte{byte(len(telegram))}, telegram...) }

func TestDecode(t *testing.T) {
	for name, c := range map[string]struct {
		meter    wmbussim.Meter
		security int
		keys     map[string]string
	}{
		"in clear":              {wmbussim.Meter{ID: "12345678"}, 0, nil},
		"mode 5":                {wmbussim.Meter{ID: "12345678", Key: key}, 5, map[string]string{"12345678": key}},
		"link layer":            {wmbussim.Meter{ID: "12345678", Key: key, Link: true}, LinkLayer, map[string]string{"12345678": key}},
		"converter":             {wmbussim.Meter{ID: "12345678", Key: key, Converter: "11111111"}, 5, map[string]string{"12345678": key}},
		"the converter's key":   {wmbussim.Meter{ID: "12345678", Key: key, Converter: "11111111"}, 5, map[string]string{"11111111": key}},
		"converter, link layer": {wmbussim.Meter{ID: "12345678", Key: key, Link: true, Converter: "11111111"}, LinkLayer, map[string]string{"11111111": key}},
	} {
		c.meter.Status = 0x04
		raw := c.meter.Telegram(volume)
		for _, sent := range [][]byte{raw, wmbussim.Repeated(raw)} {
			tg, err := Decode(frame(sent), keys(c.keys))
			if err != nil || tg.Header.ID != "12345678" || tg.Security != c.security || tg.Header.Status != 0x04 || len(tg.Records) != 1 || tg.Records[0].Value != 1234.567 {
				t.Errorf("%s: %+v %v", name, tg, err)
			}
		}
	}
}

func TestWhatIsNotRead(t *testing.T) {
	m := wmbussim.Meter{ID: "12345678"}
	raw := m.Telegram(volume)
	with := func(at int, b ...byte) []byte {
		f := frame(raw)
		copy(f[at:], b)
		return f
	}
	for want, f := range map[string][]byte{
		"compact":                 with(10, 0x79),
		"format 0x6C":             with(10, 0x6C),
		"security mode 7":         with(13, 0x10, 0x07),
		"ends within its headers": with(13, 0xF0, 0x05),
	} {
		if tg, err := Decode(f, keys(map[string]string{"12345678": key})); err == nil || !strings.Contains(err.Error(), want) || tg == nil || tg.Header.ID != "12345678" {
			t.Errorf("%s: %+v %v", want, tg, err)
		}
	}
	for _, f := range [][]byte{nil, raw[:5], with(1, 0x53), with(1, 0x5B)} { // cut, or of a gateway
		if tg, err := Decode(f, keys(nil)); tg != nil || err == nil {
			t.Errorf("% x: %+v %v", f, tg, err)
		}
	}
	for n := range len(raw) { // cut anywhere: no panic
		_, _ = Decode(frame(raw[:n]), keys(nil))
	}
}

func TestOrder(t *testing.T) {
	m := wmbussim.Meter{ID: "12345678", Access: 253}
	var sent []*Telegram
	for _, v := range []string{"0C13 01000000", "0C13 02000000", "0C13 03000000", "0C13 04000000"} {
		tg, err := Decode(frame(m.Telegram(v)), keys(nil))
		if err != nil {
			t.Fatal(err)
		}
		sent = append(sent, tg)
	}
	var o Order
	now := time.Now()
	take := func(n int, after time.Duration, want bool) {
		t.Helper()
		now = now.Add(after)
		if o.Next(sent[n], now) != want {
			t.Errorf("telegram %d, access number %d: %v", n, sent[n].access, !want)
		}
	}
	take(0, 0, true)
	take(0, time.Second, false) // repeated
	take(1, 10*time.Second, true)
	take(2, 10*time.Second, true) // from 255 to 0
	take(1, time.Second, false)   // late
	take(3, 10*time.Second, true)
	take(0, time.Hour, true) // the meter started again
	// The same number with other values: a meter that does not count.
	other := *sent[0]
	other.plain = []byte{1}
	if !o.Next(&other, now) {
		t.Error("a new telegram with the number of the last one is refused")
	}
	// Without numbers all are taken.
	none := Telegram{plain: []byte{1}}
	for range 2 {
		if !o.Next(&none, now) {
			t.Error("a telegram without a number is refused")
		}
	}
}

func TestSplit(t *testing.T) {
	stream, _ := hex.DecodeString("0013" + "A501040100" + "A5E2030244AA" + "01020304" + "7D" + "FFFF" + "A5B5" + "A54203024401")
	got, rest := split(stream)
	if len(got) != 2 || got[0].id != setConfigDone || got[1].rssi != -60 || !bytes.Equal(got[1].payload, []byte{0x44, 0xAA}) ||
		hex.EncodeToString(rest) != "a54203024401" {
		t.Errorf("%+v, then % x", got, rest)
	}
}

func TestReceiver(t *testing.T) {
	answerIn, silence = 300*time.Millisecond, 500*time.Millisecond
	s, err := wmbussim.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Complain = t.Errorf
	states, telegrams := make(chan error, 100), make(chan Frame, 100)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		Listen(ctx, &Config{Host: "127.0.0.1", Port: s.Port(), Mode: "C1"}, func(err error) { states <- err }, func(f Frame) { telegrams <- f })
		close(done)
	}()
	next := func(want string) {
		t.Helper()
		select {
		case err := <-states:
			if (err == nil) != (want == "") || (err != nil && !strings.Contains(err.Error(), want)) {
				t.Errorf("state %v, want %q", err, want)
			}
		case <-time.After(10 * time.Second):
			t.Errorf("no state, want %q", want)
		}
	}
	set := func(fn func()) { s.Lock(); fn(); s.Unlock() }
	next("")
	m := wmbussim.Meter{ID: "12345678"}
	raw := m.Telegram(volume)
	s.Receive(raw)
	if f := <-telegrams; !bytes.Equal(f.Data, frame(raw)) || f.RSSI != -60 {
		t.Errorf("% x", f.Data)
	}
	// It lost its supply, and with it the radio mode.
	set(func() { s.Mode = 0 })
	time.Sleep(2 * time.Second)
	set(func() {
		if s.Mode != modes["C1"] || s.Connections != 1 {
			t.Errorf("mode %d after %d connections", s.Mode, s.Connections)
		}
	})
	// It is gone, and the port does not say so.
	set(func() { s.Mute = true })
	next("does not answer")
	set(func() { s.Mute, s.Refuse = false, true })
	next("refuses the radio mode C1")
	set(func() { s.Refuse = false })
	next("")
	s.Hangup()
	next("was lost")
	next("")
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Error("it goes on receiving")
	}
}
