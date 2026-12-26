package calc

import (
	"fmt"
	"strings"
)

// TagSet is an organization's tags, for resolving the names of an
// expression: only these can be read.
type TagSet struct {
	byAlias map[string][]int
	byFold  map[string][]int
	ids     map[int]bool
}

// NewTagSet makes an empty set.
func NewTagSet() *TagSet {
	return &TagSet{byAlias: map[string][]int{}, byFold: map[string][]int{}, ids: map[int]bool{}}
}

// Add puts a tag in the set.
func (s *TagSet) Add(id int, alias string) {
	s.ids[id] = true
	s.byAlias[alias] = append(s.byAlias[alias], id)
	f := strings.ToLower(alias)
	s.byFold[f] = append(s.byFold[f], id)
}

// Only is the set with some of its tags: a name resolves among those, and to
// no other. nil keeps them all.
func (s *TagSet) Only(keep map[int]bool) *TagSet {
	if s == nil || keep == nil {
		return s
	}
	out := NewTagSet()
	for alias, ids := range s.byAlias {
		for _, id := range ids {
			if keep[id] {
				out.Add(id, alias)
			}
		}
	}
	return out
}

// Len is the number of tags.
func (s *TagSet) Len() int { return len(s.ids) }

// Has says whether the organization has the tag.
func (s *TagSet) Has(id int) bool { return s != nil && s.ids[id] }

// ByAlias resolves an alias: exactly, or else ignoring case; two tags with
// the same alias (on different gateways) must be named by id.
func (s *TagSet) ByAlias(alias string) (int, error) {
	if s == nil {
		return 0, ErrUnknownTag
	}
	ids := s.byAlias[alias]
	if len(ids) == 0 {
		ids = s.byFold[strings.ToLower(alias)]
	}
	switch len(ids) {
	case 0:
		return 0, ErrUnknownTag
	case 1:
		return ids[0], nil
	}
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = fmt.Sprintf("t%d", id)
	}
	return 0, fmt.Errorf("%q names %d tags (%s): name the one you mean by id", alias, len(ids), strings.Join(parts, ", "))
}
