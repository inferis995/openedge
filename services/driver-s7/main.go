// driver-s7 reads and writes Siemens S7 controllers (docs/drivers/S7.md): one
// gateway, one controller. What it shares with the other drivers is
// internal/fielddriver; the protocol is internal/s7.
package main

import (
	"context"
	"errors"

	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/otident"
	"github.com/ralph/industrial-edge-middleware/internal/s7"
)

func main() { fielddriver.Main("s7", newProtocol) }

func newProtocol(r *fielddriver.Runtime) fielddriver.Protocol { return &protocol{r: r} }

type protocol struct {
	r      *fielddriver.Runtime
	client *s7.Client
	host   string
	items  map[int]s7.Item
}

// Configure takes the controller's address and every tag's.
func (p *protocol) Configure(_ context.Context, cfg *fielddriver.Config) error {
	if cfg.ConnectionChanged || p.client == nil {
		p.Close()
		c, err := s7.ParseConfig(cfg.Connection())
		if err != nil {
			return err
		}
		p.client, p.host = s7.NewClient(c), c.Host
	}
	p.items = make(map[int]s7.Item, len(cfg.Tags))
	for i := range cfg.Tags {
		t := &cfg.Tags[i]
		it, err := item(t)
		if err != nil {
			cfg.Reject(t.ID, err)
			continue
		}
		p.items[t.ID] = it
	}
	return nil
}

func item(t *models.Tag) (s7.Item, error) {
	dt, ok := models.ParseDataType(t.DataType)
	if !ok {
		return s7.Item{}, fielddriver.ConfigFault("unknown data type %q", t.DataType)
	}
	a, err := s7.ParseAddress(t.Code)
	if err == nil {
		err = a.Check(dt)
	}
	return s7.Item{Address: a, Type: dt}, err
}

// Close ends the connection.
func (p *protocol) Close() {
	if p.client != nil {
		p.client.Close()
		p.client = nil
	}
}

// Scan reads a group of tags in as few requests as the controller allows.
func (p *protocol) Scan(ctx context.Context, g *fielddriver.Group) error {
	if err := p.client.Connect(ctx); err != nil {
		return err
	}
	plan, ok := g.Plan.(*s7.Plan)
	if !ok {
		items := make([]s7.Item, len(g.Tags))
		for i, t := range g.Tags {
			items[i] = p.items[t.ID]
		}
		plan = s7.NewPlan(items)
		g.Plan = plan
	}
	if len(g.Tags) == 0 {
		return p.client.Ping()
	}
	values, err := p.client.Read(plan)
	if err != nil {
		return err
	}
	for i, t := range g.Tags {
		p.r.Report(fielddriver.Reading{Tag: t.ID, Value: values[i].Value, Err: fault(values[i].Err)})
	}
	return nil
}

// fault says whose fault an address without a value is. What the controller
// refuses it goes on refusing, until the address or its own settings change;
// only a hardware fault passes.
func fault(err error) error {
	if err == nil || errors.Is(err, s7.ItemError{Code: 1}) {
		return err
	}
	return fielddriver.Fault{Reason: models.ReasonConfig, Err: err}
}

// Write writes a value and reads it back.
func (p *protocol) Write(ctx context.Context, w *fielddriver.Write) (fielddriver.Written, error) {
	if err := p.client.Connect(ctx); err != nil {
		return fielddriver.Written{}, err
	}
	it := p.items[w.Tag.ID]
	if err := p.client.Write(it, w.Value); err != nil {
		return fielddriver.Written{}, err
	}
	back, err := p.client.Read(s7.NewPlan([]s7.Item{it}))
	if err != nil {
		return fielddriver.Written{ReadErr: err}, nil
	}
	return fielddriver.Written{Read: back[0].Value, ReadErr: back[0].Err}, nil
}

// Identify reads the controller's system status lists 0x0011 and 0x001C.
func (p *protocol) Identify(context.Context) ([]otident.Identity, error) {
	client := p.client
	if client == nil {
		return nil, s7.ErrNotConnected
	}
	m, err := client.Identify()
	if err != nil {
		return nil, err
	}
	id := otident.Identity{Protocol: "s7comm", Address: p.host, Vendor: "Siemens", OrderNumber: m.OrderNumber, Firmware: m.Firmware,
		Hardware: m.Hardware, Serial: m.Serial, Name: m.StationName, Description: m.ModuleName, Location: m.Location,
		Model: m.ModuleType, Raw: map[string]string{"order_number": m.OrderNumber, "module_name": m.ModuleName, "module_type": m.ModuleType,
			"station": m.StationName, "plant": m.Plant, "copyright": m.Copyright}}
	if id.Model == "" {
		id.Model = m.ModuleName
	}
	return []otident.Identity{id}, nil
}
