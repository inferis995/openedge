package mes

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/mes/erp"
	"github.com/ralph/industrial-edge-middleware/internal/netguard"
)

// ConnectorConfig is how a connector talks to its ERP.
type ConnectorConfig struct {
	// REST: GET PullURL answers orders (a JSON list, at ItemsPath); each
	// confirmation is POSTed to PushURL as a JSON object.
	PullURL    string `json:"pull_url,omitempty"`
	PushURL    string `json:"push_url,omitempty"`
	ItemsPath  string `json:"items_path,omitempty"`
	AuthHeader string `json:"auth_header,omitempty"` // default Authorization
	AuthPrefix string `json:"auth_prefix,omitempty"` // default Bearer (with Authorization)
	// CSV: the files the scheduled job reads and writes live under the
	// platform's ERP directory, in {org}/{connector}/in and …/out.
	Delimiter string `json:"delimiter,omitempty"`
	// DateLayout is a Go layout for the dates the ERP writes and reads
	// (RFC 3339 by default on export; several layouts are read anyway).
	DateLayout string `json:"date_layout,omitempty"`
	TimeZone   string `json:"time_zone,omitempty"`
	// ReleaseOnImport puts imported orders in state released (planned by
	// default).
	ReleaseOnImport bool `json:"release_on_import,omitempty"`
	// ConfirmOn: closed (default) or completed.
	ConfirmOn string `json:"confirm_on,omitempty"`
	// ConfirmOperations confirms each operation of an order's routing when
	// it completes (mapping.operation_confirmations) instead of the order
	// once; orders without a routing are confirmed as before. Always on for
	// SAP, whose confirmations are of operations.
	ConfirmOperations bool `json:"confirm_operations,omitempty"`
	// OperationPushURL is where REST operation confirmations are POSTed
	// (PushURL when empty).
	OperationPushURL string `json:"operation_push_url,omitempty"`
	// ConfirmationIDPath is where the ERP's answer to a confirmation names
	// it (a dotted path, "id"; SAP: the confirmation group and counter):
	// kept with the confirmation.
	ConfirmationIDPath string `json:"confirmation_id_path,omitempty"`

	// REST authentication: "" (the secret as a token in AuthHeader, the
	// default), basic (Username and the secret), oauth2 (OAuth2) or none.
	Auth     string        `json:"auth,omitempty"`
	Username string        `json:"username,omitempty"`
	OAuth2   *OAuth2Config `json:"oauth2,omitempty"`
	// APIKeyHeader sends the connector's second secret in this header
	// (Epicor Kinetic: x-api-key), alongside the authentication above.
	APIKeyHeader string `json:"api_key_header,omitempty"`
	// Headers are fixed, non-secret headers sent with every call.
	Headers map[string]string `json:"headers,omitempty"`
	// PullMethod: GET (default) or POST with PullBody (a query API:
	// NetSuite SuiteQL).
	PullMethod string `json:"pull_method,omitempty"`
	PullBody   string `json:"pull_body,omitempty"`
	// Paging is how the orders' pages are followed (one page without it).
	Paging *Paging `json:"paging,omitempty"`
	// PushEncoding: json (default, the body) or query (the confirmation's
	// fields as URL query parameters of a POST: Infor M3 MI transactions).
	PushEncoding string `json:"push_encoding,omitempty"`
	// MappedOnly sends only the confirmation fields the mapping names (an
	// OData entity refuses properties it does not have).
	MappedOnly bool `json:"mapped_only,omitempty"`
	// ConfirmationExtra are fixed fields added to every confirmation
	// (dataAreaId, OrganizationCode, a journal name, FACI).
	ConfirmationExtra map[string]interface{} `json:"confirmation_extra,omitempty"`
	// ConfirmationErrorPath: a 2xx answer with a value there is a refusal
	// (an ERP that answers 200 with an error message: Infor M3).
	ConfirmationErrorPath string `json:"confirmation_error_path,omitempty"`
	// PartialConfirmations tells the ERP what is made while the work goes
	// on, at every run, and not only when it is done.
	PartialConfirmations bool `json:"partial_confirmations,omitempty"`
	// ConfirmQuantities: difference (default: what was made since the last
	// message) or total (all that was made so far). SAP takes differences;
	// Odoo's follow its confirm_method.
	ConfirmQuantities string `json:"confirm_quantities,omitempty"`
	// ReversalURL is where the ERP takes a confirmation back (REST; {code},
	// {external_ref}, {operation}, {confirmation}: its id). Without it a
	// quantity that goes down is sent as a negative difference.
	ReversalURL string `json:"reversal_url,omitempty"`
	// Preset is the preset the connector was made from (presets.go):
	// recorded, its values are the connector's own and edited freely.
	Preset string `json:"preset,omitempty"`

	// SAP (kind sap): OData v2 or v4 services, docs/modules/MES.md "SAP".
	SAP *SAPConfig `json:"sap,omitempty"`
	// Dynamics (kind dynamics): Microsoft Dynamics 365 Business Central or
	// Finance and Operations, docs/modules/MES.md "Microsoft Dynamics 365".
	Dynamics *DynamicsConfig `json:"dynamics,omitempty"`
	// Odoo (kind odoo): JSON-RPC, docs/modules/MES.md "Odoo".
	Odoo *OdooConfig `json:"odoo,omitempty"`
}

