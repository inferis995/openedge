package main

import (
	"encoding/json"
	"errors"
	"log"
	"strconv"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/redis"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// baseline is a tag's last row in the history: what the next reading is
// compared with to decide whether it goes too (storepolicy.go).
type baseline struct {
	known   bool        // there is one
	value   interface{} // a float64 or a string; nil when quality is bad
	quality int
	at      int64 // the sample's time, epoch ms
	// ended is why the value is not known any more, when it is not the
	// source that said so (sourceOffline, sourceOff), and held the value it
	// had until then.
	ended string
	held  interface{}
	// suspect: read from Redis after a stop that was not a clean one. Values
	// written in the last moments may not be in it, so it can show a tag at
	// 5 whose last stored value is 6, and a return to 5 would look like no
	// change.
	suspect bool

	// In memory only. heard is when the last reading arrived (epoch ms, this
	// service's clock); waiting is the newest reading that was not stored,
	// and due when it is all the same if nothing newer comes (0: it is not).
	heard   int64
	waiting *reading
	due     int64
	// lateAt and lateBad are of the last row that was older than this one: a
	// backlog arrives in order, and a dead device is one gap in it too.
	lateAt  int64
	lateBad bool
}

// fromTheFuture: taken while a clock was wrong, the device's or this
// server's. What is right would be compared with it, as "older", for years.
func fromTheFuture(at int64, now time.Time) bool { return at > now.Add(uns.ClockAhead).UnixMilli() }

// newest is the time of the newest reading heard of, stored or not.
func (l *baseline) newest() int64 {
	if l.waiting != nil && l.waiting.at > l.at {
		return l.waiting.at
	}
	return l.at
}

// baselines holds them in memory, moved the moment a value is accepted. They
// used to be in Redis and to move when the row was committed: a tag that went
// 5, 6, 5 within a batch (or within an outage of the database) had its second
// 5 compared with the first, and left out of the history as unchanged.
//
// Redis has a copy for the next process, written behind the rows: never ahead
// of them, or a crash would leave a value looking stored that is not.
type baselines struct {
	mu sync.Mutex
	m  map[int]baseline
	// stored, not yet copied to Redis
	unsaved map[int]baseline
	// pending: the tags with a waiting reading that is due
	pending map[int]struct{}

	suspect bool      // what Redis has predates an unclean stop
	retryAt time.Time // Redis did not answer: not asked again before this
}

// lastRowKey has a tag's baseline in Redis.
func lastRowKey(tagID int) string { return "last_row:" + strconv.Itoa(tagID) }

// savedBaseline is a baseline in Redis.
type savedBaseline struct {
	V  interface{} `json:"v"`
	Ts int64       `json:"ts"`
	Q  int         `json:"q"`
	// Ended and Held: see baseline.
	Ended string      `json:"ended,omitempty"`
	Held  interface{} `json:"held,omitempty"`
}

// cleanStopKey is in Redis while no historian runs and the last one had
// copied everything.
const cleanStopKey = "historian:clean_stop"

func (b *baselines) get(tagID int, cache valueCache) baseline {
	b.mu.Lock()
	bl, ok := b.m[tagID]
	if ok && fromTheFuture(bl.at, time.Now()) {
		bl = baseline{heard: bl.heard}
		b.m[tagID] = bl
	}
	ask := !ok && cache != nil && time.Now().After(b.retryAt)
	b.mu.Unlock()
	if ok || !ask {
		return bl
	}
	bl, err := readBaseline(tagID, cache)
	b.mu.Lock()
	defer b.mu.Unlock()
	if err != nil {
		// Every tag would wait its turn for the same silence.
		b.retryAt = time.Now().Add(5 * time.Second)
		return bl
	}
	if now, ok := b.m[tagID]; ok {
		return now // moved meanwhile
	}
	if fromTheFuture(bl.at, time.Now()) {
		bl = baseline{}
	}
	bl.suspect = b.suspect
	b.setLocked(tagID, &bl)
	return bl
}

func readBaseline(tagID int, cache valueCache) (baseline, error) {
	raw, err := cache.Get(lastRowKey(tagID))
	if err != nil && !errors.Is(err, redis.ErrNotFound) {
		return baseline{}, err
	}
	var p savedBaseline
	if raw == "" {
		return baseline{}, nil // never stored
	}
	if broken := json.Unmarshal([]byte(raw), &p); broken != nil || p.Ts <= 0 {
		log.Printf("[HISTORIAN] tag %d: what Redis has of its last row (%.80s) cannot be read: the next reading is stored", tagID, raw)
		return baseline{}, nil //nolint:nilerr // as good as never stored
	}
	return baseline{value: p.V, quality: p.Q, at: p.Ts, known: true, ended: p.Ended, held: p.Held}, nil
}

func (b *baselines) setLocked(tagID int, bl *baseline) {
	if b.m == nil {
		b.m = map[int]baseline{}
	}
	b.m[tagID] = *bl
	if bl.due != 0 {
		if b.pending == nil {
			b.pending = map[int]struct{}{}
		}
		b.pending[tagID] = struct{}{}
	}
}

// stored: the row that left a tag in this state is safe, and Redis can be
// told.
func (b *baselines) stored(tagID int, state *baseline) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.storedLocked(tagID, state)
}

