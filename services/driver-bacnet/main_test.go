package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver/drivertest"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// The devices are BACpypes3 ones, an implementation of the protocol that is
// not ours: OPENEDGE_BACNET_PYTHON names a Python that has it.

// sim is a device that runs, and a client to change what it holds with.
type sim struct {
	t      *testing.T
	number uint32
	addr   bacnet.Address
	args   []string
	cmd    *exec.Cmd
	client *bacnet.Client
}

func freePort(t *testing.T) int {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	return c.LocalAddr().(*net.UDPAddr).Port
}

// controller starts testdata/device.py.
func controller(t *testing.T, number uint32, args ...string) *sim {
	t.Helper()
	return simulator(t, "testdata/device.py", number, args...)
}

func simulator(t *testing.T, script string, number uint32, args ...string) *sim {
	t.Helper()
	addr, err := bacnet.ParseAddress(fmt.Sprintf("127.0.0.1:%d", freePort(t)))
	if err != nil {
		t.Fatal(err)
	}
	c, err := bacnet.NewClient(&bacnet.Config{LocalAddr: "127.0.0.1:0", Timeout: time.Second, Retries: 2})
	if err != nil {
		t.Fatal(err)
	}
	s := &sim{t: t, number: number, addr: addr, client: c,
		args: append([]string{"-I", script, "--address", addr.String(), "--instance", fmt.Sprint(number)}, args...)}
	s.start()
	t.Cleanup(func() { s.stop(); _ = c.Close() })
	return s
}

func (s *sim) start() {
	s.t.Helper()
	python := os.Getenv("OPENEDGE_BACNET_PYTHON")
	if python == "" {
		s.t.Skip("OPENEDGE_BACNET_PYTHON is not set (a Python with bacpypes3)")
	}
	s.cmd = exec.Command(python, s.args...)
	s.cmd.Stderr = os.Stderr
	// Its clock is of another time zone than the driver's.
	s.cmd.Env = append(os.Environ(), "TZ=Asia/Tokyo")
	if err := s.cmd.Start(); err != nil {
		s.t.Fatal(err)
	}
	me := bacnet.ObjectID{Type: bacnet.ObjectDevice, Instance: s.number}
	if !drivertest.Eventually(func() bool {
		_, err := s.client.ReadProperty(context.Background(), s.addr, me, bacnet.PropObjectName, nil)
		return err == nil
	}) {
		s.t.Fatal("the simulator does not answer")
	}
}

func (s *sim) stop() {
	_ = s.cmd.Process.Kill()
	_ = s.cmd.Wait()
}

func (s *sim) signal(sig syscall.Signal) {
	s.t.Helper()
	if err := s.cmd.Process.Signal(sig); err != nil {
		s.t.Fatal(err)
	}
}

func objectID(t *testing.T, code string) bacnet.ObjectID {
	t.Helper()
	ref, err := bacnet.ParsePointRef(code)
	if err != nil {
		t.Fatal(err)
	}
	return ref.Object
}

// set writes a property of the device, as somebody working on it would.
func (s *sim) set(code string, property uint32, v interface{}, priority uint8) {
	s.t.Helper()
	if err := s.client.WriteProperty(context.Background(), s.addr, objectID(s.t, code), property, nil, v, priority); err != nil {
		s.t.Fatalf("%s: %v", code, err)
	}
}

// flags sets the status flags: "0100" is a fault.
func (s *sim) flags(code, flags string) {
	s.t.Helper()
	var b byte
	for i, c := range flags {
		if c == '1' {
			b |= 0x80 >> i
		}
	}
	if err := s.client.WritePropertyRaw(context.Background(), s.addr, objectID(s.t, code), bacnet.PropStatusFlags, []byte{0x82, 0x04, b}); err != nil {
		s.t.Fatalf("%s: %v", code, err)
	}
}