// Connector is an ERP connector.
type Connector struct {
	ID         int             `json:"id"`
	Name       string          `json:"name"`
	Kind       string          `json:"kind"` // rest | csv | sap | dynamics | odoo
	Config     ConnectorConfig `json:"config"`
	Mapping    erp.Mapping     `json:"mapping"`
	IntervalS  int             `json:"interval_s"`
	Enabled    bool            `json:"enabled"`
	HasSecret  bool            `json:"has_secret"`
	HasSecret2 bool            `json:"has_secret2"`
	LastRunAt  *time.Time      `json:"last_run_at,omitempty"`
	LastStatus string          `json:"last_status"`
	LastError  string          `json:"last_error,omitempty"`
	// Problems are the messages refused or without an answer and the records
	// not taken: what the errors page shows.
	Problems int `json:"problems"`
	// Secret is write-only: the token sent to the ERP, kept encrypted.
	Secret *string `json:"secret,omitempty"`
	// Secret2 is write-only too: a second secret (an API key sent in
	// api_key_header, the password of OAuth2's password grant).
	Secret2 *string `json:"secret2,omitempty"`
	// PresetParams fill a preset's {placeholders} when it is applied
	// (write-only, not kept).
	PresetParams map[string]string `json:"preset_params,omitempty"`
	OrgID        int               `json:"-"`
	secret       string
	secret2      string
}

var connCols = `id, org_id, name, kind, config, mapping, interval_s, enabled, secret, secret2, last_run_at, last_status, last_error,
	(SELECT COUNT(*) FROM erp_messages m WHERE m.connector_id = erp_connectors.id AND ` + msgStatus + ` IN ('refused','unknown'))
	+ (SELECT COUNT(*) FROM erp_import_errors e WHERE e.connector_id = erp_connectors.id)`

func scanConnector(sc interface{ Scan(...interface{}) error }) (*Connector, error) {
	var c Connector
	var cfg, mp []byte
	var last sql.NullTime
	if err := sc.Scan(&c.ID, &c.OrgID, &c.Name, &c.Kind, &cfg, &mp, &c.IntervalS, &c.Enabled, &c.secret, &c.secret2, &last, &c.LastStatus, &c.LastError, &c.Problems); err != nil {
		return nil, err
	}
	_ = json.Unmarshal(cfg, &c.Config)
	_ = json.Unmarshal(mp, &c.Mapping)
	c.HasSecret = c.secret != ""
	c.HasSecret2 = c.secret2 != ""
	c.LastRunAt = timePtr(last)
	return &c, nil
}

// ListConnectors lists the organization's connectors (org 0: everybody's).
func (s *Store) ListConnectors(ctx context.Context, org int) ([]Connector, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+connCols+` FROM erp_connectors WHERE ($1 = 0 OR org_id = $1) ORDER BY name`, org)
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
		out = append(out, *c)
	}
	return out, rows.Err()
}

