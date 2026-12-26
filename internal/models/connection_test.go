package models

import (
	"reflect"
	"testing"
)

func TestDeviceConnection(t *testing.T) {
	type m = map[string]interface{}
	pair := m{"host": "a", "slot": 1.0, "backup": m{"host": "b"}}
	for _, c := range []struct {
		in     m
		backup bool
		want   m
	}{
		{nil, false, m{}},
		{pair, false, m{"host": "a", "slot": 1.0}},
		{pair, true, m{"host": "b", "slot": 1.0}},
		{m{"host": "a"}, true, m{"host": "a"}},
	} {
		if got := DeviceConnection(c.in, c.backup); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%v (backup: %v) gives %v, want %v", c.in, c.backup, got, c.want)
		}
	}
}
