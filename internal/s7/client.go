package s7

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	tpktVersion      = 0x03
	cotpConnRequest  = 0xE0
	cotpConnConfirm  = 0xD0
	cotpDataTransfer = 0xF0

	s7Protocol    = 0x32
	s7PDUJob      = 0x01
	s7PDUAckData  = 0x03
	s7PDUUserData = 0x07

	funcSetup = 0xF0
	funcRead  = 0x04
	funcWrite = 0x05

	// Sizes a request asks in.
	sizeBit     = 0x01
	sizeByte    = 0x02
	sizeCounter = 0x1C
	sizeTimer   = 0x1D
	// Sizes the data of an answer comes in: the first three count bits, the
	// others bytes.
	dataBit   = 0x03
	dataByte  = 0x04
	dataInt   = 0x05
	dataOctet = 0x09

	headerLen = 17 // TPKT, COTP, S7 header of a job
	ackLen    = 19 // the same of an answer: two bytes of error more

	// maxPDU is what the client asks for; the controller answers with what it
	// can do (240 on an S7-300 or 1200, 480, 960 on a 1500).
	maxPDU = 960
	minPDU = 112
	// maxItems is how many variables one request may name.
	maxItems = 20
)

// Config is how to reach a controller.
type Config struct {
	Host string
	Port int
	Rack int
	Slot int
	// Connection is the kind of connection asked for: 1 programming device, 2
	// operator panel, 3 other. A controller keeps places for each kind, and
	// refuses one more programming device while a panel would be welcome.
	Connection int
	// LocalTSAP and RemoteTSAP, when RemoteTSAP is not 0, replace what rack,
	// slot and connection say: an S7-200, a LOGO!, a CP with its own.
	LocalTSAP, RemoteTSAP uint16
	Timeout               time.Duration
}

// ParseConfig reads a gateway's connection_config.
func ParseConfig(m map[string]interface{}) (Config, error) {
	c := Config{Port: 102, Slot: 1, Connection: 1, Timeout: 5 * time.Second}
	c.Host, _ = m["host"].(string)
	if c.Host = strings.TrimSpace(c.Host); c.Host == "" {
		return c, fmt.Errorf("the controller's address is missing (host)")
	}
	for _, f := range []struct {
		key    string
		to     *int
		lo, hi int
	}{{"port", &c.Port, 1, 65535}, {"rack", &c.Rack, 0, 7}, {"slot", &c.Slot, 0, 31}} {
		v, ok := m[f.key]
		if !ok || v == nil || v == "" {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(fmt.Sprint(v)))
		if err != nil || n < f.lo || n > f.hi {
			return c, fmt.Errorf("%s must be a number from %d to %d, not %v", f.key, f.lo, f.hi, v)
		}
		*f.to = n
	}
	if v := m["timeout_ms"]; v != nil && v != "" {
		n, err := strconv.Atoi(strings.TrimSpace(fmt.Sprint(v)))
		if err != nil || n < 100 || n > 60000 {
			return c, fmt.Errorf("timeout_ms must be a number from 100 to 60000, not %v", v)
		}
		c.Timeout = time.Duration(n) * time.Millisecond
	}
	switch v, _ := m["connection_type"].(string); strings.ToLower(v) {
	case "", "pg":
	case "op":
		c.Connection = 2
	case "basic", "s7":
		c.Connection = 3
	default:
		return c, fmt.Errorf("connection_type must be pg, op or basic, not %q", v)
	}
	for _, f := range []struct {
		key string
		to  *uint16
	}{{"local_tsap", &c.LocalTSAP}, {"remote_tsap", &c.RemoteTSAP}} {
		v, _ := m[f.key].(string)
		if v = strings.ReplaceAll(strings.TrimSpace(v), ".", ""); v == "" {
			continue
		}
		n, err := strconv.ParseUint(v, 16, 16)
		if err != nil {
			return c, fmt.Errorf("%s must be hexadecimal, as 02.00 or 0200, not %q", f.key, v)
		}
		*f.to = uint16(n)
	}
	return c, nil
}

func (c *Config) tsaps() (local, remote uint16) {
	if c.RemoteTSAP != 0 {
		return c.LocalTSAP, c.RemoteTSAP
	}
	return 0x0100, uint16(c.Connection)<<8 | uint16(c.Rack<<5|c.Slot)
}

