package mes

import (
	"bytes"
	"context"
	"crypto/sha1" // #nosec G505 -- name-based UUIDs (RFC 9562 v5), not security
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/mes/erp"
	"github.com/ralph/industrial-edge-middleware/internal/netguard"
)

// SAPConfig is how an SAP connector (kind "sap") reaches the production
// order and confirmation OData services of S/4HANA (docs/modules/MES.md "SAP").
// The service and entity set names are configurable: the defaults are the
// examples of the PP services, API_PRODUCTION_ORDER_2_SRV (A_ProductionOrder_2)
// and API_PROD_ORDER_CONFIRMATION_2_SRV (ProdnOrdConf2), to be checked
// against the customer's system.
type SAPConfig struct {
	// ODataVersion: v2 (default) or v4.
	ODataVersion string `json:"odata_version,omitempty"`
	// OrderServiceURL is the order service's root
	// (https://host/sap/opu/odata/sap/API_PRODUCTION_ORDER_2_SRV).
	OrderServiceURL string `json:"order_service_url,omitempty"`
	// OrdersEntitySet (A_ProductionOrder_2) and OrdersQuery, the query
	// options as they go in the URL
	// ($filter=ProductionPlant eq '1010'&$expand=to_ProductionOrderOperation).
	OrdersEntitySet string `json:"orders_entity_set,omitempty"`
	OrdersQuery     string `json:"orders_query,omitempty"`
	// ConfirmationServiceURL is the confirmation service's root; its CSRF
	// token is fetched there.
	ConfirmationServiceURL string `json:"confirmation_service_url,omitempty"`
	// ConfirmationEntitySet: ProdnOrdConf2.
	ConfirmationEntitySet string `json:"confirmation_entity_set,omitempty"`
	// ConfirmationIDFields name the answer's fields that identify a
	// confirmation (ConfirmationGroup, ConfirmationCount), kept with it.
	ConfirmationIDFields []string `json:"confirmation_id_fields,omitempty"`
	// Client is the SAP client (sap-client), when the system needs it.
	Client string `json:"client,omitempty"`
	// Auth: basic (Username and the secret, the password) or oauth2
	// (client credentials: TokenURL, ClientID, Scope, the secret the
	// client secret).
	Auth     string `json:"auth,omitempty"`
	Username string `json:"username,omitempty"`
	TokenURL string `json:"token_url,omitempty"`
	ClientID string `json:"client_id,omitempty"`
	Scope    string `json:"scope,omitempty"`
	// DefaultOperation is the operation an order without a routing is
	// confirmed on (0010).
	DefaultOperation string `json:"default_operation,omitempty"`
	// FinalValue is what a final confirmation's flag (FinalConfirmationType)
	// is written as: "X" by default, the final confirmation of the domain
	// AUERU_VS ("" partial, "X" final, "1" automatic final: SAP decides by
	// the quantity). A partial one is written "".
	FinalValue string `json:"final_value,omitempty"`
	// ExternalKeyField is the confirmation's field that carries OpenEdge's
	// key for it, a UUID fixed per confirmation (ExternalSystemConfirmation,
	// Edm.Guid, "External Key for Confirmation" of ProdnOrdConf2, by default
	// on v2; "-" sends none). It lets a confirmation whose outcome is unknown
	// be found in SAP before it is requeued.
	ExternalKeyField string `json:"external_key_field,omitempty"`
	// CancelFunction is the confirmation service's function import that
	// reverses a confirmation, called with its key (confirmation_id_fields):
	// CancelProdnOrdConf by default on v2; "-" (and on v4) none.
	CancelFunction string `json:"cancel_function,omitempty"`
	// MaxPages bounds the pages of orders followed (__next, @odata.nextLink).
	MaxPages int `json:"max_pages,omitempty"`
}

// SAPDefaultMapping is the field mapping an SAP connector starts from (the
// example services' names); a mapping given for a field wins.
func SAPDefaultMapping(version string) erp.Mapping {
	ops := "to_ProductionOrderOperation.results"
	if version == "v4" {
		ops = "_ProductionOrderOperation"
	}
	return erp.Mapping{
		Orders: map[string]string{erp.FieldCode: "ManufacturingOrder", erp.FieldExternalRef: "ManufacturingOrder", erp.FieldItem: "Material",
			erp.FieldQuantity: "TotalQuantity", erp.FieldUOM: "ProductionUnit", erp.FieldPlannedStart: "MfgOrderPlannedStartDate",
			erp.FieldPlannedEnd: "MfgOrderPlannedEndDate", erp.FieldOperations: ops},
		Operations: map[string]string{erp.OpNumber: "ManufacturingOrderOperation", erp.OpName: "MfgOrderOperationText",
			erp.OpWorkCenter: "WorkCenter", erp.OpQuantity: "OpPlannedTotalQuantity"},
		OperationConfirmations: map[string]string{erp.OpConfCode: "OrderID", erp.OpConfOperation: "OrderOperation",
			erp.OpConfGood: "ConfirmationYieldQuantity", erp.OpConfScrap: "ConfirmationScrapQuantity", erp.OpConfUOM: "ConfirmationUnit",
			erp.OpConfFinal: "FinalConfirmationType"},
	}
}

