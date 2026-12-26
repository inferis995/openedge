// Package nis2reg keeps the registers of the Sicurezza OT pack that a NIS
// entity shows to the Italian authority, ACN (docs/modules/NIS2_REGISTERS.md):
// the duties of the year with their receipts, the documents the management
// bodies approve, the relevant suppliers, the training, the
// activities and services with their category.
//
// Who may read and write is decided by the incident module's team
// (nis2.Store.Access): one incident team per organization, not two.
package nis2reg

import (
	_ "embed" // the calendar and the lists
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/ralph/industrial-edge-middleware/internal/assessment"
)

//go:embed registers.yaml
var catalogYAML []byte

// Text is a string in Italian and English.
type Text = assessment.Text

// Ref points to a passage of a source.
type Ref = assessment.Ref

// Rules of a duty.
const (
	RuleYearly         = "yearly"
	RuleListingYearEnd = "listing_year_end"
	RuleAfterListing   = "after_listing"
	RuleEvent          = "event"
	// RuleOnce is of the organization's own duties only.
	RuleOnce = "once"
)

// DutyDef is a duty of the ACN calendar.
type DutyDef struct {
	Key  string `json:"key" yaml:"key"`
	Rule string `json:"rule" yaml:"rule"`
	// From and To are the yearly window, "MM-DD".
	From string `json:"from,omitempty" yaml:"from"`
	To   string `json:"to,omitempty" yaml:"to"`
	// Listed: the duty is of the entities in the list, from the notice on.
	Listed    bool `json:"listed,omitempty" yaml:"listed"`
	FirstYear int  `json:"first_year,omitempty" yaml:"first_year"`
	Days      int  `json:"days,omitempty" yaml:"days"`
	Months    int  `json:"months,omitempty" yaml:"months"`
	// Fixed: the day set for the entities listed in a year, instead of the
	// months.
	Fixed map[int]string `json:"fixed,omitempty" yaml:"fixed"`
	// KnownUntil: the last listing year the determinations read cover; for a
	// later one the general rule is applied and marked to be verified.
	KnownUntil  int   `json:"known_until,omitempty" yaml:"known_until"`
	Title       Text  `json:"title" yaml:"title"`
	Description Text  `json:"description" yaml:"description"`
	Refs        []Ref `json:"refs" yaml:"refs"`
}

// DocType is a document the management bodies approve.
type DocType struct {
	Key   string   `json:"key" yaml:"key"`
	Title Text     `json:"title" yaml:"title"`
	Codes []string `json:"codes" yaml:"codes"`
	// ReviewMonths is the longest interval between two reviews; 0: none set.
	ReviewMonths int `json:"review_months,omitempty" yaml:"review_months"`
	Ref          Ref `json:"ref" yaml:"ref"`
}

// Item is an entry of one of the lists.
type Item struct {
	Key         string `json:"key" yaml:"key"`
	Title       Text   `json:"title" yaml:"title"`
	Description Text   `json:"description,omitempty" yaml:"description"`
	Ref         *Ref   `json:"ref,omitempty" yaml:"ref"`
}

// Model is one of the two categorisation models.
type Model struct {
	Key         int  `json:"key" yaml:"key"`
	Title       Text `json:"title" yaml:"title"`
	Description Text `json:"description" yaml:"description"`
}

// MacroArea is an area of the categorisation, with the category each model
// pre-assigns.
type MacroArea struct {
	Key        string         `json:"key" yaml:"key"`
	Title      Text           `json:"title" yaml:"title"`
	Categories map[int]string `json:"categories" yaml:"categories"`
}

// EvidenceDef says which register speaks for a measure code.
type EvidenceDef struct {
	Code     string `json:"code" yaml:"code"`
	Register string `json:"register" yaml:"register"`
	Title    Text   `json:"title" yaml:"title"`
}

