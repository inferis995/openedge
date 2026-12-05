package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
)

type bacnetConfig = bacnet.GatewayConfig

func parseConfig(m map[string]interface{}) (bacnetConfig, error) { return bacnet.ParseGatewayConfig(m) }

// Quality, as every driver publishes it: 0 good, 1 uncertain, 2 bad.
const (
	qualityGood      = 0
	qualityUncertain = 1
	qualityBad       = 2
)

// qualityOf reads BACnet status flags (in-alarm, fault, overridden,
// out-of-service): a point in fault is bad, one out of service — its value
// set by hand, not measured — or overridden is uncertain. In alarm is not a
// quality: the value is what it is.
func qualityOf(flags interface{}) int {
	bits, ok := flags.(bacnet.BitString)
	if !ok {
		return qualityGood
	}
	if len(bits) > 1 && bits[1] {
		return qualityBad
	}
	if len(bits) > 3 && bits[3] || len(bits) > 2 && bits[2] {
		return qualityUncertain
	}
	return qualityGood
}

// tagValue converts what a device sent into the tag's data type.
func tagValue(v interface{}, dataType string) (interface{}, error) {
	var f float64
	var isNum bool
	switch x := v.(type) {
	case float32:
		// The shortest decimal that is this float32: 18.3, not
		// 18.299999237060547.
		f, _ = strconv.ParseFloat(strconv.FormatFloat(float64(x), 'g', -1, 32), 64)
		isNum = true
	case float64:
		f, isNum = x, true
	case uint64:
		f, isNum = float64(x), true
	case int64:
		f, isNum = float64(x), true
	case bacnet.Enumerated:
		f, isNum = float64(x), true
	case bool:
		if x {
			f = 1
		}
		isNum = true
	case string:
		if dataType == "STRING" {
			return x, nil
		}
		p, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return nil, fmt.Errorf("text %q is not a number", x)
		}
		f, isNum = p, true
	case nil:
		return nil, fmt.Errorf("the device holds no value (null)")
	}
	if !isNum {
		if dataType == "STRING" {
			return fmt.Sprint(v), nil
		}
		return nil, fmt.Errorf("a %T is not a %s", v, dataType)
	}
	switch dataType {
	case "BOOL":
		return f != 0, nil
	case "INT", "DINT":
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("%v is not an integer", f)
		}
		return int64(math.Round(f)), nil
	case "STRING":
		return strconv.FormatFloat(f, 'g', -1, 64), nil
	}
	return f, nil
}
