// driver-knx reads and writes a KNX building bus (docs/modules/BUILDINGS.md)
// through a KNX IP interface or the KNX IP routers: one gateway, one bus. What
// it shares with the other drivers is internal/fielddriver; the protocol is
// internal/knx.
//
// The bus is not scanned: a device sends a value when it changes, and a group
// address is worth the last one sent to it. addresses.go keeps them, and asks
// for the values that nobody has sent yet.
package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/knx"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

func main() { fielddriver.Main("knx", newProtocol) }

func newProtocol(r *fielddriver.Runtime) fielddriver.Protocol {
	return &protocol{r: r, monitor: newMonitor(r.DB, r.GatewayID), addresses: addresses{
		heard: map[knx.GroupAddress]knx.Payload{}, lost: map[knx.GroupAddress]knx.Payload{}, wake: make(chan struct{}, 1)}}
}

const (
	// firstPause and maxPause bound the wait before the bus is tried again.
	firstPause = time.Second
	maxPause   = 30 * time.Second
	// answerWait is how long a device can take to answer a read, and
	// statusWait how long an actuator to report by itself what it did.
	answerWait = 3 * time.Second
	statusWait = time.Second
)

type protocol struct {
	r       *fielddriver.Runtime
	cfg     knx.GatewayConfig
	monitor *monitor
	stop    context.CancelFunc // of the connection, nil when there is none
	running sync.WaitGroup

	// mu is never held while waiting for the bus.
	mu sync.Mutex
	addresses
	client *knx.Client // nil while the bus is not reached
	// status has what is sent to the address watched, while a command waits
	// for its effect.
	status  chan knx.Payload
	watched knx.GroupAddress
}

// Configure takes the way to the bus and the tags' addresses.
func (p *protocol) Configure(_ context.Context, cfg *fielddriver.Config) error {
	if cfg.ConnectionChanged || p.stop == nil {
		p.Close()
		c, err := knx.ParseGatewayConfig(cfg.Connection())
		if err != nil {
			return err
		}
		p.cfg = c
	}
	p.take(cfg)
	if p.stop == nil {
		p.start()
	}
	return nil
}

func (p *protocol) start() {
	ctx, cancel := context.WithCancel(context.Background())
	p.stop = cancel
	cfg := p.cfg
	p.running.Go(func() {
		for ctx.Err() == nil && bg.Guard("the KNX bus", func() { p.run(ctx, &cfg) }) {
			time.Sleep(firstPause)
		}
	})
	if cfg.Monitor {
		p.running.Go(func() { p.monitor.run(ctx) })
	}
}

// Close leaves the bus. What was heard stays, as something that was true: the
// same bus may be reached again another way.
func (p *protocol) Close() {
	if p.stop == nil {
		return
	}
	p.stop()
	p.running.Wait()
	p.stop = nil
}

// run stays on the bus until ctx ends.
func (p *protocol) run(ctx context.Context, cfg *knx.GatewayConfig) {
	for pause := firstPause; ; pause = min(pause*2, maxPause) {
		reached, err := p.speak(ctx, cfg)
		if ctx.Err() != nil {
			return
		}
		p.r.SetConnected(false, err)
		if reached {
			pause = firstPause
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

// speak is one connection, from its beginning to its end.
func (p *protocol) speak(ctx context.Context, cfg *knx.GatewayConfig) (reached bool, err error) {
	// Whatever way it ends: a telegram can be heard before Dial gives up.
	defer p.disconnected()
	client, err := knx.Dial(ctx, &cfg.Config, func(t *knx.Telegram) {
		bg.Guard("a KNX telegram", func() { p.hear(t, cfg.Monitor) })
	})
	if err != nil {
		return false, err
	}
	defer client.Close()
	p.connected(client)
	p.r.SetConnected(true, nil)
	p.ask(ctx, client)
	return true, client.Err()
}

// hear takes a telegram another device sent.
func (p *protocol) hear(t *knx.Telegram, monitored bool) {
	if monitored {
		p.monitor.seen(t)
	}
	if t.APCI == knx.APCIRead {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.status != nil && t.Dst == p.watched {
		select {
		case p.status <- t.Payload:
		default:
		}
	}
	p.value(t.Dst, t.Payload)
}

// Write sends a value to the tag's command address, and waits for its status
// address to say it: by itself, as an actuator does, or asked.
func (p *protocol) Write(ctx context.Context, w *fielddriver.Write) (fielddriver.Written, error) {
	var no fielddriver.Written
	if !p.cfg.WritesEnabled {
		return no, errors.New("commands are off for this gateway (writes_enabled)")
	}
	if w.Release {
		return no, errors.New("a KNX address has no priority to release: write the value it must have")
	}
	p.mu.Lock()
	client, ref := p.client, p.points[w.Tag.ID].ref
	status := make(chan knx.Payload, 16)
	p.status, p.watched = status, ref.Status
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		p.status = nil
		p.mu.Unlock()
	}()
	if client == nil {
		return no, errors.New("the KNX bus is not reached")
	}
	payload, err := ref.DPT.Encode(w.Value)
	if err != nil {
		return no, err
	}
	// What the type can carry of the value: 21.53 °C travels as 21.52.
	if w.Value, err = ref.DPT.Decode(payload); err != nil {
		return no, err
	}
	if err := client.Send(ctx, &knx.Telegram{Dst: ref.Write, APCI: knx.APCIWrite, Payload: payload}); err != nil {
		return no, err
	}
	// It is the value of the address for whoever listens to it. The interface
	// does not repeat to a client its own telegrams.
	p.mu.Lock()
	p.value(ref.Write, payload)
	p.mu.Unlock()
	return p.confirm(ctx, client, ref, w.Value, status), nil
}

// confirm waits for the status address to say what was commanded.
func (p *protocol) confirm(ctx context.Context, client *knx.Client, ref knx.PointRef, want interface{}, status <-chan knx.Payload) fielddriver.Written {
	message, wait := fmt.Sprintf("written to %s and read back", ref.Write), time.Duration(0)
	if ref.Status != ref.Write {
		message, wait = fmt.Sprintf("written to %s and confirmed by %s", ref.Write, ref.Status), statusWait
	}
	ask, end := time.After(wait), time.After(wait+answerWait)
	var said interface{}
	var failed error
	for {
		select {
		case v := <-status:
			if said, failed = ref.DPT.Decode(v); failed == nil && said == want {
				return fielddriver.Written{Read: said, Message: message}
			}
			continue
		case <-ask:
			if err := client.Send(ctx, &knx.Telegram{Dst: ref.Status, APCI: knx.APCIRead}); err == nil {
				continue
			}
		case <-end:
		case <-client.Done():
		case <-ctx.Done():
		}
		break
	}
	switch {
	case failed != nil:
		return fielddriver.Written{ReadErr: failed}
	case said == nil:
		return fielddriver.Written{Message: fmt.Sprintf("written to %s; no device answers a read of %s", ref.Write, ref.Status)}
	case ref.DPT.Main == 5 && ref.Status != ref.Write:
		// A blind or a dimmer takes its time, and reports on the way.
		return fielddriver.Written{Later: true, Message: fmt.Sprintf("written to %s; %s still says %v", ref.Write, ref.Status, said)}
	}
	return fielddriver.Written{Read: said}
}

// fault says whose fault a value that is not one is.
func fault(err error) error {
	switch {
	case errors.Is(err, knx.ErrNoValue):
		return fielddriver.Fault{Reason: models.ReasonSensor, Err: err}
	case errors.Is(err, knx.ErrOtherType):
		return fielddriver.Fault{Reason: models.ReasonConfig, Err: err}
	}
	return err
}
