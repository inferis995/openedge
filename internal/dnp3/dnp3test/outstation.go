// Package dnp3test is an outstation for the tests: it speaks DNP3 over TCP byte
// by byte, without internal/dnp3, checks what the master does, and can be told
// to do what a real one does on a bad day. Test code only.
package dnp3test

import (
	"bytes"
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

// Object is a point as it travels: its present value, or an event of it.
type Object struct {
	Group, Variation, Index int
	Data                    []byte
}

// Command is a control the outstation received.
type Command struct {
	Function string // select, operate, direct
	Object
}

// The internal indications an outstation can be made to show.
const (
	NeedTime = 0x0010
	Local    = 0x0020
	Restart  = 0x0080
	Overflow = 0x0800
)

// Behavior is what an outstation can do differently. The zero value is one
// that follows the standard, at link address 10, of the master 1.
type Behavior struct {
	Address       int           // its link address, if not 10
	PerFragment   int           // how many objects it puts in a fragment (100)
	Silent        map[byte]bool // functions it does not answer
	Outside       map[int]bool  // groups it does not send with class 0
	NoUnsolicited bool          // it cannot send events by itself
	NoLAN         bool          // it does not record the time it is told to
	NoLinkStatus  bool          // it does not say that it is there
	Status        byte          // of the commands, 0 when it carries them out
	Execute       func(c Command)
	LoseConfirms  int              // so many confirmations of its unsolicited responses are lost
	Late          bool             // it answers a poll with what it was asked before that
	Asked         func(group byte) // called when a read arrives, with its first group: what happens there goes before the answer
}

// Outstation is an outstation listening on a port.
type Outstation struct {
	t testing.TB

	mu       sync.Mutex
	l        net.Listener
	c        *conn // the last connection, or nil
	points   []Object
	events   []Object
	iin      uint16
	commands []Command
	history  []string // what happened, in short: see Count
	recorded bool     // the time of a message, for the clock
	b        Behavior
}

// New starts an outstation with some points.
func New(t testing.TB, points ...Object) *Outstation {
	t.Helper()
	o := &Outstation{t: t, points: points}
	o.listen("127.0.0.1:0")
	t.Cleanup(o.Down)
	return o
}

func (o *Outstation) listen(address string) {
	o.t.Helper()
	l, err := (&net.ListenConfig{}).Listen(o.t.Context(), "tcp", address)
	if err != nil {
		o.t.Fatal(err)
	}
	o.mu.Lock()
	o.l = l
	o.mu.Unlock()
	go o.serve(l)
}

// Port is where it listens.
func (o *Outstation) Port() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.l.Addr().(*net.TCPAddr).Port
}

// Down takes it off the network, with its connection.
func (o *Outstation) Down() {
	o.mu.Lock()
	defer o.mu.Unlock()
	_ = o.l.Close()
	if o.c != nil {
		_ = o.c.Close()
		o.c = nil
	}
}

// Up brings it back, on the same port.
func (o *Outstation) Up() {
	o.t.Helper()
	o.listen("127.0.0.1:" + strconv.Itoa(o.Port()))
}

// Behave changes how it behaves.
func (o *Outstation) Behave(fn func(b *Behavior)) {
	o.mu.Lock()
	defer o.mu.Unlock()
	fn(&o.b)
}

// Set changes the present value of a point, without saying so.
func (o *Outstation) Set(p Object) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.set(p)
}

func (o *Outstation) set(p Object) {
	o.points = slices.DeleteFunc(o.points, func(q Object) bool { return q.Group == p.Group && q.Index == p.Index })
	o.points = append(o.points, p)
}

// Happen records events, that go to the master when it asks or, if it allowed
// it, at once.
func (o *Outstation) Happen(events ...Object) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.events = append(o.events, events...)
	o.unsolicited(false)
}

// Indicate sets internal indications. A restart is also told at once, as an
// outstation that has restarted does.
func (o *Outstation) Indicate(iin uint16) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.iin |= iin
	if iin&Restart != 0 && o.c != nil {
		o.c.enabled = false
		o.unsolicited(true)
	}
}

// Raw sends bytes that may be no frame at all.
func (o *Outstation) Raw(b []byte) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.c != nil {
		o.c.put(b)
	}
}

