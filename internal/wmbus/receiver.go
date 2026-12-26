package wmbus

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/goburrow/serial"
)

// The receiver is an IMST iM871A, or a stick with its firmware. Its messages
// (WM-Bus HCI) are
//
//	A5, what follows and the endpoint, message, length, payload, [time 4], [RSSI 1], [CRC 2]
//
// and a telegram received is one of them.
const (
	startOfMessage = 0xA5
	deviceEndpoint = 1
	radioEndpoint  = 2
	setConfig      = 3 // to the device
	setConfigDone  = 4 // from it
	received       = 3 // from the radio
	withCRC        = 0x80
	withRSSI       = 0x40
	withTime       = 0x20
)

// modes are the radio modes as the receiver numbers them.
var modes = map[string]byte{"S1": 0, "T1": 3, "C1": 7}

const (
	dialTimeout = 5 * time.Second
	poll        = 200 * time.Millisecond
	minPause    = time.Second
	maxPause    = 30 * time.Second
)

var (
	// answerIn is how long a receiver has to answer.
	answerIn = 5 * time.Second
	// silence is how long nothing is received before the receiver is given its
	// settings again. If it lost its supply it is back with its own, and hears
	// nobody; if it is gone it does not answer.
	silence = time.Minute
)

// Frame is a telegram as received, from its length on.
type Frame struct {
	Data []byte
	RSSI int // the strength of the signal in dBm, 0 when it is not known
}

// Listen receives until ctx ends. State has nil when the receiver answers and
// the error when it no longer does; it is opened again after a pause. Telegram
// has each telegram. Both are called one at a time.
func Listen(ctx context.Context, cfg *Config, state func(error), telegram func(Frame)) {
	for pause := minPause; ctx.Err() == nil; pause = min(2*pause, maxPause) {
		err := session(ctx, cfg, func() { pause = minPause; state(nil) }, telegram)
		if ctx.Err() != nil {
			return
		}
		state(err)
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
	}
}

// port is a receiver: a serial port, or a TCP connection.
type port interface {
	Read([]byte) (int, error)
	Write([]byte) (int, error)
	Close() error
}

func open(ctx context.Context, cfg *Config) (port, error) {
	if cfg.Device != "" {
		p, err := serial.Open(&serial.Config{Address: cfg.Device, BaudRate: cfg.Baud, DataBits: 8, StopBits: 1, Parity: "N", Timeout: poll})
		if err != nil {
			return nil, fmt.Errorf("the serial port %s does not open: %w", cfg.Device, err)
		}
		return p, nil
	}
	d := net.Dialer{Timeout: dialTimeout}
	c, err := d.DialContext(ctx, "tcp", cfg.address())
	if err != nil {
		return nil, fmt.Errorf("the serial server does not answer: %w", err)
	}
	return c, nil
}

// session receives until the receiver is lost.
func session(ctx context.Context, cfg *Config, up func(), telegram func(Frame)) error {
	port, err := open(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = port.Close() }()
	settings := []byte{startOfMessage, deviceEndpoint, setConfig, 6,
		0,                     // not to be kept
		0x02, modes[cfg.Mode], // the radio mode
		0x30, 0x01, 0x00} // the RSSI with each telegram, without the time
	var asked time.Time // the settings were sent and the answer is awaited
	heard := time.Time{}
	var buf []byte
	for working := false; ctx.Err() == nil; {
		now := time.Now()
		if asked.IsZero() && now.Sub(heard) >= silence {
			if c, ok := port.(net.Conn); ok {
				_ = c.SetWriteDeadline(now.Add(answerIn))
			}
			if _, err := port.Write(settings); err != nil {
				return fmt.Errorf("writing to the receiver: %w", err)
			}
			asked = now
		}
		if !asked.IsZero() && now.Sub(asked) > answerIn {
			return fmt.Errorf("the receiver at %s does not answer: check the port, its speed (%d) and that it is an iM871A", cfg.address(), cfg.Baud)
		}
		b, err := read(port)
		if err != nil {
			return fmt.Errorf("the connection to the receiver was lost: %w", err)
		}
		messages, rest := split(append(buf, b...))
		buf = bytes.Clone(rest)
		for _, m := range messages {
			asked, heard = time.Time{}, time.Now()
			if m.endpoint == deviceEndpoint && m.id == setConfigDone && len(m.payload) > 0 && m.payload[0] != 0 {
				return fmt.Errorf("the receiver refuses the radio mode %s", cfg.Mode)
			}
			if !working {
				working = true
				up()
			}
			if m.endpoint == radioEndpoint && m.id == received {
				telegram(Frame{Data: append([]byte{byte(len(m.payload))}, m.payload...), RSSI: m.rssi})
			}
		}
	}
	return ctx.Err()
}

// read waits a moment for bytes.
func read(port io.Reader) ([]byte, error) {
	if c, ok := port.(net.Conn); ok {
		_ = c.SetReadDeadline(time.Now().Add(poll))
	}
	b := make([]byte, 1024)
	n, err := port.Read(b)
	var timeout net.Error
	switch {
	case n > 0:
		return b[:n], nil
	case errors.Is(err, serial.ErrTimeout), errors.As(err, &timeout) && timeout.Timeout():
		return nil, nil
	case err == nil: // the stick was unplugged
		err = io.EOF
	}
	return nil, err
}

type message struct {
	endpoint, id byte
	payload      []byte
	rssi         int
}

// split takes the messages out of what was received, and gives back the
// beginning of the next one. What is not a message is skipped: the port may
// have been opened in the middle of one.
func split(b []byte) (messages []message, rest []byte) {
	for {
		i := bytes.IndexByte(b, startOfMessage)
		if i < 0 {
			return messages, nil
		}
		b = b[i:]
		if len(b) < 4 {
			return messages, b
		}
		m := message{endpoint: b[1] & 0x0F, id: b[2]}
		if b[1]&0x10 != 0 || m.endpoint < 1 || m.endpoint > 3 {
			b = b[1:]
			continue
		}
		end := 4 + int(b[3])
		size, rssi := end, 0
		if b[1]&withTime != 0 {
			size += 4
		}
		if b[1]&withRSSI != 0 {
			rssi = size
			size++
		}
		if b[1]&withCRC != 0 {
			size += 2
		}
		if len(b) < size {
			return messages, b
		}
		m.payload = b[4:end]
		if rssi > 0 {
			m.rssi = dBm(b[rssi])
		}
		messages = append(messages, m)
		b = b[size:]
	}
}

// dBm is the strength of a signal from the receiver's byte, by the line through
// the points of IMST's manual: 45 is -100 dBm, 205 is -20.
func dBm(v byte) int { return -100 + (int(v)-45)/2 }
