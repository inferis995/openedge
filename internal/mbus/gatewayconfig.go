package mbus

import (
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// GatewayConfig is an MBUS gateway's connection_config:
//
//	transport   tcp (a serial-over-TCP level converter, default) or serial
//	host, port  the converter (port 10001 by default)
//	device      the serial port ("/dev/ttyUSB0") with transport serial
//	baud        300 … 38400, 2400 by default (what most meters speak)
//	timeout_ms  how long a meter has to start answering (default 1000)
type GatewayConfig struct {
	Transport string
	Host      string
	Port      int
	Device    string
	Baud      int
	Timeout   time.Duration
}

var validBauds = map[int]bool{300: true, 600: true, 1200: true, 2400: true, 4800: true, 9600: true, 19200: true, 38400: true}

func cfgStr(m map[string]interface{}, k string) string {
	if v, ok := m[k].(string); ok {
		return strings.TrimSpace(v)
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

// ParseGatewayConfig reads and checks an MBUS gateway's settings.
func ParseGatewayConfig(m map[string]interface{}) (GatewayConfig, error) {
	c := GatewayConfig{Transport: "tcp", Port: 10001, Baud: 2400, Timeout: time.Second}
	if t := strings.ToLower(cfgStr(m, "transport")); t != "" {
		if t != "tcp" && t != "serial" {
			return c, fmt.Errorf("transport %q: tcp or serial", t)
		}
		c.Transport = t
	}
	if c.Transport == "tcp" {
		c.Host = cfgStr(m, "host")
		if c.Host == "" {
			c.Host = cfgStr(m, "ip") // the field every IP driver has
		}
		if c.Host == "" || strings.ContainsAny(c.Host, " /") {
			return c, fmt.Errorf("host is required: the level converter's address")
		}
		if v, ok := cfgNum(m, "port"); ok {
			if v < 1 || v > 65535 || v != float64(int(v)) {
				return c, fmt.Errorf("port %v: 1-65535", v)
			}
			c.Port = int(v)
		}
	} else {
		c.Device = cfgStr(m, "device")
		if !strings.HasPrefix(c.Device, "/dev/") {
			return c, fmt.Errorf("device is required with transport serial, e.g. /dev/ttyUSB0")
		}
	}
	if v, ok := cfgNum(m, "baud"); ok {
		if !validBauds[int(v)] || v != float64(int(v)) {
			return c, fmt.Errorf("baud %v: 300, 600, 1200, 2400, 4800, 9600, 19200 or 38400", v)
		}
		c.Baud = int(v)
	}
	if v, ok := cfgNum(m, "timeout_ms"); ok {
		if v < 100 || v > 10000 {
			return c, fmt.Errorf("timeout_ms %v: 100-10000", v)
		}
		c.Timeout = time.Duration(v) * time.Millisecond
	}
	return c, nil
}

// ClientConfig is the client's configuration for these settings.
func (g *GatewayConfig) ClientConfig() Config {
	if g.Transport == "serial" {
		return Config{Address: g.Device, Serial: true, Baud: g.Baud, Timeout: g.Timeout}
	}
	return Config{Address: net.JoinHostPort(g.Host, strconv.Itoa(g.Port)), Baud: g.Baud, Timeout: g.Timeout}
}

// PointRef is what a tag reads: a meter (primary address 0-250, or its
// eight-digit secondary address) and a record of its answer.
type PointRef struct {
	Primary   int    // -1 with a secondary address
	Secondary string // "" with a primary address
	Record    int
}

var codeRE = regexp.MustCompile(`^\s*([0-9]{1,3}|[0-9]{8})\s*/\s*([0-9]{1,3})\s*$`)

// ParsePointRef reads a tag code: "5/0" (primary 5, record 0) or
// "12345678/3" (secondary address, record 3).
func ParsePointRef(code string) (PointRef, error) {
	m := codeRE.FindStringSubmatch(code)
	if m == nil {
		return PointRef{}, fmt.Errorf("tag code %q: want meter/record, e.g. 5/0 or 12345678/0", code)
	}
	rec, _ := strconv.Atoi(m[2])
	if len(m[1]) == 8 {
		return PointRef{Primary: -1, Secondary: m[1], Record: rec}, nil
	}
	p, _ := strconv.Atoi(m[1])
	if p > MaxPrimary {
		return PointRef{}, fmt.Errorf("tag code %q: primary address 0-250", code)
	}
	return PointRef{Primary: p, Record: rec}, nil
}

// Meter is the meter part of the code: "5" or "12345678".
func (r PointRef) Meter() string {
	if r.Primary < 0 {
		return r.Secondary
	}
	return strconv.Itoa(r.Primary)
}
