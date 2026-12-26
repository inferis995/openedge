package snmp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Client talks with one agent, one request at a time: a write waits for the
// request that is on, not for the whole scan.
type Client struct {
	cfg GatewayConfig

	mu sync.Mutex
	// reads and writes have a community each; a v3 user does both on reads.
	reads, writes *session
}

// session is a socket, and with v3 what is known of the agent's engine.
type session struct {
	*gosnmp.GoSNMP
	tap *tap
}

// tap keeps the last thing the agent said: the library drops a v3 refusal,
// which is not authenticated, together with the reason in it.
type tap struct {
	net.Conn
	last []byte
}

func (t *tap) Read(b []byte) (int, error) {
	n, err := t.Conn.Read(b)
	if n > 0 {
		t.last = append(t.last[:0], b[:n]...)
	}
	return n, err
}

// NewClient prepares a client. It connects at the first request.
func NewClient(cfg *GatewayConfig) *Client { return &Client{cfg: *cfg} }

// Close closes the sockets.
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.drop(&c.reads)
	c.drop(&c.writes)
}

func (c *Client) drop(s **session) {
	if *s != nil {
		_ = (*s).tap.Close()
		*s = nil
	}
}

func (c *Client) dial(ctx context.Context, community string) (*session, error) {
	g := &gosnmp.GoSNMP{Target: c.cfg.Host, Port: uint16(c.cfg.Port), Transport: "udp", Version: c.cfg.Version, Community: community,
		Timeout: c.cfg.Timeout, Retries: c.cfg.Retries, MaxOids: c.cfg.MaxOids, Context: ctx}
	if c.cfg.Version == gosnmp.Version3 {
		g.SecurityModel, g.MsgFlags = gosnmp.UserSecurityModel, c.cfg.SecurityLevel
		g.SecurityParameters, g.ContextName = c.cfg.user(), c.cfg.ContextName
	}
	if err := g.Connect(); err != nil {
		return nil, err
	}
	t := &tap{Conn: g.Conn}
	g.Conn = t
	return &session{g, t}, nil
}

// do makes a request. The library bounds it with the timeout and the retries,
// which a write does not have: the one that got no answer may have arrived, and
// a command must not be given twice.
func (c *Client) do(ctx context.Context, write bool, request func(*gosnmp.GoSNMP) (*gosnmp.SnmpPacket, error)) (*gosnmp.SnmpPacket, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	held, community := &c.reads, c.cfg.Community
	if write && c.cfg.Version != gosnmp.Version3 {
		held, community = &c.writes, c.cfg.WriteCommunity
	}
	for {
		known := *held != nil
		if !known {
			s, err := c.dial(ctx, community)
			if err != nil {
				return nil, err
			}
			*held = s
		}
		s := *held
		s.Context, s.Retries = ctx, c.cfg.Retries
		if write {
			s.Retries = 0
		}
		stop := context.AfterFunc(ctx, func() { _ = s.tap.Close() })
		res, err := request(s.GoSNMP)
		stop()
		if err == nil && res.PDUType != gosnmp.Report {
			return res, nil
		}
		if err == nil {
			err = errors.New("it refuses the message")
		}
		// A late answer must not be taken for the next one's.
		c.drop(held)
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case known && c.cfg.Version == gosnmp.Version3 && !timedOut(err):
			continue // an agent that restarted is another engine: it is discovered again
		}
		why := c.explain(err, s.tap.last, write)
		if write && timedOut(err) {
			why = fmt.Errorf("%w; the value may have arrived", why)
		}
		return nil, why
	}
}

func timedOut(err error) bool {
	return errors.Is(err, gosnmp.ErrMaxRetriesExceeded) || errors.Is(err, context.DeadlineExceeded)
}

// usmStats is where the reasons a v3 agent refuses a message for are
// (SNMP-USER-BASED-SM-MIB): one more number tells which.
var usmStats = []byte{0x2B, 6, 1, 6, 3, 15, 1, 1}

// explain says what to look at when a request fails.
func (c *Client) explain(err error, last []byte, write bool) error {
	at := "the agent at " + c.cfg.Address()
	if c.cfg.Version == gosnmp.Version3 {
		reason := byte(0)
		if i := bytes.LastIndex(last, usmStats); i >= 0 && i+len(usmStats) < len(last) {
			reason = last[i+len(usmStats)]
		}
		switch reason {
		case 1:
			return fmt.Errorf("%s does not take user %q with this security_level", at, c.cfg.Username)
		case 2:
			return fmt.Errorf("%s says that the message is out of its time window", at)
		case 3:
			return fmt.Errorf("%s does not know user %q (username)", at, c.cfg.Username)
		case 5:
			return fmt.Errorf("%s refuses user %q: auth_protocol or auth_passphrase is wrong", at, c.cfg.Username)
		case 6:
			return fmt.Errorf("%s cannot read what user %q sends: priv_protocol or priv_passphrase is wrong", at, c.cfg.Username)
		}
		if timedOut(err) && len(last) > 0 {
			return fmt.Errorf("%s is there and does not answer user %q: check priv_protocol, priv_passphrase and context_name", at, c.cfg.Username)
		}
	}
	switch {
	case !timedOut(err):
		return fmt.Errorf("%s: %w", at, err)
	case c.cfg.Version == gosnmp.Version3:
		return fmt.Errorf("%s does not answer: it is off, or not on this port", at)
	case write:
		return fmt.Errorf("%s does not answer to the write: it is off, or does not take write_community", at)
	}
	return fmt.Errorf("%s does not answer: it is off, not on this port, or does not take the community", at)
}

