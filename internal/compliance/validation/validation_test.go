package validation

import (
	"os"
	"strings"
	"testing"
	"time"
)

// Every test the matrix names exists, every test is traced to a
// requirement, and the pack says what it is: a template.
func TestTraceability(t *testing.T) {
	ids := map[string]bool{}
	for _, x := range Tests {
		if ids[x.ID] {
			t.Errorf("test %s twice", x.ID)
		}
		ids[x.ID] = true
	}
	used := map[string]bool{}
	for _, r := range Matrix {
		for _, id := range r.Tests {
			if !ids[id] {
				t.Errorf("%s names unknown test %s", r.ID, id)
			}
			used[id] = true
		}
	}
	for id := range ids {
		if !used[id] {
			t.Errorf("test %s traces to no requirement", id)
		}
	}
}

func TestPackRendering(t *testing.T) {
	if os.Getenv("JWT_SECRET") == "" {
		t.Setenv("JWT_SECRET", "test-secret-key-minimum-32-characters-long")
	}
	p := &Pack{GeneratedAt: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC), Organization: "Acme", OrgID: 1,
		System: [][2]string{{"Version", "1.0"}}, Config: []Section{{Title: "Modules", Columns: []string{"a|b", "c"}, Rows: [][]string{{"x", "y"}}}},
		Tests: Tests, Matrix: Matrix}
	md := string(p.Markdown())
	for _, want := range []string{"TEMPLATE — NOT A CERTIFICATION", "21 CFR 11.10(e)", "Annex 11", "OQ-07", "Traceability matrix", "a\\|b"} {
		if !strings.Contains(md, want) {
			t.Errorf("the Markdown misses %q", want)
		}
	}
	pdf, err := p.PDF()
	if err != nil || len(pdf) < 2000 || string(pdf[:4]) != "%PDF" {
		t.Fatalf("PDF %d bytes, %v", len(pdf), err)
	}
	if h1, h2 := p.Hash(), p.Hash(); h1 != h2 || len(h1) != 64 {
		t.Fatal("hash")
	}
}
