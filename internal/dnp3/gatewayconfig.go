// Package dnp3 is what driver-dnp3 and core-api share about DNP3 (IEEE
// 1815-2012) over TCP: a gateway's settings, tag codes, the data link
// layer (FT3 frames, CRC-16/DNP), the transport function, the application
// layer (requests, responses, object headers and the objects of binary,
// double-bit, counter, frozen counter and analog points, outputs and
// their events, CROB and analog output blocks, time), and the master:
// integrity poll, class 1/2/3 event polls, unsolicited responses with
// their confirmation, time synchronization, select-before-operate and
// direct operate.
//
// Written from the standard, in pure Go: the maintained DNP3 stacks are a
// C++ library (opendnp3, archived) and a Rust one reached through C
// bindings, and the product builds without CGO.
package dnp3

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// GatewayConfig is a DNP3 gateway's connection_config:
//
//	host, port              the outstation (20000)
//	master_address          the master's link address (1)
//	outstation_address      the outstation's link address (10)
//	integrity_interval_s    a class 0123 poll every … seconds, and always after a connection or a restart (3600; 0: only then)
//	event_poll_s            a class 1, 2, 3 poll every … seconds (5; 0: unsolicited responses only)
//	unsolicited             enable unsolicited responses (true)
//	time_sync               "lan" (record current time, write g50v3), "nonlan" (delay measurement, write g50v1) or "none" ("lan"), when the outstation asks (NEED_TIME)
//	response_timeout_s      wait for a response (5)
//	select_before_operate   commands select, then operate (true); false: direct operate
//	pulse_ms                a pulse's on time (1000)
//	writes_enabled          commands allowed (false)
type GatewayConfig struct {
	Host              string
	Port              int
	MasterAddress     uint16
	OutstationAddress uint16
	IntegrityInterval time.Duration
	EventPoll         time.Duration
	Unsolicited       bool
	TimeSync          string
	ResponseTimeout   time.Duration
	SBO               bool
	PulseMs           uint32
	WritesEnabled     bool
}

func cfgStr(m map[string]interface{}, k string) string {
	switch v := m[k].(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

func cfgNum(m map[string]interface{}, k string) (float64, bool) {
	switch v := m[k].(type) {
	case float64:
		return v, true
	case int:
		return float64(v), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return f, err == nil && strings.TrimSpace(v) != ""
	}
	return 0, false
}

func cfgFlag(m map[string]interface{}, k string, def bool) bool {
	switch v := m[k].(type) {
	case bool:
		return v
	case string:
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	case float64:
		return v != 0
	}
	return def
}

func cfgInt(m map[string]interface{}, k string, lo, hi, def int) (int, error) {
	v, ok := cfgNum(m, k)
	if !ok {
		return def, nil
	}
	if v != float64(int(v)) || int(v) < lo || int(v) > hi {
		return def, fmt.Errorf("%s %v: %d-%d", k, v, lo, hi)
	}
	return int(v), nil
}

// ParseGatewayConfig reads and checks a DNP3 gateway's settings.
func ParseGatewayConfig(m map[string]interface{}) (GatewayConfig, error) {
	c := GatewayConfig{Port: 20000, MasterAddress: 1, OutstationAddress: 10, IntegrityInterval: time.Hour,
		EventPoll: 5 * time.Second, Unsolicited: true, TimeSync: "lan", ResponseTimeout: 5 * time.Second,
		SBO: true, PulseMs: 1000}
	c.Host = cfgStr(m, "host")
	if c.Host == "" {
		c.Host = cfgStr(m, "ip_address")
	}
	if c.Host == "" || strings.ContainsAny(c.Host, " /") {
		return c, fmt.Errorf("host is required: the outstation's address")
	}
	var err error
	if c.Port, err = cfgInt(m, "port", 1, 65535, 20000); err != nil {
		return c, err
	}
	ma, err := cfgInt(m, "master_address", 0, 65519, 1)
	if err != nil {
		return c, err
	}
	oa, err := cfgInt(m, "outstation_address", 0, 65519, 10)
	if err != nil {
		return c, err
	}
	if ma == oa {
		return c, fmt.Errorf("master_address and outstation_address are both %d", ma)
	}
	c.MasterAddress, c.OutstationAddress = uint16(ma), uint16(oa)
	iv, err := cfgInt(m, "integrity_interval_s", 0, 604800, 3600)
	if err != nil {
		return c, err
	}
	if iv > 0 && iv < 10 {
		return c, fmt.Errorf("integrity_interval_s %d: 0 (only at connection) or 10 and more", iv)
	}
	c.IntegrityInterval = time.Duration(iv) * time.Second
	ev, err := cfgInt(m, "event_poll_s", 0, 86400, 5)
	if err != nil {
		return c, err
	}
	c.EventPoll = time.Duration(ev) * time.Second
	c.Unsolicited = cfgFlag(m, "unsolicited", true)
	if ev == 0 && !c.Unsolicited {
		return c, fmt.Errorf("with event_poll_s 0 and unsolicited off no event would ever be read")
	}
	if ts := strings.ToLower(cfgStr(m, "time_sync")); ts != "" {
		switch ts {
		case "lan", "nonlan", "none":
			c.TimeSync = ts
		default:
			return c, fmt.Errorf("time_sync %q: lan, nonlan or none", ts)
		}
	}
	rt, err := cfgInt(m, "response_timeout_s", 1, 120, 5)
	if err != nil {
		return c, err
	}
	c.ResponseTimeout = time.Duration(rt) * time.Second
	pm, err := cfgInt(m, "pulse_ms", 1, 3600000, 1000)
	if err != nil {
		return c, err
	}
	c.PulseMs = uint32(pm)
	c.SBO = cfgFlag(m, "select_before_operate", true)
	c.WritesEnabled = cfgFlag(m, "writes_enabled", false)
	return c, nil
}

// Address is host:port.
func (c *GatewayConfig) Address() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}
