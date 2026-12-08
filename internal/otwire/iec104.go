package otwire

import (
	"encoding/binary"
	"strconv"
)

// IEC 60870-5-104: APCI (0x68, length, four control octets) then, for
// I-format frames, the ASDU (type id, variable structure qualifier, cause
// of transmission and originator, common address). U-format frames
// start, stop and test the link.

var iec104U = map[byte]fn{
	0x07: {"STARTDT act", CatSession}, 0x0B: {"STARTDT con", CatSession}, 0x13: {"STOPDT act", CatSession},
	0x23: {"STOPDT con", CatSession}, 0x43: {"TESTFR act", CatSession}, 0x83: {"TESTFR con", CatSession},
}

//nolint:gocyclo // one case per range of type ids
func iec104Type(t int) fn {
	switch {
	case t >= 1 && t <= 44:
		return fn{"Monitoring (type " + strconv.Itoa(t) + ")", CatMonitor}
	case t == 45:
		return fn{"Single command C_SC_NA_1", CatControl}
	case t == 46:
		return fn{"Double command C_DC_NA_1", CatControl}
	case t == 47:
		return fn{"Regulating step command C_RC_NA_1", CatControl}
	case t >= 48 && t <= 50:
		return fn{"Set point command (type " + strconv.Itoa(t) + ")", CatWrite}
	case t == 51:
		return fn{"Bitstring command C_BO_NA_1", CatWrite}
	case t >= 58 && t <= 60:
		return fn{"Command with time tag (type " + strconv.Itoa(t) + ")", CatControl}
	case t >= 61 && t <= 64:
		return fn{"Set point/bitstring with time tag (type " + strconv.Itoa(t) + ")", CatWrite}
	case t == 70:
		return fn{"End of initialization", CatMonitor}
	case t == 100:
		return fn{"Interrogation C_IC_NA_1", CatRead}
	case t == 101:
		return fn{"Counter interrogation C_CI_NA_1", CatRead}
	case t == 102:
		return fn{"Read command C_RD_NA_1", CatRead}
	case t == 103:
		return fn{"Clock synchronization C_CS_NA_1", CatWrite}
	case t == 104, t == 107:
		return fn{"Test command", CatDiagnostic}
	case t == 105:
		return fn{"Reset process C_RP_NA_1", CatControl}
	case t == 106:
		return fn{"Delay acquisition C_CD_NA_1", CatDiagnostic}
	case t >= 110 && t <= 113:
		return fn{"Parameter (type " + strconv.Itoa(t) + ")", CatWrite}
	case t >= 120 && t <= 127:
		return fn{"File transfer (type " + strconv.Itoa(t) + ")", CatProgram}
	}
	return fn{"Type " + strconv.Itoa(t), CatOther}
}

// DecodeIEC104 reads the APDUs of an IEC 104 payload.
func DecodeIEC104(p []byte) []Op {
	var o ops
	for len(p) >= 6 && p[0] == 0x68 {
		n := int(p[1])
		if n < 4 {
			break
		}
		c1 := p[2]
		switch {
		case c1&0x01 == 0: // I-format
			if n >= 4+6 && len(p) >= 2+4+6 {
				t := int(p[6])
				cot := int(p[8]) & 0x3F
				ca := int(binary.LittleEndian.Uint16(p[10:12]))
				x := iec104Type(t)
				// A command towards the outstation is an activation (6) or
				// deactivation (8); the outstation's confirmations are not.
				if x.cat == CatMonitor || x.cat == CatRead || cot == 6 || cot == 8 {
					o.add("t:"+strconv.Itoa(t), x.name, x.cat, ca)
				}
			}
		case c1&0x03 == 0x03: // U-format
			if x, ok := iec104U[c1]; ok {
				o.add("u:"+hex(int(c1)), x.name, x.cat, -1)
			}
		}
		if 2+n >= len(p) {
			break
		}
		p = p[2+n:]
	}
	return o.list
}
