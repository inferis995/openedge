package models

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestValuesKeepEveryDigit(t *testing.T) {
	for in, want := range map[string]interface{}{
		`42`: float64(42), `-3.5`: -3.5, `true`: true, `"on"`: "on", `null`: nil, ``: nil, `1e3`: float64(1000),
		`9007199254740993`: int64(9007199254740993), `-9007199254740993`: int64(-9007199254740993),
		`18446744073709551615`: uint64(18446744073709551615),
	} {
		got, err := DecodeValue([]byte(in))
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v (%T), %v; want %v (%T)", in, got, got, err, want, want)
		}
	}
	if _, err := DecodeValue([]byte(`{`)); err == nil {
		t.Error("broken JSON was read")
	}

	cmd := NewWriteCommand(7, "DB1.DBD0", int64(9007199254740993), "LINT")
	cmd.ID = "x"
	b, _ := json.Marshal(cmd)
	var back WriteCommand
	if err := json.Unmarshal(b, &back); err != nil || !reflect.DeepEqual(back, cmd) {
		t.Errorf("command %+v came back as %+v (%v)", cmd, back, err)
	}
	res := WriteResult{ID: "x", TagID: 7, Success: true, Message: "ok", ReadBack: uint64(18446744073709551615), Timestamp: 5}
	b, _ = json.Marshal(res)
	var rback WriteResult
	if err := json.Unmarshal(b, &rback); err != nil || !reflect.DeepEqual(rback, res) {
		t.Errorf("result %+v came back as %+v (%v)", res, rback, err)
	}
}
