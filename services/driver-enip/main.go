// driver-enip reads and writes Rockwell controllers by tag name, and any CIP
// device by attribute, over EtherNet/IP (docs/drivers/DRIVERS.md): one gateway,
// one controller. What it shares with the other drivers is
// internal/fielddriver; the protocol is internal/enip.
package main

import (
	"context"
	"errors"
	"strconv"
	"sync/atomic"

	"github.com/ralph/industrial-edge-middleware/internal/enip"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/otident"
)

func main() { fielddriver.Main("enip", newProtocol) }

func newProtocol(r *fielddriver.Runtime) fielddriver.Protocol {
	p := &protocol{r: r}
	r.Handle(discoverTopic(r.GatewayID), p.onDiscover)
	return p
}

type protocol struct {
	r *fielddriver.Runtime
	// cfg is nil without a controller. The upload of the tag list, which runs by
	// itself, reads it too.
	cfg       atomic.Pointer[enip.GatewayConfig]
	client    *enip.Client
	items     map[int]enip.Item
	uploading atomic.Bool
}

// Configure takes the controller's address and every tag's.
func (p *protocol) Configure(_ context.Context, cfg *fielddriver.Config) error {
	if cfg.ConnectionChanged || p.client == nil {
		p.Close()
		c, err := enip.ParseGatewayConfig(cfg.Connection())
		if err != nil {
			return err
		}
		p.cfg.Store(&c)
		p.client = enip.NewClient(&c)
	}
	p.items = make(map[int]enip.Item, len(cfg.Tags))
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

func item(t *models.Tag) (enip.Item, error) {
	dt, ok := models.ParseDataType(t.DataType)
	if !ok {
		return enip.Item{}, fielddriver.ConfigFault("unknown data type %q", t.DataType)
	}
	ref, err := enip.ParsePointRef(t.Code)
	if err == nil {
		err = ref.Check(dt)
	}
	return enip.Item{Ref: ref, Type: dt}, err
}

// Close ends the connection.
func (p *protocol) Close() {
	p.cfg.Store(nil)
	if p.client != nil {
		p.client.Close()
		p.client = nil
	}
}

// Scan reads a group of tags in as few messages as the connection allows.
func (p *protocol) Scan(ctx context.Context, g *fielddriver.Group) error {
	if len(g.Tags) == 0 {
		if _, err := p.client.ReadIdentity(ctx); enip.Lost(err) {
			return err
		}
		return nil // it refuses, so it is there
	}
	items := make([]enip.Item, len(g.Tags))
	for i, t := range g.Tags {
		items[i] = p.items[t.ID]
	}
	values, err := p.client.Read(ctx, items)
	if err != nil {
		return err
	}
	for i, t := range g.Tags {
		p.r.Report(fielddriver.Reading{Tag: t.ID, Value: values[i].Value, Err: fault(values[i].Err)})
	}
	return nil
}

// fault says whose fault a tag without a value is.
func fault(err error) error {
	if enip.Permanent(err) {
		return fielddriver.Fault{Reason: models.ReasonConfig, Err: err}
	}
	return err
}

// Write writes a value in the type the controller has, and reads it back.
func (p *protocol) Write(ctx context.Context, w *fielddriver.Write) (fielddriver.Written, error) {
	switch {
	case !p.cfg.Load().WritesEnabled:
		return fielddriver.Written{}, errors.New("the writes are off for this gateway (writes_enabled)")
	case w.Release:
		return fielddriver.Written{}, errors.New("EtherNet/IP has no priorities to release: write the value wanted")
	}
	it := p.items[w.Tag.ID]
	if err := p.client.Write(ctx, &it, w.Value); err != nil {
		return fielddriver.Written{}, err
	}
	back, err := p.client.Read(ctx, []enip.Item{it})
	if err != nil {
		return fielddriver.Written{ReadErr: err}, nil //nolint:nilerr // it was written, and could not be read back
	}
	return fielddriver.Written{Read: back[0].Value, ReadErr: back[0].Err}, nil
}

// Identify reads the identity object of the controller.
func (p *protocol) Identify(ctx context.Context) ([]otident.Identity, error) {
	if p.client == nil {
		return nil, errors.New("the gateway is not configured")
	}
	id, err := p.client.ReadIdentity(ctx)
	if err != nil {
		return nil, err
	}
	return []otident.Identity{{Protocol: "enip", Address: p.cfg.Load().Address(), Vendor: id.VendorName, Model: id.ProductName,
		Firmware: id.Revision, Serial: id.Serial, Raw: map[string]string{"vendor_id": strconv.Itoa(int(id.Vendor)),
			"product_name": id.ProductName, "revision": id.Revision, "serial": id.Serial}}}, nil
}
