// Package s7 speaks S7comm with Siemens S7 controllers (S7-300, S7-400,
// S7-1200, S7-1500, and the S7-200 and LOGO! through their TSAPs): ISO-on-TCP,
// absolute addresses.
package s7

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// The memory areas, by their code on the wire.
const (
	areaInputs   = 0x81
	areaOutputs  = 0x82
	areaMerkers  = 0x83
	areaDB       = 0x84
	areaCounters = 0x1C
	areaTimers   = 0x1D
)

// How wide the memory an address names is.
const (
	widthBit    = 'X'
	widthByte   = 'B'
	widthWord   = 'W'
	widthDouble = 'D'
	widthLong   = 'L' // 8 bytes: LINT, ULINT, LREAL
	widthString = 'S' // a STRING: maximum length, length, characters
	widthTimer  = 'T'
)

// Address is a place in the controller's memory.
type Address struct {
	Area  byte
	DB    int
	Byte  int // or the number of a timer or counter
	Bit   int
	Width byte
	// StrLen is the declared length of a string, 0 when the address does not
	// say: it is then read from the controller.
	StrLen int
}

var (
	reDB      = regexp.MustCompile(`^DB(\d+)[.,]DB([XBWDL])(\d+)(?:\.(\d+))?$`)
	reDBStr   = regexp.MustCompile(`^DB(\d+)[.,](?:DB)?S(?:TRING)?(\d+)(?:\.(\d+))?$`)
	reDirect  = regexp.MustCompile(`^(M|I|E|Q|A|V)([BWDL]?)(\d+)(?:\.(\d+))?$`)
	reCounter = regexp.MustCompile(`^(T|C|Z)(\d+)$`)
)

const (
	maxDB = 65535
	// maxByte is the highest byte the 24 bits of an address reach.
	maxByte = 1<<21 - 1
	maxStr  = 254
)

// ParseAddress reads an address as STEP 7 and TIA write it:
//
//	DB10.DBX4.0  DB10.DBB4  DB10.DBW4  DB10.DBD4  DB10.DBL4 (8 bytes)
//	DB10.STRING20.30 (a STRING[30] at byte 20; without .30 the length is
//	read from the controller)
//	M10.0 MB10 MW10 MD10 ML10; I (or E) inputs, Q (or A) outputs, V the
//	variable memory of an S7-200 or a LOGO!; T5 timers, C5 (or Z5) counters
//
// The whole text must match. A parser that took what it recognized and
// ignored the rest read "DB1.DBW10O" as DB1.DBW10, and a tag showed another
// tag's value.
//
//nolint:gocyclo // one form of address after the other
func ParseAddress(text string) (Address, error) {
	s := strings.ToUpper(strings.Join(strings.Fields(text), ""))
	s = strings.TrimPrefix(s, "%")
	bad := func(why string) (Address, error) {
		return Address{}, fmt.Errorf("%q is not an S7 address: %s", text, why)
	}
	num := func(v string, maxv int) (int, bool) {
		n, err := strconv.Atoi(v)
		return n, err == nil && n <= maxv
	}
	if m := reDBStr.FindStringSubmatch(s); m != nil {
		db, ok1 := num(m[1], maxDB)
		at, ok2 := num(m[2], maxByte)
		if !ok1 || !ok2 || db == 0 {
			return bad("the data block or the byte is out of range")
		}
		a := Address{Area: areaDB, DB: db, Byte: at, Width: widthString}
		if m[3] != "" {
			n, ok := num(m[3], maxStr)
			if !ok || n == 0 {
				return bad("a STRING holds 1 to 254 characters")
			}
			a.StrLen = n
		}
		return a, nil
	}
	if m := reCounter.FindStringSubmatch(s); m != nil {
		n, ok := num(m[2], 65535)
		if !ok {
			return bad("the number is out of range")
		}
		area := byte(areaTimers)
		if m[1] != "T" {
			area = areaCounters
		}
		return Address{Area: area, Byte: n, Width: widthTimer}, nil
	}
	a := Address{}
	var width, at, bit string
	if m := reDB.FindStringSubmatch(s); m != nil {
		db, ok := num(m[1], maxDB)
		if !ok || db == 0 {
			return bad("data blocks go from 1 to 65535")
		}
		a.Area, a.DB = areaDB, db
		width, at, bit = m[2], m[3], m[4]
	} else if m := reDirect.FindStringSubmatch(s); m != nil {
		switch m[1] {
		case "M":
			a.Area = areaMerkers
		case "I", "E":
			a.Area = areaInputs
		case "Q", "A":
			a.Area = areaOutputs
		case "V":
			a.Area, a.DB = areaDB, 1
		}
		if width, at, bit = m[2], m[3], m[4]; width == "" {
			width = "X"
		}
	} else {
		return bad("write it as DB10.DBW4, DB10.DBX4.0, MW10, I0.0, Q0.0")
	}
	n, ok := num(at, maxByte)
	if !ok {
		return bad("the byte is out of range")
	}
	a.Byte, a.Width = n, width[0]
	switch {
	case a.Width == widthBit && bit == "":
		return bad("a bit needs its number, 0 to 7: " + s + ".0")
	case a.Width == widthBit:
		if a.Bit, ok = num(bit, 7); !ok {
			return bad("the bits of a byte are 0 to 7")
		}
	case bit != "":
		return bad("only a bit has a second number")
	}
	return a, nil
}

// Check says whether an address can hold a value of a data type.
//
// A REAL on a DBW used to be read as whatever four bytes came back, and an INT
// on a DBD as its upper half: a wrong number, with good quality.
func (a *Address) Check(dt models.DataType) error {
	want := map[byte]string{widthBit: "BOOL", widthWord: "INT or UINT", widthDouble: "DINT, UDINT or REAL",
		widthLong: "LINT, ULINT or LREAL", widthString: "STRING", widthTimer: "INT, DINT or REAL",
		widthByte: "INT, UINT, DINT or UDINT (a byte, 0 to 255) or STRING"}[a.Width]
	ok := false
	switch a.Width {
	case widthBit:
		ok = dt.Kind == models.KindBool
	case widthWord:
		ok = dt.Name == "INT" || dt.Name == "UINT"
	case widthDouble:
		ok = dt.Name == "DINT" || dt.Name == "UDINT" || dt.Name == "REAL"
	case widthLong:
		ok = dt.Bits == 64
	case widthString:
		ok = dt.Kind == models.KindString
	case widthTimer:
		ok = dt.Numeric()
	case widthByte:
		ok = dt.Integer() && dt.Bits <= 32 || (dt.Kind == models.KindString && a.Area == areaDB)
	}
	if !ok {
		return fmt.Errorf("the address does not hold a %s, but %s", dt.Name, want)
	}
	return nil
}

// ReadOnly says why an address cannot be written, or "".
func (a *Address) ReadOnly() string {
	switch a.Area {
	case areaInputs:
		return "inputs are read-only: the next scan overwrites them with the state of the terminals"
	case areaTimers, areaCounters:
		return "timers and counters are the program's: they are read, not written"
	}
	return ""
}

// CheckAddress checks a tag's address against its type, for whoever is
// configuring it.
func CheckAddress(address string, dt models.DataType) error {
	a, err := ParseAddress(address)
	if err != nil {
		return err
	}
	return a.Check(dt)
}
