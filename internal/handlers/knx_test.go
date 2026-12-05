package handlers

import (
	"errors"
	"testing"
)

func TestKNXWantedFromPoint(t *testing.T) {
	w, err := wantedFromPoint(&KNXImportPoint{Address: "1/2/1", DPT: "DPST-1-1", WriteAddress: "1/2/0", Name: "Luce cucina"})
	if err != nil || w.code != "1/2/1:1.001>1/2/0" || w.dataType != "BOOL" || w.alias != "Luce cucina" {
		t.Errorf("%+v %v", w, err)
	}
	w, err = wantedFromPoint(&KNXImportPoint{Address: "1/1/1", DPT: "9.001"})
	if err != nil || w.unit != "°C" || w.alias != "1/1/1" || w.dataType != "REAL" {
		t.Errorf("%+v %v", w, err)
	}
	if _, err := wantedFromPoint(&KNXImportPoint{Address: "1/1/1", DPT: "16.000"}); err == nil {
		t.Error("an unsupported type accepted")
	}
}

func TestKNXPointCommandable(t *testing.T) {
	off := []byte(`{"gateway_ip":"10.0.0.5"}`)
	on := []byte(`{"gateway_ip":"10.0.0.5","writes_enabled":true}`)
	if err := knxPointCommandable(off, "1/1/2:9.001"); !errors.Is(err, ErrDriverCannotWrite) {
		t.Errorf("commands off: %v", err)
	}
	if err := knxPointCommandable(on, "1/1/2:9.001"); err != nil {
		t.Errorf("commands on: %v", err)
	}
	if err := knxPointCommandable(on, "1/1/2"); !errors.Is(err, ErrDriverCannotWrite) {
		t.Errorf("no type: %v", err)
	}
	if err := validateDriverConfig("KNX_IP", map[string]interface{}{"mode": "tunnel"}); err == nil {
		t.Error("a tunnel without gateway_ip accepted")
	}
}
