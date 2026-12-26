package enip

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Client is a controller. It connects when it is asked for something. Requests
// go one at a time, and those of a write in between those of a reading.
type Client struct {
	cfg GatewayConfig

	line sync.Mutex // held for one request
	s    *session

	mu    sync.Mutex
	known memory
}

// memory is what the controller said of its tags. It is forgotten with the
// connection: a new program closes it.
type memory struct {
	shapes map[string]shape
	// packed says of an array whether it is one of the bits of 32-bit words,
	// as a Logix keeps BOOL arrays.
	packed map[string]bool
	// room is the characters a type of string holds, by its handle, 0 when
	// only that it is a string is known.
	room map[uint16]int
	// alone: the device takes no Multiple Service Packets.
	alone bool
}

// shape is what a tag is.
type shape struct {
	typ    Type
	handle uint16 // of a structure
	size   int    // of its data
}

// NewClient prepares a client.
func NewClient(cfg *GatewayConfig) *Client {
	c := &Client{cfg: *cfg}
	c.forget()
	return c
}

func (c *Client) forget() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.known = memory{shapes: map[string]shape{}, packed: map[string]bool{}, room: map[uint16]int{}}
}

func (c *Client) knows(f func(k *memory)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f(&c.known)
}

// Close ends the connection.
func (c *Client) Close() {
	c.line.Lock()
	defer c.line.Unlock()
	if c.s != nil {
		c.s.close(context.Background())
		c.s = nil
	}
}

// size is the bytes a message carries, once connected.
func (c *Client) size(ctx context.Context) (int, error) {
	c.line.Lock()
	defer c.line.Unlock()
	if err := c.connect(ctx); err != nil {
		return 0, err
	}
	return c.s.size, nil
}

func (c *Client) connect(ctx context.Context) error {
	if c.s != nil && time.Since(c.s.used) > maxIdle {
		c.s.close(ctx)
		c.s = nil
	}
	if c.s != nil {
		return nil
	}
	c.forget()
	s, err := open(ctx, &c.cfg)
	if err != nil {
		return connectionError{err}
	}
	c.s = s
	return nil
}

// send sends a request. What the device refuses is in the reply; an error is
// of the connection, whose state is then unknown: it is closed.
func (c *Client) send(ctx context.Context, q *request) (reply, error) {
	c.line.Lock()
	defer c.line.Unlock()
	if err := c.connect(ctx); err != nil {
		return reply{}, err
	}
	r, err := c.s.send(ctx, q)
	if err != nil {
		_ = c.s.conn.Close()
		c.s = nil
		return reply{}, connectionError{fmt.Errorf("the connection to the controller was lost: %w", err)}
	}
	return r, nil
}

// drop closes the connection after an answer that makes no sense.
func (c *Client) drop(err error) error {
	c.line.Lock()
	defer c.line.Unlock()
	if c.s != nil {
		_ = c.s.conn.Close()
		c.s = nil
	}
	return connectionError{err}
}

// connectionError is of the connection, not of what was asked.
type connectionError struct{ error }

func (e connectionError) Unwrap() error { return e.error }

// Lost says whether an error is of the connection: the device does not answer,
// or not as it should.
func Lost(err error) bool {
	var e connectionError
	return errors.As(err, &e)
}

// Identity is what a device says it is (Identity object, class 1).
type Identity struct {
	Vendor      uint16
	VendorName  string
	ProductName string
	Revision    string
	Serial      string
}

// ReadIdentity asks the device what it is. It is also how to know that it is
// there.
func (c *Client) ReadIdentity(ctx context.Context) (Identity, error) {
	r, err := c.send(ctx, &request{service: svcGetAttributesAll, path: instancePath(classIdentity, 1)})
	if err != nil {
		return Identity{}, err
	}
	if err := r.err(); err != nil {
		return Identity{}, err
	}
	if len(r.data) < 15 {
		return Identity{}, fmt.Errorf("the device's identity is %d bytes long", len(r.data))
	}
	le := binary.LittleEndian
	id := Identity{Vendor: le.Uint16(r.data), Revision: fmt.Sprintf("%d.%03d", r.data[6], r.data[7]), Serial: fmt.Sprintf("%08X", le.Uint32(r.data[10:]))}
	if id.VendorName = vendors[id.Vendor]; id.VendorName == "" {
		id.VendorName = fmt.Sprintf("vendor %d", id.Vendor)
	}
	if name, err := decode(TypeShortString, r.data[14:]); err == nil {
		id.ProductName = strings.TrimSpace(name.(string))
	}
	return id, nil
}

// vendors are those one meets most.
var vendors = map[uint16]string{
	1:   "Rockwell Automation/Allen-Bradley",
	5:   "Rockwell Automation/Reliance Electric",
	40:  "WAGO",
	44:  "Schneider Electric",
	47:  "OMRON",
	90:  "HMS Industrial Networks",
	283: "Hilscher",
	674: "Phoenix Contact",
	808: "Siemens",
}
