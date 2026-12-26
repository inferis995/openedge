package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"unicode/utf8"
)

// A tool result has a size a model can take. What is larger loses whole
// elements of its longest lists, and says which: it stays valid JSON, and
// nobody takes a fragment for the whole.

// cutList is a list that was shortened.
type cutList struct {
	Path  string `json:"list"` // "$.series[0].rows"
	Shown int    `json:"shown"`
	Of    int    `json:"of"`
}

type cutNote struct {
	Note  string    `json:"note"`
	Lists []cutList `json:"cut,omitempty"`
}

type cutAnswer struct {
	Truncated cutNote     `json:"truncated"`
	Result    interface{} `json:"result"`
}

// capOutput shortens a result to mcpMaxOutputBytes.
func capOutput(s string) string {
	if mcpMaxOutputBytes <= 0 || len(s) <= mcpMaxOutputBytes {
		return s
	}
	note := cutNote{Note: fmt.Sprintf("Shortened: the whole answer is %d bytes. Narrow the request (filters, limit, a shorter "+
		"period), or in code mode filter the data inside execute.", len(s))}
	var v interface{}
	d := json.NewDecoder(bytes.NewReader([]byte(s)))
	d.UseNumber() // an id of 17 digits stays itself
	if d.Decode(&v) != nil || d.More() {
		v = s // a text, not JSON
	}
	// The note and what lists it names take room too.
	for budget := mcpMaxOutputBytes - len(note.Note) - 200; ; budget = budget * 3 / 4 {
		c := cutter{}
		data, err := json.Marshal(cutAnswer{Result: c.shrink(v, budget, "$"), Truncated: cutNote{note.Note, c.lists}})
		if err == nil && (len(data) <= mcpMaxOutputBytes || budget < 16) {
			return string(data)
		}
		if err != nil {
			return note.Note
		}
	}
}

type cutter struct{ lists []cutList }

// jsonSize is about how long v is as JSON.
func jsonSize(v interface{}) int {
	switch x := v.(type) {
	case map[string]interface{}:
		n := 2
		for k, e := range x {
			n += len(k) + 4 + jsonSize(e)
		}
		return n
	case []interface{}:
		n := 2
		for _, e := range x {
			n += 1 + jsonSize(e)
		}
		return n
	case string:
		return len(x) + 2
	case json.Number:
		return len(x)
	}
	return 5 // true, false, null
}

// shrink makes v fit in budget: a long list keeps its first elements, a text
// its beginning; the fields of an object, and the elements of a short list
// (three series of a thousand rows), share the room.
func (c *cutter) shrink(v interface{}, budget int, path string) interface{} {
	if jsonSize(v) <= budget {
		return v
	}
	switch x := v.(type) {
	case string:
		cut := max(0, min(budget, len(x)))
		for cut > 0 && !utf8.RuneStart(x[cut]) {
			cut--
		}
		return x[:cut] + "…"
	case map[string]interface{}:
		return c.fields(x, budget, path)
	case []interface{}:
		if len(x) <= 20 {
			return c.elements(x, budget, path)
		}
		n, used := 0, 2
		for ; n < len(x); n++ {
			if used += 1 + jsonSize(x[n]); used > budget {
				break
			}
		}
		if n == 0 {
			c.lists = append(c.lists, cutList{path, 1, len(x)})
			return []interface{}{c.shrink(x[0], budget, path+"[0]")}
		}
		c.lists = append(c.lists, cutList{path, n, len(x)})
		return x[:n]
	}
	return v
}

// fields gives each field an equal share of what is left, the smallest first:
// what they do not use goes to the large ones.
func (c *cutter) fields(x map[string]interface{}, budget int, path string) interface{} {
	keys := make([]string, 0, len(x))
	for k := range x {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := jsonSize(x[keys[i]]), jsonSize(x[keys[j]])
		return a < b || a == b && keys[i] < keys[j]
	})
	out := make(map[string]interface{}, len(x))
	for i, k := range keys {
		budget -= len(k) + 4
		out[k] = c.shrink(x[k], budget/(len(keys)-i), path+"."+k)
		budget -= jsonSize(out[k])
	}
	return out
}

func (c *cutter) elements(x []interface{}, budget int, path string) interface{} {
	out := make([]interface{}, len(x))
	for i, e := range x {
		out[i] = c.shrink(e, budget/(len(x)-i), fmt.Sprintf("%s[%d]", path, i))
		budget -= jsonSize(out[i]) + 1
	}
	return out
}
