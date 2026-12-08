// Package memo keeps the result of an expensive computation for a short
// time, per key, and computes it once for everyone who asks at the same
// moment.
//
// It is for the dashboards that many users poll and that read much of the
// database each time (the OEE of every line, the published plan checked
// against the floor): with fifty people on the same page, one computation
// every few seconds instead of fifty. A result is never older than the TTL;
// Forget drops a key when its data changed (a plan published).
package memo

import (
	"sync"
	"time"
)

// Cache keeps values of type V by key K for TTL.
type Cache[K comparable, V any] struct {
	TTL time.Duration
	// Stale, when not zero, is how long past its TTL a value is still
	// answered while a new one is computed in the background (once): the
	// people polling a dashboard never wait for it, and it is never older
	// than TTL+Stale.
	Stale time.Duration
	// Now is the clock (tests); nil is time.Now.
	Now func() time.Time

	mu      sync.Mutex
	entries map[K]*entry[V]
}

type entry[V any] struct {
	at    time.Time
	value V
	err   error
	done  chan struct{} // closed when the value is computed
	stale bool          // forgotten while computed: not kept
	// refreshing: a newer value is being computed in the background.
	refreshing bool
}

func (c *Cache[K, V]) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Get answers the value of key: the one kept if computed less than TTL ago,
// else fn's. Callers that arrive while fn runs wait for its result. An
// error is answered to those waiting and not kept.
func (c *Cache[K, V]) Get(key K, fn func() (V, error)) (V, error) {
	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[K]*entry[V]{}
	}
	if e, ok := c.entries[key]; ok {
		select {
		case <-e.done:
			age := c.now().Sub(e.at)
			if e.err == nil && age < c.TTL {
				c.mu.Unlock()
				return e.value, nil
			}
			if e.err == nil && age < c.TTL+c.Stale {
				if !e.refreshing {
					e.refreshing = true
					go c.refresh(key, e, fn)
				}
				c.mu.Unlock()
				return e.value, nil
			}
		default:
			c.mu.Unlock()
			<-e.done
			return e.value, e.err
		}
	}
	e := &entry[V]{done: make(chan struct{})}
	c.entries[key] = e
	c.mu.Unlock()

	v, err := fn()
	c.mu.Lock()
	e.value, e.err, e.at = v, err, c.now()
	if (err != nil || e.stale) && c.entries[key] == e {
		delete(c.entries, key)
	}
	close(e.done)
	c.mu.Unlock()
	return v, err
}

// refresh computes key again in the background and keeps the new value in
// place of old, unless old was forgotten meanwhile.
func (c *Cache[K, V]) refresh(key K, old *entry[V], fn func() (V, error)) {
	v, err := fn()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries[key] != old {
		return
	}
	if err != nil || old.stale {
		old.refreshing = false
		return
	}
	e := &entry[V]{value: v, at: c.now(), done: make(chan struct{})}
	close(e.done)
	c.entries[key] = e
}

// Forget drops key: the next Get computes it again.
func (c *Cache[K, V]) Forget(key K) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.entries[key]; ok {
		select {
		case <-e.done:
			delete(c.entries, key)
		default:
			// Being computed: it may have read the data before the change,
			// so it is answered to those waiting but not kept.
			e.stale = true
		}
	}
}
