package main

import (
	"errors"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

// From the broker to the workers.
//
// The MQTT client delivers messages one at a time, on the goroutine that also
// reads the broker's keep-alive answers. What runs there only reads the topic
// and the payload and queues the rest: a query there, with a database that
// does not answer, cost the connection.

// errUnavailable: the database could not be asked, so nothing can be said
// about the value yet.
var errUnavailable = errors.New("the database cannot be reached")

// ticket acknowledges a message once everything that came out of it is safe.
type ticket struct {
	left atomic.Int32
	ack  func()
	park sync.Once
}

func newTicket(d mqtt.Delivery) *ticket {
	t := &ticket{ack: d.Ack}
	t.left.Store(1)
	return t
}

func (t *ticket) hold() { t.left.Add(1) }

func (t *ticket) release() {
	if t.left.Add(-1) == 0 {
		t.ack()
	}
}

// intake is what a stop closes first: a message that comes after is not
// taken, and the broker, which keeps it, delivers it to the next process.
type intake struct {
	mu     sync.RWMutex
	closed bool
}

func (i *intake) close() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.closed = true
}

// open wraps a handler with it.
func (i *intake) open(h mqtt.AckHandler) mqtt.AckHandler {
	return func(d mqtt.Delivery) {
		i.mu.RLock()
		defer i.mu.RUnlock()
		if !i.closed {
			h(d)
		}
	}
}

// command is a handler for a topic whose messages have nothing to lose (the
// reload commands): acknowledged whatever happens.
func command(h func(topic string, payload []byte)) mqtt.AckHandler {
	return func(d mqtt.Delivery) {
		h(d.Topic, d.Payload)
		d.Ack()
	}
}

// subscribe registers every topic. Before the client connects: the broker
// sends what it queued while nobody was here as soon as it sees this client
// again, and a value without a handler was a value lost.
func (s *HistorianService) subscribe(c *mqtt.Client) {
	c.Handle(mqttTopicData, s.intake.open(s.dispatchDataMessage))
	c.Handle(mqttTopicSparkplug, s.intake.open(s.handleSparkplugMessage))
	c.Handle(mqttTopicHealth, s.intake.open(s.handleHealthMessage))
	c.Handle(mqttTopicAlarms, s.intake.open(command(s.handleAlarmMessage)))
	c.Handle("sys/command/settings-reload", s.intake.open(command(s.handleSystemSettingsReload)))
	c.Handle(topicUptime, s.intake.open(s.handleUptime))
	c.Handle(topics.TagsChanged, s.intake.open(command(s.handleTagsChanged)))
}

// park keeps a whole message for when the database can say what is in it.
func (s *HistorianService) park(m message, t *ticket) {
	t.park.Do(func() {
		t.hold()
		s.history.add(&historyRow{msg: &m, done: func(error) { t.release() }})
	})
}

func received(d mqtt.Delivery) message {
	return message{Topic: d.Topic, Payload: d.Payload, At: time.Now().UnixMilli(), Retained: d.Retained}
}

func (s *HistorianService) addAll(rows []historyRow) {
	for i := range rows {
		s.history.add(&rows[i])
	}
}

// addHeld queues rows that came out of a message, which is acknowledged once
// they are safe.
func (s *HistorianService) addHeld(rows []historyRow, t *ticket) {
	for i := range rows {
		r := &rows[i]
		stored := r.done
		t.hold()
		r.done = func(err error) {
			if stored != nil {
				stored(err)
			}
			t.release()
		}
		s.history.add(r)
	}
}

// rowsOf turns a parked message into its rows, when there is a database again.
// The calculated tags, the forwards and the screens do not get it: they are
// about now, and it is about then.
func (s *HistorianService) rowsOf(m message) ([]historyRow, error) {
	switch {
	case strings.HasPrefix(m.Topic, "sys/health/"):
		return s.gatewayEvent(m)
	case strings.HasPrefix(m.Topic, "spBv1.0/"):
		return s.sparkplugRows(m)
	default:
		return s.unsRows(m)
	}
}

// ── What is not a value ──────────────────────────────────────────────────────

// later runs f on the goroutine for the events of gateways and devices, which
// ask the database and touch every tag of a gateway. False when there are too
// many waiting.
func (s *HistorianService) later(f func()) bool {
	select {
	case s.events <- f:
		return true
	default:
		s.eventLog.printf("[HISTORIAN] too many gateway events at once: one was dropped")
		return false
	}
}

func (s *HistorianService) runEvents() {
	defer close(s.eventsDone)
	for {
		select {
		case <-s.shutdown:
			return // the rest was not acknowledged: it comes again
		case f := <-s.events:
			f()
		}
	}
}

// cloudMessage is one message for the external broker of the cloud sync.
type cloudMessage struct {
	topic   string // under the configured prefix
	payload []byte
}

// toCloud queues a message for the cloud broker, if there is one. The history
// does not wait for a broker on the other side of the internet: what does not
// fit in the queue is not sent.
func (s *HistorianService) toCloud(topic string, payload []byte) {
	if c := s.getCloudClient(); c == nil || !c.IsConnected() {
		return
	}
	select {
	case s.cloudQueue <- cloudMessage{topic: topic, payload: payload}:
	default:
		s.cloudLog.printf("[CLOUD SYNC] the cloud broker is not keeping up: messages are being dropped")
	}
}

func (s *HistorianService) runCloud() {
	defer s.wg.Done()
	for {
		select {
		case <-s.shutdown:
			return
		case m := <-s.cloudQueue:
			s.settingsMu.RLock()
			prefix := s.cloudPrefix
			s.settingsMu.RUnlock()
			if c := s.getCloudClient(); c != nil {
				if err := c.PublishQuiet(prefix+m.topic, m.payload, 0, false); err != nil {
					s.cloudLog.printf("[CLOUD SYNC] publishing to the cloud broker: %v", err)
				}
			}
		}
	}
}

// stopLimit is how long a stop may take in all. The compose files allow more
// (stop_grace_period): killed half way, nothing would be lost, but the next
// start would have it all to do again.
const stopLimit = 30 * time.Second

// stop ends the service with every value it took either in the database, or on
// disk, or still in the broker's hands.
func (s *HistorianService) stop() {
	s.intake.close()
	close(s.shutdown)
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-s.eventsDone
		s.shards.close()
		s.stopLive()
		// What else stores rows, or tells Redis of them.
		s.keepers.Wait()
		s.addAll(s.base.all())
		s.history.close()
		s.handOverBaselines()
	}()
	calcStopped := make(chan struct{})
	go func() {
		defer close(calcStopped)
		s.calc.stop()
	}()
	limit := time.After(stopLimit)
	for _, c := range []chan struct{}{done, calcStopped} {
		select {
		case <-c:
		case <-limit:
			log.Println("[HISTORIAN] stopping with work unfinished (the database or Redis is not answering): the broker keeps what was not stored")
			limit = time.After(0)
		}
	}
	// Last, so that the acknowledgements of what was just stored still went.
	s.mqttClient.Disconnect(1000)
}
