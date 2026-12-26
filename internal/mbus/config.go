package mbus

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/connconfig"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Config is how to reach a bus.
type Config struct {
	Host   string
	Port   int
	Device string // the serial port, in place of Host
	Baud   int
	// Timeout is how long a meter has to start answering; the answer then has
	// the time it takes at the speed of the bus.
	Timeout time.Duration
	// Zone is where the meters' clocks are set.
	Zone *time.Location
}

func (c *Config) address() string { return net.JoinHostPort(c.Host, strconv.Itoa(c.Port)) }

var bauds = []int{300, 600, 1200, 2400, 4800, 9600, 19200, 38400}

// ParseGatewayConfig reads a gateway's connection_config.
func ParseGatewayConfig(m map[string]interface{}) (Config, error) {
	r := connconfig.Reader{Map: m}
	c := Config{Port: r.Number("port", 10001, 1, 65535), Baud: r.Number("baud", 2400, 300, 38400)}
	// A meter answers within 330 bits and 50 ms; a converter on the network
	// adds its own.
	usual := max(1000, 330*1000/max(c.Baud, 300)+550)
	c.Timeout = time.Duration(r.Number("timeout_ms", usual, 100, 10000)) * time.Millisecond
	host, device, zone := strings.TrimSpace(r.Text("host")), strings.TrimSpace(r.Text("device")), r.Text("time_zone")
	transport := strings.ToLower(strings.TrimSpace(r.Text("transport")))
	switch {
	case r.Err != nil:
		return c, r.Err
	case !slices.Contains(bauds, c.Baud):
		return c, fmt.Errorf("baud must be 300, 600, 1200, 2400, 4800, 9600, 19200 or 38400, not %d", c.Baud)
	case transport != "" && transport != "tcp" && transport != "serial":
		return c, fmt.Errorf("transport must be tcp or serial, not %q", transport)
	case transport == "serial" && !strings.HasPrefix(device, "/dev/"):
		return c, errors.New("the serial port of the level converter is missing (device), e.g. /dev/ttyUSB0")
	case transport == "serial":
		c.Device = device
	case host == "":
		return c, errors.New("the address of the level converter is missing (host)")
	case strings.ContainsAny(host, " /:") && net.ParseIP(host) == nil:
		return c, fmt.Errorf("host must be an address or a name, without the port, not %q", host)
	default:
		c.Host = host
	}
	var err error
	c.Zone, err = ParseZone(zone)
	return c, err
}

// ParseZone reads the time zone of the meters' clocks.
func ParseZone(name string) (*time.Location, error) {
	zone, err := time.LoadLocation(strings.TrimSpace(name))
	if err != nil {
		return nil, fmt.Errorf("time_zone must be the name of a time zone, as Europe/Rome, not %q", name)
	}
	return zone, nil
}

// Meter is how a meter is called: by its primary address, 0 to 250, or by its
// secondary one, the eight digits of its identification number.
type Meter struct {
	Primary   int // -1 with a secondary address
	Secondary string
}

func (m Meter) String() string {
	if m.Secondary != "" {
		return m.Secondary
	}
	return strconv.Itoa(m.Primary)
}

// PointRef is what a tag reads: a record of a meter, by its place in the
// answer or, if Key is set, by its header.
type PointRef struct {
	Meter
	Record int
	Key    string
}

var addressForm = regexp.MustCompile(`^([0-9]{1,3}|[0-9]{8})\s*/\s*([0-9]{1,3}|[0-9A-F]{4,})$`)

// ParsePointRef reads a tag's address: "5/0" is the first record of the meter
// at the primary address 5, "12345678/0413" the one whose header is 04 13 of
// the meter with that number.
func ParsePointRef(address string) (PointRef, error) {
	parts := addressForm.FindStringSubmatch(strings.ToUpper(strings.TrimSpace(address)))
	if parts == nil {
		return PointRef{}, fmt.Errorf("address %q: write meter/record: the meter by its primary address (5) or its eight digits (12345678), "+
			"the record by its place from 0 (5/0) or by its DIF and VIF (5/0413)", address)
	}
	ref := PointRef{Meter: Meter{Primary: -1, Secondary: parts[1]}}
	if len(parts[1]) < 8 {
		ref.Primary, _ = strconv.Atoi(parts[1])
		ref.Secondary = ""
	}
	if ref.Primary > MaxPrimary {
		return PointRef{}, fmt.Errorf("address %q: the primary addresses are 0 to %d", address, MaxPrimary)
	}
	if len(parts[2]) <= 3 {
		ref.Record, _ = strconv.Atoi(parts[2])
		return ref, nil
	}
	ref.Key = parts[2]
	_, err := keyType(ref.Key)
	return ref, err
}

// keyType is the type of tag for the record with a header, "" when only the
// meter's answer tells.
func keyType(key string) (string, error) {
	bad := fmt.Errorf("%s is not the header of a record: write its DIF, DIFE, VIF and VIFE bytes in hexadecimal, as 0413 or 8C1006", key)
	b, err := hex.DecodeString(key)
	if err != nil {
		return "", bad
	}
	c := &cursor{b: b}
	var r Record
	field, v := r.header(c)
	switch {
	case c.cut || c.at < len(b) || field == 0x0F:
		return "", bad
	case field == 0 || field == 8:
		return "", fmt.Errorf("the record %s carries no value", key)
	case field == 0x0D:
		return "", nil
	case v.moment:
		return "STRING", nil
	}
	return holds(field, &v), nil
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

// Check says whether a record can be the value of a data type. With the place
// alone nobody knows before the meter answers.
func (ref *PointRef) Check(dt models.DataType) error {
	if ref.Key == "" {
		return nil
	}
	want, err := keyType(ref.Key)
	switch isText := want == "STRING"; {
	case err != nil || want == "" || isText == (dt.Kind == models.KindString):
		return err
	case isText:
		return fmt.Errorf("the record %s is a date or a number of identification: the tag must be STRING, not %s", ref.Key, dt.Name)
	default:
		return fmt.Errorf("the record %s is a number: the tag must be %s or another numeric type, not %s", ref.Key, want, dt.Name)
	}
}
