package mes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/mes/erp"
	"github.com/ralph/industrial-edge-middleware/internal/netguard"
)

// erpHTTP dials under the outbound policy at every connection and every
// redirect (internal/netguard).
var erpHTTP = netguard.NewClient(30 * time.Second)

// Paging is how a REST connector follows the pages of orders:
//   - next_link: the answer names the next page's URL at NextPath
//     (@odata.nextLink for OData v4, d.__next for v2, links[rel=next].href
//     for NetSuite and other HAL-style APIs);
//   - offset: OffsetParam and LimitParam in the query (Oracle Fusion:
//     offset/limit with hasMore), until a short page or HasMorePath false;
//   - page: PageParam counts pages from PageStart (1).
type Paging struct {
	Mode        string `json:"mode,omitempty"`
	NextPath    string `json:"next_path,omitempty"`
	HasMorePath string `json:"has_more_path,omitempty"`
	OffsetParam string `json:"offset_param,omitempty"`
	LimitParam  string `json:"limit_param,omitempty"`
	PageParam   string `json:"page_param,omitempty"`
	PageStart   int    `json:"page_start,omitempty"`
	Limit       int    `json:"limit,omitempty"`
	MaxPages    int    `json:"max_pages,omitempty"`
}

func (p *Paging) check() error {
	switch p.Mode {
	case "", "none":
		p.Mode = "none"
	case "next_link":
		if p.NextPath == "" {
			p.NextPath = "@odata.nextLink"
		}
	case "offset":
		if p.OffsetParam == "" {
			p.OffsetParam = "offset"
		}
		if p.LimitParam == "" {
			p.LimitParam = "limit"
		}
	case "page":
		if p.PageParam == "" {
			p.PageParam = "page"
		}
		if p.PageStart == 0 {
			p.PageStart = 1
		}
	default:
		return invalid("paging.mode: none, next_link, offset or page")
	}
	if p.Limit <= 0 || p.Limit > 1000 {
		p.Limit = 100
	}
	if p.MaxPages <= 0 || p.MaxPages > 1000 {
		p.MaxPages = 50
	}
	for _, f := range []string{p.NextPath, p.HasMorePath, p.OffsetParam, p.LimitParam, p.PageParam} {
		if len(f) > 120 || strings.ContainsAny(f, "&#?\r\n ") {
			return invalid("paging: a path or a parameter name")
		}
	}
	return nil
}

func headerName(h string) bool {
	return h != "" && len(h) <= 80 && !strings.ContainsAny(h, "\r\n: ")
}

// checkREST checks the generic HTTP settings (any kind may carry them; REST
// and the kinds built on it use them).
//
//nolint:gocyclo // one check per setting
func checkREST(c *Connector) error {
	cf := &c.Config
	switch cf.Auth {
	case "", "token", "basic", "none":
	case "oauth2":
		if cf.OAuth2 == nil {
			return invalid("oauth2: token_url and client_id")
		}
	default:
		return invalid("auth: token, basic, oauth2 or none")
	}
	if cf.OAuth2 != nil {
		if cf.Auth != "oauth2" && c.Kind == "rest" {
			cf.OAuth2 = nil
		} else if c.Kind != "dynamics" {
			if err := cf.OAuth2.check("oauth2"); err != nil {
				return err
			}
		}
	}
	if strings.ContainsAny(cf.Username, ":\r\n") || len(cf.Username) > 200 {
		return invalid("username: no colon, up to 200 characters")
	}
	if cf.APIKeyHeader != "" && !headerName(cf.APIKeyHeader) {
		return invalid("api_key_header: a header name")
	}
	if len(cf.Headers) > 20 {
		return invalid("headers: at most 20")
	}
	for k, v := range cf.Headers {
		if !headerName(k) || strings.ContainsAny(v, "\r\n") || len(v) > 500 {
			return invalid("headers: names and values on one line")
		}
		if strings.EqualFold(k, "Authorization") || strings.EqualFold(k, "Cookie") {
			return invalid("headers: credentials go in the secret, not in headers")
		}
	}
	switch strings.ToUpper(cf.PullMethod) {
	case "", "GET":
		cf.PullMethod, cf.PullBody = "", ""
	case "POST":
		cf.PullMethod = "POST"
		if cf.PullBody != "" && !json.Valid([]byte(cf.PullBody)) {
			return invalid("pull_body: JSON")
		}
	default:
		return invalid("pull_method: GET or POST")
	}
	if len(cf.PullBody) > 20000 {
		return invalid("pull_body: up to 20000 characters")
	}
	if cf.Paging != nil {
		if err := cf.Paging.check(); err != nil {
			return err
		}
	}
	switch cf.PushEncoding {
	case "", "json", "query":
	default:
		return invalid("push_encoding: json or query")
	}
	if len(cf.ConfirmationExtra) > 30 {
		return invalid("confirmation_extra: at most 30 fields")
	}
	for k := range cf.ConfirmationExtra {
		if k == "" || len(k) > 120 {
			return invalid("confirmation_extra: field names up to 120 characters")
		}
	}
	if len(cf.ConfirmationErrorPath) > 120 || len(cf.Preset) > 40 {
		return invalid("confirmation_error_path or preset too long")
	}
	// The URLs a template fills ({code}, {external_ref}, {operation}) are
	// checked with sample values.
	for _, f := range []struct{ v, w string }{{cf.PushURL, "push_url"}, {cf.OperationPushURL, "operation_push_url"},
		{cf.ReversalURL, "reversal_url"}} {
		if strings.Contains(f.v, "{") {
			if err := checkURL(fillURL(strings.ReplaceAll(f.v, "{confirmation}", "1"), "1", "1", "10"), f.w); err != nil {
				return err
			}
		}
	}
	if cf.ReversalURL != "" && !strings.Contains(cf.ReversalURL, "{") {
		if err := checkURL(cf.ReversalURL, "reversal_url"); err != nil {
			return err
		}
	}
	if cf.ReversalURL != "" && cf.ConfirmQuantities == "total" {
		return invalid("reversal_url: with confirm_quantities total a new total replaces the one before, there is nothing to take back")
	}
	return nil
}

