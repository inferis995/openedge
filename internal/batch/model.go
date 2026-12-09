package batch

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Procedure is a master recipe's content (ISA-88): its formula, its
// materials and its procedure — unit procedures, each on a class of units,
// made of operations made of phases. A batch executes a copy of it (the
// control recipe) with its own formula values and its units chosen.
//
// Order: at each level an element runs after the one before it, unless it
// is marked parallel — then it runs alongside it (the same stage), as the
// steps of a routing (docs/modules/MES.md). A phase may instead name the phases it
// follows (after), which draws any graph without cycles.
type Procedure struct {
	Formula        []FormulaParam  `json:"formula"`
	Materials      []Material      `json:"materials"`
	UnitProcedures []UnitProcedure `json:"unit_procedures"`
}

// FormulaParam is a parameter of the formula: a setpoint, a time, a
// quantity, with its limits. A batch may give it another value within them.
type FormulaParam struct {
	Key     string   `json:"key"`
	Name    string   `json:"name"`
	Unit    string   `json:"unit,omitempty"`
	Type    string   `json:"type"` // number (default), text, bool
	Default string   `json:"default"`
	Min     *float64 `json:"min,omitempty"`
	Max     *float64 `json:"max,omitempty"`
	// Fixed: a batch cannot change it.
	Fixed bool `json:"fixed,omitempty"`
}

// Material is a material the recipe takes in or gives out, an article of
// the item master, for the recipe's batch size.
type Material struct {
	Key       string  `json:"key"`
	Name      string  `json:"name"`
	Article   string  `json:"article"`
	Direction string  `json:"direction"` // input, output
	Quantity  float64 `json:"quantity"`
	UOM       string  `json:"uom"`
	// Phase is the phase it is consumed or produced in (its key).
	Phase string `json:"phase,omitempty"`
	// TolerancePct is how far the quantity recorded may go beyond the
	// planned one (scaled to the batch) before it is a deviation; 0: none.
	TolerancePct float64 `json:"tolerance_pct,omitempty"`
	// LotKind is the kind of the lots an output makes: finished (default)
	// or intermediate.
	LotKind string `json:"lot_kind,omitempty"`
}

// UnitProcedure runs on one unit of an equipment class.
type UnitProcedure struct {
	Key              string      `json:"key"`
	Name             string      `json:"name"`
	EquipmentClassID int         `json:"equipment_class_id"`
	Parallel         bool        `json:"parallel,omitempty"`
	Operations       []Operation `json:"operations"`
}

// Operation groups the phases of a unit procedure.
type Operation struct {
	Key      string  `json:"key"`
	Name     string  `json:"name"`
	Parallel bool    `json:"parallel,omitempty"`
	Phases   []Phase `json:"phases"`
}

// Phase is the smallest element of the procedure: it downloads its
// parameters to the unit when it starts and completes on a tag condition,
// an operator's confirmation, a timer or once downloaded.
type Phase struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Parallel bool   `json:"parallel,omitempty"`
	// After, when given, are the phases this one follows (their keys),
	// instead of the order of the procedure.
	After []string `json:"after,omitempty"`
	// Instructions are shown to the operator while the phase runs.
	Instructions string `json:"instructions,omitempty"`
	// Parameters are written to the unit when the phase starts.
	Parameters []Write `json:"parameters,omitempty"`
	// Condition is the transition into the phase: it starts only once it
	// holds (and its predecessors are complete).
	Condition *Condition `json:"condition,omitempty"`
	Complete  Completion `json:"complete"`
	// Record are the values the operator enters when confirming.
	Record []RecordField `json:"record,omitempty"`
	// TimeoutS: a phase running longer is a deviation (it keeps running).
	TimeoutS float64 `json:"timeout_s,omitempty"`
	// Written to the unit when the batch is held, restarted, stopped or
	// aborted while the phase runs.
	OnHold    []Write `json:"on_hold,omitempty"`
	OnRestart []Write `json:"on_restart,omitempty"`
	OnStop    []Write `json:"on_stop,omitempty"`
	OnAbort   []Write `json:"on_abort,omitempty"`
}

