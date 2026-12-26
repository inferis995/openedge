// driver-wmbus receives the wireless M-Bus meters around a radio receiver
// (docs/drivers/DRIVERS.md): one gateway, one receiver. What it shares with the
// other drivers is internal/fielddriver; the protocol is internal/wmbus.
package main

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/mbus"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/wmbus"
)

func main() { fielddriver.Main("wmbus", newProtocol) }

func newProtocol(r *fielddriver.Runtime) fielddriver.Protocol {
	return &protocol{r: r, keys: map[string]key{}, meters: map[string]*meter{}}
}

type protocol struct {
	r *fielddriver.Runtime
	// cancel and done are of the reception, nil when there is none.
	cancel context.CancelFunc
	done   chan struct{}

	mu     sync.Mutex // of what follows
	cfg    wmbus.Config
	keys   map[string]key
	points map[string][]point // by meter
	meters map[string]*meter  // heard
	full   bool               // max_meters was reached

	saving sync.Mutex // one write of the catalog at a time
}

// key is a meter's, or why it cannot be used.
type key struct {
	value string
	err   error
}

type point struct {
	tag int
	ref mbus.PointRef
	dt  models.DataType
}

// Configure takes the receiver's address, the meters' keys and every tag's
// address.
func (p *protocol) Configure(ctx context.Context, cfg *fielddriver.Config) error {
	c, err := wmbus.ParseGatewayConfig(cfg.Connection())
	if err != nil {
		p.Close()
		return err
	}
	points := map[string][]point{}
	for i := range cfg.Tags {
		t := &cfg.Tags[i]
		ref, err := wmbus.ParsePointRef(t.Code)
		dt, ok := models.ParseDataType(t.DataType)
		if err == nil && ok {
			err = ref.Check(dt)
		}
		if err != nil {
			cfg.Reject(t.ID, err)
			continue
		}
		points[ref.Secondary] = append(points[ref.Secondary], point{t.ID, ref, dt})
	}
	keys, err := p.loadKeys(ctx)
	if err != nil {
		log.Printf("the meters' keys were not read, the previous ones stay: %v", err)
		time.AfterFunc(5*time.Second, p.r.Reload)
	}
	if cfg.ConnectionChanged {
		p.Close()
	}
	p.mu.Lock()
	if cfg.ConnectionChanged {
		p.meters, p.full = map[string]*meter{}, false
	}
	for id, m := range p.meters {
		if err == nil && p.keys[id] != keys[id] {
			m.order, m.read, m.had, m.last = wmbus.Order{}, false, nil, nil
		}
	}
	if err == nil {
		p.keys = keys
	}
	known := map[point]bool{}
	for _, of := range p.points {
		for _, pt := range of {
			known[pt] = true
		}
	}
	p.cfg, p.points = c, points
	// What the meter said last: the next telegram may be hours away.
	for id, of := range points {
		for _, pt := range of {
			if m := p.meters[id]; m != nil && m.last != nil && !known[pt] {
				p.report(m, pt)
			}
		}
	}
	p.mu.Unlock()
	if p.cancel == nil {
		p.receive(c)
	}
	return nil
}

func (p *protocol) receive(cfg wmbus.Config) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	p.cancel, p.done = cancel, done
	go func() {
		defer close(done)
		wmbus.Listen(ctx, &cfg, func(err error) { p.r.SetConnected(err == nil, err) }, p.telegram)
	}()
}

// Close ends the reception.
func (p *protocol) Close() {
	if p.cancel != nil {
		p.cancel()
		<-p.done
		p.cancel = nil
	}
}