// Plan is a set of objects read together, and how this agent takes them.
type Plan struct {
	batches [][]string
	// apart are the objects a request cannot have in it without failing as a
	// whole, with why. Each is asked by itself once in a while.
	apart map[string]*refusal
}

type refusal struct {
	err   error
	again time.Time
}

const (
	askAgainAfter = time.Minute
	// askAgainMost bounds what the objects set apart cost to one scan.
	askAgainMost = 5
)

// Plan prepares the reading of some points.
func (c *Client) Plan(refs []PointRef) *Plan {
	p := &Plan{apart: map[string]*refusal{}}
	seen := map[string]bool{}
	for _, r := range refs {
		for _, oid := range []string{r.OID, sensorState(r.OID)} {
			if oid != "" && !seen[oid] {
				seen[oid] = true
				p.add(oid, c.cfg.MaxOids)
			}
		}
	}
	return p
}

func (p *Plan) add(oid string, most int) {
	if last := len(p.batches) - 1; last >= 0 && len(p.batches[last]) < most {
		p.batches[last] = append(p.batches[last], oid)
		return
	}
	p.batches = append(p.batches, append(make([]string, 0, most), oid))
}

// Answers are what an agent answered, by OID.
type Answers map[string]answer

type answer struct {
	pdu gosnmp.SnmpPDU
	err error
}

// Read asks for the objects of a plan. The error is of the agent, that does
// not answer; an object's own is in the answers.
//
// One object can make an agent refuse the whole request (v1 answers so for one
// that does not exist), and too many can make an answer that does not fit
// (tooBig). The plan remembers both: the search is not made at every scan.
func (c *Client) Read(ctx context.Context, p *Plan) (Answers, error) {
	out := Answers{}
	ask, again := p.batches, 0
	for oid, r := range p.apart {
		if again < askAgainMost && time.Now().After(r.again) {
			again++
			ask = append(ask[:len(ask):len(ask)], []string{oid})
		}
	}
	var taken [][]string
	for len(ask) > 0 {
		b := ask[0]
		res, err := c.get(ctx, b)
		if err != nil {
			p.batches = slices.Concat(taken, ask)
			return nil, err
		}
		ask = ask[1:]
		status, at := res.Error, int(res.ErrorIndex)-1
		switch {
		case status == gosnmp.NoError:
			for i := range res.Variables {
				v := &res.Variables[i]
				out[dotted(v.Name)] = answer{pdu: *v}
			}
			taken = append(taken, b)
		case len(b) == 1, status != gosnmp.TooBig && at >= 0 && at < len(b):
			at = min(max(at, 0), len(b)-1)
			p.apart[b[at]] = &refusal{refused(status), time.Now().Add(askAgainAfter)}
			if rest := append(append(make([]string, 0, len(b)), b[:at]...), b[at+1:]...); len(rest) > 0 {
				ask = append([][]string{rest}, ask...)
			}
		default:
			half := len(b) / 2
			ask = append([][]string{b[:half:half], b[half:]}, ask...)
		}
	}
	p.batches = nil
	for _, b := range taken {
		for _, oid := range b {
			if _, ok := out[oid]; !ok {
				out[oid] = answer{err: errors.New("the agent left the object out of its answer")}
			}
		}
		if p.apart[b[0]] == nil {
			p.batches = append(p.batches, b)
		}
	}
	for _, b := range taken {
		if p.apart[b[0]] != nil { // it is there now: back with the others
			delete(p.apart, b[0])
			p.add(b[0], c.cfg.MaxOids)
		}
	}
	for oid, r := range p.apart {
		out[oid] = answer{err: r.err}
	}
	return out, nil
}

func (c *Client) get(ctx context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
	return c.do(ctx, false, func(g *gosnmp.GoSNMP) (*gosnmp.SnmpPacket, error) { return g.Get(oids) })
}

func dotted(oid string) string { return "." + strings.TrimPrefix(oid, ".") }

