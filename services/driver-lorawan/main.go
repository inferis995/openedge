// driver-lorawan reads the sensors of an application of a LoRaWAN network
// server (docs/drivers/LORAWAN.md). What it shares with the other drivers is
// internal/fielddriver; what the network servers say is internal/lorawan.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/lorawan"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

func main() { fielddriver.Main("lorawan", newProtocol) }

func newProtocol(r *fielddriver.Runtime) fielddriver.Protocol {
	p := &protocol{r: r, devices: map[string]*device{}}
	r.Handle(lorawan.DownlinkTopic(r.GatewayID), p.downlink)
	return p
}

type protocol struct {
	r *fielddriver.Runtime

	linkMu sync.Mutex
	link   *link

	mu      sync.Mutex
	points  map[int]*point
	devices map[string]*device
}

// point is a tag.
type point struct {
	id      int
	address string
	dt      models.DataType
	// port is the FPort of the uplink that gave the last value, -1 before the
	// first.
	port int
}

// device is what is remembered of a device.
type device struct {
	frames []frame
	// The last uplink and the last device status: a tag added now has a value
	// at once, not when the device speaks again.
	last [2]*lorawan.Event
}

// frame is an uplink that was taken.
type frame struct {
	session string
	counter uint32
	at      time.Time
}

// Configure takes the network server's address and the tags.
func (p *protocol) Configure(_ context.Context, cfg *fielddriver.Config) error {
	open := p.current() == nil || cfg.ConnectionChanged
	var server *lorawan.Config
	if open {
		p.Close()
		var err error
		if server, err = lorawan.ParseConfig(cfg.Connection()); err != nil {
			return err
		}
	}
	p.take(cfg)
	if open {
		// After the tags: a broker that kept the session delivers at once.
		p.open(server, cfg)
	}
	return nil
}

// take replaces the tags.
func (p *protocol) take(cfg *fielddriver.Config) {
	p.mu.Lock()
	defer p.mu.Unlock()
	old := p.points
	p.points = make(map[int]*point, len(cfg.Tags))
	for i := range cfg.Tags {
		t := &cfg.Tags[i]
		dt, _ := models.ParseDataType(t.DataType) // the runtime has refused an unknown one
		address := strings.TrimSpace(t.Code)
		if err := lorawan.CheckAddress(address, dt); err != nil {
			cfg.Reject(t.ID, err)
			continue
		}
		if q := old[t.ID]; q != nil && q.address == address && q.dt == dt {
			p.points[t.ID] = q
			continue
		}
		q := &point{id: t.ID, address: address, dt: dt, port: -1}
		p.points[t.ID] = q
		for _, d := range p.devices {
			for _, e := range d.last {
				if e != nil {
					p.deliver(q, e)
				}
			}
		}
	}
}

// receive takes a message of the network server.
func (p *protocol) receive(server *lorawan.Config, topic string, payload []byte, seen chan<- sighting) {
	e, err := server.Parse(topic, payload)
	if err != nil {
		log.Print(err)
		return
	}
	if e == nil {
		return
	}
	if e.Problem != "" {
		log.Printf("device %q: %s", first(e.Device, e.EUI), e.Problem)
	}
	if e.At.IsZero() {
		e.At = time.Now()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	key := first(e.EUI, e.Device)
	d := p.devices[key]
	if d == nil {
		d = &device{}
		p.devices[key] = d
	}
	switch {
	case e.Uplink != nil:
		if d.repeated(e) {
			return
		}
		d.last[0] = e
	case e.Radio != nil:
		d.last[1] = e
	}
	for _, q := range p.points {
		p.deliver(q, e)
	}
	if e.Radio != nil {
		select {
		case seen <- sighting{e, payload}:
		default: // the database is slow; the next uplink says the same
		}
	}
}

// remembered is how many uplinks of a device are recognized when they come
// again: as many as a broker sends without waiting for their acknowledgement.
const remembered = 20

// repeated says whether an uplink was already taken. The broker delivers again
// what was not acknowledged when the connection dropped, and a device repeats
// a frame nobody confirmed. A device that restarts counts from zero again: the
// same number much later is another uplink.
func (d *device) repeated(e *lorawan.Event) bool {
	if e.Uplink.Simulated {
		return false // the console always says zero
	}
	f := frame{e.Uplink.Session, e.Uplink.Counter, e.At}
	for _, x := range d.frames {
		if x.session == f.session && x.counter == f.counter && f.at.Sub(x.at).Abs() < 2*time.Minute {
			return true
		}
	}
	if len(d.frames) == remembered {
		d.frames = d.frames[1:]
	}
	d.frames = append(d.frames, f)
	return false
}

// deliver gives a tag what an event says of it, if it is about its device.
func (p *protocol) deliver(q *point, e *lorawan.Event) {
	field, ok := e.Field(q.address)
	if !ok {
		return
	}
	v := fielddriver.Reading{Tag: q.id, Event: true, At: e.At, SourceUs: e.At.UnixMicro()}
	value, found := e.Value(field)
	switch u := e.Uplink; {
	case found:
		switch x := value.(type) {
		case nil:
			v.Err = errors.New("the network server's codec gives null")
		case error:
			v.Err = x
		case map[string]interface{}, []interface{}:
			v.Err = fielddriver.ConfigFault("%s is a group of values: write one, as %s", field, example(field, e.Fields()))
		default:
			v.Value = x
		}
		if u != nil {
			q.port = u.Port
			if u.Simulated && v.Err == nil {
				v.Quality, v.Reason = models.QualityUncertain, models.ReasonSimulated
			}
		}
		p.r.Report(v)
	case u != nil && strings.HasPrefix(field, "@"):
		p.r.Heard(q.id)
	case u != nil && u.Decoded == nil && u.Size > 0 && (q.port == u.Port || q.port < 0):
		v.Err = errors.New("the network server did not decode the uplink: look at the device's codec there")
		p.r.Report(v)
	case u != nil && q.port < 0:
		v.Err = fielddriver.Fault{Reason: models.ReasonNoData, Err: fmt.Errorf("the uplink on port %d has no field %s: it has %s",
			u.Port, field, names(e.Fields()))}
		p.r.Report(v)
	case e.Alive:
		// A field that comes only now and then, a device that joins the
		// network or acknowledges.
		p.r.Heard(q.id)
	}
}

// names lists fields for a person.
func names(fields map[string]interface{}) string {
	out := make([]string, 0, len(fields))
	for f := range fields {
		if !strings.HasPrefix(f, "@") {
			out = append(out, f)
		}
	}
	slices.Sort(out)
	if len(out) == 0 {
		return "none"
	}
	return strings.Join(out, ", ")
}

// example is one of the fields inside a group.
func example(group string, fields map[string]interface{}) string {
	best := ""
	for f := range fields {
		if strings.HasPrefix(f, group) && (best == "" || f < best) {
			best = f
		}
	}
	return best
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// downlink sends a device a message that core-api asks for.
func (p *protocol) downlink(_ string, payload []byte) {
	var d lorawan.Downlink
	if err := json.Unmarshal(payload, &d); err != nil {
		log.Printf("a downlink that cannot be read was refused: %v", err)
		return
	}
	l := p.current()
	if l == nil {
		log.Printf("a downlink for %q was refused: the gateway is switched off or not configured", d.Device)
		return
	}
	l.send(&d)
}
