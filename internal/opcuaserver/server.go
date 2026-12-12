// Package opcuaserver is OpenEdge as an OPC UA server: the points an
// organization exposes (internal/protocolserver) as Variables under folders
// that follow the Unified Namespace (site/area/line/machine), with value,
// quality and source timestamp, subscriptions, and Write mapped to the
// platform's write path. Security: Basic256Sha256 (or stronger) Sign and
// Encrypt by default, None only when a lab configuration asks for it; users
// of the endpoint with a password; client certificates checked against a
// trust list. The protocol is gopcua's server; what it leaves open is closed
// in guard.go. docs/modules/PROTOCOL_SERVERS.md has the limits.
package opcuaserver

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gopcua/opcua/id"
	"github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"
	"github.com/gopcua/opcua/uasc"

	"github.com/ralph/industrial-edge-middleware/internal/opcua"
)

// Point is one variable of the address space.
type Point struct {
	// Key identifies the point to the backend (the tag id).
	Key int
	// Path is the folders and then the variable's name: site, area, line,
	// machine, measure. The node id is ns=<n>;s=<path joined by "/">.
	Path        []string
	Description string
	// DataType is the platform's: REAL, BOOL, INT, DINT or STRING.
	DataType string
	Unit     string
	Writable bool
}

// Value is a point's live value.
type Value struct {
	V       interface{}
	Quality int // 0 good, 1 uncertain, 2 bad
	At      time.Time
	OK      bool
}

// Backend is where values come from and writes go.
type Backend interface {
	Value(key int) Value
	// Write hands a value to the platform's write path; user names the OPC
	// UA user, for the audit trail.
	Write(ctx context.Context, key int, v interface{}, user string) error
}

// Authenticator checks a user of the endpoint.
type Authenticator interface {
	Authenticate(ctx context.Context, username, password string) (canWrite bool, err error)
}

// TrustStore decides whether a client certificate is trusted; an unknown
// one is refused (and kept for an administrator to review).
type TrustStore interface {
	CheckClient(der []byte) error
}

// Config is one endpoint.
type Config struct {
	// Name is for logs ("org-3").
	Name string
	// ListenHost is the address to bind ("0.0.0.0"); Port the TCP port.
	ListenHost string
	Port       int
	// Hostnames are the names clients reach the server by: each gets an
	// endpoint URL, and they go into a generated certificate.
	Hostnames []string
	// NamespaceURI is the namespace of the points ("urn:openedge:org-3").
	NamespaceURI   string
	ApplicationURI string
	Identity       *opcua.Identity
	// AllowNone adds a None/None endpoint: for a lab, never a plant.
	AllowNone bool
	// AllowAnonymous lets a client in without a user, read-only.
	AllowAnonymous bool
	// AllowWrites: Write is honored for users allowed to write, on writable
	// points. Off, every write is refused.
	AllowWrites bool
	Points      []Point
	Backend     Backend
	Auth        Authenticator
	Trust       TrustStore
	// MaxSessions (20) and RequestsPerSecond per session (100).
	MaxSessions       int
	RequestsPerSecond float64
	Logf              func(format string, args ...interface{})
}

// Stats is what the endpoint has done since it started.
type Stats struct {
	Started       time.Time     `json:"started"`
	Reads         uint64        `json:"reads"`
	Writes        uint64        `json:"writes"`
	WritesRefused uint64        `json:"writes_refused"`
	LoginFailures uint64        `json:"login_failures"`
	RateLimited   uint64        `json:"rate_limited"`
	Sessions      []SessionInfo `json:"sessions"`
	Recent        []RequestLog  `json:"recent"`
}

// RequestLog is one request worth showing.
type RequestLog struct {
	At      time.Time `json:"at"`
	From    string    `json:"from"`
	User    string    `json:"user,omitempty"`
	Service string    `json:"service"`
	Node    string    `json:"node,omitempty"`
	Result  string    `json:"result"`
}