func (s *sim) held(code string, property uint32) interface{} {
	s.t.Helper()
	v, err := s.client.ReadProperty(context.Background(), s.addr, objectID(s.t, code), property, nil)
	if err != nil {
		s.t.Fatalf("%s: %v", code, err)
	}
	return v
}

// connection is a gateway that reads some devices, with quick timeouts.
func connection(t *testing.T, more map[string]interface{}, devices ...*sim) map[string]interface{} {
	t.Helper()
	addresses := map[string]interface{}{}
	for _, d := range devices {
		addresses[fmt.Sprint(d.number)] = d.addr.String()
	}
	c := map[string]interface{}{"local_ip": "127.0.0.1", "local_port": freePort(t), "device_addresses": addresses, "timeout_ms": 400, "retries": 1}
	for k, v := range more {
		c[k] = v
	}
	return c
}

func rate(ms int) func(*models.Tag) { return func(t *models.Tag) { t.ScanRateMs = &ms } }

// every is a tag for each type of point, with what the device holds.
var every = []struct {
	address, dataType string
	value             interface{}
}{
	{"1001/AI:1", "REAL", 21.3},
	{"1001/analog-output:1/present-value", "REAL", 40},
	{"1001/AV:1", "INT", 19},
	{"1001/BI:1", "BOOL", true},
	{"1001/BO:1", "BOOL", false},
	{"1001/BV:1", "DINT", 0},
	{"1001/MSI:1", "DINT", 3},
	{"1001/MSO:1", "INT", 1},
	{"1001/MSV:1", "DINT", 2},
	{"1001/IV:1", "DINT", -70000},
	{"1001/PIV:1", "UDINT", 3000000000},
	{"1001/LAV:1", "LREAL", 123456789.125},
	{"1001/CSV:1", "STRING", "Pronto"},
	{"1001/ACC:1", "UDINT", 4000000000},
	{"1001/AI:1/units", "DINT", 62},
	{"1001/AI:1/status-flags", "STRING", "0000"},
	{"1001/MSV:1/state-text[2]", "STRING", "Comfort"},
	{"1001/AV:1/priority-array[0]", "DINT", 16},
	{"1001/DEV:1001/model-name", "STRING", "Test device"},
}

// A device reads the same whatever it can do: with everything, and with short
// messages, no segments and no ReadPropertyMultiple. What it does not have is
// an error of that point alone.
func TestEveryType(t *testing.T) {
	for name, limits := range map[string][]string{"complete": nil, "small": {"--max-apdu", "206"}, "smallest": {"--max-apdu", "128", "--no-rpm"}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := controller(t, 1001, append([]string{"--extra", "60"}, limits...)...)
			var tags []models.Tag
			for i, p := range every {
				tags = append(tags, drivertest.Tag(i+1, p.address, p.dataType))
			}
			for i := range 60 {
				tags = append(tags, drivertest.Tag(100+i, fmt.Sprintf("1001/AV:%d", 100+i), "REAL"))
			}
			tags = append(tags, drivertest.Tag(200, "1001/AI:77", "REAL"), drivertest.Tag(201, "1001/AI:1/max-pres-value", "REAL"),
				drivertest.Tag(202, "AI:1", "REAL"), drivertest.Tag(203, "1001/AI:1/object-name", "REAL"), drivertest.Tag(204, "1001/MSV:1/state-text[9]", "STRING"))
			b := drivertest.Start(t, "bacnet", newProtocol, connection(t, nil, d), tags...)
			for i, p := range every {
				b.Want(i+1, p.value)
			}
			for i := range 60 {
				b.Want(100+i, i)
			}
			for id := 200; id <= 204; id++ {
				b.WantBad(id, nil, models.ReasonConfig)
			}
			b.WantState("online")
			for _, want := range []string{"device 1001 has no AI:77", "does not say which device", "make the tag a STRING"} {
				if !strings.Contains(b.Problems(), want) {
					t.Errorf("the diagnostics do not say %q: %s", want, b.Problems())
				}
			}
			d.set("AI:1", bacnet.PropPresentValue, float32(-7.25), 0)
			b.Want(1, -7.25)
		})
	}
}

