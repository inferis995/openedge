package bacnet

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"testing"
	"time"
)

// fakeBackend is the platform as the server sees it: live values, and the
// writes it was handed.
type fakeBackend struct {
	mu     sync.Mutex
	values map[ObjectID]float64
	bad    map[ObjectID]bool
	writes []float64
	refuse error
}

func (f *fakeBackend) PresentValue(id ObjectID) (float64, bool, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.values[id]
	return v, !f.bad[id], ok
}

func (f *fakeBackend) Command(_ context.Context, id ObjectID, v float64, from string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refuse != nil {
		return f.refuse
	}
	f.writes = append(f.writes, v)
	return nil
}

func (f *fakeBackend) set(id ObjectID, v float64) {
	f.mu.Lock()
	f.values[id] = v
	f.mu.Unlock()
}

func (f *fakeBackend) written() []float64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]float64(nil), f.writes...)
}

var (
	srvAI  = ObjectID{ObjectAnalogInput, 1}
	srvAV  = ObjectID{ObjectAnalogValue, 2}
	srvBV  = ObjectID{ObjectBinaryValue, 3}
	srvMSV = ObjectID{ObjectMultiStateValue, 4}
)

func startTestServer(t *testing.T, allowWrites bool) (*Server, *fakeBackend, Address) {
	t.Helper()
	be := &fakeBackend{values: map[ObjectID]float64{srvAI: 21.5, srvAV: 20, srvBV: 0, srvMSV: 2}, bad: map[ObjectID]bool{}}
	srv, err := NewServer(&ServerConfig{
		LocalAddr:      "127.0.0.1:0",
		DeviceInstance: 260001,
		DeviceName:     "OpenEdge-Org-1",
		VendorID:       999,
		AllowWrites:    allowWrites,
		Backend:        be,
		Objects: []ServerObject{
			{ID: srvAI, Name: "Site/AHU1/SupplyTemp", Units: 62, COVIncrement: 0.5},
			{ID: srvAV, Name: "Site/AHU1/SupplySetpoint", Units: 62, Writable: true},
			{ID: srvBV, Name: "Site/AHU1/Enable", Writable: true, States: []string{"Off", "On"}},
			{ID: srvMSV, Name: "Site/AHU1/Mode", Writable: true, States: []string{"Off", "Comfort", "Eco"}},
		},
		COVCheckInterval: 50 * time.Millisecond,
		Logf:             t.Logf,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	return srv, be, Address{IP: srv.LocalAddr()}
}

func TestServerRoundTrip(t *testing.T) {
	srv, be, addr := startTestServer(t, true)
	c := newTestClient(t)
	ctx := context.Background()

	devs, err := c.WhoIs(ctx, -1, -1, []Address{addr}, 500*time.Millisecond)
	if err != nil || len(devs) != 1 || devs[0].Instance != 260001 || devs[0].VendorID != 999 {
		t.Fatalf("who-is: %+v %v", devs, err)
	}
	dev := devs[0]
	if other, _ := c.WhoIs(ctx, 5, 5, []Address{addr}, 200*time.Millisecond); len(other) != 0 {
		t.Errorf("device 5 answered: %v", other)
	}

	list, err := c.ObjectList(ctx, dev)
	if err != nil || len(list) != 5 || list[0] != (ObjectID{ObjectDevice, 260001}) {
		t.Fatalf("object list %v %v", list, err)
	}

	t.Run("read", func(t *testing.T) { serverReads(t, c, dev) })
	t.Run("write", func(t *testing.T) { serverWrites(t, c, dev, be) })
	t.Run("cov", func(t *testing.T) { serverCOV(t, c, dev, be) })

	st := srv.Stats()
	if st.Requests == 0 || len(st.Clients) != 1 || len(st.Recent) == 0 || st.Writes == 0 {
		t.Errorf("stats %+v", st)
	}
}

func serverReads(t *testing.T, c *Client, dev Device) {
	ctx := context.Background()
	v, err := c.ReadProperty(ctx, dev.Addr, srvAI, PropPresentValue, nil)
	if f, ok := v.(float32); err != nil || !ok || f != 21.5 {
		t.Errorf("AI pv %v %v", v, err)
	}
	v, err = c.ReadProperty(ctx, dev.Addr, srvAI, PropUnits, nil)
	if err != nil || v != Enumerated(62) {
		t.Errorf("units %v %v", v, err)
	}
	v, err = c.ReadProperty(ctx, dev.Addr, ObjectID{ObjectDevice, MaxInstance}, PropObjectName, nil)
	if err != nil || v != "OpenEdge-Org-1" {
		t.Errorf("device name via wildcard %v %v", v, err)
	}
	two := uint32(2)
	v, err = c.ReadProperty(ctx, dev.Addr, srvMSV, PropStateText, &two)
	if err != nil || v != "Comfort" {
		t.Errorf("state-text[2] %v %v", v, err)
	}
	_, err = c.ReadProperty(ctx, dev.Addr, ObjectID{ObjectAnalogInput, 99}, PropPresentValue, nil)
	var be *Error
	if !errors.As(err, &be) || be.Code != CodeUnknownObject {
		t.Errorf("unknown object: %v", err)
	}
	_, err = c.ReadProperty(ctx, dev.Addr, srvAI, PropPriorityArray, nil)
	if !errors.As(err, &be) || be.Code != CodeUnknownProp {
		t.Errorf("an input has no priority array: %v", err)
	}
	serverReadsMultiple(t, c, dev)
}

func serverReadsMultiple(t *testing.T, c *Client, dev Device) {
	ctx := context.Background()
	pv := []PropertyRef{{Property: PropPresentValue}, {Property: PropStatusFlags}}
	res, err := c.ReadPropertyMultiple(ctx, dev.Addr, []ReadRequest{
		{Object: srvAI, Properties: pv},
		{Object: srvBV, Properties: pv},
		{Object: srvMSV, Properties: pv},
		{Object: ObjectID{ObjectAnalogInput, 77}, Properties: pv},
	})
	if err != nil || len(res) != 8 {
		t.Fatalf("rpm %d %v", len(res), err)
	}
	if bits, ok := res[1].Value.(BitString); !ok || len(bits) != 4 || bits[1] {
		t.Errorf("status flags %v", res[1].Value)
	}
	if res[2].Value != Enumerated(0) || res[4].Value != uint64(2) || res[6].Err == nil {
		t.Errorf("rpm values %+v", res)
	}
	all, err := c.ReadPropertyMultiple(ctx, dev.Addr, []ReadRequest{{Object: srvAV, Properties: []PropertyRef{{Property: propAll}}}})
	if err != nil || len(all) < 12 {
		t.Errorf("rpm all: %d %v", len(all), err)
	}
	// Every required device property answers.
	for _, p := range []uint32{propSystemStatus, PropVendorName, PropVendorIdentifier, PropModelName, PropFirmwareRevision,
		PropApplicationSoftware, propProtocolVersion, propProtocolRevision, propProtocolServices, propProtocolObjectTypes,
		propMaxAPDULengthAccepted, propSegmentationSupported, propAPDUTimeout, propNumberOfAPDURetries,
		propDeviceAddressBinding, propDatabaseRevision, propPropertyList} {
		if _, err := c.ReadProperty(ctx, dev.Addr, ObjectID{ObjectDevice, 260001}, p, nil); err != nil {
			t.Errorf("device %s: %v", PropertyName(p), err)
		}
	}
}

func serverWrites(t *testing.T, c *Client, dev Device, be *fakeBackend) {
	ctx := context.Background()
	if err := c.WriteProperty(ctx, dev.Addr, srvAV, PropPresentValue, nil, float32(22.5), 8); err != nil {
		t.Fatal(err)
	}
	// A lower priority does not change the value in force: held, not written.
	if err := c.WriteProperty(ctx, dev.Addr, srvAV, PropPresentValue, nil, float32(19), 16); err != nil {
		t.Fatal(err)
	}
	v, _ := c.ReadProperty(ctx, dev.Addr, srvAV, PropPresentValue, nil)
	eight := uint32(8)
	slot, _ := c.ReadProperty(ctx, dev.Addr, srvAV, PropPriorityArray, &eight)
	if v != float32(22.5) || slot != float32(22.5) {
		t.Errorf("pv %v, slot 8 %v", v, slot)
	}
	// Relinquishing 8 puts 16 in force.
	if err := c.WriteProperty(ctx, dev.Addr, srvAV, PropPresentValue, nil, nil, 8); err != nil {
		t.Fatal(err)
	}
	if got := be.written(); len(got) != 2 || got[0] != 22.5 || got[1] != 19 {
		t.Errorf("platform writes %v", got)
	}
	if err := c.WriteProperty(ctx, dev.Addr, srvBV, PropPresentValue, nil, Enumerated(1), 0); err != nil {
		t.Errorf("binary write: %v", err)
	}
	var berr *Error
	err := c.WriteProperty(ctx, dev.Addr, srvMSV, PropPresentValue, nil, uint64(7), 8)
	if !errors.As(err, &berr) || berr.Code != codeValueOutOfRange {
		t.Errorf("state 7 of 3: %v", err)
	}
	err = c.WriteProperty(ctx, dev.Addr, srvAI, PropPresentValue, nil, float32(1), 8)
	if !errors.As(err, &berr) || berr.Code != codeWriteAccessDenied {
		t.Errorf("an input written: %v", err)
	}
	// The platform refuses (an interlock): the client hears so, the slot is
	// not kept.
	be.mu.Lock()
	be.refuse = errors.New("interlock")
	be.mu.Unlock()
	err = c.WriteProperty(ctx, dev.Addr, srvMSV, PropPresentValue, nil, uint64(3), 8)
	if !errors.As(err, &berr) || berr.Code != codeWriteAccessDenied {
		t.Errorf("refused write: %v", err)
	}
	// Nobody answers the platform: the client is told that the time ran out,
	// not that nothing was written, and the next try is sent again.
	be.mu.Lock()
	be.refuse = fmt.Errorf("the device did not answer: %w", context.DeadlineExceeded)
	be.mu.Unlock()
	err = c.WriteProperty(ctx, dev.Addr, srvMSV, PropPresentValue, nil, uint64(3), 8)
	if !errors.As(err, &berr) || berr.Class != errorClassCommunication || berr.Code != codeTimeout {
		t.Errorf("unconfirmed write: %v", err)
	}
	be.mu.Lock()
	be.refuse = nil
	be.mu.Unlock()
	if v, _ := c.ReadProperty(ctx, dev.Addr, srvMSV, PropPresentValue, nil); v != uint64(2) {
		t.Errorf("refused command kept: %v", v)
	}
}

func serverCOV(t *testing.T, c *Client, dev Device, be *fakeBackend) {
	ctx := context.Background()
	got := make(chan COVNotification, 20)
	c.OnCOV(func(n COVNotification) { got <- n })
	if err := c.SubscribeCOV(ctx, dev.Addr, 7, srvAI, time.Minute); err != nil {
		t.Fatal(err)
	}
	waitFor := func(processID uint32, want float32) {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			select {
			case n := <-got:
				if f, ok := n.Values[PropPresentValue].(float32); ok && n.ProcessID == processID &&
					n.Device == 260001 && math.Abs(float64(f-want)) < 1e-4 {
					return
				}
			case <-deadline:
				t.Fatalf("no notification of %v for process %d", want, processID)
			}
		}
	}
	waitFor(7, 21.5) // the initial one
	be.set(srvAI, 21.7)
	be.set(srvAI, 23)
	waitFor(7, 23) // 21.7 was under the increment
	if err := c.SubscribeCOV(ctx, dev.Addr, 7, srvAI, 0); err != nil {
		t.Errorf("cancel: %v", err)
	}

	// A confirmed subscription: the notification is a confirmed request the
	// client acknowledges.
	e := &encoder{}
	e.ctxUnsigned(0, 9)
	e.ctxObjectID(1, srvAI)
	e.ctxBoolean(2, true)
	e.ctxUnsigned(3, 60)
	if _, err := c.request(ctx, dev.Addr, serviceSubscribeCOV, e.b); err != nil {
		t.Fatal(err)
	}
	waitFor(9, 23)
	be.set(srvAI, 25)
	waitFor(9, 25)
}

func TestServerRefusesWritesWhenNotAllowed(t *testing.T) {
	_, be, addr := startTestServer(t, false)
	c := newTestClient(t)
	err := c.WriteProperty(context.Background(), addr, srvAV, PropPresentValue, nil, float32(22), 8)
	var berr *Error
	if !errors.As(err, &berr) || berr.Code != codeWriteAccessDenied {
		t.Errorf("write with writes off: %v", err)
	}
	if len(be.written()) != 0 {
		t.Errorf("written: %v", be.written())
	}
}

func TestServerRateLimit(t *testing.T) {
	srv, _, addr := startTestServer(t, false)
	srv.mu.Lock()
	srv.cfg.RequestsPerSecond = 1
	srv.mu.Unlock()
	c, err := NewClient(&Config{LocalAddr: "127.0.0.1:0", Timeout: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var aborted bool
	for i := 0; i < 10 && !aborted; i++ {
		_, err := c.ReadProperty(context.Background(), addr, srvAI, PropPresentValue, nil)
		var ab *AbortError
		aborted = errors.As(err, &ab) && ab.Reason == abortOutOfResources
	}
	if !aborted || srv.Stats().RateLimited == 0 {
		t.Errorf("a flood was not limited")
	}
}

func TestServerValidatesObjects(t *testing.T) {
	for _, o := range []ServerObject{
		{ID: ObjectID{ObjectAnalogInput, 1}, Name: "x", Writable: true},
		{ID: ObjectID{ObjectCharacterString, 1}, Name: "x"},
		{ID: ObjectID{ObjectAnalogValue, 1}},
	} {
		if ValidateServerObject(&o) == nil {
			t.Errorf("%+v accepted", o)
		}
	}
	_, err := NewServer(&ServerConfig{LocalAddr: "127.0.0.1:0", Backend: &fakeBackend{}, Objects: []ServerObject{
		{ID: srvAI, Name: "same"}, {ID: srvAV, Name: "same"},
	}})
	if err == nil {
		t.Error("two objects with one name accepted")
	}
}

func TestUnitFromSymbol(t *testing.T) {
	for sym, want := range map[string]uint32{"°C": 62, "kWh": 19, "%": 98, "%RH": 29, "m³/h": 135, "": 95, "furlongs": 95, "degrees-celsius": 62, "kW": 48} {
		if got := UnitFromSymbol(sym); got != want {
			t.Errorf("%q: %d, want %d", sym, got, want)
		}
	}
}
