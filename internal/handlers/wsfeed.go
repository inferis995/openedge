package handlers

import (
	"context"
	"encoding/json"
	"log"
	"sync"

	"github.com/redis/go-redis/v9"

	"github.com/ralph/industrial-edge-middleware/internal/livevalue"
)

// wsFeed is what happens in one organization, read from Redis once however
// many screens watch it, and passed to each: the values of the tags it shows,
// and every event.
type wsFeed struct {
	org  int
	rdb  livevalue.Reader
	stop func()
	asks chan wsAsk

	mu    sync.Mutex
	conns map[*wsConn]struct{}
}

// wsAsk is what a client says it shows.
type wsAsk struct {
	conn *wsConn
	tags []int
}

func newWSFeed(org int, rdb livevalue.Reader, stop func()) *wsFeed {
	return &wsFeed{org: org, rdb: rdb, stop: stop, asks: make(chan wsAsk), conns: map[*wsConn]struct{}{}}
}

func (f *wsFeed) join(c *wsConn) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.conns[c] = struct{}{}
}

// leave says how many are left.
func (f *wsFeed) leave(c *wsConn) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.conns, c)
	return len(f.conns)
}

// ask takes a message of a client.
func (f *wsFeed) ask(ctx context.Context, c *wsConn, msg []byte) {
	var m struct {
		Tags []int `json:"tags"`
	}
	if json.Unmarshal(msg, &m) != nil || m.Tags == nil {
		return
	}
	select {
	case f.asks <- wsAsk{conn: c, tags: m.Tags}:
	case <-ctx.Done():
	}
}

// run passes on what arrives until ctx ends. The current values a client asks
// for are read here too, between two messages: read anywhere else they could
// be sent after the change that followed them, and stay on the screen.
func (f *wsFeed) run(ctx context.Context, msgs <-chan *redis.Message) {
	for {
		select {
		case <-ctx.Done():
			return
		case m, ok := <-msgs:
			if !ok {
				return
			}
			f.pass([]byte(m.Payload))
		case a := <-f.asks:
			f.show(a)
		}
	}
}

// pass sends a message on; a client too far behind to be worth keeping is
// let go.
func (f *wsFeed) pass(msg []byte) {
	var m struct {
		Kind   string            `json:"kind"`
		Values []json.RawMessage `json:"values"`
		TagID  *int              `json:"tag_id"` // of an event about a tag
	}
	if err := json.Unmarshal(msg, &m); err != nil {
		log.Printf("[WS] not a message: %v: %.80s", err, msg)
		return
	}
	var values []wsValue
	for _, raw := range m.Values {
		var v struct {
			TagID int `json:"tag_id"`
		}
		if json.Unmarshal(raw, &v) == nil {
			values = append(values, wsValue{v.TagID, raw})
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for c := range f.conns {
		if m.Kind == livevalue.Kind {
			c.out.putValues(values, c.shows)
			continue
		}
		// What names no tag, as a change to a production order, is everybody's.
		if m.TagID != nil && !c.limits.see(*m.TagID) {
			continue
		}
		if !c.out.putEvent(msg) {
			log.Printf("[WS] closing %s: more than %d events behind", c.conn.RemoteAddr(), wsMaxEvents)
			_ = c.conn.Close()
			delete(f.conns, c)
		}
	}
}

func (f *wsFeed) show(a wsAsk) {
	tags := make(map[int]struct{}, len(a.tags))
	for _, id := range a.tags {
		tags[id] = struct{}{}
	}
	f.mu.Lock()
	a.conn.tags = tags
	f.mu.Unlock()
	now, err := livevalue.Get(f.rdb, a.tags)
	if err != nil {
		return // they come again when Redis is back
	}
	values := make([]wsValue, 0, len(now))
	for id, p := range now {
		// A tag of another organization has no value here.
		if raw, err := json.Marshal(p); err == nil && p.OrgID == f.org {
			values = append(values, wsValue{id, raw})
		}
	}
	a.conn.out.putValues(values, a.conn.shows)
}
