package mes

import (
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/mes/spc"
)

// A worker that panics is started again: it must not find its own lock held.
func TestAPanicDoesNotHoldTheRuntimesLock(t *testing.T) {
	r := NewRuntime(nil)
	r.chars[1] = &charState{c: Characteristic{ID: 1, Chart: spc.C, IntervalS: 1}} // no tag
	if !bg.Guard("test-mes", func() { r.dueSamples(time.Now()) }) {
		t.Fatal("the characteristic without a tag did not panic: the test needs another way")
	}
	if !r.mu.TryLock() {
		t.Fatal("the lock is still held")
	}
	r.mu.Unlock()
}
