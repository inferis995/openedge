// Package soe is the sequence of events (docs/modules/SOE.md): the state
// changes of the digital points flagged soe and the alarms, in the order they
// happened, at millisecond resolution or better.
//
// What decides the order is the device's own time stamp when the protocol
// carries one and the driver forwards it — the namespace payload's optional
// sts field, microseconds (models.TagPayload.SourceUs): IEC 60870-5-104
// CP56Time2a, DNP3 event times, OPC UA SourceTimestamp. Without it the value
// is timed when the edge received it (the payload's ts, milliseconds) and the
// event says so (TsSource false): a sequence built on arrival times shows the
// order the values reached the platform, which on a busy link is not the
// order they happened.
//
// First-out: the first event of a burst. A burst is a run of events each
// within the window of the one before it; its first event is the likely
// cause of the rest (the first trip of a cascade).
package soe

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Kinds of event.
const (
	KindState = "state" // a soe tag changed state
	KindAlarm = "alarm" // an alarm was raised, cleared or acknowledged
)

// Event is one line of the sequence.
type Event struct {
	ID    int64  `json:"id"`
	Kind  string `json:"kind"`
	TagID int    `json:"tag_id"`
	Tag   string `json:"tag,omitempty"`
	// Where the tag is.
	SiteID   int    `json:"site_id,omitempty"`
	Site     string `json:"site,omitempty"`
	Area     string `json:"area,omitempty"`
	Gateway  string `json:"gateway,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	// Ts is when it happened: the device's time when TsSource, else the
	// time it was received.
	Ts       time.Time `json:"ts"`
	TsSource bool      `json:"ts_source"`
	// Received is when the platform received it.
	Received time.Time `json:"received_at"`
	Value    string    `json:"value"`
	Previous string    `json:"previous,omitempty"`
	Quality  int       `json:"quality"`
	// An alarm's transition (raise, clear, ack), severity and message.
	Transition string `json:"transition,omitempty"`
	Severity   string `json:"severity,omitempty"`
	Message    string `json:"message,omitempty"`
	// Set by Mark.
	FirstOut bool `json:"first_out"`
	Burst    int  `json:"burst"`
	// DeltaUs is the time since the first event of its burst, µs.
	DeltaUs int64 `json:"delta_us"`
}

// Sort orders events by when they happened; at the same instant the one
// received first comes first, then the one stored first. An event with the
// device's time that arrived late still takes its place.
func Sort(list []Event) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := &list[i], &list[j]
		if !a.Ts.Equal(b.Ts) {
			return a.Ts.Before(b.Ts)
		}
		if !a.Received.Equal(b.Received) {
			return a.Received.Before(b.Received)
		}
		if a.Kind != b.Kind {
			return a.Kind == KindState // the state change before the alarm it raised
		}
		return a.ID < b.ID
	})
}

// Mark flags the first event of each burst (FirstOut), numbers the bursts
// from 1 and gives each event its delay from the burst's first. list must
// be sorted. A window of zero or less makes each event its own burst.
func Mark(list []Event, window time.Duration) {
	burst := 0
	var first time.Time
	for i := range list {
		e := &list[i]
		if i == 0 || window <= 0 || e.Ts.Sub(list[i-1].Ts) > window {
			burst++
			first = e.Ts
			e.FirstOut = true
		} else {
			e.FirstOut = false
		}
		e.Burst = burst
		e.DeltaUs = e.Ts.Sub(first).Microseconds()
	}
}

// Sample is one value received for a tag, as the recorder reads it.
type Sample struct {
	TagID    int
	Ts       time.Time
	TsSource bool
	Value    string
	Quality  int
	Past     bool // recorded by the device before the value it has now
}

// ParsePayload reads a namespace value payload. A payload without sts (an
// older driver, a protocol without device time) is timed by its ts, and by
// received when it has none; TsSource says which.
func ParsePayload(raw []byte, received time.Time) (Sample, bool) {
	var p models.TagPayload
	if err := json.Unmarshal(raw, &p); err != nil || p.TagID <= 0 {
		return Sample{}, false
	}
	s := Sample{TagID: p.TagID, Value: ValueText(p.Value), Quality: p.Quality, Past: p.Past}
	switch {
	case p.SourceUs > 0:
		s.Ts, s.TsSource = time.UnixMicro(p.SourceUs).UTC(), true
	case p.Timestamp > 0:
		s.Ts = time.UnixMilli(normalizeMillis(p.Timestamp)).UTC()
	default:
		s.Ts = received.UTC()
	}
	return s, true
}

// normalizeMillis reads a timestamp sent in seconds as milliseconds.
func normalizeMillis(ts int64) int64 {
	if ts > 0 && ts < 100_000_000_000 {
		return ts * 1000
	}
	return ts
}

// ValueText is a value as the sequence keeps it: a boolean as 1 or 0, a
// number without trailing zeros, text as it is.
func ValueText(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return ""
	case bool:
		if x {
			return "1"
		}
		return "0"
	case float64:
		if math.Trunc(x) == x && math.Abs(x) < 1e15 {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case string:
		return x
	}
	return fmt.Sprint(v)
}
