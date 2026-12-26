package engineering

import (
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	hs "github.com/ralph/industrial-edge-middleware/internal/engineering/haystack"
	"github.com/ralph/industrial-edge-middleware/internal/equipment"
)

// haystack_roles.json has the markers of every template and of every role,
// so an export never leaves a unit or a point without its meaning; and a
// role read back within its template is the same role.
func TestEveryTemplateAndRoleHasMarkers(t *testing.T) {
	m := NewMapping(nil)
	for i := range equipment.Templates {
		tpl := &equipment.Templates[i]
		if ms := m.Entries["equip:"+tpl.ID]; len(ms) == 0 || !ValidMarkers(ms) {
			t.Errorf("template %s: markers %v", tpl.ID, ms)
		}
		for j := range tpl.Roles {
			if ms := m.RoleMarkers(tpl.ID, tpl.Roles[j].ID); len(ms) == 0 || !ValidMarkers(ms) {
				t.Errorf("role %s.%s: markers %v", tpl.ID, tpl.Roles[j].ID, ms)
			}
		}
	}
	bay, ok := equipment.Find("serviced_bay")
	if !ok {
		t.Fatal("no serviced_bay")
	}
	for i := range bay.Roles {
		set := map[string]bool{}
		for _, x := range m.PointMarkers(bay.ID, bay.Roles[i].ID, bay.Roles[i].Command, nil) {
			set[x] = true
		}
		if got := m.RoleFor(bay.ID, set); got != bay.Roles[i].ID {
			t.Errorf("role %s read back as %q", bay.Roles[i].ID, got)
		}
	}
}

func TestExpand(t *testing.T) {
	vars := map[string]string{"name": "AHU01", "device": "1001", "offset": "40", "n": "7", "empty": ""}
	for pattern, want := range map[string]string{
		"{name}_TSu":              "AHU01_TSu",
		"{device}/AI:{offset+1}":  "1001/AI:41",
		"{device}/AV:{offset-40}": "1001/AV:0",
		"AHU{n:03}":               "AHU007",
		"{n+100:04}":              "0107",
		"{{literal}} {NAME}":      "{literal} AHU01",
		"plain":                   "plain",
	} {
		got, err := Expand(pattern, vars)
		if err != nil || got != want {
			t.Errorf("%q = %q, %v; want %q", pattern, got, err, want)
		}
	}
	for pattern, code := range map[string]string{
		"{missing}":    "unknown_placeholder",
		"{name+1}":     "not_a_number",
		"{n:x}":        "bad_placeholder",
		"{device":      "bad_placeholder",
		"{offset+abc}": "bad_placeholder",
	} {
		_, err := Expand(pattern, vars)
		if e, ok := err.(*ExpandError); !ok || e.Code != code {
			t.Errorf("%q: %v, want %s", pattern, err, code)
		}
	}
	if got := Placeholders("{device}/AI:{offset+1} {n:03} {{x}}"); strings.Join(got, ",") != "device,offset,n" {
		t.Errorf("placeholders %v", got)
	}
}

func TestRange(t *testing.T) {
	r := Range{From: 1, To: 3, Name: "AHU{n:02}", Vars: map[string]string{"Device": "{n+1000}"}, Gateway: "BMS"}
	in, probs := r.Instances()
	if len(probs) > 0 || len(in) != 3 || in[2].Name != "AHU03" || in[2].Vars["device"] != "1003" || in[0].Gateway != "BMS" {
		t.Fatalf("%+v %v", in, probs)
	}
	if _, probs = (&Range{From: 1, To: 100000, Name: "x"}).Instances(); len(probs) == 0 {
		t.Error("a range past the limit accepted")
	}
}

