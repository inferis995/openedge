package bacnet

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"testing"
	"time"
)

func (s *sim) state(t *testing.T) map[string]interface{} {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/state", s.control), http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var st map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	return st
}

// Commands with a priority, their release, event notifications, the active
// events list and acknowledging an alarm, against BACpypes3.
func TestCommandsAndAlarmsAgainstBACpypes(t *testing.T) {
	c := newTestClient(t)
	events := make(chan EventNotification, 10)
	c.OnEvent(func(n *EventNotification, _ Address) { events <- *n })
	s := startSim(t, 1001, 0, "--recipient", c.LocalAddr().String())
	ctx := context.Background()
	dev := Device{Instance: 1001, Addr: s.addr, MaxAPDU: 1476}

	t.Run("command at a priority and release", func(t *testing.T) { simCommand(t, c, s, dev) })
	t.Run("alarm notified, listed, acknowledged", func(t *testing.T) { simAlarm(t, c, s, dev, events) })
	_ = ctx
}

func simCommand(t *testing.T, c *Client, s *sim, dev Device) {
	ctx := context.Background()
	av := ObjectID{ObjectAnalogValue, 1}
	v, err := PresentValueFor(av.Type, 23.5)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.WriteProperty(ctx, dev.Addr, av, PropPresentValue, nil, v, 10); err != nil {
		t.Fatalf("write: %v", err)
	}
	pv, _ := c.ReadProperty(ctx, dev.Addr, av, PropPresentValue, nil)
	ten := uint32(10)
	slot, _ := c.ReadProperty(ctx, dev.Addr, av, PropPriorityArray, &ten)
	if pv != float32(23.5) || slot != float32(23.5) {
		t.Errorf("after the command: present value %v, slot 10 %v", pv, slot)
	}
	if p := s.state(t)["av1"].(map[string]interface{})["priority"].(map[string]interface{}); p["10"] == nil {
		t.Errorf("the device's priority array: %v", p)
	}
	if err := c.WriteProperty(ctx, dev.Addr, av, PropPresentValue, nil, nil, 10); err != nil {
		t.Fatalf("release: %v", err)
	}
	pv, _ = c.ReadProperty(ctx, dev.Addr, av, PropPresentValue, nil)
	slot, _ = c.ReadProperty(ctx, dev.Addr, av, PropPriorityArray, &ten)
	if pv != float32(19) || slot != nil {
		t.Errorf("after the release: present value %v (relinquish default 19), slot 10 %v", pv, slot)
	}
	bv := ObjectID{ObjectBinaryValue, 1}
	on, _ := PresentValueFor(bv.Type, true)
	if err := c.WriteProperty(ctx, dev.Addr, bv, PropPresentValue, nil, on, 12); err != nil {
		t.Fatalf("binary command: %v", err)
	}
	if pv, _ := c.ReadProperty(ctx, dev.Addr, bv, PropPresentValue, nil); pv != Enumerated(1) {
		t.Errorf("binary value %v", pv)
	}
	// Inputs are the field's, and fire points are never commanded from here:
	// some devices would take the write (BACpypes3 does), so the client
	// says no before sending.
	if IsCommandable(ObjectAnalogInput) || IsCommandable(ObjectBinaryInput) || IsCommandable(ObjectLifeSafetyZone) {
		t.Error("an input or a life-safety object is commandable")
	}
}

func simAlarm(t *testing.T, c *Client, s *sim, dev Device, events chan EventNotification) {
	ctx := context.Background()
	ai := ObjectID{ObjectAnalogInput, 3}
	waitEvent := func(state uint32) EventNotification {
		deadline := time.After(8 * time.Second)
		for {
			select {
			case n := <-events:
				if n.Object == ai && n.ToState == state {
					return n
				}
			case <-deadline:
				t.Fatalf("no notification to %s", EventStateName(state))
			}
		}
	}
	s.set(t, "analog-input", 3, "35")
	n := waitEvent(EventStateHighLimit)
	if n.Device != 1001 || n.ProcessID != 7 || n.Priority != 80 || !n.AckRequired || n.NotifyType != NotifyAlarm || n.FromState != EventStateNormal {
		t.Errorf("notification %+v", n)
	}
	if n.TimeStamp.Kind != 2 || n.TimeStamp.Go(time.Local).IsZero() || math.Abs(time.Since(n.TimeStamp.Go(time.Local)).Seconds()) > 60 {
		t.Errorf("time stamp %+v", n.TimeStamp)
	}
	simAcknowledge(t, c, s, dev)
	s.set(t, "analog-input", 3, "22")
	waitEvent(EventStateNormal)
	if list, _ := c.GetEventInformation(ctx, dev.Addr); len(list) != 0 {
		t.Errorf("back to normal and acknowledged, still listed: %+v", list)
	}
}

// simAcknowledge: the active event listed, acknowledged with its own time
// stamp (another is refused), and listed as acknowledged.
func simAcknowledge(t *testing.T, c *Client, s *sim, dev Device) {
	ctx := context.Background()
	ai := ObjectID{ObjectAnalogInput, 3}
	list, err := c.GetEventInformation(ctx, dev.Addr)
	if err != nil || len(list) != 1 {
		t.Fatalf("event information %+v %v", list, err)
	}
	ev := list[0]
	if ev.Object != ai || ev.State != EventStateHighLimit || ev.Acked[0] || !ev.Acked[2] || ev.Priorities[0] != 80 {
		t.Errorf("summary %+v", ev)
	}
	// A stale time stamp names another occurrence: refused.
	if err := c.AcknowledgeAlarm(ctx, dev.Addr, 1, ai, ev.State, &ev.Stamps[2], "OpenEdge test", time.Now()); err == nil {
		t.Error("acknowledged with the wrong time stamp")
	}
	if err := c.AcknowledgeAlarm(ctx, dev.Addr, 1, ai, ev.State, &ev.Stamps[0], "OpenEdge test", time.Now()); err != nil {
		t.Fatalf("acknowledge: %v", err)
	}
	if acked := s.state(t)["ai3"].(map[string]interface{})["acked"].([]interface{}); acked[0] != float64(1) {
		t.Errorf("acked in the device: %v", acked)
	}
	list, _ = c.GetEventInformation(ctx, dev.Addr)
	if len(list) != 1 || !list[0].Acked[0] {
		t.Errorf("after the acknowledgement %+v", list)
	}
}
