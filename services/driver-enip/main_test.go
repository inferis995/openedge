package main

import (
	"math"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/enip/enipsim"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver/drivertest"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

var (
	text  = enipsim.String(0xFCE, 0x0FCE, "STRING", 82)
	motor = &enipsim.Struct{ID: 0x111, Handle: 0x8A11, Name: "Motor", Size: 8, Members: []enipsim.Member{
		{Name: "ZZZZZZZZZZMotor0", Type: 0xC2}, {Name: "Running", Type: 0xC1}, {Name: "Speed", Type: 0xCA, Offset: 4}}}
)

// controller starts a simulated controller at addr, with a program in it.
func controller(t *testing.T, addr string) *enipsim.PLC {
	t.Helper()
	p, err := enipsim.Listen(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	p.Lock()
	defer p.Unlock()
	p.Complain = t.Errorf
	p.Tags = map[string]*enipsim.Tag{
		"level":              {Type: 0xCA, Data: enipsim.REAL(21.3)},
		"small":              {Type: 0xC2, Data: []byte{5}},
		"status":             {Type: 0xC4, Data: enipsim.DINT(32)},
		"energy":             {Type: 0xC5, Data: []byte{1, 0, 0, 0, 0, 0, 0x20, 0}}, // 2^53 + 1
		"flags":              {Type: 0xD3, Dims: []int{2}, Data: enipsim.DINT(0, 1<<8)},
		"line":               {Struct: text, Data: enipsim.Text(text, "Linea 1")},
		"program:main.count": {Type: 0xC3, Data: []byte{7, 0}},
		"pump":               {Struct: motor, Data: append([]byte{1, 0, 0, 0}, enipsim.REAL(1450)...)},
		"broken":             {Type: 0xCA, Data: enipsim.REAL(float32(math.NaN()))},
	}
	p.Attributes = map[[3]uint32][]byte{{1, 1, 1}: {1, 0}, {1, 1, 2}: {14, 0}, {1, 1, 3}: {150, 0}, {1, 1, 4}: {33, 11}, {1, 1, 5}: {0, 0},
		{1, 1, 6}: {0xEF, 0xBE, 0xAD, 0xDE}, {1, 1, 7}: []byte("\x0B1756-L83E/B")}
	return p
}

func connection(addr string) map[string]interface{} {
	host, port, _ := net.SplitHostPort(addr)
	n, _ := strconv.Atoi(port)
	return map[string]interface{}{"host": host, "port": float64(n), "path": "1,0", "timeout_ms": 500.0, "writes_enabled": true}
}

func program() []models.Tag {
	return []models.Tag{
		drivertest.Tag(1, "Level", "REAL"), drivertest.Tag(2, "Small", "INT"), drivertest.Tag(3, "Status.5", "BOOL"),
		drivertest.Tag(4, "Energy", "LINT"), drivertest.Tag(5, "Flags[40]", "BOOL"), drivertest.Tag(6, "Line", "STRING"),
		drivertest.Tag(7, "Program:Main.Count", "INT"), drivertest.Tag(8, "Pump.Speed", "REAL"), drivertest.Tag(9, "Pump.Running", "BOOL"),
		drivertest.Tag(10, "@1/1/7:SHORT_STRING", "STRING"),
		drivertest.Tag(11, "Nothing", "REAL"), drivertest.Tag(12, "Broken", "REAL"), drivertest.Tag(13, "Energy", "INT"), drivertest.Tag(14, "Pump", "REAL"),
	}
}

func TestDriver(t *testing.T) {
	plc := controller(t, "127.0.0.1:0")
	addr := plc.Addr()
	b := drivertest.Start(t, "enip", newProtocol, connection(addr), program()...)
	b.WantState("online")
	good := func() {
		t.Helper()
		for tag, v := range map[int]interface{}{1: 21.3, 2: 5, 3: true, 4: int64(1<<53 + 1), 5: true, 6: "Linea 1", 7: 7, 8: 1450, 9: true, 10: "1756-L83E/B"} {
			b.Want(tag, v)
		}
	}
	good()
	// Those that are wrong do not take the others with them, and say why.
	b.WantBad(11, nil, models.ReasonConfig)
	b.WantBad(12, nil, models.ReasonSensor)
	b.WantBad(13, nil, models.ReasonConfig)
	b.WantBad(14, nil, models.ReasonConfig)

	// The controller is switched off, and on again.
	plc.Close()
	b.WantState("error")
	b.WantBad(1, 21.3, models.ReasonComm)
	plc = controller(t, addr)
	b.WantState("online")
	good()

	// A program is downloaded: the connection is closed, a tag is gone, one is
	// new, one has changed its type.
	plc.Lock()
	delete(plc.Tags, "small")
	plc.Tags["nothing"] = &enipsim.Tag{Type: 0xC3, Data: []byte{9, 0}}
	plc.Tags["level"] = &enipsim.Tag{Type: 0xC4, Data: enipsim.DINT(80)}
	plc.Unlock()
	plc.Hang()
	b.WantBad(2, 5, models.ReasonConfig)
	b.Want(11, 9)
	b.Want(1, 80)
	b.MustWrite(1, 81.0)

	// While the controller does not allow it, its tags are bad and it is there.
	plc.Lock()
	plc.State = 0x10
	plc.Unlock()
	b.WantBad(1, 81, models.ReasonDevice)
	plc.Lock()
	plc.State = 0
	plc.Unlock()
	b.Want(1, 81)

	ids, err := b.Identify()
	if err != nil || len(ids) != 1 || ids[0].Model != "1756-L83E/B" || ids[0].Serial != "DEADBEEF" || ids[0].Address != addr {
		t.Errorf("identity %+v %v", ids, err)
	}
}

func TestReconfigured(t *testing.T) {
	plc, other := controller(t, "127.0.0.1:0"), controller(t, "127.0.0.1:0")
	opened := func(p *enipsim.PLC) int { p.Lock(); defer p.Unlock(); return p.Opened }
	b := drivertest.Start(t, "enip", newProtocol, connection(plc.Addr()), drivertest.Tag(1, "Level", "REAL"))
	b.Want(1, 21.3)
	b.Change(func(_ *models.Gateway, tags *[]models.Tag) { (*tags)[0].Code = "Pump.Speed" })
	b.Want(1, 1450)
	if n := opened(plc); n != 1 {
		t.Errorf("%d connections to change the address of a tag", n)
	}
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig = connection(other.Addr()) })
	if !drivertest.Eventually(func() bool { plc.Lock(); defer plc.Unlock(); return opened(other) == 1 && plc.Open == 0 }) {
		t.Error("the driver did not leave the controller for the other")
	}
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["path"] = "1,x" })
	b.WantState("error")
	b.WantBad(1, 1450, models.ReasonConfig)
}

