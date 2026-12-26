// Package enipsim is a Logix controller for the tests: EtherNet/IP sessions,
// connections, and the services of 1756-PM020 over a memory of its own.
package enipsim

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"net"
	"slices"
	"strings"
	"sync"
)

var le = binary.LittleEndian

// Struct is the definition of a structure.
type Struct struct {
	ID      uint16 // of its template
	Handle  uint16
	Name    string
	Size    int
	Members []Member
}

// Member is a member of a structure. A BOOL is the bit Bit of the byte at
// Offset.
type Member struct {
	Name   string
	Type   uint16
	Struct *Struct
	Array  int
	Offset int
	Bit    int
}

// Tag is a tag of the controller. A BOOL array is of type 0xD3, one word for
// 32 of them.
type Tag struct {
	Type   uint16
	Struct *Struct
	Dims   []int
	Data   []byte
}

// String is a structure for strings of n characters.
func String(id, handle uint16, name string, n int) *Struct {
	return &Struct{ID: id, Handle: handle, Name: name, Size: (4 + n + 3) &^ 3,
		Members: []Member{{Name: "LEN", Type: 0xC4}, {Name: "DATA", Type: 0xC2, Array: n, Offset: 4}}}
}

// PLC checks what a client sends as a controller does: every length, the
// connection, the sequence. A double that took anything is how a client that
// no controller accepted passed its tests.
type PLC struct {
	// Complain has what is wrong with a request, if not nil.
	Complain func(format string, args ...interface{})
	Route    []byte // the way to it, nil for one that is not in a chassis

	// Lock before what follows, once it runs.
	sync.Mutex
	Tags       map[string]*Tag // by the lower-case name, "program:main.x"
	Attributes map[[3]uint32][]byte
	Largest    int  // the largest connection it accepts, 0 for none
	NoPackets  bool // it does not have the Multiple Service Packet
	Empty      bool // nothing is in the slot
	Mute       bool // it takes requests and does not answer
	Stale      bool // it answers with the sequence of another request
	State      byte // a status with which it refuses everything
	Requests   int  // messages, once connected
	Opened     int  // connections of any kind
	Open       int  // CIP connections open now

	ln    net.Listener
	conns map[net.Conn]bool
}

// Listen starts a controller.
func Listen(addr string) (*PLC, error) {
	ln, err := net.Listen("tcp", addr) //nolint:noctx // a test
	if err != nil {
		return nil, err
	}
	p := &PLC{Route: []byte{1, 0}, Largest: 4000, Tags: map[string]*Tag{}, Attributes: map[[3]uint32][]byte{}, ln: ln, conns: map[net.Conn]bool{}}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			p.Lock()
			p.conns[conn] = true
			p.Opened++
			p.Unlock()
			go p.serve(conn)
		}
	}()
	return p, nil
}

// Addr is where it listens.
func (p *PLC) Addr() string { return p.ln.Addr().String() }

// Close stops it.
func (p *PLC) Close() {
	_ = p.ln.Close()
	p.Hang()
}

// Hang closes every connection, as the download of a program does.
func (p *PLC) Hang() {
	p.Lock()
	defer p.Unlock()
	for c := range p.conns {
		_ = c.Close()
	}
}

func (p *PLC) complain(format string, args ...interface{}) {
	if p.Complain != nil {
		p.Complain(format, args...)
	}
}

type client struct {
	p       *PLC
	session uint32
	out, in uint32
	size    int
	last    uint16
}

func (p *PLC) serve(conn net.Conn) {
	c := &client{p: p}
	defer func() {
		_ = conn.Close()
		p.Lock()
		delete(p.conns, conn)
		if c.out != 0 {
			p.Open--
		}
		p.Unlock()
	}()
	for {
		head := make([]byte, 24)
		if _, err := io.ReadFull(conn, head); err != nil {
			return
		}
		data := make([]byte, le.Uint16(head[2:]))
		if _, err := io.ReadFull(conn, data); err != nil {
			return
		}
		p.Lock()
		answer, ok := c.command(head, data)
		mute := p.Mute
		p.Unlock()
		if !ok {
			return
		}
		if mute {
			continue
		}
		le.PutUint16(head[2:], uint16(len(answer)))
		if _, err := conn.Write(append(head, answer...)); err != nil {
			return
		}
	}
}

