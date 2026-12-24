package siem

import (
	"bytes"
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"math/rand"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/netguard"
)

// Delivery semantics (docs/modules/SIEM.md):
//
//   - at least once: an event leaves the queue only after the destination
//     took it (an HTTP 2xx, a syslog write that the connection accepted);
//     a failure keeps the batch, and it is sent again after a backoff;
//   - one sender per destination: each destination is drained under an
//     advisory lock (cluster.Exclusive) and its rows are taken FOR UPDATE
//     SKIP LOCKED, so several core-api sharing the database never send the
//     same batch at the same time;
//   - order: by queue id within a destination;
//   - backpressure: a destination's queue holds at most max_queue events;
//     beyond, new events are counted as dropped (the state says overflow)
//     until it drains below 90 %.

// MaxUDP is the largest syslog datagram sent (RFC 5426 asks receivers to
// take 2048 octets); a longer message is cut.
const MaxUDP = 2048

// Sender delivers the queues.
type Sender struct {
	DB *sql.DB
	// Guard dials (netguard.Default when nil).
	Guard *netguard.Guard
	// Hostname names this OpenEdge in the messages (os.Hostname).
	Hostname string
	Version  string
	// DrainFor bounds one drain of a destination (10 s by default).
	DrainFor time.Duration

	mu       sync.Mutex
	inFlight map[int64]bool
}

func (s *Sender) guard() *netguard.Guard {
	if s.Guard != nil {
		return s.Guard
	}
	return netguard.Default
}

func (s *Sender) hostname() string {
	if s.Hostname != "" {
		return s.Hostname
	}
	h, _ := os.Hostname()
	if h == "" {
		h = "openedge"
	}
	return h
}

// Backoff is how long to wait after n consecutive failures: 2 s doubled
// each time up to 5 minutes, ±20 % (jitter in [0, 1)).
func Backoff(n int, jitter float64) time.Duration {
	if n < 1 {
		n = 1
	}
	d := 2 * time.Second * time.Duration(math.Pow(2, float64(min(n-1, 10))))
	if d > 5*time.Minute {
		d = 5 * time.Minute
	}
	f := 0.8 + 0.4*jitter
	return time.Duration(float64(d) * f)
}

// Run drains the queues every tick until ctx ends.
func (s *Sender) Run(ctx context.Context, tick time.Duration) {
	if tick <= 0 {
		tick = time.Second
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	maint := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if time.Since(maint) > 15*time.Second {
			maint = time.Now()
			if err := s.Maintain(ctx); err != nil {
				log.Printf("[SIEM] queue maintenance: %v", err)
			}
		}
		s.Dispatch(ctx)
	}
}

// Dispatch starts a drain of every destination with events ready, each in
// its own goroutine (a slow destination does not hold up the others), at
// most one per destination in this process.
func (s *Sender) Dispatch(ctx context.Context) {
	ids, err := s.ready(ctx)
	if err != nil {
		log.Printf("[SIEM] %v", err)
		return
	}
	s.mu.Lock()
	if s.inFlight == nil {
		s.inFlight = map[int64]bool{}
	}
	for _, id := range ids {
		if s.inFlight[id] {
			continue
		}
		s.inFlight[id] = true
		go func(id int64) {
			defer func() {
				if r := recover(); r != nil {
					bg.Recovered("siem destination", r)
				}
				s.mu.Lock()
				delete(s.inFlight, id)
				s.mu.Unlock()
			}()
			dctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			if _, err := s.Drain(dctx, id); err != nil {
				log.Printf("[SIEM] destination %d: %v", id, err)
			}
		}(id)
	}
	s.mu.Unlock()
}

func (s *Sender) ready(ctx context.Context) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT d.id FROM siem_destinations d WHERE d.enabled AND d.next_attempt_at <= NOW()
		AND EXISTS (SELECT 1 FROM siem_queue q WHERE q.destination_id = d.id)`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Maintain sets and clears the overflow state of the destinations from
// their queue depth.
func (s *Sender) Maintain(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE siem_destinations d SET overflow = q.n >= d.max_queue OR (d.overflow AND q.n >= d.max_queue * 0.9)
		FROM (SELECT x.id, (SELECT count(*) FROM siem_queue WHERE destination_id = x.id) AS n FROM siem_destinations x) q
		WHERE q.id = d.id AND d.overflow IS DISTINCT FROM (q.n >= d.max_queue OR (d.overflow AND q.n >= d.max_queue * 0.9))`)
	return err
}

// DrainResult says what a drain did.
type DrainResult struct {
	Sent     int
	Rejected int
	Ran      bool
	Err      error
}

