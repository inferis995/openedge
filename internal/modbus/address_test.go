package modbus

import (
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

func TestParseAddress(t *testing.T) {
	const one, zero = false, true
	for _, c := range []struct {
		text      string
		zeroBased bool
		want      Address
	}{
		{"40001", one, Address{-1, Holding, 0, -1}},
		{"40000", zero, Address{-1, Holding, 0, -1}},
		{"40001", zero, Address{-1, Holding, 1, -1}},
		{"49999", one, Address{-1, Holding, 9998, -1}},
		{"400001", one, Address{-1, Holding, 0, -1}},
		{"440001", one, Address{-1, Holding, 40000, -1}},
		{"440000", zero, Address{-1, Holding, 40000, -1}},
		{"465536", one, Address{-1, Holding, 65535, -1}},
		{"465535", zero, Address{-1, Holding, 65535, -1}},
		{"30010", one, Address{-1, Input, 9, -1}},
		{"340070", zero, Address{-1, Input, 40070, -1}},
		{"10001", one, Address{-1, Discrete, 0, -1}},
		{"100017", one, Address{-1, Discrete, 16, -1}},
		{"00001", one, Address{-1, Coils, 0, -1}},
		{"000001", one, Address{-1, Coils, 0, -1}},
		{"065536", one, Address{-1, Coils, 65535, -1}},
		{"1", one, Address{-1, Coils, 0, -1}},
		{"0", zero, Address{-1, Coils, 0, -1}},
		{"HR1", one, Address{-1, Holding, 0, -1}},
		{"hr100", zero, Address{-1, Holding, 100, -1}},
		{"IR65536", one, Address{-1, Input, 65535, -1}},
		{"CO5", one, Address{-1, Coils, 4, -1}},
		{"DI5", one, Address{-1, Discrete, 4, -1}},
		{" 3/40001 ", one, Address{3, Holding, 0, -1}},
		{"247/HR10.15", one, Address{247, Holding, 9, 15}},
		{"40010.3", one, Address{-1, Holding, 9, 3}},
		{"40100.20", one, Address{-1, Holding, 99, 20}},
	} {
		if got, err := ParseAddress(c.text, c.zeroBased); err != nil || got != c.want {
			t.Errorf("%q, zero-based %v: %+v, %v; want %+v", c.text, c.zeroBased, got, err, c.want)
		}
	}
	for _, c := range []struct {
		text      string
		zeroBased bool
		says      string
	}{
		{"", one, "write it as"},
		{"pippo", one, "write it as"},
		{"DB1.DBW0", one, "write it as"},
		{"40001.", one, "write it as"},
		{"40001.3.2", one, "write it as"},
		{"-40001", one, "write it as"},
		{"4 0001", one, "write it as"},
		{"49999999", one, "write it as"},
		{"300/40001", one, "0 to 255"},
		{"40000", one, "number 1 on this gateway"},
		{"400000", one, "number 1 on this gateway"},
		{"HR0", one, "number 1 on this gateway"},
		{"465537", one, "from 1 to 65536"},
		{"465536", zero, "from 0 to 65535"},
		{"HR65536", zero, "from 0 to 65535"},
		{"20001", one, "the first digit"},
		{"50001", one, "the first digit"},
		{"999999", one, "the first digit"},
	} {
		if got, err := ParseAddress(c.text, c.zeroBased); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%q, zero-based %v: %+v, %v; want an error with %q", c.text, c.zeroBased, got, err, c.says)
		}
	}
}

func TestCheckAddress(t *testing.T) {
	for _, c := range []struct{ address, types string }{
		{"40001", "INT UINT DINT UDINT LINT ULINT REAL LREAL"},
		{"30001", "INT UINT DINT UDINT LINT ULINT REAL LREAL"},
		{"40001.3", "BOOL STRING"},
		{"30001.15", "BOOL STRING"},
		{"40001.16", "STRING"},
		{"40001.246", "STRING"},
		{"40001.0", "BOOL"},
		{"40001.247", ""},
		{"00001", "BOOL"},
		{"10001", "BOOL"},
		{"00001.0", ""},
		{"465536", "INT UINT"},
		{"465535", "INT UINT DINT UDINT REAL"},
		{"465536.2", "BOOL STRING"},
		{"465536.3", "BOOL"},
	} {
		for _, name := range models.DataTypeNames() {
			dt, _ := models.ParseDataType(name)
			want := strings.Contains(" "+c.types+" ", " "+name+" ")
			if err := CheckAddress(c.address, dt, false); (err == nil) != want {
				t.Errorf("%s as %s: %v", c.address, name, err)
			}
		}
	}
}

