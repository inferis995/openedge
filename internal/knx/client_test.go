package knx

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/knx/knxtest"
)

// iface is a KNX IP interface with the faults of the real ones. It keeps the
// rules of the specification and reads the frames by itself, byte by byte:
// whatever the client gets wrong is an error of the test.
type iface struct {
	t             *testing.T
	control, data *net.UDPConn // the same one, or two
	client        *net.UDPAddr

	mu       sync.Mutex
	nat      bool   // there is a translation of addresses in between
	refuse   byte   // the answer to a connect request
	state    byte   // the answer to a connection state request
	deaf     bool   // it answers nothing any more
	silent   bool   // it confirms nothing
	negative bool   // no device takes the telegrams
	noAcks   int    // how many acknowledgements get lost
	first    []byte // a cEMI frame sent as soon as there is a tunnel
	expected byte   // the sequence number of the client's next request
	sequence byte   // that of its own next one

	bus     [][]byte // the cEMI frames that went out on the bus
	seen    []string // the services the client asked for, in order
	acked   []byte   // the sequence numbers the client acknowledged
	changed chan struct{}
}

func newInterface(t *testing.T, twoEndpoints bool) *iface {
	t.Helper()
	listen := func() *net.UDPConn {
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	i := &iface{t: t, control: listen(), changed: make(chan struct{}, 1)}
	i.data = i.control
	if twoEndpoints {
		i.data = listen()
		go i.serve(i.data)
	}
	go i.serve(i.control)
	return i
}

func (i *iface) config() *Config {
	return &Config{Address: i.control.LocalAddr().String(), Telegrams: 1000}
}

func (i *iface) serve(c *net.UDPConn) {
	buf := make([]byte, 1500)
	for {
		n, from, err := c.ReadFromUDP(buf)
		if err != nil {
			return
		}
		i.mu.Lock()
		if !i.deaf {
			i.take(c, from, slices.Clone(buf[:n]))
		}
		i.mu.Unlock()
		select {
		case i.changed <- struct{}{}:
		default:
		}
	}
}

//nolint:gocyclo // one case for each service
func (i *iface) take(c *net.UDPConn, from *net.UDPAddr, b []byte) {
	if len(b) < 6 || b[0] != 6 || b[1] != 0x10 || int(b[4])<<8|int(b[5]) != len(b) {
		i.t.Errorf("not a KNXnet/IP frame: %x", b)
		return
	}
	body := b[6:]
	endpoint := func(b []byte) {
		if i.nat {
			if !bytes.Equal(b, []byte{8, 1, 0, 0, 0, 0, 0, 0}) {
				i.t.Errorf("the endpoint %x means nothing on the other side of a NAT", b)
			}
			return
		}
		if len(b) != 8 || b[0] != 8 || b[1] != 1 || !net.IP(b[2:6]).Equal(from.IP) || int(b[6])<<8|int(b[7]) != from.Port {
			i.t.Errorf("the endpoint %x is not %s, that the request comes from", b, from)
		}
	}
	onData := func() {
		if c != i.data {
			i.t.Errorf("%x is of the tunnel, and came to the control endpoint", b)
		}
	}
	switch service := int(b[2])<<8 | int(b[3]); service {
	case 0x0205:
		i.seen = append(i.seen, "connect")
		endpoint(body[:8])
		endpoint(body[8:16])
		if !bytes.Equal(body[16:], []byte{4, 4, 2, 0}) {
			i.t.Errorf("not a link layer tunnel: %x", body[16:])
		}
		i.client, i.expected, i.sequence = from, 0, 0
		if i.refuse != 0 {
			i.send(i.control, 0x0206, []byte{0, i.refuse})
			return
		}
		at := i.data.LocalAddr().(*net.UDPAddr)
		if i.nat {
			at = &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 3671} // as it calls itself, unreachable from here
		}
		answer := append([]byte{7, 0, 8, 1}, at.IP.To4()...)
		i.send(i.control, 0x0206, append(binary.BigEndian.AppendUint16(answer, uint16(at.Port)), 4, 4, 0x11, 0xFA))
		if i.first != nil {
			i.tunneled(i.first)
		}
	case 0x0207, 0x0209:
		i.seen = append(i.seen, map[int]string{0x0207: "state", 0x0209: "disconnect"}[service])
		if len(body) != 10 || body[0] != 7 || body[1] != 0 {
			i.t.Errorf("a request of another tunnel: %x", body)
			return
		}
		endpoint(body[2:])
		status := byte(0)
		if service == 0x0207 {
			status = i.state
		}
		i.send(i.control, service+1, []byte{7, status})
	case 0x020A:
		i.seen = append(i.seen, "disconnected")
	case 0x0420:
		i.seen = append(i.seen, fmt.Sprint("request ", body[2]))
		onData()
		i.request(body)
	case 0x0421:
		onData()
		if len(body) != 4 || body[0] != 4 || body[1] != 7 || body[3] != 0 {
			i.t.Errorf("not an acknowledgement: %x", body)
		}
		i.acked = append(i.acked, body[2])
	default:
		i.t.Errorf("a service nobody asked for: %x", b)
	}
}