// Addr is the controller's network address.
func (c *Config) Addr() string { return net.JoinHostPort(c.Host, strconv.Itoa(c.Port)) }

// errProtocol marks an answer that is not S7: what follows on the connection
// cannot be trusted either, so the connection is closed.
var errProtocol = errors.New("the controller's answer is not valid S7")

// Client is one connection to a controller. One request at a time.
type Client struct {
	cfg  Config
	mu   sync.Mutex
	conn net.Conn
	pdu  int
	seq  uint16
}

// NewClient prepares a client; Connect opens the connection.
func NewClient(cfg Config) *Client {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 5 * time.Second
	}
	if cfg.Connection == 0 {
		cfg.Connection = 1
	}
	return &Client{cfg: cfg, pdu: 240}
}

// Connected reports whether the connection is open.
func (c *Client) Connected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn != nil
}

// PDU is the size of a message the controller agreed to.
func (c *Client) PDU() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pdu
}

// Close ends the connection.
func (c *Client) Close() {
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

// Connect opens the connection, if it is not open.
func (c *Client) Connect(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		return nil
	}
	d := net.Dialer{Timeout: c.cfg.Timeout}
	conn, err := d.DialContext(ctx, "tcp", c.cfg.Addr())
	if err != nil {
		return fmt.Errorf("%s does not answer: %w", c.cfg.Addr(), err)
	}
	c.conn = conn
	if err := c.open(); err != nil {
		c.drop()
		return err
	}
	return nil
}

func (c *Client) open() error {
	local, remote := c.cfg.tsaps()
	_ = c.conn.SetDeadline(time.Now().Add(c.cfg.Timeout))
	defer func() {
		if c.conn != nil {
			_ = c.conn.SetDeadline(time.Time{})
		}
	}()
	if _, err := c.conn.Write([]byte{tpktVersion, 0, 0, 22,
		17, cotpConnRequest, 0, 0, 0, 1, 0,
		0xC0, 1, 0x0A,
		0xC1, 2, byte(local >> 8), byte(local),
		0xC2, 2, byte(remote >> 8), byte(remote)}); err != nil {
		return err
	}
	resp, err := c.frame()
	if err != nil {
		return fmt.Errorf("%s refused the connection for rack %d, slot %d: %w", c.cfg.Addr(), c.cfg.Rack, c.cfg.Slot, err)
	}
	if resp[5] != cotpConnConfirm {
		return fmt.Errorf("%s refused the connection for rack %d, slot %d (0x%02X)", c.cfg.Addr(), c.cfg.Rack, c.cfg.Slot, resp[5])
	}
	params, _, err := c.exchange([]byte{funcSetup, 0, 0, 1, 0, 1, maxPDU >> 8, maxPDU & 0xFF}, nil)
	if err != nil {
		return fmt.Errorf("agreeing on the message size: %w", err)
	}
	if len(params) < 8 {
		return fmt.Errorf("agreeing on the message size: %w", errProtocol)
	}
	c.pdu = int(binary.BigEndian.Uint16(params[6:]))
	if c.pdu < minPDU || c.pdu > maxPDU {
		return fmt.Errorf("the controller offers messages of %d bytes: %w", c.pdu, errProtocol)
	}
	return nil
}

