package knx

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

// Config is how to reach the bus.
type Config struct {
	// Mode is "tunnel" (a KNX IP interface, one connection) or "routing"
	// (a KNX IP router, the multicast group).
	Mode string
	// Gateway is the interface's address, "192.168.1.10:3671" (tunnel).
	Gateway string
	// LocalAddr is the local address to send from, "" for any.
	LocalAddr string
	// RouteBack asks the interface to answer where the request came from
	// (0.0.0.0:0 in the HPAI): for a driver behind NAT.
	RouteBack bool
	// Multicast is the routing group, default 224.0.23.12:3671; Individual
	// the address this client sends from when routing.
	Multicast  string
	Individual IndividualAddress
	// Timeout of a request (connect, acknowledgement, confirmation).
	Timeout time.Duration
	// MinGap is the least time between two telegrams sent: a twisted pair
	// bus carries a few tens a second.
	MinGap time.Duration
}

// ErrNotConnected is returned by Send while there is no connection.
var ErrNotConnected = errors.New("knx: not connected to the bus")

// Client is a connection to the bus that keeps itself up: Run connects,
// and connects again whenever the interface or the network drops it.
// Telegrams seen on the bus go to OnTelegram; connection changes to
// OnState.
type Client struct {
	cfg        Config
	OnTelegram func(Telegram)
	OnState    func(up bool, err error)

	mu      sync.Mutex
	conn    *net.UDPConn
	remote  *net.UDPAddr
	local   *net.UDPAddr
	channel byte
	sendSeq byte
	recvSeq byte
	up      bool
	addr    IndividualAddress // the tunnel's individual address

	sendMu   sync.Mutex // one telegram in flight
	lastSend time.Time
	acks     chan ackEvent
	cons     chan cemiFrame
	ctrl     chan ctrlEvent
}

type ackEvent struct{ seq, status byte }

type ctrlEvent struct {
	service uint16
	body    []byte
}

// NewClient prepares a client; Run starts it.
func NewClient(cfg *Config) *Client {
	c := &Client{cfg: *cfg}
	if c.cfg.Timeout <= 0 {
		c.cfg.Timeout = 2 * time.Second
	}
	if c.cfg.MinGap <= 0 {
		c.cfg.MinGap = 50 * time.Millisecond
	}
	if c.cfg.Multicast == "" {
		c.cfg.Multicast = "224.0.23.12:3671"
	}
	if c.cfg.Mode == "" {
		c.cfg.Mode = "tunnel"
	}
	return c
}

// Connected reports whether the client is on the bus now.
func (c *Client) Connected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.up
}

// Address is the individual address the client sends from.
func (c *Client) Address() IndividualAddress {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.addr
}