func mergeMapping(dst *map[string]string, defaults map[string]string) {
	if *dst == nil {
		*dst = map[string]string{}
	}
	for k, v := range defaults {
		if _, ok := (*dst)[k]; !ok {
			(*dst)[k] = v
		}
	}
}

// checkSAP fills an SAP connector's defaults and checks its URLs against
// the outbound policy.
//
//nolint:gocyclo // one default or one check per setting
func checkSAP(c *Connector) error {
	if c.Config.SAP == nil {
		c.Config.SAP = &SAPConfig{}
	}
	sc := c.Config.SAP
	if sc.ODataVersion == "" {
		sc.ODataVersion = "v2"
	}
	if sc.ODataVersion != "v2" && sc.ODataVersion != "v4" {
		return invalid("sap.odata_version: v2 or v4")
	}
	if sc.OrdersEntitySet == "" {
		sc.OrdersEntitySet = "A_ProductionOrder_2"
	}
	if sc.ConfirmationEntitySet == "" {
		sc.ConfirmationEntitySet = "ProdnOrdConf2"
	}
	if len(sc.ConfirmationIDFields) == 0 {
		sc.ConfirmationIDFields = []string{"ConfirmationGroup", "ConfirmationCount"}
	}
	if sc.DefaultOperation == "" {
		sc.DefaultOperation = "0010"
	}
	if sc.FinalValue == "" {
		sc.FinalValue = "X"
	}
	if sc.ExternalKeyField == "" && sc.ODataVersion == "v2" {
		sc.ExternalKeyField = "ExternalSystemConfirmation"
	}
	if sc.CancelFunction == "" && sc.ODataVersion == "v2" {
		sc.CancelFunction = "CancelProdnOrdConf"
	}
	if strings.ContainsAny(sc.ExternalKeyField, "/?#& .") || len(sc.ExternalKeyField) > 120 {
		return invalid("sap.external_key_field: a field name, or - for none")
	}
	if sc.MaxPages <= 0 || sc.MaxPages > 100 {
		sc.MaxPages = 20
	}
	if sc.Auth == "" {
		sc.Auth = "basic"
	}
	switch sc.Auth {
	case "basic", "none":
	case "oauth2":
		if sc.TokenURL == "" || sc.ClientID == "" {
			return invalid("sap: oauth2 needs token_url and client_id (the secret is the client secret)")
		}
	default:
		return invalid("sap.auth: basic, oauth2 or none")
	}
	if sc.Auth == "basic" && strings.ContainsAny(sc.Username, ":\r\n") {
		return invalid("sap.username: no colon")
	}
	for _, f := range []struct{ v, w string }{{sc.OrderServiceURL, "sap.order_service_url"},
		{sc.ConfirmationServiceURL, "sap.confirmation_service_url"}, {sc.TokenURL, "sap.token_url"}} {
		if err := checkURL(f.v, f.w); err != nil {
			return err
		}
	}
	for _, f := range []string{sc.OrdersEntitySet, sc.ConfirmationEntitySet, sc.CancelFunction} {
		if strings.ContainsAny(f, "/?#& ") || len(f) > 120 {
			return invalid("sap: an entity set is a name")
		}
	}
	if len(sc.OrdersQuery) > 2000 || strings.ContainsAny(sc.OrdersQuery, "#\r\n") {
		return invalid("sap.orders_query: query options up to 2000 characters")
	}
	if len(sc.Client) > 3 || len(sc.Username) > 120 || len(sc.ClientID) > 200 || len(sc.Scope) > 500 || len(sc.DefaultOperation) > 10 {
		return invalid("sap: client, username, client_id, scope or default_operation too long")
	}
	def := SAPDefaultMapping(sc.ODataVersion)
	mergeMapping(&c.Mapping.Orders, def.Orders)
	mergeMapping(&c.Mapping.Operations, def.Operations)
	mergeMapping(&c.Mapping.OperationConfirmations, def.OperationConfirmations)
	return nil
}

