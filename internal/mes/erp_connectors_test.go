package mes

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/mes/erp"
)

// dynamicsMock is Entra ID's token endpoint and a Business Central API as
// far as the connector meets them: client credentials, OData v4 pages linked
// by @odata.nextLink, a confirmation entity that answers the record with its
// id.
type dynamicsMock struct {
	mu      sync.Mutex
	tokens  int
	revoked bool // the next data call answers 401 once
	posts   []map[string]interface{}
	srv     *httptest.Server
}

func newDynamicsMock(t *testing.T) *dynamicsMock {
	m := &dynamicsMock{}
	m.srv = httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(m.srv.Close)
	return m
}

const bcPath = "/v2.0/tenant-1/production/api/microsoft/analytics/v1.0/companies(c-1)/"

func (m *dynamicsMock) serve(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.URL.Path == "/tenant-1/oauth2/v2.0/token" {
		id, sec, ok := r.BasicAuth()
		if !ok || id != "app-1" || sec != "s3cret" || r.FormValue("grant_type") != "client_credentials" ||
			r.FormValue("scope") != "https://api.businesscentral.dynamics.com/.default" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		m.tokens++
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"access_token": fmt.Sprintf("tok-%d", m.tokens), "expires_in": 3599})
		return
	}
	if m.revoked || r.Header.Get("Authorization") != fmt.Sprintf("Bearer tok-%d", m.tokens) {
		m.revoked = false
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == bcPath+"manufacturingProductionOrders":
		if r.URL.Query().Get("$filter") != "status eq 'Released'" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		page := []map[string]interface{}{{"no": "101001", "sourceNo": "1896-S", "description": "ATHENS Desk", "quantity": 10,
			"startingDate": "2026-12-14", "endingDate": "2026-12-15", "status": "Released"}}
		doc := map[string]interface{}{"value": page}
		if r.URL.Query().Get("$skiptoken") == "" {
			doc["@odata.nextLink"] = m.srv.URL + bcPath + "manufacturingProductionOrders?$filter=status%20eq%20'Released'&$skiptoken=1"
		} else {
			page[0]["no"] = "101002"
		}
		_ = json.NewEncoder(w).Encode(doc)
	case r.Method == http.MethodPost && r.URL.Path == "/v2.0/tenant-1/production/api/contoso/mes/v1.0/companies(c-1)/outputLines":
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		m.posts = append(m.posts, body)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": fmt.Sprintf("guid-%d", len(m.posts))})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// Dynamics 365 Business Central: the token fetched once and cached, fetched
// again when the API refuses it; two pages of orders; a confirmation with
// only the mapped fields, and its id.
//
//nolint:gocyclo // every step against the mock
func TestDynamicsBusinessCentral(t *testing.T) {
	sapTestEnv(t)
	ctx := context.Background()
	m := newDynamicsMock(t)
	c := &Connector{ID: 7, OrgID: 1, Name: "BC", Kind: "dynamics", Config: ConnectorConfig{Dynamics: &DynamicsConfig{
		TenantID: "tenant-1", ClientID: "app-1", CompanyID: "c-1", BaseURL: m.srv.URL + "/v2.0/tenant-1/production",
		TokenURL: m.srv.URL + "/tenant-1/oauth2/v2.0/token", OrdersQuery: "$filter=status eq 'Released'",
		ConfirmationAPIPath: "api/contoso/mes/v1.0", ConfirmationEntity: "outputLines"}}}
	if err := checkConnector(c); err != nil {
		t.Fatal(err)
	}
	enc, _ := crypto.Encrypt("s3cret")
	c.secret = enc
	rc, err := c.Config.Dynamics.restView(c)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{}
	recs, err := s.fetchRecords(ctx, rc)
	if err != nil || len(recs) != 2 || recs[1][erp.FieldCode] != "101002" || recs[0][erp.FieldItem] != "1896-S" {
		t.Fatalf("orders %v %v", recs, err)
	}
	o, err := recs[0].ToOrder("", time.UTC)
	if err != nil || *o.Quantity != 10 || o.PlannedStart == nil {
		t.Fatalf("order %+v %v", o, err)
	}
	conf := erp.Confirmation{Code: "101001", Good: 9, Scrap: 1, Status: "closed", Machine: "Pressa 1"}
	id, err := s.postJSON(ctx, rc, rc.Config.PushURL, "k1", conf.JSONMapped(&rc.Mapping, ""))
	if err != nil || id != "guid-1" {
		t.Fatalf("confirmation %q %v", id, err)
	}
	if p := m.posts[0]; p["orderNo"] != "101001" || p["outputQuantity"] != 9.0 || p["scrapQuantity"] != 1.0 || len(p) != 3 {
		t.Fatalf("body %v: only the mapped fields", p)
	}
	if m.tokens != 1 {
		t.Fatalf("token fetched %d times, want once (cached)", m.tokens)
	}
	// The API refuses the token: a new one, the call once more.
	m.revoked = true
	if _, err = s.postJSON(ctx, rc, rc.Config.PushURL, "k2", conf.JSONMapped(&rc.Mapping, "")); err != nil || m.tokens != 2 || len(m.posts) != 2 {
		t.Fatalf("after a refused token: %v, %d tokens, %d posts", err, m.tokens, len(m.posts))
	}
	// Finance and Operations: the URL, the company filter, dataAreaId on
	// confirmations, the scope of the environment.
	fo := &Connector{Name: "FO", Kind: "dynamics", Config: ConnectorConfig{Dynamics: &DynamicsConfig{Variant: DynamicsFO,
		TenantID: "tenant-1", ClientID: "app-1", BaseURL: m.srv.URL, DataAreaID: "usmf", CrossCompany: true,
		ConfirmationEntity: "ProdReportAsFinishedJournalLines"}}}
	if err = checkConnector(fo); err != nil {
		t.Fatal(err)
	}
	frc, err := fo.Config.Dynamics.restView(fo)
	if err != nil {
		t.Fatal(err)
	}
	if want := m.srv.URL + "/data/ProductionOrderHeaders?cross-company=true&$filter=dataAreaId+eq+%27usmf%27"; frc.Config.PullURL != want ||
		frc.Config.ConfirmationExtra["dataAreaId"] != "usmf" || frc.Config.OAuth2.Scope != m.srv.URL+"/.default" ||
		fo.Mapping.Orders[erp.FieldCode] != "ProductionOrderNumber" {
		t.Fatalf("F&O view %s %+v", frc.Config.PullURL, frc.Config)
	}
	// Refused: no tenant, a metadata address.
	for _, bad := range []*DynamicsConfig{{ClientID: "x", CompanyID: "c"}, {TenantID: "t", ClientID: "x", CompanyID: "c", BaseURL: "http://169.254.169.254"}} {
		if err := checkConnector(&Connector{Name: "x", Kind: "dynamics", Config: ConnectorConfig{Dynamics: bad}}); !IsValidation(err) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
}

// The paging modes a REST connector follows: offset with hasMore (Oracle
// Fusion), a next link in links[rel=next] (NetSuite), pages; and a POST
// query (SuiteQL).
func TestRESTPaging(t *testing.T) {
	sapTestEnv(t)
	const total = 5
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		var from, n int
		doc := map[string]interface{}{}
		switch r.URL.Path {
		case "/offset":
			from, _ = strconv.Atoi(q.Get("offset"))
			n, _ = strconv.Atoi(q.Get("limit"))
		case "/page":
			p, _ := strconv.Atoi(q.Get("page"))
			n, _ = strconv.Atoi(q.Get("limit"))
			from = (p - 1) * n
		case "/link":
			if r.Method != http.MethodPost || r.Header.Get("Prefer") != "transient" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			from, n = 0, 2
			if o := q.Get("offset"); o != "" {
				from, _ = strconv.Atoi(o)
			}
			if from+n < total {
				doc["links"] = []interface{}{map[string]interface{}{"rel": "self", "href": "x"},
					map[string]interface{}{"rel": "next", "href": fmt.Sprintf("/link?offset=%d", from+n)}}
			}
		}
		var items []interface{}
		for i := from; i < from+n && i < total; i++ {
			items = append(items, map[string]interface{}{"code": fmt.Sprintf("WO-%d", i)})
		}
		doc["items"] = items
		doc["hasMore"] = from+n < total
		_ = json.NewEncoder(w).Encode(doc)
	}))
	defer srv.Close()
	for _, tc := range []struct {
		name string
		cfg  ConnectorConfig
	}{
		{"offset", ConnectorConfig{PullURL: srv.URL + "/offset?onlyData=true", Paging: &Paging{Mode: "offset", HasMorePath: "hasMore", Limit: 2}}},
		{"page", ConnectorConfig{PullURL: srv.URL + "/page", Paging: &Paging{Mode: "page", LimitParam: "limit", Limit: 2}}},
		{"next_link", ConnectorConfig{PullURL: srv.URL + "/link", PullMethod: "POST", PullBody: `{"q":"SELECT id FROM transaction"}`,
			Headers: map[string]string{"Prefer": "transient"}, Paging: &Paging{Mode: "next_link", NextPath: "links[rel=next].href"}}},
	} {
		tc.cfg.ItemsPath = "items"
		c := &Connector{Name: tc.name, Kind: "rest", Config: tc.cfg}
		if err := checkConnector(c); err != nil {
			t.Fatal(err)
		}
		recs, err := (&Store{}).fetchRecords(context.Background(), c)
		if err != nil || len(recs) != total || recs[4][erp.FieldCode] != "WO-4" {
			t.Fatalf("%s: %d records %v", tc.name, len(recs), err)
		}
	}
}