// Write is a value written to a tag of the unit: the tag by its key in the
// equipment class (tag), or a tag itself (tag_id); the value a literal or
// "=key", a formula parameter.
type Write struct {
	Tag   string `json:"tag,omitempty"`
	TagID int    `json:"tag_id,omitempty"`
	Value string `json:"value"`
}

// Condition compares a tag's current value with a value (a literal or
// "=key", a formula parameter).
type Condition struct {
	Tag   string `json:"tag,omitempty"`
	TagID int    `json:"tag_id,omitempty"`
	Op    string `json:"op"`
	Value string `json:"value"`
}

// Completion modes.
const (
	CompleteDownload = "download"
	CompleteTag      = "tag"
	CompleteConfirm  = "confirm"
	CompleteTimer    = "timer"
)

// Completion is when a phase is complete.
type Completion struct {
	Mode string `json:"mode"`
	// Condition (mode tag).
	Condition *Condition `json:"condition,omitempty"`
	// Seconds (mode timer): how long the phase runs once downloaded; "=key"
	// is accepted through SecondsParam.
	Seconds      float64 `json:"seconds,omitempty"`
	SecondsParam string  `json:"seconds_param,omitempty"`
	// Prompt (mode confirm) is what the operator confirms.
	Prompt string `json:"prompt,omitempty"`
}

// RecordField is a value the operator records when confirming a phase. A
// value outside its limits is a deviation.
type RecordField struct {
	Key      string   `json:"key"`
	Name     string   `json:"name"`
	Unit     string   `json:"unit,omitempty"`
	Min      *float64 `json:"min,omitempty"`
	Max      *float64 `json:"max,omitempty"`
	Required bool     `json:"required,omitempty"`
}

// Limits.
const (
	MaxPhases     = 500
	MaxFormula    = 200
	MaxMaterials  = 200
	maxWrites     = 50
	maxText       = 2000
	maxTimerS     = 7 * 24 * 3600
	maxNameLength = 120
)

var keyRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

// ValidationError lists every problem of a procedure.
type ValidationError struct {
	Problems []string
}

func (e *ValidationError) Error() string {
	if len(e.Problems) == 1 {
		return e.Problems[0]
	}
	return fmt.Sprintf("%s (and %d more)", e.Problems[0], len(e.Problems)-1)
}

// ClassInfo is what validation needs of an equipment class: whether it
// exists and the tag keys its units map.
type ClassInfo struct {
	Name    string
	TagKeys []string
}

// Validate checks a procedure. classes are the organization's equipment
// classes by id; nil skips the checks that need them.
func (p *Procedure) Validate(classes map[int]ClassInfo) error {
	v := &validator{}
	params := v.formula(p.Formula)
	phases := map[string]bool{}
	count := 0
	upKeys := map[string]bool{}
	if len(p.UnitProcedures) == 0 {
		v.add("the procedure needs at least one unit procedure")
	}
	for i := range p.UnitProcedures {
		up := &p.UnitProcedures[i]
		where := fmt.Sprintf("unit procedure %d", i+1)
		v.key(up.Key, where, upKeys)
		v.name(up.Name, where)
		var tagKeys map[string]bool
		if up.EquipmentClassID <= 0 {
			v.add(where + ": an equipment class is required")
		} else if classes != nil {
			ci, ok := classes[up.EquipmentClassID]
			if !ok {
				v.add(fmt.Sprintf("%s: equipment class %d is not one of this organization", where, up.EquipmentClassID))
			} else {
				tagKeys = map[string]bool{}
				for _, k := range ci.TagKeys {
					tagKeys[k] = true
				}
			}
		}
		if len(up.Operations) == 0 {
			v.add(where + ": at least one operation")
		}
		opKeys := map[string]bool{}
		for j := range up.Operations {
			op := &up.Operations[j]
			ow := fmt.Sprintf("%s, operation %d", where, j+1)
			v.key(op.Key, ow, opKeys)
			v.name(op.Name, ow)
			if len(op.Phases) == 0 {
				v.add(ow + ": at least one phase")
			}
			for k := range op.Phases {
				count++
				v.phase(&op.Phases[k], fmt.Sprintf("%s, phase %d", ow, k+1), phases, params, tagKeys)
			}
		}
	}
	if count > MaxPhases {
		v.add(fmt.Sprintf("at most %d phases", MaxPhases))
	}
	// After names phases that exist, and draws no cycle.
	if _, err := p.Flatten(); err != nil {
		v.add(err.Error())
	}
	v.materials(p.Materials, phases)
	if len(v.problems) > 0 {
		return &ValidationError{Problems: v.problems}
	}
	return nil
}

