package erp

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// A routing comes with the order: FieldOperations maps to where an order's
// operations are (a JSON array: "to_ProductionOrderOperation.results" in an
// OData v2 order with $expand, a column holding a JSON array in a CSV), and
// Mapping.Operations names each operation's fields.
const FieldOperations = "operations"

// Operation fields an ERP's routing can fill.
const (
	OpNumber     = "operation" // the ERP's operation number ("0010"): sequence and reference
	OpName       = "name"
	OpWorkCenter = "work_center"
	OpMachine    = "machine"
	OpSetup      = "setup_s"
	OpRun        = "run_s"
	OpQuantity   = "quantity"
)

// OperationFields are the operation fields.
var OperationFields = []string{OpNumber, OpName, OpWorkCenter, OpMachine, OpSetup, OpRun, OpQuantity}

// Operation confirmation fields: one confirmation per operation completed.
const (
	OpConfCode        = "code"
	OpConfExternalRef = "external_ref"
	OpConfOperation   = "operation"
	OpConfName        = "operation_name"
	OpConfWorkCenter  = "work_center"
	OpConfMachine     = "machine"
	OpConfGood        = "good"
	OpConfScrap       = "scrap"
	OpConfUOM         = "uom"
	OpConfStartedAt   = "started_at"
	OpConfCompletedAt = "completed_at"
	OpConfFinal       = "final"
)

// OperationConfirmationFields are the operation confirmation fields, in CSV
// column order.
var OperationConfirmationFields = []string{OpConfCode, OpConfExternalRef, OpConfOperation, OpConfName, OpConfWorkCenter, OpConfMachine,
	OpConfGood, OpConfScrap, OpConfUOM, OpConfStartedAt, OpConfCompletedAt, OpConfFinal}

func (m *Mapping) operation(field string) string {
	if v, ok := m.Operations[field]; ok && v != "" {
		return v
	}
	return field
}

func (m *Mapping) operationConfirmation(field string) string {
	if v, ok := m.OperationConfirmations[field]; ok && v != "" {
		return v
	}
	return field
}

// readOperations reads the operations of one ERP record (a JSON array of
// objects, by the mapping) into the record's normalized form: a JSON array
// of objects by OpenEdge field. Empty when there are none.
func readOperations(v interface{}, m *Mapping) (string, error) {
	list, ok := v.([]interface{})
	if !ok {
		if v == nil {
			return "", nil
		}
		return "", fmt.Errorf("operations: not a list")
	}
	if len(list) > 50 {
		return "", fmt.Errorf("operations: at most 50")
	}
	out := make([]map[string]string, 0, len(list))
	fields := append(append([]string{}, OperationFields...), customKeys(m.Operations)...)
	for _, it := range list {
		op := map[string]string{}
		for _, f := range fields {
			if x, ok := lookup(it, m.operation(f)); ok {
				if s := strings.TrimSpace(scalar(x)); s != "" {
					op[f] = s
				}
			}
		}
		if len(op) > 0 {
			out = append(out, op)
		}
	}
	if len(out) == 0 {
		return "", nil
	}
	b, _ := json.Marshal(out)
	return string(b), nil
}

// OrderOperation is one operation of an imported order's routing.
type OrderOperation struct {
	Number     string
	Name       string
	WorkCenter string
	Machine    string
	SetupS     *float64
	RunS       *float64
	Quantity   *float64
	// Custom are the operation's custom fields the mapping names, as text.
	Custom map[string]string
}

// Step is the operation's sequence number: the ERP's number when it is one
// ("0010" is 10), else 0 (numbered after the one before).
func (o *OrderOperation) Step() int {
	n, err := strconv.Atoi(strings.TrimLeft(o.Number, "0"))
	if err != nil || n < 0 || n > 1_000_000 {
		return 0
	}
	return n
}

// operations reads a record's normalized operations.
func (r Record) operations(code string) ([]OrderOperation, error) {
	raw := r[FieldOperations]
	if raw == "" {
		return nil, nil
	}
	var list []map[string]string
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil, fmt.Errorf("order %s: operations: %v", code, err)
	}
	out := make([]OrderOperation, 0, len(list))
	for _, op := range list {
		o := OrderOperation{Number: op[OpNumber], Name: op[OpName], WorkCenter: op[OpWorkCenter], Machine: op[OpMachine], Custom: CustomOf(op)}
		for _, f := range []struct {
			k   string
			dst **float64
		}{{OpSetup, &o.SetupS}, {OpRun, &o.RunS}, {OpQuantity, &o.Quantity}} {
			if v := op[f.k]; v != "" {
				n, err := ParseNumber(v)
				if err != nil || n < 0 {
					return nil, fmt.Errorf("order %s: operation %s: %s %q", code, o.Number, f.k, v)
				}
				*f.dst = &n
			}
		}
		out = append(out, o)
	}
	return out, nil
}

