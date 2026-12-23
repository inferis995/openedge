// Package qms is the quality management of module quality_nc
// (docs/modules/QUALITY_NC.md): non-conformities (NC) with their defects,
// disposition and its effect on the lot, CAPA with root cause analysis and
// actions, the KPIs, the overdue notifications, the 8D report.
//
// An NC is opened by hand (an operator, a customer complaint, a supplier, an
// audit) or by the platform: an SPC subgroup out of statistical control, a
// sample out of its specification, a lot put in quarantine. One open NC per
// cause: a new occurrence adds to it. Its disposition (use as is, rework,
// repair, scrap, return to supplier, with quantities) is approved, signed
// when the Compliance pack wants it, and moves the lot through the
// traceability's own lot logic.
package qms

import (
	"fmt"
	"math"
	"strings"
)

// NC states.
const (
	StatusOpen          = "open"
	StatusInvestigating = "investigating"
	StatusDisposition   = "disposition"
	StatusApproved      = "approved"
	StatusClosed        = "closed"
	StatusCancelled     = "cancelled"
)

// NC actions.
const (
	ActAssign      = "assign"
	ActInvestigate = "investigate"
	ActPropose     = "propose"
	ActApprove     = "approve"
	ActReject      = "reject"
	ActClose       = "close"
	ActCancel      = "cancel"
)

// Sources of an NC.
const (
	SourceSPC           = "spc"
	SourceSampleFailed  = "sample_failed"
	SourceLotQuarantine = "lot_quarantine"
	SourceOperator      = "operator"
	SourceCustomer      = "customer"
	SourceSupplier      = "supplier"
	SourceAudit         = "audit"
	SourceInternal      = "internal"
)

// ManualSources are the sources a person may open an NC with.
var ManualSources = []string{SourceOperator, SourceCustomer, SourceSupplier, SourceAudit, SourceInternal}

// Severities, least to most severe.
var Severities = []string{"minor", "major", "critical"}

// Disposition decisions.
const (
	DecUseAsIs  = "use_as_is"
	DecRework   = "rework"
	DecRepair   = "repair"
	DecScrap    = "scrap"
	DecReturn   = "return_to_supplier"
	lotScrapped = "scrapped"
	lotReturned = "returned"
	lotReleased = "released"
	lotHeld     = "quarantine"
	lotConsumed = "consumed"
)

// Decisions are the disposition decisions, in display order.
var Decisions = []string{DecUseAsIs, DecRework, DecRepair, DecScrap, DecReturn}

// Final reports whether an NC state is the end of it.
func Final(status string) bool { return status == StatusClosed || status == StatusCancelled }

var ncMoves = map[string]map[string]string{
	ActInvestigate: {StatusOpen: StatusInvestigating},
	ActPropose:     {StatusOpen: StatusDisposition, StatusInvestigating: StatusDisposition, StatusDisposition: StatusDisposition},
	ActApprove:     {StatusDisposition: StatusApproved},
	ActReject:      {StatusDisposition: StatusInvestigating},
	ActClose:       {StatusApproved: StatusClosed},
	ActCancel:      {StatusOpen: StatusCancelled, StatusInvestigating: StatusCancelled, StatusDisposition: StatusCancelled},
}

// NextNC is the state an action leads an NC to, or an error saying why it
// cannot. nothingToDispose: the NC affects no quantity and no lot, so it may
// close without a disposition (an SPC signal investigated and explained).
func NextNC(status, action string, nothingToDispose bool) (string, error) {
	if action == ActAssign {
		if Final(status) {
			return "", fmt.Errorf("a %s NC cannot be assigned", status)
		}
		return status, nil
	}
	if action == ActClose && nothingToDispose && (status == StatusOpen || status == StatusInvestigating) {
		return StatusClosed, nil
	}
	m, ok := ncMoves[action]
	if !ok {
		return "", fmt.Errorf("unknown action %q", action)
	}
	to, ok := m[status]
	if !ok {
		if action == ActClose && (status == StatusOpen || status == StatusInvestigating) {
			return "", fmt.Errorf("the NC affects a quantity or a lot: propose a disposition and have it approved first")
		}
		return "", fmt.Errorf("%s is not possible on a %s NC", action, status)
	}
	return to, nil
}

// Line is one line of a disposition: what is done with a quantity.
type Line struct {
	ID       int64   `json:"id,omitempty"`
	Decision string  `json:"decision"`
	Qty      float64 `json:"qty"`
	// Cost of the line: for scrap and returns quantity × the NC's unit cost
	// when not given; for rework and repair what it takes.
	Cost  float64 `json:"cost"`
	Notes string  `json:"notes,omitempty"`
}

const eps = 1e-9