func (i *iface) request(body []byte) {
	if len(body) < 5 || body[0] != 4 || body[1] != 7 || body[3] != 0 {
		i.t.Errorf("not a request of this tunnel: %x", body)
		return
	}
	seq := body[2]
	if seq != i.expected && seq != i.expected-1 {
		i.t.Errorf("the request %d, and %d was expected", seq, i.expected)
		return
	}
	if i.noAcks > 0 {
		i.noAcks--
	} else {
		i.send(i.data, 0x0421, []byte{4, 7, seq, 0})
	}
	if seq != i.expected {
		return // a repetition
	}
	i.expected++
	frame := body[4:]
	if frame[0] != 0x11 || frame[1] != 0 || frame[2]&0x80 == 0 || frame[3]&0x80 == 0 || int(frame[8])+10 != len(frame) {
		i.t.Errorf("not an L_Data.req to a group: %x", frame)
	}
	i.bus = append(i.bus, frame)
	if i.silent {
		return
	}
	con := slices.Clone(frame)
	con[0], con[4], con[5] = 0x2E, 0x11, 0xFA
	if i.negative {
		con[2] |= 1
	}
	i.tunneled(con)
}

// tunneled sends the client a cEMI frame, as the next one.
func (i *iface) tunneled(cemi []byte) {
	i.send(i.data, 0x0420, append([]byte{4, 7, i.sequence, 0}, cemi...))
	i.sequence++
}

func (i *iface) send(c *net.UDPConn, service int, body []byte) {
	b := append([]byte{6, 0x10, byte(service >> 8), byte(service), 0, byte(6 + len(body))}, body...)
	_, _ = c.WriteToUDP(b, i.client)
}

func (i *iface) set(fn func()) {
	i.mu.Lock()
	defer i.mu.Unlock()
	fn()
}

// wait waits until something is true of the interface.
func (i *iface) wait(what string, ok func() bool) {
	i.t.Helper()
	end := time.After(5 * time.Second)
	for {
		i.mu.Lock()
		done := ok()
		seen := slices.Clone(i.seen)
		i.mu.Unlock()
		if done {
			return
		}
		select {
		case <-i.changed:
		case <-end:
			i.t.Fatalf("%s: never; the interface saw %v", what, seen)
		}
	}
}

func count(list []string, s string) (n int) {
	for _, x := range list {
		if x == s {
			n++
		}
	}
	return n
}

// ear keeps what a client hears.
type ear chan Telegram

func (e ear) hear(t *Telegram) { e <- *t }

func (e ear) next(t *testing.T) Telegram {
	t.Helper()
	select {
	case tg := <-e:
		return tg
	case <-time.After(5 * time.Second):
		t.Fatal("nothing is heard")
		return Telegram{}
	}
}

