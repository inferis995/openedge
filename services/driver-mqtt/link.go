package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/url"
	"slices"
	"sync"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/connconfig"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/mqttsource"
)

const (
	// answerIn is how long the broker can take to answer anything.
	answerIn = 10 * time.Second
	// keepAlive is how often a connection that says nothing is tried: a cable
	// that was cut is noticed within keepAlive and answerIn.
	keepAlive  = 30 * time.Second
	firstPause = time.Second
	maxPause   = 15 * time.Second
	// atOnce is how many topics are asked for in one request.
	atOnce = 100
	// settled is how long after a connection the messages the broker kept
	// have started to arrive, if there are any.
	settled = time.Second

	refused = 0x80 // a SUBACK's answer to a topic that is not allowed
)

// link is the connection to the source broker, made again when it is lost.
//
// The session is persistent, and the messages are acknowledged when they have
// been read: those sent while the driver restarts, or while the platform's
// broker is slow, stay on the source broker and are not lost.
type link struct {
	r      *fielddriver.Runtime
	cfg    *mqttsource.Config
	handle func(*message)
	refuse func(topic string)

	queue   *queue
	changed chan struct{} // the topics to read are others
	ctx     context.Context
	stop    context.CancelFunc
	running sync.WaitGroup

	mu         sync.Mutex
	wanted     map[string]bool
	subscribed map[string]bool // the topics asked for on this connection
	number     int             // of the connection, from 1
	resumed    bool            // the broker had kept the session
	client     paho.Client     // nil: not connected
	down       chan struct{}   // closed when client is no longer connected
	logged     time.Time       // when the messages dropped were last logged
}

func newLink(r *fielddriver.Runtime, cfg *mqttsource.Config, handle func(*message), refuse func(topic string)) *link {
	l := &link{r: r, cfg: cfg, handle: handle, refuse: refuse, queue: newQueue(), changed: make(chan struct{}, 1), subscribed: map[string]bool{}}
	l.ctx, l.stop = context.WithCancel(context.Background())
	return l
}

func (l *link) start() {
	l.running.Go(func() { l.read(l.ctx) })
	l.running.Go(func() { l.keep(l.ctx) })
}

// close leaves the broker, which keeps the session. Nothing is reported after.
func (l *link) close() {
	l.stop()
	l.running.Wait()
}

// read hands the messages over one at a time.
func (l *link) read(ctx context.Context) {
	for m := l.queue.next(ctx); m != nil; m = l.queue.next(ctx) {
		switch {
		case m.do != nil:
			m.do()
		case !m.dropped:
			bg.Guard("mqtt message", func() { l.handle(m) })
		}
		if m.ack != nil {
			m.ack() // does nothing if the connection is gone: the broker sends it again
		}
	}
}

// inTurn does something after the messages received before it have been read:
// one of a connection that is gone must not make good what its loss made bad.
func (l *link) inTurn(fn func()) { l.queue.put(&message{do: fn}) }

// keep holds a connection to the broker.
func (l *link) keep(ctx context.Context) {
	pause, once := firstPause, false
	for {
		up, err := l.connection(ctx, once)
		if ctx.Err() != nil {
			return
		}
		if once = once || up; up {
			pause = firstPause
		}
		err = fmt.Errorf("broker %s: %w", l.cfg.Addr, connconfig.Explain(err))
		l.inTurn(func() { l.r.SetConnected(false, err) })
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		pause = min(pause*2, maxPause)
	}
}

// connection makes one and holds it until it is lost; again: it is not the
// first of this link. up says that it worked for a while.
func (l *link) connection(ctx context.Context, again bool) (up bool, err error) {
	down := make(chan struct{})
	var lost error
	client := paho.NewClient(l.options(ctx).SetConnectionLostHandler(func(_ paho.Client, err error) {
		lost = err
		close(down)
	}))
	defer client.Disconnect(250)
	l.mu.Lock()
	l.number++
	l.mu.Unlock()
	token := client.Connect().(*paho.ConnectToken)
	if err := wait(ctx, down, token); err != nil {
		return false, err
	}
	l.mu.Lock()
	// Everything is asked for again even if the broker has the session: one
	// that lost its power may have an old copy of it.
	l.subscribed, l.resumed = map[string]bool{}, token.SessionPresent()
	l.client, l.down = client, down
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		l.client = nil
		l.mu.Unlock()
	}()
	if err := l.subscribe(ctx, client, down); err != nil {
		return false, err
	}
	l.inTurn(func() { l.r.SetConnected(true, nil) })
	var resume <-chan time.Time
	if again && token.SessionPresent() {
		resume = time.After(settled)
	}
	for {
		select {
		case <-ctx.Done():
			return true, ctx.Err()
		case <-down:
			return true, lost
		case <-resume:
			l.inTurn(l.r.Resume)
		case <-l.changed:
			if err := l.subscribe(ctx, client, down); err != nil {
				return true, err
			}
		}
	}
}