// Server is a running endpoint.
type Server struct {
	cfg   Config
	lib   *server.Server
	guard *guard
	ns    *server.NodeNameSpace

	mu     sync.Mutex
	byKey  map[int]*ua.NodeID
	points map[string]*Point // by node id string
	stats  Stats
	recent []RequestLog
}

const maxRecent = 50

// Start builds the address space and listens.
func Start(ctx context.Context, cfgIn *Config) (*Server, error) {
	cfg := *cfgIn
	if cfg.Identity == nil || cfg.Identity.Key == nil {
		return nil, errors.New("opcuaserver: no server certificate")
	}
	if cfg.Backend == nil {
		return nil, errors.New("opcuaserver: no backend")
	}
	if cfg.Port <= 0 || cfg.Port > 65535 {
		return nil, fmt.Errorf("opcuaserver: port %d", cfg.Port)
	}
	if cfg.MaxSessions <= 0 {
		cfg.MaxSessions = 20
	}
	if cfg.RequestsPerSecond <= 0 {
		cfg.RequestsPerSecond = 100
	}
	if cfg.Logf == nil {
		cfg.Logf = log.Printf
	}
	if cfg.NamespaceURI == "" {
		cfg.NamespaceURI = "urn:openedge:" + cfg.Name
	}
	if len(cfg.Hostnames) == 0 {
		cfg.Hostnames = []string{"localhost"}
	}
	opts := []server.Option{
		server.ServerName("OpenEdge " + cfg.Name),
		server.ManufacturerName("OpenEdge"),
		server.ProductName("OpenEdge protocol server"),
		server.PrivateKey(cfg.Identity.Key),
		server.Certificate(cfg.Identity.CertDER),
		server.EnableSecurity("Basic256Sha256", ua.MessageSecurityModeSignAndEncrypt),
		server.EnableAuthMode(ua.UserTokenTypeUserName),
	}
	if cfg.AllowNone {
		opts = append(opts, server.EnableSecurity("None", ua.MessageSecurityModeNone))
	}
	if cfg.AllowAnonymous {
		opts = append(opts, server.EnableAuthMode(ua.UserTokenTypeAnonymous))
	}
	// The library listens on the first endpoint: the bind address, then
	// the names clients use.
	seen := map[string]bool{}
	for _, h := range append([]string{cfg.ListenHost}, cfg.Hostnames...) {
		if h == "" || seen[h] {
			continue
		}
		seen[h] = true
		opts = append(opts, server.EndPoint(h, cfg.Port))
	}
	lib := server.New(opts...)
	s := &Server{cfg: cfg, lib: lib, byKey: map[int]*ua.NodeID{}, points: map[string]*Point{}}
	s.stats.Started = time.Now()
	g, err := newGuard(s, lib)
	if err != nil {
		return nil, err
	}
	s.guard = g
	s.ns = server.NewNodeNameSpace(lib, cfg.NamespaceURI)
	s.build()
	if err := lib.Start(ctx); err != nil {
		return nil, fmt.Errorf("opcuaserver %s: %w", cfg.Name, err)
	}
	return s, nil
}

// Close stops the endpoint.
func (s *Server) Close() error { return s.lib.Close() }

// Endpoints are the endpoint URLs clients are told to use.
func (s *Server) Endpoints() []string {
	out := make([]string, 0, len(s.cfg.Hostnames))
	for _, h := range s.cfg.Hostnames {
		out = append(out, fmt.Sprintf("opc.tcp://%s:%d", h, s.cfg.Port))
	}
	return out
}

// NodeID is a point's node id, as clients address it.
func (s *Server) NodeID(key int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n, ok := s.byKey[key]; ok {
		return n.String()
	}
	return ""
}

// Changed tells subscribers that the points' values changed.
func (s *Server) Changed(keys []int) {
	s.mu.Lock()
	ids := make([]*ua.NodeID, 0, len(keys))
	for _, k := range keys {
		if n, ok := s.byKey[k]; ok {
			ids = append(ids, n)
		}
	}
	s.mu.Unlock()
	for _, n := range ids {
		s.lib.ChangeNotification(n)
	}
}