// Every preset, filled, is a valid connector, with no placeholder left.
func TestPresetsValidate(t *testing.T) {
	sapTestEnv(t)
	params := map[string]string{"host": "198.51.100.10", "organization": "M1", "account": "1234567", "client_id": "abc",
		"certificate_id": "cert-1", "ion_url": "https://198.51.100.11/TENANT", "token_url": "https://198.51.100.12/TENANT/as/token.oauth2",
		"service_account": "TENANT#saak", "facility": "A01", "base_url": "https://198.51.100.13/KineticLive", "company": "EPIC06"}
	for _, p := range Presets() {
		c := &Connector{Name: p.ID}
		if err := ApplyPreset(c, p.ID, params); err != nil {
			t.Fatalf("%s: %v", p.ID, err)
		}
		if err := checkConnector(c); err != nil {
			t.Fatalf("%s: %v", p.ID, err)
		}
		b, _ := json.Marshal(c.Config)
		for _, k := range p.Params {
			if strings.Contains(string(b), "{"+k+"}") {
				t.Fatalf("%s: {%s} left in %s", p.ID, k, b)
			}
		}
		if c.Kind != p.Kind || c.Config.Preset != p.ID || c.Mapping.Orders[erp.FieldCode] == "" {
			t.Fatalf("%s: %+v", p.ID, c)
		}
		if len(p.Params) > 0 {
			if err := ApplyPreset(&Connector{Name: "x"}, p.ID, nil); !IsValidation(err) {
				t.Fatalf("%s without its parameters: %v", p.ID, err)
			}
		}
	}
	// A value given wins over the preset's.
	own := &Connector{Name: "x", Config: ConnectorConfig{ItemsPath: "data"}, Mapping: erp.Mapping{Orders: map[string]string{erp.FieldCode: "WO"}}}
	if err := ApplyPreset(own, "oracle_fusion", params); err != nil || own.Config.ItemsPath != "data" || own.Mapping.Orders[erp.FieldCode] != "WO" ||
		own.Mapping.Orders[erp.FieldItem] != "ItemNumber" {
		t.Fatalf("own values %+v %v", own.Config, err)
	}
	if err := ApplyPreset(&Connector{Name: "x"}, "nope", nil); !IsValidation(err) {
		t.Fatalf("unknown preset: %v", err)
	}
}

