package mes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/ralph/industrial-edge-middleware/internal/mes/erp"
)

// OdooConfig is how an Odoo connector (kind "odoo") reaches Odoo's external
// API: JSON-RPC at {url}/jsonrpc, service common to authenticate (database,
// login and API key: the connector's secret) and service object's
// execute_kw for everything else (docs/modules/MES.md "Odoo").
//
// The orders are the manufacturing orders (mrp.production) read with
// search_read, a page at a time (offset, limit), and their work orders
// (mrp.workorder) as the routing. A confirmation is a call of
// confirm_model.confirm_method: write (the default: the order's
// qty_producing, the work order's qty_produced) on the record the order or
// operation came from, or create (a record of the model, whose id Odoo
// answers and the confirmation keeps).
type OdooConfig struct {
	URL      string `json:"url,omitempty"`
	Database string `json:"database,omitempty"`
	Login    string `json:"login,omitempty"`
	// UID is the user's id, when known; else it is asked with
	// common.authenticate at every run.
	UID int `json:"uid,omitempty"`
	// Model (mrp.production) and Domain (a JSON domain:
	// [["state","in",["confirmed","progress"]]]).
	Model  string `json:"model,omitempty"`
	Domain string `json:"domain,omitempty"`
	// Fields read; the defaults are those of the default mapping.
	Fields []string `json:"fields,omitempty"`
	// DateFields: auto (default: date_planned_start/date_planned_finished on
	// Odoo 16 and before, date_start/date_finished on 17 and after, by
	// fields_get), v16 or v17.
	DateFields string `json:"date_fields,omitempty"`
	// Workorders reads the work orders as the routing (default true: "off"
	// to skip).
	Workorders string `json:"workorders,omitempty"`
	PageSize   int    `json:"page_size,omitempty"`
	MaxPages   int    `json:"max_pages,omitempty"`
	// ConfirmModel and ConfirmMethod (write or create) of an order's
	// confirmation; OperationConfirmModel and OperationConfirmMethod of an
	// operation's (mrp.workorder, write).
	ConfirmModel           string `json:"confirm_model,omitempty"`
	ConfirmMethod          string `json:"confirm_method,omitempty"`
	OperationConfirmModel  string `json:"operation_confirm_model,omitempty"`
	OperationConfirmMethod string `json:"operation_confirm_method,omitempty"`
}

