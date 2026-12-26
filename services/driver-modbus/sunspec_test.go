package main

import (
	"bufio"
	"math"
	"net"
	"os"
	"os/exec"
	"strconv"
	"testing"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver/drivertest"
	"github.com/ralph/industrial-edge-middleware/internal/modbus/modbussim"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/sunspec"
)

// The inverter of the acceptance tests: a simulator in Python, written from
// the specifications, that shares nothing with this code.
func inverter(t *testing.T) (port int) {
	t.Helper()
	python := os.Getenv("OPENEDGE_BACNET_PYTHON")
	if python == "" {
		t.Skip("OPENEDGE_BACNET_PYTHON not set (any Python 3)")
	}
	free := func() int {
		ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ln.Close() }()
		return ln.Addr().(*net.TCPAddr).Port
	}
	port = free()
	cmd := exec.CommandContext(t.Context(), python, "-I", "../../test/acceptance/sunspecsim.py", "--port", strconv.Itoa(port), "--control", strconv.Itoa(free()))
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	if !bufio.NewScanner(out).Scan() {
		t.Fatal("the simulator does not start")
	}
	return port
}

//nolint:gocyclo // one device, from the discovery to its tags
func TestSunSpec(t *testing.T) {
	port := inverter(t)
	db := dbtest.Open(t)
	if _, err := db.ExecContext(t.Context(), `
		INSERT INTO organizations (id, name) VALUES (1, 'Org') ON CONFLICT DO NOTHING;
		INSERT INTO sites (id, org_id, name) VALUES (1, 1, 'Site');
		INSERT INTO areas (id, site_id, name) VALUES (1, 1, 'Area');
		INSERT INTO gateways (id, area_id, name, driver_type, connection_config) VALUES (1, 1, 'Inverter', 'MODBUS_TCP', '{}')`); err != nil {
		t.Fatal(err)
	}
	var p *protocol
	start := func(cfg map[string]interface{}, tags ...models.Tag) *drivertest.Bench {
		return drivertest.Start(t, "modbus", func(r *fielddriver.Runtime) fielddriver.Protocol {
			r.DB = dbtest.AsDriver(t, db)
			p = newProtocol(r).(*protocol)
			return p
		}, cfg, tags...)
	}
	status := func() (status string, models int, message *string, base *int) {
		t.Helper()
		if err := db.QueryRowContext(t.Context(), `SELECT status, models, error, base FROM sunspec_discovery WHERE gateway_id = 1`).
			Scan(&status, &models, &message, &base); err != nil {
			t.Fatal(err)
		}
		return status, models, message, base
	}

	// A device that is not SunSpec: the discovery says so, and the readings go
	// on.
	other := modbussim.New(modbussim.NewUnit(10))
	b := start(listen(t, other), drivertest.Tag(1, "40001", "INT"))
	b.Want(1, 0)
	p.discover(sunspec.Bases)
	if s, _, message, _ := status(); s != "error" || message == nil {
		t.Errorf("a device without SunSpec: %s, %v", s, message)
	}
	b.WantState("online")

	// The inverter, read in requests of 50 registers.
	b = start(map[string]interface{}{"host": "127.0.0.1", "port": port, "max_registers": 50}, drivertest.Tag(1, "440001", "UINT"))
	b.Want(1, 0x5375)
	p.onDiscover("", []byte(`{}`))
	drivertest.Eventually(func() bool { s, _, _, _ := status(); return s == "done" })
	if s, n, message, base := status(); s != "done" || n != 4 || message != nil || base == nil || *base != 40000 {
		t.Errorf("the discovery: %s, %d models, %v, base %v", s, n, message, base)
	}
	rows, err := db.QueryContext(t.Context(), `SELECT address, model_id, length, registers FROM sunspec_models WHERE gateway_id = 1 ORDER BY address`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var tags []models.Tag
	want := map[int]float64{}
	for rows.Next() {
		var f sunspec.Found
		var registers pq.Int64Array
		if err := rows.Scan(&f.Address, &f.ID, &f.Length, &registers); err != nil {
			t.Fatal(err)
		}
		for _, r := range registers {
			f.Registers = append(f.Registers, uint16(r))
		}
		values, err := sunspec.Decode(&f)
		if err != nil {
			t.Fatal(err)
		}
		for i := range values {
			if tag, ok := sunspec.TagFor(&values[i], false); ok && values[i].Implemented {
				tag.ID, tag.Rev, tag.Alias = len(tags)+1, 1, values[i].Point
				tags = append(tags, tag)
				want[tag.ID] = values[i].Value
			}
		}
	}
	if err := rows.Err(); err != nil || len(tags) < 30 {
		t.Fatalf("%d tags, %v", len(tags), err)
	}
	// The tags made of the points read what the discovery decoded.
	b.Change(func(_ *models.Gateway, all *[]models.Tag) { *all = tags })
	for _, tag := range tags {
		b.Want(tag.ID, math.Round(want[tag.ID]*1e6)/1e6)
	}
}
