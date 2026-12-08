package otident

import (
	"errors"
	"testing"
	"time"
)

func TestModbusMEI(t *testing.T) {
	objs := map[byte]string{}
	// Basic objects in one answer: vendor, product code, revision.
	pdu := []byte{0x2B, 0x0E, 0x01, 0x01, 0x00, 0x00, 0x03,
		0x00, 0x09, 'S', 'c', 'h', 'n', 'e', 'i', 'd', 'e', 'r',
		0x01, 0x06, 'B', 'M', 'E', 'P', '5', '8',
		0x02, 0x05, 'v', '4', '.', '0', '2'}
	more, _, err := ParseModbusMEI(pdu, objs)
	if err != nil || more || objs[0] != "Schneider" || objs[2] != "v4.02" {
		t.Fatalf("%v %v %+v", more, err, objs)
	}
	id := modbusIdentity(objs)
	if id.Vendor != "Schneider" || id.OrderNumber != "BMEP58" || id.Firmware != "v4.02" {
		t.Fatalf("identity %+v", id)
	}
	if _, _, err := ParseModbusMEI([]byte{0xAB, 0x01}, objs); !errors.Is(err, ErrUnsupported) {
		t.Errorf("illegal function: %v", err)
	}
	if _, _, err := ParseModbusMEI([]byte{0x2B, 0x0E, 0x01, 0x01, 0x00, 0x00, 0x01, 0x00, 0x09, 'x'}, objs); err == nil {
		t.Error("a cut object was read")
	}
}

func TestHandlerRate(t *testing.T) {
	now := time.Unix(1000, 0)
	h := &Handler{now: func() time.Time { return now }}
	if !h.begin() {
		t.Fatal("first read refused")
	}
	if h.begin() {
		t.Fatal("two reads at once")
	}
	h.end()
	if h.begin() {
		t.Fatal("a second read within the minute")
	}
	now = now.Add(MinInterval + time.Second)
	if !h.begin() {
		t.Fatal("a read after the minute refused")
	}
	id := Identity{Vendor: "  Siemens\x00\x00 ", Model: "CPU\t1513"}
	id.Clean()
	if id.Vendor != "Siemens" || id.Model != "CPU 1513" || id.Empty() {
		t.Fatalf("clean %+v", id)
	}
}
