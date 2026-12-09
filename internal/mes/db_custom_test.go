package mes

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/mes/erp"
)

func cfDefine(t *testing.T, st *Store, org int, d customfields.Definition) { //nolint:gocritic // hugeParam: a literal per call
	t.Helper()
	if _, err := st.Fields().Create(context.Background(), org, &d, "test"); err != nil {
		t.Fatalf("define %s.%s: %v", d.Entity, d.Key, err)
	}
}

func cfCodes(err error) map[string]string {
	out := map[string]string{}
	var fe customfields.Errors
	if errors.As(err, &fe) {
		for _, e := range fe {
			out[e.Key] = e.Code
		}
	}
	return out
}

// Custom fields on the MES records (docs/modules/CUSTOM_FIELDS.md): an order's
// required, defaulted and locked fields through the store, the list's
// filters and search, the ERP import mapping ERP columns to custom fields
// (an order's and its routing's), the confirmation carrying them back, a
// lot's fields and one made on the way by a link, and another organization
// seeing none of it.
func TestCustomFieldsOnTheMES(t *testing.T) { //nolint:gocyclo // one story across the MES, step by step
	st, conn := testStore(t)
	ctx := context.Background()
	po := customfields.ProductionOrder
	cfDefine(t, st, 1, customfields.Definition{Entity: po, Key: "commessa", Label: "Commessa", Type: customfields.TypeText, Required: true})
	cfDefine(t, st, 1, customfields.Definition{Entity: po, Key: "colore", Label: "Colore", Type: customfields.TypeChoice,
		Options: []customfields.Option{{Value: "rosso", Label: "Rosso"}, {Value: "blu", Label: "Blu"}}})
	cfDefine(t, st, 1, customfields.Definition{Entity: po, Key: "cavita", Label: "Cavità", Type: customfields.TypeInteger,
		Default: json.RawMessage(`2`)})
	cfDefine(t, st, 1, customfields.Definition{Entity: po, Key: "stampo", Label: "Stampo", Type: customfields.TypeText,
		LockedStates: []string{"running", "paused", "completed", "closed"}})
	cfDefine(t, st, 1, customfields.Definition{Entity: customfields.OrderOperation, Key: "attrezzo", Label: "Attrezzo", Type: customfields.TypeText})
	cfDefine(t, st, 1, customfields.Definition{Entity: customfields.Lot, Key: "scadenza", Label: "Scadenza", Type: customfields.TypeDate, Required: true})

	// Created by hand: the required field is asked, the default given.
	_, err := st.CreateOrder(ctx, 1, &OrderInput{Code: strp("OP-C1"), AssetID: intp(1)}, "t", "", 0, "")
	if cfCodes(err)["commessa"] != customfields.CodeRequired {
		t.Fatalf("required not asked: %v", err)
	}
	o, err := st.CreateOrder(ctx, 1, &OrderInput{Code: strp("OP-C1"), AssetID: intp(1), Custom: map[string]interface{}{
		"commessa": "C-2026-001", "colore": "Rosso", "stampo": "ST-7"}}, "t", "", 0, "")
	must(t, err)
	if o.Custom["commessa"] != "C-2026-001" || o.Custom["colore"] != "rosso" || o.Custom["cavita"] != 2.0 {
		t.Fatalf("created %v", o.Custom)
	}
	// A change of the other fields leaves the values; a change of one keeps the rest.
	o, err = st.UpdateOrder(ctx, 1, o.ID, &OrderInput{Notes: strp("nota")})
	must(t, err)
	o, err = st.UpdateOrder(ctx, 1, o.ID, &OrderInput{Custom: map[string]interface{}{"colore": "blu"}})
	if err != nil || o.Custom["colore"] != "blu" || o.Custom["commessa"] != "C-2026-001" {
		t.Fatalf("update %v %v", o.Custom, err)
	}
	// Running, the mold is locked; the color is not.
	_, err = st.ApplyAction(ctx, 1, o.ID, ActionStart, "op", "")
	must(t, err)
	_, err = st.UpdateOrder(ctx, 1, o.ID, &OrderInput{Custom: map[string]interface{}{"stampo": "ST-8"}})
	if cfCodes(err)["stampo"] != customfields.CodeLocked {
		t.Fatalf("locked field changed: %v", err)
	}
	if _, err = st.UpdateOrder(ctx, 1, o.ID, &OrderInput{Custom: map[string]interface{}{"colore": "rosso"}}); err != nil {
		t.Fatalf("unlocked field: %v", err)
	}
	// A user changes no order field the operators were not given.
	_, err = st.UpdateOrder(ctx, 1, o.ID, &OrderInput{Custom: map[string]interface{}{"colore": "blu"},
		Actor: customfields.Actor{Role: customfields.RoleUser}})
	if cfCodes(err)["colore"] != customfields.CodeReadOnly {
		t.Fatalf("a user changed an order field: %v", err)
	}

	// The ERP import: an order's columns mapped to custom fields, a column
	// named custom.<key>, a routing step's own field; an ERP order without
	// the required field is created all the same (the ERP does not know it).
	c, err := st.SaveConnector(ctx, 1, 0, &Connector{Name: "Gestionale", Kind: "csv", Enabled: true,
		Mapping: mappingOf(t, `{"orders": {"code": "Ordine", "quantity": "Qta", "custom.commessa": "Commessa", "custom.colore": "Colore", "operations": "Ciclo"},
			"operations": {"custom.attrezzo": "Attrezzo"},
			"confirmations": {"custom.commessa": "Rif. commessa"}}`)})
	must(t, err)
	csvIn := "Ordine;Qta;Commessa;Colore;custom.cavita;Ciclo\n" +
		"OP-E1;100;C-77;Blu;8;\"[{\"\"operation\"\":\"\"0010\"\",\"\"name\"\":\"\"taglio\"\",\"\"Attrezzo\"\":\"\"T-12\"\"}]\"\n" +
		"OP-E2;50;;;;\n" +
		"OP-E3;10;C-78;Verde;;\n"
	r, err := st.ImportCSV(ctx, 1, c, strings.NewReader(csvIn), "erp")
	must(t, err)
	if r.Created != 2 || r.Errors != 1 || !strings.Contains(strings.Join(r.Messages, " "), "colore") {
		t.Fatalf("import %+v", r)
	}
	e1, err := st.OrderByCode(ctx, 1, "OP-E1")
	must(t, err)
	if e1.Custom["commessa"] != "C-77" || e1.Custom["colore"] != "blu" || e1.Custom["cavita"] != 8.0 {
		t.Fatalf("imported custom %v", e1.Custom)
	}
	ops, err := st.Operations(ctx, 1, e1.ID)
	if err != nil || len(ops) != 1 || ops[0].Custom["attrezzo"] != "T-12" {
		t.Fatalf("imported operation %+v %v", ops, err)
	}
	e2, _ := st.OrderByCode(ctx, 1, "OP-E2")
	if e2 == nil || e2.Custom["cavita"] != 2.0 || e2.Custom["commessa"] != nil {
		t.Fatalf("ERP order without the required field: %+v", e2)
	}
	// Imported again, nothing changes; changed in the ERP, the values follow.
	r, _ = st.ImportCSV(ctx, 1, c, strings.NewReader(csvIn), "erp")
	if r.Created != 0 || r.Updated != 0 {
		t.Fatalf("second import %+v", r)
	}
	r, _ = st.ImportCSV(ctx, 1, c, strings.NewReader("Ordine;Qta;Commessa\nOP-E2;50;C-79\n"), "erp")
	e2, _ = st.OrderByCode(ctx, 1, "OP-E2")
	if r.Updated != 1 || e2.Custom["commessa"] != "C-79" {
		t.Fatalf("ERP update %+v %v", r, e2.Custom)
	}
	// The confirmation carries the custom field the mapping names.
	for _, a := range []string{ActionStart, ActionComplete, ActionClose} {
		_, err = st.ApplyAction(ctx, 1, e2.ID, a, "op", "")
		must(t, err)
	}
	b, _, err := st.ExportCSV(ctx, 1, c, true)
	if err != nil || !strings.Contains(string(b), "Rif. commessa") || !strings.Contains(string(b), ";C-79") {
		t.Fatalf("confirmation %q %v", b, err)
	}

	// The list: filters, sort and search on custom fields.
	codes := func(f OrderFilter) string {
		list, lerr := st.ListOrders(ctx, 1, f)
		must(t, lerr)
		var out []string
		for _, o := range list {
			out = append(out, o.Code)
		}
		return strings.Join(out, ",")
	}
	if got := codes(OrderFilter{Custom: customfields.ParseQuery(url.Values{"cf.colore": {"blu"}}, "")}); got != "OP-E1" {
		t.Errorf("filter colore=blu: %s", got)
	}
	if got := codes(OrderFilter{Query: "C-2026"}); got != "OP-C1" {
		t.Errorf("search on a custom text: %s", got)
	}
	if got := codes(OrderFilter{Custom: customfields.ParseQuery(url.Values{"sort": {"-cf.cavita"}}, "")}); !strings.HasPrefix(got, "OP-E1,") {
		t.Errorf("sort by cavita: %s", got)
	}

	// Lots: the required field asked by hand, not of a lot made on the way.
	_, err = st.SaveLot(ctx, 1, 0, &Lot{Code: "L-1"})
	if cfCodes(err)["scadenza"] != customfields.CodeRequired {
		t.Fatalf("lot without its expiry: %v", err)
	}
	l, err := st.SaveLot(ctx, 1, 0, &Lot{Code: "L-1", Custom: map[string]interface{}{"scadenza": "31/12/2026"}})
	if err != nil || l.Custom["scadenza"] != "2026-12-31" {
		t.Fatalf("lot %+v %v", l, err)
	}
	if _, err = st.AddLink(ctx, 1, &LinkInput{Kind: LinkProduced, OrderID: o.ID, LotCode: "L-WAY"}, "op"); err != nil {
		t.Fatalf("a lot made on the way: %v", err)
	}
	lots, err := st.FindLots(ctx, 1, &LotFilter{Custom: customfields.ParseQuery(url.Values{"cf.scadenza.has": {"1"}}, "")})
	if err != nil || len(lots) != 1 || lots[0].Code != "L-1" {
		t.Fatalf("lots with an expiry: %+v %v", lots, err)
	}

	// Another organization: none of the fields, none of the values.
	if _, err = st.ListOrders(ctx, 2, OrderFilter{Custom: customfields.ParseQuery(url.Values{"cf.colore": {"blu"}}, "")}); err == nil {
		t.Fatal("org 2 filtered on org 1's field")
	}
	if _, err = st.CreateOrder(ctx, 2, &OrderInput{Code: strp("R-1"), Custom: map[string]interface{}{"commessa": "x"}}, "t", "", 0, ""); cfCodes(err)["commessa"] != customfields.CodeUnknown {
		t.Fatalf("org 2 wrote org 1's field: %v", err)
	}
	var n int
	_ = conn.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM custom_field_values WHERE org_id = 2`).Scan(&n)
	if n != 0 {
		t.Fatalf("org 2 has %d values", n)
	}
}

func mappingOf(t *testing.T, s string) (m erp.Mapping) {
	t.Helper()
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}
