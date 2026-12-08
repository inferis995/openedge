package batch

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Change is one difference between two versions: where (a readable path,
// lists of keyed elements by their key), what happened, and the values.
type Change struct {
	Path string      `json:"path"`
	Kind string      `json:"kind"` // added, removed, changed
	From interface{} `json:"from,omitempty"`
	To   interface{} `json:"to,omitempty"`
}

// Diff compares two versions' content: batch size, unit and the procedure.
func Diff(a, b *VersionContent) []Change {
	out := []Change{}
	diffValue("", toTree(map[string]interface{}{"batch_size": a.BatchSize, "uom": a.UOM, "procedure": a.Procedure}),
		toTree(map[string]interface{}{"batch_size": b.BatchSize, "uom": b.UOM, "procedure": b.Procedure}), &out)
	return out
}

// toTree turns a value into maps, lists and scalars, as JSON reads it.
func toTree(v interface{}) interface{} {
	raw, _ := json.Marshal(v)
	var out interface{}
	_ = json.Unmarshal(raw, &out)
	return out
}

func join(path, k string) string {
	if path == "" {
		return k
	}
	return path + "." + k
}

func diffValue(path string, a, b interface{}, out *[]Change) { //nolint:gocyclo // one case per JSON kind
	switch av := a.(type) {
	case map[string]interface{}:
		bv, ok := b.(map[string]interface{})
		if !ok {
			*out = append(*out, Change{Path: path, Kind: "changed", From: a, To: b})
			return
		}
		keys := map[string]bool{}
		for k := range av {
			keys[k] = true
		}
		for k := range bv {
			keys[k] = true
		}
		sorted := make([]string, 0, len(keys))
		for k := range keys {
			sorted = append(sorted, k)
		}
		sort.Strings(sorted)
		for _, k := range sorted {
			x, inA := av[k]
			y, inB := bv[k]
			switch {
			case inA && !inB:
				if !empty(x) {
					*out = append(*out, Change{Path: join(path, k), Kind: "removed", From: x})
				}
			case !inA && inB:
				if !empty(y) {
					*out = append(*out, Change{Path: join(path, k), Kind: "added", To: y})
				}
			default:
				diffValue(join(path, k), x, y, out)
			}
		}
	case []interface{}:
		bv, ok := b.([]interface{})
		if !ok {
			*out = append(*out, Change{Path: path, Kind: "changed", From: a, To: b})
			return
		}
		if keyed(av) && keyed(bv) {
			diffKeyed(path, av, bv, out)
			return
		}
		n := len(av)
		if len(bv) > n {
			n = len(bv)
		}
		for i := 0; i < n; i++ {
			p := fmt.Sprintf("%s[%d]", path, i)
			switch {
			case i >= len(av):
				*out = append(*out, Change{Path: p, Kind: "added", To: bv[i]})
			case i >= len(bv):
				*out = append(*out, Change{Path: p, Kind: "removed", From: av[i]})
			default:
				diffValue(p, av[i], bv[i], out)
			}
		}
	default:
		if fmt.Sprint(a) != fmt.Sprint(b) {
			*out = append(*out, Change{Path: path, Kind: "changed", From: a, To: b})
		}
	}
}

func empty(v interface{}) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case bool:
		return !x
	case []interface{}:
		return len(x) == 0
	}
	return false
}

// keyed reports whether a list is of objects with a key: formula
// parameters, materials, unit procedures, operations, phases.
func keyed(l []interface{}) bool {
	for _, x := range l {
		m, ok := x.(map[string]interface{})
		if !ok {
			return false
		}
		if k, _ := m["key"].(string); k == "" {
			return false
		}
	}
	return true
}

func diffKeyed(path string, a, b []interface{}, out *[]Change) {
	index := func(l []interface{}) (map[string]interface{}, []string) {
		m := map[string]interface{}{}
		var order []string
		for _, x := range l {
			k := x.(map[string]interface{})["key"].(string)
			m[k] = x
			order = append(order, k)
		}
		return m, order
	}
	am, aOrder := index(a)
	bm, bOrder := index(b)
	for _, k := range aOrder {
		if _, ok := bm[k]; !ok {
			*out = append(*out, Change{Path: join(path, k), Kind: "removed", From: label(am[k])})
		}
	}
	for _, k := range bOrder {
		x, ok := am[k]
		if !ok {
			*out = append(*out, Change{Path: join(path, k), Kind: "added", To: label(bm[k])})
			continue
		}
		diffValue(join(path, k), x, bm[k], out)
	}
	// The order of the elements (what runs after what).
	common := func(order []string, other map[string]interface{}) []string {
		var c []string
		for _, k := range order {
			if _, ok := other[k]; ok {
				c = append(c, k)
			}
		}
		return c
	}
	ca, cb := common(aOrder, bm), common(bOrder, am)
	if strings.Join(ca, ",") != strings.Join(cb, ",") {
		*out = append(*out, Change{Path: join(path, "(order)"), Kind: "changed", From: strings.Join(ca, ", "), To: strings.Join(cb, ", ")})
	}
}

// label is what an added or removed element is called in a change.
func label(v interface{}) interface{} {
	m, ok := v.(map[string]interface{})
	if !ok {
		return v
	}
	if n, ok := m["name"].(string); ok && n != "" {
		return n
	}
	return m["key"]
}

// Compare compares two versions of a recipe by their numbers.
func (s *Store) Compare(ctx context.Context, org, recipe, a, b int) ([]Change, error) {
	va, err := s.GetVersion(ctx, org, recipe, a)
	if err != nil {
		return nil, err
	}
	vb, err := s.GetVersion(ctx, org, recipe, b)
	if err != nil {
		return nil, err
	}
	return Diff(va.Content(), vb.Content()), nil
}
