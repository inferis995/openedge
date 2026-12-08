package otwire

import (
	"encoding/binary"
	"strconv"
)

// DNP3 over TCP/UDP: link frames (0x05 0x64, length, control, destination,
// source, CRC), user data in 16-byte blocks each followed by a CRC; the
// first block of a first fragment holds the transport header, the
// application control and the function code.

var dnp3Functions = map[int]fn{
	0: {"Confirm", CatSession}, 1: {"Read", CatRead}, 2: {"Write", CatWrite}, 3: {"Select", CatControl}, 4: {"Operate", CatControl},
	5: {"Direct Operate", CatControl}, 6: {"Direct Operate No Ack", CatControl}, 7: {"Immediate Freeze", CatWrite},
	8: {"Immediate Freeze No Ack", CatWrite}, 9: {"Freeze Clear", CatWrite}, 10: {"Freeze Clear No Ack", CatWrite},
	11: {"Freeze At Time", CatWrite}, 12: {"Freeze At Time No Ack", CatWrite}, 13: {"Cold Restart", CatControl},
	14: {"Warm Restart", CatControl}, 15: {"Initialize Data", CatControl}, 16: {"Initialize Application", CatControl},
	17: {"Start Application", CatControl}, 18: {"Stop Application", CatControl}, 19: {"Save Configuration", CatProgram},
	20: {"Enable Unsolicited", CatWrite}, 21: {"Disable Unsolicited", CatWrite}, 22: {"Assign Class", CatWrite},
	23: {"Delay Measurement", CatDiagnostic}, 24: {"Record Current Time", CatDiagnostic}, 25: {"Open File", CatProgram},
	26: {"Close File", CatProgram}, 27: {"Delete File", CatProgram}, 28: {"Get File Info", CatRead}, 29: {"Authenticate File", CatProgram},
	30: {"Abort File", CatProgram}, 31: {"Activate Configuration", CatProgram}, 32: {"Authentication Request", CatSession},
	33: {"Authentication Request No Ack", CatSession}, 129: {"Response", CatMonitor}, 130: {"Unsolicited Response", CatMonitor},
	131: {"Authentication Response", CatSession},
}

// DecodeDNP3 reads the application functions of a DNP3 payload.
func DecodeDNP3(p []byte) []Op {
	var o ops
	for len(p) >= 10 && p[0] == 0x05 && p[1] == 0x64 {
		ln := int(p[2])
		if ln < 5 {
			break
		}
		ctrl := p[3]
		dst := int(binary.LittleEndian.Uint16(p[4:6]))
		user := ln - 5
		total := 10 + user + 2*((user+15)/16)
		fc := ctrl & 0x0F
		// Primary frames carrying user data (confirmed or unconfirmed).
		if user >= 3 && ctrl&0x40 != 0 && (fc == 3 || fc == 4) && len(p) >= 13 {
			th := p[10]
			if th&0x40 != 0 { // FIR: the first fragment names the function
				f := int(p[12])
				if x, ok := dnp3Functions[f]; ok {
					o.add(strconv.Itoa(f), x.name, x.cat, dst)
				} else {
					o.add(strconv.Itoa(f), "Function "+strconv.Itoa(f), CatOther, dst)
				}
			}
		}
		if total >= len(p) {
			break
		}
		p = p[total:]
	}
	return o.list
}
