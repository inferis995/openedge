// driver-opcua reads and writes OPC UA servers (docs/drivers/OPCUA.md): one
// gateway, one server. What it shares with the other drivers is
// internal/fielddriver; the protocol is internal/opcua.
//
// The server is asked to say when a value changes: one subscription for each
// rate. What it does not take that way is read at that rate, all together.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/opcua"
	"github.com/ralph/industrial-edge-middleware/internal/otident"
)

// retryEvery is how often a refusal is put to the test again: a node that does
// not exist, a server without subscriptions. The tests do not wait as long.
var retryEvery = time.Minute

const (
	// patience is how long a scan waits for a connection. The attempt goes on
	// by itself: a new configuration must not wait until it gives up.
	patience = 2 * time.Second
	// pause is between two attempts, when the server takes the connection and
	// drops it at once.
	pause = time.Second
)

func main() { fielddriver.Main("opcua", newProtocol) }

func newProtocol(r *fielddriver.Runtime) fielddriver.Protocol { return &protocol{r: r} }

type protocol struct {
	r         *fielddriver.Runtime
	conn      opcua.Config
	addresses map[int]opcua.Address

	mu     sync.Mutex
	cfg    *fielddriver.Config
	client *opcua.Client
	dial   *dial
	dialed time.Time
	last   map[int]opcua.Value // what the server said last of each tag
	live   map[int]bool        // the tags whose changes the server sends
}

// dial is an attempt to connect.
type dial struct {
	cancel context.CancelFunc
	done   chan struct{}
	client *opcua.Client
	err    error
}

// plan is how a group of tags is read, in one session and one configuration.
type plan struct {
	cfg    *fielddriver.Config
	client *opcua.Client
	points []opcua.Point // of the group's tags, in their order
	retry  time.Time
	polled string // what was last logged of the tags not in the subscription

	sub *opcua.Subscription // under the lock of the protocol
}

// Configure takes the server's address and every tag's. The connection stays
// when it is the same; the subscriptions are made again.
func (p *protocol) Configure(ctx context.Context, cfg *fielddriver.Config) error {
	if cfg.ConnectionChanged {
		p.Close()
		conn, err := opcua.ParseConfig(cfg.Connection())
		if err != nil {
			return err
		}
		conn.SessionName = "OpenEdge, " + cfg.Gateway.Name
		p.conn = conn
	}
	p.addresses = make(map[int]opcua.Address, len(cfg.Tags))
	for i := range cfg.Tags {
		t := &cfg.Tags[i]
		a, err := opcua.ParseAddress(t.Code)
		if err != nil {
			cfg.Reject(t.ID, err)
			continue
		}
		p.addresses[t.ID] = a
	}
	p.mu.Lock()
	p.cfg, p.last, p.live = cfg, map[int]opcua.Value{}, map[int]bool{}
	client := p.client
	p.mu.Unlock()
	if client != nil {
		client.Unsubscribe(ctx)
	}
	return nil
}

// Close ends the session, or the attempt to open one.
func (p *protocol) Close() {
	p.mu.Lock()
	client, d := p.client, p.dial
	p.client, p.dial, p.dialed = nil, nil, time.Time{}
	p.mu.Unlock()
	if d != nil {
		d.cancel()
		go func() {
			if <-d.done; d.client != nil {
				d.client.Close()
			}
		}()
	}
	if client != nil {
		client.Close()
	}
}

