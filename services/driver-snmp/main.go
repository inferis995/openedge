// driver-snmp reads and writes the objects of an SNMP agent (a UPS, a PDU, a
// switch, a panel), and makes alarms of the traps it sends
// (docs/drivers/DRIVERS.md): one gateway, one agent. What it shares with the
// other drivers is internal/fielddriver; the protocol is internal/snmp.
package main

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"sync/atomic"

	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/otident"
	"github.com/ralph/industrial-edge-middleware/internal/snmp"
)

func main() { fielddriver.Main("snmp", newProtocol) }

func newProtocol(r *fielddriver.Runtime) fielddriver.Protocol {
	p := &protocol{r: r, traps: &traps{r: r}}
	r.Handle(discoverTopic(r.GatewayID), p.onDiscover)
	return p
}

type protocol struct {
	r *fielddriver.Runtime
	// cfg is nil without an agent. The walk, which runs by itself, reads it too.
	cfg     atomic.Pointer[snmp.GatewayConfig]
	client  *snmp.Client
	points  map[int]point
	traps   *traps
	walking atomic.Bool
}

type point struct {
	ref snmp.PointRef
	dt  models.DataType
}

// Configure takes the agent's address and every tag's.
func (p *protocol) Configure(_ context.Context, cfg *fielddriver.Config) error {
	if cfg.ConnectionChanged || p.client == nil {
		p.Close()
		c, err := snmp.ParseGatewayConfig(cfg.Connection())
		if err != nil {
			return err
		}
		p.cfg.Store(&c)
		p.client = snmp.NewClient(&c)
		p.traps.start(&c)
	}
	p.traps.forget()
	p.points = make(map[int]point, len(cfg.Tags))
	for i := range cfg.Tags {
		t := &cfg.Tags[i]
		pt, err := p.point(t)
		if err != nil {
			cfg.Reject(t.ID, err)
			continue
		}
		p.points[t.ID] = pt
	}
	return nil
}

func (p *protocol) point(t *models.Tag) (point, error) {
	dt, ok := models.ParseDataType(t.DataType)
	if !ok {
		return point{}, fielddriver.ConfigFault("unknown data type %q", t.DataType)
	}
	ref, err := snmp.ParsePointRef(t.Code)
	if err == nil {
		err = ref.Check(dt)
	}
	if err == nil && ref.Trap != "" {
		err = p.traps.check(ref.Trap)
	}
	return point{ref, dt}, err
}

// Close ends the connection, and the reception of the traps.
func (p *protocol) Close() {
	p.cfg.Store(nil)
	p.traps.stop()
	if p.client != nil {
		p.client.Close()
		p.client = nil
	}
}

const sysUpTime = "1.3.6.1.2.1.1.3.0"

// Scan reads a group of tags in as few requests as the agent allows.
func (p *protocol) Scan(ctx context.Context, g *fielddriver.Group) error {
	if g.Plan == nil {
		var refs []snmp.PointRef
		for _, t := range g.Tags {
			if ref := p.points[t.ID].ref; ref.OID != "" {
				refs = append(refs, ref)
			}
		}
		if len(g.Tags) == 0 { // is it there?
			refs = []snmp.PointRef{{OID: "." + sysUpTime}}
		}
		g.Plan = p.client.Plan(refs)
	}
	answers, err := p.client.Read(ctx, g.Plan.(*snmp.Plan))
	if err != nil {
		return err
	}
	var alarms []int
	for _, t := range g.Tags {
		pt := p.points[t.ID]
		if pt.ref.Trap != "" {
			alarms = append(alarms, t.ID)
			continue
		}
		v, err := answers.Value(pt.ref, pt.dt)
		p.r.Report(fielddriver.Reading{Tag: t.ID, Value: v, Err: fault(err)})
	}
	p.traps.report(ctx, alarms)
	return nil
}