func TestParseInstances(t *testing.T) {
	csv := "Titolo progetto\n\nNome;Gateway;Area;Device;Offset\nAHU01;BMS;Piano 1;1001;0\n;;;;\nAHU02;BMS;;1002;20\n"
	// The first non-blank row is the header: a title row is not skipped
	// here, so it must name the columns.
	in, probs := ParseInstances([]byte(csv[len("Titolo progetto\n\n"):]))
	if len(probs) > 0 || len(in) != 2 {
		t.Fatalf("%v %v", in, probs)
	}
	if in[1].Name != "AHU02" || in[1].Vars["offset"] != "20" || in[0].Area != "Piano 1" || in[1].Line != 4 {
		t.Errorf("%+v", in)
	}
	if _, probs = ParseInstances([]byte("device,offset\n1,2\n")); len(probs) == 0 || probs[0].Code != "missing_column" {
		t.Errorf("no name column: %v", probs)
	}
}

func testSnapshot() *Snapshot {
	return &Snapshot{
		Gateways: map[int]*Gateway{
			1: {ID: 1, Name: "BMS", AreaID: 10, SiteID: 100, SiteName: "HQ", Driver: "BACNET_IP", DefaultDevice: bacnet.NoDevice},
			2: {ID: 2, Name: "PLC", AreaID: 10, SiteID: 100, SiteName: "HQ", Driver: "MODBUS_TCP", DefaultDevice: bacnet.NoDevice},
		},
		Areas:    map[int]*Area{10: {ID: 10, Name: "Piano 1", SiteID: 100, SiteName: "HQ"}},
		Tags:     map[int]map[string]*ExistingTag{1: {}, 2: {}},
		Machines: map[string]*ExistingMachine{},
	}
}

func ahuTemplate() *Template {
	th := 35.0
	t := &Template{Key: "ahu-px", Name: "UTA PX", Equipment: "ahu", Protocol: "BACNET_IP", Points: []Point{
		{Role: "supply_temp", Name: "{name}_TSu", Address: "{device}/AI:{offset+1}", DataType: "REAL", Unit: "°C",
			Alarms: []Alarm{{Type: "high", Threshold: &th}}},
		{Role: "supply_fan", Name: "{name}_FanSu", Address: "{device}/BI:{offset+1}", DataType: "BOOL",
			States: map[string]string{"0": "Off", "1": "On"}},
		{Role: "supply_temp_sp", Name: "{name}_TSuSp", Address: "{device}/analog-value:{offset+1}", DataType: "REAL", Writable: true},
		{Role: "humidifier", Name: "{name}_Hum", Address: "{device}/BO:{hum}", DataType: "BOOL", Optional: true},
	}}
	t.Normalize()
	return t
}

// simulate applies a plan to a snapshot the way Apply writes the database:
// enough to check that a second plan of the same input changes nothing.
func simulate(p *Plan, snap *Snapshot) {
	d := p.desired
	ids := make([]int, len(d.Machines))
	for i := range d.Machines {
		m := &d.Machines[i]
		key := strings.ToLower(m.Name)
		em := snap.Machines[key]
		if em == nil {
			em = &ExistingMachine{ID: 1000 + i}
			snap.Machines[key] = em
		}
		em.Name, em.Type, em.Template, em.HasMeta = m.Name, m.Type, m.Template, true
		if m.AreaID != 0 {
			em.AreaID = m.AreaID
		}
		if m.Haystack != nil {
			em.Haystack = m.Haystack
		}
		ids[i] = em.ID
	}
	for i := range d.Points {
		dp := &d.Points[i]
		if p.Points[i].Action != ActCreate && p.Points[i].Action != ActUpdate {
			continue
		}
		gw := snap.Gateways[dp.GatewayID]
		key := gw.Key(dp.Row.Address, jsonPathOf(&dp.Row))
		et := snap.Tags[dp.GatewayID][key]
		if et == nil {
			et = &ExistingTag{ID: 5000 + i, GatewayID: dp.GatewayID}
			et.Tag.Address = gw.Canonical(dp.Row.Address)
			snap.Tags[dp.GatewayID][key] = et
		}
		r := &dp.Row
		et.Tag.Alias, et.Tag.DataType = r.Alias, r.DataType
		if r.Historize != nil {
			et.Tag.Historize = *r.Historize
		}
		if r.Unit != nil {
			et.Tag.Unit = *r.Unit
		}
		if r.Deadband != nil {
			et.Tag.Deadband = *r.Deadband
		}
		if r.Scaling != nil {
			et.Tag.Scaling = *r.Scaling
		}
		if dp.States != nil {
			et.Labels = dp.States
		}
		et.Writable, et.HasMeta = dp.Writable, true
		if dp.Role != "" {
			et.Role = dp.Role
		}
		if dp.Haystack != nil {
			et.Haystack = dp.Haystack
		}
		if dp.Machine >= 0 && !containsInt(et.Machines, ids[dp.Machine]) {
			et.Machines = append(et.Machines, ids[dp.Machine])
		}
		for _, a := range dp.Alarms {
			et.Alarms = append(et.Alarms, ExistingAlarm{Type: a.Type, Threshold: a.Threshold, Severity: a.Severity, DelayS: a.DelayS})
		}
	}
}

