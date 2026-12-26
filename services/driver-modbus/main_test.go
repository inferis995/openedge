package main

import (
	"math"
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/fielddriver/drivertest"
	"github.com/ralph/industrial-edge-middleware/internal/modbus/modbussim"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

func listen(t *testing.T, l *modbussim.Line) map[string]interface{} {
	t.Helper()
	l.Complain = t.Errorf
	if err := l.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	return map[string]interface{}{"host": "127.0.0.1", "port": l.Port(), "timeout_ms": 300}
}

func put(u *modbussim.Unit, at int, words ...uint16) {
	for i, w := range words {
		u.Holding[at+i] = w
	}
}

func float(v float32) (hi, lo uint16) {
	b := math.Float32bits(v)
	return uint16(b >> 16), uint16(b)
}

func order(o string) func(*models.Tag) { return func(t *models.Tag) { t.ByteOrder = o } }

func TestDriver(t *testing.T) {
	u := modbussim.NewUnit(50)
	hi, lo := float(21.5)
	put(u, 0, 40000, hi, lo, lo, hi, 0xFFFE, 0x1DC0, 0, 0, 0x8000) // HR1…HR10
	put(u, 10, 'P'<<8|'o', 'm'<<8|'p', 'a'<<8, 0)
	put(u, 20, 0b1000)
	u.Coils[0], u.Discrete[0], u.Input[0] = true, true, 7
	u.Fixed[30] = true
	l := modbussim.New(u)
	b := drivertest.Start(t, "modbus", newProtocol, listen(t, l),
		drivertest.Tag(1, "40001", "UINT"),
		drivertest.Tag(2, "40001", "INT"), // the same register, read as the other type
		drivertest.Tag(3, "40002", "REAL"),
		drivertest.Tag(4, "40004", "REAL", order("CDAB")),
		drivertest.Tag(5, "40006", "DINT"),
		drivertest.Tag(6, "40007", "LINT"),
		drivertest.Tag(7, "40011.8", "STRING"),
		drivertest.Tag(8, "40021.3", "BOOL"),
		drivertest.Tag(9, "00001", "BOOL"),
		drivertest.Tag(10, "10001", "BOOL"),
		drivertest.Tag(11, "30001", "INT"),
		drivertest.Tag(12, "40100", "INT"),    // the device does not have it
		drivertest.Tag(13, "DB1.DBW0", "INT"), // not a Modbus address
		drivertest.Tag(14, "40001", "BOOL"),   // which bit?
		drivertest.Tag(15, "40031", "INT"),    // the device confirms and does nothing
		drivertest.Tag(16, "40001", "UINT", func(t *models.Tag) {
			t.ScalingEnabled, t.ScalingRawMax, t.ScalingEuMax = true, 65535, 100
		}),
	)
	b.WantState("online")
	b.Want(1, 40000)
	b.Want(2, -25536)
	b.Want(3, 21.5)
	b.Want(4, 21.5)
	b.Want(5, -123456)
	b.Want(6, int64(0x1DC0)<<48|0x8000)
	b.Want(7, "Pompa")
	b.Want(8, true)
	b.Want(9, true)
	b.Want(10, true)
	b.Want(11, 7)
	b.WantBad(12, nil, models.ReasonConfig)
	b.WantBad(13, nil, models.ReasonConfig)
	b.WantBad(14, nil, models.ReasonConfig)
	b.Want(16, 40000.0/65535*100)

	// Everything in the holding registers is one request and the address that
	// does not exist, once found, none.
	l.Asked()
	drivertest.Eventually(func() bool { l.Lock(); defer l.Unlock(); return len(l.Log) >= 8 })
	for _, asked := range l.Asked() {
		switch asked {
		case "1/fc3 0+31", "1/fc1 0+1", "1/fc2 0+1", "1/fc4 0+1":
		default:
			t.Errorf("asked %s", asked)
		}
	}

	b.MustWrite(1, 65535)
	b.MustWrite(3, -7.25)
	b.MustWrite(4, 8.5)
	b.MustWrite(6, int64(-9007199254740993))
	b.MustWrite(7, "Valvola")
	b.MustWrite(9, false)
	b.MustWrite(8, false)
	l.Lock()
	if hi, lo = float(8.5); u.Holding[3] != lo || u.Holding[4] != hi {
		t.Errorf("8.5 as CDAB is %04X %04X in the device", u.Holding[3], u.Holding[4])
	}
	l.Unlock()

	// A write that the device confirms and does not do is not a success, and
	// the value shown is the device's.
	if res := b.Write(15, 100); res.Success {
		t.Errorf("a write without effect: %+v", res)
	}
	b.Want(15, 0)
	for id, why := range map[int]string{11: "read-only", 10: "read-only", 12: "does not have this address", 13: "not a Modbus address"} {
		if res := b.Write(id, 1); res.Success || !strings.Contains(res.Message, why) {
			t.Errorf("tag %d: %+v, want a refusal with %q", id, res, why)
		}
	}

	// A transmitter that is broken sends NaN: the tag is bad, and not good
	// with the last value.
	l.Lock()
	put(u, 1, 0x7FC0, 0)
	l.Unlock()
	b.WantBad(3, -7.25, models.ReasonSensor)
}

// A device that stops answering, and one that is switched off.
func TestLostAndBack(t *testing.T) {
	u := modbussim.NewUnit(10)
	put(u, 0, 5)
	l := modbussim.New(u)
	b := drivertest.Start(t, "modbus", newProtocol, listen(t, l), drivertest.Tag(1, "40001", "INT"))
	b.Want(1, 5)
	l.Lock()
	u.Silent = true
	l.Unlock()
	b.WantBad(1, 5, models.ReasonComm)
	b.WantState("error")
	l.Lock()
	u.Silent = false
	u.Holding[0] = 6
	l.Unlock()
	b.WantState("online")
	b.Want(1, 6)
	l.Drop()
	l.Lock()
	u.Holding[0] = 7
	l.Unlock()
	b.Want(1, 7)
}

// A line with more units behind a converter, with the frames of the serial
// line: the unit that is off costs its own tags only.
func TestLineOfUnits(t *testing.T) {
	l := modbussim.New(modbussim.NewUnit(10))
	l.Frames = true
	for n := byte(2); n <= 4; n++ {
		l.Units[n] = modbussim.NewUnit(10)
		l.Units[n].Holding[0] = uint16(n) * 11
	}
	l.Units[3].Silent = true
	cfg := listen(t, l)
	cfg["transport"], cfg["slave_id"] = "rtuovertcp", 4
	b := drivertest.Start(t, "modbus", newProtocol, cfg,
		drivertest.Tag(1, "40001", "INT"), // of unit 4, the gateway's
		drivertest.Tag(2, "2/40001", "INT"),
		drivertest.Tag(3, "3/40001", "INT"),
		drivertest.Tag(4, "250/40001", "INT"), // there is no such unit on a serial line
	)
	b.Want(1, 44)
	b.Want(2, 22)
	b.WantBad(3, nil, models.ReasonComm)
	b.WantBad(4, nil, models.ReasonConfig)
	b.WantState("online")
	b.MustWrite(2, -3)
	if res := b.Write(3, 1); res.Success || !strings.Contains(res.Message, "unit 3 does not answer") {
		t.Errorf("a write to the unit that is off: %+v", res)
	}
	l.Lock()
	l.Units[3].Silent = false
	l.Unlock()
	b.Want(3, 33)
}

func TestReconfiguration(t *testing.T) {
	first, second := modbussim.NewUnit(10), modbussim.NewUnit(10)
	put(first, 0, 1, 2, 3)
	put(second, 0, 100, 200, 300)
	l := modbussim.New(first)
	l.Units[2] = modbussim.NewUnit(10)
	put(l.Units[2], 0, 11)
	cfg := listen(t, l)
	b := drivertest.Start(t, "modbus", newProtocol, cfg, drivertest.Tag(1, "40001", "INT"))
	b.Want(1, 1)

	// Another address for a tag, on the same connection.
	b.Change(func(_ *models.Gateway, tags *[]models.Tag) { (*tags)[0].Code = "40002" })
	b.Want(1, 2)
	if n := l.Accepted(); n != 1 {
		t.Errorf("a tag that changed made %d connections", n)
	}
	// Every setting of the connection counts: the addresses from zero, the
	// unit, the device.
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ZeroBased = true })
	b.Want(1, 3)
	b.Change(func(g *models.Gateway, tags *[]models.Tag) {
		g.ConnectionConfig["slave_id"] = 2
		(*tags)[0].Code = "40000"
	})
	b.Want(1, 11)
	other := modbussim.New(second)
	port := listen(t, other)["port"]
	b.Change(func(g *models.Gateway, _ *[]models.Tag) {
		g.ConnectionConfig["port"], g.ConnectionConfig["slave_id"] = port, 1
	})
	b.Want(1, 100)
	// A configuration that cannot be: the gateway says so, and does not go on
	// reading as before.
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["transport"] = "udp" })
	b.WantBad(1, 100, models.ReasonConfig)
	b.WantState("error")
}

