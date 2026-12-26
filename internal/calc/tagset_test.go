package calc

import (
	"errors"
	"testing"
)

// With some of its tags only, a name resolves among those: one that two areas
// use is not ambiguous for who sees one of them, and one of elsewhere does not
// exist.
func TestOnly(t *testing.T) {
	set := NewTagSet()
	set.Add(1, "Temp")
	set.Add(2, "Temp")
	set.Add(3, "Level")
	if set.Only(nil) != set {
		t.Error("no limit makes another set")
	}
	if _, err := set.ByAlias("Temp"); err == nil || errors.Is(err, ErrUnknownTag) {
		t.Errorf("two tags of the same name: %v", err)
	}
	mine := set.Only(map[int]bool{2: true, 9: true})
	if id, err := mine.ByAlias("temp"); err != nil || id != 2 {
		t.Errorf("Temp is %d, %v", id, err)
	}
	if _, err := mine.ByAlias("Level"); !errors.Is(err, ErrUnknownTag) {
		t.Errorf("a tag of elsewhere: %v", err)
	}
	if mine.Len() != 1 || mine.Has(1) || mine.Has(3) || !mine.Has(2) {
		t.Errorf("%d tags", mine.Len())
	}
	if (*TagSet)(nil).Only(map[int]bool{1: true}) != nil {
		t.Error("nothing of nothing")
	}
}