func TestTemplatePlanIsIdempotent(t *testing.T) {
	tpl := ahuTemplate()
	if probs := tpl.Validate(); len(probs) > 0 {
		t.Fatal(probs)
	}
	snap := testSnapshot()
	in := []Instance{
		{Line: 2, N: 1, Name: "AHU01", Gateway: "BMS", Vars: map[string]string{"device": "1001", "offset": "0", "hum": "5"}},
		{Line: 3, N: 2, Name: "AHU02", Gateway: "1", Area: "Piano 1", Vars: map[string]string{"device": "1002", "offset": "10", "hum": ""}},
	}
	p := MakePlan(Build(tpl, in, snap, Defaults{}), snap)
	if p.Blocking() {
		t.Fatalf("blocking: %+v %+v", p.Problems, p.Points)
	}
	// AHU02 has no humidifier: its optional point is left out.
	if s := p.Summary; s.MachinesCreate != 2 || s.Create != 7 || s.Alarms != 2 || len(s.Gateways) != 1 {
		t.Fatalf("summary %+v", s)
	}
	if got := p.Points[2].Address; got != "1001/AV:1" {
		t.Errorf("address not canonical: %q", got)
	}
	simulate(p, snap)
	again := MakePlan(Build(tpl, in, snap, Defaults{}), snap)
	if s := again.Summary; s.Create+s.Update+s.MachinesCreate+s.MachinesUpdate+s.Alarms != 0 || s.Unchanged != 7 {
		t.Fatalf("re-apply is not idempotent: %+v\n%+v", s, again.Points)
	}
	// A renamed name pattern updates the same tags instead of duplicating them.
	tpl.Points[0].Name = "{name}.SupplyTemp"
	renamed := MakePlan(Build(tpl, in, snap, Defaults{}), snap)
	if s := renamed.Summary; s.Create != 0 || s.Update != 2 {
		t.Fatalf("rename: %+v", s)
	}
	if pp := renamed.Points[0]; pp.OldAlias != "AHU01_TSu" || pp.Alias != "AHU01.SupplyTemp" {
		t.Errorf("rename row %+v", pp)
	}
}

func TestTemplatePlanProblems(t *testing.T) {
	tpl := ahuTemplate()
	snap := testSnapshot()
	in := []Instance{
		{Line: 2, N: 1, Name: "AHU01", Gateway: "PLC", Vars: map[string]string{"offset": "0"}},
		{Line: 3, N: 2, Name: "AHU02", Gateway: "nope", Vars: map[string]string{"device": "1001", "offset": "x"}},
		{Line: 4, N: 3, Name: "ahu01", Gateway: "BMS", Vars: map[string]string{"device": "1001", "offset": "0"}},
	}
	p := MakePlan(Build(tpl, in, snap, Defaults{}), snap)
	if !p.Blocking() {
		t.Fatal("not blocking")
	}
	codes := map[string]bool{}
	for _, m := range p.Machines {
		for _, pr := range m.Problems {
			codes[pr.Code] = true
		}
	}
	for _, pt := range p.Points {
		for _, pr := range pt.Problems {
			codes[pr.Code] = true
		}
	}
	for _, c := range []string{"protocol_mismatch", "unknown_gateway", "not_a_number", "duplicate_machine", "missing_value"} {
		if !codes[c] {
			t.Errorf("no %s among %v", c, codes)
		}
	}
}

