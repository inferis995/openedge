package models

import "testing"

func TestValueLabels(t *testing.T) {
	var v ValueLabels
	if err := v.Scan([]byte(`{"1":"Off","2":"Comfort"}`)); err != nil || v["2"] != "Comfort" {
		t.Fatalf("scan %v %v", v, err)
	}
	if err := v.Scan(nil); err != nil || v != nil {
		t.Errorf("NULL: %v %v", v, err)
	}
	if got, _ := (ValueLabels{}).Value(); got != nil {
		t.Errorf("no labels stored as %v, want NULL", got)
	}
	if got, _ := (ValueLabels{"0": "Fermo"}).Value(); string(got.([]byte)) != `{"0":"Fermo"}` {
		t.Errorf("value %s", got)
	}
	if (ValueLabels{"1": "On", "-2.5": "x"}).Validate() != nil {
		t.Error("numeric keys refused")
	}
	for _, bad := range []ValueLabels{{"on": "x"}, {"1": string(make([]byte, 101))}} {
		if bad.Validate() == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
