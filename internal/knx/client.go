package knx

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"
)

// The times of the specification (KNXnet/IP Core and Tunnelling). Variables
// for the tests.
var (
	connectTimeout = 10 * time.Second
	// heartbeatEvery is half of what the specification asks for, as ETS 6
	// does: an interface that is gone is noticed in half the time.
	heartbeatEvery = 30 * time.Second
	stateTimeout   = 10 * time.Second
	ackTimeout     = time.Second
	// confirmTimeout is how long the interface can take to put a telegram on
	// the bus.
	confirmTimeout = 3 * time.Second
)

// Config is how to reach the bus.
type Config struct {
	// Routing is the multicast group of the KNX IP routers; false: a tunnel to
	// the interface at Address.
	Routing bool
	Address string // "192.168.1.10:3671"
	// Local is the address of this machine to speak from, nil for any.
	Local net.IP
	// RouteBack asks the interface to answer where the request came from:
	// there is a translation of addresses (NAT) in between.
	RouteBack bool
	// Multicast is the routing group, and Individual the address this client
	// has on the bus when routing. In a tunnel the interface gives it one.
	Multicast  string
	Individual IndividualAddress
	// Telegrams is how many a second the client may cause.
	Telegrams float64
}

// Client is one connection to the bus. When it is lost it is over: Done says
// when, Err why, and another Dial makes a new one.
type Client struct {
	cfg  Config
	hear func(*Telegram)

	conn    *net.UDPConn
	sender  *net.UDPConn // routing: the socket that sends
	local   *net.UDPAddr // what the interface is told to answer to; nil: where the request came from
	control netip.AddrPort

	// Written by read when the tunnel opens, before opened says so.
	tunnel  connection
	receive byte // the sequence number of the next telegram received

	opened        chan error
	states        chan byte
	acks          chan ack
	confirmations chan cemiFrame

	sending sync.Mutex // one telegram on its way
	send    byte       // the sequence number of the next telegram sent
	free    time.Time  // when the next telegram may go
	busy    atomic.Int64

	once    sync.Once
	done    chan struct{}
	err     error
	running sync.WaitGroup
}

type ack struct{ seq, status byte }

// Dial connects to the bus. The group telegrams that the others on the bus
// send go to hear, one at a time and in their order.
func Dial(ctx context.Context, cfg *Config, hear func(*Telegram)) (*Client, error) {
	c := &Client{cfg: *cfg, hear: hear, opened: make(chan error, 1), states: make(chan byte, 1), acks: make(chan ack, 8),
		confirmations: make(chan cemiFrame, 8), done: make(chan struct{})}
	if c.cfg.Routing {
		if err := c.join(); err != nil {
			return nil, err
		}
		c.running.Go(c.read)
		return c, nil
	}
	if err := c.open(ctx); err != nil {
		return nil, err
	}
	c.running.Go(c.read)
	c.write(connectRequest(c.local))
	var err error
	open := false
	select {
	case err = <-c.opened:
		open = err == nil
	case <-c.done:
		err = c.err
	case <-ctx.Done():
		err = ctx.Err()
	case <-time.After(connectTimeout):
		err = fmt.Errorf("the KNX IP interface at %s does not answer", c.cfg.Address)
	}
	if open {
		stop := context.AfterFunc(ctx, func() { c.finish(ctx.Err(), true) })
		defer stop()
		// An interface gives tunnels also when the bus is not connected to it:
		// this answer says so.
		err = c.alive()
	}
	if err != nil {
		c.finish(err, open)
		c.running.Wait()
		return nil, c.err
	}
	c.running.Go(c.heartbeat)
	return c, nil
}

// open makes the socket of a tunnel. It is not connected to the interface's
// address: an interface may send the telegrams from another one than the
// answers.
func (c *Client) open(ctx context.Context) error {
	d := net.Dialer{}
	if c.cfg.Local != nil {
		d.LocalAddr = &net.UDPAddr{IP: c.cfg.Local}
	}
	// It sends nothing: it finds the interface's address and ours towards it.
	probe, err := d.DialContext(ctx, "udp4", c.cfg.Address)
	if err != nil {
		return err
	}
	_ = probe.Close()
	c.control = probe.RemoteAddr().(*net.UDPAddr).AddrPort()
	c.conn, err = net.ListenUDP("udp4", &net.UDPAddr{IP: probe.LocalAddr().(*net.UDPAddr).IP})
	if err != nil {
		return err
	}
	if !c.cfg.RouteBack {
		c.local = c.conn.LocalAddr().(*net.UDPAddr)
	}
	return nil
}