// Run connects and stays connected until ctx ends.
func (c *Client) Run(ctx context.Context) {
	failures := 0
	for ctx.Err() == nil {
		var err error
		if c.cfg.Mode == "routing" {
			err = c.runRouting(ctx)
		} else {
			err = c.runTunnel(ctx)
		}
		c.setUp(false, err)
		if ctx.Err() != nil {
			return
		}
		failures++
		wait := time.Duration(failures) * 2 * time.Second
		if wait > 30*time.Second {
			wait = 30 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (c *Client) setUp(up bool, err error) {
	c.mu.Lock()
	changed := c.up != up
	c.up = up
	if !up {
		c.conn = nil
	}
	c.mu.Unlock()
	if changed && c.OnState != nil {
		c.OnState(up, err)
	}
}

// ---------------------------------------------------------------------------
// Tunnelling
// ---------------------------------------------------------------------------

func (c *Client) runTunnel(ctx context.Context) error {
	remote, err := net.ResolveUDPAddr("udp4", withPort(c.cfg.Gateway))
	if err != nil {
		return err
	}
	var laddr *net.UDPAddr
	if c.cfg.LocalAddr != "" {
		if laddr, err = net.ResolveUDPAddr("udp4", withPort0(c.cfg.LocalAddr)); err != nil {
			return err
		}
	}
	conn, err := net.DialUDP("udp4", laddr, remote)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	local := conn.LocalAddr().(*net.UDPAddr)
	if c.cfg.RouteBack {
		local = nil
	}
	c.mu.Lock()
	c.conn, c.remote, c.local = conn, remote, local
	c.acks = make(chan ackEvent, 4)
	c.cons = make(chan cemiFrame, 4)
	c.ctrl = make(chan ctrlEvent, 4)
	acks, cons, ctrl := c.acks, c.cons, c.ctrl
	c.mu.Unlock()

	readErr := make(chan error, 1)
	go func() { readErr <- c.readLoop(conn, acks, cons, ctrl) }()

	if err := c.connect(conn, local, ctrl); err != nil {
		return err
	}
	c.setUp(true, nil)
	defer func() {
		// Leave politely: the interface frees the tunnel at once.
		c.mu.Lock()
		ch := c.channel
		c.mu.Unlock()
		_, _ = conn.Write(channelRequest(svcDisconnectRequest, ch, local))
	}()

	heartbeat := time.NewTicker(60 * time.Second)
	defer heartbeat.Stop()
	misses := 0
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-readErr:
			return err
		case ev := <-ctrl:
			if ev.service == svcDisconnectRequest {
				c.mu.Lock()
				ch := c.channel
				c.mu.Unlock()
				_, _ = conn.Write(knxipFrame(svcDisconnectResponse, []byte{ch, 0}))
				return errors.New("knx: the interface closed the tunnel")
			}
		case <-heartbeat.C:
			if err := c.heartbeat(conn, local, ctrl); err != nil {
				misses++
				if misses >= 3 {
					return fmt.Errorf("knx: the interface stopped answering: %w", err)
				}
				continue
			}
			misses = 0
		}
	}
}

func (c *Client) connect(conn *net.UDPConn, local *net.UDPAddr, ctrl chan ctrlEvent) error {
	if _, err := conn.Write(connectRequest(local)); err != nil {
		return err
	}
	ev, err := waitCtrl(ctrl, svcConnectResponse, c.cfg.Timeout*2)
	if err != nil {
		return fmt.Errorf("knx: no answer from the interface at %s: %w", c.cfg.Gateway, err)
	}
	ch, status, addr, err := parseConnectResponse(ev.body)
	if err != nil {
		return err
	}
	if status != 0 {
		return fmt.Errorf("knx: connection refused: %s", connectStatus(status))
	}
	c.mu.Lock()
	c.channel, c.addr, c.sendSeq, c.recvSeq = ch, addr, 0, 0
	c.mu.Unlock()
	return nil
}

func (c *Client) heartbeat(conn *net.UDPConn, local *net.UDPAddr, ctrl chan ctrlEvent) error {
	c.mu.Lock()
	ch := c.channel
	c.mu.Unlock()
	if _, err := conn.Write(channelRequest(svcConnectionStateRequest, ch, local)); err != nil {
		return err
	}
	ev, err := waitCtrl(ctrl, svcConnectionStateResp, 10*time.Second)
	if err != nil {
		return err
	}
	if len(ev.body) < 2 || ev.body[1] != 0 {
		return fmt.Errorf("knx: connection state: %s", connectStatus(ev.body[1]))
	}
	return nil
}

// waitCtrl waits for a control answer, dropping others.
func waitCtrl(ctrl chan ctrlEvent, service uint16, timeout time.Duration) (ctrlEvent, error) {
	deadline := time.After(timeout)
	for {
		select {
		case ev := <-ctrl:
			if ev.service == service {
				return ev, nil
			}
		case <-deadline:
			return ctrlEvent{}, errors.New("timeout")
		}
	}
}

// readLoop takes every datagram from the interface.
func (c *Client) readLoop(conn *net.UDPConn, acks chan ackEvent, cons chan cemiFrame, ctrl chan ctrlEvent) error {
	buf := make([]byte, 1024)
	for {
		n, err := conn.Read(buf)
		if err != nil {
			return err
		}
		svc, body, err := parseKNXIP(append([]byte(nil), buf[:n]...))
		if err != nil {
			continue
		}
		switch svc {
		case svcTunnellingRequest:
			c.onTunnellingRequest(conn, body, cons)
		case svcTunnellingAck:
			if _, seq, st, _, err := parseTunnelHeader(body); err == nil {
				select {
				case acks <- ackEvent{seq: seq, status: st}:
				default:
				}
			}
		case svcConnectResponse, svcConnectionStateResp, svcDisconnectRequest, svcDisconnectResponse:
			select {
			case ctrl <- ctrlEvent{service: svc, body: body}:
			default:
			}
		}
	}
}

func (c *Client) onTunnellingRequest(conn *net.UDPConn, body []byte, cons chan cemiFrame) {
	ch, seq, _, cemi, err := parseTunnelHeader(body)
	if err != nil {
		return
	}
	c.mu.Lock()
	if ch != c.channel {
		c.mu.Unlock()
		return
	}
	expected := c.recvSeq
	switch seq {
	case expected:
		c.recvSeq++
	case expected - 1:
		// A repeat of the last one (our ack was lost): ack it again, once.
		c.mu.Unlock()
		_, _ = conn.Write(tunnellingAck(ch, seq, 0))
		return
	default:
		c.mu.Unlock()
		return // out of sequence: no ack, the interface repeats it
	}
	c.mu.Unlock()
	_, _ = conn.Write(tunnellingAck(ch, seq, 0))
	f, ok, err := decodeCEMI(cemi)
	if err != nil {
		return
	}
	if f.Code == cemiLDataCon {
		select {
		case cons <- f:
		default:
		}
		return
	}
	if ok && f.Code == cemiLDataInd && c.OnTelegram != nil {
		c.OnTelegram(f.Telegram)
	}
}

// Send puts a group telegram on the bus and waits until the interface
// confirms the bus took it.
func (c *Client) Send(ctx context.Context, t Telegram) error {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	if gap := c.cfg.MinGap - time.Since(c.lastSend); gap > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(gap):
		}
	}
	defer func() { c.lastSend = time.Now() }()
	c.mu.Lock()
	conn, up, mode := c.conn, c.up, c.cfg.Mode
	c.mu.Unlock()
	if conn == nil || !up {
		return ErrNotConnected
	}
	if mode == "routing" {
		return c.sendRouting(conn, &t)
	}
	return c.sendTunnel(ctx, conn, &t)
}

