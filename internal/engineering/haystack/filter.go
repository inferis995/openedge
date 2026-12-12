package haystack

import (
	"fmt"
	"strings"
)

// Filter is a parsed Haystack filter.
type Filter interface {
	Match(d Dict) bool
}

// ParseFilter reads the filter subset: tag names ("equip"), "not name",
// comparisons (name == value, !=, <, <=, >, >=, with a ref @x, a string,
// a number with an optional unit, true or false), "and", "or" and
// parentheses. Paths (siteRef->area) are not supported.
func ParseFilter(s string) (Filter, error) {
	p := &fparser{z: &zscan{s: s, line: 1}}
	f, err := p.or()
	if err != nil {
		return nil, err
	}
	p.z.spaces()
	if !p.z.eof() {
		return nil, fmt.Errorf("filter: unexpected %q at %d", p.z.s[p.z.pos:], p.z.pos+1)
	}
	return f, nil
}

type fparser struct{ z *zscan }

type andF []Filter
type orF []Filter
type hasF string
type notF string
type cmpF struct {
	name, op string
	val      Value
}

func (f andF) Match(d Dict) bool {
	for _, x := range f {
		if !x.Match(d) {
			return false
		}
	}
	return true
}

func (f orF) Match(d Dict) bool {
	for _, x := range f {
		if x.Match(d) {
			return true
		}
	}
	return false
}

func (f hasF) Match(d Dict) bool { return d.Has(string(f)) }
func (f notF) Match(d Dict) bool { return !d.Has(string(f)) }

func (f cmpF) Match(d Dict) bool {
	v, ok := d[f.name]
	if !ok || v == nil {
		return false
	}
	switch f.op {
	case "==":
		return Equal(v, f.val)
	case "!=":
		return !Equal(v, f.val)
	}
	c, ok := compare(v, f.val)
	if !ok {
		return false
	}
	switch f.op {
	case "<":
		return c < 0
	case "<=":
		return c <= 0
	case ">":
		return c > 0
	}
	return c >= 0
}

func compare(a, b Value) (int, bool) {
	switch x := a.(type) {
	case Number:
		y, ok := b.(Number)
		if !ok || (y.Unit != "" && x.Unit != y.Unit) {
			return 0, false
		}
		switch {
		case x.Val < y.Val:
			return -1, true
		case x.Val > y.Val:
			return 1, true
		}
		return 0, true
	case string:
		y, ok := b.(string)
		if !ok {
			return 0, false
		}
		return strings.Compare(x, y), true
	}
	return 0, false
}

func (p *fparser) keyword(w string) bool {
	p.z.spaces()
	if !strings.HasPrefix(p.z.s[p.z.pos:], w) {
		return false
	}
	end := p.z.pos + len(w)
	if end < len(p.z.s) && (isAlnum(p.z.s[end]) || p.z.s[end] == '_') {
		return false
	}
	p.z.pos = end
	return true
}

func (p *fparser) or() (Filter, error) {
	first, err := p.and()
	if err != nil {
		return nil, err
	}
	out := orF{first}
	for p.keyword("or") {
		next, err := p.and()
		if err != nil {
			return nil, err
		}
		out = append(out, next)
	}
	if len(out) == 1 {
		return first, nil
	}
	return out, nil
}

func (p *fparser) and() (Filter, error) {
	first, err := p.term()
	if err != nil {
		return nil, err
	}
	out := andF{first}
	for p.keyword("and") {
		next, err := p.term()
		if err != nil {
			return nil, err
		}
		out = append(out, next)
	}
	if len(out) == 1 {
		return first, nil
	}
	return out, nil
}

func (p *fparser) term() (Filter, error) {
	z := p.z
	z.spaces()
	if z.peek() == '(' {
		z.pos++
		f, err := p.or()
		if err != nil {
			return nil, err
		}
		z.spaces()
		if z.peek() != ')' {
			return nil, fmt.Errorf("filter: missing ) at %d", z.pos+1)
		}
		z.pos++
		return f, nil
	}
	if p.keyword("not") {
		z.spaces()
		name := z.ident()
		if !ValidName(name) {
			return nil, fmt.Errorf("filter: expected a tag name after not at %d", z.pos+1)
		}
		return notF(name), nil
	}
	name := z.ident()
	if !ValidName(name) || name == "and" || name == "or" {
		return nil, fmt.Errorf("filter: expected a tag name at %d", z.pos+1)
	}
	if strings.HasPrefix(z.s[z.pos:], "->") {
		return nil, &ErrUnsupported{What: "paths (->) in filters", Where: fmt.Sprintf("position %d", z.pos+1)}
	}
	z.spaces()
	for _, op := range []string{"==", "!=", "<=", ">=", "<", ">"} {
		if strings.HasPrefix(z.s[z.pos:], op) {
			z.pos += len(op)
			z.spaces()
			var v Value
			var err error
			switch {
			case p.keyword("true"):
				v = true
			case p.keyword("false"):
				v = false
			default:
				v, err = z.value()
				if err != nil {
					return nil, fmt.Errorf("filter: %w", err)
				}
			}
			return cmpF{name: name, op: op, val: v}, nil
		}
	}
	return hasF(name), nil
}

// Select returns the rows of a grid the filter matches (all of them for an
// empty filter).
func Select(rows []Dict, filter string) ([]Dict, error) {
	if strings.TrimSpace(filter) == "" {
		return rows, nil
	}
	f, err := ParseFilter(filter)
	if err != nil {
		return nil, err
	}
	out := []Dict{}
	for _, r := range rows {
		if f.Match(r) {
			out = append(out, r)
		}
	}
	return out, nil
}
