package reports

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
)

// A registered section's ownership check runs when a template is checked,
// and another pack can find a registered section to build on.
func TestSectionCheckAndRegistered(t *testing.T) {
	refused := errors.New("machine 9 is not one of this organization's")
	var checked int
	RegisterSection("test_owned", SectionKind{NameIt: "prova", NameEn: "test",
		Check: func(_ context.Context, _ *sql.DB, orgID int, s *Section) error {
			checked = orgID
			if strings.Contains(string(s.Params), "9") {
				return refused
			}
			return nil
		},
		Render: func(_ context.Context, env *SectionEnv, s *Section) (Block, error) {
			return Block{Text: env.Word("ciao", "hello")}, nil
		}})
	defer delete(extraSections, "test_owned")

	if k, ok := Registered("test_owned"); !ok || k.Render == nil {
		t.Fatal("registered section not found")
	}
	if _, ok := Registered("nope"); ok {
		t.Fatal("unknown section found")
	}
	ok := &Definition{Title: "x", Sections: []Section{{Type: SectionText, Text: "a"}, {Type: "test_owned", Params: []byte(`{"machines":[1]}`)}}}
	if err := checkProviders(context.Background(), nil, 7, ok); err != nil || checked != 7 {
		t.Fatalf("check: %v (org %d)", err, checked)
	}
	bad := &Definition{Title: "x", Sections: []Section{{Type: "test_owned", Params: []byte(`{"machines":[9]}`)}}}
	err := checkProviders(context.Background(), nil, 7, bad)
	var v *ValidationError
	if !errors.As(err, &v) || !strings.Contains(err.Error(), "section 1") {
		t.Fatalf("a section naming another organization's machine: %v", err)
	}
}
