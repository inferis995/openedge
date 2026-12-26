package modbus

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"github.com/goburrow/serial"
)

const (
	funcWriteCoil      = 5
	funcWriteRegister  = 6
	funcWriteCoils     = 15
	funcWriteRegisters = 16
	funcMaskWrite      = 22

	// maxRegisters is the most one request can read; of bits it is sixteen
	// times that.
	maxRegisters = 125
	maxPDU       = 253
)

// Client is one connection, to one device or to a line with more of them. One
// request at a time.
type Client struct {
	cfg Config

	mu     sync.Mutex
	conn   link
	closed bool
	seq    uint16
	// heard is when the last answer came.
	heard time.Time
	// free is when the line may be spoken on again: between two frames there
	// is a silence, that says where one ends.
	free time.Time
	// unanswered is the last request nobody answered to, and until when an
	// answer to it may still come: it does not say to which request it is.
	unanswered      []byte
	unansweredUntil time.Time
	// noMask are the units without function 22.
	noMask map[byte]bool

	// Of Read only, which is called by one at a time.
	units map[byte]*unit
	// probeAt is when a unit that does not answer may be asked again.
	probeAt time.Time
	// refusedPause is how long a refused address is not asked again.
	refusedPause time.Duration
}

// link is a connection whose reads and writes end.
type link interface {
	Read([]byte) (int, error)
	Write([]byte) (int, error)
	Close() error
	SetDeadline(time.Time) error
}

// NewClient prepares a client; the first request opens the connection.
func NewClient(cfg *Config) *Client {
	return &Client{cfg: *cfg, noMask: map[byte]bool{}, units: map[byte]*unit{}, refusedPause: time.Minute}
}

// Close ends the connection, for good.
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.drop()
	c.closed = true
}

// reconnect makes the next request open another connection.
func (c *Client) reconnect() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.drop()
}

func (c *Client) drop() {
	if c.conn != nil {
		_ = c.conn.Close()
		c.conn = nil
	}
}

func (c *Client) open(ctx context.Context) error {
	if c.closed {
		return errors.New("the gateway's configuration has changed, or it was switched off")
	}
	c.unanswered = nil
	if c.cfg.Device != "" {
		p, err := serial.Open(&serial.Config{Address: c.cfg.Device, BaudRate: c.cfg.Baud, DataBits: c.cfg.DataBits,
			StopBits: c.cfg.StopBits, Parity: c.cfg.Parity, Timeout: 20 * time.Millisecond})
		if err != nil {
			return fmt.Errorf("the serial port %s does not open: %w", c.cfg.Device, err)
		}
		c.conn = &line{Port: p}
		return nil
	}
	d := net.Dialer{Timeout: c.cfg.Timeout}
	conn, err := d.DialContext(ctx, "tcp", c.cfg.Addr())
	if err != nil {
		return fmt.Errorf("%s does not answer: %w", c.cfg.Addr(), err)
	}
	c.conn = conn
	return nil
}

// line is a serial port with the deadlines of a network connection.
type line struct {
	serial.Port
	deadline time.Time
}

func (l *line) SetDeadline(t time.Time) error { l.deadline = t; return nil }

func (l *line) Read(b []byte) (int, error) {
	for {
		n, err := l.Port.Read(b)
		switch {
		case errors.Is(err, serial.ErrTimeout):
			if time.Now().After(l.deadline) {
				return 0, os.ErrDeadlineExceeded
			}
		case err == nil && n == 0:
			return 0, io.EOF // the port is gone, with its adapter
		default:
			return n, err
		}
	}
}

// NoAnswerError is a unit that did not answer, or not with something that can
// be read.
type NoAnswerError struct {
	Unit byte
	Why  string
}

func (e NoAnswerError) Error() string {
	return fmt.Sprintf("unit %d does not answer: %s", e.Unit, e.Why)
}

// BadAnswerError is a unit that is there, and answers with something else than
// what it was asked for.
type BadAnswerError struct{ Why string }

func (e BadAnswerError) Error() string { return "the device's answer is wrong: " + e.Why }

// Exception is a request that the device answered with a refusal.
type Exception struct{ Function, Code byte }

