package bacnet

import (
	"fmt"
	"maps"
	"math"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"
)

// GatewayConfig is a gateway's connection_config (docs/modules/BUILDINGS.md):
// one gateway is one BACnet/IP network, read from one UDP port, with any
// number of devices on it.
type GatewayConfig struct {
	Config
	DefaultDevice uint32 // NoDevice: tags must name their device
	Static        map[uint32]Address
	Targets       []Address
	COV           bool
	COVLifetime   time.Duration
	DiscoverWait  time.Duration

	// Commands: off unless writes_enabled; at WritePriority, by default below
	// a building operator's manual priority, 8.
	WritesEnabled bool
	WritePriority uint8
	// Alarms: the devices' own alarms (event notifications sent to this
	// gateway, and GetEventInformation every AlarmPoll) become OpenEdge
	// alarms. AlarmAutoTags makes a tag for an object that raises an alarm and
	// has none.
	Alarms        bool
	AlarmPoll     time.Duration
	AlarmAutoTags bool
	// TrendRecovery: when a device answers again, the records its trend logs
	// kept of the tags' points fill the hole in the history, back to
	// TrendRecoveryMax at most.
	TrendRecovery    bool
	TrendRecoveryMax time.Duration
}

// ParseGatewayConfig reads and checks a BACnet gateway's connection_config.
func ParseGatewayConfig(m map[string]interface{}) (GatewayConfig, error) {
	c := GatewayConfig{
		Config:           Config{Timeout: 3 * time.Second, Retries: 2, BBMDTTL: 10 * time.Minute},
		DefaultDevice:    NoDevice,
		Static:           map[uint32]Address{},
		COVLifetime:      5 * time.Minute,
		DiscoverWait:     5 * time.Second,
		WritePriority:    10,
		Alarms:           true,
		AlarmPoll:        30 * time.Second,
		AlarmAutoTags:    true,
		TrendRecovery:    true,
		TrendRecoveryMax: 72 * time.Hour,
	}
	for _, step := range []func(map[string]interface{}, *GatewayConfig) error{parseNumbers, parseSwitches, parseNetwork, parseDevices} {
		if err := step(m, &c); err != nil {
			return c, err
		}
	}
	return c, nil
}

// text is a setting as people wrote it, "" when it is not there.
func text(m map[string]interface{}, key string) string {
	if m[key] == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(m[key]))
}

func parseNumbers(m map[string]interface{}, c *GatewayConfig) error {
	in := func(d *time.Duration, unit time.Duration) func(float64) {
		return func(v float64) { *d = time.Duration(v) * unit }
	}
	port := DefaultPort
	for _, n := range []struct {
		key      string
		min, max float64
		set      func(float64)
	}{
		{"local_port", 1, 65535, func(v float64) { port = int(v) }},
		{"bbmd_ttl_s", 30, 65535, in(&c.BBMDTTL, time.Second)},
		{"device_instance", 0, MaxInstance - 1, func(v float64) { c.DefaultDevice = uint32(v) }},
		{"timeout_ms", 100, 60000, in(&c.Timeout, time.Millisecond)},
		{"retries", 0, 10, func(v float64) { c.Retries = int(v) }},
		{"cov_lifetime_s", 60, 86400, in(&c.COVLifetime, time.Second)},
		{"discovery_wait_s", 1, 120, in(&c.DiscoverWait, time.Second)},
		{"write_priority", MinSupervisorPriority, MaxPriority, func(v float64) { c.WritePriority = uint8(v) }},
		{"alarm_poll_s", 0, 3600, in(&c.AlarmPoll, time.Second)},
		{"trend_recovery_h", 1, 168, in(&c.TrendRecoveryMax, time.Hour)},
	} {
		s := text(m, n.key)
		if s == "" {
			continue
		}
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || !(v >= n.min && v <= n.max) || v != math.Trunc(v) {
			why := ""
			if n.key == "write_priority" {
				why = " (1 to 7 belong to life safety, critical equipment and minimum on and off times)"
			}
			return fmt.Errorf("%s must be a whole number from %.0f to %.0f%s, not %s", n.key, n.min, n.max, why, s)
		}
		n.set(v)
	}
	if c.AlarmPoll > 0 && c.AlarmPoll < 5*time.Second {
		return fmt.Errorf("alarm_poll_s must be at least 5, or 0 for the notifications alone")
	}
	c.LocalAddr = fmt.Sprintf(":%d", port)
	return nil
}

