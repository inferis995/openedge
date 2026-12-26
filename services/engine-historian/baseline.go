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

// baseline is what is known of a tag in the history: its last row, which the
// next reading is compared with to decide whether it goes too, and what has to
// be remembered besides (storepolicy.go).
type baseline struct {
	known   bool        // there is one
	value   interface{} // a float64 or a string; nil when quality is bad
	quality int
	at      int64 // the sample's time, epoch ms
	// ended is why the value is not known any more, when it is not the
	// source that said so (sourceOffline, sourceOff), and held the value of
	// the last reading before that, nil when that was bad, taken at heldAt.
	ended  string
	held   interface{}
	heldAt int64
	// resumedAt is the instant of the row that took a value up again, 0 for
	// none, and resumedFrom that of the reading it repeats.
	resumedAt, resumedFrom int64
	// suspect: read from Redis after a stop that was not a clean one. Values
	// written in the last moments may not be in it, so it can show a tag at
	// 5 whose last stored value is 6, and a return to 5 would look like no
	// change.
	suspect bool

	// In memory only. safe says the row is written; live that the state is
	// this process's own, which has heard everything since.
	safe, live bool
	linear     bool // the tag's line is straight
	// first and waiting are the oldest and the newest reading after the row
	// that were not stored, and due when the newest is all the same if nothing
	// follows it (0: it is not).
	first, waiting *reading
	due            int64
	late           lateRow
	hole           hole
}

// hole is the longest time of late without a row, between two of them: where a
// backlog goes, and from its beginning fills it.
type hole struct{ from, to int64 }

func (h hole) after(last, r int64) hole {
	if r > last && (r-last >= h.to-h.from || r-h.to > time.Hour.Milliseconds()) {
		return hole{from: last, to: r}
	}
	return h
}

// lateRow is the last reading that was older than the tag's last row: a
// backlog arrives in order, and a dead device is one gap in it too. until is
// the first good row known after it.
type lateRow struct {
	at    int64
	bad   bool
	until int64
}

// covers says whether a bad reading is of the same bad period.
func (l lateRow) covers(at int64) bool { return l.bad && at >= l.at && (l.until == 0 || at < l.until) }

// good takes note of a good row.
func (l *lateRow) good(at int64) {
	if l.bad && at > l.at && (l.until == 0 || at < l.until) {
		l.until = at
	}
}

// tookLate remembers a late reading.
func (l *baseline) tookLate(r reading, again bool) {
	l.late = l.lateAfter(r, again)
	if r.at > l.hole.from && r.at < l.hole.to {
		l.hole.from = r.at
	}
}

// lateAfter is what to remember of a late reading. Where the rows after it are
// not known a bad one covers no other: a row too many says nothing wrong.
func (l *baseline) lateAfter(r reading, again bool) lateRow {
	next := lateRow{at: r.at, bad: r.quality == bad, until: r.at + 1}
	switch {
	case again:
		next.until = l.late.until
	case r.at > l.hole.from && r.at < l.hole.to:
		next.until = l.hole.to
	}
	return next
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

// left is the readings after an instant that were not stored, oldest first.
func (l *baseline) left(after int64) []reading {
	var out []reading
	if l.first != nil && l.first.at > after {
		out = append(out, *l.first)
	}
	if w := l.waiting; w != nil && w.at > after && (len(out) == 0 || w.at > out[0].at) {
		out = append(out, *w)
	}
	return out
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
	// stored, not yet copied to Redis; and the time of the state it has of each
	unsaved map[int]baseline
	told    map[int]int64
	// pending: the tags with a waiting reading that is due. moved are those
	// whose copy in Redis is behind, and copied those that have one there.
	pending, moved, copied map[int]struct{}
	// heard is the last reading of each tag, historized or not.
	heard map[int]heard
	// blank: the tags that have no row at all, asked of the database once.
	blank map[int]struct{}

	suspect bool      // what Redis has predates an unclean stop
	retryAt time.Time // Redis did not answer: not asked again before this
}

// heard is when a reading arrived, on this service's clock, and when it was
// taken, on the device's (epoch ms).
type heard struct{ at, taken int64 }

// hear takes note of a reading that arrives. A copy the broker had kept is not
// one: the gateway may be long gone.
func (b *baselines) hear(tagID int, at, taken int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.heard == nil {
		b.heard = map[int]heard{}
	}
	b.heard[tagID] = heard{at: at, taken: max(taken, b.heard[tagID].taken)}
}

func (b *baselines) lastHeard(tagID int) heard {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.heard[tagID]
}

// doubt forgets everything: another server stored the values until now
// (a standby that takes over), and what this one's Redis has is from before.
func (b *baselines) doubt() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.m, b.unsaved, b.told, b.pending, b.blank, b.suspect = nil, nil, nil, nil, nil, true
	b.moved = map[int]struct{}{}
	for id := range b.copied {
		b.moved[id] = struct{}{} // what waited there is not to be taken up
	}
}

