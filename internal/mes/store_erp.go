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

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/customfields"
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

	// SAP (kind sap): OData v2 or v4 services, docs/MES.md "SAP".
	SAP *SAPConfig `json:"sap,omitempty"`
}

// Connector is an ERP connector.
type Connector struct {
	ID         int             `json:"id"`
	Name       string          `json:"name"`
	Kind       string          `json:"kind"` // rest | csv
	Config     ConnectorConfig `json:"config"`
	Mapping    erp.Mapping     `json:"mapping"`
	IntervalS  int             `json:"interval_s"`
	Enabled    bool            `json:"enabled"`
	HasSecret  bool            `json:"has_secret"`
	LastRunAt  *time.Time      `json:"last_run_at,omitempty"`
	LastStatus string          `json:"last_status"`
	LastError  string          `json:"last_error,omitempty"`
	// Secret is write-only: the token sent to the ERP, kept encrypted.
	Secret *string `json:"secret,omitempty"`
	OrgID  int     `json:"-"`
	secret string
}

const connCols = `id, org_id, name, kind, config, mapping, interval_s, enabled, secret, last_run_at, last_status, last_error`

func scanConnector(sc interface{ Scan(...interface{}) error }) (*Connector, error) {
	var c Connector
	var cfg, mp []byte
	var last sql.NullTime
	if err := sc.Scan(&c.ID, &c.OrgID, &c.Name, &c.Kind, &cfg, &mp, &c.IntervalS, &c.Enabled, &c.secret, &last, &c.LastStatus, &c.LastError); err != nil {
		return nil, err
	}
	_ = json.Unmarshal(cfg, &c.Config)
	_ = json.Unmarshal(mp, &c.Mapping)
	c.HasSecret = c.secret != ""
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
	if c.Kind != "rest" && c.Kind != "csv" && c.Kind != "sap" {
		return invalid("kind: rest, csv or sap")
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
	if c.Kind == "sap" {
		if err := checkSAP(c); err != nil {
			return err
		}
	} else {
		c.Config.SAP = nil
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
	if err := checkConnector(c); err != nil {
		return nil, err
	}
	cfg, _ := json.Marshal(c.Config)
	mp, _ := json.Marshal(c.Mapping)
	secretSet, secret := false, ""
	if c.Secret != nil {
		secretSet = true
		if *c.Secret != "" {
			enc, err := crypto.Encrypt(*c.Secret)
			if err != nil {
				return nil, fmt.Errorf("encrypting the secret: %w", err)
			}
			secret = enc
		}
	}
	var err error
	if id == 0 {
		err = s.DB.QueryRowContext(ctx, `INSERT INTO erp_connectors (org_id, name, kind, config, mapping, interval_s, enabled, secret)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id`, org, c.Name, c.Kind, cfg, mp, c.IntervalS, c.Enabled, secret).Scan(&id)
	} else {
		var res sql.Result
		res, err = s.DB.ExecContext(ctx, `UPDATE erp_connectors SET name=$3, kind=$4, config=$5, mapping=$6, interval_s=$7, enabled=$8,
			secret = CASE WHEN $9 THEN $10 ELSE secret END, updated_at=NOW() WHERE id = $1 AND org_id = $2`,
			id, org, c.Name, c.Kind, cfg, mp, c.IntervalS, c.Enabled, secretSet, secret)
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

// ImportRecords turns ERP records into orders, idempotently: a record
// already imported with the same content is skipped; a changed one updates
// its order while the order has not started, and is skipped (and reported)
// after; an order code that exists from somewhere else is not touched.
func (s *Store) ImportRecords(ctx context.Context, org int, c *Connector, recs []erp.Record, by string) *RunResult {
	r := &RunResult{Direction: "import"}
	// The connector's zone, else the organization's, else the server's.
	loc := s.zone(ctx, org)
	if c.Config.TimeZone != "" {
		if l, err := time.LoadLocation(c.Config.TimeZone); err == nil {
			loc = l
		}
	}
	assets := s.assetNames(ctx, org)
	for _, rec := range recs {
		eo, err := rec.ToOrder(c.Config.DateLayout, loc)
		if err != nil {
			r.Errors++
			r.note("%v", err)
			continue
		}
		in, err := recordInput(eo, assets)
		if err != nil {
			r.Errors++
			r.note("%v", err)
			continue
		}
		s.importOne(ctx, org, c, eo, in, rec.Hash(), by, r)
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

// importOne creates or updates the order of one record.
func (s *Store) importOne(ctx context.Context, org int, c *Connector, eo *erp.Order, in *OrderInput, hash, by string, r *RunResult) {
	var prevHash string
	var prevOrder sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT hash, order_id FROM erp_imports WHERE connector_id = $1 AND external_ref = $2`,
		c.ID, eo.ExternalRef).Scan(&prevHash, &prevOrder)
	switch {
	case err == nil && prevHash == hash:
		r.Skipped++
		return
	case err == nil && prevOrder.Valid:
		s.updateImported(ctx, org, c, eo, in, prevOrder.Int64, hash, r)
		return
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		r.Errors++
		r.note("order %s: %v", eo.Code, err)
		return
	}
	if existing, _ := s.OrderByCode(ctx, org, eo.Code); existing != nil {
		r.Skipped++
		r.note("order %s exists already and did not come from this connector", eo.Code)
		return
	}
	o, err := s.CreateOrder(ctx, org, in, by, "erp:"+c.Name, c.ID, eo.ExternalRef)
	if err != nil {
		r.Errors++
		r.note("order %s: %v", eo.Code, err)
		return
	}
	if c.Config.ReleaseOnImport {
		_, _ = s.ApplyAction(ctx, org, o.ID, ActionRelease, by, "ERP import")
	}
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO erp_imports (connector_id, external_ref, org_id, order_id, hash) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (connector_id, external_ref) DO UPDATE SET order_id = EXCLUDED.order_id, hash = EXCLUDED.hash, imported_at = NOW()`,
		c.ID, eo.ExternalRef, org, o.ID, hash)
	r.Created++
	r.Orders = append(r.Orders, eo.Code)
}

// updateImported updates an order the connector imported before, while it
// has not started.
func (s *Store) updateImported(ctx context.Context, org int, c *Connector, eo *erp.Order, in *OrderInput, id int64, hash string, r *RunResult) {
	o, err := s.GetOrder(ctx, org, id)
	if err != nil || (o.Status != StatusPlanned && o.Status != StatusReleased) {
		r.Skipped++
		r.note("order %s changed in the ERP after it started: not updated", eo.Code)
		return
	}
	if _, err := s.UpdateOrder(ctx, org, o.ID, in); err != nil {
		r.Errors++
		r.note("order %s: %v", eo.Code, err)
		return
	}
	_, _ = s.DB.ExecContext(ctx, `UPDATE erp_imports SET hash = $3, imported_at = NOW() WHERE connector_id = $1 AND external_ref = $2`,
		c.ID, eo.ExternalRef, hash)
	r.Updated++
	r.Orders = append(r.Orders, eo.Code)
}

// PendingConfirmations are the connector's orders that reached the
// confirming state and were not confirmed yet, oldest first, at most 1000 a
// run (the next run sends the rest). They are read by the connector, so
// another connector's or the manual orders never crowd them out.
func (s *Store) PendingConfirmations(ctx context.Context, org int, c *Connector) ([]Order, error) {
	states := []string{StatusClosed}
	if c.Config.ConfirmOn == StatusCompleted {
		states = []string{StatusCompleted, StatusClosed}
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+orderCols+orderFrom+` WHERE o.org_id = $1 AND o.connector_id = $2 AND o.status = ANY($3)
		AND NOT EXISTS (SELECT 1 FROM erp_confirmations x WHERE x.connector_id = $2 AND x.order_id = o.id)
		-- A routing confirmed operation by operation is not confirmed again as a whole.
		AND (NOT $4 OR NOT EXISTS (SELECT 1 FROM production_order_operations x WHERE x.order_id = o.id))
		ORDER BY o.id LIMIT 1000`, org, c.ID, pq.Array(states), c.confirmsOperations())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Order{}
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

func confirmationOf(o *Order) erp.Confirmation {
	return erp.Confirmation{Code: o.Code, ExternalRef: o.ExternalRef, Item: o.Item, Status: o.Status, Good: o.Good, Scrap: o.Scrap,
		UOM: o.UOM, Machine: o.AssetName, StartedAt: o.StartedAt, CompletedAt: o.CompletedAt, ClosedAt: o.ClosedAt,
		Custom: customfields.RawTexts(o.Custom)}
}

// confirmsOperations: the connector confirms a routing operation by
// operation.
func (c *Connector) confirmsOperations() bool { return c.Config.ConfirmOperations || c.Kind == "sap" }

// claimConfirmation records, before it is sent, that a confirmation is
// being sent (table erp_confirmations by order, erp_operation_confirmations
// by operation, status "sending"): the primary key lets one claim win, so a
// confirmation is sent once even when two runs or two core-api meet.
// Afterwards, by what became of the send (settleConfirmation):
//   - sent: the ERP accepted it; its id is kept (status "sent");
//   - refused, or never left: the ERP answered no, or the request was not
//     written; the claim is given back and the next run sends it again;
//   - unknown: the request was written and no answer came (timeout, cut
//     connection, a gateway's 502/504); the claim stays (status "unknown")
//     and it is not sent again on its own — someone checks the ERP and
//     requeues it (RequeueConfirmations).
//
// A core-api that stops between the claim and the answer leaves it
// "sending": not sent again either (at most once).
func (s *Store) claimConfirmation(ctx context.Context, org int, c *Connector, byOperation bool, id int64, payload interface{}) bool {
	doc, _ := json.Marshal(payload)
	table, col := confirmationTable(byOperation)
	var one int
	err := s.DB.QueryRowContext(ctx, `INSERT INTO `+table+` (connector_id, `+col+`, org_id, payload, status) VALUES ($1,$2,$3,$4,'sending')
		ON CONFLICT (connector_id, `+col+`) DO NOTHING RETURNING 1`, c.ID, id, org, doc).Scan(&one)
	return err == nil
}

func (s *Store) releaseConfirmation(ctx context.Context, c *Connector, byOperation bool, id int64) {
	table, col := confirmationTable(byOperation)
	_, _ = s.DB.ExecContext(ctx, `DELETE FROM `+table+` WHERE connector_id = $1 AND `+col+` = $2 AND status = 'sending'`, c.ID, id)
}

func (s *Store) confirmed(ctx context.Context, c *Connector, byOperation bool, id int64, externalID string) {
	table, col := confirmationTable(byOperation)
	_, _ = s.DB.ExecContext(ctx, `UPDATE `+table+` SET external_id = $3, sent_at = NOW(), status = 'sent' WHERE connector_id = $1 AND `+col+` = $2`,
		c.ID, id, externalID)
}

// settleConfirmation records what became of a claimed confirmation's send
// (claimConfirmation): sent, given back, or left unknown.
func (s *Store) settleConfirmation(ctx context.Context, c *Connector, byOperation bool, id int64, externalID string, err error) {
	table, col := confirmationTable(byOperation)
	switch {
	case err == nil:
		s.confirmed(ctx, c, byOperation, id, externalID)
	case errors.Is(err, errOutcomeUnknown):
		_, _ = s.DB.ExecContext(ctx, `UPDATE `+table+` SET status = 'unknown', sent_at = NOW() WHERE connector_id = $1 AND `+col+` = $2`, c.ID, id)
	default:
		s.releaseConfirmation(ctx, c, byOperation, id)
	}
}

// staleSending is how long a confirmation may stay "sending" before a
// requeue counts it as abandoned (a core-api stopped mid-send).
const staleSending = 15 * time.Minute

// RequeueConfirmations gives back a connector's confirmations whose outcome
// is unknown (and those left "sending" for longer than staleSending): the
// next run sends them again. Call it once the ERP has been checked and
// does not have them — sending is at most once, so this is the one way a
// confirmation goes out twice.
func (s *Store) RequeueConfirmations(ctx context.Context, org, connectorID int) (int, error) {
	n := 0
	for _, byOperation := range []bool{false, true} {
		table, _ := confirmationTable(byOperation)
		res, err := s.DB.ExecContext(ctx, `DELETE FROM `+table+` WHERE connector_id = $1 AND org_id = $2
			AND (status = 'unknown' OR (status = 'sending' AND sent_at < NOW() - make_interval(secs => $3)))`,
			connectorID, org, staleSending.Seconds())
		if err != nil {
			return n, err
		}
		k, _ := res.RowsAffected()
		n += int(k)
	}
	return n, nil
}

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

func confirmationTable(byOperation bool) (string, string) {
	if byOperation {
		return "erp_operation_confirmations", "operation_id"
	}
	return "erp_confirmations", "order_id"
}

// PendingOperation is an operation completed and not confirmed yet, with
// its order.
type PendingOperation struct {
	Order     Order
	Operation Operation
}

// PendingOperationConfirmations are the completed operations of the
// connector's orders not confirmed yet, in the order they completed.
func (s *Store) PendingOperationConfirmations(ctx context.Context, org int, c *Connector) ([]PendingOperation, error) {
	if !c.confirmsOperations() {
		return nil, nil
	}
	ops, err := s.queryOperations(ctx, s.DB, `WHERE op.org_id = $1 AND o.connector_id = $2 AND op.status = 'completed'
		AND NOT EXISTS (SELECT 1 FROM erp_operation_confirmations x WHERE x.connector_id = $2 AND x.operation_id = op.id)
		ORDER BY op.completed_at, op.id LIMIT 1000`, org, c.ID)
	if err != nil {
		return nil, err
	}
	orders := map[int64]*Order{}
	out := make([]PendingOperation, 0, len(ops))
	for i := range ops {
		o := orders[ops[i].OrderID]
		if o == nil {
			if o, err = s.GetOrder(ctx, org, ops[i].OrderID); err != nil {
				continue
			}
			orders[o.ID] = o
		}
		out = append(out, PendingOperation{Order: *o, Operation: ops[i]})
	}
	return out, nil
}

// operationConfirmationOf is an operation's confirmation: its ERP number
// (or its sequence, four digits), final for the last stage's.
func operationConfirmationOf(o *Order, op *Operation) erp.OperationConfirmation {
	num := op.ExternalRef
	if num == "" {
		num = fmt.Sprintf("%04d", op.Seq)
	}
	return erp.OperationConfirmation{Code: o.Code, ExternalRef: o.ExternalRef, Operation: num, OperationName: op.Name,
		WorkCenter: op.WorkCenter, Machine: op.AssetName, Good: op.Good, Scrap: op.Scrap, UOM: o.UOM, StartedAt: op.StartedAt,
		CompletedAt: op.CompletedAt, Final: op.Last, Custom: customfields.RawTexts(op.Custom)}
}

// ExportOperationsCSV writes the pending operation confirmations as CSV
// and, with mark, records them as sent.
func (s *Store) ExportOperationsCSV(ctx context.Context, org int, c *Connector, mark bool) ([]byte, *RunResult, error) {
	r := &RunResult{Direction: "export"}
	b, r, claimed, err := s.exportOperationsCSV(ctx, org, c, mark)
	// A download has no answer to wait for: handed out is sent.
	for _, id := range claimed {
		s.confirmed(ctx, c, true, id, "")
	}
	return b, r, err
}

// exportOperationsCSV is ExportOperationsCSV answering, with mark, the
// operations it claimed. With mark a confirmation is claimed before it is
// written, and only the claimed ones are written: two exports that meet
// write each confirmation once.
func (s *Store) exportOperationsCSV(ctx context.Context, org int, c *Connector, mark bool) ([]byte, *RunResult, []int64, error) {
	r := &RunResult{Direction: "export"}
	pending, err := s.PendingOperationConfirmations(ctx, org, c)
	if err != nil {
		return nil, r, nil, err
	}
	st := &erp.JSONStyle{Layout: c.Config.DateLayout}
	list := make([]erp.OperationConfirmation, 0, len(pending))
	var claimed []int64
	for i := range pending {
		conf := operationConfirmationOf(&pending[i].Order, &pending[i].Operation)
		conf.Labor = s.laborOf(ctx, org, pending[i].Order.ID, pending[i].Operation.ID)
		if mark {
			if !s.claimConfirmation(ctx, org, c, true, pending[i].Operation.ID, conf.JSON(&c.Mapping, st)) {
				continue // another export has it
			}
			claimed = append(claimed, pending[i].Operation.ID)
			r.Created++
			r.Orders = append(r.Orders, pending[i].Order.Code+"/"+conf.Operation)
		}
		list = append(list, conf)
	}
	delim, _ := erp.Delimiter(c.Config.Delimiter)
	var b bytes.Buffer
	if err := erp.WriteOperationsCSV(&b, delim, &c.Mapping, c.Config.DateLayout, list); err != nil {
		for _, id := range claimed {
			s.releaseConfirmation(ctx, c, true, id)
		}
		return nil, &RunResult{Direction: "export"}, nil, err
	}
	if mark {
		s.logRun(ctx, c, r, nil)
	}
	return b.Bytes(), r, claimed, nil
}

// ExportCSV writes the pending confirmations as CSV and, with mark, records
// them as sent: the next export does not repeat them.
func (s *Store) ExportCSV(ctx context.Context, org int, c *Connector, mark bool) ([]byte, *RunResult, error) {
	r := &RunResult{Direction: "export"}
	b, r, claimed, err := s.exportCSV(ctx, org, c, mark)
	for _, id := range claimed {
		s.confirmed(ctx, c, false, id, "")
	}
	return b, r, err
}

// exportCSV is ExportCSV answering, with mark, the orders it claimed:
// claimed before written, only the claimed ones written (as
// exportOperationsCSV).
func (s *Store) exportCSV(ctx context.Context, org int, c *Connector, mark bool) ([]byte, *RunResult, []int64, error) {
	r := &RunResult{Direction: "export"}
	pending, err := s.PendingConfirmations(ctx, org, c)
	if err != nil {
		return nil, r, nil, err
	}
	list := make([]erp.Confirmation, 0, len(pending))
	var claimed []int64
	for i := range pending {
		conf := confirmationOf(&pending[i])
		conf.Labor = s.laborOf(ctx, org, pending[i].ID, 0)
		if mark {
			if !s.claimConfirmation(ctx, org, c, false, pending[i].ID, conf.JSON(&c.Mapping, c.Config.DateLayout)) {
				continue // another export has it
			}
			claimed = append(claimed, pending[i].ID)
			r.Created++
			r.Orders = append(r.Orders, pending[i].Code)
		}
		list = append(list, conf)
	}
	delim, _ := erp.Delimiter(c.Config.Delimiter)
	var b bytes.Buffer
	if err := erp.WriteCSV(&b, delim, &c.Mapping, c.Config.DateLayout, list); err != nil {
		for _, id := range claimed {
			s.releaseConfirmation(ctx, c, false, id)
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

// erpHTTP dials under the outbound policy at every connection and every
// redirect (internal/netguard).
var erpHTTP = netguard.NewClient(30 * time.Second)

func (s *Store) authorize(req *http.Request, c *Connector) error {
	if c.secret == "" {
		return nil
	}
	tok, err := crypto.Decrypt(c.secret)
	if err != nil {
		return fmt.Errorf("the connector's secret cannot be read: %w", err)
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
	return nil
}

// Run runs a connector once: import, then export of the confirmations.
func (s *Store) Run(ctx context.Context, org int, c *Connector, by string) ([]*RunResult, error) {
	var out []*RunResult
	switch c.Kind {
	case "rest":
		if c.Config.PullURL != "" {
			res, err := s.pullREST(ctx, org, c, by)
			s.logRun(ctx, c, res, err)
			if err != nil {
				return append(out, res), err
			}
			out = append(out, res)
		}
		if c.Config.PushURL != "" {
			res, err := s.pushREST(ctx, org, c)
			s.logRun(ctx, c, res, err)
			out = append(out, res)
			if err != nil {
				return out, err
			}
		}
	case "sap":
		return s.runSAP(ctx, org, c, by)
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

func (s *Store) pullREST(ctx context.Context, org int, c *Connector, by string) (*RunResult, error) {
	res := &RunResult{Direction: "import"}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Config.PullURL, nil)
	if err != nil {
		return res, err
	}
	req.Header.Set("Accept", "application/json")
	if err = s.authorize(req, c); err != nil {
		return res, err
	}
	resp, err := erpHTTP.Do(req)
	if err != nil {
		return res, fmt.Errorf("pull: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if err != nil {
		return res, err
	}
	if resp.StatusCode/100 != 2 {
		return res, fmt.Errorf("pull: the ERP answered %d", resp.StatusCode)
	}
	recs, err := erp.ParseJSON(body, c.Config.ItemsPath, &c.Mapping)
	if err != nil {
		return res, fmt.Errorf("pull: %w", err)
	}
	return s.ImportRecords(ctx, org, c, recs, by), nil
}

func (s *Store) pushREST(ctx context.Context, org int, c *Connector) (*RunResult, error) {
	res := &RunResult{Direction: "export"}
	pending, err := s.PendingConfirmations(ctx, org, c)
	if err != nil {
		return res, err
	}
	for i := range pending {
		o := &pending[i]
		conf := confirmationOf(o)
		conf.Labor = s.laborOf(ctx, org, o.ID, 0)
		doc := conf.JSON(&c.Mapping, c.Config.DateLayout)
		if !s.claimConfirmation(ctx, org, c, false, o.ID, doc) {
			continue // another run is sending it
		}
		// The ERP can deduplicate on the key: the same confirmation is sent
		// with the same key when a run is repeated after a failure.
		extID, perr := s.postJSON(ctx, c, c.Config.PushURL, fmt.Sprintf("openedge-%d-%d-%d", org, c.ID, o.ID), doc)
		s.settleConfirmation(ctx, c, false, o.ID, extID, perr)
		if perr != nil {
			res.Errors++
			res.note("order %s: %v", o.Code, perr)
			continue
		}
		res.Created++
		res.Orders = append(res.Orders, o.Code)
	}
	ops, err := s.PendingOperationConfirmations(ctx, org, c)
	if err != nil {
		return res, err
	}
	target := c.Config.OperationPushURL
	if target == "" {
		target = c.Config.PushURL
	}
	st := &erp.JSONStyle{Layout: c.Config.DateLayout}
	for i := range ops {
		p := &ops[i]
		conf := operationConfirmationOf(&p.Order, &p.Operation)
		conf.Labor = s.laborOf(ctx, org, p.Order.ID, p.Operation.ID)
		doc := conf.JSON(&c.Mapping, st)
		if !s.claimConfirmation(ctx, org, c, true, p.Operation.ID, doc) {
			continue
		}
		extID, perr := s.postJSON(ctx, c, target, fmt.Sprintf("openedge-%d-%d-op-%d", org, c.ID, p.Operation.ID), doc)
		s.settleConfirmation(ctx, c, true, p.Operation.ID, extID, perr)
		if perr != nil {
			res.Errors++
			res.note("order %s operation %s: %v", p.Order.Code, conf.Operation, perr)
			continue
		}
		res.Created++
		res.Orders = append(res.Orders, p.Order.Code+"/"+conf.Operation)
	}
	return res, nil
}

// postJSON POSTs a confirmation and answers the id the ERP gave it (at
// confirmation_id_path, "" without one).
func (s *Store) postJSON(ctx context.Context, c *Connector, target, key string, doc interface{}) (string, error) {
	b, _ := json.Marshal(doc)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Idempotency-Key", key)
	if err = s.authorize(req, c); err != nil {
		return "", err
	}
	resp, err := doTracked(erpHTTP, req)
	if err != nil {
		return "", err
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return "", fmt.Errorf("the ERP answered %d", resp.StatusCode)
	}
	return erp.IDFromAnswer(body, c.Config.ConfirmationIDPath), nil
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
	write := func(prefix string, b []byte, byOperation bool, claimed []int64) error {
		err := os.MkdirAll(dir, 0o750)
		if err == nil {
			name := filepath.Join(dir, prefix+"-"+s.now().UTC().Format("20060102T150405Z")+".csv")
			err = os.WriteFile(name, b, 0o640)
		}
		for _, id := range claimed {
			if err != nil {
				s.releaseConfirmation(ctx, c, byOperation, id)
			} else {
				s.confirmed(ctx, c, byOperation, id, "")
			}
		}
		return err
	}
	if c.confirmsOperations() {
		b, _, claimed, err := s.exportOperationsCSV(ctx, org, c, true)
		if err != nil {
			return &RunResult{Direction: "export"}, err
		}
		if len(claimed) > 0 {
			if err = write("operations", b, true, claimed); err != nil {
				return &RunResult{Direction: "export"}, err
			}
		}
	}
	b, res, claimed, err := s.exportCSV(ctx, org, c, true)
	if err != nil || len(claimed) == 0 {
		return res, err
	}
	if err = write("confirmations", b, false, claimed); err != nil {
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
