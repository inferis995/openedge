package otassets

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Zeek, Malcolm and ICSNPP logs, uploaded as files (docs/OT_ASSETS.md,
// "Passive import"): conn.log gives the hosts and the flows between them,
// known_hosts/known_services/known_devices/dhcp/software what Zeek learned
// of each host, and the ICSNPP protocol logs (modbus, s7comm, enip/cip,
// cip_identity, bacnet, bacnet_discovery, dnp3, …) the industrial protocol
// each host speaks and, where the protocol carries it, the identity a
// device gave on the wire. Both of Zeek's formats are read — TSV with its
// #fields header, and JSON one object per line — gzip-compressed or not.
// Nothing here captures traffic.

// ZeekHost is what the logs say of one address.
type ZeekHost struct {
	IP        string
	MAC       string
	Hostname  string
	Vendor    string
	Model     string
	Firmware  string
	Serial    string
	Order     string
	Role      string
	Identity  bool
	Protocols map[string]bool
	Ports     map[string]Port
	Software  []string
	FirstSeen time.Time
	LastSeen  time.Time
	Files     map[string]bool
}

// ZeekFlow is the conversations from one address to a port of another.
type ZeekFlow struct {
	Src, Dst    string
	Port        int
	Transport   string
	Service     string
	Connections int64
	Bytes       int64
	First, Last time.Time
}

// ZeekFileStat says what was read of one file.
type ZeekFileStat struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Format  string `json:"format"`
	Records int    `json:"records"`
	Used    int    `json:"used"`
	Skipped int    `json:"skipped"`
	Error   string `json:"error,omitempty"`
}

// ZeekResult gathers the files of one import.
type ZeekResult struct {
	// IncludePublic keeps hosts outside the private, link-local and
	// unique-local ranges (by default an address on the Internet is not an
	// asset of the plant).
	IncludePublic bool
	Hosts         map[string]*ZeekHost
	Flows         map[string]*ZeekFlow
	Files         []ZeekFileStat
	// macNames are DHCP and known_devices names of a MAC with no address yet.
	macNames map[string]string
}

// NewZeekResult starts an import.
func NewZeekResult(includePublic bool) *ZeekResult {
	return &ZeekResult{IncludePublic: includePublic, Hosts: map[string]*ZeekHost{}, Flows: map[string]*ZeekFlow{}, macNames: map[string]string{}}
}

// MaxZeekRecordBytes bounds a line of a log.
const MaxZeekRecordBytes = 1 << 20

// Add reads one log file.
//
//nolint:gocyclo // the formats and their corner cases
func (z *ZeekResult) Add(name string, r io.Reader) ZeekFileStat {
	st := ZeekFileStat{Name: name}
	br := bufio.NewReaderSize(r, 64<<10)
	if magic, _ := br.Peek(2); len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			st.Error = err.Error()
			z.Files = append(z.Files, st)
			return st
		}
		defer func() { _ = gz.Close() }()
		br = bufio.NewReaderSize(gz, 64<<10)
		name = strings.TrimSuffix(name, ".gz")
	}
	st.Kind = kindFromName(name)
	sc := bufio.NewScanner(br)
	sc.Buffer(make([]byte, 64<<10), MaxZeekRecordBytes)
	var fields []string
	sep := "\t"
	unset, empty := "-", "(empty)"
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			st.Format = "tsv"
			switch {
			case strings.HasPrefix(line, "#separator"):
				v := strings.TrimSpace(strings.TrimPrefix(line, "#separator"))
				if strings.HasPrefix(v, `\x`) && len(v) == 4 {
					if b, err := strconv.ParseUint(v[2:], 16, 8); err == nil {
						sep = string(rune(b))
					}
				} else if v != "" {
					sep = v
				}
			case strings.HasPrefix(line, "#fields"):
				fields = strings.Split(strings.TrimPrefix(strings.TrimPrefix(line, "#fields"), sep), sep)
			case strings.HasPrefix(line, "#path"):
				if p := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, "#path"), sep)); p != "" {
					st.Kind = normKind(p)
				}
			case strings.HasPrefix(line, "#unset_field"):
				unset = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, "#unset_field"), sep))
			case strings.HasPrefix(line, "#empty_field"):
				empty = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, "#empty_field"), sep))
			}
			continue
		}
		var rec map[string]string
		if strings.HasPrefix(strings.TrimSpace(line), "{") {
			st.Format = "json"
			var m map[string]interface{}
			if err := json.Unmarshal([]byte(line), &m); err != nil {
				st.Skipped++
				continue
			}
			rec = map[string]string{}
			flatten("", m, rec)
		} else {
			if fields == nil {
				st.Skipped++
				continue
			}
			vals := strings.Split(line, sep)
			rec = make(map[string]string, len(fields))
			for i, f := range fields {
				if i < len(vals) && vals[i] != unset && vals[i] != empty {
					rec[f] = vals[i]
				}
			}
		}
		st.Records++
		kind := st.Kind
		if p := rec["_path"]; p != "" {
			kind = normKind(p)
		} else if p := rec["event.dataset"]; p != "" {
			kind = normKind(strings.TrimPrefix(p, "zeek."))
		}
		if z.record(kind, rec, name) {
			st.Used++
		} else {
			st.Skipped++
		}
	}
	if err := sc.Err(); err != nil {
		st.Error = err.Error()
	}
	if st.Format == "" {
		st.Format = "unknown"
	}
	z.Files = append(z.Files, st)
	return st
}

