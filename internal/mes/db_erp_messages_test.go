package mes

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// erpStub is an ERP that keeps what it is sent, and answers as told.
type erpStub struct {
	mu     sync.Mutex
	orders string
	mode   string // "", refuse, drop
	posts  []string
	keys   []string
	srv    *httptest.Server
}

func newERPStub(t *testing.T, orders string) *erpStub {
	e := &erpStub{orders: orders}
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.mu.Lock()
		defer e.mu.Unlock()
		if r.URL.Path == "/orders" {
			_, _ = io.WriteString(w, e.orders)
			return
		}
		var b map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&b)
		switch e.mode {
		case "refuse":
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = io.WriteString(w, `{"error":{"message":"periodo chiuso"}}`)
			return
		case "drop":
			hj, _ := w.(http.Hijacker)
			cn, _, _ := hj.Hijack()
			_ = cn.Close()
			return
		}
		line := r.URL.Path
		if strings.HasPrefix(line, "/undo") {
			line += fmt.Sprintf(" %v", b["confirmation"])
		} else {
			line += fmt.Sprintf(" %v/%v %v", b["good"], b["scrap"], b["tipo"])
		}
		e.posts = append(e.posts, line)
		e.keys = append(e.keys, r.Header.Get("Idempotency-Key"))
		_, _ = fmt.Fprintf(w, `{"id":"E-%d"}`, len(e.posts))
	}))
	t.Cleanup(e.srv.Close)
	return e
}

func (e *erpStub) set(mode string) { e.mu.Lock(); e.mode = mode; e.mu.Unlock() }

func (e *erpStub) take() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := strings.Join(e.posts, "; ")
	e.posts = nil
	return out
}

//nolint:gocritic // a configuration written in the call reads better
func stubConnector(t *testing.T, st *Store, e *erpStub, cfg ConnectorConfig) *Connector {
	t.Helper()
	cfg.PullURL, cfg.PushURL, cfg.ConfirmationIDPath, cfg.ConfirmOn = e.srv.URL+"/orders", e.srv.URL+"/conf", "id", StatusCompleted
	c := &Connector{Name: "Gestionale", Kind: "rest", Enabled: true, Config: cfg}
	c.Mapping.Confirmations = map[string]string{"kind": "tipo"}
	c.Mapping.Orders = map[string]string{"quantity": "qty"}
	c, err := st.SaveConnector(context.Background(), 1, 0, c)
	must(t, err)
	return c
}

func step(t *testing.T, st *Store, c *Connector) {
	t.Helper()
	_, _ = st.Run(context.Background(), 1, c, "test")
}

// What is made while the order runs goes out as differences, each with a key
// of its own; the final one carries the rest; pieces found bad afterwards go
// out as a correction.
func TestPartialConfirmationsAgainstPostgres(t *testing.T) {
	st, _ := testStore(t)
	sapTestEnv(t)
	ctx := context.Background()
	e := newERPStub(t, `[{"code":"P-1","qty":"20"}]`)
	c := stubConnector(t, st, e, ConnectorConfig{PartialConfirmations: true})
	step(t, st, c)
	o, err := st.OrderByCode(ctx, 1, "P-1")
	must(t, err)
	act := func(a string) { t.Helper(); _, aerr := st.ApplyAction(ctx, 1, o.ID, a, "op", "prova"); must(t, aerr) }
	made := func(good, scrap float64) { t.Helper(); _, qerr := st.AddQuantity(ctx, 1, o.ID, good, scrap, "", "op"); must(t, qerr) }
	act(ActionStart)
	step(t, st, c)
	made(4, 0)
	step(t, st, c)
	step(t, st, c)
	made(3, 1)
	step(t, st, c)
	made(3, 0)
	act(ActionComplete)
	step(t, st, c)
	step(t, st, c)
	if got, want := e.take(), "/conf 4/0 partial; /conf 3/1 partial; /conf 3/0 final"; got != want {
		t.Fatalf("sent %q, want %q", got, want)
	}
	if e.keys[0] == e.keys[1] || !strings.HasSuffix(e.keys[2], "-3") {
		t.Fatalf("keys %v", e.keys)
	}
	act(ActionReopen)
	made(-2, 2)
	act(ActionComplete)
	step(t, st, c)
	if got, want := e.take(), "/conf -2/2 correction"; got != want {
		t.Fatalf("corrected with %q, want %q", got, want)
	}
}

