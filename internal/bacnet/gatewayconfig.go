package bacnet

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// GatewayConfig is a gateway's connection_config: one gateway is one BACnet/IP
// network, read from one UDP port, with any number of devices on it.
type GatewayConfig struct {
	LocalAddr     string
	Broadcast     string
	BBMD          string
	BBMDTTL       time.Duration
	DefaultDevice uint32 // NoDevice: tags must name their device
	Static        map[uint32]Address
	Targets       []Address
	Timeout       time.Duration
	Retries       int
	COV           bool
	COVLifetime   time.Duration
	DiscoverWait  time.Duration

	// Commands: off unless writes_enabled; at WritePriority (8–16, default
	// 10: below a building operator's manual priority 8).
	WritesEnabled bool
	WritePriority uint8
	// Alarms: the devices' own alarms (event notifications sent to this
	// gateway, and GetEventInformation every AlarmPoll) become OpenEdge
	// alarms; on by default. AlarmAutoTags makes a tag for an object that
	// raises an alarm and has none.
	Alarms        bool
	AlarmPoll     time.Duration
	AlarmAutoTags bool
	// Trend recovery: when a device answers again (or the driver starts),
	// the records its trend logs kept of the tags' points fill the hole in
	// the history, back to TrendRecoveryMax at most. On by default.
	TrendRecovery    bool
	TrendRecoveryMax time.Duration
}

func num(m map[string]interface{}, key string) (float64, bool) {
	switch v := m[key].(type) {
	case float64:
		return v, true
	case int:
		return float64(v), true
	case string:
		if strings.TrimSpace(v) == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return f, err == nil
	}
	return 0, false
}