// lastRowKey has a tag's baseline in Redis.
func lastRowKey(tagID int) string { return "last_row:" + strconv.Itoa(tagID) }

// savedBaseline is a baseline in Redis.
type savedBaseline struct {
	V  interface{} `json:"v"`
	Ts int64       `json:"ts"`
	Q  int         `json:"q"`
	// The rest as in baseline.
	Ended       string      `json:"ended,omitempty"`
	Held        interface{} `json:"held,omitempty"`
	HeldAt      int64       `json:"held_ts,omitempty"`
	ResumedAt   int64       `json:"resumed_ts,omitempty"`
	ResumedFrom int64       `json:"resumed_from,omitempty"`
}

func (l *baseline) saved() savedBaseline {
	return savedBaseline{V: l.value, Ts: l.at, Q: l.quality, Ended: l.ended, Held: l.held, HeldAt: l.heldAt, ResumedAt: l.resumedAt, ResumedFrom: l.resumedFrom}
}

func (p *savedBaseline) baseline() baseline {
	return baseline{known: true, safe: true, value: p.V, quality: p.Q, at: p.Ts, ended: p.Ended, held: p.Held, heldAt: p.HeldAt,
		resumedAt: p.ResumedAt, resumedFrom: p.ResumedFrom}
}

// cleanStopKey is in Redis while no historian runs and the last one had
// copied everything.
const cleanStopKey = "historian:clean_stop"

func (b *baselines) get(tagID int, cache valueCache) baseline {
	b.mu.Lock()
	bl, ok := b.m[tagID]
	if ok && fromTheFuture(bl.at, time.Now()) {
		bl = baseline{}
		b.m[tagID] = bl
		delete(b.told, tagID)
	}
	ask := !ok && cache != nil && time.Now().After(b.retryAt)
	b.mu.Unlock()
	if ok || !ask {
		return bl
	}
	raw, err := cache.Get(lastRowKey(tagID))
	b.mu.Lock()
	defer b.mu.Unlock()
	if err != nil && !errors.Is(err, redis.ErrNotFound) {
		// Every tag would wait its turn for the same silence.
		b.retryAt = time.Now().Add(5 * time.Second)
		return baseline{}
	}
	return b.loadedLocked(tagID, raw)
}

// loadedLocked puts in memory what Redis has of a tag ("": nothing).
func (b *baselines) loadedLocked(tagID int, raw string) baseline {
	if now, ok := b.m[tagID]; ok {
		return now // moved meanwhile
	}
	var bl baseline
	if raw != "" {
		var p savedBaseline
		if err := json.Unmarshal([]byte(raw), &p); err != nil || p.Ts <= 0 {
			log.Printf("[HISTORIAN] tag %d: what Redis has of its last row (%.80s) cannot be read: the next reading is stored", tagID, raw)
		} else if !fromTheFuture(p.Ts, time.Now()) {
			bl = p.baseline()
		}
	}
	bl.suspect = b.suspect
	b.setLocked(tagID, &bl)
	return bl
}

// load reads many tags at once, before they are gone through one by one.
func (b *baselines) load(tags []TagInfo, cache valueCache) {
	many, ok := cache.(interface {
		GetMany(keys []string) (map[string]string, error)
	})
	b.mu.Lock()
	ok = ok && time.Now().After(b.retryAt)
	ids := make(map[string]int, len(tags))
	keys := make([]string, 0, len(tags))
	for i := range tags {
		if _, there := b.m[tags[i].ID]; !there && ok {
			k := lastRowKey(tags[i].ID)
			ids[k], keys = tags[i].ID, append(keys, k)
		}
	}
	b.mu.Unlock()
	if len(keys) == 0 {
		return
	}
	found, err := many.GetMany(keys)
	b.mu.Lock()
	defer b.mu.Unlock()
	if err != nil {
		b.retryAt = time.Now().Add(5 * time.Second)
		return
	}
	for _, k := range keys {
		b.loadedLocked(ids[k], found[k])
	}
}

// doubtful is the historized tags whose state is not known for sure.
func (b *baselines) doubtful(tags []TagInfo, cache valueCache) []int64 {
	var out []int64
	for i := range tags {
		if !tags[i].Historize {
			continue
		}
		bl := b.get(tags[i].ID, cache)
		if bl.known && !bl.suspect {
			continue
		}
		b.mu.Lock()
		_, blank := b.blank[tags[i].ID]
		b.mu.Unlock()
		if !blank || bl.known {
			out = append(out, int64(tags[i].ID))
		}
	}
	return out
}

