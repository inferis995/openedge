package otassets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mustRead(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"V2.9.4", "2.9.7", -1}, {"2.9.10", "2.9.9", 1}, {"V3.1", "3.1.0", -1}, {"4.5 SP2", "4.5 SP1", 1}, {"4.5 SP1", "4.5", 1},
		{"11.001", "11.002", -1}, {"11.003", "11.002", 1}, {"V13 Update 2", "V13 Update 10", -1}, {"FW 1.2", "v1.2", 0},
		{"R21.11", "21.9", 1}, {"V2.9.1", "V2.9 SP1", 1},
	}
	for _, c := range cases {
		got, ok := CompareVersions(c.a, c.b)
		if !ok || got != c.want {
			t.Errorf("CompareVersions(%q, %q) = %d %v, want %d", c.a, c.b, got, ok, c.want)
		}
	}
	if _, ok := CompareVersions("unknown", "1.0"); ok {
		t.Error("a word is no version")
	}
}

func TestRanges(t *testing.T) {
	cases := []struct {
		r, v    string
		in, cmp bool
	}{
		{"vers:intdot/<2.9.7", "V2.9.4", true, true},
		{"vers:intdot/<2.9.7", "2.9.7", false, true},
		{"vers:generic/>=2.5|<3.1.2", "3.0", true, true},
		{"vers:generic/>=2.5|<3.1.2", "2.4", false, true},
		{"vers:generic/>=2.5|<3.1.2", "3.1.2", false, true},
		{"vers:generic/<1.0|>=2.0|<2.5", "2.2", true, true},
		{"vers:generic/<1.0|>=2.0|<2.5", "1.5", false, true},
		{"vers:all/*", "anything", true, true},
		{"<=11.002", "11.001", true, true},
		{"All versions < V3.0", "V2.8", true, true},
		{"versions prior to V4.10", "V4.02", true, true},
		{"versions prior to V4.10", "V4.10", false, true},
		{"V2.0 - V2.5", "2.3", true, true},
		{"V1.1 and later", "1.0", false, true},
		{"<= 2.9 SP1", "2.9", true, true},
		{"<= 2.9 SP1", "2.9 SP2", false, true},
		{"<V3.2", "x", false, false},
	}
	for _, c := range cases {
		r, ok := ParseRange(c.r)
		if !ok {
			t.Errorf("ParseRange(%q) not a range", c.r)
			continue
		}
		in, cmp := r.Contains(c.v)
		if in != c.in || cmp != c.cmp {
			t.Errorf("%q contains %q = %v %v, want %v %v", c.r, c.v, in, cmp, c.in, c.cmp)
		}
	}
	if _, ok := ParseRange("V2.9.4"); ok {
		t.Error("a single version is not a range")
	}
}

