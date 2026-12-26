package mbus

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/goburrow/serial"
)

var (
	// ErrNoAnswer is a meter that does not answer.
	ErrNoAnswer = errors.New("the meter does not answer")
	// ErrGarbled is an answer that is not one: more meters speaking at once,
	// or noise on the line.
	ErrGarbled = errors.New("the answer is garbled: more meters at the same address, or noise on the bus")

	errNoData = errors.New("the meter answers, and has no data to give now")
)

// LinkError is an error of the way to the bus, not of a meter: the converter
// or the serial port.
type LinkError struct{ Err error }

func (e LinkError) Error() string { return e.Err.Error() }
func (e LinkError) Unwrap() error { return e.Err }

const (
	dialTimeout  = 5 * time.Second
	writeTimeout = 5 * time.Second
	poll         = 50 * time.Millisecond
	tries        = 3
	// A meter with more than this to say is one that never stops.
	maxTelegrams = 32
)

// Client asks the meters of one bus. The bus carries one conversation at a
// time: a scan for new meters and the regular readings take turns.
type Client struct {
	cfg  Config
	ctx  context.Context
	stop context.CancelFunc

	mu   sync.Mutex
	conn interface { // a serial port, or a TCP connection
		Read([]byte) (int, error)
		Write([]byte) (int, error)
		Close() error
	}
	// late: something may still arrive that answers an earlier request.
	late bool
	// selected: a meter may still answer at the address of the selected one.
	selected bool
}

// NewClient prepares a client; it connects at the first request.
func NewClient(cfg *Config) *Client {
	c := &Client{cfg: *cfg}
	c.ctx, c.stop = context.WithCancel(context.Background())
	return c
}

// Close ends the conversation under way and the connection.
func (c *Client) Close() {
	c.stop()
	c.Disconnect()
}

// Disconnect ends the connection; the next request makes a new one.
func (c *Client) Disconnect() {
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

// Connect connects to the converter, or opens the port, if it is not so
// already.
func (c *Client) Connect(ctx context.Context) error {
	return c.talk(ctx, func(context.Context) error { return nil })
}

func (c *Client) connect(ctx context.Context) error {
	if c.conn != nil {
		return nil
	}
	if c.cfg.Device != "" {
		p, err := serial.Open(&serial.Config{Address: c.cfg.Device, BaudRate: c.cfg.Baud, DataBits: 8, StopBits: 1, Parity: "E", Timeout: poll})
		if err != nil {
			return LinkError{fmt.Errorf("the serial port %s does not open: %w", c.cfg.Device, err)}
		}
		c.conn = p
	} else {
		// A converter that lost its power is noticed even between two readings.
		d := net.Dialer{Timeout: dialTimeout, KeepAliveConfig: net.KeepAliveConfig{Enable: true, Idle: 15 * time.Second, Interval: 5 * time.Second, Count: 3}}
		conn, err := d.DialContext(ctx, "tcp", c.cfg.address())
		if err != nil {
			return LinkError{fmt.Errorf("the converter does not answer: %w", err)}
		}
		c.conn = conn
	}
	c.late, c.selected = true, true
	return nil
}

// talk has the bus for one conversation. A converter may have closed a
// connection that was idle: what fails on an old one is done again on a new
// one.
func (c *Client) talk(ctx context.Context, conversation func(context.Context) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(c.ctx, cancel)()
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		old := c.conn != nil
		if err := c.connect(ctx); err != nil {
			return err
		}
		err := conversation(ctx)
		if !errors.As(err, new(LinkError)) {
			return err
		}
		c.drop()
		if !old {
			return err
		}
	}
}

// bits is how long n bits take on the bus.
func (c *Client) bits(n int) time.Duration {
	return time.Duration(n) * time.Second / time.Duration(c.cfg.Baud)
}

// request sends a request and reads its answer, more times if there is none or
// it is garbled. A repeated request is the same, FCB included: a meter that had
// answered answers the same again.
func (c *Client) request(ctx context.Context, req []byte, times int, valid func(*frame) error) (frame, error) {
	for {
		f, err := c.exchange(ctx, req)
		if err == nil {
			err = valid(&f)
			c.late = err != nil // it may be the answer to an earlier request, and this one's is to come
		}
		times--
		if err == nil || times <= 0 || (!errors.Is(err, ErrNoAnswer) && !errors.Is(err, ErrGarbled) && !errors.Is(err, errNoData)) {
			return f, err
		}
	}
}

func (c *Client) exchange(ctx context.Context, req []byte) (frame, error) {
	if c.late {
		if err := c.drain(ctx); err != nil {
			return frame{}, err
		}
	}
	c.late = true
	if t, ok := c.conn.(interface{ SetWriteDeadline(time.Time) error }); ok {
		_ = t.SetWriteDeadline(time.Now().Add(writeTimeout))
	}
	if _, err := c.conn.Write(req); err != nil {
		return frame{}, LinkError{fmt.Errorf("writing on the bus: %w", err)}
	}
	var got []byte
	end := time.Now().Add(c.cfg.Timeout)
	for {
		b, err := c.read(ctx)
		if err != nil {
			return frame{}, err
		}
		if len(b) > 0 {
			got = append(got, b...)
			f, err := parseFrame(got)
			if err == nil {
				c.late = false
				return f, nil
			}
			if !errors.Is(err, errNeedMore) {
				return frame{}, err
			}
			// The rest arrives at the speed of the bus, and a converter may
			// hold it back for a moment.
			rest := 260
			if len(got) > 1 {
				rest = int(got[1]) + 6
			}
			end = time.Now().Add(c.bits(11*rest) + 500*time.Millisecond)
		}
		if time.Now().After(end) {
			if len(got) > 0 {
				return frame{}, ErrGarbled
			}
			return frame{}, ErrNoAnswer
		}
	}
}

