package decoder

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Path is where a value is inside a JSON document: the names of the fields,
// and the indexes of the arrays, from the outside in.
type Path []string

// ParsePath reads a path as people write it:
//
//	temp  data.temp  data.sensors[0].temp  [2].v  $.data.temp
//	data\.temp (one field, whose name has a dot)
//
// An index can also be written as a field, data.sensors.0.temp. An empty text
// is the whole document.
func ParsePath(text string) (Path, error) {
	s := strings.TrimSpace(text)
	if rest, ok := strings.CutPrefix(s, "$"); ok && (rest == "" || rest[0] == '.' || rest[0] == '[') {
		s = strings.TrimPrefix(rest, ".")
	}
	if s == "" {
		return nil, nil
	}
	bad := func(why string) (Path, error) {
		return nil, fmt.Errorf("json_path %q: %s; write it as data.sensors[0].temp, with \\ before a dot that is part of a name", text, why)
	}
	var (
		p     Path
		name  strings.Builder
		named = false // the segment being read has a name, not only an index
		index = false // the last thing read is an index
	)
	end := func() {
		if named {
			p = append(p, name.String())
		}
		name.Reset()
		named = false
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '.':
			if !named && !index {
				return bad("a name is empty")
			}
			end()
			index = false
			if i == len(s)-1 {
				return bad("it ends with a dot")
			}
		case c == '[':
			end()
			length := strings.IndexByte(s[i:], ']')
			if length < 0 {
				return bad("a [ is not closed")
			}
			n := s[i+1 : i+length]
			if !isIndex(n) {
				return bad("an index is a number from 0 up")
			}
			p = append(p, n)
			index = true
			i += length
		case index:
			return bad("after an index comes a dot")
		case c == '\\' && i < len(s)-1 && strings.IndexByte(`.[\`, s[i+1]) >= 0:
			i++
			name.WriteByte(s[i])
			named = true
		default:
			name.WriteByte(c)
			named = true
		}
	}
	end()
	return p, nil
}

func isIndex(s string) bool {
	_, err := strconv.ParseUint(s, 10, 31)
	return err == nil && s[0] != '+'
}

// Lookup finds what is at the path in a parsed document. ok is false when
// there is nothing there.
func (p Path) Lookup(root interface{}) (v interface{}, ok bool) {
	for _, name := range p {
		switch node := root.(type) {
		case map[string]interface{}:
			if root, ok = node[name]; !ok {
				return nil, false
			}
		case []interface{}:
			i, err := strconv.Atoi(name)
			if err != nil || i < 0 || i >= len(node) {
				return nil, false
			}
			root = node[i]
		default:
			return nil, false
		}
	}
	return root, true
}

// Wrap makes the document that has v at the path and nothing else, to write
// it. An index has no such document: what the other elements are is not known.
func (p Path) Wrap(v interface{}) (interface{}, error) {
	for i := len(p) - 1; i >= 0; i-- {
		if isIndex(p[i]) {
			return nil, fmt.Errorf("the value is element %s of an array: a write cannot name it", p[i])
		}
		v = map[string]interface{}{p[i]: v}
	}
	return v, nil
}

// CheckAddress checks the topic and the json_path of a tag of an MQTT gateway,
// for whoever is configuring it.
func CheckAddress(topic string, jsonPath *string) error {
	switch {
	case strings.ContainsAny(topic, "+#"):
		return errors.New("a tag reads one topic: write it whole, without + or #")
	case strings.HasPrefix(topic, "$share/"):
		return errors.New("a shared subscription ($share/…) is not a topic: write only the topic")
	case strings.ContainsRune(topic, 0):
		return errors.New("the topic holds a character that MQTT does not allow")
	}
	if jsonPath == nil {
		return nil
	}
	_, err := ParsePath(*jsonPath)
	return err
}
