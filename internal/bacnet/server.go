package bacnet

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// The server half: OpenEdge as a BACnet/IP device that a building management
// system (another supervisor, a BMS front end, a gateway to a cloud) can
// discover and read, and, where an administrator allowed it, command. It is
// a B-ASC-ish device: Who-Is / I-Am, ReadProperty, ReadPropertyMultiple,
// WriteProperty on present-value with a priority array, SubscribeCOV with
// confirmed and unconfirmed notifications. No segmentation (a client reads
// the object list element by element, as the standard expects), no BBMD, no
// intrinsic reporting. docs/modules/PROTOCOL_SERVERS.md has the limits.
//
// What the objects hold comes from a ServerBackend: the platform's live
// values for reading, the platform's write path (interlocks, scaling, audit)
// for commanding. The server never talks to a device itself.

// Property identifiers the server serves that the client does not use.
const (
	propAll                    = 8
	propOptional               = 80
	propRequired               = 105
	propAPDUTimeout            = 11
	propCOVIncrement           = 22
	propDeviceAddressBinding   = 30
	propNumberOfAPDURetries    = 73
	propPolarity               = 84
	propProtocolObjectTypes    = 96
	propProtocolServices       = 97
	propProtocolVersion        = 98
	propSystemStatus           = 112
	propProtocolRevision       = 139
	propDatabaseRevision       = 155
	propPropertyList           = 371
	propMaxAPDULengthAccepted  = PropMaxAPDULength
	propSegmentationSupported  = PropSegmentation
	serverMaxAPDU              = 1476
	segmentationNone           = 3
	serverProtocolRevision     = 14
	errorClassResources        = 3
	codeWriteAccessDenied      = 40
	codeInvalidArrayIndex      = 42
	codeValueOutOfRange        = 37
	codeInvalidDataType        = 9
	codeServiceRequestDenied   = 29
	codeOther                  = 0
	codeTimeout                = 30
	errorClassCommunication    = 7
	codeCOVSubscriptionFailed  = 43
	codeOptionalNotSupported   = 45
	rejectUnrecognizedService  = 9
	rejectMissingParameter     = 5
	rejectInvalidTag           = 4
	abortSegmentationNotSupp   = 4
	abortOutOfResources        = 9
	reliabilityNoFault         = 0
	reliabilityCommFailure     = 12
	defaultCommandPriority     = 16
	maxCOVLifetime             = 24 * time.Hour
	defaultCOVCheckInterval    = 500 * time.Millisecond
	defaultMaxCOVSubscriptions = 1000
)

// ServerObject is one point the device exposes.
type ServerObject struct {
	ID          ObjectID
	Name        string
	Description string
	// Units is the BACnet engineering unit of an analog object (95, no-units,
	// when unset).
	Units uint32
	// Writable: present-value may be written (and the object has a priority
	// array). Only for outputs and values; the server refuses it on inputs.
	Writable bool
	// COVIncrement is the change of an analog value that is notified to COV
	// subscribers; 0 notifies any change.
	COVIncrement float32
	// States are a multi-state object's state texts (state 1 first), or a
	// binary object's inactive and active texts.
	States []string
}

// ServerBackend is where the device's values come from and its commands go.
type ServerBackend interface {
	// PresentValue is the object's live value: a number (binary: 0 or 1,
	// multi-state: the state from 1). reliable is false when the platform
	// has no good value (the device behind the tag is down). ok is false
	// when there is no value at all yet.
	PresentValue(id ObjectID) (v float64, reliable, ok bool)
	// Command writes the value to the platform; from names the BACnet
	// client, for the audit trail. An error refuses the write: the client is
	// told write-access-denied. An error that is a
	// context.DeadlineExceeded says that nobody knows whether the plant's
	// device took the value: the client is told that the time ran out.
	Command(ctx context.Context, id ObjectID, v float64, from string) error
}

// ServerConfig is the device.
type ServerConfig struct {
	// LocalAddr is the UDP address to bind, ":47808" by default.
	LocalAddr      string
	DeviceInstance uint32
	DeviceName     string
	Description    string
	Location       string
	ModelName      string
	VendorName     string
	VendorID       uint32
	Firmware       string
	Objects        []ServerObject
	Backend        ServerBackend
	// AllowWrites: WriteProperty is honored (on writable objects). Off, every
	// write is refused with write-access-denied.
	AllowWrites bool
	// RequestsPerSecond limits the confirmed requests of each client (by IP
	// address); 0 means 50 per second, with bursts of twice as many.
	RequestsPerSecond float64
	// MaxCOVSubscriptions bounds the subscriptions held at once (1000).
	MaxCOVSubscriptions int
	// COVCheckInterval is how often values are compared for change of value
	// notifications (500 ms).
	COVCheckInterval time.Duration
	Logf             func(format string, args ...interface{})
}

// Server is a BACnet/IP device on one UDP socket.
type Server struct {
	cfg    ServerConfig
	conn   *net.UDPConn
	device ObjectID

	mu       sync.Mutex
	objects  map[ObjectID]*serverObject
	order    []ObjectID // the object list, the device first
	subs     map[covKey]*covSub
	limiters map[string]*rate.Limiter
	invokeID byte
	stats    ServerStats
	clients  map[string]*ClientStat
	recent   []RequestLog

	closed chan struct{}
	wg     sync.WaitGroup
}

type serverObject struct {
	ServerObject
	priority   [MaxPriority]*float64
	commanding sync.Mutex // one command at a time
}

type covKey struct {
	addr      string
	processID uint32
	obj       ObjectID
}

type covSub struct {
	dst       Address
	processID uint32
	obj       ObjectID
	confirmed bool
	expires   time.Time // zero: indefinite
	sent      bool
	lastValue float64
	lastFault bool
}

