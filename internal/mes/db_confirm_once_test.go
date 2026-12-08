package mes

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// A confirmation goes out at most once: the ERP takes the POST and the
// connection drops before it answers — the outcome is unknown, so the next
// runs do not send it again; once requeued by hand it goes out with the
// same Idempotency-Key. A refusal (4xx) gives the claim back: sent again.
func TestConfirmationAtMostOnceAgainstPostgres(t *testing.T) {
	st, conn := testStore(t)
	sapTestEnv(t)
	ctx := context.Background()
	var mu sync.Mutex
	var keys []string
	mode := "drop"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/orders" {
			_, _ = io.WriteString(w, `[{"code":"U-1","qty":"5"}]`)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		m := mode
		mu.Unlock()
		switch m {
		case "drop": // received, then the line goes down
			hj, _ := w.(http.Hijacker)
			cn, _, _ := hj.Hijack()
			_ = cn.Close()
		case "refuse":
			w.WriteHeader(http.StatusUnprocessableEntity)
		default:
			_, _ = io.WriteString(w, `{"id":"E-1"}`)
		}
	}))
	defer srv.Close()
	c, err := st.SaveConnector(ctx, 1, 0, &Connector{Name: "Once", Kind: "rest", Enabled: true,
		Config: ConnectorConfig{PullURL: srv.URL + "/orders", PushURL: srv.URL + "/conf", ConfirmationIDPath: "id", ConfirmOn: StatusCompleted}})
	must(t, err)
	c.Mapping.Orders = map[string]string{"code": "code", "quantity": "qty"}
	c, err = st.SaveConnector(ctx, 1, c.ID, c)
	must(t, err)
	_, err = st.Run(ctx, 1, c, "test")
	must(t, err)
	o, err := st.OrderByCode(ctx, 1, "U-1")
	must(t, err)
	for _, a := range []string{ActionStart, ActionComplete} {
		_, err = st.ApplyAction(ctx, 1, o.ID, a, "op", "")
		must(t, err)
	}
	status := func() string {
		var s string
		if qerr := conn.QueryRowContext(ctx, `SELECT status FROM erp_confirmations WHERE connector_id = $1 AND order_id = $2`, c.ID, o.ID).Scan(&s); qerr != nil {
			return "none"
		}
		return s
	}
	sent := func() int { mu.Lock(); defer mu.Unlock(); return len(keys) }

	// Received, no answer: unknown, and not sent again by later runs.
	for i := 0; i < 3; i++ {
		_, _ = st.Run(ctx, 1, c, "test")
	}
	if sent() != 1 || status() != "unknown" {
		t.Fatalf("after a dropped answer: %d posts, status %s", sent(), status())
	}
	// Requeued by hand: sent again with the same key, and refused: given back.
	mu.Lock()
	mode = "refuse"
	mu.Unlock()
	n, err := st.RequeueConfirmations(ctx, 1, c.ID)
	must(t, err)
	if n != 1 {
		t.Fatalf("requeued %d", n)
	}
	_, _ = st.Run(ctx, 1, c, "test")
	if sent() != 2 || status() != "none" {
		t.Fatalf("after a refusal: %d posts, status %s", sent(), status())
	}
	// Accepted: sent, once.
	mu.Lock()
	mode = "ok"
	mu.Unlock()
	for i := 0; i < 2; i++ {
		_, _ = st.Run(ctx, 1, c, "test")
	}
	if sent() != 3 || status() != "sent" {
		t.Fatalf("after acceptance: %d posts, status %s", sent(), status())
	}
	mu.Lock()
	defer mu.Unlock()
	if keys[0] != keys[1] || keys[1] != keys[2] {
		t.Fatalf("idempotency keys %v", keys)
	}
}