// drain lets what is still on its way arrive, until the bus is quiet: it
// answers a request that nobody waits for any more.
func (c *Client) drain(ctx context.Context) error {
	quiet := c.bits(33) + poll
	last := time.Now()
	for end := last.Add(5 * time.Second); time.Since(last) < quiet && time.Now().Before(end); {
		b, err := c.read(ctx)
		if err != nil {
			return err
		}
		if len(b) > 0 {
			last = time.Now()
		}
	}
	c.late = false
	return nil
}

// read waits a moment for bytes.
func (c *Client) read(ctx context.Context) ([]byte, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if t, ok := c.conn.(interface{ SetReadDeadline(time.Time) error }); ok {
		_ = t.SetReadDeadline(time.Now().Add(poll))
	}
	b := make([]byte, 512)
	n, err := c.conn.Read(b)
	var timeout net.Error
	switch {
	case n > 0:
		return b[:n], nil
	case errors.Is(err, serial.ErrTimeout), errors.As(err, &timeout) && timeout.Timeout():
		return nil, nil
	case err == nil: // a serial adapter that was unplugged
		err = io.EOF
	}
	return nil, LinkError{fmt.Errorf("the connection to the bus was closed: %w", err)}
}

func wantAck(f *frame) error {
	if !f.ack {
		return ErrGarbled
	}
	return nil
}

// reset has a meter start counting its requests again (SND_NKE).
func (c *Client) reset(ctx context.Context, to byte, times int) error {
	_, err := c.request(ctx, shortFrame(cSndNKE, to), times, wantAck)
	return err
}

// choose selects the meters with an identification number, for the address of
// the selected one. The others stop answering there.
func (c *Client) choose(ctx context.Context, id string, times int) error {
	req, err := selectFrame(id)
	if err != nil {
		return err
	}
	c.selected = true
	_, err = c.request(ctx, req, times, wantAck)
	if errors.Is(err, ErrNoAnswer) {
		c.selected = false
	}
	return err
}

// Read asks a meter for its data, all the telegrams of it. It starts with a
// reset: a meter that takes the first request for the repetition of the last
// one answers with its old values, for ever.
func (c *Client) Read(ctx context.Context, m Meter) (t *Telegram, err error) {
	err = c.talk(ctx, func(ctx context.Context) error {
		if m.Secondary == "" {
			times := tries
			switch err = c.reset(ctx, byte(m.Primary), 1); {
			case errors.Is(err, ErrNoAnswer):
				times = 1 // it is probably not there: ask, but not for long
			case err != nil && !errors.Is(err, ErrGarbled):
				return err
			}
			t, err = c.data(ctx, byte(m.Primary), "", times)
			return err
		}
		if c.selected {
			if err = c.reset(ctx, addrSecondary, 1); err != nil && !errors.Is(err, ErrNoAnswer) && !errors.Is(err, ErrGarbled) {
				return err
			}
		}
		if err = c.choose(ctx, m.Secondary, 2); err != nil {
			return err
		}
		t, err = c.data(ctx, addrSecondary, m.Secondary, tries)
		return err
	})
	return t, err
}

// data asks for the data of the meter at an address: id, if set, is who it must
// be.
//
//nolint:gocyclo // one check per way an answer is wrong
func (c *Client) data(ctx context.Context, to byte, id string, times int) (*Telegram, error) {
	var all *Telegram
	var last []byte
	for n := range maxTelegrams {
		control := byte(cReqUD2 | fcb)
		if n%2 == 1 {
			control = cReqUD2
		}
		var t *Telegram
		var more bool
		f, err := c.request(ctx, shortFrame(control, to), times, func(f *frame) (err error) {
			switch {
			case f.ack:
				return errNoData
			case f.c&0xCF != 0x08, to != addrSecondary && f.a != to: // of another meter, late
				return ErrGarbled
			}
			if t, more, err = parseAnswer(f.ci, f.data); err != nil {
				return err
			}
			if id != "" && t.Header.ID != "" && t.Header.ID != id {
				return ErrGarbled
			}
			return nil
		})
		if err == nil && n > 0 && bytes.Equal(f.data[min(12, len(f.data)):], last) {
			err = errors.New("the meter repeats the same telegram")
		}
		switch {
		case err != nil && (all == nil || errors.As(err, new(LinkError)) || ctx.Err() != nil):
			return nil, err
		case err != nil:
			all.Rest = err
			return all, nil //nolint:nilerr // what arrived is good, and Rest says the rest
		case all == nil:
			all = t
		default:
			for i := range t.Records {
				t.Records[i].Index += len(all.Records)
			}
			all.Records = append(all.Records, t.Records...)
			all.Header.Status |= t.Header.Status & 0x1C // an error said in any of them is said of all
		}
		if !more {
			break
		}
		last, times = f.data[min(12, len(f.data)):], tries
	}
	return all, nil
}