// GetConnector reads one connector.
func (s *Store) GetConnector(ctx context.Context, org, id int) (*Connector, error) {
	c, err := scanConnector(s.DB.QueryRowContext(ctx, `SELECT `+connCols+` FROM erp_connectors WHERE id = $1 AND org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return c, err
}

// checkURL checks a URL the connector calls against the outbound policy
// (internal/netguard): http(s) without credentials, not the server itself, a
// link-local or metadata address, nor (with outbound_block_private) a
// private network. The policy is applied again at every connection.
func checkURL(raw, what string) error {
	if raw == "" {
		return nil
	}
	if err := netguard.ValidateURL(context.Background(), raw); err != nil {
		return invalid("%s: %v", what, err)
	}
	return nil
}

func checkConnector(c *Connector) error {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || len(c.Name) > 80 {
		return invalid("name: 1 to 80 characters")
	}
	switch c.Kind {
	case "rest", "csv", "sap", "dynamics", "odoo":
	default:
		return invalid("kind: rest, csv, sap, dynamics or odoo")
	}
	if c.IntervalS != 0 && c.IntervalS < 60 {
		return invalid("interval_s: 0 (manual runs only) or at least 60")
	}
	if err := checkURL(c.Config.PullURL, "pull_url"); err != nil {
		return err
	}
	if err := checkURL(c.Config.PushURL, "push_url"); err != nil {
		return err
	}
	if err := checkURL(c.Config.OperationPushURL, "operation_push_url"); err != nil {
		return err
	}
	if len(c.Config.ConfirmationIDPath) > 120 {
		return invalid("confirmation_id_path: up to 120 characters")
	}
	switch c.Config.ConfirmQuantities {
	case "", "difference", "total":
	default:
		return invalid("confirm_quantities: difference or total")
	}
	if err := checkREST(c); err != nil {
		return err
	}
	if c.Kind == "sap" {
		if err := checkSAP(c); err != nil {
			return err
		}
	} else {
		c.Config.SAP = nil
	}
	if c.Kind == "dynamics" {
		if err := checkDynamics(c); err != nil {
			return err
		}
	} else {
		c.Config.Dynamics = nil
	}
	if c.Kind == "odoo" {
		if err := checkOdoo(c); err != nil {
			return err
		}
	} else {
		c.Config.Odoo = nil
	}
	if _, err := erp.Delimiter(c.Config.Delimiter); err != nil {
		return invalid("%v", err)
	}
	if c.Config.ConfirmOn == "" {
		c.Config.ConfirmOn = StatusClosed
	}
	if c.Config.ConfirmOn != StatusClosed && c.Config.ConfirmOn != StatusCompleted {
		return invalid("confirm_on: closed or completed")
	}
	if c.Config.TimeZone != "" {
		if _, err := time.LoadLocation(c.Config.TimeZone); err != nil {
			return invalid("time_zone: unknown zone %q", c.Config.TimeZone)
		}
	}
	if strings.ContainsAny(c.Config.AuthHeader, "\r\n:") {
		return invalid("auth_header: a header name")
	}
	if err := c.Mapping.Validate(); err != nil {
		return invalid("%v", err)
	}
	return nil
}

// SaveConnector creates (id 0) or changes a connector. The secret is
// encrypted; an absent secret keeps the stored one, an empty one removes it.
func (s *Store) SaveConnector(ctx context.Context, org, id int, c *Connector) (*Connector, error) {
	if id == 0 && c.Config.Preset != "" {
		// A preset fills what the connector leaves empty, once, when it is
		// made; afterwards its values are the connector's own.
		if err := ApplyPreset(c, c.Config.Preset, c.PresetParams); err != nil {
			return nil, err
		}
	}
	if err := checkConnector(c); err != nil {
		return nil, err
	}
	cfg, _ := json.Marshal(c.Config)
	mp, _ := json.Marshal(c.Mapping)
	encrypt := func(p *string) (bool, string, error) {
		if p == nil {
			return false, "", nil
		}
		if *p == "" {
			return true, "", nil
		}
		enc, err := crypto.Encrypt(*p)
		if err != nil {
			return false, "", fmt.Errorf("encrypting the secret: %w", err)
		}
		return true, enc, nil
	}
	secretSet, secret, err := encrypt(c.Secret)
	if err != nil {
		return nil, err
	}
	secret2Set, secret2, err := encrypt(c.Secret2)
	if err != nil {
		return nil, err
	}
	if id == 0 {
		err = s.DB.QueryRowContext(ctx, `INSERT INTO erp_connectors (org_id, name, kind, config, mapping, interval_s, enabled, secret, secret2)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`, org, c.Name, c.Kind, cfg, mp, c.IntervalS, c.Enabled, secret, secret2).Scan(&id)
	} else {
		var res sql.Result
		res, err = s.DB.ExecContext(ctx, `UPDATE erp_connectors SET name=$3, kind=$4, config=$5, mapping=$6, interval_s=$7, enabled=$8,
			secret = CASE WHEN $9 THEN $10 ELSE secret END, secret2 = CASE WHEN $11 THEN $12 ELSE secret2 END, updated_at=NOW()
			WHERE id = $1 AND org_id = $2`,
			id, org, c.Name, c.Kind, cfg, mp, c.IntervalS, c.Enabled, secretSet, secret, secret2Set, secret2)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return nil, ErrNotFound
			}
		}
	}
	if err != nil {
		if pqUnique(err) {
			return nil, invalid("a connector named %q exists already", c.Name)
		}
		return nil, err
	}
	return s.GetConnector(ctx, org, id)
}

// DeleteConnector deletes a connector; its orders stay.
func (s *Store) DeleteConnector(ctx context.Context, org, id int) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM erp_connectors WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RunResult is what one import or export did.
type RunResult struct {
	Direction string   `json:"direction"`
	Created   int      `json:"created"`
	Updated   int      `json:"updated"`
	Skipped   int      `json:"skipped"`
	Errors    int      `json:"errors"`
	Messages  []string `json:"messages,omitempty"`
	Orders    []string `json:"orders,omitempty"`
}

func (r *RunResult) note(format string, a ...interface{}) {
	if len(r.Messages) < 50 {
		r.Messages = append(r.Messages, fmt.Sprintf(format, a...))
	}
}

// refuse notes why a record was not taken, and answers it.
func (r *RunResult) refuse(format string, a ...interface{}) string {
	r.note(format, a...)
	return fmt.Sprintf(format, a...)
}

func (s *Store) logRun(ctx context.Context, c *Connector, r *RunResult, failure error) {
	status, detail := "ok", strings.Join(r.Messages, "; ")
	if failure != nil {
		status, detail = "error", failure.Error()
	} else if r.Errors > 0 {
		status = "partial"
	}
	if len(detail) > 2000 {
		detail = detail[:2000]
	}
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO erp_runs (org_id, connector_id, direction, created, updated, skipped, errors, detail)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, c.OrgID, c.ID, r.Direction, r.Created, r.Updated, r.Skipped, r.Errors, detail)
	errText := ""
	if failure != nil {
		errText = detail
	}
	_, _ = s.DB.ExecContext(ctx, `UPDATE erp_connectors SET last_run_at = NOW(), last_status = $2, last_error = $3 WHERE id = $1`,
		c.ID, status, errText)
}

// connectorZone is the connector's zone, else the organization's, else the
// server's.
func (s *Store) connectorZone(ctx context.Context, org int, c *Connector) *time.Location {
	if c.Config.TimeZone != "" {
		if l, err := time.LoadLocation(c.Config.TimeZone); err == nil {
			return l
		}
	}
	return s.zone(ctx, org)
}

// ImportRecords turns ERP records into orders, idempotently: a record
// already imported with the same content is skipped; a changed one updates
// its order while the order has not started, and is skipped (and reported)
// after; an order code that exists from somewhere else is not touched.
func (s *Store) ImportRecords(ctx context.Context, org int, c *Connector, recs []erp.Record, by string) *RunResult {
	r := &RunResult{Direction: "import"}
	loc := s.connectorZone(ctx, org, c)
	assets := s.assetNames(ctx, org)
	issues := s.importIssues(ctx, org, c)
	for _, rec := range recs {
		why := ""
		eo, err := rec.ToOrder(c.Config.DateLayout, loc)
		var in *OrderInput
		if err == nil {
			in, err = recordInput(eo, assets)
		}
		if err != nil {
			r.Errors++
			why = err.Error()
			r.note("%s", why)
		} else {
			why = s.importOne(ctx, org, c, eo, in, rec.Hash(), by, r)
		}
		issues.report(ctx, rec, why)
	}
	s.kick()
	return r
}

// assetNames are the organization's machines by lower-case name.
func (s *Store) assetNames(ctx context.Context, org int) map[string]int {
	assets := map[string]int{}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, name FROM assets WHERE org_id = $1`, org)
	if err != nil {
		return assets
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int
		var name string
		if rows.Scan(&id, &name) == nil {
			assets[strings.ToLower(name)] = id
		}
	}
	return assets
}

// recordInput is what an ERP record sets on an order: only what it carries,
// so a field the ERP left out keeps its value on an update.
func recordInput(eo *erp.Order, assets map[string]int) (*OrderInput, error) {
	in := &OrderInput{Code: &eo.Code, Quantity: eo.Quantity, PlannedStart: eo.PlannedStart, PlannedEnd: eo.PlannedEnd,
		IdealCycleS: eo.IdealCycleS, fromERP: true}
	if len(eo.Custom) > 0 {
		// Only what the record carries: a field the ERP leaves out keeps
		// the value given here.
		in.Custom = map[string]interface{}{}
		for k, v := range eo.Custom {
			in.Custom[k] = v
		}
	}
	for _, f := range []struct {
		v   *string
		dst **string
	}{{&eo.Item, &in.Item}, {&eo.ItemDescription, &in.ItemDescription}, {&eo.UOM, &in.UOM}, {&eo.Line, &in.Line}, {&eo.Notes, &in.Notes}} {
		if *f.v != "" {
			*f.dst = f.v
		}
	}
	if eo.Machine != "" {
		id, ok := assets[strings.ToLower(eo.Machine)]
		if !ok {
			return nil, fmt.Errorf("order %s: no machine named %q", eo.Code, eo.Machine)
		}
		in.AssetID = &id
	}
	if len(eo.Operations) > 0 {
		// The ERP's routing: each operation's machine by its name or its
		// work center's (an operation of a machine nobody named here has
		// none: it runs by hand).
		steps := make([]RoutingStep, len(eo.Operations))
		for i, op := range eo.Operations {
			name := op.Name
			if name == "" {
				name = op.Number
			}
			steps[i] = RoutingStep{Step: op.Step(), Operation: name, WorkCenter: op.WorkCenter, Machine: op.Machine,
				Quantity: op.Quantity, ExternalRef: op.Number}
			if len(op.Custom) > 0 {
				steps[i].Custom = map[string]interface{}{}
				for k, v := range op.Custom {
					steps[i].Custom[k] = v
				}
			}
			if op.SetupS != nil {
				steps[i].SetupS = *op.SetupS
			}
			if op.RunS != nil {
				steps[i].RunS = *op.RunS
			}
			if steps[i].Machine == "" {
				steps[i].Machine = op.WorkCenter
			}
		}
		raw := routingJSON(steps)
		in.Routing = &raw
		in.lenientRouting = true
	}
	return in, nil
}

// importOne creates or updates the order of one record; it answers why
// the record was not taken ("" when it was).
func (s *Store) importOne(ctx context.Context, org int, c *Connector, eo *erp.Order, in *OrderInput, hash, by string, r *RunResult) string {
	var prevHash string
	var prevOrder sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT hash, order_id FROM erp_imports WHERE connector_id = $1 AND external_ref = $2`,
		c.ID, eo.ExternalRef).Scan(&prevHash, &prevOrder)
	switch {
	case err == nil && prevHash == hash:
		r.Skipped++
		return ""
	case err == nil && prevOrder.Valid:
		return s.updateImported(ctx, org, c, eo, in, prevOrder.Int64, hash, r)
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		r.Errors++
		return r.refuse("order %s: %v", eo.Code, err)
	}
	if existing, _ := s.OrderByCode(ctx, org, eo.Code); existing != nil {
		r.Skipped++
		return r.refuse("order %s exists already and did not come from this connector", eo.Code)
	}
	o, err := s.CreateOrder(ctx, org, in, by, "erp:"+c.Name, c.ID, eo.ExternalRef)
	if err != nil {
		r.Errors++
		return r.refuse("order %s: %v", eo.Code, err)
	}
	if c.Config.ReleaseOnImport {
		_, _ = s.ApplyAction(ctx, org, o.ID, ActionRelease, by, "ERP import")
	}
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO erp_imports (connector_id, external_ref, org_id, order_id, hash) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (connector_id, external_ref) DO UPDATE SET order_id = EXCLUDED.order_id, hash = EXCLUDED.hash, imported_at = NOW()`,
		c.ID, eo.ExternalRef, org, o.ID, hash)
	r.Created++
	r.Orders = append(r.Orders, eo.Code)
	return ""
}