// command answers one encapsulated command. The head goes back as it came,
// but for what the answer changes of it.
func (c *client) command(head, data []byte) ([]byte, bool) {
	command, session := le.Uint16(head), le.Uint32(head[4:])
	if command == 0x65 {
		if !bytes.Equal(data, []byte{1, 0, 0, 0}) || session != 0 {
			c.p.complain("register session: % X", data)
		}
		c.session = 0x1234
		le.PutUint32(head[4:], c.session)
		return data, true
	}
	if session != c.session || c.session == 0 {
		c.p.complain("command 0x%X outside the session", command)
		return nil, false
	}
	switch command {
	case 0x66:
		return nil, false
	case 0x6F:
		return c.sendRR(data)
	case 0x70:
		return c.sendUnit(data)
	}
	c.p.complain("command 0x%X", command)
	return nil, false
}

func (c *client) sendRR(b []byte) ([]byte, bool) {
	if len(b) < 16 || le.Uint16(b[6:]) != 2 || le.Uint32(b[8:]) != 0 || le.Uint16(b[12:]) != 0xB2 || int(le.Uint16(b[14:])) != len(b)-16 {
		c.p.complain("malformed unconnected message % X", b)
		return nil, false
	}
	if len(b)-16 > 504 {
		c.p.complain("an unconnected message of %d bytes", len(b)-16)
	}
	r := c.unconnected(b[16:])
	out := append([]byte{}, b[:14]...)
	return append(le.AppendUint16(out, uint16(len(r))), r...), true
}

func (c *client) sendUnit(b []byte) ([]byte, bool) {
	if len(b) < 22 || le.Uint16(b[6:]) != 2 || le.Uint16(b[8:]) != 0xA1 || le.Uint16(b[10:]) != 4 ||
		le.Uint16(b[16:]) != 0xB1 || int(le.Uint16(b[18:])) != len(b)-20 {
		c.p.complain("malformed connected message % X", b)
		return nil, false
	}
	if c.out == 0 || le.Uint32(b[12:]) != c.out {
		c.p.complain("a message on connection 0x%X, which is not open", le.Uint32(b[12:]))
		return nil, false
	}
	if n := le.Uint16(b[20:]); n == c.last {
		c.p.complain("sequence %d twice", n)
	} else {
		c.last = n
	}
	if len(b)-20 > c.size {
		c.p.complain("a message of %d bytes on a connection of %d", len(b)-20, c.size)
		return nil, false
	}
	r := c.router(b[22:], c.size-2)
	out := append([]byte{}, b[:12]...)
	out = append(le.AppendUint32(out, c.in), 0xB1, 0)
	out = le.AppendUint16(out, uint16(len(r)+2))
	n := c.last
	if c.p.Stale {
		n--
	}
	return append(le.AppendUint16(out, n), r...), true
}

func status(service, code byte, extended ...uint16) []byte {
	b := []byte{service | 0x80, 0, code, byte(len(extended))}
	for _, e := range extended {
		b = le.AppendUint16(b, e)
	}
	return b
}

// split reads a request: the service, the path, the data.
func split(b []byte) (service byte, path, data []byte, ok bool) {
	if len(b) < 2 || len(b) < 2+2*int(b[1]) {
		return 0, nil, nil, false
	}
	n := 2 + 2*int(b[1])
	return b[0], b[2:n], b[n:], true
}