// adopt takes a tag's state from its last rows in the history, newest first.
func (b *baselines) adopt(tagID int, rows []reading) {
	b.mu.Lock()
	defer b.mu.Unlock()
	last := b.m[tagID]
	if last.known && !last.suspect {
		return // decided on meanwhile
	}
	if len(rows) == 0 {
		if b.blank == nil {
			b.blank = map[int]struct{}{}
		}
		b.blank[tagID] = struct{}{}
		return
	}
	r := rows[0]
	if last.known && r.at < last.at {
		return // the newest is still on disk
	}
	if last.known && r.at == last.at && r.value == last.value && r.quality == last.quality {
		last.suspect = false
		b.setLocked(tagID, &last)
		return
	}
	next := stateAfter(rows)
	next.linear = last.linear
	if w := last.waiting; w != nil && w.at > r.at {
		next.waiting, next.due = w, last.due
	}
	b.setLocked(tagID, &next)
}

// stateAfter is the state a tag's last rows leave it in, newest first: its
// value lost with its gateway or taken up again.
func stateAfter(rows []reading) baseline {
	r, gap := rows[0], rows
	bl := baseline{known: true, safe: true, value: r.value, quality: r.quality, at: r.at}
	if r.source == sourceHeld && r.quality == uncertain {
		bl.resumedAt, bl.resumedFrom = r.at, r.at-1
		gap = rows[1:]
	}
	switch {
	case len(gap) > 1 && gap[0].quality == bad && gap[0].source == sourceOffline && gap[1].quality != bad:
		if bl.resumedAt != 0 {
			bl.resumedFrom = gap[1].at
		} else {
			bl.ended, bl.held, bl.heldAt = sourceOffline, gap[1].value, gap[1].at
		}
	case r.source == sourceOff && r.quality == bad:
		bl.ended = sourceOff
	}
	return bl
}

func (b *baselines) setLocked(tagID int, bl *baseline) {
	if b.m == nil {
		b.m = map[int]baseline{}
	}
	b.m[tagID] = *bl
	_, copied := b.copied[tagID]
	if bl.due == 0 && !copied {
		return
	}
	if b.pending == nil {
		b.pending = map[int]struct{}{}
	}
	if b.moved == nil {
		b.moved = map[int]struct{}{}
	}
	b.moved[tagID] = struct{}{}
	if bl.due != 0 {
		b.pending[tagID] = struct{}{}
	}
}

// changedLocked is setLocked for a change that leaves no row of its own. Redis
// hears of it once the row the state is about is safe.
func (b *baselines) changedLocked(tagID int, bl *baseline) {
	b.setLocked(tagID, bl)
	if bl.safe {
		b.storedLocked(tagID, bl)
	}
}

// stored: the row that left a tag in this state is safe, and Redis can be
// told.
func (b *baselines) stored(tagID int, state *baseline) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if cur := b.m[tagID]; cur.known && cur.at == state.at && cur.value == state.value && cur.quality == state.quality {
		// With what has changed since.
		cur.safe = true
		b.m[tagID] = cur
		state = &cur
	}
	b.storedLocked(tagID, state)
}

// storedLocked has a state copied to Redis, unless what it has is newer: a row
// that waited on disk is written after those that did not.
func (b *baselines) storedLocked(tagID int, state *baseline) {
	if state.at < b.told[tagID] {
		return
	}
	if b.unsaved == nil {
		b.unsaved = map[int]baseline{}
	}
	if cur, ok := b.unsaved[tagID]; !ok || state.at >= cur.at {
		b.unsaved[tagID] = *state
	}
}

// baselineStore is the part of Redis the baselines are kept in.
type baselineStore interface {
	SetMany(values map[string]string, ttl time.Duration) error
	SetFields(key string, fields map[string]string) error
	DeleteFields(key string, fields []string) error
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
	for id := range batch {
		bl := batch[id]
		if v, err := json.Marshal(bl.saved()); err == nil {
			values[lastRowKey(id)] = string(v)
		}
	}
	err := to.SetMany(values, 0)
	b.mu.Lock()
	defer b.mu.Unlock()
	if err == nil {
		if b.told == nil {
			b.told = map[int]int64{}
		}
		for id := range batch {
			b.told[id] = batch[id].at
		}
		return nil
	}
	if b.unsaved == nil {
		b.unsaved = map[int]baseline{}
	}
	for id := range batch {
		if cur, ok := b.unsaved[id]; !ok || cur.at < batch[id].at {
			b.unsaved[id] = batch[id]
		}
	}
	return err
}