// Stats is a copy of what the endpoint has done.
func (s *Server) Stats() Stats {
	s.guard.expire()
	s.mu.Lock()
	st := s.stats
	st.Recent = append([]RequestLog(nil), s.recent...)
	s.mu.Unlock()
	st.Sessions = s.guard.list()
	sort.Slice(st.Sessions, func(i, j int) bool { return st.Sessions[i].LastSeen.After(st.Sessions[j].LastSeen) })
	return st
}

func (s *Server) count(f func(*Stats)) {
	s.mu.Lock()
	f(&s.stats)
	s.mu.Unlock()
}

func (s *Server) logRequest(from, user, service, result string) {
	s.mu.Lock()
	s.recent = append(s.recent, RequestLog{At: time.Now(), From: from, User: user, Service: service, Result: result})
	if len(s.recent) > maxRecent {
		s.recent = s.recent[len(s.recent)-maxRecent:]
	}
	s.mu.Unlock()
}

// ---------------------------------------------------------------------------
// Address space
// ---------------------------------------------------------------------------

// dataTypeOf is the OPC UA data type of a platform data type.
func dataTypeOf(t string) uint32 {
	switch strings.ToUpper(t) {
	case "BOOL":
		return id.Boolean
	case "INT", "DINT":
		return id.Int32
	case "STRING":
		return id.String
	}
	return id.Double
}

func (s *Server) folder(path string, name string) *server.Node {
	n := server.NewNode(ua.NewStringNodeID(s.ns.ID(), path), map[ua.AttributeID]*ua.DataValue{
		ua.AttributeIDNodeClass:     server.DataValueFromValue(uint32(ua.NodeClassObject)),
		ua.AttributeIDBrowseName:    server.DataValueFromValue(&ua.QualifiedName{NamespaceIndex: s.ns.ID(), Name: name}),
		ua.AttributeIDDisplayName:   server.DataValueFromValue(&ua.LocalizedText{EncodingMask: ua.LocalizedTextText, Text: name}),
		ua.AttributeIDDescription:   server.DataValueFromValue(&ua.LocalizedText{EncodingMask: ua.LocalizedTextText, Text: name}),
		ua.AttributeIDEventNotifier: server.DataValueFromValue(byte(0)),
	}, nil, nil)
	s.ns.AddNode(n)
	return n
}

// build makes the folders and variables: OpenEdge/<site>/<area>/<line>/<machine>/<measure>.
func (s *Server) build() {
	root := s.folder("OpenEdge", "OpenEdge")
	ns0, _ := s.lib.Namespace(0)
	ns0.Objects().AddRef(root, id.Organizes, true)
	folders := map[string]*server.Node{"OpenEdge": root}
	for i := range s.cfg.Points {
		p := s.cfg.Points[i]
		if len(p.Path) == 0 {
			continue
		}
		parent, prefix := root, "OpenEdge"
		for _, seg := range p.Path[:len(p.Path)-1] {
			prefix += "/" + seg
			f, ok := folders[prefix]
			if !ok {
				f = s.folder(prefix, seg)
				parent.AddRef(f, id.Organizes, true)
				folders[prefix] = f
			}
			parent = f
		}
		nodeID := ua.NewStringNodeID(s.ns.ID(), prefix+"/"+p.Path[len(p.Path)-1])
		v := s.variable(nodeID, &p)
		parent.AddRef(v, id.Organizes, true)
		s.mu.Lock()
		s.byKey[p.Key] = nodeID
		s.points[nodeID.String()] = &p
		s.mu.Unlock()
	}
}