// unconnected answers the connection manager, and what is asked of the
// controller without a connection.
func (c *client) unconnected(b []byte) []byte {
	p := c.p
	service, path, data, ok := split(b)
	if !ok {
		p.complain("malformed request % X", b)
		return status(service, 0x13)
	}
	if !bytes.Equal(path, []byte{0x20, 6, 0x24, 1}) {
		if p.Route != nil {
			p.complain("asked to the network module: % X", b)
			return status(service, 0x05)
		}
		return c.router(b, 504)
	}
	switch service {
	case 0x54, 0x5B:
		return c.forwardOpen(service, data)
	case 0x4E:
		if len(data) < 12 || c.out == 0 || len(data) != 12+2*int(data[10]) {
			p.complain("forward close % X", data)
			return status(service, 0x01, 0x0107)
		}
		c.out = 0
		p.Open--
		return append(status(service, 0), data[2:10]...)
	case 0x52:
		if p.Empty {
			return append(status(service, 0x01, 0x0204), 1)
		}
		if len(data) < 6 {
			break
		}
		n := int(le.Uint16(data[2:]))
		end := 4 + n + n%2
		if len(data) < end+2 || !bytes.Equal(data[end+2:], p.Route) || int(data[end])*2 != len(p.Route) || data[end+1] != 0 {
			break
		}
		return c.router(data[4:4+n], 504)
	}
	p.complain("connection manager: % X", b)
	return status(service, 0x08)
}

func (c *client) forwardOpen(service byte, b []byte) []byte {
	p := c.p
	size, at := 0, 34
	if service == 0x54 && len(b) > 36 {
		size = int(le.Uint16(b[26:]) & 0x1FF)
	} else if len(b) > 40 {
		size, at = int(le.Uint16(b[26:])), 38
	}
	want := append(bytes.Clone(p.Route), 0x20, 2, 0x24, 1)
	switch {
	case p.Empty:
		return append(status(service, 0x01, 0x0204), 1, 0)
	case size > 504 && service == 0x54, p.Largest < 500 && service == 0x54:
		return append(status(service, 0x01, 0x0113), 1, 0)
	case size > p.Largest:
		return status(service, 0x08)
	case size < 100 || b[at] != 0xA3 || int(b[at+1])*2 != len(b)-at-2 || !bytes.Equal(b[at+2:], want) || c.out != 0:
		p.complain("forward open % X", b)
		return status(service, 0x01, 0x0315)
	}
	c.out, c.in, c.size = 0xCAFE0000|uint32(p.Opened), le.Uint32(b[6:]), size
	p.Open++
	r := le.AppendUint32(status(service, 0), c.out)
	r = append(le.AppendUint32(r, c.in), b[10:18]...)
	return append(r, make([]byte, 10)...)
}

// router answers a request in room bytes.
func (c *client) router(b []byte, room int) []byte {
	c.p.Requests++
	service, path, data, ok := split(b)
	if ok && service == 0x0A && bytes.Equal(path, []byte{0x20, 2, 0x24, 1}) {
		return c.packet(data, room)
	}
	return c.service(b, room)
}

func (c *client) packet(b []byte, room int) []byte {
	p := c.p
	if p.NoPackets {
		return status(0x0A, 0x08)
	}
	if len(b) < 2 || len(b) < 2+2*int(le.Uint16(b)) {
		p.complain("malformed packet")
		return status(0x0A, 0x13)
	}
	n := int(le.Uint16(b))
	head := le.AppendUint16(nil, uint16(n))
	var body []byte
	code := byte(0)
	for i := range n {
		from, to := int(le.Uint16(b[2+2*i:])), len(b)
		if i+1 < n {
			to = int(le.Uint16(b[4+2*i:]))
		}
		if from < 2+2*n || from > to || to > len(b) {
			p.complain("a packet whose request %d is from %d to %d", i, from, to)
			return status(0x0A, 0x13)
		}
		// What is left, less the least the others take.
		left := room - 4 - 2 - 2*n - len(body) - 4*(n-i-1)
		r := c.service(b[from:to], left)
		if r[2] == 0x06 {
			r = r[:4] // it does not say how much of it is there
		}
		if r[2] != 0 {
			code = 0x1E
		}
		head = le.AppendUint16(head, uint16(2+2*n+len(body)))
		body = append(body, r...)
	}
	return append(append(status(0x0A, code), head...), body...)
}

