package csvsafe

import (
	"bytes"
	"testing"
)

func TestCell(t *testing.T) {
	for in, want := range map[string]string{
		"":                   "",
		"Pompa 1":            "Pompa 1",
		"=1+1":               "'=1+1",
		"@SUM(A1)":           "'@SUM(A1)",
		"+39 081 123":        "'+39 081 123",
		"-cmd|' /C calc'!A0": "'-cmd|' /C calc'!A0",
		"\t=1":               "'\t=1",
		"-12.5":              "-12.5",
		"-12,5":              "-12,5",
		"+3":                 "+3",
		"a=b":                "a=b",
		"'quoted'":           "'quoted'",
	} {
		if got := Cell(in); got != want {
			t.Errorf("Cell(%q) = %q, want %q", in, got, want)
		}
		if got := Raw(Cell(in)); got != in {
			t.Errorf("Raw(Cell(%q)) = %q", in, got)
		}
	}
}

func TestWriter(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b)
	w.Comma = ';'
	rec := []string{"=HYPERLINK(\"http://x\")", "-4,2", "Linea; 2"}
	if err := w.WriteAll([][]string{rec}); err != nil {
		t.Fatal(err)
	}
	if want := "\"'=HYPERLINK(\"\"http://x\"\")\";-4,2;\"Linea; 2\"\n"; b.String() != want {
		t.Errorf("got %q, want %q", b.String(), want)
	}
	if rec[0][0] != '=' {
		t.Error("the caller's record was changed")
	}
}
