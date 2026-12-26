package bacnet

import (
	"context"
	"fmt"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

// Against BACpypes3, an independent BACnet stack: OPENEDGE_BACNET_PYTHON
// names a Python that has it (pip install bacpypes3). The simulator is
// test/acceptance/bacnetsim.py.

func freePort(t *testing.T, network string) int {
	t.Helper()
	var lc net.ListenConfig
	if network == "udp" {
		c, err := lc.ListenPacket(context.Background(), "udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		return c.LocalAddr().(*net.UDPAddr).Port
	}
	l, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

type sim struct {
	addr    Address
	control int
}

func (s *sim) set(t *testing.T, typ string, inst int, value string) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet,
		fmt.Sprintf("http://127.0.0.1:%d/set?type=%s&instance=%d&value=%s", s.control, typ, inst, value), http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("simulator set: %s", resp.Status)
	}
}

func startSim(t *testing.T, instance, extra int, flags ...string) *sim {
	t.Helper()
	py := os.Getenv("OPENEDGE_BACNET_PYTHON")
	if py == "" {
		t.Skip("OPENEDGE_BACNET_PYTHON not set (a Python with bacpypes3)")
	}
	_, file, _, _ := runtime.Caller(0)
	script := filepath.Join(filepath.Dir(file), "..", "..", "test", "acceptance", "bacnetsim.py")
	port, control := freePort(t, "udp"), freePort(t, "tcp")
	cmd := exec.CommandContext(context.Background(), py, "-I", script, "--address", fmt.Sprintf("127.0.0.1:%d", port),
		"--instance", fmt.Sprint(instance), "--control", fmt.Sprint(control), "--extra", fmt.Sprint(extra))
	cmd.Args = append(cmd.Args, flags...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	var dialer net.Dialer
	for i := 0; i < 100; i++ {
		if c, err := dialer.DialContext(context.Background(), "tcp", fmt.Sprintf("127.0.0.1:%d", control)); err == nil {
			c.Close()
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	return &sim{addr: Address{IP: &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}}, control: control}
}

func newTestClient(t *testing.T) *Client {
	t.Helper()
	c, err := NewClient(&Config{LocalAddr: "127.0.0.1:0", Timeout: 2 * time.Second, Retries: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestAgainstBACpypes(t *testing.T) {
	s := startSim(t, 1001, 400)
	c := newTestClient(t)
	ctx := context.Background()

	devs, err := c.WhoIs(ctx, -1, -1, []Address{s.addr}, 2*time.Second)
	if err != nil || len(devs) != 1 {
		t.Fatalf("who-is: %v %v", devs, err)
	}
	dev := devs[0]
	if dev.Instance != 1001 || dev.VendorID != 999 || dev.Segmentation != 0 {
		t.Errorf("I-Am %+v", dev)
	}
	// A directed Who-Is for another instance gets nothing.
	if other, _ := c.WhoIs(ctx, 5, 5, []Address{s.addr}, 500*time.Millisecond); len(other) != 0 {
		t.Errorf("device 5 answered: %v", other)
	}

	t.Run("object list, segmented", func(t *testing.T) { simObjectList(t, c, s, dev) })

	t.Run("read property", func(t *testing.T) { simReadProperty(t, c, s, dev) })

	t.Run("read property multiple", func(t *testing.T) { simReadPropertyMultiple(t, c, s, dev) })

	t.Run("read property multiple, segmented answer", func(t *testing.T) { simSegmentedRPM(t, c, s, dev) })

	t.Run("change of value", func(t *testing.T) { simCOV(t, c, s, dev) })
}

func simObjectList(t *testing.T, c *Client, s *sim, dev Device) {
	ctx := context.Background()
	list, err := c.ObjectList(ctx, dev)
	if err != nil {
		t.Fatal(err)
	}
	// device, network port, notification class, schedule, calendar, trend log, 7 points, 400 spares
	if len(list) != 413 {
		t.Errorf("%d objects", len(list))
	}
}

func simReadProperty(t *testing.T, c *Client, s *sim, dev Device) {
	ctx := context.Background()
	v, err := c.ReadProperty(ctx, dev.Addr, ObjectID{ObjectAnalogInput, 1}, PropObjectName, nil)
	if err != nil || v != "AHU01'TSu" {
		t.Errorf("name %v %v", v, err)
	}
	v, err = c.ReadProperty(ctx, dev.Addr, ObjectID{ObjectAnalogInput, 1}, PropUnits, nil)
	if err != nil || v != Enumerated(62) {
		t.Errorf("units %v %v", v, err)
	}
	_, err = c.ReadProperty(ctx, dev.Addr, ObjectID{ObjectAnalogInput, 99}, PropPresentValue, nil)
	if e, ok := err.(*Error); !ok || e.Code != CodeUnknownObject {
		t.Errorf("unknown object: %v", err)
	}
	two := uint32(2)
	v, err = c.ReadProperty(ctx, dev.Addr, ObjectID{ObjectMultiStateValue, 1}, PropStateText, &two)
	if err != nil || v != "Comfort" {
		t.Errorf("state-text[2] %v %v", v, err)
	}
}

func simReadPropertyMultiple(t *testing.T, c *Client, s *sim, dev Device) {
	ctx := context.Background()
	s.set(t, "analog-input", 1, "21.25")
	pv := []PropertyRef{{Property: PropPresentValue}, {Property: PropStatusFlags}}
	res, err := c.ReadPropertyMultiple(ctx, dev.Addr, []ReadRequest{
		{Object: ObjectID{ObjectAnalogInput, 1}, Properties: pv},
		{Object: ObjectID{ObjectBinaryInput, 1}, Properties: pv},
		{Object: ObjectID{ObjectMultiStateValue, 1}, Properties: pv},
		{Object: ObjectID{ObjectAnalogInput, 77}, Properties: pv},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 8 {
		t.Fatalf("%d results: %+v", len(res), res)
	}
	if f, ok := res[0].Value.(float32); !ok || math.Abs(float64(f)-21.25) > 1e-6 {
		t.Errorf("AI1 %v", res[0].Value)
	}
	if bits, ok := res[1].Value.(BitString); !ok || len(bits) != 4 {
		t.Errorf("status flags %v", res[1].Value)
	}
	if res[2].Value != Enumerated(1) {
		t.Errorf("BI1 %v (%T)", res[2].Value, res[2].Value)
	}
	if res[4].Value != uint64(2) {
		t.Errorf("MSV1 %v (%T)", res[4].Value, res[4].Value)
	}
	if res[6].Err == nil {
		t.Errorf("AI77 should fail: %+v", res[6])
	}
}

func simSegmentedRPM(t *testing.T, c *Client, s *sim, dev Device) {
	ctx := context.Background()
	var reqs []ReadRequest
	for i := 0; i < 400; i++ {
		reqs = append(reqs, ReadRequest{Object: ObjectID{ObjectAnalogValue, uint32(100 + i)},
			Properties: []PropertyRef{{Property: PropObjectName}, {Property: PropPresentValue}}})
	}
	res, err := c.ReadPropertyMultiple(ctx, dev.Addr, reqs[:100])
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 200 || res[198].Value != "AHU01'Spare099" {
		t.Errorf("%d results, last %+v", len(res), res[len(res)-1])
	}
	// All 400 at once, in requests whose answers fit, with one that is not
	// there among them.
	var refs []PointRef
	for i := 0; i < 400; i++ {
		obj := ObjectID{ObjectAnalogValue, uint32(100 + i)}
		refs = append(refs, PointRef{Object: obj, Property: PropObjectName}, PointRef{Object: obj, Property: PropPresentValue})
	}
	refs[10].Object.Instance = 99999
	plan := NewPlan(dev, refs)
	all, err := c.Read(ctx, dev, plan)
	if err != nil || len(all) != 800 || all[799].Value != float32(399) || !IsMissing(all[10].Err) || all[12].Value != "AHU01'Spare006" {
		t.Errorf("%d results, %+v, %v", len(all), all[10:13], err)
	}
	if len(plan.batches) > 25 {
		t.Errorf("%d requests", len(plan.batches))
	}
}

func simCOV(t *testing.T, c *Client, s *sim, dev Device) {
	ctx := context.Background()
	var mu sync.Mutex
	got := make(chan float32, 10)
	c.OnCOV(func(n COVNotification) {
		mu.Lock()
		defer mu.Unlock()
		if n.Device == 1001 && n.Object == (ObjectID{ObjectAnalogInput, 1}) && n.ProcessID == 7 {
			if f, ok := n.Values[PropPresentValue].(float32); ok {
				got <- f
			}
		}
	})
	if err := c.SubscribeCOV(ctx, dev.Addr, 7, ObjectID{ObjectAnalogInput, 1}, time.Minute); err != nil {
		t.Fatal(err)
	}
	// The initial notification, then the change.
	waitFor := func(want float32) {
		deadline := time.After(5 * time.Second)
		for {
			select {
			case f := <-got:
				if math.Abs(float64(f-want)) < 1e-4 {
					return
				}
			case <-deadline:
				t.Fatalf("no notification of %v", want)
			}
		}
	}
	s.set(t, "analog-input", 1, "23.5")
	waitFor(23.5)
	if err := c.SubscribeCOV(ctx, dev.Addr, 7, ObjectID{ObjectAnalogInput, 1}, 0); err != nil {
		t.Errorf("cancel: %v", err)
	}
}