const edeMain = "# Proposal_Engineering-Data-Exchange - B.I.G.-EU\r\n" +
	"PROJECT_NAME;Ospedale\r\n" +
	"VERSION_OF_LAYOUT;2.3\r\n" +
	"# keyname;device obj.-instance;object-name;object-type;object-instance;description;present-value-default;" +
	"min-present-value;max-present-value;settable;supports COV;hi-limit;low-limit;state-text-reference;unit-code;vendor-specific-address\r\n" +
	"DEV;1001;AHU01;8;1001;Controller;;;;N;N;;;;;\r\n" +
	"TSu;1001;AHU01'TSu;0;1;Supply air temp;;0;50;N;Y;35,5;5;;62;\r\n" +
	"FanSu;1001;AHU01'FanSu;3;1;Supply fan;;;;N;Y;;;1;;\r\n" +
	"OpMod;1001;AHU01'OpMod;19;2;Mode;;;;Y;N;;;2;;\r\n" +
	"NC;1001;NotifClass;15;1;;;;;N;N;;;;;\r\n"

const (
	edeStates = "#State-Text-Reference;Text 1;Text 2;Text 3\n1;Off;On\n2;Auto;Comfort;Eco\n"
	edeUnits  = "#Unit-Code;Unit-Text\n62;degC\n"
)

func TestEDEFiles(t *testing.T) {
	e, probs := ParseEDE([]byte(edeMain), []byte(edeStates), []byte(edeUnits))
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	if e.Project != "Ospedale" || len(e.Objects) != 5 {
		t.Fatalf("%+v", e)
	}
	tsu := &e.Objects[1]
	if *tsu.HiLimit != 35.5 || e.Unit(tsu) != "degC" || !tsu.COV {
		t.Errorf("TSu %+v unit %q", tsu, e.Unit(tsu))
	}
	if l := e.Labels(&e.Objects[2]); l["0"] != "Off" || l["1"] != "On" {
		t.Errorf("binary labels %v", l)
	}
	if l := e.Labels(&e.Objects[3]); l["1"] != "Auto" || l["3"] != "Eco" || !e.Objects[3].Settable {
		t.Errorf("multi-state labels %v", l)
	}
	// Without a units file, the BACnet unit's symbol.
	e2, _ := ParseEDE([]byte(edeMain), nil, nil)
	if u := e2.Unit(&e2.Objects[1]); u != "°C" {
		t.Errorf("unit %q", u)
	}
}

func TestEDECommasAndLatin1(t *testing.T) {
	// Commas, no header line (the standard order), Windows-1252.
	comma := "AHU02'TSu,2002,AHU02 TSu,AI,7,Temp \xb0,,,,N,N,,,,62,\n"
	e, probs := ParseEDE([]byte(comma), nil, nil)
	if len(probs) > 0 || len(e.Objects) != 1 {
		t.Fatalf("comma EDE %+v %v", e, probs)
	}
	if o := e.Objects[0]; o.Device != 2002 || o.Instance != 7 || o.Description != "Temp °" {
		t.Errorf("%+v", o)
	}
	// A bad row is reported, not imported.
	_, probs = ParseEDE([]byte("x;abc;Name;0;1\n"), nil, nil)
	if len(probs) == 0 || probs[0].Code != "bad_instance" {
		t.Errorf("bad device: %v", probs)
	}
}

