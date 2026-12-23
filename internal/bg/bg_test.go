package bg

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/ralph/industrial-edge-middleware/internal/telemetry"
)

func TestGuardRecoversAndCounts(t *testing.T) {
	c := telemetry.PanicsRecovered.WithLabelValues("test-guard")
	before := testutil.ToFloat64(c)
	if !Guard("test-guard", func() { var m map[string]int; m["x"] = 1 }) {
		t.Fatal("a panic must be reported")
	}
	if Guard("test-guard", func() {}) {
		t.Fatal("no panic, nothing to report")
	}
	if got := testutil.ToFloat64(c) - before; got != 1 {
		t.Fatalf("counted %v panics, want 1", got)
	}
}

func TestGoDoesNotEndTheProcess(t *testing.T) {
	done := make(chan struct{})
	Go("test-go", func() { defer close(done); panic("boom") })
	<-done
}

func TestLoopStartsAgainAfterAPanic(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var runs atomic.Int32
	ended := make(chan struct{})
	Loop(ctx, "test-loop", func(ctx context.Context) {
		if runs.Add(1) == 1 {
			panic("first run")
		}
		<-ctx.Done()
		close(ended)
	})
	deadline := time.Now().Add(5 * time.Second)
	for runs.Load() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("the worker was not started again (%d runs)", runs.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("the worker did not end with its context")
	}
}

func TestLoopEndsWhenTheWorkerReturns(t *testing.T) {
	var runs atomic.Int32
	Loop(context.Background(), "test-loop-return", func(context.Context) { runs.Add(1) })
	time.Sleep(50 * time.Millisecond)
	if runs.Load() != 1 {
		t.Fatalf("ran %d times, want 1", runs.Load())
	}
}
