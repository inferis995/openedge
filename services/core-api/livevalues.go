package main

import (
	"encoding/json"
	"sync/atomic"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/livevalue"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// live keeps the current values.
var live *livevalue.Store

// owners says which tag a value is for (its place in the Unified Namespace);
// rejectedLive counts the values that were for none.
var (
	owners       *uns.Directory
	rejectedLive atomic.Int64
)

// ownerOf is the tag a value on topic is for: the one that lives there, or one
// of the same organization that lived there until a moment ago. A tag, a
// gateway or an area renamed gives its tags other topics, and their driver
// uses the old ones until it has read the new names: what it reads meanwhile
// is news like the rest, and if it does not change again nobody would say it a
// second time. On the topic of another tag it is refused.
//
// A topic nobody lives on any more is told to the syncer, for the broker keeps
// its last value.
func ownerOf(tagID int, topic string) *uns.Tag {
	if t, ok := owners.Check(tagID, topic); ok {
		return t
	}
	if _, taken := owners.ByTopic(topic); taken {
		return nil
	}
	if unsSyncer != nil {
		unsSyncer.Stray(topic)
	}
	t, err := owners.Owner(tagID, topic)
	if err != nil {
		return nil
	}
	return t
}

// takeValue handles a value of the namespace. retained says the broker kept
// it from before: it is not news.
func takeValue(topic string, payload []byte, retained bool) {
	var p models.TagPayload
	if json.Unmarshal(payload, &p) != nil || p.TagID <= 0 {
		return
	}
	// The organization is the tag's, not what the payload says.
	t := ownerOf(p.TagID, topic)
	if t == nil {
		rejectedLive.Add(1)
		return
	}
	p.OrgID = t.OrgID
	// A time that cannot be true (a clock ahead, or in another unit) would
	// hold the current value: nothing that follows is newer than next year.
	at, own := uns.ReadingTime(time.Now(), 0, p.Timestamp)
	untimed := !own || p.Timestamp == 0
	p.Timestamp = at
	if retained {
		live.Keep(p, untimed)
	} else {
		p.Timestamp = live.Put(p)
	}
	// Every sample is history, whatever its age. A kept one without a time of
	// its own would be a new sample at every connection.
	if influxWriter != nil && !(retained && untimed) {
		influxWriter.Write(p.TagID, p.OrgID, "", p.Value, p.Quality, p.Timestamp)
	}
	if !p.Past {
		if !(retained && untimed) {
			noteArrival(&p, retained)
		}
		machineEventsNow().onValue(topic, payload)
		mesOnValue(topic, payload, retained)
	}
	soeObserve(payload, retained)
}
