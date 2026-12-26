package modbus

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Config is how to reach the devices of a gateway.
type Config struct {
	Host string // and Port, unless the line is a serial one
	Port int
	// Device is the serial port, "" over the network.
	Device   string
	Baud     int
	DataBits int
	StopBits int
	Parity   string // N, E or O
	// RTU says that the frames are those of the serial line: unit, function,
	// data, CRC.
	RTU bool

	// Unit is the device of the addresses that do not name one.
	Unit byte
	// Order is the byte order of the tags that do not have their own.
	Order string
	// MaxRegisters is the most a device gives in one answer (coils and
	// discrete inputs: sixteen for each register), MaxGap the registers nobody
	// asked for that a request may read to be one instead of two.
	MaxRegisters int
	MaxGap       int
	// WriteFunction is the one the devices want: 6 (a register or a coil at a
	// time), 16 (always the function for many), 0 whichever is right.
	WriteFunction int
	Timeout       time.Duration
}

// ParseConfig reads a gateway's connection_config.
//
//nolint:gocyclo // one setting after the other, each with its message
func ParseConfig(m map[string]interface{}) (Config, error) {
	c := Config{Port: 502, Unit: 1, Baud: 19200, DataBits: 8, Parity: "N", Order: "ABCD", MaxRegisters: maxRegisters, MaxGap: 10}
	text := func(key string) string {
		switch v := m[key].(type) {
		case nil:
			return ""
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64) // Sprint writes a million as 1e+06
		default:
			return strings.TrimSpace(fmt.Sprint(v))
		}
	}
	serial := false
	switch v := strings.ToLower(text("transport")); v {
	case "", "tcp":
	case "rtu":
		serial, c.RTU = true, true
	case "rtuovertcp":
		c.RTU = true
	default:
		return c, fmt.Errorf("transport must be tcp, rtu (a serial line) or rtuovertcp (a serial line behind a converter in transparent mode), not %q", v)
	}
	// Over the network a device answers to any number, 0 and 255 included. On
	// the line 0 is all the devices at once, and nobody answers.
	units, timeout := [2]int{0, 255}, 3000
	if c.RTU {
		units = [2]int{1, 247}
	}
	if serial {
		timeout = 1000
	}
	unit, ms := int(c.Unit), timeout
	for _, f := range []struct {
		key    string
		to     *int
		lo, hi int
	}{
		{"port", &c.Port, 1, 65535},
		{"slave_id", &unit, units[0], units[1]},
		{"baud_rate", &c.Baud, 300, 4000000},
		{"data_bits", &c.DataBits, 8, 8},
		{"stop_bits", &c.StopBits, 1, 2},
		{"max_registers", &c.MaxRegisters, 1, maxRegisters},
		{"max_gap", &c.MaxGap, 0, maxRegisters},
		{"timeout_ms", &ms, 50, 60000},
	} {
		v := text(f.key)
		if v == "" {
			continue
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < f.lo || n > f.hi {
			if f.lo == f.hi {
				return c, fmt.Errorf("%s must be %d on a Modbus RTU line, not %s", f.key, f.lo, v)
			}
			return c, fmt.Errorf("%s must be a number from %d to %d, not %s", f.key, f.lo, f.hi, v)
		}
		*f.to = n
	}
	c.Unit, c.Timeout = byte(unit), time.Duration(ms)*time.Millisecond
	switch v := strings.ToUpper(text("parity")); v {
	case "", "N", "NONE":
	case "E", "EVEN":
		c.Parity = "E"
	case "O", "ODD":
		c.Parity = "O"
	default:
		return c, fmt.Errorf("parity must be N (none), E (even) or O (odd), not %q", v)
	}
	// A character on the line is always eleven bits: without the parity there
	// are two stop bits.
	if c.StopBits == 0 {
		if c.StopBits = 1; c.Parity == "N" {
			c.StopBits = 2
		}
	}
	if v := strings.ToUpper(text("byte_order")); v != "" {
		if c.Order = v; !validOrder(v) {
			return c, fmt.Errorf("byte_order must be one of %s, not %q", strings.Join(models.ByteOrders, ", "), v)
		}
	}
	switch v := strings.ToLower(text("write_function")); v {
	case "", "auto":
	case "6":
		c.WriteFunction = funcWriteRegister
	case "16":
		c.WriteFunction = funcWriteRegisters
	default:
		return c, fmt.Errorf("write_function must be 6, 16 or auto, not %q", v)
	}
	if serial {
		if c.Device = text("device"); c.Device == "" {
			return c, fmt.Errorf("the serial port is missing (device), for example /dev/ttyUSB0")
		}
		return c, nil
	}
	if c.Host = text("host"); c.Host == "" {
		return c, fmt.Errorf("the device's address is missing (host)")
	}
	return c, nil
}

func validOrder(v string) bool {
	for _, o := range models.ByteOrders {
		if v == o {
			return true
		}
	}
	return false
}

// Addr is where the connection goes: host and port, or the serial port.
func (c *Config) Addr() string {
	if c.Device != "" {
		return c.Device
	}
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// Check says whether an item can be asked for on this gateway.
func (c *Config) Check(it *Item) error {
	if c.RTU && it.Unit >= 0 && (it.Unit < 1 || it.Unit > 247) {
		return fmt.Errorf("the units of a serial line go from 1 to 247, not %d", it.Unit)
	}
	if n := it.registers(); !it.Table.bits() && n > c.MaxRegisters {
		return fmt.Errorf("it takes %d registers, and the devices of this gateway give %d at a time (max_registers)", n, c.MaxRegisters)
	}
	return nil
}
