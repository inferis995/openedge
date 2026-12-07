package dnp3

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// PointRef is a tag's code: "group/index[:option][>index]".
//
//	1/0           binary input 0 (static g1, events g2)
//	3/2           double-bit input 2 (g3, g4)
//	10/4          binary output status 4; a write sends a CROB to index 4
//	12/7          a command-only CROB at index 7 (latch on/off by default)
//	20/0, 21/0    counter, frozen counter
//	30/5          analog input 5
//	40/1:float    analog output status 1; a write sends g41v3 (float)
//	41/3:int16    a command-only analog output (g41v2)
//	1/0>12/0      breaker state at binary input 0, commanded with the CROB at 0
//	1/0:trip_close>0  the same, trip/close pulses
//
// A CROB's option: latch (default: LATCH_ON for true, LATCH_OFF for
// false), pulse (PULSE_ON for true, PULSE_OFF for false), trip_close
// (CLOSE for true, TRIP for false, both PULSE_ON). An analog output's:
// int32 (default for INT and DINT tags), int16, float (default for REAL),
// double.
type PointRef struct {
	Type   PointType // what the tag reads; 0 for a command-only point
	Index  uint32
	Option string
	// Command is the output a write sends: 12 (CROB) or 41 (analog), with
	// its index; 0 when the tag takes no command.
	CommandGroup byte
	CommandIndex uint32
}

var crobOptions = map[string]bool{"latch": true, "pulse": true, "trip_close": true}
var aoOptions = map[string]bool{"int32": true, "int16": true, "float": true, "double": true}

// ParsePointRef reads a tag code.
//
//nolint:gocyclo // every form of a code, each with its own error
func ParsePointRef(code string) (PointRef, error) {
	var r PointRef
	s := strings.TrimSpace(code)
	cmd := ""
	if i := strings.IndexByte(s, '>'); i >= 0 {
		s, cmd = strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+1:])
	}
	if i := strings.IndexByte(s, ':'); i >= 0 {
		r.Option = strings.ToLower(strings.TrimSpace(s[i+1:]))
		s = s[:i]
	}
	parts := strings.Split(s, "/")
	if len(parts) != 2 {
		return r, fmt.Errorf("%q: the code is group/index, e.g. 1/0 or 30/5", code)
	}
	g, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil {
		return r, fmt.Errorf("%q: group", code)
	}
	idx, err := strconv.ParseUint(strings.TrimSpace(parts[1]), 10, 16)
	if err != nil {
		return r, fmt.Errorf("%q: index 0-65535", code)
	}
	r.Index = uint32(idx)
	switch g {
	case 1, 3, 10, 20, 21, 30, 40:
		r.Type = PointType(g)
	case 12, 41:
		r.CommandGroup, r.CommandIndex = byte(g), r.Index
	default:
		return r, fmt.Errorf("%q: group %d is not 1, 3, 10, 12, 20, 21, 30, 40 or 41", code, g)
	}
	switch r.Type {
	case BinaryOutput:
		r.CommandGroup, r.CommandIndex = 12, r.Index
	case AnalogOutput:
		r.CommandGroup, r.CommandIndex = 41, r.Index
	}
	if cmd != "" {
		ci := cmd
		if j := strings.IndexByte(cmd, '/'); j >= 0 {
			cg := strings.TrimSpace(cmd[:j])
			ci = cmd[j+1:]
			switch cg {
			case "12", "41":
				r.CommandGroup = byte(map[string]int{"12": 12, "41": 41}[cg])
			default:
				return r, fmt.Errorf("%q: a command goes to group 12 (CROB) or 41 (analog output)", code)
			}
		} else {
			switch r.Type {
			case BinaryInput, DoubleBitInput, BinaryOutput:
				r.CommandGroup = 12
			case AnalogInput, AnalogOutput:
				r.CommandGroup = 41
			default:
				return r, fmt.Errorf("%q: a %s takes no command", code, r.Type)
			}
		}
		n, err := strconv.ParseUint(strings.TrimSpace(ci), 10, 16)
		if err != nil {
			return r, fmt.Errorf("%q: the command index after > is 0-65535", code)
		}
		r.CommandIndex = uint32(n)
	}
	if r.Option != "" {
		ok := (r.CommandGroup == 12 && crobOptions[r.Option]) || (r.CommandGroup == 41 && aoOptions[r.Option])
		if !ok {
			return r, fmt.Errorf("%q: option %q (a CROB takes latch, pulse or trip_close; an analog output int32, int16, float or double)", code, r.Option)
		}
	}
	return r, nil
}

// Code writes the ref back.
func (r PointRef) Code() string {
	var s string
	if r.Type == 0 {
		s = fmt.Sprintf("%d/%d", r.CommandGroup, r.CommandIndex)
	} else {
		s = fmt.Sprintf("%d/%d", byte(r.Type), r.Index)
	}
	if r.Option != "" {
		s += ":" + r.Option
	}
	implied := r.Type == 0 || (r.Type == BinaryOutput && r.CommandGroup == 12 && r.CommandIndex == r.Index) ||
		(r.Type == AnalogOutput && r.CommandGroup == 41 && r.CommandIndex == r.Index)
	if r.CommandGroup != 0 && !implied {
		s += fmt.Sprintf(">%d/%d", r.CommandGroup, r.CommandIndex)
	}
	return s
}