func (s *Server) variable(nodeID *ua.NodeID, p *Point) *server.Node {
	name := p.Path[len(p.Path)-1]
	access := byte(ua.AccessLevelTypeCurrentRead)
	if p.Writable && s.cfg.AllowWrites {
		access |= byte(ua.AccessLevelTypeCurrentWrite)
	}
	desc := p.Description
	if p.Unit != "" {
		desc = strings.TrimSpace(desc + " [" + p.Unit + "]")
	}
	key, typ := p.Key, p.DataType
	n := server.NewNode(nodeID, map[ua.AttributeID]*ua.DataValue{
		ua.AttributeIDNodeClass:       server.DataValueFromValue(uint32(ua.NodeClassVariable)),
		ua.AttributeIDBrowseName:      server.DataValueFromValue(&ua.QualifiedName{NamespaceIndex: s.ns.ID(), Name: name}),
		ua.AttributeIDDisplayName:     server.DataValueFromValue(&ua.LocalizedText{EncodingMask: ua.LocalizedTextText, Text: name}),
		ua.AttributeIDDescription:     server.DataValueFromValue(&ua.LocalizedText{EncodingMask: ua.LocalizedTextText, Text: desc}),
		ua.AttributeIDDataType:        server.DataValueFromValue(ua.NewNumericExpandedNodeID(0, dataTypeOf(p.DataType))),
		ua.AttributeIDValueRank:       server.DataValueFromValue(int32(-1)),
		ua.AttributeIDAccessLevel:     server.DataValueFromValue(access),
		ua.AttributeIDUserAccessLevel: server.DataValueFromValue(access),
		ua.AttributeIDHistorizing:     server.DataValueFromValue(false),
	}, nil, func() *ua.DataValue {
		s.count(func(st *Stats) { st.Reads++ })
		return dataValue(typ, s.cfg.Backend.Value(key))
	})
	s.ns.AddNode(n)
	return n
}

// dataValue is a live value as OPC UA carries it: the value in the node's
// type, its quality as a status code, the time it was measured.
func dataValue(typ string, v Value) *ua.DataValue {
	dv := &ua.DataValue{
		EncodingMask:    ua.DataValueServerTimestamp | ua.DataValueStatusCode,
		ServerTimestamp: time.Now(),
		Status:          ua.StatusBadWaitingForInitialData,
	}
	if !v.OK {
		return dv
	}
	variant, err := ua.NewVariant(convert(typ, v.V))
	if err != nil {
		dv.Status = ua.StatusBadTypeMismatch
		return dv
	}
	dv.Value = variant
	dv.EncodingMask |= ua.DataValueValue
	switch v.Quality {
	case 0:
		dv.Status = ua.StatusGood
	case 1:
		dv.Status = ua.StatusUncertainLastUsableValue
	default:
		dv.Status = ua.StatusBadNoCommunication
	}
	if !v.At.IsZero() {
		dv.SourceTimestamp = v.At
		dv.EncodingMask |= ua.DataValueSourceTimestamp
	}
	return dv
}

// convert puts a platform value (a number, a bool or a string, as JSON
// decodes it) in the node's type.
func convert(typ string, v interface{}) interface{} {
	f, isNum := number(v)
	switch strings.ToUpper(typ) {
	case "BOOL":
		if b, ok := v.(bool); ok {
			return b
		}
		return isNum && f != 0
	case "INT", "DINT":
		if !isNum || math.IsNaN(f) || f > math.MaxInt32 || f < math.MinInt32 {
			return int32(0)
		}
		return int32(math.Round(f))
	case "STRING":
		if s, ok := v.(string); ok {
			return s
		}
		return fmt.Sprint(v)
	}
	if !isNum {
		return 0.0
	}
	return f
}

func number(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint32:
		return float64(x), true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	}
	return 0, false
}

// ---------------------------------------------------------------------------
// Write
// ---------------------------------------------------------------------------

