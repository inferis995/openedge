package main

import (
	"database/sql"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver/drivertest"
	"github.com/ralph/industrial-edge-middleware/internal/mbus/mbussim"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

func init() { atMost, maxPause = 400*time.Millisecond, time.Second }

func bus(t *testing.T, meters ...*mbussim.Meter) (*mbussim.Bus, map[string]interface{}) {
	t.Helper()
	b, err := mbussim.Listen("127.0.0.1:0", meters...)
	if err != nil {
		t.Fatal(err)
	}
	b.Complain = t.Errorf
	t.Cleanup(b.Close)
	return b, map[string]interface{}{"host": "127.0.0.1", "port": b.Port(), "baud": 38400, "timeout_ms": 100}
}

func change(b *mbussim.Bus, fn func()) {
	b.Lock()
	defer b.Unlock()
	fn()
}

func TestDriver(t *testing.T) {
	heat := &mbussim.Meter{Primary: 5, ID: "12345678", Medium: 4, Telegrams: []string{
		"0406 40E20100" + "025A 8C02" + "0C78 78563400" + "026C 453C" + "01FD17 03",
		"0706 FFFFFFFFFFFFFF7F" + "0C13 010000E0" + "325A FF01" + "0013" + "02FD48 0109"}}
	water := &mbussim.Meter{ID: "22334455", Medium: 7, Telegrams: []string{"0413 10270000"}}
	line, conn := bus(t, heat, water)
	b := drivertest.Start(t, "mbus", newProtocol, conn,
		drivertest.Tag(1, "5/0", "LREAL"),
		drivertest.Tag(2, "5/025A", "REAL"),
		drivertest.Tag(3, "5/0C78", "STRING"),
		drivertest.Tag(4, "5/3", "STRING"),
		drivertest.Tag(5, "5/01FD17", "INT"),
		drivertest.Tag(6, "5/0706", "LINT"),
		drivertest.Tag(7, "5/0C13", "REAL"), // the meter shows an error code
		drivertest.Tag(8, "5/325A", "REAL"), // of an error state
		drivertest.Tag(9, "5/0013", "STRING"),
		drivertest.Tag(10, "5/9", "REAL"),
		drivertest.Tag(11, "5/99", "REAL"), // there is no such record
		drivertest.Tag(12, "22334455/0", "REAL"),
		drivertest.Tag(13, "5/0", "BOOL"),
		drivertest.Tag(14, "300/0", "REAL"),
		drivertest.Tag(15, "5/8", "REAL"), // the record has no data
	)
	b.WantState("online")
	b.Want(1, 123456)
	b.Want(2, 65.2)
	b.Want(3, "00345678")
	b.Want(4, "2026-12-05")
	b.Want(5, 3)
	b.Want(6, int64(9223372036854775807))
	b.WantBad(7, nil, models.ReasonDevice)
	b.WantBad(9, nil, models.ReasonConfig) // it says that the record carries no value
	b.Want(10, 230.5)
	b.WantBad(11, nil, models.ReasonConfig)
	b.Want(12, 10)
	b.Want(13, true)
	b.WantBad(14, nil, models.ReasonConfig)
	b.WantBad(15, nil, models.ReasonNoData)
	if v, _ := b.Last(8); v.Quality != models.QualityUncertain || v.Reason != models.ReasonDevice || !drivertest.Same(v.Value, 51.1) {
		t.Errorf("a value of an error state: %+v", v)
	}
	if res := b.Write(1, 5); res.Success {
		t.Error("a meter was written")
	}

	// The meter's own state is everything's.
	change(line, func() { heat.Status = 0x08 })
	b.WantBad(1, 123456, models.ReasonDevice)
	b.Want(12, 10)
	change(line, func() { heat.Status = 0 })
	b.Want(1, 123456)

	// One that does not answer is alone in it; it comes back by itself.
	change(line, func() { heat.Mute = true })
	b.WantBad(1, 123456, models.ReasonComm)
	b.WantBad(2, 65.2, models.ReasonComm)
	change(line, func() { water.Telegrams = []string{"0413 204E0000"} })
	b.Want(12, 20)
	b.WantState("online")
	change(line, func() { heat.Mute, heat.Telegrams = false, []string{"0406 41E20100" + "025A 9602"} })
	b.Want(1, 123457)
	b.Want(2, 66.2)
}

// The bus is asked at the pace of the meters, not of the tags.
func TestPace(t *testing.T) {
	m := &mbussim.Meter{Primary: 5, ID: "12345678", Telegrams: []string{"0413 10270000" + "025A 8C02"}}
	line, conn := bus(t, m)
	b := drivertest.Start(t, "mbus", newProtocol, conn, drivertest.Tag(1, "5/0", "REAL"),
		drivertest.Tag(2, "5/1", "REAL", func(t *models.Tag) { ms := 50; t.ScanRateMs = &ms }))
	b.Want(1, 10)
	b.Want(2, 65.2)
	change(line, func() { m.Reads = 0 })
	time.Sleep(4 * atMost)
	line.Lock()
	defer line.Unlock()
	if m.Reads < 3 || m.Reads > 5 {
		t.Errorf("read %d times in four times the least pause", m.Reads)
	}
}

func TestSilentBus(t *testing.T) {
	one := &mbussim.Meter{Primary: 1, ID: "10000001", Telegrams: []string{"0413 E8030000"}}
	two := &mbussim.Meter{Primary: 2, ID: "10000002", Telegrams: []string{"0413 D0070000"}}
	line, conn := bus(t, one, two)
	b := drivertest.Start(t, "mbus", newProtocol, conn, drivertest.Tag(1, "1/0", "REAL"),
		drivertest.Tag(2, "10000002/0", "REAL", func(t *models.Tag) { ms := 700; t.ScanRateMs = &ms }))
	b.Want(1, 1)
	b.Want(2, 2)
	change(line, func() { line.Deaf = true })
	b.WantState("error")
	b.WantBad(1, 1, models.ReasonComm)
	b.WantBad(2, 2, models.ReasonComm)
	// Only one of them comes back, the one that is not read first.
	change(line, func() { line.Deaf, one.Mute, two.Telegrams = false, true, []string{"0413 B80B0000"} })
	b.WantState("online")
	b.Want(2, 3)
	b.WantBad(1, 1, models.ReasonComm)
	change(line, func() { one.Mute = false })
	b.Want(1, 1)
	// The converter goes.
	line.Close()
	b.WantState("error")
	b.WantBad(2, 3, models.ReasonComm)
}

func TestReconfiguration(t *testing.T) {
	line, conn := bus(t, &mbussim.Meter{Primary: 5, ID: "12345678", Telegrams: []string{"0413 10270000" + "025A 8C02"}})
	other, conn2 := bus(t, &mbussim.Meter{Primary: 5, ID: "87654321", Telegrams: []string{"0413 20030000" + "025A 9602"}})
	b := drivertest.Start(t, "mbus", newProtocol, conn, drivertest.Tag(1, "5/0", "REAL"))
	b.Want(1, 10)
	b.Change(func(_ *models.Gateway, tags *[]models.Tag) { *tags = append(*tags, drivertest.Tag(2, "5/1", "REAL")) })
	b.Want(2, 65.2)
	change(line, func() {
		if line.Connections != 1 {
			t.Errorf("a new tag made %d connections", line.Connections)
		}
	})
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig = conn2 })
	b.Want(1, 0.8)
	b.Want(2, 66.2)
	change(other, func() {
		if other.Connections != 1 {
			t.Errorf("%d connections to the new address", other.Connections)
		}
	})
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig = map[string]interface{}{"baud": 2400} })
	b.WantBad(1, 0.8, models.ReasonConfig)
	b.WantState("error")
}

