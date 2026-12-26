package enip

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// The services of CIP and of the Logix controllers (1756-PM020).
const (
	svcGetAttributesAll    = 0x01
	svcGetAttributeList    = 0x03
	svcMultipleService     = 0x0A
	svcGetAttributeSingle  = 0x0E
	svcSetAttributeSingle  = 0x10
	svcReadTag             = 0x4C
	svcReadTemplate        = 0x4C
	svcWriteTag            = 0x4D
	svcReadModifyWrite     = 0x4E
	svcForwardClose        = 0x4E
	svcReadTagFragmented   = 0x52
	svcUnconnectedSend     = 0x52
	svcWriteTagFragmented  = 0x53
	svcForwardOpen         = 0x54
	svcInstanceAttributes  = 0x55
	svcLargeForwardOpen    = 0x5B
	classIdentity          = 0x01
	classMessageRouter     = 0x02
	classConnectionManager = 0x06
	classSymbol            = 0x6B
	classTemplate          = 0x6C
)

// The general statuses the client acts upon.
const (
	statusConnection   = 0x01
	statusPartial      = 0x06 // more data than an answer holds
	statusNoService    = 0x08
	statusReplyTooLong = 0x11
	statusEmbedded     = 0x1E // one of the services of a packet failed
)

var statusText = map[byte]string{
	0x02: "it has no resources left for the request",
	0x03: "it refuses the value",
	0x04: "it has no such tag or member",
	0x05: "it has no such tag, element or object",
	0x08: "it does not have this service",
	0x09: "it refuses the value of the attribute",
	0x0C: "it is in a state that does not allow it",
	0x0E: "the attribute can only be read",
	0x0F: "it does not allow the access",
	0x10: "it is in a state that does not allow it",
	0x13: "the value is shorter than what it expects",
	0x14: "the object does not have this attribute",
	0x15: "the value is longer than what it expects",
	0x16: "it does not have this object",
	0x26: "it does not accept the address",
}

// StatusError is a request the device refused.
type StatusError struct {
	Status   byte
	Extended uint16 // 0 when it gave none
}

func (e *StatusError) Error() string {
	code := fmt.Sprintf("0x%02X", e.Status)
	if e.Extended != 0 {
		code += fmt.Sprintf("/0x%04X", e.Extended)
	}
	text := statusText[e.Status]
	switch {
	case e.Status == 0xFF && (e.Extended == 0x2104 || e.Extended == 0x2105):
		text = "the element is beyond the end of the array"
	case e.Status == 0xFF && e.Extended == 0x2107:
		text = "its tag is of another type"
	case text == "":
		text = "it refused the request"
	}
	return fmt.Sprintf("the controller answers that %s (CIP status %s)", text, code)
}

// passes says whether the device may accept the same request later: what is
// wrong is its state, not the address.
func (e *StatusError) passes() bool {
	switch e.Status {
	case 0x02, 0x0C, 0x10, 0x19, 0x1F:
		return true
	}
	return false
}

// mismatch is an address that gives something else than its tag wants.
type mismatch string

func (e mismatch) Error() string { return string(e) }

func mismatchf(format string, args ...interface{}) error {
	return mismatch(fmt.Sprintf(format, args...))
}

// Permanent says whether a tag's error lasts until its address, its type or
// the controller's program is changed.
func Permanent(err error) bool {
	var s *StatusError
	var m mismatch
	return errors.As(err, &m) || (errors.As(err, &s) && !s.passes())
}

// request is one service asked for: service, path, data.
type request struct {
	service byte
	path    []byte
	data    []byte
}

func (q *request) bytes() []byte {
	b := make([]byte, 0, q.size())
	b = append(b, q.service, byte(len(q.path)/2))
	b = append(b, q.path...)
	return append(b, q.data...)
}

func (q *request) size() int { return 2 + len(q.path) + len(q.data) }

// reply is what the device answered to a request.
type reply struct {
	service  byte
	status   byte
	extended uint16
	data     []byte
}

// err is the reply's status as an error, nil when there is data, all or part.
func (r *reply) err() error {
	if r.status == 0 || r.status == statusPartial {
		return nil
	}
	return &StatusError{Status: r.status, Extended: r.extended}
}

// errProtocol marks an answer that is not EtherNet/IP: what follows on the
// connection cannot be trusted either, so it is closed.
var errProtocol = errors.New("the device's answer is not valid EtherNet/IP")

func parseReply(b []byte) (reply, error) {
	if len(b) < 4 || b[0]&0x80 == 0 || len(b) < 4+2*int(b[3]) {
		return reply{}, fmt.Errorf("%w: a reply of %d bytes", errProtocol, len(b))
	}
	r := reply{service: b[0] &^ 0x80, status: b[2], data: b[4+2*int(b[3]):]}
	if b[3] > 0 {
		r.extended = binary.LittleEndian.Uint16(b[4:])
	}
	return r, nil
}

// pack puts several requests into one Multiple Service Packet.
func pack(reqs []request) request {
	le := binary.LittleEndian
	head := le.AppendUint16(nil, uint16(len(reqs)))
	var body []byte
	for i := range reqs {
		head = le.AppendUint16(head, uint16(2+2*len(reqs)+len(body)))
		body = append(body, reqs[i].bytes()...)
	}
	return request{service: svcMultipleService, path: instancePath(classMessageRouter, 1), data: append(head, body...)}
}

// unpack is the replies inside the reply to a Multiple Service Packet.
func unpack(b []byte, want int) ([]reply, error) {
	bad := fmt.Errorf("%w: the reply to %d requests together", errProtocol, want)
	if len(b) < 2+2*want || int(binary.LittleEndian.Uint16(b)) != want {
		return nil, bad
	}
	at := func(i int) int {
		if i == want {
			return len(b)
		}
		return int(binary.LittleEndian.Uint16(b[2+2*i:]))
	}
	out := make([]reply, want)
	for i := range out {
		from, to := at(i), at(i+1)
		if from > to || to > len(b) {
			return nil, bad
		}
		var err error
		if out[i], err = parseReply(b[from:to]); err != nil {
			return nil, err
		}
	}
	return out, nil
}
