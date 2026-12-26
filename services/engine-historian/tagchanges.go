package main

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/livevalue"
)

// What a change of the tags means here (topics.TagsChanged, from core-api):
// they are read again at once, not within a minute, and a tag whose history
// was just switched on or off begins or ends there and then. A tag that is
// read every eight hours would otherwise have its first row in the afternoon,
// and one switched off would hold its last value for ever.

// orgSet is the organizations with something to do, 0 for all of them.
type orgSet struct {
	mu   sync.Mutex
	ids  map[int]bool
	some chan struct{}
}

func (o *orgSet) wait() <-chan struct{} {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.some == nil {
		o.some = make(chan struct{}, 1)
	}
	return o.some
}

func (o *orgSet) add(id int) {
	some := o.wait()
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.ids == nil {
		o.ids = map[int]bool{}
	}
	o.ids[id] = true
	if len(some) == 0 {
		o.some <- struct{}{}
	}
}

func (o *orgSet) take() map[int]bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	ids := o.ids
	o.ids = nil
	return ids
}

func (s *HistorianService) handleTagsChanged(_ string, payload []byte) {
	org, err := strconv.Atoi(strings.TrimSpace(string(payload)))
	if err != nil || org < 0 {
		org = 0
	}
	s.uns.Invalidate(org)
	s.tags.invalidate()
	s.changed.add(org)
}

func (s *HistorianService) runTagChanges() {
	pause := 300 * time.Millisecond
	for {
		select {
		case <-s.shutdown:
			return
		case <-s.changed.wait():
		}
		// An import is a change per tag: they are gone through together.
		select {
		case <-s.shutdown:
			return
		case <-time.After(pause):
		}
		pause = 300 * time.Millisecond
		if s.standby.Load() {
			continue // gone through when this server takes over
		}
		for id := range s.changed.take() {
			if err := s.switchHistory(id); err != nil {
				s.eventLog.printf("[HISTORIAN] the tags of organization %d (0: all): %v", id, err)
				s.changed.add(id)
				pause = 5 * time.Second
			}
		}
	}
}

func (s *HistorianService) organizations() ([]int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM organizations`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// switchHistory ends the history of the organization's tags (of all of them,
// for 0) that have one and should not any more, and begins that of the ones
// that should and do not.
func (s *HistorianService) switchHistory(org int) error {
	if org == 0 {
		all, err := s.organizations()
		for _, id := range all {
			s.changed.add(id)
		}
		return err
	}
	placed, err := s.uns.Tags(org)
	if err != nil {
		return err
	}
	tags := make([]TagInfo, len(placed))
	for i := range placed {
		tags[i] = *tagInfoOf(&placed[i])
	}
	cache := s.cacheOrRedis()
	s.base.load(tags, cache)
	longest, _ := s.storing()
	for i := range tags {
		t := &tags[i]
		select {
		case <-s.shutdown:
			return nil
		default:
		}
		if !t.Historize {
			s.addAll(s.base.end(t, cache, time.Now(), sourceOff, longest))
			continue
		}
		if last := s.base.get(t.ID, cache); last.known && last.ended != sourceOff {
			continue
		}
		if r, _, ok := s.liveReading(t); ok {
			s.addAll(s.base.begin(t, cache, r, time.Now()))
		}
	}
	return nil
}

// liveReading is a tag's live value as a reading, false when it has none. lost
// is for one that has been given a bad quality for its gateway's link: it has
// the value that was lost.
func (s *HistorianService) liveReading(t *TagInfo) (r reading, lost, ok bool) {
	raw, err := s.cacheOrRedis().Get(livevalue.Key(t.ID))
	var v struct {
		MQTTPayload
		Lost bool `json:"lost"`
	}
	if err != nil || json.Unmarshal([]byte(raw), &v) != nil {
		return reading{}, false, false
	}
	if v.Lost {
		v.Q = uncertain
	}
	at, _ := s.sampleTime(time.Now().UnixMilli(), v.Ts)
	r = reading{at: at, source: "mqtt"}
	r.value, r.quality = usable(v.V, v.Q, t.DataType)
	return r, v.Lost, r.quality != bad && !v.Lost
}