// loadKeys reads the meters' keys, which the platform stores encrypted.
func (p *protocol) loadKeys(ctx context.Context) (map[string]key, error) {
	keys := map[string]key{}
	if p.r.DB == nil {
		return keys, nil
	}
	rows, err := p.r.DB.QueryContext(ctx, `SELECT meter_id, key_enc FROM wmbus_keys WHERE gateway_id = $1`, p.r.GatewayID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, stored string
		if err := rows.Scan(&id, &stored); err != nil {
			return nil, err
		}
		var k key
		text, err := crypto.OpenWith(crypto.DriverKey(p.r.GatewayID), stored)
		if err == nil {
			var b []byte
			b, err = wmbus.ParseKey(text)
			k.value = string(b)
		}
		if err != nil {
			k = key{err: errKeyLost}
			log.Printf("the key of the meter %s: %v", id, err)
		}
		keys[id] = k
	}
	return keys, rows.Err()
}

var errNotYet = errors.New("the meter sends, and its telegrams have not had this record yet")

var errKeyLost = errors.New("the key stored for the meter cannot be read (is ENCRYPTION_KEY the one it was stored with?): enter it again")

func (p *protocol) key(id string) []byte {
	if k := p.keys[id].value; k != "" {
		return []byte(k)
	}
	return nil
}

// meter is what is known of a meter that was heard.
type meter struct {
	order wmbus.Order
	read  bool                  // a telegram of it was read, with the key of now
	had   map[int]mbus.PointRef // the tags it had the record of
	row   row                   // for the catalog
	// The last telegram, when it was heard, and why it could not be read.
	last  *wmbus.Telegram
	at    time.Time
	fault error
}

// telegram takes a telegram: the values of its meter's tags, and the
// catalog of the meters.
func (p *protocol) telegram(f wmbus.Frame) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	t, err := wmbus.Decode(f.Data, p.key)
	if t == nil {
		return
	}
	id := t.Header.ID
	points := p.points[id]
	if lost := p.keys[id].err; lost != nil && errors.Is(err, wmbus.ErrNoKey) {
		err = lost
	}
	m := p.meters[id]
	if m == nil {
		if m = p.admit(id, len(points) > 0); m == nil {
			return
		}
	}
	noKey := errors.Is(err, wmbus.ErrNoKey) || errors.Is(err, wmbus.ErrDecrypt) || errors.Is(err, errKeyLost)
	switch {
	case err == nil && m.order.Next(t, now):
		m.read, m.last, m.at, m.fault = true, t, now, nil
	case err == nil, m.read && !noKey:
		// A repetition; or a telegram in a format that is not read, of a meter
		// that sends others that are.
		for _, pt := range points {
			p.r.Heard(pt.tag)
		}
		return
	default:
		m.last, m.at, m.fault = t, now, err
		if noKey {
			m.fault = fielddriver.Fault{Reason: models.ReasonConfig, Err: err}
		}
	}
	for _, pt := range points {
		p.report(m, pt)
	}
	m.row.take(t, f.RSSI, err, now)
	p.save()
}

// report gives a tag its record of the meter's last telegram. A meter can send
// different telegrams in turn, each with some of its records: the one without
// says that the meter is alive.
func (p *protocol) report(m *meter, pt point) {
	v := fielddriver.Reading{Tag: pt.tag, At: m.at, Event: time.Since(m.at) > time.Second, Err: m.fault}
	if m.fault != nil {
		p.r.Report(v)
		return
	}
	r := m.last.Read(&pt.ref, p.cfg.Zone)
	v.Value, v.Quality, v.Reason, v.SourceUs = r.Value, r.Quality, r.Reason, r.SourceUs
	had, ok := m.had[pt.tag]
	switch {
	case !errors.Is(r.Err, mbus.ErrNoRecord):
		if m.had == nil {
			m.had = map[int]mbus.PointRef{}
		}
		m.had[pt.tag] = pt.ref
		if r.Err != nil {
			v.Err = fielddriver.Fault{Reason: r.Reason, Err: r.Err}
		}
	case ok && had == pt.ref:
		p.r.Heard(pt.tag)
		return
	default:
		v.Err = fielddriver.Fault{Reason: models.ReasonNoData, Err: errNotYet}
	}
	p.r.Report(v)
}