func TestWrite(t *testing.T) {
	plc := controller(t, "127.0.0.1:0")
	b := drivertest.Start(t, "enip", newProtocol, connection(plc.Addr()), program()...)
	b.WantState("online")
	for tag, v := range map[int]interface{}{1: 80.5, 2: -128, 3: false, 4: int64(9007199254740993), 5: false, 6: "Città 2", 7: -7, 8: 900.0, 9: false} {
		b.MustWrite(tag, v)
	}
	plc.Lock()
	if s := plc.Tags["status"].Data; s[0] != 0 {
		t.Errorf("Status is % X", s)
	}
	plc.Unlock()
	refused := func(tag int, v interface{}, why string) {
		t.Helper()
		if res := b.Write(tag, v); res.Success || !strings.Contains(res.Message, why) {
			t.Errorf("tag %d = %v: %v %q, want %q", tag, v, res.Success, res.Message, why)
		}
	}
	refused(2, 300, "does not fit a SINT")
	refused(6, strings.Repeat("x", 83), "holds 82")
	refused(10, "x", "can only be read")
	refused(11, 1.0, "no such tag")
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["writes_enabled"] = false })
	if !drivertest.Eventually(func() bool { return strings.Contains(b.Write(1, 80.5).Message, "writes_enabled") }) {
		t.Error("writes with writes_enabled off")
	}
	b.Want(1, 80.5)
}