func (e Exception) Error() string {
	what := map[byte]string{
		1:  fmt.Sprintf("the device does not have function %d", e.Function),
		2:  "the device does not have this address",
		3:  "the device does not accept the request for this address",
		4:  "the device failed while doing it",
		5:  "the device needs more time",
		6:  "the device is busy",
		8:  "the memory of the device is damaged",
		10: "the converter has no way to the unit",
		11: "the unit does not answer to the converter",
	}[e.Code]
	if what == "" {
		what = "the device refused the request"
	}
	return fmt.Sprintf("%s (exception %d)", what, e.Code)
}

// quiet is for how long a device keeps, as far as is certain, a connection on
// which nothing is said.
const quiet = 5 * time.Second

// request sends a request and returns the data of its answer, which has to be
// size bytes long. The caller holds the lock.
//
// Many devices close a connection that has been quiet for a while. A request to
// read that finds it closed is sent again on a new one. One to write is not: it
// may have arrived, and a command must not be given twice. It gets a new
// connection beforehand.
func (c *Client) request(ctx context.Context, unit, function byte, data []byte, size int) ([]byte, error) {
	writes := function >= funcWriteCoil
	if writes && c.cfg.Device == "" && time.Since(c.heard) > quiet {
		c.drop()
	}
	pdu := append([]byte{function}, data...)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		used := c.conn != nil
		if !used {
			if err := c.open(ctx); err != nil {
				return nil, err
			}
		}
		answer, err := c.exchange(unit, pdu, 1+size)
		var none NoAnswerError
		var bad BadAnswerError
		switch {
		case err == nil && answer[0] != function:
			c.heard = time.Now()
			return nil, Exception{function, answer[1]}
		case err == nil:
			c.heard = time.Now()
			return answer[1:], nil
		case errors.As(err, &none), errors.As(err, &bad):
			if writes {
				return nil, fmt.Errorf("no confirmation came, and the value may have arrived: %w", err)
			}
			return nil, err
		}
		// Whatever else went wrong leaves the connection in an unknown state.
		c.drop()
		if writes {
			return nil, fmt.Errorf("the connection to %s was lost before the confirmation, and the value may have arrived: %w", c.cfg.Addr(), err)
		}
		if !used {
			return nil, fmt.Errorf("the connection to %s was lost: %w", c.cfg.Addr(), err)
		}
	}
}

// exchange sends a request and waits for its answer: n bytes, or the two of an
// exception.
func (c *Client) exchange(unit byte, pdu []byte, n int) ([]byte, error) {
	if c.cfg.RTU {
		return c.exchangeRTU(unit, pdu, n)
	}
	c.seq++
	req := make([]byte, 7, 7+len(pdu))
	binary.BigEndian.PutUint16(req, c.seq)
	binary.BigEndian.PutUint16(req[4:], uint16(1+len(pdu)))
	req[6] = unit
	_ = c.conn.SetDeadline(time.Now().Add(c.cfg.Timeout))
	if _, err := c.conn.Write(append(req, pdu...)); err != nil {
		return nil, err
	}
	head := make([]byte, 7)
	for {
		if k, err := io.ReadFull(c.conn, head); err != nil {
			if k == 0 && errors.Is(err, os.ErrDeadlineExceeded) {
				return nil, NoAnswerError{unit, fmt.Sprintf("nothing came in %v", c.cfg.Timeout)}
			}
			return nil, err
		}
		size := int(binary.BigEndian.Uint16(head[4:])) - 1
		if head[2] != 0 || head[3] != 0 || size < 1 || size > maxPDU {
			return nil, fmt.Errorf("what answers is not Modbus TCP (% X): is it a converter in transparent mode? Its transport is rtuovertcp", head)
		}
		answer := make([]byte, size)
		if _, err := io.ReadFull(c.conn, answer); err != nil {
			return nil, err
		}
		// The answer to a request that was given up on would be read as the
		// answer to this one: other tags' values, with good quality.
		if binary.BigEndian.Uint16(head) != c.seq {
			continue
		}
		if size == n && answer[0] == pdu[0] || size == 2 && answer[0] == pdu[0]|0x80 {
			return answer, nil
		}
		return nil, BadAnswerError{fmt.Sprintf("%d bytes and not %d to function %d (% X)", size, n, pdu[0], answer[:min(size, 8)])}
	}
}

