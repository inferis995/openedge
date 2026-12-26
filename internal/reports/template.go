package reports

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Section types.
const (
	SectionTable  = "table"
	SectionChart  = "chart"
	SectionKPI    = "kpi"
	SectionAlarms = "alarms"
	SectionText   = "text"
	// SectionAlarmKPI is the alarm system's performance (ISA-18.2): rates,
	// floods, bad actors, chattering, stale alarms, MTTA/MTTR.
	SectionAlarmKPI = "alarm_kpi"
)

// Aggregates a table, a chart or a tile can show for a tag over a stretch of
// time.
const (
	AggAvg      = "avg"      // mean over the time
	AggMin      = "min"      // lowest value
	AggMax      = "max"      // highest value
	AggLast     = "last"     // value at the end
	AggSum      = "sum"      // sum of the readings
	AggCount    = "count"    // number of readings
	AggDelta    = "delta"    // growth of a counter (energy meter, pieces), through its resets
	AggIntegral = "integral" // value × hours: kW in, kWh out; of a BOOL, the hours it was on
)

// Aggregates is every aggregate, in display order.
var Aggregates = []string{AggAvg, AggMin, AggMax, AggLast, AggSum, AggCount, AggDelta, AggIntegral}

// Definition is a report template: what goes in the document. It is stored
// as JSON and is deliberately generic — the energy monthly report with its
// F1/F2/F3 columns, an OEE shift report and a HACCP temperature log are all
// a header and a list of sections.
type Definition struct {
	Title string `json:"title"`
	// Language of the fixed words in the document (headings, column names):
	// "it" (default) or "en".
	Language    string    `json:"language,omitempty"`
	Orientation string    `json:"orientation,omitempty"` // portrait (default) | landscape
	Header      Header    `json:"header"`
	Sections    []Section `json:"sections"`
	// Calendar of time bands: the key of a shipped preset (Presets) or
	// "calendar:<id>" for one of the organization's calendars. Tables with
	// by_band, charts and tiles with a band use it.
	Calendar string `json:"calendar,omitempty"`
	// Vertical marks a template a vertical pack ships (energy, oee, haccp);
	// informational.
	Vertical string `json:"vertical,omitempty"`
}

// Header is the top of the first page.
type Header struct {
	ShowOrganization bool   `json:"show_organization"`
	ShowLogo         bool   `json:"show_logo"`
	SiteID           int    `json:"site_id,omitempty"`
	Subtitle         string `json:"subtitle,omitempty"`
	// HidePeriod leaves the period out of the header (a record's report).
	HidePeriod bool `json:"hide_period,omitempty"`
}

// Section is one block of the document. Which fields count depends on Type.
type Section struct {
	Type  string `json:"type"`
	Title string `json:"title,omitempty"`

	// table, chart
	Tags []int `json:"tags,omitempty"`
	// table: the columns, one per aggregate (and per band with ByBand)
	Aggregates []string `json:"aggregates,omitempty"`
	ByBand     bool     `json:"by_band,omitempty"`
	// table, chart, tiles: decimals shown (default 2)
	Decimals *int `json:"decimals,omitempty"`

	// chart
	Chart     string `json:"chart,omitempty"`     // line (default) | bar
	Aggregate string `json:"aggregate,omitempty"` // per point; avg by default
	Interval  string `json:"interval,omitempty"`  // auto (default) | hour | day
	Stacked   bool   `json:"stacked,omitempty"`   // bar: stack the tags

	// kpi
	Tiles []Tile `json:"tiles,omitempty"`

	// alarms
	Severities []string `json:"severities,omitempty"` // all when empty
	Top        int      `json:"top,omitempty"`        // tags with most alarms (default 10)
	List       bool     `json:"list,omitempty"`       // list the alarms themselves
	Limit      int      `json:"limit,omitempty"`      // at most this many listed (default 50)

	// text
	Text string `json:"text,omitempty"`

	// Params are the settings of a section type a vertical pack adds
	// (RegisterSection): the energy balance's site and meters, an EnPI's id.
	// The pack reads and checks them; the report engine keeps them as they are.
	Params json.RawMessage `json:"params,omitempty"`
}