// updateImported updates an order the connector imported before, while it
// has not started.
func (s *Store) updateImported(ctx context.Context, org int, c *Connector, eo *erp.Order, in *OrderInput, id int64, hash string, r *RunResult) string {
	o, err := s.GetOrder(ctx, org, id)
	if err != nil || (o.Status != StatusPlanned && o.Status != StatusReleased) {
		r.Skipped++
		return r.refuse("order %s changed in the ERP after it started: not updated", eo.Code)
	}
	if _, err := s.UpdateOrder(ctx, org, o.ID, in); err != nil {
		r.Errors++
		return r.refuse("order %s: %v", eo.Code, err)
	}
	_, _ = s.DB.ExecContext(ctx, `UPDATE erp_imports SET hash = $3, imported_at = NOW() WHERE connector_id = $1 AND external_ref = $2`,
		c.ID, eo.ExternalRef, hash)
	r.Updated++
	r.Orders = append(r.Orders, eo.Code)
	return ""
}

// confirmsOperations: the connector confirms a routing operation by
// operation.
func (c *Connector) confirmsOperations() bool { return c.Config.ConfirmOperations || c.Kind == "sap" }

// errOutcomeUnknown: the request went out and no answer said what the ERP
// did with it.
var errOutcomeUnknown = errors.New("outcome unknown: the request reached the ERP, no answer came back")

