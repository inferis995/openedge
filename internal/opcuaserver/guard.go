package opcuaserver

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/gopcua/opcua/id"
	"github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"
	"github.com/gopcua/opcua/uapolicy"
	"github.com/gopcua/opcua/uasc"
	"golang.org/x/time/rate"
)

// The session guard.
//
// gopcua's server (v0.9.4) carries the protocol — secure channels, the
// session handshake and its signatures, browse, read, subscriptions — but it
// leaves the decisions a server open to a plant network must make:
//
//   - ActivateSession accepts any user identity token; a user name and
//     password are never checked.
//   - The secure channel takes whatever security the client asks for in
//     OpenSecureChannel, None included, whatever endpoints are advertised.
//   - No request is tied to the channel its session was made on, and the
//     authentication token is a 31-bit number from math/rand.
//   - Write stores any value in the node; AddNodes and DeleteNodes edit the
//     address space; there is no trust list for client certificates.
//
// So every service handler is registered here, before the library's (the
// first registration of a request type wins): requests are refused unless
// they come on the secure channel that created the session, after an
// ActivateSession this guard accepted, on a channel whose security the
// configuration allows, from a client whose certificate is trusted. The
// library still does the protocol work: its session, attribute and view
// services are called behind the checks. Those three keep their server in
// an unexported field, which bindService fills (the only use of package
// unsafe here, pinned by a test to the library version in go.mod).

// errLibrary is returned when the library's internals are not those this
// guard was written against: the server refuses to start rather than run
// unguarded.
var errLibrary = errors.New("opcuaserver: the gopcua server's internals changed; update the session guard")

// bindService returns the library service T (a struct whose only field is
// srv *server.Server) bound to srv.
func bindService[T any](srv *server.Server) (*T, error) {
	t := new(T)
	v := reflect.ValueOf(t).Elem()
	if v.Kind() != reflect.Struct {
		return nil, errLibrary
	}
	f := v.FieldByName("srv")
	if !f.IsValid() || f.Type() != reflect.TypeOf(srv) {
		return nil, errLibrary
	}
	reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem().Set(reflect.ValueOf(srv))
	return t, nil
}

// channelSecurity reads a secure channel's negotiated security and the
// client certificate it was opened with (unexported in uasc).
func channelSecurity(sc *uasc.SecureChannel) (ua.MessageSecurityMode, string, []byte, error) {
	if sc == nil {
		return 0, "", nil, errLibrary
	}
	f := reflect.ValueOf(sc).Elem().FieldByName("cfg")
	if !f.IsValid() || f.Type() != reflect.TypeOf((*uasc.Config)(nil)) {
		return 0, "", nil, errLibrary
	}
	cfg := reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem().Interface().(*uasc.Config)
	if cfg == nil {
		return 0, "", nil, errLibrary
	}
	return cfg.SecurityMode, cfg.SecurityPolicyURI, cfg.RemoteCertificate, nil
}

// strongPolicies are the security policies a client may use.
// Basic128Rsa15 and Basic256 are deprecated (SHA-1) and refused.
var strongPolicies = map[string]bool{
	ua.SecurityPolicyURIBasic256Sha256:      true,
	ua.SecurityPolicyURIAes128Sha256RsaOaep: true,
	ua.SecurityPolicyURIAes256Sha256RsaPss:  true,
}

// session is what the guard knows of one session.
type session struct {
	sc        *uasc.SecureChannel
	remote    string
	nonce     []byte
	activated bool
	user      string
	canWrite  bool
	created   time.Time
	lastSeen  time.Time
	requests  uint64
	limiter   *rate.Limiter
	policy    string
}

// SessionInfo is a session as the status shows it.
type SessionInfo struct {
	User     string    `json:"user"`
	Remote   string    `json:"remote"`
	Created  time.Time `json:"created"`
	LastSeen time.Time `json:"last_seen"`
	Requests uint64    `json:"requests"`
	CanWrite bool      `json:"can_write"`
}

type guard struct {
	srv *Server
	lib *server.Server

	sessionSvc *server.SessionService
	attrSvc    *server.AttributeService
	viewSvc    *server.ViewService

	mu       sync.Mutex
	sessions map[string]*session
	failures map[string][]time.Time // by user and by remote IP
	creates  *rate.Limiter
}