func parseSwitches(m map[string]interface{}, c *GatewayConfig) error {
	for key, to := range map[string]*bool{"cov_enabled": &c.COV, "writes_enabled": &c.WritesEnabled, "alarms_enabled": &c.Alarms,
		"alarm_auto_tags": &c.AlarmAutoTags, "trend_recovery": &c.TrendRecovery} {
		s := text(m, key)
		if s == "" {
			continue
		}
		v, err := strconv.ParseBool(s)
		if err != nil {
			return fmt.Errorf("%s must be true or false, not %q", key, s)
		}
		*to = v
	}
	return nil
}

// parseNetwork reads where the client listens and broadcasts.
func parseNetwork(m map[string]interface{}, c *GatewayConfig) error {
	if s := text(m, "local_ip"); s != "" {
		if net.ParseIP(s).To4() == nil {
			return fmt.Errorf("local_ip must be an IPv4 address of this machine, not %q", s)
		}
		c.LocalAddr = s + c.LocalAddr
	}
	c.BroadcastAddr, c.BBMD = text(m, "broadcast_address"), text(m, "bbmd_address")
	for key, s := range map[string]string{"broadcast_address": c.BroadcastAddr, "bbmd_address": c.BBMD} {
		if s == "" {
			continue
		}
		if a, err := ParseAddress(s); err != nil || a.Net != 0 {
			return fmt.Errorf("%s must be an IP address, with a port if it is not %d, not %q", key, DefaultPort, s)
		}
	}
	return nil
}

// parseDevices reads the addresses the devices are asked at: the fixed ones,
// and those only asked who is there.
func parseDevices(m map[string]interface{}, c *GatewayConfig) error {
	fixed := map[string]string{}
	if obj, ok := m["device_addresses"].(map[string]interface{}); ok {
		for k, v := range obj {
			fixed[k] = fmt.Sprint(v)
		}
	} else {
		for _, e := range list(m, "device_addresses") {
			k, v, ok := strings.Cut(e, "=")
			if !ok {
				return fmt.Errorf("device_addresses: write %q as number=address, for example 1001=10.0.0.5", e)
			}
			fixed[strings.TrimSpace(k)] = v
		}
	}
	if host := text(m, "host"); host != "" {
		if c.DefaultDevice == NoDevice {
			return fmt.Errorf("host is the address of one device: device_instance must say which")
		}
		fixed[strconv.Itoa(int(c.DefaultDevice))] = host
	}
	for k, v := range fixed {
		inst, err := strconv.ParseUint(k, 10, 32)
		if err != nil || inst >= MaxInstance {
			return fmt.Errorf("device_addresses: %q is not the number of a device (0 to %d)", k, MaxInstance-1)
		}
		if c.Static[uint32(inst)], err = ParseAddress(v); err != nil {
			return fmt.Errorf("device_addresses, device %d: %w", inst, err)
		}
	}
	for _, t := range list(m, "discovery_targets") {
		a, err := ParseAddress(t)
		if err != nil {
			return fmt.Errorf("discovery_targets: %w", err)
		}
		c.Targets = append(c.Targets, a)
	}
	// Devices with a known address are asked directly too.
	for _, k := range slices.Sorted(maps.Keys(c.Static)) {
		c.Targets = append(c.Targets, c.Static[k])
	}
	return nil
}

// list reads a list given as a JSON array or as one string separated by
// commas, semicolons or new lines.
func list(m map[string]interface{}, key string) []string {
	s := text(m, key)
	if v, ok := m[key].([]interface{}); ok {
		s = ""
		for _, e := range v {
			s += fmt.Sprint(e) + "\n"
		}
	}
	var out []string
	for _, e := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
		if e = strings.TrimSpace(e); e != "" {
			out = append(out, e)
		}
	}
	return out
}