// NetSuite's client assertion: a PS256 JWT with the certificate's kid and
// the scope as a list.
func TestPrivateKeyJWT(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	o := &OAuth2Config{TokenURL: "https://1234567.suitetalk.api.netsuite.com/token", ClientID: "abc", Scope: "rest_webservices",
		ClientAuth: "private_key_jwt", Algorithm: "PS256", KeyID: "cert-1", JWTScopeClaim: true}
	a, err := o.assertion(pemKey)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := jwt.Parse(a, func(*jwt.Token) (interface{}, error) { return &key.PublicKey, nil }, jwt.WithValidMethods([]string{"PS256"}))
	if err != nil || tok.Header["kid"] != "cert-1" {
		t.Fatalf("assertion %v %v", tok, err)
	}
	cl := tok.Claims.(jwt.MapClaims)
	if cl["iss"] != "abc" || cl["aud"] != o.TokenURL || fmt.Sprint(cl["scope"]) != "[rest_webservices]" {
		t.Fatalf("claims %v", cl)
	}
	if _, err := o.assertion("not a key"); err == nil {
		t.Fatal("a secret that is not a key signed")
	}
}

// odooMock is Odoo's /jsonrpc as far as the connector meets it.
type odooMock struct {
	mu     sync.Mutex
	v16    bool
	orders []map[string]interface{}
	calls  []string
	writes [][]interface{}
	srv    *httptest.Server
}

