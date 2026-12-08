package otwire

import (
	"encoding/binary"
	"strconv"
	"strings"
)

// OPC UA binary (opc.tcp): each chunk starts with the message type (HEL,
// ACK, OPN, CLO, MSG, ERR, RHE), the chunk type and the size. A secure
// channel opened with the security policy None leaves its messages in
// clear: then the service of each request (its type id) is read.
// Signed or encrypted channels show their message types only.

var opcuaTypes = map[string]fn{
	"HEL": {"Hello", CatSession}, "ACK": {"Acknowledge", CatSession}, "OPN": {"Open Secure Channel", CatSession},
	"CLO": {"Close Secure Channel", CatSession}, "ERR": {"Error", CatDiagnostic}, "RHE": {"Reverse Hello", CatSession},
	"MSG": {"Message", CatOther},
}

var opcuaServices = map[int]fn{
	422: {"FindServers", CatDiscovery}, 428: {"GetEndpoints", CatDiscovery}, 461: {"CreateSession", CatSession},
	467: {"ActivateSession", CatSession}, 473: {"CloseSession", CatSession}, 488: {"AddNodes", CatProgram},
	494: {"AddReferences", CatProgram}, 500: {"DeleteNodes", CatProgram}, 506: {"DeleteReferences", CatProgram},
	527: {"Browse", CatDiscovery}, 533: {"BrowseNext", CatDiscovery}, 554: {"TranslateBrowsePathsToNodeIds", CatDiscovery},
	560: {"RegisterNodes", CatRead}, 631: {"Read", CatRead}, 664: {"HistoryRead", CatRead}, 673: {"Write", CatWrite},
	700: {"HistoryUpdate", CatWrite}, 712: {"Call", CatControl}, 751: {"CreateMonitoredItems", CatRead},
	787: {"CreateSubscription", CatRead}, 826: {"Publish", CatRead},
}

// DecodeOPCUA reads the chunks of an OPC UA payload.
func DecodeOPCUA(p []byte, toServer bool, st *FlowState) []Op {
	var o ops
	for len(p) >= 8 {
		typ := string(p[:3])
		x, ok := opcuaTypes[typ]
		if !ok {
			break
		}
		size := int(binary.LittleEndian.Uint32(p[4:8]))
		if size < 8 {
			break
		}
		chunk := p
		if size < len(p) {
			chunk = p[:size]
		}
		switch typ {
		case "OPN":
			if len(chunk) >= 16 {
				n := int(int32(binary.LittleEndian.Uint32(chunk[12:16])))
				if n > 0 && 16+n <= len(chunk) {
					st.OPCUAPlain = strings.HasSuffix(string(chunk[16:16+n]), "#None")
				}
			}
			o.add("OPN", x.name, x.cat, -1)
		case "MSG":
			if st.OPCUAPlain && toServer && len(chunk) >= 27 {
				id := -1
				switch chunk[24] {
				case 0x00:
					id = int(chunk[25])
				case 0x01:
					if chunk[25] == 0 && len(chunk) >= 28 {
						id = int(binary.LittleEndian.Uint16(chunk[26:28]))
					}
				}
				if s, ok := opcuaServices[id]; ok {
					o.add("svc:"+strconv.Itoa(id), s.name, s.cat, -1)
					break
				}
			}
			if toServer {
				o.add("MSG", x.name, x.cat, -1)
			}
		default:
			o.add(typ, x.name, x.cat, -1)
		}
		if size >= len(p) {
			break
		}
		p = p[size:]
	}
	return o.list
}