// Drain sends a destination's queue, batch after batch, until it is
// empty, a batch fails, or DrainFor passes. Only one server drains a
// destination at a time.
func (s *Sender) Drain(ctx context.Context, id int64) (DrainResult, error) {
	var res DrainResult
	ran, err := cluster.Exclusive(ctx, s.DB, "siem-destination-"+strconv.FormatInt(id, 10), func(ctx context.Context) {
		res = s.drain(ctx, id)
	})
	res.Ran = ran
	if err != nil {
		return res, err
	}
	return res, res.Err
}

func (s *Sender) drain(ctx context.Context, id int64) DrainResult {
	var res DrainResult
	st := &Store{DB: s.DB}
	d, err := st.load(ctx, id)
	if err != nil {
		res.Err = err
		return res
	}
	if !d.Enabled || d.Status.NextAttemptAt.After(time.Now()) {
		return res
	}
	limit := s.DrainFor
	if limit <= 0 {
		limit = 10 * time.Second
	}
	deadline := time.Now().Add(limit)
	c := &client{d: d, guard: s.guard(), opts: d.options(s.hostname(), s.Version)}
	defer c.close()
	for time.Now().Before(deadline) {
		n, rejected, done, err := s.batch(ctx, d, c)
		res.Sent += n
		res.Rejected += rejected
		if err != nil {
			res.Err = err
			return res
		}
		if done {
			break
		}
	}
	return res
}