// What a device says of its values becomes their quality, whether they are
// read or the device reports them.
func TestStatusFlags(t *testing.T) {
	for name, cov := range map[string]bool{"read": false, "reported": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := controller(t, 1001)
			b := drivertest.Start(t, "bacnet", newProtocol, connection(t, map[string]interface{}{"cov_enabled": cov}, d),
				drivertest.Tag(1, "1001/AI:1", "REAL"), drivertest.Tag(2, "1001/AI:1/units", "DINT"))
			b.Want(1, 21.3)
			quality := func(q int, reason string) {
				t.Helper()
				if !drivertest.Eventually(func() bool { v, _ := b.Last(1); return v.Quality == q && v.Reason == reason }) {
					v, _ := b.Last(1)
					t.Errorf("%v, want quality %d %q", v, q, reason)
				}
			}
			d.flags("AI:1", "0001") // out of service
			quality(models.QualityUncertain, models.ReasonManual)
			d.flags("AI:1", "0010") // overridden
			quality(models.QualityUncertain, models.ReasonManual)
			d.set("AI:1", bacnet.PropReliability, bacnet.Enumerated(4), 0) // open loop
			d.flags("AI:1", "0100")
			b.WantBad(1, 21.3, models.ReasonSensor)
			if !strings.Contains(b.Problems(), "open loop") {
				t.Errorf("the diagnostics do not say why: %s", b.Problems())
			}
			d.set("AI:1", bacnet.PropReliability, bacnet.Enumerated(12), 0) // communication failure
			d.flags("AI:1", "1100")
			b.WantBad(1, 21.3, models.ReasonComm)
			d.flags("AI:1", "1000") // in alarm: a good value all the same
			b.Want(1, 21.3)
			b.Want(2, 62)
		})
	}
}

// A device that is silent is the matter of its own tags.
func TestSilentDevice(t *testing.T) {
	good, bad := controller(t, 1001), controller(t, 1002)
	c := connection(t, nil, good, bad)
	b := drivertest.Start(t, "bacnet", newProtocol, c, drivertest.Tag(1, "1001/AI:1", "REAL"), drivertest.Tag(2, "1002/AI:1", "REAL"),
		drivertest.Tag(3, "1003/AI:1", "REAL"), drivertest.Tag(4, "1002/AV:1", "REAL", rate(3600_000)))
	b.Want(1, 21.3)
	b.Want(2, 21.3)
	b.Want(4, 19)
	b.WantBad(3, nil, models.ReasonComm) // nobody has this number

	bad.signal(syscall.SIGSTOP)
	b.WantBad(2, 21.3, models.ReasonComm)
	b.WantBad(4, 19, models.ReasonComm)
	b.WantState("online")
	for i := range 5 { // the other goes on at its rate
		start := time.Now()
		good.set("AI:1", bacnet.PropPresentValue, float32(i), 0)
		b.Want(1, i)
		if took := time.Since(start); took > time.Second {
			t.Errorf("a change took %s", took)
		}
	}
	bad.signal(syscall.SIGCONT)
	b.Want(2, 21.3)
	b.Want(4, 19)

	// None answers: it is the gateway that has lost its devices.
	good.signal(syscall.SIGSTOP)
	bad.signal(syscall.SIGSTOP)
	b.WantBad(1, 4, models.ReasonComm)
	b.WantState("error")
	good.signal(syscall.SIGCONT)
	b.Want(1, 4)
	b.WantState("online")
}

// An address answers with another number: somebody mistook one of the two.
func TestWrongDevice(t *testing.T) {
	d := controller(t, 1001)
	d.number = 2002
	b := drivertest.Start(t, "bacnet", newProtocol, connection(t, map[string]interface{}{"device_instance": 2002, "host": d.addr.String()}),
		drivertest.Tag(1, "AI:1", "REAL"))
	b.WantBad(1, nil, models.ReasonConfig)
	if !strings.Contains(b.Problems(), "is not number 2002") {
		t.Error(b.Problems())
	}
}

