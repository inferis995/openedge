// Package livevalue keeps the current value of every tag in Redis, for all
// who show or use it: one key a tag, holding the payload it came with, and
// one channel an organization, on which the changes go to the screens.
//
// Values are written in groups, one trip to Redis every few milliseconds
// however many there are. When they come faster than Redis takes them a tag's
// newest value replaces the one still waiting, so what is shown is late but
// never wrong, and what waits is never more than one value a tag.
package livevalue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

const (
	// flushEvery is the least time between two trips to Redis.
	flushEvery = 20 * time.Millisecond
	// retryAfter is how long after Redis failed the values are tried again.
	retryAfter = time.Second
	// groupSize is how many values one message on a channel carries at most.
	groupSize = 1000
)

// Kind is the "kind" of a message of values on an organization's channel:
// {"kind":"values","values":[TagPayload, …]}.
const Kind = "values"

// Key has a tag's current value, as models.TagPayload.
func Key(tagID int) string { return "realtime:" + strconv.Itoa(tagID) }

// Channel carries what changes in an organization.
func Channel(orgID int) string { return "realtime_updates:" + strconv.Itoa(orgID) }

// Store writes the current values. Run must be running.
type Store struct {
	rdb  *redis.Client
	wake chan struct{}
	// trip is held from taking what waits until Redis has it.
	trip sync.Mutex

	mu   sync.Mutex
	tags map[int]*state
	due  []int // tags with something waiting, first come first
}

// state is what is known of one tag.
type state struct {
	checked bool        // whether at and value were compared with what Redis had
	at      int64       // the time of the newest value taken
	value   interface{} // and the value, for the ones that come without
	next    *waiting
	pace    *uns.Pace // of the readings older than at (wentBack)
}

type waiting struct {
	models.TagPayload
	kept    bool // sent again by the broker: only if it says something new
	untimed bool // and its time is when it came, not when it was read
}

// news says whether a message the broker had kept says something that is not
// known. It sends its last ones again at every connection, and taken for news
// they would make the values of a gateway that is gone good again.
func (w *waiting) news(had *models.TagPayload) bool {
	same := reflect.DeepEqual(w.Value, had.Value) && (had.Lost || w.Quality == had.Quality)
	switch {
	case w.untimed: // only what it says can tell whether it was seen before
		return !same
	case w.Timestamp == had.Timestamp:
		return !same && !had.Lost
	}
	return w.Timestamp > had.Timestamp
}

// New is a store on rdb.
func New(rdb *redis.Client) *Store {
	return &Store{rdb: rdb, wake: make(chan struct{}, 1), tags: map[int]*state{}}
}

