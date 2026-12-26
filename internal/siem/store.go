package siem

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/netguard"
)

// Errors.
var (
	ErrNotFound  = errors.New("not found")
	ErrForbidden = errors.New("forbidden")
)

// ValidationError is a destination the store refuses (400).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// IsValidation says whether err is a ValidationError.
func IsValidation(err error) bool {
	var v *ValidationError
	return errors.As(err, &v)
}

func invalid(format string, a ...interface{}) error {
	return &ValidationError{Msg: fmt.Sprintf(format, a...)}
}

// Transports and formats.
var (
	Transports = []string{"syslog_udp", "syslog_tcp", "syslog_tls", "https"}
	// SyslogFormats go over a syslog transport, HTTPFormats over https.
	SyslogFormats = []string{"rfc5424", "cef", "leef", "json"}
	HTTPFormats   = []string{"json_lines", "splunk_hec", "elastic_bulk"}
)

func oneOf(v string, list []string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Destination is where events go.
type Destination struct {
	ID          int64     `json:"id"`
	OrgID       *int      `json:"org_id"`
	Platform    bool      `json:"platform"`
	Name        string    `json:"name"`
	Enabled     bool      `json:"enabled"`
	Transport   string    `json:"transport"`
	Format      string    `json:"format"`
	Host        string    `json:"host"`
	Port        int       `json:"port"`
	URL         string    `json:"url"`
	Framing     string    `json:"framing"`
	TLSCA       string    `json:"tls_ca_pem"`
	TLSServer   string    `json:"tls_server_name"`
	TLSCert     string    `json:"tls_client_cert_pem"`
	HasTLSKey   bool      `json:"has_tls_client_key"`
	AuthHeader  string    `json:"auth_header"`
	HasAuth     bool      `json:"has_auth"`
	Options     DestOpts  `json:"options"`
	Categories  []string  `json:"categories"`
	MinSeverity int       `json:"min_severity"`
	MaxQueue    int       `json:"max_queue"`
	BatchSize   int       `json:"batch_size"`
	Status      Status    `json:"status"`
	CreatedBy   string    `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`

	tlsKey string
	auth   string
}

// DestOpts are format options.
type DestOpts struct {
	Hostname   string `json:"hostname,omitempty"`
	AppName    string `json:"app_name,omitempty"`
	Facility   *int   `json:"facility,omitempty"`
	SDID       string `json:"sd_id,omitempty"`
	BOM        *bool  `json:"bom,omitempty"`
	Index      string `json:"index,omitempty"`
	SourceType string `json:"sourcetype,omitempty"`
}

// Status is a destination's health.
type Status struct {
	State               string     `json:"state"` // ok | retrying | failing | idle | disabled | overflow
	Queued              int64      `json:"queued"`
	OldestQueuedAt      *time.Time `json:"oldest_queued_at,omitempty"`
	Overflow            bool       `json:"overflow"`
	ConsecutiveFailures int        `json:"consecutive_failures"`
	NextAttemptAt       time.Time  `json:"next_attempt_at"`
	LastAttemptAt       *time.Time `json:"last_attempt_at,omitempty"`
	LastSuccessAt       *time.Time `json:"last_success_at,omitempty"`
	LastError           string     `json:"last_error,omitempty"`
	LastErrorAt         *time.Time `json:"last_error_at,omitempty"`
	LastLatencyMs       int        `json:"last_latency_ms"`
	SentTotal           int64      `json:"sent_total"`
	DroppedTotal        int64      `json:"dropped_total"`
	RejectedTotal       int64      `json:"rejected_total"`
}

// FailingAfter consecutive failures a destination is "failing".
const FailingAfter = 5

func (d *Destination) options(hostname, version string) Options {
	o := Options{Hostname: hostname, AppName: d.Options.AppName, Version: version, Facility: 13, SDID: d.Options.SDID,
		Index: d.Options.Index, SourceType: d.Options.SourceType, BOM: d.Format == "rfc5424"}
	if d.Options.Hostname != "" {
		o.Hostname = d.Options.Hostname
	}
	if d.Options.Facility != nil {
		o.Facility = *d.Options.Facility
	}
	if d.Options.BOM != nil {
		o.BOM = *d.Options.BOM
	}
	return o
}

func (d *Destination) syslog() bool { return strings.HasPrefix(d.Transport, "syslog_") }

// Addr is host:port of a syslog destination.
func (d *Destination) Addr() string { return net.JoinHostPort(d.Host, strconv.Itoa(d.Port)) }

const destCols = `d.id, d.org_id, d.name, d.enabled, d.transport, d.format, d.host, d.port, d.url, d.framing, d.tls_ca_pem, d.tls_server_name,
	d.tls_client_cert_pem, d.tls_client_key_enc, d.auth_header, d.auth_value_enc, d.options, d.categories, d.min_severity, d.max_queue, d.batch_size,
	d.overflow, d.consecutive_failures, d.next_attempt_at, d.last_attempt_at, d.last_success_at, d.last_error, d.last_error_at, d.last_latency_ms,
	d.sent_total, d.dropped_total, d.rejected_total, d.created_by, d.created_at, d.updated_at,
	(SELECT count(*) FROM siem_queue q WHERE q.destination_id = d.id), (SELECT min(created_at) FROM siem_queue q WHERE q.destination_id = d.id)`

type scanner interface {
	Scan(dest ...interface{}) error
}

func scanDest(r scanner) (*Destination, error) {
	var d Destination
	var org sql.NullInt64
	var opts []byte
	var cats pq.StringArray
	if err := r.Scan(&d.ID, &org, &d.Name, &d.Enabled, &d.Transport, &d.Format, &d.Host, &d.Port, &d.URL, &d.Framing, &d.TLSCA, &d.TLSServer,
		&d.TLSCert, &d.tlsKey, &d.AuthHeader, &d.auth, &opts, &cats, &d.MinSeverity, &d.MaxQueue, &d.BatchSize,
		&d.Status.Overflow, &d.Status.ConsecutiveFailures, &d.Status.NextAttemptAt, &d.Status.LastAttemptAt, &d.Status.LastSuccessAt,
		&d.Status.LastError, &d.Status.LastErrorAt, &d.Status.LastLatencyMs, &d.Status.SentTotal, &d.Status.DroppedTotal, &d.Status.RejectedTotal,
		&d.CreatedBy, &d.CreatedAt, &d.UpdatedAt, &d.Status.Queued, &d.Status.OldestQueuedAt); err != nil {
		return nil, err
	}
	if org.Valid {
		v := int(org.Int64)
		d.OrgID = &v
	} else {
		d.Platform = true
	}
	_ = json.Unmarshal(opts, &d.Options)
	d.Categories = []string(cats)
	if d.Categories == nil {
		d.Categories = []string{}
	}
	d.HasTLSKey, d.HasAuth = d.tlsKey != "", d.auth != ""
	d.Status.State = stateOf(&d)
	return &d, nil
}

func stateOf(d *Destination) string {
	s := &d.Status
	switch {
	case !d.Enabled:
		return "disabled"
	case s.Overflow:
		return "overflow"
	case s.ConsecutiveFailures >= FailingAfter:
		return "failing"
	case s.ConsecutiveFailures > 0:
		return "retrying"
	case s.LastSuccessAt == nil:
		return "idle"
	}
	return "ok"
}

// Store reads and writes destinations. Scope: an organization's
// destinations (org > 0) or the platform's (org 0, global administrators).
type Store struct {
	DB *sql.DB
	// Guard checks the addresses a destination names (netguard.Default
	// when nil).
	Guard *netguard.Guard
}

func (s *Store) guard() *netguard.Guard {
	if s.Guard != nil {
		return s.Guard
	}
	return netguard.Default
}

func scopeWhere(org int) (string, []interface{}) {
	if org > 0 {
		return `d.org_id = $1`, []interface{}{org}
	}
	return `d.org_id IS NULL AND $1 = 0`, []interface{}{0}
}

// List lists the destinations of a scope.
func (s *Store) List(ctx context.Context, org int) ([]Destination, error) {
	w, args := scopeWhere(org)
	rows, err := s.DB.QueryContext(ctx, `SELECT `+destCols+` FROM siem_destinations d WHERE `+w+` ORDER BY d.name, d.id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Destination{}
	for rows.Next() {
		d, err := scanDest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

// Get returns a destination of the scope.
func (s *Store) Get(ctx context.Context, org int, id int64) (*Destination, error) {
	w, args := scopeWhere(org)
	args = append(args, id)
	d, err := scanDest(s.DB.QueryRowContext(ctx, `SELECT `+destCols+` FROM siem_destinations d WHERE `+w+` AND d.id = $2`, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return d, err
}

// load returns a destination whatever its scope (the sender).
func (s *Store) load(ctx context.Context, id int64) (*Destination, error) {
	d, err := scanDest(s.DB.QueryRowContext(ctx, `SELECT `+destCols+` FROM siem_destinations d WHERE d.id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return d, err
}

// Input creates or changes a destination; a nil field is left as it is.
// Secrets (auth_value, tls_client_key_pem) are write-only: "" removes one.
type Input struct {
	Name        *string   `json:"name"`
	Enabled     *bool     `json:"enabled"`
	Transport   *string   `json:"transport"`
	Format      *string   `json:"format"`
	Host        *string   `json:"host"`
	Port        *int      `json:"port"`
	URL         *string   `json:"url"`
	Framing     *string   `json:"framing"`
	TLSCA       *string   `json:"tls_ca_pem"`
	TLSServer   *string   `json:"tls_server_name"`
	TLSCert     *string   `json:"tls_client_cert_pem"`
	TLSKey      *string   `json:"tls_client_key_pem"`
	AuthHeader  *string   `json:"auth_header"`
	AuthValue   *string   `json:"auth_value"`
	Options     *DestOpts `json:"options"`
	Categories  *[]string `json:"categories"`
	MinSeverity *int      `json:"min_severity"`
	MaxQueue    *int      `json:"max_queue"`
	BatchSize   *int      `json:"batch_size"`
}

//nolint:gocyclo // one check per field and transport
func (s *Store) apply(ctx context.Context, d *Destination, in *Input) error {
	str := func(dst *string, src *string) {
		if src != nil {
			*dst = strings.TrimSpace(*src)
		}
	}
	str(&d.Name, in.Name)
	str(&d.Transport, in.Transport)
	str(&d.Format, in.Format)
	str(&d.Host, in.Host)
	str(&d.URL, in.URL)
	str(&d.Framing, in.Framing)
	str(&d.TLSCA, in.TLSCA)
	str(&d.TLSServer, in.TLSServer)
	str(&d.TLSCert, in.TLSCert)
	str(&d.AuthHeader, in.AuthHeader)
	if in.Enabled != nil {
		d.Enabled = *in.Enabled
	}
	if in.Port != nil {
		d.Port = *in.Port
	}
	if in.Options != nil {
		d.Options = *in.Options
	}
	if in.Categories != nil {
		d.Categories = *in.Categories
	}
	if in.MinSeverity != nil {
		d.MinSeverity = *in.MinSeverity
	}
	if in.MaxQueue != nil {
		d.MaxQueue = *in.MaxQueue
	}
	if in.BatchSize != nil {
		d.BatchSize = *in.BatchSize
	}
	if d.Name == "" || len(d.Name) > 120 {
		return invalid("name: 1 to 120 characters")
	}
	if !oneOf(d.Transport, Transports) {
		return invalid("transport: %s", strings.Join(Transports, ", "))
	}
	if d.Framing == "" {
		d.Framing = "octet"
	}
	if d.Framing != "octet" && d.Framing != "lf" {
		return invalid("framing: octet (RFC 6587 octet counting) or lf")
	}
	if d.syslog() {
		if d.Format == "" {
			d.Format = "rfc5424"
		}
		if !oneOf(d.Format, SyslogFormats) {
			return invalid("format over syslog: %s", strings.Join(SyslogFormats, ", "))
		}
		if d.Host == "" || len(d.Host) > 253 || strings.ContainsAny(d.Host, "/ @") {
			return invalid("host: a name or an address")
		}
		if d.Port == 0 {
			d.Port = map[string]int{"syslog_udp": 514, "syslog_tcp": 514, "syslog_tls": 6514}[d.Transport]
		}
		if d.Port < 1 || d.Port > 65535 {
			return invalid("port: 1 to 65535")
		}
		// The address is checked now as far as it resolves, and again at
		// every connection (netguard).
		if err := s.guard().ValidateURL(ctx, "https://"+net.JoinHostPort(d.Host, strconv.Itoa(d.Port))); err != nil {
			return invalid("host: %v", err)
		}
		d.URL = ""
	} else {
		if d.Format == "" {
			d.Format = "json_lines"
		}
		if !oneOf(d.Format, HTTPFormats) {
			return invalid("format over https: %s", strings.Join(HTTPFormats, ", "))
		}
		if err := s.guard().ValidateURL(ctx, d.URL); err != nil {
			return invalid("url: %v", err)
		}
		u, _ := url.Parse(d.URL)
		d.Host, d.Port = u.Hostname(), 0
	}
	if d.TLSCA != "" {
		if _, err := certPool(d.TLSCA); err != nil {
			return invalid("tls_ca_pem: %v", err)
		}
	}
	if in.TLSKey != nil {
		k := strings.TrimSpace(*in.TLSKey)
		if k == "" {
			d.tlsKey = ""
		} else {
			if d.TLSCert == "" {
				return invalid("tls_client_key_pem needs tls_client_cert_pem")
			}
			if _, err := tls.X509KeyPair([]byte(d.TLSCert), []byte(k)); err != nil {
				return invalid("tls_client_cert_pem / tls_client_key_pem: %v", err)
			}
			enc, err := crypto.Encrypt(k)
			if err != nil {
				return invalid("the client key cannot be stored encrypted: %v", err)
			}
			d.tlsKey = enc
		}
	}
	if d.TLSCert != "" && d.tlsKey == "" {
		return invalid("tls_client_cert_pem needs tls_client_key_pem")
	}
	if d.AuthHeader != "" && (len(d.AuthHeader) > 64 || strings.ContainsAny(d.AuthHeader, " :\r\n")) {
		return invalid("auth_header: a header name")
	}
	if in.AuthValue != nil {
		v := strings.TrimSpace(*in.AuthValue)
		if v == "" {
			d.auth = ""
		} else {
			if strings.ContainsAny(v, "\r\n") || len(v) > 4000 {
				return invalid("auth_value: one line")
			}
			enc, err := crypto.Encrypt(v)
			if err != nil {
				return invalid("the credential cannot be stored encrypted: %v", err)
			}
			d.auth = enc
		}
	}
	for _, c := range d.Categories {
		if !oneOf(c, Categories) {
			return invalid("categories: %s", strings.Join(Categories, ", "))
		}
	}
	if d.MinSeverity < 0 || d.MinSeverity > 10 {
		return invalid("min_severity: 0 to 10")
	}
	if d.MaxQueue == 0 {
		d.MaxQueue = 100000
	}
	if d.MaxQueue < 100 || d.MaxQueue > 10000000 {
		return invalid("max_queue: 100 to 10000000")
	}
	if d.BatchSize == 0 {
		d.BatchSize = 200
	}
	if d.BatchSize < 1 || d.BatchSize > 5000 {
		return invalid("batch_size: 1 to 5000")
	}
	if f := d.Options.Facility; f != nil && (*f < 1 || *f > 23) {
		return invalid("options.facility: 1 to 23")
	}
	return nil
}

func certPool(pemText string) (*x509.CertPool, error) {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	rest := []byte(pemText)
	n := 0
	for {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			break
		}
		c, err := x509.ParseCertificate(b.Bytes)
		if err != nil {
			return nil, err
		}
		pool.AddCert(c)
		n++
	}
	if n == 0 {
		return nil, errors.New("no PEM certificate")
	}
	return pool, nil
}

// Save creates (id 0) or changes a destination of the scope.
func (s *Store) Save(ctx context.Context, org int, id int64, in *Input, by string) (*Destination, error) {
	d := &Destination{Enabled: true, Categories: []string{}}
	if id > 0 {
		cur, err := s.Get(ctx, org, id)
		if err != nil {
			return nil, err
		}
		d = cur
	}
	if err := s.apply(ctx, d, in); err != nil {
		return nil, err
	}
	var orgArg interface{}
	if org > 0 {
		orgArg = org
	}
	opts, _ := json.Marshal(d.Options)
	if id == 0 {
		if err := s.DB.QueryRowContext(ctx, `INSERT INTO siem_destinations (org_id, name, enabled, transport, format, host, port, url, framing,
			tls_ca_pem, tls_server_name, tls_client_cert_pem, tls_client_key_enc, auth_header, auth_value_enc, options, categories, min_severity,
			max_queue, batch_size, created_by) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21) RETURNING id`,
			orgArg, d.Name, d.Enabled, d.Transport, d.Format, d.Host, d.Port, d.URL, d.Framing, d.TLSCA, d.TLSServer, d.TLSCert, d.tlsKey,
			d.AuthHeader, d.auth, opts, pq.StringArray(d.Categories), d.MinSeverity, d.MaxQueue, d.BatchSize, by).Scan(&id); err != nil {
			return nil, err
		}
	} else if _, err := s.DB.ExecContext(ctx, `UPDATE siem_destinations SET name = $2, enabled = $3, transport = $4, format = $5, host = $6,
		port = $7, url = $8, framing = $9, tls_ca_pem = $10, tls_server_name = $11, tls_client_cert_pem = $12, tls_client_key_enc = $13,
		auth_header = $14, auth_value_enc = $15, options = $16, categories = $17, min_severity = $18, max_queue = $19, batch_size = $20,
		consecutive_failures = CASE WHEN $3 THEN consecutive_failures ELSE 0 END, next_attempt_at = NOW(), updated_at = NOW() WHERE id = $1`,
		id, d.Name, d.Enabled, d.Transport, d.Format, d.Host, d.Port, d.URL, d.Framing, d.TLSCA, d.TLSServer, d.TLSCert, d.tlsKey,
		d.AuthHeader, d.auth, opts, pq.StringArray(d.Categories), d.MinSeverity, d.MaxQueue, d.BatchSize); err != nil {
		return nil, err
	}
	return s.Get(ctx, org, id)
}

// Delete removes a destination and its queue.
func (s *Store) Delete(ctx context.Context, org int, id int64) error {
	if _, err := s.Get(ctx, org, id); err != nil {
		return err
	}
	// Its queue first, on its own: a batch being sent holds those rows and
	// then writes the destination's status. Deleting the destination while
	// waiting for them would block the sender, and one of the two would fail.
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM siem_queue WHERE destination_id = $1`, id); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `DELETE FROM siem_destinations WHERE id = $1`, id)
	return err
}

// Purge empties a destination's queue (the events are lost for it).
func (s *Store) Purge(ctx context.Context, org int, id int64) (int64, error) {
	if _, err := s.Get(ctx, org, id); err != nil {
		return 0, err
	}
	res, err := s.DB.ExecContext(ctx, `DELETE FROM siem_queue WHERE destination_id = $1`, id)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	_, _ = s.DB.ExecContext(ctx, `UPDATE siem_destinations SET dropped_total = dropped_total + $2, overflow = FALSE WHERE id = $1`, id, n)
	return n, nil
}

// Enqueue puts an event in the queues of the destinations that want it
// (what the database's triggers do for the audit trail and the alarms): for
// the events a module raises itself, e.g. an OT finding. Returns how many
// queues took it.
func Enqueue(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...interface{}) *sql.Row
}, org int, uid, category string, severity int, at time.Time, payload map[string]interface{}) (int, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	var orgArg interface{}
	if org > 0 {
		orgArg = org
	}
	var n int
	err = q.QueryRowContext(ctx, `SELECT siem_enqueue($1, $2, $3, $4, $5, $6)`, orgArg, uid, category, severity, at, raw).Scan(&n)
	return n, err
}

// Event (as kept) of a queue row.
func eventOf(id int64, org sql.NullInt64, orgName sql.NullString, uid, cat string, sev int, at time.Time, payload []byte) Event {
	e := Event{QueueID: id, UID: uid, Category: cat, Severity: sev, Time: at, OrgName: orgName.String}
	if org.Valid {
		v := int(org.Int64)
		e.OrgID = &v
	}
	_ = json.Unmarshal(payload, &e.Payload)
	if e.Payload == nil {
		e.Payload = map[string]interface{}{}
	}
	return e
}