//nolint:gocyclo // one scenario, step by step
func TestParseCSAF(t *testing.T) {
	a, err := ParseCSAF(mustRead(t, "ssa-sample.json"))
	if err != nil {
		t.Fatal(err)
	}
	if a.TrackingID != "SSA-990001" || a.Publisher != "Siemens ProductCERT" || len(a.Vulns) != 2 || len(a.Products) != 4 {
		t.Fatalf("advisory %+v", a)
	}
	p := a.Product("1")
	if p == nil || p.Vendor != "Siemens" || p.Family != "SIMATIC S7-1500 CPU family" || p.Range == nil || len(p.Models) != 2 {
		t.Fatalf("product 1 %+v", p)
	}
	if f := a.Product("1F"); f == nil || f.Version != "V2.9.7" {
		t.Fatalf("fixed product %+v", f)
	}
	v := a.Vulns[0]
	if v.CVE != "CVE-2026-90001" || v.CVSS3 == nil || *v.CVSS3 != 7.5 || v.CVSS4 == nil || *v.Score() != 8.7 || !v.KEV ||
		len(v.Affected) != 2 || len(v.Fixed) != 1 || len(v.Remediations) != 3 || v.CWE == "" {
		t.Fatalf("vulnerability %+v", v)
	}
	if a.Vulns[1].KEV {
		t.Error("the second one is not known exploited")
	}
	// Schneider-style: products by full name, the range in the name.
	s, err := ParseCSAF(mustRead(t, "sevd-sample.json"))
	if err != nil {
		t.Fatal(err)
	}
	p1 := s.Product("CSAFPID-0001")
	if p1 == nil || p1.Range == nil || !strings.HasPrefix(p1.Product, "Modicon M580") {
		t.Fatalf("name range %+v", p1)
	}
	if p2 := s.Product("CSAFPID-0002"); p2 == nil || p2.Range == nil || !p2.Range.All {
		t.Fatalf("all versions %+v", p2)
	}
	if p3 := s.Product("CSAFPID-0003"); p3 == nil || p3.Version != "V4.10" {
		t.Fatalf("fixed by name %+v", p3)
	}
	// CISA-style: relationships, CPE, KEV by reference.
	c, err := ParseCSAF(mustRead(t, "icsa-sample.json"))
	if err != nil {
		t.Fatal(err)
	}
	if rel := c.Product("CSAFPID-0010"); rel == nil || rel.Range == nil || rel.Platform == "" || rel.Vendor != "Rockwell Automation" {
		t.Fatalf("relationship %+v", rel)
	}
	if !c.Vulns[0].KEV || c.Product("CSAFPID-0003").CPE == "" {
		t.Fatal("KEV by reference and CPE")
	}
	if _, err := ParseCSAF([]byte(`{"document":{"csaf_version":"1.2","tracking":{"id":"x"}}}`)); err == nil {
		t.Error("CSAF 1.x accepted")
	}
	if _, err := ParseCSAF([]byte(`{"document":{"csaf_version":"2.0","tracking":{"id":"x"}},"vulnerabilities":[]}`)); err == nil {
		t.Error("an advisory without vulnerabilities accepted")
	}
	if k, ok := ParseKEV([]byte(`{"title":"CISA Catalog","catalogVersion":"2026.11.30","vulnerabilities":[{"cveID":"CVE-2026-90010","dateAdded":"2026-06-01"}]}`)); !ok || len(k.Vulnerabilities) != 1 {
		t.Error("KEV catalog")
	}
}

func asset(vendor, model, family, order, fw string) *Asset {
	return &Asset{ID: 1, Name: "x", Vendor: vendor, Model: model, ProductFamily: family, OrderNumber: order, FirmwareVersion: fw,
		Lifecycle: InService, Criticality: 3}
}