// sapSession is one run's conversation with SAP: its cookies (the CSRF
// token is bound to the session), its token, its OAuth access token.
type sapSession struct {
	c      *Connector
	sc     *SAPConfig
	client *http.Client
	secret string
	bearer string
	csrf   string
	// fetches counts the CSRF token fetches (tests).
	fetches int
}

func newSAPSession(c *Connector) (*sapSession, error) {
	jar, _ := cookiejar.New(nil)
	client := netguard.NewClient(60 * time.Second)
	client.Jar = jar
	ss := &sapSession{c: c, sc: c.Config.SAP, client: client}
	if ss.sc == nil {
		return nil, errors.New("not an SAP connector")
	}
	if c.secret != "" {
		sec, err := crypto.Decrypt(c.secret)
		if err != nil {
			return nil, fmt.Errorf("the connector's secret cannot be read: %w", err)
		}
		ss.secret = sec
	}
	return ss, nil
}

// withClient adds sap-client to a URL.
func (ss *sapSession) withClient(raw string) string {
	if ss.sc.Client == "" {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	q.Set("sap-client", ss.sc.Client)
	u.RawQuery = q.Encode()
	return u.String()
}

// authorize sets the request's credentials: basic, or the OAuth2 access
// token (fetched once per run with the client credentials).
func (ss *sapSession) authorize(ctx context.Context, req *http.Request) error {
	switch ss.sc.Auth {
	case "basic":
		if ss.secret == "" && ss.sc.Username == "" {
			return nil
		}
		req.SetBasicAuth(ss.sc.Username, ss.secret)
	case "oauth2":
		if ss.bearer == "" {
			tok, err := ss.oauthToken(ctx)
			if err != nil {
				return err
			}
			ss.bearer = tok
		}
		req.Header.Set("Authorization", "Bearer "+ss.bearer)
	}
	return nil
}

// oauthToken fetches an access token with the client credentials grant
// (cached across runs until it expires: OAuth2Config.Token).
func (ss *sapSession) oauthToken(ctx context.Context) (string, error) {
	o := &OAuth2Config{TokenURL: ss.sc.TokenURL, ClientID: ss.sc.ClientID, Scope: ss.sc.Scope, Grant: "client_credentials", ClientAuth: "basic"}
	return o.Token(ctx, ss.client, ss.secret, "")
}

// sapAnswer is what a GET answered.
type sapAnswer struct {
	status int
	header http.Header
	body   []byte
}

func (ss *sapSession) get(ctx context.Context, raw string, header map[string]string) (*sapAnswer, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ss.withClient(raw), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	if err = ss.authorize(ctx, req); err != nil {
		return nil, err
	}
	resp, err := ss.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	return &sapAnswer{status: resp.StatusCode, header: resp.Header, body: body}, err
}

// orders reads the production orders, following the next links.
func (ss *sapSession) orders(ctx context.Context) ([]erp.Record, error) {
	if ss.sc.OrderServiceURL == "" {
		return nil, nil
	}
	next := strings.TrimRight(ss.sc.OrderServiceURL, "/") + "/" + ss.sc.OrdersEntitySet
	if ss.sc.OrdersQuery != "" {
		next += "?" + strings.TrimPrefix(ss.sc.OrdersQuery, "?")
	}
	if ss.sc.ODataVersion == "v2" && !strings.Contains(next, "$format=") {
		next += map[bool]string{true: "&", false: "?"}[strings.Contains(next, "?")] + "$format=json"
	}
	base, _ := url.Parse(ss.sc.OrderServiceURL + "/")
	itemsPath, nextPath := "d.results", "d.__next"
	if ss.sc.ODataVersion == "v4" {
		itemsPath, nextPath = "value", "@odata.nextLink"
	}
	var out []erp.Record
	for page := 0; next != "" && page < ss.sc.MaxPages; page++ {
		ans, err := ss.get(ctx, next, nil)
		if err != nil {
			return out, fmt.Errorf("orders: %w", err)
		}
		if ans.status/100 != 2 {
			return out, fmt.Errorf("orders: SAP answered %d", ans.status)
		}
		body := ans.body
		recs, err := erp.ParseJSON(body, itemsPath, &ss.c.Mapping)
		if err != nil {
			return out, fmt.Errorf("orders: %w", err)
		}
		out = append(out, recs...)
		if len(out) > erp.MaxRecords {
			return out, fmt.Errorf("orders: more than %d", erp.MaxRecords)
		}
		next = ""
		if n := nextLink(body, nextPath); n != "" {
			if u, err := base.Parse(n); err == nil {
				next = u.String()
			}
		}
	}
	return out, nil
}

// fetchCSRF asks the confirmation service for a CSRF token (x-csrf-token:
// Fetch); the session's cookies, kept by the jar, go with it.
func (ss *sapSession) fetchCSRF(ctx context.Context) error {
	ss.fetches++
	ans, err := ss.get(ctx, strings.TrimRight(ss.sc.ConfirmationServiceURL, "/")+"/", map[string]string{"x-csrf-token": "Fetch"})
	if err != nil {
		return fmt.Errorf("CSRF token: %w", err)
	}
	tok := ans.header.Get("x-csrf-token")
	if ans.status/100 != 2 || tok == "" || strings.EqualFold(tok, "required") {
		return fmt.Errorf("CSRF token: SAP answered %d without a token", ans.status)
	}
	ss.csrf = tok
	return nil
}

// errSAPRejected is a confirmation SAP refused (4xx other than a token to
// renew): sending it again would not help.
var errSAPRejected = errors.New("SAP refused the confirmation")

// confirm POSTs one confirmation with the session's CSRF token; a 403 (the
// token expired, or SAP asks for one: x-csrf-token: Required) fetches a new
// token and tries once more. It answers the id SAP gave it.
func (ss *sapSession) confirm(ctx context.Context, doc map[string]interface{}) (string, error) {
	body, _ := json.Marshal(doc)
	return ss.post(ctx, ss.sc.ConfirmationEntitySet, body)
}

// post POSTs to the confirmation service with its CSRF token.
func (ss *sapSession) post(ctx context.Context, path string, body []byte) (string, error) {
	target := strings.TrimRight(ss.sc.ConfirmationServiceURL, "/") + "/" + path
	for attempt := 0; attempt < 2; attempt++ {
		if ss.csrf == "" {
			if err := ss.fetchCSRF(ctx); err != nil {
				return "", err
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, ss.withClient(target), bytes.NewReader(body))
		if err != nil {
			return "", err
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("x-csrf-token", ss.csrf)
		if err = ss.authorize(ctx, req); err != nil {
			return "", err
		}
		resp, err := doTracked(ss.client, req)
		if err != nil {
			return "", err
		}
		answer, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		switch {
		case resp.StatusCode/100 == 2:
			return ss.confirmationID(answer), nil
		case resp.StatusCode == http.StatusForbidden && attempt == 0:
			ss.csrf = "" // expired or never valid: a new one, once
			continue
		case resp.StatusCode/100 == 4:
			return "", fmt.Errorf("%w: %d %s", errSAPRejected, resp.StatusCode, sapMessage(answer))
		default:
			return "", fmt.Errorf("SAP answered %d %s", resp.StatusCode, sapMessage(answer))
		}
	}
	return "", errors.New("SAP refused the CSRF token twice")
}

// confirmationID reads the confirmation's id fields from SAP's answer.
func (ss *sapSession) confirmationID(answer []byte) string {
	prefix := ""
	if ss.sc.ODataVersion == "v2" {
		prefix = "d."
	}
	paths := make([]string, len(ss.sc.ConfirmationIDFields))
	for i, f := range ss.sc.ConfirmationIDFields {
		paths[i] = prefix + f
	}
	return erp.IDFromAnswer(answer, strings.Join(paths, ","))
}

// sapMessage is the error message of an OData error answer, short.
func sapMessage(body []byte) string {
	for _, p := range []string{"error.message.value", "error.message"} {
		if m := erp.IDFromAnswer(body, p); m != "" {
			if len(m) > 200 {
				m = m[:200]
			}
			return "(" + m + ")"
		}
	}
	return ""
}

// style is how SAP wants a confirmation's values: OData v2 decimals as
// strings and /Date(ms)/ dates, the final flag as configured.
func (ss *sapSession) style() *erp.JSONStyle {
	return &erp.JSONStyle{ODataV2Dates: ss.sc.ODataVersion == "v2", DecimalsAsStrings: ss.sc.ODataVersion == "v2",
		FinalTrue: ss.sc.FinalValue, FinalFalse: ""}
}

// runSAP imports the production orders and posts the confirmations: of
// each operation completed, and of each order without a routing (on the
// default operation, final) once closed (or completed, confirm_on). Each
// confirmation is claimed before it is sent and keeps SAP's id: it is
// posted once.
func (s *Store) runSAP(ctx context.Context, org int, c *Connector, by string) ([]*RunResult, error) {
	var out []*RunResult
	ss, err := newSAPSession(c)
	if err != nil {
		res := &RunResult{Direction: "import"}
		s.logRun(ctx, c, res, err)
		return []*RunResult{res}, err
	}
	if c.Config.SAP.OrderServiceURL != "" {
		res := &RunResult{Direction: "import"}
		recs, err := ss.orders(ctx)
		if err == nil {
			res = s.ImportRecords(ctx, org, c, recs, by)
		}
		s.logRun(ctx, c, res, err)
		out = append(out, res)
		if err != nil {
			return out, err
		}
	}
	if c.Config.SAP.ConfirmationServiceURL != "" {
		res, err := s.pushSAP(ctx, org, c, ss, nil)
		s.logRun(ctx, c, res, err)
		out = append(out, res)
		if err != nil {
			return out, err
		}
	}
	return out, nil
}

func (s *Store) pushSAP(ctx context.Context, org int, c *Connector, ss *sapSession, only *erpTarget) (*RunResult, error) {
	st := ss.style()
	return s.push(ctx, org, c, &erpSender{
		build: func(m *outgoing) map[string]interface{} {
			if m.Kind == MsgReversal {
				return ss.cancelKey(m.reversesID)
			}
			kind := "op-"
			var conf *erp.OperationConfirmation
			if m.Op != nil {
				conf = m.operationConfirmation()
			} else {
				kind = "order-"
				o := m.Order
				conf = &erp.OperationConfirmation{Code: o.Code, ExternalRef: o.ExternalRef, Operation: c.Config.SAP.DefaultOperation,
					Machine: o.AssetName, Good: m.good, Scrap: m.scrap, UOM: o.UOM, StartedAt: o.StartedAt, CompletedAt: o.CompletedAt,
					Final: m.Final, Kind: m.Kind, Labor: m.labor}
			}
			doc := conf.JSON(&c.Mapping, st)
			if f := c.Config.SAP.ExternalKeyField; f != "" && f != "-" {
				doc[f] = confirmationUUID(m.key(kind))
			}
			return doc
		},
		send: func(ctx context.Context, m *outgoing, doc map[string]interface{}) (string, error) {
			if m.Kind == MsgReversal {
				return ss.cancel(ctx, doc)
			}
			if m.good < 0 || m.scrap < 0 {
				return "", fmt.Errorf("%w: it takes no negative quantities, and the confirmations sent before cannot be reversed from here: correct them in SAP", errSAPRejected)
			}
			return ss.confirm(ctx, doc)
		},
		goesOn: func(err error) bool { return errors.Is(err, errSAPRejected) },
		orders: true, operations: true,
	}, only)
}

// cancelKey is a confirmation's key as SAP gave it (confirmation_id_fields,
// joined by "/"): what the reversal names.
func (ss *sapSession) cancelKey(id string) map[string]interface{} {
	parts := strings.Split(id, "/")
	doc := map[string]interface{}{}
	if len(parts) != len(ss.sc.ConfirmationIDFields) {
		return doc
	}
	for i, f := range ss.sc.ConfirmationIDFields {
		doc[f] = parts[i]
	}
	return doc
}

// cancel takes a confirmation back: a POST of the service's function import
// (cancel_function) with the confirmation's key as parameters.
func (ss *sapSession) cancel(ctx context.Context, key map[string]interface{}) (string, error) {
	if len(key) == 0 {
		return "", fmt.Errorf("%w: the confirmation to reverse has no SAP key", errSAPRejected)
	}
	q := make([]string, 0, len(key))
	for _, f := range ss.sc.ConfirmationIDFields {
		q = append(q, f+"="+url.QueryEscape("'"+strings.ReplaceAll(fmt.Sprint(key[f]), "'", "''")+"'"))
	}
	return ss.post(ctx, ss.sc.CancelFunction+"?"+strings.Join(q, "&"), nil)
}

// nextLink reads an OData page's link to the next one: d.__next (v2) or
// the top-level @odata.nextLink (v4, a key with a dot in it).
func nextLink(body []byte, path string) string {
	if !strings.HasPrefix(path, "@") {
		return erp.IDFromAnswer(body, path)
	}
	var doc map[string]interface{}
	if json.Unmarshal(body, &doc) != nil {
		return ""
	}
	s, _ := doc[path].(string)
	return s
}

// confirmationUUID is a UUID fixed by key (the SHA-1 name-based form of
// RFC 9562, version 5 bits): the same confirmation always carries the same.
func confirmationUUID(key string) string {
	h := sha1.Sum([]byte("openedge-erp-confirmation:" + key)) // #nosec G401 -- an identifier, not a secret
	h[6] = (h[6] & 0x0f) | 0x50
	h[8] = (h[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", h[0:4], h[4:6], h[6:8], h[8:10], h[10:16])
}