// Changes are reported as they happen, whatever the rate of the tag; a device
// that dies is found long before the next reading.
func TestChangeOfValue(t *testing.T) {
	d := controller(t, 1001, "--extra", "40")
	tags := []models.Tag{drivertest.Tag(1, "1001/AI:1", "REAL", rate(3600_000)), drivertest.Tag(2, "1001/BI:1", "BOOL", rate(3600_000)),
		drivertest.Tag(3, "1001/AI:1/units", "DINT"), drivertest.Tag(4, "1001/ACC:1", "UDINT")}
	for i := range 40 {
		tags = append(tags, drivertest.Tag(100+i, fmt.Sprintf("1001/AV:%d", 100+i), "REAL", rate(3600_000)))
	}
	b := drivertest.Start(t, "bacnet", newProtocol, connection(t, map[string]interface{}{"cov_enabled": true}, d), tags...)
	b.Want(1, 21.3)
	b.Want(2, true)
	b.Want(139, 39)
	time.Sleep(time.Second) // it subscribes to forty points
	start := time.Now()
	d.set("AI:1", bacnet.PropPresentValue, float32(25), 0)
	d.set("BI:1", bacnet.PropPresentValue, bacnet.Enumerated(0), 0)
	d.set("AV:139", bacnet.PropPresentValue, float32(-1), 0)
	b.Want(1, 25)
	b.Want(2, false)
	b.Want(139, -1)
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the changes took %s", took)
	}
	d.set("ACC:1", bacnet.PropPresentValue, uint64(5), 0) // it does not report this one: it is read
	b.Want(4, 5)

	// Nothing is left that is read often: only the check finds that it died.
	b.Change(func(_ *models.Gateway, tags *[]models.Tag) { *tags = append((*tags)[:2:2], (*tags)[4:]...) })
	d.set("AI:1", bacnet.PropPresentValue, float32(26), 0)
	b.Want(1, 26)
	d.signal(syscall.SIGSTOP)
	limit := time.Now().Add(time.Minute)
	for v, _ := b.Last(1); v.Quality == models.QualityGood && time.Now().Before(limit); v, _ = b.Last(1) {
		time.Sleep(100 * time.Millisecond)
	}
	b.WantBad(1, 26, models.ReasonComm)
	d.signal(syscall.SIGCONT)
	b.Want(1, 26)
}

// The tags change and the connection stays; an address changes and it does
// not.
func TestReconfigure(t *testing.T) {
	first, second := controller(t, 1001), controller(t, 1001)
	second.set("AI:1", bacnet.PropPresentValue, float32(5), 0)
	var p *protocol
	c := connection(t, nil, first)
	b := drivertest.Start(t, "bacnet", func(r *fielddriver.Runtime) fielddriver.Protocol {
		p = newProtocol(r).(*protocol)
		return p
	}, c, drivertest.Tag(1, "1001/AI:1", "REAL"))
	b.Want(1, 21.3)
	before := p.network()
	b.Change(func(_ *models.Gateway, tags *[]models.Tag) {
		(*tags)[0].Code = "1001/AV:1"
		*tags = append(*tags, drivertest.Tag(2, "1001/BI:1", "BOOL"))
	})
	b.Want(1, 19)
	b.Want(2, true)
	if p.network() != before {
		t.Error("another tag opened another connection")
	}
	b.Change(func(g *models.Gateway, tags *[]models.Tag) {
		(*tags)[0].Code = "1001/AI:1"
		g.ConnectionConfig["device_addresses"] = map[string]interface{}{"1001": second.addr.String()}
	})
	b.Want(1, 5)
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["write_priority"] = 3 })
	b.WantState("error")
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { delete(g.ConnectionConfig, "write_priority") })
	b.WantState("online")
}

