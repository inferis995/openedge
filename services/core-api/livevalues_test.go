package main

import (
	"fmt"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/livevalue"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/redistest"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
	"github.com/ralph/industrial-edge-middleware/internal/utility"
)

// A value is not used on the topic of another tag.
func TestAValueOfAnotherTagIsRefused(t *testing.T) {
	conn, _ := writePlant(t)
	wasOwners, wasLive := owners, live
	rc := redistest.Start(t).Client()
	owners, live = uns.NewDirectory(conn), livevalue.New(rc)
	t.Cleanup(func() { owners, live = wasOwners, wasLive })
	ctx := t.Context()
	go live.Run(ctx)

	place, ok := owners.Tag(101, 201)
	if !ok {
		t.Fatal("tag 201 is not placed")
	}
	value := func(tag int, v float64) []byte {
		return fmt.Appendf(nil, `{"tag_id":%d,"org_id":102,"v":%g,"ts":%d,"q":0}`, tag, v, time.Now().UnixMilli())
	}
	before := rejectedLive.Load()
	for _, payload := range [][]byte{value(202, 1), value(204, 1), value(999, 1)} {
		takeValue(place.Topic, payload, false)
	}
	if got := rejectedLive.Load() - before; got != 3 {
		t.Errorf("%d values refused, not 3", got)
	}
	for _, payload := range []string{`{"v":1}`, `{"tag_id":-1}`, `[1]`, `x`} {
		takeValue(place.Topic, []byte(payload), false)
	}
	takeValue(place.Topic, value(201, 21.5), false)

	var got models.TagPayload
	for end := time.Now().Add(5 * time.Second); !ok || got.TagID == 0; time.Sleep(10 * time.Millisecond) {
		if got, ok = livevalue.One(rc, 201); time.Now().After(end) {
			t.Fatal("the tag's own value was not kept")
		}
	}
	// The organization is the tag's, whatever the message says.
	if got.Value != 21.5 || got.OrgID != 101 {
		t.Errorf("%+v", got)
	}
	for _, id := range []int{202, 204, 999} {
		if v, there := livevalue.One(rc, id); there {
			t.Errorf("a value for tag %d came in on the topic of another: %+v", id, v)
		}
	}
}

// A tag, or its gateway, gets another name while its value changes: the driver
// still uses the old topic, or already the new one. Whichever it is, the value
// counts, and a topic nobody lives on is cleared.
func TestAValueOfARenamedTagCounts(t *testing.T) {
	conn, _ := writePlant(t)
	wasOwners, wasLive, wasSyncer := owners, live, unsSyncer
	rc := redistest.Start(t).Client()
	kept := &keptTopics{topics: map[string]string{}}
	owners, live, unsSyncer = uns.NewDirectory(conn), livevalue.New(rc), &uns.Syncer{DB: conn, MQTT: kept, Reclear: 100 * time.Millisecond}
	owners.Vacated = unsSyncer.Stray
	t.Cleanup(func() { owners, live, unsSyncer = wasOwners, wasLive, wasSyncer })
	go live.Run(t.Context())

	at := time.Now().UnixMilli()
	take := func(topic string, v float64) {
		t.Helper()
		at++
		payload := fmt.Sprintf(`{"tag_id":201,"v":%g,"ts":%d,"q":0}`, v, at)
		_ = kept.PublishWithQoS(topic, payload, 1, true)
		takeValue(topic, []byte(payload), false)
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			if got, _ := livevalue.One(rc, 201); got.Value == v {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("the value on %s was lost", topic)
			}
		}
	}
	topic := func() string {
		t.Helper()
		tags, err := uns.ResolveOrg(t.Context(), conn, 101)
		if err != nil {
			t.Fatal(err)
		}
		for i := range tags {
			if tags[i].ID == 201 {
				return tags[i].Topic
			}
		}
		t.Fatal("tag 201 is not placed")
		return ""
	}
	first := topic()
	take(first, 1)
	var before []string
	for i, name := range []string{"Renamed once", "Renamed twice"} {
		if _, err := conn.ExecContext(t.Context(), `UPDATE tags SET alias = $1 WHERE id = 201`, name); err != nil {
			t.Fatal(err)
		}
		before = append(before, first)
		take(first, float64(10*i+2)) // the driver does not know yet
		first = topic()
		take(first, float64(10*i+3))
		if i == 1 { // the pass over the namespace, half a second later
			owners.Invalidate(101)
			take(first, 14)
		}
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		left := kept.held()
		if len(left) == 1 && left[0] == first {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the broker keeps %v, the tag lives on %s and lived on %v", left, first, before)
		}
	}
}

// keptTopics is a broker that keeps the retained messages.
type keptTopics struct {
	mu     sync.Mutex
	topics map[string]string
}

func (k *keptTopics) IsConnected() bool { return true }

func (k *keptTopics) PublishWithQoS(topic string, payload interface{}, _ byte, _ bool) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if s := fmt.Sprint(payload); s != "" {
		k.topics[topic] = s
	} else {
		delete(k.topics, topic)
	}
	return nil
}

func (k *keptTopics) held() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Collect(maps.Keys(k.topics))
}

// A tag was last heard when a good value of it arrived; from before this
// process started, when its current value says.
func TestWhenATagWasLastHeard(t *testing.T) {
	was := goodArrivals
	goodArrivals = &utility.ArrivalTracker{}
	t.Cleanup(func() { goodArrivals = was })
	rc := redistest.Start(t).Client()
	hour := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	for id, raw := range map[int]string{
		1: `{"tag_id":1,"v":5,"ts":%d,"q":0}`, 2: `{"tag_id":2,"v":5,"ts":%d,"q":2,"lost":true}`,
		4: `{"tag_id":4,"v":5,"ts":%d,"q":0,"qr":"manual"}`,
	} {
		if err := rc.Set(livevalue.Key(id), fmt.Sprintf(raw, hour.UnixMilli()), 0); err != nil {
			t.Fatal(err)
		}
	}
	if got := lastHeard(rc, 1); !got.Equal(hour) {
		t.Errorf("from its current value: %v", got)
	}
	noteArrival(&models.TagPayload{TagID: 4, Value: 5.0, Reason: models.ReasonManual, Timestamp: time.Now().UnixMilli()}, false)
	for _, id := range []int{2, 3, 4} {
		if got := lastHeard(rc, id); !got.IsZero() {
			t.Errorf("tag %d, of which no good value is known: %v", id, got)
		}
	}
	noteArrival(&models.TagPayload{TagID: 1, Value: 5.0, Timestamp: time.Now().UnixMilli()}, false)
	if got := lastHeard(rc, 1); time.Since(got) > time.Minute {
		t.Errorf("after a value arrived: %v", got)
	}
	if got := lastHeard(nil, 1); time.Since(got) > time.Minute {
		t.Errorf("without Redis: %v", got)
	}
}
