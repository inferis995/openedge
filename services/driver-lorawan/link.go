package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"sync"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/connconfig"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/lorawan"
)

const (
	// answer is how long the network server's broker has for each thing asked.
	answer    = 10 * time.Second
	keepAlive = 30 * time.Second
	// A broker that is not there is tried again after a second, then less and
	// less often.
	firstPause = time.Second
	maxPause   = 30 * time.Second
	// settled is how long after a connection the uplinks the broker kept have
	// arrived. The values they do not change are resumed after them, or one of
	// before would seem the newest.
	settled = 2 * time.Second
)

// shortDrop: The Things Stack does not keep a session. An uplink lost in a drop
// this short is like one lost on the radio, which nobody is told of either: the
// values stay, and stale_after_s sees to those of a device that is gone. The
// tests change it.
var shortDrop = time.Minute

// link is the connection to the network server's broker, which is not the
// platform's (internal/mqtt). Its session is persistent: a broker that keeps
// it holds the uplinks that come while the driver is away.
type link struct {
	r       *fielddriver.Runtime
	server  *lorawan.Config
	id      string
	receive func(topic string, payload []byte)
	stop    context.CancelFunc
	running sync.WaitGroup

	mu     sync.Mutex
	client paho.Client // nil while there is no connection
}

// open connects, and stays connected until Close.
func (p *protocol) open(server *lorawan.Config, cfg *fielddriver.Config) {
	ctx, stop := context.WithCancel(context.Background())
	seen := make(chan sighting, 256)
	l := &link{r: p.r, server: server, id: clientID(server, cfg), stop: stop,
		receive: func(topic string, payload []byte) { p.receive(server, topic, payload, seen) }}
	l.running.Go(func() { l.run(ctx) })
	l.running.Go(func() { p.keepList(ctx, seen) })
	p.linkMu.Lock()
	p.link = l
	p.linkMu.Unlock()
}

func (p *protocol) current() *link {
	p.linkMu.Lock()
	defer p.linkMu.Unlock()
	return p.link
}