// dial connects with the times of the specification divided by ten.
func dial(t *testing.T, cfg *Config, e ear) *Client {
	t.Helper()
	c, err := Dial(t.Context(), cfg, e.hear)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func faster(t *testing.T) {
	old := []time.Duration{connectTimeout, heartbeatEvery, stateTimeout, ackTimeout, confirmTimeout}
	connectTimeout, heartbeatEvery, stateTimeout, ackTimeout, confirmTimeout = time.Second, 200*time.Millisecond, 100*time.Millisecond, 100*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() {
		connectTimeout, heartbeatEvery, stateTimeout, ackTimeout, confirmTimeout = old[0], old[1], old[2], old[3], old[4]
	})
}

var write = Telegram{Dst: 0x0A03, APCI: APCIWrite, Payload: Payload{Data: []byte{0x0C, 0x33}}}

func TestLostAcknowledgement(t *testing.T) {
	faster(t)
	i := newInterface(t, false)
	c := dial(t, i.config(), make(ear, 8))
	// One is lost: the same request is repeated, and the bus has it once.
	i.set(func() { i.noAcks = 1 })
	for range 2 {
		if err := c.Send(t.Context(), &write); err != nil {
			t.Fatal(err)
		}
	}
	i.set(func() {
		if len(i.bus) != 2 || hex.EncodeToString(i.bus[0]) != "1100bce000000a030300800c33" || count(i.seen, "request 0") != 2 || count(i.seen, "request 1") != 1 {
			t.Errorf("the bus had %x, the interface saw %v", i.bus, i.seen)
		}
		i.noAcks = 2
	})
	// Two: nobody knows any more which number is the next, and the tunnel is
	// over. The next telegram used to be taken for a repetition, and lost.
	if err := c.Send(t.Context(), &write); err == nil || c.Err() == nil {
		t.Errorf("without acknowledgements: %v, the connection %v", err, c.Err())
	}
	i.wait("a disconnect request", func() bool { return count(i.seen, "disconnect") == 1 })
}

func TestTelegramsReceived(t *testing.T) {
	i := newInterface(t, true)
	e := make(ear, 600)
	c := dial(t, i.config(), e)
	from := func(n byte) []byte { return []byte{0x29, 0, 0xBC, 0xE0, 0x11, 0x0A, 0x0A, 0x03, 1, 0, 0x80 | n} }
	i.set(func() {
		i.tunneled(from(1))
		i.sequence-- // its acknowledgement was lost: it comes again
		i.tunneled(from(1))
		i.sequence++ // one got lost: this one is not the next
		i.tunneled(from(3))
		i.sequence -= 2
		i.tunneled(from(2))
		i.tunneled(from(3))
	})
	for want := byte(1); want <= 3; want++ {
		if tg := e.next(t); tg.Payload.Bits != want || tg.Src.String() != "1.1.10" || tg.Dst.String() != "1/2/3" || tg.APCI != APCIWrite {
			t.Errorf("heard %+v, want %d", tg, want)
		}
	}
	i.wait("the acknowledgements", func() bool { return len(i.acked) == 4 })
	i.set(func() {
		if !slices.Equal(i.acked, []byte{0, 0, 1, 2}) {
			t.Errorf("acknowledged %v", i.acked)
		}
		// The numbers start again from 0 after 255.
		for range 300 {
			i.tunneled(from(9))
			time.Sleep(100 * time.Microsecond)
		}
	})
	for range 300 {
		e.next(t)
	}
	for range 300 {
		if err := c.Send(t.Context(), &write); err != nil {
			t.Fatal(err)
		}
	}
	// Additional information, a telegram to a device, a service that is not of
	// the groups, an empty frame: none is a value, none ends the connection.
	i.set(func() {
		i.tunneled(append([]byte{0x29, 4, 3, 2, 0, 0}, from(5)[2:]...))
		i.tunneled([]byte{0x29, 0, 0xB0, 0x60, 0x11, 0x0A, 0x11, 0xFA, 0, 0x80})
		i.tunneled([]byte{0x29, 0, 0xBC, 0xE0, 0x11, 0x0A, 0x0A, 0x03, 1, 2, 0x80})
		i.tunneled([]byte{0x29})
		i.tunneled(nil)
		i.tunneled(from(6))
	})
	if a, b := e.next(t), e.next(t); a.Payload.Bits != 5 || b.Payload.Bits != 6 {
		t.Errorf("heard %+v and %+v", a, b)
	}
}