type validator struct{ problems []string }

func (v *validator) add(s string) {
	if len(v.problems) < 100 {
		v.problems = append(v.problems, s)
	}
}

func (v *validator) key(k, where string, seen map[string]bool) {
	switch {
	case !keyRe.MatchString(k):
		v.add(fmt.Sprintf("%s: key %q is lowercase letters, digits and _, starting with a letter (at most 40)", where, k))
	case seen[k]:
		v.add(fmt.Sprintf("%s: key %q is used twice", where, k))
	}
	seen[k] = true
}

func (v *validator) name(n, where string) {
	if strings.TrimSpace(n) == "" || len(n) > maxNameLength {
		v.add(fmt.Sprintf("%s: a name of 1 to %d characters", where, maxNameLength))
	}
}

func (v *validator) formula(list []FormulaParam) map[string]*FormulaParam {
	out := map[string]*FormulaParam{}
	seen := map[string]bool{}
	if len(list) > MaxFormula {
		v.add(fmt.Sprintf("at most %d formula parameters", MaxFormula))
	}
	for i := range list {
		f := &list[i]
		where := fmt.Sprintf("formula parameter %d", i+1)
		v.key(f.Key, where, seen)
		v.name(f.Name, where)
		out[f.Key] = f
		if err := f.check(f.Default); err != nil {
			v.add(fmt.Sprintf("%s (%s): default: %v", where, f.Key, err))
		}
		if f.Min != nil && f.Max != nil && *f.Min > *f.Max {
			v.add(fmt.Sprintf("%s (%s): min above max", where, f.Key))
		}
	}
	return out
}

// check says whether a value fits the parameter: its type and its limits.
func (f *FormulaParam) check(value string) error {
	switch f.Type {
	case "", "number":
		x, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil || math.IsNaN(x) || math.IsInf(x, 0) {
			return fmt.Errorf("%q is not a number", value)
		}
		if f.Min != nil && x < *f.Min {
			return fmt.Errorf("%s is below the minimum %s", fmtNum(x), fmtNum(*f.Min))
		}
		if f.Max != nil && x > *f.Max {
			return fmt.Errorf("%s is above the maximum %s", fmtNum(x), fmtNum(*f.Max))
		}
	case "bool":
		if _, err := strconv.ParseBool(strings.TrimSpace(value)); err != nil {
			return fmt.Errorf("%q is not true or false", value)
		}
	case "text":
		if len(value) > 500 {
			return errors.New("at most 500 characters")
		}
	default:
		return fmt.Errorf("type %q: number, text or bool", f.Type)
	}
	return nil
}

func fmtNum(x float64) string { return strconv.FormatFloat(x, 'f', -1, 64) }

