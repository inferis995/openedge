package assessment

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Answer values.
const (
	ValueYes     = "yes"
	ValuePartial = "partial"
	ValueNo      = "no"
	ValueNA      = "na"
)

// ValidValue reports an answer value ("" is unanswered).
func ValidValue(v string) bool {
	switch v {
	case "", ValueYes, ValuePartial, ValueNo, ValueNA:
		return true
	}
	return false
}

// Zone is a part of the plant assessed at its own target security level
// (IEC 62443-3-2). Later blocks link it to the zones and conduits model
// (ZoneRef).
type Zone struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	SLT         int    `json:"sl_target"`
	// Scope: which sites, areas and lines make the zone.
	Scope   Scope  `json:"scope"`
	ZoneRef *int64 `json:"zone_ref,omitempty"`
}

// Scope is a part of the organization's plant.
type Scope struct {
	SiteIDs     []int    `json:"site_ids"`
	AreaIDs     []int    `json:"area_ids"`
	Lines       []string `json:"lines"`
	Description string   `json:"description,omitempty"`
}

// Answer is the answer to one question (for a zone-scoped framework, in
// one zone; ZoneID 0 otherwise).
type Answer struct {
	Framework  string     `json:"framework"`
	QuestionID string     `json:"question_id"`
	ZoneID     int64      `json:"zone_id"`
	Value      string     `json:"value"`
	Maturity   *int       `json:"maturity,omitempty"`
	Notes      string     `json:"notes"`
	Flagged    bool       `json:"flagged"`
	Skipped    bool       `json:"skipped"`
	Carried    bool       `json:"carried"`
	AnsweredBy string     `json:"answered_by,omitempty"`
	AnsweredAt *time.Time `json:"answered_at,omitempty"`
	Version    int        `json:"version"`
	Evidence   int        `json:"evidence"`
	Comments   int        `json:"comments"`
	// Links are references to other records (later: assets, zones,
	// platform evidence), kept as they come.
	Links map[string]interface{} `json:"links,omitempty"`
}

// Key identifies an answer.
func (a *Answer) Key() string { return AnswerKey(a.Framework, a.QuestionID, a.ZoneID) }