func flatten(prefix string, m map[string]interface{}, out map[string]string) {
	for k, v := range m {
		key := k
		if prefix != "" {
			key = prefix + "." + k
		}
		switch x := v.(type) {
		case map[string]interface{}:
			flatten(key, x, out)
		case string:
			out[key] = x
		case float64:
			out[key] = strconv.FormatFloat(x, 'f', -1, 64)
		case bool:
			if x {
				out[key] = "T"
			} else {
				out[key] = "F"
			}
		case []interface{}:
			parts := make([]string, 0, len(x))
			for _, e := range x {
				parts = append(parts, fmt.Sprint(e))
			}
			out[key] = strings.Join(parts, ",")
		}
	}
}

func kindFromName(name string) string {
	b := strings.ToLower(filepath.Base(name))
	if i := strings.IndexByte(b, '.'); i > 0 {
		b = b[:i]
	}
	return normKind(b)
}

func normKind(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// protocolOf names the industrial protocol of an ICSNPP log ("" for other logs).
func protocolOf(kind string) string {
	switch {
	case strings.HasPrefix(kind, "modbus"):
		return "modbus"
	case strings.HasPrefix(kind, "s7comm"):
		return "s7comm"
	case kind == "cotp":
		return "s7comm"
	case strings.HasPrefix(kind, "enip"), strings.HasPrefix(kind, "cip"):
		return "enip"
	case strings.HasPrefix(kind, "bacnet"):
		return "bacnet"
	case strings.HasPrefix(kind, "dnp3"):
		return "dnp3"
	case strings.HasPrefix(kind, "iec104"), strings.HasPrefix(kind, "iec60870"):
		return "iec104"
	case strings.HasPrefix(kind, "profinet"):
		return "profinet"
	case strings.HasPrefix(kind, "opcua"):
		return "opcua"
	case strings.HasPrefix(kind, "omron_fins"), kind == "fins":
		return "fins"
	case strings.HasPrefix(kind, "ethercat"):
		return "ethercat"
	case strings.HasPrefix(kind, "genisys"):
		return "genisys"
	case strings.HasPrefix(kind, "hart_ip"):
		return "hart-ip"
	case strings.HasPrefix(kind, "synchrophasor"):
		return "c37.118"
	case strings.HasPrefix(kind, "ge_srtp"):
		return "ge-srtp"
	case strings.HasPrefix(kind, "roc_plus"):
		return "roc-plus"
	case strings.HasPrefix(kind, "mqtt"):
		return "mqtt"
	}
	return ""
}

// wellKnownPort names what usually listens on an OT network's ports.
var wellKnownPort = map[string]string{
	"tcp/502": "modbus", "tcp/102": "s7comm", "tcp/44818": "enip", "udp/44818": "enip", "udp/2222": "enip",
	"udp/47808": "bacnet", "tcp/20000": "dnp3", "udp/20000": "dnp3", "tcp/2404": "iec104", "tcp/4840": "opcua",
	"udp/161": "snmp", "tcp/1883": "mqtt", "tcp/8883": "mqtt", "udp/34964": "profinet", "tcp/9600": "fins", "udp/9600": "fins",
	"tcp/5007": "melsec", "tcp/18245": "ge-srtp", "tcp/1911": "niagara-fox", "tcp/789": "crimson", "tcp/22": "ssh",
	"tcp/23": "telnet", "tcp/80": "http", "tcp/443": "https", "tcp/3389": "rdp", "tcp/5900": "vnc", "tcp/445": "smb",
	"tcp/21": "ftp", "udp/69": "tftp", "tcp/5938": "teamviewer", "udp/123": "ntp", "udp/53": "dns", "tcp/53": "dns",
}

// serviceOf picks the service of a connection: Zeek's own, or the port's.
func serviceOf(service, transport string, port int) string {
	for _, s := range strings.Split(strings.ToLower(service), ",") {
		s = strings.TrimSpace(s)
		switch s {
		case "", "-":
			continue
		case "cotp":
			return "s7comm"
		case "cip":
			return "enip"
		case "ssl":
			if port == 443 {
				return "https"
			}
			return "tls"
		}
		return s
	}
	return wellKnownPort[fmt.Sprintf("%s/%d", transport, port)]
}

// rolesOfServer are the roles a host serving the protocol most likely has.
var rolesOfServer = map[string]string{"s7comm": "plc", "dnp3": "rtu", "iec104": "rtu", "fins": "plc", "melsec": "plc", "ge-srtp": "plc"}

// IsPlantAddress reports whether an address can be an asset of the plant:
// private, shared, link-local or unique-local, not a broadcast, a multicast
// or a loopback address.
func IsPlantAddress(ip net.IP) bool {
	if ip == nil || ip.IsLoopback() || ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		if v4[3] == 255 || v4.Equal(net.IPv4bcast) {
			return false
		}
		if v4[0] == 100 && v4[1]&0xC0 == 64 {
			return true // 100.64/10
		}
	}
	return ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

func (z *ZeekResult) eligible(s string) (string, bool) {
	ip := net.ParseIP(strings.TrimSpace(s))
	if ip == nil {
		return "", false
	}
	if IsPlantAddress(ip) {
		return ip.String(), true
	}
	if z.IncludePublic && !ip.IsLoopback() && !ip.IsMulticast() && !ip.IsUnspecified() {
		if v4 := ip.To4(); v4 != nil && v4.Equal(net.IPv4bcast) {
			return "", false
		}
		return ip.String(), true
	}
	return "", false
}

func (z *ZeekResult) host(ip string, ts time.Time, file string) *ZeekHost {
	h := z.Hosts[ip]
	if h == nil {
		h = &ZeekHost{IP: ip, Protocols: map[string]bool{}, Ports: map[string]Port{}, Files: map[string]bool{}}
		z.Hosts[ip] = h
	}
	if !ts.IsZero() {
		if h.FirstSeen.IsZero() || ts.Before(h.FirstSeen) {
			h.FirstSeen = ts
		}
		if ts.After(h.LastSeen) {
			h.LastSeen = ts
		}
	}
	h.Files[filepath.Base(file)] = true
	return h
}

func zeekTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		sec := int64(f)
		return time.Unix(sec, int64((f-float64(sec))*1e9)).UTC()
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC()
	}
	return time.Time{}
}

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