// waitingKey has, by tag, the readings that wait: acknowledged, and not in the
// history yet, they would be lost by a crash.
const waitingKey = "historian:waiting"

// savedWaiting is a reading that waits, in Redis.
type savedWaiting struct {
	V      interface{} `json:"v"`
	Ts     int64       `json:"ts"`
	Q      int         `json:"q"`
	Source string      `json:"s"`
	Due    int64       `json:"due"`
}

// saveWaiting copies to Redis the readings that wait.
func (b *baselines) saveWaiting(to baselineStore) error {
	b.mu.Lock()
	moved := b.moved
	b.moved = nil
	set, gone := map[string]string{}, []string{}
	if b.copied == nil {
		b.copied = map[int]struct{}{}
	}
	for id := range moved {
		bl, field := b.m[id], strconv.Itoa(id)
		if bl.due == 0 {
			if _, there := b.copied[id]; there {
				gone = append(gone, field)
				delete(b.copied, id)
			}
			continue
		}
		w := bl.waiting
		if v, err := json.Marshal(savedWaiting{V: w.value, Ts: w.at, Q: w.quality, Source: w.source, Due: bl.due}); err == nil {
			set[field] = string(v)
			b.copied[id] = struct{}{}
		}
	}
	b.mu.Unlock()
	var err error
	if len(set) > 0 {
		err = to.SetFields(waitingKey, set)
	}
	if err == nil && len(gone) > 0 {
		err = to.DeleteFields(waitingKey, gone)
	}
	if err != nil {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.moved == nil {
			b.moved = map[int]struct{}{}
		}
		for id := range moved {
			b.moved[id], b.copied[id] = struct{}{}, struct{}{}
		}
	}
	return err
}

// takeWaiting takes over the readings that waited when the last process was
// killed.
func (b *baselines) takeWaiting(fields map[string]string, cache valueCache) {
	for field, raw := range fields {
		id, err := strconv.Atoi(field)
		var w savedWaiting
		if err != nil || json.Unmarshal([]byte(raw), &w) != nil || w.Due == 0 {
			continue
		}
		b.get(id, cache)
		b.mu.Lock()
		if b.copied == nil {
			b.copied = map[int]struct{}{}
		}
		b.copied[id] = struct{}{}
		last := b.m[id]
		if w.Ts > last.at && last.waiting == nil {
			last.waiting, last.due = &reading{at: w.Ts, value: w.V, quality: w.Q, source: w.Source}, w.Due
		}
		b.setLocked(id, &last)
		b.mu.Unlock()
	}
}

// keepBaselines stores the readings whose wait is over and copies the
// baselines to Redis, every second. First of all it takes away the mark of a
// clean stop: from now on there is something to lose.
func (s *HistorianService) keepBaselines() {
	marked := !s.unmarkCleanStop()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	var quiet throttled
	for n := 1; ; n++ {
		select {
		case <-s.shutdown:
			return
		case <-t.C:
		}
		if marked {
			marked = !s.unmarkCleanStop()
		}
		s.addAll(s.base.due(time.Now()))
		err := s.base.save(s.redisClient)
		if err == nil && n%10 == 0 {
			err = s.base.saveWaiting(s.redisClient)
		}
		if s.noteRedis(err) {
			quiet.printf("[HISTORIAN] Redis: %v", err)
		}
	}
}

func (s *HistorianService) unmarkCleanStop() bool { return s.redisClient.Delete(cleanStopKey) == nil }

// takeOverBaselines says whether what Redis has is what the last historian
// stored: only if it stopped cleanly.
func (s *HistorianService) takeOverBaselines() {
	if v, err := s.redisClient.Get(cleanStopKey); err != nil || v == "" {
		s.base.suspect = true // as it is on a server of a pair: the other one may have stored since
		log.Println("[HISTORIAN] no clean stop before this start: the next value of each tag is stored even if it has not changed")
	}
	if waiting, err := s.redisClient.GetFields(waitingKey); err == nil {
		s.base.takeWaiting(waiting, s.redisClient)
	}
}

// handOverBaselines is the last act of a clean stop: every row is safe, and
// Redis is told what the last ones were.
func (s *HistorianService) handOverBaselines() {
	err := s.base.save(s.redisClient)
	if err == nil {
		err = s.base.saveWaiting(s.redisClient)
	}
	if err != nil {
		log.Printf("[HISTORIAN] Redis: %v", err)
		return
	}
	if err = s.redisClient.Set(cleanStopKey, "1", 0); err != nil {
		log.Printf("[HISTORIAN] Redis: %v", err)
	}
}
