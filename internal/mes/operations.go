package mes

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
)

// An order with a routing is executed operation by operation (ISA-95 job
// order segments): each operation has its machine, its standards and its
// quantities, and moves pending → ready → running ⇄ paused → completed. The
// operations of the first stage are ready when the order is released or
// started; when every operation of a stage is completed the next stage's
// become ready. Operations with the same sequence number, or marked
// "parallel" in the routing, form one stage and run side by side. The last
// stage's completion completes the order; the order's good pieces are those
// of its last stage, its scrap the sum of every operation's.
const (
	OpPending   = "pending"
	OpReady     = "ready"
	OpRunning   = "running"
	OpPaused    = "paused"
	OpCompleted = "completed"
)

// OpStatuses in lifecycle order.
var OpStatuses = []string{OpPending, OpReady, OpRunning, OpPaused, OpCompleted}

var opTransitions = map[string]map[string]string{
	ActionStart:    {OpReady: OpRunning},
	ActionPause:    {OpRunning: OpPaused},
	ActionResume:   {OpPaused: OpRunning},
	ActionComplete: {OpRunning: OpCompleted, OpPaused: OpCompleted},
	ActionReopen:   {OpCompleted: OpPaused},
}

// OpTransition returns the state an action leads an operation to.
func OpTransition(from, action string) (string, error) {
	t, ok := opTransitions[action]
	if !ok {
		return "", fmt.Errorf("unknown operation action %q (start, pause, resume, complete, reopen)", action)
	}
	to, ok := t[from]
	if !ok {
		if from == OpPending && action == ActionStart {
			return "", fmt.Errorf("%w: the operation is not ready yet (the previous ones are not completed)", ErrTransition)
		}
		return "", fmt.Errorf("%w: %s from %s", ErrTransition, action, from)
	}
	return to, nil
}

// OpActive reports whether an operation occupies its machine.
func OpActive(status string) bool { return status == OpRunning || status == OpPaused }

// RoutingStep is one operation of a routing, as an order carries it. Only
// step and operation were known before: a routing of those still reads.
type RoutingStep struct {
	// Step is the sequence number (10, 20, …); equal numbers are parallel.
	Step int `json:"step"`
	// Operation is what it does ("taglio").
	Operation  string `json:"operation"`
	WorkCenter string `json:"work_center,omitempty"`
	// AssetID is the machine; Machine names it instead (an ERP's routing),
	// resolved by name, or by the work center's name when it is empty.
	AssetID *int   `json:"asset_id,omitempty"`
	Machine string `json:"machine,omitempty"`
	// SetupS is the setup time standard, RunS the run time per unit
	// (seconds): the ideal cycle of the operation's performance.
	SetupS float64 `json:"setup_s,omitempty"`
	RunS   float64 `json:"run_s,omitempty"`
	// Quantity to make (the order's when absent).
	Quantity *float64 `json:"quantity,omitempty"`
	// Parallel runs with the step before it (same stage).
	Parallel bool `json:"parallel,omitempty"`
	// Counter tags of the operation's machine; the order's own when the
	// operation runs on the order's machine and none is given.
	GoodTagID  *int    `json:"good_tag_id,omitempty"`
	TotalTagID *int    `json:"total_tag_id,omitempty"`
	ScrapTagID *int    `json:"scrap_tag_id,omitempty"`
	CounterMax float64 `json:"counter_max,omitempty"`
	// ExternalRef is the ERP's operation number ("0010"): what the
	// operation's confirmation names.
	ExternalRef string `json:"external_ref,omitempty"`
	// Custom are the operation's custom fields (docs/modules/CUSTOM_FIELDS.md),
	// checked when the routing is given.
	Custom map[string]interface{} `json:"custom,omitempty"`
}

// MaxRoutingSteps is the most operations an order may have.
const MaxRoutingSteps = 50