// checkLibrary verifies, before anything is served, that the channel
// internals the guard reads are there: a library that changed refuses to
// serve rather than serve unguarded.
func checkLibrary() error {
	f, ok := reflect.TypeOf(uasc.SecureChannel{}).FieldByName("cfg")
	if !ok || f.Type != reflect.TypeOf((*uasc.Config)(nil)) {
		return errLibrary
	}
	return nil
}

func newGuard(s *Server, lib *server.Server) (*guard, error) {
	if err := checkLibrary(); err != nil {
		return nil, err
	}
	g := &guard{srv: s, lib: lib, sessions: map[string]*session{}, failures: map[string][]time.Time{},
		creates: rate.NewLimiter(5, 10)}
	var err error
	if g.sessionSvc, err = bindService[server.SessionService](lib); err != nil {
		return nil, err
	}
	if g.attrSvc, err = bindService[server.AttributeService](lib); err != nil {
		return nil, err
	}
	if g.viewSvc, err = bindService[server.ViewService](lib); err != nil {
		return nil, err
	}
	g.register()
	return g, nil
}

func refuse(server.Handler) server.Handler {
	return func(*uasc.SecureChannel, ua.Request, uint32) (ua.Response, error) {
		return nil, ua.StatusBadServiceUnsupported
	}
}

// register puts the guard in front of every service.
func (g *guard) register() {
	l := g.lib
	l.RegisterHandler(id.CreateSessionRequest_Encoding_DefaultBinary, g.createSession)
	l.RegisterHandler(id.ActivateSessionRequest_Encoding_DefaultBinary, g.activateSession)
	l.RegisterHandler(id.CloseSessionRequest_Encoding_DefaultBinary, g.closeSession)

	// Read-only services of an activated session, done by the library.
	for typ, h := range map[uint16]server.Handler{
		id.CancelRequest_Encoding_DefaultBinary:                        g.sessionSvc.Cancel,
		id.BrowseRequest_Encoding_DefaultBinary:                        g.viewSvc.Browse,
		id.BrowseNextRequest_Encoding_DefaultBinary:                    g.viewSvc.BrowseNext,
		id.TranslateBrowsePathsToNodeIDsRequest_Encoding_DefaultBinary: g.viewSvc.TranslateBrowsePathsToNodeIDs,
		id.RegisterNodesRequest_Encoding_DefaultBinary:                 g.viewSvc.RegisterNodes,
		id.UnregisterNodesRequest_Encoding_DefaultBinary:               g.viewSvc.UnregisterNodes,
		id.ReadRequest_Encoding_DefaultBinary:                          g.attrSvc.Read,
	} {
		l.RegisterHandler(typ, g.activated(h))
	}
	// Subscriptions: the library's, once Start made them, on subscriptions
	// of the session's own.
	l.RegisterHandler(id.CreateSubscriptionRequest_Encoding_DefaultBinary, g.activated(g.sub(func(s *server.SubscriptionService) server.Handler { return s.CreateSubscription })))
	l.RegisterHandler(id.PublishRequest_Encoding_DefaultBinary, g.activated(g.sub(func(s *server.SubscriptionService) server.Handler { return s.Publish })))
	l.RegisterHandler(id.RepublishRequest_Encoding_DefaultBinary, g.activated(g.owned(g.sub(func(s *server.SubscriptionService) server.Handler { return s.Republish }))))
	l.RegisterHandler(id.ModifySubscriptionRequest_Encoding_DefaultBinary, g.activated(g.owned(g.sub(func(s *server.SubscriptionService) server.Handler { return s.ModifySubscription }))))
	l.RegisterHandler(id.SetPublishingModeRequest_Encoding_DefaultBinary, g.activated(g.owned(g.sub(func(s *server.SubscriptionService) server.Handler { return s.SetPublishingMode }))))
	l.RegisterHandler(id.DeleteSubscriptionsRequest_Encoding_DefaultBinary, g.activated(g.owned(g.sub(func(s *server.SubscriptionService) server.Handler { return s.DeleteSubscriptions }))))
	l.RegisterHandler(id.CreateMonitoredItemsRequest_Encoding_DefaultBinary, g.activated(g.owned(g.items(func(s *server.MonitoredItemService) server.Handler { return s.CreateMonitoredItems }))))
	l.RegisterHandler(id.ModifyMonitoredItemsRequest_Encoding_DefaultBinary, g.activated(g.owned(g.items(func(s *server.MonitoredItemService) server.Handler { return s.ModifyMonitoredItems }))))
	l.RegisterHandler(id.SetMonitoringModeRequest_Encoding_DefaultBinary, g.activated(g.owned(g.items(func(s *server.MonitoredItemService) server.Handler { return s.SetMonitoringMode }))))
	l.RegisterHandler(id.SetTriggeringRequest_Encoding_DefaultBinary, g.activated(g.owned(g.items(func(s *server.MonitoredItemService) server.Handler { return s.SetTriggering }))))
	l.RegisterHandler(id.DeleteMonitoredItemsRequest_Encoding_DefaultBinary, g.activated(g.owned(g.items(func(s *server.MonitoredItemService) server.Handler { return s.DeleteMonitoredItems }))))

	// Write goes to the platform, not into the node.
	l.RegisterHandler(id.WriteRequest_Encoding_DefaultBinary, g.activated(g.srv.write))

	// Nothing edits the address space, calls methods, reads or edits
	// history, queries, moves subscriptions or registers servers.
	for _, typ := range []uint16{
		id.AddNodesRequest_Encoding_DefaultBinary, id.AddReferencesRequest_Encoding_DefaultBinary,
		id.DeleteNodesRequest_Encoding_DefaultBinary, id.DeleteReferencesRequest_Encoding_DefaultBinary,
		id.CallRequest_Encoding_DefaultBinary, id.HistoryReadRequest_Encoding_DefaultBinary,
		id.HistoryUpdateRequest_Encoding_DefaultBinary, id.QueryFirstRequest_Encoding_DefaultBinary,
		id.QueryNextRequest_Encoding_DefaultBinary, id.TransferSubscriptionsRequest_Encoding_DefaultBinary,
		id.RegisterServerRequest_Encoding_DefaultBinary, id.RegisterServer2Request_Encoding_DefaultBinary,
	} {
		l.RegisterHandler(typ, refuse(nil))
	}
}

