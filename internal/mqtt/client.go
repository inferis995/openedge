package mqtt

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"github.com/ralph/industrial-edge-middleware/internal/logging"
	"github.com/ralph/industrial-edge-middleware/internal/telemetry"
)

// topicPrefix returns the first segment of a topic, for use as a metric label.
// Anything unrecognized collapses to "other" so a malformed or hostile topic
// cannot mint unbounded series in Prometheus.
func topicPrefix(topic string) string {
	seg := topic
	if i := strings.IndexByte(topic, '/'); i >= 0 {
		seg = topic[:i]
	}
	switch seg {
	case "uns", "sys", "spBv1.0":
		return seg
	default:
		return "other"
	}
}

// opTimeout bounds every broker round-trip (connect, subscribe, publish).
// Without it a stalled broker (TCP alive but no ACKs) blocks the caller's
// poll loop forever; drivers must degrade to an error instead of hanging.
const opTimeout = 10 * time.Second

// Config holds the MQTT client configuration
type Config struct {
	Host          string
	Port          int
	Scheme        string // "tcp" (default) or "ssl" for TLS
	ClientID      string
	Username      string
	Password      string
	CleanSession  bool
	AutoReconnect bool
	KeepAlive     time.Duration
	LWTTopic      string
	LWTPayload    string
	LWTRetained   bool
	// LWTQoS is the will's QoS (0 unless set). Sparkplug's NDEATH asks for 1.
	LWTQoS byte

	// Manual turns off the automatic reconnection (and the retries of the
	// first connection): the owner reconnects with a new client when
	// OnLost tells it the connection dropped. Sparkplug B needs it: every
	// connection of an edge node carries a will with a new bdSeq, and paho
	// reconnects with the will it was built with.
	Manual bool
	// OnLost, when set, is called when an established connection drops.
	OnLost func(error)

	// SpoolPath turns on store-and-forward: when set, messages that fail to
	// go out are written there and resent on reconnect. Empty keeps the old
	// behavior — publish or lose — which is the right one for a
	// subscribe-only client, where an outbound queue nobody drains is just a
	// disk filling up.
	SpoolPath     string
	SpoolMaxBytes int64

	// ManualAck leaves the acknowledgement of a message to its handler (see
	// Handle): what is not acknowledged the broker keeps, and delivers again
	// on the next connection. For a client with a persistent session that
	// must not say "received" before the message is somewhere safe.
	ManualAck bool
}

// MessageHandler is a function that handles incoming MQTT messages
type MessageHandler func(topic string, payload []byte)

// RetainedHandler is a MessageHandler that is also told whether the message
// is a retained one the broker replayed on subscribing, rather than one
// published just now. A write request must never be replayed.
type RetainedHandler func(topic string, payload []byte, retained bool)

// Delivery is a message as an AckHandler gets it.
type Delivery struct {
	Topic    string
	Payload  []byte
	Retained bool // a retained message replayed on subscribing
	ack      func()
}

// Ack tells the broker the message is safe. From any goroutine, at any time;
// more than once does nothing. After the connection it came on has gone it
// does nothing either: the broker delivers the message again.
func (d Delivery) Ack() {
	if d.ack != nil {
		d.ack()
	}
}

// AckHandler handles a message and sees to its Ack. With Config.ManualAck off
// the message is acknowledged when the handler returns, whatever it does. It
// must not block: while it does the client reads nothing from the broker, the
// answers to its own keep-alive included.
type AckHandler func(Delivery)

// Client represents an MQTT client
type Client struct {
	config           Config
	client           mqtt.Client
	handlers         map[string]AckHandler // map of topic to handler
	handlersMu       sync.RWMutex
	subscribedTopics map[string]bool
	subscribeMu      sync.Mutex
	unhandled        atomic.Int64 // when "no handler" was last logged

	// Store-and-forward; all unused without a spool.
	spool     *Spool
	replay    sync.Once
	stop      chan struct{}
	stopOnce  sync.Once
	connected chan struct{} // a new connection: look at the spool now
	live      atomic.Int64  // messages published directly, for the replay's pace
	orderMu   sync.Mutex
	newer     map[string]struct{} // topics published directly while older messages wait
}