// Put makes p the current value of its tag, unless the current one is newer:
// a device that sends hours of readings in one message, or a late message,
// belongs in the history only. A bad reading without a value of its own keeps
// the last one, marked bad. The time it is given is the answer: that of its
// arrival when the clock of its device has gone back.
func (s *Store) Put(p models.TagPayload) int64 { //nolint:gocritic // it is kept
	if p.Past || p.TagID <= 0 {
		return p.Timestamp
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.tag(p.TagID)
	if now := time.Now().UnixMilli(); t.wentBack(now, p.Timestamp) {
		p.Timestamp = max(now, t.at)
	}
	if p.Timestamp < t.at {
		return p.Timestamp
	}
	if p.Value == nil && p.Quality == models.QualityBad {
		p.Value = t.value
	}
	t.at, t.value = p.Timestamp, p.Value
	s.queue(p.TagID, t, &waiting{TagPayload: p})
	return p.Timestamp
}

// Keep is Put for a message the broker had kept and sends again: it counts
// only where it says something new. untimed is for one that has no time of its
// own that can be true, and was given that of its arrival.
func (s *Store) Keep(p models.TagPayload, untimed bool) { //nolint:gocritic // it is kept
	if p.Past || p.TagID <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.tag(p.TagID)
	if t.next != nil && !t.next.kept && (untimed || p.Timestamp <= t.next.Timestamp) {
		return
	}
	// What it is worth is known when it is compared with what Redis has:
	// until then it says nothing about what comes after it.
	s.queue(p.TagID, t, &waiting{TagPayload: p, kept: true, untimed: untimed})
}

// Waiting is the value of a tag that Redis does not have yet, if there is one.
func (s *Store) Waiting(tagID int) (models.TagPayload, bool) {
	if s == nil {
		return models.TagPayload{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.tags[tagID]
	if t == nil || t.next == nil || t.next.kept {
		return models.TagPayload{}, false
	}
	return t.next.TagPayload, true
}

func (s *Store) tag(id int) *state {
	t := s.tags[id]
	if t == nil {
		t = &state{}
		s.tags[id] = t
	}
	return t
}

func (s *Store) queue(id int, t *state, w *waiting) {
	if t.next == nil {
		s.due = append(s.due, id)
	}
	t.next = w
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run writes what is put until ctx ends, and then what is left.
func (s *Store) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			last, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			_ = s.Flush(last)
			cancel()
			return
		case <-s.wake:
		}
		pause := flushEvery
		if err := s.Flush(ctx); err != nil && ctx.Err() == nil {
			// Said once for each outage by redis.Client.Watch.
			if !errors.Is(err, redis.ErrUnavailable) {
				log.Printf("[LIVE] current values not written, trying again: %v", err)
			}
			pause = retryAfter
		}
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
	}
}

// Flush writes everything that waits, and returns when Redis has all that was
// put before: whoever marks values (Mark) that this store writes calls it
// first, or the value put last would come after its mark. What could not be
// written waits again, unless something newer came for the tag.
func (s *Store) Flush(ctx context.Context) error {
	s.trip.Lock()
	defer s.trip.Unlock()
	s.mu.Lock()
	due := s.due
	s.due = nil
	values := make([]*waiting, len(due))
	var unchecked []int // their places in values
	for i, id := range due {
		t := s.tags[id]
		values[i], t.next = t.next, nil
		if values[i] != nil && (!t.checked || values[i].kept) {
			unchecked = append(unchecked, i)
		}
	}
	s.mu.Unlock()
	if len(due) == 0 {
		return nil
	}
	err := s.compare(unchecked, values)
	if err == nil {
		err = s.write(ctx, values)
	}
	if err != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, w := range values {
			if w == nil {
				continue
			}
			if t := s.tags[w.TagID]; t.next == nil {
				s.queue(w.TagID, t, w)
			}
		}
	}
	return err
}

// compare looks at what Redis has for the tags met for the first time, from
// before this process, and for the messages the broker had kept, and takes out
// of values the ones that are not newer.
func (s *Store) compare(unchecked []int, values []*waiting) error {
	if len(unchecked) == 0 {
		return nil
	}
	ids := make([]int, len(unchecked))
	for i, at := range unchecked {
		ids[i] = values[at].TagID
	}
	stored, err := Get(s.rdb, ids)
	if err != nil {
		return err
	}
	future := time.Now().Add(uns.ClockAhead).UnixMilli()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, i := range unchecked {
		w := values[i]
		t := s.tags[w.TagID]
		t.checked = true
		if had, ok := stored[w.TagID]; ok {
			if had.Timestamp > future { // kept when the server's own clock was ahead: newer than nothing
				had.Timestamp = 0
			}
			t.compare(w, &had, &values[i])
		} else if w.kept && t.at == 0 {
			t.at, t.value = w.Timestamp, w.Value
		}
	}
	return nil
}

// compare settles between a value that waits, in its place among those to be
// written, and the one Redis had.
func (t *state) compare(w *waiting, had *models.TagPayload, place **waiting) {
	// What came since this flush began was judged without knowing it.
	if t.next != nil && !t.next.kept && had.Timestamp > t.next.Timestamp {
		t.next = nil
	}
	switch {
	case w.kept && w.news(had):
		if w.Timestamp > t.at {
			t.at, t.value = w.Timestamp, w.Value
		}
	case w.kept || had.Timestamp > w.Timestamp:
		*place = nil
		if t.next == nil || t.next.kept {
			t.at, t.value = had.Timestamp, had.Value
		}
	}
	for _, v := range []*waiting{w, t.next} {
		if v != nil && v.Value == nil && v.Quality == models.QualityBad {
			v.Value = had.Value
		}
	}
	if t.value == nil {
		t.value = had.Value
	}
}

