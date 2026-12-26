// Package modbussim is a line of Modbus devices for the tests: it answers over
// TCP, or with the frames of the serial line, from memories of its own.
package modbussim

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

// Line checks everything a request says against what arrives, as a strict
// device does. Its answers are compared with those of an independent
// implementation in the tests of internal/modbus.
type Line struct {
	// Complain has what is wrong with a request, if not nil.
	Complain func(format string, args ...interface{})
	// Frames makes the line speak as the serial one does, over any
	// connection: a converter in transparent mode.
	Frames bool

	// Lock before what follows, once it runs.
	sync.Mutex
	Units map[byte]*Unit
	// Noise is put on a serial line before every answer.
	Noise []byte
	// Lose is how many answers, from the next, are lost; Late is how late the
	// next one is.
	Lose int
	Late time.Duration
	// HangUp: the next request is done, and the connection closed instead of
	// answering.
	HangUp bool
	// Log is what was asked for, as "3/fc3 100+10".
	Log []string

	ln       net.Listener
	conns    map[io.Closer]bool
	accepted int
}

// Unit is one device.
type Unit struct {
	// Coils, Discrete, Holding, Input are the addresses that exist.
	Coils, Discrete map[int]bool
	Holding, Input  map[int]uint16
	// MaxRegisters is the most it gives in one answer (coils: 16 times that).
	MaxRegisters int
	// Lacks are the functions it does not have.
	Lacks map[byte]bool
	// Failing are the addresses at which it answers with an exception.
	Failing map[int]byte
	// Mute are the addresses at which it does not answer, Silent is all.
	Mute   map[int]bool
	Silent bool
	// Short are the registers before which its answers stop, whatever they say.
	Short map[int]bool
	// Fixed are the registers whose writes are confirmed and not done.
	Fixed map[int]bool
	// Identity is the vendor, the product code and the revision; without it
	// the device has no function 43.
	Identity []string
}

// NewUnit is a device with that many holding registers, all 0.
func NewUnit(registers int) *Unit {
	u := &Unit{Coils: map[int]bool{}, Discrete: map[int]bool{}, Holding: map[int]uint16{}, Input: map[int]uint16{},
		MaxRegisters: 125, Lacks: map[byte]bool{}, Failing: map[int]byte{}, Mute: map[int]bool{}, Short: map[int]bool{}, Fixed: map[int]bool{}}
	for i := 0; i < registers; i++ {
		u.Holding[i] = 0
	}
	return u
}

// New is a line with one device, unit 1.
func New(u *Unit) *Line {
	return &Line{Units: map[byte]*Unit{1: u}, conns: map[io.Closer]bool{}}
}

// Listen makes the line answer over TCP.
func (l *Line) Listen(addr string) error {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", addr)
	if err != nil {
		return err
	}
	l.ln = ln
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go l.Serve(conn)
		}
	}()
	return nil
}

// Port is where it listens.
func (l *Line) Port() int { return l.ln.Addr().(*net.TCPAddr).Port }

// Close switches the line off: nobody can connect, and who was is dropped.
func (l *Line) Close() {
	if l.ln != nil {
		_ = l.ln.Close()
	}
	l.Drop()
}

// Drop closes the connections that are open.
func (l *Line) Drop() {
	l.Lock()
	defer l.Unlock()
	for c := range l.conns {
		_ = c.Close()
	}
}

// Accepted is how many connections there have been.
func (l *Line) Accepted() int {
	l.Lock()
	defer l.Unlock()
	return l.accepted
}

// Asked is the log, which starts again.
func (l *Line) Asked() []string {
	l.Lock()
	defer l.Unlock()
	log := l.Log
	l.Log = nil
	return log
}

func (l *Line) complain(format string, args ...interface{}) {
	if l.Complain != nil {
		l.Complain(format, args...)
	}
}

// Serve answers on a connection until it ends.
func (l *Line) Serve(conn io.ReadWriteCloser) {
	l.Lock()
	l.conns[conn] = true
	l.accepted++
	l.Unlock()
	defer func() {
		_ = conn.Close()
		l.Lock()
		delete(l.conns, conn)
		l.Unlock()
	}()
	for {
		var err error
		if l.Frames {
			err = l.serial(conn)
		} else {
			err = l.tcp(conn)
		}
		if err != nil {
			return
		}
	}
}

