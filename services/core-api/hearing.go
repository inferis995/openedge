package main

import (
	"context"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

// hearing is since when this server hears the plant: connected to its broker,
// subscribed to the values, and the active one of a pair (a standby has a
// broker of its own, where nobody publishes). That a tag was not heard means
// that it is silent only over the time this server was listening.
type hearing struct {
	mu    sync.Mutex
	since time.Time // zero while it does not hear
}

// plant is this process's.
var plant = &hearing{}

// from is since when, zero while it does not hear.
func (h *hearing) from() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.since
}

// forAtLeast is the rule for whoever is about to say that something is
// silent, because nothing came from it for d.
func (h *hearing) forAtLeast(d time.Duration) bool {
	since := h.from()
	return !since.IsZero() && time.Since(since) >= d
}

// note says whether the server hears the plant now.
func (h *hearing) note(hears bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case !hears:
		h.since = time.Time{}
	case h.since.IsZero():
		h.since = time.Now()
	}
}

// watch keeps h up to date until ctx ends. To be started before the client
// connects.
func (h *hearing) watch(ctx context.Context, c *mqtt.Client, node *cluster.Node, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		rctx, cancel := context.WithTimeout(ctx, every)
		role, err := node.Observe(rctx)
		cancel()
		switch {
		case !receivesValues(c):
			h.note(false)
		case err == nil: // the database not answering says nothing of the role
			h.note(role != cluster.Standby)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// receivesValues reports a connection on which the broker accepted the
// subscription to the namespace.
func receivesValues(c *mqtt.Client) bool {
	if !c.IsConnected() {
		return false
	}
	for _, f := range c.Unsubscribed() {
		if f == topics.UNSFilter {
			return false
		}
	}
	return true
}
