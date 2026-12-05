package handlers

import (
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/mbus"
)

func TestMBusWanted(t *testing.T) {
	m := &MBusMeter{Address: "5", Secondary: "12345678", MediumName: "heat (outlet)", Records: []mbus.Record{
		{Index: 0, Description: "Energy", Unit: "kWh", Function: "instantaneous", DataType: "REAL", Quantity: "energy"},
		{Index: 1, Description: "Energy", Unit: "kWh", Function: "instantaneous", Storage: 1, DataType: "REAL", Quantity: "energy"},
		{Index: 2, Description: "Date and time", Function: "instantaneous", DataType: "STRING", Quantity: "datetime"},
		{Index: 3, Description: "Power", Unit: "W", Function: "maximum", DataType: "REAL", Quantity: "power"},
	}}
	byAddr := map[string]*MBusMeter{"5": m}
	w, errs := mbusWanted(byAddr, &MBusImportRequest{Meters: []string{"5", "9"}, Points: []MBusImportPoint{{Address: "5", Record: 1}, {Address: "5", Record: 7}}})
	if len(errs) != 2 {
		t.Errorf("errors %v", errs)
	}
	if len(w) != 2 || w[0].code != "5/0" || w[0].alias != "Heat (outlet) 12345678 Energy" || w[0].unit != "kWh" {
		t.Fatalf("%+v", w)
	}
	if w[1].code != "5/1" || w[1].alias != "Heat (outlet) 12345678 Energy (storage 1)" {
		t.Errorf("%+v", w[1])
	}
	if a := mbusAlias(m, &m.Records[3]); a != "Heat (outlet) 12345678 Power maximum" {
		t.Errorf("alias %q", a)
	}
}

func TestMBusConfigAndWrites(t *testing.T) {
	if err := validateDriverConfig("MBUS", map[string]interface{}{}); err == nil {
		t.Error("an M-Bus gateway without a converter accepted")
	}
	if err := validateDriverConfig("MBUS", map[string]interface{}{"host": "10.0.0.9"}); err != nil {
		t.Error(err)
	}
}
