// Package dnp3 is what driver-dnp3 and core-api share about DNP3 (IEEE
// 1815-2012) over TCP: a gateway's settings, the tags' addresses, the data link
// layer (FT3 frames, CRC-16/DNP), the transport function, the application layer
// (requests, responses and the objects they carry), and the client: the master,
// with polls, unsolicited responses, time synchronization and commands.
//
// Written from the standard, in pure Go: the maintained DNP3 stacks are a C++
// library (opendnp3, archived) and a Rust one reached through C bindings, and
// the product builds without CGO.
package dnp3

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/connconfig"
)

// GatewayConfig is a DNP3 gateway's connection_config:
//
//	host, port              the outstation (20000)
//	master_address          the link address of the master (1)
//	outstation_address      the link address of the outstation (10)
//	integrity_interval_s    everything is read again every so many seconds (3600; 0: only at the connection and when the outstation restarts or loses events)
//	event_poll_s            the events are asked for every so many seconds (5; 0: the outstation sends them by itself)
//	unsolicited             the outstation may send its events by itself (true)
//	time_sync               how its clock is set when it asks: "lan", "nonlan" (it measures the delay of the line) or "none" ("lan")
//	response_timeout_s      how long the outstation has to answer (5)
//	select_before_operate   commands select, then operate (true)
//	pulse_ms                how long a pulse lasts (1000)
//	writes_enabled          commands are allowed (false)
type GatewayConfig struct {
	Address           string // host:port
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

// maxAddress is the last link address of a device: the ones after it are
// reserved, or call every outstation.
const maxAddress = 65519

// ParseGatewayConfig reads and checks a DNP3 gateway's settings.
func ParseGatewayConfig(m map[string]interface{}) (GatewayConfig, error) {
	r := connconfig.Reader{Map: m}
	seconds := func(key string, def, lo, hi int) time.Duration {
		return time.Duration(r.Number(key, def, lo, hi)) * time.Second
	}
	unlessOff := func(key string) bool { return m[key] == nil || r.Flag(key) }
	c := GatewayConfig{
		Address:           r.Address(20000),
		MasterAddress:     uint16(r.Number("master_address", 1, 0, maxAddress)),
		OutstationAddress: uint16(r.Number("outstation_address", 10, 0, maxAddress)),
		IntegrityInterval: seconds("integrity_interval_s", 3600, 0, 604800),
		EventPoll:         seconds("event_poll_s", 5, 0, 86400),
		Unsolicited:       unlessOff("unsolicited"),
		TimeSync:          strings.ToLower(strings.TrimSpace(r.Text("time_sync"))),
		ResponseTimeout:   seconds("response_timeout_s", 5, 1, 120),
		SBO:               unlessOff("select_before_operate"),
		PulseMs:           uint32(r.Number("pulse_ms", 1000, 1, 3600000)),
		WritesEnabled:     r.Flag("writes_enabled"),
	}
	if c.TimeSync == "" {
		c.TimeSync = "lan"
	}
	switch {
	case r.Err != nil:
		return c, r.Err
	case c.Address == "":
		return c, errors.New("host is missing: the address of the outstation")
	case strings.Contains(c.Address, " "):
		return c, fmt.Errorf("host is the name or the address of the outstation, not %q", m["host"])
	case c.MasterAddress == c.OutstationAddress:
		return c, fmt.Errorf("master_address and outstation_address are both %d: each end of the link has its own", c.MasterAddress)
	case c.IntegrityInterval > 0 && c.IntegrityInterval < 10*time.Second:
		return c, fmt.Errorf("integrity_interval_s is 0 (only at the connection) or at least 10, not %.0f", c.IntegrityInterval.Seconds())
	case c.EventPoll == 0 && !c.Unsolicited:
		return c, errors.New("with event_poll_s at 0 and unsolicited off no change would ever arrive: set one of them")
	case c.TimeSync != "lan" && c.TimeSync != "nonlan" && c.TimeSync != "none":
		return c, fmt.Errorf("time_sync is lan, nonlan or none, not %q", c.TimeSync)
	}
	return c, nil
}