func TestWrites(t *testing.T) {
	for name, limits := range map[string][]string{"complete": nil, "smallest": {"--max-apdu", "128", "--no-rpm"}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := controller(t, 1001, limits...)
			b := drivertest.Start(t, "bacnet", newProtocol, connection(t, map[string]interface{}{"writes_enabled": true}, d),
				drivertest.Tag(1, "1001/AO:1", "REAL"), drivertest.Tag(2, "1001/AV:1", "REAL"), drivertest.Tag(3, "1001/BO:1", "BOOL"),
				drivertest.Tag(4, "1001/BV:1", "BOOL"), drivertest.Tag(5, "1001/MSO:1", "DINT"), drivertest.Tag(6, "1001/MSV:1", "DINT"),
				drivertest.Tag(7, "1001/IV:1", "DINT"), drivertest.Tag(8, "1001/PIV:1", "UDINT"), drivertest.Tag(9, "1001/LAV:1", "LREAL"),
				drivertest.Tag(10, "1001/CSV:1", "STRING"), drivertest.Tag(11, "1001/AI:1", "REAL"), drivertest.Tag(12, "1001/AV:1/cov-increment", "REAL"),
				drivertest.Tag(13, "1001/AV:99", "REAL"))
			b.Want(1, 40)
			for tag, v := range map[int]interface{}{1: 55.5, 3: true, 4: true, 5: 3, 6: 1, 7: -5, 8: 4294967295, 9: 0.1, 10: "Avvio così"} {
				b.MustWrite(tag, v)
			}
			res := b.Write(2, 21.7)
			if !res.Success || res.Message != "written at priority 10 and read back" || !drivertest.Same(res.ReadBack, 21.7) {
				t.Errorf("%+v", res)
			}
			b.Want(2, 21.7)
			if slots := d.held("AV:1", bacnet.PropPriorityArray).([]interface{}); slots[9] != float32(21.7) {
				t.Errorf("the priorities: %v", slots)
			}
			for _, bad := range []struct {
				tag   int
				value interface{}
				why   string
			}{
				{11, 1, "analog-input points are not commanded"},
				{12, 1, "only a present value is commanded, not cov-increment"},
				{13, 1, "the device refused"},
				{5, 0, "start at 1"},
			} {
				if res := b.Write(bad.tag, bad.value); res.Success || !strings.Contains(res.Message, bad.why) {
					t.Errorf("writing %v to tag %d: %+v, want %q", bad.value, bad.tag, res, bad.why)
				}
			}

			// The operator at the panel, at priority 8, has the last word.
			d.set("AV:1", bacnet.PropPresentValue, float32(16), 8)
			b.Want(2, 16)
			if res := b.Write(2, 23); res.Success || !strings.Contains(res.Message, "priority 8 is higher and holds the point at 16") {
				t.Errorf("%+v", res)
			}
			b.Want(2, 16)
			release := func(tag int) models.WriteResult {
				cmd := models.NewWriteCommand(tag, "", nil, "")
				cmd.Release = true
				return b.Command(cmd)
			}
			if res := release(2); !res.Success || res.Message != "released priority 10: priority 8 now holds the point at 16" {
				t.Errorf("%+v", res)
			}
			d.set("AV:1", bacnet.PropPresentValue, nil, 8)
			b.Want(2, 19)
			b.MustWrite(2, 23)
			if res := release(2); !res.Success || res.Message != "released priority 10: the point is at its relinquish default, 19" {
				t.Errorf("%+v", res)
			}
			b.Want(2, 19)

			// Out of service, the point is not what the command makes it.
			d.flags("AV:1", "0001")
			if res := b.Write(2, 24); !res.Success {
				t.Errorf("%+v", res)
			}
			if !drivertest.Eventually(func() bool {
				v, _ := b.Last(2)
				return drivertest.Same(v.Value, 24) && v.Reason == models.ReasonManual
			}) {
				v, _ := b.Last(2)
				t.Errorf("%+v", v)
			}

			d.signal(syscall.SIGSTOP)
			if res := b.Write(1, 1); res.Success || !strings.Contains(res.Message, "no answer") {
				t.Errorf("%+v", res)
			}
			d.signal(syscall.SIGCONT)
			b.Want(1, 1) // it had the command, and carries it out now
			b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["writes_enabled"] = false })
			if !drivertest.Eventually(func() bool { res := b.Write(1, 1); return strings.Contains(res.Message, "writes_enabled") }) {
				t.Error("a command was taken with the commands off")
			}
		})
	}
}

