package haystack

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
)

// ---- Hayson (Haystack JSON, version 4) ----------------------------------------

// WriteHayson writes a grid as Hayson:
//
//	{"_kind":"grid","meta":{"ver":"3.0"},"cols":[{"name":"id"}],"rows":[{"id":{"_kind":"ref","val":"p.1"}}]}
func WriteHayson(g *Grid) ([]byte, error) {
	meta := map[string]interface{}{"ver": "3.0"}
	for k, v := range g.Meta {
		if k == "ver" {
			continue
		}
		j, err := haysonValue(v)
		if err != nil {
			return nil, err
		}
		meta[k] = j
	}
	cols := make([]map[string]interface{}, 0, len(g.Cols))
	for _, c := range g.Cols {
		col := map[string]interface{}{"name": c.Name}
		if len(c.Meta) > 0 {
			m := map[string]interface{}{}
			for k, v := range c.Meta {
				j, err := haysonValue(v)
				if err != nil {
					return nil, err
				}
				m[k] = j
			}
			col["meta"] = m
		}
		cols = append(cols, col)
	}
	rows := make([]map[string]interface{}, 0, len(g.Rows))
	for _, r := range g.Rows {
		row := map[string]interface{}{}
		for k, v := range r {
			if v == nil {
				continue
			}
			j, err := haysonValue(v)
			if err != nil {
				return nil, err
			}
			row[k] = j
		}
		rows = append(rows, row)
	}
	return json.Marshal(map[string]interface{}{"_kind": "grid", "meta": meta, "cols": cols, "rows": rows})
}

func haysonValue(v Value) (interface{}, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case Marker:
		return map[string]string{"_kind": "marker"}, nil
	case bool, string:
		return x, nil
	case Number:
		if math.IsInf(x.Val, 0) || math.IsNaN(x.Val) {
			return map[string]interface{}{"_kind": "number", "val": formatNumber(x.Val)}, nil
		}
		if x.Unit == "" {
			return x.Val, nil
		}
		return map[string]interface{}{"_kind": "number", "val": x.Val, "unit": x.Unit}, nil
	case Ref:
		m := map[string]string{"_kind": "ref", "val": x.ID}
		if x.Dis != "" {
			m["dis"] = x.Dis
		}
		return m, nil
	case Uri:
		return map[string]string{"_kind": "uri", "val": string(x)}, nil
	case float64:
		return x, nil
	case int:
		return float64(x), nil
	}
	return nil, fmt.Errorf("hayson: cannot write a %T", v)
}

// ParseHayson reads a Hayson grid. A bare JSON array of dicts is accepted as
// the rows of a grid too: that is what many tools export.
func ParseHayson(data []byte) (*Grid, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var raw interface{}
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("hayson: %w", err)
	}
	if list, ok := raw.([]interface{}); ok {
		rows := make([]Dict, 0, len(list))
		for i, item := range list {
			m, isMap := item.(map[string]interface{})
			if !isMap {
				return nil, fmt.Errorf("hayson: row %d is not an object", i+1)
			}
			d, err := haysonDict(m, fmt.Sprintf("row %d", i+1))
			if err != nil {
				return nil, err
			}
			rows = append(rows, d)
		}
		return NewGrid(Dict{"ver": "3.0"}, rows), nil
	}
	obj, ok := raw.(map[string]interface{})
	if !ok || obj["_kind"] != "grid" {
		return nil, fmt.Errorf(`hayson: expected a grid ({"_kind":"grid",…})`)
	}
	g := &Grid{Meta: Dict{}}
	if m, isMap := obj["meta"].(map[string]interface{}); isMap {
		d, err := haysonDict(m, "grid meta")
		if err != nil {
			return nil, err
		}
		g.Meta = d
	}
	cols, _ := obj["cols"].([]interface{})
	for i, c := range cols {
		cm, isMap := c.(map[string]interface{})
		name, _ := cm["name"].(string)
		if !isMap || !ValidName(name) {
			return nil, fmt.Errorf("hayson: column %d has no valid name", i+1)
		}
		col := Col{Name: name, Meta: Dict{}}
		if m, hasMeta := cm["meta"].(map[string]interface{}); hasMeta {
			d, err := haysonDict(m, "column "+name)
			if err != nil {
				return nil, err
			}
			col.Meta = d
		}
		g.Cols = append(g.Cols, col)
	}
	rows, _ := obj["rows"].([]interface{})
	for i, r := range rows {
		rm, isMap := r.(map[string]interface{})
		if !isMap {
			return nil, fmt.Errorf("hayson: row %d is not an object", i+1)
		}
		d, err := haysonDict(rm, fmt.Sprintf("row %d", i+1))
		if err != nil {
			return nil, err
		}
		g.Rows = append(g.Rows, d)
	}
	if len(g.Cols) == 0 && len(g.Rows) > 0 {
		g = NewGrid(g.Meta, g.Rows)
	}
	return g, nil
}

func haysonDict(m map[string]interface{}, where string) (Dict, error) {
	d := Dict{}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v, err := fromHayson(m[k], where+", tag "+k)
		if err != nil {
			return nil, err
		}
		if v != nil {
			d[k] = v
		}
	}
	return d, nil
}

func fromHayson(v interface{}, where string) (Value, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case bool, string:
		return x, nil
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return nil, fmt.Errorf("hayson: %s: bad number", where)
		}
		return Number{Val: f}, nil
	case []interface{}:
		return nil, &ErrUnsupported{What: "a list", Where: where}
	case map[string]interface{}:
		kind, _ := x["_kind"].(string)
		switch kind {
		case "marker":
			return Marker{}, nil
		case "number":
			n := Number{}
			n.Unit, _ = x["unit"].(string)
			switch val := x["val"].(type) {
			case json.Number:
				f, err := val.Float64()
				if err != nil {
					return nil, fmt.Errorf("hayson: %s: bad number", where)
				}
				n.Val = f
			case string:
				switch val {
				case "INF":
					n.Val = math.Inf(1)
				case "-INF":
					n.Val = math.Inf(-1)
				case "NaN":
					n.Val = math.NaN()
				default:
					return nil, fmt.Errorf("hayson: %s: bad number %q", where, val)
				}
			default:
				return nil, fmt.Errorf("hayson: %s: number without a value", where)
			}
			return n, nil
		case "ref":
			id, _ := x["val"].(string)
			if !ValidRefID(id) {
				return nil, fmt.Errorf("hayson: %s: invalid ref %q", where, id)
			}
			dis, _ := x["dis"].(string)
			return Ref{ID: id, Dis: dis}, nil
		case "uri":
			s, _ := x["val"].(string)
			return Uri(s), nil
		case "":
			return nil, &ErrUnsupported{What: "a dict", Where: where}
		}
		return nil, &ErrUnsupported{What: "the kind " + kind, Where: where}
	}
	return nil, fmt.Errorf("hayson: %s: unexpected %T", where, v)
}

// Parse reads a grid in either encoding: JSON when it starts with { or [,
// Zinc otherwise.
func Parse(data []byte) (*Grid, error) {
	t := bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	if len(t) > 0 && (t[0] == '{' || t[0] == '[') {
		return ParseHayson(t)
	}
	return ParseZinc(string(t))
}