// doTracked sends req and, when it fails after the request was written,
// wraps the error in errOutcomeUnknown; an answer of 502 or 504 (a gateway
// in between that may have passed it on) is unknown too. A request that
// never got out (no connection, refused by the outbound policy, a dial
// timeout) fails plain: it can be sent again.
func doTracked(client *http.Client, req *http.Request) (*http.Response, error) {
	var wrote atomic.Bool
	trace := &httptrace.ClientTrace{WroteRequest: func(i httptrace.WroteRequestInfo) {
		if i.Err == nil {
			wrote.Store(true)
		}
	}}
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
	// net/http replays on its own a request with an Idempotency-Key whose
	// reused connection dropped; an ERP that ignores the key would book it
	// twice. Without GetBody the transport cannot replay it.
	req.GetBody = nil
	resp, err := client.Do(req)
	if err != nil {
		if wrote.Load() {
			return nil, fmt.Errorf("%w (%v)", errOutcomeUnknown, err)
		}
		return nil, err
	}
	if resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusGatewayTimeout {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("%w (a gateway answered %d)", errOutcomeUnknown, resp.StatusCode)
	}
	return resp, nil
}

// ExportCSV writes the messages due about orders as CSV and, with mark,
// records them as sent: the next export does not repeat them.
func (s *Store) ExportCSV(ctx context.Context, org int, c *Connector, mark bool) ([]byte, *RunResult, error) {
	return s.downloadCSV(ctx, org, c, mark, false)
}