func (c *client) service(b []byte, room int) []byte {
	p := c.p
	service, path, data, ok := split(b)
	if !ok {
		p.complain("malformed request % X", b)
		return status(service, 0x13)
	}
	if p.State != 0 {
		return status(service, p.State)
	}
	names, numbers, ok := parsePath(path)
	if !ok {
		p.complain("path % X", path)
		return status(service, 0x04)
	}
	if len(numbers) > 0 && numbers[0] == 0x6B {
		return p.list(service, names, numbers, data, room)
	}
	if len(numbers) > 0 && numbers[0] == 0x6C {
		return p.template(service, numbers, data, room)
	}
	if len(names) == 0 {
		return p.attribute(service, numbers, data)
	}
	at, code, extended := p.find(names)
	if code != 0 {
		return status(service, code, extended...)
	}
	switch service {
	case 0x4C, 0x52:
		return p.read(service, at, data, room)
	case 0x4D, 0x53:
		return p.write(service, at, data)
	case 0x4E:
		return p.modify(at, data)
	}
	return status(service, 0x08)
}

// step is a name with its indexes.
type step struct {
	name    string
	indexes []int
}

func parsePath(b []byte) (names []step, numbers []uint32, ok bool) {
	for len(b) > 0 {
		if b[0] == 0x91 {
			if len(b) < 2 || len(b) < 2+int(b[1])+int(b[1])%2 || b[1] == 0 {
				return nil, nil, false
			}
			n := int(b[1])
			names = append(names, step{name: strings.ToLower(string(b[2 : 2+n]))})
			b = b[2+n+n%2:]
			continue
		}
		var n uint32
		size := 2 << (b[0] & 3)
		if size == 2 && len(b) >= 2 {
			n = uint32(b[1])
		} else if size == 4 && len(b) >= 4 && b[1] == 0 {
			n = uint32(le.Uint16(b[2:]))
		} else if size = 6; len(b) >= 6 && b[1] == 0 {
			n = le.Uint32(b[2:])
		} else {
			return nil, nil, false
		}
		if b[0]&^3 == 0x28 {
			if len(names) == 0 {
				return nil, nil, false
			}
			last := &names[len(names)-1]
			last.indexes = append(last.indexes, int(n))
		} else {
			numbers = append(numbers, n)
		}
		b = b[size:]
	}
	return names, numbers, true
}

// place is where a path leads.
type place struct {
	typ  uint16
	def  *Struct
	data []byte
	bit  int // of a BOOL in a structure, or -1
}

func size(typ uint16, def *Struct) int {
	if def != nil {
		return def.Size
	}
	switch typ {
	case 0xC1, 0xC2, 0xC6, 0xD1:
		return 1
	case 0xC3, 0xC7, 0xD2:
		return 2
	case 0xC5, 0xC9, 0xCB, 0xD4:
		return 8
	}
	return 4
}

func (p *PLC) find(names []step) (at place, code byte, extended []uint16) {
	name := names[0].name
	if strings.HasPrefix(name, "program:") {
		if len(names) < 2 {
			return at, 0x05, nil
		}
		names = names[1:]
		name += "." + names[0].name
	}
	t := p.Tags[name]
	if t == nil {
		return at, 0x05, nil
	}
	at = place{typ: t.Type, def: t.Struct, data: t.Data, bit: -1}
	dims := t.Dims
	for i := 0; ; i++ {
		n := size(at.typ, at.def)
		switch ix := names[i].indexes; {
		case len(ix) == 0:
		case len(ix) != len(dims):
			return at, 0x05, nil
		default:
			flat := 0
			for d := range ix {
				if ix[d] >= dims[d] {
					return at, 0xFF, []uint16{0x2105}
				}
				flat = flat*dims[d] + ix[d]
			}
			at.data = at.data[flat*n:]
		}
		at.data = at.data[:n]
		if i+1 == len(names) {
			return at, 0, nil
		}
		if at.def == nil {
			return at, 0x04, nil
		}
		k := slices.IndexFunc(at.def.Members, func(m Member) bool { return strings.EqualFold(m.Name, names[i+1].name) })
		if k < 0 {
			return at, 0x04, nil
		}
		m := at.def.Members[k]
		at = place{typ: m.Type, def: m.Struct, data: at.data[m.Offset:], bit: -1}
		dims = nil
		if m.Array > 0 {
			dims = []int{m.Array}
		} else if m.Type == 0xC1 {
			at.bit = m.Bit
		}
	}
}

