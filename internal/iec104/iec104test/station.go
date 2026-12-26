// Package iec104test is a controlled station for the tests: it speaks IEC
// 60870-5-104 byte by byte, without internal/iec104, checks what the
// controlling station does, and can be told to do what a real one does on a bad
// day. Test code only.
package iec104test

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"
)

// Object is an information object: its address and its elements as they travel.
type Object struct {
	IOA     int
	Element []byte
}

// Point is what the station answers an interrogation with.
type Point struct {
	Type, CA int
	Object
}

// Command is an activation the station received.
type Command struct {
	Type, CA, IOA, Originator int
	Element                   []byte
}

// Station is a controlled station listening on one or more addresses, all of
// one redundancy group.
type Station struct {
	t testing.TB

	mu       sync.Mutex
	ls       []net.Listener
	conns    map[*conn]bool
	points   []Point
	queue    [][]byte // ASDUs to send, or sent and not acknowledged
	commands []Command
	selected *Command
	history  []string // what happened, in short: "started 0", "test 1", "GI 1", "clock 1"
	b        Behavior
}

// Behavior is what a station can do differently. The zero value is a station
// that follows the standard.
type Behavior struct {
	K             int             // how many I-frames it sends without an acknowledgement (12)
	NoStart       bool            // it does not confirm STARTDT
	Early         bool            // it sends the end of its initialization instead
	NoTermination bool            // it never says that it finished
	Mute          map[int]bool    // types it does not answer at all
	Refuse        map[int]int     // types it answers with this cause, negative
	NoAck         bool            // it does not acknowledge
	FailCommand   bool            // it accepts a command, and ends it with a negative termination
	Return        func(c Command) // called when a command is executed, before its termination
	Direct        bool            // commands are executed without a select, and a select is refused
	NoTest        bool            // it does not answer a test frame
}

// New starts a station with so many addresses.
func New(t testing.TB, addresses int, points ...Point) *Station {
	t.Helper()
	s := &Station{t: t, conns: map[*conn]bool{}, points: points}
	for range addresses {
		l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		s.ls = append(s.ls, l)
		go s.serve(l, len(s.ls)-1)
	}
	t.Cleanup(func() {
		for i := range s.ls {
			s.Down(i)
		}
	})
	return s
}

// Port is where an address listens.
func (s *Station) Port(i int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ls[i].Addr().(*net.TCPAddr).Port
}

// Down takes an address off the network, with its connections.
func (s *Station) Down(i int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.ls[i].Close()
	for c := range s.conns {
		if c.address == i {
			_ = c.Close()
			delete(s.conns, c)
		}
	}
}

// Up brings an address back, on the same port.
func (s *Station) Up(i int) {
	s.t.Helper()
	l, err := (&net.ListenConfig{}).Listen(s.t.Context(), "tcp", "127.0.0.1:"+strconv.Itoa(s.Port(i)))
	if err != nil {
		s.t.Fatal(err)
	}
	s.mu.Lock()
	s.ls[i] = l
	s.mu.Unlock()
	go s.serve(l, i)
}

// Behave changes how the station behaves.
func (s *Station) Behave(fn func(b *Behavior)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.b)
}

// Set changes the value of a point, without saying so.
func (s *Station) Set(typ, ca, ioa int, element []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.points = slices.DeleteFunc(s.points, func(p Point) bool { return p.CA == ca && p.IOA == ioa })
	s.points = append(s.points, Point{typ, ca, Object{ioa, element}})
}

// Send sends an ASDU by itself, or keeps it until there is a connection.
func (s *Station) Send(typ, cause, ca int, objects ...Object) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queue = append(s.queue, asdu(typ, cause, 0, ca, objects...))
	s.flush()
}

// Raw sends bytes that may be no ASDU at all.
func (s *Station) Raw(b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queue = append(s.queue, b)
	s.flush()
}

// Commands are the commands received, selects included.
func (s *Station) Commands() []Command {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.commands)
}

// Count is how many times something happened: "connected 0", "started 0", "test 1",
// "GI 1", "CI 1", "clock 1", "muted 100", "stopped 0".
func (s *Station) Count(what string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, h := range s.history {
		if h == what {
			n++
		}
	}
	return n
}

// Waiting is how many ASDUs were not acknowledged yet.
func (s *Station) Waiting() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.queue)
}

func asdu(typ, cause, originator, ca int, objects ...Object) []byte {
	b := []byte{byte(typ), byte(len(objects)), byte(cause), byte(originator), byte(ca), byte(ca >> 8)}
	for _, o := range objects {
		b = append(b, byte(o.IOA), byte(o.IOA>>8), byte(o.IOA>>16))
		b = append(b, o.Element...)
	}
	return b
}

// conn is a connection as the controlled station sees it.
type conn struct {
	net.Conn
	address int
	started bool
	sent    int // I-frames of the queue sent on this connection and not acknowledged
	ns, nr  int
}