// fillURL fills a push URL's placeholders, escaped: {code}, {external_ref}
// (NetSuite's /workOrder/{external_ref}/!transform/workOrderCompletion),
// {operation}.
func fillURL(raw, code, ref, op string) string {
	if !strings.Contains(raw, "{") {
		return raw
	}
	return strings.NewReplacer("{code}", url.PathEscape(code), "{external_ref}", url.PathEscape(ref),
		"{operation}", url.PathEscape(op)).Replace(raw)
}

// secrets are the connector's secrets, decrypted.
func (c *Connector) secrets() (string, string, error) {
	var out [2]string
	for i, enc := range []string{c.secret, c.secret2} {
		if enc == "" {
			continue
		}
		v, err := crypto.Decrypt(enc)
		if err != nil {
			return "", "", fmt.Errorf("the connector's secret cannot be read: %w", err)
		}
		out[i] = v
	}
	return out[0], out[1], nil
}

// authorize sets a REST request's credentials: the token (in AuthHeader,
// "Bearer" by default), basic, or an OAuth2 access token; and the second
// secret in APIKeyHeader; and the fixed headers.
func (s *Store) authorize(ctx context.Context, req *http.Request, c *Connector) error {
	for k, v := range c.Config.Headers {
		req.Header.Set(k, v)
	}
	sec, sec2, err := c.secrets()
	if err != nil {
		return err
	}
	if c.Config.APIKeyHeader != "" && sec2 != "" {
		req.Header.Set(c.Config.APIKeyHeader, sec2)
	}
	switch c.Config.Auth {
	case "none":
		return nil
	case "basic":
		if sec != "" || c.Config.Username != "" {
			req.SetBasicAuth(c.Config.Username, sec)
		}
		return nil
	case "oauth2":
		tok, err := c.Config.OAuth2.Token(ctx, erpHTTP, sec, sec2)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		return nil
	}
	if sec == "" {
		return nil
	}
	h := c.Config.AuthHeader
	if h == "" {
		h = "Authorization"
	}
	prefix := c.Config.AuthPrefix
	if prefix == "" && strings.EqualFold(h, "Authorization") {
		prefix = "Bearer"
	}
	tok := sec
	if prefix != "" {
		tok = prefix + " " + tok
	}
	req.Header.Set(h, tok)
	return nil
}

// forgetToken drops the OAuth2 token the ERP refused (401): the next call
// fetches another.
func (c *Connector) forgetToken() {
	if c.Config.Auth != "oauth2" || c.Config.OAuth2 == nil {
		return
	}
	if sec, sec2, err := c.secrets(); err == nil {
		c.Config.OAuth2.forgetToken(sec, sec2)
	}
}

