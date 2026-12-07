// Package iec104 is what driver-iec104 and core-api share about IEC
// 60870-5-104: a gateway's settings, tag codes, the APCI and ASDU encoding
// (the monitor types M_SP, M_DP, M_ME_NA/NB/NC, M_IT and their CP56Time2a
// variants, the commands C_SC, C_DC, C_SE, interrogations and clock
// synchronization), quality descriptors, and the client: STARTDT/STOPDT,
// TESTFR, the k and w windows with the t1/t2/t3 timers, general and
// counter interrogation, spontaneous data, select-before-operate commands
// with activation confirmation and termination, and two server addresses
// of one redundancy group.
//
// Written from the standard (IEC 60870-5-101/104) rather than taken from a
// library: the Go implementations found were unmaintained or lacked
// select-before-operate and redundancy, and this is the telecontrol path
// of a utility, where every byte is ours to answer for.
package iec104

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// GatewayConfig is an IEC_104 gateway's connection_config:
//
//	host, port           the controlled station (2404)
//	backup_host,         the second address of the redundancy group (the
//	backup_port          same station's other interface, or its twin)
//	common_address       the station's ASDU address (1)
//	originator           originator address sent with commands (0)
//	k, w                 window: unacknowledged I-frames sent (12), received before an ack (8)
//	t0_s, t1_s, t2_s, t3_s   connection (30), send/test ack (15), ack (10), idle test (20)
//	gi_interval_s        general interrogation every … seconds, also after every (re)connection (900; 0 only at connection)
//	ci_interval_s        counter interrogation every … seconds (900; 0 off)
//	time_zone            the zone of the station's time tags ("UTC"; an IANA name, e.g. "Europe/Rome")
//	clock_sync           send C_CS_NA_1 after STARTDT (false)
//	select_before_operate  commands select, then execute (true)
//	command_timeout_s    wait for confirmation and termination (10)
//	writes_enabled       commands allowed (false)
type GatewayConfig struct {
	Host, BackupHost string
	Port, BackupPort int
	CommonAddress    uint16
	Originator       byte
	K, W             int
	T0, T1, T2, T3   time.Duration
	GIInterval       time.Duration
	CIInterval       time.Duration
	TimeZone         string
	Location         *time.Location
	ClockSync        bool
	SBO              bool
	CommandTimeout   time.Duration
	WritesEnabled    bool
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

func cfgInt(m map[string]interface{}, k string, lo, hi int, def int) (int, error) {
	v, ok := cfgNum(m, k)
	if !ok {
		return def, nil
	}
	if v != float64(int(v)) || int(v) < lo || int(v) > hi {
		return def, fmt.Errorf("%s %v: %d-%d", k, v, lo, hi)
	}
	return int(v), nil
}

// ParseGatewayConfig reads and checks an IEC_104 gateway's settings.
//
//nolint:gocyclo // one check per setting
func ParseGatewayConfig(m map[string]interface{}) (GatewayConfig, error) {
	c := GatewayConfig{Port: 2404, BackupPort: 2404, CommonAddress: 1, K: 12, W: 8,
		T0: 30 * time.Second, T1: 15 * time.Second, T2: 10 * time.Second, T3: 20 * time.Second,
		GIInterval: 900 * time.Second, CIInterval: 900 * time.Second, TimeZone: "UTC", Location: time.UTC,
		SBO: true, CommandTimeout: 10 * time.Second}
	c.Host = cfgStr(m, "host")
	if c.Host == "" {
		c.Host = cfgStr(m, "ip_address")
	}
	if c.Host == "" || strings.ContainsAny(c.Host, " /") {
		return c, fmt.Errorf("host is required: the controlled station's address")
	}
	c.BackupHost = cfgStr(m, "backup_host")
	if strings.ContainsAny(c.BackupHost, " /") {
		return c, fmt.Errorf("backup_host %q", c.BackupHost)
	}
	var err error
	if c.Port, err = cfgInt(m, "port", 1, 65535, 2404); err != nil {
		return c, err
	}
	if c.BackupPort, err = cfgInt(m, "backup_port", 1, 65535, c.Port); err != nil {
		return c, err
	}
	ca, err := cfgInt(m, "common_address", 1, 65534, 1)
	if err != nil {
		return c, err
	}
	c.CommonAddress = uint16(ca)
	orig, err := cfgInt(m, "originator", 0, 255, 0)
	if err != nil {
		return c, err
	}
	c.Originator = byte(orig)
	if c.K, err = cfgInt(m, "k", 1, 32767, 12); err != nil {
		return c, err
	}
	if c.W, err = cfgInt(m, "w", 1, 32767, 8); err != nil {
		return c, err
	}
	if c.W > c.K {
		return c, fmt.Errorf("w (%d) must not exceed k (%d): the standard recommends w at two thirds of k", c.W, c.K)
	}
	for _, t := range []struct {
		key       string
		dst       *time.Duration
		lo, hi, d int
	}{{"t0_s", &c.T0, 1, 255, 30}, {"t1_s", &c.T1, 1, 255, 15}, {"t2_s", &c.T2, 1, 255, 10}, {"t3_s", &c.T3, 1, 172800, 20},
		{"gi_interval_s", &c.GIInterval, 0, 86400, 900}, {"ci_interval_s", &c.CIInterval, 0, 86400, 900},
		{"command_timeout_s", &c.CommandTimeout, 1, 120, 10}} {
		v, err := cfgInt(m, t.key, t.lo, t.hi, t.d)
		if err != nil {
			return c, err
		}
		*t.dst = time.Duration(v) * time.Second
	}
	if c.T2 >= c.T1 {
		return c, fmt.Errorf("t2 (%v) must be shorter than t1 (%v)", c.T2, c.T1)
	}
	if c.GIInterval > 0 && c.GIInterval < 10*time.Second {
		return c, fmt.Errorf("gi_interval_s %v: 0 (only at connection) or 10 and more", c.GIInterval.Seconds())
	}
	if c.CIInterval > 0 && c.CIInterval < 10*time.Second {
		return c, fmt.Errorf("ci_interval_s %v: 0 (off) or 10 and more", c.CIInterval.Seconds())
	}
	if tz := cfgStr(m, "time_zone"); tz != "" {
		loc, lerr := time.LoadLocation(tz)
		if lerr != nil {
			return c, fmt.Errorf("time_zone %q: %v", tz, lerr)
		}
		c.TimeZone, c.Location = tz, loc
	}
	c.ClockSync = cfgFlag(m, "clock_sync", false)
	c.SBO = cfgFlag(m, "select_before_operate", true)
	c.WritesEnabled = cfgFlag(m, "writes_enabled", false)
	return c, nil
}

// Addresses are the servers to try, in order.
func (c *GatewayConfig) Addresses() []string {
	out := []string{net.JoinHostPort(c.Host, strconv.Itoa(c.Port))}
	if c.BackupHost != "" {
		out = append(out, net.JoinHostPort(c.BackupHost, strconv.Itoa(c.BackupPort)))
	}
	return out
}
