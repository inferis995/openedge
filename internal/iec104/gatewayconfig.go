// Package iec104 is what driver-iec104 and core-api share about IEC
// 60870-5-104: a gateway's settings, the tags' addresses, the encoding of the
// frames and of the ASDUs, and the client: the controlling station, with the
// k and w windows and the t1, t2 and t3 timers, the connections of a
// redundancy group, interrogations, clock synchronization and commands.
//
// Written from the standard (IEC 60870-5-101 and -104) rather than taken from
// a library: the Go implementations found were unmaintained or lacked
// select-before-operate and redundancy.
package iec104

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/connconfig"
)

// GatewayConfig is an IEC_104 gateway's connection_config:
//
//	host, port             the controlled station (2404)
//	backup_host,           the second address of its redundancy group: another
//	backup_port            interface of the same station, or its twin
//	common_address         the station's address in the ASDUs (1), when no tag names one
//	originator             the originator address sent with commands (0)
//	k, w                   I-frames sent and not acknowledged (12), received before acknowledging (two thirds of k)
//	t0_s, t1_s, t2_s, t3_s to connect (30), for an acknowledgement (15), to acknowledge (10), idle before a test (20)
//	gi_interval_s          general interrogation every so many seconds (900; 0: only at the connection)
//	ci_interval_s          counter interrogation every so many seconds (900; 0: only for the list of the points)
//	time_zone              the zone of the station's time tags ("UTC"; or "Europe/Rome")
//	clock_sync             the driver sets the station's clock (false)
//	select_before_operate  commands select, then execute (true)
//	command_timeout_s      how long the station has to confirm (10)
//	writes_enabled         commands are allowed (false)
type GatewayConfig struct {
	Addresses      []string // one, or two of a redundancy group
	CommonAddress  uint16
	Originator     byte
	K, W           int
	T0, T1, T2, T3 time.Duration
	GIInterval     time.Duration
	CIInterval     time.Duration
	Location       *time.Location
	ClockSync      bool
	SBO            bool
	CommandTimeout time.Duration
	WritesEnabled  bool
}

// ParseGatewayConfig reads and checks an IEC_104 gateway's settings.
func ParseGatewayConfig(m map[string]interface{}) (GatewayConfig, error) {
	r := connconfig.Reader{Map: m}
	seconds := func(key string, def, lo, hi int) time.Duration {
		return time.Duration(r.Number(key, def, lo, hi)) * time.Second
	}
	k := r.Number("k", 12, 1, 32767)
	c := GatewayConfig{
		CommonAddress: uint16(r.Number("common_address", 1, 1, 65534)), Originator: byte(r.Number("originator", 0, 0, 255)),
		K: k, W: r.Number("w", min(8, max(1, k*2/3)), 1, 32767),
		T0: seconds("t0_s", 30, 1, 255), T1: seconds("t1_s", 15, 1, 255), T2: seconds("t2_s", 10, 1, 255), T3: seconds("t3_s", 20, 1, 172800),
		GIInterval: seconds("gi_interval_s", 900, 0, 86400), CIInterval: seconds("ci_interval_s", 900, 0, 86400),
		CommandTimeout: seconds("command_timeout_s", 10, 1, 120),
		Location:       time.UTC, ClockSync: r.Flag("clock_sync"), SBO: m["select_before_operate"] == nil || r.Flag("select_before_operate"),
		WritesEnabled: r.Flag("writes_enabled"),
	}
	address := r.Address(2404)
	if zone := strings.TrimSpace(r.Text("time_zone")); zone != "" {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			return c, fmt.Errorf("time_zone %q is not a time zone: write UTC, or a name such as Europe/Rome", zone)
		}
		c.Location = loc
	}
	backup := strings.TrimSpace(r.Text("backup_host"))
	port := r.Number("backup_port", r.Number("port", 2404, 1, 65535), 1, 65535)
	switch {
	case r.Err != nil:
		return c, r.Err
	case address == "":
		return c, errors.New("host is missing: the address of the controlled station")
	case strings.Contains(address, " "):
		return c, fmt.Errorf("host is the name or the address of the station, not %q", m["host"])
	case strings.ContainsAny(backup, "/ ") || strings.Count(backup, ":") == 1:
		return c, fmt.Errorf("backup_host is only the name or the address of the station, not %q: the port goes in backup_port", backup)
	case c.W > c.K:
		return c, fmt.Errorf("w (%d) is more than k (%d): the station would stop before being acknowledged; the standard suggests two thirds of k", c.W, c.K)
	case c.T2 >= c.T1:
		return c, fmt.Errorf("t2_s (%.0f) must be less than t1_s (%.0f): the station closes the connection when it is not acknowledged within t1", c.T2.Seconds(), c.T1.Seconds())
	case c.GIInterval > 0 && c.GIInterval < 10*time.Second:
		return c, fmt.Errorf("gi_interval_s is 0 (only at the connection) or at least 10, not %.0f", c.GIInterval.Seconds())
	case c.CIInterval > 0 && c.CIInterval < 10*time.Second:
		return c, fmt.Errorf("ci_interval_s is 0 (off) or at least 10, not %.0f", c.CIInterval.Seconds())
	}
	c.Addresses = []string{address}
	if backup != "" {
		if second := net.JoinHostPort(backup, strconv.Itoa(port)); second != address {
			c.Addresses = append(c.Addresses, second)
		}
	}
	return c, nil
}