func (g *guard) sub(pick func(*server.SubscriptionService) server.Handler) server.Handler {
	return func(sc *uasc.SecureChannel, r ua.Request, reqID uint32) (ua.Response, error) {
		if g.lib.SubscriptionService == nil {
			return nil, ua.StatusBadInternalError
		}
		return pick(g.lib.SubscriptionService)(sc, r, reqID)
	}
}

func (g *guard) items(pick func(*server.MonitoredItemService) server.Handler) server.Handler {
	return func(sc *uasc.SecureChannel, r ua.Request, reqID uint32) (ua.Response, error) {
		if g.lib.MonitoredItemService == nil {
			return nil, ua.StatusBadInternalError
		}
		return pick(g.lib.MonitoredItemService)(sc, r, reqID)
	}
}

func tokenKey(hdr *ua.RequestHeader) string {
	if hdr == nil || hdr.AuthenticationToken == nil {
		return ""
	}
	return hdr.AuthenticationToken.String()
}

// lookup is the session a request names, made on this channel.
func (g *guard) lookup(sc *uasc.SecureChannel, r ua.Request) (*session, bool) {
	k := tokenKey(r.Header())
	g.mu.Lock()
	defer g.mu.Unlock()
	s, ok := g.sessions[k]
	if !ok || s.sc != sc {
		return nil, false
	}
	return s, true
}

// activated lets a request through only on an activated session of this
// channel, within the session's request budget.
func (g *guard) activated(h server.Handler) server.Handler {
	return func(sc *uasc.SecureChannel, r ua.Request, reqID uint32) (ua.Response, error) {
		s, ok := g.lookup(sc, r)
		if !ok {
			return nil, ua.StatusBadSessionIDInvalid
		}
		g.mu.Lock()
		active := s.activated
		s.lastSeen = time.Now()
		s.requests++
		allowed := s.limiter.Allow()
		g.mu.Unlock()
		if !active {
			return nil, ua.StatusBadSessionNotActivated
		}
		if !allowed {
			g.srv.count(func(st *Stats) { st.RateLimited++ })
			return nil, ua.StatusBadTooManyOperations
		}
		return h(sc, r, reqID)
	}
}

