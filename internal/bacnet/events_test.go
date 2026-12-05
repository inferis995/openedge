package bacnet

import (
	"bytes"
	"encoding/hex"
	"testing"
	"time"
)

// Frames encoded by BACpypes3 (test/acceptance's stack), as service data.
const (
	vecWrite   = "0c0080000119553e4441bc00003f490a"
	vecRelease = "0c0080000119553e003f490a"
	vecAck     = "09011c0000000329033e2ea47e0c0506b40e1e0f322f3f4d09004f70656e456467655e19055f"
	vecEvent   = "09071c020003e92c000000033e2ea47e0c0506b40e1e0f322f3f4901595069057d0b0048696768206c696d697489009901a900b903"
	vecGEI     = "0e0c0000000319032a05603e2ea47e0c0506b40e1e0f322f19000c010203043f49005a05e06e2150215a21c86f0f1901"
	vecStamp   = "2ea47e0c0506b40e1e0f322f"
)

func TestWriteFramesMatchBACpypes(t *testing.T) {
	av := ObjectID{ObjectAnalogValue, 1}
	got, err := writeParams(av, PropPresentValue, nil, float32(23.5), 10)
	if err != nil || hex.EncodeToString(got) != vecWrite {
		t.Errorf("write %x %v", got, err)
	}
	got, _ = writeParams(av, PropPresentValue, nil, nil, 10)
	if hex.EncodeToString(got) != vecRelease {
		t.Errorf("release %x", got)
	}
	if _, err := writeParams(av, PropPresentValue, nil, 1.0, 17); err == nil {
		t.Error("priority 17 accepted")
	}
	for v, want := range map[int64]string{0: "00", 127: "7f", 128: "0080", -1: "ff", -128: "80", -129: "ff7f", 70000: "011170"} {
		if got := hex.EncodeToString(signedBytes(v)); got != want {
			t.Errorf("signed %d: %s, want %s", v, got, want)
		}
	}
}

func TestPresentValueFor(t *testing.T) {
	for _, c := range []struct {
		t    uint16
		in   interface{}
		want interface{}
	}{
		{ObjectAnalogValue, 21.5, float32(21.5)},
		{ObjectAnalogOutput, int64(3), float32(3)},
		{ObjectBinaryOutput, true, Enumerated(1)},
		{ObjectBinaryValue, 0.0, Enumerated(0)},
		{ObjectMultiStateValue, 2.0, uint64(2)},
		{ObjectIntegerValue, -5.0, int64(-5)},
		{ObjectLargeAnalogValue, 1e40, 1e40},
	} {
		got, err := PresentValueFor(c.t, c.in)
		if err != nil || got != c.want {
			t.Errorf("%s %v: %v (%T) %v", ObjectTypeName(c.t), c.in, got, got, err)
		}
	}
	for _, c := range []struct {
		t  uint16
		in interface{}
	}{
		{ObjectBinaryValue, 2.0}, {ObjectMultiStateValue, 0.0}, {ObjectMultiStateValue, 1.5},
		{ObjectAnalogInput, 1.0}, {ObjectLifeSafetyPoint, 1.0}, {ObjectAnalogValue, "x"}, {ObjectAnalogValue, 1e40},
	} {
		if _, err := PresentValueFor(c.t, c.in); err == nil {
			t.Errorf("%s %v accepted", ObjectTypeName(c.t), c.in)
		}
	}
}

func TestEventFramesFromBACpypes(t *testing.T) {
	n, err := decodeEventNotification(unhex(t, vecEvent))
	if err != nil {
		t.Fatal(err)
	}
	if n.ProcessID != 7 || n.Device != 1001 || n.Object != (ObjectID{ObjectAnalogInput, 3}) || n.NotificationClass != 1 ||
		n.Priority != 80 || n.EventType != 5 || n.MessageText != "High limit" || n.NotifyType != NotifyAlarm ||
		!n.AckRequired || n.FromState != EventStateNormal || n.ToState != EventStateHighLimit {
		t.Errorf("notification %+v", n)
	}
	if hex.EncodeToString(n.TimeStamp.Raw) != vecStamp {
		t.Errorf("raw stamp %x", n.TimeStamp.Raw)
	}
	if got := n.TimeStamp.Go(time.UTC); !got.Equal(time.Date(2026, 12, 5, 14, 30, 15, 500_000_000, time.UTC)) {
		t.Errorf("stamp %v", got)
	}
}

func TestEventInformationAndAckFromBACpypes(t *testing.T) {
	list, more, err := decodeEventInformation(unhex(t, vecGEI))
	if err != nil || len(list) != 1 || !more {
		t.Fatalf("event information %+v %v %v", list, more, err)
	}
	s := list[0]
	if s.Object != (ObjectID{ObjectAnalogInput, 3}) || s.State != EventStateHighLimit ||
		s.Acked != [3]bool{false, true, true} || s.Enable != [3]bool{true, true, true} ||
		s.Priorities != [3]uint32{80, 90, 200} || s.NotifyType != NotifyAlarm {
		t.Errorf("summary %+v", s)
	}
	if s.Stamps[0].Kind != 2 || s.Stamps[1].Kind != 1 || s.Stamps[2].Kind != 0 || s.Stamps[2].Time.Second != 3 {
		t.Errorf("stamps %+v", s.Stamps)
	}

	// The acknowledgement gives the device its own time stamp back.
	got := ackParams(1, ObjectID{ObjectAnalogInput, 3}, EventStateHighLimit, s.Stamps[0].Raw, "OpenEdge", unhex(t, "1905"))
	if hex.EncodeToString(got) != vecAck {
		t.Errorf("ack %x\nwant %s", got, vecAck)
	}
	// Our own date-time stamp: Saturday 5 December 2026 is weekday 6.
	if st := dateTimeStamp(time.Date(2026, 12, 5, 14, 30, 15, 500_000_000, time.UTC)); !bytes.Equal(st, unhex(t, vecStamp)) {
		t.Errorf("date-time %x", st)
	}
}

func TestTruncatedEventFrames(t *testing.T) {
	// Truncated frames are refused.
	for _, v := range []string{vecEvent[:40], vecGEI[:30]} {
		if _, err := decodeEventNotification(unhex(t, v)); err == nil && v == vecEvent[:40] {
			t.Error("truncated notification decoded")
		}
		if _, _, err := decodeEventInformation(unhex(t, v)); err == nil && v == vecGEI[:30] {
			t.Error("truncated event information decoded")
		}
	}
}
