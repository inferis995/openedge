package lorawan

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/decoder"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// A tag's address is device/field. The device is its name (its ID on The
// Things Stack) or its DevEUI, or * for whichever speaks. The field is one of
// the decoded payload, as temperature, probe.t or history[0].t (a path as
// decoder.ParsePath reads it); or, after an @, one of the data every device
// has, whatever it measures.

// Any is the device of a tag that takes the values of all.
const Any = "*"

// radio are the fields after an @: the numbers they go from and to, and the
// type that suits them.
var radio = map[string]struct {
	min, max float64
	use      string
}{
	"rssi":     {-200, 0, "REAL"},
	"snr":      {-50, 50, "REAL"},
	"gateways": {0, 1000, "INT"},
	"f_cnt":    {0, math.MaxUint32, "UDINT"},
	"f_port":   {0, 255, "INT"},
	"battery":  {0, 100, "REAL"},
	"margin":   {-32, 31, "INT"},
	"payload":  {use: "STRING"},
}

// CheckAddress says what is wrong with a tag's address, or nil.
func CheckAddress(address string, dt models.DataType) error {
	// A device's name may contain a slash, and so may a field: only a radio
	// field says where it begins.
	i := strings.Index(address, "/@")
	if i < 0 {
		i = strings.IndexByte(address, '/')
	}
	if i <= 0 || i == len(address)-1 {
		return fmt.Errorf("%q is not device/field, as sensor-01/temperature, 24e124136b502217/probe.t or sensor-01/@rssi", address)
	}
	device, field := address[:i], address[i+1:]
	if strings.TrimSpace(device) != device || strings.TrimSpace(field) != field {
		return errors.New("there is a space next to the slash")
	}
	name, isRadio := strings.CutPrefix(field, "@")
	if !isRadio {
		if _, err := decoder.ParsePath(field); err != nil {
			return fmt.Errorf(`%q is not a field, as temperature, probe.t or history[0].t; a dot, a [ or a \ that is part of a name has a \ before it`, field)
		}
		return nil
	}
	r, ok := radio[name]
	if !ok {
		names := make([]string, 0, len(radio))
		for n := range radio {
			names = append(names, "@"+n)
		}
		slices.Sort(names)
		return fmt.Errorf("there is no @%s: the data of the radio are %s", name, strings.Join(names, ", "))
	}
	switch {
	case r.use == "STRING" && dt.Kind != models.KindString:
		return fmt.Errorf("@%s is a text: its type is STRING", name)
	case r.use != "STRING" && (!dt.Numeric() || dt.Min > r.min || dt.Max < r.max):
		return fmt.Errorf("@%s goes from %.0f to %.0f and a %s does not hold it: use %s", name, r.min, r.max, dt.Name, r.use)
	}
	return nil
}

// Suggest is a type for a new tag on a field, given one of its values.
func Suggest(field string, value interface{}) string {
	if name, ok := strings.CutPrefix(field, "@"); ok && radio[name].use != "" {
		return radio[name].use
	}
	if n, ok := value.(json.Number); ok {
		value = number(n)
	}
	switch v := value.(type) {
	case bool:
		return "BOOL"
	case string:
		return "STRING"
	default:
		// A whole number today may have decimals tomorrow.
		if f, ok := models.Number(v); ok && math.Abs(f) > 1<<24 {
			return "LREAL"
		}
		return "REAL"
	}
}

// Field is the part of an address after the device, when the device is the one
// the event is about.
func (e *Event) Field(address string) (string, bool) {
	for _, d := range []string{e.EUI, e.Device, Any} {
		if n := len(d); n > 0 && len(address) > n+1 && address[n] == '/' && strings.EqualFold(address[:n], d) {
			return address[n+1:], true
		}
	}
	return "", false
}

// Value is what the event says of a field, false if it says nothing.
func (e *Event) Value(field string) (interface{}, bool) {
	if name, ok := strings.CutPrefix(field, "@"); ok {
		v, ok := e.Radio[name]
		return v, ok
	}
	if e.Uplink == nil {
		return nil, false
	}
	path, err := decoder.ParsePath(field)
	if err != nil {
		return nil, false
	}
	v, ok := path.Lookup(e.Uplink.Decoded)
	if n, isNumber := v.(json.Number); isNumber {
		return number(n), true
	}
	return v, ok
}

// number is a number as Go has it: whole when it is written so, whatever its
// size, or the error of one that is too large.
func number(n json.Number) interface{} {
	if i, err := strconv.ParseInt(string(n), 10, 64); err == nil {
		return i
	}
	if u, err := strconv.ParseUint(string(n), 10, 64); err == nil {
		return u
	}
	f, err := n.Float64()
	if err != nil {
		return err
	}
	return f
}

// Fields are all the fields the event has a value for, by the name a tag's
// address gives them.
func (e *Event) Fields() map[string]interface{} {
	out := map[string]interface{}{}
	for name, v := range e.Radio {
		if _, isError := v.(error); !isError && name != "payload" {
			out["@"+name] = v
		}
	}
	if e.Uplink != nil {
		for k, v := range e.Uplink.Decoded {
			flatten(out, name.Replace(k), v)
		}
	}
	return out
}

// name writes a key as part of a path.
var name = strings.NewReplacer(`\`, `\\`, `.`, `\.`, `[`, `\[`)

func flatten(out map[string]interface{}, path string, v interface{}) {
	switch v := v.(type) {
	case map[string]interface{}:
		for k, x := range v {
			flatten(out, path+"."+name.Replace(k), x)
		}
	case []interface{}:
		for i, x := range v {
			flatten(out, fmt.Sprintf("%s[%d]", path, i), x)
		}
	case json.Number:
		out[path] = number(v)
	default:
		out[path] = v
	}
}