// Commands are the controls received.
func (o *Outstation) Commands() []Command {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.commands)
}

// Count is how many times something happened: "connected", "integrity",
// "events", "read 30", "read 30/5", "enable", "disable", "restart cleared",
// "clock lan", "clock nonlan", "link status".
func (o *Outstation) Count(what string) int {
	n := 0
	for _, h := range o.History() {
		if h == what {
			n++
		}
	}
	return n
}

// History is all that happened.
func (o *Outstation) History() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.history)
}

// Waiting is how many events were not confirmed yet.
func (o *Outstation) Waiting() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.events)
}

func (o *Outstation) note(format string, args ...interface{}) {
	o.history = append(o.history, fmt.Sprintf(format, args...))
}

// fragment is a part of a response: its objects, and how many events they are.
type fragment struct {
	objects []byte
	events  int
}

// conn is a connection as the outstation sees it.
type conn struct {
	net.Conn
	segment  byte // of what it sends
	received byte // the next segment of the master, once one has come
	began    bool
	message  []byte

	waiting   []fragment // of an answer: the first one is sent, and waits to be confirmed
	seq       byte
	enabled   bool // unsolicited responses
	alone     *fragment
	aloneSeq  byte
	deferred  func() error // a read that waits for alone to be confirmed
	selected  *Command
	selectSeq byte
	previous  []fragment
}

func (c *conn) put(b []byte) {
	_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, _ = c.Write(b)
}

func (o *Outstation) serve(l net.Listener) {
	for {
		nc, err := l.Accept()
		if err != nil {
			return
		}
		c := &conn{Conn: nc}
		o.mu.Lock()
		o.c = c
		o.note("connected")
		o.mu.Unlock()
		go func() {
			err := o.converse(c)
			_ = nc.Close()
			o.mu.Lock()
			if o.c == c {
				o.c = nil
			}
			o.mu.Unlock()
			if err != nil {
				o.t.Errorf("the master does not follow the standard: %v", err)
			}
		}()
	}
}

// crc is CRC-16/DNP, a bit at a time.
func crc(b []byte) uint16 {
	c := uint16(0)
	for _, x := range b {
		c ^= uint16(x)
		for range 8 {
			if c&1 != 0 {
				c = c>>1 ^ 0xa6bc
			} else {
				c >>= 1
			}
		}
	}
	return ^c
}

// Frame is a link frame.
func Frame(control byte, dest, src int, data []byte) []byte {
	b := []byte{0x05, 0x64, byte(5 + len(data)), control, byte(dest), byte(dest >> 8), byte(src), byte(src >> 8)}
	b = binary.LittleEndian.AppendUint16(b, crc(b))
	for block := range slices.Chunk(data, 16) {
		b = append(b, block...)
		b = binary.LittleEndian.AppendUint16(b, crc(block))
	}
	return b
}

// converse returns an error for what the standard forbids.
func (o *Outstation) converse(c *conn) error {
	block := func(n int) ([]byte, error) {
		b := make([]byte, n+2)
		if _, err := io.ReadFull(c, b); err != nil {
			return nil, io.EOF
		}
		if crc(b[:n]) != binary.LittleEndian.Uint16(b[n:]) {
			return nil, fmt.Errorf("the CRC of %x", b)
		}
		return b[:n], nil
	}
	for {
		h, err := block(8)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if h[0] != 0x05 || h[1] != 0x64 || h[2] < 5 {
			return fmt.Errorf("a frame begins %x", h)
		}
		var data []byte
		for left := int(h[2]) - 5; left > 0; left -= 16 {
			b, spoilt := block(min(left, 16))
			if spoilt == io.EOF {
				return nil
			}
			if spoilt != nil {
				return spoilt
			}
			data = append(data, b...)
		}
		o.mu.Lock()
		err = o.frame(c, h, data)
		o.mu.Unlock()
		if err != nil {
			return err
		}
	}
}

func (o *Outstation) address() int {
	if o.b.Address != 0 {
		return o.b.Address
	}
	return 10
}

