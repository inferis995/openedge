// driver-bacnet reads and commands the devices of a building's BACnet/IP
// network (docs/modules/BUILDINGS.md): one gateway, one network, any number of
// devices. What it shares with the other drivers is internal/fielddriver; the
// protocol is internal/bacnet.
package main

import (
	"context"
	"fmt"
	"sync"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/otident"
)

func main() { fielddriver.Main("bacnet", newProtocol) }

func newProtocol(r *fielddriver.Runtime) fielddriver.Protocol {
	p := &protocol{r: r}
	r.Handle(fmt.Sprintf("sys/bacnet/discover/%d", r.GatewayID), p.onDiscover)
	r.Handle(fmt.Sprintf("sys/bacnet/ack/%d", r.GatewayID), p.onAcknowledge)
	r.Handle(fmt.Sprintf("sys/bacnet/schedule/%d", r.GatewayID), p.onSchedule)
	return p
}

type protocol struct {
	r *fielddriver.Runtime

	mu  sync.Mutex
	net *network
}

// network is what the gateway is connected to, nil when it is not.
func (p *protocol) network() *network {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.net
}

func (p *protocol) use(n *network) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.net = n
}

// Configure takes the points the tags name. The network, with what is known of
// its devices, stays while its own settings do not change.
func (p *protocol) Configure(_ context.Context, cfg *fielddriver.Config) error {
	n := p.network()
	if cfg.ConnectionChanged || n == nil {
		p.Close()
		c, err := bacnet.ParseGatewayConfig(cfg.Connection())
		if err != nil {
			return err
		}
		n = newNetwork(p.r, &c)
	}
	n.configure(cfg)
	p.use(n)
	return nil
}

// Close leaves the network.
func (p *protocol) Close() {
	if n := p.network(); n != nil {
		p.use(nil)
		n.close()
	}
}

// Scan reads the points of a group.
func (p *protocol) Scan(ctx context.Context, g *fielddriver.Group) error {
	return p.network().scan(ctx, g)
}

// Write commands a point, or gives it back.
func (p *protocol) Write(ctx context.Context, w *fielddriver.Write) (fielddriver.Written, error) {
	return p.network().write(ctx, w)
}

// Identify reads what each device says it is.
func (p *protocol) Identify(ctx context.Context) ([]otident.Identity, error) {
	n := p.network()
	if n == nil {
		return nil, errOff
	}
	return n.identify(ctx)
}
