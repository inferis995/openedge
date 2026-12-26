package tagsheet

import (
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagaddr"
	"github.com/ralph/industrial-edge-middleware/internal/tagstore"
)

// The writes of rows to the tags table, shared by the gateway's sheet import
// (internal/handlers) and bulk engineering (internal/engineering), so that a
// tag made either way is checked, and gets its defaults, the same way.

// New is the tag a row creates on a gateway, as g wants its address.
func New(g tagaddr.Gateway, gatewayID int, r *Row) (models.Tag, error) {
	t := models.NewTag(gatewayID, "", "", "")
	if err := r.Apply(&t); err != nil {
		return t, err
	}
	if err := tagstore.Check(&t); err != nil {
		return t, err
	}
	err := g.Fit(&t) // corrects the address
	return t, err
}

// Changed is a tag as a row leaves it, and the columns that differ.
func Changed(g tagaddr.Gateway, old *models.Tag, r *Row) (t models.Tag, columns []string, err error) {
	t = *old
	if err = r.Apply(&t); err != nil {
		return t, nil, err
	}
	if err = tagstore.Check(&t); err != nil {
		return t, nil, err
	}
	if tagaddr.Moved(old, &t) {
		if err = g.Fit(&t); err != nil {
			return t, nil, err
		}
	}
	columns = tagstore.Changed(old, &t)
	return t, columns, nil
}

// SameName finds the tags that would have the name of another tag of their
// gateway, whose topic they would share: by index in after, the address of the
// other one. before is the tags as they are, after what the rows make of them
// (nil for a row that makes none).
func SameName(before, after []*models.Tag) map[int]string {
	type name struct {
		gateway int
		alias   string
	}
	of := func(t *models.Tag) name { return name{t.GatewayID, strings.ToLower(t.Alias)} }
	changed := map[int]bool{}
	for _, t := range after {
		if t != nil && t.ID != 0 {
			changed[t.ID] = true
		}
	}
	address := make(map[name]string, len(before)+len(after))
	for _, t := range before {
		if !changed[t.ID] {
			address[of(t)] = t.Code
		}
	}
	out := map[int]string{}
	for i, t := range after {
		if t == nil {
			continue
		}
		if other, taken := address[of(t)]; taken {
			out[i] = other
			continue
		}
		address[of(t)] = t.Code
	}
	return out
}