// Key is the point a measurement updates.
func (r PointRef) Key() uint64 { return uint64(r.Type)<<32 | uint64(r.Index) }

// MeasurementKey is Key for a measurement.
func MeasurementKey(t PointType, index uint32) uint64 { return uint64(t)<<32 | uint64(index) }

// Writable says a write has an output to go to.
func (r PointRef) Writable() bool { return r.CommandGroup != 0 }

// CROBFor is the CROB a write of v sends.
func (r PointRef) CROBFor(v interface{}, pulseMs uint32) (CROB, error) {
	on, err := boolValue(v)
	if err != nil {
		return CROB{}, err
	}
	c := CROB{Count: 1, OnMs: pulseMs}
	switch r.Option {
	case "pulse":
		c.Code = OpPulseOff
		if on {
			c.Code = OpPulseOn
		}
	case "trip_close":
		c.Code = OpPulseOn | TccTrip
		if on {
			c.Code = OpPulseOn | TccClose
		}
	default:
		c.Code, c.OnMs = OpLatchOff, 0
		if on {
			c.Code = OpLatchOn
		}
	}
	return c, nil
}

// AnalogVariation is the g41 variation a write sends.
func (r PointRef) AnalogVariation(dataType string) byte {
	switch r.Option {
	case "int32":
		return 1
	case "int16":
		return 2
	case "float":
		return 3
	case "double":
		return 4
	}
	if strings.EqualFold(dataType, "REAL") {
		return 3
	}
	return 1
}

func boolValue(v interface{}) (bool, error) {
	switch x := v.(type) {
	case bool:
		return x, nil
	case float64:
		if x == 0 || x == 1 {
			return x == 1, nil
		}
	case int:
		if x == 0 || x == 1 {
			return x == 1, nil
		}
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "true", "1", "on", "close":
			return true, nil
		case "false", "0", "off", "trip":
			return false, nil
		}
	}
	return false, fmt.Errorf("a CROB takes true or false, not %v", v)
}

// AnalogValue reads a write's value as a number.
func AnalogValue(v interface{}) (float64, error) {
	switch x := v.(type) {
	case float64:
		return x, nil
	case int:
		return float64(x), nil
	case bool:
		if x {
			return 1, nil
		}
		return 0, nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err == nil && !math.IsNaN(f) {
			return f, nil
		}
	}
	return 0, fmt.Errorf("an analog output takes a number, not %v", v)
}

// Quality, as every driver publishes it.
const (
	QualityGood      = 0
	QualityUncertain = 1
	QualityBad       = 2
)

// QualityOf maps a point's flags: not online or communication lost is bad;
// restart (not updated since), forced, over range, reference error,
// chatter filter, rollover, discontinuity are uncertain.
func QualityOf(m *Measurement) int {
	if !m.HasFlag {
		return QualityGood
	}
	if m.Flags&FlagOnline == 0 || m.Flags&FlagCommLost != 0 {
		return QualityBad
	}
	mask := byte(FlagRestart | FlagRemoteForced | FlagLocalForced | FlagChatterOrOver)
	if m.Type == Counter || m.Type == FrozenCounter || m.Type == AnalogInput || m.Type == AnalogOutput {
		mask |= FlagDiscOrRefErr
	}
	if m.Flags&mask != 0 {
		return QualityUncertain
	}
	if m.Type == DoubleBitInput && (m.Value == 0 || m.Value == 3) {
		return QualityBad // intermediate or indeterminate
	}
	return QualityGood
}

// FlagNames spells the flags out (for the point list).
func FlagNames(m *Measurement) string {
	if !m.HasFlag {
		return ""
	}
	var f []string
	names := []string{"ONLINE", "RESTART", "COMM_LOST", "REMOTE_FORCED", "LOCAL_FORCED", "", "", ""}
	switch m.Type {
	case BinaryInput, DoubleBitInput:
		names[5] = "CHATTER_FILTER"
	case Counter, FrozenCounter:
		names[5], names[6] = "ROLLOVER", "DISCONTINUITY"
	case AnalogInput, AnalogOutput:
		names[5], names[6] = "OVER_RANGE", "REFERENCE_ERR"
	}
	for i, n := range names {
		if n != "" && m.Flags&(1<<i) != 0 {
			f = append(f, n)
		}
	}
	return strings.Join(f, ",")
}

// DataTypeFor is the OpenEdge data type that holds a point type.
func DataTypeFor(t PointType) string {
	switch t {
	case BinaryInput, BinaryOutput:
		return "BOOL"
	case DoubleBitInput:
		return "INT"
	case Counter, FrozenCounter:
		return "DINT"
	}
	return "REAL"
}

// TagValue is the value a tag of dataType holds: a double-bit input is
// its state 0-3 (1 off, 2 on), true when on as BOOL.
func TagValue(m *Measurement, dataType string) interface{} {
	switch strings.ToUpper(dataType) {
	case "BOOL":
		if m.Type == DoubleBitInput {
			return m.Value == 2
		}
		return m.Value != 0
	case "STRING":
		return strconv.FormatFloat(m.Value, 'f', -1, 64)
	}
	return m.Value
}
