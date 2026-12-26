// driver-mbus reads the meters of a wired M-Bus (docs/modules/BUILDINGS.md):
// one gateway, one bus behind a level converter. What it shares with the other
// drivers is internal/fielddriver; the protocol is internal/mbus.
package main

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/mbus"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// A meter is not read more often than this, whatever the tags ask: one with a
// battery loses years of it, and the bus is slow. One that does not answer is
// asked again after as long, then after twice as long each time.
var (
	atMost   = 10 * time.Second
	maxPause = 5 * time.Minute
)

func main() { fielddriver.Main("mbus", newProtocol) }

func newProtocol(r *fielddriver.Runtime) fielddriver.Protocol {
	p := &protocol{r: r}
	if r.DB != nil {
		p.interrupted()
		r.Handle(discoverTopic(r.GatewayID), p.onDiscover)
	}
	return p
}

type protocol struct {
	r *fielddriver.Runtime
	// client is nil without a bus. The search for meters, which runs by
	// itself, takes it too.
	client atomic.Pointer[mbus.Client]
	zone   *time.Location
	refs   map[int]mbus.PointRef
	meters map[string]*meter

	scanning sync.Mutex // one search at a time
	saving   sync.Mutex // one write of the catalog at a time
}

// meter is what is known of a meter that has tags.
type meter struct {
	mbus.Meter
	telegram *mbus.Telegram // the last answer
	err      error          // why there is none
	silent   bool           // because it does not answer, or not clearly
	at       time.Time      // of the answer, or of the error
	next     time.Time      // not asked before
	pause    time.Duration
	saved    time.Time // when the catalog had it
	savedErr bool      // and whether as one that does not answer
}

// Configure takes the address of the bus and every tag's.
func (p *protocol) Configure(_ context.Context, cfg *fielddriver.Config) error {
	if cfg.ConnectionChanged || p.client.Load() == nil {
		p.Close()
		c, err := mbus.ParseGatewayConfig(cfg.Connection())
		if err != nil {
			return err
		}
		p.zone, p.meters = c.Zone, nil
		p.client.Store(mbus.NewClient(&c))
	}
	known := p.meters
	p.meters = map[string]*meter{}
	p.refs = make(map[int]mbus.PointRef, len(cfg.Tags))
	for i := range cfg.Tags {
		t := &cfg.Tags[i]
		ref, err := mbus.ParsePointRef(t.Code)
		if dt, ok := models.ParseDataType(t.DataType); err == nil && ok {
			err = ref.Check(dt)
		}
		if err != nil {
			cfg.Reject(t.ID, err)
			continue
		}
		p.refs[t.ID] = ref
		name := ref.String()
		if known[name] != nil {
			p.meters[name] = known[name]
		} else if p.meters[name] == nil {
			p.meters[name] = &meter{Meter: ref.Meter}
		}
	}
	return nil
}

// Close ends the connection.
func (p *protocol) Close() {
	if c := p.client.Swap(nil); c != nil {
		c.Close()
	}
}

// Scan reads the meters of a group of tags, one after the other.
func (p *protocol) Scan(ctx context.Context, g *fielddriver.Group) error {
	client := p.client.Load()
	err := p.scan(ctx, client, g)
	if err == nil {
		err = p.silence()
	}
	if err != nil {
		// It may be the converter that is no longer there. When it is back
		// every meter is read: what it said before is of before.
		client.Disconnect()
		for _, m := range p.meters {
			if !m.silent {
				m.next = time.Time{}
			}
		}
	}
	return err
}

func (p *protocol) scan(ctx context.Context, client *mbus.Client, g *fielddriver.Group) error {
	start := time.Now()
	if err := client.Connect(ctx); err != nil {
		return err
	}
	if p.silence() != nil {
		if awake, err := p.awake(ctx, client, start); !awake {
			return err
		}
	}
	for _, t := range g.Tags {
		ref := p.refs[t.ID]
		m := p.meters[ref.String()]
		if err := p.ask(ctx, client, m, start); err != nil {
			return err
		}
		p.report(t.ID, m, &ref)
	}
	return nil
}

// ask reads a meter, if it is time to. An error is of the bus, not of the
// meter.
func (p *protocol) ask(ctx context.Context, client *mbus.Client, m *meter, start time.Time) error {
	if start.Before(m.next) {
		return nil
	}
	t, err := client.Read(ctx, m.Meter)
	if errors.As(err, new(mbus.LinkError)) || ctx.Err() != nil {
		return err
	}
	m.at, m.err = time.Now(), err
	m.silent = errors.Is(err, mbus.ErrNoAnswer) || errors.Is(err, mbus.ErrGarbled)
	if m.silent {
		m.pause = min(max(2*m.pause, atMost), maxPause)
	} else {
		m.pause = 0
	}
	if err == nil {
		m.telegram = t
	}
	// The rhythm of the group is not exact to the millisecond.
	m.next = start.Add(max(m.pause, atMost) * 9 / 10)
	p.note(m)
	return nil
}

func (p *protocol) report(tag int, m *meter, ref *mbus.PointRef) {
	v := fielddriver.Reading{Tag: tag, At: m.at}
	switch {
	case m.silent:
		v.Err = fielddriver.CommFault(m.err)
	case m.err != nil:
		v.Err = m.err
	default:
		r := m.telegram.Read(ref, p.zone)
		v.Value, v.Quality, v.Reason, v.SourceUs = r.Value, r.Quality, r.Reason, r.SourceUs
		if r.Err != nil {
			v.Err = fielddriver.Fault{Reason: r.Reason, Err: r.Err}
		}
	}
	p.r.Report(v)
}

// silence is an error when no meter at all answers: then it is the bus, not
// them.
func (p *protocol) silence() error {
	var err error
	for _, m := range p.meters {
		if !m.silent {
			return nil
		}
		err = m.err
	}
	return err
}

// awake asks one meter of a bus on which none answered: the one asked the
// longest time ago. If it answers, the others are asked too, without waiting
// for their pauses to end.
func (p *protocol) awake(ctx context.Context, client *mbus.Client, start time.Time) (bool, error) {
	var first *meter
	for _, m := range p.meters {
		if first == nil || m.at.Before(first.at) {
			first = m
		}
	}
	first.next = time.Time{}
	if err := p.ask(ctx, client, first, start); err != nil || first.silent {
		return false, err
	}
	for _, m := range p.meters {
		if m != first {
			m.next, m.pause, m.silent = time.Time{}, 0, false
		}
	}
	return true, nil
}
