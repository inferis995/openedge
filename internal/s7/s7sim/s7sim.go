// Package s7sim is a Siemens controller for the tests: it answers S7comm over
// a memory of its own.
package s7sim

import (
	"encoding/binary"
	"io"
	"net"
	"sync"
)

const (
	protocol    = 0x32
	job         = 1
	ackData     = 3
	userData    = 7
	setup       = 0xF0
	read        = 4
	write       = 5
	connRequest = 0xE0
	connConfirm = 0xD0
	dataPacket  = 0xF0

	sizeBit     = 1
	sizeByte    = 2
	sizeCounter = 0x1C
	sizeTimer   = 0x1D
	dataByte    = 4
	dataOctet   = 9
)

// The areas of the memory.
const (
	Inputs   = 0x81
	Outputs  = 0x82
	Merkers  = 0x83
	DB       = 0x84
	Counters = 0x1C
	Timers   = 0x1D
)

// PLC checks every length a request declares against what arrives, as a
// controller does: a double that took anything is how a client that no
// controller accepted passed its tests. Its answers were compared with those
// of the Snap7 server, an independent implementation.
type PLC struct {
	// Complain has what is wrong with a request, if not nil.
	Complain func(format string, args ...interface{})
	PDU      int

	// Lock before what follows, once it runs.
	sync.Mutex
	Refuse   [2]byte // error class and code of every answer
	Stale    bool    // answers with the reference of another request
	Mute     bool    // takes requests and does not answer
	Requests int
	After    func() // called after each answer, with the lock
	TSAP     uint16 // the last connection asked for

	mem   map[[2]int][]byte // area and data block to its bytes
	ln    net.Listener
	conns map[net.Conn]bool
}

// Listen starts a controller.
func Listen(addr string) (*PLC, error) {
	ln, err := net.Listen("tcp", addr) //nolint:noctx // for tests
	if err != nil {
		return nil, err
	}
	p := &PLC{PDU: 240, mem: map[[2]int][]byte{}, ln: ln, conns: map[net.Conn]bool{}}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			p.Lock()
			p.conns[conn] = true
			p.Unlock()
			go p.serve(conn)
		}
	}()
	return p, nil
}

// Port is where it listens.
func (p *PLC) Port() int { return p.ln.Addr().(*net.TCPAddr).Port }

// Close switches it off: nobody can connect, and who was is dropped.
func (p *PLC) Close() {
	_ = p.ln.Close()
	p.Lock()
	defer p.Unlock()
	for c := range p.conns {
		_ = c.Close()
	}
}

// Memory gives an area (and data block) that many bytes, and returns them.
func (p *PLC) Memory(area, db, size int) []byte {
	b := make([]byte, size)
	p.Lock()
	defer p.Unlock()
	p.mem[[2]int{area, db}] = b
	return b
}

// Resize makes a data block as long as this, as loading a program does; 0
// deletes it. Hold the lock.
func (p *PLC) Resize(area, db, size int) {
	key := [2]int{area, db}
	if size == 0 {
		delete(p.mem, key)
		return
	}
	b := make([]byte, size)
	copy(b, p.mem[key])
	p.mem[key] = b
}

func (p *PLC) complain(format string, args ...interface{}) {
	if p.Complain != nil {
		p.Complain(format, args...)
	}
}

func (p *PLC) serve(conn net.Conn) {
	defer func() {
		_ = conn.Close()
		p.Lock()
		delete(p.conns, conn)
		p.Unlock()
	}()
	for {
		head := make([]byte, 4)
		if _, err := io.ReadFull(conn, head); err != nil {
			return
		}
		body := make([]byte, int(binary.BigEndian.Uint16(head[2:]))-4)
		if _, err := io.ReadFull(conn, body); err != nil {
			return
		}
		p.Lock()
		answer := p.answer(body)
		p.Unlock()
		if answer == nil {
			continue
		}
		out := append([]byte{3, 0, 0, 0}, answer...)
		binary.BigEndian.PutUint16(out[2:], uint16(len(out)))
		// In two segments: TCP does not keep the frames whole.
		_, _ = conn.Write(out[:5])
		_, _ = conn.Write(out[5:])
	}
}