func (v *validator) phase(ph *Phase, where string, seen map[string]bool, params map[string]*FormulaParam, tagKeys map[string]bool) { //nolint:gocyclo // one rule per part of a phase
	v.key(ph.Key, where, seen)
	v.name(ph.Name, where)
	if len(ph.Instructions) > maxText {
		v.add(fmt.Sprintf("%s: instructions of at most %d characters", where, maxText))
	}
	for name, list := range map[string][]Write{"parameters": ph.Parameters, "on_hold": ph.OnHold, "on_restart": ph.OnRestart,
		"on_stop": ph.OnStop, "on_abort": ph.OnAbort} {
		if len(list) > maxWrites {
			v.add(fmt.Sprintf("%s: at most %d %s", where, maxWrites, name))
		}
		for i := range list {
			v.write(&list[i], fmt.Sprintf("%s, %s %d", where, name, i+1), params, tagKeys)
		}
	}
	if ph.Condition != nil {
		v.condition(ph.Condition, where+", condition", params, tagKeys)
	}
	switch ph.Complete.Mode {
	case CompleteDownload:
	case CompleteTag:
		if ph.Complete.Condition == nil {
			v.add(where + ": completion on a tag needs its condition")
		} else {
			v.condition(ph.Complete.Condition, where+", completion", params, tagKeys)
		}
	case CompleteConfirm:
		if len(ph.Complete.Prompt) > maxText {
			v.add(fmt.Sprintf("%s: a prompt of at most %d characters", where, maxText))
		}
	case CompleteTimer:
		if ph.Complete.SecondsParam != "" {
			if f, ok := params[ph.Complete.SecondsParam]; !ok || (f.Type != "" && f.Type != "number") {
				v.add(fmt.Sprintf("%s: the timer's parameter %q is not a number of the formula", where, ph.Complete.SecondsParam))
			}
		} else if ph.Complete.Seconds <= 0 || ph.Complete.Seconds > maxTimerS {
			v.add(fmt.Sprintf("%s: a timer of more than 0 and at most %d seconds", where, maxTimerS))
		}
	default:
		v.add(fmt.Sprintf("%s: completion %q: download, tag, confirm or timer", where, ph.Complete.Mode))
	}
	if len(ph.Record) > 0 && ph.Complete.Mode != CompleteConfirm {
		v.add(where + ": values to record need completion by confirmation")
	}
	rk := map[string]bool{}
	for i := range ph.Record {
		r := &ph.Record[i]
		rw := fmt.Sprintf("%s, value %d", where, i+1)
		v.key(r.Key, rw, rk)
		v.name(r.Name, rw)
		if r.Min != nil && r.Max != nil && *r.Min > *r.Max {
			v.add(rw + ": min above max")
		}
	}
	if ph.TimeoutS < 0 || ph.TimeoutS > maxTimerS {
		v.add(fmt.Sprintf("%s: a timeout of 0 (none) to %d seconds", where, maxTimerS))
	}
}

func (v *validator) tag(key string, id int, where string, tagKeys map[string]bool) {
	switch {
	case key == "" && id <= 0:
		v.add(where + ": a tag of the unit (tag) or a tag (tag_id)")
	case key != "" && id > 0:
		v.add(where + ": tag or tag_id, not both")
	case key != "" && tagKeys != nil && !tagKeys[key]:
		v.add(fmt.Sprintf("%s: the equipment class has no tag %q", where, key))
	}
}

func (v *validator) value(val, where string, params map[string]*FormulaParam) {
	if ref, ok := ParamRef(val); ok {
		if _, found := params[ref]; !found {
			v.add(fmt.Sprintf("%s: %q is not a parameter of the formula", where, ref))
		}
		return
	}
	if strings.TrimSpace(val) == "" {
		v.add(where + ": a value")
	}
}

func (v *validator) write(w *Write, where string, params map[string]*FormulaParam, tagKeys map[string]bool) {
	v.tag(w.Tag, w.TagID, where, tagKeys)
	v.value(w.Value, where, params)
}

func (v *validator) condition(c *Condition, where string, params map[string]*FormulaParam, tagKeys map[string]bool) {
	v.tag(c.Tag, c.TagID, where, tagKeys)
	if !validOp(c.Op) {
		v.add(fmt.Sprintf("%s: operator %q: ==, !=, >, >=, <, <=", where, c.Op))
	}
	v.value(c.Value, where, params)
	if _, ok := ParamRef(c.Value); !ok {
		if _, err := strconv.ParseFloat(strings.TrimSpace(c.Value), 64); err != nil && !isBoolWord(c.Value) {
			v.add(fmt.Sprintf("%s: %q is not a number", where, c.Value))
		}
	}
}

