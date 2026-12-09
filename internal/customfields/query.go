package customfields

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/lib/pq"
)

// A list filtered and sorted by custom fields (docs/modules/CUSTOM_FIELDS.md,
// "Filters and performance"). The query string:
//
//	cf.<key>=v           equal (one of, with v1|v2); a text contains v; a boolean true or false
//	cf.<key>.min=, .max= bounds of a number, a date or a date and time
//	cf.<key>.has=1|0     has a value, or not
//	sort=cf.<key>        order by the field; sort=-cf.<key> or dir=desc descending
//
// Equality on a choice, a number, a link, a boolean or a date is a JSONB
// containment (@>) the GIN index of the record table answers; bounds,
// "contains", "has" and the search read custom_field_values through its
// B-tree and trigram indexes.

// Filter is one condition on a field.
type Filter struct {
	Key   string
	Op    string // eq | min | max | has
	Value string
}

// Query is what a list asks of the custom fields.
type Query struct {
	Filters []Filter
	Sort    string
	Desc    bool
	Search  string
}

// Empty says whether the query asks nothing.
func (q *Query) Empty() bool {
	return len(q.Filters) == 0 && q.Sort == "" && strings.TrimSpace(q.Search) == ""
}

// ParseQuery reads the custom-field part of a list's query string; search
// is the list's own text search (its q).
func ParseQuery(v url.Values, search string) Query {
	q := Query{Search: strings.TrimSpace(search)}
	for k, vals := range v {
		if !strings.HasPrefix(k, "cf.") || len(vals) == 0 {
			continue
		}
		rest := strings.TrimPrefix(k, "cf.")
		op := "eq"
		if i := strings.LastIndex(rest, "."); i > 0 {
			switch rest[i+1:] {
			case "min", "max", "has", "eq":
				op = rest[i+1:]
				rest = rest[:i]
			}
		}
		for _, val := range vals {
			q.Filters = append(q.Filters, Filter{Key: rest, Op: op, Value: val})
		}
	}
	s := strings.TrimSpace(v.Get("sort"))
	if strings.HasPrefix(s, "-cf.") {
		q.Sort, q.Desc = strings.TrimPrefix(s, "-cf."), true
	} else if strings.HasPrefix(s, "cf.") {
		q.Sort = strings.TrimPrefix(s, "cf.")
		q.Desc = strings.EqualFold(v.Get("dir"), "desc")
	}
	return q
}

// QueryError is a filter the list refuses (400).
type QueryError struct{ Msg string }

func (e *QueryError) Error() string { return e.Msg }

// Clause is SQL a list query adds: Where joins with AND (it starts with
// " AND " when not empty), Search is an expression the list ORs with its
// own text search ("" when none), Order goes first in its ORDER BY ("" when
// none). Args continue the list's own placeholders.
type Clause struct {
	Where  string
	Search string
	Order  string
	Args   []interface{}
}

type builder struct {
	alias, entity string
	orgArg        string
	next          int
	args          []interface{}
}

func (b *builder) arg(v interface{}) string {
	b.args = append(b.args, v)
	s := fmt.Sprintf("$%d", b.next)
	b.next++
	return s
}

// values selects the records of the entity with a value of key matching cond.
func (b *builder) values(key, cond string) string {
	return fmt.Sprintf(`%s.id IN (SELECT v.record_id FROM custom_field_values v WHERE v.org_id = %s AND v.entity = %s AND v.key = %s%s)`,
		b.alias, b.orgArg, b.arg(b.entity), b.arg(key), cond)
}

func (b *builder) contains(key string, val interface{}) string {
	doc, _ := json.Marshal(map[string]interface{}{key: val})
	return fmt.Sprintf(`%s.custom @> %s::jsonb`, b.alias, b.arg(string(doc)))
}

