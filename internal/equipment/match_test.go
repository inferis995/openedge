package equipment

import (
	"encoding/json"
	"reflect"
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
	ws := Layout(&ahuT, bound, "UTA 01 — Edificio A")
	byID := map[string]Widget{}
	for _, w := range ws {
		byID[w.ID] = w
	}
	if byID["ahu-static-0"].Label != "UTA 01 — Edificio A" {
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

// The bay with its services, the lighting circuit and the conveyor are read
// from the names any building gives them, and belong to the buildings pack.
func TestBayLightingConveyor(t *testing.T) {
	for _, c := range []struct {
		name, template string
		cands          []Candidate
		want           map[string]string
	}{
		{"an Italian loading bay", "serviced_bay", []Candidate{
			{ID: 1, Name: "Baia 3 Climatizzazione comando", DataType: "BOOL"},
			{ID: 2, Name: "Baia 3 Climatizzazione marcia", DataType: "BOOL"},
			{ID: 3, Name: "Baia 3 Clima potenza", Unit: "kW", DataType: "REAL"},
			{ID: 4, Name: "Baia 3 Aria compressa in marcia", DataType: "BOOL"},
			{ID: 5, Name: "Baia 3 Aria compressa potenza", Unit: "kW", DataType: "REAL"},
			{ID: 6, Name: "Baia 3 Presa corrente stato", DataType: "BOOL"},
			{ID: 7, Name: "Baia 3 Alimentazione potenza", Unit: "kW", DataType: "REAL"},
			{ID: 8, Name: "Baia 3 Disponibile", DataType: "BOOL"},
		}, map[string]string{
			"hvac_cmd": "Baia 3 Climatizzazione comando", "hvac_run": "Baia 3 Climatizzazione marcia", "hvac_power": "Baia 3 Clima potenza",
			"air_run": "Baia 3 Aria compressa in marcia", "air_power": "Baia 3 Aria compressa potenza",
			"elec_run": "Baia 3 Presa corrente stato", "elec_power": "Baia 3 Alimentazione potenza", "available": "Baia 3 Disponibile",
		}},
		{"an English lab", "serviced_bay", []Candidate{
			{ID: 1, Name: "LAB2_HVAC_Cmd", DataType: "BOOL"},
			{ID: 2, Name: "LAB2_HVAC_Run", DataType: "BOOL"},
			{ID: 3, Name: "LAB2_AIR_Run", DataType: "BOOL"},
			{ID: 4, Name: "LAB2_AIR_kW", Unit: "kW", DataType: "REAL"},
			{ID: 5, Name: "LAB2_Power_Supply_On", DataType: "BOOL"},
			{ID: 6, Name: "LAB2_Power_Supply_kW", Unit: "kW", DataType: "REAL"},
			{ID: 7, Name: "LAB2_Ready", DataType: "BOOL"},
		}, map[string]string{
			"hvac_cmd": "LAB2_HVAC_Cmd", "hvac_run": "LAB2_HVAC_Run", "air_run": "LAB2_AIR_Run", "air_power": "LAB2_AIR_kW",
			"elec_run": "LAB2_Power_Supply_On", "elec_power": "LAB2_Power_Supply_kW", "available": "LAB2_Ready",
		}},
		{"a car park's lights", "lighting_circuit", []Candidate{
			{ID: 1, Name: "Parcheggio Luci stato", DataType: "DINT", HasLabels: true},
			{ID: 2, Name: "Parcheggio Luminosità", Unit: "%", DataType: "REAL"},
			{ID: 3, Name: "Parcheggio Lampade guaste", DataType: "INT"},
		}, map[string]string{"state": "Parcheggio Luci stato", "step": "Parcheggio Luminosità", "lamps_failed": "Parcheggio Lampade guaste"}},
		{"an English lighting circuit", "lighting_circuit", []Candidate{
			{ID: 1, Name: "Hall Lighting Status", DataType: "BOOL"},
			{ID: 2, Name: "Hall Dimming step", DataType: "INT"},
			{ID: 3, Name: "Hall Failed lamps", DataType: "INT"},
		}, map[string]string{"state": "Hall Lighting Status", "step": "Hall Dimming step", "lamps_failed": "Hall Failed lamps"}},
		{"a parcel belt", "conveyor_line", []Candidate{
			{ID: 1, Name: "Nastro 4 stato", DataType: "DINT", HasLabels: true},
			{ID: 2, Name: "Nastro 4 colli/h", DataType: "REAL"},
			{ID: 3, Name: "Nastro 4 inceppamento", DataType: "BOOL"},
		}, map[string]string{"state": "Nastro 4 stato", "rate": "Nastro 4 colli/h", "jam": "Nastro 4 inceppamento"}},
		{"an English conveyor", "conveyor_line", []Candidate{
			{ID: 1, Name: "Conveyor2.State", DataType: "INT"},
			{ID: 2, Name: "Conveyor2.Throughput", DataType: "REAL"},
			{ID: 3, Name: "Conveyor2.Jam", DataType: "BOOL"},
		}, map[string]string{"state": "Conveyor2.State", "rate": "Conveyor2.Throughput", "jam": "Conveyor2.Jam"}},
	} {
		best := BestOf(ForPack(PackBuildings), c.cands)[0]
		if best.Template != c.template {
			t.Errorf("%s: read as %s", c.name, best.Template)
			continue
		}
		got := roles(&best)
		for role, name := range c.want {
			if got[role] != name {
				t.Errorf("%s: %s is %q, want %q", c.name, role, got[role], name)
			}
		}
	}
}

// The names of a unit's parts that hold the words of a bay's services are
// not its services: a return fan is no socket, a stair light no air.
func TestBayServicesAreWords(t *testing.T) {
	bay, _ := Find("serviced_bay")
	for name, role := range map[string]string{
		"Ripresa stato": "", "Stair light on": "", "Presenza persone stato": "", "UTA compressore allarme": "",
		"Comando clima sala 2": "hvac_cmd", "Abilitazione climatizzazione": "hvac_cmd", "Presa 3 stato": "elec_run", "HVAC OnOff": "hvac_cmd",
	} {
		m := MatchTemplate(&bay, []Candidate{{ID: 1, Name: name, DataType: "BOOL"}})
		got := ""
		if len(m.Assigned) > 0 {
			got = m.Assigned[0].Role
		}
		if got != role {
			t.Errorf("%q plays %q, want %q", name, got, role)
		}
	}
}

// A unit that only has a state is not taken for a light or a conveyor.
func TestAPlainStateIsNoLightNorConveyor(t *testing.T) {
	for _, name := range []string{"EF1 Stato", "Boiler status", "PLC online status", "Circolatore stato", "Ventilconvettore 3 stato",
		"Lucidatrice stato"} {
		for _, id := range []string{"lighting_circuit", "conveyor_line"} {
			tpl, ok := Find(id)
			if !ok {
				t.Fatalf("no %s", id)
			}
			if m := MatchTemplate(&tpl, []Candidate{{ID: 1, Name: name, DataType: "BOOL"}}); len(m.Assigned) != 0 {
				t.Errorf("%q read as %s: %+v", name, id, m.Assigned)
			}
		}
	}
}

// A conveyor's symbol shows a warning and a fault only on the values it is
// told: the state of a line drawn from the template has them.
func TestConveyorStateHasItsWarningAndFault(t *testing.T) {
	tpl, _ := Find("conveyor_line")
	for _, x := range Layout(&tpl, map[string]Bound{"state": {TagID: 7}}, "Nastro 4") {
		if x.Type != "conveyor" {
			continue
		}
		if !reflect.DeepEqual(x.Config["warnValues"], []int{2}) || !reflect.DeepEqual(x.Config["faultValues"], []int{3}) {
			t.Errorf("config %+v", x.Config)
		}
		return
	}
	t.Error("no conveyor drawn")
}
