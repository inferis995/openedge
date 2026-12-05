package main

import (
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/knx"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

func testDriver(writes bool) *Driver {
	d := &Driver{previous: map[int]sample{}, waiters: map[knx.GroupAddress][]chan knx.Telegram{}}
	d.config = &GatewayConfig{Tags: []models.Tag{{ID: 1, Code: "1/2/1:1.001>1/2/0", DataType: "BOOL"}, {ID: 2, Code: "bad"}},
		KNX: knx.GatewayConfig{WritesEnabled: writes}}
	return d
}

func TestCommandTarget(t *testing.T) {
	if _, _, err := testDriver(false).commandTarget(&models.WriteCommand{TagID: 1, Value: true}); err == nil {
		t.Error("a command with commands off accepted")
	}
	d := testDriver(true)
	tag, ref, err := d.commandTarget(&models.WriteCommand{TagID: 1, Value: true})
	if err != nil || tag.ID != 1 || ref.Write.String() != "1/2/0" || ref.Status.String() != "1/2/1" {
		t.Fatalf("%v %+v %v", tag, ref, err)
	}
	for _, cmd := range []models.WriteCommand{{TagID: 1, Release: true}, {TagID: 2}, {TagID: 9}} {
		if _, _, err := d.commandTarget(&cmd); err == nil {
			t.Errorf("%+v accepted", cmd)
		}
	}
}

// A value telegram reaches whoever waits on its address, once.
func TestWaitFor(t *testing.T) {
	d := testDriver(true)
	ga, _ := knx.ParseGroupAddress("1/2/1")
	ch := d.waitFor(ga)
	d.onTelegram(knx.Telegram{Dst: ga, APCI: knx.APCIRead})
	select {
	case <-ch:
		t.Fatal("a read is not a value")
	default:
	}
	d.onTelegram(knx.Telegram{Dst: ga, APCI: knx.APCIResponse, Payload: knx.Payload{Small: true, Bits: 1}})
	select {
	case tg := <-ch:
		if tg.Payload.Bits != 1 {
			t.Errorf("%+v", tg)
		}
	default:
		t.Fatal("the response did not arrive")
	}
	if len(d.waiters[ga]) != 0 {
		t.Error("the waiter stays")
	}
	if numeric(int64(3)) != 3.0 || numeric(true) != true {
		t.Error("numeric")
	}
}