func newOdooMock(t *testing.T) *odooMock {
	m := &odooMock{}
	m.srv = httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(m.srv.Close)
	return m
}

//nolint:gocyclo // one case per call the connector makes
func (m *odooMock) serve(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var req struct {
		ID     interface{} `json:"id"`
		Params struct {
			Service string        `json:"service"`
			Method  string        `json:"method"`
			Args    []interface{} `json:"args"`
		} `json:"params"`
	}
	if r.URL.Path != "/jsonrpc" || json.NewDecoder(r.Body).Decode(&req) != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	answer := func(v interface{}) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"jsonrpc": "2.0", "id": req.ID, "result": v})
	}
	fail := func(msg string) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"jsonrpc": "2.0", "id": req.ID, "error": map[string]interface{}{"code": 200,
			"message": "Odoo Server Error", "data": map[string]interface{}{"name": "odoo.exceptions.AccessDenied", "message": msg}}})
	}
	a := req.Params.Args
	if req.Params.Service == "common" && req.Params.Method == "authenticate" {
		if a[0] != "prod" || a[1] != "mes@acme.example" || a[2] != "api-key" {
			answer(false)
			return
		}
		answer(7)
		return
	}
	if req.Params.Service != "object" || req.Params.Method != "execute_kw" || len(a) < 6 || a[1] != 7.0 || a[2] != "api-key" {
		fail("Access Denied")
		return
	}
	model, method := a[3].(string), a[4].(string)
	m.calls = append(m.calls, model+"."+method)
	kw := map[string]interface{}{}
	if len(a) > 6 {
		kw, _ = a[6].(map[string]interface{})
	}
	switch model + "." + method {
	case "mrp.production.fields_get":
		f := map[string]interface{}{"date_start": map[string]interface{}{"type": "datetime"}}
		if m.v16 {
			f["date_planned_start"] = map[string]interface{}{"type": "datetime"}
		}
		answer(f)
	case "mrp.production.search_read":
		off, lim := int(kw["offset"].(float64)), int(kw["limit"].(float64))
		var page []map[string]interface{}
		for i := off; i < off+lim && i < len(m.orders); i++ {
			page = append(page, m.orders[i])
		}
		if page == nil {
			page = []map[string]interface{}{}
		}
		answer(page)
	case "mrp.workorder.search_read":
		answer([]map[string]interface{}{
			{"id": 31, "name": "Taglio", "workcenter_id": []interface{}{3, "Pressa 1"}, "production_id": []interface{}{11, "WH/MO/00011"}},
			{"id": 32, "name": "Piega", "workcenter_id": false, "production_id": []interface{}{11, "WH/MO/00011"}}})
	case "mrp.production.write", "mrp.workorder.write":
		m.writes = append(m.writes, []interface{}{model, a[5]})
		answer(true)
	default:
		fail("unknown " + model + "." + method)
	}
}