// An ERP that takes confirmations back: the earlier ones are reversed, last
// first, and the order is confirmed anew.
func TestReversalsAgainstPostgres(t *testing.T) {
	st, _ := testStore(t)
	sapTestEnv(t)
	ctx := context.Background()
	e := newERPStub(t, `[{"code":"S-1","qty":"20"}]`)
	c := stubConnector(t, st, e, ConnectorConfig{ReversalURL: e.srv.URL + "/undo/{confirmation}"})
	step(t, st, c)
	o, err := st.OrderByCode(ctx, 1, "S-1")
	must(t, err)
	do := func(a string) { t.Helper(); _, aerr := st.ApplyAction(ctx, 1, o.ID, a, "op", "prova"); must(t, aerr) }
	do(ActionStart)
	_, err = st.AddQuantity(ctx, 1, o.ID, 10, 0, "", "op")
	must(t, err)
	do(ActionComplete)
	step(t, st, c)
	do(ActionReopen)
	_, err = st.AddQuantity(ctx, 1, o.ID, -4, 0, "", "op")
	must(t, err)
	step(t, st, c) // open again: nothing is final, nothing is sent
	do(ActionComplete)
	step(t, st, c)
	step(t, st, c)
	if got, want := e.take(), "/conf 10/0 final; /undo/E-1 E-1; /conf 6/0 final"; got != want {
		t.Fatalf("sent %q, want %q", got, want)
	}
	list, err := st.ERPMessages(ctx, 1, ERPMessageFilter{Status: "all", OrderID: o.ID})
	must(t, err)
	if len(list) != 3 || list[1].Kind != MsgReversal || !list[2].Reversed || list[0].Good != 6 {
		t.Fatalf("messages %+v", list)
	}
}

// SAP: the wrong confirmation is cancelled by its key, then sent anew.
func TestSAPReversalAgainstPostgres(t *testing.T) {
	st, _ := testStore(t)
	sapTestEnv(t)
	ctx := context.Background()
	m := newSAPMock(t, false)
	m.orders = []map[string]interface{}{sapOrder("1000009")}
	secret := "s3cret"
	c, err := st.SaveConnector(ctx, 1, 0, &Connector{Name: "S4", Kind: "sap", Enabled: true, Secret: &secret,
		Config: ConnectorConfig{ConfirmOn: StatusCompleted, SAP: &SAPConfig{Username: "RFC_USER", Client: "100",
			OrderServiceURL:        m.srv.URL + "/sap/opu/odata/sap/API_PRODUCTION_ORDER_2_SRV",
			ConfirmationServiceURL: m.srv.URL + "/sap/opu/odata/sap/API_PROD_ORDER_CONFIRMATION_2_SRV"}}})
	must(t, err)
	test := st.TestConnection(ctx, 1, c)
	if !test.OK || len(test.Steps) != 2 || test.Steps[0].Sample[0].Code != "1000009" || test.Steps[1].Status != CheckOK {
		t.Fatalf("connection test %+v", test)
	}
	step(t, st, c)
	o, err := st.OrderByCode(ctx, 1, "1000009")
	must(t, err)
	do := func(a string) { t.Helper(); _, aerr := st.ApplyAction(ctx, 1, o.ID, a, "op", "prova"); must(t, aerr) }
	do(ActionStart)
	_, err = st.AddQuantity(ctx, 1, o.ID, 10, 0, "", "op")
	must(t, err)
	do(ActionComplete)
	step(t, st, c)
	do(ActionReopen)
	_, err = st.AddQuantity(ctx, 1, o.ID, -1, 1, "", "op")
	must(t, err)
	do(ActionComplete)
	step(t, st, c)
	if len(m.cancels) != 1 || m.cancels[0] != "'00001001''1'" || len(m.posts) != 2 || m.posts[1]["ConfirmationYieldQuantity"] != "9" {
		t.Fatalf("SAP cancelled %v, got %v", m.cancels, m.posts)
	}
	if m.posts[0]["ExternalSystemConfirmation"] == m.posts[1]["ExternalSystemConfirmation"] {
		t.Fatal("two confirmations with one key")
	}
}

