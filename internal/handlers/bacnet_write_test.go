package handlers

import (
	"errors"
	"strings"
	"testing"
)

// A BACnet gateway commands only with writes_enabled, only a present value,
// only of an output or a value object.
func TestBACnetPointCommandable(t *testing.T) {
	on := []byte(`{"writes_enabled":true}`)
	for code, want := range map[string]string{
		"1001/AV:1":                   "",
		"1001/BO:3":                   "",
		"1001/MSV:2":                  "",
		"1001/AI:1":                   "analog-input points are not commanded",
		"1001/BI:1":                   "binary-input points are not commanded",
		"1001/LSZ:4":                  "life-safety-zone points are not commanded",
		"1001/AV:1/high-limit":        "only a present value",
		"1001/AV:1/priority-array[8]": "only a present value",
		"garbage":                     "BACnet point",
	} {
		err := bacnetPointCommandable(on, code)
		switch {
		case want == "" && err != nil:
			t.Errorf("%s refused: %v", code, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want) || !errors.Is(err, ErrDriverCannotWrite)):
			t.Errorf("%s: %v, want %q", code, err, want)
		}
	}
	if err := bacnetPointCommandable([]byte(`{}`), "1001/AV:1"); err == nil || !strings.Contains(err.Error(), "writes_enabled") {
		t.Errorf("commands off by default: %v", err)
	}
	if err := bacnetPointCommandable([]byte(`{"writes_enabled":true,"write_priority":3}`), "1001/AV:1"); err == nil {
		t.Error("priority 3 (critical equipment) accepted")
	}
}