// ServerStats is what the device has done since it started.
type ServerStats struct {
	Started       time.Time `json:"started"`
	Requests      uint64    `json:"requests"`
	Errors        uint64    `json:"errors"`
	Writes        uint64    `json:"writes"`
	WritesRefused uint64    `json:"writes_refused"`
	// WritesUnconfirmed were sent, and the plant's device did not answer.
	WritesUnconfirmed uint64       `json:"writes_unconfirmed"`
	RateLimited       uint64       `json:"rate_limited"`
	COVSubscriptions  int          `json:"cov_subscriptions"`
	Notifications     uint64       `json:"notifications"`
	Clients           []ClientStat `json:"clients"`
	Recent            []RequestLog `json:"recent"`
}

// ClientStat is one BACnet client the device has heard from.
type ClientStat struct {
	Address  string    `json:"address"`
	LastSeen time.Time `json:"last_seen"`
	Requests uint64    `json:"requests"`
}

// RequestLog is one request served.
type RequestLog struct {
	At      time.Time `json:"at"`
	From    string    `json:"from"`
	Service string    `json:"service"`
	Object  string    `json:"object,omitempty"`
	Result  string    `json:"result"`
}

const (
	maxClientsTracked = 200
	maxRecent         = 50
)

// NewServer binds the socket and starts serving.
func NewServer(cfgIn *ServerConfig) (*Server, error) {
	cfg := *cfgIn
	if cfg.Backend == nil {
		return nil, errors.New("BACnet server: no backend")
	}
	if cfg.DeviceInstance >= MaxInstance {
		return nil, fmt.Errorf("BACnet server: device instance %d out of range 0-%d", cfg.DeviceInstance, MaxInstance-1)
	}
	if cfg.LocalAddr == "" {
		cfg.LocalAddr = fmt.Sprintf(":%d", DefaultPort)
	}
	if cfg.RequestsPerSecond <= 0 {
		cfg.RequestsPerSecond = 50
	}
	if cfg.MaxCOVSubscriptions <= 0 {
		cfg.MaxCOVSubscriptions = defaultMaxCOVSubscriptions
	}
	if cfg.COVCheckInterval <= 0 {
		cfg.COVCheckInterval = defaultCOVCheckInterval
	}
	if cfg.Logf == nil {
		cfg.Logf = log.Printf
	}
	if cfg.DeviceName == "" {
		cfg.DeviceName = fmt.Sprintf("OpenEdge-%d", cfg.DeviceInstance)
	}
	if cfg.VendorName == "" {
		cfg.VendorName = "OpenEdge"
	}
	if cfg.ModelName == "" {
		cfg.ModelName = "OpenEdge protocol server"
	}
	s := &Server{
		cfg:      cfg,
		device:   ObjectID{Type: ObjectDevice, Instance: cfg.DeviceInstance},
		objects:  map[ObjectID]*serverObject{},
		subs:     map[covKey]*covSub{},
		limiters: map[string]*rate.Limiter{},
		clients:  map[string]*ClientStat{},
		closed:   make(chan struct{}),
	}
	if err := s.setObjects(cfg.Objects); err != nil {
		return nil, err
	}
	laddr, err := net.ResolveUDPAddr("udp4", cfg.LocalAddr)
	if err != nil {
		return nil, fmt.Errorf("BACnet server address %q: %w", cfg.LocalAddr, err)
	}
	conn, err := net.ListenUDP("udp4", laddr)
	if err != nil {
		return nil, fmt.Errorf("BACnet server: binding %s: %w", cfg.LocalAddr, err)
	}
	s.conn = conn
	s.stats.Started = time.Now()
	s.wg.Add(2)
	go s.receive()
	go s.covLoop()
	return s, nil
}

// ValidateServerObject checks one object as the server would take it.
func ValidateServerObject(o *ServerObject) error {
	switch o.ID.Type {
	case ObjectAnalogInput, ObjectAnalogOutput, ObjectAnalogValue,
		ObjectBinaryInput, ObjectBinaryOutput, ObjectBinaryValue,
		ObjectMultiStateInput, ObjectMultiStateOutput, ObjectMultiStateValue:
	default:
		return fmt.Errorf("object type %s cannot be served", ObjectTypeName(o.ID.Type))
	}
	if o.ID.Instance >= MaxInstance {
		return fmt.Errorf("instance %d out of range", o.ID.Instance)
	}
	if o.Name == "" {
		return fmt.Errorf("%s has no name", o.ID)
	}
	if o.Writable && !IsCommandable(o.ID.Type) {
		return fmt.Errorf("%s is an input: inputs are not written", o.ID)
	}
	return nil
}

// setObjects replaces the object list; names and identifiers are unique.
func (s *Server) setObjects(objs []ServerObject) error {
	m := make(map[ObjectID]*serverObject, len(objs))
	names := map[string]bool{s.cfg.DeviceName: true}
	order := []ObjectID{s.device}
	for i := range objs {
		o := objs[i]
		if err := ValidateServerObject(&o); err != nil {
			return fmt.Errorf("BACnet server: %w", err)
		}
		if _, dup := m[o.ID]; dup {
			return fmt.Errorf("BACnet server: %s twice", o.ID)
		}
		if names[o.Name] {
			return fmt.Errorf("BACnet server: object name %q twice (names are unique in a device)", o.Name)
		}
		names[o.Name] = true
		if o.Units == 0 {
			o.Units = 95
		}
		m[o.ID] = &serverObject{ServerObject: o}
		order = append(order, o.ID)
	}
	sort.Slice(order[1:], func(i, j int) bool {
		a, b := order[1+i], order[1+j]
		if a.Type != b.Type {
			return a.Type < b.Type
		}
		return a.Instance < b.Instance
	})
	s.mu.Lock()
	// Commands held in a priority array survive a reload of the same object.
	for id, o := range m {
		if old, ok := s.objects[id]; ok && old.Writable && o.Writable {
			o.priority = old.priority
		}
	}
	s.objects, s.order = m, order
	for k := range s.subs {
		if _, ok := m[k.obj]; !ok {
			delete(s.subs, k)
		}
	}
	s.mu.Unlock()
	return nil
}

// SetObjects changes what the device serves without dropping its clients.
func (s *Server) SetObjects(objs []ServerObject) error { return s.setObjects(objs) }