// NewClient creates a new MQTT client with the given configuration
func NewClient(config Config) *Client {
	opts := mqtt.NewClientOptions()
	scheme := config.Scheme
	if scheme == "" {
		scheme = "tcp"
	}
	opts.AddBroker(fmt.Sprintf("%s://%s:%d", scheme, config.Host, config.Port))
	if scheme == "ssl" {
		// Use the system CA bundle by default; callers can extend later if
		// they need a custom cafile or InsecureSkipVerify.
		opts.SetTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12})
	}
	opts.SetClientID(config.ClientID)

	// Set AutoReconnect - default to true if not specified
	autoReconnect := config.AutoReconnect
	if !autoReconnect {
		autoReconnect = true
	}
	opts.SetAutoReconnect(autoReconnect && !config.Manual)
	opts.SetMaxReconnectInterval(10 * time.Second)
	// AutoReconnect only re-establishes a PREVIOUSLY successful connection.
	// ConnectRetry covers the cold-boot race (broker not up yet): the client
	// keeps dialing in the background even when the first Connect() fails.
	opts.SetConnectRetry(!config.Manual)
	opts.SetConnectRetryInterval(5 * time.Second)

	// Set KeepAlive if specified
	if config.KeepAlive > 0 {
		opts.SetKeepAlive(config.KeepAlive)
	}

	// Always set CleanSession explicitly. Previously it was only set when true,
	// so a caller asking for a PERSISTENT session (false) silently got paho's
	// default of true — the broker then kept no subscription state and queued
	// nothing across a reconnect. That is invisible for stateless publishers but
	// loses data for a QoS-1 subscriber such as the historian.
	opts.SetCleanSession(config.CleanSession)
	opts.SetAutoAckDisabled(config.ManualAck)

	// Set authentication if provided
	if config.Username != "" {
		opts.SetUsername(config.Username)
	}
	if config.Password != "" {
		opts.SetPassword(config.Password)
	}

	// Set Last Will and Testament if provided
	if config.LWTTopic != "" {
		lwtPayload := config.LWTPayload
		if lwtPayload == "" {
			lwtPayload = "offline"
		}
		// Binary: a Sparkplug NDEATH is a protobuf payload.
		opts.SetBinaryWill(config.LWTTopic, []byte(lwtPayload), config.LWTQoS, config.LWTRetained)
	}

	c := &Client{
		config:           config,
		handlers:         make(map[string]AckHandler),
		subscribedTopics: make(map[string]bool),
		stop:             make(chan struct{}),
		connected:        make(chan struct{}, 1),
		newer:            make(map[string]struct{}),
	}

	// A spool that will not open must not stop the driver from starting: with
	// no buffer we are back to the old behavior, which is worse but works.
	// Halting acquisition because a file could not be created would treat a
	// partial loss of history as a plant failure.
	if config.SpoolPath != "" {
		sp, err := NewSpool(config.SpoolPath, config.SpoolMaxBytes)
		if err != nil {
			log.Printf("[MQTT] store-and-forward disabled, cannot open %s: %v",
				config.SpoolPath, err)
		} else {
			c.spool = sp
			if n, _, _ := sp.Stats(); n > 0 {
				log.Printf("[MQTT] store-and-forward: %d bytes waiting from a previous session", n)
			}
		}
	}

	// Set a single default message handler that dispatches to registered handlers
	opts.SetDefaultPublishHandler(c.handleIncomingMessage)

	opts.OnConnect = c.onConnect
	opts.SetConnectionLostHandler(c.onConnectionLost)

	client := mqtt.NewClient(opts)
	c.client = client

	return c
}

// handleIncomingMessage is the single default handler that dispatches to registered handlers
func (c *Client) handleIncomingMessage(client mqtt.Client, msg mqtt.Message) {
	topic := msg.Topic()
	payload := msg.Payload()

	// Counted here rather than in each subscriber, so it cannot drift as
	// subscriptions are added. The label is the first topic segment — data,
	// sys, spBv1.0 — which keeps cardinality at a handful of series instead of
	// one per tag.
	telemetry.MQTTMessagesReceived.WithLabelValues(topicPrefix(topic)).Inc()

	// One line per inbound message, payload included. Useful when tracing a
	// device; ruinous at plant rates, where it both costs CPU and evicts the
	// startup errors from the container's rotated logs. See internal/logging.
	logging.Debugf("[MQTT-INcoming] Received message on topic: %s, payload: %s", topic, string(payload))

	h := c.handlerFor(topic)
	if h == nil {
		// With ManualAck nobody else would, and the broker would keep it, and
		// its place among the messages in flight, for as long as the client
		// stays connected. This is a subscription left over in a persistent
		// session.
		msg.Ack()
		if last, now := c.unhandled.Load(), time.Now().Unix(); now-last >= 60 && c.unhandled.CompareAndSwap(last, now) {
			log.Printf("[MQTT] No handler found for topic: %s (logged at most once a minute)", topic)
		}
		return
	}
	h(Delivery{Topic: topic, Payload: payload, Retained: msg.Retained(), ack: msg.Ack})
}