// exchange sends a job and returns the parameters and the data of its answer.
// The caller holds the lock and has set the deadline.
func (c *Client) exchange(params, data []byte) (rp, rd []byte, err error) {
	c.seq++
	req := make([]byte, headerLen, headerLen+len(params)+len(data))
	req[0], req[4], req[5], req[6], req[7], req[8] = tpktVersion, 2, cotpDataTransfer, 0x80, s7Protocol, s7PDUJob
	binary.BigEndian.PutUint16(req[2:], uint16(headerLen+len(params)+len(data)))
	binary.BigEndian.PutUint16(req[11:], c.seq)
	binary.BigEndian.PutUint16(req[13:], uint16(len(params)))
	binary.BigEndian.PutUint16(req[15:], uint16(len(data)))
	req = append(append(req, params...), data...)
	if _, err = c.conn.Write(req); err != nil {
		return nil, nil, err
	}
	resp, err := c.frame()
	if err != nil {
		return nil, nil, err
	}
	if len(resp) < ackLen || resp[7] != s7Protocol || resp[8] != s7PDUAckData {
		return nil, nil, fmt.Errorf("%w (%d bytes)", errProtocol, len(resp))
	}
	// An answer to an earlier request that had been given up on would be read
	// as the answer to this one: other tags' values, with good quality.
	if got := binary.BigEndian.Uint16(resp[11:]); got != c.seq {
		return nil, nil, fmt.Errorf("%w: it answers request %d, not %d", errProtocol, got, c.seq)
	}
	if class, code := resp[17], resp[18]; class != 0 || code != 0 {
		return nil, nil, PLCError{Class: class, Code: code}
	}
	pl, dl := int(binary.BigEndian.Uint16(resp[13:])), int(binary.BigEndian.Uint16(resp[15:]))
	if ackLen+pl+dl > len(resp) {
		return nil, nil, fmt.Errorf("%w: it is cut short", errProtocol)
	}
	return resp[ackLen : ackLen+pl], resp[ackLen+pl : ackLen+pl+dl], nil
}

// frame reads one TPKT frame, however many segments it comes in.
func (c *Client) frame() ([]byte, error) {
	head := make([]byte, 4)
	if _, err := io.ReadFull(c.conn, head); err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint16(head[2:]))
	if head[0] != tpktVersion || n < 7 || n > 8192 {
		return nil, fmt.Errorf("%w: it starts with % X", errProtocol, head)
	}
	f := make([]byte, n)
	copy(f, head)
	if _, err := io.ReadFull(c.conn, f[4:]); err != nil {
		return nil, err
	}
	return f, nil
}

// locked runs one exchange or more on the open connection. Any error but one
// the controller itself answered with leaves the connection in an unknown
// state, so it is closed.
func (c *Client) locked(fn func() error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		return ErrNotConnected
	}
	_ = c.conn.SetDeadline(time.Now().Add(c.cfg.Timeout))
	err := fn()
	var plc PLCError
	var item ItemError
	if err != nil && !errors.As(err, &plc) && !errors.As(err, &item) {
		c.drop()
		return LostError{err}
	}
	_ = c.conn.SetDeadline(time.Time{})
	return err
}

// ErrNotConnected is a request made without a connection.
var ErrNotConnected = errors.New("the controller is not connected")

// LostError is a request that failed because the connection did.
type LostError struct{ Err error }

func (e LostError) Error() string {
	return "the connection to the controller was lost: " + e.Err.Error()
}
func (e LostError) Unwrap() error { return e.Err }

// PLCError is a whole request the controller refused.
type PLCError struct{ Class, Code byte }

func (e PLCError) Error() string {
	switch {
	case e.Class == 0x81 && e.Code == 0x04, e.Class == 0xD4, e.Class == 0xD6:
		return fmt.Sprintf("the controller refuses the access: allow PUT/GET communication from remote partners in its protection settings (error 0x%02X%02X)", e.Class, e.Code)
	case e.Class == 0x85:
		return fmt.Sprintf("the request is larger than the controller accepts (error 0x%02X%02X)", e.Class, e.Code)
	}
	return fmt.Sprintf("the controller refused the request (error 0x%02X%02X)", e.Class, e.Code)
}

// ItemError is one variable the controller refused.
type ItemError struct{ Code byte }

func (e ItemError) Error() string {
	switch e.Code {
	case 0x01:
		return "the controller reports a hardware fault at this address"
	case 0x03:
		return "the controller does not allow the access to this address"
	case 0x05:
		return "the address does not exist: the data block is shorter, or the memory ends before it"
	case 0x06:
		return "the controller does not know this type of data"
	case 0x07:
		return "the size does not match the variable"
	case 0x0A:
		return "the data block does not exist in the controller, or it has optimized access (switch it off in its properties)"
	}
	return fmt.Sprintf("the controller refused the address (0x%02X)", e.Code)
}

// Ping asks for nothing but an answer: the state of a connection on which
// nothing is read.
func (c *Client) Ping() error {
	probe := part{&span{area: areaMerkers}, 0, 1}
	err := c.locked(func() error { return c.readParts([]part{probe}) })
	var plc PLCError
	if errors.As(err, &plc) {
		return nil // it refuses, so it is there
	}
	return err
}