// Build turns a query into SQL for a list over entity's table aliased
// alias, whose organization is the placeholder orgArg; its own arguments
// end at argStart-1. Fields a role does not see cannot filter or sort.
func Build(defs []Definition, role, entity, alias, orgArg string, argStart int, q Query) (Clause, error) {
	b := &builder{alias: alias, entity: entity, orgArg: orgArg, next: argStart}
	byKey := map[string]*Definition{}
	for i := range defs {
		if defs[i].VisibleTo(role) {
			byKey[defs[i].Key] = &defs[i]
		}
	}
	var c Clause
	var where []string
	for _, f := range q.Filters {
		d := byKey[f.Key]
		if d == nil {
			return c, &QueryError{Msg: fmt.Sprintf("cf.%s: no such field", f.Key)}
		}
		cond, err := b.filter(d, f)
		if err != nil {
			return c, err
		}
		where = append(where, cond)
	}
	if len(where) > 0 {
		c.Where = " AND " + strings.Join(where, " AND ")
	}
	if q.Sort != "" {
		d := byKey[q.Sort]
		if d == nil || !d.Sortable() {
			return c, &QueryError{Msg: fmt.Sprintf("sort: cf.%s is not a field the list can be sorted by", q.Sort)}
		}
		dir := "ASC"
		if q.Desc {
			dir = "DESC"
		}
		c.Order = b.order(d) + " " + dir + " NULLS LAST"
	}
	if q.Search != "" {
		var keys []string
		for i := range defs {
			if defs[i].VisibleTo(role) && defs[i].Searchable() {
				keys = append(keys, defs[i].Key)
			}
		}
		if len(keys) > 0 {
			c.Search = fmt.Sprintf(`%s.id IN (SELECT v.record_id FROM custom_field_values v WHERE v.org_id = %s AND v.entity = %s
				AND v.key = ANY(%s) AND v.txt ILIKE %s)`, alias, orgArg, b.arg(entity), b.arg(pq.Array(keys)), b.arg("%"+likeEscape(q.Search)+"%"))
		}
	}
	c.Args = b.args
	return c, nil
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func (b *builder) filter(d *Definition, f Filter) (string, error) { //nolint:gocyclo // one case per operator and type
	bad := func(msg string) error { return &QueryError{Msg: fmt.Sprintf("cf.%s: %s", d.Key, msg)} }
	switch f.Op {
	case "has":
		cond := b.values(d.Key, "")
		if f.Value == "0" || strings.EqualFold(f.Value, "false") {
			return "NOT " + cond, nil
		}
		return cond, nil
	case "min", "max":
		cmp := ">="
		if f.Op == "max" {
			cmp = "<="
		}
		switch d.Type {
		case TypeNumber, TypeInteger:
			n, err := ParseNumber(f.Value)
			if err != nil {
				return "", bad("a number")
			}
			return b.values(d.Key, " AND v.num "+cmp+" "+b.arg(n)), nil
		case TypeDate:
			t, err := parseDate(f.Value)
			if err != nil {
				return "", bad("a date")
			}
			return b.values(d.Key, " AND v.txt "+cmp+" "+b.arg(t.Format("2006-01-02"))), nil
		case TypeDateTime:
			s := strings.TrimSpace(f.Value)
			if t, err := time.Parse("2006-01-02", s); err == nil {
				// A day as the upper bound takes the whole day.
				if f.Op == "max" {
					return b.values(d.Key, " AND v.txt < "+b.arg(t.AddDate(0, 0, 1).UTC().Format(time.RFC3339))), nil
				}
				return b.values(d.Key, " AND v.txt >= "+b.arg(t.UTC().Format(time.RFC3339))), nil
			}
			t, err := parseDateTime(s)
			if err != nil {
				return "", bad("a date and time")
			}
			return b.values(d.Key, " AND v.txt "+cmp+" "+b.arg(t.UTC().Format(time.RFC3339))), nil
		}
		return "", bad("bounds apply to numbers and dates")
	case "eq":
	default:
		return "", bad("unknown operator " + f.Op)
	}
	switch d.Type {
	case TypeText, TypeLongText, TypeURL, TypeEmail:
		return b.values(d.Key, " AND v.txt ILIKE "+b.arg("%"+likeEscape(strings.TrimSpace(f.Value))+"%")), nil
	case TypeBoolean:
		v, fe := d.coerce(f.Value, nil)
		if fe != nil {
			return "", bad("true or false")
		}
		if v == true {
			return b.contains(d.Key, true), nil
		}
		return "NOT " + b.contains(d.Key, true), nil
	case TypeChoice, TypeMultiChoice:
		var parts []string
		for _, s := range strings.Split(f.Value, "|") {
			o := d.findOption(strings.TrimSpace(s))
			if o == nil {
				return "", bad(fmt.Sprintf("%q is not one of the options", s))
			}
			if d.Type == TypeMultiChoice {
				parts = append(parts, b.contains(d.Key, []string{o.Value}))
			} else {
				parts = append(parts, b.contains(d.Key, o.Value))
			}
		}
		return "(" + strings.Join(parts, " OR ") + ")", nil
	case TypeLink, TypeNumber, TypeInteger:
		var parts []string
		for _, s := range strings.Split(f.Value, "|") {
			n, err := ParseNumber(s)
			if err != nil {
				return "", bad("a number")
			}
			parts = append(parts, b.contains(d.Key, n))
		}
		return "(" + strings.Join(parts, " OR ") + ")", nil
	case TypeDate:
		v, fe := d.coerce(f.Value, nil)
		if fe != nil {
			return "", bad("a date")
		}
		return b.contains(d.Key, v), nil
	case TypeDateTime:
		// The day of a date and time.
		t, err := parseDate(f.Value)
		if err != nil {
			return "", bad("a date")
		}
		day := t.Format("2006-01-02")
		return b.values(d.Key, " AND v.txt >= "+b.arg(day)+" AND v.txt < "+b.arg(t.AddDate(0, 0, 1).Format("2006-01-02"))), nil
	}
	return "", bad("cannot filter on this type")
}

// order is the expression a field sorts by.
func (b *builder) order(d *Definition) string {
	k := b.arg(d.Key)
	path := fmt.Sprintf(`%s.custom -> %s`, b.alias, k)
	switch d.Type {
	case TypeNumber, TypeInteger:
		return fmt.Sprintf(`(CASE WHEN jsonb_typeof(%s) = 'number' THEN (%s.custom ->> %s)::double precision END)`, path, b.alias, k)
	case TypeChoice:
		vals := make([]string, len(d.Options))
		for i, o := range d.Options {
			vals[i] = o.Value
		}
		return fmt.Sprintf(`array_position(%s::text[], %s.custom ->> %s)`, b.arg(pq.Array(vals)), b.alias, k)
	case TypeLink:
		e := Lookup(d.LinkEntity)
		return fmt.Sprintf(`(SELECT lower(t.%s::text) FROM %s t WHERE t.id = (CASE WHEN jsonb_typeof(%s) = 'number' THEN (%s.custom ->> %s)::bigint END))`,
			e.LabelColumn, e.Table, path, b.alias, k)
	case TypeBoolean, TypeDate, TypeDateTime:
		return fmt.Sprintf(`(%s.custom ->> %s)`, b.alias, k)
	}
	return fmt.Sprintf(`lower(%s.custom ->> %s)`, b.alias, k)
}
