package otwire

import (
	"encoding/binary"
	"testing"
)

// The decoders against hand-built messages: each protocol's request names
// its function and category; replies, truncated and foreign bytes do not
// invent one.

func codes(ops []Op) map[string]Op {
	out := map[string]Op{}
	for _, o := range ops {
		out[o.Code] = o
	}
	return out
}

func mbap(unit byte, pdu ...byte) []byte {
	b := []byte{0x00, 0x01, 0x00, 0x00, 0, 0, unit}
	binary.BigEndian.PutUint16(b[4:6], uint16(len(pdu)+1))
	return append(b, pdu...)
}

func TestModbus(t *testing.T) {
	// Two ADUs in one segment: read holding registers, write multiple registers.
	p := append(mbap(1, 3, 0, 0, 0, 10), mbap(7, 16, 0, 1, 0, 1, 2, 0, 5)...)
	got := codes(DecodeModbus(p, true))
	if got["3"].Category != CatRead || got["16"].Category != CatWrite || got["16"].Unit != 7 || got["16"].Name != "Write Multiple Registers" {
		t.Fatalf("modbus: %+v", got)
	}
	if Sniff("tcp", mbap(1, 6, 0, 1, 0, 3)) != "modbus" {
		t.Error("sniff modbus")
	}
	// The server's answers are not requests; its exceptions are counted.
	if ops := DecodeModbus(mbap(1, 3, 2, 0, 1), false); len(ops) != 0 {
		t.Errorf("a reply counted: %+v", ops)
	}
	if got := codes(DecodeModbus(mbap(1, 0x86, 2), false)); got["exc:6"].Category != CatDiagnostic {
		t.Errorf("exception: %+v", got)
	}
	// UMAS stop, diagnostics force listen only, device identification.
	got = codes(DecodeModbus(append(append(mbap(1, 90, 0, 0x41), mbap(1, 8, 0, 4, 0, 0)...), mbap(1, 43, 14, 1, 0)...), true))
	if got["90/0x41"].Category != CatControl || got["8/4"].Category != CatControl || got["43/14"].Category != CatDiscovery {
		t.Errorf("umas/diag: %+v", got)
	}
	// Not Modbus (protocol id 1).
	if ops := DecodeModbus([]byte{0, 1, 0, 1, 0, 6, 1, 3, 0, 0, 0, 1}, true); len(ops) != 0 {
		t.Errorf("foreign bytes: %+v", ops)
	}
}

func tpkt(cotp []byte, s7 []byte) []byte {
	b := []byte{0x03, 0x00, 0, 0}
	b = append(b, cotp...)
	b = append(b, s7...)
	binary.BigEndian.PutUint16(b[2:4], uint16(len(b)))
	return b
}

func s7job(param []byte) []byte {
	h := []byte{0x32, 0x01, 0, 0, 0, 1, 0, 0, 0, 0}
	binary.BigEndian.PutUint16(h[6:8], uint16(len(param)))
	return append(h, param...)
}

func TestS7(t *testing.T) {
	dt := []byte{0x02, 0xF0, 0x80}
	stop := tpkt(dt, s7job([]byte{0x29, 0, 0, 0, 0, 0, 0x09, 'P', '_', 'P', 'R', 'O', 'G', 'R', 'A', 'M'}))
	write := tpkt(dt, s7job([]byte{0x05, 0x01, 0x12, 0x0A, 0x10, 0x02, 0, 1, 0, 1, 0x84, 0, 0, 0}))
	download := tpkt(dt, s7job([]byte{0x1A, 0, 0, 0, 0, 0, 0, 0}))
	insert := tpkt(dt, s7job([]byte{0x28, 0, 0, 0, 0, 0, 0, 0xFD, 0, 0x0A, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x05, '_', 'I', 'N', 'S', 'E'}))
	p := append(append(append(stop, write...), download...), insert...)
	got := codes(DecodeS7(p))
	if got["job:0x29"].Category != CatControl || got["job:0x05"].Category != CatWrite || got["job:0x1A"].Category != CatProgram ||
		got["job:0x28/block"].Category != CatProgram {
		t.Fatalf("s7: %+v", got)
	}
	// User data: read SZL (request, group 4, sub 1).
	ud := []byte{0x32, 0x07, 0, 0, 0, 2, 0, 8, 0, 0, 0x00, 0x01, 0x12, 0x04, 0x11, 0x44, 0x01, 0x00}
	if got := codes(DecodeS7(tpkt(dt, ud))); got["ud:4.1"].Category != CatDiscovery {
		t.Errorf("szl: %+v", got)
	}
	// An ack-data reply (ROSCTR 3) is not a request; a connect request is a session.
	ack := []byte{0x32, 0x03, 0, 0, 0, 1, 0, 1, 0, 0, 0, 0, 0x29}
	if ops := DecodeS7(tpkt(dt, ack)); len(ops) != 0 {
		t.Errorf("reply counted: %+v", ops)
	}
	if got := codes(DecodeS7(tpkt([]byte{0x11, 0xE0, 0, 0, 0, 1, 0, 0xC1, 2, 1, 0, 0xC2, 2, 1, 2, 0xC0, 1, 0x0A}, nil))); got["cotp:CR"].Category != CatSession {
		t.Errorf("cotp: %+v", got)
	}
	if Sniff("tcp", stop) != "s7comm" {
		t.Error("sniff s7")
	}
	if got := codes(DecodeS7(tpkt(dt, []byte{0x72, 0x03, 0x00, 0x1F}))); got["plus"].Name != "S7comm-plus V3" {
		t.Errorf("plus: %+v", got)
	}
}

