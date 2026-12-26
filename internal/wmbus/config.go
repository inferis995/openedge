package wmbus

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/connconfig"
	"github.com/ralph/industrial-edge-middleware/internal/mbus"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Config is where a receiver is and what it listens to.
type Config struct {
	Device string // the serial port
	Host   string // in place of it, a serial server on the network
	Port   int
	Baud   int
	Mode   string // T1, C1 or S1
	// MaxMeters are the meters nobody configured that are remembered: the
	// radio hears those of the neighbors too.
	MaxMeters int
	// Zone is where the meters' clocks are set.
	Zone *time.Location
}

func (c *Config) address() string {
	if c.Device != "" {
		return c.Device
	}
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// ParseGatewayConfig reads a gateway's connection_config.
func ParseGatewayConfig(m map[string]interface{}) (Config, error) {
	r := connconfig.Reader{Map: m}
	c := Config{Baud: r.Number("baud", 57600, 1200, 921600), MaxMeters: r.Number("max_meters", 500, 1, 10000),
		Mode: strings.ToUpper(strings.TrimSpace(r.Text("mode")))}
	device, host, zone := strings.TrimSpace(r.Text("device")), strings.TrimSpace(r.Text("host")), r.Text("time_zone")
	transport := strings.ToLower(strings.TrimSpace(r.Text("transport")))
	stick := strings.ToLower(strings.TrimSpace(r.Text("stick")))
	if transport == "tcp" {
		c.Port = r.Number("port", 0, 1, 65535)
	}
	if c.Mode == "" {
		c.Mode = "T1"
	}
	_, known := modes[c.Mode]
	switch {
	case r.Err != nil:
		return c, r.Err
	case !known:
		return c, fmt.Errorf("mode must be T1, C1 or S1, not %q", c.Mode)
	case stick != "" && stick != "im871a":
		return c, fmt.Errorf("stick must be im871a, not %q: the other receivers speak another language", stick)
	case transport != "" && transport != "tcp" && transport != "serial":
		return c, fmt.Errorf("transport must be serial or tcp, not %q", transport)
	case transport != "tcp" && !strings.HasPrefix(device, "/dev/"):
		return c, errors.New("the serial port of the receiver is missing (device), e.g. /dev/ttyUSB0")
	case transport != "tcp":
		c.Device = device
	case host == "" || c.Port == 0:
		return c, errors.New("the address of the serial server is missing (host and port)")
	case strings.ContainsAny(host, " /:") && net.ParseIP(host) == nil:
		return c, fmt.Errorf("host must be an address or a name, without the port, not %q", host)
	default:
		c.Host = host
	}
	var err error
	c.Zone, err = mbus.ParseZone(zone)
	return c, err
}

var number = regexp.MustCompile(`^\s*[0-9]{8}\s*/`)

// ParsePointRef reads a tag's address: "12345678/0413" is the record with the
// header 04 13 of the meter with that number, "12345678/0" the first record of
// its telegrams.
func ParsePointRef(address string) (mbus.PointRef, error) {
	if !number.MatchString(address) {
		return mbus.PointRef{}, fmt.Errorf("address %q: write meter/record: the meter by the eight digits of its number, "+
			"the record by its DIF and VIF (12345678/0413) or by its place from 0 (12345678/0)", address)
	}
	return mbus.ParsePointRef(address)
}

// CheckAddress checks a tag's address against its type, for whoever is
// configuring it.
func CheckAddress(address string, dt models.DataType) error {
	ref, err := ParsePointRef(address)
	if err != nil {
		return err
	}
	return ref.Check(dt)
}

// ParseKey reads a meter's AES-128 key: 32 hexadecimal digits, with spaces,
// colons or dashes between them if one likes.
func ParseKey(s string) ([]byte, error) {
	key, err := hex.DecodeString(strings.NewReplacer(" ", "", ":", "", "-", "").Replace(strings.TrimSpace(s)))
	if err != nil || len(key) != 16 {
		return nil, errors.New("the key of a meter is 32 hexadecimal digits")
	}
	return key, nil
}