func (v *validator) materials(list []Material, phases map[string]bool) {
	if len(list) > MaxMaterials {
		v.add(fmt.Sprintf("at most %d materials", MaxMaterials))
	}
	seen := map[string]bool{}
	for i := range list {
		m := &list[i]
		where := fmt.Sprintf("material %d", i+1)
		v.key(m.Key, where, seen)
		v.name(m.Name, where)
		if strings.TrimSpace(m.Article) == "" || len(m.Article) > 80 {
			v.add(where + ": an article code of 1 to 80 characters")
		}
		if m.Direction != "input" && m.Direction != "output" {
			v.add(where + ": direction input or output")
		}
		if m.Quantity < 0 || math.IsNaN(m.Quantity) || math.IsInf(m.Quantity, 0) {
			v.add(where + ": a quantity of zero or more")
		}
		if m.TolerancePct < 0 || m.TolerancePct > 100 {
			v.add(where + ": a tolerance of 0 to 100%")
		}
		if m.Phase != "" && !phases[m.Phase] {
			v.add(fmt.Sprintf("%s: phase %q is not in the procedure", where, m.Phase))
		}
		if m.LotKind != "" && m.LotKind != "finished" && m.LotKind != "intermediate" {
			v.add(where + ": lot kind finished or intermediate")
		}
	}
}

func validOp(op string) bool {
	switch op {
	case "==", "!=", ">", ">=", "<", "<=":
		return true
	}
	return false
}

func isBoolWord(s string) bool {
	_, err := strconv.ParseBool(strings.TrimSpace(s))
	return err == nil
}

// ParamRef reads "=key", a reference to a formula parameter.
func ParamRef(v string) (string, bool) {
	v = strings.TrimSpace(v)
	if strings.HasPrefix(v, "=") && keyRe.MatchString(v[1:]) {
		return v[1:], true
	}
	return "", false
}

// Resolve turns a value into what is written or compared: a formula
// reference is replaced by the batch's value of the parameter.
func Resolve(v string, values map[string]string) (string, error) {
	if ref, ok := ParamRef(v); ok {
		x, found := values[ref]
		if !found {
			return "", fmt.Errorf("parameter %q has no value", ref)
		}
		return x, nil
	}
	return strings.TrimSpace(v), nil
}

// Compare evaluates "current op target" on numbers (true/false read as 1/0).
func Compare(current float64, op, target string) (bool, error) {
	t, err := strconv.ParseFloat(strings.TrimSpace(target), 64)
	if err != nil {
		b, berr := strconv.ParseBool(strings.TrimSpace(target))
		if berr != nil {
			return false, fmt.Errorf("%q is not a number", target)
		}
		t = 0
		if b {
			t = 1
		}
	}
	const eps = 1e-9
	switch op {
	case "==":
		return math.Abs(current-t) < eps, nil
	case "!=":
		return math.Abs(current-t) >= eps, nil
	case ">":
		return current > t, nil
	case ">=":
		return current >= t-eps, nil
	case "<":
		return current < t, nil
	case "<=":
		return current <= t+eps, nil
	}
	return false, fmt.Errorf("operator %q", op)
}

// FlatPhase is a phase of the procedure with where it is and what it waits
// for: what a batch executes.
type FlatPhase struct {
	Key              string
	Name             string
	UPKey, UPName    string
	OpKey, OpName    string
	EquipmentClassID int
	Seq              int
	Predecessors     []string
	Phase            *Phase
}

// Flatten lists the phases in procedure order with their predecessors.
func (p *Procedure) Flatten() ([]FlatPhase, error) {
	var out []FlatPhase
	index := map[string]int{}
	stages(len(p.UnitProcedures), func(i int) bool { return p.UnitProcedures[i].Parallel }, nil,
		func(i int, entry []string) []string {
			up := &p.UnitProcedures[i]
			return stages(len(up.Operations), func(j int) bool { return up.Operations[j].Parallel }, entry,
				func(j int, entry []string) []string {
					op := &up.Operations[j]
					return stages(len(op.Phases), func(k int) bool { return op.Phases[k].Parallel }, entry,
						func(k int, entry []string) []string {
							ph := &op.Phases[k]
							preds := append([]string(nil), entry...)
							if len(ph.After) > 0 {
								preds = append([]string(nil), ph.After...)
							}
							index[ph.Key] = len(out)
							out = append(out, FlatPhase{Key: ph.Key, Name: ph.Name, UPKey: up.Key, UPName: up.Name, OpKey: op.Key,
								OpName: op.Name, EquipmentClassID: up.EquipmentClassID, Seq: len(out) + 1, Predecessors: preds, Phase: ph})
							return []string{ph.Key}
						})
				})
		})
	// After names phases of the procedure, and the graph has no cycle.
	for i := range out {
		for _, a := range out[i].Predecessors {
			if _, ok := index[a]; !ok {
				return nil, fmt.Errorf("phase %q follows %q, which is not a phase of the procedure", out[i].Key, a)
			}
			if a == out[i].Key {
				return nil, fmt.Errorf("phase %q follows itself", a)
			}
		}
	}
	if cyc := cycle(out, index); cyc != "" {
		return nil, fmt.Errorf("the phases follow each other in a circle (through %q)", cyc)
	}
	return out, nil
}

