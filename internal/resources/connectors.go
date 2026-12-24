package resources

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/mes/erp"
	"github.com/ralph/industrial-edge-middleware/internal/netguard"
)

// Connectors: how the bookings of another system reach the platform.
//
//   - rest: pulled from a URL every interval_min (JSON, the array at
//     items_path), or pushed by the system, with an API key, to
//     POST /api/resources/ingest/connectors/{id};
//   - csv: uploaded to POST /api/resources/connectors/{id}/import, or pushed
//     as the JSON is.
//
// Both read the records through the connector's mapping and format.

// ConnectorConfig is a connector's transport and format.
type ConnectorConfig struct {
	URL         string `json:"url,omitempty"`
	ItemsPath   string `json:"items_path,omitempty"`
	IntervalMin int    `json:"interval_min,omitempty"`
	Delimiter   string `json:"delimiter,omitempty"`
	AuthHeader  string `json:"auth_header,omitempty"`
	AuthPrefix  string `json:"auth_prefix,omitempty"`
	Format      Format `json:"format"`
}

// Connector is a source of bookings.
type Connector struct {
	ID         int             `json:"id"`
	OrgID      int             `json:"org_id"`
	Name       string          `json:"name"`
	Kind       string          `json:"kind"`
	Config     ConnectorConfig `json:"config"`
	Mapping    Mapping         `json:"mapping"`
	Enabled    bool            `json:"enabled"`
	HasSecret  bool            `json:"has_secret"`
	LastRunAt  *time.Time      `json:"last_run_at,omitempty"`
	LastStatus string          `json:"last_status"`
	secret     string
}

// ConnectorInput is a connector as created or changed. Secret, when given,
// replaces the stored one ("" removes it); it is stored encrypted and never
// read back.
type ConnectorInput struct {
	Name    string          `json:"name"`
	Kind    string          `json:"kind"`
	Config  ConnectorConfig `json:"config"`
	Mapping Mapping         `json:"mapping"`
	Enabled *bool           `json:"enabled"`
	Secret  *string         `json:"secret"`
}

func (in *ConnectorInput) validate() error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 120 {
		return invalid("a connector needs a name of 1 to 120 characters")
	}
	if in.Kind != "rest" && in.Kind != "csv" {
		return invalid("kind is rest or csv")
	}
	if in.Mapping == nil {
		in.Mapping = Mapping{}
	}
	if err := in.Mapping.Validate(); err != nil {
		return invalid("%v", err)
	}
	c := &in.Config
	if err := c.Format.validate(); err != nil {
		return invalid("format: %v", err)
	}
	if c.URL != "" {
		// The outbound policy (internal/netguard): an http(s) URL, not the
		// server itself, a link-local or metadata address, nor (with
		// outbound_block_private) a private network.
		if err := netguard.ValidateURL(context.Background(), c.URL); err != nil {
			return invalid("url: %v", err)
		}
	}
	if c.IntervalMin != 0 && (c.IntervalMin < 1 || c.IntervalMin > 1440) {
		return invalid("interval_min is 1 to 1440")
	}
	if _, err := erp.Delimiter(c.Delimiter); err != nil {
		return invalid("%v", err)
	}
	if len(c.ItemsPath) > 200 || len(c.AuthHeader) > 64 || len(c.AuthPrefix) > 32 {
		return invalid("items_path, auth_header or auth_prefix too long")
	}
	return nil
}

func scanConnector(sc interface{ Scan(...interface{}) error }) (Connector, error) {
	var c Connector
	var cfg, mapping []byte
	var last sql.NullTime
	if err := sc.Scan(&c.ID, &c.OrgID, &c.Name, &c.Kind, &cfg, &mapping, &c.secret, &c.Enabled, &last, &c.LastStatus); err != nil {
		return c, err
	}
	_ = json.Unmarshal(cfg, &c.Config)
	_ = json.Unmarshal(mapping, &c.Mapping)
	if c.Mapping == nil {
		c.Mapping = Mapping{}
	}
	c.HasSecret = c.secret != ""
	if last.Valid {
		c.LastRunAt = &last.Time
	}
	return c, nil
}

const connectorCols = `id, org_id, name, kind, config, mapping, secret, enabled, last_run_at, last_status`

// ListConnectors lists the organization's connectors.
func (st *Store) ListConnectors(ctx context.Context, org int) ([]Connector, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT `+connectorCols+` FROM resource_connectors WHERE org_id = $1 ORDER BY name`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Connector{}
	for rows.Next() {
		c, err := scanConnector(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetConnector reads one connector.
func (st *Store) GetConnector(ctx context.Context, org, id int) (*Connector, error) {
	c, err := scanConnector(st.DB.QueryRowContext(ctx, `SELECT `+connectorCols+` FROM resource_connectors WHERE id = $1 AND org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// SaveConnector creates (id 0) or replaces a connector.
func (st *Store) SaveConnector(ctx context.Context, org, id int, in *ConnectorInput) (*Connector, error) {
	if err := in.validate(); err != nil {
		return nil, err
	}
	cfg, _ := json.Marshal(in.Config)
	mapping, _ := json.Marshal(in.Mapping)
	if !written(in.Name) || bytes.Contains(cfg, []byte(`\u0000`)) || bytes.Contains(mapping, []byte(`\u0000`)) {
		return nil, invalid("a connector has no zero bytes in it")
	}
	enabled := in.Enabled == nil || *in.Enabled
	secret := ""
	keep := in.Secret == nil
	if in.Secret != nil && *in.Secret != "" {
		enc, err := crypto.Encrypt(*in.Secret)
		if err != nil {
			return nil, fmt.Errorf("encrypting the secret: %w", err)
		}
		secret = enc
	}
	var err error
	if id == 0 {
		err = st.DB.QueryRowContext(ctx, `INSERT INTO resource_connectors (org_id, name, kind, config, mapping, secret, enabled)
			VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`, org, in.Name, in.Kind, cfg, mapping, secret, enabled).Scan(&id)
	} else {
		var res sql.Result
		res, err = st.DB.ExecContext(ctx, `UPDATE resource_connectors SET name = $3, kind = $4, config = $5, mapping = $6,
			secret = CASE WHEN $8 THEN secret ELSE $7 END, enabled = $9 WHERE id = $1 AND org_id = $2`,
			id, org, in.Name, in.Kind, cfg, mapping, secret, keep, enabled)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return nil, ErrNotFound
			}
		}
	}
	if err != nil {
		if pe, ok := err.(*pq.Error); ok && pe.Code == "23505" {
			return nil, invalid("a connector named %q exists already", in.Name)
		}
		return nil, err
	}
	return st.GetConnector(ctx, org, id)
}

