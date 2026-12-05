package main

import (
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
)

func TestParseConfig(t *testing.T) {
	c, err := parseConfig(map[string]interface{}{
		"local_port":        float64(47809),
		"bbmd_address":      "10.1.0.1",
		"device_instance":   float64(1001),
		"device_addresses":  map[string]interface{}{"2002": "10.2.0.5:47808@5:0a"},
		"discovery_targets": "10.3.0.7, 10.3.0.8:47900",
		"cov_enabled":       true,
		"timeout_ms":        "1500",
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.LocalAddr != ":47809" || c.BBMD != "10.1.0.1" || c.DefaultDevice != 1001 || !c.COV || c.Timeout != 1500*time.Millisecond {
		t.Errorf("%+v", c)
	}
	if a := c.Static[2002]; a.Net != 5 || a.String() != "10.2.0.5:47808@5:0a" {
		t.Errorf("static %v", a)
	}
	// Two targets, then the static device.
	if len(c.Targets) != 3 || c.Targets[1].IP.Port != 47900 || c.Targets[2].Net != 5 {
		t.Errorf("targets %v", c.Targets)
	}
	d, err := parseConfig(map[string]interface{}{"device_addresses": []interface{}{"7=10.0.0.7"}})
	if err != nil || d.DefaultDevice != bacnet.NoDevice || d.LocalAddr != ":47808" || d.Static[7].IP.Port != 47808 {
		t.Errorf("defaults %+v %v", d, err)
	}
	for _, bad := range []map[string]interface{}{
		{"local_port": float64(70000)},
		{"device_instance": float64(-1)},
		{"device_addresses": "1001"},
		{"device_addresses": map[string]interface{}{"x": "10.0.0.1"}},
		{"bbmd_address": "not a host:x"},
	} {
		if _, err := parseConfig(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestTagValueAndQuality(t *testing.T) {
	for _, c := range []struct {
		in   interface{}
		dt   string
		want interface{}
	}{
		{float32(18.3), "REAL", 18.3},
		{float32(18.3), "INT", int64(18)},
		{bacnet.Enumerated(1), "BOOL", true},
		{bacnet.Enumerated(0), "BOOL", false},
		{uint64(3), "DINT", int64(3)},
		{int64(-4), "REAL", -4.0},
		{true, "INT", int64(1)},
		{"Comfort", "STRING", "Comfort"},
		{float64(2.5), "STRING", "2.5"},
		{"42", "REAL", 42.0},
	} {
		got, err := tagValue(c.in, c.dt)
		if err != nil || got != c.want {
			t.Errorf("%v as %s: %v (%T) %v, want %v", c.in, c.dt, got, got, err, c.want)
		}
	}
	for _, bad := range []interface{}{nil, "abc", []byte{1}} {
		if _, err := tagValue(bad, "REAL"); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	for _, c := range []struct {
		flags bacnet.BitString
		want  int
	}{
		{bacnet.BitString{false, false, false, false}, qualityGood},
		{bacnet.BitString{true, false, false, false}, qualityGood},
		{bacnet.BitString{false, true, false, false}, qualityBad},
		{bacnet.BitString{false, false, true, false}, qualityUncertain},
		{bacnet.BitString{false, false, false, true}, qualityUncertain},
	} {
		if q := qualityOf(c.flags); q != c.want {
			t.Errorf("%v: %d", c.flags, q)
		}
	}
	if qualityOf(nil) != qualityGood {
		t.Error("no flags")
	}
}

func TestCommandAndAlarmSettings(t *testing.T) {
	c, err := parseConfig(map[string]interface{}{})
	if err != nil || c.WritesEnabled || c.WritePriority != 10 || !c.Alarms || c.AlarmPoll != 30*time.Second || !c.AlarmAutoTags {
		t.Errorf("defaults %+v %v", c, err)
	}
	c, err = parseConfig(map[string]interface{}{"writes_enabled": true, "write_priority": float64(14),
		"alarms_enabled": false, "alarm_poll_s": float64(0), "alarm_auto_tags": false})
	if err != nil || !c.WritesEnabled || c.WritePriority != 14 || c.Alarms || c.AlarmPoll != 0 || c.AlarmAutoTags {
		t.Errorf("set %+v %v", c, err)
	}
	for _, bad := range []map[string]interface{}{{"write_priority": float64(7)}, {"write_priority": float64(17)}, {"alarm_poll_s": float64(2)}} {
		if _, err := parseConfig(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	if !c.TrendRecovery || c.TrendRecoveryMax != 72*time.Hour {
		t.Errorf("trend recovery defaults %v %v", c.TrendRecovery, c.TrendRecoveryMax)
	}
	c, err = parseConfig(map[string]interface{}{"trend_recovery": false, "trend_recovery_h": float64(24)})
	if err != nil || c.TrendRecovery || c.TrendRecoveryMax != 24*time.Hour {
		t.Errorf("trend recovery %v %v %v", c.TrendRecovery, c.TrendRecoveryMax, err)
	}
	for _, h := range []float64{0, 169} {
		if _, err := parseConfig(map[string]interface{}{"trend_recovery_h": h}); err == nil {
			t.Errorf("trend_recovery_h %v accepted", h)
		}
	}
	for p, want := range map[uint32]string{0: "critical", 63: "critical", 64: "warning", 127: "warning", 128: "info", 255: "info"} {
		if got := severityFor(p); got != want {
			t.Errorf("priority %d: %s, want %s", p, got, want)
		}
	}
}
