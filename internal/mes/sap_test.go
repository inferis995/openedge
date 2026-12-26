package mes

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/mes/erp"
)

// sapMock is an SAP Gateway as far as the connector meets it: basic or
// bearer authentication, the order service (OData v2 or v4, two pages), and
// the confirmation service, which wants a CSRF token fetched with
// x-csrf-token: Fetch and sent back with the session cookie it was issued
// to; a POST without them is refused with 403 and x-csrf-token: Required.
type sapMock struct {
	t       *testing.T
	v4      bool
	bearer  string // when set, the token the OAuth server gives
	mu      sync.Mutex
	tokens  map[string]string // session cookie → CSRF token
	fetches int
	refused int
	posts   []map[string]interface{}
	oauth   int
	cancels []string
	orders  []map[string]interface{}
	srv     *httptest.Server
}

func newSAPMock(t *testing.T, v4 bool) *sapMock {
	m := &sapMock{t: t, v4: v4, tokens: map[string]string{}}
	m.srv = httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(m.srv.Close)
	return m
}

func randHex() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (m *sapMock) authorized(r *http.Request) bool {
	if m.bearer != "" {
		return r.Header.Get("Authorization") == "Bearer "+m.bearer
	}
	u, p, ok := r.BasicAuth()
	return ok && u == "RFC_USER" && p == "s3cret"
}