func (at *place) header() []byte {
	if at.def != nil {
		return le.AppendUint16([]byte{0xA0, 0x02}, at.def.Handle)
	}
	return le.AppendUint16(nil, at.typ)
}

func (p *PLC) read(service byte, at place, b []byte, room int) []byte {
	from := 0
	if service == 0x52 && len(b) == 6 {
		from, b = int(le.Uint32(b[2:])), b[:2]
	}
	if len(b) != 2 || le.Uint16(b) != 1 {
		p.complain("read tag 0x%X: % X", service, b)
		return status(service, 0x13)
	}
	data := at.data
	if at.bit >= 0 {
		data = []byte{0}
		if at.data[0]>>at.bit&1 == 1 {
			data[0] = 0xFF
		}
	}
	if from > len(data) {
		return status(service, 0xFF, 0x2105)
	}
	r := append(status(service, 0), at.header()...)
	data = data[from:]
	if n := room - len(r); len(data) > n {
		data, r[2] = data[:max(0, n)&^3], 0x06
	}
	return append(r, data...)
}

func (p *PLC) write(service byte, at place, b []byte) []byte {
	head := at.header()
	if !bytes.HasPrefix(b, head) {
		return status(service, 0xFF, 0x2107)
	}
	b = b[len(head):]
	if len(b) < 2 || le.Uint16(b) != 1 {
		p.complain("write tag 0x%X: % X", service, b)
		return status(service, 0x13)
	}
	b = b[2:]
	to := at.data
	if service == 0x53 {
		if len(b) < 4 || int(le.Uint32(b)) >= len(to) {
			p.complain("write tag fragmented % X", b)
			return status(service, 0x13)
		}
		to, b = to[le.Uint32(b):], b[4:]
	}
	switch {
	case at.bit >= 0 && len(b) == 1:
		at.data[0] &^= 1 << at.bit
		if b[0] != 0 {
			at.data[0] |= 1 << at.bit
		}
		return status(service, 0)
	case service == 0x4D && len(b) < len(to):
		return status(service, 0x13)
	case len(b) > len(to):
		return status(service, 0x15)
	}
	copy(to, b)
	return status(service, 0)
}

func (p *PLC) modify(at place, b []byte) []byte {
	n := len(at.data)
	if len(b) != 2+2*n || int(le.Uint16(b)) != n || at.def != nil || at.bit >= 0 {
		p.complain("read modify write % X on %d bytes", b, n)
		return status(0x4E, 0x03)
	}
	for i := range at.data {
		at.data[i] = at.data[i]&b[2+n+i] | b[2+i]
	}
	return status(0x4E, 0)
}

func (p *PLC) attribute(service byte, n []uint32, b []byte) []byte {
	if service == 0x01 && len(n) == 2 {
		var all []byte
		for i := uint32(1); ; i++ {
			a, ok := p.Attributes[[3]uint32{n[0], n[1], i}]
			if !ok {
				break
			}
			all = append(all, a...)
		}
		if all == nil {
			return status(service, 0x05)
		}
		return append(status(service, 0), all...)
	}
	if len(n) != 3 {
		p.complain("attribute % X of % d", service, n)
		return status(service, 0x04)
	}
	key := [3]uint32(n)
	a, ok := p.Attributes[key]
	switch {
	case !ok:
		return status(service, 0x14)
	case service == 0x0E:
		return append(status(service, 0), a...)
	case service != 0x10:
		return status(service, 0x08)
	case n[0] == 1:
		return status(service, 0x0E)
	case len(b) < len(a):
		return status(service, 0x13)
	case len(b) > len(a):
		return status(service, 0x15)
	}
	p.Attributes[key] = bytes.Clone(b)
	return status(service, 0)
}

