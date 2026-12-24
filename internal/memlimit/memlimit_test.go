package memlimit

import (
	"math"
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"
)

func TestTheContainersLimitIsTheCollectors(t *testing.T) {
	t.Setenv("GOMEMLIMIT", "")
	was, old := debug.SetMemoryLimit(-1), files
	t.Cleanup(func() { debug.SetMemoryLimit(was); files = old })
	f := filepath.Join(t.TempDir(), "memory.max")
	files = []string{f + ".absent", f}
	for text, want := range map[string]int64{
		"1073741824\n":          966367638,
		"max\n":                 math.MaxInt64,
		"9223372036854771712\n": math.MaxInt64, // v1 without a limit
	} {
		debug.SetMemoryLimit(math.MaxInt64)
		if err := os.WriteFile(f, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		FromContainer()
		if got := debug.SetMemoryLimit(-1); got < want-10 || got > want {
			t.Errorf("%q: %d, not %d", text, got, want)
		}
	}
	t.Setenv("GOMEMLIMIT", "1GiB")
	debug.SetMemoryLimit(math.MaxInt64)
	_ = os.WriteFile(f, []byte("1000\n"), 0o600)
	FromContainer()
	if debug.SetMemoryLimit(-1) != math.MaxInt64 {
		t.Error("GOMEMLIMIT does not win")
	}
}