//nolint:gocyclo // one scenario, step by step
func TestMatching(t *testing.T) {
	adv, err := ParseCSAF(mustRead(t, "ssa-sample.json"))
	if err != nil {
		t.Fatal(err)
	}
	v := &adv.Vulns[0]
	// Order number and a firmware in the range: a strong match.
	m, ok := MatchVulnerability(asset("Siemens AG", "CPU 1513-1 PN", "S7-1500", "6ES7 513-1AL02-0AB0", "V2.9.4"), adv, v)
	if !ok || m.ProductID != "1" || m.Confidence < 90 || !hasReason(m, "order_number", "version_in_range") {
		t.Fatalf("order number match %+v %v", m, ok)
	}
	// The fixed version: no match.
	if m2, ok2 := MatchVulnerability(asset("Siemens", "CPU 1513-1 PN", "", "6ES7513-1AL02-0AB0", "V2.9.7"), adv, v); ok2 {
		t.Fatalf("a fixed firmware matched %+v", m2)
	}
	// Out of the range of the other product.
	if m2, ok2 := MatchVulnerability(asset("Siemens", "SIMATIC S7-1500 CPU 1518-4 PN/DP", "", "", "V3.2"), adv, v); ok2 {
		t.Fatalf("an unaffected version matched %+v", m2)
	}
	// The firmware unknown: suggested with less confidence.
	m, ok = MatchVulnerability(asset("Siemens", "SIMATIC S7-1500 CPU 1518-4 PN/DP", "", "", ""), adv, v)
	if !ok || m.Confidence >= 70 || !hasReason(m, "version_unknown") {
		t.Fatalf("unknown firmware %+v %v", m, ok)
	}
	// Another vendor's product of the same name: nothing.
	if m2, ok2 := MatchVulnerability(asset("Acme", "CPU 1513-1 PN", "", "", "V2.9.4"), adv, v); ok2 {
		t.Fatalf("another vendor matched %+v", m2)
	}
	// No vendor at all: nothing (conservative).
	if _, ok2 := MatchVulnerability(asset("", "CPU 1513-1 PN", "", "", "V2.9.4"), adv, v); ok2 {
		t.Fatal("an asset without a vendor matched")
	}
	// All versions of a switch.
	m, ok = MatchVulnerability(asset("Siemens", "SCALANCE XC208", "", "", "V4.1"), adv, &adv.Vulns[1])
	if !ok || !hasReason(m, "all_versions") {
		t.Fatalf("all versions %+v %v", m, ok)
	}
	// A decommissioned asset is not matched.
	d := asset("Siemens", "CPU 1513-1 PN", "", "6ES7513-1AL02-0AB0", "V2.9.4")
	d.Lifecycle = Decommissioned
	if _, ok2 := MatchVulnerability(d, adv, v); ok2 {
		t.Fatal("a decommissioned asset matched")
	}
	// Rockwell through an alias, a version range written plainly, a CPE.
	rk, _ := ParseCSAF(mustRead(t, "icsa-sample.json"))
	m, ok = MatchVulnerability(asset("Allen-Bradley", "1756-EN2T", "", "", "11.001"), rk, &rk.Vulns[0])
	if !ok || !hasReason(m, "version_in_range", "version_equal") {
		t.Fatalf("Rockwell alias %+v %v", m, ok)
	}
	if _, ok := MatchVulnerability(asset("Rockwell Automation", "1756-EN2T", "", "", "11.004"), rk, &rk.Vulns[0]); ok {
		t.Fatal("11.004 is fixed")
	}
	c := asset("", "", "", "", "11.002")
	c.CPE = "cpe:2.3:h:rockwellautomation:1756-en2tr:-:*:*:*:*:*:*:*"
	c.Vendor = "Rockwell Automation"
	if m, ok := MatchVulnerability(c, rk, &rk.Vulns[0]); !ok || !hasReason(m, "cpe") {
		t.Fatalf("CPE %+v %v", m, ok)
	}
	// Schneider by name and range.
	se, _ := ParseCSAF(mustRead(t, "sevd-sample.json"))
	if m, ok := MatchVulnerability(asset("Schneider Electric", "Modicon M580", "", "", "V4.02"), se, &se.Vulns[0]); !ok || m.ProductID != "CSAFPID-0001" {
		t.Fatalf("Modicon %+v %v", m, ok)
	}
	if _, ok := MatchVulnerability(asset("Schneider Electric", "Modicon M580", "", "", "V4.10"), se, &se.Vulns[0]); ok {
		t.Fatal("V4.10 is fixed")
	}
}