// stages runs f over n elements grouped in stages: an element marked
// parallel joins the stage before it. Each stage starts after every element
// of the previous one; the first after entry. It returns the exits of the
// last stage.
func stages(n int, parallel func(int) bool, entry []string, f func(int, []string) []string) []string {
	cur := entry
	var next []string
	for i := 0; i < n; i++ {
		if i > 0 && !parallel(i) {
			cur, next = next, nil
		}
		next = append(next, f(i, cur)...)
	}
	if n == 0 {
		return entry
	}
	return next
}

func cycle(list []FlatPhase, index map[string]int) string {
	const (
		white = iota
		grey
		black
	)
	color := make([]int, len(list))
	var found string
	var visit func(i int) bool
	visit = func(i int) bool {
		color[i] = grey
		for _, p := range list[i].Predecessors {
			j := index[p]
			if color[j] == grey {
				found = p
				return true
			}
			if color[j] == white && visit(j) {
				return true
			}
		}
		color[i] = black
		return false
	}
	for i := range list {
		if color[i] == white && visit(i) {
			return found
		}
	}
	return ""
}

// TagKeys are the keys of the unit's tags a unit procedure uses.
func (up *UnitProcedure) TagKeys() []string {
	seen := map[string]bool{}
	add := func(k string) {
		if k != "" {
			seen[k] = true
		}
	}
	for i := range up.Operations {
		for j := range up.Operations[i].Phases {
			ph := &up.Operations[i].Phases[j]
			for _, l := range [][]Write{ph.Parameters, ph.OnHold, ph.OnRestart, ph.OnStop, ph.OnAbort} {
				for _, w := range l {
					add(w.Tag)
				}
			}
			if ph.Condition != nil {
				add(ph.Condition.Tag)
			}
			if ph.Complete.Condition != nil {
				add(ph.Complete.Condition.Tag)
			}
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Param returns a formula parameter.
func (p *Procedure) Param(key string) (*FormulaParam, bool) {
	for i := range p.Formula {
		if p.Formula[i].Key == key {
			return &p.Formula[i], true
		}
	}
	return nil, false
}

// MaterialByKey returns a material of the recipe.
func (p *Procedure) MaterialByKey(key string) (*Material, bool) {
	for i := range p.Materials {
		if p.Materials[i].Key == key {
			return &p.Materials[i], true
		}
	}
	return nil, false
}

// CheckRecord checks a value the operator recorded against its field:
// required, a number, within limits. outside reports a value recorded but
// out of the limits (a deviation, not a refusal).
func (r *RecordField) CheckRecord(v string, given bool) (outside bool, err error) {
	v = strings.TrimSpace(v)
	if !given || v == "" {
		if r.Required {
			return false, fmt.Errorf("%s is required", r.Name)
		}
		return false, nil
	}
	if r.Min == nil && r.Max == nil {
		if len(v) > 500 {
			return false, fmt.Errorf("%s: at most 500 characters", r.Name)
		}
		return false, nil
	}
	x, perr := strconv.ParseFloat(v, 64)
	if perr != nil || math.IsNaN(x) || math.IsInf(x, 0) {
		return false, fmt.Errorf("%s: %q is not a number", r.Name, v)
	}
	return (r.Min != nil && x < *r.Min) || (r.Max != nil && x > *r.Max), nil
}