// DeleteConnector deletes a connector (its bookings stay).
func (st *Store) DeleteConnector(ctx context.Context, org, id int) error {
	res, err := st.DB.ExecContext(ctx, `DELETE FROM resource_connectors WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (st *Store) logRun(ctx context.Context, c *Connector, res *ImportResult, failure error) {
	status := ""
	switch {
	case failure != nil:
		status = "error: " + failure.Error()
	case res != nil:
		status = fmt.Sprintf("%d records: %d new, %d updated, %d unchanged, %d errors", res.Records, res.Created, res.Updated, res.Unchanged, res.Errors)
		if len(res.Notes) > 0 {
			status += ": " + res.Notes[0]
		}
	}
	// The run may have failed because the request is over.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_, _ = st.DB.ExecContext(ctx, `UPDATE resource_connectors SET last_run_at = now(), last_status = $3 WHERE id = $1 AND org_id = $2`,
		c.ID, c.OrgID, truncate(status, 500))
}

func (c *Connector) source() string { return "connector:" + c.Name }

// ImportCSV imports a CSV through a connector.
func (st *Store) ImportCSV(ctx context.Context, org int, c *Connector, body io.Reader) (*ImportResult, error) {
	delim, err := erp.Delimiter(c.Config.Delimiter)
	if err != nil {
		return nil, invalid("%v", err)
	}
	recs, bad, err := ParseCSV(body, delim, c.Mapping)
	if err != nil {
		st.logRun(ctx, c, nil, err)
		return nil, invalid("%v", err)
	}
	res, err := st.importAll(ctx, org, recs, bad, &c.Config.Format, c.source())
	st.logRun(ctx, c, res, err)
	return res, err
}

// ImportJSON imports a JSON document (a push from the other system).
func (st *Store) ImportJSON(ctx context.Context, org int, c *Connector, doc []byte) (*ImportResult, error) {
	recs, err := ParseJSON(doc, c.Config.ItemsPath, c.Mapping)
	if err != nil {
		st.logRun(ctx, c, nil, err)
		return nil, invalid("%v", err)
	}
	res, err := st.Import(ctx, org, recs, &c.Config.Format, c.source())
	st.logRun(ctx, c, res, err)
	return res, err
}

// feedHTTP dials under the outbound policy (internal/netguard) at every
// connection and every redirect.
var feedHTTP = netguard.NewClient(30 * time.Second)

// Pull reads the bookings from the connector's URL once. A failure is
// written in its last status, the ones of the reading by ImportJSON.
func (st *Store) Pull(ctx context.Context, org int, c *Connector) (*ImportResult, error) {
	if c.Kind != "rest" || c.Config.URL == "" {
		return nil, invalid("the connector has no URL to pull from")
	}
	doc, err := c.fetch(ctx)
	if err != nil {
		st.logRun(ctx, c, nil, err)
		return nil, err
	}
	return st.ImportJSON(ctx, org, c, doc)
}

// fetch is the document at the connector's URL.
func (c *Connector) fetch(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Config.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if c.secret != "" {
		tok, derr := crypto.Decrypt(c.secret)
		if derr != nil {
			return nil, fmt.Errorf("the connector's secret cannot be read: %w", derr)
		}
		h := c.Config.AuthHeader
		if h == "" {
			h = "Authorization"
		}
		prefix := c.Config.AuthPrefix
		if prefix == "" && strings.EqualFold(h, "Authorization") {
			prefix = "Bearer"
		}
		if prefix != "" {
			tok = prefix + " " + tok
		}
		req.Header.Set(h, tok)
	}
	resp, err := feedHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("pull: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("pull: the server answered %d", resp.StatusCode)
	}
	doc, err := readAll(resp.Body)
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, errors.New("pull: the answer was cut short")
	}
	if err != nil {
		return nil, fmt.Errorf("pull: %w", err)
	}
	return bytes.TrimSpace(doc), nil
}

// DueConnectors are the enabled REST connectors whose interval is up.
func (st *Store) DueConnectors(ctx context.Context, now time.Time) ([]Connector, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT `+connectorCols+` FROM resource_connectors WHERE enabled AND kind = 'rest'
		AND COALESCE(config->>'url', '') <> '' AND COALESCE((config->>'interval_min')::int, 0) > 0`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Connector
	for rows.Next() {
		c, err := scanConnector(rows)
		if err != nil {
			return nil, err
		}
		// The ticks do not fall on the minute: half a one early is on time.
		if c.LastRunAt == nil || now.Sub(*c.LastRunAt) >= time.Duration(c.Config.IntervalMin)*time.Minute-30*time.Second {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}