// CheckLines checks a disposition: known decisions, quantities that add up
// to the quantity affected (when there is one), a supplier to return to. It
// fills the cost of scrap and returns from the unit cost.
//
//nolint:gocyclo // one check per field of a line
func CheckLines(lines []Line, qtyAffected, unitCost float64, supplier string) error {
	if len(lines) == 0 {
		return fmt.Errorf("a disposition has at least one line")
	}
	if len(lines) > 20 {
		return fmt.Errorf("a disposition has at most 20 lines")
	}
	var sum float64
	for i := range lines {
		l := &lines[i]
		ok := false
		for _, d := range Decisions {
			ok = ok || d == l.Decision
		}
		if !ok {
			return fmt.Errorf("line %d: decision: %s", i+1, strings.Join(Decisions, ", "))
		}
		if l.Qty < 0 || math.IsNaN(l.Qty) || math.IsInf(l.Qty, 0) {
			return fmt.Errorf("line %d: quantity: zero or more", i+1)
		}
		if l.Cost < 0 || math.IsNaN(l.Cost) || math.IsInf(l.Cost, 0) {
			return fmt.Errorf("line %d: cost: zero or more", i+1)
		}
		if len(l.Notes) > 1000 {
			return fmt.Errorf("line %d: notes: at most 1000 characters", i+1)
		}
		if l.Decision == DecReturn && strings.TrimSpace(supplier) == "" {
			return fmt.Errorf("line %d: a return needs the NC's supplier", i+1)
		}
		if l.Cost == 0 && (l.Decision == DecScrap || l.Decision == DecReturn) {
			l.Cost = round2(l.Qty * unitCost)
		}
		sum += l.Qty
	}
	if qtyAffected > 0 && math.Abs(sum-qtyAffected) > 1e-6 {
		return fmt.Errorf("the lines add up to %g, the quantity affected is %g", sum, qtyAffected)
	}
	return nil
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// Totals adds a disposition up by decision.
func Totals(lines []Line) map[string]float64 {
	out := map[string]float64{}
	for _, l := range lines {
		out[l.Decision] += l.Qty
	}
	return out
}

// LotEffect is what an approved disposition does to its lot.
type LotEffect struct {
	LotID        int64   `json:"lot_id"`
	LotCode      string  `json:"lot_code"`
	QtyBefore    float64 `json:"qty_before"`
	QtyAfter     float64 `json:"qty_after"`
	Scrapped     float64 `json:"scrapped"`
	Returned     float64 `json:"returned"`
	StatusBefore string  `json:"status_before"`
	StatusAfter  string  `json:"status_after"`
	// Held: the lot stays in quarantine until the rework or repair is done
	// (the NC closed), or another NC still holds it.
	Held bool `json:"held"`
}

// PlanLotEffect works out an approved disposition's effect on its lot:
// scrapped and returned quantities leave it; a lot with nothing left is
// scrapped (or returned, when all of it went back); a lot whose remaining
// quantity is used as it is is released; one with rework or repair to do
// stays in quarantine until the NC closes. otherOpen: another open NC holds
// the lot, which then is not released. A lot already consumed by an order
// is not there any more: the disposition is recorded (its cost), the lot
// stays consumed — released, it could be consumed a second time — and what
// it went into is found with the genealogy forward. A lot of quantity 0 is
// one nobody gave a quantity to: it is scrapped (or returned) when nothing
// of what was found is kept.
func PlanLotEffect(lotQty float64, lotStatus string, lines []Line, otherOpen bool) LotEffect {
	t := Totals(lines)
	e := LotEffect{QtyBefore: lotQty, StatusBefore: lotStatus}
	if lotStatus == lotConsumed {
		e.QtyAfter, e.StatusAfter = lotQty, lotConsumed
		return e
	}
	removed := t[DecScrap] + t[DecReturn]
	unknown := lotQty <= eps
	if unknown {
		e.Scrapped, e.Returned = t[DecScrap], t[DecReturn]
	} else if removed > lotQty {
		// More than the lot holds left it: what it held is what goes.
		f := lotQty / removed
		e.Scrapped, e.Returned = t[DecScrap]*f, t[DecReturn]*f
		removed = lotQty
	} else {
		e.Scrapped, e.Returned = t[DecScrap], t[DecReturn]
	}
	e.QtyAfter = math.Max(0, lotQty-removed)
	switch {
	case removed > eps && e.QtyAfter <= eps && (!unknown || t[DecUseAsIs]+t[DecRework]+t[DecRepair] <= eps):
		e.StatusAfter = lotScrapped
		if e.Scrapped <= eps {
			e.StatusAfter = lotReturned
		}
	case t[DecRework]+t[DecRepair] > eps || otherOpen:
		e.StatusAfter, e.Held = lotHeld, true
	default:
		e.StatusAfter = lotReleased
	}
	return e
}

// CAPA states.
const (
	CapaOpen         = "open"
	CapaAnalysis     = "analysis"
	CapaActions      = "actions"
	CapaVerification = "verification"
	CapaClosed       = "closed"
	CapaCancelled    = "cancelled"
)

// CAPA transitions.
const (
	CapaActAnalyze       = "analyze"
	CapaActPlan          = "plan"
	CapaActVerify        = "verify"
	CapaActEffectiveness = "effectiveness"
	CapaActClose         = "close"
	CapaActCancel        = "cancel"
)

// CapaState is what a CAPA transition looks at.
type CapaState struct {
	Status        string
	RootCause     string
	OpenActions   int
	DoneActions   int // corrective or preventive, done
	Result        string
	EffectiveDue  bool // the effectiveness check is due (its date passed)
	ResultToApply string
}

// NextCAPA is the state a CAPA transition leads to, or why it cannot.
//
//nolint:gocyclo // one case per transition
func NextCAPA(s *CapaState, action string) (string, error) {
	switch action {
	case CapaActAnalyze:
		if s.Status == CapaOpen {
			return CapaAnalysis, nil
		}
	case CapaActPlan:
		if s.Status == CapaAnalysis || s.Status == CapaOpen {
			if strings.TrimSpace(s.RootCause) == "" {
				return "", fmt.Errorf("write the root cause first (D4)")
			}
			return CapaActions, nil
		}
	case CapaActVerify:
		if s.Status == CapaActions {
			if s.OpenActions > 0 {
				return "", fmt.Errorf("%d actions are still open", s.OpenActions)
			}
			if s.DoneActions == 0 {
				return "", fmt.Errorf("at least one corrective or preventive action must be done")
			}
			return CapaVerification, nil
		}
	case CapaActEffectiveness:
		if s.Status == CapaVerification {
			if !s.EffectiveDue {
				return "", fmt.Errorf("the effectiveness check is not due yet")
			}
			switch s.ResultToApply {
			case "effective":
				return CapaVerification, nil
			case "not_effective":
				// The cause was not the right one: back to the analysis.
				return CapaAnalysis, nil
			}
			return "", fmt.Errorf("result: effective or not_effective")
		}
	case CapaActClose:
		if s.Status == CapaVerification {
			if s.Result != "effective" {
				return "", fmt.Errorf("the effectiveness check must find the actions effective before closing")
			}
			return CapaClosed, nil
		}
	case CapaActCancel:
		if s.Status != CapaClosed && s.Status != CapaCancelled {
			return CapaCancelled, nil
		}
	default:
		return "", fmt.Errorf("unknown action %q", action)
	}
	return "", fmt.Errorf("%s is not possible on a CAPA in state %s", action, s.Status)
}

// IshikawaCategories are the 6M of the fishbone diagram.
var IshikawaCategories = []string{"man", "machine", "method", "material", "measurement", "environment"}

// CheckIshikawa keeps the six categories, each at most 20 causes of 300
// characters.
func CheckIshikawa(m map[string][]string) (map[string][]string, error) {
	out := map[string][]string{}
	for k, v := range m {
		ok := false
		for _, c := range IshikawaCategories {
			ok = ok || c == k
		}
		if !ok {
			return nil, fmt.Errorf("ishikawa: category %q (%s)", k, strings.Join(IshikawaCategories, ", "))
		}
		if len(v) > 20 {
			return nil, fmt.Errorf("ishikawa.%s: at most 20 causes", k)
		}
		var keep []string
		for _, c := range v {
			c = strings.TrimSpace(c)
			if len(c) > 300 {
				return nil, fmt.Errorf("ishikawa.%s: a cause has at most 300 characters", k)
			}
			if c != "" {
				keep = append(keep, c)
			}
		}
		if len(keep) > 0 {
			out[k] = keep
		}
	}
	return out, nil
}

// Why is one step of the 5 Whys.
type Why struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

// CheckWhys keeps at most 7 steps, the empty ones left out.
func CheckWhys(ws []Why) ([]Why, error) {
	out := []Why{}
	for _, w := range ws {
		w.Question, w.Answer = strings.TrimSpace(w.Question), strings.TrimSpace(w.Answer)
		if w.Question == "" && w.Answer == "" {
			continue
		}
		if len(w.Question) > 500 || len(w.Answer) > 500 {
			return nil, fmt.Errorf("whys: at most 500 characters each")
		}
		out = append(out, w)
	}
	if len(out) > 7 {
		return nil, fmt.Errorf("whys: at most 7 steps")
	}
	return out, nil
}

// OutOfSpec counts the values beyond the specification limits.
func OutOfSpec(values []float64, lsl, usl *float64) int {
	n := 0
	for _, v := range values {
		if (lsl != nil && v < *lsl-eps) || (usl != nil && v > *usl+eps) {
			n++
		}
	}
	return n
}