// subscriptionIDs are the subscriptions a request acts on.
func subscriptionIDs(r ua.Request) []uint32 {
	switch x := r.(type) {
	case *ua.RepublishRequest:
		return []uint32{x.SubscriptionID}
	case *ua.ModifySubscriptionRequest:
		return []uint32{x.SubscriptionID}
	case *ua.SetPublishingModeRequest:
		return x.SubscriptionIDs
	case *ua.DeleteSubscriptionsRequest:
		return x.SubscriptionIDs
	case *ua.CreateMonitoredItemsRequest:
		return []uint32{x.SubscriptionID}
	case *ua.ModifyMonitoredItemsRequest:
		return []uint32{x.SubscriptionID}
	case *ua.SetMonitoringModeRequest:
		return []uint32{x.SubscriptionID}
	case *ua.SetTriggeringRequest:
		return []uint32{x.SubscriptionID}
	case *ua.DeleteMonitoredItemsRequest:
		return []uint32{x.SubscriptionID}
	}
	return nil
}

// owned refuses a request on a subscription of another session.
func (g *guard) owned(h server.Handler) server.Handler {
	return func(sc *uasc.SecureChannel, r ua.Request, reqID uint32) (ua.Response, error) {
		tok := r.Header().AuthenticationToken
		subs := g.lib.SubscriptionService
		if subs == nil {
			return nil, ua.StatusBadInternalError
		}
		subs.Mu.Lock()
		for _, sid := range subscriptionIDs(r) {
			sub, ok := subs.Subs[sid]
			if ok && (sub.Session == nil || sub.Session.AuthTokenID == nil || sub.Session.AuthTokenID.String() != tok.String()) {
				subs.Mu.Unlock()
				return nil, ua.StatusBadSubscriptionIDInvalid
			}
		}
		subs.Mu.Unlock()
		return h(sc, r, reqID)
	}
}

// ownedSubscriptions are the subscriptions of the session with token k.
func (g *guard) ownedSubscriptions(k string) []uint32 {
	subs := g.lib.SubscriptionService
	if subs == nil {
		return nil
	}
	subs.Mu.Lock()
	defer subs.Mu.Unlock()
	var out []uint32
	for sid, sub := range subs.Subs {
		if sub.Session != nil && sub.Session.AuthTokenID != nil && sub.Session.AuthTokenID.String() == k {
			out = append(out, sid)
		}
	}
	return out
}

// checkChannel refuses a channel whose security the configuration does not
// allow, and a client certificate that is not trusted.
func (g *guard) checkChannel(sc *uasc.SecureChannel, sessionCert []byte) (string, error) {
	mode, policy, channelCert, err := channelSecurity(sc)
	if err != nil {
		return "", err
	}
	if mode == ua.MessageSecurityModeNone || policy == ua.SecurityPolicyURINone {
		if !g.srv.cfg.AllowNone {
			return "", ua.StatusBadSecurityModeRejected
		}
		return ua.SecurityPolicyURINone, nil
	}
	if mode != ua.MessageSecurityModeSignAndEncrypt {
		return "", ua.StatusBadSecurityModeRejected
	}
	if !strongPolicies[policy] {
		return "", ua.StatusBadSecurityPolicyRejected
	}
	// The session's certificate is the channel's: ActivateSession's
	// signature then proves the client holds its key.
	if len(sessionCert) == 0 || !bytes.Equal(sessionCert, channelCert) {
		return "", ua.StatusBadCertificateInvalid
	}
	if g.srv.cfg.Trust != nil {
		if terr := g.srv.cfg.Trust.CheckClient(sessionCert); terr != nil {
			g.srv.cfg.Logf("[OPCUA-SERVER] %s: client certificate refused: %v", g.srv.cfg.Name, terr)
			return "", ua.StatusBadCertificateUntrusted
		}
	}
	return policy, nil
}

func (g *guard) createSession(sc *uasc.SecureChannel, r ua.Request, reqID uint32) (ua.Response, error) {
	req, ok := r.(*ua.CreateSessionRequest)
	if !ok {
		return nil, ua.StatusBadRequestTypeInvalid
	}
	if !g.creates.Allow() {
		g.srv.count(func(st *Stats) { st.RateLimited++ })
		return nil, ua.StatusBadTooManySessions
	}
	policy, err := g.checkChannel(sc, req.ClientCertificate)
	if err != nil {
		g.srv.logRequest(remoteOf(sc), "", "create-session", err.Error())
		return nil, err
	}
	g.expire()
	g.mu.Lock()
	full := len(g.sessions) >= g.srv.cfg.MaxSessions
	g.mu.Unlock()
	if full {
		return nil, ua.StatusBadTooManySessions
	}
	resp, err := g.sessionSvc.CreateSession(sc, r, reqID)
	if err != nil {
		return resp, err
	}
	cs, ok := resp.(*ua.CreateSessionResponse)
	if !ok || cs.AuthenticationToken == nil {
		return resp, err
	}
	now := time.Now()
	g.mu.Lock()
	g.sessions[cs.AuthenticationToken.String()] = &session{sc: sc, remote: remoteOf(sc), nonce: cs.ServerNonce,
		created: now, lastSeen: now, policy: policy,
		limiter: rate.NewLimiter(rate.Limit(g.srv.cfg.RequestsPerSecond), int(2*g.srv.cfg.RequestsPerSecond)+1)}
	g.mu.Unlock()
	return resp, nil
}

