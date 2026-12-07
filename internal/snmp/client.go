package snmp

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"strings"

	"github.com/gosnmp/gosnmp"
)

// Client talks to one agent: GET (batched), walks (GETBULK, or GETNEXT on
// v1), SET. Not safe for concurrent use: the driver holds a lock.
type Client struct {
	cfg   GatewayConfig
	read  *gosnmp.GoSNMP
	write *gosnmp.GoSNMP
}

// NewClient prepares a client; it connects on first use.
func NewClient(cfg *GatewayConfig) *Client {
	return &Client{cfg: *cfg}
}

func (c *Client) params(community string) *gosnmp.GoSNMP {
	g := &gosnmp.GoSNMP{
		Target:             c.cfg.Host,
		Port:               uint16(c.cfg.Port),
		Transport:          "udp",
		Community:          community,
		Version:            c.cfg.Version,
		Timeout:            c.cfg.Timeout,
		Retries:            c.cfg.Retries,
		MaxOids:            c.cfg.MaxOids,
		MaxRepetitions:     c.cfg.MaxRepetitions,
		ExponentialTimeout: false,
		Context:            context.Background(),
	}
	if c.cfg.Version == gosnmp.Version3 {
		g.SecurityModel = gosnmp.UserSecurityModel
		g.MsgFlags = c.cfg.SecurityLevel
		g.SecurityParameters = c.cfg.UsmParameters()
		g.ContextName = c.cfg.ContextName
	}
	return g
}

func (c *Client) conn(write bool) (*gosnmp.GoSNMP, error) {
	if write {
		if c.write == nil {
			c.write = c.params(c.cfg.WriteCommunity)
			if err := c.write.Connect(); err != nil {
				c.write = nil
				return nil, err
			}
		}
		return c.write, nil
	}
	if c.read == nil {
		c.read = c.params(c.cfg.Community)
		if err := c.read.Connect(); err != nil {
			c.read = nil
			return nil, err
		}
	}
	return c.read, nil
}

// Close closes the sockets.
func (c *Client) Close() {
	if c.read != nil && c.read.Conn != nil {
		_ = c.read.Conn.Close()
	}
	if c.write != nil && c.write.Conn != nil {
		_ = c.write.Conn.Close()
	}
	c.read, c.write = nil, nil
}

// Reset drops the sockets (after a timeout: a v3 engine may have restarted
// and needs discovering again).
func (c *Client) Reset() { c.Close() }

// errorStatus turns an error status of the answer into an error.
func errorStatus(p *gosnmp.SnmpPacket) error {
	if p == nil || p.Error == gosnmp.NoError {
		return nil
	}
	return fmt.Errorf("the agent answered %s (index %d)", p.Error, p.ErrorIndex)
}

// Get reads instances, max_oids to a request. The result maps each OID to
// its varbind (an absent object is a varbind of type NoSuchObject or
// NoSuchInstance). On v1 an absent object fails its whole request
// (noSuchName): that request is asked again one OID at a time, so one bad
// tag does not take the others with it.
func (c *Client) Get(ctx context.Context, oids []string) (map[string]gosnmp.SnmpPDU, error) {
	g, err := c.conn(false)
	if err != nil {
		return nil, err
	}
	g.Context = ctx
	out := make(map[string]gosnmp.SnmpPDU, len(oids))
	for start := 0; start < len(oids); start += c.cfg.MaxOids {
		end := start + c.cfg.MaxOids
		if end > len(oids) {
			end = len(oids)
		}
		batch := oids[start:end]
		res, err := g.Get(batch)
		if err != nil {
			return out, err
		}
		if res.Error == gosnmp.NoSuchName || (res.Error != gosnmp.NoError && len(batch) > 1) {
			for _, o := range batch {
				one, oerr := g.Get([]string{o})
				if oerr != nil {
					return out, oerr
				}
				if one.Error != gosnmp.NoError {
					out[o] = gosnmp.SnmpPDU{Name: o, Type: gosnmp.NoSuchObject}
					continue
				}
				for _, v := range one.Variables {
					out[normal(v.Name)] = v
				}
			}
			continue
		}
		if err := errorStatus(res); err != nil {
			return out, err
		}
		for _, v := range res.Variables {
			out[normal(v.Name)] = v
		}
	}
	return out, nil
}

func normal(oid string) string {
	if strings.HasPrefix(oid, ".") {
		return oid
	}
	return "." + oid
}

// Walk reads a subtree: GETBULK on v2c and v3, GETNEXT on v1.
func (c *Client) Walk(ctx context.Context, root string, fn func(gosnmp.SnmpPDU) error) error {
	g, err := c.conn(false)
	if err != nil {
		return err
	}
	g.Context = ctx
	walk := func(p gosnmp.SnmpPDU) error {
		p.Name = normal(p.Name)
		return fn(p)
	}
	if c.cfg.Version == gosnmp.Version1 {
		return g.Walk(root, walk)
	}
	return g.BulkWalk(root, walk)
}

// Set writes one varbind and returns what the agent answered.
func (c *Client) Set(ctx context.Context, pdu gosnmp.SnmpPDU) (gosnmp.SnmpPDU, error) {
	g, err := c.conn(true)
	if err != nil {
		return gosnmp.SnmpPDU{}, err
	}
	g.Context = ctx
	res, err := g.Set([]gosnmp.SnmpPDU{pdu})
	if err != nil {
		return gosnmp.SnmpPDU{}, err
	}
	if err := errorStatus(res); err != nil {
		return gosnmp.SnmpPDU{}, err
	}
	if len(res.Variables) == 0 {
		return gosnmp.SnmpPDU{}, errors.New("the agent answered no varbind")
	}
	return res.Variables[0], nil
}

// TrapHandler receives a trap or inform that passed the checks.
type TrapHandler func(p *gosnmp.SnmpPacket, from *net.UDPAddr)

// NewTrapListener builds the listener for a gateway's traps and informs:
// v1 and v2c with the trap community, v3 with the gateway's user (traps,
// whose sender is authoritative, and informs). Traps from addresses the
// gateway does not take, or with another community, are dropped before the
// handler. Informs are answered by gosnmp.
func NewTrapListener(cfg *GatewayConfig, engineID string, logPrefix string, h TrapHandler) *gosnmp.TrapListener {
	tl := gosnmp.NewTrapListener()
	params := &gosnmp.GoSNMP{Version: cfg.Version, Community: cfg.TrapCommunity, Timeout: cfg.Timeout}
	if cfg.Version == gosnmp.Version3 {
		usm := cfg.UsmParameters()
		usm.AuthoritativeEngineID = engineID
		params.SecurityModel = gosnmp.UserSecurityModel
		params.MsgFlags = cfg.SecurityLevel
		params.SecurityParameters = usm
		table := gosnmp.NewSnmpV3SecurityParametersTable(params.Logger)
		_ = table.Add(cfg.Username, cfg.UsmParameters())
		params.SetTrapSecurityParametersTable(table)
	}
	tl.Params = params
	tl.OnNewTrap = func(p *gosnmp.SnmpPacket, from *net.UDPAddr) {
		if from == nil || !cfg.TrapSourceAllowed(from.IP) {
			log.Printf("%s trap from %v dropped: not a source of this gateway (trap_sources)", logPrefix, from)
			return
		}
		if p.Version != gosnmp.Version3 && p.Community != cfg.TrapCommunity {
			log.Printf("%s trap from %v dropped: wrong community", logPrefix, from)
			return
		}
		h(p, from)
	}
	return tl
}
