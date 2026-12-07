package mes

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// A REST connector that confirms operations: an order pulled with its
// routing, each operation POSTed once when it completes (its own
// Idempotency-Key, the ERP's id kept), the order itself not confirmed
// again as a whole.
//
//nolint:gocyclo // one scenario against a stand-in ERP, step by step
func TestRESTOperationConfirmationsAgainstPostgres(t *testing.T) {
	st, conn := testStore(t)
	sapTestEnv(t)
	ctx := context.Background()
	var mu sync.Mutex
	var keys []string
	var bodies []map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/orders":
			_, _ = io.WriteString(w, `[{"code":"R-9","qty":"5","ciclo":[{"n":"10","t":"Taglio","m":"Pressa 1"},{"n":"20","t":"Piega","m":"Pressa 2"}]}]`)
		case "/conf", "/conf-ops":
			var b map[string]interface{}
			_ = json.NewDecoder(r.Body).Decode(&b)
			b["_path"] = r.URL.Path
			bodies = append(bodies, b)
			keys = append(keys, r.Header.Get("Idempotency-Key"))
			_, _ = fmt.Fprintf(w, `{"result":{"id":"C-%d"}}`, len(bodies))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	c, err := st.SaveConnector(ctx, 1, 0, &Connector{Name: "Gestionale", Kind: "rest", Enabled: true,
		Config: ConnectorConfig{PullURL: srv.URL + "/orders", PushURL: srv.URL + "/conf", OperationPushURL: srv.URL + "/conf-ops",
			ConfirmOperations: true, ConfirmationIDPath: "result.id", ConfirmOn: StatusCompleted}})
	must(t, err)
	c.Mapping.Orders = map[string]string{"code": "code", "quantity": "qty", "operations": "ciclo"}
	c.Mapping.Operations = map[string]string{"operation": "n", "name": "t", "machine": "m"}
	c.Mapping.OperationConfirmations = map[string]string{"code": "ordine", "operation": "fase", "good": "buoni", "final": "ultima"}
	c, err = st.SaveConnector(ctx, 1, c.ID, c)
	must(t, err)
	_, err = st.Run(ctx, 1, c, "test")
	must(t, err)
	o, err := st.OrderByCode(ctx, 1, "R-9")
	must(t, err)
	ops, _ := st.Operations(ctx, 1, o.ID)
	if len(ops) != 2 || ops[1].AssetName != "Pressa 2" || ops[0].Quantity != 5 {
		t.Fatalf("routing %+v", ops)
	}
	_, err = st.ApplyAction(ctx, 1, o.ID, ActionStart, "op", "")
	must(t, err)
	for _, op := range ops {
		_, err = st.ApplyOperationAction(ctx, 1, o.ID, op.ID, ActionStart, "op", "")
		must(t, err)
		_, err = st.AddOperationQuantity(ctx, 1, o.ID, op.ID, 5, 0, "", "op")
		must(t, err)
		_, err = st.ApplyOperationAction(ctx, 1, o.ID, op.ID, ActionComplete, "op", "")
		must(t, err)
	}
	for i := 0; i < 2; i++ {
		_, err = st.Run(ctx, 1, c, "test")
		must(t, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 || bodies[0]["_path"] != "/conf-ops" || bodies[0]["fase"] != "10" || bodies[0]["ordine"] != "R-9" ||
		bodies[0]["buoni"] != 5.0 || bodies[0]["ultima"] != false || bodies[1]["ultima"] != true || len(bodies[0]) != 5 {
		t.Fatalf("posted %v", bodies)
	}
	if keys[0] == keys[1] || keys[0] != fmt.Sprintf("openedge-1-%d-op-%d", c.ID, ops[0].ID) {
		t.Fatalf("keys %v", keys)
	}
	var ids []string
	rows, err := conn.QueryContext(ctx, `SELECT external_id FROM erp_operation_confirmations WHERE connector_id = $1 ORDER BY operation_id`, c.ID)
	must(t, err)
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		ids = append(ids, s)
	}
	_ = rows.Close()
	if len(ids) != 2 || ids[0] != "C-1" || ids[1] != "C-2" {
		t.Fatalf("ids %v", ids)
	}
	// The CSV of operations has nothing left either.
	b, _, err := st.ExportOperationsCSV(ctx, 1, c, false)
	must(t, err)
	if n := len(splitLines(string(b))); n != 1 {
		t.Fatalf("operations CSV after the push: %d lines", n)
	}
}

func splitLines(s string) []string {
	var out []string
	cur := ""
	for _, r := range s {
		if r == '\n' {
			out = append(out, cur)
			cur = ""
			continue
		}
		cur += string(r)
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}
