package mes

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
)

// An order imported from SAP with its routing, run operation by operation,
// each operation confirmed once with a valid CSRF token (and the id SAP
// gave it kept); an order without a routing confirmed once on the default
// operation; a second run sends nothing.
//
//nolint:gocyclo // one scenario against a stand-in SAP, step by step
func TestSAPFlowAgainstPostgres(t *testing.T) {
	st, conn := testStore(t)
	sapTestEnv(t)
	ctx := context.Background()
	m := newSAPMock(t, false)
	ops := sapOrder("1000001", "Taglio", "Piega", "Collaudo")
	list := ops["to_ProductionOrderOperation"].(map[string]interface{})["results"].([]map[string]interface{})
	for i, wc := range []string{"Pressa 1", "Pressa 2", "Pressa 1"} {
		list[i]["WorkCenter"] = wc
	}
	m.orders = []map[string]interface{}{ops, sapOrder("1000002")}
	secret := "s3cret"
	c, err := st.SaveConnector(ctx, 1, 0, &Connector{Name: "S4", Kind: "sap", Enabled: true, Secret: &secret,
		Config: ConnectorConfig{SAP: &SAPConfig{Username: "RFC_USER", Client: "100",
			OrderServiceURL:        m.srv.URL + "/sap/opu/odata/sap/API_PRODUCTION_ORDER_2_SRV",
			ConfirmationServiceURL: m.srv.URL + "/sap/opu/odata/sap/API_PROD_ORDER_CONFIRMATION_2_SRV",
			OrdersQuery:            "$expand=to_ProductionOrderOperation"}}})
	must(t, err)
	if !c.HasSecret || c.Config.SAP.ConfirmationEntitySet != "ProdnOrdConf2" {
		t.Fatalf("connector %+v", c)
	}
	res, err := st.Run(ctx, 1, c, "test")
	must(t, err)
	if len(res) != 2 || res[0].Created != 2 || res[1].Created != 0 {
		t.Fatalf("first run %+v", res)
	}
	o, err := st.OrderByCode(ctx, 1, "1000001")
	must(t, err)
	opsList, err := st.Operations(ctx, 1, o.ID)
	must(t, err)
	if len(opsList) != 3 || opsList[1].AssetName != "Pressa 2" || opsList[2].ExternalRef != "0030" || o.Source != "erp:S4" {
		t.Fatalf("imported routing %+v", opsList)
	}
	// The same orders again: nothing new.
	res, err = st.Run(ctx, 1, c, "test")
	must(t, err)
	if res[0].Created != 0 || res[0].Skipped != 2 {
		t.Fatalf("second import %+v", res[0])
	}
	// Run the routing; the first operation is confirmed after it completes,
	// before the order ends.
	_, err = st.ApplyAction(ctx, 1, o.ID, ActionRelease, "op", "")
	must(t, err)
	for i, op := range opsList {
		_, err = st.ApplyOperationAction(ctx, 1, o.ID, op.ID, ActionStart, "op", "")
		must(t, err)
		_, err = st.AddOperationQuantity(ctx, 1, o.ID, op.ID, float64(10-i), float64(i), "", "op")
		must(t, err)
		_, err = st.ApplyOperationAction(ctx, 1, o.ID, op.ID, ActionComplete, "op", "")
		must(t, err)
		if i == 0 {
			res, err = st.Run(ctx, 1, c, "test")
			must(t, err)
			if res[1].Created != 1 {
				t.Fatalf("the first operation's confirmation %+v", res[1])
			}
		}
	}
	plain, err := st.OrderByCode(ctx, 1, "1000002")
	must(t, err)
	for _, a := range []string{ActionStart, ActionComplete, ActionClose} {
		_, err = st.ApplyAction(ctx, 1, plain.ID, a, "op", "")
		must(t, err)
	}
	_, err = st.AddQuantity(ctx, 1, plain.ID, 10, 0, "", "op")
	if !IsValidation(err) {
		t.Fatalf("quantity on a closed order: %v", err)
	}
	res, err = st.Run(ctx, 1, c, "test")
	must(t, err)
	if res[1].Created != 3 || res[1].Errors != 0 {
		t.Fatalf("confirmations %+v", res[1])
	}
	fetches, refused, posts := m.counts()
	if posts != 4 || refused != 0 || fetches != 2 {
		t.Fatalf("SAP saw %d posts, %d refused, %d token fetches", posts, refused, fetches)
	}
	last := m.posts[2]
	if last["OrderID"] != "1000001" || last["OrderOperation"] != "0030" || last["FinalConfirmationType"] != "X" || last["ConfirmationYieldQuantity"] != "8" {
		t.Fatalf("the last operation's confirmation %v", last)
	}
	if p := m.posts[3]; p["OrderID"] != "1000002" || p["OrderOperation"] != "0010" || p["FinalConfirmationType"] != "X" || len(fmt.Sprint(p["ExternalSystemConfirmation"])) != 36 {
		t.Fatalf("the plain order's confirmation %v", p)
	}
	var n, withID int
	must(t, conn.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(*) FILTER (WHERE external_id <> '') FROM erp_messages
		WHERE connector_id = $1 AND operation_id IS NOT NULL`, c.ID).Scan(&n, &withID))
	if n != 3 || withID != 3 {
		t.Fatalf("operation confirmations %d, with SAP's id %d", n, withID)
	}
	var ext string
	must(t, conn.QueryRowContext(ctx, `SELECT external_id FROM erp_messages WHERE connector_id = $1 AND order_id = $2`, c.ID, plain.ID).Scan(&ext))
	if ext != "00001004/1" {
		t.Fatalf("the order's confirmation id %q", ext)
	}
	// Once only: a further run sends nothing, even with SAP's tokens gone.
	m.expire()
	res, err = st.Run(ctx, 1, c, "test")
	must(t, err)
	if _, _, p := m.counts(); p != 4 || res[1].Created != 0 {
		t.Fatalf("a further run posted %d (%+v)", p, res[1])
	}
	// Another organization cannot reach the connector.
	if _, err = st.GetConnector(ctx, 2, c.ID); err != ErrNotFound {
		t.Fatalf("rival reads the connector: %v", err)
	}
	// Without ENCRYPTION_KEY a secret is not stored (the API answers 409).
	t.Setenv("ENCRYPTION_KEY", "")
	_, err = st.SaveConnector(ctx, 1, 0, &Connector{Name: "S4-bis", Kind: "sap", Enabled: true, Secret: &secret})
	if !errors.Is(err, crypto.ErrNoEncryptionKey) {
		t.Fatalf("a secret without the key: %v", err)
	}
}