// relay stands between the driver and a device, and can lose the confirmations
// of the writes, which the device carries out.
func relay(t *testing.T, d *sim) (address string, lose *atomic.Bool) {
	t.Helper()
	listen := func() *net.UDPConn {
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	near, far := listen(), listen()
	device, err := net.ResolveUDPAddr("udp4", d.addr.String())
	if err != nil {
		t.Fatal(err)
	}
	var driver atomic.Pointer[net.UDPAddr]
	lose = &atomic.Bool{}
	carry := func(from, to *net.UDPConn, where func(from *net.UDPAddr) *net.UDPAddr) {
		b := make([]byte, 2048)
		for {
			n, who, err := from.ReadFromUDP(b)
			if err != nil {
				return
			}
			// BVLC and NPDU are six bytes; a simple confirmation is 0x20.
			if at := where(who); at != nil && !(lose.Load() && from == far && n > 6 && b[6] == 0x20) {
				_, _ = to.WriteToUDP(b[:n], at)
			}
		}
	}
	go carry(near, far, func(from *net.UDPAddr) *net.UDPAddr { driver.Store(from); return device })
	go carry(far, near, func(*net.UDPAddr) *net.UDPAddr { return driver.Load() })
	return near.LocalAddr().String(), lose
}

// A command whose confirmation is lost ends as the device says when it is read,
// not as a failure: the point is held at our priority.
func TestConfirmationLost(t *testing.T) {
	d := controller(t, 1001)
	address, lose := relay(t, d)
	b := drivertest.Start(t, "bacnet", newProtocol, connection(t, map[string]interface{}{"writes_enabled": true, "device_addresses": "1001=" + address}),
		drivertest.Tag(1, "1001/AV:1", "REAL"))
	b.Want(1, 19)
	lose.Store(true)
	b.MustWrite(1, 23)
	b.Want(1, 23)
	d.set("AV:1", bacnet.PropPresentValue, float32(16), 8)
	if res := b.Write(1, 25); res.Success || !strings.Contains(res.Message, "did not confirm") || !strings.Contains(res.Message, "priority 8 is higher") {
		t.Errorf("%+v", res)
	}
	d.signal(syscall.SIGSTOP)
	if res := b.Write(1, 1); res.Success || !strings.Contains(res.Message, "may have been carried out") {
		t.Errorf("%+v", res)
	}
}

// The clock of a device goes to summer time and back while the device answers.
func TestClockOfADevice(t *testing.T) {
	d := controller(t, 1001)
	var p *protocol
	b := drivertest.Start(t, "bacnet", func(r *fielddriver.Runtime) fielddriver.Protocol {
		p = newProtocol(r).(*protocol)
		return p
	}, connection(t, nil, d), drivertest.Tag(1, "1001/AV:1", "REAL"))
	b.Want(1, 19)
	n := p.network()
	n.mu.Lock()
	dev := n.device(1001)
	dev.zone, dev.clockAt = time.UTC, time.Now().Add(-time.Second)
	n.mu.Unlock()
	if !drivertest.Eventually(func() bool { _, offset := time.Now().In(n.zone(1001)).Zone(); return offset == 9*3600 }) {
		t.Errorf("the clock of the device is still taken for %s", n.zone(1001))
	}
}