// batch sends one batch in a transaction that holds its rows.
func (s *Sender) batch(ctx context.Context, d *Destination, c *client) (sent, rejected int, done bool, err error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, true, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, `SELECT q.id, q.org_id, o.name, q.uid, q.category, q.severity, q.event_time, q.payload
		FROM siem_queue q LEFT JOIN organizations o ON o.id = q.org_id WHERE q.destination_id = $1 ORDER BY q.id LIMIT $2 FOR UPDATE OF q SKIP LOCKED`,
		d.ID, d.BatchSize)
	if err != nil {
		return 0, 0, true, err
	}
	var events []Event
	for rows.Next() {
		var id int64
		var org sql.NullInt64
		var name sql.NullString
		var uid, cat string
		var sev int
		var at time.Time
		var payload []byte
		if err := rows.Scan(&id, &org, &name, &uid, &cat, &sev, &at, &payload); err != nil {
			_ = rows.Close()
			return 0, 0, true, err
		}
		events = append(events, eventOf(id, org, name, uid, cat, sev, at, payload))
	}
	if err := rows.Close(); err != nil {
		return 0, 0, true, err
	}
	if len(events) == 0 {
		return 0, 0, true, tx.Commit()
	}
	ids := make(pq.Int64Array, len(events))
	for i := range events {
		ids[i] = events[i].QueueID
	}
	start := time.Now()
	rej, serr := c.send(ctx, events)
	lat := int(time.Since(start) / time.Millisecond)
	var pe *permanentError
	var part *partialError
	switch {
	case serr == nil, errors.As(serr, &part):
	case errors.As(serr, &pe):
		// The destination refused the whole batch for good (a malformed
		// request): it is not sent again, and counted.
		rej = len(events)
	default:
		{
			fails := d.Status.ConsecutiveFailures + 1
			d.Status.ConsecutiveFailures = fails
			wait := Backoff(fails, rand.Float64()) //nolint:gosec // jitter, not security
			if _, err := tx.ExecContext(ctx, `UPDATE siem_queue SET attempts = attempts + 1 WHERE id = ANY($1)`, ids); err != nil {
				return 0, 0, true, err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE siem_destinations SET consecutive_failures = $2, next_attempt_at = NOW() + $3 * INTERVAL '1 millisecond',
				last_attempt_at = NOW(), last_error = $4, last_error_at = NOW(), last_latency_ms = $5 WHERE id = $1`,
				d.ID, fails, wait.Milliseconds(), truncate(serr.Error(), 1000), lat); err != nil {
				return 0, 0, true, err
			}
			return 0, 0, true, tx.Commit()
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM siem_queue WHERE id = ANY($1)`, ids); err != nil {
		return 0, 0, true, err
	}
	lastErr := ""
	if rej > 0 {
		lastErr = fmt.Sprintf("%d events refused by the destination", rej)
		if serr != nil {
			lastErr += ": " + serr.Error()
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE siem_destinations SET consecutive_failures = 0, next_attempt_at = NOW(), last_attempt_at = NOW(),
		last_success_at = NOW(), sent_total = sent_total + $2, rejected_total = rejected_total + $3, last_latency_ms = $4,
		last_error = CASE WHEN $5 <> '' THEN $5 ELSE last_error END, last_error_at = CASE WHEN $5 <> '' THEN NOW() ELSE last_error_at END
		WHERE id = $1`, d.ID, len(events)-rej, rej, lat, truncate(lastErr, 1000)); err != nil {
		return 0, 0, true, err
	}
	d.Status.ConsecutiveFailures = 0
	if err := tx.Commit(); err != nil {
		return 0, 0, true, err
	}
	return len(events) - rej, rej, len(events) < d.BatchSize, nil
}

// TestEvent is the synthetic event the test button sends.
func TestEvent(org *int, orgName string) Event {
	return Event{UID: fmt.Sprintf("test:%d", time.Now().UnixNano()), OrgID: org, OrgName: orgName, Category: "audit", Severity: 3,
		Time: time.Now().UTC(), Payload: map[string]interface{}{"source": "test", "event": "siem.test", "action": "siem.test", "outcome": "success",
			"username": "openedge", "details": map[string]interface{}{"note": "OpenEdge SIEM export test event"}}}
}

// Test sends one synthetic event to a destination now, outside the queue,
// and answers how long it took.
func (s *Sender) Test(ctx context.Context, d *Destination, org *int, orgName string) (time.Duration, error) {
	c := &client{d: d, guard: s.guard(), opts: d.options(s.hostname(), s.Version)}
	defer c.close()
	start := time.Now()
	rej, err := c.send(ctx, []Event{TestEvent(org, orgName)})
	if err == nil && rej > 0 {
		err = errors.New("the destination refused the test event")
	}
	return time.Since(start), err
}

// ---- transports ----------------------------------------------------------------

// permanentError is a refusal that sending again will not change.
type permanentError struct{ msg string }

func (e *permanentError) Error() string { return e.msg }

// partialError: the batch was taken but some events were refused for good.
type partialError struct{ msg string }

func (e *partialError) Error() string { return e.msg }

type client struct {
	d     *Destination
	guard *netguard.Guard
	opts  Options
	conn  net.Conn
	http  *http.Client
}

func (c *client) close() {
	if c.conn != nil {
		_ = c.conn.Close()
		c.conn = nil
	}
	if c.http != nil {
		c.http.CloseIdleConnections()
	}
}

func (c *client) tlsConfig() (*tls.Config, error) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: c.d.TLSServer}
	if cfg.ServerName == "" {
		cfg.ServerName = c.d.Host
	}
	if c.d.TLSCA != "" {
		pool, err := certPool(c.d.TLSCA)
		if err != nil {
			return nil, err
		}
		cfg.RootCAs = pool
	}
	if c.d.TLSCert != "" && c.d.tlsKey != "" {
		key, err := crypto.Decrypt(c.d.tlsKey)
		if err != nil {
			return nil, err
		}
		pair, err := tls.X509KeyPair([]byte(c.d.TLSCert), []byte(key))
		if err != nil {
			return nil, err
		}
		cfg.Certificates = []tls.Certificate{pair}
	}
	return cfg, nil
}

func (c *client) send(ctx context.Context, events []Event) (int, error) {
	switch c.d.Transport {
	case "syslog_udp":
		return 0, c.sendUDP(ctx, events)
	case "syslog_tcp", "syslog_tls":
		return 0, c.sendStream(ctx, events)
	default:
		return c.sendHTTP(ctx, events)
	}
}

func (c *client) sendUDP(ctx context.Context, events []Event) error {
	if c.conn == nil {
		conn, err := c.guard.DialContext(ctx, "udp", c.d.Addr())
		if err != nil {
			return err
		}
		c.conn = conn
	}
	for i := range events {
		msg := Format(c.d.Format, &events[i], &c.opts, true)
		if len(msg) > MaxUDP {
			msg = truncate(msg, MaxUDP)
		}
		_ = c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err := c.conn.Write([]byte(msg)); err != nil {
			_ = c.conn.Close()
			c.conn = nil
			return err
		}
	}
	return nil
}

func (c *client) dialStream(ctx context.Context) error {
	conn, err := c.guard.DialContext(ctx, "tcp", c.d.Addr())
	if err != nil {
		return err
	}
	if c.d.Transport == "syslog_tls" {
		cfg, err := c.tlsConfig()
		if err != nil {
			_ = conn.Close()
			return err
		}
		tc := tls.Client(conn, cfg)
		hctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := tc.HandshakeContext(hctx); err != nil {
			_ = conn.Close()
			return fmt.Errorf("TLS handshake: %w", err)
		}
		conn = tc
	}
	c.conn = conn
	return nil
}

// frame is a message as written on a stream: octet counting (RFC 6587
// §3.4.1, RFC 5425) or a line ending in LF.
func frame(msg, framing string) []byte {
	if framing == "lf" {
		return []byte(strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(msg) + "\n")
	}
	return []byte(strconv.Itoa(len(msg)) + " " + msg)
}

func (c *client) sendStream(ctx context.Context, events []Event) error {
	if c.conn == nil {
		if err := c.dialStream(ctx); err != nil {
			return err
		}
	}
	var buf bytes.Buffer
	for i := range events {
		buf.Write(frame(Format(c.d.Format, &events[i], &c.opts, true), c.d.Framing))
	}
	_ = c.conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
	if _, err := c.conn.Write(buf.Bytes()); err != nil {
		_ = c.conn.Close()
		c.conn = nil
		return err
	}
	// Syslog has no acknowledgement. On plain TCP a receiver that closed
	// the connection shows as EOF or a reset when read: then the batch is
	// sent again on a new connection (a duplicate rather than a loss).
	if c.d.Transport == "syslog_tcp" {
		_ = c.conn.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
		one := make([]byte, 1)
		_, err := c.conn.Read(one)
		_ = c.conn.SetReadDeadline(time.Time{})
		var ne net.Error
		if err != nil && (!errors.As(err, &ne) || !ne.Timeout()) {
			_ = c.conn.Close()
			c.conn = nil
			return fmt.Errorf("the receiver closed the connection: %w", err)
		}
	}
	return nil
}

func (c *client) httpClient() (*http.Client, error) {
	if c.http != nil {
		return c.http, nil
	}
	tr := c.guard.Transport()
	cfg, err := c.tlsConfig()
	if err != nil {
		return nil, err
	}
	if c.d.TLSServer == "" {
		cfg.ServerName = ""
	}
	tr.TLSClientConfig = cfg
	c.http = &http.Client{Timeout: 30 * time.Second, Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	return c.http, nil
}

// retryable says whether an HTTP status is worth sending again: server
// errors, throttling, timeouts, and the authentication and address
// errors an administrator fixes (the events wait for the fix).
func retryable(code int) bool {
	return code >= 500 || code == 408 || code == 429 || code == 401 || code == 403 || code == 404 || code == 413
}

func (c *client) sendHTTP(ctx context.Context, events []Event) (int, error) {
	hc, err := c.httpClient()
	if err != nil {
		return 0, err
	}
	var body bytes.Buffer
	ctype := "application/x-ndjson"
	for i := range events {
		line := Format(c.d.Format, &events[i], &c.opts, false)
		body.WriteString(line)
		body.WriteString("\n")
	}
	if c.d.Format == "splunk_hec" {
		ctype = "application/json"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.d.URL, &body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", ctype)
	req.Header.Set("User-Agent", "OpenEdge-SIEM/"+c.opts.Version)
	if c.d.auth != "" {
		v, derr := crypto.Decrypt(c.d.auth)
		if derr != nil {
			return 0, derr
		}
		h := c.d.AuthHeader
		if h == "" {
			h = "Authorization"
		}
		if c.d.Format == "splunk_hec" && strings.EqualFold(h, "Authorization") && !strings.Contains(v, " ") {
			v = "Splunk " + v
		}
		req.Header.Set(h, v)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		msg := fmt.Sprintf("HTTP %d: %s", resp.StatusCode, truncate(strings.TrimSpace(string(raw)), 300))
		if retryable(resp.StatusCode) || resp.StatusCode < 400 {
			return 0, errors.New(msg)
		}
		return 0, &permanentError{msg: msg}
	}
	if c.d.Format == "elastic_bulk" {
		return bulkResult(raw)
	}
	return 0, nil
}

// bulkResult reads an Elastic/OpenSearch bulk answer: a 409 is an event
// already stored (sent before), fine; throttling or a server error on any
// item sends the batch again (the stored ones answer 409 then); other
// refusals are counted as rejected.
func bulkResult(raw []byte) (int, error) {
	var r struct {
		Errors bool `json:"errors"`
		Items  []map[string]struct {
			Status int `json:"status"`
			Error  *struct {
				Type   string `json:"type"`
				Reason string `json:"reason"`
			} `json:"error"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return 0, fmt.Errorf("bulk answer: %v", err)
	}
	if !r.Errors {
		return 0, nil
	}
	rejected := 0
	var first string
	for _, it := range r.Items {
		for _, x := range it {
			switch {
			case x.Status < 300 || x.Status == 409:
			case x.Status == 429 || x.Status >= 500:
				return 0, fmt.Errorf("bulk: item status %d", x.Status)
			default:
				rejected++
				if first == "" && x.Error != nil {
					first = x.Error.Type + ": " + x.Error.Reason
				}
			}
		}
	}
	if rejected > 0 {
		return rejected, &partialError{msg: first}
	}
	return 0, nil
}
