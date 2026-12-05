package equipment

import (
	"encoding/json"
	"testing"
)

func roles(m *Match) map[string]string {
	out := map[string]string{}
	for _, a := range m.Assigned {
		out[a.Role] = a.TagName
	}
	return out
}

// A Desigo AHU as the BACnet import names its tags.
var desigoAHU = []Candidate{
	{ID: 1, Name: "AHU01'TSu", Unit: "°C", DataType: "REAL"},
	{ID: 2, Name: "AHU01'TSuSp", Unit: "°C", DataType: "REAL"},
	{ID: 3, Name: "AHU01'TRa", Unit: "°C", DataType: "REAL"},
	{ID: 4, Name: "AHU01'TOa", Unit: "°C", DataType: "REAL"},
	{ID: 5, Name: "AHU01'HuSu", Unit: "%RH", DataType: "REAL"},
	{ID: 6, Name: "AHU01'FanSu'Fb", DataType: "BOOL"},
	{ID: 7, Name: "AHU01'FanSu'Cmd", DataType: "BOOL"},
	{ID: 8, Name: "AHU01'FanRa'Fb", DataType: "BOOL"},
	{ID: 9, Name: "AHU01'Flt", DataType: "BOOL"},
	{ID: 10, Name: "AHU01'VlvHcl", Unit: "%", DataType: "REAL"},
	{ID: 11, Name: "AHU01'VlvCcl", Unit: "%", DataType: "REAL"},
	{ID: 12, Name: "AHU01'DmpOa", Unit: "%", DataType: "REAL"},
	{ID: 13, Name: "AHU01'OpMod", DataType: "DINT", HasLabels: true},
	{ID: 14, Name: "AHU01'HRec", DataType: "BOOL"},
	{ID: 15, Name: "AHU01'Alm", DataType: "BOOL"},
}

func TestDesigoAHU(t *testing.T) {
	best := Best(desigoAHU)
	if best[0].Template != "ahu" {
		t.Fatalf("best %s (%d), then %s (%d)", best[0].Template, best[0].Score, best[1].Template, best[1].Score)
	}
	got := roles(&best[0])
	want := map[string]string{
		"supply_temp": "AHU01'TSu", "supply_temp_sp": "AHU01'TSuSp", "return_temp": "AHU01'TRa",
		"outdoor_temp": "AHU01'TOa", "supply_hum": "AHU01'HuSu", "supply_fan": "AHU01'FanSu'Fb",
		"return_fan": "AHU01'FanRa'Fb", "filter": "AHU01'Flt", "heating_valve": "AHU01'VlvHcl",
		"cooling_valve": "AHU01'VlvCcl", "outdoor_damper": "AHU01'DmpOa", "mode": "AHU01'OpMod",
		"heat_recovery": "AHU01'HRec", "fault": "AHU01'Alm",
	}
	for role, name := range want {
		if got[role] != name {
			t.Errorf("%s: %q, want %q", role, got[role], name)
		}
	}
	// The fan command is not taken for the fan's state.
	if len(best[0].Unused) != 1 || best[0].Unused[0] != 7 {
		t.Errorf("unused %v, want the fan command (7)", best[0].Unused)
	}
}

// Italian names, as many Italian sites write them.
func TestItalianAHU(t *testing.T) {
	m := MatchTemplate(&Templates[0], []Candidate{
		{ID: 1, Name: "UTA2 Temperatura mandata", Unit: "°C", DataType: "REAL"},
		{ID: 2, Name: "UTA2 Temperatura ripresa", Unit: "°C", DataType: "REAL"},
		{ID: 3, Name: "UTA2 Ventilatore mandata marcia", DataType: "BOOL"},
		{ID: 4, Name: "UTA2 Filtro sporco", DataType: "BOOL"},
		{ID: 5, Name: "UTA2 Valvola batteria calda", Unit: "%", DataType: "REAL"},
	})
	got := roles(&m)
	for role, name := range map[string]string{
		"supply_temp": "UTA2 Temperatura mandata", "return_temp": "UTA2 Temperatura ripresa",
		"supply_fan": "UTA2 Ventilatore mandata marcia", "filter": "UTA2 Filtro sporco",
		"heating_valve": "UTA2 Valvola batteria calda",
	} {
		if got[role] != name {
			t.Errorf("%s: %q, want %q", role, got[role], name)
		}
	}
}

