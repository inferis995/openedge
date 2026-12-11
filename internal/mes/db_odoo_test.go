package mes

import (
	"context"
	"testing"
)

// An Odoo manufacturing order imported with its work orders as the
// routing, run operation by operation, each work order confirmed once
// (write on mrp.workorder, the record kept as the confirmation's id); an
// order without work orders confirmed once on mrp.production; a second run
// sends nothing.
//
//nolint:gocyclo // one scenario against a stand-in Odoo, step by step
func TestOdooFlowAgainstPostgres(t *testing.T) {
	st, conn := testStore(t)
	sapTestEnv(t)
	ctx := context.Background()
	m := newOdooMock(t)
	m.orders = []map[string]interface{}{odooOrder(11, "WH/MO/00011"), odooOrder(12, "WH/MO/00012")}
	key := "api-key"
	c, err := st.SaveConnector(ctx, 1, 0, &Connector{Name: "Odoo", Kind: "odoo", Enabled: true, Secret: &key,
		Config: ConnectorConfig{ConfirmOperations: true, Odoo: &OdooConfig{URL: m.srv.URL, Database: "prod", Login: "mes@acme.example"}}})
	must(t, err)
	if !c.HasSecret || c.Config.Odoo.ConfirmModel != "mrp.production" || c.Config.TimeZone != "UTC" {
		t.Fatalf("connector %+v", c.Config.Odoo)
	}
	res, err := st.Run(ctx, 1, c, "test")
	must(t, err)
	if len(res) != 2 || res[0].Created != 2 || res[1].Created != 0 {
		t.Fatalf("first run %+v %+v", res[0], res)
	}
	o, err := st.OrderByCode(ctx, 1, "WH/MO/00011")
	must(t, err)
	ops, err := st.Operations(ctx, 1, o.ID)
	must(t, err)
	if len(ops) != 2 || ops[0].AssetName != "Pressa 1" || ops[1].ExternalRef != "32" {
		t.Fatalf("routing %+v", ops)
	}
	_, err = st.ApplyAction(ctx, 1, o.ID, ActionRelease, "op", "")
	must(t, err)
	for _, op := range ops {
		_, err = st.ApplyOperationAction(ctx, 1, o.ID, op.ID, ActionStart, "op", "")
		must(t, err)
		_, err = st.AddOperationQuantity(ctx, 1, o.ID, op.ID, 9, 1, "", "op")
		must(t, err)
		_, err = st.ApplyOperationAction(ctx, 1, o.ID, op.ID, ActionComplete, "op", "")
		must(t, err)
	}
	plain, err := st.OrderByCode(ctx, 1, "WH/MO/00012")
	must(t, err)
	// WH/MO/00012 has no work orders: it is confirmed whole.
	_, err = st.ApplyAction(ctx, 1, plain.ID, ActionStart, "op", "")
	must(t, err)
	_, err = st.AddQuantity(ctx, 1, plain.ID, 12, 0, "", "op")
	must(t, err)
	for _, a := range []string{ActionComplete, ActionClose} {
		_, err = st.ApplyAction(ctx, 1, plain.ID, a, "op", "")
		must(t, err)
	}
	res, err = st.Run(ctx, 1, c, "test")
	must(t, err)
	if res[1].Created != 3 || res[1].Errors != 0 {
		t.Fatalf("confirmations %+v", res[1])
	}
	if len(m.writes) != 3 || m.writes[0][0] != "mrp.workorder" || m.writes[2][0] != "mrp.production" {
		t.Fatalf("writes %v", m.writes)
	}
	var ext string
	must(t, conn.QueryRowContext(ctx, `SELECT external_id FROM erp_confirmations WHERE connector_id = $1 AND order_id = $2`, c.ID, plain.ID).Scan(&ext))
	if ext != "mrp.production/12" {
		t.Fatalf("the order's confirmation id %q", ext)
	}
	res, err = st.Run(ctx, 1, c, "test")
	must(t, err)
	if len(m.writes) != 3 || res[1].Created != 0 || res[0].Skipped != 2 {
		t.Fatalf("a further run: %d writes, %+v", len(m.writes), res)
	}
}
