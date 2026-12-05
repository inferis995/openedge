package equipment

import (
	"fmt"
	"strings"
)

// Widget is a synoptic widget, as the synoptics API stores it.
type Widget struct {
	ID     string                 `json:"id"`
	Type   string                 `json:"type"`
	X      int                    `json:"x"`
	Y      int                    `json:"y"`
	W      int                    `json:"w"`
	H      int                    `json:"h"`
	TagID  *int                   `json:"tagId"`
	Label  string                 `json:"label,omitempty"`
	Config map[string]interface{} `json:"config"`
}

// Bound is a role's tag, with what the drawing shows of it.
type Bound struct {
	TagID int
	Unit  string
}

// Layout draws a unit's synoptic: the template's fixed drawing (title,
// ducts, pipes) and a widget per role that has a tag, in its place. title
// names the page. Roles with no tag are left out rather than drawn empty.
func Layout(t *Template, roles map[string]Bound, title string) []Widget {
	out := make([]Widget, 0, len(t.Static)+len(roles))
	for i, s := range t.Static {
		cfg := copyCfg(s.Config)
		label := s.Label
		if s.Widget == "label" && i == 0 && strings.TrimSpace(title) != "" {
			label = title
		}
		// Air moves in a duct while its fan runs.
		if s.Widget == "duct" {
			fan := "supply_fan"
			if cfg["ductType"] == "extract" {
				fan = "return_fan"
			}
			if b, ok := roles[fan]; ok {
				cfg["tagFlow"] = b.TagID
			}
		}
		out = append(out, Widget{ID: fmt.Sprintf("%s-static-%d", t.ID, i), Type: s.Widget, X: s.X, Y: s.Y, W: s.W, H: s.H, Label: label, Config: cfg})
	}
	for i := range t.Roles {
		r := &t.Roles[i]
		b, ok := roles[r.ID]
		if !ok {
			continue
		}
		cfg := copyCfg(r.Config)
		if b.Unit != "" && (r.Widget == "value" || r.Widget == "setpoint" || r.Widget == "gauge") {
			cfg["unit"] = b.Unit
		}
		id := b.TagID
		out = append(out, Widget{ID: fmt.Sprintf("%s-%s", t.ID, r.ID), Type: r.Widget, X: r.X, Y: r.Y, W: r.W, H: r.H,
			TagID: &id, Label: r.Label, Config: cfg})
	}
	return out
}

func copyCfg(m map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(m)+2)
	for k, v := range m {
		out[k] = v
	}
	return out
}