func (l *Line) tcp(conn io.ReadWriter) error {
	head := make([]byte, 7)
	if _, err := io.ReadFull(conn, head); err != nil {
		return err
	}
	size := int(binary.BigEndian.Uint16(head[4:])) - 1
	if head[2] != 0 || head[3] != 0 || size < 1 || size > 253 {
		l.complain("not a Modbus TCP header: % X", head)
		return io.ErrUnexpectedEOF
	}
	pdu := make([]byte, size)
	if _, err := io.ReadFull(conn, pdu); err != nil {
		return err
	}
	if want := l.size(pdu); want != size {
		l.complain("a request of %d bytes with a header that says %d", want, size)
	}
	answer, _, err := l.answer(head[6], pdu)
	if answer == nil {
		return err
	}
	binary.BigEndian.PutUint16(head[4:], uint16(1+len(answer)))
	_, err = conn.Write(append(head, answer...))
	return err
}

func (l *Line) serial(conn io.ReadWriter) error {
	// The longest beginning that says how long the rest is: that of a write of
	// many, up to its count of bytes.
	req := make([]byte, 0, 260)
	more := func(n int) error {
		at := len(req)
		req = req[:at+n]
		_, err := io.ReadFull(conn, req[at:])
		return err
	}
	if err := more(6); err != nil {
		return err
	}
	if req[1] == 15 || req[1] == 16 || req[1] == 22 {
		if err := more(1); err != nil {
			return err
		}
	}
	if err := more(1 + l.size(req[1:]) + 2 - len(req)); err != nil {
		return err
	}
	if binary.LittleEndian.Uint16(req[len(req)-2:]) != sum(req[:len(req)-2]) {
		l.complain("wrong CRC: % X", req)
		return nil // as a device does: it says nothing
	}
	answer, noise, err := l.answer(req[0], req[1:len(req)-2])
	if answer == nil {
		return err
	}
	answer = append([]byte{req[0]}, answer...)
	answer = binary.LittleEndian.AppendUint16(answer, sum(answer))
	_, err = conn.Write(append(noise, answer...))
	return err
}

// size is how long a request is, by what it says.
func (l *Line) size(pdu []byte) int {
	switch pdu[0] {
	case 15, 16:
		if len(pdu) < 6 {
			return -1
		}
		return 6 + int(pdu[5])
	case 22:
		return 7
	case 43:
		return 4
	}
	return 5
}

// sum is the CRC of the serial line, by the table of the specification worked
// out bit by bit: polynomial x^16+x^15+x^2+1, least significant bit first.
func sum(b []byte) uint16 {
	var crc uint32 = 0xFFFF
	for _, x := range b {
		for i := 0; i < 8; i++ {
			if (crc^uint32(x)>>i)&1 == 1 {
				crc = crc>>1 ^ 0xA001
			} else {
				crc >>= 1
			}
		}
	}
	return uint16(crc)
}

func (l *Line) answer(unit byte, pdu []byte) (answer, noise []byte, err error) {
	l.Lock()
	defer l.Unlock()
	function := pdu[0]
	if function == 43 {
		if u := l.Units[unit]; u != nil {
			answer = u.identify(pdu)
		}
		return answer, nil, nil
	}
	at, n := int(binary.BigEndian.Uint16(pdu[1:])), 1
	switch function {
	case 1, 2, 3, 4, 15, 16:
		n = int(binary.BigEndian.Uint16(pdu[3:]))
	}
	l.Log = append(l.Log, fmt.Sprintf("%d/fc%d %d+%d", unit, function, at, n))
	u := l.Units[unit]
	if u == nil || u.Silent {
		return nil, nil, nil
	}
	for a := at; a < at+n; a++ {
		if u.Mute[a] {
			return nil, nil, nil
		}
	}
	if l.Lose > 0 {
		l.Lose--
		return nil, nil, nil
	}
	if late := l.Late; late > 0 {
		l.Late = 0
		l.Unlock()
		time.Sleep(late)
		l.Lock()
	}
	data, code := u.do(l, function, at, n, pdu[3:])
	if l.HangUp {
		l.HangUp = false
		return nil, nil, io.EOF
	}
	noise = append(noise, l.Noise...)
	if code != 0 {
		return []byte{function | 0x80, code}, noise, nil
	}
	return append([]byte{function}, data...), noise, nil
}