// ExportOperationsCSV is ExportCSV for the messages about operations.
func (s *Store) ExportOperationsCSV(ctx context.Context, org int, c *Connector, mark bool) ([]byte, *RunResult, error) {
	return s.downloadCSV(ctx, org, c, mark, true)
}

func (s *Store) downloadCSV(ctx context.Context, org int, c *Connector, mark, byOperation bool) ([]byte, *RunResult, error) {
	b, r, claimed, err := s.writeCSV(ctx, org, c, mark, byOperation)
	// A download has no answer to wait for: handed out is sent.
	for _, id := range claimed {
		s.settleMessage(ctx, id, "", nil)
	}
	return b, r, err
}

// writeCSV writes the messages due, of orders or of operations, answering,
// with mark, those it claimed: claimed before they are written and only the
// claimed ones written, so two exports that meet write each once. A file has
// no answer: a correction goes in it as a difference, never as a reversal.
func (s *Store) writeCSV(ctx context.Context, org int, c *Connector, mark, byOperation bool) ([]byte, *RunResult, []int64, error) {
	r := &RunResult{Direction: "export"}
	due := s.ordersDue
	if byOperation {
		due = s.operationsDue
	}
	list, err := due(ctx, org, c, 0)
	if err != nil {
		return nil, r, nil, err
	}
	var orders []erp.Confirmation
	var ops []erp.OperationConfirmation
	var claimed []int64
	st := &erp.JSONStyle{Layout: c.Config.DateLayout}
	for i := range list {
		m, nerr := s.nextOutgoing(ctx, org, c, &list[i])
		if nerr != nil {
			return nil, r, claimed, nerr
		}
		if m == nil {
			continue
		}
		var doc map[string]interface{}
		if byOperation {
			doc = m.operationConfirmation().JSON(&c.Mapping, st)
		} else {
			doc = m.confirmation().JSON(&c.Mapping, c.Config.DateLayout)
		}
		if mark {
			if !s.claimMessage(ctx, m, doc) {
				continue // another export has it
			}
			claimed = append(claimed, m.ID)
			r.Created++
			r.Orders = append(r.Orders, list[i].label())
		}
		if byOperation {
			ops = append(ops, *m.operationConfirmation())
		} else {
			orders = append(orders, *m.confirmation())
		}
	}
	delim, _ := erp.Delimiter(c.Config.Delimiter)
	var b bytes.Buffer
	if byOperation {
		err = erp.WriteOperationsCSV(&b, delim, &c.Mapping, c.Config.DateLayout, ops)
	} else {
		err = erp.WriteCSV(&b, delim, &c.Mapping, c.Config.DateLayout, orders)
	}
	if err != nil {
		for _, id := range claimed {
			s.settleMessage(ctx, id, "", err)
		}
		return nil, &RunResult{Direction: "export"}, nil, err
	}
	if mark {
		s.logRun(ctx, c, r, nil)
	}
	return b.Bytes(), r, claimed, nil
}

