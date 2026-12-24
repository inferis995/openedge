// Package bg runs the work a service does outside a request.
//
// A panic in a goroutine nobody recovers ends the process: one unexpected
// payload or row would stop core-api for every organization, and again at
// every restart if what triggers it is retained on the broker or stored in the
// database. HTTP handlers are covered by gin's recovery; everything started
// with "go", and everything called back by the MQTT client, is not.
//
// A recovered panic is a defect that still has to be fixed, so it is never
// silent: it is logged with its stack and counted in
// openedge_panics_recovered_total, by the name of the work.
package bg

import (
	"context"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/telemetry"
)

// Guard runs fn here and recovers its panic. It answers true when fn
// panicked. The body of a loop goes in it, so that one bad item does not end
// the loop.
func Guard(name string, fn func()) (panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			panicked = true
			Recovered(name, r)
		}
	}()
	fn()
	return false
}

// Recovered reports a panic somebody recovered: the log line with the stack,
// and the counter. For the code that has to call recover itself.
func Recovered(name string, r interface{}) {
	telemetry.PanicsRecovered.WithLabelValues(name).Inc()
	slog.Error("recovered from a panic: this is a defect, please report it",
		"where", name, "panic", r, "stack", string(debug.Stack()))
}

// Go runs fn once on a goroutine of its own.
func Go(name string, fn func()) {
	go Guard(name, fn)
}

const (
	minRestart = time.Second
	maxRestart = time.Minute
)

// Loop runs a worker meant to run for the life of the process, on a goroutine
// of its own: fn is started again when it panics, after a pause that grows up
// to a minute while it keeps panicking at once. It ends when fn returns, or
// when ctx does.
func Loop(ctx context.Context, name string, fn func(ctx context.Context)) {
	go func() {
		pause := minRestart
		for {
			started := time.Now()
			if !Guard(name, func() { fn(ctx) }) || ctx.Err() != nil {
				return
			}
			if time.Since(started) > maxRestart {
				pause = minRestart // it had been working: not a crash loop
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(pause):
			}
			pause = min(2*pause, maxRestart)
		}
	}()
}
