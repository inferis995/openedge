package handlers

import (
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// The words of a PLC export are the types a tag has, or the other names they go
// by: a WORD is a UINT.
func TestTheParserKnowsTheTypesByAllTheirNames(t *testing.T) {
	names := map[string]string{"WORD": "UINT", "DWORD": "UDINT", "float": "REAL"}
	for _, n := range models.DataTypeNames() {
		names[n] = n
	}
	for typ, want := range names {
		if got, err := parseTagLine("Some_Tag : " + typ + " AT 40001"); err != nil || got.DataType != want {
			t.Errorf("%s: %+v, %v", typ, got, err)
		}
	}
	if _, err := parseTagLine("Some_Tag : TIME AT 40001"); err == nil {
		t.Error("a type no tag has was accepted")
	}
}

// A blank line, a comment and a trailing semicolon are all normal in a PLC
// export, and none of them is an error.
func TestTheParserSkipsWhatIsNotATag(t *testing.T) {
	for _, line := range []string{"", "   ", "// just a comment", "\t// indented comment"} {
		parsed, err := parseTagLine(line)
		if err != nil {
			t.Errorf("%q was treated as an error: %v", line, err)
		}
		if parsed != nil {
			t.Errorf("%q produced a tag: %+v", line, parsed)
		}
	}

	parsed, err := parseTagLine("HMI_CFG_HBeg_1 : DINT AT 42095;  // heartbeat")
	if err != nil {
		t.Fatalf("a normal line failed to parse: %v", err)
	}
	if parsed.Alias != "HMI_CFG_HBeg_1" || parsed.DataType != "DINT" || parsed.Address != "42095" {
		t.Errorf("parsed as %+v — the semicolon or the comment leaked into a field", parsed)
	}
}