// A refused message keeps the ERP's words and can be sent again by itself; one
// without an answer waits for somebody, who sends it again or says it is
// settled; another organization sees none of it.
func TestERPMessagesAgainstPostgres(t *testing.T) { //nolint:gocyclo // one story, told in order
	st, _ := testStore(t)
	sapTestEnv(t)
	ctx := context.Background()
	e := newERPStub(t, `[{"code":"M-1","qty":"5"},{"code":"M-2","qty":"5"},{"code":"M-3","qty":"molti"},{"code":"M-4","qty":"1","machine":"Mai vista"}]`)
	c := stubConnector(t, st, e, ConnectorConfig{})
	step(t, st, c)
	bad, err := st.ERPImportErrors(ctx, 1, 0)
	must(t, err)
	if len(bad) != 2 || !strings.Contains(bad[0].Error+bad[1].Error, "Mai vista") {
		t.Fatalf("records not taken %+v", bad)
	}
	for _, code := range []string{"M-1", "M-2"} {
		o, oerr := st.OrderByCode(ctx, 1, code)
		must(t, oerr)
		for _, a := range []string{ActionStart, ActionComplete} {
			_, err = st.ApplyAction(ctx, 1, o.ID, a, "op", "")
			must(t, err)
		}
	}
	e.set("refuse")
	step(t, st, c)
	step(t, st, c)
	list, err := st.ERPMessages(ctx, 1, ERPMessageFilter{})
	must(t, err)
	if len(list) != 2 || list[0].Status != MsgRefused || list[0].Attempts != 2 || !strings.Contains(list[0].Error, "periodo chiuso") {
		t.Fatalf("refused %+v", list)
	}
	if got, _ := st.GetConnector(ctx, 1, c.ID); got.Problems != 4 {
		t.Fatalf("problems %d", got.Problems)
	}
	if other, _ := st.ERPMessages(ctx, 2, ERPMessageFilter{Status: "all"}); len(other) != 0 {
		t.Fatalf("the rival reads %d messages", len(other))
	}
	if _, err = st.ResendMessage(ctx, 2, list[0].ID); err != ErrNotFound {
		t.Fatalf("the rival resends: %v", err)
	}
	again, err := st.ResendMessage(ctx, 1, list[0].ID)
	must(t, err)
	if again.Status != MsgRefused || again.Attempts != 3 {
		t.Fatalf("resent and refused %+v", again)
	}
	e.set("")
	again, err = st.ResendMessage(ctx, 1, list[0].ID)
	must(t, err)
	if again.Status != MsgSent || again.ExternalID != "E-1" || again.Error != "" {
		t.Fatalf("resent %+v", again)
	}
	if got := e.take(); got != "/conf 0/0 final" {
		t.Fatalf("only that one goes out: %q", got)
	}
	if _, err = st.ResendMessage(ctx, 1, list[0].ID); !isConflict(err) {
		t.Fatalf("a sent message sent again: %v", err)
	}
	e.set("drop")
	step(t, st, c)
	un, err := st.GetERPMessage(ctx, 1, list[1].ID)
	must(t, err)
	if un.Status != MsgUnknown {
		t.Fatalf("no answer: %+v", un)
	}
	un, err = st.HandleMessage(ctx, 1, un.ID, "CONF-77", "trovata in ERP", "anna")
	must(t, err)
	if un.Status != MsgHandled || un.ExternalID != "CONF-77" || un.HandledBy != "anna" {
		t.Fatalf("handled %+v", un)
	}
	e.set("")
	step(t, st, c)
	if got := e.take(); got != "" {
		t.Fatalf("sent after it was settled by hand: %q", got)
	}
	// Corrected in the ERP: the record is taken and its error goes.
	e.mu.Lock()
	e.orders = `[{"code":"M-3","qty":"7"}]`
	e.mu.Unlock()
	step(t, st, c)
	bad, err = st.ERPImportErrors(ctx, 1, c.ID)
	must(t, err)
	if len(bad) != 1 || bad[0].OrderCode != "M-4" || bad[0].Times < 4 {
		t.Fatalf("records not taken %+v", bad)
	}
	if err = st.DismissImportError(ctx, 2, bad[0].ID); err != ErrNotFound {
		t.Fatalf("the rival dismisses: %v", err)
	}
	must(t, st.DismissImportError(ctx, 1, bad[0].ID))
}

// A connection test reads and changes nothing.
func TestConnectionTestAgainstPostgres(t *testing.T) {
	st, conn := testStore(t)
	sapTestEnv(t)
	ctx := context.Background()
	e := newERPStub(t, `[{"code":"T-1","qty":"5"},{"code":"T-2","qty":"molti"}]`)
	c := stubConnector(t, st, e, ConnectorConfig{})
	r := st.TestConnection(ctx, 1, c)
	if !r.OK || r.Steps[0].Records != 2 || *r.Steps[0].Sample[0].Quantity != 5 || r.Steps[0].Sample[1].Error == "" || r.Steps[1].Status != CheckSkipped {
		t.Fatalf("test %+v", r)
	}
	var n int
	must(t, conn.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM production_orders) + (SELECT COUNT(*) FROM erp_runs) + (SELECT COUNT(*) FROM erp_import_errors)`).Scan(&n))
	if n != 0 || e.take() != "" {
		t.Fatalf("a test left %d rows", n)
	}
	e.srv.Close()
	if r = st.TestConnection(ctx, 1, c); r.OK || r.Steps[0].Status != CheckFailed || r.Steps[0].Detail == "" {
		t.Fatalf("a dead ERP %+v", r)
	}
	ERPDir = t.TempDir()
	file, err := st.SaveConnector(ctx, 1, 0, &Connector{Name: "File", Kind: "csv", Enabled: true})
	must(t, err)
	if r = st.TestConnection(ctx, 1, file); !r.OK || len(r.Steps) != 2 {
		t.Fatalf("folders %+v", r)
	}
}
