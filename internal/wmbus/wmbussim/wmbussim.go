// Package wmbussim is an iM871A behind a serial server, for the tests, and the
// meters whose telegrams it receives.
package wmbussim

import (
	"bufio"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
)

// Stick is the receiver.
type Stick struct {
	sync.Mutex
	// Complain is called for what a driver should not send.
	Complain func(format string, args ...interface{})
	// Mode is the radio mode it was given: 0xFF before.
	Mode byte
	// Mute has it take the requests and not answer; Refuse, answer no.
	Mute, Refuse bool
	Connections  int

	l     net.Listener
	conns []net.Conn
}

// Listen starts a receiver; Close ends it.
func Listen(address string) (*Stick, error) {
	l, err := net.Listen("tcp", address) //nolint:noctx // for tests
	if err != nil {
		return nil, err
	}
	s := &Stick{l: l, Mode: 0xFF, Complain: func(string, ...interface{}) {}}
	go s.serve()
	return s, nil
}

// Port is the serial server's.
func (s *Stick) Port() int { return s.l.Addr().(*net.TCPAddr).Port }

// Close ends the receiver.
func (s *Stick) Close() {
	_ = s.l.Close()
	s.Hangup()
}

// Hangup closes the connections.
func (s *Stick) Hangup() {
	s.Lock()
	defer s.Unlock()
	for _, c := range s.conns {
		_ = c.Close()
	}
	s.conns = nil
}

func (s *Stick) serve() {
	for {
		c, err := s.l.Accept()
		if err != nil {
			return
		}
		s.Lock()
		s.conns = append(s.conns, c)
		s.Connections++
		s.Unlock()
		go s.listen(c)
	}
}

func (s *Stick) listen(c net.Conn) {
	r := bufio.NewReader(c)
	for {
		head := make([]byte, 4)
		if _, err := io.ReadFull(r, head); err != nil {
			return
		}
		payload := make([]byte, head[3])
		if _, err := io.ReadFull(r, payload); err != nil {
			return
		}
		if !bytes.Equal(head, []byte{0xA5, 0x01, 0x03, 6}) || payload[0] != 0 || payload[1] != 2 || payload[3] != 0x30 || payload[4] != 1 {
			s.Complain("a request that is not SET_CONFIG with the radio mode and the RSSI: % x % x", head, payload)
			continue
		}
		s.Lock()
		if !s.Mute {
			status := byte(0)
			if s.Refuse {
				status = 1
			} else {
				s.Mode = payload[2]
			}
			_, _ = c.Write([]byte{0xA5, 0x01, 0x04, 0x01, status})
		}
		s.Unlock()
	}
}

// Receive has the receiver pass a telegram on, without the length in front, to
// whoever is connected.
func (s *Stick) Receive(telegram []byte) {
	s.Lock()
	defer s.Unlock()
	message := append([]byte{0xA5, 0x42, 0x03, byte(len(telegram))}, telegram...)
	message = append(message, 125) // -60 dBm
	for _, c := range s.conns {
		_, _ = c.Write(message)
	}
}

// Meter makes telegrams.
type Meter struct {
	ID     string // eight digits
	Medium byte
	Status byte
	Key    string // 32 digits; "" for one that does not encrypt
	// Link: the extended link layer encrypts, not the transport layer.
	Link   bool
	Access byte
	// Converter is the number of the radio that sends for the meter, if it has
	// none of its own.
	Converter string
}

// Repeated is a telegram as a repeater sends it again.
func Repeated(telegram []byte) []byte {
	t := slices.Clone(telegram)
	switch t[9] {
	case 0x8D:
		t[10] |= 0x12 // in the communication control
	case 0x7A:
		t[12] |= 0x01 // in the configuration
	}
	return t
}

// Telegram is the next one of a meter: records in hexadecimal.
func (m *Meter) Telegram(records string) []byte {
	m.Access++
	address := m.address(m.ID)
	sender := address
	header := []byte{0x7A}
	if m.Converter != "" {
		sender = m.address(m.Converter)
		header = append(append([]byte{0x72}, address[2:6]...), 0x2D, 0x2C, address[6], address[7])
	}
	header = append(header, m.Access, m.Status)
	plain := unhex(strings.ReplaceAll(records, " ", ""))
	out := append([]byte{0x44}, sender...)
	switch {
	case m.Key == "":
		return append(append(append(out, header...), 0, 0), plain...)
	case m.Link:
		layer := append(append(header, 0, 0), plain...)
		layer = append(binary.LittleEndian.AppendUint16(nil, crc(layer)), layer...)
		control, session := byte(0x20), []byte{m.Access, 0x12, 0, 0x20}
		counter := append(append(append(slices.Clone(sender), control), session...), 0, 0, 0)
		cipher.NewCTR(m.block(), counter).XORKeyStream(layer, layer)
		return append(append(append(out, 0x8D, control, m.Access), session...), layer...)
	default:
		plain = append([]byte{0x2F, 0x2F}, plain...)
		for len(plain)%16 != 0 {
			plain = append(plain, 0x2F)
		}
		iv := append(slices.Clone(address), bytes.Repeat([]byte{m.Access}, 8)...)
		cipher.NewCBCEncrypter(m.block(), iv).CryptBlocks(plain, plain)
		return append(append(append(out, header...), byte(len(plain)/16)<<4, 5), plain...)
	}
}

func (m *Meter) block() cipher.Block {
	b, err := aes.NewCipher(unhex(m.Key))
	if err != nil {
		panic(err)
	}
	return b
}

func (m *Meter) address(id string) []byte {
	n := unhex(id)
	slices.Reverse(n)
	return append(append([]byte{0x2D, 0x2C}, n...), 0x1B, m.Medium)
}

func unhex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

func crc(b []byte) uint16 {
	c := uint16(0)
	for _, x := range b {
		for i := 7; i >= 0; i-- {
			top := c>>15 ^ uint16(x>>i&1)
			c = c<<1 ^ top*0x3D65
		}
	}
	return ^c
}
