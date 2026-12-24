package mqtt

import (
	"errors"
	"fmt"
	"log"
	"sort"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
)

// Subscriptions outlive connections.
//
// A subscription is something this process wants for as long as it runs;
// whether the broker is there at the moment it is declared is an accident.
// So Subscribe records it, and every connection — the first one, however late,
// and each one after — asks the broker for everything recorded. Subscribing
// only when the broker happened to be up left a core-api that started before
// it connected and deaf: no alarms, no live values, until somebody restarted
// it.
//
// Each subscription remembers the connection the broker acknowledged it on.
// What the broker refuses or does not answer is asked for again while the
// connection lasts, and is what Unsubscribed reports.

// errRefused is a SUBACK that says no: an access rule of the broker.
var errRefused = errors.New("refused by the broker (its access rules)")

// Pauses between two attempts at what the broker did not acknowledge.
const (
	resubscribeFirst = 5 * time.Second
	resubscribeMax   = 2 * time.Minute
)

type subscription struct {
	handler AckHandler
	// ackedOn is the connection the broker acknowledged it on; 0: none.
	ackedOn uint64
	err     error
}

type subscriptions struct {
	mu   sync.RWMutex
	m    map[string]*subscription
	conn uint64 // the connection in use, counted from 1; 0 while there is none
	last uint64 // the last connection there was

	passMu sync.Mutex // one pass at a time
	retry  *time.Timer
	before []func()
	onConn []func()
}

// set records a subscription, or a new handler for one.
func (s *subscriptions) set(filter string, h AckHandler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]*subscription{}
	}
	if sub, ok := s.m[filter]; ok {
		sub.handler = h
		return
	}
	s.m[filter] = &subscription{handler: h}
}

func (s *subscriptions) drop(filter string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, filter)
}

func (s *subscriptions) handler(filter string) AckHandler {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if sub, ok := s.m[filter]; ok {
		return sub.handler
	}
	return nil
}

// find is the subscription a topic belongs to: the exact one, else the first
// filter, in alphabetical order, that covers it.
func (s *subscriptions) find(topic string, match func(filter, topic string) bool) (string, AckHandler) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if sub, ok := s.m[topic]; ok {
		return topic, sub.handler
	}
	var best string
	for f := range s.m {
		if match(f, topic) && (best == "" || f < best) {
			best = f
		}
	}
	if best == "" {
		return "", nil
	}
	return best, s.m[best].handler
}

// up opens a new connection's count; lost closes it.
func (s *subscriptions) up() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.last++
	s.conn = s.last
}

func (s *subscriptions) lost() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.conn = 0
	if s.retry != nil {
		s.retry.Stop()
		s.retry = nil
	}
}

func (s *subscriptions) current() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.conn
}

// missing are the subscriptions not acknowledged on connection conn (none
// can be when there is no connection), in alphabetical order.
func (s *subscriptions) missing(conn uint64) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []string
	for f, sub := range s.m {
		if conn == 0 || sub.ackedOn != conn {
			out = append(out, f)
		}
	}
	sort.Strings(out)
	return out
}

func (s *subscriptions) result(filter string, conn uint64, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub, ok := s.m[filter]
	if !ok {
		return
	}
	sub.err = err
	if err == nil {
		sub.ackedOn = conn
	}
}

func (s *subscriptions) lastErr(filter string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if sub, ok := s.m[filter]; ok {
		return sub.err
	}
	return nil
}

// Subscribe subscribes to a topic with a message handler.
//
// With no connection to the broker it returns nil: the subscription is
// recorded, and is made as soon as there is one. An error is the broker's
// answer (or its silence); the subscription stays recorded then too, and is
// tried again.
func (c *Client) Subscribe(topic string, handler MessageHandler) error {
	return c.SubscribeRetained(topic, func(t string, p []byte, _ bool) { handler(t, p) })
}

// SubscribeRetained subscribes to a topic with a handler that is told
// whether each message is a retained replay. See Subscribe.
func (c *Client) SubscribeRetained(topic string, handler RetainedHandler) error {
	if handler == nil {
		return fmt.Errorf("no handler for %s", topic)
	}
	c.Handle(topic, func(d Delivery) {
		handler(d.Topic, d.Payload, d.Retained)
		d.Ack()
	})
	// The connection is open a moment before onConnect has counted it: wait
	// for it, so that a Subscribe right after Connect answers for the
	// subscription like one made later.
	for deadline := time.Now().Add(opTimeout); c.subs.current() == 0; time.Sleep(5 * time.Millisecond) {
		if !c.client.IsConnectionOpen() || time.Now().After(deadline) {
			log.Printf("[MQTT] not connected: %s will be subscribed when the broker is there", topic)
			return nil
		}
	}
	c.subscribeMissing()
	return c.subs.lastErr(topic)
}

// Handle records a subscription and its handler without asking the broker for
// it: the next connection does. To be called before Connect by a client with a
// persistent session: the broker sends what it has queued as soon as the client
// is connected, before any subscription, and a message without a handler is a
// message lost.
func (c *Client) Handle(topic string, handler AckHandler) { c.subs.set(topic, handler) }