func (l *link) options(ctx context.Context) *paho.ClientOptions {
	dial := func(*url.URL, paho.ClientOptions) (net.Conn, error) {
		d := &net.Dialer{Timeout: answerIn}
		if l.cfg.TLS != nil {
			return (&tls.Dialer{NetDialer: d, Config: l.cfg.TLS}).DialContext(ctx, "tcp", l.cfg.Addr)
		}
		return d.DialContext(ctx, "tcp", l.cfg.Addr)
	}
	return paho.NewClientOptions().
		AddBroker("tcp://" + l.cfg.Addr).SetCustomOpenConnectionFn(dial).
		SetProtocolVersion(4). // MQTT 3.1.1
		SetClientID(l.cfg.ClientID).SetUsername(l.cfg.Username).SetPassword(l.cfg.Password).
		SetCleanSession(false).SetAutoAckDisabled(true).
		SetConnectTimeout(answerIn).SetWriteTimeout(answerIn).SetKeepAlive(keepAlive).SetPingTimeout(answerIn).
		SetAutoReconnect(false).
		// Not a handler for each topic: the client looks for it in a list, one
		// after the other.
		SetDefaultPublishHandler(func(_ paho.Client, m paho.Message) { l.receive(ctx, m) })
}

func (l *link) receive(ctx context.Context, m paho.Message) {
	if ctx.Err() != nil {
		return // not acknowledged: the broker keeps it
	}
	msg := &message{topic: m.Topic(), payload: m.Payload(), retained: m.Retained()}
	if m.Qos() > 0 {
		msg.ack = m.Ack
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	msg.connection, msg.resumed = l.number, l.resumed
	if l.queue.put(msg) > 0 && time.Since(l.logged) > time.Minute {
		l.logged = time.Now()
		log.Printf("the messages arrive faster than they are read: %d dropped since the start, the last on %s", l.queue.lost(), msg.topic)
	}
}

// want says which topics to read. Those in again are asked for even if they are
// read already: the broker repeats the message it keeps, for a tag that is new.
func (l *link) want(topics map[string]*topic, again []string) {
	l.mu.Lock()
	l.wanted = make(map[string]bool, len(topics))
	for t := range topics {
		l.wanted[t] = true
	}
	for _, t := range again {
		delete(l.subscribed, t)
	}
	l.mu.Unlock()
	l.touch()
}

// unwanted is a topic nobody reads that the broker still sends: a session
// remembers what was asked for before the last restart.
func (l *link) unwanted(topic string) {
	l.mu.Lock()
	l.subscribed[topic] = true
	l.mu.Unlock()
	l.touch()
}

func (l *link) touch() {
	select {
	case l.changed <- struct{}{}:
	default:
	}
}

// subscribe asks for the wanted topics that were not asked for yet, and lets
// go of the others.
func (l *link) subscribe(ctx context.Context, client paho.Client, down <-chan struct{}) error {
	var more, less []string
	l.mu.Lock()
	for t := range l.wanted {
		if !l.subscribed[t] {
			l.subscribed[t] = true
			more = append(more, t)
		}
	}
	for t := range l.subscribed {
		if !l.wanted[t] {
			delete(l.subscribed, t)
			less = append(less, t)
		}
	}
	l.mu.Unlock()
	for topics := range slices.Chunk(less, atOnce) {
		if err := wait(ctx, down, client.Unsubscribe(topics...)); err != nil {
			return err
		}
	}
	for topics := range slices.Chunk(more, atOnce) {
		filters := make(map[string]byte, len(topics))
		for _, t := range topics {
			filters[t] = 1
		}
		token := client.SubscribeMultiple(filters, nil).(*paho.SubscribeToken)
		if err := wait(ctx, down, token); err != nil {
			return fmt.Errorf("asking for %d topics: %w", len(topics), err)
		}
		for t, answer := range token.Result() {
			if answer == refused {
				l.inTurn(func() { l.refuse(t) })
			}
		}
	}
	return nil
}

// publish sends a message and waits for the broker to have it.
func (l *link) publish(ctx context.Context, topic, payload string, retained bool) error {
	l.mu.Lock()
	client, down := l.client, l.down
	l.mu.Unlock()
	if client == nil {
		return errors.New("the source broker is not connected: nothing was sent")
	}
	if err := wait(ctx, down, client.Publish(topic, 1, retained, payload)); err != nil {
		return fmt.Errorf("sent, but the source broker did not confirm it: %w", err)
	}
	return nil
}

func wait(ctx context.Context, down <-chan struct{}, t paho.Token) error {
	select {
	case <-t.Done():
		return t.Error()
	case <-ctx.Done():
		return ctx.Err()
	case <-down:
		return errors.New("the connection was lost")
	case <-time.After(answerIn):
		return fmt.Errorf("no answer in %s", answerIn)
	}
}
