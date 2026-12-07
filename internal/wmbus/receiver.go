package wmbus

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/goburrow/serial"
)

// Receiver reads a stick: it opens the port (again after a failure), sets
// the radio mode, and hands each telegram to OnFrame.
type Receiver struct {
	cfg   GatewayConfig
	stick Stick

	// OnFrame receives each telegram (from the receiving goroutine).
	OnFrame func(Frame)
	// OnState says whether the stick is open (up) or why not.
	OnState func(up bool, err error)
}

// NewReceiver prepares a receiver for a gateway's settings.
func NewReceiver(cfg *GatewayConfig) (*Receiver, error) {
	s, err := NewStick(cfg.Stick)
	if err != nil {
		return nil, err
	}
	if _, err := s.Setup(cfg.Mode); err != nil {
		return nil, err
	}
	return &Receiver{cfg: *cfg, stick: s}, nil
}

type port interface {
	io.ReadWriteCloser
}

func (r *Receiver) open(ctx context.Context) (port, error) {
	if r.cfg.Transport == "tcp" {
		var d net.Dialer
		c, err := d.DialContext(ctx, "tcp", r.cfg.Address())
		if err != nil {
			return nil, fmt.Errorf("wmbus: %s: %w", r.cfg.Address(), err)
		}
		return c, nil
	}
	p, err := serial.Open(&serial.Config{Address: r.cfg.Device, BaudRate: r.cfg.Baud, DataBits: 8, StopBits: 1,
		Parity: "N", Timeout: 200 * time.Millisecond})
	if err != nil {
		return nil, fmt.Errorf("wmbus: serial %s: %w", r.cfg.Device, err)
	}
	return p, nil
}

// Run receives until ctx ends.
func (r *Receiver) Run(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		err := r.session(ctx)
		if ctx.Err() != nil {
			return
		}
		if r.OnState != nil {
			r.OnState(false, err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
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

func (r *Receiver) session(ctx context.Context) error {
	p, err := r.open(ctx)
	if err != nil {
		return err
	}
	// Closed here, by the goroutine that reads: the reads time out (the
	// serial port's 200 ms, a deadline on a connection), so a canceled
	// context is seen within a second.
	defer func() { _ = p.Close() }()
	setup, _ := r.stick.Setup(r.cfg.Mode)
	for _, req := range setup {
		if _, err := p.Write(req); err != nil {
			return fmt.Errorf("wmbus: setting the stick up: %w", err)
		}
	}
	if r.OnState != nil {
		r.OnState(true, nil)
	}
	buf := make([]byte, 0, 4096)
	chunk := make([]byte, 1024)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if c, ok := p.(net.Conn); ok {
			_ = c.SetReadDeadline(time.Now().Add(time.Second))
		}
		n, err := p.Read(chunk)
		if n > 0 {
			buf = append(buf, chunk[:n]...)
			frames, used := r.stick.Decode(buf)
			buf = append(buf[:0], buf[used:]...)
			if len(buf) > 2048 {
				buf = buf[:0] // never a frame: noise
			}
			for _, f := range frames {
				if r.OnFrame != nil {
					r.OnFrame(f)
				}
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if isTimeout(err) {
				continue
			}
			return err
		}
	}
}
