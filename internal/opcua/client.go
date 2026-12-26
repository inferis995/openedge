package opcua

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gopcua/opcua"
	"github.com/gopcua/opcua/id"
	"github.com/gopcua/opcua/ua"
)

const (
	// atOnce is how many points go in a request to a server that sets no
	// limit.
	atOnce = 1000
	// sessionTimeout is how long the server keeps the session of a client
	// that went silent.
	sessionTimeout = time.Minute
	// publishTimeout is how long a request for notifications can wait at the
	// server. It is the only request that waits: Config.Timeout is of the
	// others.
	publishTimeout = 2 * time.Minute
)

// Client is one session with a server. It is not mended when it breaks: Lost
// is closed, and whoever uses it opens another one, asks for every value again
// and makes its subscriptions again. After a restart the server's namespaces
// may have other numbers, its nodes other types: nothing of the old session is
// carried over.
type Client struct {
	cfg Config
	ua  *opcua.Client

	maxRead, maxBrowse, maxMonitor atomic.Int32

	lost   chan struct{}
	once   sync.Once
	cause  error         // why, once lost is closed
	closed chan struct{} // the connection has been let go of
	check  chan struct{}

	mu    sync.Mutex
	subs  map[uint32]*Subscription
	added chan struct{} // there is a subscription to publish for
	types map[string]ua.TypeID
}

// ErrClosed is the end of a session closed on purpose.
var ErrClosed = errors.New("the session is closed")

// Connect opens a session: it takes at most three times the configured
// timeout, since it is made of several requests.
func Connect(ctx context.Context, cfg *Config) (*Client, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*cfg.Timeout)
	defer cancel()
	if cfg.Cert != "" {
		own, err := ParseIdentityPEM([]byte(cfg.Cert), []byte(cfg.Key))
		if err != nil {
			return nil, err
		}
		cfg.Identity = own
	}
	// The endpoint decides the security: its policy, mode and server
	// certificate, and the PolicyID the user token must carry.
	endpoints, err := opcua.GetEndpoints(ctx, cfg.Endpoint, cfg.dialOptions()...)
	if err != nil {
		return nil, fmt.Errorf("reading the endpoints of %s: %w", cfg.Endpoint, explain(cfg, err))
	}
	ep, err := chooseEndpoint(endpoints, cfg.SecurityMode, cfg.SecurityPolicy, cfg.AuthMode)
	if err != nil {
		return nil, err
	}
	log.Printf("Using endpoint %s, %s, %s (level %d)", ep.EndpointURL, ep.SecurityMode,
		strings.TrimPrefix(ep.SecurityPolicyURI, ua.SecurityPolicyURIPrefix), ep.SecurityLevel)
	if err = CheckServerCertificate(cfg, ep); err != nil {
		return nil, err
	}
	opts, err := sessionOptions(cfg, ep)
	if err != nil {
		return nil, err
	}
	c := &Client{cfg: *cfg, lost: make(chan struct{}), closed: make(chan struct{}), check: make(chan struct{}, 1), added: make(chan struct{}, 1),
		subs: map[uint32]*Subscription{}, types: map[string]ua.TypeID{}}
	opts = append(append(cfg.dialOptions(), opts...),
		opcua.AutoReconnect(false),
		opcua.RequestTimeout(publishTimeout),
		opcua.SessionTimeout(sessionTimeout),
		opcua.SessionName(orDefault(cfg.SessionName, "OpenEdge")),
		opcua.ApplicationName("OpenEdge"),
		// The library noticed something about the connection: whether it still
		// works is found out by using it.
		opcua.StateChangedFunc(func(opcua.ConnState) {
			select {
			case c.check <- struct{}{}:
			default:
			}
		}))
	if c.ua, err = opcua.NewClient(cfg.Endpoint, opts...); err != nil {
		return nil, err
	}
	if err := c.ua.Connect(ctx); err != nil {
		return nil, fmt.Errorf("opening a session with %s: %w", cfg.Endpoint, explain(cfg, err))
	}
	if err := c.readLimits(ctx); err != nil {
		c.Close()
		return nil, err
	}
	every := cfg.Timeout
	if s := c.ua.Session(); s != nil && s.RevisedTimeout() > 0 {
		every = min(every, s.RevisedTimeout()/3)
	}
	go c.watch(every) //nolint:gosec // as long as the session, not as ctx
	go c.publish()    //nolint:gosec // the same
	return c, nil
}

// explain adds what to do to the refusals that people meet on the first
// connection.
func explain(cfg *Config, err error) error {
	var code ua.StatusCode
	errors.As(err, &code)
	switch code {
	case ua.StatusBadUserAccessDenied, ua.StatusBadIdentityTokenRejected, ua.StatusBadIdentityTokenInvalid:
		if cfg.AuthMode == "Anonymous" {
			return fmt.Errorf("the server does not accept anonymous users: %w", statusError(code))
		}
		return fmt.Errorf("the server refuses the user %q: %w", cfg.Username, statusError(code))
	case ua.StatusBadSecurityChecksFailed, ua.StatusBadCertificateUntrusted, ua.StatusBadCertificateInvalid, ua.StatusBadCertificateURIInvalid:
		return fmt.Errorf("the server does not accept this client's certificate, thumbprint %s: it has to be added to the ones it trusts: %w",
			cfg.Identity.Thumbprint(), statusError(code))
	case 0:
		if errors.Is(err, context.DeadlineExceeded) {
			return errors.New("it does not answer")
		}
		if errors.Is(err, io.EOF) && cfg.Identity != nil {
			return fmt.Errorf("the server closed the connection: it may have to be told to trust this client's certificate, thumbprint %s",
				cfg.Identity.Thumbprint())
		}
		return err
	}
	return statusError(code)
}