func (s *Station) serve(l net.Listener, address int) {
	for {
		nc, err := l.Accept()
		if err != nil {
			return
		}
		c := &conn{Conn: nc, address: address}
		s.mu.Lock()
		s.conns[c] = true
		s.note("connected %d", address)
		s.mu.Unlock()
		go func() {
			err := s.converse(c)
			s.mu.Lock()
			delete(s.conns, c)
			s.mu.Unlock()
			_ = nc.Close()
			if err != nil {
				s.t.Errorf("the controlling station does not follow the standard: %v", err)
			}
		}()
	}
}

// converse returns an error for what the standard forbids.
func (s *Station) converse(c *conn) error {
	for {
		head := make([]byte, 2)
		if _, err := io.ReadFull(c, head); err != nil {
			return nil //nolint:nilerr // the controlling station went away
		}
		if head[0] != 0x68 || head[1] < 4 || head[1] > 253 {
			return fmt.Errorf("a frame begins %x", head)
		}
		b := make([]byte, head[1])
		if _, err := io.ReadFull(c, b); err != nil {
			return nil //nolint:nilerr // the controlling station went away
		}
		s.mu.Lock()
		err := s.frame(c, b)
		s.mu.Unlock()
		if err != nil {
			return err
		}
	}
}

func (s *Station) note(format string, args ...interface{}) {
	s.history = append(s.history, fmt.Sprintf(format, args...))
}

// frame answers one message of the driver.
//
//nolint:gocyclo // one case for each message of the protocol
func (s *Station) frame(c *conn, b []byte) error {
	received := (int(b[2]) | int(b[3])<<8) >> 1
	switch {
	case b[0] == 0x07:
		if s.b.Early {
			s.write(c, 0, 0, 0, 0, asdu(70, 4, 0, 1, Object{0, []byte{0}})...)
		}
		if s.b.NoStart || s.b.Early {
			return nil
		}
		for o := range s.conns {
			if o.started && o != c { // unless its end is on its way
				time.AfterFunc(time.Second, func() {
					s.mu.Lock()
					defer s.mu.Unlock()
					if s.conns[o] && s.conns[c] && o.started && c.started {
						s.t.Error("data transfer is started on two connections of the group")
					}
				})
			}
		}
		c.started = true
		s.note("started %d", c.address)
		s.write(c, 0x0b, 0, 0, 0)
		s.flush()
	case b[0] == 0x13:
		c.started = false
		s.note("stopped %d", c.address)
		s.write(c, 0x23, 0, 0, 0)
	case b[0] == 0x43:
		s.note("test %d", c.address)
		if !s.b.NoTest {
			s.write(c, 0x83, 0, 0, 0)
		}
	case b[0]&3 == 3:
		return fmt.Errorf("the U-frame %x", b)
	case b[0] == 1:
		return s.acknowledged(c, received)
	case b[0]&1 == 0:
		if !c.started {
			return fmt.Errorf("an I-frame on a connection where data transfer is not started")
		}
		if ns := (int(b[0]) | int(b[1])<<8) >> 1; ns != c.nr {
			return fmt.Errorf("N(S) %d, expected %d", ns, c.nr)
		}
		c.nr++
		if err := s.acknowledged(c, received); err != nil {
			return err
		}
		if !s.b.NoAck {
			s.write(c, 1, 0, byte(c.nr<<1), byte(c.nr>>7))
		}
		return s.activation(c, b[4:])
	}
	return nil
}

func (s *Station) acknowledged(c *conn, nr int) error {
	n := nr - (c.ns - c.sent)
	if n < 0 || n > c.sent {
		return fmt.Errorf("N(R) %d with %d sent, %d of them acknowledged", nr, c.ns, c.ns-c.sent)
	}
	c.sent -= n
	s.queue = s.queue[n:]
	s.flush()
	return nil
}

// flush sends what is in the queue, k at a time.
func (s *Station) flush() {
	k := s.b.K
	if k == 0 {
		k = 12
	}
	for c := range s.conns {
		for c.started && c.sent < k && c.sent < len(s.queue) {
			s.write(c, byte(c.ns<<1), byte(c.ns>>7), byte(c.nr<<1), byte(c.nr>>7), s.queue[c.sent]...)
			c.ns++
			c.sent++
		}
	}
}

func (s *Station) write(c *conn, a, b, d, e byte, asdu ...byte) {
	_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, _ = c.Write(append([]byte{0x68, byte(4 + len(asdu)), a, b, d, e}, asdu...))
}

// lengths are the sizes of the elements of what the station takes.
var lengths = map[int]int{45: 1, 46: 1, 47: 1, 48: 3, 49: 3, 50: 5, 51: 4, 100: 1, 101: 1, 103: 7}