// Tile is one KPI tile: a tag's aggregate over the period, or over one band.
type Tile struct {
	Label     string `json:"label"`
	TagID     int    `json:"tag_id"`
	Aggregate string `json:"aggregate"`
	Band      string `json:"band,omitempty"`
	Unit      string `json:"unit,omitempty"`
	Decimals  *int   `json:"decimals,omitempty"`
}

// Limits on a template: a report reads every tag it names over the period.
const (
	MaxSections        = 40
	MaxTagsPerSection  = 50
	MaxTilesPerSection = 24
	MaxTextLength      = 10000
)

func validAggregate(a string) bool {
	for _, x := range Aggregates {
		if x == a {
			return true
		}
	}
	return false
}

// Normalize fills the defaults in place.
func (d *Definition) Normalize() {
	d.Title = strings.TrimSpace(d.Title)
	if d.Language != "en" {
		d.Language = "it"
	}
	if d.Orientation != "landscape" {
		d.Orientation = "portrait"
	}
	for i := range d.Sections {
		s := &d.Sections[i]
		switch s.Type {
		case SectionChart:
			if s.Chart != "bar" {
				s.Chart = "line"
			}
			if s.Aggregate == "" {
				s.Aggregate = AggAvg
			}
			if s.Interval == "" {
				s.Interval = "auto"
			}
		case SectionTable:
			if len(s.Aggregates) == 0 {
				s.Aggregates = []string{AggAvg, AggMin, AggMax}
			}
		case SectionAlarms:
			if s.Top <= 0 {
				s.Top = 10
			}
			if s.Limit <= 0 {
				s.Limit = 50
			}
		}
	}
}

// Validate checks the definition: structure only; that the tags belong to
// the organization is checked by the store.
func (d *Definition) Validate() error {
	if d.Title == "" {
		return fmt.Errorf("the template needs a title")
	}
	if len(d.Title) > 200 {
		return fmt.Errorf("the title is at most 200 characters")
	}
	if len(d.Sections) == 0 {
		return fmt.Errorf("the template needs at least one section")
	}
	if len(d.Sections) > MaxSections {
		return fmt.Errorf("a template has at most %d sections", MaxSections)
	}
	bandsNeeded := false
	for i := range d.Sections {
		usesBands, err := d.Sections[i].validate(i + 1)
		if err != nil {
			return err
		}
		bandsNeeded = bandsNeeded || usesBands
	}
	if bandsNeeded && d.Calendar == "" {
		return fmt.Errorf("a section uses time bands: choose a calendar")
	}
	if d.Calendar != "" && !strings.HasPrefix(d.Calendar, "calendar:") {
		if _, ok := Presets[d.Calendar]; !ok {
			return fmt.Errorf("unknown calendar %q", d.Calendar)
		}
	}
	return nil
}

// validate checks section n and says whether it uses time bands.
func (s *Section) validate(n int) (bool, error) {
	if len(s.Tags) > MaxTagsPerSection {
		return false, fmt.Errorf("section %d: at most %d tags", n, MaxTagsPerSection)
	}
	if s.Decimals != nil && (*s.Decimals < 0 || *s.Decimals > 6) {
		return false, fmt.Errorf("section %d: decimals are 0 to 6", n)
	}
	switch s.Type {
	case SectionTable:
		if len(s.Tags) == 0 {
			return false, fmt.Errorf("section %d (table): pick at least one tag", n)
		}
		for _, a := range s.Aggregates {
			if !validAggregate(a) {
				return false, fmt.Errorf("section %d: unknown aggregate %q", n, a)
			}
		}
		return s.ByBand, nil
	case SectionChart:
		return false, s.validateChart(n)
	case SectionKPI:
		return s.validateTiles(n)
	case SectionAlarms:
		for _, sv := range s.Severities {
			if sv != "info" && sv != "warning" && sv != "critical" {
				return false, fmt.Errorf("section %d: severities are info, warning, critical", n)
			}
		}
		if s.Limit > 1000 {
			return false, fmt.Errorf("section %d: at most 1000 alarms listed", n)
		}
		return false, nil
	case SectionAlarmKPI:
		return false, nil
	case SectionText:
		if strings.TrimSpace(s.Text) == "" {
			return false, fmt.Errorf("section %d (text): write something", n)
		}
		if len(s.Text) > MaxTextLength {
			return false, fmt.Errorf("section %d (text): at most %d characters", n, MaxTextLength)
		}
		return false, nil
	}
	if k, ok := extraSections[s.Type]; ok {
		if k.Validate != nil {
			if err := k.Validate(s); err != nil {
				return false, fmt.Errorf("section %d (%s): %v", n, s.Type, err)
			}
		}
		return k.UsesBands, nil
	}
	return false, fmt.Errorf("section %d: unknown type %q (%s)", n, s.Type, strings.Join(SectionTypes(), ", "))
}