func (o *Outstation) frame(c *conn, h, data []byte) error {
	if dest, src := binary.LittleEndian.Uint16(h[4:]), binary.LittleEndian.Uint16(h[6:]); src != 1 || dest != 10 {
		return fmt.Errorf("a frame from %d to %d", src, dest)
	}
	if o.address() != 10 {
		return nil
	}
	switch h[3] {
	case 0xc4: // from the master, primary, unconfirmed user data
	case 0xc9:
		o.note("link status")
		if !o.b.NoLinkStatus {
			c.put(Frame(0x0b, 1, 10, nil))
		}
		return nil
	case 0x8b: // it is there
		o.note("master there")
		return nil
	default:
		return fmt.Errorf("link control %02x", h[3])
	}
	if len(data) < 2 {
		return fmt.Errorf("a segment of %d octets", len(data))
	}
	first, last, n := data[0]&0x40 != 0, data[0]&0x80 != 0, data[0]&0x3f
	if first != (c.message == nil) || c.began && n != c.received {
		return fmt.Errorf("transport header %02x, expected number %d", data[0], c.received)
	}
	c.began, c.received = true, (n+1)&0x3f
	c.message = append(c.message, data[1:]...)
	if !last {
		return nil
	}
	b := c.message
	c.message = nil
	if len(b) < 2 || b[0]&0xe0 != 0xc0 || b[0]&0x10 != 0 && b[1] != 0 {
		return fmt.Errorf("a request %x", b)
	}
	return o.request(c, b[0], b[1], b[2:])
}

//nolint:gocyclo // one function after the other
func (o *Outstation) request(c *conn, control, function byte, body []byte) error {
	seq := control & 0x0f
	if function == 0 {
		return o.confirmed(c, control&0x10 != 0, seq)
	}
	if o.b.Silent[function] {
		o.note("silent %d", function)
		return nil
	}
	c.deferred = nil
	if function == 1 && o.b.Asked != nil {
		o.b.Asked(body[0])
		o.unsolicited(false)
	}
	if function == 1 && c.alone != nil {
		c.deferred = func() error { return o.request(c, control, function, body) }
		return nil
	}
	classes := []byte{60, 2, 6, 60, 3, 6, 60, 4, 6}
	refuse := uint16(0)
	var answer []fragment
	switch function {
	case 1:
		var err error
		if answer, err = o.read(body); err != nil {
			return err
		}
	case 2:
		if err := o.write(body); err != nil {
			return err
		}
	case 3, 4, 5:
		echo, err := o.control(c, function, seq, body)
		if err != nil {
			return err
		}
		answer = []fragment{{objects: echo}}
	case 20, 21:
		if !bytes.Equal(body, classes) {
			return fmt.Errorf("function %d with the objects %x", function, body)
		}
		o.note("%s", map[byte]string{20: "enable", 21: "disable"}[function])
		if c.enabled = function == 20 && !o.b.NoUnsolicited; o.b.NoUnsolicited {
			refuse = 0x0100
		}
	case 23:
		o.recorded = true
		answer = []fragment{{objects: []byte{52, 2, 7, 1, 5, 0}}}
	case 24:
		if o.recorded = !o.b.NoLAN; o.b.NoLAN {
			refuse = 0x0100
		}
	default:
		return fmt.Errorf("function %d", function)
	}
	if answer == nil {
		answer = []fragment{{}}
	}
	if o.b.Late && function == 1 {
		c.previous, answer = answer, c.previous
		seq-- // the number of the request before
		if answer == nil {
			return nil
		}
	}
	c.waiting, c.seq = answer, seq
	o.next(c, 0x80, refuse)
	return nil
}

// indications are the IIN: the class 1 bit for the events that are not in what
// is being sent.
func (o *Outstation) indications(sending int) uint16 {
	if len(o.events) > sending {
		return o.iin | 0x0002
	}
	return o.iin
}

// next sends the next fragment of an answer: first is its FIR bit.
func (o *Outstation) next(c *conn, first byte, refuse uint16) {
	f := c.waiting[0]
	control := first | c.seq&0x0f
	if len(c.waiting) == 1 {
		control |= 0x40
	}
	if len(c.waiting) > 1 || f.events > 0 {
		control |= 0x20
	}
	if control&0x20 == 0 {
		c.waiting = nil
	}
	o.send(c, control, 129, o.indications(f.events)|refuse, f.objects)
	if c.waiting == nil {
		o.unsolicited(false)
	}
}