func odooConnector(t *testing.T, m *odooMock) *Connector {
	t.Helper()
	c := &Connector{ID: 3, OrgID: 1, Name: "Odoo", Kind: "odoo", Config: ConnectorConfig{Odoo: &OdooConfig{URL: m.srv.URL, Database: "prod",
		Login: "mes@acme.example", PageSize: 1}}}
	if err := checkConnector(c); err != nil {
		t.Fatal(err)
	}
	enc, err := crypto.Encrypt("api-key")
	if err != nil {
		t.Fatal(err)
	}
	c.secret = enc
	return c
}

func odooOrder(id int, name string) map[string]interface{} {
	return map[string]interface{}{"id": id, "name": name, "product_id": []interface{}{5, "[DESK] Desk"}, "product_qty": 12.0,
		"product_uom_id": []interface{}{1, "Units"}, "date_planned_start": "2026-12-14 07:00:00", "date_start": "2026-12-14 08:00:00",
		"date_finished": false, "date_planned_finished": false}
}

// Odoo: authenticate, the date fields of the version (16 and 17), pages of
// manufacturing orders with their work orders as the routing, a write.
//
//nolint:gocyclo // every step against the mock
func TestOdooSession(t *testing.T) {
	sapTestEnv(t)
	ctx := context.Background()
	for _, v16 := range []bool{false, true} {
		m := newOdooMock(t)
		m.v16 = v16
		m.orders = []map[string]interface{}{odooOrder(11, "WH/MO/00011"), odooOrder(12, "WH/MO/00012")}
		c := odooConnector(t, m)
		key, _, _ := c.secrets()
		od := &odooSession{o: c.Config.Odoo, key: key}
		if err := od.login(ctx); err != nil || od.uid != 7 {
			t.Fatalf("login %v", err)
		}
		recs, err := od.orders(ctx, c)
		if err != nil || len(recs) != 2 {
			t.Fatalf("v16 %v: orders %v %v", v16, recs, err)
		}
		o, err := recs[0].ToOrder("", time.UTC)
		if err != nil || o.Code != "WH/MO/00011" || o.ExternalRef != "11" || o.Item != "[DESK] Desk" || *o.Quantity != 12 || o.UOM != "Units" {
			t.Fatalf("order %+v %v", o, err)
		}
		wantHour := 8
		if v16 {
			wantHour = 7
		}
		if o.PlannedStart == nil || o.PlannedStart.UTC().Hour() != wantHour || o.PlannedEnd != nil {
			t.Fatalf("v16 %v: planned %v %v", v16, o.PlannedStart, o.PlannedEnd)
		}
		if len(o.Operations) != 2 || o.Operations[0].Number != "31" || o.Operations[0].WorkCenter != "Pressa 1" || o.Operations[1].WorkCenter != "" {
			t.Fatalf("routing %+v", o.Operations)
		}
		id, err := od.confirm(ctx, "mrp.production", "write", "11", map[string]interface{}{"qty_producing": 9.0})
		if err != nil || id != "mrp.production/11" || fmt.Sprint(m.writes[0][1]) != "[[11] map[qty_producing:9]]" {
			t.Fatalf("write %q %v %v", id, err, m.writes)
		}
	}
	// A wrong key: refused at login; a write Odoo refuses is a refusal.
	m := newOdooMock(t)
	c := odooConnector(t, m)
	od := &odooSession{o: c.Config.Odoo, key: "wrong"}
	if err := od.login(ctx); err == nil {
		t.Fatal("logged in with a wrong key")
	}
	od.key, od.uid = "api-key", 7
	if _, err := od.confirm(ctx, "stock.move", "write", "1", nil); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("refused write: %v", err)
	}
	for _, bad := range []*OdooConfig{{URL: m.srv.URL}, {URL: "http://169.254.169.254", Database: "d", Login: "l"},
		{URL: m.srv.URL, Database: "d", Login: "l", ConfirmMethod: "unlink"}, {URL: m.srv.URL, Database: "d", Login: "l", Domain: "state=done"}} {
		if err := checkConnector(&Connector{Name: "x", Kind: "odoo", Config: ConnectorConfig{Odoo: bad}}); !IsValidation(err) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
}