// Catalog is the shipped calendar and lists.
type Catalog struct {
	Version       string              `json:"version" yaml:"version"`
	Updated       string              `json:"updated" yaml:"updated"`
	Disclaimer    Text                `json:"disclaimer" yaml:"disclaimer"`
	Sources       []assessment.Source `json:"sources" yaml:"sources"`
	Duties        []DutyDef           `json:"duties" yaml:"duties"`
	DocumentTypes []DocType           `json:"document_types" yaml:"document_types"`
	ReviewRef     Ref                 `json:"review_ref" yaml:"review_ref"`
	Relevance     []Item              `json:"relevance" yaml:"relevance"`
	Clauses       []Item              `json:"clauses" yaml:"clauses"`
	RoleGroups    []Item              `json:"role_groups" yaml:"role_groups"`
	Categories    []Item              `json:"categories" yaml:"categories"`
	Models        []Model             `json:"models" yaml:"models"`
	MacroRef      Ref                 `json:"macro_ref" yaml:"macro_ref"`
	MacroAreas    []MacroArea         `json:"macro_areas" yaml:"macro_areas"`
	Evidence      []EvidenceDef       `json:"evidence" yaml:"evidence"`
	EvidenceRef   Ref                 `json:"evidence_ref" yaml:"evidence_ref"`
}

var loadCatalog = sync.OnceValues(func() (*Catalog, error) { return parseCatalog(catalogYAML) })

// MustCatalog is the shipped catalog; a wrong one is a build defect, so it
// stops the process at start-up (and every test).
func MustCatalog() *Catalog {
	c, err := loadCatalog()
	if err != nil {
		panic("nis2reg: " + err.Error())
	}
	return c
}

// CodePattern is the code of an ACN baseline measure (GV.PO-01).
var CodePattern = regexp.MustCompile(`^[A-Z]{2}\.[A-Z]{2}-[0-9]{2}$`)

//nolint:gocyclo // one check per list
func parseCatalog(raw []byte) (*Catalog, error) {
	c := &Catalog{}
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true)
	if err := dec.Decode(c); err != nil {
		return nil, err
	}
	sources := map[string]bool{}
	for _, s := range c.Sources {
		sources[s.Key] = true
	}
	ref := func(where string, r Ref) error {
		if !sources[r.Source] || r.Ref == "" {
			return fmt.Errorf("%s: reference to an unknown source %q", where, r.Source)
		}
		return nil
	}
	seen := map[string]bool{}
	once := func(list, key string, t Text) error {
		if key == "" || t.It == "" || t.En == "" {
			return fmt.Errorf("%s %q: key and both languages are required", list, key)
		}
		if seen[list+"/"+key] {
			return fmt.Errorf("%s %q: twice", list, key)
		}
		seen[list+"/"+key] = true
		return nil
	}
	for i := range c.Duties {
		d := &c.Duties[i]
		if err := once("duty", d.Key, d.Title); err != nil {
			return nil, err
		}
		if len(d.Refs) == 0 {
			return nil, fmt.Errorf("duty %s: no legal source", d.Key)
		}
		for _, r := range d.Refs {
			if err := ref("duty "+d.Key, r); err != nil {
				return nil, err
			}
		}
		switch d.Rule {
		case RuleYearly:
			for _, md := range []string{d.From, d.To} {
				if _, err := time.Parse("01-02", md); err != nil {
					return nil, fmt.Errorf("duty %s: window %q", d.Key, md)
				}
			}
			if d.To < d.From {
				return nil, fmt.Errorf("duty %s: the window ends before it starts", d.Key)
			}
		case RuleAfterListing:
			if d.Months <= 0 {
				return nil, fmt.Errorf("duty %s: months", d.Key)
			}
			for y, day := range d.Fixed {
				if _, err := parseDay(day); err != nil {
					return nil, fmt.Errorf("duty %s: %d: %v", d.Key, y, err)
				}
			}
		case RuleEvent:
			if d.Days <= 0 {
				return nil, fmt.Errorf("duty %s: days", d.Key)
			}
		case RuleListingYearEnd:
		default:
			return nil, fmt.Errorf("duty %s: rule %q", d.Key, d.Rule)
		}
	}
	for i := range c.DocumentTypes {
		d := &c.DocumentTypes[i]
		if err := once("document", d.Key, d.Title); err != nil {
			return nil, err
		}
		if err := ref("document "+d.Key, d.Ref); err != nil {
			return nil, err
		}
		for _, code := range d.Codes {
			if !CodePattern.MatchString(code) {
				return nil, fmt.Errorf("document %s: code %q", d.Key, code)
			}
		}
	}
	for list, items := range map[string][]Item{"relevance": c.Relevance, "clause": c.Clauses, "role group": c.RoleGroups, "category": c.Categories} {
		for _, it := range items {
			if err := once(list, it.Key, it.Title); err != nil {
				return nil, err
			}
			if it.Ref != nil {
				if err := ref(list+" "+it.Key, *it.Ref); err != nil {
					return nil, err
				}
			}
		}
	}
	for _, m := range c.MacroAreas {
		if err := once("macro-area", m.Key, m.Title); err != nil {
			return nil, err
		}
		for _, model := range c.Models {
			if !seen["category/"+m.Categories[model.Key]] {
				return nil, fmt.Errorf("macro-area %s: category of model %d", m.Key, model.Key)
			}
		}
	}
	for _, e := range c.Evidence {
		if !CodePattern.MatchString(e.Code) {
			return nil, fmt.Errorf("evidence: code %q", e.Code)
		}
		if err := once("evidence", e.Code, e.Title); err != nil {
			return nil, err
		}
	}
	for _, r := range []Ref{c.ReviewRef, c.MacroRef, c.EvidenceRef} {
		if err := ref("list", r); err != nil {
			return nil, err
		}
	}
	return c, nil
}

