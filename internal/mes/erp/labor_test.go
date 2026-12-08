package erp

import (
	"bytes"
	"strings"
	"testing"
)

// Labor on the confirmations: written only when the mapping names it, as
// numbers in JSON and as columns in CSV.
func TestLaborOnConfirmations(t *testing.T) {
	c := Confirmation{Code: "OP-1", Good: 9, Scrap: 1, Labor: &Labor{Hours: 2.5, SetupHours: 0.5, Operators: 2}}
	plain := Mapping{}
	if j := c.JSON(&plain, ""); j["labor_hours"] != nil {
		t.Errorf("labor without a mapping: %v", j)
	}
	var b bytes.Buffer
	if err := WriteCSV(&b, ';', &plain, "", []Confirmation{c}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "labor") {
		t.Errorf("a CSV without labor columns changed: %s", b.String())
	}
	m := Mapping{Confirmations: map[string]string{"labor_hours": "ActivityQty", "labor_operators": "Crew"}}
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	j := c.JSON(&m, "")
	if j["ActivityQty"] != 2.5 || j["Crew"] != float64(2) || j["setup_labor_hours"] != nil {
		t.Errorf("JSON %v", j)
	}
	b.Reset()
	if err := WriteCSV(&b, ';', &m, "", []Confirmation{c}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if !strings.HasSuffix(lines[0], ";ActivityQty;Crew") || !strings.HasSuffix(lines[1], ";2.5;2") {
		t.Errorf("CSV %q", b.String())
	}
	op := OperationConfirmation{Code: "OP-1", Operation: "0010", Good: 9, Labor: &Labor{Hours: 1.25, Operators: 1}}
	om := Mapping{OperationConfirmations: map[string]string{"code": "OrderID", "operation": "OrderOperation", "labor_hours": "OpWorkQuantity1"}}
	if err := om.Validate(); err != nil {
		t.Fatal(err)
	}
	oj := op.JSON(&om, &JSONStyle{})
	if oj["OpWorkQuantity1"] != 1.25 || oj["OrderID"] != "OP-1" {
		t.Errorf("operation JSON %v", oj)
	}
	bad := Mapping{Orders: map[string]string{"labor_hours": "x"}}
	if bad.Validate() == nil {
		t.Error("labor is a confirmation's field, not an order's")
	}
}
