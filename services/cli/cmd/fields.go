package cmd

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/pflag"
)

// field is one setting of a tag or of a gateway: a flag of the commands that
// create and change it, and a property of the MCP tools that do.
type field struct {
	name string // as the API calls it
	opt  string // its flag, when it is not the name with dashes for underscores
	// kind is a JSON type, "table" (points raw=value) or "labels" (value=text).
	kind string
	// null: the setting can be taken away, with "none" on the command line.
	null  bool
	enum  []string
	limit []float64 // the lowest value allowed, and the highest
	help  string
}

func (f *field) flag() string {
	if f.opt != "" {
		return f.opt
	}
	return strings.ReplaceAll(f.name, "_", "-")
}

// pairsExample is how a table and the labels are written on the command line.
var pairsExample = map[string]string{"table": "'0=0;50=120;100=400'", "labels": "'0=Stopped;1=Running'"}

// usage is the flag's help.
func (f *field) usage() string {
	s := f.help
	if ex := pairsExample[f.kind]; ex != "" {
		s += ", as " + ex
	}
	var values []string
	for _, v := range f.enum {
		if v != "" {
			values = append(values, v)
		}
	}
	if len(values) > 0 {
		s += " (" + strings.Join(values, ", ") + ")"
	}
	return s
}

// parse reads a value typed on the command line. Its limits are the API's to
// check: it says better what is wrong.
func (f *field) parse(s string) (interface{}, error) {
	if f.null && s == "none" {
		return nil, nil
	}
	switch f.kind {
	case "integer":
		n, err := strconv.Atoi(s)
		if err != nil {
			return nil, fmt.Errorf("%q is not a whole number", s)
		}
		return n, nil
	case "number":
		return parseFinite(s)
	case "boolean":
		b, err := strconv.ParseBool(s)
		if err != nil {
			return nil, fmt.Errorf("%q is not true or false", s)
		}
		return b, nil
	case "table":
		points := [][2]float64{}
		for _, p := range splitPairs(s) {
			raw, err := parseFinite(p[0])
			if err != nil {
				return nil, err
			}
			eu, err := parseFinite(p[1])
			if err != nil {
				return nil, err
			}
			points = append(points, [2]float64{raw, eu})
		}
		return points, nil
	case "labels":
		labels := map[string]string{}
		for _, p := range splitPairs(s) {
			labels[p[0]] = p[1]
		}
		return labels, nil
	case "object":
		var o map[string]interface{}
		if err := json.Unmarshal([]byte(s), &o); err != nil {
			return nil, fmt.Errorf("not a JSON object: %w", err)
		}
		return o, nil
	}
	return s, nil
}

func parseFinite(s string) (float64, error) {
	n, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, fmt.Errorf("%q is not a number", s)
	}
	return n, nil
}

// splitPairs splits "a=b;c=d"; a part without "=" has an empty second half.
func splitPairs(s string) [][2]string {
	var out [][2]string
	for part := range strings.SplitSeq(s, ";") {
		if part = strings.TrimSpace(part); part != "" {
			a, b, _ := strings.Cut(part, "=")
			out = append(out, [2]string{strings.TrimSpace(a), strings.TrimSpace(b)})
		}
	}
	return out
}

// schemas are fields as the properties of an MCP tool.
func schemas(fields []field, help bool) map[string]interface{} {
	out := make(map[string]interface{}, len(fields)+4)
	for i := range fields {
		out[fields[i].name] = fields[i].schema(help)
	}
	return out
}

// schema is the field as a property of an MCP tool. Without help it is only
// the type, for a tool that points at another one for the meaning.
func (f *field) schema(help bool) map[string]interface{} {
	p := map[string]interface{}{}
	switch f.kind {
	case "table":
		p["type"], p["items"] = "array", map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "number"}}
	case "labels":
		p["type"], p["additionalProperties"] = "object", map[string]interface{}{"type": "string"}
	default:
		p["type"] = f.kind
	}
	if f.null {
		p["type"] = []interface{}{p["type"], "null"}
	}
	if f.enum != nil {
		p["enum"] = f.enum
	}
	if len(f.limit) > 0 {
		p["minimum"] = f.limit[0]
	}
	if len(f.limit) > 1 {
		p["maximum"] = f.limit[1]
	}
	if help {
		p["description"] = f.help
		switch f.kind {
		case "table":
			p["description"] = f.help + ", as [[0,0],[50,120]] (device value, engineering value)"
		case "labels":
			p["description"] = f.help + `, as {"0":"Stopped","1":"Running"}`
		}
	}
	return p
}

// fieldFlag puts one field into the request when its flag is given, so
// that what is not given is not sent.
type fieldFlag struct {
	field *field
	into  map[string]interface{}
}

func (v fieldFlag) String() string { return "" }

func (v fieldFlag) Type() string {
	switch v.field.kind {
	case "boolean":
		return "bool"
	case "integer":
		return "int"
	case "table", "labels":
		return "pairs"
	case "object":
		return "json"
	}
	return v.field.kind
}

func (v fieldFlag) Set(s string) error {
	value, err := v.field.parse(s)
	if err == nil {
		v.into[v.field.name] = value
	}
	return err
}

// fieldFlags adds a flag for each field and returns where the values given on
// the command line go.
func fieldFlags(fs *pflag.FlagSet, fields []field) map[string]interface{} {
	into := map[string]interface{}{}
	for i := range fields {
		f := &fields[i]
		fs.Var(fieldFlag{f, into}, f.flag(), f.usage())
		if f.kind == "boolean" {
			fs.Lookup(f.flag()).NoOptDefVal = "true"
		}
	}
	return into
}

// text writes a value of the API as the flag takes it.
func (f *field) text(v interface{}) string {
	switch v := v.(type) {
	case nil:
		if f.null {
			return "none"
		}
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case []interface{}:
		out := make([]string, 0, len(v))
		for _, p := range v {
			if p, ok := p.([]interface{}); ok && len(p) == 2 {
				out = append(out, fmt.Sprintf("%v=%v", p[0], p[1]))
			}
		}
		return strings.Join(out, ";")
	case map[string]interface{}:
		out := make([]string, 0, len(v))
		for _, k := range slices.Sorted(maps.Keys(v)) {
			out = append(out, fmt.Sprintf("%s=%v", k, v[k]))
		}
		return strings.Join(out, ";")
	default:
		return fmt.Sprint(v)
	}
	return ""
}