func (b *baselines) storedLocked(tagID int, state *baseline) {
	if b.unsaved == nil {
		b.unsaved = map[int]baseline{}
	}
	if cur, ok := b.unsaved[tagID]; !ok || state.at >= cur.at {
		b.unsaved[tagID] = *state
	}
}

// baselineStore is the part of Redis save writes to.
type baselineStore interface {
	SetMany(values map[string]string, ttl time.Duration) error
}

// save copies to Redis what was stored since the last time.
func (b *baselines) save(to baselineStore) error {
	b.mu.Lock()
	batch := b.unsaved
	b.unsaved = nil
	b.mu.Unlock()
	if len(batch) == 0 {
		return nil
	}
	values := make(map[string]string, len(batch))
	for id, bl := range batch {
		if v, err := json.Marshal(savedBaseline{V: bl.value, Ts: bl.at, Q: bl.quality, Ended: bl.ended, Held: bl.held}); err == nil {
			values[lastRowKey(id)] = string(v)
		}
	}
	err := to.SetMany(values, 0)
	if err == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.unsaved == nil {
		b.unsaved = map[int]baseline{}
	}
	for id, bl := range batch {
		if cur, ok := b.unsaved[id]; !ok || cur.at < bl.at {
			b.unsaved[id] = bl
		}
	}
	return err
}

// keepBaselines stores the readings whose wait is over and copies the
// baselines to Redis, every second. First of all it takes away the mark of a
// clean stop: from now on there is something to lose.
func (s *HistorianService) keepBaselines(stop <-chan struct{}) {
	marked := !s.unmarkCleanStop()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	var quiet throttled
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		if marked {
			marked = !s.unmarkCleanStop()
		}
		s.storeWaiting(false)
		if err := s.base.save(s.redisClient); err != nil {
			quiet.printf("[HISTORIAN] Redis: %v", err)
		}
	}
}

func (s *HistorianService) unmarkCleanStop() bool { return s.redisClient.Delete(cleanStopKey) == nil }

// takeOverBaselines says whether what Redis has is what the last historian
// stored: only if it stopped cleanly.
func (s *HistorianService) takeOverBaselines() {
	if v, err := s.redisClient.Get(cleanStopKey); err != nil || v == "" {
		s.base.suspect = true
		log.Println("[HISTORIAN] no clean stop before this start: the next value of each tag is stored even if it has not changed")
	}
}

// handOverBaselines is the last act of a clean stop: every row is safe, and
// Redis is told what the last ones were.
func (s *HistorianService) handOverBaselines() {
	if err := s.base.save(s.redisClient); err != nil {
		log.Printf("[HISTORIAN] Redis: %v", err)
		return
	}
	if err := s.redisClient.Set(cleanStopKey, "1", 0); err != nil {
		log.Printf("[HISTORIAN] Redis: %v", err)
	}
}
