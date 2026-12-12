package engineering

import (
	"fmt"
	"strconv"
	"strings"
)

// Placeholders: a template's patterns name the values that change from one
// instance to the next.
//
//	{name}          the instance's name
//	{device}        any variable: a column of the instance sheet, or one of
//	                the range's variables
//	{n}             the instance's number (its row in the sheet, or the range's counter)
//	{offset+12}     a numeric variable plus (or minus) a constant
//	{n:03}          zero-padded to three digits; {n+100:04} both
//	{{ and }}       a literal brace
//
// A variable that is not defined, or arithmetic on one that is not a whole
// number, is an error that names it: an address is never half expanded.

// ExpandError is a placeholder that could not be expanded.
type ExpandError struct {
	Code  string // unknown_placeholder | not_a_number | bad_placeholder
	Value string
}

func (e *ExpandError) Error() string { return fmt.Sprintf("%s: %s", e.Code, e.Value) }

// Expand replaces the placeholders of pattern with vars.
func Expand(pattern string, vars map[string]string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(pattern); i++ {
		c := pattern[i]
		switch {
		case c == '{' && i+1 < len(pattern) && pattern[i+1] == '{':
			b.WriteByte('{')
			i++
		case c == '}' && i+1 < len(pattern) && pattern[i+1] == '}':
			b.WriteByte('}')
			i++
		case c == '{':
			end := strings.IndexByte(pattern[i:], '}')
			if end < 0 {
				return "", &ExpandError{Code: "bad_placeholder", Value: pattern[i:]}
			}
			s, err := placeholder(pattern[i+1:i+end], vars)
			if err != nil {
				return "", err
			}
			b.WriteString(s)
			i += end
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), nil
}

func placeholder(spec string, vars map[string]string) (string, error) {
	spec = strings.TrimSpace(spec)
	format := ""
	if j := strings.IndexByte(spec, ':'); j >= 0 {
		spec, format = strings.TrimSpace(spec[:j]), strings.TrimSpace(spec[j+1:])
	}
	name, offset, hasOffset := spec, int64(0), false
	if j := strings.IndexAny(spec, "+-"); j > 0 {
		n, err := strconv.ParseInt(strings.TrimSpace(spec[j:]), 10, 64)
		if err != nil {
			return "", &ExpandError{Code: "bad_placeholder", Value: "{" + spec + "}"}
		}
		name, offset, hasOffset = strings.TrimSpace(spec[:j]), n, true
	}
	key := strings.ToLower(name)
	v, ok := vars[key]
	if !ok || key == "" {
		return "", &ExpandError{Code: "unknown_placeholder", Value: name}
	}
	width := 0
	if format != "" {
		w, err := strconv.Atoi(format)
		if err != nil || w < 0 || w > 12 {
			return "", &ExpandError{Code: "bad_placeholder", Value: "{" + spec + ":" + format + "}"}
		}
		width = w
	}
	if !hasOffset && width == 0 {
		return v, nil
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil {
		return "", &ExpandError{Code: "not_a_number", Value: name + "=" + v}
	}
	n += offset
	if width > 0 {
		if n < 0 {
			return fmt.Sprintf("-%0*d", width, -n), nil
		}
		return fmt.Sprintf("%0*d", width, n), nil
	}
	return strconv.FormatInt(n, 10), nil
}

// Placeholders lists the variable names a pattern uses, lower case.
func Placeholders(pattern string) []string {
	var out []string
	seen := map[string]bool{}
	for i := 0; i < len(pattern); i++ {
		if pattern[i] != '{' {
			continue
		}
		if i+1 < len(pattern) && pattern[i+1] == '{' {
			i++
			continue
		}
		end := strings.IndexByte(pattern[i:], '}')
		if end < 0 {
			break
		}
		spec := pattern[i+1 : i+end]
		if j := strings.IndexByte(spec, ':'); j >= 0 {
			spec = spec[:j]
		}
		if j := strings.IndexAny(spec, "+-"); j > 0 {
			spec = spec[:j]
		}
		k := strings.ToLower(strings.TrimSpace(spec))
		if k != "" && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
		i += end
	}
	return out
}
