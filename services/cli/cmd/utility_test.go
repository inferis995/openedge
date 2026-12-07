package cmd

import "testing"

func TestTelecontrolImportBody(t *testing.T) {
	if _, err := telecontrolImportBody(false, nil, nil, true); err == nil {
		t.Fatal("an empty import was accepted")
	}
	b, err := telecontrolImportBody(false, []string{"1/1001=Interruttore"}, []string{"1/5001:sc=Comando"}, false)
	if err != nil {
		t.Fatal(err)
	}
	pts := b["points"].([]map[string]interface{})
	if len(pts) != 2 || pts[0]["address"] != "1/1001" || pts[0]["name"] != "Interruttore" || pts[1]["code"] != "1/5001:sc" || b["historize"] != false {
		t.Fatalf("%+v", b)
	}
}

func TestSunSpecImportBody(t *testing.T) {
	if _, err := sunspecImportBody(nil, nil, ""); err == nil {
		t.Fatal("an empty import was accepted")
	}
	if _, err := sunspecImportBody(nil, []string{"W"}, ""); err == nil {
		t.Fatal("a point without its model was accepted")
	}
	b, err := sunspecImportBody([]int{103}, []string{"203/W=Potenza rete"}, "inv1")
	if err != nil {
		t.Fatal(err)
	}
	pts := b["points"].([]map[string]interface{})
	if pts[0]["model"] != 203 || pts[0]["point"] != "W" || pts[0]["name"] != "Potenza rete" || b["prefix"] != "inv1" {
		t.Fatalf("%+v", b)
	}
}

func TestUtilityToolsAreListedAndAnswered(t *testing.T) {
	names := map[string]bool{}
	for _, tool := range utilityTools() {
		if names[tool.Name] {
			t.Fatalf("%s twice", tool.Name)
		}
		names[tool.Name] = true
	}
	s := &mcpServer{}
	for _, n := range []string{"interrogate_telecontrol_station", "list_telecontrol_points", "import_telecontrol_points",
		"get_water_balance", "list_night_flows", "evaluate_night_flow", "get_pv_performance", "discover_sunspec",
		"list_sunspec_models", "import_sunspec_points"} {
		// Answered by utilityTool, refused for the missing id before any call.
		if _, ok, err := s.utilityTool(n, map[string]interface{}{}); !ok || err == nil || !names[n] {
			t.Errorf("%s: ok %v, err %v", n, ok, err)
		}
	}
	if len(names) != 16 {
		t.Fatalf("%d tools", len(names))
	}
}