// ParseRouting reads and checks a routing. Steps without a number are
// numbered 10, 20, … after the one before; the steps are kept in sequence
// order (a stable sort: parallel steps keep their order).
func ParseRouting(raw json.RawMessage) ([]RoutingStep, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var steps []RoutingStep
	if err := json.Unmarshal(raw, &steps); err != nil {
		return nil, fmt.Errorf("routing: a list of steps, like [{\"step\":10,\"operation\":\"taglio\",\"asset_id\":3,\"setup_s\":600,\"run_s\":2.5}]")
	}
	if len(steps) > MaxRoutingSteps {
		return nil, fmt.Errorf("routing: at most %d steps", MaxRoutingSteps)
	}
	prev := 0
	for i := range steps {
		if err := steps[i].normalize(i, prev); err != nil {
			return nil, err
		}
		prev = steps[i].Step
	}
	sort.SliceStable(steps, func(i, j int) bool { return steps[i].Step < steps[j].Step })
	return steps, nil
}

// normalize trims and checks the i-th step; prev is the step number before.
func (s *RoutingStep) normalize(i, prev int) error {
	s.Operation = strings.TrimSpace(s.Operation)
	s.WorkCenter = strings.TrimSpace(s.WorkCenter)
	s.Machine = strings.TrimSpace(s.Machine)
	s.ExternalRef = strings.TrimSpace(s.ExternalRef)
	if s.Step < 0 || s.Step > 1_000_000 {
		return fmt.Errorf("routing step %d: step is 0 to 1000000", i+1)
	}
	if s.Step == 0 {
		s.Step = prev + 10
		if s.Parallel && i > 0 {
			s.Step = prev
		}
	}
	if s.Operation == "" {
		s.Operation = fmt.Sprintf("%04d", s.Step)
	}
	if len(s.Operation) > 120 || len(s.WorkCenter) > 80 || len(s.Machine) > 120 || len(s.ExternalRef) > 40 {
		return fmt.Errorf("routing step %d: operation up to 120 characters, work center 80, machine 120, external_ref 40", s.Step)
	}
	for _, f := range []float64{s.SetupS, s.RunS, s.CounterMax} {
		if f < 0 || math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Errorf("routing step %d: setup_s, run_s and counter_max are zero or more", s.Step)
		}
	}
	if s.Quantity != nil && (*s.Quantity < 0 || math.IsNaN(*s.Quantity) || math.IsInf(*s.Quantity, 0)) {
		return fmt.Errorf("routing step %d: quantity is zero or more", s.Step)
	}
	return nil
}

// Stages gives each step its stage, 0 for the first: a step opens a new
// stage unless it has the same number as the one before or is parallel.
func Stages(steps []RoutingStep) []int {
	out := make([]int, len(steps))
	stage := -1
	for i := range steps {
		if i == 0 || (steps[i].Step != steps[i-1].Step && !steps[i].Parallel) {
			stage++
		}
		out[i] = stage
	}
	return out
}

// OpState is what the stage logic needs of an operation.
type OpState struct {
	ID     int64
	Stage  int
	Status string
	Good   float64
	Scrap  float64
}

// ToMakeReady are the pending operations to make ready: those of the first
// stage that still has an operation not completed (the stages before it are
// done). Nil when every operation is completed.
func ToMakeReady(ops []OpState) []int64 {
	cur := -1
	for _, o := range ops {
		if o.Status != OpCompleted && (cur < 0 || o.Stage < cur) {
			cur = o.Stage
		}
	}
	if cur < 0 {
		return nil
	}
	var out []int64
	for _, o := range ops {
		if o.Stage == cur && o.Status == OpPending {
			out = append(out, o.ID)
		}
	}
	return out
}

// AllCompleted reports whether every operation is completed.
func AllCompleted(ops []OpState) bool {
	for _, o := range ops {
		if o.Status != OpCompleted {
			return false
		}
	}
	return len(ops) > 0
}

// OrderFromOperations is an order's quantities from its operations: the
// good pieces are those of its last stage (the fewest of its parallel
// operations: a piece is finished when every one of them did it), the
// scrap every operation's.
func OrderFromOperations(ops []OpState) Quantities {
	last := -1
	for _, o := range ops {
		if o.Stage > last {
			last = o.Stage
		}
	}
	var q Quantities
	first := true
	for _, o := range ops {
		q.Scrap += o.Scrap
		if o.Stage == last {
			if first || o.Good < q.Good {
				q.Good = o.Good
			}
			first = false
		}
	}
	q.Total = q.Good + q.Scrap
	return q
}