func odooModel(s string) bool {
	if s == "" || len(s) > 80 {
		return false
	}
	for _, r := range s {
		if r != '.' && r != '_' && (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// OdooDefaultMapping is the mapping an Odoo connector starts from: a
// many2one field reads as [id, name], so "product_id.1" is the product's
// name ("[CODE] Name").
func OdooDefaultMapping(start, end string) erp.Mapping {
	return erp.Mapping{
		Orders: map[string]string{erp.FieldCode: "name", erp.FieldExternalRef: "id", erp.FieldItem: "product_id.1",
			erp.FieldQuantity: "product_qty", erp.FieldUOM: "product_uom_id.1", erp.FieldPlannedStart: start, erp.FieldPlannedEnd: end,
			erp.FieldOperations: "workorders"},
		Operations:             map[string]string{erp.OpNumber: "id", erp.OpName: "name", erp.OpWorkCenter: "workcenter_id.1"},
		Confirmations:          map[string]string{erp.ConfGood: "qty_producing"},
		OperationConfirmations: map[string]string{erp.OpConfGood: "qty_produced"},
	}
}

// checkOdoo fills an Odoo connector's defaults and checks its URL.
//
//nolint:gocyclo // one default or one check per setting
func checkOdoo(c *Connector) error {
	if c.Config.Odoo == nil {
		c.Config.Odoo = &OdooConfig{}
	}
	o := c.Config.Odoo
	o.URL = strings.TrimRight(o.URL, "/")
	if o.URL == "" {
		return invalid("odoo.url: the instance's URL (https://acme.odoo.com)")
	}
	if err := checkURL(o.URL, "odoo.url"); err != nil {
		return err
	}
	if o.Database == "" || len(o.Database) > 120 || o.Login == "" || len(o.Login) > 200 {
		return invalid("odoo: database and login (the secret is the user's API key)")
	}
	if o.UID < 0 {
		return invalid("odoo.uid: the user's id, or 0 to ask Odoo")
	}
	if o.Model == "" {
		o.Model = "mrp.production"
	}
	if o.Domain == "" {
		o.Domain = `[["state","in",["confirmed","progress","to_close"]]]`
	}
	var dom []interface{}
	if len(o.Domain) > 4000 || json.Unmarshal([]byte(o.Domain), &dom) != nil {
		return invalid("odoo.domain: a JSON list, [[\"state\",\"=\",\"confirmed\"]]")
	}
	switch o.DateFields {
	case "":
		o.DateFields = "auto"
	case "auto", "v16", "v17":
	default:
		return invalid("odoo.date_fields: auto, v16 or v17")
	}
	if o.Workorders != "" && o.Workorders != "on" && o.Workorders != "off" {
		return invalid("odoo.workorders: on or off")
	}
	if o.PageSize <= 0 || o.PageSize > 1000 {
		o.PageSize = 200
	}
	if o.MaxPages <= 0 || o.MaxPages > 1000 {
		o.MaxPages = 50
	}
	if o.ConfirmModel == "" {
		o.ConfirmModel = "mrp.production"
	}
	if o.ConfirmMethod == "" {
		o.ConfirmMethod = "write"
	}
	if o.OperationConfirmModel == "" {
		o.OperationConfirmModel = "mrp.workorder"
	}
	if o.OperationConfirmMethod == "" {
		o.OperationConfirmMethod = "write"
	}
	for _, m := range []string{o.Model, o.ConfirmModel, o.OperationConfirmModel} {
		if !odooModel(m) {
			return invalid("odoo: a model is a name such as mrp.production")
		}
	}
	for _, m := range []string{o.ConfirmMethod, o.OperationConfirmMethod} {
		if m != "write" && m != "create" {
			return invalid("odoo.confirm_method: write or create")
		}
	}
	if len(o.Fields) > 60 {
		return invalid("odoo.fields: at most 60")
	}
	for _, f := range o.Fields {
		if !odooModel(f) || strings.Contains(f, ".") {
			return invalid("odoo.fields: field names")
		}
	}
	if c.Config.TimeZone == "" {
		c.Config.TimeZone = "UTC" // Odoo's datetimes are UTC
	}
	start, end := "date_start", "date_finished"
	if o.DateFields == "v16" {
		start, end = "date_planned_start", "date_planned_finished"
	}
	def := OdooDefaultMapping(start, end)
	mergeMapping(&c.Mapping.Orders, def.Orders)
	mergeMapping(&c.Mapping.Operations, def.Operations)
	mergeMapping(&c.Mapping.Confirmations, def.Confirmations)
	mergeMapping(&c.Mapping.OperationConfirmations, def.OperationConfirmations)
	return nil
}

// odooSession is one run's conversation with Odoo.
type odooSession struct {
	o      *OdooConfig
	key    string
	uid    int
	nextID atomic.Int64
}

// errOdooRefused is an error Odoo answered (access, validation): the call
// did nothing, it can be sent again.
var errOdooRefused = errors.New("refused by Odoo")

// call makes one JSON-RPC call; tracked makes a write's outcome unknown
// when the answer is lost.
func (od *odooSession) call(ctx context.Context, service, method string, args []interface{}, tracked bool) (json.RawMessage, error) {
	body, _ := json.Marshal(map[string]interface{}{"jsonrpc": "2.0", "method": "call", "id": od.nextID.Add(1),
		"params": map[string]interface{}{"service": service, "method": method, "args": args}})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, od.o.URL+"/jsonrpc", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	var resp *http.Response
	if tracked {
		resp, err = doTracked(erpHTTP, req)
	} else {
		resp, err = erpHTTP.Do(req)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if err != nil {
		if tracked {
			return nil, fmt.Errorf("%w (%v)", errOutcomeUnknown, err)
		}
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("odoo answered %d", resp.StatusCode)
	}
	var out struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
			Data    struct {
				Name    string `json:"name"`
				Message string `json:"message"`
			} `json:"data"`
		} `json:"error"`
	}
	if err := json.Unmarshal(answer, &out); err != nil {
		if tracked {
			return nil, fmt.Errorf("%w (not JSON-RPC)", errOutcomeUnknown)
		}
		return nil, errors.New("odoo: not a JSON-RPC answer")
	}
	if out.Error != nil {
		m := out.Error.Data.Message
		if m == "" {
			m = out.Error.Message
		}
		if len(m) > 200 {
			m = m[:200]
		}
		return nil, fmt.Errorf("%w: %s %s", errOdooRefused, out.Error.Data.Name, m)
	}
	return out.Result, nil
}

func (od *odooSession) login(ctx context.Context) error {
	if od.o.UID > 0 {
		od.uid = od.o.UID
		return nil
	}
	res, err := od.call(ctx, "common", "authenticate", []interface{}{od.o.Database, od.o.Login, od.key, map[string]interface{}{}}, false)
	if err != nil {
		return fmt.Errorf("authenticate: %w", err)
	}
	if json.Unmarshal(res, &od.uid) != nil || od.uid <= 0 {
		return errors.New("authenticate: Odoo refused the login and API key")
	}
	return nil
}

func (od *odooSession) execute(ctx context.Context, model, method string, args []interface{}, kwargs map[string]interface{}, tracked bool) (json.RawMessage, error) {
	if kwargs == nil {
		kwargs = map[string]interface{}{}
	}
	return od.call(ctx, "object", "execute_kw", []interface{}{od.o.Database, od.uid, od.key, model, method, args, kwargs}, tracked)
}

// dateFields says which order date fields this Odoo has.
func (od *odooSession) dateFields(ctx context.Context) (string, string) {
	switch od.o.DateFields {
	case "v16":
		return "date_planned_start", "date_planned_finished"
	case "v17":
		return "date_start", "date_finished"
	}
	res, err := od.execute(ctx, od.o.Model, "fields_get", []interface{}{}, map[string]interface{}{"attributes": []string{"type"}}, false)
	var fields map[string]interface{}
	if err == nil && json.Unmarshal(res, &fields) == nil {
		if _, ok := fields["date_planned_start"]; ok {
			return "date_planned_start", "date_planned_finished"
		}
	}
	return "date_start", "date_finished"
}

// clean turns Odoo's false (an empty field) into null.
func clean(rec map[string]interface{}) {
	for k, v := range rec {
		if b, ok := v.(bool); ok && !b {
			rec[k] = nil
		}
	}
}

// orders reads the manufacturing orders, a page at a time, each with its
// work orders.
//
//nolint:gocyclo // fields, pages, work orders
func (od *odooSession) orders(ctx context.Context, c *Connector) ([]erp.Record, error) {
	m := c.Mapping
	start, end := od.dateFields(ctx)
	// The version's date fields replace the other version's in the mapping
	// (a mapping given by hand is kept).
	for _, f := range []struct{ field, want, other string }{{erp.FieldPlannedStart, start, "date_planned_start"},
		{erp.FieldPlannedEnd, end, "date_planned_finished"}} {
		cur := m.Orders[f.field]
		if cur == "date_start" || cur == "date_planned_start" || cur == "date_finished" || cur == "date_planned_finished" {
			mo := map[string]string{}
			for k, v := range m.Orders {
				mo[k] = v
			}
			mo[f.field] = f.want
			m.Orders = mo
		}
	}
	fields := od.o.Fields
	if len(fields) == 0 {
		seen := map[string]bool{"id": true}
		fields = []string{"id"}
		for k, v := range m.Orders {
			if k == erp.FieldOperations {
				continue
			}
			name, _, _ := strings.Cut(v, ".")
			if odooModel(name) && !seen[name] {
				seen[name] = true
				fields = append(fields, name)
			}
		}
	}
	var domain []interface{}
	_ = json.Unmarshal([]byte(od.o.Domain), &domain)
	var out []erp.Record
	for page := 0; page < od.o.MaxPages; page++ {
		res, err := od.execute(ctx, od.o.Model, "search_read", []interface{}{domain}, map[string]interface{}{"fields": fields,
			"offset": page * od.o.PageSize, "limit": od.o.PageSize, "order": "id"}, false)
		if err != nil {
			return out, fmt.Errorf("orders: %w", err)
		}
		dec := json.NewDecoder(bytes.NewReader(res))
		dec.UseNumber()
		var list []interface{}
		if err = dec.Decode(&list); err != nil {
			return out, fmt.Errorf("orders: %w", err)
		}
		if od.o.Workorders != "off" && len(list) > 0 {
			if err = od.attachWorkorders(ctx, list); err != nil {
				return out, err
			}
		}
		for _, it := range list {
			if rec, ok := it.(map[string]interface{}); ok {
				clean(rec)
			}
		}
		recs, err := erp.ParseItems(list, &m)
		if err != nil {
			return out, fmt.Errorf("orders: %w", err)
		}
		out = append(out, recs...)
		if len(out) > erp.MaxRecords {
			return out, fmt.Errorf("orders: more than %d", erp.MaxRecords)
		}
		if len(list) < od.o.PageSize {
			break
		}
	}
	return out, nil
}

// attachWorkorders reads the page's work orders and puts each order's under
// "workorders", by id.
func (od *odooSession) attachWorkorders(ctx context.Context, list []interface{}) error {
	ids := make([]interface{}, 0, len(list))
	byID := map[string]map[string]interface{}{}
	for _, it := range list {
		if rec, ok := it.(map[string]interface{}); ok {
			id := erp.Scalar(rec["id"])
			ids = append(ids, rec["id"])
			byID[id] = rec
		}
	}
	res, err := od.execute(ctx, "mrp.workorder", "search_read", []interface{}{[]interface{}{[]interface{}{"production_id", "in", ids}}},
		map[string]interface{}{"fields": []string{"id", "name", "workcenter_id", "production_id"}, "order": "id"}, false)
	if err != nil {
		return fmt.Errorf("work orders: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(res))
	dec.UseNumber()
	var wos []map[string]interface{}
	if err := dec.Decode(&wos); err != nil {
		return fmt.Errorf("work orders: %w", err)
	}
	for _, wo := range wos {
		clean(wo)
		prod, ok := erp.Lookup(wo, "production_id.0")
		if !ok {
			continue
		}
		if rec := byID[erp.Scalar(prod)]; rec != nil {
			ops, _ := rec["workorders"].([]interface{})
			rec["workorders"] = append(ops, interface{}(wo))
		}
	}
	return nil
}

// confirm calls the confirmation's method: write on the record (its Odoo
// id) or create; it answers the id kept with the confirmation.
func (od *odooSession) confirm(ctx context.Context, model, method, recordID string, values map[string]interface{}) (string, error) {
	if method == "create" {
		res, err := od.execute(ctx, model, "create", []interface{}{values}, nil, true)
		if err != nil {
			return "", err
		}
		var id interface{}
		_ = json.Unmarshal(res, &id)
		if list, ok := id.([]interface{}); ok && len(list) > 0 { // create of a list (Odoo 17+)
			id = list[0]
		}
		return model + "/" + erp.Scalar(id), nil
	}
	n, err := strconv.Atoi(recordID)
	if err != nil || n <= 0 {
		return "", fmt.Errorf("%w: no Odoo id to write on (%q)", errOdooRefused, recordID)
	}
	res, err := od.execute(ctx, model, "write", []interface{}{[]int{n}, values}, nil, true)
	if err != nil {
		return "", err
	}
	var ok bool
	if json.Unmarshal(res, &ok) != nil || !ok {
		return "", fmt.Errorf("%w: write answered %s", errOdooRefused, string(res))
	}
	return model + "/" + recordID, nil
}

// runOdoo imports the manufacturing orders and sends the confirmations,
// each claimed before it is sent and kept with the record's id (at most
// once, as every connector).
func (s *Store) runOdoo(ctx context.Context, org int, c *Connector, by string) ([]*RunResult, error) {
	var out []*RunResult
	key, _, err := c.secrets()
	od := &odooSession{o: c.Config.Odoo, key: key}
	if err == nil && od.o == nil {
		err = errors.New("not an Odoo connector")
	}
	if err == nil {
		err = od.login(ctx)
	}
	if err != nil {
		res := &RunResult{Direction: "import"}
		s.logRun(ctx, c, res, err)
		return []*RunResult{res}, err
	}
	res := &RunResult{Direction: "import"}
	recs, err := od.orders(ctx, c)
	if err == nil {
		res = s.ImportRecords(ctx, org, c, recs, by)
	}
	s.logRun(ctx, c, res, err)
	out = append(out, res)
	if err != nil {
		return out, err
	}
	exp, err := s.pushOdoo(ctx, org, c, od)
	s.logRun(ctx, c, exp, err)
	return append(out, exp), err
}

func (s *Store) pushOdoo(ctx context.Context, org int, c *Connector, od *odooSession) (*RunResult, error) {
	res := &RunResult{Direction: "export"}
	send := func(byOperation bool, id int64, label, model, method, recordID string, doc map[string]interface{}) error {
		addExtra(doc, c.Config.ConfirmationExtra)
		if !s.claimConfirmation(ctx, org, c, byOperation, id, doc) {
			return nil
		}
		extID, err := od.confirm(ctx, model, method, recordID, doc)
		s.settleConfirmation(ctx, c, byOperation, id, extID, err)
		if err != nil {
			res.Errors++
			res.note("%s: %v", label, err)
			if errors.Is(err, errOdooRefused) {
				return nil
			}
			return err
		}
		res.Created++
		res.Orders = append(res.Orders, label)
		return nil
	}
	ops, err := s.PendingOperationConfirmations(ctx, org, c)
	if err != nil {
		return res, err
	}
	st := &erp.JSONStyle{Layout: "2006-01-02 15:04:05"}
	for i := range ops {
		conf := operationConfirmationOf(&ops[i].Order, &ops[i].Operation)
		conf.Labor = s.laborOf(ctx, org, ops[i].Order.ID, ops[i].Operation.ID)
		if err = send(true, ops[i].Operation.ID, ops[i].Order.Code+"/"+conf.Operation, od.o.OperationConfirmModel,
			od.o.OperationConfirmMethod, conf.Operation, conf.JSON(&c.Mapping, st)); err != nil {
			return res, err
		}
	}
	orders, err := s.PendingConfirmations(ctx, org, c)
	if err != nil {
		return res, err
	}
	for i := range orders {
		conf := confirmationOf(&orders[i])
		conf.Labor = s.laborOf(ctx, org, orders[i].ID, 0)
		if err = send(false, orders[i].ID, orders[i].Code, od.o.ConfirmModel, od.o.ConfirmMethod, orders[i].ExternalRef,
			conf.JSONMapped(&c.Mapping, "2006-01-02 15:04:05")); err != nil {
			return res, err
		}
	}
	return res, nil
}
