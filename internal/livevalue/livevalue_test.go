package livevalue

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
	"github.com/ralph/industrial-edge-middleware/internal/redistest"
)

func reading(id int, v interface{}, ts int64) models.TagPayload {
	return models.TagPayload{TagID: id, OrgID: 1, Value: v, Timestamp: ts}
}

// running is a store that runs until stop, which waits for the last write.
func running(t *testing.T, c *redis.Client) (s *Store, stop func()) {
	t.Helper()
	s = New(c)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	var once sync.Once
	stop = func() { once.Do(func() { cancel(); <-done }) }
	t.Cleanup(stop)
	return s, stop
}

func current(t *testing.T, c *redis.Client, id int) models.TagPayload {
	t.Helper()
	got, err := Get(c, []int{id})
	if err != nil {
		t.Fatal(err)
	}
	return got[id]
}

func TestTheNewestReadingIsTheCurrentValue(t *testing.T) {
	c := redistest.Start(t).Client()
	before := New(c) // a process of before
	before.Put(reading(1, 10.0, 100))
	before.Put(reading(2, 20.0, 100))
	before.Put(reading(3, 30.0, 100))
	before.Put(reading(4, 40.0, 100))
	if err := before.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}

	s, stop := running(t, c)
	s.Put(reading(1, 9.0, 99)) // older than what the process before left
	s.Put(reading(2, 21.0, 100))
	s.Keep(reading(3, 29.0, 99), false) // the broker had it from before
	s.Keep(reading(5, 50.0, 200), true)
	bad := reading(4, nil, 101)
	bad.Quality, bad.Reason = models.QualityBad, models.ReasonComm
	s.Put(bad)
	late := reading(2, 22.0, 300)
	late.Past = true
	s.Put(late)
	s.Put(reading(6, uint64(18446744073709551615), 1))
	stop()

	for id, want := range map[int]string{
		1: `10 100 0`, 2: `21 100 0`, 3: `30 100 0`, 5: `50 200 0`,
		4: `40 101 2`, // the last value there was, marked bad
		6: `18446744073709551615 1 0`,
	} {
		p := current(t, c, id)
		if got := fmt.Sprintf("%v %d %d", p.Value, p.Timestamp, p.Quality); got != want {
			t.Errorf("tag %d: %s, want %s", id, got, want)
		}
	}
}

// What the broker sends again when core-api or Redis comes back is not news:
// the values of a gateway that is gone stay bad.
func TestAKeptMessageIsNotNews(t *testing.T) {
	c := redistest.Start(t).Client()
	const before, now = 1000, 9000
	lost := models.TagPayload{Value: 5.0, Timestamp: before, Quality: models.QualityBad, Reason: models.ReasonComm, Lost: true}
	good := models.TagPayload{Value: 5.0, Timestamp: before}
	message := func(v interface{}, ts int64, q int) models.TagPayload {
		return models.TagPayload{OrgID: 1, Value: v, Timestamp: ts, Quality: q}
	}
	cases := []struct {
		what    string
		stored  models.TagPayload
		message models.TagPayload
		kept    bool
		untimed bool
		news    bool
	}{
		{"the reading that was lost, again", lost, message(5.0, before, 0), true, false, false},
		{"one from before it", lost, message(4.0, before-1, 0), true, false, false},
		{"one that nobody had seen", lost, message(6.0, before+1, 0), true, false, true},
		{"the driver is back with the same reading", lost, message(5.0, before, 0), false, false, true},
		{"it has no time, and says the same", lost, message(5.0, now, 0), true, true, false},
		{"it has no time, and says something else", lost, message(6.0, now, 0), true, true, true},
		{"a good value again, without a time", good, message(5.0, now, 0), true, true, false},
		{"it has gone bad meanwhile", good, message(5.0, now, 2), true, true, true},
		{"and with its time", good, message(5.0, before, 2), true, false, true},
		{"it has another value meanwhile", good, message(7.0, now, 0), true, true, true},
		{"nothing is known", models.TagPayload{}, message(5.0, now, 0), true, true, true},
		{"nothing is known, with a time", models.TagPayload{}, message(5.0, before, 0), true, false, true},
	}
	for i := range cases {
		if v := cases[i].stored; v.Timestamp > 0 {
			v.TagID = i + 1
			raw, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			if err := c.Set(Key(i+1), string(raw), 0); err != nil {
				t.Fatal(err)
			}
		}
	}
	s := New(c)
	for i := range cases {
		m := cases[i].message
		if m.TagID = i + 1; cases[i].kept {
			s.Keep(m, cases[i].untimed)
		} else {
			s.Put(m)
		}
	}
	if err := s.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	for i := range cases {
		k := &cases[i]
		want := k.stored
		if k.news {
			want = k.message
		}
		if got := current(t, c, i+1); got.Value != want.Value || got.Timestamp != want.Timestamp || got.Quality != want.Quality || got.Lost != want.Lost {
			t.Errorf("%s: %+v", k.what, got)
		}
		s.Put(reading(i+1, 8.0, now-1))
	}
	if err := s.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	for i := range cases {
		// The moment at which one that is not news came says nothing of what
		// came after it.
		if got := current(t, c, i+1); cases[i].untimed && cases[i].news == (got.Value == 8.0) {
			t.Errorf("%s, and then a reading: %+v", cases[i].what, got)
		}
	}
	// A reading that has just arrived does not give way to an older one.
	s.Put(reading(50, 2.0, 200))
	s.Keep(reading(50, 1.0, 100), false)
	s.Keep(reading(50, 1.0, 300), true)
	if err := s.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := current(t, c, 50); got.Value != 2.0 {
		t.Errorf("%+v", got)
	}
}