func (s *Store) write(ctx context.Context, values []*waiting) error {
	type group struct {
		org  int
		list []json.RawMessage
	}
	var orgs []*group
	byOrg := map[int]*group{}
	_, err := s.rdb.Pipelined(ctx, func(pipe goredis.Pipeliner) {
		for _, w := range values {
			if w == nil {
				continue
			}
			raw, err := json.Marshal(w.TagPayload)
			if err != nil {
				log.Printf("[LIVE] tag %d: %v", w.TagID, err)
				continue
			}
			pipe.Set(ctx, Key(w.TagID), raw, 0)
			g := byOrg[w.OrgID]
			if g == nil {
				g = &group{org: w.OrgID}
				byOrg[w.OrgID] = g
				orgs = append(orgs, g)
			}
			g.list = append(g.list, raw)
		}
		for _, g := range orgs {
			for part := range slices.Chunk(g.list, groupSize) {
				pipe.Publish(ctx, Channel(g.org), Message(part))
			}
		}
	})
	return err
}

// Message is the message that carries values already encoded.
func Message(values []json.RawMessage) []byte {
	b := append([]byte(nil), `{"kind":"`+Kind+`","values":[`...)
	for i, v := range values {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, v...)
	}
	return append(b, "]}"...)
}

// Reader is the part of redis.Client that reads.
type Reader interface {
	GetMany(keys []string) (map[string]string, error)
}

// Get reads the current values of tags; a tag that has none is not in the
// map.
func Get(rdb Reader, ids []int) (map[int]models.TagPayload, error) {
	raws, err := get(rdb, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[int]models.TagPayload, len(ids))
	for _, id := range ids {
		var p models.TagPayload
		if raw := raws[Key(id)]; raw != "" && json.Unmarshal([]byte(raw), &p) == nil {
			out[id] = p
		}
	}
	return out, nil
}

// One reads the current value of a tag, false when it has none.
func One(rdb Reader, id int) (models.TagPayload, bool) {
	all, err := Get(rdb, []int{id})
	if err != nil {
		return models.TagPayload{}, false
	}
	p, ok := all[id]
	return p, ok
}

func get(rdb Reader, ids []int) (map[string]string, error) {
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = Key(id)
	}
	return rdb.GetMany(keys)
}

// replace writes a value and sends it to the screens, if it is still the one
// that was read.
var replace = goredis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
redis.call('SET', KEYS[1], ARGV[2])
redis.call('PUBLISH', ARGV[3], ARGV[4])
return 1`)

// Mark changes what current values are worth without a new reading: those of
// a gateway that is gone. change gets each value and says whether it changed
// it; it is asked again when a reading came meanwhile. The value, its tag and
// its time are the reading's and stay.
func Mark(ctx context.Context, rdb *redis.Client, ids []int, change func(*models.TagPayload) bool) error {
	const tries = 5
	for range tries {
		raws, err := get(rdb, ids)
		if err != nil {
			return err
		}
		var asked []int
		answers, err := rdb.Pipelined(ctx, func(pipe goredis.Pipeliner) {
			for _, id := range ids {
				raw := raws[Key(id)]
				var p models.TagPayload
				if raw == "" || json.Unmarshal([]byte(raw), &p) != nil || !change(&p) {
					continue
				}
				marked, merr := json.Marshal(p)
				if merr != nil {
					continue
				}
				asked = append(asked, id)
				replace.Eval(ctx, pipe, []string{Key(id)}, raw, marked, Channel(p.OrgID), Message([]json.RawMessage{marked}))
			}
		})
		if err != nil {
			return err
		}
		ids = ids[:0:0]
		for i, a := range answers {
			if n, _ := a.(*goredis.Cmd).Int(); n == 0 {
				ids = append(ids, asked[i])
			}
		}
		if len(ids) == 0 {
			return nil
		}
	}
	return fmt.Errorf("%d current values kept changing", len(ids))
}