// Unsubscribe unsubscribes from a topic.
func (c *Client) Unsubscribe(topic string) error {
	c.subs.drop(topic)
	if !c.client.IsConnectionOpen() {
		return nil // the next connection does not ask for it
	}
	token := c.client.Unsubscribe(topic)
	if !token.WaitTimeout(opTimeout) {
		return fmt.Errorf("unsubscribe timeout on topic %s", topic)
	}
	if token.Error() != nil {
		return token.Error()
	}
	log.Printf("[MQTT] Unsubscribed from topic: %s", topic)
	return nil
}

// Unsubscribed lists the subscriptions that are not live: every one while
// there is no connection, those the broker has not acknowledged otherwise.
func (c *Client) Unsubscribed() []string { return c.subs.missing(c.subs.current()) }

// Refresh asks the broker again for subscriptions it already has, which makes
// it send their retained messages again: for whoever lost what they had
// received (a cache that came back empty). Without a connection there is
// nothing to do: the next one brings them.
func (c *Client) Refresh(filters ...string) {
	c.subs.mu.Lock()
	for _, f := range filters {
		if sub, ok := c.subs.m[f]; ok {
			sub.ackedOn = 0
		}
	}
	c.subs.mu.Unlock()
	c.subscribeMissing()
}

// OnConnected registers f to run, on a goroutine of its own, after every
// connection once its subscriptions have been asked for. A client already
// connected runs it now.
func (c *Client) OnConnected(f func()) {
	c.subs.mu.Lock()
	c.subs.onConn = append(c.subs.onConn, f)
	up := c.subs.conn != 0
	c.subs.mu.Unlock()
	if up {
		bg.Go("mqtt connected", f)
	}
}

// BeforeSubscribing registers f to run on every connection before its
// subscriptions are asked for, and so before their first message: for who
// needs to tell this connection's retained messages from the last one's.
// f must not wait.
func (c *Client) BeforeSubscribing(f func()) {
	c.subs.mu.Lock()
	defer c.subs.mu.Unlock()
	c.subs.before = append(c.subs.before, f)
}

// connected is what every new connection starts with.
func (c *Client) connected() {
	c.subs.mu.RLock()
	before := append([]func(){}, c.subs.before...)
	hooks := append([]func(){}, c.subs.onConn...)
	c.subs.mu.RUnlock()
	for _, f := range before {
		f()
	}
	c.subs.up()
	c.gauges(true)
	c.subscribeMissing()
	for _, f := range hooks {
		bg.Go("mqtt connected", f)
	}
}

// subscribeMissing asks the broker for every subscription it has not
// acknowledged on this connection, all at once, and plans another attempt for
// those it still has not.
func (c *Client) subscribeMissing() { c.subscribePass(resubscribeFirst) }

func (c *Client) subscribePass(next time.Duration) {
	c.subs.passMu.Lock()
	defer c.subs.passMu.Unlock()
	conn := c.subs.current()
	if conn == 0 {
		return
	}
	type asked struct {
		filter string
		token  mqtt.Token
	}
	var list []asked
	for _, f := range c.subs.missing(conn) {
		filter := f
		list = append(list, asked{filter, c.client.Subscribe(filter, 1, func(_ mqtt.Client, msg mqtt.Message) {
			// The handler as it is now, not as it was when subscribed: a second
			// Subscribe on the same topic replaces it.
			if h := c.subs.handler(filter); h != nil {
				c.dispatch(filter, h, msg)
			} else {
				msg.Ack()
			}
		})})
	}
	failed := 0
	deadline := time.Now().Add(opTimeout)
	for _, a := range list {
		err := subscribeResult(a.token, a.filter, time.Until(deadline))
		c.subs.result(a.filter, conn, err)
		if err != nil {
			failed++
			log.Printf("[MQTT] not subscribed to %s: %v", a.filter, err)
			continue
		}
		log.Printf("[MQTT] Subscribed to topic: %s", a.filter)
	}
	if len(list) > 0 {
		c.gauges(c.subs.current() != 0)
	}
	if failed > 0 {
		c.planResubscribe(conn, next)
	}
}

// subscribeResult waits for a SUBACK and reads it. A refusal is in the
// result, not in the token's error.
func subscribeResult(t mqtt.Token, filter string, wait time.Duration) error {
	if !t.WaitTimeout(max(wait, time.Millisecond)) {
		return fmt.Errorf("subscribe timeout on topic %s", filter)
	}
	if err := t.Error(); err != nil {
		return err
	}
	if st, ok := t.(*mqtt.SubscribeToken); ok {
		for _, code := range st.Result() {
			if code >= 0x80 {
				return errRefused
			}
		}
	}
	return nil
}

// planResubscribe tries again on the same connection, later and later. A new
// connection starts over by itself.
func (c *Client) planResubscribe(conn uint64, after time.Duration) {
	c.subs.mu.Lock()
	defer c.subs.mu.Unlock()
	if c.subs.conn != conn {
		return
	}
	if c.subs.retry != nil {
		c.subs.retry.Stop()
	}
	c.subs.retry = time.AfterFunc(after, func() {
		bg.Guard("mqtt resubscribe", func() { c.subscribePass(min(2*after, resubscribeMax)) })
	})
}