// Whatever the order and the speed at which they come, the last value stays,
// in Redis and on the channel, and a tag never goes back.
func TestValuesFasterThanRedisLoseNothingThatShows(t *testing.T) {
	c := redistest.Start(t).Client()
	sub := c.Subscribe(Channel(1))
	defer func() { _ = sub.Close() }()
	if _, err := sub.Receive(t.Context()); err != nil {
		t.Fatal(err)
	}
	feed := sub.Channel()
	const tags, rounds = 2500, 40

	s, stop := running(t, c)
	var wg sync.WaitGroup
	for w := range 4 {
		wg.Go(func() {
			for r := 1; r <= rounds; r++ {
				for id := w + 1; id <= tags; id += 4 {
					s.Put(reading(id, float64(r), int64(r)))
					if rand.IntN(10) == 0 { //nolint:gosec // a test
						s.Put(reading(id, -1.0, int64(r-1)))
					}
				}
			}
		})
	}
	wg.Wait()
	stop()

	last := map[int]int64{}
	for deadline := time.After(10 * time.Second); ; {
		var done int
		for _, ts := range last {
			if ts == rounds {
				done++
			}
		}
		if done == tags {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("%d tags of %d got to their last value on the channel", done, tags)
		case m := <-feed:
			var msg struct {
				Kind   string
				Values []models.TagPayload
			}
			if err := json.Unmarshal([]byte(m.Payload), &msg); err != nil || msg.Kind != Kind {
				t.Fatalf("%v: %.80s", err, m.Payload)
			}
			if len(msg.Values) > groupSize {
				t.Errorf("%d values in a message", len(msg.Values))
			}
			for _, v := range msg.Values {
				if v.Timestamp < last[v.TagID] || v.Value != float64(v.Timestamp) {
					t.Fatalf("tag %d: %v at %d after %d", v.TagID, v.Value, v.Timestamp, last[v.TagID])
				}
				last[v.TagID] = v.Timestamp
			}
		}
	}
	for id := 1; id <= tags; id++ {
		if p := current(t, c, id); p.Value != float64(rounds) {
			t.Fatalf("tag %d is %v", id, p.Value)
		}
	}
}

// Redis goes away and comes back empty: what came meanwhile is written, the
// newest value of each tag.
func TestValuesWaitForRedis(t *testing.T) {
	srv := redistest.Start(t)
	c := srv.Client()
	s, stop := running(t, c)
	s.Put(reading(1, 1.0, 1))
	srv.Stop()
	for i := int64(2); i <= 5; i++ {
		s.Put(reading(1, float64(i), i))
		s.Put(reading(2, float64(i), i))
		time.Sleep(30 * time.Millisecond)
	}
	srv.Run(t)
	deadline := time.Now().Add(15 * time.Second)
	for current(t, c, 1).Value != 5.0 || current(t, c, 2).Value != 5.0 {
		if time.Now().After(deadline) {
			t.Fatalf("got %v and %v", current(t, c, 1).Value, current(t, c, 2).Value)
		}
		time.Sleep(50 * time.Millisecond)
	}
	stop()
}

func TestMark(t *testing.T) {
	c := redistest.Start(t).Client()
	s := New(c)
	s.Put(reading(1, int64(9007199254740993), 100))
	s.Put(reading(2, 2.0, 500))
	if err := s.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	sub := c.Subscribe(Channel(1))
	defer func() { _ = sub.Close() }()
	if _, err := sub.Receive(t.Context()); err != nil {
		t.Fatal(err)
	}

	asked := 0
	lost := func(p *models.TagPayload) bool {
		asked++
		if asked == 1 {
			// A reading comes between the look and the mark.
			s.Put(reading(1, int64(9007199254740995), 200))
			if err := s.Flush(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		if p.Timestamp > 300 {
			return false
		}
		p.Quality, p.Reason = models.QualityBad, models.ReasonComm
		return true
	}
	if err := Mark(t.Context(), c, []int{1, 2, 3}, lost); err != nil {
		t.Fatal(err)
	}
	p := current(t, c, 1)
	if p.Value != int64(9007199254740995) || p.Timestamp != 200 || p.Quality != models.QualityBad || p.Reason != models.ReasonComm {
		t.Errorf("marked: %+v", p)
	}
	if p := current(t, c, 2); p.Quality != models.QualityGood {
		t.Errorf("not to be marked: %+v", p)
	}
	for _, want := range []string{`"q":0}]`, `"q":2,"qr":"comm_failure"}]`} {
		m, err := sub.ReceiveMessage(t.Context())
		if err != nil || !strings.HasSuffix(m.Payload, want+"}") {
			t.Errorf("the screens were sent %q (%v), want …%s", m, err, want)
		}
	}
	// The next reading gives the tag its quality back.
	s.Put(reading(1, 7.0, 201))
	if err := s.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	if p := current(t, c, 1); p.Quality != models.QualityGood || p.Value != 7.0 {
		t.Errorf("after a reading: %+v", p)
	}
}
