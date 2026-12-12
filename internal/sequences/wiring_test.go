package sequences

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The interlocks are enforced where each publisher of a write converts the
// value, not in one function every write calls: there are several publishers
// (the tag write, i3X, the recipe load, core-api's sendWrite). This test reads
// every internal package and core-api: a file that builds a write command with a value must call the check,
// or a new path to the PLC would write past every permissive.

var writeCommand = regexp.MustCompile(`NewWriteCommand\(([^,()]+(\([^()]*\))?),\s*([^,()]+(\([^()]*\))?),\s*([^,()]+)`)

func TestEveryPublisherChecksTheInterlocks(t *testing.T) {
	var files []string
	for _, g := range []string{"../*/*.go", "../../services/core-api/*.go"} {
		m, _ := filepath.Glob(g)
		for _, f := range m {
			if !strings.Contains(f, "/models/") { // where the command is defined
				files = append(files, f)
			}
		}
	}
	publishers := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f) // #nosec G304 -- the repository's own sources
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		withValue := false
		for _, m := range writeCommand.FindAllStringSubmatch(src, -1) {
			if strings.TrimSpace(m[5]) != "nil" { // a BACnet release writes no value
				withValue = true
			}
		}
		if !withValue {
			continue
		}
		publishers++
		if !strings.Contains(src, "CheckInterlocks(") {
			t.Errorf("%s publishes a write without checking the interlocks (handlers.CheckInterlocks)", filepath.Base(f))
		}
	}
	if publishers < 4 {
		t.Fatalf("found %d publishers of a write, expected at least 4 (tags, recipes, i3x, core-api): "+
			"this test is no longer looking where the writes are built", publishers)
	}
	main, err := os.ReadFile("../../services/core-api/sequences.go")
	if err != nil || !strings.Contains(string(main), "handlers.InterlockGuard =") {
		t.Fatal("core-api does not install the interlock check (handlers.InterlockGuard): no write is checked")
	}
}