func (c *Client) exchangeRTU(unit byte, pdu []byte, n int) ([]byte, error) {
	req := append([]byte{unit}, pdu...)
	req = binary.LittleEndian.AppendUint16(req, crc16(req))
	if err := c.discard(req); err != nil {
		return nil, err
	}
	time.Sleep(time.Until(c.free))
	wait := c.cfg.Timeout + c.onTheLine(len(req)+n+3)
	deadline := time.Now().Add(wait)
	_ = c.conn.SetDeadline(deadline)
	if _, err := c.conn.Write(req); err != nil {
		return nil, err
	}
	defer func() {
		c.free = time.Now().Add(max(c.onTheLine(4), 1750*time.Microsecond))
	}()
	// The answer is looked for in all that comes: a line has noise, the late
	// answers of others, and adapters that give back what is sent.
	var got []byte
	buf := make([]byte, 512)
	for {
		k, err := c.conn.Read(buf)
		if got = append(got, buf[:k]...); k > 0 {
			if a := findRTU(got, unit, pdu[0], n); a != nil {
				if bytes.Equal(req, c.unanswered) {
					// The same was asked twice, and the second answer may come.
					c.unansweredUntil = deadline
				}
				return a, nil
			}
		}
		if errors.Is(err, os.ErrDeadlineExceeded) || len(got) > 4096 {
			c.unanswered, c.unansweredUntil = req, time.Now().Add(c.cfg.Timeout)
			if len(got) > 0 {
				return nil, NoAnswerError{unit, fmt.Sprintf("what came is not an answer (%d bytes: % X); check speed, parity and wiring", len(got), got[:min(len(got), 16)])}
			}
			return nil, NoAnswerError{unit, fmt.Sprintf("nothing came in %v", wait.Round(time.Millisecond))}
		}
		if err != nil {
			return nil, err
		}
	}
}

// onTheLine is the time that many bytes take on the serial line, 0 when its
// speed is not known.
func (c *Client) onTheLine(n int) time.Duration {
	if c.cfg.Device == "" {
		return 0
	}
	return time.Duration(n) * 11 * time.Second / time.Duration(c.cfg.Baud)
}

// discard throws away what is still to come of a request that was given up on:
// its answer has nothing that tells it from the one to another request to the
// same unit, and would be other tags' values with good quality.
func (c *Client) discard(req []byte) error {
	if c.unanswered == nil {
		return nil
	}
	until := time.Now().Add(time.Millisecond)
	if req[0] == c.unanswered[0] && !bytes.Equal(req, c.unanswered) && c.unansweredUntil.After(until) {
		until = c.unansweredUntil
	}
	_ = c.conn.SetDeadline(until)
	buf := make([]byte, 512)
	for {
		if _, err := c.conn.Read(buf); errors.Is(err, os.ErrDeadlineExceeded) {
			break
		} else if err != nil {
			return err
		}
	}
	if !time.Now().Before(c.unansweredUntil) {
		c.unanswered = nil
	}
	return nil
}

// findRTU looks for the answer in what came, nil if it is not there yet.
func findRTU(got []byte, unit, function byte, n int) []byte {
	for ; len(got) >= 5; got = got[1:] {
		size := n
		if got[1] == function|0x80 {
			size = 2
		}
		if got[0] != unit || got[1]&0x7F != function || len(got) < size+3 {
			continue
		}
		if crc16(got[:size+1]) == binary.LittleEndian.Uint16(got[size+1:]) {
			return got[1 : size+1]
		}
	}
	return nil
}

func crc16(b []byte) uint16 {
	crc := uint16(0xFFFF)
	for _, x := range b {
		crc ^= uint16(x)
		for i := 0; i < 8; i++ {
			carry := crc & 1
			if crc >>= 1; carry != 0 {
				crc ^= 0xA001
			}
		}
	}
	return crc
}