func encap(cmd uint16, body []byte) []byte {
	h := make([]byte, 24)
	binary.LittleEndian.PutUint16(h[0:2], cmd)
	binary.LittleEndian.PutUint16(h[2:4], uint16(len(body)))
	return append(h, body...)
}

func rrdata(cip []byte) []byte {
	b := []byte{0, 0, 0, 0, 0x0A, 0, 2, 0, 0, 0, 0, 0, 0xB2, 0x00, 0, 0}
	binary.LittleEndian.PutUint16(b[14:16], uint16(len(cip)))
	return encap(0x006F, append(b, cip...))
}

func TestENIP(t *testing.T) {
	// Write Tag on a symbol, Reset on the identity object, and a Read Tag
	// inside an Unconnected Send to the Connection Manager.
	write := []byte{0x4D, 0x03, 0x91, 0x03, 'S', 'P', 'D', 0x00, 0xC4, 0x00, 1, 0, 0, 0, 0, 0}
	reset := []byte{0x05, 0x02, 0x20, 0x01, 0x24, 0x01}
	inner := []byte{0x4C, 0x02, 0x91, 0x02, 'T', 'T', 1, 0}
	us := append([]byte{0x52, 0x02, 0x20, 0x06, 0x24, 0x01, 0x0A, 0xF0, byte(len(inner)), 0}, inner...)
	p := append(append(append(rrdata(write), rrdata(reset)...), rrdata(us)...), encap(0x0063, nil)...)
	got := codes(DecodeENIP(p))
	if got["cip:0x4D"].Category != CatWrite || got["cip:0x05@identity"].Category != CatControl || got["cip:0x4C"].Category != CatRead ||
		got["enip:0x63"].Category != CatDiscovery {
		t.Fatalf("enip: %+v", got)
	}
	// A reply (service | 0x80) is not counted.
	if ops := DecodeENIP(rrdata([]byte{0xCD, 0x00, 0x00, 0x00})); len(ops) != 0 {
		t.Errorf("reply: %+v", ops)
	}
	// Firmware: the non-volatile storage object.
	if got := codes(DecodeENIP(rrdata([]byte{0x4D, 0x02, 0x20, 0xA1, 0x24, 0x01}))); got["cip:0x4D@0xA1"].Category != CatFirmware {
		t.Errorf("firmware: %+v", got)
	}
	if Sniff("tcp", encap(0x0065, []byte{1, 0, 0, 0})) != "enip" {
		t.Error("sniff enip")
	}
}

func TestBACnet(t *testing.T) {
	// writeProperty (confirmed 15) unicast; who-Is (unconfirmed 8) broadcast;
	// reinitializeDevice routed to a remote network.
	wp := []byte{0x81, 0x0A, 0x00, 0x11, 0x01, 0x04, 0x00, 0x05, 0x01, 0x0F, 0x0C, 0x00, 0x80, 0x00, 0x01, 0x19, 0x55}
	who := []byte{0x81, 0x0B, 0x00, 0x08, 0x01, 0x20, 0xFF, 0xFF, 0x00, 0xFF, 0x10, 0x08}
	who[3] = byte(len(who))
	reinit := []byte{0x81, 0x0A, 0x00, 0x00, 0x01, 0x24, 0x00, 0x05, 0x01, 0x07, 0xFF, 0x00, 0x05, 0x02, 0x14, 0x09, 0x00}
	got := codes(append(append(DecodeBACnet(wp), DecodeBACnet(who)...), DecodeBACnet(reinit)...))
	if got["c:15"].Category != CatWrite || got["u:8"].Category != CatDiscovery || got["c:20"].Category != CatControl {
		t.Fatalf("bacnet: %+v", got)
	}
	// A complex ack is not a request.
	if ops := DecodeBACnet([]byte{0x81, 0x0A, 0x00, 0x09, 0x01, 0x00, 0x30, 0x01, 0x0C}); len(ops) != 0 {
		t.Errorf("ack: %+v", ops)
	}
}