// connect gives the session, and opens it when there is none.
func (p *protocol) connect(ctx context.Context) (*opcua.Client, error) {
	p.mu.Lock()
	if p.client != nil && p.client.Err() == nil {
		defer p.mu.Unlock()
		return p.client, nil
	}
	if p.dial == nil {
		p.dial = p.open(time.Until(p.dialed.Add(pause)))
		p.dialed = time.Now()
	}
	d := p.dial
	p.mu.Unlock()
	select {
	case <-d.done:
	case <-time.After(patience):
		return nil, fmt.Errorf("%s does not answer", p.conn.Endpoint)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.dial = nil
	if d.err != nil {
		return nil, d.err
	}
	p.client, p.last, p.live = d.client, map[int]opcua.Value{}, map[int]bool{}
	go p.watch(d.client)
	return d.client, nil
}

func (p *protocol) open(wait time.Duration) *dial {
	conn := p.conn
	ctx, cancel := context.WithCancel(context.Background())
	d := &dial{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(d.done)
		defer cancel()
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			d.err = ctx.Err()
			return
		}
		if p.r.DB == nil { // on a test bench
			d.client, d.err = opcua.Connect(ctx, &conn)
		} else {
			d.client, d.err = opcua.Open(ctx, p.r.DB, p.r.GatewayID, &conn)
		}
	}()
	return d
}

// watch makes every tag bad as soon as the session is lost, and has them read
// again without waiting for their turn: it may be an hour away.
func (p *protocol) watch(c *opcua.Client) {
	<-c.Lost()
	if errors.Is(c.Err(), opcua.ErrClosed) {
		return
	}
	p.mu.Lock()
	if p.client == c {
		p.client = nil
		p.r.SetConnected(false, c.Err())
	}
	p.mu.Unlock()
	p.r.Reload()
}

// Scan repeats what the server said last of the tags in the subscription, and
// reads the others.
func (p *protocol) Scan(ctx context.Context, g *fielddriver.Group) error {
	c, err := p.connect(ctx)
	if err != nil {
		return err
	}
	if len(g.Tags) == 0 {
		return c.Ping(ctx)
	}
	pl, _ := g.Plan.(*plan)
	if pl == nil || pl.client != c {
		pl = &plan{cfg: p.cfg, client: c, points: make([]opcua.Point, len(g.Tags))}
		g.Plan = pl
	}
	again := !time.Now().Before(pl.retry)
	maxAge := g.Every / 2
	if again {
		pl.retry, maxAge = time.Now().Add(retryEvery), 0
	}
	ask := p.repeat(g, again)
	if len(ask) == 0 {
		return c.Err()
	}
	points := make([]opcua.Point, len(ask))
	if again {
		addresses := make([]opcua.Address, len(ask))
		for k, i := range ask {
			addresses[k] = p.addresses[g.Tags[i].ID]
		}
		if points, err = c.Resolve(ctx, addresses); err != nil {
			return err
		}
	}
	for k, i := range ask {
		if again {
			pl.points[i] = points[k]
		}
		points[k] = pl.points[i]
	}
	values, err := c.Read(ctx, points, maxAge)
	if err != nil {
		return err
	}
	var good []int
	for k, i := range ask {
		p.take(pl, g.Tags[i].ID, values[k])
		if !values[k].Refused {
			good = append(good, i)
		}
	}
	if again && !p.conn.Poll && len(good) > 0 {
		p.subscribe(ctx, g, pl, good)
	}
	return c.Err()
}

// repeat reports again what the server said last of the tags it watches, and
// gives the others, by their position: those to read.
func (p *protocol) repeat(g *fielddriver.Group, again bool) (ask []int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, t := range g.Tags {
		if v := p.last[t.ID]; p.live[t.ID] {
			p.report(t.ID, v)
		} else if again || !v.Refused {
			ask = append(ask, i)
		}
	}
	return ask
}

