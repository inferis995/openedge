package mbus

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/goburrow/serial"
)

// ErrNoAnswer is a meter that did not answer.
var ErrNoAnswer = errors.New("mbus: no answer")

// ErrCollision is more than one meter answering at once (a secondary
// address search narrows it down).
var ErrCollision = errors.New("mbus: collision")

// Config is how to reach the bus.
type Config struct {
	// Address is "host:port" of a serial-over-TCP level converter, or a
	// serial device ("/dev/ttyUSB0") when Serial is set.
	Address string
	Serial  bool
	Baud    int // 2400 by default
	// Timeout for a meter's answer to start; a frame then has the time it
	// takes at the baud rate.
	Timeout time.Duration
}

// Client asks meters on one bus, one request at a time.
type Client struct {
	cfg  Config
	mu   sync.Mutex
	conn io.ReadWriteCloser
}

// NewClient prepares a client; it connects on the first request.
func NewClient(cfg *Config) *Client {
	c := &Client{cfg: *cfg}
	if c.cfg.Baud <= 0 {
		c.cfg.Baud = 2400
	}
	if c.cfg.Timeout <= 0 {
		c.cfg.Timeout = time.Second
	}
	return c
}

// Close drops the connection.
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dropLocked()
}

func (c *Client) dropLocked() {
	if c.conn != nil {
		_ = c.conn.Close()
		c.conn = nil
	}
}

type deadlineConn interface {
	SetReadDeadline(time.Time) error
}

func (c *Client) connectLocked(ctx context.Context) error {
	if c.conn != nil {
		return nil
	}
	if c.cfg.Serial {
		p, err := serial.Open(&serial.Config{Address: c.cfg.Address, BaudRate: c.cfg.Baud, DataBits: 8,
			StopBits: 1, Parity: "E", Timeout: 50 * time.Millisecond})
		if err != nil {
			return fmt.Errorf("mbus: serial %s: %w", c.cfg.Address, err)
		}
		c.conn = p
		return nil
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", c.cfg.Address)
	if err != nil {
		return fmt.Errorf("mbus: converter %s: %w", c.cfg.Address, err)
	}
	c.conn = conn
	return nil
}

// frameTime is how long n bytes take on the wire (11 bits each), with a
// margin for the converter.
func (c *Client) frameTime(n int) time.Duration {
	return time.Duration(n*11)*time.Second/time.Duration(c.cfg.Baud) + 200*time.Millisecond
}

// exchange sends a request and reads one answer; expectNone is a request
// that is not answered (a broadcast).
func (c *Client) exchange(ctx context.Context, req []byte) (Frame, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.connectLocked(ctx); err != nil {
		return Frame{}, err
	}
	// Bytes left from an earlier answer (a late meter) belong to nobody.
	c.drainLocked()
	if _, err := c.conn.Write(req); err != nil {
		c.dropLocked()
		return Frame{}, err
	}
	f, err := c.readFrameLocked(ctx)
	if err != nil && !errors.Is(err, ErrNoAnswer) && !errors.Is(err, ErrCollision) {
		c.dropLocked()
	}
	return f, err
}

func (c *Client) drainLocked() {
	dc, ok := c.conn.(deadlineConn)
	if !ok {
		return
	}
	buf := make([]byte, 256)
	for {
		_ = dc.SetReadDeadline(time.Now().Add(5 * time.Millisecond))
		if n, err := c.conn.Read(buf); n == 0 || err != nil {
			break
		}
	}
	_ = dc.SetReadDeadline(time.Time{})
}

// readFrameLocked reads until one whole frame has arrived, the first byte
// within Timeout. Bytes that make no frame are a collision.
func (c *Client) readFrameLocked(ctx context.Context) (Frame, error) {
	var buf []byte
	tmp := make([]byte, 512)
	deadline := time.Now().Add(c.cfg.Timeout)
	for {
		if ctx.Err() != nil {
			return Frame{}, ctx.Err()
		}
		if dc, ok := c.conn.(deadlineConn); ok {
			_ = dc.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
		}
		n, err := c.conn.Read(tmp)
		if n > 0 {
			buf = append(buf, tmp[:n]...)
			f, perr := ParseFrame(buf)
			switch {
			case perr == nil:
				if f.Length != len(buf) && !f.Ack {
					return f, ErrCollision // more than one frame's worth
				}
				if f.Ack && len(buf) > 1 {
					return f, ErrCollision
				}
				return f, nil
			case errors.Is(perr, errNeedMore):
				// A long frame on its way: the time its length takes.
				if buf[0] == 0x68 && len(buf) >= 2 {
					deadline = time.Now().Add(c.frameTime(int(buf[1]) + 6))
				}
			default:
				return Frame{}, fmt.Errorf("%w: % x", ErrCollision, buf)
			}
		}
		if err != nil && !isTimeout(err) {
			return Frame{}, err
		}
		if time.Now().After(deadline) {
			if len(buf) > 0 {
				if len(buf) == 1 && buf[0] == ack {
					return Frame{Ack: true, Length: 1}, nil
				}
				return Frame{}, fmt.Errorf("%w: % x", ErrCollision, buf)
			}
			return Frame{}, ErrNoAnswer
		}
	}
}

func isTimeout(err error) bool {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	return errors.Is(err, serial.ErrTimeout) || strings.Contains(err.Error(), "timeout")
}

// Ping resets a meter's link (SND_NKE) and says whether it acknowledged.
func (c *Client) Ping(ctx context.Context, addr byte) error {
	f, err := c.exchange(ctx, SndNKE(addr))
	if err != nil {
		return err
	}
	if !f.Ack {
		return fmt.Errorf("mbus: %d answered SND_NKE with a frame, not an ACK", addr)
	}
	return nil
}

// Select selects the meter with a secondary address (wildcards allowed):
// nil when exactly one acknowledged.
func (c *Client) Select(ctx context.Context, id string) error {
	req, err := SelectSecondary(id, 0xFFFF, 0xFF, 0xFF)
	if err != nil {
		return err
	}
	f, err := c.exchange(ctx, req)
	if err != nil {
		return err
	}
	if !f.Ack {
		return ErrCollision
	}
	return nil
}

// Read asks a meter (a primary address, or AddrSecondary after Select) for
// its data, every telegram of a multi-telegram answer.
func (c *Client) Read(ctx context.Context, addr byte) (*Telegram, error) {
	var out *Telegram
	fcb := true
	for i := 0; i < 16; i++ {
		f, err := c.exchange(ctx, ReqUD2(addr, fcb))
		if err != nil && errors.Is(err, ErrNoAnswer) && i == 0 {
			// Once more: a meter that was asleep or missed the frame.
			f, err = c.exchange(ctx, ReqUD2(addr, fcb))
		}
		if err != nil {
			return out, err
		}
		if f.Ack {
			return out, fmt.Errorf("mbus: %d answered REQ_UD2 with an ACK, not its data", addr)
		}
		t, err := ParseRSPUD(f.CI, f.Data)
		if err != nil {
			return out, err
		}
		if out == nil {
			out = t
		} else {
			base := len(out.Records)
			for j := range t.Records {
				t.Records[j].Index = base + j
			}
			out.Records = append(out.Records, t.Records...)
		}
		if !t.MoreFollows {
			return out, nil
		}
		fcb = !fcb
	}
	return out, nil
}
