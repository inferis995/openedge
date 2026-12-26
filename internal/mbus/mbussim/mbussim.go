// Package mbussim is an M-Bus with its meters behind a converter on the
// network, for the tests: meters that keep the frame count bit, that answer
// together on the same wires, late, damaged or not at all.
package mbussim

import (
	"bufio"
	"encoding/hex"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"time"
)

// Meter is a meter of the bus. Lock the bus to change it.
type Meter struct {
	Primary byte
	ID      string // eight digits
	Status  byte
	Medium  byte
	// Telegrams are the records of each telegram of its answer, in
	// hexadecimal.
	Telegrams []string

	Mute   bool          // it does not hear anything
	Delay  time.Duration // before each answer, besides the usual
	Damage int           // how many of the next answers arrive damaged
	Refuse []byte        // the application error it answers in place of the data
	Reads  int           // the new requests for data it answered

	access   byte
	selected bool
	// The link of the primary address and the one of the selected meter: each
	// counts its requests.
	link [2]struct {
		seen bool
		fcb  bool
		at   int
		sent []byte
	}
}

// Bus is the converter.
type Bus struct {
	sync.Mutex
	Meters []*Meter
	// Complain is called for what a master should not send.
	Complain func(format string, args ...interface{})
	// Deaf has the converter take the requests and lose them: its bus is cut.
	Deaf bool
	// Connections counts them.
	Connections int

	l     net.Listener
	conns []net.Conn
}

const (
	ack      = 0xE5
	selected = 0xFD
	usual    = 5 * time.Millisecond
)

// Listen starts a converter; Close ends it.
func Listen(address string, meters ...*Meter) (*Bus, error) {
	l, err := net.Listen("tcp", address) //nolint:noctx // for tests
	if err != nil {
		return nil, err
	}
	b := &Bus{Meters: meters, l: l, Complain: func(string, ...interface{}) {}}
	go b.serve()
	return b, nil
}

// Port is the converter's.
func (b *Bus) Port() int { return b.l.Addr().(*net.TCPAddr).Port }

// Close ends the converter.
func (b *Bus) Close() {
	_ = b.l.Close()
	b.Hangup()
}

// Hangup closes the connections, as a converter does with one that is idle.
func (b *Bus) Hangup() {
	b.Lock()
	defer b.Unlock()
	for _, c := range b.conns {
		_ = c.Close()
	}
	b.conns = nil
}

func (b *Bus) serve() {
	for {
		c, err := b.l.Accept()
		if err != nil {
			return
		}
		b.Lock()
		b.conns = append(b.conns, c)
		b.Connections++
		b.Unlock()
		go b.talk(c)
	}
}

func (b *Bus) talk(c net.Conn) {
	defer func() { _ = c.Close() }()
	r := bufio.NewReader(c)
	for {
		start, err := r.ReadByte()
		if err != nil {
			return
		}
		var body []byte
		switch start {
		case 0x10:
			body = make([]byte, 4)
			if _, err := io.ReadFull(r, body); err != nil {
				return
			}
		case 0x68:
			head := make([]byte, 3)
			if _, err := io.ReadFull(r, head); err != nil {
				return
			}
			if head[0] != head[1] || head[2] != 0x68 || head[0] < 3 {
				b.Complain("a long frame that begins with 68 % x", head)
				return
			}
			body = make([]byte, int(head[0])+2)
			if _, err := io.ReadFull(r, body); err != nil {
				return
			}
		default:
			b.Complain("a frame that begins with %02x", start)
			return
		}
		end := len(body) - 2
		if body[end] != sum(body[:end]) || body[end+1] != 0x16 {
			b.Complain("a frame with a wrong end: % x", body)
			continue
		}
		b.hear(c, body[:end], start == 0x68)
	}
}

func sum(b []byte) (cs byte) {
	for _, x := range b {
		cs += x
	}
	return cs
}

// hear gives a request to all the meters. Those that answer at the same moment
// speak together: on the bus a zero covers a one.
func (b *Bus) hear(c net.Conn, frame []byte, long bool) {
	b.Lock()
	defer b.Unlock()
	if b.Deaf {
		return
	}
	at := map[time.Duration][]byte{}
	for _, m := range b.Meters {
		if m.Mute {
			continue
		}
		a := m.answer(b, frame, long)
		if a == nil {
			continue
		}
		a = slices.Clone(a)
		if m.Damage > 0 {
			m.Damage--
			a[len(a)/2] ^= 0x10
		}
		other := at[m.Delay]
		if len(other) > len(a) {
			a, other = other, a
		}
		for i := range other {
			a[i] &= other[i]
		}
		at[m.Delay] = a
	}
	for delay, a := range at {
		time.AfterFunc(usual+delay, func() {
			b.Lock()
			defer b.Unlock()
			_, _ = c.Write(a)
		})
	}
}

//nolint:gocyclo // one case per request
func (m *Meter) answer(b *Bus, frame []byte, long bool) []byte {
	control, to := frame[0], frame[1]
	if long {
		if control&0xDF != 0x53 || to != selected || frame[2] != 0x52 || len(frame) != 11 {
			b.Complain("a command for a meter: % x", frame)
			return nil
		}
		m.selected = m.matches(frame[3:])
		if !m.selected {
			return nil
		}
		return []byte{ack}
	}
	n := 0
	switch {
	case to == selected && m.selected:
		n = 1
	case to != m.Primary:
		return nil
	}
	link := &m.link[n]
	switch control {
	case 0x40: // SND_NKE
		link.seen, link.at, link.sent = false, 0, nil
		if n == 1 {
			m.selected = false
		}
		return []byte{ack}
	case 0x5B, 0x7B: // REQ_UD2
	default:
		b.Complain("a request with the control field %02x", control)
		return nil
	}
	fcb := control&0x20 != 0
	if link.seen && link.fcb == fcb {
		return link.sent // the same request again
	}
	if !link.seen && !fcb {
		b.Complain("the first request after a reset has the FCB off")
	}
	link.seen, link.fcb = true, fcb
	m.Reads++
	if m.Refuse != nil {
		link.sent = answerFrame(m.Primary, 0x70, m.Refuse)
		return link.sent
	}
	if len(m.Telegrams) == 0 {
		link.sent = []byte{ack}
		return link.sent
	}
	records, err := hex.DecodeString(strings.ReplaceAll(m.Telegrams[link.at], " ", ""))
	if err != nil {
		panic(err)
	}
	link.at++
	if link.at == len(m.Telegrams) {
		link.at = 0
	} else {
		records = append(records, 0x1F)
	}
	m.access++
	header := append(m.number(), 0x2D, 0x2C, 0x01, m.Medium, m.access, m.Status, 0, 0)
	link.sent = answerFrame(m.Primary, 0x72, append(header, records...))
	return link.sent
}

func (m *Meter) number() []byte {
	n, err := hex.DecodeString(m.ID)
	if err != nil || len(n) != 4 {
		panic("the identification number of a meter is eight digits: " + m.ID)
	}
	slices.Reverse(n)
	return n
}

func (m *Meter) matches(mask []byte) bool {
	for i, n := range append(m.number(), 0x2D, 0x2C, 0x01, m.Medium) {
		for _, half := range []byte{0xF0, 0x0F} {
			if mask[i]&half != half && mask[i]&half != n&half {
				return false
			}
		}
	}
	return true
}

func answerFrame(a, ci byte, data []byte) []byte {
	body := append([]byte{0x08, a, ci}, data...)
	f := append([]byte{0x68, byte(len(body)), byte(len(body)), 0x68}, body...)
	return append(f, sum(body), 0x16)
}