//nolint:gocyclo // one case per service the connector calls
func (m *sapMock) serve(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case r.URL.Path == "/oauth/token":
		id, sec, ok := r.BasicAuth()
		if !ok || id != "openedge" || sec != "s3cret" || r.FormValue("grant_type") != "client_credentials" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		m.oauth++
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"access_token": m.bearer, "expires_in": 3600})
		return
	case !m.authorized(r):
		w.WriteHeader(http.StatusUnauthorized)
		return
	case strings.HasSuffix(r.URL.Path, "/A_ProductionOrder_2"):
		if r.URL.Query().Get("sap-client") != "100" {
			m.t.Errorf("no sap-client: %s", r.URL)
		}
		page := m.orders
		next := ""
		if r.URL.Query().Get("$skiptoken") == "" && len(page) > 1 {
			page, next = page[:1], "A_ProductionOrder_2?$skiptoken=1"
		} else if len(page) > 1 {
			page = page[1:]
		}
		var doc map[string]interface{}
		if m.v4 {
			doc = map[string]interface{}{"value": page}
			if next != "" {
				doc["@odata.nextLink"] = next
			}
		} else {
			if r.URL.Query().Get("$format") != "json" {
				m.t.Errorf("v2 without $format=json: %s", r.URL)
			}
			d := map[string]interface{}{"results": page}
			if next != "" {
				d["__next"] = m.srv.URL + "/sap/opu/odata/sap/API_PRODUCTION_ORDER_2_SRV/" + next + "&sap-client=100&$format=json"
			}
			doc = map[string]interface{}{"d": d}
		}
		_ = json.NewEncoder(w).Encode(doc)
	case strings.HasSuffix(r.URL.Path, "/API_PROD_ORDER_CONFIRMATION_2_SRV/") && r.Method == http.MethodGet:
		if !strings.EqualFold(r.Header.Get("x-csrf-token"), "fetch") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		m.fetches++
		sess := randHex()
		tok := randHex()
		m.tokens[sess] = tok
		http.SetCookie(w, &http.Cookie{Name: "SAP_SESSIONID_X", Value: sess, Path: "/"})
		w.Header().Set("x-csrf-token", tok)
		w.WriteHeader(http.StatusOK)
	case strings.HasSuffix(r.URL.Path, "/ProdnOrdConf2") && r.Method == http.MethodPost:
		ck, err := r.Cookie("SAP_SESSIONID_X")
		if err != nil || m.tokens[ck.Value] == "" || m.tokens[ck.Value] != r.Header.Get("x-csrf-token") {
			m.refused++
			w.Header().Set("x-csrf-token", "Required")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		m.posts = append(m.posts, body)
		ans := map[string]interface{}{"ConfirmationGroup": fmt.Sprintf("%08d", 1000+len(m.posts)), "ConfirmationCount": "1"}
		for k, v := range body {
			ans[k] = v
		}
		w.WriteHeader(http.StatusCreated)
		if m.v4 {
			_ = json.NewEncoder(w).Encode(ans)
		} else {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"d": ans})
		}
	case strings.HasSuffix(r.URL.Path, "/CancelProdnOrdConf") && r.Method == http.MethodPost:
		ck, err := r.Cookie("SAP_SESSIONID_X")
		if err != nil || m.tokens[ck.Value] != r.Header.Get("x-csrf-token") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		m.cancels = append(m.cancels, r.URL.Query().Get("ConfirmationGroup")+r.URL.Query().Get("ConfirmationCount"))
		_, _ = w.Write([]byte(`{"d":{"ConfirmationGroup":"00009000","ConfirmationCount":"2"}}`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// expire drops every CSRF token: the next POST is refused and the
// connector must fetch a new one.
func (m *sapMock) expire() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tokens = map[string]string{}
}

func (m *sapMock) counts() (fetches, refused, posts int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.fetches, m.refused, len(m.posts)
}

func sapTestEnv(t *testing.T) {
	t.Helper()
	t.Setenv("ENCRYPTION_KEY", "mes-test-encryption-key-32bytes!")
	// The mock listens on loopback: the outbound policy allows it here only.
	t.Setenv("OPENEDGE_OUTBOUND_ALLOW", "127.0.0.1")
}

func sapConnector(t *testing.T, m *sapMock, auth string) *Connector {
	t.Helper()
	ver := "v2"
	if m.v4 {
		ver = "v4"
	}
	c := &Connector{ID: 1, OrgID: 1, Name: "SAP", Kind: "sap", Config: ConnectorConfig{SAP: &SAPConfig{ODataVersion: ver, Auth: auth,
		Username: "RFC_USER", ClientID: "openedge", TokenURL: m.srv.URL + "/oauth/token", Client: "100",
		OrderServiceURL:        m.srv.URL + "/sap/opu/odata/sap/API_PRODUCTION_ORDER_2_SRV",
		ConfirmationServiceURL: m.srv.URL + "/sap/opu/odata/sap/API_PROD_ORDER_CONFIRMATION_2_SRV",
		OrdersQuery:            "$expand=to_ProductionOrderOperation"}}}
	if err := checkConnector(c); err != nil {
		t.Fatal(err)
	}
	enc, err := crypto.Encrypt("s3cret")
	if err != nil {
		t.Fatal(err)
	}
	c.secret = enc
	return c
}

func sapOrder(code string, ops ...string) map[string]interface{} {
	o := map[string]interface{}{"ManufacturingOrder": code, "Material": "M-" + code, "TotalQuantity": "10", "ProductionUnit": "PC",
		"MfgOrderPlannedStartDate": "/Date(1796630400000)/"}
	var list []map[string]interface{}
	for i, name := range ops {
		list = append(list, map[string]interface{}{"ManufacturingOrderOperation": fmt.Sprintf("%04d", 10*(i+1)),
			"MfgOrderOperationText": name, "WorkCenter": "WC" + fmt.Sprint(i+1)})
	}
	if list != nil {
		o["to_ProductionOrderOperation"] = map[string]interface{}{"results": list}
		o["_ProductionOrderOperation"] = list
	}
	return o
}

// The SAP session: orders over two pages (OData v2 and v4), basic and
// OAuth2 client credentials, a CSRF token fetched once for several
// confirmations and fetched again when SAP refuses it (403), the
// confirmation's id read from the answer.
//
//nolint:gocyclo // every version and authentication, step by step
func TestSAPSession(t *testing.T) {
	sapTestEnv(t)
	ctx := context.Background()
	for _, v4 := range []bool{false, true} {
		for _, auth := range []string{"basic", "oauth2"} {
			m := newSAPMock(t, v4)
			if auth == "oauth2" {
				m.bearer = "tok-" + randHex()
			}
			m.orders = []map[string]interface{}{sapOrder("1000001", "Taglio", "Piega"), sapOrder("1000002")}
			c := sapConnector(t, m, auth)
			ss, err := newSAPSession(c)
			if err != nil {
				t.Fatal(err)
			}
			recs, err := ss.orders(ctx)
			if err != nil || len(recs) != 2 {
				t.Fatalf("v4 %v %s: orders %v %v", v4, auth, recs, err)
			}
			o, err := recs[0].ToOrder("", nil)
			if err != nil || o.Code != "1000001" || len(o.Operations) != 2 || o.Operations[1].Name != "Piega" || *o.Quantity != 10 {
				t.Fatalf("v4 %v %s: order %+v %v", v4, auth, o, err)
			}
			conf := erp.OperationConfirmation{Code: "1000001", Operation: "0010", Good: 9, Scrap: 1, UOM: "PC", Final: false}
			id1, err := ss.confirm(ctx, conf.JSON(&c.Mapping, ss.style()))
			if err != nil || id1 != "00001001/1" {
				t.Fatalf("v4 %v %s: confirm %q %v", v4, auth, id1, err)
			}
			conf.Operation, conf.Final = "0020", true
			if _, err = ss.confirm(ctx, conf.JSON(&c.Mapping, ss.style())); err != nil {
				t.Fatal(err)
			}
			if f, r, p := m.counts(); f != 1 || r != 0 || p != 2 {
				t.Fatalf("v4 %v %s: %d fetches, %d refused, %d posts; want one token for both", v4, auth, f, r, p)
			}
			// The token expires: one 403, a new token, the POST again.
			m.expire()
			if _, err = ss.confirm(ctx, conf.JSON(&c.Mapping, ss.style())); err != nil {
				t.Fatal(err)
			}
			if f, r, p := m.counts(); f != 2 || r != 1 || p != 3 {
				t.Fatalf("v4 %v %s after expiry: %d fetches, %d refused, %d posts", v4, auth, f, r, p)
			}
			body := m.posts[1]
			if v4 {
				if body["ConfirmationYieldQuantity"] != 9.0 || body["FinalConfirmationType"] != "X" {
					t.Fatalf("v4 body %v", body)
				}
			} else if body["ConfirmationYieldQuantity"] != "9" || body["OrderOperation"] != "0020" || body["ConfirmationUnit"] != "PC" {
				t.Fatalf("v2 body %v", body)
			}
			if auth == "oauth2" && m.oauth != 1 {
				t.Fatalf("token fetched %d times", m.oauth)
			}
		}
	}
}

// A wrong password: no confirmation, a clear error; a 400 from SAP is a
// refusal that is not retried.
func TestSAPRefusals(t *testing.T) {
	sapTestEnv(t)
	ctx := context.Background()
	m := newSAPMock(t, false)
	c := sapConnector(t, m, "basic")
	enc, _ := crypto.Encrypt("wrong")
	c.secret = enc
	ss, _ := newSAPSession(c)
	if _, err := ss.confirm(ctx, map[string]interface{}{"OrderID": "1"}); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("wrong password: %v", err)
	}
	if _, err := ss.orders(ctx); err == nil {
		t.Fatal("orders read with a wrong password")
	}
	// The outbound policy: a service URL on loopback is refused unless the
	// operator allows it.
	t.Setenv("OPENEDGE_OUTBOUND_ALLOW", "")
	bad := &Connector{Name: "x", Kind: "sap", Config: ConnectorConfig{SAP: &SAPConfig{OrderServiceURL: "http://127.0.0.1:8081/api"}}}
	if err := checkConnector(bad); !IsValidation(err) {
		t.Fatalf("loopback service: %v", err)
	}
	bad.Config.SAP.OrderServiceURL = "http://169.254.169.254/latest"
	if err := checkConnector(bad); !IsValidation(err) {
		t.Fatalf("metadata service: %v", err)
	}
	bad.Config.SAP = &SAPConfig{Auth: "oauth2"}
	if err := checkConnector(bad); !IsValidation(err) {
		t.Fatalf("oauth2 without a token URL: %v", err)
	}
	ok := &Connector{Name: "x", Kind: "sap"}
	if err := checkConnector(ok); err != nil || ok.Config.SAP.ODataVersion != "v2" || ok.Mapping.Orders[erp.FieldCode] != "ManufacturingOrder" ||
		ok.Mapping.OperationConfirmations[erp.OpConfGood] != "ConfirmationYieldQuantity" {
		t.Fatalf("defaults %+v %v", ok.Config.SAP, err)
	}
	// A mapping given wins over the defaults.
	own := &Connector{Name: "x", Kind: "sap", Mapping: erp.Mapping{Orders: map[string]string{erp.FieldCode: "OrderNumber"}}}
	if err := checkConnector(own); err != nil || own.Mapping.Orders[erp.FieldCode] != "OrderNumber" || own.Mapping.Orders[erp.FieldItem] != "Material" {
		t.Fatalf("own mapping %+v %v", own.Mapping.Orders, err)
	}
}
