package otwire

import "strconv"

// Modbus/TCP: MBAP header (transaction, protocol 0, length, unit id) then
// the PDU's function code. Several ADUs may share a segment. Requests
// (towards the server's port) are counted; from the server only the
// exceptions.

type fn struct {
	name string
	cat  string
}

//nolint:dupl // a table of the protocol, like the others
var modbusFunctions = map[int]fn{
	1: {"Read Coils", CatRead}, 2: {"Read Discrete Inputs", CatRead}, 3: {"Read Holding Registers", CatRead},
	4: {"Read Input Registers", CatRead}, 5: {"Write Single Coil", CatWrite}, 6: {"Write Single Register", CatWrite},
	7: {"Read Exception Status", CatDiagnostic}, 8: {"Diagnostics", CatDiagnostic}, 11: {"Get Comm Event Counter", CatDiagnostic},
	12: {"Get Comm Event Log", CatDiagnostic}, 15: {"Write Multiple Coils", CatWrite}, 16: {"Write Multiple Registers", CatWrite},
	17: {"Report Server ID", CatDiscovery}, 20: {"Read File Record", CatRead}, 21: {"Write File Record", CatWrite},
	22: {"Mask Write Register", CatWrite}, 23: {"Read/Write Multiple Registers", CatWrite}, 24: {"Read FIFO Queue", CatRead},
	43: {"Encapsulated Interface Transport", CatDiscovery}, 90: {"UMAS (Schneider)", CatOther},
}

// umasFunctions are the Schneider UMAS sub-functions of function 90 that
// change the controller.
//
//nolint:dupl // a table of the protocol, like the others
var umasFunctions = map[int]fn{
	0x01: {"UMAS Init Comm", CatSession}, 0x02: {"UMAS Read ID", CatDiscovery}, 0x03: {"UMAS Read Project Info", CatRead},
	0x04: {"UMAS Read PLC Info", CatRead}, 0x10: {"UMAS Take Reservation", CatSession}, 0x11: {"UMAS Release Reservation", CatSession},
	0x12: {"UMAS Keep Alive", CatSession}, 0x20: {"UMAS Read Memory Block", CatRead}, 0x22: {"UMAS Read Variables", CatRead},
	0x23: {"UMAS Write Variables", CatWrite}, 0x24: {"UMAS Read Coils/Registers", CatRead}, 0x25: {"UMAS Write Coils/Registers", CatWrite},
	0x30: {"UMAS Initialize Upload", CatProgram}, 0x31: {"UMAS Upload Block", CatProgram}, 0x32: {"UMAS End Upload", CatProgram},
	0x33: {"UMAS Initialize Download", CatProgram}, 0x34: {"UMAS Download Block", CatProgram}, 0x35: {"UMAS End Download", CatProgram},
	0x40: {"UMAS Start PLC", CatControl}, 0x41: {"UMAS Stop PLC", CatControl}, 0x50: {"UMAS Monitor PLC", CatRead},
	0x58: {"UMAS Check PLC", CatDiagnostic}, 0x70: {"UMAS Read IO Object", CatRead}, 0x71: {"UMAS Write IO Object", CatWrite},
}

// DecodeModbus reads the functions of a Modbus/TCP payload.
func DecodeModbus(p []byte, toServer bool) []Op {
	var o ops
	for len(p) >= 8 {
		if p[2] != 0 || p[3] != 0 {
			break
		}
		n := int(p[4])<<8 | int(p[5])
		if n < 2 || n > 254 || len(p) < 6+n {
			// A truncated ADU still names its function.
			if n >= 2 && n <= 254 && len(p) >= 8 {
				modbusOp(&o, p[6], p[7:], toServer)
			}
			break
		}
		modbusOp(&o, p[6], p[7:6+n], toServer)
		p = p[6+n:]
	}
	return o.list
}

func modbusOp(o *ops, unit byte, pdu []byte, toServer bool) {
	if len(pdu) == 0 {
		return
	}
	f := int(pdu[0])
	if f >= 0x80 {
		if !toServer {
			o.add("exc:"+strconv.Itoa(f&0x7F), "Exception to "+modbusName(f&0x7F), CatDiagnostic, int(unit))
		}
		return
	}
	if !toServer {
		return
	}
	code := strconv.Itoa(f)
	switch {
	case f == 90 && len(pdu) >= 3:
		// UMAS: function 90, session byte, sub-function.
		if u, ok := umasFunctions[int(pdu[2])]; ok {
			o.add("90/"+hex(int(pdu[2])), u.name, u.cat, int(unit))
			return
		}
		o.add("90/"+hex(int(pdu[2])), "UMAS "+hex(int(pdu[2])), CatOther, int(unit))
		return
	case f == 8 && len(pdu) >= 3:
		sub := int(pdu[1])<<8 | int(pdu[2])
		switch sub {
		case 1:
			o.add("8/1", "Diagnostics: Restart Communications", CatControl, int(unit))
			return
		case 4:
			o.add("8/4", "Diagnostics: Force Listen Only Mode", CatControl, int(unit))
			return
		case 10:
			o.add("8/10", "Diagnostics: Clear Counters", CatWrite, int(unit))
			return
		}
	case f == 43 && len(pdu) >= 2 && pdu[1] == 14:
		o.add("43/14", "Read Device Identification", CatDiscovery, int(unit))
		return
	}
	if x, ok := modbusFunctions[f]; ok {
		o.add(code, x.name, x.cat, int(unit))
		return
	}
	o.add(code, "Function "+code, CatOther, int(unit))
}

func modbusName(f int) string {
	if x, ok := modbusFunctions[f]; ok {
		return x.name
	}
	return "function " + strconv.Itoa(f)
}
