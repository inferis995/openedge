package reports

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"
)

type fakeProvider struct{ checked bool }

func (f *fakeProvider) Validate(s *Section, n int) error {
	if s.Top > 5 {
		return errBadTop
	}
	return nil
}

var errBadTop = &ValidationError{Msg: "top too large"}

func (f *fakeProvider) Check(ctx context.Context, db *sql.DB, orgID int, s *Section) error {
	f.checked = true
	return nil
}

func (f *fakeProvider) Build(ctx context.Context, db *sql.DB, orgID int, s *Section, doc *Document) (Block, error) {
	v := 42.0
	return Block{
		Tiles:  []TileValue{{Label: "Fermi", Value: "42", Num: &v}},
		Tables: []Table{{Columns: []string{"Causale", "Minuti"}, Rows: [][]Cell{{{Text: "Guasto"}, {Text: "12", Num: &v}}}}},
		Chart:  &Chart{Kind: "bar", Labels: []string{"Guasto"}, Series: []ChartSeries{{Name: "min", Values: []*float64{&v}}}},
		Text:   doc.Word("Nota", "Note"),
	}, nil
}

// A section type a vertical pack registers is validated, built and rendered
// by the PDF and Excel writers like a built-in one; without a database the
// document says it is not available.
func TestRegisteredSection(t *testing.T) {
	p := &fakeProvider{}
	RegisterSection("test_pack", p)
	defer delete(providers, "test_pack")
	if !strings.Contains(strings.Join(SectionTypes(), ","), "test_pack") {
		t.Fatal("registered type not listed")
	}
	def := &Definition{Title: "x", Sections: []Section{{Type: "test_pack", Title: "Fermi", Top: 9}}}
	if err := def.Validate(); err == nil {
		t.Fatal("the provider's validation was not applied")
	}
	def.Sections[0].Top = 3
	if err := def.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (&Definition{Title: "x", Sections: []Section{{Type: "nope"}}}).Validate(); err == nil || !strings.Contains(err.Error(), "test_pack") {
		t.Fatalf("unknown type: %v", err)
	}
	in := &Input{From: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC), GeneratedAt: time.Now()}
	doc, err := Build(context.Background(), &DBSource{DB: &sql.DB{}, OrgID: 1}, def, in)
	if err != nil {
		t.Fatal(err)
	}
	b := doc.Blocks[0]
	if b.Type != "test_pack" || b.Title != "Fermi" || len(b.Tables) != 1 || b.Text != "Nota" {
		t.Fatalf("block %+v", b)
	}
	if _, err = RenderPDF(doc); err != nil {
		t.Fatal(err)
	}
	if _, err = RenderXLSX(doc); err != nil {
		t.Fatal(err)
	}
	fake, err := Build(context.Background(), &fakeSource{}, def, in)
	if err != nil || fake.Blocks[0].Type != SectionText || fake.Blocks[0].Text == "" {
		t.Fatalf("without a database: %+v %v", fake.Blocks, err)
	}
	if err := checkProviders(context.Background(), nil, 1, def); err != nil || !p.checked {
		t.Fatalf("check: %v %v", err, p.checked)
	}
}