func TestGatewayWithoutTags(t *testing.T) {
	l := modbussim.New(modbussim.NewUnit(1))
	b := drivertest.Start(t, "modbus", newProtocol, listen(t, l))
	b.WantState("online")
	l.Lock()
	l.Units[1].Silent = true
	l.Unlock()
	b.WantState("error")
}

func TestIdentify(t *testing.T) {
	u := modbussim.NewUnit(1)
	u.Identity = []string{"Acme", "M-100", "V2.1"}
	l := modbussim.New(u)
	cfg := listen(t, l)
	b := drivertest.Start(t, "modbus", newProtocol, cfg)
	b.WantState("online")
	ids, err := b.Identify()
	if err != nil || len(ids) != 1 || ids[0].Vendor != "Acme" || ids[0].Address != net.JoinHostPort("127.0.0.1", strconv.Itoa(l.Port())) {
		t.Errorf("%+v, %v", ids, err)
	}
	line := modbussim.New(u)
	line.Frames = true
	cfg = listen(t, line)
	cfg["transport"] = "rtuovertcp"
	b = drivertest.Start(t, "modbus", newProtocol, cfg)
	drivertest.Eventually(func() bool { _, err = b.Identify(); return err != nil && strings.Contains(err.Error(), "serial line") })
	if ids, err = b.Identify(); err == nil {
		t.Errorf("a serial line was asked for its identity: %+v", ids)
	}
}
