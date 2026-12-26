package scaling_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/scaling"
)

// The tag's page shows what a reading becomes while the conversion is being
// written, with code of its own: both run on the cases in this file
// (tagScaling.test.ts).
func TestTheCasesOfTheWebInterface(t *testing.T) {
	raw, err := os.ReadFile("../../services/web-ui/src/lib/tagScaling.cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var groups []struct {
		Name       string     `json:"name"`
		Conversion models.Tag `json:"conversion"`
		// Readings are raw value, converted value or null, reason.
		Readings [][3]any `json:"readings"`
	}
	if err := json.Unmarshal(raw, &groups); err != nil || len(groups) < 10 {
		t.Fatalf("%d groups, %v", len(groups), err)
	}
	for _, g := range groups {
		g.Conversion.DataType = "REAL"
		cfg := scaling.FromTag(&g.Conversion)
		for _, r := range g.Readings {
			got := scaling.Convert(r[0], &cfg)
			if got.Reason != r[2] {
				t.Errorf("%s: %v says %q, want %q", g.Name, r[0], got.Reason, r[2])
			}
			if want, ok := r[1].(float64); ok {
				near(t, g.Name, got.Value, want)
			} else if got.Value != nil {
				t.Errorf("%s: %v became %v, want nothing", g.Name, r[0], got.Value)
			}
		}
	}
}