func itemKeys(items []Item) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Key)
	}
	return out
}

func itemTitle(items []Item, key, lang string) string {
	for _, it := range items {
		if it.Key == key {
			return it.Title.In(lang)
		}
	}
	return key
}

func (c *Catalog) duty(key string) *DutyDef {
	for i := range c.Duties {
		if c.Duties[i].Key == key {
			return &c.Duties[i]
		}
	}
	return nil
}

func (c *Catalog) docType(key string) *DocType {
	for i := range c.DocumentTypes {
		if c.DocumentTypes[i].Key == key {
			return &c.DocumentTypes[i]
		}
	}
	return nil
}

func (c *Catalog) macroArea(key string) *MacroArea {
	for i := range c.MacroAreas {
		if c.MacroAreas[i].Key == key {
			return &c.MacroAreas[i]
		}
	}
	return nil
}

// ---- days -------------------------------------------------------------------

// Days are kept as "2027-02-28" text, end to end: a term of the authority is
// a calendar day of the entity, with no hour or zone to convert, and the
// strings sort as the days do.

const dayLayout = "2006-01-02"

func parseDay(s string) (time.Time, error) {
	t, err := time.Parse(dayLayout, s)
	if err != nil || t.Year() < 1990 || t.Year() > 2200 {
		return time.Time{}, invalid("%q is not a day (YYYY-MM-DD)", s)
	}
	return t, nil
}

// addDays moves a valid day.
func addDays(day string, n int) string {
	t, err := time.Parse(dayLayout, day)
	if err != nil {
		return day
	}
	return t.AddDate(0, 0, n).Format(dayLayout)
}

// addMonths moves a valid day by whole months; when the month reached has no
// such day the term ends on its last one (31 May plus nine months is the end
// of February, not 3 March).
func addMonths(day string, n int) string {
	t, err := time.Parse(dayLayout, day)
	if err != nil {
		return day
	}
	first := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, n, 0)
	last := first.AddDate(0, 1, -1).Day()
	d := t.Day()
	if d > last {
		d = last
	}
	return first.AddDate(0, 0, d-1).Format(dayLayout)
}

// daysBetween counts the days from a to b (negative when b is before).
func daysBetween(a, b string) int {
	x, err1 := time.Parse(dayLayout, a)
	y, err2 := time.Parse(dayLayout, b)
	if err1 != nil || err2 != nil {
		return 0
	}
	return int(y.Sub(x).Hours() / 24)
}

func yearOf(day string) int {
	if len(day) < 4 {
		return 0
	}
	y, _ := strconv.Atoi(day[:4])
	return y
}