// handlerFor finds a topic's handler: the exact subscription first, then a
// wildcard one.
func (c *Client) handlerFor(topic string) AckHandler {
	c.handlersMu.RLock()
	defer c.handlersMu.RUnlock()
	if h, ok := c.handlers[topic]; ok {
		return h
	}
	for registered, h := range c.handlers {
		if c.topicMatch(registered, topic) {
			return h
		}
	}
	return nil
}

// topicMatch checks if a subscribed topic matches a received topic
// Supports simple wildcards (+ for single level, # for multi-level)
func (c *Client) topicMatch(subscribedTopic, receivedTopic string) bool {
	if subscribedTopic == receivedTopic {
		return true
	}

	subParts := strings.Split(subscribedTopic, "/")
	recvParts := strings.Split(receivedTopic, "/")

	// Multi-level wildcard (#)
	if subParts[len(subParts)-1] == "#" {
		if len(subParts) > len(recvParts) {
			return false
		}
		// Check if all parts before # match
		for i := 0; i < len(subParts)-1; i++ {
			if subParts[i] != "+" && subParts[i] != recvParts[i] {
				return false
			}
		}
		return true
	}

	// Same length required for single-level wildcards (+)
	if len(subParts) != len(recvParts) {
		return false
	}

	for i := range subParts {
		if subParts[i] != "+" && subParts[i] != recvParts[i] {
			return false
		}
	}

	return true
}

// Connect establishes a connection to the MQTT broker
func (c *Client) Connect() error {
	token := c.client.Connect()
	if !token.WaitTimeout(opTimeout) {
		return fmt.Errorf("connect timeout after %s", opTimeout)
	}
	if token.Error() != nil {
		return token.Error()
	}
	log.Printf("[MQTT] Connected to broker at %s:%d as %s", c.config.Host, c.config.Port, c.config.ClientID)
	return nil
}

// Disconnect closes the connection to the MQTT broker
func (c *Client) Disconnect(timeout int) {
	c.stopOnce.Do(func() { close(c.stop) })
	c.client.Disconnect(uint(timeout))
	// Also cleared here: a deliberate shutdown never fires onConnectionLost, so
	// without this the gauge would stay at 1 in the final scrape and the last
	// thing Prometheus recorded about a stopped service would be "connected".
	telemetry.MQTTConnected.Set(0)
	log.Printf("[MQTT] Disconnected from broker")
}

// IsConnected returns whether the client is connected to the broker now.
// (paho's own IsConnected also answers true while it is still trying to
// connect, which made "connected" out of a broker that was not there.)
func (c *Client) IsConnected() bool {
	if c.client == nil {
		return false
	}
	return c.client.IsConnectionOpen()
}

// IsConnectionOpen returns whether there is a connection now. IsConnected is
// also true while a lost one is being made again.
func (c *Client) IsConnectionOpen() bool {
	return c.client != nil && c.client.IsConnectionOpen()
}

// SpoolPending is the store-and-forward backlog: the bytes waiting on disk
// for the broker (0 without a spool).
func (c *Client) SpoolPending() int64 {
	if c.spool == nil {
		return 0
	}
	n, _, _ := c.spool.Stats()
	return n
}

// Subscribe subscribes to a topic with a message handler
func (c *Client) Subscribe(topic string, handler MessageHandler) error {
	return c.SubscribeRetained(topic, func(t string, p []byte, _ bool) { handler(t, p) })
}