func str(m map[string]interface{}, key string) string {
	if v, ok := m[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func flag(m map[string]interface{}, key string) bool {
	switch v := m[key].(type) {
	case bool:
		return v
	case string:
		b, _ := strconv.ParseBool(v)
		return b
	case float64:
		return v != 0
	}
	return false
}

// list reads a list given as a JSON array or as one string separated by
// commas, semicolons or new lines.
func list(m map[string]interface{}, key string) []string {
	var out []string
	switch v := m[key].(type) {
	case []interface{}:
		for _, e := range v {
			if s := strings.TrimSpace(fmt.Sprint(e)); s != "" {
				out = append(out, s)
			}
		}
	case string:
		for _, s := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// ParseGatewayConfig reads a BACNET_IP gateway's connection_config.
func ParseGatewayConfig(m map[string]interface{}) (GatewayConfig, error) {
	c := GatewayConfig{
		DefaultDevice:    NoDevice,
		Static:           map[uint32]Address{},
		Timeout:          3 * time.Second,
		Retries:          2,
		BBMDTTL:          10 * time.Minute,
		COVLifetime:      5 * time.Minute,
		DiscoverWait:     5 * time.Second,
		WritePriority:    10,
		Alarms:           true,
		AlarmPoll:        30 * time.Second,
		TrendRecovery:    true,
		TrendRecoveryMax: 72 * time.Hour,
		AlarmAutoTags:    true,
	}
	for _, step := range []func(map[string]interface{}, *GatewayConfig) error{parseNetwork, parseDevices, parseTuning, parseCommandsAlarms} {
		if err := step(m, &c); err != nil {
			return c, err
		}
	}
	return c, nil
}

// parseNetwork reads where the client listens and broadcasts.
func parseNetwork(m map[string]interface{}, c *GatewayConfig) error {
	port := DefaultPort
	if p, ok := num(m, "local_port"); ok {
		if p < 1 || p > 65535 || p != math.Trunc(p) {
			return fmt.Errorf("local_port %v out of range", p)
		}
		port = int(p)
	}
	c.LocalAddr = fmt.Sprintf("%s:%d", str(m, "local_ip"), port)
	c.Broadcast = str(m, "broadcast_address")
	if c.Broadcast != "" {
		if _, err := ParseAddress(c.Broadcast); err != nil {
			return fmt.Errorf("broadcast_address: %w", err)
		}
	}
	c.BBMD = str(m, "bbmd_address")
	if c.BBMD != "" {
		if _, err := ParseAddress(c.BBMD); err != nil {
			return fmt.Errorf("bbmd_address: %w", err)
		}
	}
	if v, ok := num(m, "bbmd_ttl_s"); ok && v >= 30 && v <= 65535 {
		c.BBMDTTL = time.Duration(v) * time.Second
	}
	return nil
}

// parseDevices reads the default device, the fixed addresses and the
// addresses asked directly.
func parseDevices(m map[string]interface{}, c *GatewayConfig) error {
	if v, ok := num(m, "device_instance"); ok {
		if v < 0 || v >= MaxInstance || v != math.Trunc(v) {
			return fmt.Errorf("device_instance %v out of range", v)
		}
		c.DefaultDevice = uint32(v)
	}
	addrs, err := deviceAddresses(m)
	if err != nil {
		return err
	}
	for k, v := range addrs {
		inst, perr := strconv.ParseUint(k, 10, 32)
		if perr != nil || inst >= MaxInstance {
			return fmt.Errorf("device_addresses: %q is not a device instance", k)
		}
		a, aerr := ParseAddress(v)
		if aerr != nil {
			return fmt.Errorf("device_addresses: %w", aerr)
		}
		c.Static[uint32(inst)] = a
	}
	for _, t := range list(m, "discovery_targets") {
		a, aerr := ParseAddress(t)
		if aerr != nil {
			return fmt.Errorf("discovery_targets: %w", aerr)
		}
		c.Targets = append(c.Targets, a)
	}
	// Devices with a known address are asked directly too.
	keys := make([]uint32, 0, len(c.Static))
	for k := range c.Static {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	for _, k := range keys {
		c.Targets = append(c.Targets, c.Static[k])
	}
	return nil
}

// deviceAddresses reads device_addresses: {"1001": "10.0.0.5"} or
// ["1001=10.0.0.5", ...].
func deviceAddresses(m map[string]interface{}) (map[string]string, error) {
	addrs := map[string]string{}
	if obj, ok := m["device_addresses"].(map[string]interface{}); ok {
		for k, v := range obj {
			addrs[k] = fmt.Sprint(v)
		}
		return addrs, nil
	}
	for _, e := range list(m, "device_addresses") {
		k, v, ok := strings.Cut(e, "=")
		if !ok {
			return nil, fmt.Errorf("device_addresses: %q is not instance=address", e)
		}
		addrs[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return addrs, nil
}

// parseTuning reads timeouts, retries and change of value.
func parseTuning(m map[string]interface{}, c *GatewayConfig) error {
	if v, ok := num(m, "timeout_ms"); ok && v >= 100 && v <= 60000 {
		c.Timeout = time.Duration(v) * time.Millisecond
	}
	if v, ok := num(m, "retries"); ok && v >= 0 && v <= 10 {
		c.Retries = int(v)
	}
	c.COV = flag(m, "cov_enabled")
	if v, ok := num(m, "cov_lifetime_s"); ok && v >= 60 && v <= 86400 {
		c.COVLifetime = time.Duration(v) * time.Second
	}
	if v, ok := num(m, "discovery_wait_s"); ok && v >= 1 && v <= 120 {
		c.DiscoverWait = time.Duration(v) * time.Second
	}
	return nil
}

// optFlag reads a boolean that defaults to def when absent.
func optFlag(m map[string]interface{}, key string, def bool) bool {
	if _, ok := m[key]; !ok {
		return def
	}
	return flag(m, key)
}

// parseCommandsAlarms reads the command priority and the alarm settings.
func parseCommandsAlarms(m map[string]interface{}, c *GatewayConfig) error {
	c.WritesEnabled = flag(m, "writes_enabled")
	if v, ok := num(m, "write_priority"); ok {
		if v < MinSupervisorPriority || v > MaxPriority || v != math.Trunc(v) {
			return fmt.Errorf("write_priority %v: a supervisor commands at 8-16 (1-7 are life safety, critical equipment and minimum on/off)", v)
		}
		c.WritePriority = uint8(v)
	}
	c.Alarms = optFlag(m, "alarms_enabled", true)
	c.AlarmAutoTags = optFlag(m, "alarm_auto_tags", true)
	if v, ok := num(m, "alarm_poll_s"); ok {
		switch {
		case v == 0:
			c.AlarmPoll = 0
		case v >= 5 && v <= 3600:
			c.AlarmPoll = time.Duration(v) * time.Second
		default:
			return fmt.Errorf("alarm_poll_s %v: 0 (notifications only) or 5-3600", v)
		}
	}
	c.TrendRecovery = optFlag(m, "trend_recovery", true)
	if v, ok := num(m, "trend_recovery_h"); ok {
		if v < 1 || v > 168 {
			return fmt.Errorf("trend_recovery_h %v: 1-168 hours", v)
		}
		c.TrendRecoveryMax = time.Duration(v * float64(time.Hour))
	}
	return nil
}