//nolint:gocyclo // one scenario, step by step
func TestZeek(t *testing.T) {
	z := NewZeekResult(false)
	for _, n := range []string{"conn.log", "cip_identity.log", "modbus.log", "bacnet_discovery.log"} {
		f, err := os.Open(filepath.Join("testdata", "zeek", n))
		if err != nil {
			t.Fatal(err)
		}
		st := z.Add(n, f)
		_ = f.Close()
		if st.Error != "" || st.Used == 0 {
			t.Fatalf("%s: %+v", n, st)
		}
	}
	if z.Files[0].Format != "tsv" || z.Files[0].Kind != "conn" || z.Files[1].Format != "json" {
		t.Fatalf("files %+v", z.Files)
	}
	if _, ok := z.Hosts["8.8.8.8"]; ok {
		t.Error("a public address became an asset")
	}
	plc := z.Hosts["192.168.10.11"]
	if plc == nil || plc.MAC != "28:63:36:11:22:33" || !plc.Protocols["s7comm"] || plc.Ports["tcp/102"].Port != 102 {
		t.Fatalf("PLC %+v", plc)
	}
	if rdp := z.Hosts["192.168.10.40"]; rdp == nil || len(rdp.Ports) != 0 {
		t.Fatalf("a rejected connection is no open port: %+v", rdp)
	}
	enip := z.Hosts["192.168.10.12"]
	if enip == nil || !enip.Identity || enip.Model != "1756-EN2T/D" || enip.Firmware != "11.001" || enip.Role != "gateway" {
		t.Fatalf("CIP identity %+v", enip)
	}
	if b := z.Hosts["192.168.20.5"]; b == nil || !b.Identity || b.Vendor != "Siemens Building Technologies" {
		t.Fatalf("BACnet I-Am %+v", b)
	}
	if _, ok := z.Hosts["192.168.20.255"]; ok {
		t.Error("a broadcast became an asset")
	}
	var s7 *ZeekFlow
	for _, f := range z.Flows {
		if f.Src == "10.10.0.50" && f.Dst == "192.168.10.11" && f.Service == "s7comm" && f.Port == 102 {
			s7 = f
		}
	}
	if s7 == nil || s7.Connections != 2 || s7.Bytes != 2560 {
		t.Fatalf("flow %+v", s7)
	}
	obs := z.Observations("import:1", time.Now())
	var hit *Observation
	for i := range obs {
		if obs[i].Fields["ip"] == "192.168.10.12" {
			hit = &obs[i]
		}
	}
	if hit == nil || hit.Source != SourceZeekIdentity || hit.Fields["vendor"] == "" {
		t.Fatalf("identity observation %+v", hit)
	}
	// Gzip and an unknown file.
	z2 := NewZeekResult(false)
	if st := z2.Add("notes.txt", strings.NewReader("hello\nworld\n")); st.Used != 0 {
		t.Errorf("a text file gave records: %+v", st)
	}
}