// The upload puts in the database what the controller has, while the tags go on
// being read.
func TestUpload(t *testing.T) {
	db := dbtest.Open(t)
	if _, err := db.ExecContext(t.Context(), `
		WITH o AS (INSERT INTO organizations (name) VALUES ('Prova') RETURNING id),
			s AS (INSERT INTO sites (org_id, name) SELECT id, 'Sede' FROM o RETURNING id),
			a AS (INSERT INTO areas (site_id, name) SELECT id, 'Area' FROM s RETURNING id)
		INSERT INTO gateways (id, area_id, name, driver_type, connection_config) SELECT 1, id, 'PLC', 'ETHERNET_IP', '{}' FROM a`); err != nil {
		t.Fatal(err)
	}
	plc := controller(t, "127.0.0.1:0")
	var p *protocol
	b := drivertest.Start(t, "enip", func(r *fielddriver.Runtime) fielddriver.Protocol {
		r.DB = dbtest.AsDriver(t, db)
		p = newProtocol(r).(*protocol)
		return p
	}, connection(plc.Addr()), drivertest.Tag(1, "Level", "REAL"))
	b.WantState("online")
	upload := func(want string) (message string, tags int) {
		t.Helper()
		var status, product string
		p.onDiscover("", nil)
		if !drivertest.Eventually(func() bool { return !p.uploading.Load() }) {
			t.Fatal("the upload does not end")
		}
		if err := db.QueryRowContext(t.Context(), `SELECT status, COALESCE(error, ''), product_name, (SELECT count(*) FROM enip_tags WHERE gateway_id = 1)
			FROM enip_discovery WHERE gateway_id = 1`).Scan(&status, &message, &product, &tags); err != nil || status != want || product != "1756-L83E/B" {
			t.Errorf("the upload is %q (%s), of %q: %v", status, message, product, err)
		}
		return message, tags
	}
	if message, tags := upload("done"); message != "" || tags != len(plc.Tags) {
		t.Errorf("%d tags of %d, %q", tags, len(plc.Tags), message)
	}
	var kind, members string
	if err := db.QueryRowContext(t.Context(), `SELECT type, members::text FROM enip_tags WHERE name = 'pump'`).Scan(&kind, &members); err != nil ||
		kind != "Motor" || !strings.Contains(members, `"Running"`) || strings.Contains(members, "ZZZ") {
		t.Errorf("pump is a %s with %s: %v", kind, members, err)
	}
	// A list that is not read to the end does not replace the one there is.
	plc.Close()
	if _, tags := upload("error"); tags != len(plc.Tags) {
		t.Errorf("%d tags left", tags)
	}
}

// cpppo is an independent implementation of a controller, in Python.
func TestAgainstCpppo(t *testing.T) {
	python := os.Getenv("OPENEDGE_BACNET_PYTHON")
	if python == "" || exec.CommandContext(t.Context(), python, "-c", "import cpppo").Run() != nil {
		t.Skip("no Python with cpppo in OPENEDGE_BACNET_PYTHON")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // a test
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	run := func() (stop func()) {
		cmd := exec.Command(python, "-I", "-m", "cpppo.server.enip", "--address", addr, "Speed=REAL", "Count=DINT", "Levels=REAL[10]", "Small=SINT", //nolint:gosec,noctx // stopped by stop
			"Name=STRING", "Motor.Running=BOOL", "Program:Main.Counter=INT", "Status=DINT", "Total=LINT")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		return func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }
	}
	stop := run()
	defer func() { stop() }()
	b := drivertest.Start(t, "enip", newProtocol, connection(addr), drivertest.Tag(1, "Speed", "REAL"), drivertest.Tag(2, "Count", "DINT"),
		drivertest.Tag(3, "Levels[3]", "REAL"), drivertest.Tag(4, "Small:SINT", "INT"), drivertest.Tag(5, "Name", "STRING"), drivertest.Tag(6, "Motor.Running", "BOOL"),
		drivertest.Tag(7, "Program:Main.Counter", "INT"), drivertest.Tag(8, "Status", "DINT"), drivertest.Tag(9, "Status.5", "BOOL"), drivertest.Tag(10, "Total", "LINT"),
		drivertest.Tag(11, "Nothing", "REAL"))
	b.WantState("online")
	b.Want(1, 0)
	for tag, v := range map[int]interface{}{1: 12.5, 2: -70000, 3: 3.25, 4: -5, 5: "Linea 1", 6: true, 7: 7, 8: 33, 10: int64(1<<53 + 1)} {
		b.MustWrite(tag, v)
	}
	b.Want(9, true)
	b.WantBad(11, nil, models.ReasonConfig)
	if res := b.Write(4, 300); res.Success {
		t.Error("300 in a SINT")
	}
	stop()
	b.WantBad(1, 12.5, models.ReasonComm)
	time.Sleep(time.Second)
	stop = run()
	b.Want(1, 0)
}
