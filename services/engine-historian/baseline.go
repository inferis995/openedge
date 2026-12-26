package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/redis"
)

// baseline is the last value of a tag that went into the history: what the
// next one is compared with to decide whether it goes too.
type baseline struct {
	value    interface{}
	quality  int
	at       int64 // the sample's time, epoch ms
	hasValue bool
	hasAt    bool
	// suspect: read from Redis after a stop that was not a clean one. Values
	// written in the last moments may not be in it, so it can show a tag at
	// 5 whose last stored value is 6, and a return to 5 would look like no
	// change.
	suspect bool
	// The last sample stored that was older than this one: a backlog arrives
	// in order, and the samples of a dead device in it are one gap too.
	lateAt  int64
	lateBad bool
}

// fromTheFuture: taken while a clock was wrong, the device's or this
// server's. What is right would be compared with it, as "older", for years.
func fromTheFuture(at int64, now time.Time) bool { return at > now.Add(maxAhead).UnixMilli() }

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

	suspect bool      // what Redis has predates an unclean stop
	retryAt time.Time // Redis did not answer: not asked again before this
}

func prevValueKey(tagID int) string { return fmt.Sprintf("prev_value:%d", tagID) }
func lastStoreKey(tagID int) string { return fmt.Sprintf("last_store:%d", tagID) }

// cleanStopKey is in Redis while no historian runs and the last one had
// copied everything.
const cleanStopKey = "historian:clean_stop"

func (b *baselines) get(tagID int, cache valueCache) baseline {
	b.mu.Lock()
	bl, ok := b.m[tagID]
	if ok && fromTheFuture(bl.at, time.Now()) {
		bl = baseline{}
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
	b.setLocked(tagID, bl)
	return bl
}

func readBaseline(tagID int, cache valueCache) (baseline, error) {
	var bl baseline
	prev, err := cache.Get(prevValueKey(tagID))
	if err != nil && !errors.Is(err, redis.ErrNotFound) {
		return bl, err
	}
	var p PreviousValue
	if err == nil && json.Unmarshal([]byte(prev), &p) == nil {
		bl.value, bl.quality, bl.hasValue = p.Value, p.Quality, true
	}
	if last, err := cache.Get(lastStoreKey(tagID)); err == nil {
		if ms, err := strconv.ParseInt(last, 10, 64); err == nil {
			bl.at, bl.hasAt = ms, true
		}
	}
	return bl, nil
}

func (b *baselines) setLocked(tagID int, bl baseline) {
	if b.m == nil {
		b.m = map[int]baseline{}
	}
	b.m[tagID] = bl
}

// accept moves a tag's baseline to a value about to be stored, unless that
// value is older than it. It returns what to call once the value is safe.
func (b *baselines) accept(tagID int, value interface{}, quality int, at int64) (stored func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if cur, ok := b.m[tagID]; ok && cur.hasAt && at < cur.at {
		cur.lateAt, cur.lateBad = at, quality >= 2
		b.m[tagID] = cur
		return func() {}
	}
	bl := baseline{value: value, quality: quality, at: at, hasValue: true, hasAt: true}
	b.setLocked(tagID, bl)
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.unsaved == nil {
			b.unsaved = map[int]baseline{}
		}
		if cur, ok := b.unsaved[tagID]; !ok || at >= cur.at {
			b.unsaved[tagID] = bl
		}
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
	values := make(map[string]string, 2*len(batch))
	for id, bl := range batch {
		v, err := json.Marshal(PreviousValue{Value: bl.value, Quality: bl.quality})
		if err != nil {
			continue
		}
		values[prevValueKey(id)] = string(v)
		values[lastStoreKey(id)] = strconv.FormatInt(bl.at, 10)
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

// keepBaselines copies the baselines to Redis every second, and first of all
// takes away the mark of a clean stop: from now on there is something to lose.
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