// activation takes an ASDU of the controlling station.
//
//nolint:gocyclo // one type after the other
func (s *Station) activation(c *conn, b []byte) error {
	if len(b) < 9 || b[1] != 1 {
		return fmt.Errorf("an ASDU of %d bytes for %d objects", len(b), b[1])
	}
	q := Command{Type: int(b[0]), Originator: int(b[3]), CA: int(binary.LittleEndian.Uint16(b[4:])),
		IOA: int(b[6]) | int(b[7])<<8 | int(b[8])<<16, Element: b[9:]}
	if b[2] != 6 || len(q.Element) != lengths[q.Type] {
		return fmt.Errorf("type %d with cause %d and %d bytes", q.Type, b[2], len(q.Element))
	}
	answer := func(cause int) {
		s.queue = append(s.queue, asdu(q.Type, cause, q.Originator, q.CA, Object{q.IOA, q.Element}))
	}
	defer s.flush()
	const negative = 0x40
	if q.Type < 100 {
		s.commands = append(s.commands, q)
	}
	switch {
	case s.b.Mute[q.Type]:
		s.note("muted %d", q.Type)
		return nil
	case s.b.Refuse[q.Type] != 0:
		answer(s.b.Refuse[q.Type] | negative)
		return nil
	case !slices.ContainsFunc(s.points, func(p Point) bool { return p.CA == q.CA }):
		answer(46 | negative)
		return nil
	}
	switch q.Type {
	case 100, 101:
		if want := map[int]byte{100: 20, 101: 5}[q.Type]; q.Element[0] != want || q.IOA != 0 {
			return fmt.Errorf("interrogation %d with qualifier %d", q.Type, q.Element[0])
		}
		s.note("%s %d", map[int]string{100: "GI", 101: "CI"}[q.Type], q.CA)
		answer(7)
		for _, p := range s.points {
			if counter := p.Type == 15 || p.Type == 37; p.CA == q.CA && counter == (q.Type == 101) {
				s.queue = append(s.queue, asdu(p.Type, map[int]int{100: 20, 101: 37}[q.Type], 0, p.CA, p.Object))
			}
		}
	case 103:
		if got := Time(q.Element); time.Until(got).Abs() > 5*time.Second {
			return fmt.Errorf("the clock is set to %s", got)
		}
		s.note("clock %d", q.CA)
		answer(7)
		return nil
	default:
		if q.Type != 51 && q.Element[len(q.Element)-1]&0x80 != 0 { // select
			if s.b.Direct {
				answer(7 | negative)
				return nil
			}
			s.selected = &q
			answer(7)
			return nil
		}
		if sel := s.selected; q.Type != 51 && !s.b.Direct &&
			(sel == nil || sel.IOA != q.IOA || sel.Type != q.Type || !slices.Equal(sel.Element[:len(sel.Element)-1], q.Element[:len(q.Element)-1])) {
			answer(7 | negative)
			return nil
		}
		s.selected = nil
		answer(7)
		if s.b.FailCommand {
			answer(10 | negative)
			return nil
		}
		if s.b.Return != nil {
			s.b.Return(q)
		}
	}
	if !s.b.NoTermination {
		answer(10)
	}
	return nil
}

// Reply sends an ASDU from Behavior.Return, where the station is locked.
func (s *Station) Reply(typ, cause, ca int, objects ...Object) {
	s.queue = append(s.queue, asdu(typ, cause, 0, ca, objects...))
}

// Float is a short float and its quality descriptor.
func Float(v float32, quality byte) []byte {
	return append(binary.LittleEndian.AppendUint32(nil, math.Float32bits(v)), quality)
}

// Scaled is a scaled value and its quality descriptor.
func Scaled(v int16, quality byte) []byte {
	return append(binary.LittleEndian.AppendUint16(nil, uint16(v)), quality)
}

// Counter is a binary counter reading: the count, then sequence and flags.
func Counter(v int32, flags byte) []byte {
	return append(binary.LittleEndian.AppendUint32(nil, uint32(v)), flags)
}

// At adds to an element the time tag CP56Time2a, in UTC.
func At(element []byte, t time.Time, invalid bool) []byte {
	t = t.UTC()
	minute := byte(t.Minute())
	if invalid {
		minute |= 0x80
	}
	ms := t.Second()*1000 + t.Nanosecond()/1e6
	return append(slices.Clone(element), byte(ms), byte(ms>>8), minute, byte(t.Hour()), byte(t.Day()), byte(t.Month()), byte(t.Year()-2000))
}

// Time reads a time tag in UTC.
func Time(b []byte) time.Time {
	ms := int(b[0]) | int(b[1])<<8
	return time.Date(2000+int(b[6]), time.Month(b[5]&15), int(b[4]&31), int(b[3]&31), int(b[2]&63), ms/1000, ms%1000*1e6, time.UTC)
}