// refused is why an object is not read.
func refused(status gosnmp.SNMPError) error {
	if status == gosnmp.NoSuchName {
		return ErrNoSuchObject
	}
	return fmt.Errorf("the agent does not give the object: %s", status)
}

// Value is the value of a point.
func (a Answers) Value(r PointRef, dt models.DataType) (interface{}, error) {
	got := a[r.OID]
	if got.err != nil {
		return nil, got.err
	}
	if state := sensorState(r.OID); state != "" {
		if err := sensorFault(a[state], &got.pdu); err != nil {
			return nil, err
		}
	}
	return Value(&got.pdu, r, dt)
}

// Text is an object as text, "" when the agent does not have it.
func (a Answers) Text(oid string) string {
	got := a[oid]
	return Text(&got.pdu)
}

// Write sets an object, in the type it has when the address does not name one.
func (c *Client) Write(ctx context.Context, r PointRef, dt models.DataType, value interface{}) error {
	var now gosnmp.SnmpPDU
	if r.SetType == "" || r.SetType == "bool01" {
		res, err := c.get(ctx, []string{r.OID})
		switch {
		case err != nil:
			return err
		case res.Error != gosnmp.NoError:
			return refused(res.Error)
		case len(res.Variables) == 0 || absent(&res.Variables[0]):
			return ErrNoSuchObject
		}
		now = res.Variables[0]
	}
	v, err := r.encode(dt, &now, value)
	if err != nil {
		return err
	}
	res, err := c.do(ctx, true, func(g *gosnmp.GoSNMP) (*gosnmp.SnmpPacket, error) { return g.Set([]gosnmp.SnmpPDU{v}) })
	if err != nil {
		return err
	}
	what := ""
	switch res.Error {
	case gosnmp.NoError:
		return nil
	case gosnmp.NoAccess, gosnmp.AuthorizationError:
		what = "does not let us write the object"
	case gosnmp.NoSuchName: // all that v1 can say
		what = "does not have the object, or does not let us write it"
	case gosnmp.NotWritable, gosnmp.ReadOnly:
		what = "says that the object is read-only"
	case gosnmp.WrongType:
		what = "wants another type: name it in the address, as :uint"
	case gosnmp.WrongValue, gosnmp.BadValue, gosnmp.WrongLength:
		what = "does not take this value"
	case gosnmp.InconsistentValue:
		what = "does not take this value now"
	default:
		what = "refuses the write"
	}
	return fmt.Errorf("the agent %s (%s)", what, res.Error)
}

// Walk gives everything there is under an OID, in the agent's order.
func (c *Client) Walk(ctx context.Context, root string, found func(gosnmp.SnmpPDU) error) error {
	at, many := root, c.cfg.MaxRepetitions
	for {
		res, err := c.do(ctx, false, func(g *gosnmp.GoSNMP) (*gosnmp.SnmpPacket, error) {
			if c.cfg.Version == gosnmp.Version1 {
				return g.GetNext([]string{at})
			}
			return g.GetBulk([]string{at}, 0, many)
		})
		if err != nil {
			return err
		}
		switch {
		case res.Error == gosnmp.TooBig && many > 1:
			many /= 2
			continue
		case res.Error == gosnmp.NoSuchName: // how v1 says that there is nothing more
			return c.leaf(ctx, root, at, found)
		case res.Error != gosnmp.NoError:
			return refused(res.Error)
		case len(res.Variables) == 0:
			return errors.New("the agent answered with nothing")
		}
		for _, v := range res.Variables {
			v.Name = dotted(v.Name)
			if absent(&v) || !strings.HasPrefix(v.Name, root+".") {
				return c.leaf(ctx, root, at, found)
			}
			if !Before(at, v.Name) {
				return fmt.Errorf("the agent goes back: after %s it gives %s", at, v.Name)
			}
			if err := found(v); err != nil {
				return err
			}
			at = v.Name
		}
	}
}

// leaf ends a walk. One that found nothing may have started at an object.
func (c *Client) leaf(ctx context.Context, root, at string, found func(gosnmp.SnmpPDU) error) error {
	if at != root {
		return nil
	}
	res, err := c.get(ctx, []string{root})
	if err != nil || res.Error != gosnmp.NoError || len(res.Variables) == 0 || absent(&res.Variables[0]) {
		return err
	}
	v := res.Variables[0]
	v.Name = dotted(v.Name)
	return found(v)
}

// Before orders the OIDs number by number: 1.9 is before 1.10.
func Before(a, b string) bool {
	x, y := strings.Split(strings.TrimPrefix(a, "."), "."), strings.Split(strings.TrimPrefix(b, "."), ".")
	for i := 0; i < len(x) && i < len(y); i++ {
		if x[i] != y[i] {
			m, _ := strconv.ParseUint(x[i], 10, 32)
			n, _ := strconv.ParseUint(y[i], 10, 32)
			return m < n
		}
	}
	return len(x) < len(y)
}