func TestEDEDesired(t *testing.T) {
	e, _ := ParseEDE([]byte(edeMain), []byte(edeStates), []byte(edeUnits))
	d, skipped := e.Desired(&EDEOptions{GatewayID: 1, Machines: true, Recognize: true, Alarms: true})
	if skipped != 2 || len(d.Points) != 3 || len(d.Machines) != 1 || d.Machines[0].Name != "AHU01" {
		t.Fatalf("skipped %d %+v", skipped, d)
	}
	if d.Machines[0].Type != "ahu" || d.Points[0].Role != "supply_temp" {
		t.Errorf("recognition: %q %q", d.Machines[0].Type, d.Points[0].Role)
	}
	if d.Points[0].Row.Address != "1001/AI:1" || len(d.Points[0].Alarms) != 2 || d.Points[2].Row.DataType != "DINT" {
		t.Errorf("points %+v", d.Points)
	}
	p := MakePlan(d, testSnapshot())
	if p.Blocking() || p.Summary.Create != 3 || p.Summary.Alarms != 2 {
		t.Errorf("plan %+v", p.Summary)
	}
}

func testInventory() *Inventory {
	return &Inventory{
		Sites:    []HSite{{ID: 1, Name: "HQ"}},
		Machines: []HMachine{{ID: 7, Name: "AHU01", SiteID: 1, Type: "ahu", Template: "ahu-px", Haystack: []string{"rooftop"}}},
		Points: []HPoint{
			{TagID: 11, Alias: "AHU01_TSu", Code: "1001/AI:1", DataType: "REAL", Unit: "°C", Historize: true, GatewayID: 1,
				Gateway: "BMS", Driver: "BACNET_IP", SiteID: 1, MachineID: 7, MachineType: "ahu", Role: "supply_temp"},
			{TagID: 12, Alias: "AHU01_Mode", Code: "1001/MSV:2", DataType: "DINT", Labels: map[string]string{"1": "Auto", "2": "Eco"},
				GatewayID: 1, Gateway: "BMS", Driver: "BACNET_IP", SiteID: 1, MachineID: 7, MachineType: "ahu", Writable: true, Haystack: []string{"-sensor"}},
		},
	}
}

func TestHaystackExportRows(t *testing.T) {
	rows := testInventory().Rows(NewMapping(nil))
	tsu := rows[2]
	for _, mk := range []string{"point", "discharge", "air", "temp", "sensor", "his"} {
		if !tsu.Has(mk) {
			t.Errorf("supply temp lacks %s: %v", mk, tsu)
		}
	}
	if tsu.Str("bacnetCur") != "AI1" || (tsu["equipRef"] != hs.Ref{ID: "e.7", Dis: "AHU01"}) {
		t.Errorf("refs %v", tsu)
	}
	if !rows[1].Has("ahu") || !rows[1].Has("rooftop") || !rows[1].Has("equip") {
		t.Errorf("equip %v", rows[1])
	}
	if mode := rows[3]; mode.Has("sensor") || !mode.Has("cmd") || !mode.Has("writable") {
		t.Errorf("own removal and kind: %v", mode)
	}
	// An organization's override changes the markers.
	over := NewMapping(map[string][]string{"supply_temp": {"supply", "air", "temp", "sensor"}})
	if r := testInventory().Rows(over)[2]; !r.Has("supply") || r.Has("discharge") {
		t.Errorf("override not applied: %v", r)
	}
}