// SubscribeRetained subscribes to a topic with a handler that is told
// whether each message is a retained replay.
func (c *Client) SubscribeRetained(topic string, handler RetainedHandler) error {
	// Create a wrapper that calls our default handler
	// This ensures the default handler is properly registered with paho
	// Record the topic BEFORE waiting for the SUBACK: if the ack arrives
	// after the timeout the subscription is live on the broker, and it must
	// be in subscribedTopics so onConnect re-subscribes it after reconnects.
	c.Handle(topic, func(d Delivery) {
		handler(d.Topic, d.Payload, d.Retained)
		d.Ack()
	})

	token := c.client.Subscribe(topic, 1, func(client mqtt.Client, msg mqtt.Message) {
		c.handleIncomingMessage(client, msg)
	})
	if !token.WaitTimeout(opTimeout) {
		// Keep the registration: a late SUBACK means the subscription exists;
		// re-subscribing on the next reconnect is idempotent either way.
		return fmt.Errorf("subscribe timeout on topic %s", topic)
	}
	if token.Error() != nil {
		// Definitive rejection: undo the registration.
		c.subscribeMu.Lock()
		delete(c.subscribedTopics, topic)
		c.subscribeMu.Unlock()
		return token.Error()
	}

	log.Printf("[MQTT] Subscribed to topic: %s", topic)
	return nil
}

// Handle registers a topic and its handler; every connection subscribes to
// it. To be called before Connect: a broker that kept this client's session
// sends what it has queued as soon as the client is connected, before any
// subscription, and a message without a handler is a message lost.
func (c *Client) Handle(topic string, handler AckHandler) {
	c.handlersMu.Lock()
	c.handlers[topic] = handler
	c.handlersMu.Unlock()
	c.subscribeMu.Lock()
	c.subscribedTopics[topic] = true
	c.subscribeMu.Unlock()
}

// Unsubscribe unsubscribes from a topic
func (c *Client) Unsubscribe(topic string) error {
	c.handlersMu.Lock()
	delete(c.handlers, topic)
	c.handlersMu.Unlock()

	token := c.client.Unsubscribe(topic)
	if !token.WaitTimeout(opTimeout) {
		return fmt.Errorf("unsubscribe timeout on topic %s", topic)
	}
	if token.Error() != nil {
		return token.Error()
	}

	c.subscribeMu.Lock()
	delete(c.subscribedTopics, topic)
	c.subscribeMu.Unlock()

	log.Printf("[MQTT] Unsubscribed from topic: %s", topic)
	return nil
}

// Publish publishes a message to a topic
func (c *Client) Publish(topic string, payload interface{}) error {
	return c.PublishWithQoS(topic, payload, 0, false)
}

// PublishQuiet is PublishWithQoS without the log line: for a publisher that
// sends thousands of values a second (the calculated tags) and keeps its own
// counters.
func (c *Client) PublishQuiet(topic string, payload interface{}, qos byte, retained bool) error {
	return c.publish(topic, payload, qos, retained, false)
}

// PublishWithQoS publishes a message to a topic with specified QoS and retain flag.
//
// With store-and-forward on, a publish that fails — broker down, timeout,
// reconnect in progress — puts the message on disk instead of nowhere, and it
// goes out on reconnect. The function then returns nil: the message has been
// accepted for delivery, which is the truth, and the caller has nothing to do
// about it. Returning an error for something already handled would push every
// driver to write handling that duplicates this.
//
// With no spool the behavior is the old one, error included.
func (c *Client) PublishWithQoS(topic string, payload interface{}, qos byte, retained bool) error {
	return c.publish(topic, payload, qos, retained, true)
}

func (c *Client) publish(topic string, payload interface{}, qos byte, retained, logIt bool) error {
	err := c.publishNow(topic, payload, qos, retained)
	if err == nil {
		if logIt {
			log.Printf("[MQTT] Published to topic %s (QoS=%d, retained=%t): %v", topic, qos, retained, payload)
		}
		return nil
	}
	if c.spool == nil {
		return err
	}

	buf, convErr := payloadBytes(payload)
	if convErr != nil {
		// A payload we cannot serialize is one we cannot queue either: return
		// the original publish error, which is the useful one.
		return err
	}
	c.orderMu.Lock()
	delete(c.newer, topic) // this one is, and it waits
	c.orderMu.Unlock()
	if spErr := c.spool.Add(SpooledMessage{Topic: topic, QoS: qos, Retained: retained, Payload: string(buf)}); spErr != nil {
		log.Printf("[MQTT] store-and-forward: cannot queue %s: %v (original error: %v)", topic, spErr, err)
		return err
	}
	return nil
}

