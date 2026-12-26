// driver-modbus reads and writes Modbus devices (docs/drivers/MODBUS.md): one
// gateway, one connection, with one device or a line of them behind it. What
// it shares with the other drivers is internal/fielddriver; the protocol is
// internal/modbus.
package main

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/modbus"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/otident"
)

func main() { fielddriver.Main("modbus", newProtocol) }

func newProtocol(r *fielddriver.Runtime) fielddriver.Protocol {
	p := &protocol{r: r}
	r.Handle(sunspecTopic(r.GatewayID), p.onDiscover)
	return p
}

type protocol struct {
	r *fielddriver.Runtime
	// client is nil without a connection. The discovery of SunSpec, which runs
	// by itself, takes it too.
	client atomic.Pointer[modbus.Client]
	cfg    modbus.Config
	items  map[int]*modbus.Item
}

// Configure takes the address of the line and every tag's.
func (p *protocol) Configure(_ context.Context, cfg *fielddriver.Config) error {
	if cfg.ConnectionChanged || p.client.Load() == nil {
		p.Close()
		c, err := modbus.ParseConfig(cfg.Connection())
		if err != nil {
			return err
		}
		p.cfg = c
		p.client.Store(modbus.NewClient(&c))
	}
	p.client.Load().Forget()
	p.items = make(map[int]*modbus.Item, len(cfg.Tags))
	for i := range cfg.Tags {
		t := &cfg.Tags[i]
		it, err := p.item(t, cfg.Gateway.ZeroBased)
		if err != nil {
			cfg.Reject(t.ID, err)
			continue
		}
		p.items[t.ID] = it
	}
	return nil
}

func (p *protocol) item(t *models.Tag, zeroBased bool) (*modbus.Item, error) {
	dt, ok := models.ParseDataType(t.DataType)
	if !ok {
		return nil, fielddriver.ConfigFault("unknown data type %q", t.DataType)
	}
	a, err := modbus.ParseAddress(t.Code, zeroBased)
	if err == nil {
		err = a.Check(dt)
	}
	it := &modbus.Item{Address: a, Type: dt, Order: t.ByteOrder}
	if err == nil {
		err = p.cfg.Check(it)
	}
	return it, err
}

// Close ends the connection.
func (p *protocol) Close() {
	if c := p.client.Swap(nil); c != nil {
		c.Close()
	}
}

// Scan reads a group of tags in as few requests as the devices allow.
func (p *protocol) Scan(ctx context.Context, g *fielddriver.Group) error {
	client := p.client.Load()
	if len(g.Tags) == 0 {
		return client.Ping(ctx)
	}
	plan, ok := g.Plan.(*modbus.Plan)
	if !ok {
		items := make([]modbus.Item, len(g.Tags))
		for i, t := range g.Tags {
			items[i] = *p.items[t.ID]
		}
		plan = client.NewPlan(items)
		g.Plan = plan
	}
	return client.Read(ctx, plan, func(i int, r modbus.Result) {
		p.r.Report(fielddriver.Reading{Tag: g.Tags[i].ID, Value: r.Value, Err: fault(r.Err)})
	})
}

// fault says whose fault an address without a value is.
func fault(err error) error {
	var none modbus.NoAnswerError
	var refusal modbus.Exception
	switch {
	case errors.As(err, &none):
		return fielddriver.CommFault(err)
	case errors.As(err, &refusal):
		switch refusal.Code {
		case 1, 2, 3:
			// The device refuses it until the address or its own program change.
			return fielddriver.Fault{Reason: models.ReasonConfig, Err: err}
		case 10, 11:
			return fielddriver.CommFault(err)
		}
	}
	return err
}

// Write writes a value and reads it back.
func (p *protocol) Write(ctx context.Context, w *fielddriver.Write) (fielddriver.Written, error) {
	client, it := p.client.Load(), p.items[w.Tag.ID]
	if err := client.Write(ctx, it, w.Value); err != nil {
		return fielddriver.Written{}, err
	}
	back, err := client.ReadItem(ctx, it)
	return fielddriver.Written{Read: back, ReadErr: err}, nil
}

// Identify reads the device identification (function 43, MEI 14) of the
// gateway's unit, on a connection of its own. Over a serial line it is not
// asked for: the line belongs to the readings.
func (p *protocol) Identify(ctx context.Context) ([]otident.Identity, error) {
	if p.client.Load() == nil {
		return nil, errors.New("the gateway is not configured")
	}
	if p.cfg.RTU {
		return nil, errors.New("a serial line is not asked for the identity of its devices")
	}
	id, err := otident.ModbusDeviceID(ctx, p.cfg.Addr(), p.cfg.Unit)
	if err != nil {
		return nil, err
	}
	id.Address = p.cfg.Addr()
	return []otident.Identity{*id}, nil
}