func TestMergeRules(t *testing.T) {
	now := time.Now()
	a := &Asset{ID: 1, Name: "192.168.10.11", IP: "192.168.10.11", Role: "unknown", Criticality: 3, Lifecycle: InService}
	a.fill()
	// Zeek first.
	Merge(a, &Observation{Source: SourceZeek, At: now, Fields: map[string]string{"ip": "192.168.10.11", "mac": "28-63-36-11-22-33", "role": "plc"},
		Protocols: []string{"s7comm"}, Ports: []Port{{Port: 102}}})
	if a.MAC != "28:63:36:11:22:33" || a.Role != "plc" || len(a.Ports) != 1 || a.Ports[0].Transport != "tcp" {
		t.Fatalf("zeek %+v", a)
	}
	// A CSV with a name: the address-name is replaced.
	Merge(a, &Observation{Source: SourceCSV, At: now, Fields: map[string]string{"name": "PLC Linea 1", "vendor": "Siemens", "firmware_version": "V2.8"}})
	if a.Name != "PLC Linea 1" || a.FieldSources["firmware_version"].Source != SourceCSV {
		t.Fatalf("csv %+v", a)
	}
	// The device's own identity beats the CSV's firmware.
	Merge(a, &Observation{Source: SourceIdentify, At: now, Fields: map[string]string{"firmware_version": "V2.9.4", "name": "PLC_1"}})
	if a.FirmwareVersion != "V2.9.4" {
		t.Fatalf("identify should win: %s", a.FirmwareVersion)
	}
	if a.Name != "PLC Linea 1" {
		t.Fatalf("a source's name renamed the asset: %s", a.Name)
	}
	// Passive logs do not override what the device said.
	Merge(a, &Observation{Source: SourceZeekIdentity, At: now, Fields: map[string]string{"firmware_version": "V1.0"}})
	if a.FirmwareVersion != "V2.9.4" {
		t.Fatalf("a weaker source overwrote: %s", a.FirmwareVersion)
	}
	// A person's value is locked: a different one waits.
	a.Set("vendor", "Siemens AG")
	a.Lock("vendor")
	res := Merge(a, &Observation{Source: SourceIdentify, At: now, Fields: map[string]string{"vendor": "Siemens Energy"}})
	if a.Vendor != "Siemens AG" || !res.Conflict || len(a.Pending["vendor"]) != 1 || a.Pending["vendor"][0].Value != "Siemens Energy" {
		t.Fatalf("locked %+v %+v", a, res)
	}
	// The same value seen again clears its pending one.
	Merge(a, &Observation{Source: SourceIdentify, At: now, Fields: map[string]string{"vendor": "siemens ag"}})
	if len(a.Pending["vendor"]) != 0 {
		t.Fatalf("pending kept %+v", a.Pending)
	}
	// An import told to overwrite: it does, and the field stays a person's.
	Merge(a, &Observation{Source: SourceCSV, At: now, OverwriteLocked: true, Fields: map[string]string{"vendor": "Siemens"}})
	if a.Vendor != "Siemens" || !a.IsLocked("vendor") {
		t.Fatalf("overwrite %+v", a)
	}
	// Empty values change nothing; protocols add up.
	Merge(a, &Observation{Source: SourceIdentify, At: now, Fields: map[string]string{"serial": "", "model": ""}, Protocols: []string{"http"}})
	if len(a.Protocols) != 2 || a.Model != "" {
		t.Fatalf("protocols %+v", a.Protocols)
	}
}

func TestFindAsset(t *testing.T) {
	gw := 7
	a1 := &Asset{ID: 1, IP: "10.0.0.1", MAC: "aa:bb:cc:dd:ee:01", Lifecycle: InService, GatewayID: &gw}
	a2 := &Asset{ID: 2, IP: "10.0.0.2", Serial: "S-2", Vendor: "Siemens", Lifecycle: InService}
	a3 := &Asset{ID: 3, IP: "10.0.0.3", Lifecycle: Decommissioned}
	a4 := &Asset{ID: 4, Name: "Pannello HMI", Lifecycle: InService}
	bgw := 8
	a5 := &Asset{ID: 5, IP: "10.0.0.1", MAC: "aa:bb:cc:dd:ee:05", DeviceKey: "bacnet:5", GatewayID: &bgw, Lifecycle: InService}
	cands := []*Asset{a1, a2, a3, a4, a5}
	cases := []struct {
		o    Observation
		want int64
	}{
		{Observation{GatewayID: &gw, Fields: map[string]string{}}, 1},
		{Observation{Fields: map[string]string{"mac": "AA-BB-CC-DD-EE-01", "ip": "10.9.9.9"}}, 1},
		{Observation{Fields: map[string]string{"serial": "s-2", "vendor": "Siemens AG"}}, 2},
		{Observation{Fields: map[string]string{"ip": "10.0.0.2"}}, 2},
		{Observation{Fields: map[string]string{"ip": "10.0.0.1", "mac": "aa:bb:cc:dd:ee:99"}}, 0}, // another device has the address
		{Observation{Fields: map[string]string{"ip": "10.0.0.3"}}, 0},                             // decommissioned
		{Observation{Source: SourceCSV, Fields: map[string]string{"name": "pannello hmi"}}, 4},
		{Observation{Source: SourceZeek, Fields: map[string]string{"name": "pannello hmi"}}, 0},
		{Observation{Source: SourceCSV, Fields: map[string]string{"ip": "10.0.0.1"}}, 1}, // the router, not the device behind it
		{Observation{GatewayID: &bgw, DeviceKey: "bacnet:5", Fields: map[string]string{"ip": "10.0.0.1"}}, 5},
	}
	for i, c := range cases {
		got := FindAsset(cands, &c.o)
		var id int64
		if got != nil {
			id = got.ID
		}
		if id != c.want {
			t.Errorf("case %d: asset %d, want %d", i, id, c.want)
		}
	}
}

