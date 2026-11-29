package models

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// NormalizeWriteValue checks a value about to be written to a tag of the
// given data type and returns it in the form every driver reads: a bool for
// BOOL, a whole float64 in range for INT (16 bit) and DINT (32 bit), a finite
// float64 for REAL, a string for STRING.
//
// It runs in core-api after the engineering-unit conversion, so the value
// checked is the raw one the device will get. The drivers convert with plain
// Go casts, which wrap and truncate: 40000 to an INT became -25536, 3.7
// became 3, and a JSON null switched a coil off. Refusing here gives the
// operator the reason instead of a plant doing something else.
func NormalizeWriteValue(value interface{}, dataType string) (interface{}, error) {
	if value == nil {
		return nil, fmt.Errorf("no value to write")
	}
	switch strings.ToUpper(dataType) {
	case "BOOL":
		switch v := value.(type) {
		case bool:
			return v, nil
		case float64:
			if v == 0 || v == 1 {
				return v == 1, nil
			}
		case string:
			if b, err := strconv.ParseBool(strings.TrimSpace(v)); err == nil {
				return b, nil
			}
		}
		return nil, fmt.Errorf("%v is not a boolean (true/false, 1/0)", value)
	case "INT":
		return wholeNumber(value, math.MinInt16, math.MaxInt16, "INT")
	case "DINT":
		return wholeNumber(value, math.MinInt32, math.MaxInt32, "DINT")
	case "REAL":
		f, ok := number(value)
		if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("%v is not a number", value)
		}
		if math.Abs(f) > math.MaxFloat32 {
			return nil, fmt.Errorf("%v is out of range for REAL", value)
		}
		return f, nil
	case "STRING":
		return fmt.Sprintf("%v", value), nil
	}
	// A type this check does not know: left to the driver, as before.
	return value, nil
}

func wholeNumber(value interface{}, lo, hi float64, typ string) (interface{}, error) {
	f, ok := number(value)
	if !ok {
		return nil, fmt.Errorf("%v is not a number", value)
	}
	if math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) {
		return nil, fmt.Errorf("%v is not a whole number, as %s requires", value, typ)
	}
	if f < lo || f > hi {
		return nil, fmt.Errorf("%v is out of range for %s (%.0f..%.0f)", value, typ, lo, hi)
	}
	return f, nil
}

// number reads a JSON number, a bool (1/0) or a numeric string.
func number(value interface{}) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case int:
		return float64(v), true
	case bool:
		if v {
			return 1, true
		}
		return 0, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return f, err == nil
	}
	return 0, false
}

// DriverWrites reports whether a gateway's driver executes write commands.
// LoRaWAN devices are commanded by downlink (POST .../downlink), and the
// Redis driver only reads; a write to their tags reached no one, and the API
// answered "sent".
func DriverWrites(driverType string) bool {
	switch strings.ToUpper(driverType) {
	case "S7", "MODBUS_TCP", "MQTT", "OPC_UA":
		return true
	}
	return false
}