// ImportCSV reads orders from a CSV upload.
func (s *Store) ImportCSV(ctx context.Context, org int, c *Connector, body io.Reader, by string) (*RunResult, error) {
	delim, _ := erp.Delimiter(c.Config.Delimiter)
	recs, err := erp.ParseCSV(io.LimitReader(body, 20<<20), delim, &c.Mapping)
	if err != nil {
		res := &RunResult{Direction: "import", Errors: 1}
		s.logRun(ctx, c, res, err)
		return nil, invalid("%v", err)
	}
	res := s.ImportRecords(ctx, org, c, recs, by)
	s.logRun(ctx, c, res, nil)
	return res, nil
}

// ERPDir is where the CSV connectors' files live: {dir}/{org}/{connector}/in
// and …/out. Set by core-api from OPENEDGE_ERP_DIR.
var ERPDir = "/var/lib/openedge/erp"

func (s *Store) connectorDir(c *Connector, sub string) string {
	return filepath.Join(ERPDir, fmt.Sprint(c.OrgID), fmt.Sprint(c.ID), sub)
}

// Run runs a connector once: import, then export of the confirmations.
func (s *Store) Run(ctx context.Context, org int, c *Connector, by string) ([]*RunResult, error) {
	var out []*RunResult
	switch c.Kind {
	case "rest":
		return s.runREST(ctx, org, c, by)
	case "sap":
		return s.runSAP(ctx, org, c, by)
	case "dynamics":
		rc, err := c.Config.Dynamics.restView(c)
		if err != nil {
			res := &RunResult{Direction: "import"}
			s.logRun(ctx, c, res, err)
			return []*RunResult{res}, err
		}
		return s.runREST(ctx, org, rc, by)
	case "odoo":
		return s.runOdoo(ctx, org, c, by)
	case "csv":
		res, err := s.importDir(ctx, org, c, by)
		s.logRun(ctx, c, res, err)
		out = append(out, res)
		if err != nil {
			return out, err
		}
		exp, err := s.exportDir(ctx, org, c)
		out = append(out, exp)
		if err != nil {
			s.logRun(ctx, c, exp, err)
			return out, err
		}
	}
	return out, nil
}