func TestTableImport(t *testing.T) {
	csvData := "\xef\xbb\xbfNome;Produttore;Modello;Firmware;Indirizzo IP;MAC;Ruolo;Criticità;Zona;Porte\n" +
		"PLC Linea 1;Siemens;CPU 1513-1 PN;V2.9.4;192.168.10.11;28:63:36:11:22:33;PLC;alta;Cella 1;102/tcp, 80\n" +
		";;;;;;;;;\n" +
		"Senza nulla;;;;;;;;;\n" +
		";Moxa;;;;;nonsense;;;\n"
	tb, kind, err := ReadTable("assets.csv", []byte(csvData))
	if err != nil || kind != "csv" || len(tb.Rows) != 3 {
		t.Fatalf("table %v %s %+v", err, kind, tb)
	}
	m := SuggestMapping(tb.Headers)
	want := map[string]string{"0": "name", "1": "vendor", "2": "model", "3": "firmware_version", "4": "ip", "5": "mac", "6": "role",
		"7": "criticality", "8": "zone", "9": "ports"}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("column %s mapped to %q, want %q", k, m[k], v)
		}
	}
	rows, errs := MapRows(tb, m, "import:1", time.Now())
	if len(rows) != 2 {
		t.Fatalf("rows %+v", rows)
	}
	r := rows[0]
	if r.Obs.Fields["role"] != "plc" || r.Extra["criticality"] != "alta" || r.Extra["zone"] != "Cella 1" || len(r.Obs.Ports) != 2 {
		t.Fatalf("row %+v", r)
	}
	if len(errs) != 2 {
		t.Fatalf("errors %+v", errs)
	}
	if n, ok := ParseCriticality("alta"); !ok || n != 4 {
		t.Error("criticality")
	}
}

func TestConformance(t *testing.T) {
	z1, z2, z3 := int64(1), int64(2), int64(3)
	flows := []Flow{
		{ID: 1, SrcIP: "a", DstIP: "b", Port: 102, Transport: "tcp", Service: "s7comm", SrcZoneID: &z1, DstZoneID: &z2, Connections: 5},
		{ID: 2, SrcIP: "a", DstIP: "b", Port: 80, Transport: "tcp", Service: "http", SrcZoneID: &z1, DstZoneID: &z2, Connections: 1},
		{ID: 3, SrcIP: "b", DstIP: "a", Port: 102, Transport: "tcp", Service: "s7comm", SrcZoneID: &z2, DstZoneID: &z1, Connections: 1},
		{ID: 4, SrcIP: "a", DstIP: "c", Port: 502, Transport: "tcp", Service: "modbus", SrcZoneID: &z1, DstZoneID: &z3, Connections: 2},
		{ID: 5, SrcIP: "a", DstIP: "d", Port: 502, Transport: "tcp", Service: "modbus", SrcZoneID: &z1, DstZoneID: &z1, Connections: 2},
		{ID: 6, SrcIP: "a", DstIP: "e", Port: 502, Transport: "tcp", Service: "modbus", SrcZoneID: &z1, Connections: 2},
	}
	conduits := []Conduit{{ID: 10, ZoneA: 1, ZoneB: 2, Direction: "a_to_b", Rules: []Rule{{Service: "s7comm", Port: 102, Transport: "tcp"}}}}
	f := Conformance(flows, conduits)
	kinds := map[int64]string{}
	for _, x := range f {
		kinds[x.FlowID] = x.Kind
	}
	if len(f) != 3 || kinds[2] != "protocol_not_allowed" || kinds[3] != "direction" || kinds[4] != "no_conduit" {
		t.Fatalf("findings %+v", f)
	}
	// An open conduit allows everything in its direction.
	f = Conformance(flows, []Conduit{{ID: 11, ZoneA: 2, ZoneB: 1, Direction: "both"}, {ID: 12, ZoneA: 1, ZoneB: 3, Direction: "both",
		Rules: []Rule{{Service: "modbus"}}}})
	if len(f) != 0 {
		t.Fatalf("open conduits %+v", f)
	}
}