// Close ends the connection and forgets what came with it. The session stays on
// the broker.
func (p *protocol) Close() {
	p.linkMu.Lock()
	l := p.link
	p.link = nil
	p.linkMu.Unlock()
	if l != nil {
		l.stop()
		l.running.Wait()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.points, p.devices = nil, map[string]*device{}
}

// clientID names the session. It is the same at every start, or the broker
// would not know whose the messages it kept are; and different between two
// installations that read the same application, which would throw each other
// out.
func clientID(server *lorawan.Config, cfg *fielddriver.Config) string {
	h := fnv.New32a()
	_, _ = fmt.Fprintf(h, "%s/%s/%s/%s/%s", cfg.OrgName, cfg.Site, cfg.Area, cfg.Gateway.Name, server.Application)
	return fmt.Sprintf("openedge-lorawan-%d-%08x", cfg.Gateway.ID, h.Sum32())
}

func (l *link) run(ctx context.Context) {
	var dropped time.Time
	for pause := firstPause; ; pause = min(max(pause*2, firstPause), maxPause) {
		lost := make(chan error, 1)
		client, kept, err := l.connect(ctx, lost)
		if err == nil {
			since := time.Now()
			err = l.stay(ctx, client, lost, kept || since.Sub(dropped) < shortDrop)
			if dropped = time.Now(); dropped.Sub(since) > maxPause {
				pause = 0 // it was not one that keeps falling
			}
		}
		if ctx.Err() == nil {
			l.r.SetConnected(false, fmt.Errorf("the network server at %s: %w", l.server.URL(), connconfig.Explain(err)))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

// stay holds a connection until it is lost, and says why it was. resume: the
// values are still what they were before it.
func (l *link) stay(ctx context.Context, client paho.Client, lost <-chan error, resume bool) error {
	l.use(client)
	defer client.Disconnect(250)
	defer l.use(nil)
	l.r.SetConnected(true, nil)
	var settle <-chan time.Time
	if resume {
		settle = time.After(settled)
	}
	for {
		select {
		case <-settle:
			l.r.Resume()
		case err := <-lost:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (l *link) use(c paho.Client) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.client = c
}

// connect opens a connection and says whether the broker had kept the session.
func (l *link) connect(ctx context.Context, lost chan<- error) (client paho.Client, kept bool, err error) {
	o := paho.NewClientOptions().AddBroker(l.server.URL()).SetClientID(l.id).SetCleanSession(false).SetProtocolVersion(4).
		SetUsername(l.server.Username).SetPassword(l.server.Password).SetTLSConfig(l.server.TLS).
		SetConnectTimeout(answer).SetWriteTimeout(answer).SetKeepAlive(keepAlive).SetPingTimeout(answer).
		// The connections are made here: paho would keep to itself why one
		// fails, and whether the session was kept.
		SetAutoReconnect(false).SetConnectRetry(false).
		SetConnectionLostHandler(func(_ paho.Client, err error) { lost <- err }).
		SetDefaultPublishHandler(func(_ paho.Client, m paho.Message) {
			bg.Guard("lorawan uplink", func() { l.receive(m.Topic(), m.Payload()) })
		})
	client = paho.NewClient(o)
	connected := client.Connect()
	if err = wait(ctx, connected); err != nil {
		client.Disconnect(0)
		return nil, false, err
	}
	filters := map[string]byte{}
	for _, t := range l.server.Topics() {
		filters[t] = 1
	}
	subscribed := client.SubscribeMultiple(filters, nil)
	err = wait(ctx, subscribed)
	if s, ok := subscribed.(*paho.SubscribeToken); ok && err == nil {
		for topic, qos := range s.Result() {
			if qos > 2 {
				err = fmt.Errorf("it refuses %s: look at the application's ID and at the rights of the login", topic)
			}
		}
	}
	if err != nil {
		client.Disconnect(250)
		return nil, false, err
	}
	c, ok := connected.(*paho.ConnectToken)
	return client, ok && c.SessionPresent(), nil
}

func wait(ctx context.Context, t paho.Token) error {
	select {
	case <-t.Done():
		return t.Error()
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(2 * answer):
		return errors.New("it does not answer")
	}
}

// send puts a downlink in the network server's queue. It does not wait.
func (l *link) send(d *lorawan.Downlink) {
	topic, message, err := l.server.Downlink(d)
	if err != nil {
		log.Printf("a downlink for %q was refused: %v", d.Device, err)
		return
	}
	l.mu.Lock()
	client := l.client
	l.mu.Unlock()
	if client == nil {
		log.Printf("a downlink for %q was not sent: the network server is not connected", d.Device)
		return
	}
	t := client.Publish(topic, 1, false, message)
	go func() {
		if err := wait(context.Background(), t); err != nil {
			log.Printf("the downlink for %q may not have arrived at the network server: %v", d.Device, err)
			return
		}
		log.Printf("the network server has the downlink for %q, port %d", d.Device, d.Port)
	}()
}

// sighting is an event for the list of the devices seen, with its message.
type sighting struct {
	*lorawan.Event
	message []byte
}

// keepList writes the devices seen in the database, where the web interface
// finds them to make tags of their fields.
func (p *protocol) keepList(ctx context.Context, seen <-chan sighting) {
	for {
		select {
		case <-ctx.Done():
			return
		case s := <-seen:
			if p.r.DB == nil {
				continue
			}
			if err := p.list(ctx, &s); err != nil && ctx.Err() == nil {
				log.Printf("device %q was not added to the list: %v", s.Device, err)
			}
		}
	}
}

func (p *protocol) list(ctx context.Context, s *sighting) error {
	ctx, cancel := context.WithTimeout(ctx, answer)
	defer cancel()
	fields, err := json.Marshal(s.Fields())
	if err != nil {
		return err
	}
	var message, port interface{}
	uplinks := 0
	if s.Uplink != nil {
		message, port, uplinks = s.message, s.Uplink.Port, 1
	}
	// The fields add up: a device sends some on one port and some on another.
	_, err = p.r.DB.ExecContext(ctx, `
		INSERT INTO lorawan_devices AS d (gateway_id, device_id, dev_eui, last_seen, last_rssi, last_snr, last_f_port,
			available_fields, raw_payload, uplink_count)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (gateway_id, device_id) DO UPDATE SET
			dev_eui          = EXCLUDED.dev_eui,
			last_seen        = GREATEST(d.last_seen, EXCLUDED.last_seen),
			last_rssi        = COALESCE(EXCLUDED.last_rssi, d.last_rssi),
			last_snr         = COALESCE(EXCLUDED.last_snr, d.last_snr),
			last_f_port      = COALESCE(EXCLUDED.last_f_port, d.last_f_port),
			available_fields = d.available_fields || EXCLUDED.available_fields,
			raw_payload      = COALESCE(EXCLUDED.raw_payload, d.raw_payload),
			uplink_count     = d.uplink_count + EXCLUDED.uplink_count`,
		p.r.GatewayID, first(s.Device, s.EUI), s.EUI, s.At, s.Radio["rssi"], s.Radio["snr"], port, fields, message, uplinks)
	return err
}