// runREST imports the orders (PullURL) and sends the confirmations
// (PushURL, OperationPushURL).
func (s *Store) runREST(ctx context.Context, org int, c *Connector, by string) ([]*RunResult, error) {
	var out []*RunResult
	if c.Config.PullURL != "" {
		res, err := s.pullREST(ctx, org, c, by)
		s.logRun(ctx, c, res, err)
		out = append(out, res)
		if err != nil {
			return out, err
		}
	}
	if c.Config.PushURL != "" || c.Config.OperationPushURL != "" {
		res, err := s.pushREST(ctx, org, c, nil)
		s.logRun(ctx, c, res, err)
		out = append(out, res)
		if err != nil {
			return out, err
		}
	}
	return out, nil
}

// getPage reads one page of orders, the OAuth2 token fetched again once
// when the ERP refuses it.
func (s *Store) getPage(ctx context.Context, c *Connector, target string) ([]byte, error) {
	for attempt := 0; ; attempt++ {
		var body io.Reader
		if c.Config.PullMethod == "POST" {
			body = strings.NewReader(c.Config.PullBody)
		}
		method := http.MethodGet
		if c.Config.PullMethod == "POST" {
			method = http.MethodPost
		}
		req, err := http.NewRequestWithContext(ctx, method, target, body)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if err = s.authorize(ctx, req, c); err != nil {
			return nil, err
		}
		resp, err := erpHTTP.Do(req)
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
		_ = resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 && c.Config.Auth == "oauth2" {
			c.forgetToken()
			continue
		}
		if resp.StatusCode/100 != 2 {
			return nil, fmt.Errorf("the ERP answered %d", resp.StatusCode)
		}
		return b, nil
	}
}

