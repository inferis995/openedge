package plantscope

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"

	"github.com/lib/pq"
)

// Kind is what a reference points at.
type Kind int

// What a document can name.
const (
	Tag Kind = iota
	Gateway
	Area
	Site
	kinds
)

// refs are the things of the plant a document names.
type refs [kinds]map[int]struct{}

func newRefs() *refs {
	var r refs
	for i := range r {
		r[i] = map[int]struct{}{}
	}
	return &r
}

func (r *refs) add(k Kind, id int) {
	if id != 0 {
		r[k][id] = struct{}{}
	}
}

func (r *refs) empty() bool {
	for _, m := range r {
		if len(m) > 0 {
			return false
		}
	}
	return true
}

func (r *refs) has(k Kind, id int) bool { _, ok := r[k][id]; return ok }

// merge adds the references of o.
func (r *refs) merge(o *refs) {
	for k, m := range o {
		for id := range m {
			r[k][id] = struct{}{}
		}
	}
}

// within reports whether r names something and all of it is in o. A site
// counts only when nothing more precise is named: the machine of the area next
// door is on a site the account sees too.
func (r *refs) within(o *refs) bool {
	precise := false
	for _, k := range []Kind{Tag, Gateway, Area, Site} {
		if k == Site && precise {
			break
		}
		for id := range r[k] {
			if !o.has(k, id) {
				return false
			}
			precise = true
		}
	}
	return precise
}

// fold brings a key to the form under which encoding/json takes it for a
// struct field: it ignores case the Unicode way, so "TAG_ID" and "ſite_id"
// (with the old long s) must not pass for something else here.
func fold(key string) string {
	return strings.Map(func(r rune) rune {
		for {
			next := unicode.SimpleFold(r)
			if next <= r {
				return unicode.ToLower(next)
			}
			r = next
		}
	}, key)
}

// refKey says what the value under a key names: "tag_id", "run_tag_id" and
// "tag_ids" a tag or a list of them, "gateway_id", "area_id", "site_id" the
// others. "tagId" is the spelling of the synoptics.
func refKey(key string) (Kind, bool) {
	k := fold(key)
	switch k {
	case "tag_id", "tag_ids", "tagid", "tagids":
		return Tag, true
	case "gateway_id", "gateway_ids", "gatewayid", "gatewayids":
		return Gateway, true
	case "area_id", "area_ids", "areaid", "areaids":
		return Area, true
	case "site_id", "site_ids", "siteid", "siteids":
		return Site, true
	}
	if strings.HasSuffix(k, "_tag_id") || strings.HasSuffix(k, "_tag_ids") {
		return Tag, true
	}
	return 0, false
}

// rowsUnder says of which table the objects under a key are, when they are
// things of the plant themselves: "areas": [{"id": 3, "name": …}].
func rowsUnder(key string) string {
	switch fold(key) {
	case "tags", "tag":
		return "tags"
	case "gateways", "gateway":
		return "gateways"
	case "areas", "area":
		return "areas"
	case "sites", "site":
		return "sites"
	}
	return ""
}

// tagMap recognizes the fields that give names to tags: the variables of an
// expression ({"bindings": {"Plant/Line1/Temp": 12}}), the points of a batch
// unit ({"tags": {"temperature": 12}}), the list of a report ({"tags": [12]}).
// They count in what a request names; an answer is not cut because of them.
func tagMap(key string) bool {
	switch fold(key) {
	case "bindings", "tags", "unit_tags", "inputs":
		return true
	}
	return false
}

func collectTagMap(v any, r *refs) {
	switch v := v.(type) {
	case []any:
		for _, e := range v {
			if id, ok := e.(json.Number); ok {
				if n, isNum := number(id); isNum {
					r.add(Tag, n)
				}
			}
		}
	case map[string]any:
		for _, e := range v {
			if id, ok := e.(json.Number); ok {
				if n, isNum := number(id); isNum {
					r.add(Tag, n)
				}
				continue
			}
			if m, ok := e.(map[string]any); ok && len(m) > 0 {
				if _, row := m["id"]; !row {
					collectTagMap(m, r)
				}
			}
		}
	}
}

// tagKeyed recognizes the fields whose keys are tags: the values a scene
// found before it was activated ({"saved_values": {"12": 21.5}}).
func tagKeyed(key string) bool { return fold(key) == "saved_values" }