// publishNow is the real publish, with no safety net.
func (c *Client) publishNow(topic string, payload interface{}, qos byte, retained bool) error {
	// IsConnectionOpen, not IsConnected: with auto-reconnect paho reports
	// IsConnected while it is still reconnecting, and a publish then waits
	// the whole opTimeout before it reaches the spool — ten seconds per
	// message on a site cut off from the broker, the driver's loop held the
	// while and its backlog not reported.
	if c.client == nil || !c.client.IsConnectionOpen() {
		return fmt.Errorf("not connected to the broker")
	}
	var token mqtt.Token
	if c.spool == nil {
		token = c.client.Publish(topic, qos, retained, payload)
	} else {
		c.live.Add(1)
		c.orderMu.Lock()
		if !c.spool.Empty() {
			c.newer[topic] = struct{}{}
		} else if len(c.newer) > 0 {
			clear(c.newer)
		}
		token = c.client.Publish(topic, qos, retained, payload)
		c.orderMu.Unlock()
	}
	if !token.WaitTimeout(opTimeout) {
		return fmt.Errorf("publish timeout on topic %s", topic)
	}
	return token.Error()
}

// payloadBytes reduces to bytes the types the drivers actually pass.
func payloadBytes(payload interface{}) ([]byte, error) {
	switch v := payload.(type) {
	case []byte:
		return v, nil
	case string:
		return []byte(v), nil
	default:
		return json.Marshal(v)
	}
}

// Replay of the spool. The pace matters: everything goes through the queue the
// broker keeps for the historian, which has a limit, and past that limit the
// broker throws messages away that it has already acknowledged to the driver.
// After an hour without a broker every driver of the plant comes back at once
// with an hour of samples. At the pace of the live values the plant's load
// doubles until the backlog is gone, whatever its size.
const (
	replayTick     = 250 * time.Millisecond
	minReplayRate  = 200 // messages a second, for a driver that publishes little
	replayInterval = 5 * time.Second
)

// replayLoop resends what is in the spool whenever there is a connection. Not
// only when one is made: a publish can fail, and go to the disk, on a
// connection that lives on.
func (c *Client) replayLoop() {
	for {
		select {
		case <-c.stop:
			return
		case <-c.connected:
		case <-time.After(replayInterval):
		}
		if !c.spool.Empty() && c.client.IsConnectionOpen() {
			c.drainSpool()
		}
	}
}

func (c *Client) drainSpool() {
	pending, _, _ := c.spool.Stats()
	log.Printf("[MQTT] store-and-forward: resending %d buffered bytes", pending)
	var (
		sent int
		err  error
		live = c.live.Load()
		rate = float64(minReplayRate)
	)
	for more := true; more && err == nil; {
		began := time.Now()
		more, err = c.spool.drainWindow(int(rate*replayTick.Seconds()), func(msgs []SpooledMessage) (int, error) {
			n, sendErr := c.resend(msgs)
			sent += n
			return n, sendErr
		})
		select {
		case <-c.stop:
			return
		case <-time.After(replayTick - time.Since(began)):
		}
		// The live rate, smoothed over about two seconds.
		now := c.live.Load()
		rate += (float64(now-live)/time.Since(began).Seconds() - rate) / 8
		rate, live = max(rate, minReplayRate), now
	}
	remaining, dropped, corrupt := c.spool.Stats()
	if err != nil {
		log.Printf("[MQTT] store-and-forward: resent %d messages, then stopped (%v); %d bytes still waiting",
			sent, err, remaining)
		return
	}
	log.Printf("[MQTT] store-and-forward: resent %d messages, queue empty (dropped for a full queue: %d, unreadable lines: %d)",
		sent, dropped, corrupt)
}

// resend publishes messages together and returns how many, from the first,
// the broker has acknowledged.
func (c *Client) resend(msgs []SpooledMessage) (int, error) {
	if !c.client.IsConnectionOpen() {
		return 0, fmt.Errorf("not connected to the broker")
	}
	tokens := make([]mqtt.Token, len(msgs))
	for i, m := range msgs {
		// A retained message is the value a topic has NOW: an old one must
		// not take the place of one published since.
		c.orderMu.Lock()
		_, old := c.newer[m.Topic]
		tokens[i] = c.client.Publish(m.Topic, m.QoS, m.Retained && !old, []byte(m.Payload))
		c.orderMu.Unlock()
	}
	deadline := time.Now().Add(opTimeout)
	for i, t := range tokens {
		if !t.WaitTimeout(time.Until(deadline)) {
			return i, fmt.Errorf("publish timeout on topic %s", msgs[i].Topic)
		}
		if t.Error() != nil {
			return i, t.Error()
		}
	}
	return len(msgs), nil
}