//nolint:gocyclo // one configuration after the other
func TestParseConfig(t *testing.T) {
	parse := func(kv ...interface{}) (Config, error) {
		m := map[string]interface{}{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return ParseConfig(m)
	}
	c, err := parse("host", "10.0.0.5")
	if err != nil || c.Addr() != "10.0.0.5:502" || c.Unit != 1 || c.RTU || c.Order != "ABCD" || c.MaxRegisters != 125 || c.Timeout.Seconds() != 3 {
		t.Errorf("the defaults: %+v, %v", c, err)
	}
	// JSON numbers come as float64, those of a form often as text.
	c, err = parse("transport", "rtu", "device", "/dev/ttyUSB0", "baud_rate", float64(9600), "parity", "E", "data_bits", 8.0, "stop_bits", 1.0, "slave_id", 7.0)
	if err != nil || c.Addr() != "/dev/ttyUSB0" || !c.RTU || c.Baud != 9600 || c.Parity != "E" || c.StopBits != 1 || c.Unit != 7 {
		t.Errorf("a serial line: %+v, %v", c, err)
	}
	c, err = parse("transport", "RTU", "device", " COM3 ", "baud_rate", "115200", "parity", "odd", "data_bits", "8", "stop_bits", 2, "slave_id", "12", "port", nil)
	if err != nil || c.Device != "COM3" || c.Baud != 115200 || c.Parity != "O" || c.StopBits != 2 || c.Unit != 12 {
		t.Errorf("the values of a form: %+v, %v", c, err)
	}
	if c, err = parse("transport", "rtu", "device", "x", "parity", "none"); err != nil || c.Baud != 19200 || c.StopBits != 2 {
		t.Errorf("without parity the stop bits are 2: %+v, %v", c, err)
	}
	if c, err = parse("transport", "rtu", "device", "x", "parity", "even"); err != nil || c.StopBits != 1 {
		t.Errorf("with parity the stop bit is 1: %+v, %v", c, err)
	}
	c, err = parse("transport", "rtuovertcp", "host", "h", "port", "4001", "byte_order", "cdab", "max_registers", 60.0, "max_gap", 0.0, "write_function", 16.0, "timeout_ms", 500.0)
	if err != nil || !c.RTU || c.Port != 4001 || c.Order != "CDAB" || c.MaxRegisters != 60 || c.MaxGap != 0 || c.WriteFunction != 16 || c.Timeout.Milliseconds() != 500 {
		t.Errorf("a converter: %+v, %v", c, err)
	}
	for _, bad := range [][]interface{}{
		{},
		{"host", " "},
		{"host", "h", "transport", "udp"},
		{"host", "h", "port", 0},
		{"host", "h", "port", 502.5},
		{"host", "h", "port", 70000.0},
		{"host", "h", "slave_id", 256.0},
		{"host", "h", "slave_id", "uno"},
		{"host", "h", "transport", "rtuovertcp", "slave_id", 0.0},
		{"host", "h", "byte_order", "ABDC"},
		{"host", "h", "max_registers", 126.0},
		{"host", "h", "write_function", 5.0},
		{"host", "h", "timeout_ms", 1.0},
		{"transport", "rtu"},
		{"transport", "rtu", "device", "x", "data_bits", 7.0},
		{"transport", "rtu", "device", "x", "stop_bits", 3.0},
		{"transport", "rtu", "device", "x", "parity", "mark"},
	} {
		if c, err := parse(bad...); err == nil {
			t.Errorf("%v was accepted: %+v", bad, c)
		} else if len(bad) > 0 {
			t.Logf("%v: %v", bad, err)
		}
	}
}