// join enters the multicast group of the KNX IP routers.
func (c *Client) join() error {
	group, err := net.ResolveUDPAddr("udp4", c.cfg.Multicast)
	if err != nil {
		return err
	}
	var ifi *net.Interface
	var from *net.UDPAddr
	if c.cfg.Local != nil {
		if ifi = interfaceOf(c.cfg.Local); ifi == nil {
			return fmt.Errorf("this machine has no network interface with the address %s (local_ip)", c.cfg.Local)
		}
		from = &net.UDPAddr{IP: c.cfg.Local}
	}
	if c.conn, err = net.ListenMulticastUDP("udp4", ifi, group); err != nil {
		return err
	}
	if c.sender, err = net.DialUDP("udp4", from, group); err != nil {
		_ = c.conn.Close()
	}
	return err
}

func interfaceOf(ip net.IP) *net.Interface {
	all, _ := net.Interfaces()
	for i := range all {
		addrs, _ := all[i].Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
				return &all[i]
			}
		}
	}
	return nil
}

// Done is closed when the connection is over.
func (c *Client) Done() <-chan struct{} { return c.done }

// Err is why the connection is over, nil while it is not.
func (c *Client) Err() error {
	select {
	case <-c.done:
		return c.err
	default:
		return nil
	}
}

// Close leaves the bus, and returns when nothing more will be heard.
func (c *Client) Close() {
	c.finish(net.ErrClosed, true)
	c.running.Wait()
}

// finish ends the connection. goodbye tells the interface, that frees the
// tunnel at once instead of after two minutes of silence.
func (c *Client) finish(err error, goodbye bool) {
	c.once.Do(func() {
		c.err = err
		close(c.done)
		if goodbye && !c.cfg.Routing {
			c.write(channelRequest(svcDisconnectRequest, c.tunnel.channel, c.local))
		}
		_ = c.conn.Close()
		if c.sender != nil {
			_ = c.sender.Close()
		}
	})
}

// write sends a frame to the interface's control endpoint. What gets lost is
// noticed by who waits for the answer.
func (c *Client) write(frame []byte) { _, _ = c.conn.WriteToUDPAddrPort(frame, c.control) }

// writeData sends a frame to the endpoint of the tunnel's telegrams.
func (c *Client) writeData(frame []byte) { _, _ = c.conn.WriteToUDPAddrPort(frame, c.tunnel.data) }

// read takes every datagram until the connection is over.
func (c *Client) read() {
	buf := make([]byte, 1500)
	for {
		n, from, err := c.conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			c.finish(err, false)
			return
		}
		service, body, err := parseKNXIP(buf[:n])
		if err != nil {
			continue
		}
		if c.cfg.Routing {
			c.routed(service, body)
			continue
		}
		if ip := from.Addr(); ip != c.control.Addr() && ip != c.tunnel.data.Addr() {
			continue
		}
		c.tunneled(service, body)
	}
}

func (c *Client) tunneled(service uint16, body []byte) {
	if service == svcConnectResponse {
		if c.tunnel.data.IsValid() {
			return // the tunnel is open already
		}
		t, err := parseConnectResponse(body)
		// Behind a translation of addresses the interface's own is not one to
		// send to.
		if !t.data.IsValid() || c.cfg.RouteBack {
			t.data = c.control
		}
		if err == nil {
			c.tunnel = t
		}
		offer(c.opened, err)
		return
	}
	if !c.tunnel.data.IsValid() || len(body) < 2 {
		return
	}
	switch service {
	case svcTunnellingRequest:
		c.request(body)
	case svcTunnellingAck:
		if channel, seq, status, _, err := parseTunnelHeader(body); err == nil && channel == c.tunnel.channel {
			offer(c.acks, ack{seq, status})
		}
	case svcConnectionStateResponse:
		if body[0] == c.tunnel.channel {
			offer(c.states, body[1])
		}
	case svcDisconnectRequest:
		if body[0] == c.tunnel.channel {
			c.write(knxipFrame(svcDisconnectResponse, []byte{body[0], 0}))
			c.finish(errors.New("the KNX IP interface closed the tunnel"), false)
		}
	}
}

// request takes a telegram from the interface. The expected one is
// acknowledged and used; the one before it is a repetition whose
// acknowledgement was lost, and is only acknowledged; any other is left alone,
// and the interface repeats it or closes the tunnel.
func (c *Client) request(body []byte) {
	channel, seq, _, cemi, err := parseTunnelHeader(body)
	if err != nil || channel != c.tunnel.channel || (seq != c.receive && seq != c.receive-1) {
		return
	}
	c.writeData(tunnellingAck(channel, seq, 0))
	if seq != c.receive {
		return
	}
	c.receive++
	f, ok, err := decodeCEMI(cemi)
	switch {
	case err != nil || !ok:
	case f.Code == cemiLDataCon:
		offer(c.confirmations, f)
	case f.Code == cemiLDataInd:
		c.hear(&f.Telegram)
	}
}