// list answers Get Instance Attribute List on the Symbol class: the tags in
// the order of their names, with the programs among those of the controller.
func (p *PLC) list(service byte, scope []step, n []uint32, b []byte, room int) []byte {
	if service != 0x55 || !bytes.Equal(b, []byte{3, 0, 1, 0, 2, 0, 8, 0}) || len(n) != 2 {
		p.complain("tag list: 0x%X % X", service, b)
		return status(service, 0x08)
	}
	prefix := ""
	if len(scope) > 0 {
		prefix = scope[0].name + "."
	}
	found := map[string]*Tag{}
	for name, t := range p.Tags {
		if rest, ok := strings.CutPrefix(name, prefix); ok && prefix != "" {
			found[rest] = t
		} else if program, _, in := strings.Cut(name, "."); in && prefix == "" {
			found["Program:"+strings.TrimPrefix(program, "program:")] = &Tag{Type: 0x1068}
		} else if prefix == "" {
			found[name] = t
		}
	}
	names := make([]string, 0, len(found))
	for name := range found {
		names = append(names, name)
	}
	slices.Sort(names)
	r := status(service, 0)
	for i, name := range names {
		if uint32(i)*3+1 < n[1] {
			continue
		}
		t := found[name]
		code := t.Type | uint16(len(t.Dims))<<13
		if t.Struct != nil {
			code = 0x8000 | t.Struct.ID | uint16(len(t.Dims))<<13
		}
		e := le.AppendUint16(le.AppendUint32(nil, uint32(i)*3+1), uint16(len(name)))
		e = le.AppendUint16(append(e, name...), code)
		for d := range 3 {
			v := 0
			if d < len(t.Dims) {
				v = t.Dims[d]
			}
			e = le.AppendUint32(e, uint32(v))
		}
		if len(r)+len(e) > room {
			r[2] = 0x06
			break
		}
		r = append(r, e...)
	}
	return r
}

func (p *PLC) template(service byte, n []uint32, b []byte, room int) []byte {
	var s *Struct
	var search func(d *Struct)
	search = func(d *Struct) {
		if d == nil || s != nil {
			return
		}
		if uint32(d.ID) == n[1] {
			s = d
		}
		for _, m := range d.Members {
			search(m.Struct)
		}
	}
	for _, t := range p.Tags {
		search(t.Struct)
	}
	if s == nil || len(n) != 2 {
		return status(service, 0x05)
	}
	var def []byte
	names := s.Name + ";n\x00"
	for _, m := range s.Members {
		info, code := m.Array, m.Type
		if m.Type == 0xC1 {
			info = m.Bit
		}
		if m.Struct != nil {
			code = 0x8000 | m.Struct.ID
		}
		if m.Array > 0 {
			code |= 0x2000
		}
		def = le.AppendUint32(le.AppendUint16(le.AppendUint16(def, uint16(info)), code), uint32(m.Offset))
		names += m.Name + "\x00"
	}
	def = append(def, names...)
	words := (len(def) + 23 + 3) / 4
	switch {
	case service == 0x03 && bytes.Equal(b, []byte{2, 0, 4, 0, 2, 0}):
		r := append(status(service, 0), 2, 0, 4, 0, 0, 0)
		r = append(le.AppendUint32(r, uint32(words)), 2, 0, 0, 0)
		return le.AppendUint16(r, uint16(len(s.Members)))
	case service == 0x4C && len(b) == 6:
		from, count := int(le.Uint32(b)), int(le.Uint16(b[4:]))
		def = append(def, make([]byte, 4)...)[:words*4-23]
		if from+count > len(def) {
			p.complain("template from %d, %d bytes of %d", from, count, len(def))
			return status(service, 0xFF, 0x2105)
		}
		r := status(service, 0)
		if count > room-4 {
			count, r[2] = room-4, 0x06
		}
		return append(r, def[from:from+count]...)
	}
	p.complain("template: 0x%X % X", service, b)
	return status(service, 0x08)
}

// DINT, REAL and STRING are values as the memory holds them.
func DINT(v ...int32) []byte {
	var b []byte
	for _, x := range v {
		b = le.AppendUint32(b, uint32(x))
	}
	return b
}

// REAL is a real number.
func REAL(v float32) []byte { return le.AppendUint32(nil, math.Float32bits(v)) }

// Text is a text in a structure of the type d.
func Text(d *Struct, s string) []byte {
	b := make([]byte, d.Size)
	le.PutUint32(b, uint32(len(s)))
	copy(b[4:], s)
	return b
}
