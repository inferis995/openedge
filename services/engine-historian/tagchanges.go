package main

import (
	"context"
	"encoding/json"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/uns"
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
	defer s.wg.Done()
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
		case <-time.After(300 * time.Millisecond):
		}
		orgs := s.changed.take()
		if orgs[0] {
			all, err := s.organizations()
			if err != nil {
				log.Printf("[HISTORIAN] reading the organizations: %v", err)
				continue
			}
			for _, id := range all {
				orgs[id] = true
			}
			delete(orgs, 0)
		}
		for id := range orgs {
			s.switchHistory(id)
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

// switchHistory ends the history of the organization's tags that have one and
// should not any more, and begins that of the ones that should and do not.
func (s *HistorianService) switchHistory(org int) {
	cache := s.cacheOrRedis()
	tags := s.uns.Org(org)
	for i := range tags {
		t := &tags[i]
		if !t.Historize {
			s.addAll(s.base.end(t.ID, cache, time.Now(), sourceOff))
			continue
		}
		if last := s.base.get(t.ID, cache); last.known && last.ended != sourceOff {
			continue
		}
		if r, ok := s.liveReading(t); ok {
			s.addAll(s.base.begin(t.ID, cache, r, time.Now()))
		}
	}
}

// liveReading is a tag's live value as a reading, false when it has none.
func (s *HistorianService) liveReading(t *uns.Tag) (reading, bool) {
	raw, err := s.cacheOrRedis().Get(liveKey(t.ID))
	var v MQTTPayload
	if err != nil || json.Unmarshal([]byte(raw), &v) != nil {
		return reading{}, false
	}
	r := reading{at: s.sampleTime(tagInfoOf(t), time.Now().UnixMilli(), v.Ts), source: "mqtt"}
	r.value, r.quality = usable(v.V, v.Q, t.DataType)
	return r, r.quality != bad
}