// subscribe has the server watch tags of a group. Those it does not take go on
// being read.
func (p *protocol) subscribe(ctx context.Context, g *fielddriver.Group, pl *plan, tags []int) {
	p.mu.Lock()
	sub := pl.sub
	p.mu.Unlock()
	explain := func(n int, err error) {
		if what := fmt.Sprintf("%d of %d tags are read every %s, the server does not watch them: %v", n, len(g.Tags), g.Every, err); what != pl.polled {
			pl.polled = what
			log.Print(what)
		}
	}
	if sub == nil {
		var err error
		sub, err = pl.client.Subscribe(ctx, g.Every, func(tag int, v opcua.Value) { p.take(pl, tag, v) },
			func(cause error) { p.unwatch(g, pl, cause) })
		if err != nil {
			explain(len(tags), err)
			return
		}
		p.mu.Lock()
		pl.sub = sub
		p.mu.Unlock()
	}
	ids, points := make([]int, len(tags)), make([]opcua.Point, len(tags))
	for k, i := range tags {
		ids[k], points[k] = g.Tags[i].ID, pl.points[i]
	}
	refused, err := sub.Monitor(ctx, ids, points)
	if err != nil {
		explain(len(tags), err)
		return
	}
	n := 0
	p.mu.Lock()
	for k, id := range ids {
		switch {
		case refused[k] != nil:
			n, err = n+1, refused[k]
		case pl.sub == sub && !p.last[id].Refused:
			p.live[id] = true
		}
	}
	p.mu.Unlock()
	if n > 0 {
		explain(n, err)
	}
}

// unwatch goes back to reading a group whose subscription has ended.
func (p *protocol) unwatch(g *fielddriver.Group, pl *plan, cause error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pl.sub = nil
	if p.cfg != pl.cfg || p.client != pl.client {
		return
	}
	for _, t := range g.Tags {
		delete(p.live, t.ID)
	}
	log.Printf("a subscription is over, its %d tags are read every %s: %v", len(g.Tags), g.Every, cause)
}

// take has what the server says of a tag, unless it was asked by a session or
// for a configuration that is gone. The runtime's own configuration is looked
// at too: it changes before Configure is called, and a value of the address a
// tag had must not become the tag's.
func (p *protocol) take(pl *plan, tag int, v opcua.Value) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.client != pl.client || pl.client.Err() != nil || p.r.Config() != pl.cfg {
		return
	}
	p.last[tag] = v
	if v.Refused {
		delete(p.live, tag)
	}
	p.report(tag, v)
}

func (p *protocol) report(tag int, v opcua.Value) {
	r := fielddriver.Reading{Tag: tag, Value: v.Value, Quality: v.Quality, Reason: v.Reason, SourceUs: v.SourceUs}
	if v.Err != nil {
		r.Err = fielddriver.Fault{Reason: v.Reason, Err: v.Err}
	}
	p.r.Report(r)
}

func (p *protocol) session() (*opcua.Client, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.client == nil || p.client.Err() != nil {
		return nil, errors.New("the server is not connected")
	}
	return p.client, nil
}

// Write writes a value in the type the node has, and reads it back.
func (p *protocol) Write(ctx context.Context, w *fielddriver.Write) (fielddriver.Written, error) {
	c, err := p.session()
	if err != nil {
		return fielddriver.Written{}, err
	}
	points, err := c.Resolve(ctx, []opcua.Address{p.addresses[w.Tag.ID]})
	if err != nil {
		return fielddriver.Written{}, err
	}
	back, err := c.Write(ctx, points[0], w.Value)
	if err != nil {
		return fielddriver.Written{}, err
	}
	p.mu.Lock()
	if back.Err == nil && p.client == c {
		p.last[w.Tag.ID] = back // the next scan repeats it, and not what was there before
	}
	p.mu.Unlock()
	return fielddriver.Written{Read: back.Value, ReadErr: back.Err}, nil
}

// Identify reads the server's BuildInfo.
func (p *protocol) Identify(ctx context.Context) ([]otident.Identity, error) {
	c, err := p.session()
	if err != nil {
		return nil, err
	}
	info, err := c.BuildInfo(ctx)
	if err != nil {
		return nil, err
	}
	if len(info) == 0 {
		return nil, errors.New("the server does not say what it is")
	}
	return []otident.Identity{{Protocol: "opcua", Address: p.conn.Endpoint, Vendor: info["ManufacturerName"], Model: info["ProductName"],
		Firmware: info["SoftwareVersion"], Raw: info}}, nil
}