// OperationConfirmation is one operation completed, reported to the ERP.
type OperationConfirmation struct {
	Code          string
	ExternalRef   string
	Operation     string
	OperationName string
	WorkCenter    string
	Machine       string
	Good          float64
	Scrap         float64
	UOM           string
	StartedAt     *time.Time
	CompletedAt   *time.Time
	Final         bool
	Kind          string // partial, final, correction
	// Custom are the operation's custom fields, by key, as text: those the
	// mapping names (custom.<key>) are written.
	Custom map[string]string
	// Labor is the labor clocked on the operation (module labor): written
	// when the mapping names its fields.
	Labor *Labor
}

// JSONStyle is how a confirmation's values are written.
type JSONStyle struct {
	// Layout of the dates (RFC 3339 by default); ODataV2Dates writes
	// /Date(ms)/ instead.
	Layout       string
	ODataV2Dates bool
	// DecimalsAsStrings writes quantities as strings (OData v2's
	// Edm.Decimal).
	DecimalsAsStrings bool
	// FinalTrue and FinalFalse are what final is written as (true and
	// false by default).
	FinalTrue, FinalFalse string
}

func (st *JSONStyle) date(p *time.Time) interface{} {
	if p == nil {
		return nil
	}
	if st.ODataV2Dates {
		return fmt.Sprintf("/Date(%d)/", p.UnixMilli())
	}
	if st.Layout != "" {
		return p.Format(st.Layout)
	}
	return p.UTC().Format(time.RFC3339)
}

func (st *JSONStyle) number(f float64) interface{} {
	if st.DecimalsAsStrings {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return f
}

func (st *JSONStyle) final(b bool) interface{} {
	if b && st.FinalTrue != "" {
		return st.FinalTrue
	}
	if !b && st.FinalFalse != "" {
		return st.FinalFalse
	}
	if !b && st.FinalTrue != "" {
		return ""
	}
	return b
}

// values are the confirmation's fields as written.
func (c *OperationConfirmation) values(st *JSONStyle) map[string]interface{} {
	out := map[string]interface{}{OpConfCode: c.Code, OpConfExternalRef: c.ExternalRef, OpConfOperation: c.Operation,
		OpConfName: c.OperationName, OpConfWorkCenter: c.WorkCenter, OpConfMachine: c.Machine, OpConfGood: st.number(c.Good),
		OpConfScrap: st.number(c.Scrap), OpConfUOM: c.UOM, OpConfStartedAt: st.date(c.StartedAt), OpConfCompletedAt: st.date(c.CompletedAt),
		OpConfFinal: st.final(c.Final), ConfKind: c.Kind}
	for k, v := range c.Custom {
		out[CustomPrefix+k] = v
	}
	for k, v := range c.Labor.numbers() {
		out[k] = st.number(v)
	}
	return out
}

// JSON is the confirmation as a JSON object: the fields the mapping names
// (all of them when it names none), keys by the mapping (a dotted name
// nests). Empty texts and absent dates are left out.
func (c *OperationConfirmation) JSON(m *Mapping, st *JSONStyle) map[string]interface{} {
	out := map[string]interface{}{}
	v := c.values(st)
	fields := OperationConfirmationFields
	if len(m.OperationConfirmations) > 0 {
		fields = nil
		for _, f := range OperationConfirmationFields {
			if _, ok := m.OperationConfirmations[f]; ok {
				fields = append(fields, f)
			}
		}
		fields = append(append(fields, extraKeys(m.OperationConfirmations)...), customKeys(m.OperationConfirmations)...)
	}
	for _, f := range fields {
		val := v[f]
		if val == nil || (val == "" && f != OpConfFinal) {
			continue
		}
		setPath(out, m.operationConfirmation(f), val)
	}
	return out
}

// WriteOperationsCSV writes operation confirmations with a header row.
func WriteOperationsCSV(w io.Writer, delim rune, m *Mapping, layout string, list []OperationConfirmation) error {
	rows := make([][]string, 0, len(list)+1)
	fields := append(append(append([]string{}, OperationConfirmationFields...), extraKeys(m.OperationConfirmations)...),
		customKeys(m.OperationConfirmations)...)
	head := make([]string, len(fields))
	for i, f := range fields {
		head[i] = m.operationConfirmation(f)
	}
	rows = append(rows, head)
	st := &JSONStyle{Layout: layout}
	for i := range list {
		v := list[i].values(st)
		row := make([]string, len(fields))
		for j, f := range fields {
			if v[f] != nil {
				row[j] = SafeCell(scalar(v[f]))
			}
		}
		rows = append(rows, row)
	}
	return writeRows(w, delim, rows)
}

// IDFromAnswer reads the id an ERP gave a confirmation from its JSON
// answer: the value at path, or several joined by "/" (paths separated by
// commas: "d.ConfirmationGroup,d.ConfirmationCount"). "" when absent.
func IDFromAnswer(body []byte, paths string) string {
	if strings.TrimSpace(paths) == "" || len(body) == 0 {
		return ""
	}
	var v interface{}
	if err := json.Unmarshal(body, &v); err != nil {
		return ""
	}
	var parts []string
	for _, p := range strings.Split(paths, ",") {
		if x, ok := lookup(v, strings.TrimSpace(p)); ok {
			if s := strings.TrimSpace(scalar(x)); s != "" {
				parts = append(parts, s)
			}
		}
	}
	id := strings.Join(parts, "/")
	if len(id) > 200 {
		id = id[:200]
	}
	return id
}
