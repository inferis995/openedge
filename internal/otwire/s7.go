package otwire

import (
	"bytes"
	"fmt"
)

// S7comm over ISO-on-TCP: TPKT (3, 0, length), COTP (length indicator,
// PDU type), then the S7 header (0x32, ROSCTR…). Jobs (ROSCTR 1) carry a
// function; user data (ROSCTR 7) a function group and sub-function.
// S7comm-plus (0x72, S7-1200/1500) is recognized, not decoded.

var s7Jobs = map[int]fn{
	0x00: {"CPU services", CatDiagnostic}, 0x04: {"Read Var", CatRead}, 0x05: {"Write Var", CatWrite},
	0x1A: {"Request Download", CatProgram}, 0x1B: {"Download Block", CatProgram}, 0x1C: {"Download Ended", CatProgram},
	0x1D: {"Start Upload", CatProgram}, 0x1E: {"Upload", CatProgram}, 0x1F: {"End Upload", CatProgram},
	0x28: {"PI Service", CatControl}, 0x29: {"PLC Stop", CatControl}, 0xF0: {"Setup Communication", CatSession},
}

var s7Groups = map[int]fn{
	1: {"Programmer commands", CatProgram}, 2: {"Cyclic data", CatRead}, 3: {"Block functions", CatDiscovery},
	4: {"CPU functions", CatDiagnostic}, 5: {"Security", CatControl}, 6: {"PBC BSEND/BRECV", CatOther}, 7: {"Time functions", CatRead},
}

// DecodeS7 reads the S7comm functions of a payload (several TPKTs may
// share a segment).
func DecodeS7(p []byte) []Op {
	var o ops
	for len(p) >= 7 && p[0] == 0x03 && p[1] == 0x00 {
		n := int(p[2])<<8 | int(p[3])
		if n < 7 {
			break
		}
		end := n
		if end > len(p) {
			end = len(p)
		}
		s7Frame(&o, p[:end])
		if n >= len(p) {
			break
		}
		p = p[n:]
	}
	return o.list
}

//nolint:gocyclo // COTP, jobs and user data, as the protocol nests them
func s7Frame(o *ops, p []byte) {
	li := int(p[4])
	switch p[5] {
	case 0xE0:
		o.add("cotp:CR", "COTP Connect Request", CatSession, -1)
		return
	case 0xF0:
	default:
		return
	}
	start := 5 + li
	if start >= len(p) {
		return
	}
	s := p[start:]
	if s[0] == 0x72 {
		v := 0
		if len(s) > 1 {
			v = int(s[1])
		}
		o.add("plus", fmt.Sprintf("S7comm-plus V%d", v), CatOther, -1)
		return
	}
	if s[0] != 0x32 || len(s) < 10 {
		return
	}
	rosctr := int(s[1])
	plen := int(s[6])<<8 | int(s[7])
	hdr := 10
	if rosctr == 2 || rosctr == 3 {
		hdr = 12
	}
	if len(s) < hdr+1 {
		return
	}
	par := s[hdr:]
	if plen < len(par) {
		par = par[:plen]
	}
	switch rosctr {
	case 1:
		if len(par) == 0 {
			return
		}
		f := int(par[0])
		x, ok := s7Jobs[f]
		if !ok {
			o.add("job:"+hex(f), "Job "+hex(f), CatOther, -1)
			return
		}
		if f == 0x28 {
			// The PI service's name: inserting or deleting a block is
			// programming, the rest (start, compress…) control.
			switch {
			case bytes.Contains(par, []byte("_INSE")), bytes.Contains(par, []byte("_DELE")):
				o.add("job:0x28/block", "PI Service (insert/delete block)", CatProgram, -1)
				return
			case bytes.Contains(par, []byte("P_PROGRAM")):
				o.add("job:0x28/run", "PI Service P_PROGRAM (start)", CatControl, -1)
				return
			}
		}
		o.add("job:"+hex(f), x.name, x.cat, -1)
	case 7:
		if len(par) < 8 || par[0] != 0x00 || par[1] != 0x01 || par[2] != 0x12 {
			return
		}
		typ, group, sub := int(par[5])>>4, int(par[5])&0x0F, int(par[6])
		if typ != 4 { // only requests
			return
		}
		code := fmt.Sprintf("ud:%d.%d", group, sub)
		switch {
		case group == 4 && sub == 1:
			o.add(code, "Read SZL", CatDiscovery, -1)
		case group == 7 && (sub == 2 || sub == 4):
			o.add(code, "Set clock", CatWrite, -1)
		case group == 5 && sub == 1:
			o.add(code, "PLC password", CatControl, -1)
		case group == 1 && (sub == 0x0C || sub == 0x0E):
			o.add(code, "Force / modify variable", CatWrite, -1)
		default:
			if x, ok := s7Groups[group]; ok {
				o.add(code, x.name, x.cat, -1)
			} else {
				o.add(code, "User data "+code[3:], CatOther, -1)
			}
		}
	}
}