func remoteOf(sc *uasc.SecureChannel) string {
	if sc == nil || sc.RemoteAddr() == nil {
		return ""
	}
	return sc.RemoteAddr().String()
}

// userOf decides who a user identity token is: a user of the endpoint
// (name and password), or anonymous where allowed.
func (g *guard) userOf(s *session, tok *ua.ExtensionObject) (user string, canWrite bool, err error) {
	var value interface{}
	if tok != nil {
		value = tok.Value
	}
	switch t := value.(type) {
	case nil, *ua.AnonymousIdentityToken:
		if !g.srv.cfg.AllowAnonymous {
			return "", false, ua.StatusBadIdentityTokenRejected
		}
		return "anonymous", false, nil
	case *ua.UserNameIdentityToken:
		password, perr := g.password(s, t)
		if perr != nil {
			return "", false, perr
		}
		host := s.remote
		if i := strings.LastIndex(host, ":"); i > 0 {
			host = host[:i]
		}
		if g.locked("user:"+t.UserName) || g.locked("ip:"+host) {
			return "", false, ua.StatusBadUserAccessDenied
		}
		if g.srv.cfg.Auth == nil {
			return "", false, ua.StatusBadIdentityTokenRejected
		}
		w, aerr := g.srv.cfg.Auth.Authenticate(context.Background(), t.UserName, password)
		if aerr != nil {
			g.fail("user:"+t.UserName, "ip:"+host)
			return "", false, ua.StatusBadUserAccessDenied
		}
		return t.UserName, w, nil
	}
	return "", false, ua.StatusBadIdentityTokenRejected
}

// password decrypts a user name token's password: RSA-OAEP with the
// server's key, the length first and the session's nonce last (Part 4,
// 7.36.3). A password in clear is taken only on a None channel of a lab
// endpoint (AllowNone), where nothing is protected anyway.
func (g *guard) password(s *session, t *ua.UserNameIdentityToken) (string, error) {
	if t.EncryptionAlgorithm == "" {
		if s.policy == ua.SecurityPolicyURINone && g.srv.cfg.AllowNone {
			return string(t.Password), nil // lab only: None was chosen knowingly
		}
		return "", ua.StatusBadIdentityTokenInvalid
	}
	policy := s.policy
	if policy == ua.SecurityPolicyURINone || policy == "" {
		policy = ua.SecurityPolicyURIBasic256Sha256
	}
	enc, err := uapolicy.Asymmetric(policy, g.srv.cfg.Identity.Key, nil)
	if err != nil {
		return "", ua.StatusBadIdentityTokenInvalid
	}
	plain, err := enc.Decrypt(t.Password)
	if err != nil || len(plain) < 4 {
		return "", ua.StatusBadIdentityTokenInvalid
	}
	n := int(binary.LittleEndian.Uint32(plain))
	if n < len(s.nonce) || 4+n > len(plain) {
		return "", ua.StatusBadIdentityTokenInvalid
	}
	body := plain[4 : 4+n]
	if !bytes.Equal(body[len(body)-len(s.nonce):], s.nonce) {
		return "", ua.StatusBadIdentityTokenInvalid
	}
	return string(body[:len(body)-len(s.nonce)]), nil
}

// Failed logins: five for a user, or twenty from an address, in fifteen
// minutes lock them out for the rest of the window.
const (
	lockWindow      = 15 * time.Minute
	userFailures    = 5
	addressFailures = 20
)

func (g *guard) fail(keys ...string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	for _, k := range keys {
		g.failures[k] = append(g.failures[k], now)
	}
	g.srv.count(func(st *Stats) { st.LoginFailures++ })
}