func atoi64(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}

// record reads one record of a log; false when it gave nothing.
//
//nolint:gocyclo // one case per log
func (z *ZeekResult) record(kind string, r map[string]string, file string) bool {
	ts := zeekTime(r["ts"])
	switch kind {
	case "conn":
		src, ok1 := z.eligible(r["id.orig_h"])
		dst, ok2 := z.eligible(r["id.resp_h"])
		if !ok1 && !ok2 {
			return false
		}
		transport := strings.ToLower(r["proto"])
		port := atoi(r["id.resp_p"])
		svc := serviceOf(r["service"], transport, port)
		if ok1 {
			h := z.host(src, ts, file)
			if m := NormalizeMAC(r["orig_l2_addr"]); m != "" {
				h.MAC = m
			}
		}
		if ok2 {
			h := z.host(dst, ts, file)
			if m := NormalizeMAC(r["resp_l2_addr"]); m != "" {
				h.MAC = m
			}
			switch r["conn_state"] {
			case "REJ", "S0", "RSTOS0", "RSTRH", "SH", "SHR":
				// Nobody answered: not a port the host listens on.
			default:
				if port > 0 && (transport == "tcp" || transport == "udp") {
					h.Ports[fmt.Sprintf("%s/%d", transport, port)] = Port{Port: port, Transport: transport, Service: svc}
					if svc != "" {
						h.Protocols[svc] = true
					}
				}
			}
		}
		if ok1 && ok2 {
			z.flow(src, dst, port, transport, svc, ts, atoi64(r["orig_bytes"])+atoi64(r["resp_bytes"]))
		}
		return true
	case "known_hosts":
		if ip, ok := z.eligible(r["host"]); ok {
			z.host(ip, ts, file)
			return true
		}
	case "known_services":
		if ip, ok := z.eligible(r["host"]); ok {
			h := z.host(ip, ts, file)
			transport := strings.ToLower(r["port_proto"])
			port := atoi(r["port_num"])
			svc := serviceOf(r["service"], transport, port)
			if port > 0 {
				h.Ports[fmt.Sprintf("%s/%d", transport, port)] = Port{Port: port, Transport: transport, Service: svc}
			}
			if svc != "" {
				h.Protocols[svc] = true
			}
			return true
		}
	case "known_devices":
		if mac := NormalizeMAC(r["mac"]); mac != "" {
			if n := r["dhcp_host_name"]; n != "" {
				z.macNames[mac] = n
			}
			return true
		}
	case "dhcp":
		mac := NormalizeMAC(r["mac"])
		addr := r["assigned_addr"]
		if addr == "" {
			addr = r["client_addr"]
		}
		if ip, ok := z.eligible(addr); ok && mac != "" {
			h := z.host(ip, ts, file)
			h.MAC = mac
			if n := r["host_name"]; n != "" {
				h.Hostname = n
			}
			return true
		}
		if mac != "" && r["host_name"] != "" {
			z.macNames[mac] = r["host_name"]
			return true
		}
	case "software":
		if ip, ok := z.eligible(r["host"]); ok {
			h := z.host(ip, ts, file)
			sw := strings.TrimSpace(r["name"] + " " + r["unparsed_version"])
			if sw == "" {
				return false
			}
			if !contains(h.Software, sw) {
				h.Software = append(h.Software, sw)
			}
			return true
		}
	case "cip_identity", "enip_list_identity":
		addr := r["socket_address"]
		if net.ParseIP(addr) == nil || addr == "0.0.0.0" {
			addr = r["id.resp_h"]
			if r["is_orig"] == "T" {
				addr = r["id.orig_h"]
			}
		}
		ip, ok := z.eligible(addr)
		if !ok {
			return false
		}
		h := z.host(ip, ts, file)
		h.Identity = true
		h.Protocols["enip"] = true
		h.Vendor = firstNonEmpty(r["vendor_name"], r["vendor_id"])
		h.Model = r["product_name"]
		h.Firmware = r["revision"]
		h.Serial = r["serial_number"]
		h.Order = r["product_code"]
		if role := roleOfCIPDevice(r["device_type_name"]); role != "" {
			h.Role = role
		}
		return true
	case "bacnet_discovery":
		addr := r["id.orig_h"]
		if r["is_orig"] == "F" {
			addr = r["id.resp_h"]
		}
		if !strings.EqualFold(r["pdu_service"], "i-am") {
			// Who-Is comes from a workstation: only the answer is a device's.
			return false
		}
		ip, ok := z.eligible(addr)
		if !ok {
			return false
		}
		h := z.host(ip, ts, file)
		h.Protocols["bacnet"] = true
		if v := r["vendor"]; v != "" {
			h.Vendor = v
			h.Identity = true
		}
		if h.Role == "" {
			h.Role = "controller"
		}
		return true
	}
	if strings.Contains(kind, "device_identification") {
		ip, ok := z.eligible(r["id.resp_h"])
		if !ok {
			return false
		}
		h := z.host(ip, ts, file)
		h.Protocols["modbus"] = true
		val := firstNonEmpty(r["object_value"], r["value"])
		switch strings.ToLower(firstNonEmpty(r["object_id"], r["object_name"])) {
		case "0", "0x00", "vendorname", "vendor_name":
			h.Vendor, h.Identity = val, true
		case "1", "0x01", "productcode", "product_code":
			h.Order = val
		case "2", "0x02", "majorminorrevision", "revision":
			h.Firmware = val
		case "5", "0x05", "modelname", "model_name":
			h.Model = val
		case "4", "0x04", "productname", "product_name":
			if h.Model == "" {
				h.Model = val
			}
		}
		return true
	}
	if proto := protocolOf(kind); proto != "" {
		src, ok1 := z.eligible(r["id.orig_h"])
		dst, ok2 := z.eligible(r["id.resp_h"])
		if !ok1 && !ok2 {
			return false
		}
		if ok1 {
			z.host(src, ts, file)
		}
		if ok2 {
			h := z.host(dst, ts, file)
			h.Protocols[proto] = true
			if role := rolesOfServer[proto]; role != "" && h.Role == "" {
				h.Role = role
			}
			if port := atoi(r["id.resp_p"]); port > 0 {
				transport := "tcp"
				if proto == "bacnet" || strings.Contains(kind, "udp") {
					transport = "udp"
				}
				h.Ports[fmt.Sprintf("%s/%d", transport, port)] = Port{Port: port, Transport: transport, Service: proto}
			}
		}
		if ok1 && ok2 {
			transport := "tcp"
			if proto == "bacnet" {
				transport = "udp"
			}
			// Protocol logs count records, not connections: the conn.log
			// counts those. A flow seen only here still shows.
			z.flow(src, dst, atoi(r["id.resp_p"]), transport, proto, ts, 0)
		}
		return true
	}
	return false
}

