// Package memlimit tells Go's garbage collector how much memory the container
// may use. Without it the collector lets the heap double before it runs, and
// the container was killed in the middle of a large export with most of its
// memory already free to take back.
package memlimit

import (
	"math"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
)

// files hold the container's limit: cgroup v2, then v1.
var files = []string{"/sys/fs/cgroup/memory.max", "/sys/fs/cgroup/memory/memory.limit_in_bytes"}

// FromContainer aims the collector at nine tenths of the container's limit:
// the rest is for what is not Go's heap. GOMEMLIMIT, when set, wins.
func FromContainer() {
	if os.Getenv("GOMEMLIMIT") != "" {
		return
	}
	for _, f := range files {
		b, err := os.ReadFile(f) //nolint:gosec // one of the two paths of cgroups, above
		if err != nil {
			continue
		}
		if n := parse(string(b)); n > 0 {
			debug.SetMemoryLimit(n / 10 * 9)
		}
		return
	}
}

// parse reads a limit in bytes; 0 for none: "max", or v1's enormous number.
func parse(s string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || n <= 0 || n >= math.MaxInt64/2 {
		return 0
	}
	return n
}