func (o *Outstation) send(c *conn, control, function byte, iin uint16, objects []byte) {
	message := append([]byte{control, function, byte(iin), byte(iin >> 8)}, objects...)
	first := byte(0x40)
	for part := range slices.Chunk(message, 249) {
		h := c.segment | first
		if len(message) <= 249 {
			h |= 0x80
		}
		message = message[len(part):]
		c.put(Frame(0x44, 1, o.address(), append([]byte{h}, part...)))
		c.segment, first = (c.segment+1)&0x3f, 0
	}
}

// confirmed takes a confirmation: the events it is of are forgotten.
func (o *Outstation) confirmed(c *conn, unsolicited bool, seq byte) error {
	if unsolicited {
		if c.alone == nil || seq != c.aloneSeq {
			return fmt.Errorf("a confirmation of unsolicited response %d", seq)
		}
		if o.b.LoseConfirms > 0 {
			o.b.LoseConfirms--
			time.AfterFunc(100*time.Millisecond, func() {
				o.mu.Lock()
				defer o.mu.Unlock()
				if o.c == c && c.alone != nil {
					o.send(c, 0xf0|c.aloneSeq, 130, o.indications(c.alone.events), c.alone.objects)
				}
			})
			return nil
		}
		o.events = o.events[c.alone.events:]
		c.alone, c.aloneSeq = nil, (c.aloneSeq+1)&0x0f
		if c.deferred != nil {
			return c.deferred()
		}
		o.unsolicited(false)
		return nil
	}
	if len(c.waiting) == 0 || seq != c.seq&0x0f {
		return fmt.Errorf("a confirmation of response %d", seq)
	}
	o.events = o.events[c.waiting[0].events:]
	c.waiting = c.waiting[1:]
	c.seq++
	if len(c.waiting) > 0 {
		o.next(c, 0, 0)
	} else {
		o.unsolicited(false)
	}
	return nil
}

// unsolicited sends the events there are, if the master allows it: null is the
// message without any, that says only how the outstation is.
func (o *Outstation) unsolicited(null bool) {
	c := o.c
	if c == nil || c.alone != nil || !null && (!c.enabled || len(o.events) == 0 || len(c.waiting) > 0) {
		return
	}
	f := fragment{}
	if !null {
		f = o.pack(o.events, true)[0]
	}
	c.alone = &f
	o.send(c, 0xf0|c.aloneSeq, 130, o.indications(f.events), f.objects)
}

// pack makes fragments of objects: the ones of one kind one after the other go
// in one block.
func (o *Outstation) pack(objects []Object, events bool) []fragment {
	per := o.b.PerFragment
	if per == 0 {
		per = 100
	}
	var out []fragment
	for part := range slices.Chunk(objects, per) {
		var f fragment
		for len(part) > 0 {
			n := 1
			for n < len(part) && part[n].Group == part[0].Group && part[n].Variation == part[0].Variation && events {
				n++
			}
			p := part[0]
			if events {
				f.objects = append(f.objects, byte(p.Group), byte(p.Variation), 0x28, byte(n), byte(n>>8))
				f.events += n
			} else {
				f.objects = append(f.objects, byte(p.Group), byte(p.Variation), 0x01, byte(p.Index), byte(p.Index>>8))
			}
			for _, p := range part[:n] {
				f.objects = append(f.objects, byte(p.Index), byte(p.Index>>8))
				f.objects = append(f.objects, p.Data...)
			}
			part = part[n:]
		}
		out = append(out, f)
	}
	return out
}