// importDir reads every *.csv in the connector's in directory, oldest
// first, and moves each to in/done when read.
func (s *Store) importDir(ctx context.Context, org int, c *Connector, by string) (*RunResult, error) {
	res := &RunResult{Direction: "import"}
	dir := s.connectorDir(c, "in")
	if err := os.MkdirAll(filepath.Join(dir, "done"), 0o750); err != nil {
		return res, err
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.csv"))
	if err != nil {
		return res, err
	}
	sort.Strings(files)
	delim, _ := erp.Delimiter(c.Config.Delimiter)
	for _, f := range files {
		fh, err := os.Open(f) // #nosec G304 -- a path under the connector's own directory
		if err != nil {
			res.Errors++
			res.note("%s: %v", filepath.Base(f), err)
			continue
		}
		recs, err := erp.ParseCSV(io.LimitReader(fh, 20<<20), delim, &c.Mapping)
		_ = fh.Close()
		if err != nil {
			res.Errors++
			res.note("%s: %v", filepath.Base(f), err)
			_ = os.Rename(f, filepath.Join(dir, "done", filepath.Base(f)+".error"))
			continue
		}
		r := s.ImportRecords(ctx, org, c, recs, by)
		res.Created += r.Created
		res.Updated += r.Updated
		res.Skipped += r.Skipped
		res.Errors += r.Errors
		res.Orders = append(res.Orders, r.Orders...)
		for _, m := range r.Messages {
			res.note("%s: %s", filepath.Base(f), m)
		}
		_ = os.Rename(f, filepath.Join(dir, "done", filepath.Base(f)))
	}
	return res, nil
}

// exportDir writes the pending confirmations to out/confirmations-{time}.csv
// (and those of operations to out/operations-{time}.csv). Each is claimed
// before it is written and only the claimed ones are written, so two
// core-api that meet write a confirmation into one file only; a file that
// cannot be written gives its claims back.
func (s *Store) exportDir(ctx context.Context, org int, c *Connector) (*RunResult, error) {
	dir := s.connectorDir(c, "out")
	write := func(prefix string, b []byte, claimed []int64) error {
		err := os.MkdirAll(dir, 0o750)
		if err == nil {
			name := filepath.Join(dir, prefix+"-"+s.now().UTC().Format("20060102T150405Z")+".csv")
			err = os.WriteFile(name, b, 0o640)
		}
		for _, id := range claimed {
			s.settleMessage(ctx, id, "", err)
		}
		return err
	}
	if c.confirmsOperations() {
		b, _, claimed, err := s.writeCSV(ctx, org, c, true, true)
		if err != nil {
			return &RunResult{Direction: "export"}, err
		}
		if len(claimed) > 0 {
			if err = write("operations", b, claimed); err != nil {
				return &RunResult{Direction: "export"}, err
			}
		}
	}
	b, res, claimed, err := s.writeCSV(ctx, org, c, true, false)
	if err != nil || len(claimed) == 0 {
		return res, err
	}
	if err = write("confirmations", b, claimed); err != nil {
		return &RunResult{Direction: "export"}, err
	}
	return res, nil
}

// ERPRun is one recorded run.
type ERPRun struct {
	ID        int64     `json:"id"`
	Direction string    `json:"direction"`
	StartedAt time.Time `json:"started_at"`
	Created   int       `json:"created"`
	Updated   int       `json:"updated"`
	Skipped   int       `json:"skipped"`
	Errors    int       `json:"errors"`
	Detail    string    `json:"detail"`
}

// Runs lists a connector's last runs.
func (s *Store) Runs(ctx context.Context, org, id int) ([]ERPRun, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, direction, started_at, created, updated, skipped, errors, detail FROM erp_runs
		WHERE connector_id = $1 AND org_id = $2 ORDER BY started_at DESC, id DESC LIMIT 50`, id, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []ERPRun{}
	for rows.Next() {
		var r ERPRun
		if err := rows.Scan(&r.ID, &r.Direction, &r.StartedAt, &r.Created, &r.Updated, &r.Skipped, &r.Errors, &r.Detail); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