// Export as Zinc, read it back as a desired state on the gateway.
func TestHaystackImportOfAnExport(t *testing.T) {
	m := NewMapping(nil)
	z, err := hs.WriteZinc(hs.NewGrid(hs.Dict{"ver": "3.0"}, testInventory().Rows(m)))
	if err != nil {
		t.Fatal(err)
	}
	g, err := hs.ParseZinc(z)
	if err != nil {
		t.Fatalf("%v\n%s", err, z)
	}
	snap := testSnapshot()
	d := HaystackDesired(g, m, snap.Gateways[1], &HaystackOptions{GatewayID: 1})
	if len(d.Machines) != 1 || d.Machines[0].Type != "ahu" || len(d.Points) != 2 {
		t.Fatalf("%+v", d)
	}
	p0, p1 := d.Points[0], d.Points[1]
	if p0.Row.Address != "1001/AI:1" || p0.Role != "supply_temp" || p0.Machine != 0 || *p0.Row.Unit != "°C" || !*p0.Row.Historize {
		t.Errorf("point 0 %+v", p0)
	}
	if p1.Row.DataType != "DINT" || p1.States["2"] != "Eco" || !p1.Writable {
		t.Errorf("point 1 %+v", p1)
	}
	// The mode point's "-sensor" removed nothing (a writable point is cmd):
	// it has no markers of its own to bring back.
	if strings.Join(d.Machines[0].Haystack, ",") != "rooftop" || len(p1.Haystack) != 0 {
		t.Errorf("own markers: %v %v", d.Machines[0].Haystack, p1.Haystack)
	}
	if plan := MakePlan(d, snap); plan.Blocking() || plan.Summary.Create != 2 || plan.Summary.MachinesCreate != 1 {
		t.Errorf("plan %+v %+v", plan.Summary, plan.Points)
	}
}

// A foreign point without oeRole gets its role from its markers.
func TestHaystackImportOfAForeignGrid(t *testing.T) {
	foreign := "ver:\"3.0\"\nid,dis,point,return,air,temp,sensor,equipRef,bacnetCur,bacnetDevice\n" +
		"@x,\"RAT\",M,M,M,M,M,,\"AI9\",2001\n" +
		"@y,\"No address\",M,,,,M,@nope,,\n"
	g, err := hs.ParseZinc(foreign)
	if err != nil {
		t.Fatal(err)
	}
	snap := testSnapshot()
	d := HaystackDesired(g, NewMapping(nil), snap.Gateways[1], &HaystackOptions{GatewayID: 1})
	if len(d.Points) != 2 || d.Points[0].Role != "return_temp" || d.Points[0].Row.Address != "2001/AI:9" {
		t.Fatalf("foreign %+v", d.Points)
	}
	codes := map[string]bool{}
	for _, pr := range d.Points[1].Problems {
		codes[pr.Code] = true
	}
	if !codes["no_address"] || !codes["unknown_equip"] {
		t.Errorf("problems %v", d.Points[1].Problems)
	}
}

func TestTemplateValidateAndDraft(t *testing.T) {
	bad := Template{Key: "Bad Key", Points: []Point{{Role: "x", Name: "{n", Address: "", DataType: "FLOAT",
		Alarms: []Alarm{{Type: "high"}}}}}
	bad.Normalize()
	codes := map[string]bool{}
	for _, p := range bad.Validate() {
		codes[p.Code] = true
	}
	for _, c := range []string{"bad_key", "required", "bad_type", "bad_placeholder", "threshold_required"} {
		if !codes[c] {
			t.Errorf("no %s in %v", c, codes)
		}
	}
	draft, ok := FromEquipment("ahu", "BACNET_IP")
	if !ok || len(draft.Points) < 10 {
		t.Fatal("no AHU draft")
	}
	draft.Normalize()
	if probs := draft.Validate(); len(probs) > 0 {
		t.Errorf("the draft is not valid: %v", probs)
	}
	if v := draft.Variables(); strings.Join(v, ",") != "device,base" {
		t.Errorf("draft variables %v", v)
	}
	var sp *Point
	for i := range draft.Points {
		if draft.Points[i].Role == "supply_temp_sp" {
			sp = &draft.Points[i]
		}
	}
	if sp == nil || !sp.Writable || !strings.Contains(sp.Address, "/AV:") {
		t.Errorf("setpoint %+v", sp)
	}
}