// python starts a simulator of the acceptance run: its M-Bus side is
// pyMeterBus.
func python(t *testing.T) (address, control string) {
	t.Helper()
	py := os.Getenv("OPENEDGE_BACNET_PYTHON")
	if py == "" || exec.CommandContext(t.Context(), py, "-c", "import meterbus").Run() != nil {
		t.Skip("OPENEDGE_BACNET_PYTHON does not name a Python with pyMeterBus")
	}
	address, control = free(t), free(t)
	_, port, _ := net.SplitHostPort(control)
	cmd := exec.CommandContext(t.Context(), py, "-I", "../../test/acceptance/mbussim.py", "--address", address, "--control", port)
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	if !drivertest.Eventually(func() bool {
		c, err := net.Dial("tcp", address)
		if err == nil {
			_ = c.Close()
		}
		return err == nil
	}) {
		t.Fatal("the simulator does not start")
	}
	return address, control
}

func free(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().String()
}

func get(t *testing.T, url string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
}

func TestAgainstPyMeterBus(t *testing.T) {
	address, control := python(t)
	host, port, _ := net.SplitHostPort(address)
	b := drivertest.Start(t, "mbus", newProtocol, map[string]interface{}{"host": host, "port": port, "baud": 9600, "timeout_ms": 200},
		drivertest.Tag(1, "5/0", "LREAL"), drivertest.Tag(2, "5/4", "REAL"), drivertest.Tag(3, "6/2", "REAL"),
		drivertest.Tag(4, "33000001/1", "REAL"), drivertest.Tag(5, "33000002/0405", "REAL"), drivertest.Tag(6, "0/0", "REAL"))
	b.Want(1, 123456)
	b.Want(2, 65.2)
	b.Want(3, 300.25)
	b.Want(4, 230.1)
	b.Want(5, 2750)
	b.WantBad(6, nil, models.ReasonComm) // two meters answer together
	get(t, "http://"+control+"/set?id=12345678&energy=123500&flow_temp=70.5")
	b.Want(1, 123500)
	b.Want(2, 70.5)
}