// AnswerKey identifies an answer.
func AnswerKey(fw, qid string, zone int64) string {
	return fw + "|" + qid + "|" + itoa(zone)
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// Value of an answer for scoring: s in [0, 1], ok false when it does not
// count (unanswered, skipped, not applicable).
//
//	yes 1, partial 0.5, no 0; a maturity question: level / 5.
func scoreOf(q *Question, a *Answer) (float64, bool) {
	if a == nil || a.Skipped || a.Value == "" || a.Value == ValueNA {
		return 0, false
	}
	if q.Answer == AnswerMaturity {
		if a.Maturity == nil {
			return 0, false
		}
		return float64(clamp(*a.Maturity, 0, 5)) / 5, true
	}
	switch a.Value {
	case ValueYes:
		return 1, true
	case ValuePartial:
		return 0.5, true
	case ValueNo:
		return 0, true
	}
	return 0, false
}

// maturityOf is the answer's maturity 0–5: the one recorded, or 5 × s.
func maturityOf(q *Question, a *Answer, s float64) float64 {
	if a.Maturity != nil {
		return float64(clamp(*a.Maturity, 0, 5))
	}
	return 5 * s
}

// satisfied: a requirement met for the achieved security level — yes, not
// applicable, or a maturity of 4 or more.
func satisfied(q *Question, a *Answer) bool {
	if a == nil || a.Skipped || a.Value == "" {
		return false
	}
	if a.Value == ValueNA {
		return true
	}
	if q.Answer == AnswerMaturity {
		return a.Maturity != nil && *a.Maturity >= 4
	}
	return a.Value == ValueYes
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Horizons of the remediation roadmap.
const (
	HorizonQuickWin = "quick_win"
	Horizon3Months  = "3_months"
	Horizon12Months = "12_months"
)

// EffortDays are the person-days a remediation of each effort class takes,
// for a full gap: the estimate of a partial gap is proportional.
var EffortDays = map[string]float64{ClassLow: 2, ClassMedium: 8, ClassHigh: 25}

// horizonOf is when a gap's remediation goes: low effort is a quick win,
// medium within 3 months, high within 12.
func horizonOf(effort string) string {
	switch effort {
	case ClassLow:
		return HorizonQuickWin
	case ClassHigh:
		return Horizon12Months
	}
	return Horizon3Months
}

// Item is a question as it applies in the assessment.
type Item struct {
	Framework *Framework
	Q         *Question
	Zone      *Zone // nil outside a zone-scoped framework
}

// ZoneID of the item (0 outside zones).
func (it *Item) ZoneID() int64 {
	if it.Zone == nil {
		return 0
	}
	return it.Zone.ID
}

// Items are every question that applies: a zone-scoped framework's
// questions up to each zone's target level, the others once.
func Items(fws []*Framework, zones []Zone) []Item {
	var out []Item
	for _, f := range fws {
		if f.ZoneScoped {
			for zi := range zones {
				z := &zones[zi]
				for qi := range f.Questions {
					if f.Questions[qi].SL <= z.SLT {
						out = append(out, Item{Framework: f, Q: &f.Questions[qi], Zone: z})
					}
				}
			}
			continue
		}
		for qi := range f.Questions {
			out = append(out, Item{Framework: f, Q: &f.Questions[qi]})
		}
	}
	return out
}

// Tally is a compliance figure over a set of questions.
type Tally struct {
	// Compliance % = Σ weight·s / Σ weight over the answered questions
	// (not applicable and unanswered left out); nil when none.
	Compliance *float64 `json:"compliance"`
	// Maturity 0–5 = Σ weight·m / Σ weight.
	Maturity   *float64 `json:"maturity"`
	Applicable int      `json:"applicable"`
	Answered   int      `json:"answered"`
	NA         int      `json:"na"`
	Flagged    int      `json:"flagged"`
	// Coverage % = (answered + not applicable) / applicable.
	Coverage float64 `json:"coverage"`
	sw, sws  float64
	swm      float64
}

func (t *Tally) add(q *Question, a *Answer) {
	t.Applicable++
	if a != nil && a.Flagged {
		t.Flagged++
	}
	if a != nil && !a.Skipped && a.Value == ValueNA {
		t.NA++
		return
	}
	s, ok := scoreOf(q, a)
	if !ok {
		return
	}
	t.Answered++
	w := float64(q.Weight)
	t.sw += w
	t.sws += w * s
	t.swm += w * maturityOf(q, a, s)
}

func (t *Tally) done() {
	if t.sw > 0 {
		c := round1(100 * t.sws / t.sw)
		m := round1(t.swm / t.sw)
		t.Compliance, t.Maturity = &c, &m
	}
	if t.Applicable > 0 {
		t.Coverage = round1(100 * float64(t.Answered+t.NA) / float64(t.Applicable))
	}
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// DomainScore is a domain's (NIS2 measure, IEC FR) figure.
type DomainScore struct {
	Key  string `json:"key"`
	Name Text   `json:"name"`
	Tally
}

// FRLevel is the achieved security level of one FR in one zone.
type FRLevel struct {
	FR   string `json:"fr"`
	Name Text   `json:"name"`
	SLT  int    `json:"sl_target"`
	// SLA is the highest level L ≤ SL-T at which every requirement of the
	// FR up to L is satisfied (yes, not applicable, maturity ≥ 4).
	SLA int `json:"sl_achieved"`
	Tally
}

// ZoneScore is a zone's figures in a zone-scoped framework.
type ZoneScore struct {
	ZoneID int64     `json:"zone_id"`
	Name   string    `json:"name"`
	SLT    int       `json:"sl_target"`
	FRs    []FRLevel `json:"frs"`
	Tally
}

// Requirements counts the requirements of a baseline (a framework with
// measures) by their answer. It is the count an entity is asked for — how
// many of the 87 or 116 are met — and no average: a requirement answered
// "partial" is not met, one "not applicable" is listed apart, because the
// baseline has no such case and the entity has to motivate it.
type Requirements struct {
	Total  int `json:"total"`
	Met    int `json:"met"`
	Partly int `json:"partial"`
	NotMet int `json:"not_met"`
	NA     int `json:"na"`
	Open   int `json:"open"`
}

func (r *Requirements) add(q *Question, a *Answer) {
	r.Total++
	switch {
	case a == nil || a.Skipped || a.Value == "":
		r.Open++
	case a.Value == ValueNA:
		r.NA++
	case satisfied(q, a):
		r.Met++
	case a.Value == ValueNo:
		r.NotMet++
	default:
		r.Partly++
	}
}

// FrameworkScore is a framework's figures.
type FrameworkScore struct {
	Key     string        `json:"key"`
	Version string        `json:"version"`
	Name    Text          `json:"name"`
	Domains []DomainScore `json:"domains"`
	Zones   []ZoneScore   `json:"zones,omitempty"`
	// Requirements: only for a framework with measures; the
	// organization's own questions are not requirements and stay out.
	Requirements *Requirements `json:"requirements,omitempty"`
	Tally
}

// Gap is a question answered below full compliance.
type Gap struct {
	Framework   string  `json:"framework"`
	QuestionID  string  `json:"question_id"`
	ZoneID      int64   `json:"zone_id"`
	Zone        string  `json:"zone,omitempty"`
	Domain      string  `json:"domain"`
	DomainName  Text    `json:"domain_name"`
	Text        Text    `json:"text"`
	Refs        []Ref   `json:"refs"`
	Value       string  `json:"value"`
	Maturity    *int    `json:"maturity,omitempty"`
	Score       float64 `json:"score"`
	Gap         float64 `json:"gap"`
	Weight      int     `json:"weight"`
	Risk        float64 `json:"risk"`
	Level       string  `json:"level"`
	Effort      string  `json:"effort"`
	Cost        string  `json:"cost"`
	EffortDays  float64 `json:"effort_days"`
	Horizon     string  `json:"horizon"`
	Remediation Text    `json:"remediation"`
	Notes       string  `json:"notes,omitempty"`
	SL          int     `json:"sl,omitempty"`
}

// RiskLevel names a risk (weight × gap, 0–5).
func RiskLevel(r float64) string {
	switch {
	case r >= 3:
		return "high"
	case r >= 1.5:
		return "medium"
	}
	return "low"
}

// Horizon is one step of the roadmap.
type Horizon struct {
	Key        string  `json:"key"`
	Gaps       int     `json:"gaps"`
	EffortDays float64 `json:"effort_days"`
	Risk       float64 `json:"risk"`
}

// Result is an assessment scored.
type Result struct {
	Overall    Tally            `json:"overall"`
	Frameworks []FrameworkScore `json:"frameworks"`
	Gaps       []Gap            `json:"gaps"`
	Roadmap    []Horizon        `json:"roadmap"`
	EffortDays float64          `json:"effort_days"`
	// Unanswered counts the questions still to answer (skipped included).
	Unanswered int `json:"unanswered"`
}

// Score works an assessment out from its frameworks, zones and answers
// (keyed by AnswerKey).
//
//nolint:gocyclo // one pass over the items, filling every figure
func Score(fws []*Framework, zones []Zone, answers map[string]*Answer) *Result {
	r := &Result{}
	items := Items(fws, zones)
	type zfr struct {
		zone int64
		fr   string
	}
	fwScores := map[string]*FrameworkScore{}
	domScores := map[string]map[string]*DomainScore{}
	zoneScores := map[string]map[int64]*ZoneScore{}
	frLevels := map[string]map[zfr]*FRLevel{}
	// For SL-A: per framework, zone and FR, the lowest SL with an
	// unsatisfied requirement.
	firstFail := map[string]map[zfr]int{}
	for _, f := range fws {
		fs := &FrameworkScore{Key: f.Key, Version: f.Version, Name: f.Name}
		if len(f.Measures) > 0 {
			fs.Requirements = &Requirements{}
		}
		fwScores[f.Key] = fs
		domScores[f.Key] = map[string]*DomainScore{}
		for _, d := range f.Domains {
			fs.Domains = append(fs.Domains, DomainScore{Key: d.Key, Name: d.Name})
		}
		for i := range fs.Domains {
			domScores[f.Key][fs.Domains[i].Key] = &fs.Domains[i]
		}
		if f.ZoneScoped {
			zoneScores[f.Key] = map[int64]*ZoneScore{}
			frLevels[f.Key] = map[zfr]*FRLevel{}
			firstFail[f.Key] = map[zfr]int{}
			for zi := range zones {
				z := &zones[zi]
				zs := ZoneScore{ZoneID: z.ID, Name: z.Name, SLT: z.SLT}
				for _, d := range f.Domains {
					zs.FRs = append(zs.FRs, FRLevel{FR: d.Key, Name: d.Name, SLT: z.SLT})
				}
				fs.Zones = append(fs.Zones, zs)
			}
			for i := range fs.Zones {
				z := &fs.Zones[i]
				zoneScores[f.Key][z.ZoneID] = z
				for j := range z.FRs {
					frLevels[f.Key][zfr{z.ZoneID, z.FRs[j].FR}] = &z.FRs[j]
					firstFail[f.Key][zfr{z.ZoneID, z.FRs[j].FR}] = z.SLT + 1
				}
			}
		}
	}
	for i := range items {
		it := &items[i]
		f, q := it.Framework, it.Q
		a := answers[AnswerKey(f.Key, q.ID, it.ZoneID())]
		r.Overall.add(q, a)
		fwScores[f.Key].add(q, a)
		if q.Measure != "" {
			fwScores[f.Key].Requirements.add(q, a)
		}
		if d := domScores[f.Key][q.Domain]; d != nil {
			d.add(q, a)
		}
		if a == nil || a.Skipped || a.Value == "" || (q.Answer == AnswerMaturity && a.Value != ValueNA && a.Maturity == nil) {
			r.Unanswered++
		}
		if it.Zone != nil {
			zs := zoneScores[f.Key][it.Zone.ID]
			zs.add(q, a)
			k := zfr{it.Zone.ID, q.Domain}
			if fl := frLevels[f.Key][k]; fl != nil {
				fl.add(q, a)
				if !satisfied(q, a) && q.SL < firstFail[f.Key][k] {
					firstFail[f.Key][k] = q.SL
				}
			}
		}
		s, ok := scoreOf(q, a)
		if !ok || s >= 1 {
			continue
		}
		gap := 1 - s
		g := Gap{Framework: f.Key, QuestionID: q.ID, ZoneID: it.ZoneID(), Domain: q.Domain, DomainName: Text{It: f.DomainName(q.Domain, "it"), En: f.DomainName(q.Domain, "en")},
			Text: q.Text, Refs: q.Refs, Value: a.Value, Maturity: a.Maturity, Score: round2(s), Gap: round2(gap), Weight: q.Weight,
			Risk: round2(float64(q.Weight) * gap), Effort: q.Effort, Cost: q.Cost, EffortDays: round1(EffortDays[q.Effort] * gap),
			Horizon: horizonOf(q.Effort), Remediation: q.Remediation, Notes: a.Notes, SL: q.SL}
		if it.Zone != nil {
			g.Zone = it.Zone.Name
		}
		g.Level = RiskLevel(g.Risk)
		r.Gaps = append(r.Gaps, g)
	}
	r.Overall.done()
	for _, f := range fws {
		fs := fwScores[f.Key]
		fs.done()
		for i := range fs.Domains {
			fs.Domains[i].done()
		}
		for i := range fs.Zones {
			z := &fs.Zones[i]
			z.done()
			for j := range z.FRs {
				fl := &z.FRs[j]
				fl.done()
				fl.SLA = firstFail[f.Key][zfr{z.ZoneID, fl.FR}] - 1
				if fl.SLA > fl.SLT {
					fl.SLA = fl.SLT
				}
			}
		}
		r.Frameworks = append(r.Frameworks, *fs)
	}
	sort.SliceStable(r.Gaps, func(i, j int) bool {
		a, b := &r.Gaps[i], &r.Gaps[j]
		if a.Risk != b.Risk {
			return a.Risk > b.Risk
		}
		if a.Weight != b.Weight {
			return a.Weight > b.Weight
		}
		if a.EffortDays != b.EffortDays {
			return a.EffortDays < b.EffortDays
		}
		return a.Framework+a.QuestionID+itoa(a.ZoneID) < b.Framework+b.QuestionID+itoa(b.ZoneID)
	})
	hz := map[string]*Horizon{}
	for _, k := range []string{HorizonQuickWin, Horizon3Months, Horizon12Months} {
		r.Roadmap = append(r.Roadmap, Horizon{Key: k})
	}
	for i := range r.Roadmap {
		hz[r.Roadmap[i].Key] = &r.Roadmap[i]
	}
	for gi := range r.Gaps {
		g := &r.Gaps[gi]
		h := hz[g.Horizon]
		h.Gaps++
		h.EffortDays = round1(h.EffortDays + g.EffortDays)
		h.Risk = round2(h.Risk + g.Risk)
		r.EffortDays = round1(r.EffortDays + g.EffortDays)
	}
	return r
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// ---- delta between two assessments --------------------------------------

// DomainDelta is a domain's compliance before and after.
type DomainDelta struct {
	Framework string   `json:"framework"`
	Domain    string   `json:"domain"`
	Name      Text     `json:"name"`
	Before    *float64 `json:"before"`
	After     *float64 `json:"after"`
	Change    *float64 `json:"change"`
}

// AnswerDelta is a question whose answer changed.
type AnswerDelta struct {
	Framework  string  `json:"framework"`
	QuestionID string  `json:"question_id"`
	Zone       string  `json:"zone,omitempty"`
	Text       Text    `json:"text"`
	Before     string  `json:"before"`
	After      string  `json:"after"`
	Change     float64 `json:"change"`
}

// Delta is what changed from a previous assessment to this one.
type Delta struct {
	PreviousID     int64         `json:"previous_id"`
	PreviousNumber string        `json:"previous_number"`
	Before         *float64      `json:"before"`
	After          *float64      `json:"after"`
	Change         *float64      `json:"change"`
	GapsBefore     int           `json:"gaps_before"`
	GapsAfter      int           `json:"gaps_after"`
	Domains        []DomainDelta `json:"domains"`
	Improved       []AnswerDelta `json:"improved"`
	Worsened       []AnswerDelta `json:"worsened"`
	// SL lists the FR levels of zones found in both (by name).
	SL []SLDelta `json:"sl,omitempty"`
}

// SLDelta is an FR's achieved level in a zone, before and after.
type SLDelta struct {
	Zone   string `json:"zone"`
	FR     string `json:"fr"`
	Before int    `json:"before"`
	After  int    `json:"after"`
}

func diff(a, b *float64) *float64 {
	if a == nil || b == nil {
		return nil
	}
	d := round1(*b - *a)
	return &d
}

// AnswerView is an answer with what is needed to compare it: the zone's
// name instead of its id (zones are copied with a new id).
type AnswerView struct {
	Q     *Question
	Zone  string
	Value string
	Score *float64
}

// Views lists the answered items of an assessment by
// framework|question|zone-name.
func Views(fws []*Framework, zones []Zone, answers map[string]*Answer) map[string]AnswerView {
	out := map[string]AnswerView{}
	for _, it := range Items(fws, zones) {
		a := answers[AnswerKey(it.Framework.Key, it.Q.ID, it.ZoneID())]
		if a == nil || a.Value == "" {
			continue
		}
		zn := ""
		if it.Zone != nil {
			zn = it.Zone.Name
		}
		v := AnswerView{Q: it.Q, Zone: zn, Value: a.Value}
		if a.Maturity != nil {
			v.Value += "/" + itoa(int64(*a.Maturity))
		}
		if s, ok := scoreOf(it.Q, a); ok {
			v.Score = &s
		}
		out[it.Framework.Key+"|"+it.Q.ID+"|"+zn] = v
	}
	return out
}

// Compare is the delta from prev to cur.
//
//nolint:gocyclo // one pass per figure compared
func Compare(prev, cur *Result, prevViews, curViews map[string]AnswerView) *Delta {
	d := &Delta{Before: prev.Overall.Compliance, After: cur.Overall.Compliance, GapsBefore: len(prev.Gaps), GapsAfter: len(cur.Gaps),
		Domains: []DomainDelta{}, Improved: []AnswerDelta{}, Worsened: []AnswerDelta{}}
	d.Change = diff(d.Before, d.After)
	before := map[string]*DomainScore{}
	for i := range prev.Frameworks {
		for j := range prev.Frameworks[i].Domains {
			before[prev.Frameworks[i].Key+"|"+prev.Frameworks[i].Domains[j].Key] = &prev.Frameworks[i].Domains[j]
		}
	}
	for fi := range cur.Frameworks {
		f := &cur.Frameworks[fi]
		for dmi := range f.Domains {
			dm := &f.Domains[dmi]
			x := DomainDelta{Framework: f.Key, Domain: dm.Key, Name: dm.Name, After: dm.Compliance}
			if b := before[f.Key+"|"+dm.Key]; b != nil {
				x.Before = b.Compliance
			}
			x.Change = diff(x.Before, x.After)
			d.Domains = append(d.Domains, x)
		}
		prevZones := map[string]*ZoneScore{}
		for pfi := range prev.Frameworks {
			pf := &prev.Frameworks[pfi]
			if pf.Key == f.Key {
				for i := range pf.Zones {
					prevZones[pf.Zones[i].Name] = &pf.Zones[i]
				}
			}
		}
		for zi := range f.Zones {
			z := &f.Zones[zi]
			pz := prevZones[z.Name]
			if pz == nil {
				continue
			}
			for fri := range z.FRs {
				fr := &z.FRs[fri]
				for pfri := range pz.FRs {
					pfr := &pz.FRs[pfri]
					if pfr.FR == fr.FR {
						d.SL = append(d.SL, SLDelta{Zone: z.Name, FR: fr.FR, Before: pfr.SLA, After: fr.SLA})
					}
				}
			}
		}
	}
	for k, c := range curViews {
		p, ok := prevViews[k]
		if !ok || p.Score == nil || c.Score == nil || *p.Score == *c.Score {
			continue
		}
		x := AnswerDelta{Framework: k[:strings.IndexByte(k, '|')], QuestionID: c.Q.ID, Zone: c.Zone, Text: c.Q.Text,
			Before: p.Value, After: c.Value, Change: round2(*c.Score - *p.Score)}
		if x.Change > 0 {
			d.Improved = append(d.Improved, x)
		} else {
			d.Worsened = append(d.Worsened, x)
		}
	}
	order := func(xs []AnswerDelta) {
		sort.Slice(xs, func(i, j int) bool {
			if math.Abs(xs[i].Change) != math.Abs(xs[j].Change) {
				return math.Abs(xs[i].Change) > math.Abs(xs[j].Change)
			}
			return xs[i].Framework+xs[i].QuestionID+xs[i].Zone < xs[j].Framework+xs[j].QuestionID+xs[j].Zone
		})
	}
	order(d.Improved)
	order(d.Worsened)
	return d
}
