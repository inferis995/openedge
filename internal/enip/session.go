package enip

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"sync/atomic"
	"time"
)

const (
	cmdRegister   = 0x65
	cmdUnregister = 0x66
	cmdSendRR     = 0x6F // unconnected messages
	cmdSendUnit   = 0x70 // connected messages

	itemNull        = 0x0000
	itemConnection  = 0x00A1
	itemConnected   = 0x00B1
	itemUnconnected = 0x00B2

	headerLen = 24

	// The bytes a message carries: on a large connection, on a standard one
	// and without a connection.
	largeSize       = 4000
	standardSize    = 500
	unconnectedSize = 480

	// A connection nobody uses is closed by the device after connectionRPI
	// times 32. One that has been idle for maxIdle is opened again before it
	// is used: a device forgets it, and the TCP session, without a word.
	connectionRPI = 2 * time.Second
	maxIdle       = 30 * time.Second

	vendorID = 0x4F45
)

// originator tells this program's connections from those of any other.
var (
	originator   = rand.Uint32()
	connectionNo atomic.Uint32
)

// session is a registered session with a device and, when it accepts one, a
// connection to its message router. One request at a time.
type session struct {
	conn    net.Conn
	timeout time.Duration
	route   []byte
	handle  uint32
	context uint64
	used    time.Time

	size     int // the bytes a message carries, request or reply
	out, in  uint32
	serial   uint16
	sequence uint16
}

// open reaches a device: a session, then the largest connection it accepts, or
// none.
func open(ctx context.Context, cfg *GatewayConfig) (*session, error) {
	d := net.Dialer{Timeout: cfg.Timeout}
	conn, err := d.DialContext(ctx, "tcp", cfg.Address())
	if err != nil {
		return nil, fmt.Errorf("%s does not answer: %w", cfg.Address(), err)
	}
	s := &session{conn: conn, timeout: cfg.Timeout, route: cfg.route, size: unconnectedSize}
	if _, err = s.encapsulated(ctx, cmdRegister, []byte{1, 0, 0, 0}); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("%s did not open an EtherNet/IP session: %w", cfg.Address(), err)
	}
	for _, size := range []int{largeSize, standardSize} {
		err = s.connect(ctx, size)
		var refused *StatusError
		if err == nil || !errors.As(err, &refused) {
			break
		}
		if refused.noRoute() {
			err = fmt.Errorf("%s answers, but there is no controller at path %q: check the slot of the CPU (CIP status 0x%02X/0x%04X)",
				cfg.Address(), cfg.Path, refused.Status, refused.Extended)
			break
		}
		err = nil // it takes requests without a connection
	}
	if err != nil {
		s.close(ctx)
		return nil, err
	}
	return s, nil
}

// noRoute says whether the refusal is of the way to the controller.
func (e *StatusError) noRoute() bool {
	if e.Status != statusConnection {
		return false
	}
	switch e.Extended {
	case 0x0204, 0x0311, 0x0312, 0x0315, 0x0318:
		return true
	}
	return false
}

// connect opens a connection for messages of a size (Forward Open).
func (s *session) connect(ctx context.Context, size int) error {
	le := binary.LittleEndian
	service, serial, in := byte(svcForwardOpen), uint16(connectionNo.Add(1)), rand.Uint32()
	params := func(b []byte) []byte { // point to point, variable size
		if size > 511 {
			return le.AppendUint32(b, 0x4200<<16|uint32(size))
		}
		return le.AppendUint16(b, 0x4200|uint16(size))
	}
	if size > 511 {
		service = svcLargeForwardOpen
	}
	rpi := uint32(connectionRPI / time.Microsecond)
	b := []byte{0x0A, 0x0E}
	b = le.AppendUint32(b, 0)
	b = le.AppendUint32(b, in)
	b = s.connectionID(b, serial)
	b = append(b, 3, 0, 0, 0) // given up after 32 intervals
	b = params(le.AppendUint32(b, rpi))
	b = params(le.AppendUint32(b, rpi))
	b = append(b, 0xA3, byte(len(s.route)/2+2)) // class 3: requests and replies
	b = append(append(b, s.route...), instancePath(classMessageRouter, 1)...)
	r, err := s.unconnected(ctx, &request{service: service, path: instancePath(classConnectionManager, 1), data: b})
	if err == nil {
		err = r.err()
	}
	if err != nil {
		return err
	}
	if len(r.data) < 8 {
		return fmt.Errorf("%w: it does not name the connection", errProtocol)
	}
	s.out, s.in, s.serial, s.size = le.Uint32(r.data), in, serial, size
	return nil
}

func (s *session) connectionID(b []byte, serial uint16) []byte {
	le := binary.LittleEndian
	return le.AppendUint32(le.AppendUint16(le.AppendUint16(b, serial), vendorID), originator)
}

// close gives the connection and the session back: a controller has a limited
// number of them.
func (s *session) close(ctx context.Context) {
	if s.out != 0 {
		b := s.connectionID([]byte{0x0A, 0x0E}, s.serial)
		b = append(b, byte(len(s.route)/2+2), 0)
		b = append(append(b, s.route...), instancePath(classMessageRouter, 1)...)
		_, _ = s.unconnected(ctx, &request{service: svcForwardClose, path: instancePath(classConnectionManager, 1), data: b})
	}
	_ = s.conn.SetDeadline(time.Now().Add(s.timeout))
	_, _ = s.conn.Write(s.header(cmdUnregister, 0))
	_ = s.conn.Close()
}