func TestExposure(t *testing.T) {
	z := int64(1)
	e := &ExposureEnv{SLT: map[int64]int{1: 3}, Reach: map[int64]float64{1: ReachViolation}}
	cvss := 9.8
	got := e.Score(&cvss, true, 5, &z)
	if got != 100 {
		t.Errorf("capped exposure %v", got)
	}
	low := 4.0
	if s := e.Score(&low, false, 1, nil); s != 20 {
		t.Errorf("4.0 × 10 × 0.5 = %v", s)
	}
	iso := &ExposureEnv{SLT: map[int64]int{1: 1}, Reach: map[int64]float64{1: ReachIsolated}}
	mid := 7.5
	if s := iso.Score(&mid, false, 3, &z); s != 7.5*10*0.75*0.95*0.7 && s != 37.4 {
		t.Errorf("isolated %v", s)
	}
	if s := e.Score(nil, false, 3, nil); s != 37.5 {
		t.Errorf("no CVSS counts as 5: %v", s)
	}
}

//nolint:gocyclo // one scenario, step by step
func TestNormalize(t *testing.T) {
	if NormalizeMAC("0080.F430.3030") != "00:80:f4:30:30:30" || NormalizeMAC("nope") != "" {
		t.Error("MAC")
	}
	if NormalizeRole("Pannello operatore") != "hmi" || NormalizeRole("PLC") != "plc" || NormalizeRole("???") != "" {
		t.Error("role")
	}
	if normVendor("Allen-Bradley") != "rockwell" || normVendor("Siemens AG") != "siemens" || normVendor("Schneider Electric SE") != "schneider" {
		t.Error("vendor")
	}
	if !orderPattern("6ES7513-1AL0*-0AB0", "6ES7 513-1AL02-0AB0") || orderPattern("6ES7513-1AL0*-0AB0", "6ES7 518-4AP00-0AB0") {
		t.Error("order pattern")
	}
	if ps := ParsePorts("502, 102/tcp, 47808/udp, 161/udp (snmp), x"); len(ps) != 4 || ps[2].Service != "bacnet" || ps[3].Service != "snmp" {
		t.Errorf("ports %+v", ps)
	}
	if c := ParseCPE("cpe:2.3:h:siemens:s7-1500:-:*:*:*:*:*:*:*"); c == nil || c.Vendor != "siemens" || c.Product != "s7-1500" {
		t.Errorf("cpe %+v", c)
	}
	if h, p := GatewayEndpoint("OPC_UA", map[string]interface{}{"endpoint": "opc.tcp://user@10.1.2.3:4841/srv"}); h != "10.1.2.3" || p != 4841 {
		t.Errorf("opc ua endpoint %s %d", h, p)
	}
	if h, p := GatewayEndpoint("MODBUS_TCP", map[string]interface{}{"ip_address": "10.0.0.9", "port": float64(1502)}); h != "10.0.0.9" || p != 1502 {
		t.Errorf("modbus endpoint %s %d", h, p)
	}
	if h, _ := GatewayEndpoint("MODBUS_TCP", map[string]interface{}{"transport": "rtu", "device": "/dev/ttyUSB0"}); h != "" {
		t.Error("RTU has no address")
	}
	if snmpVendor(".1.3.6.1.4.1.4329.6.1.2") != "Siemens" {
		t.Error("snmp vendor")
	}
}
