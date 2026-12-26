// Package modbus speaks Modbus with the devices of a gateway: over TCP, over
// a serial line, and with the frames of the serial line inside TCP, which is
// what a converter in transparent mode gives.
package modbus

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Table is one of the four tables of a device: the function that reads it is
// its number.
type Table byte

// The tables.
const (
	Coils Table = iota + 1
	Discrete
	Holding
	Input
)

func (t Table) String() string {
	return [...]string{"", "coil", "discrete input", "holding register", "input register"}[t]
}

// bits says whether the table holds bits, not registers.
func (t Table) bits() bool { return t == Coils || t == Discrete }

const (
	// tableSize is how many places a table has.
	tableSize = 65536
	// maxText is the longest text one request can write (FC16: 123 registers).
	maxText = 246
)

// Address is a place in a device.
type Address struct {
	// Unit is the device on the line, -1 for the gateway's own.
	Unit  int
	Table Table
	// Number is the one on the wire: the first of a table is 0.
	Number int
	// Part is what follows the dot, -1 if nothing does: the bit of a register
	// (0 the least significant) for a BOOL, the characters of a STRING.
	Part int
}

var (
	reAddress = regexp.MustCompile(`^(?:(\d{1,3})/)?(HR|IR|CO|DI)?(\d{1,6})(?:\.(\d{1,3}))?$`)
	prefixes  = map[string]Table{"HR": Holding, "IR": Input, "CO": Coils, "DI": Discrete}
	leading   = map[int]Table{0: Coils, 1: Discrete, 3: Input, 4: Holding}
)

// ParseAddress reads an address as the manuals of the devices write it:
//
//	40001 400001 HR1    the first holding register
//	30001 300001 IR1    the first input register
//	10001 100001 DI1    the first discrete input
//	00001 000001 1 CO1  the first coil
//	3/40001             the same register in unit 3 of the line
//	40010.3             bit 3 of a register
//	40100.20            a text of 20 characters
//
// zeroBased is the gateway's: the first of each table is then 0, and those
// above are 40000, HR0 and so on.
func ParseAddress(text string, zeroBased bool) (Address, error) {
	bad := func(format string, args ...interface{}) (Address, error) {
		return Address{}, fmt.Errorf("%q is not a Modbus address: "+format, append([]interface{}{text}, args...)...)
	}
	m := reAddress.FindStringSubmatch(strings.ToUpper(strings.TrimSpace(text)))
	if m == nil {
		return bad("write it as 40001, 30001, 10001, 00001, HR1, IR1, DI1, CO1; 3/40001 for unit 3, 40010.3 for a bit, 40100.20 for a text of 20 characters")
	}
	a := Address{Unit: -1, Part: -1}
	if m[1] != "" {
		if a.Unit, _ = strconv.Atoi(m[1]); a.Unit > 255 {
			return bad("the units go from 0 to 255")
		}
	}
	if m[4] != "" {
		a.Part, _ = strconv.Atoi(m[4])
	}
	number, _ := strconv.Atoi(m[3])
	last := tableSize
	if m[2] != "" {
		a.Table = prefixes[m[2]]
	} else {
		// The first of the five or six digits is the table; the zeros in front
		// of a coil are often left out.
		table := 100000
		if len(m[3]) < 6 {
			table, last = 10000, 9999
		}
		var ok bool
		if a.Table, ok = leading[number/table]; !ok {
			return bad("the first digit says the table: 0 coils, 1 discrete inputs, 3 input registers, 4 holding registers")
		}
		number %= table
	}
	first := 1
	if zeroBased {
		first = 0
		last = min(last, tableSize-1)
	}
	if number < first || number > last {
		if number == 0 {
			return bad("the first of a table is number 1 on this gateway (it is 0 on one with zero-based addresses)")
		}
		return bad("the numbers of a table go from %d to %d here", first, last)
	}
	a.Number = number - first
	return a, nil
}

// Check says whether an address can hold a value of a data type.
func (a *Address) Check(dt models.DataType) error {
	switch {
	case a.Table.bits():
		if dt.Kind != models.KindBool {
			return fmt.Errorf("the address is a %s, which holds a BOOL and not a %s; registers are 4xxxx (HR) and 3xxxx (IR)", a.Table, dt.Name)
		}
		if a.Part >= 0 {
			return fmt.Errorf("a %s has no bits: take away .%d", a.Table, a.Part)
		}
	case dt.Kind == models.KindBool:
		if a.Part < 0 {
			return fmt.Errorf("a BOOL in a register needs its bit, 0 to 15: 40010.3")
		}
		if a.Part > 15 {
			return fmt.Errorf("the bits of a register are 0 to 15")
		}
	case dt.Kind == models.KindString:
		if a.Part < 1 || a.Part > maxText {
			return fmt.Errorf("a STRING needs its length, 1 to %d characters: 40100.20", maxText)
		}
	case a.Part >= 0:
		return fmt.Errorf("the address is a bit of a register, which holds a BOOL and not a %s", dt.Name)
	}
	if n := a.registers(dt); a.Number+n > tableSize {
		return fmt.Errorf("a %s takes %d registers, and the table ends before", dt.Name, n)
	}
	return nil
}

// registers is how many places a value takes, from Number on.
func (a *Address) registers(dt models.DataType) int {
	if dt.Kind == models.KindString {
		return (a.Part + 1) / 2
	}
	return dt.Registers()
}

// ReadOnly says why an address cannot be written, or "".
func (a *Address) ReadOnly() string {
	if a.Table == Input || a.Table == Discrete {
		return fmt.Sprintf("a %s is read-only: Modbus has no function to write it", a.Table)
	}
	return ""
}

// CheckAddress checks a tag's address against its type, for whoever is
// configuring it.
func CheckAddress(address string, dt models.DataType, zeroBased bool) error {
	a, err := ParseAddress(address, zeroBased)
	if err != nil {
		return err
	}
	return a.Check(dt)
}