// withDB is a driver that has the database, with a gateway 1 in it.
func withDB(t *testing.T) (*sql.DB, func(*fielddriver.Runtime) fielddriver.Protocol, func() *protocol) {
	t.Helper()
	db := dbtest.Open(t)
	for _, q := range []string{
		`INSERT INTO organizations (id, name) VALUES (77, 'O')`,
		`INSERT INTO sites (id, org_id, name) VALUES (77, 77, 'S')`,
		`INSERT INTO areas (id, site_id, name) VALUES (77, 77, 'A')`,
		`INSERT INTO gateways (id, area_id, name, driver_type, connection_config) VALUES (1, 77, 'G', 'MBUS', '{}')
			ON CONFLICT (id) DO UPDATE SET driver_type = 'MBUS'`,
		`INSERT INTO mbus_discovery (gateway_id, status) VALUES (1, 'running')`,
	} {
		if _, err := db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	made := make(chan *protocol, 1)
	return db, func(r *fielddriver.Runtime) fielddriver.Protocol {
		r.DB = dbtest.AsDriver(t, db)
		p := newProtocol(r).(*protocol)
		made <- p
		return p
	}, func() *protocol { return <-made }
}

func discovery(t *testing.T, db *sql.DB) string {
	t.Helper()
	var status, message string
	var meters int
	if err := db.QueryRowContext(t.Context(), `SELECT status, meters, COALESCE(error, '') FROM mbus_discovery WHERE gateway_id = 1`).
		Scan(&status, &meters, &message); err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(fmt.Sprintf("%s %d %s", status, meters, message))
}

func catalog(t *testing.T, db *sql.DB) string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT address || ' ' || manufacturer || ' ' || COALESCE(jsonb_array_length(records), 0)
		|| CASE WHEN error IS NULL THEN '' ELSE '!' END FROM mbus_meters WHERE gateway_id = 1 ORDER BY length(address), address`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}

func TestDiscovery(t *testing.T) {
	address, _ := python(t)
	db, newP, made := withDB(t)
	host, port, _ := net.SplitHostPort(address)
	b := drivertest.Start(t, "mbus", newP, map[string]interface{}{"host": host, "port": port, "baud": 9600, "timeout_ms": 100},
		drivertest.Tag(1, "5/0", "LREAL"), drivertest.Tag(2, "9/0", "LREAL"))
	p := made()
	// A search that ended with the process is not running.
	if s := discovery(t, db); !strings.HasPrefix(s, "error 0 the driver was restarted") {
		t.Errorf("at the start: %s", s)
	}
	b.Want(1, 123456)
	// The tags are read while the bus is searched.
	p.onDiscover("", []byte(`{"mode":"both","low":0,"high":10}`))
	if !drivertest.Eventually(func() bool { return discovery(t, db) == "running 0" }) {
		t.Error(discovery(t, db))
	}
	before := b.Runtime.Status().Reads
	done := func() bool { return discovery(t, db) == "done 4" }
	if !drivertest.Eventually(done) && !drivertest.Eventually(done) { // digit after digit: it is long
		t.Error(discovery(t, db))
	}
	if after := b.Runtime.Status().Reads; after-before < 3 {
		t.Errorf("%d readings during the search", after-before)
	}
	if s := catalog(t, db); s != "5 KAM 6, 6 ZRI 3, 33000001 ABB 3, 33000002 ABB 3" {
		t.Errorf("found: %s", s)
	}
}

func TestCatalog(t *testing.T) {
	db, newP, made := withDB(t)
	m := &mbussim.Meter{Primary: 5, ID: "12345678", Telegrams: []string{"0413 10270000" + "055B 0000C07F" + "0DFD11 04 00FC6C42"}}
	line, conn := bus(t, m, &mbussim.Meter{Primary: 6, ID: "66666666", Refuse: []byte{8}})
	b := drivertest.Start(t, "mbus", newP, conn, drivertest.Tag(1, "5/0", "REAL"), drivertest.Tag(2, "9/0", "REAL"), drivertest.Tag(3, "5/2", "STRING"))
	b.Want(1, 10)
	b.Want(3, "Blü")
	eventually := func(want string) {
		t.Helper()
		if !drivertest.Eventually(func() bool { return catalog(t, db) == want }) {
			t.Errorf("%q, want %q", catalog(t, db), want)
		}
	}
	eventually("5 KAM 3")
	// Its records stay when it does not answer, with the time they are of.
	change(line, func() { m.Mute = true })
	eventually("5 KAM 3!")
	p := made()
	change(line, func() { m.Mute = false })
	eventually("5 KAM 3")
	p.discover(request{Mode: "primary", Low: 5, High: 7})
	eventually("5 KAM 3, 6  0!")
	if s := discovery(t, db); s != "done 2" {
		t.Error(s)
	}
	p.Close()
	p.discover(request{Mode: "primary"})
	if s := discovery(t, db); !strings.HasPrefix(s, "error 0 the gateway does not read a bus") {
		t.Error(s)
	}
}