// An identifier on the i3X interface is a kind and a number: "tag-12".
var i3xKinds = map[string]Kind{"tag": Tag, "gw": Gateway, "area": Area, "site": Site}

func splitI3X(s string) (prefix, rest string) {
	for _, p := range []string{"tag", "gw", "area", "site", "org", "alarm"} {
		if rest, ok := strings.CutPrefix(s, p+"-"); ok {
			return p, rest
		}
	}
	return "", s
}

// isColumnID reports whether a column of ids (INTEGER) can hold the number.
func isColumnID(id int) bool { return id >= math.MinInt32 && id <= math.MaxInt32 }

// number reads an id, as a JSON number or as text, in a body or in an answer.
// It takes every way of writing it that some handler or PostgreSQL would take
// ("0x15", "2_1", "+21"): to name too much is an error message, to name too
// little is a way around the limits.
func number(v any) (int, bool) {
	var s string
	switch v := v.(type) {
	case json.Number:
		s = v.String()
	case string:
		s = strings.TrimSpace(v)
	default:
		return 0, false
	}
	if n, err := strconv.Atoi(s); err == nil {
		return n, true
	}
	s = strings.ReplaceAll(s, "_", "")
	if n, err := strconv.Atoi(s); err == nil {
		return n, true
	}
	if n, err := strconv.ParseInt(s, 0, strconv.IntSize); err == nil {
		return int(n), true
	}
	// 12.0 and 1.2e1 are the integer 12 to nobody but a careful reader: Go
	// refuses them for an int field, a handler reading a float64 does not.
	if f, err := strconv.ParseFloat(s, 64); err == nil && f == float64(int(f)) {
		return int(f), true
	}
	return 0, false
}

// walker goes through a JSON document. i3x reads the ids of that interface.
type walker struct{ i3x bool }

// collect adds to r everything v names. rows is the table the objects at this
// level are rows of, if any.
func (w walker) collect(v any, rows string, r *refs) {
	switch v := v.(type) {
	case []any:
		for _, e := range v {
			w.collect(e, rows, r)
		}
	case map[string]any:
		if k, plant := plantTables[rows]; plant {
			if id, ok := number(v["id"]); ok {
				r.add(k, id)
			}
		}
		for key, val := range v {
			if k, ok := refKey(key); ok {
				eachScalar(val, func(e any) {
					if id, isNum := number(e); isNum {
						r.add(k, id)
					}
				})
			}
			if tagMap(key) {
				collectTagMap(val, r)
			}
			if m, ok := val.(map[string]any); ok && tagKeyed(key) {
				for tag := range m {
					if id, isNum := number(tag); isNum {
						r.add(Tag, id)
					}
				}
			}
			if w.i3x {
				eachScalar(val, func(e any) {
					if k, id, ok := parseI3X(e); ok {
						r.add(k, id)
					}
				})
			}
			w.collect(val, rowsUnder(key), r)
		}
	}
}

func eachScalar(v any, f func(any)) {
	if l, ok := v.([]any); ok {
		for _, e := range l {
			f(e)
		}
		return
	}
	f(v)
}

func parseI3X(v any) (Kind, int, bool) {
	s, ok := v.(string)
	if !ok {
		return 0, 0, false
	}
	prefix, rest := splitI3X(s)
	k, ok := i3xKinds[prefix]
	if !ok {
		return 0, 0, false
	}
	id, ok := number(rest)
	return k, id, ok
}

// prune takes out of v what names something in out: the row of a list, the
// element of a list of ids. It reports whether v itself may stay.
func (w walker) prune(v any, rows string, out *refs) (any, bool) {
	switch v := v.(type) {
	case []any:
		kept := v[:0]
		for _, e := range v {
			if cut, ok := w.prune(e, rows, out); ok {
				kept = append(kept, cut)
			}
		}
		return kept, true
	case map[string]any:
		if k, plant := plantTables[rows]; plant {
			if id, ok := number(v["id"]); ok && out.has(k, id) {
				return nil, false
			}
		}
		for key, val := range v {
			cut, whole := w.pruneField(key, val, out)
			switch {
			case !whole:
				return nil, false
			case cut == nil && val != nil:
				delete(v, key) // the field is somebody else's, the object is not
			default:
				v[key] = cut
			}
		}
		return v, true
	}
	return v, true
}