func TestChillerAndPanel(t *testing.T) {
	chiller := []Candidate{
		{ID: 1, Name: "CH1 Run", DataType: "BOOL"},
		{ID: 2, Name: "CH1 CHWS Temp", Unit: "°C", DataType: "REAL"},
		{ID: 3, Name: "CH1 CHWR Temp", Unit: "°C", DataType: "REAL"},
		{ID: 4, Name: "CH1 Load", Unit: "%", DataType: "REAL"},
		{ID: 5, Name: "CH1 Alarm", DataType: "BOOL"},
	}
	if b := Best(chiller); b[0].Template != "chiller" || roles(&b[0])["chw_return_temp"] != "CH1 CHWR Temp" {
		t.Errorf("chiller read as %s: %v", b[0].Template, roles(&b[0]))
	}
	meter := []Candidate{
		{ID: 1, Name: "QE1 U L1-N", Unit: "V", DataType: "REAL"},
		{ID: 2, Name: "QE1 I L1", Unit: "A", DataType: "REAL"},
		{ID: 3, Name: "QE1 P", Unit: "kW", DataType: "REAL"},
		{ID: 4, Name: "QE1 E", Unit: "kWh", DataType: "REAL"},
	}
	b := Best(meter)
	if b[0].Template != "panel" {
		t.Fatalf("meter read as %s", b[0].Template)
	}
	if r := roles(&b[0]); r["power"] != "QE1 P" || r["energy"] != "QE1 E" || r["voltage"] != "QE1 U L1-N" {
		t.Errorf("meter roles %v", r)
	}
}

// The fire zone template has nothing to command.
func TestFireZoneIsReadOnly(t *testing.T) {
	ft, ok := Find("fire_zone")
	if !ok {
		t.Fatal("no fire_zone")
	}
	for _, r := range ft.Roles {
		if r.Command || r.Widget == "button" || r.Widget == "setpoint" {
			t.Errorf("fire role %s is commandable", r.ID)
		}
	}
}

func TestLayout(t *testing.T) {
	ahuT, _ := Find("ahu")
	m := MatchTemplate(&ahuT, desigoAHU)
	bound := map[string]Bound{}
	for _, a := range m.Assigned {
		unit := ""
		for _, c := range desigoAHU {
			if c.ID == a.TagID {
				unit = c.Unit
			}
		}
		bound[a.Role] = Bound{TagID: a.TagID, Unit: unit}
	}
	ws := Layout(&ahuT, bound, "UTA 01 — Terminal A")
	byID := map[string]Widget{}
	for _, w := range ws {
		byID[w.ID] = w
	}
	if byID["ahu-static-0"].Label != "UTA 01 — Terminal A" {
		t.Errorf("title %+v", byID["ahu-static-0"])
	}
	if f := byID["ahu-static-1"].Config["tagFlow"]; f != 6 {
		t.Errorf("supply duct flow tag %v, want the supply fan (6)", f)
	}
	st := byID["ahu-supply_temp"]
	if st.Type != "value" || st.TagID == nil || *st.TagID != 1 || st.Config["unit"] != "°C" {
		t.Errorf("supply temp widget %+v", st)
	}
	if byID["ahu-cooling_valve"].Config["coilType"] != "cooling" {
		t.Error("cooling coil")
	}
	// Roles without a tag are left out.
	if _, ok := byID["ahu-return_hum"]; ok {
		t.Error("a widget for a role with no tag")
	}
	if _, err := json.Marshal(ws); err != nil {
		t.Fatal(err)
	}
}