func roleOfCIPDevice(t string) string {
	l := strings.ToLower(t)
	switch {
	case strings.Contains(l, "programmable logic controller"), strings.Contains(l, "plc"):
		return "plc"
	case strings.Contains(l, "human-machine"), strings.Contains(l, "hmi"):
		return "hmi"
	case strings.Contains(l, "drive"):
		return "drive"
	case strings.Contains(l, "communications adapter"), strings.Contains(l, "gateway"):
		return "gateway"
	case strings.Contains(l, "safety"):
		return "safety_controller"
	case strings.Contains(l, "managed switch"), strings.Contains(l, "ethernet switch"):
		return "switch"
	case strings.Contains(l, "robot"):
		return "robot"
	}
	return ""
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func (z *ZeekResult) flow(src, dst string, port int, transport, svc string, ts time.Time, bytes int64) {
	k := fmt.Sprintf("%s|%s|%d|%s|%s", src, dst, port, transport, svc)
	f := z.Flows[k]
	if f == nil {
		f = &ZeekFlow{Src: src, Dst: dst, Port: port, Transport: transport, Service: svc}
		z.Flows[k] = f
	}
	f.Connections++
	f.Bytes += bytes
	if !ts.IsZero() {
		if f.First.IsZero() || ts.Before(f.First) {
			f.First = ts
		}
		if ts.After(f.Last) {
			f.Last = ts
		}
	}
}

// Observations turns the hosts into observations of the inventory, in
// address order. A host's identity read on the wire (cip_identity,
// bacnet_discovery, device identification) is a zeek_identity
// observation, the rest a zeek one.
func (z *ZeekResult) Observations(ref string, now time.Time) []Observation {
	ips := make([]string, 0, len(z.Hosts))
	for ip := range z.Hosts {
		ips = append(ips, ip)
	}
	sort.Strings(ips)
	out := make([]Observation, 0, len(ips))
	for _, ip := range ips {
		h := z.Hosts[ip]
		if h.Hostname == "" && h.MAC != "" {
			h.Hostname = z.macNames[h.MAC]
		}
		at := h.LastSeen
		if at.IsZero() {
			at = now
		}
		o := Observation{Source: SourceZeek, SourceRef: ref, At: at,
			Fields: map[string]string{"ip": h.IP, "mac": h.MAC, "hostname": h.Hostname, "role": h.Role}}
		if h.Identity {
			o.Source = SourceZeekIdentity
			o.Fields["vendor"] = h.Vendor
			o.Fields["model"] = h.Model
			o.Fields["firmware_version"] = h.Firmware
			o.Fields["serial"] = h.Serial
			o.Fields["order_number"] = h.Order
		}
		for p := range h.Protocols {
			o.Protocols = append(o.Protocols, p)
		}
		sort.Strings(o.Protocols)
		keys := make([]string, 0, len(h.Ports))
		for k := range h.Ports {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			o.Ports = append(o.Ports, h.Ports[k])
		}
		files := make([]string, 0, len(h.Files))
		for f := range h.Files {
			files = append(files, f)
		}
		sort.Strings(files)
		o.Data = map[string]interface{}{"files": files}
		if len(h.Software) > 0 {
			o.Data["software"] = h.Software
		}
		if !h.FirstSeen.IsZero() {
			o.Data["first_seen"] = h.FirstSeen
		}
		out = append(out, o)
	}
	return out
}

// SortedFlows lists the flows, busiest first.
func (z *ZeekResult) SortedFlows() []*ZeekFlow {
	out := make([]*ZeekFlow, 0, len(z.Flows))
	for _, f := range z.Flows {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Connections != out[j].Connections {
			return out[i].Connections > out[j].Connections
		}
		return out[i].Src+out[i].Dst < out[j].Src+out[j].Dst
	})
	return out
}

// sniffZeek reports whether a file looks like a Zeek log.
func sniffZeek(head []byte) bool {
	t := bytes.TrimSpace(head)
	return bytes.HasPrefix(t, []byte("#separator")) || bytes.HasPrefix(t, []byte("{")) && bytes.Contains(t, []byte(`"id.orig_h"`))
}
