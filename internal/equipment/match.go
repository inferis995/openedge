package equipment

import (
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Candidate is a tag that may play a role.
type Candidate struct {
	ID        int    `json:"id"`
	Name      string `json:"name"` // the alias: Desigo's object name after a BACnet import
	Code      string `json:"code"`
	Unit      string `json:"unit"`
	DataType  string `json:"data_type"`
	HasLabels bool   `json:"has_labels"` // state texts: a multi-state point
}

// Kind is the kind of value the tag carries.
func (c *Candidate) Kind() Kind {
	switch strings.ToUpper(c.DataType) {
	case "BOOL":
		return Binary
	case "DINT":
		if c.HasLabels {
			return MultiState
		}
	}
	return Analog
}

// Assignment is a role and the tag proposed for it.
type Assignment struct {
	Role     string `json:"role"`
	Label    string `json:"label"`
	Required bool   `json:"required"`
	TagID    int    `json:"tag_id"`
	TagName  string `json:"tag_name"`
	Score    int    `json:"score"`
}

// Match is a template's reading of a set of tags.
type Match struct {
	Template string       `json:"template"`
	Name     string       `json:"name"`
	Score    int          `json:"score"`
	Assigned []Assignment `json:"assigned"`
	// Missing are roles the template expects and found no tag for; the
	// required ones make a poor match.
	Missing []string `json:"missing"`
	// Unused are tags no role took.
	Unused []int `json:"unused"`
}

var (
	compileMu sync.Mutex
	compiled  = map[string]*regexp.Regexp{}
)

func re(p string) *regexp.Regexp {
	compileMu.Lock()
	defer compileMu.Unlock()
	r, ok := compiled[p]
	if !ok {
		r = regexp.MustCompile(`(?i)` + p)
		compiled[p] = r
	}
	return r
}

var (
	commandWord  = regexp.MustCompile(`(?i)(^|[^a-z0-9])(cmd|command|comando|sp|setp|setpoint)([^a-z0-9]|$)|(cmd|sp)$`)
	feedbackWord = regexp.MustCompile(`(?i)(^|[^a-z0-9])(fb|feedback|status|stato|run|marcia)([^a-z0-9]|$)`)
)

// Score is how well a tag fits a role: 0 for not at all. The name decides
// (a role is never given by its unit alone, except for a measurement whose
// unit says what it is, like volts); the unit and the kind confirm.
func Score(r *Role, c *Candidate) int {
	if !kindFits(r, c) {
		return 0
	}
	score := nameScore(r, c)
	score = unitScore(r, c, score)
	if score <= 0 {
		return 0
	}
	// A setpoint or command is not a reading, and the other way round.
	isCommand := commandWord.MatchString(c.Name)
	switch {
	case r.Command && isCommand, !r.Command && !isCommand && feedbackWord.MatchString(c.Name):
		score += 4
	case r.Command != isCommand:
		score -= 5
	}
	if score < 0 {
		return 0
	}
	return score
}

func kindFits(r *Role, c *Candidate) bool {
	for _, k := range r.Kinds {
		if k == c.Kind() || (k == MultiState && c.Kind() == Analog && models.ShownType(c.DataType, false).Integer()) {
			return true
		}
	}
	return false
}

// nameScore: 10 when the name matches, 6 when only the code does.
func nameScore(r *Role, c *Candidate) int {
	score := 0
	for _, p := range r.Patterns {
		if re(p).MatchString(c.Name) {
			return 10
		}
		if re(p).MatchString(c.Code) {
			score = 6
		}
	}
	return score
}

// unitScore confirms a name with the unit, or names a measurement by a unit
// that says what it is.
func unitScore(r *Role, c *Candidate, score int) int {
	unitOK := false
	for _, u := range r.Units {
		if c.Unit != "" && strings.EqualFold(u, c.Unit) {
			unitOK = true
		}
	}
	switch {
	case score > 0 && unitOK:
		return score + 3
	case score == 0 && unitOK && unitIdentifies(c.Unit):
		return 3
	case score > 0 && len(r.Units) > 0 && c.Unit != "" && !unitOK:
		return score - 4 // named like it, measured in something else
	}
	return score
}

// unitIdentifies: units that say what is measured on their own.
func unitIdentifies(u string) bool {
	switch u {
	case "V", "kV", "A", "kW", "MW", "kWh", "MWh", "Hz", "cos φ", "kVA", "kvar":
		return true
	}
	return false
}

// MatchTemplate assigns tags to a template's roles: the best pairs first,
// each tag to one role at most.
func MatchTemplate(t *Template, cands []Candidate) Match {
	type pair struct {
		role, cand, score int
	}
	var pairs []pair
	for ri := range t.Roles {
		for ci := range cands {
			if s := Score(&t.Roles[ri], &cands[ci]); s > 0 {
				pairs = append(pairs, pair{ri, ci, s})
			}
		}
	}
	sort.SliceStable(pairs, func(i, j int) bool {
		if pairs[i].score != pairs[j].score {
			return pairs[i].score > pairs[j].score
		}
		return pairs[i].role < pairs[j].role
	})
	roleTaken := map[int]bool{}
	candTaken := map[int]bool{}
	m := Match{Template: t.ID, Name: t.Name}
	byRole := map[int]Assignment{}
	for _, p := range pairs {
		if roleTaken[p.role] || candTaken[p.cand] {
			continue
		}
		roleTaken[p.role], candTaken[p.cand] = true, true
		r, c := &t.Roles[p.role], &cands[p.cand]
		byRole[p.role] = Assignment{Role: r.ID, Label: r.Label, Required: r.Required, TagID: c.ID, TagName: c.Name, Score: p.score}
	}
	for ri := range t.Roles {
		r := &t.Roles[ri]
		a, ok := byRole[ri]
		if !ok {
			m.Missing = append(m.Missing, r.ID)
			if r.Required {
				m.Score -= 30
			}
			continue
		}
		m.Assigned = append(m.Assigned, a)
		m.Score += a.Score
		if r.Required {
			m.Score += 20
		}
	}
	for ci := range cands {
		if !candTaken[ci] {
			m.Unused = append(m.Unused, cands[ci].ID)
		}
	}
	return m
}

// Best reads the tags with every template and returns the matches, best
// first.
func Best(cands []Candidate) []Match {
	return BestOf(Templates, cands)
}

// BestOf is Best among the templates given.
func BestOf(templates []Template, cands []Candidate) []Match {
	out := make([]Match, 0, len(templates))
	for i := range templates {
		out = append(out, MatchTemplate(&templates[i], cands))
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return out
}