// readLimits asks how many things the server does in one request.
func (c *Client) readLimits(ctx context.Context) error {
	limits := []struct {
		id uint32
		to *atomic.Int32
	}{{id.Server_ServerCapabilities_OperationLimits_MaxNodesPerRead, &c.maxRead},
		{id.Server_ServerCapabilities_OperationLimits_MaxNodesPerBrowse, &c.maxBrowse},
		{id.Server_ServerCapabilities_OperationLimits_MaxMonitoredItemsPerCall, &c.maxMonitor}}
	nodes := make([]*ua.ReadValueID, len(limits))
	for i, l := range limits {
		l.to.Store(atOnce)
		nodes[i] = &ua.ReadValueID{NodeID: ua.NewNumericNodeID(0, l.id), AttributeID: ua.AttributeIDValue}
	}
	values, err := c.read(ctx, nodes, 0)
	if err != nil {
		return err
	}
	for i, l := range limits {
		if v := values[i].Value; v != nil && v.Type() == ua.TypeIDUint32 && v.Uint() > 0 {
			l.to.Store(int32(min(v.Uint(), atOnce))) //nolint:gosec // at most atOnce
		}
	}
	return nil
}

// Close ends the session.
func (c *Client) Close() {
	c.end(ErrClosed)
	select {
	case <-c.closed:
	case <-time.After(3 * time.Second):
	}
}

// Lost is closed when the session is over; Err says why.
func (c *Client) Lost() <-chan struct{} { return c.lost }

// Err is why the session is over, nil while it is not.
func (c *Client) Err() error {
	select {
	case <-c.lost:
		return c.cause
	default:
		return nil
	}
}

// end is the end of the session, for whatever cause. The server is told, if it
// still listens: some allow only a few sessions, and keep the ones left open.
func (c *Client) end(cause error) {
	c.once.Do(func() {
		c.cause = cause
		close(c.lost)
		go func() {
			defer close(c.closed)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = c.ua.Close(ctx)
		}()
	})
}

// watch asks the server for its state now and then, whatever else is going on:
// a connection that died without a word is found out, and a session in which
// nothing is read does not expire.
func (c *Client) watch(every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-c.lost:
			return
		case <-c.check:
		case <-t.C:
		}
		_ = c.Ping(context.Background())
		c.endSilent()
	}
}

func serverState() *ua.ReadRequest {
	return &ua.ReadRequest{TimestampsToReturn: ua.TimestampsToReturnNeither, NodesToRead: []*ua.ReadValueID{{
		NodeID: ua.NewNumericNodeID(0, id.Server_ServerStatus_State), AttributeID: ua.AttributeIDValue, DataEncoding: &ua.QualifiedName{}}}}
}

// Ping asks whether the server is there.
func (c *Client) Ping(ctx context.Context) error {
	_, err := call[*ua.ReadResponse](ctx, c, serverState())
	return err
}

// send sends a request and waits for its answer, not longer than ctx: the
// library's own calls wait without a limit while a security token is renewed.
func send[T ua.Response](ctx context.Context, c *Client, req ua.Request) (T, error) {
	type answer struct {
		resp T
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		var a answer
		a.err = c.ua.Send(ctx, req, func(r ua.Response) error {
			var ok bool
			if a.resp, ok = r.(T); !ok {
				return fmt.Errorf("the server answered a %T with a %T", req, r)
			}
			return nil
		})
		done <- a
	}()
	select {
	case a := <-done:
		return a.resp, a.err
	case <-c.lost:
		return *new(T), c.cause
	case <-ctx.Done():
		return *new(T), ctx.Err()
	}
}

// call is send with the configured timeout, and with a judgement on the error:
// a refusal of the server is of this request alone, a silence or a broken
// connection is the end of the session.
func call[T ua.Response](ctx context.Context, c *Client, req ua.Request) (T, error) {
	limited, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	resp, err := send[T](limited, c, req)
	switch {
	case err == nil:
		return resp, nil
	case ctx.Err() != nil:
		return resp, ctx.Err()
	case errors.Is(err, context.DeadlineExceeded):
		err = fmt.Errorf("the server did not answer within %s", c.cfg.Timeout)
		c.end(err)
		return resp, err
	}
	return resp, c.judge(ctx, err)
}

// unreadable is an answer that arrived and could not be decoded: an array of a
// million elements, a type nobody knows.
type unreadable struct{ error }

func (c *Client) judge(ctx context.Context, err error) error {
	if c.Err() != nil {
		return c.Err()
	}
	var code ua.StatusCode
	switch {
	case errors.As(err, &code) && !sessionLost(code):
		return statusError(code)
	case code != 0:
		err = statusError(code)
	default:
		// The library does not say whether it is the connection or the answer
		// that is broken.
		limited, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
		defer cancel()
		if _, again := send[*ua.ReadResponse](limited, c, serverState()); again == nil {
			return unreadable{err}
		}
		err = fmt.Errorf("the connection to the server was lost: %w", err)
	}
	c.end(err)
	return err
}

// batches does something for n things, as many at a time as the server takes,
// and fewer when it answers that they are too many.
func batches(n int, limit *atomic.Int32, do func(from, to int) error) error {
	for from := 0; from < n; {
		to := min(from+int(limit.Load()), n)
		err := do(from, to)
		if errors.Is(err, ua.StatusBadTooManyOperations) && to-from > 1 {
			limit.Store(int32(to-from) / 2) //nolint:gosec // at most atOnce
			continue
		}
		if err != nil {
			return err
		}
		from = to
	}
	return nil
}