// writeValue reads a written variant as the platform value of a point.
func writeValue(p *Point, v *ua.Variant) (interface{}, ua.StatusCode) {
	if v == nil {
		return nil, ua.StatusBadTypeMismatch
	}
	raw := v.Value()
	switch strings.ToUpper(p.DataType) {
	case "BOOL":
		if b, ok := raw.(bool); ok {
			return b, ua.StatusOK
		}
		return nil, ua.StatusBadTypeMismatch
	case "STRING":
		if str, ok := raw.(string); ok {
			return str, ua.StatusOK
		}
		return nil, ua.StatusBadTypeMismatch
	}
	if _, isBool := raw.(bool); isBool {
		return nil, ua.StatusBadTypeMismatch
	}
	if _, isString := raw.(string); isString {
		return nil, ua.StatusBadTypeMismatch
	}
	f, ok := numberOf(raw)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
		return nil, ua.StatusBadTypeMismatch
	}
	if t := strings.ToUpper(p.DataType); (t == "INT" || t == "DINT") && f != math.Trunc(f) {
		return nil, ua.StatusBadOutOfRange
	}
	return f, ua.StatusOK
}

func numberOf(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case int8:
		return float64(x), true
	case uint8:
		return float64(x), true
	case int16:
		return float64(x), true
	case uint16:
		return float64(x), true
	case uint64:
		return float64(x), true
	}
	return number(v)
}

// write is the Write service: each value goes to the platform, which
// checks it like any other write (interlocks, scaling, audit). Nothing is
// stored in the node: the value read back is the platform's.
func (s *Server) write(sc *uasc.SecureChannel, r ua.Request, _ uint32) (ua.Response, error) {
	req, ok := r.(*ua.WriteRequest)
	if !ok {
		return nil, ua.StatusBadRequestTypeInvalid
	}
	user, canWrite := s.guard.sessionOf(sc, r)
	results := make([]ua.StatusCode, len(req.NodesToWrite))
	for i, w := range req.NodesToWrite {
		results[i] = s.writeOne(remoteOf(sc), user, canWrite, w)
	}
	return &ua.WriteResponse{
		ResponseHeader: &ua.ResponseHeader{Timestamp: time.Now(), RequestHandle: req.RequestHeader.RequestHandle,
			ServiceResult: ua.StatusOK, ServiceDiagnostics: &ua.DiagnosticInfo{}, StringTable: []string{},
			AdditionalHeader: ua.NewExtensionObject(nil)},
		Results:         results,
		DiagnosticInfos: []*ua.DiagnosticInfo{},
	}, nil
}

func (s *Server) writeOne(from, user string, canWrite bool, w *ua.WriteValue) ua.StatusCode {
	if w == nil || w.NodeID == nil {
		return ua.StatusBadNodeIDUnknown
	}
	node := w.NodeID.String()
	s.mu.Lock()
	p, ok := s.points[node]
	s.mu.Unlock()
	var status ua.StatusCode
	var value interface{}
	switch {
	case !ok:
		status = ua.StatusBadNodeIDUnknown
	case w.AttributeID != ua.AttributeIDValue || w.IndexRange != "":
		status = ua.StatusBadWriteNotSupported
	case !p.Writable || !s.cfg.AllowWrites:
		status = ua.StatusBadNotWritable
	case !canWrite:
		status = ua.StatusBadUserAccessDenied
	case w.Value == nil:
		status = ua.StatusBadTypeMismatch
	default:
		value, status = writeValue(p, w.Value.Value)
	}
	if status == ua.StatusOK {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := s.cfg.Backend.Write(ctx, p.Key, value, user)
		cancel()
		if err != nil {
			s.cfg.Logf("[OPCUA-SERVER] %s: write of %s by %s refused: %v", s.cfg.Name, node, user, err)
			status = ua.StatusBadUserAccessDenied
		}
	}
	result := "ok"
	if status != ua.StatusOK {
		result = status.Error()
		s.count(func(st *Stats) { st.WritesRefused++ })
	} else {
		s.count(func(st *Stats) { st.Writes++ })
	}
	s.mu.Lock()
	s.recent = append(s.recent, RequestLog{At: time.Now(), From: from, User: user, Service: "write", Node: node, Result: result})
	if len(s.recent) > maxRecent {
		s.recent = s.recent[len(s.recent)-maxRecent:]
	}
	s.mu.Unlock()
	return status
}
