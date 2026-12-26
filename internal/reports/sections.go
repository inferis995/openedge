package reports

import (
	"context"
	"database/sql"
	"sort"
	"time"
)

// Section types a vertical pack adds to the report engine.
//
// The engine's own sections read tags (tables, charts, tiles) and alarms. A
// pack whose figures are not a tag's aggregate — the energy balance of a meter
// tree, an EnPI against its baseline — registers a section type here at
// start-up (from an init function of its package): the type is then accepted
// in templates, validated by the pack, and rendered by the pack into the same
// Block the PDF and the Excel renderers draw. Its settings travel in the
// section's Params.

// SectionKind is a section type registered by a pack.
type SectionKind struct {
	// NameIt and NameEn say what the section shows.
	NameIt, NameEn string
	// UsesBands: the section needs the template's calendar.
	UsesBands bool
	// Validate checks the section's Params (structure only).
	Validate func(s *Section) error
	// Render works the section out for one organization over the period.
	Render func(ctx context.Context, env *SectionEnv, s *Section) (Block, error)
	// Check (optional) checks, when a template is saved, that what the
	// section's Params name (machines, characteristics…) is the
	// organization's.
	Check func(ctx context.Context, db *sql.DB, orgID int, s *Section) error
}

// SectionEnv is what a registered section renders from. DB is nil when the
// report is built from a source without a database (tests, a fake plant):
// the section then says it has no data.
type SectionEnv struct {
	DB       *sql.DB
	OrgID    int
	From, To time.Time
	Zone     *time.Location
	Calendar *Calendar
	Language string
	// SiteID is the template header's site (0: the whole organization).
	SiteID int
	// Now is when the report is made: nothing is known after it.
	Now time.Time
}

// Word picks the language's word.
func (e *SectionEnv) Word(it, en string) string {
	if e.Language == "en" {
		return en
	}
	return it
}

var extraSections = map[string]SectionKind{}

// RegisterSection adds a section type. Called from init functions only: the
// registry is read without a lock afterwards. A type of the engine's own, or
// one registered twice, panics at start-up.
func RegisterSection(typ string, k SectionKind) {
	switch typ {
	case SectionTable, SectionChart, SectionKPI, SectionAlarms, SectionText, SectionAlarmKPI:
		panic("reports: section type " + typ + " is the engine's own")
	}
	if _, dup := extraSections[typ]; dup {
		panic("reports: section type " + typ + " registered twice")
	}
	extraSections[typ] = k
}

// RegisterTemplate adds a shipped template (a starting point offered by
// GET /api/reports/meta). Called from init functions only.
func RegisterTemplate(key string, d *Definition) {
	if _, dup := ShippedTemplates[key]; dup {
		panic("reports: shipped template " + key + " registered twice")
	}
	ShippedTemplates[key] = *d
}

// SectionTypes lists every section type a template may use: the engine's,
// then the registered ones in name order.
func SectionTypes() []string {
	out := []string{SectionTable, SectionChart, SectionKPI, SectionAlarms, SectionAlarmKPI, SectionText}
	extra := make([]string, 0, len(extraSections))
	for k := range extraSections {
		extra = append(extra, k)
	}
	sort.Strings(extra)
	return append(out, extra...)
}

// orgDB is a DataSource that can hand a registered section its database and
// organization (DBSource).
type orgDB interface {
	OrgDB() (*sql.DB, int)
}

// OrgDB hands a registered section the database and the organization.
func (d *DBSource) OrgDB() (*sql.DB, int) { return d.DB, d.OrgID }

// renderExtra renders a registered section; ok is false for a type nobody
// registered.
func renderExtra(ctx context.Context, src DataSource, def *Definition, in *Input, s *Section, from, to time.Time, loc *time.Location) (Block, bool, error) {
	k, ok := extraSections[s.Type]
	if !ok || k.Render == nil {
		return Block{}, false, nil
	}
	env := &SectionEnv{From: from, To: to, Zone: loc, Calendar: in.Calendar, Language: def.Language, SiteID: def.Header.SiteID, Now: in.GeneratedAt}
	if env.Now.IsZero() {
		env.Now = time.Now()
	}
	if o, ok := src.(orgDB); ok {
		env.DB, env.OrgID = o.OrgDB()
	}
	b, err := k.Render(ctx, env, s)
	if err != nil {
		return Block{}, true, err
	}
	b.Type = s.Type
	if b.Title == "" {
		b.Title = s.Title
	}
	return b, true, nil
}

// Registered returns a registered section type: a pack may build on another
// pack's section when that pack is installed, without depending on it.
func Registered(typ string) (SectionKind, bool) {
	k, ok := extraSections[typ]
	return k, ok
}

// checkProviders runs the registered sections' ownership checks.
func checkProviders(ctx context.Context, db *sql.DB, orgID int, d *Definition) error {
	for i := range d.Sections {
		if k, ok := extraSections[d.Sections[i].Type]; ok && k.Check != nil {
			if err := k.Check(ctx, db, orgID, &d.Sections[i]); err != nil {
				return invalid("section %d: %v", i+1, err)
			}
		}
	}
	return nil
}