func (c *Client) sendTunnel(ctx context.Context, conn *net.UDPConn, t *Telegram) error {
	c.mu.Lock()
	ch, seq := c.channel, c.sendSeq
	t.Src = 0 // the interface puts its own
	cons, acks := c.cons, c.acks
	c.mu.Unlock()
	frame := tunnellingRequest(ch, seq, encodeCEMI(cemiLDataReq, t))
	// Stale confirmations of an earlier telegram are of no use.
	for len(cons) > 0 {
		<-cons
	}
	acked := false
	for attempt := 0; attempt < 2 && !acked; attempt++ {
		if _, err := conn.Write(frame); err != nil {
			return err
		}
		deadline := time.After(c.cfg.Timeout / 2)
	wait:
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case a := <-acks:
				if a.seq != seq {
					continue
				}
				if a.status != 0 {
					return fmt.Errorf("knx: the interface refused the telegram (status 0x%02x)", a.status)
				}
				acked = true
				break wait
			case <-deadline:
				break wait
			}
		}
	}
	if !acked {
		return errors.New("knx: the interface did not acknowledge the telegram")
	}
	c.mu.Lock()
	c.sendSeq++
	c.mu.Unlock()
	deadline := time.After(c.cfg.Timeout * 2)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case f := <-cons:
			if f.Telegram.Dst != t.Dst {
				continue
			}
			if f.Failed {
				return fmt.Errorf("knx: the bus did not take the telegram to %s (no device acknowledged it)", t.Dst)
			}
			return nil
		case <-deadline:
			return fmt.Errorf("knx: no confirmation from the bus for %s", t.Dst)
		}
	}
}

// ---------------------------------------------------------------------------
// Routing
// ---------------------------------------------------------------------------

func (c *Client) runRouting(ctx context.Context) error {
	group, err := net.ResolveUDPAddr("udp4", c.cfg.Multicast)
	if err != nil {
		return err
	}
	var ifi *net.Interface
	if c.cfg.LocalAddr != "" {
		ifi = interfaceOf(c.cfg.LocalAddr)
	}
	listen, err := net.ListenMulticastUDP("udp4", ifi, group)
	if err != nil {
		return err
	}
	defer func() { _ = listen.Close() }()
	send, err := net.DialUDP("udp4", nil, group)
	if err != nil {
		return err
	}
	defer func() { _ = send.Close() }()
	c.mu.Lock()
	c.conn, c.remote, c.addr = send, group, c.cfg.Individual
	c.mu.Unlock()
	c.setUp(true, nil)
	go func() {
		<-ctx.Done()
		_ = listen.Close()
	}()
	buf := make([]byte, 1024)
	for {
		n, _, err := listen.ReadFromUDP(buf)
		if err != nil {
			return err
		}
		svc, body, err := parseKNXIP(append([]byte(nil), buf[:n]...))
		if err != nil || svc != svcRoutingIndication {
			continue
		}
		f, ok, err := decodeCEMI(body)
		if err != nil || !ok || f.Telegram.Src == c.cfg.Individual {
			continue // our own, looped back
		}
		if c.OnTelegram != nil {
			c.OnTelegram(f.Telegram)
		}
	}
}

func (c *Client) sendRouting(conn *net.UDPConn, t *Telegram) error {
	t.Src = c.cfg.Individual
	_, err := conn.Write(routingIndication(encodeCEMI(cemiLDataInd, t)))
	return err
}

// interfaceOf is the network interface holding addr, or nil.
func interfaceOf(addr string) *net.Interface {
	host := addr
	if h, _, err := net.SplitHostPort(addr); err == nil {
		host = h
	}
	ip := net.ParseIP(host)
	ifs, _ := net.Interfaces()
	for i := range ifs {
		addrs, _ := ifs[i].Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
				return &ifs[i]
			}
		}
	}
	return nil
}

func withPort(s string) string {
	if _, _, err := net.SplitHostPort(s); err == nil {
		return s
	}
	return net.JoinHostPort(s, "3671")
}

func withPort0(s string) string {
	if _, _, err := net.SplitHostPort(s); err == nil {
		return s
	}
	return net.JoinHostPort(s, "0")
}
