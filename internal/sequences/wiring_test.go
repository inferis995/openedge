package sequences

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The interlocks are enforced in one place, handlers.Writer.Send, and that is
// enough only while it is the one place that commands a device. This test
// reads the sources: a second publisher of write commands would be a way to
// the PLC past every permissive.
//
//nolint:gocyclo // a walk through the sources
func TestOnlyTheWriterCommandsDevices(t *testing.T) {
	commands := func(src []byte) bool {
		for _, s := range []string{"NewWriteCommand(", "models.WriteCommand{", `"cmd/write/"`, `"cmd/write/%d"`} {
			if bytes.Contains(src, []byte(s)) {
				return true
			}
		}
		return false
	}
	found := map[string]bool{}
	for _, root := range []string{"../../internal", "../../services"} {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				if err == nil && d.IsDir() && d.Name() == "node_modules" {
					return filepath.SkipDir
				}
				return err
			}
			b, err := os.ReadFile(path) // #nosec G304 -- the repository's own sources
			if err == nil && commands(b) {
				found[strings.TrimPrefix(filepath.ToSlash(path), "../../")] = true
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if !found["internal/handlers/writer.go"] {
		t.Fatal("handlers.Writer does not send write commands any more: this test looks in the wrong place")
	}
	for path := range found {
		switch path {
		case "internal/handlers/writer.go", // sends them
			"internal/models/writecommand.go", // defines them
			"internal/mqtt/dynsec.go":         // the broker's permissions
		default:
			if !strings.HasPrefix(path, "services/driver-") && !strings.HasPrefix(path, "internal/fielddriver/") { // hear them
				t.Errorf("%s commands a device by itself: writes go through handlers.Writer, "+
					"which checks the interlocks and waits for the device", path)
			}
		}
	}
	src, err := os.ReadFile("../handlers/writer.go")
	if err != nil || !strings.Contains(string(src), "CheckInterlocks(") {
		t.Fatal("handlers.Writer does not check the interlocks")
	}
	main, err := os.ReadFile("../../services/core-api/sequences.go")
	if err != nil || !strings.Contains(string(main), "handlers.InterlockGuard =") {
		t.Fatal("core-api does not install the interlock check (handlers.InterlockGuard): no write is checked")
	}
}