// withQuery sets query parameters on a URL.
func withQuery(raw string, set map[string]string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	for k, v := range set {
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// pullREST imports the orders.
func (s *Store) pullREST(ctx context.Context, org int, c *Connector, by string) (*RunResult, error) {
	recs, err := s.fetchRecords(ctx, c)
	if err != nil {
		return &RunResult{Direction: "import"}, fmt.Errorf("pull: %w", err)
	}
	return s.ImportRecords(ctx, org, c, recs, by), nil
}

// fetchRecords reads the orders, page by page as Paging says.
//
//nolint:gocyclo // one branch per paging mode
func (s *Store) fetchRecords(ctx context.Context, c *Connector) ([]erp.Record, error) {
	p := c.Config.Paging
	if p == nil {
		p = &Paging{Mode: "none", MaxPages: 1}
	}
	var recs []erp.Record
	next := c.Config.PullURL
	for page := 0; next != "" && page < p.MaxPages; page++ {
		target := next
		switch p.Mode {
		case "offset":
			target = withQuery(c.Config.PullURL, map[string]string{p.OffsetParam: strconv.Itoa(page * p.Limit), p.LimitParam: strconv.Itoa(p.Limit)})
		case "page":
			target = withQuery(c.Config.PullURL, map[string]string{p.PageParam: strconv.Itoa(p.PageStart + page), p.LimitParam: strconv.Itoa(p.Limit)})
			if p.LimitParam == "" {
				target = withQuery(c.Config.PullURL, map[string]string{p.PageParam: strconv.Itoa(p.PageStart + page)})
			}
		}
		body, err := s.getPage(ctx, c, target)
		if err != nil {
			return recs, err
		}
		got, err := erp.ParseJSON(body, c.Config.ItemsPath, &c.Mapping)
		if err != nil {
			return recs, err
		}
		recs = append(recs, got...)
		if len(recs) > erp.MaxRecords {
			return recs, fmt.Errorf("more than %d records", erp.MaxRecords)
		}
		next = ""
		var doc interface{}
		_ = json.Unmarshal(body, &doc)
		switch p.Mode {
		case "next_link":
			if v, ok := erp.Lookup(doc, p.NextPath); ok {
				if n := erp.Scalar(v); n != "" {
					base, _ := url.Parse(target)
					if u, err := base.Parse(n); err == nil {
						next = u.String()
					}
				}
			}
		case "offset", "page":
			more := len(got) >= p.Limit && len(got) > 0
			if p.HasMorePath != "" {
				v, ok := erp.Lookup(doc, p.HasMorePath)
				more = ok && erp.Scalar(v) == "true"
			}
			if more {
				next = target
			}
		}
	}
	return recs, nil
}

// errERPRefused is a confirmation the ERP answered no to: sent again at the
// next run.
var errERPRefused = errors.New("the ERP refused the confirmation")

func (s *Store) pushREST(ctx context.Context, org int, c *Connector, only *erpTarget) (*RunResult, error) {
	st := &erp.JSONStyle{Layout: c.Config.DateLayout}
	target := c.Config.OperationPushURL
	if target == "" {
		target = c.Config.PushURL
	}
	return s.push(ctx, org, c, &erpSender{
		build: func(m *outgoing) map[string]interface{} {
			if m.Kind == MsgReversal {
				doc := map[string]interface{}{"code": m.Order.Code, "external_ref": m.Order.ExternalRef, "confirmation": m.reversesID}
				if m.Op != nil {
					doc["operation"] = operationNumber(m.Op)
				}
				return doc
			}
			var doc map[string]interface{}
			switch {
			case m.Op != nil:
				doc = m.operationConfirmation().JSON(&c.Mapping, st)
			case c.Config.MappedOnly:
				doc = m.confirmation().JSONMapped(&c.Mapping, c.Config.DateLayout)
			default:
				doc = m.confirmation().JSON(&c.Mapping, c.Config.DateLayout)
			}
			addExtra(doc, c.Config.ConfirmationExtra)
			return doc
		},
		send: func(ctx context.Context, m *outgoing, doc map[string]interface{}) (string, error) {
			// The ERP can deduplicate on the key: a message sent again after
			// a failure carries the same.
			key, op, dest := m.key(""), "", c.Config.PushURL
			if m.Op != nil {
				key, op, dest = m.key("op-"), operationNumber(m.Op), target
			}
			if m.Kind == MsgReversal {
				dest = strings.ReplaceAll(c.Config.ReversalURL, "{confirmation}", url.PathEscape(m.reversesID))
			}
			return s.postJSON(ctx, c, fillURL(dest, m.Order.Code, m.Order.ExternalRef, op), key, doc)
		},
		goesOn: func(error) bool { return true },
		orders: c.Config.PushURL != "", operations: target != "",
	}, only)
}

func addExtra(doc map[string]interface{}, extra map[string]interface{}) {
	for k, v := range extra {
		erp.SetPath(doc, k, v)
	}
}

// postJSON POSTs a confirmation and answers the id the ERP gave it (at
// confirmation_id_path, "" without one; "header:Location" reads the last
// segment of the Location header: NetSuite answers 204 with it).
func (s *Store) postJSON(ctx context.Context, c *Connector, target, key string, doc map[string]interface{}) (string, error) {
	for attempt := 0; ; attempt++ {
		var body io.Reader
		dest := target
		if c.Config.PushEncoding == "query" {
			q := map[string]string{}
			for k, v := range doc {
				q[k] = erp.Scalar(v)
			}
			dest = withQuery(target, q)
		} else {
			b, _ := json.Marshal(doc)
			body = bytes.NewReader(b)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, dest, body)
		if err != nil {
			return "", err
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Idempotency-Key", key)
		if err = s.authorize(ctx, req, c); err != nil {
			return "", err
		}
		resp, err := doTracked(erpHTTP, req)
		if err != nil {
			return "", err
		}
		answer, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		// A refused token: the request was not processed, fetch another and
		// send it once more.
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 && c.Config.Auth == "oauth2" {
			c.forgetToken()
			continue
		}
		if resp.StatusCode/100 != 2 {
			return "", fmt.Errorf("%w: %d %s", errERPRefused, resp.StatusCode, sapMessage(answer))
		}
		if p := c.Config.ConfirmationErrorPath; p != "" {
			if m := erp.IDFromAnswer(answer, p); m != "" {
				return "", fmt.Errorf("%w: %s", errERPRefused, m)
			}
		}
		if strings.EqualFold(c.Config.ConfirmationIDPath, "header:Location") {
			loc := strings.TrimRight(resp.Header.Get("Location"), "/")
			if i := strings.LastIndexByte(loc, '/'); i >= 0 {
				loc = loc[i+1:]
			}
			if len(loc) > 200 {
				loc = loc[:200]
			}
			return loc, nil
		}
		return erp.IDFromAnswer(answer, c.Config.ConfirmationIDPath), nil
	}
}