// fault says whose fault a tag without a value is.
func fault(err error) error {
	switch {
	case errors.Is(err, snmp.ErrNoSuchObject):
		return fielddriver.Fault{Reason: models.ReasonConfig, Err: err}
	case errors.Is(err, snmp.ErrSensorFailed), errors.Is(err, snmp.ErrSensorRange):
		return fielddriver.Fault{Reason: models.ReasonSensor, Err: err}
	}
	return err
}

// Write sets an object and reads it back.
func (p *protocol) Write(ctx context.Context, w *fielddriver.Write) (fielddriver.Written, error) {
	pt := p.points[w.Tag.ID]
	switch {
	case !p.cfg.Load().WritesEnabled:
		return fielddriver.Written{}, errors.New("the writes are off for this gateway (writes_enabled)")
	case w.Release:
		return fielddriver.Written{}, errors.New("SNMP has no priorities to release: write the value wanted")
	case pt.ref.Trap != "":
		return fielddriver.Written{}, errors.New("the alarm of a trap is not written: the device raises it and clears it")
	}
	if err := p.client.Write(ctx, pt.ref, pt.dt, w.Value); err != nil {
		return fielddriver.Written{}, err
	}
	answers, err := p.client.Read(ctx, p.client.Plan([]snmp.PointRef{pt.ref}))
	if err != nil {
		return fielddriver.Written{ReadErr: err}, nil //nolint:nilerr // it was written, and could not be read back
	}
	back, err := answers.Value(pt.ref, pt.dt)
	return fielddriver.Written{Read: back, ReadErr: err}, nil
}

// identity are the objects that say what a device is: the system group and, of
// an agent that has ENTITY-MIB, its first entity.
var identity = map[string]string{
	"sysDescr": "1.3.6.1.2.1.1.1.0", "sysObjectID": "1.3.6.1.2.1.1.2.0", "sysName": "1.3.6.1.2.1.1.5.0", "sysLocation": "1.3.6.1.2.1.1.6.0",
	"entPhysicalDescr": "1.3.6.1.2.1.47.1.1.1.1.2.1", "entPhysicalHardwareRev": "1.3.6.1.2.1.47.1.1.1.1.8.1",
	"entPhysicalFirmwareRev": "1.3.6.1.2.1.47.1.1.1.1.9.1", "entPhysicalSoftwareRev": "1.3.6.1.2.1.47.1.1.1.1.10.1",
	"entPhysicalSerialNum": "1.3.6.1.2.1.47.1.1.1.1.11.1", "entPhysicalMfgName": "1.3.6.1.2.1.47.1.1.1.1.12.1",
	"entPhysicalModelName": "1.3.6.1.2.1.47.1.1.1.1.13.1",
}

// Identify reads what the agent says it is.
func (p *protocol) Identify(ctx context.Context) ([]otident.Identity, error) {
	if p.client == nil {
		return nil, errors.New("the gateway is not configured")
	}
	var refs []snmp.PointRef
	for _, oid := range identity {
		refs = append(refs, snmp.PointRef{OID: "." + oid})
	}
	answers, err := p.client.Read(ctx, p.client.Plan(refs))
	if err != nil {
		return nil, err
	}
	raw := map[string]string{}
	for name, oid := range identity {
		if s := strings.TrimSpace(answers.Text("." + oid)); s != "" {
			raw[name] = s
		}
	}
	id := otident.Identity{Protocol: "snmp", Address: p.cfg.Load().Host, Vendor: raw["entPhysicalMfgName"], Model: raw["entPhysicalModelName"],
		Serial: raw["entPhysicalSerialNum"], Hardware: raw["entPhysicalHardwareRev"],
		Firmware: cmp.Or(raw["entPhysicalFirmwareRev"], raw["entPhysicalSoftwareRev"]),
		Name:     raw["sysName"], Description: raw["sysDescr"], Location: raw["sysLocation"], Raw: raw}
	if id.Model == "" && !strings.Contains(raw["entPhysicalDescr"], "\n") {
		id.ProductFamily = raw["entPhysicalDescr"]
	}
	return []otident.Identity{id}, nil
}
