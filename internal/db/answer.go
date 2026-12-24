package db

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lib/pq"
)

// A PostgreSQL that refuses is no problem: the caller has its error at once. One
// that says nothing is: its machine without power, the cable out, the disk hung,
// the container frozen. lib/pq has no limit for it. When a context ends it asks
// the server, on a connection of its own, to cancel the statement, and goes on
// reading the first connection: for a quarter of an hour if the machine is off,
// for ever if only PostgreSQL hangs. Whoever waited is still there when the
// database is back: the historian stopped storing, the pages stopped opening.
//
// gate is the dialer that notices. A server that does not take a connection, or
// does not answer a request to cancel, within connectTimeout is gone: every
// connection to it ends, with an error for who is waiting on it. And for a
// moment new ones are refused without trying, so that a hundred callers do not
// wait one after the other for the same silence.
type gate struct {
	mu    sync.Mutex
	conns map[*gatedConn]struct{}
	err   error     // why the server was taken for gone; nil when it answers
	until time.Time // when to try it again

	gone atomic.Bool // err != nil, without the lock
}

const (
	connectTimeout = 5 * time.Second
	askAgain       = 2 * time.Second
)

// Open opens a pool of connections that end when PostgreSQL is gone. What
// limits a statement is its context, or statement_timeout: without either, it
// waits until another one has found out.
func Open(dsn string) (*sql.DB, error) {
	cfg, err := pq.NewConfig(dsn)
	if err != nil {
		return nil, err
	}
	cfg.ConnectTimeout = connectTimeout
	c, err := pq.NewConnectorConfig(cfg)
	if err != nil {
		return nil, err
	}
	c.Dialer(&gate{conns: map[*gatedConn]struct{}{}})
	return sql.OpenDB(c), nil
}

// Dial and DialTimeout make it a pq.Dialer; with DialContext there lib/pq does
// not use them.
func (g *gate) Dial(network, address string) (net.Conn, error) {
	return g.DialContext(context.Background(), network, address)
}

func (g *gate) DialTimeout(network, address string, timeout time.Duration) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return g.DialContext(ctx, network, address)
}

func (g *gate) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	began := time.Now()
	g.mu.Lock()
	if g.err != nil {
		if began.Before(g.until) {
			defer g.mu.Unlock()
			return nil, g.err
		}
		g.until = began.Add(connectTimeout + askAgain) // this one tries, the others do not wait for it
	}
	g.mu.Unlock()
	c, err := (&net.Dialer{}).DialContext(ctx, network, address)
	if err != nil {
		var name *net.DNSError
		var timeout net.Error
		switch {
		case (ctx.Err() != nil || errors.As(err, &timeout) && timeout.Timeout()) && time.Since(began) < connectTimeout*9/10:
			// The caller had less time than that: it proves nothing.
			g.mu.Lock()
			g.until = time.Time{}
			g.mu.Unlock()
		case errors.As(err, &name):
			g.shut(err, false) // so does a name that is not found
		default:
			g.shut(err, true)
		}
		return nil, err
	}
	gc := &gatedConn{Conn: c, g: g}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.conns[gc] = struct{}{}
	return gc, nil
}

// shut refuses new connections for a moment, and if the server is gone ends the
// ones there are.
func (g *gate) shut(err error, gone bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.err, g.until = fmt.Errorf("PostgreSQL does not answer: %w", err), time.Now().Add(askAgain)
	g.gone.Store(true)
	if gone {
		for c := range g.conns {
			c.end()
		}
		clear(g.conns)
	}
}

// answered: the server is there.
func (g *gate) answered() {
	if g.gone.Load() {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.err = nil
		g.gone.Store(false)
	}
}

type gatedConn struct {
	net.Conn
	g       *gate
	ended   atomic.Bool
	started bool // the first message was sent
	cancels bool // and it was a request to cancel
}

// end makes whoever reads or writes the connection, now or later, fail.
func (c *gatedConn) end() {
	c.ended.Store(true)
	_ = c.Conn.SetDeadline(time.Unix(1, 0))
}

func (c *gatedConn) SetDeadline(t time.Time) error {
	err := c.Conn.SetDeadline(t)
	if c.ended.Load() {
		_ = c.Conn.SetDeadline(time.Unix(1, 0))
	}
	return err
}

func (c *gatedConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if n > 0 && !c.ended.Load() {
		c.g.answered()
	}
	return n, c.seen(err)
}

// cancelRequest is what a request to cancel has in the place of the protocol's
// version, after its length.
const cancelRequest = 80877102

func (c *gatedConn) Write(b []byte) (int, error) {
	if !c.started {
		c.started, c.cancels = true, len(b) >= 8 && binary.BigEndian.Uint32(b[4:]) == cancelRequest
	}
	n, err := c.Conn.Write(b)
	return n, c.seen(err)
}

// seen looks at an error of the connection. lib/pq sets a deadline while it
// connects and while it asks to cancel, and at no other time. PostgreSQL sees
// to a cancellation at once whatever it is doing. The first answer of a new
// session may take longer on a disk that is behind: that is no reason to cut
// the others off.
func (c *gatedConn) seen(err error) error {
	if errors.Is(err, os.ErrDeadlineExceeded) && !c.ended.Load() {
		c.g.shut(err, c.cancels)
	}
	return err
}

func (c *gatedConn) Close() error {
	c.g.mu.Lock()
	delete(c.g.conns, c)
	c.g.mu.Unlock()
	return c.Conn.Close()
}
