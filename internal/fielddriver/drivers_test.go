package fielddriver

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// What this package gives every driver (one list of tag columns, one
// conversion, qualities with a reason, writes that expire and are confirmed)
// holds only for the drivers that run on it. A driver that does one of these
// things by itself compiles, runs, and drifts: that is how raw counts once
// reached screens that showed bars, and how a setpoint four hours old was
// written to a PLC. So this reads their sources.
func TestEveryDriverRunsOnThisRuntime(t *testing.T) {
	dirs, _ := filepath.Glob("../../services/driver-*")
	own := map[string]string{
		"(?s)SELECT[^`]*\\bFROM\\s+tags\\b":     "reads the tags by itself",
		`"cmd/write/|"cmd/write/result/`:        "handles the write commands by itself",
		`\bscaling\.(Apply|Convert|ToDevice)\(`: "converts the values by itself",
		`\bmodels\.TagPayload\{`:                "builds the payload of a value by itself",
		`"sys/(health|command/reload)/`:         "handles the gateway's topics by itself",
	}
	drivers := 0
	for _, dir := range dirs {
		if filepath.Base(dir) == "driver-manager" {
			continue // starts the drivers, is none
		}
		drivers++
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		var src strings.Builder
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			b, err := os.ReadFile(f) // #nosec G304 -- the repository's own sources
			if err != nil {
				t.Fatal(err)
			}
			src.Write(b)
		}
		name := filepath.Base(dir)
		if !strings.Contains(src.String(), "fielddriver.Main(") {
			t.Errorf("%s does not run on internal/fielddriver", name)
			continue
		}
		for pattern, what := range own {
			if regexp.MustCompile(pattern).MatchString(src.String()) {
				t.Errorf("%s %s: that is internal/fielddriver's part", name, what)
			}
		}
	}
	if drivers < 14 {
		t.Fatalf("found %d drivers: this test looks in the wrong place", drivers)
	}
}
