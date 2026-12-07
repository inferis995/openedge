package reports

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

// SectionProvider is a section type a vertical pack adds to the reports
// (internal/mes: OEE, orders, downtime Pareto, SPC, the interconnection
// evidence of the tax credit). It reads its own tables; the document it
// gives back is made of the same tables, tiles, charts and text as every
// other section, so the PDF and Excel renderers need nothing new.
type SectionProvider interface {
	// Validate checks the section's structure.
	Validate(s *Section, n int) error
	// Check checks that what the section names (machines,
	// characteristics…) is the organization's.
	Check(ctx context.Context, db *sql.DB, orgID int, s *Section) error
	// Build works the section out over the document's period.
	Build(ctx context.Context, db *sql.DB, orgID int, s *Section, doc *Document) (Block, error)
}

var providers = map[string]SectionProvider{}

// RegisterSection adds a section type. Called from the init of the package
// that provides it; a type registered twice or shadowing a built-in panics.
func RegisterSection(kind string, p SectionProvider) {
	switch kind {
	case SectionTable, SectionChart, SectionKPI, SectionAlarms, SectionText, SectionAlarmKPI:
		panic("reports: section type " + kind + " is built in")
	}
	if _, dup := providers[kind]; dup {
		panic("reports: section type " + kind + " registered twice")
	}
	providers[kind] = p
}

// Provider returns the provider of a registered section type.
func Provider(kind string) (SectionProvider, bool) {
	p, ok := providers[kind]
	return p, ok
}

// SectionTypes lists every section type: the built-in ones, then the
// registered ones in name order.
func SectionTypes() []string {
	out := []string{SectionTable, SectionChart, SectionKPI, SectionAlarms, SectionAlarmKPI, SectionText}
	var extra []string
	for k := range providers {
		extra = append(extra, k)
	}
	sort.Strings(extra)
	return append(out, extra...)
}

func unknownSection(n int, kind string) error {
	return fmt.Errorf("section %d: unknown type %q (%s)", n, kind, strings.Join(SectionTypes(), ", "))
}

// checkProviders runs the providers' ownership checks.
func checkProviders(ctx context.Context, db *sql.DB, orgID int, d *Definition) error {
	for i := range d.Sections {
		if p, ok := providers[d.Sections[i].Type]; ok {
			if err := p.Check(ctx, db, orgID, &d.Sections[i]); err != nil {
				return invalid("section %d: %v", i+1, err)
			}
		}
	}
	return nil
}

// buildProvided works out a registered section; without a database (a test
// data source) it says so in the document.
func buildProvided(ctx context.Context, src DataSource, s *Section, doc *Document) (Block, bool, error) {
	p, ok := providers[s.Type]
	if !ok {
		return Block{}, false, nil
	}
	db, ok := src.(*DBSource)
	if !ok || db.DB == nil {
		return Block{Type: SectionText, Title: s.Title, Text: doc.word("Sezione non disponibile.", "Section not available.")}, true, nil
	}
	b, err := p.Build(ctx, db.DB, db.OrgID, s, doc)
	if b.Type == "" {
		b.Type = s.Type
	}
	if b.Title == "" {
		b.Title = s.Title
	}
	return b, true, err
}

// Word picks the Italian or the English of a fixed word for the document's
// language (for providers).
func (d *Document) Word(it, en string) string { return d.word(it, en) }