func (s *Section) validateChart(n int) error {
	if len(s.Tags) == 0 {
		return fmt.Errorf("section %d (chart): pick at least one tag", n)
	}
	if len(s.Tags) > 12 {
		return fmt.Errorf("section %d (chart): at most 12 tags in a chart", n)
	}
	if !validAggregate(s.Aggregate) {
		return fmt.Errorf("section %d: unknown aggregate %q", n, s.Aggregate)
	}
	if s.Interval != "auto" && s.Interval != "hour" && s.Interval != "day" {
		return fmt.Errorf("section %d: interval is auto, hour or day", n)
	}
	return nil
}

func (s *Section) validateTiles(n int) (bool, error) {
	if len(s.Tiles) == 0 {
		return false, fmt.Errorf("section %d (kpi): add at least one tile", n)
	}
	if len(s.Tiles) > MaxTilesPerSection {
		return false, fmt.Errorf("section %d: at most %d tiles", n, MaxTilesPerSection)
	}
	bands := false
	for j, t := range s.Tiles {
		if t.TagID <= 0 {
			return false, fmt.Errorf("section %d tile %d: pick a tag", n, j+1)
		}
		if !validAggregate(t.Aggregate) {
			return false, fmt.Errorf("section %d tile %d: unknown aggregate %q", n, j+1, t.Aggregate)
		}
		bands = bands || t.Band != ""
	}
	return bands, nil
}

// TagIDs is every tag the definition names, once.
func (d *Definition) TagIDs() []int {
	seen := map[int]bool{}
	var out []int
	add := func(id int) {
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for i := range d.Sections {
		for _, t := range d.Sections[i].Tags {
			add(t)
		}
		for _, t := range d.Sections[i].Tiles {
			add(t.TagID)
		}
	}
	return out
}

// ShippedTemplates are starting points a new organization can copy: the
// shapes the vertical packs need, with the tags left for the user to pick.
var ShippedTemplates = map[string]Definition{
	"daily-overview": {
		Title: "Report giornaliero", Language: "it",
		Header: Header{ShowOrganization: true, ShowLogo: true},
		Sections: []Section{
			{Type: SectionText, Title: "Note", Text: "Riepilogo automatico del giorno {{period}}."},
			{Type: SectionTable, Title: "Misure", Aggregates: []string{AggAvg, AggMin, AggMax, AggLast}},
			{Type: SectionChart, Title: "Andamento", Chart: "line", Aggregate: AggAvg, Interval: "hour"},
			{Type: SectionAlarms, Title: "Allarmi", Top: 10, List: true, Limit: 50},
		},
	},
	"energy-monthly-f123": {
		Title: "Report energia mensile", Language: "it", Vertical: "energy", Calendar: "it-arera-f123",
		Header: Header{ShowOrganization: true, ShowLogo: true},
		Sections: []Section{
			{Type: SectionKPI, Title: "Consumi del mese"},
			{Type: SectionTable, Title: "Consumi per fascia", Aggregates: []string{AggDelta}, ByBand: true},
			{Type: SectionChart, Title: "Consumo giornaliero", Chart: "bar", Aggregate: AggDelta, Interval: "day", Stacked: true},
		},
	},
	"haccp-log": {
		Title: "Registro temperature HACCP", Language: "it", Vertical: "haccp",
		Header: Header{ShowOrganization: true, ShowLogo: true},
		Sections: []Section{
			{Type: SectionTable, Title: "Temperature", Aggregates: []string{AggMin, AggAvg, AggMax}},
			{Type: SectionChart, Title: "Andamento", Chart: "line", Aggregate: AggAvg, Interval: "hour"},
			{Type: SectionAlarms, Title: "Superamenti", Top: 10, List: true, Limit: 200},
			{Type: SectionText, Title: "Firma", Text: "Firma: ____________________"},
		},
	},
}
