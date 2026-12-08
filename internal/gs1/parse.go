package gs1

import (
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
)

// Parse reads what a scanner or a person gives: a GS1 Digital Link URI
// (what a GS1 QR code carries), an element string in brackets
// "(01)…(10)…", or the raw element string of a GS1-128, DataMatrix or QR
// symbol, with or without its symbology identifier (]C1, ]d2, ]Q3, ]e0)
// and with GS (ASCII 29) after the variable-length fields. Every element
// is validated.
func Parse(s string) ([]Element, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("empty code")
	}
	var els []Element
	var err error
	switch {
	case strings.HasPrefix(strings.ToLower(s), "http://") || strings.HasPrefix(strings.ToLower(s), "https://"):
		els, err = parseDigitalLink(s)
	case strings.HasPrefix(s, "("):
		els, err = parseBracketed(s)
	default:
		for _, id := range []string{"]C1", "]d2", "]Q3", "]e0", "]J1"} {
			s = strings.TrimPrefix(s, id)
		}
		// Some keyboard-wedge scanners send FNC1 as a leading GS.
		s = strings.TrimLeft(s, string(GS))
		els, err = parseRaw(s)
	}
	if err != nil {
		return nil, err
	}
	if err := Check(els); err != nil {
		return nil, err
	}
	return els, nil
}

// lookup finds the AI a string begins with.
func lookup(s string) (AI, bool) {
	for n := 2; n <= 4 && n <= len(s); n++ {
		if a, ok := Table[s[:n]]; ok {
			return a, true
		}
	}
	return AI{}, false
}

func parseRaw(s string) ([]Element, error) {
	var out []Element
	for len(s) > 0 {
		a, ok := lookup(s)
		if !ok {
			n := len(s)
			if n > 4 {
				n = 4
			}
			return nil, fmt.Errorf("unknown AI at %q", s[:n])
		}
		s = s[len(a.Code):]
		var v string
		if !needsSeparator(a.Code) {
			if len(s) < a.Max {
				return nil, fmt.Errorf("(%s) %s: too short", a.Code, a.Title)
			}
			v, s = s[:a.Max], s[a.Max:]
		} else {
			end := strings.IndexRune(s, GS)
			if end < 0 {
				end = len(s)
			}
			v, s = s[:end], strings.TrimPrefix(s[end:], string(GS))
		}
		out = append(out, Element{AI: a.Code, Value: v})
	}
	return out, nil
}

func parseBracketed(s string) ([]Element, error) {
	var out []Element
	for len(s) > 0 {
		if s[0] != '(' {
			return nil, errors.New("expected ( before an AI")
		}
		end := strings.IndexByte(s, ')')
		if end < 0 {
			return nil, errors.New("missing ) after an AI")
		}
		ai := s[1:end]
		s = s[end+1:]
		next := strings.IndexByte(s, '(')
		// A value may hold a bracket itself: only "(" followed by a known
		// AI and ")" starts the next element.
		for next >= 0 {
			if a, ok := lookup(s[next+1:]); ok && strings.HasPrefix(s[next+1+len(a.Code):], ")") {
				break
			}
			n := strings.IndexByte(s[next+1:], '(')
			if n < 0 {
				next = -1
				break
			}
			next += 1 + n
		}
		if next < 0 {
			next = len(s)
		}
		out = append(out, Element{AI: ai, Value: s[:next]})
		s = s[next:]
	}
	return out, nil
}

// shortNames are the convenience alphas of GS1 Digital Link 1.0, still
// found in older codes.
var shortNames = map[string]string{
	"gtin": "01", "sscc": "00", "gln": "414", "cpv": "22", "lot": "10", "ser": "21", "exp": "17",
}

// primaryKeys may begin the path of a Digital Link URI; each is followed
// by its qualifiers, in this order.
var primaryKeys = map[string][]string{
	"01":  {"22", "10", "21"},
	"00":  nil,
	"414": {"254"},
}

func parseDigitalLink(raw string) ([]Element, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("digital link: %v", err)
	}
	segs := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	start := -1
	for i := 0; i+1 < len(segs); i++ {
		k := segs[i]
		if a, ok := shortNames[k]; ok {
			k = a
		}
		if _, ok := primaryKeys[k]; ok {
			start = i
			break
		}
	}
	if start < 0 {
		return nil, errors.New("digital link: no GS1 primary key (01, 00 or 414) in the path")
	}
	var out []Element
	rest := segs[start:]
	if len(rest)%2 != 0 {
		return nil, errors.New("digital link: an AI without its value in the path")
	}
	for i := 0; i < len(rest); i += 2 {
		ai := rest[i]
		if a, ok := shortNames[ai]; ok {
			ai = a
		}
		v, err := url.PathUnescape(rest[i+1])
		if err != nil {
			return nil, fmt.Errorf("digital link: %v", err)
		}
		out = append(out, Element{AI: ai, Value: v})
	}
	// A GTIN shorter than 14 digits is allowed in the URI.
	if out[0].AI == "01" && len(out[0].Value) < 14 {
		if g, err := NormalizeGTIN(out[0].Value); err == nil {
			out[0].Value = g
		}
	}
	q := u.Query()
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		ai := k
		if a, ok := shortNames[k]; ok {
			ai = a
		}
		if _, ok := Table[ai]; !ok {
			continue // other query parameters (linkType, …) are not data
		}
		out = append(out, Element{AI: ai, Value: q.Get(k)})
	}
	return out, nil
}

// unreserved: the characters RFC 3986 leaves as they are; GS1 Digital Link
// percent-encodes every other one in a value.
func escape(v string) string {
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.' || c == '_' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// DefaultResolver is GS1's own resolver: a Digital Link on it works with
// any GS1 scanner app even when the company runs none.
const DefaultResolver = "https://id.gs1.org"

// DigitalLink builds the GS1 Digital Link URI of the elements on a
// resolver (DefaultResolver when empty): the primary key (01, 00 or 414)
// and its qualifiers in the path, the other AIs as query parameters
// ordered by AI.
func DigitalLink(resolver string, els []Element) (string, error) {
	if err := Check(els); err != nil {
		return "", err
	}
	resolver = strings.TrimRight(strings.TrimSpace(resolver), "/")
	if resolver == "" {
		resolver = DefaultResolver
	}
	by := map[string]string{}
	for _, e := range els {
		by[e.AI] = e.Value
	}
	var key string
	for _, k := range []string{"01", "00", "414"} {
		if _, ok := by[k]; ok {
			key = k
			break
		}
	}
	if key == "" {
		return "", errors.New("digital link: a GTIN (01), an SSCC (00) or a GLN (414) is needed")
	}
	var b strings.Builder
	b.WriteString(resolver + "/" + key + "/" + escape(by[key]))
	used := map[string]bool{key: true}
	for _, q := range primaryKeys[key] {
		if v, ok := by[q]; ok {
			b.WriteString("/" + q + "/" + escape(v))
			used[q] = true
		}
	}
	var rest []string
	for _, e := range els {
		if !used[e.AI] {
			rest = append(rest, e.AI)
		}
	}
	sort.Strings(rest)
	for i, ai := range rest {
		if i == 0 {
			b.WriteByte('?')
		} else {
			b.WriteByte('&')
		}
		b.WriteString(ai + "=" + escape(by[ai]))
	}
	return b.String(), nil
}