func dnp3(fc byte, dst uint16) []byte {
	user := []byte{0xC0, 0xC0, fc, 0x0C, 0x01, 0x28}
	b := []byte{0x05, 0x64, byte(5 + len(user)), 0xC4, 0, 0, 0x03, 0x00, 0xAA, 0xBB}
	binary.LittleEndian.PutUint16(b[4:6], dst)
	b = append(b, user...)
	return append(b, 0xCC, 0xDD) // the block's CRC (not checked)
}

func TestDNP3(t *testing.T) {
	p := append(append(dnp3(5, 10), dnp3(13, 10)...), dnp3(1, 11)...)
	got := codes(DecodeDNP3(p))
	if got["5"].Category != CatControl || got["5"].Unit != 10 || got["13"].Name != "Cold Restart" || got["1"].Category != CatRead {
		t.Fatalf("dnp3: %+v", got)
	}
	if Sniff("tcp", dnp3(1, 1)) != "dnp3" {
		t.Error("sniff dnp3")
	}
	// A secondary (non-primary) frame carries no request.
	sec := dnp3(5, 10)
	sec[3] = 0x00
	if ops := DecodeDNP3(sec); len(ops) != 0 {
		t.Errorf("secondary: %+v", ops)
	}
}

func TestIEC104(t *testing.T) {
	start := []byte{0x68, 0x04, 0x07, 0x00, 0x00, 0x00}
	// Single command, activation, common address 1; interrogation.
	cmd := []byte{0x68, 0x0E, 0x00, 0x00, 0x00, 0x00, 45, 0x01, 0x06, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0x01}
	gi := []byte{0x68, 0x0E, 0x02, 0x00, 0x00, 0x00, 100, 0x01, 0x06, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x14}
	// The outstation's confirmation of the command (COT 7) is not a command.
	con := []byte{0x68, 0x0E, 0x00, 0x00, 0x02, 0x00, 45, 0x01, 0x07, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0x01}
	got := codes(DecodeIEC104(append(append(append(start, cmd...), gi...), con...)))
	if got["t:45"].Category != CatControl || got["t:45"].Count != 1 || got["t:45"].Unit != 1 || got["t:100"].Category != CatRead || got["u:0x07"].Category != CatSession {
		t.Fatalf("iec104: %+v", got)
	}
}

func opcua(typ string, body []byte) []byte {
	b := append([]byte(typ+"F"), 0, 0, 0, 0)
	b = append(b, body...)
	binary.LittleEndian.PutUint32(b[4:8], uint32(len(b)))
	return b
}

func TestOPCUA(t *testing.T) {
	st := &FlowState{}
	pol := "http://opcfoundation.org/UA/SecurityPolicy#None"
	opn := []byte{0, 0, 0, 0, byte(len(pol)), 0, 0, 0}
	opn = append(opn, pol...)
	DecodeOPCUA(opcua("OPN", opn), true, st)
	if !st.OPCUAPlain {
		t.Fatal("policy None not seen")
	}
	// A Write request: channel, token, sequence, request id, then the type id 673 (four-byte NodeId).
	msg := []byte{1, 0, 0, 0, 1, 0, 0, 0, 2, 0, 0, 0, 2, 0, 0, 0, 0x01, 0x00, 0xA1, 0x02}
	got := codes(DecodeOPCUA(opcua("MSG", msg), true, st))
	if got["svc:673"].Category != CatWrite {
		t.Fatalf("opcua: %+v", got)
	}
	// On an encrypted channel the same bytes name no service.
	if got := codes(DecodeOPCUA(opcua("MSG", msg), true, &FlowState{})); got["svc:673"].Code != "" || got["MSG"].Count != 1 {
		t.Errorf("encrypted: %+v", got)
	}
	if Sniff("tcp", opcua("HEL", []byte{0, 0, 0, 0})) != "opcua" {
		t.Error("sniff opcua")
	}
}

func TestMergeAndValidate(t *testing.T) {
	a := []Op{{Code: "3", Count: 2, Unit: 1}}
	a = Merge(a, []Op{{Code: "3", Count: 3, Unit: 1}, {Code: "16", Count: 1, Unit: 1}})
	if len(a) != 2 || a[0].Count != 5 {
		t.Fatalf("merge: %+v", a)
	}
	b := Batch{BatchID: "x", Flows: []Flow{{SrcIP: "10.0.0.1", DstIP: "10.0.0.2", DstPort: 70000}}}
	if b.Validate() == nil {
		t.Error("bad port accepted")
	}
	if !Dangerous(CatFirmware) || Dangerous(CatRead) || Service("tcp", 502) != "modbus" {
		t.Error("helpers")
	}
}