// pruneField is prune for one field of an object: false when the field says
// that the whole object is somebody else's, nil when only the field is.
func (w walker) pruneField(key string, val any, out *refs) (any, bool) {
	outside := func(e any) bool {
		if k, ok := refKey(key); ok {
			if id, isNum := number(e); isNum && out.has(k, id) {
				return true
			}
		}
		if w.i3x {
			if k, id, ok := parseI3X(e); ok && out.has(k, id) {
				return true
			}
		}
		return false
	}
	if l, ok := val.([]any); ok {
		kept := make([]any, 0, len(l))
		for _, e := range l {
			if !outside(e) {
				kept = append(kept, e)
			}
		}
		if len(kept) == 0 && len(l) > 0 {
			return nil, false // about nothing the account may see
		}
		val = kept
	} else if outside(val) {
		return nil, false
	}
	if m, ok := val.(map[string]any); ok && tagKeyed(key) {
		for tag := range m {
			if id, isNum := number(tag); isNum && out.has(Tag, id) {
				delete(m, tag)
			}
		}
	}
	cut, ok := w.prune(val, rowsUnder(key), out)
	if !ok {
		return nil, true
	}
	return cut, true
}

// objects goes through an answer whose objects are, or point at, rows of the
// tables of documents.go: at reports the object of a table with an id, and
// answers whether it may stay. The rows are those of the list the answer is,
// or of the lists in it when it wraps them ({"items": […], "total": 2}), or
// the answer itself; the keys of refs are found anywhere.
type objects struct {
	rows string
	refs map[string]string
	at   func(table string, id int) bool
}

func (o objects) walk(v any, rows string) (any, bool) {
	switch v := v.(type) {
	case []any:
		kept := v[:0]
		for _, e := range v {
			if cut, ok := o.walk(e, rows); ok {
				kept = append(kept, cut)
			}
		}
		return kept, true
	case map[string]any:
		_, isRow := v["id"]
		if id, ok := number(v["id"]); ok && rows != "" && !o.at(rows, id) {
			return nil, false
		}
		for key, table := range o.refs {
			if id, ok := number(v[key]); ok && !o.at(table, id) {
				return nil, false
			}
		}
		for key, val := range v {
			below := ""
			if _, list := val.([]any); list && !isRow {
				below = rows
			}
			if cut, ok := o.walk(val, below); ok {
				v[key] = cut
			} else {
				delete(v, key)
			}
		}
		return v, true
	}
	return v, true
}

// outside resolves references: those of r the account may not see. With
// unknown, a tag or a gateway that does not exist counts as outside too: in an
// answer nothing says whose it was.
func (s *Scope) outside(ctx context.Context, r *refs, unknown bool) (*refs, error) {
	out := newRefs()
	for id := range r[Area] {
		if !s.areas[id] {
			out.add(Area, id)
		}
	}
	for id := range r[Site] {
		if !s.sites[id] {
			out.add(Site, id)
		}
	}
	for _, q := range []struct {
		kind  Kind
		query string
	}{
		{Tag, `SELECT t.id, g.area_id FROM tags t JOIN gateways g ON g.id = t.gateway_id WHERE t.id = ANY($1)`},
		{Gateway, `SELECT g.id, g.area_id FROM gateways g WHERE g.id = ANY($1)`},
	} {
		if len(r[q.kind]) == 0 {
			continue
		}
		if err := s.resolve(ctx, q.kind, q.query, r, out, unknown); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Scope) resolve(ctx context.Context, k Kind, query string, r, out *refs, unknown bool) error {
	ids := make([]int64, 0, len(r[k]))
	for id := range r[k] {
		if !isColumnID(id) { // not an id of ours: the column would refuse it
			if unknown {
				out.add(k, id)
			}
			continue
		}
		ids = append(ids, int64(id))
	}
	rows, err := s.db.QueryContext(ctx, query, pq.Array(ids))
	if err != nil {
		return fmt.Errorf("plantscope: %w", err)
	}
	defer func() { _ = rows.Close() }()
	found := make(map[int]struct{}, len(ids))
	for rows.Next() {
		var id int
		var area *int
		if err := rows.Scan(&id, &area); err != nil {
			return fmt.Errorf("plantscope: %w", err)
		}
		found[id] = struct{}{}
		if area == nil || !s.areas[*area] {
			out.add(k, id)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("plantscope: %w", err)
	}
	if unknown {
		for _, id := range ids {
			if _, ok := found[int(id)]; !ok {
				out.add(k, int(id))
			}
		}
	}
	return nil
}