//nolint:gocyclo // a function of the protocol after the other
func (u *Unit) do(l *Line, function byte, at, n int, rest []byte) (data []byte, exception byte) {
	if u.Lacks[function] {
		return nil, 1
	}
	most := map[byte]int{1: 16 * u.MaxRegisters, 2: 16 * u.MaxRegisters, 3: u.MaxRegisters, 4: u.MaxRegisters,
		5: 1, 6: 1, 15: 1968, 16: 123, 22: 1}[function]
	if most == 0 {
		return nil, 1
	}
	if n < 1 || n > most {
		return nil, 3
	}
	words, bits := u.Holding, u.Coils
	if function == 4 {
		words = u.Input
	}
	if function == 2 {
		bits = u.Discrete
	}
	for a := at; a < at+n; a++ {
		_, exists := words[a]
		if function == 1 || function == 2 || function == 5 || function == 15 {
			_, exists = bits[a]
		}
		if !exists {
			return nil, 2
		}
		if code := u.Failing[a]; code != 0 {
			return nil, code
		}
	}
	echo := binary.BigEndian.AppendUint16(nil, uint16(at))
	switch function {
	case 1, 2:
		data = append(data, byte((n+7)/8))
		data = append(data, make([]byte, (n+7)/8)...)
		for i := 0; i < n; i++ {
			if bits[at+i] {
				data[1+i/8] |= 1 << (i % 8)
			}
		}
		return data, 0
	case 3, 4:
		data = append(data, byte(2*n))
		for a := at; a < at+n && !u.Short[a]; a++ {
			data = binary.BigEndian.AppendUint16(data, words[a])
		}
		return data, 0
	case 5:
		v := binary.BigEndian.Uint16(rest)
		if v != 0 && v != 0xFF00 {
			l.complain("a coil is written with 0x%04X", v)
			return nil, 3
		}
		bits[at] = v != 0
		return append(echo, rest...), 0
	case 6:
		u.set(at, binary.BigEndian.Uint16(rest))
		return append(echo, rest...), 0
	case 22:
		and, or := binary.BigEndian.Uint16(rest), binary.BigEndian.Uint16(rest[2:])
		u.set(at, words[at]&and|or&^and)
		return append(echo, rest...), 0
	}
	bytes := rest[3:]
	if want := map[byte]int{15: (n + 7) / 8, 16: 2 * n}[function]; int(rest[2]) != want || len(bytes) != want {
		l.complain("function %d for %d places has %d bytes and says %d", function, n, len(bytes), rest[2])
		return nil, 3
	}
	for i := 0; i < n; i++ {
		if function == 15 {
			bits[at+i] = bytes[i/8]>>(i%8)&1 != 0
		} else {
			u.set(at+i, binary.BigEndian.Uint16(bytes[2*i:]))
		}
	}
	return append(echo, rest[:2]...), 0
}

// identify answers to the reading of the identification: all the objects of the
// basic category, the only one it has.
func (u *Unit) identify(pdu []byte) []byte {
	if len(u.Identity) == 0 {
		return []byte{43 | 0x80, 1}
	}
	if pdu[1] != 14 || pdu[2] != 1 || pdu[3] != 0 {
		return []byte{43 | 0x80, 3}
	}
	answer := []byte{43, 14, 1, 1, 0, 0, byte(len(u.Identity))}
	for i, s := range u.Identity {
		answer = append(append(answer, byte(i), byte(len(s))), s...)
	}
	return answer
}

func (u *Unit) set(at int, v uint16) {
	if !u.Fixed[at] {
		u.Holding[at] = v
	}
}