func TestRouteBack(t *testing.T) {
	i := newInterface(t, false)
	i.set(func() { i.nat = true })
	cfg := i.config()
	cfg.RouteBack = true
	c := dial(t, cfg, make(ear, 1))
	if err := c.Send(t.Context(), &write); err != nil {
		t.Error(err)
	}
}

// A device can speak in the instant the tunnel opens.
func TestFirstTelegram(t *testing.T) {
	i := newInterface(t, false)
	e := make(ear, 8)
	i.set(func() { i.first = []byte{0x29, 0, 0xBC, 0xE0, 0x11, 0x0A, 0x0A, 0x03, 1, 0, 0x81} })
	dial(t, i.config(), e)
	if tg := e.next(t); tg.Payload.Bits != 1 {
		t.Errorf("heard %+v", tg)
	}
}

func TestRefusedTunnel(t *testing.T) {
	faster(t)
	i := newInterface(t, false)
	refused := func(want string) {
		t.Helper()
		c, err := Dial(t.Context(), i.config(), make(ear, 1).hear)
		if err == nil {
			c.Close()
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
	i.set(func() { i.refuse = 0x24 })
	refused("no free tunnel")
	i.set(func() { i.refuse, i.state = 0, 0x27 })
	refused("not connected to the KNX bus")
	i.wait("a disconnect request", func() bool { return count(i.seen, "disconnect") == 1 })
	i.set(func() { i.deaf = true })
	refused("does not answer")
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := Dial(ctx, i.config(), make(ear, 1).hear); err == nil || ctx.Err() == nil {
		t.Errorf("cancelled: %v", err)
	}
}

func TestTunnelOver(t *testing.T) {
	faster(t)
	over := func(c *Client, want string) {
		t.Helper()
		select {
		case <-c.Done():
			if err := c.Err(); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%v, want %q", err, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("the connection goes on, want %q", want)
		}
		if err := c.Send(t.Context(), &write); err == nil {
			t.Error("a telegram sent without a connection")
		}
	}
	i := newInterface(t, false)
	c := dial(t, i.config(), make(ear, 1))
	i.set(func() { i.send(i.control, 0x0209, append([]byte{7, 0}, hpai(i.control.LocalAddr().(*net.UDPAddr))...)) })
	over(c, "closed the tunnel")
	i.wait("the answer to it", func() bool { return count(i.seen, "disconnected") == 1 })

	// The heartbeat: an error is final, a silence is asked about three times
	// more.
	c = dial(t, i.config(), make(ear, 1))
	i.wait("a heartbeat", func() bool { return count(i.seen, "state") >= 3 })
	i.set(func() { i.state = 0x21 })
	over(c, "does not know this tunnel")
	i.set(func() { i.state = 0 })
	c = dial(t, i.config(), make(ear, 1))
	i.set(func() { i.deaf = true })
	start := time.Now()
	over(c, "does not answer any more")
	if took := time.Since(start); took < 400*time.Millisecond {
		t.Errorf("given up after %s: before four answers were missing", took)
	}
}

func TestConfirmation(t *testing.T) {
	faster(t)
	i := newInterface(t, false)
	c := dial(t, i.config(), make(ear, 1))
	i.set(func() { i.negative = true })
	if err := c.Send(t.Context(), &write); err == nil || !strings.Contains(err.Error(), "no device on the bus took the telegram to 1/2/3") {
		t.Errorf("%v", err)
	}
	i.set(func() { i.negative, i.silent = false, true })
	if err := c.Send(t.Context(), &write); err == nil || !strings.Contains(err.Error(), "does not confirm") {
		t.Errorf("%v", err)
	}
	i.set(func() { i.silent = false })
	if err := c.Send(t.Context(), &write); err != nil {
		t.Error(err)
	}
}

func TestPace(t *testing.T) {
	i := newInterface(t, false)
	cfg := i.config()
	cfg.Telegrams = 50
	c := dial(t, cfg, make(ear, 1))
	start := time.Now()
	for range 6 { // the answers are telegrams too: 10 for 5 reads
		if err := c.Send(t.Context(), &Telegram{Dst: 0x0A03, APCI: APCIRead}); err != nil {
			t.Fatal(err)
		}
	}
	if took := time.Since(start); took < 200*time.Millisecond || took > time.Second {
		t.Errorf("5 reads at 50 telegrams a second took %s", took)
	}
	i.set(func() {
		if got := hex.EncodeToString(i.bus[0]); got != "1100bce000000a03010000" {
			t.Errorf("a read is %s", got)
		}
	})
}

func TestRouting(t *testing.T) {
	port := newInterface(t, false).control.LocalAddr().(*net.UDPAddr).Port + 1
	cfg := func(address string) *Config {
		a, _ := ParseIndividualAddress(address)
		return &Config{Routing: true, Multicast: fmt.Sprintf("224.0.23.12:%d", port), Individual: a, Telegrams: 1000, Local: net.IPv4(127, 0, 0, 1).To4()}
	}
	e, f := make(ear, 8), make(ear, 8)
	a, err := Dial(t.Context(), cfg("1.1.1"), e.hear)
	if err != nil {
		t.Skip("no multicast here: ", err)
	}
	defer a.Close()
	b := dial(t, cfg("1.1.2"), f)
	if err := a.Send(t.Context(), &write); err != nil {
		t.Skip("no multicast here: ", err)
	}
	if tg := f.next(t); tg.Src.String() != "1.1.1" || tg.Dst != write.Dst || !same(tg.Payload, write.Payload) {
		t.Errorf("heard %+v", tg)
	}
	// A router that cannot keep up asks for silence.
	busy := knxipFrame(svcRoutingBusy, []byte{6, 0, 0x01, 0x2C, 0, 0})
	if _, err := b.sender.Write(busy); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	if err := a.Send(t.Context(), &write); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took < 200*time.Millisecond {
		t.Errorf("a telegram went out %s after the request for silence", took)
	}
	select {
	case tg := <-e:
		t.Errorf("its own telegram came back: %+v", tg)
	default:
	}
	wrong := cfg("1.1.3")
	wrong.Local = net.IPv4(192, 0, 2, 1).To4()
	if _, err := Dial(t.Context(), wrong, e.hear); err == nil || !strings.Contains(err.Error(), "local_ip") {
		t.Errorf("an address of another machine: %v", err)
	}
}

const router = `
import asyncio, sys
from xknx import XKNX
from xknx.devices import ExposeSensor
from xknx.io import ConnectionConfig, ConnectionType
async def main():
    x = XKNX(telegram_received_cb=lambda t: print(t.source_address, t.destination_address, t.payload, flush=True),
        connection_config=ConnectionConfig(connection_type=ConnectionType.ROUTING, individual_address="1.1.10", local_ip="127.0.0.1", multicast_port=int(sys.argv[1])))
    sensor = ExposeSensor(x, name="temperature", group_address="1/1/1", value_type="temperature", respond_to_read=True)
    x.devices.async_add(sensor)
    await x.start()
    await sensor.set(21.5)
    await asyncio.Future()
asyncio.run(main())
`

// A device of xknx on the multicast group: it answers a read, and has what is
// written.
func TestRoutingAgainstXKNX(t *testing.T) {
	port := newInterface(t, false).control.LocalAddr().(*net.UDPAddr).Port + 1
	e := make(ear, 8)
	c, err := Dial(t.Context(), &Config{Routing: true, Multicast: fmt.Sprintf("224.0.23.12:%d", port), Individual: 0x1101, Telegrams: 1000, Local: net.IPv4(127, 0, 0, 1).To4()}, e.hear)
	if err != nil {
		t.Skip("no multicast here: ", err)
	}
	defer c.Close()
	cmd := exec.CommandContext(t.Context(), knxtest.Python(t), "-c", router, fmt.Sprint(port))
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	value := func(apci int) {
		t.Helper()
		tg := e.next(t)
		if v, err := (DPT{9, 1}).Decode(tg.Payload); v != 21.5 || tg.APCI != apci || tg.Dst.String() != "1/1/1" || tg.Src.String() != "1.1.10" {
			t.Errorf("the temperature is %v %v, from %+v", v, err, tg)
		}
	}
	value(APCIWrite) // as it starts
	if err := c.Send(t.Context(), &Telegram{Dst: 0x0901, APCI: APCIRead}); err != nil {
		t.Fatal(err)
	}
	value(APCIResponse)
	if err := c.Send(t.Context(), &write); err != nil {
		t.Fatal(err)
	}
	for lines := bufio.NewScanner(out); lines.Scan(); {
		if line := lines.Text(); strings.HasPrefix(line, "1.1.1 1/2/3") {
			if !strings.Contains(line, "GroupValueWrite") || !strings.Contains(line, "[0xc,0x33]") {
				t.Errorf("xknx has %s", line)
			}
			return
		}
	}
	t.Error("xknx did not have the write")
}

func TestShortFrames(t *testing.T) {
	for n := range 14 {
		body := []byte{7, 0, 8, 1, 127, 0, 0, 1, 1, 2, 4, 4, 0x11, 0xFA}[:n]
		if _, err := parseConnectResponse(body); err == nil {
			t.Errorf("a connect response of %d bytes accepted", n)
		}
	}
	for _, s := range []string{"", "0610", "061002060014", "0610020600ff07", "051002060006"} {
		raw, _ := hex.DecodeString(s)
		if _, _, err := parseKNXIP(raw); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}

// Against xknx, an implementation that is not ours.
func TestTunnelAgainstXKNX(t *testing.T) {
	s := knxtest.Start(t, knxtest.Points{"1/1/1": {"9.001", 21.5}, "1/2/1": {"1.001", false}, "1/2/0": {"1.001", false}, "1/4/1": {"14.056", 0}},
		map[string]string{"1/2/0": "1/2/1"})
	e := make(ear, 8)
	c := dial(t, &Config{Address: fmt.Sprintf("%s:%d", s.Host, s.Port), Telegrams: 40}, e)
	if err := c.Send(t.Context(), &Telegram{Dst: 0x0901, APCI: APCIRead}); err != nil {
		t.Fatal(err)
	}
	tg := e.next(t)
	if v, err := (DPT{9, 1}).Decode(tg.Payload); v != 21.5 || tg.APCI != APCIResponse || tg.Dst.String() != "1/1/1" || tg.Src.String() != "1.1.10" {
		t.Errorf("the temperature is %v %v, from %+v", v, err, tg)
	}
	s.Set("1/4/1", 2500.25)
	tg = e.next(t)
	if v, err := (DPT{14, 56}).Decode(tg.Payload); v != float32(2500.25) || tg.APCI != APCIWrite {
		t.Errorf("the power is %v %v, from %+v", v, err, tg)
	}
	if err := c.Send(t.Context(), &Telegram{Dst: 0x0A00, APCI: APCIWrite, Payload: bits(1)}); err != nil {
		t.Fatal(err)
	}
	if tg = e.next(t); tg.Dst.String() != "1/2/1" || !same(tg.Payload, bits(1)) {
		t.Errorf("the light's status: %+v", tg)
	}
	c.Close()
	if st := s.State(); st.Values["1/2/0"] != true || st.Connected {
		t.Errorf("the bus holds %v, connected %v", st.Values, st.Connected)
	}
}
