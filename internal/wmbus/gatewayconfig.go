// Package wmbus is what driver-wmbus and core-api share about wireless
// M-Bus (EN 13757-4, OMS): a gateway's settings, tag codes, the receiver
// sticks' framing (IMST iM871A's HCI; the code is structured for more),
// the link and transport layers, AES-128 decryption (security mode 5, CBC;
// the extended link layer's CTR) and, for the application layer, the
// records of wired M-Bus (internal/mbus).
package wmbus

import (
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// GatewayConfig is a WMBUS gateway's connection_config:
//
//	transport    serial (the USB stick on the box, default) or tcp (a stick
//	             behind a serial-to-TCP server)
//	device       the stick's port ("/dev/ttyUSB0") with transport serial
//	host, port   with transport tcp
//	stick        im871a (IMST iM871A / iU891A-family HCI, default)
//	mode         T1 (default), C1 or S1
//	baud         57600 by default (the iM871A's)
//	stale_s      a meter silent this long has its tags marked bad (default
//	             900: most meters send every few minutes)
//	max_meters   at most this many meters remembered (default 500): a
//	             neighborhood is full of meters nobody wants
type GatewayConfig struct {
	Transport string
	Device    string
	Host      string
	Port      int
	Stick     string
	Mode      string
	Baud      int
	Stale     time.Duration
	MaxMeters int
}

// Modes are the radio modes a gateway may listen in.
var Modes = map[string]bool{"T1": true, "C1": true, "S1": true}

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

// ParseGatewayConfig reads and checks a WMBUS gateway's settings.
func ParseGatewayConfig(m map[string]interface{}) (GatewayConfig, error) {
	c := GatewayConfig{Transport: "serial", Stick: "im871a", Mode: "T1", Baud: 57600, Stale: 15 * time.Minute, MaxMeters: 500}
	if err := c.parsePort(m); err != nil {
		return c, err
	}
	if err := c.parseRadio(m); err != nil {
		return c, err
	}
	err := c.parseLimits(m)
	return c, err
}

// cfgRange reads an optional whole number within [lo, hi] into dst.
func cfgRange(m map[string]interface{}, k string, lo, hi float64, dst func(float64)) error {
	v, ok := cfgNum(m, k)
	if !ok {
		return nil
	}
	if v < lo || v > hi || v != float64(int64(v)) {
		return fmt.Errorf("%s %v: %v-%v", k, v, lo, hi)
	}
	dst(v)
	return nil
}

func (c *GatewayConfig) parsePort(m map[string]interface{}) error {
	if t := strings.ToLower(cfgStr(m, "transport")); t != "" {
		if t != "serial" && t != "tcp" {
			return fmt.Errorf("transport %q: serial or tcp", t)
		}
		c.Transport = t
	}
	if c.Transport == "serial" {
		c.Device = cfgStr(m, "device")
		if !strings.HasPrefix(c.Device, "/dev/") || strings.Contains(c.Device, "..") {
			return fmt.Errorf("device is required: the stick's serial port, e.g. /dev/ttyUSB0")
		}
		return nil
	}
	c.Host = cfgStr(m, "host")
	if c.Host == "" {
		c.Host = cfgStr(m, "ip")
	}
	if c.Host == "" || strings.ContainsAny(c.Host, " /") {
		return fmt.Errorf("host is required with transport tcp")
	}
	if _, ok := cfgNum(m, "port"); !ok {
		return fmt.Errorf("port: 1-65535 with transport tcp")
	}
	return cfgRange(m, "port", 1, 65535, func(v float64) { c.Port = int(v) })
}

func (c *GatewayConfig) parseRadio(m map[string]interface{}) error {
	if s := strings.ToLower(cfgStr(m, "stick")); s != "" {
		if _, ok := sticks[s]; !ok {
			return fmt.Errorf("stick %q: im871a", s)
		}
		c.Stick = s
	}
	if md := strings.ToUpper(cfgStr(m, "mode")); md != "" {
		if !Modes[md] {
			return fmt.Errorf("mode %q: T1, C1 or S1", md)
		}
		c.Mode = md
	}
	return cfgRange(m, "baud", 1200, 921600, func(v float64) { c.Baud = int(v) })
}

func (c *GatewayConfig) parseLimits(m map[string]interface{}) error {
	if err := cfgRange(m, "stale_s", 30, 7*24*3600, func(v float64) { c.Stale = time.Duration(v) * time.Second }); err != nil {
		return err
	}
	return cfgRange(m, "max_meters", 1, 10000, func(v float64) { c.MaxMeters = int(v) })
}

// Address is where the stick is: the serial port or host:port.
func (c *GatewayConfig) Address() string {
	if c.Transport == "tcp" {
		return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	}
	return c.Device
}

// PointRef is what a tag reads: a record of a meter's telegrams,
// "12345678/0" (the meter's eight-digit id, record 0).
type PointRef struct {
	Meter  string
	Record int
}

var codeRE = regexp.MustCompile(`^\s*([0-9]{8})\s*/\s*([0-9]{1,3})\s*$`)

// ParsePointRef reads a tag code.
func ParsePointRef(code string) (PointRef, error) {
	m := codeRE.FindStringSubmatch(code)
	if m == nil {
		return PointRef{}, fmt.Errorf("tag code %q: want meter/record, e.g. 12345678/0", code)
	}
	r, _ := strconv.Atoi(m[2])
	return PointRef{Meter: m[1], Record: r}, nil
}

// Code is the reference as a tag code.
func (r PointRef) Code() string { return r.Meter + "/" + strconv.Itoa(r.Record) }