// onConnect is called when the client connects to the broker
func (c *Client) onConnect(client mqtt.Client) {
	log.Println("[MQTT] Connection established")
	telemetry.MQTTConnected.Set(1)

	if c.spool != nil {
		c.replay.Do(func() { go c.replayLoop() })
		select {
		case c.connected <- struct{}{}:
		default:
		}
	}

	// Re-subscribe to all topics on reconnect
	c.subscribeMu.Lock()
	topics := make([]string, 0, len(c.subscribedTopics))
	for topic := range c.subscribedTopics {
		topics = append(topics, topic)
	}
	c.subscribeMu.Unlock()
	for pause := 5 * time.Second; len(topics) > 0; pause = min(2*pause, 5*time.Minute) {
		topics = c.resubscribe(client, topics)
		if len(topics) == 0 {
			return
		}
		// Connected and deaf is the worst of states: nothing arrives and
		// nothing says so. Until it works, or the next connection does it.
		select {
		case <-c.stop:
			return
		case <-time.After(pause):
		}
		if !client.IsConnectionOpen() {
			return
		}
	}
}

// resubscribe subscribes to topics and returns those that did not work.
func (c *Client) resubscribe(client mqtt.Client, topics []string) (failed []string) {
	for _, topic := range topics {
		// Use explicit handler instead of nil
		token := client.Subscribe(topic, 1, func(cl mqtt.Client, msg mqtt.Message) {
			c.handleIncomingMessage(cl, msg)
		})
		var err error
		if !token.WaitTimeout(opTimeout) {
			err = fmt.Errorf("timeout")
		} else if err = token.Error(); err == nil {
			err = refused(token, topic)
		}
		if err != nil {
			log.Printf("[MQTT] Failed to subscribe to %s: %v", topic, err)
			failed = append(failed, topic)
			continue
		}
		log.Printf("[MQTT] Subscribed to topic: %s", topic)
	}
	return failed
}

// refused: a broker that does not allow a subscription says so in its answer,
// which paho does not make an error of.
func refused(token mqtt.Token, topic string) error {
	if t, ok := token.(*mqtt.SubscribeToken); ok && t.Result()[topic] == 0x80 {
		return fmt.Errorf("refused by the broker (is the topic allowed for this user?)")
	}
	return nil
}

// onConnectionLost is called when the connection to the broker is lost
func (c *Client) onConnectionLost(client mqtt.Client, err error) {
	log.Printf("[MQTT] Connection lost: %v", err)
	telemetry.MQTTConnected.Set(0)
	if c.config.OnLost != nil {
		c.config.OnLost(err)
	}
}

// Message is one message of a PublishBatch.
type Message struct {
	Topic    string
	Payload  []byte
	QoS      byte
	Retained bool
}

// batchWindow is how many publishes of a batch may wait for their
// acknowledgement at once.
const batchWindow = 1000

// PublishBatch publishes messages without waiting for each one's
// acknowledgement before sending the next: up to batchWindow are in flight,
// the oldest is waited for when the window is full. With QoS 1 a publish
// that waits for its PUBACK before the next one goes out is bounded by the
// round trip, not by the broker: 100,000 retained metadata documents took
// tens of seconds that way.
//
// It returns how many were acknowledged, and the first error. No spool and
// no per-message log line: it is for bulk state (the namespace's metadata),
// which the next pass publishes again if it did not get through.
func (c *Client) PublishBatch(msgs []Message) (int, error) {
	if c.client == nil || !c.client.IsConnectionOpen() {
		return 0, fmt.Errorf("not connected to the broker")
	}
	var (
		ok       int
		firstErr error
		window   = make([]mqtt.Token, 0, batchWindow)
	)
	wait := func(t mqtt.Token) {
		if !t.WaitTimeout(opTimeout) {
			if firstErr == nil {
				firstErr = fmt.Errorf("publish timeout")
			}
			return
		}
		if err := t.Error(); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			return
		}
		ok++
	}
	for i := range msgs {
		m := &msgs[i]
		if len(window) == batchWindow {
			wait(window[0])
			window = window[1:]
		}
		window = append(window, c.client.Publish(m.Topic, m.QoS, m.Retained, m.Payload))
	}
	for _, t := range window {
		wait(t)
	}
	return ok, firstErr
}