// read answers with what each header asks, in their order.
func (o *Outstation) read(body []byte) ([]fragment, error) {
	var out []fragment
	what := ""
	for len(body) > 0 {
		if len(body) < 3 {
			return nil, fmt.Errorf("an object header %x", body)
		}
		g, v, q := int(body[0]), body[1], body[2]
		body = body[3:]
		match := func(p Object) bool { return p.Group == g }
		switch {
		case q == 6 && g == 60 && v >= 2 && v <= 4:
			if v == 2 {
				out = append(out, o.pack(o.events, true)...)
				what = "events"
			}
			continue
		case q == 6 && g == 60 && v == 1:
			what = "integrity"
			match = func(p Object) bool { return !o.b.Outside[p.Group] }
		case q == 6 && v == 0:
			what = fmt.Sprintf("read %d", g)
		case q == 1 && v == 0 && len(body) >= 4:
			index := int(binary.LittleEndian.Uint16(body))
			if int(binary.LittleEndian.Uint16(body[2:])) != index {
				return nil, fmt.Errorf("a range %x", body[:4])
			}
			body = body[4:]
			what = fmt.Sprintf("read %d/%d", g, index)
			match = func(p Object) bool { return p.Group == g && p.Index == index }
		default:
			return nil, fmt.Errorf("a read of g%dv%d with qualifier %02x", g, v, q)
		}
		var found []Object
		for _, p := range o.points {
			if match(p) {
				found = append(found, p)
			}
		}
		out = append(out, o.pack(found, false)...)
	}
	o.note("%s", what)
	return out, nil
}

func (o *Outstation) write(body []byte) error {
	switch {
	case bytes.Equal(body, []byte{80, 1, 0, 7, 7, 0}):
		o.iin &^= Restart
		o.note("restart cleared")
	case len(body) == 10 && (bytes.Equal(body[:4], []byte{50, 3, 7, 1}) || bytes.Equal(body[:4], []byte{50, 1, 7, 1})):
		if at := Time(body[4:]); time.Until(at).Abs() > 2*time.Second || !o.recorded {
			return fmt.Errorf("the clock is set to %s, the message before it recorded: %v", at, o.recorded)
		}
		o.recorded = false
		o.iin &^= NeedTime
		o.note("clock %s", map[byte]string{3: "lan", 1: "nonlan"}[body[1]])
	default:
		return fmt.Errorf("a write of %x", body)
	}
	return nil
}

var lengths = map[[2]byte]int{{12, 1}: 11, {41, 1}: 5, {41, 2}: 3, {41, 3}: 5, {41, 4}: 9}

func (o *Outstation) control(c *conn, function, seq byte, body []byte) (echo []byte, err error) {
	if len(body) < 7 || !bytes.Equal(body[2:5], []byte{0x28, 1, 0}) || len(body) != 7+lengths[[2]byte{body[0], body[1]}] || body[len(body)-1] != 0 {
		return nil, fmt.Errorf("function %d with the object %x", function, body)
	}
	q := Command{map[byte]string{3: "select", 4: "operate", 5: "direct"}[function],
		Object{int(body[0]), int(body[1]), int(binary.LittleEndian.Uint16(body[5:])), body[7:]}}
	o.commands = append(o.commands, q)
	status := o.b.Status
	switch {
	case function == 4 && (c.selected == nil || (c.selectSeq+1)&0x0f != seq || c.selected.Index != q.Index || !bytes.Equal(c.selected.Data, q.Data)):
		status = 2
	case function == 3:
		c.selected, c.selectSeq = &q, seq
	}
	if function != 3 {
		c.selected = nil
		if status == 0 && o.b.Execute != nil {
			o.b.Execute(q)
		}
	}
	echo = bytes.Clone(body)
	echo[len(echo)-1] = status
	return echo, nil
}

// Change sets a point and records its event from Behavior.Execute or
// Behavior.Asked, where the outstation is locked.
func (o *Outstation) Change(p Object, events ...Object) {
	o.set(p)
	o.events = append(o.events, events...)
}

// Flags is a value that is all in its flags.
func Flags(flags byte) []byte { return []byte{flags} }

// Float is a short float after its flags.
func Float(flags byte, v float32) []byte {
	return binary.LittleEndian.AppendUint32([]byte{flags}, math.Float32bits(v))
}

// Int32 is a 32-bit integer after its flags.
func Int32(flags byte, v int64) []byte {
	return binary.LittleEndian.AppendUint32([]byte{flags}, uint32(v))
}

// At adds a time to a value.
func At(data []byte, t time.Time) []byte {
	ms := t.UnixMilli()
	return append(slices.Clone(data), byte(ms), byte(ms>>8), byte(ms>>16), byte(ms>>24), byte(ms>>32), byte(ms>>40))
}

// Time reads a time.
func Time(b []byte) time.Time {
	var ms int64
	for i := range 6 {
		ms |= int64(b[i]) << (8 * i)
	}
	return time.UnixMilli(ms)
}
