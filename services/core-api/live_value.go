package main

import (
	"encoding/json"
	"reflect"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// liveValue is a tag's live value as it is kept in Redis (realtime:{id}).
// Timestamp is 0 when there is none, or none with a time.
type liveValue struct {
	Value     interface{} `json:"v"`
	Timestamp int64       `json:"ts"`
	Quality   int         `json:"q"`
	// Lost is engine-historian's mark: the link of the tag's gateway was
	// lost, and the quality is not the one the reading came with.
	Lost bool `json:"lost"`
}

func readLive(rc *redis.Client, key string) liveValue {
	raw, err := rc.Get(key)
	if err != nil {
		return liveValue{}
	}
	return parseLive(raw)
}

func parseLive(raw string) liveValue {
	var v liveValue
	if json.Unmarshal([]byte(raw), &v) != nil {
		return liveValue{}
	}
	return v
}

// ofTheFuture reports a value kept with the time of a clock that was ahead, by
// a version that took it as it was: it is not newer than anything.
func (c *liveValue) ofTheFuture(now time.Time) bool {
	return c.Timestamp > now.Add(uns.ClockAhead).UnixMilli()
}

// knows reports whether a message the broker had kept says nothing new. It
// sends its last messages again at every connection and every subscription,
// and taken for news they would make the values of a gateway that is down
// good again.
//
// timed says that the message has a time of its own that can be true. Without
// one it would be a reading of this moment, whenever it was taken: only what
// it says can tell whether it was seen before.
func (c *liveValue) knows(m *models.TagPayload, timed bool) bool {
	switch {
	case c.Timestamp <= 0:
		return false
	case timed:
		return c.Lost && m.Timestamp <= c.Timestamp
	}
	return reflect.DeepEqual(c.Value, m.Value) && (c.Lost || c.Quality == m.Quality)
}