func (g *guard) locked(k string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	cut := time.Now().Add(-lockWindow)
	var recent []time.Time
	for _, t := range g.failures[k] {
		if t.After(cut) {
			recent = append(recent, t)
		}
	}
	if len(recent) == 0 {
		delete(g.failures, k)
		return false
	}
	g.failures[k] = recent
	limit := userFailures
	if strings.HasPrefix(k, "ip:") {
		limit = addressFailures
	}
	return len(recent) >= limit
}

func (g *guard) activateSession(sc *uasc.SecureChannel, r ua.Request, reqID uint32) (ua.Response, error) {
	req, ok := r.(*ua.ActivateSessionRequest)
	if !ok {
		return nil, ua.StatusBadRequestTypeInvalid
	}
	s, ok := g.lookup(sc, r)
	if !ok {
		return nil, ua.StatusBadSessionIDInvalid
	}
	user, canWrite, err := g.userOf(s, req.UserIdentityToken)
	if err != nil {
		g.srv.logRequest(s.remote, "", "activate-session", "refused: "+err.Error())
		return nil, err
	}
	// The library checks the client's signature over our certificate and
	// nonce, and issues the next nonce.
	resp, err := g.sessionSvc.ActivateSession(sc, r, reqID)
	if err != nil {
		g.srv.logRequest(s.remote, user, "activate-session", "refused: "+err.Error())
		return resp, err
	}
	as, ok := resp.(*ua.ActivateSessionResponse)
	if !ok {
		return resp, err
	}
	g.mu.Lock()
	s.activated, s.user, s.canWrite, s.nonce = true, user, canWrite, as.ServerNonce
	g.mu.Unlock()
	g.srv.logRequest(s.remote, user, "activate-session", "ok")
	return resp, nil
}

func (g *guard) closeSession(sc *uasc.SecureChannel, r ua.Request, reqID uint32) (ua.Response, error) {
	if _, ok := g.lookup(sc, r); !ok {
		return nil, ua.StatusBadSessionIDInvalid
	}
	k := tokenKey(r.Header())
	g.drop(k)
	return g.sessionSvc.CloseSession(sc, r, reqID)
}

// drop forgets a session and ends its subscriptions.
func (g *guard) drop(k string) {
	g.mu.Lock()
	delete(g.sessions, k)
	g.mu.Unlock()
	if g.lib.SubscriptionService != nil {
		for _, sid := range g.ownedSubscriptions(k) {
			g.lib.SubscriptionService.DeleteSubscription(sid)
		}
	}
}

// sessionIdle is how long a session lives without a request (a client that
// vanished without closing).
const sessionIdle = 30 * time.Minute

// expire closes the sessions nobody used for a while, and those never
// activated after a minute.
func (g *guard) expire() {
	now := time.Now()
	var stale []string
	g.mu.Lock()
	for k, s := range g.sessions {
		if now.Sub(s.lastSeen) > sessionIdle || (!s.activated && now.Sub(s.created) > time.Minute) {
			stale = append(stale, k)
		}
	}
	g.mu.Unlock()
	for _, k := range stale {
		g.dropAndClose(k)
	}
}

func (g *guard) dropAndClose(k string) {
	g.mu.Lock()
	s, ok := g.sessions[k]
	g.mu.Unlock()
	if !ok {
		return
	}
	g.drop(k)
	tok, err := ua.ParseNodeID(k)
	if err != nil {
		return
	}
	_, _ = g.sessionSvc.CloseSession(s.sc, &ua.CloseSessionRequest{
		RequestHeader: &ua.RequestHeader{AuthenticationToken: tok, Timestamp: time.Now()}}, 0)
}

// sessionOf is the activated session of a request (for Write).
func (g *guard) sessionOf(sc *uasc.SecureChannel, r ua.Request) (user string, canWrite bool) {
	s, ok := g.lookup(sc, r)
	if !ok {
		return "", false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return s.user, s.canWrite
}

func (g *guard) list() []SessionInfo {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]SessionInfo, 0, len(g.sessions))
	for _, s := range g.sessions {
		if !s.activated {
			continue
		}
		out = append(out, SessionInfo{User: s.user, Remote: s.remote, Created: s.created, LastSeen: s.lastSeen,
			Requests: s.requests, CanWrite: s.canWrite})
	}
	return out
}

// String is for logs.
func (s *session) String() string { return fmt.Sprintf("%s@%s", s.user, s.remote) }