// LocalAddr is the bound address.
func (s *Server) LocalAddr() *net.UDPAddr { return s.conn.LocalAddr().(*net.UDPAddr) }

// Close stops the server.
func (s *Server) Close() error {
	select {
	case <-s.closed:
		return nil
	default:
	}
	close(s.closed)
	err := s.conn.Close()
	s.wg.Wait()
	return err
}

// Stats is a copy of what the device has done, clients most recent first.
func (s *Server) Stats() ServerStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.stats
	st.COVSubscriptions = len(s.subs)
	st.Clients = make([]ClientStat, 0, len(s.clients))
	for _, c := range s.clients {
		st.Clients = append(st.Clients, *c)
	}
	sort.Slice(st.Clients, func(i, j int) bool { return st.Clients[i].LastSeen.After(st.Clients[j].LastSeen) })
	st.Recent = append([]RequestLog(nil), s.recent...)
	return st
}

func (s *Server) receive() {
	defer s.wg.Done()
	buf := make([]byte, 2048)
	for {
		n, from, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-s.closed:
				return
			default:
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			s.cfg.Logf("[BACNET-SERVER] receive: %v", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		p, _, ok := decodePacket(append([]byte(nil), buf[:n]...), from)
		if ok {
			s.dispatch(&p)
		}
	}
}

func (s *Server) send(dst Address, expectReply bool, apdu []byte) {
	n := npdu(dst.Net, dst.MAC, expectReply, apdu)
	if len(n) > maxNPDU {
		return
	}
	if _, err := s.conn.WriteToUDP(bvlc(bvlcOriginalUnicastNPDU, n), dst.IP); err != nil {
		s.cfg.Logf("[BACNET-SERVER] send to %s: %v", dst, err)
	}
}

func (s *Server) dispatch(p *packet) {
	a := &p.apdu
	switch a.kind {
	case pduUnconfirmedRequest:
		if a.service == serviceWhoIs {
			s.whoIs(p.src, a.data)
		}
	case pduConfirmedRequest:
		if !s.allow(p.src) {
			// Out of budget: an abort the client can understand and back off on.
			s.send(p.src, false, []byte{pduAbort<<4 | 0x01, a.invokeID, abortOutOfResources})
			return
		}
		if a.segmented {
			s.send(p.src, false, []byte{pduAbort<<4 | 0x01, a.invokeID, abortSegmentationNotSupp})
			return
		}
		s.confirmed(p.src, a)
	}
	// ACKs to our confirmed COV notifications, and everything else: nothing
	// is waiting on them.
}

// allow applies the client's request budget and counts it.
func (s *Server) allow(src Address) bool {
	key := src.IP.IP.String()
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.limiters[key]
	if !ok {
		if len(s.limiters) > 4*maxClientsTracked {
			s.limiters = map[string]*rate.Limiter{}
		}
		l = rate.NewLimiter(rate.Limit(s.cfg.RequestsPerSecond), int(2*s.cfg.RequestsPerSecond)+1)
		s.limiters[key] = l
	}
	c, ok := s.clients[src.String()]
	if !ok {
		if len(s.clients) >= maxClientsTracked {
			s.forgetOldestClient()
		}
		c = &ClientStat{Address: src.String()}
		s.clients[src.String()] = c
	}
	c.LastSeen = time.Now()
	c.Requests++
	if !l.Allow() {
		s.stats.RateLimited++
		return false
	}
	s.stats.Requests++
	return true
}

func (s *Server) forgetOldestClient() {
	var oldest string
	var at time.Time
	for k, c := range s.clients {
		if oldest == "" || c.LastSeen.Before(at) {
			oldest, at = k, c.LastSeen
		}
	}
	delete(s.clients, oldest)
}

func (s *Server) logRequest(src Address, service string, obj *ObjectID, result string) {
	r := RequestLog{At: time.Now(), From: src.String(), Service: service, Result: result}
	if obj != nil {
		r.Object = obj.String()
	}
	s.mu.Lock()
	s.recent = append(s.recent, r)
	if len(s.recent) > maxRecent {
		s.recent = s.recent[len(s.recent)-maxRecent:]
	}
	if result != "ok" {
		s.stats.Errors++
	}
	s.mu.Unlock()
}

// ---------------------------------------------------------------------------
// Who-Is / I-Am
// ---------------------------------------------------------------------------

func (s *Server) whoIs(src Address, data []byte) {
	if len(data) > 0 {
		d := &decoder{b: data}
		lo, err1 := d.expectContext(0)
		hi, err2 := d.expectContext(1)
		if err1 != nil || err2 != nil {
			return
		}
		if low, high := beUint(lo), beUint(hi); s.device.Instance < low || s.device.Instance > high {
			return
		}
	}
	// To who asked: a device answering by unicast is allowed (clause 16.10),
	// and it is what reaches a client behind NAT or in another subnet.
	s.send(src, false, s.iAm())
	s.logRequest(src, "who-is", nil, "ok")
}

func (s *Server) iAm() []byte {
	e := &encoder{b: []byte{pduUnconfirmedRequest << 4, serviceIAm}}
	e.appObjectID(s.device)
	e.appUnsigned(serverMaxAPDU)
	e.appEnumerated(segmentationNone)
	e.appUnsigned(s.cfg.VendorID)
	return e.b
}

// ---------------------------------------------------------------------------
// Confirmed services
// ---------------------------------------------------------------------------

// svcError is a BACnet Error answer.
type svcError struct{ class, code uint32 }

func (e *svcError) Error() string { return errorText(e.class, e.code) }

func errObject(code uint32) *svcError   { return &svcError{class: ErrorClassObject, code: code} }
func errProperty(code uint32) *svcError { return &svcError{class: ErrorClassProperty, code: code} }

var errRejectParam = errors.New("missing or malformed parameter")

// maxResponse is the largest APDU the client accepts (clause 20.1.2.5).
func maxResponse(code byte) int {
	sizes := []int{50, 128, 206, 480, 1024, 1476}
	if int(code) < len(sizes) {
		return sizes[code]
	}
	return 1476
}

func (s *Server) confirmed(src Address, a *apdu) {
	var (
		ack  []byte
		err  error
		name string
		obj  *ObjectID
	)
	switch a.service {
	case serviceReadProperty:
		name = "read-property"
		ack, obj, err = s.readPropertyService(a.data)
	case serviceReadPropertyMultiple:
		name = "read-property-multiple"
		ack, err = s.readPropertyMultipleService(a.data)
	case serviceWriteProperty:
		// The platform waits for the device behind the point: the other
		// clients' requests must not wait with it.
		w := *a
		w.data = append([]byte(nil), a.data...)
		go func() {
			written, werr := s.writePropertyService(src, w.data)
			s.answer(src, &w, "write-property", written, nil, werr)
		}()
		return
	case serviceSubscribeCOV:
		name = "subscribe-cov"
		obj, err = s.subscribeCOVService(src, a.data)
	default:
		s.send(src, false, []byte{pduReject << 4, a.invokeID, rejectUnrecognizedService})
		s.logRequest(src, fmt.Sprintf("service-%d", a.service), nil, "rejected: unrecognized service")
		return
	}
	s.answer(src, a, name, obj, ack, err)
}

// answer sends the answer to a confirmed request, and logs it.
func (s *Server) answer(src Address, a *apdu, name string, obj *ObjectID, ack []byte, err error) {
	var se *svcError
	switch {
	case errors.As(err, &se):
		e := &encoder{b: []byte{pduError << 4, a.invokeID, a.service}}
		e.appEnumerated(se.class)
		e.appEnumerated(se.code)
		s.send(src, false, e.b)
		s.logRequest(src, name, obj, "error: "+se.Error())
	case err != nil:
		reason := byte(rejectMissingParameter)
		if errors.Is(err, ErrMalformed) {
			reason = rejectInvalidTag
		}
		s.send(src, false, []byte{pduReject << 4, a.invokeID, reason})
		s.logRequest(src, name, obj, "rejected: "+err.Error())
	case ack == nil:
		s.send(src, false, []byte{pduSimpleACK << 4, a.invokeID, a.service})
		s.logRequest(src, name, obj, "ok")
	default:
		pdu := append([]byte{pduComplexACK << 4, a.invokeID, a.service}, ack...)
		if len(pdu) > maxResponse(a.maxAPDU) {
			s.send(src, false, []byte{pduAbort<<4 | 0x01, a.invokeID, abortSegmentationNotSupp})
			s.logRequest(src, name, obj, "aborted: answer too long for the client, unsegmented")
			return
		}
		s.send(src, false, pdu)
		s.logRequest(src, name, obj, "ok")
	}
}

// readPropertyService answers ReadProperty.
func (s *Server) readPropertyService(data []byte) ([]byte, *ObjectID, error) {
	d := &decoder{b: data}
	raw, err := d.expectContext(0)
	if err != nil || len(raw) != 4 {
		return nil, nil, errRejectParam
	}
	obj := decodeObjectID(beUint(raw))
	praw, err := d.expectContext(1)
	if err != nil {
		return nil, &obj, errRejectParam
	}
	prop := beUint(praw)
	var index *uint32
	if d.isContext(2, false, false) {
		iraw, ierr := d.expectContext(2)
		if ierr != nil {
			return nil, &obj, errRejectParam
		}
		i := beUint(iraw)
		index = &i
	}
	if prop == propAll || prop == propRequired || prop == propOptional {
		return nil, &obj, errProperty(CodeUnknownProp)
	}
	obj = s.resolveDevice(obj)
	value, serr := s.readProperty(obj, prop, index)
	if serr != nil {
		return nil, &obj, serr
	}
	e := &encoder{}
	e.ctxObjectID(0, obj)
	e.ctxUnsigned(1, prop)
	if index != nil {
		e.ctxUnsigned(2, *index)
	}
	e.opening(3)
	e.bytes(value...)
	e.closing(3)
	return e.b, &obj, nil
}

// resolveDevice maps the "any device" instance (4194303) to this device, as
// clause 12.11.1 allows for a client that does not know the instance yet.
func (s *Server) resolveDevice(o ObjectID) ObjectID {
	if o.Type == ObjectDevice && o.Instance == MaxInstance {
		return s.device
	}
	return o
}

// readPropertyMultipleService answers ReadPropertyMultiple: one result, or
// one error, per property asked.
func (s *Server) readPropertyMultipleService(data []byte) ([]byte, error) {
	d := &decoder{b: data}
	e := &encoder{}
	for !d.done() {
		raw, err := d.expectContext(0)
		if err != nil || len(raw) != 4 {
			return nil, errRejectParam
		}
		obj := s.resolveDevice(decodeObjectID(beUint(raw)))
		if err := d.expectOpening(1); err != nil {
			return nil, errRejectParam
		}
		e.ctxObjectID(0, obj)
		e.opening(1)
		for !d.isContext(1, false, true) {
			praw, perr := d.expectContext(0)
			if perr != nil {
				return nil, errRejectParam
			}
			prop := beUint(praw)
			var index *uint32
			if d.isContext(1, false, false) {
				iraw, ierr := d.expectContext(1)
				if ierr != nil {
					return nil, errRejectParam
				}
				i := beUint(iraw)
				index = &i
			}
			s.rpmProperties(e, obj, prop, index)
		}
		_, _ = d.header() // closing 1
		e.closing(1)
	}
	return e.b, nil
}

// rpmProperties encodes the results for one property reference, expanding
// all, required and optional.
func (s *Server) rpmProperties(e *encoder, obj ObjectID, prop uint32, index *uint32) {
	props := []uint32{prop}
	if prop == propAll || prop == propRequired || prop == propOptional {
		list, ok := s.propertyList(obj, true)
		if !ok {
			rpmError(e, prop, nil, errObject(CodeUnknownObject))
			return
		}
		props = list
		index = nil
	}
	for _, p := range props {
		v, err := s.readProperty(obj, p, index)
		if err != nil {
			rpmError(e, p, index, err)
			continue
		}
		e.ctxUnsigned(2, p)
		if index != nil {
			e.ctxUnsigned(3, *index)
		}
		e.opening(4)
		e.bytes(v...)
		e.closing(4)
	}
}

func rpmError(e *encoder, prop uint32, index *uint32, err *svcError) {
	e.ctxUnsigned(2, prop)
	if index != nil {
		e.ctxUnsigned(3, *index)
	}
	e.opening(5)
	e.appEnumerated(err.class)
	e.appEnumerated(err.code)
	e.closing(5)
}

// ---------------------------------------------------------------------------
// Properties
// ---------------------------------------------------------------------------

func isAnalog(t uint16) bool {
	return t == ObjectAnalogInput || t == ObjectAnalogOutput || t == ObjectAnalogValue
}

func isBinary(t uint16) bool {
	return t == ObjectBinaryInput || t == ObjectBinaryOutput || t == ObjectBinaryValue
}

func isMultiState(t uint16) bool {
	return t == ObjectMultiStateInput || t == ObjectMultiStateOutput || t == ObjectMultiStateValue
}

// propertyList is every property an object has; with identity the three
// every object has (object-identifier, -name, -type) are included, as
// ReadPropertyMultiple's "all" wants, else left out, as property-list wants.
func (s *Server) propertyList(obj ObjectID, identity bool) ([]uint32, bool) {
	var props []uint32
	if identity {
		props = append(props, PropObjectIdentifier, PropObjectName, PropObjectType)
	}
	if obj == s.device {
		return append(props, propSystemStatus, PropVendorName, PropVendorIdentifier, PropModelName,
			PropFirmwareRevision, PropApplicationSoftware, propProtocolVersion, propProtocolRevision,
			propProtocolServices, propProtocolObjectTypes, PropObjectList, propMaxAPDULengthAccepted,
			propSegmentationSupported, propAPDUTimeout, propNumberOfAPDURetries, propDeviceAddressBinding,
			propDatabaseRevision, PropDescription, PropLocation, propPropertyList), true
	}
	s.mu.Lock()
	o, ok := s.objects[obj]
	writable := ok && o.Writable
	s.mu.Unlock()
	if !ok {
		return nil, false
	}
	props = append(props, PropPresentValue, PropDescription, PropStatusFlags, PropEventState,
		PropReliability, PropOutOfService, propPropertyList)
	switch {
	case isAnalog(obj.Type):
		props = append(props, PropUnits, propCOVIncrement)
	case isBinary(obj.Type):
		props = append(props, propPolarity, PropInactiveText, PropActiveText)
	case isMultiState(obj.Type):
		props = append(props, PropNumberOfStates, PropStateText)
	}
	if writable {
		props = append(props, PropPriorityArray, PropRelinquishDefault)
	}
	return props, true
}

// readProperty encodes one property's value (application-tagged).
func (s *Server) readProperty(obj ObjectID, prop uint32, index *uint32) ([]byte, *svcError) {
	if obj.Type == ObjectDevice {
		if obj != s.device {
			return nil, errObject(CodeUnknownObject)
		}
		return s.readDeviceProperty(prop, index)
	}
	s.mu.Lock()
	o, ok := s.objects[obj]
	if !ok {
		s.mu.Unlock()
		return nil, errObject(CodeUnknownObject)
	}
	snapshot := &serverObject{ServerObject: o.ServerObject, priority: o.priority}
	s.mu.Unlock()
	return s.readObjectProperty(snapshot, prop, index)
}

func notArray(index *uint32) *svcError {
	if index != nil {
		return errProperty(CodeNotArray)
	}
	return nil
}

func (s *Server) readDeviceProperty(prop uint32, index *uint32) ([]byte, *svcError) {
	e := &encoder{}
	switch prop {
	case PropObjectList:
		s.mu.Lock()
		list := append([]ObjectID(nil), s.order...)
		s.mu.Unlock()
		return encodeArray(len(list), index, func(e *encoder, i int) { e.appObjectID(list[i]) })
	case propPropertyList:
		list, _ := s.propertyList(s.device, false)
		return encodeArray(len(list), index, func(e *encoder, i int) { e.appEnumerated(list[i]) })
	}
	if err := notArray(index); err != nil {
		return nil, err
	}
	if v, ok := s.deviceScalar(prop); ok {
		if err := e.appValue(v); err != nil {
			return nil, errProperty(codeOther)
		}
		return e.b, nil
	}
	switch prop {
	case PropObjectIdentifier:
		e.appObjectID(s.device)
	case PropObjectType:
		e.appEnumerated(ObjectDevice)
	case propProtocolServices:
		// read-property, read-property-multiple, write-property,
		// subscribe-cov, i-am, who-is, and the COV notifications it sends.
		e.appBitString(49, 1, 5, 12, 14, 15, 26, 28, 34)
	case propProtocolObjectTypes:
		e.appBitString(60, ObjectAnalogInput, ObjectAnalogOutput, ObjectAnalogValue, ObjectBinaryInput,
			ObjectBinaryOutput, ObjectBinaryValue, ObjectDevice, ObjectMultiStateInput,
			ObjectMultiStateOutput, ObjectMultiStateValue)
	case propDeviceAddressBinding:
		// An empty list: the device binds to no one (it initiates nothing
		// but the notifications its subscribers asked for).
	default:
		return nil, errProperty(CodeUnknownProp)
	}
	return e.b, nil
}

// deviceScalar is a device property that is a plain value.
func (s *Server) deviceScalar(prop uint32) (interface{}, bool) {
	switch prop {
	case PropObjectName:
		return s.cfg.DeviceName, true
	case propSystemStatus:
		return Enumerated(0), true // operational
	case PropVendorName:
		return s.cfg.VendorName, true
	case PropVendorIdentifier:
		return uint64(s.cfg.VendorID), true
	case PropModelName:
		return s.cfg.ModelName, true
	case PropFirmwareRevision, PropApplicationSoftware:
		return s.cfg.Firmware, true
	case propProtocolVersion:
		return uint64(1), true
	case propProtocolRevision:
		return uint64(serverProtocolRevision), true
	case propMaxAPDULengthAccepted:
		return uint64(serverMaxAPDU), true
	case propSegmentationSupported:
		return Enumerated(segmentationNone), true
	case propAPDUTimeout:
		return uint64(3000), true
	case propNumberOfAPDURetries:
		return uint64(3), true
	case propDatabaseRevision:
		return uint64(1), true
	case PropDescription:
		return s.cfg.Description, true
	case PropLocation:
		return s.cfg.Location, true
	}
	return nil, false
}

// encodeArray encodes a BACnetARRAY: the whole, its length (index 0) or one
// element (from 1).
func encodeArray(n int, index *uint32, elem func(e *encoder, i int)) ([]byte, *svcError) {
	e := &encoder{}
	switch {
	case index == nil:
		for i := 0; i < n; i++ {
			elem(e, i)
		}
	case *index == 0:
		e.appUnsigned(uint32(n))
	case int(*index) <= n:
		elem(e, int(*index)-1)
	default:
		return nil, errProperty(codeInvalidArrayIndex)
	}
	return e.b, nil
}

// appBitString encodes a bit string of n bits with the given bits set.
func (e *encoder) appBitString(n int, set ...int) {
	bytes := (n + 7) / 8
	p := make([]byte, 1+bytes)
	p[0] = byte(bytes*8 - n)
	for _, b := range set {
		if b >= 0 && b < n {
			p[1+b/8] |= 0x80 >> (b % 8)
		}
	}
	e.tag(TagBitString, false, uint32(len(p)))
	e.bytes(p...)
}

// current is an object's present value and whether it is in fault: the
// highest command held in its priority array, else the platform's value.
func (s *Server) current(o *serverObject) (v float64, fault, ok bool) {
	for i := range o.priority {
		if o.priority[i] != nil {
			return *o.priority[i], false, true
		}
	}
	v, reliable, ok := s.cfg.Backend.PresentValue(o.ID)
	return v, ok && !reliable, ok
}

func encodePresentValue(e *encoder, t uint16, v float64) {
	switch {
	case isBinary(t):
		if v != 0 {
			e.appEnumerated(1)
		} else {
			e.appEnumerated(0)
		}
	case isMultiState(t):
		if v < 1 {
			v = 1
		}
		e.appUnsigned(uint32(v))
	default:
		_ = e.appValue(float32(v))
	}
}

func (s *Server) readObjectProperty(o *serverObject, prop uint32, index *uint32) ([]byte, *svcError) {
	switch prop {
	case propPropertyList:
		list, _ := s.propertyList(o.ID, false)
		return encodeArray(len(list), index, func(e *encoder, i int) { e.appEnumerated(list[i]) })
	case PropStateText:
		if !isMultiState(o.ID.Type) {
			return nil, errProperty(CodeUnknownProp)
		}
		return encodeArray(len(o.States), index, func(e *encoder, i int) { _ = e.appValue(o.States[i]) })
	case PropPriorityArray:
		if !o.Writable {
			return nil, errProperty(CodeUnknownProp)
		}
		return encodeArray(MaxPriority, index, func(e *encoder, i int) {
			if o.priority[i] == nil {
				_ = e.appValue(nil)
				return
			}
			encodePresentValue(e, o.ID.Type, *o.priority[i])
		})
	}
	if err := notArray(index); err != nil {
		return nil, err
	}
	e := &encoder{}
	if err := s.objectScalar(e, o, prop); err != nil {
		return nil, err
	}
	return e.b, nil
}

// objectScalar encodes a point's non-array property.
func (s *Server) objectScalar(e *encoder, o *serverObject, prop uint32) *svcError {
	t := o.ID.Type
	switch prop {
	case PropObjectIdentifier:
		e.appObjectID(o.ID)
	case PropObjectName:
		_ = e.appValue(o.Name)
	case PropObjectType:
		e.appEnumerated(uint32(t))
	case PropDescription:
		_ = e.appValue(o.Description)
	case PropPresentValue, PropRelinquishDefault:
		if prop == PropRelinquishDefault && !o.Writable {
			return errProperty(CodeUnknownProp)
		}
		v, _, _ := s.current(o)
		if prop == PropRelinquishDefault {
			v, _, _ = s.cfg.Backend.PresentValue(o.ID)
		}
		encodePresentValue(e, t, v)
	case PropStatusFlags:
		_, fault, ok := s.current(o)
		flags := []int{}
		if fault || !ok {
			flags = append(flags, 1) // fault
		}
		if o.hasCommand() {
			flags = append(flags, 2) // overridden: a BACnet command holds it
		}
		e.appBitString(4, flags...)
	case PropEventState:
		e.appEnumerated(0) // normal
	case PropReliability:
		_, fault, ok := s.current(o)
		if fault || !ok {
			e.appEnumerated(reliabilityCommFailure)
		} else {
			e.appEnumerated(reliabilityNoFault)
		}
	case PropOutOfService:
		_ = e.appValue(false)
	default:
		return s.typedScalar(e, o, prop)
	}
	return nil
}

// typedScalar encodes the properties that belong to one kind of object.
func (s *Server) typedScalar(e *encoder, o *serverObject, prop uint32) *svcError {
	t := o.ID.Type
	switch {
	case prop == PropUnits && isAnalog(t):
		e.appEnumerated(o.Units)
	case prop == propCOVIncrement && isAnalog(t):
		_ = e.appValue(o.COVIncrement)
	case prop == propPolarity && isBinary(t):
		e.appEnumerated(0) // normal
	case (prop == PropInactiveText || prop == PropActiveText) && isBinary(t):
		text := "inactive"
		if prop == PropActiveText {
			text = "active"
		}
		if len(o.States) == 2 {
			if prop == PropInactiveText {
				text = o.States[0]
			} else {
				text = o.States[1]
			}
		}
		_ = e.appValue(text)
	case prop == PropNumberOfStates && isMultiState(t):
		e.appUnsigned(uint32(len(o.States)))
	default:
		return errProperty(CodeUnknownProp)
	}
	return nil
}

func (o *serverObject) hasCommand() bool {
	for i := range o.priority {
		if o.priority[i] != nil {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// WriteProperty
// ---------------------------------------------------------------------------

type writeRequest struct {
	obj      ObjectID
	prop     uint32
	index    *uint32
	value    interface{}
	priority uint8
}

func decodeWriteProperty(data []byte) (writeRequest, error) {
	w := writeRequest{priority: defaultCommandPriority}
	d := &decoder{b: data}
	raw, err := d.expectContext(0)
	if err != nil || len(raw) != 4 {
		return w, errRejectParam
	}
	w.obj = decodeObjectID(beUint(raw))
	praw, err := d.expectContext(1)
	if err != nil {
		return w, errRejectParam
	}
	w.prop = beUint(praw)
	if d.isContext(2, false, false) {
		iraw, ierr := d.expectContext(2)
		if ierr != nil {
			return w, errRejectParam
		}
		i := beUint(iraw)
		w.index = &i
	}
	if oerr := d.expectOpening(3); oerr != nil {
		return w, errRejectParam
	}
	if w.value, err = d.appValue(); err != nil {
		return w, errRejectParam
	}
	if cerr := d.expectClosing(3); cerr != nil {
		return w, errRejectParam
	}
	if d.isContext(4, false, false) {
		p, perr := d.expectContext(4)
		if perr != nil {
			return w, errRejectParam
		}
		w.priority = uint8(beUint(p))
	}
	return w, nil
}

// writeValue reads a written present-value as the number the platform
// takes, checking it fits the object.
func writeValue(o *serverObject, v interface{}) (float64, *svcError) {
	t := o.ID.Type
	var f float64
	switch x := v.(type) {
	case float32:
		f = float64(x)
	case float64:
		f = x
	case uint64:
		f = float64(x)
	case int64:
		f = float64(x)
	case Enumerated:
		f = float64(x)
	case bool:
		if x {
			f = 1
		}
	default:
		return 0, errProperty(codeInvalidDataType)
	}
	switch {
	case isBinary(t):
		if f != 0 && f != 1 {
			return 0, errProperty(codeValueOutOfRange)
		}
	case isMultiState(t):
		if f < 1 || f != float64(int64(f)) || (len(o.States) > 0 && int(f) > len(o.States)) {
			return 0, errProperty(codeValueOutOfRange)
		}
	default:
		if _, err := commandNumber(f); err != nil {
			return 0, errProperty(codeValueOutOfRange)
		}
	}
	return f, nil
}

func (s *Server) writePropertyService(src Address, data []byte) (*ObjectID, error) {
	w, err := decodeWriteProperty(data)
	if err != nil {
		return nil, err
	}
	obj := w.obj
	s.mu.Lock()
	o, ok := s.objects[obj]
	s.mu.Unlock()
	if !ok {
		if obj.Type == ObjectDevice && s.resolveDevice(obj) == s.device {
			return &obj, errProperty(codeWriteAccessDenied)
		}
		return &obj, errObject(CodeUnknownObject)
	}
	if w.prop != PropPresentValue {
		if _, known := s.readProperty(obj, w.prop, nil); known != nil && known.code == CodeUnknownProp {
			return &obj, known
		}
		return &obj, errProperty(codeWriteAccessDenied)
	}
	if w.index != nil {
		return &obj, errProperty(CodeNotArray)
	}
	if !o.Writable || !s.cfg.AllowWrites {
		s.countWrite(false)
		return &obj, errProperty(codeWriteAccessDenied)
	}
	if w.priority < 1 || w.priority > MaxPriority {
		return &obj, errProperty(codeValueOutOfRange)
	}
	return &obj, s.command(src, o, &w)
}

// commandTimeout is how long the platform has to carry out a command: more
// than it gives the device to confirm (handlers.WriteTimeout).
const commandTimeout = 22 * time.Second

// command applies a write to the priority array and, when the value in
// force changes, writes it to the platform. One at a time for each object: a
// client that repeats a request while the first is still on its way must hear
// what became of that one.
func (s *Server) command(src Address, o *serverObject, w *writeRequest) error {
	o.commanding.Lock()
	defer o.commanding.Unlock()
	var slot *float64
	if w.value != nil {
		f, verr := writeValue(o, w.value)
		if verr != nil {
			s.countWrite(false)
			return verr
		}
		slot = &f
	}
	s.mu.Lock()
	before, _, _ := s.current(o)
	hadCommand := o.hasCommand()
	prev := o.priority[w.priority-1]
	o.priority[w.priority-1] = slot
	after, _, _ := s.current(o)
	effective := o.hasCommand()
	s.mu.Unlock()

	// Relinquishing the last command leaves the point where the platform
	// has it: nothing is written. A command that does not change the value
	// in force is held without a write.
	if !effective || (hadCommand && before == after) {
		s.countWrite(true)
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	if err := s.cfg.Backend.Command(ctx, o.ID, after, "bacnet:"+src.String()); err != nil {
		s.mu.Lock()
		o.priority[w.priority-1] = prev
		if errors.Is(err, context.DeadlineExceeded) {
			s.stats.WritesUnconfirmed++
			s.mu.Unlock()
			s.cfg.Logf("[BACNET-SERVER] write of %s from %s not confirmed: %v", o.ID, src, err)
			return &svcError{class: errorClassCommunication, code: codeTimeout}
		}
		s.mu.Unlock()
		s.countWrite(false)
		s.cfg.Logf("[BACNET-SERVER] write of %s from %s refused: %v", o.ID, src, err)
		return errProperty(codeWriteAccessDenied)
	}
	s.countWrite(true)
	return nil
}

func (s *Server) countWrite(ok bool) {
	s.mu.Lock()
	if ok {
		s.stats.Writes++
	} else {
		s.stats.WritesRefused++
	}
	s.mu.Unlock()
}

// ---------------------------------------------------------------------------
// Change of value
// ---------------------------------------------------------------------------

func (s *Server) subscribeCOVService(src Address, data []byte) (*ObjectID, error) {
	d := &decoder{b: data}
	pid, err := d.expectContext(0)
	if err != nil {
		return nil, errRejectParam
	}
	raw, err := d.expectContext(1)
	if err != nil || len(raw) != 4 {
		return nil, errRejectParam
	}
	obj := decodeObjectID(beUint(raw))
	key := covKey{addr: src.String(), processID: beUint(pid), obj: obj}
	if d.done() { // neither issue-confirmed nor lifetime: a cancellation
		s.mu.Lock()
		delete(s.subs, key)
		s.mu.Unlock()
		return &obj, nil
	}
	sub := &covSub{dst: src, processID: key.processID, obj: obj}
	if d.isContext(2, false, false) {
		c, cerr := d.expectContext(2)
		if cerr != nil || len(c) != 1 {
			return &obj, errRejectParam
		}
		sub.confirmed = c[0] != 0
	}
	if d.isContext(3, false, false) {
		l, lerr := d.expectContext(3)
		if lerr != nil {
			return &obj, errRejectParam
		}
		if lt := time.Duration(beUint(l)) * time.Second; lt > 0 {
			sub.expires = time.Now().Add(min(lt, maxCOVLifetime))
		}
	}
	s.mu.Lock()
	_, known := s.objects[obj]
	_, renewing := s.subs[key]
	full := !renewing && len(s.subs) >= s.cfg.MaxCOVSubscriptions
	if known && !full {
		s.subs[key] = sub
	}
	s.mu.Unlock()
	switch {
	case !known:
		return &obj, errObject(CodeUnknownObject)
	case full:
		return &obj, &svcError{class: errorClassResources, code: codeCOVSubscriptionFailed}
	}
	// The initial notification follows the acknowledgement (clause 13.14.2).
	go func() {
		time.Sleep(20 * time.Millisecond)
		s.notifyOne(key)
	}()
	return &obj, nil
}

func (s *Server) covLoop() {
	defer s.wg.Done()
	t := time.NewTicker(s.cfg.COVCheckInterval)
	defer t.Stop()
	for {
		select {
		case <-s.closed:
			return
		case <-t.C:
			s.checkCOV()
		}
	}
}

// checkCOV notifies every subscriber whose object changed by its increment,
// and drops the subscriptions that ran out.
func (s *Server) checkCOV() {
	now := time.Now()
	s.mu.Lock()
	keys := make([]covKey, 0, len(s.subs))
	for k, sub := range s.subs {
		if !sub.expires.IsZero() && now.After(sub.expires) {
			delete(s.subs, k)
			continue
		}
		keys = append(keys, k)
	}
	s.mu.Unlock()
	for _, k := range keys {
		s.notifyIfChanged(k)
	}
}

func (s *Server) notifyIfChanged(k covKey) {
	s.mu.Lock()
	sub, ok := s.subs[k]
	o, known := s.objects[k.obj]
	if !ok || !known {
		s.mu.Unlock()
		return
	}
	v, fault, _ := s.current(o)
	changed := !sub.sent || fault != sub.lastFault
	if !changed {
		if isAnalog(k.obj.Type) {
			diff := v - sub.lastValue
			if diff < 0 {
				diff = -diff
			}
			changed = diff > 0 && diff >= float64(o.COVIncrement)
		} else {
			changed = v != sub.lastValue
		}
	}
	s.mu.Unlock()
	if changed {
		s.notifyOne(k)
	}
}

// notifyOne sends a subscriber the object's present value and status flags.
func (s *Server) notifyOne(k covKey) {
	s.mu.Lock()
	sub, ok := s.subs[k]
	o, known := s.objects[k.obj]
	if !ok || !known {
		s.mu.Unlock()
		return
	}
	v, fault, _ := s.current(o)
	sub.sent, sub.lastValue, sub.lastFault = true, v, fault
	remaining := uint32(0)
	if !sub.expires.IsZero() {
		remaining = uint32(time.Until(sub.expires) / time.Second)
	}
	overridden := o.hasCommand()
	confirmed, dst := sub.confirmed, sub.dst
	s.invokeID++
	invoke := s.invokeID
	s.stats.Notifications++
	s.mu.Unlock()

	e := &encoder{}
	if confirmed {
		e.bytes(pduConfirmedRequest<<4, 0x05, invoke, serviceConfirmedCOVNotification)
	} else {
		e.bytes(pduUnconfirmedRequest<<4, serviceUnconfirmedCOVNotification)
	}
	e.ctxUnsigned(0, k.processID)
	e.ctxObjectID(1, s.device)
	e.ctxObjectID(2, k.obj)
	e.ctxUnsigned(3, remaining)
	e.opening(4)
	e.ctxUnsigned(0, PropPresentValue)
	e.opening(2)
	encodePresentValue(e, k.obj.Type, v)
	e.closing(2)
	e.ctxUnsigned(0, PropStatusFlags)
	e.opening(2)
	var flags []int
	if fault {
		flags = append(flags, 1)
	}
	if overridden {
		flags = append(flags, 2)
	}
	e.appBitString(4, flags...)
	e.closing(2)
	e.closing(4)
	s.send(dst, confirmed, e.b)
}

// UnitFromSymbol is the BACnet engineering unit for a unit as OpenEdge
// writes it ("°C", "kWh", "%RH", or a BACnet name such as
// "degrees-celsius"); 95, no-units, when there is none.
func UnitFromSymbol(sym string) uint32 {
	sym = strings.TrimSpace(sym)
	if sym == "" {
		return 95
	}
	for name, s := range unitSymbols {
		if s == sym {
			if u, ok := unitByName[name]; ok {
				return u
			}
		}
	}
	if u, ok := unitByName[kebab(sym)]; ok {
		return u
	}
	switch strings.ToLower(sym) {
	case "c", "degc", "°c":
		return 62
	case "rh", "%rh":
		return 29
	case "m3/h", "mc/h":
		return 135
	case "m3":
		return 80
	}
	return 95
}

var unitByName = reverse(unitNames)