func (c *Client) routed(service uint16, body []byte) {
	switch service {
	case svcRoutingIndication:
		f, ok, err := decodeCEMI(body)
		if err == nil && ok && f.Code == cemiLDataInd && f.Telegram.Src != c.cfg.Individual { // else our own, come back
			c.hear(&f.Telegram)
		}
	case svcRoutingBusy:
		// A router whose queue is full asks everybody to be silent for a while.
		// All would start again together: each adds something of its own.
		if len(body) >= 6 {
			wait := time.Duration(int(body[2])<<8|int(body[3]))*time.Millisecond + rand.N(50*time.Millisecond)
			c.busy.Store(time.Now().Add(wait).UnixNano())
		}
	}
}

// offer puts a value in a channel if there is room: whoever wants an answer
// empties it before asking.
func offer[T any](ch chan T, v T) {
	select {
	case ch <- v:
	default:
	}
}

func empty[T any](ch chan T) {
	for len(ch) > 0 {
		<-ch
	}
}

// heartbeat asks the interface whether the tunnel is still there. No answer is
// asked for again three times.
func (c *Client) heartbeat() {
	t := time.NewTicker(heartbeatEvery)
	defer t.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-t.C:
		}
		var err error
		for range 4 {
			if err = c.alive(); err == nil || c.Err() != nil {
				break
			}
		}
		if err != nil {
			c.finish(err, true)
			return
		}
	}
}

func (c *Client) alive() error {
	empty(c.states)
	c.write(channelRequest(svcConnectionStateRequest, c.tunnel.channel, c.local))
	select {
	case s := <-c.states:
		if s != 0 {
			return statusError(s)
		}
		return nil
	case <-c.done:
		return c.err
	case <-time.After(stateTimeout):
		return fmt.Errorf("the KNX IP interface at %s does not answer any more", c.cfg.Address)
	}
}

// Send puts a group telegram on the bus. In a tunnel it returns when the
// interface confirms that it went out and that a device took it; routing has
// no confirmation.
func (c *Client) Send(ctx context.Context, t *Telegram) error {
	c.sending.Lock()
	defer c.sending.Unlock()
	start := c.free
	if busy := time.Unix(0, c.busy.Load()); busy.After(start) {
		start = busy
	}
	select {
	case <-c.done:
		return c.err
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Until(start)):
	}
	telegrams := 1.0
	if t.APCI == APCIRead {
		telegrams = 2 // the answer is on the bus too
	}
	c.free = time.Now().Add(time.Duration(telegrams / c.cfg.Telegrams * float64(time.Second)))
	if c.cfg.Routing {
		out := *t
		out.Src = c.cfg.Individual
		_, err := c.sender.Write(routingIndication(encodeCEMI(cemiLDataInd, &out)))
		return err
	}
	return c.sendTunneled(ctx, t)
}

func (c *Client) sendTunneled(ctx context.Context, t *Telegram) error {
	empty(c.acks)
	empty(c.confirmations)
	frame := tunnellingRequest(c.tunnel.channel, c.send, encodeCEMI(cemiLDataReq, t))
	// A request without its acknowledgement is repeated once, with the same
	// number. After that nobody knows which number the interface expects, and
	// the tunnel is made again.
	err := c.acknowledged(frame)
	if err != nil && c.Err() == nil {
		err = c.acknowledged(frame)
	}
	if err != nil {
		c.finish(err, true)
		return c.err
	}
	c.send++
	timeout := time.After(confirmTimeout)
	for {
		select {
		case f := <-c.confirmations:
			if f.Telegram.Dst != t.Dst || f.Telegram.APCI != t.APCI {
				continue // of a telegram given up before
			}
			if f.Failed {
				return fmt.Errorf("no device on the bus took the telegram to %s", t.Dst)
			}
			return nil
		case <-c.done:
			return c.err
		case <-ctx.Done():
			return ctx.Err()
		case <-timeout:
			return fmt.Errorf("the interface does not confirm that the telegram to %s went out on the bus", t.Dst)
		}
	}
}

func (c *Client) acknowledged(frame []byte) error {
	c.writeData(frame)
	timeout := time.After(ackTimeout)
	for {
		select {
		case a := <-c.acks:
			if a.seq != c.send {
				continue
			}
			if a.status != 0 {
				return statusError(a.status)
			}
			return nil
		case <-c.done:
			return c.err
		case <-timeout:
			return errors.New("the KNX IP interface does not acknowledge the telegrams")
		}
	}
}
