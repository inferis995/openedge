package erp

import "strconv"

// Labor fields a confirmation can carry (module labor, docs/modules/LABOR.md):
// the hours operators clocked on the order or the operation, of which
// setup, and how many operators. They are written only when the mapping
// names them, so a connector that does not want them sends what it always
// sent.
const (
	ConfLaborHours      = "labor_hours"
	ConfSetupLaborHours = "setup_labor_hours"
	ConfLaborOperators  = "labor_operators"
)

// LaborFields are the labor fields, in column order.
var LaborFields = []string{ConfLaborHours, ConfSetupLaborHours, ConfLaborOperators}

// Labor is the labor credited to an order or an operation.
type Labor struct {
	Hours      float64 `json:"hours"`
	SetupHours float64 `json:"setup_hours"`
	Operators  int     `json:"operators"`
}

// IsLaborField reports a labor field.
func IsLaborField(k string) bool {
	for _, f := range LaborFields {
		if f == k {
			return true
		}
	}
	return false
}

// extraKeys are the fields written only when the mapping names them: the
// message's kind and the labor.
func extraKeys(sec map[string]string) []string {
	if _, ok := sec[ConfKind]; ok {
		return append([]string{ConfKind}, laborKeys(sec)...)
	}
	return laborKeys(sec)
}

// laborKeys are the labor fields a mapping section names, in order.
func laborKeys(sec map[string]string) []string {
	var out []string
	for _, f := range LaborFields {
		if _, ok := sec[f]; ok {
			out = append(out, f)
		}
	}
	return out
}

// numbers are the labor values (zero without labor).
func (l *Labor) numbers() map[string]float64 {
	if l == nil {
		return map[string]float64{ConfLaborHours: 0, ConfSetupLaborHours: 0, ConfLaborOperators: 0}
	}
	return map[string]float64{ConfLaborHours: l.Hours, ConfSetupLaborHours: l.SetupHours, ConfLaborOperators: float64(l.Operators)}
}

func (l *Labor) texts() map[string]string {
	out := map[string]string{}
	for k, v := range l.numbers() {
		out[k] = strconv.FormatFloat(v, 'f', -1, 64)
	}
	return out
}
