package soe

import (
	"context"
	"database/sql"
	"log"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// Recorder keeps the state changes of the soe tags. core-api hands it every
// value of the namespace (Observe); it keeps those of the tags flagged soe of
// the organizations with the module on, when the value differs from the last
// one seen, and writes them in the background.
//
// A retained value (what the broker replays to a client that connects) sets
// the last state without being recorded: it is the state, not a change. Two
// servers recording the same change write one row (the unique index on tag,
// time and value).
type Recorder struct {
	DB *sql.DB

	mu   sync.Mutex
	tags map[int]int // tag → organization, of the soe tags in scope
	last map[int]string
	ch   chan row
}

type row struct {
	org      int
	s        Sample
	prev     *string
	received time.Time
}

// NewRecorder builds a recorder; Start loads its tags and writes.
func NewRecorder(db *sql.DB) *Recorder {
	return &Recorder{DB: db, tags: map[int]int{}, last: map[int]string{}, ch: make(chan row, 10000)}
}

// Start loads the soe tags now and every refresh, and writes until ctx ends.
func (r *Recorder) Start(ctx context.Context, refresh time.Duration) {
	r.Reload(ctx)
	bg.Loop(ctx, "soe tags", func(ctx context.Context) {
		t := time.NewTicker(refresh)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				r.Reload(ctx)
			}
		}
	})
	bg.Loop(ctx, "soe recorder", r.write)
}

// Reload reads which tags are soe, of which organization.
func (r *Recorder) Reload(ctx context.Context) {
	rows, err := r.DB.QueryContext(ctx, `SELECT t.id, s.org_id FROM tags t JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE t.soe`)
	if err != nil {
		log.Printf("[SOE] loading the soe tags: %v", err)
		return
	}
	tags := map[int]int{}
	for rows.Next() {
		var id, org int
		if err := rows.Scan(&id, &org); err != nil {
			_ = rows.Close()
			return
		}
		tags[id] = org
	}
	if err := rows.Err(); err != nil {
		log.Printf("[SOE] loading the soe tags: %v", err)
		_ = rows.Close()
		return
	}
	_ = rows.Close()
	on := map[int]bool{}
	for id, org := range tags {
		v, ok := on[org]
		if !ok {
			v = modules.Enabled(ctx, r.DB, org, modules.SOE)
			on[org] = v
		}
		if !v {
			delete(tags, id)
		}
	}
	r.mu.Lock()
	r.tags = tags
	r.mu.Unlock()
}

// Observe takes one value payload of the namespace.
func (r *Recorder) Observe(payload []byte, retained bool, received time.Time) {
	if r == nil {
		return
	}
	s, ok := ParsePayload(payload, received)
	if !ok {
		return
	}
	rw, keep := r.decide(s, retained)
	if !keep {
		return
	}
	rw.received = received.UTC()
	select {
	case r.ch <- rw:
	default:
		log.Printf("[SOE] queue full: change of tag %d at %s dropped", s.TagID, s.Ts.Format(time.RFC3339Nano))
	}
}

// decide says whether a sample is a change to record.
func (r *Recorder) decide(s Sample, retained bool) (row, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	org, ok := r.tags[s.TagID]
	if !ok {
		return row{}, false
	}
	if s.Past {
		// It happened, and it is not the state to compare the next with.
		return row{org: org, s: s}, s.Value != ""
	}
	prev, seen := r.last[s.TagID]
	r.last[s.TagID] = s.Value
	if retained || s.Value == "" {
		return row{}, false
	}
	if seen && prev == s.Value {
		return row{}, false
	}
	// Without a state to compare with, only a value the device stamped
	// itself (an event) is a change; one read at start-up is the state.
	if !seen && !s.TsSource {
		return row{}, false
	}
	rw := row{org: org, s: s}
	if seen {
		p := prev
		rw.prev = &p
	}
	return rw, true
}

func (r *Recorder) write(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case rw := <-r.ch:
			var prev interface{}
			if rw.prev != nil {
				prev = *rw.prev
			}
			if _, err := r.DB.ExecContext(ctx, `INSERT INTO soe_events (org_id, tag_id, ts, ts_source, received_at, value, prev_value, quality)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT (tag_id, ts, value) DO NOTHING`,
				rw.org, rw.s.TagID, rw.s.Ts, rw.s.TsSource, rw.received, rw.s.Value, prev, rw.s.Quality); err != nil {
				log.Printf("[SOE] tag %d: %v", rw.s.TagID, err)
			}
		}
	}
}