//nolint:gocyclo // one request after the other
func (p *PLC) answer(b []byte) []byte {
	if b[1] == connRequest {
		p.TSAP = binary.BigEndian.Uint16(b[len(b)-2:])
		return append([]byte{17, connConfirm, 0, 1, 0, 1, 0}, b[7:]...)
	}
	s7 := b[3:]
	if s7[1] == userData {
		return szlAnswer(append(make([]byte, 4), b...))[4:]
	}
	if p.Mute {
		return nil
	}
	pl, dl := int(binary.BigEndian.Uint16(s7[6:])), int(binary.BigEndian.Uint16(s7[8:]))
	if s7[0] != protocol || s7[1] != job || len(s7) != 10+pl+dl {
		p.complain("the request declares %d+%d bytes and has %d: % X", pl, dl, len(s7)-10, s7)
		return nil
	}
	params, data := s7[10:10+pl], s7[10+pl:]
	reply := func(params, data []byte) []byte {
		out := []byte{2, dataPacket, 0x80, protocol, ackData, 0, 0, s7[4], s7[5],
			byte(len(params) >> 8), byte(len(params)), byte(len(data) >> 8), byte(len(data)), p.Refuse[0], p.Refuse[1]}
		if p.Stale {
			out[8]--
		}
		if out = append(append(out, params...), data...); len(out)-3 > p.PDU {
			p.complain("the answer is %d bytes, more than the %d agreed", len(out)-3, p.PDU)
		}
		return out
	}
	if params[0] == setup {
		refuse := p.Refuse
		p.Refuse = [2]byte{}
		defer func() { p.Refuse = refuse }()
		return reply([]byte{setup, 0, 0, 1, 0, 1, byte(p.PDU >> 8), byte(p.PDU)}, nil)
	}
	p.Requests++
	if p.After != nil {
		defer p.After()
	}
	if len(s7) > p.PDU {
		p.complain("the request is %d bytes, more than the %d agreed", len(s7), p.PDU)
	}
	if p.Refuse != [2]byte{} {
		return reply(nil, nil)
	}
	var out []byte
	for i := range int(params[1]) {
		it := params[2+12*i:]
		count, db, area := int(binary.BigEndian.Uint16(it[4:])), int(binary.BigEndian.Uint16(it[6:])), int(it[8])
		at := int(it[9])<<16 | int(it[10])<<8 | int(it[11])
		bit, size := 0, count
		switch it[3] {
		case sizeBit:
			at, bit = at/8, at%8
		case sizeByte:
			at /= 8
		case sizeTimer, sizeCounter:
			at, size = at*2, count*2
		default:
			p.complain("size 0x%02X is not asked for", it[3])
		}
		mem := p.mem[[2]int{area, db}]
		code := byte(0xFF)
		if mem == nil {
			code = 0x0A
		} else if at+size > len(mem) {
			code = 0x05
		}
		if params[0] == write {
			bits := int(binary.BigEndian.Uint16(data[2:]))
			if want := map[byte]int{sizeBit: 1, sizeByte: count * 8}[it[3]]; bits != want || len(data) != 4+(bits+7)/8 {
				p.complain("the write declares %d bits, not %d, and brings %d bytes", bits, want, len(data)-4)
			}
			if out = append(out, code); code != 0xFF {
				continue
			}
			if it[3] == sizeBit {
				mem[at] = mem[at]&^(1<<bit) | data[4]<<bit
			} else {
				copy(mem[at:], data[4:])
			}
			continue
		}
		if len(out)%2 == 1 {
			out = append(out, 0)
		}
		if code != 0xFF {
			out = append(out, code, 0, 0, 0)
			continue
		}
		kind, n := byte(dataByte), size*8
		if it[3] == sizeTimer || it[3] == sizeCounter {
			kind, n = dataOctet, size
		}
		out = append(append(out, 0xFF, kind, byte(n>>8), byte(n)), mem[at:at+size]...)
	}
	return reply(params[:2], out)
}

// szlAnswer answers a read-SZL request as a CPU 1513-1 PN, firmware V2.9.4,
// would: 0x0011 (module identification) and 0x001C (component
// identification); any other list is "not available".
func szlAnswer(req []byte) []byte {
	id, index := binary.BigEndian.Uint16(req[29:]), binary.BigEndian.Uint16(req[31:])
	pad := func(s string, n int) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = ' '
		}
		copy(b, s)
		return b
	}
	var lenThdr int
	var recs [][]byte
	switch id {
	case 0x0011:
		lenThdr = 28
		rec := func(idx uint16, order string, ausbg, ausbe uint16) []byte {
			r := make([]byte, 28)
			binary.BigEndian.PutUint16(r[0:], idx)
			copy(r[2:22], pad(order, 20))
			binary.BigEndian.PutUint16(r[24:], ausbg)
			binary.BigEndian.PutUint16(r[26:], ausbe)
			return r
		}
		recs = [][]byte{rec(1, "6ES7 513-1AL02-0AB0", 0, 0), rec(6, "6ES7 513-1AL02-0AB0", 0, 1), rec(7, "", 0x5602, 0x0904)}
	case 0x001C:
		lenThdr = 34
		rec := func(idx uint16, s string) []byte {
			r := make([]byte, 34)
			binary.BigEndian.PutUint16(r[0:], idx)
			copy(r[2:], pad(s, 32))
			return r
		}
		recs = [][]byte{rec(1, "PLCSIM station"), rec(2, "PLC_1"), rec(5, "S C-PLCSIM00001"), rec(7, "CPU 1513-1 PN")}
	}
	var data []byte
	if recs == nil {
		data = []byte{0x0A, 0x00, 0x00, 0x00}
	} else {
		body := make([]byte, 8)
		binary.BigEndian.PutUint16(body[0:], id)
		binary.BigEndian.PutUint16(body[2:], index)
		binary.BigEndian.PutUint16(body[4:], uint16(lenThdr))
		binary.BigEndian.PutUint16(body[6:], uint16(len(recs)))
		for _, r := range recs {
			body = append(body, r...)
		}
		data = append([]byte{0xFF, 0x09, byte(len(body) >> 8), byte(len(body))}, body...)
	}
	params := []byte{0x00, 0x01, 0x12, 0x08, 0x12, 0x84, 0x01, 0x01, 0x00, 0x00, 0x00, 0x00}
	total := 17 + len(params) + len(data)
	r := make([]byte, 17, total)
	r[0] = 0x03
	binary.BigEndian.PutUint16(r[2:], uint16(total))
	r[4], r[5], r[6] = 0x02, 0xF0, 0x80
	r[7], r[8] = 0x32, 0x07
	copy(r[11:13], req[11:13])
	binary.BigEndian.PutUint16(r[13:], uint16(len(params)))
	binary.BigEndian.PutUint16(r[15:], uint16(len(data)))
	r = append(r, params...)
	return append(r, data...)
}