// send sends a request and waits for its reply.
func (s *session) send(ctx context.Context, q *request) (reply, error) {
	var r reply
	var err error
	switch {
	case s.out != 0:
		r, err = s.connected(ctx, q)
	case s.route != nil:
		r, err = s.routed(ctx, q)
	default:
		r, err = s.unconnected(ctx, q)
	}
	if err == nil && r.service != q.service {
		err = fmt.Errorf("%w: it answers service 0x%02X, not 0x%02X", errProtocol, r.service, q.service)
	}
	return r, err
}

func (s *session) connected(ctx context.Context, q *request) (reply, error) {
	le := binary.LittleEndian
	s.sequence++
	b := []byte{0, 0, 0, 0, 0, 0, 2, 0, itemConnection, 0, 4, 0}
	b = le.AppendUint32(b, s.out)
	b = append(b, itemConnected, 0)
	b = le.AppendUint16(b, uint16(2+q.size()))
	b = le.AppendUint16(b, s.sequence)
	b, err := s.encapsulated(ctx, cmdSendUnit, append(b, q.bytes()...))
	if err != nil {
		return reply{}, err
	}
	address, data, err := items(b, itemConnection, itemConnected)
	if err != nil {
		return reply{}, err
	}
	// A reply to an earlier request would be read as the reply to this one:
	// other tags' values, with good quality. The connection it names should be
	// the one from the device to here; there are devices that send back the
	// other.
	if id := le.Uint32(append(address, 0, 0, 0, 0)); (id != s.in && id != s.out) || len(data) < 2 || le.Uint16(data) != s.sequence {
		return reply{}, fmt.Errorf("%w: it answers another request", errProtocol)
	}
	return parseReply(data[2:])
}

// routed sends a request through the devices on the way to the controller.
func (s *session) routed(ctx context.Context, q *request) (reply, error) {
	b := binary.LittleEndian.AppendUint16([]byte{0x0A, 0x0E}, uint16(q.size()))
	b = append(b, q.bytes()...)
	if len(b)%2 == 1 {
		b = append(b, 0)
	}
	b = append(b, byte(len(s.route)/2), 0)
	r, err := s.unconnected(ctx, &request{service: svcUnconnectedSend, path: instancePath(classConnectionManager, 1), data: append(b, s.route...)})
	if err == nil && r.service == svcUnconnectedSend && r.status == statusConnection {
		return r, fmt.Errorf("the controller does not answer on the path: %w", r.err())
	}
	return r, err
}

func (s *session) unconnected(ctx context.Context, q *request) (reply, error) {
	b := []byte{0, 0, 0, 0, 0, 0, 2, 0, itemNull, 0, 0, 0, itemUnconnected, 0}
	b = binary.LittleEndian.AppendUint16(b, uint16(q.size()))
	b, err := s.encapsulated(ctx, cmdSendRR, append(b, q.bytes()...))
	if err != nil {
		return reply{}, err
	}
	_, data, err := items(b, itemNull, itemUnconnected)
	if err != nil {
		return reply{}, err
	}
	return parseReply(data)
}

// items is the address and the data of a message.
func items(b []byte, address, data uint16) (a, d []byte, err error) {
	le := binary.LittleEndian
	if len(b) >= 10 && le.Uint16(b[6:]) >= 2 && le.Uint16(b[8:]) == address {
		if b = b[10:]; len(b) >= 2 && len(b) >= 6+int(le.Uint16(b)) {
			a, b = b[2:2+le.Uint16(b)], b[2+le.Uint16(b):]
			if le.Uint16(b) == data && len(b) >= 4+int(le.Uint16(b[2:])) {
				return a, b[4 : 4+le.Uint16(b[2:])], nil
			}
		}
	}
	return nil, nil, fmt.Errorf("%w: a message of %d bytes", errProtocol, len(b))
}

func (s *session) header(command uint16, length int) []byte {
	le := binary.LittleEndian
	b := le.AppendUint16(make([]byte, 0, headerLen), command)
	b = le.AppendUint16(b, uint16(length))
	b = le.AppendUint32(b, s.handle)
	b = le.AppendUint32(b, 0)
	b = le.AppendUint64(b, s.context)
	return le.AppendUint32(b, 0)
}

// encapsulated sends a command and reads its answer. The context ends the
// wait: nothing blocks longer than the timeout, or than the driver runs.
func (s *session) encapsulated(ctx context.Context, command uint16, data []byte) ([]byte, error) {
	le := binary.LittleEndian
	if len(data) > math.MaxUint16 {
		return nil, fmt.Errorf("a message of %d bytes: at most %d", len(data), math.MaxUint16)
	}
	_ = s.conn.SetDeadline(time.Now().Add(s.timeout))
	stop := context.AfterFunc(ctx, func() { _ = s.conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	s.context++
	if _, err := s.conn.Write(append(s.header(command, len(data)), data...)); err != nil {
		return nil, err
	}
	head := make([]byte, headerLen)
	if _, err := io.ReadFull(s.conn, head); err != nil {
		return nil, err
	}
	if got := le.Uint16(head); got != command {
		return nil, fmt.Errorf("%w: it answers command 0x%04X, not 0x%04X", errProtocol, got, command)
	}
	b := make([]byte, le.Uint16(head[2:]))
	if _, err := io.ReadFull(s.conn, b); err != nil {
		return nil, err
	}
	if status := le.Uint32(head[8:]); status != 0 {
		return nil, fmt.Errorf("the device refused the message (encapsulation status 0x%04X)", status)
	}
	// A connected message has its own sequence number, and devices do not all
	// send the context back with it.
	if command != cmdSendUnit && le.Uint64(head[12:]) != s.context {
		return nil, fmt.Errorf("%w: it answers another request", errProtocol)
	}
	if command == cmdRegister {
		s.handle = le.Uint32(head[4:])
	}
	s.used = time.Now()
	return b, nil
}
