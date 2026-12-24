package uns

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// memoryBroker keeps retained messages, and can lose them.
type memoryBroker struct {
	mu       sync.Mutex
	retained map[string]string
	sent     int
}

func (b *memoryBroker) IsConnected() bool { return true }
func (b *memoryBroker) PublishWithQoS(topic string, payload interface{}, _ byte, retained bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !retained {
		return nil
	}
	b.sent++
	if s, _ := payload.(string); s == "" {
		delete(b.retained, topic)
	} else {
		b.retained[topic] = s
	}
	return nil
}

func (b *memoryBroker) held() map[string]string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := map[string]string{}
	for t, doc := range b.retained {
		if strings.HasSuffix(t, "/_meta") {
			out[t] = Digest([]byte(doc))
		}
	}
	return out
}

// The record says the metadata is published; the broker is a new one, or lost
// its last minutes. What it does not have is published again, and only that.
func TestABrokerThatLostTheMetadataGetsItBack(t *testing.T) {
	db := testDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for _, q := range []string{
		`CREATE TABLE alarm_definitions (id SERIAL PRIMARY KEY, tag_id INT, alarm_type TEXT, threshold FLOAT8, severity TEXT, enabled BOOL)`,
		`CREATE TABLE uns_retained (topic TEXT PRIMARY KEY, org_id INT NOT NULL, kind TEXT NOT NULL, tag_id INT, gateway_id INT,
			digest TEXT NOT NULL DEFAULT '', updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	b := &memoryBroker{retained: map[string]string{}}
	s := &Syncer{DB: db, MQTT: b}
	go s.Run(ctx)
	settle := func(want int) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for len(b.held()) != want && time.Now().Before(deadline) {
			time.Sleep(50 * time.Millisecond)
		}
		if n := len(b.held()); n != want {
			t.Fatalf("%d metadata topics on the broker, want %d", n, want)
		}
	}
	const all = 5 // three tags, two machines
	settle(all)
	before := b.held()

	// All of it lost.
	b.mu.Lock()
	b.retained = map[string]string{}
	b.mu.Unlock()
	s.Held(b.held())
	settle(all)
	for topic, d := range b.held() {
		if before[topic] != d {
			t.Errorf("%s came back different", topic)
		}
	}

	// One lost, one older than the record.
	b.mu.Lock()
	n := 0
	for topic := range b.retained {
		if strings.HasSuffix(topic, "/_meta") && n < 2 {
			if n == 0 {
				delete(b.retained, topic)
			} else {
				b.retained[topic] = `{"old":true}`
			}
			n++
		}
	}
	b.sent = 0
	b.mu.Unlock()
	s.Held(b.held())
	settle(all)
	time.Sleep(time.Second)
	for topic, d := range b.held() {
		if before[topic] != d {
			t.Errorf("%s was not put right", topic)
		}
	}
	b.mu.Lock()
	sent := b.sent
	b.mu.Unlock()
	if sent != 2 {
		t.Errorf("%d topics published, 2 were wrong", sent)
	}
}
