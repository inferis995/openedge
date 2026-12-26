package tenantbilling

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// The arithmetic of a statement, free of the database: what a meter
// measured between two readings, its split by band, the allocation of the
// rules among the tenants, the prices and the totals, and the difference
// between an issued statement and a new computation of its period.

// Reading sources.
const (
	SourceManual  = "manual"  // typed in (tenant_meter_readings)
	SourceHistory = "history" // the historian's, at the boundary or read last before it
)

// Reading is a counter's value at a boundary of the period.
type Reading struct {
	At     time.Time `json:"at"`
	Value  float64   `json:"value"`
	Source string    `json:"source"`
}

// Replacement is a meter swapped during the period: the old meter's last
// reading and the new one's first.
type Replacement struct {
	At         time.Time `json:"at"`
	OldFinal   float64   `json:"old_final"`
	NewInitial float64   `json:"new_initial"`

	drop *history.Drop // nobody wrote it down: the history shows it
}

// Consumption methods of a meter.
const (
	ConsReadings = "readings" // end reading minus start reading (replacements and rollovers handled)
	ConsIntegral = "integral" // a power meter's time integral over the period
	ConsEstimate = "estimate" // a reading is missing: the daily average of the period before, times the days
	ConsMissing  = "missing"  // nothing to go on: zero, and the statement says so
)

// Band split sources.
const (
	BandsInterval = "interval" // the historian's buckets, band by band
	BandsHours    = "hours"    // no interval data: in proportion to each band's hours
	BandsNone     = "none"     // a flat tariff (or none): one quantity
)

// MeterResult is what a meter measured over the period, frozen in the
// statement.
type MeterResult struct {
	MeterID      int           `json:"meter_id"`
	Name         string        `json:"name"`
	Code         string        `json:"code,omitempty"`
	Utility      string        `json:"utility"`
	Unit         string        `json:"unit"`
	Multiplier   float64       `json:"multiplier"`
	Start        *Reading      `json:"start,omitempty"`
	End          *Reading      `json:"end,omitempty"`
	Replacements []Replacement `json:"replacements,omitempty"`
	Rollovers    int           `json:"rollovers,omitempty"`
	Resets       int           `json:"resets,omitempty"`
	// Drops are the times the history shows the counter going back without a
	// replacement written down.
	Drops []history.Drop `json:"drops,omitempty"`
	// Coverage is the part, 0 to 1, of the period so far in which the history
	// knows the consumption; nil when it comes from readings typed in.
	Coverage   *float64           `json:"coverage,omitempty"`
	Quantity   float64            `json:"quantity"`
	Method     string             `json:"method"`
	Estimated  bool               `json:"estimated"`
	Note       string             `json:"note,omitempty"`
	ByBand     map[string]float64 `json:"by_band,omitempty"`
	BandSource string             `json:"band_source,omitempty"`

	flag string // what an invoice line made of it has to say
}

// ReadingConsumption is what a counter counted from start to end, through
// the replacements (sorted by time) of the period: each stretch is its own
// meter's growth. A stretch whose end is lower than its start rolled over
// when rolloverAt (the value at which the register goes back to zero) is
// set and the start was within it; otherwise the counter was reset (or
// replaced without a record) and what it shows counts from zero. What it
// counted before that is then not known, unless the history shows when it was.
func ReadingConsumption(start, end float64, repl []Replacement, rolloverAt float64) (q float64, rollovers, resets int) {
	sorted := append([]Replacement(nil), repl...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].At.Before(sorted[j].At) })
	stretch := func(a, b float64) float64 {
		if d := b - a; d >= 0 {
			return d
		}
		if rolloverAt > 0 && a <= rolloverAt && b < rolloverAt {
			rollovers++
			return rolloverAt - a + b
		}
		resets++
		return b
	}
	cur := start
	for i := range sorted {
		r := &sorted[i]
		if r.drop != nil { // what is typed in may be a little ahead of the last sample
			q += max(0, r.OldFinal-cur)
			if r.drop.Rollover {
				rollovers++
			} else {
				resets++
			}
		} else {
			q += stretch(cur, r.OldFinal)
		}
		cur = r.NewInitial
	}
	q += stretch(cur, end)
	return q, rollovers, resets
}

// EstimateFromAverage is the consumption of days at the average of a
// reference stretch (prevQty over prevDays). 0 without a reference.
func EstimateFromAverage(prevQty, prevDays, days float64) float64 {
	if prevDays <= 0 || prevQty < 0 {
		return 0
	}
	return prevQty / prevDays * days
}

// Shares turns a quantity per band into fractions that add up to 1; false
// when there is nothing to divide.
func Shares(byBand map[string]float64) (map[string]float64, bool) {
	total := 0.0
	for _, v := range byBand {
		if v > 0 {
			total += v
		}
	}
	if total <= 0 {
		return nil, false
	}
	out := make(map[string]float64, len(byBand))
	for k, v := range byBand {
		if v > 0 {
			out[k] = v / total
		}
	}
	return out, true
}

// TimeShares is each band's share of the time of the intervals: the split
// of a quantity read only at the period's two ends.
func TimeShares(iv []reports.Interval) map[string]float64 {
	d := map[string]float64{}
	for _, i := range iv {
		d[i.Band] += i.To.Sub(i.From).Seconds()
	}
	s, _ := Shares(d)
	return s
}

// SplitQuantity divides q by the shares (nil: all under the flat band), to a
// millionth: the lines are rounded to thousandths.
func SplitQuantity(q float64, shares map[string]float64) map[string]float64 {
	if len(shares) == 0 {
		return map[string]float64{FlatBand: q}
	}
	out := make(map[string]float64, len(shares))
	for k, s := range shares {
		out[k] = math.Round(q*s*1e6) / 1e6
	}
	return out
}

// ---- allocation ------------------------------------------------------------

// Allocation is a tenant's part of a rule's quantity, band by band.
type Allocation struct {
	TenantID  int                `json:"tenant_id"`
	RuleID    int                `json:"rule_id"`
	Rule      string             `json:"rule"`
	Method    string             `json:"method"`
	Utility   string             `json:"utility"`
	SharePct  float64            `json:"share_pct"`
	ByBand    map[string]float64 `json:"by_band"`
	Quantity  float64            `json:"quantity"`
	Estimated bool               `json:"estimated"`
	// Note is what has to be said of the meters the quantity comes from.
	Note string `json:"note,omitempty"`
}

// RuleQuantity is a rule's formula over the meters, band by band: the sum of
// Plus minus the sum of Minus. A band that comes out negative (sub-meters
// measuring more than the main meter) is zero, with a warning.
func RuleQuantity(r *Rule, meters map[int]*MeterResult) (map[string]float64, bool, []string) {
	out := map[string]float64{}
	estimated := false
	var warn []string
	add := func(ids []int, sign float64) {
		for _, id := range ids {
			m := meters[id]
			if m == nil {
				warn = append(warn, fmt.Sprintf("rule %q: meter %d has no result", r.Name, id))
				continue
			}
			estimated = estimated || m.Estimated
			for b, q := range m.ByBand {
				out[b] += sign * q
			}
		}
	}
	add(r.Plus, 1)
	add(r.Minus, -1)
	for b, q := range out {
		if q < -1e-9 {
			warn = append(warn, fmt.Sprintf("rule %q: the formula is negative in band %s (%.3f): the sub-meters measure more than the main meter; counted as 0", r.Name, b, q))
			out[b] = 0
		} else if q < 0 {
			out[b] = 0
		}
	}
	return out, estimated, warn
}

// ruleNote is what has to be said of a rule's meters.
func ruleNote(r *Rule, meters map[int]*MeterResult) string {
	var out []string
	for _, id := range append(append([]int{}, r.Plus...), r.Minus...) {
		if m := meters[id]; m != nil && m.flag != "" {
			out = append(out, m.Name+": "+m.flag)
		}
	}
	return strings.Join(out, "; ")
}

// Party is a tenant as the allocation sees it: its area on the rule's site.
type Party struct {
	TenantID int
	AreaM2   float64
}

// Allocate divides every rule's quantity among the tenants. Rules by shares
// come first; a rule by consumption then divides in proportion to what the
// tenants were allocated of the same utility by shares (their own meters).
// vacantM2 is the vacant units' area per site.
func Allocate(rules []Rule, meters map[int]*MeterResult, parties map[int][]Party, vacantM2 map[int]float64) ([]Allocation, []string) {
	ordered := append([]Rule(nil), rules...)
	order := map[string]int{MethodShares: 0, MethodArea: 1, MethodConsumption: 2}
	sort.SliceStable(ordered, func(i, j int) bool { return order[ordered[i].Method] < order[ordered[j].Method] })
	var out []Allocation
	var warn []string
	own := map[string]map[int]float64{} // utility → tenant → quantity by shares
	for i := range ordered {
		r := &ordered[i]
		q, est, w := RuleQuantity(r, meters)
		warn = append(warn, w...)
		note := ruleNote(r, meters)
		weights, why := ruleWeights(r, parties[r.SiteID], vacantM2[r.SiteID], own[r.Utility])
		if why != "" {
			warn = append(warn, fmt.Sprintf("rule %q: %s", r.Name, why))
			continue
		}
		tenants := make([]int, 0, len(weights))
		for t := range weights {
			tenants = append(tenants, t)
		}
		sort.Ints(tenants)
		for _, t := range tenants {
			w := weights[t]
			a := Allocation{TenantID: t, RuleID: r.ID, Rule: r.Name, Method: r.Method, Utility: r.Utility, SharePct: w * 100,
				ByBand: map[string]float64{}, Estimated: est, Note: note}
			for b, v := range q {
				a.ByBand[b] = v * w
				a.Quantity += v * w
			}
			if r.Method == MethodShares {
				if own[r.Utility] == nil {
					own[r.Utility] = map[int]float64{}
				}
				own[r.Utility][t] += a.Quantity
			}
			out = append(out, a)
		}
	}
	return out, warn
}

// ruleWeights is each tenant's fraction of a rule; a reason when the rule
// cannot be divided.
func ruleWeights(r *Rule, parties []Party, vacant float64, ownUse map[int]float64) (map[int]float64, string) {
	in := map[int]bool{}
	for _, id := range r.TenantIDs {
		in[id] = true
	}
	eligible := func(id int) bool { return len(in) == 0 || in[id] }
	switch r.Method {
	case MethodShares:
		present := map[int]bool{}
		for _, p := range parties {
			present[p.TenantID] = true
		}
		w := map[int]float64{}
		for _, s := range r.Shares {
			if present[s.TenantID] {
				w[s.TenantID] = s.Pct / 100
			}
		}
		return w, ""
	case MethodArea:
		extra := 0.0
		if r.IncludeVacant && len(in) == 0 {
			extra = vacant
		}
		return proportional(parties, eligible, func(p Party) float64 { return p.AreaM2 }, extra,
			"no tenant has an area: nothing to divide by")
	case MethodConsumption:
		return proportional(parties, eligible, func(p Party) float64 { return ownUse[p.TenantID] }, 0,
			"no tenant has its own consumption of "+r.Utility+" (a rule by shares): nothing to divide by")
	}
	return nil, "unknown method"
}

// proportional is each eligible party's weight over the total (plus extra,
// a share nobody is billed for); why when the total is zero.
func proportional(parties []Party, eligible func(int) bool, weight func(Party) float64, extra float64, why string) (map[int]float64, string) {
	w := map[int]float64{}
	total := extra
	for _, p := range parties {
		if v := weight(p); eligible(p.TenantID) && v > 0 {
			w[p.TenantID] = v
			total += v
		}
	}
	if len(w) == 0 || total <= 0 {
		return nil, why
	}
	for t := range w {
		w[t] /= total
	}
	return w, ""
}

// ---- pricing ---------------------------------------------------------------

// round2 rounds money to the cent, half away from zero.
func round2(v float64) float64 { return math.Round(v*100) / 100 }

// round3 rounds a quantity to three decimals.
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }

// MonthsIn is how many months the days [from, to] (both included) make:
// each calendar month counts by the share of its days in the period, so a
// whole month is exactly 1 and a fixed monthly fee is not distorted by
// months of 28 or 31 days.
func MonthsIn(from, to string) (float64, error) {
	f, err1 := time.Parse("2006-01-02", from)
	t, err2 := time.Parse("2006-01-02", to)
	if err1 != nil || err2 != nil || t.Before(f) {
		return 0, invalid("the period is two days YYYY-MM-DD, the second not before the first")
	}
	months := 0.0
	for d := f; !d.After(t); {
		first := time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, time.UTC)
		next := first.AddDate(0, 1, 0)
		dim := next.Sub(first).Hours() / 24
		last := next.AddDate(0, 0, -1)
		if last.After(t) {
			last = t
		}
		months += (last.Sub(d).Hours()/24 + 1) / dim
		d = next
	}
	return math.Round(months*1e6) / 1e6, nil
}

// PriceInput is what one tenant's lines are priced from.
type PriceInput struct {
	Allocations []Allocation
	// Tariffs by utility (a missing one leaves its lines unpriced, with a
	// warning).
	Tariffs map[string]*Tariff
	Months  float64
	Lang    string
}

// Price makes a tenant's lines: per rule and band, the quantity at the
// band's price (a flat tariff sums the bands into one line), then each
// utility's fixed fee for the period.
func Price(in *PriceInput) ([]Line, []string) {
	var lines []Line
	var warn []string
	used := map[string]bool{}
	for i := range in.Allocations {
		a := &in.Allocations[i]
		used[a.Utility] = true
		t := in.Tariffs[a.Utility]
		u, _ := UtilityByKey(a.Utility)
		if t == nil {
			warn = append(warn, fmt.Sprintf("no tariff for %s: rule %q not priced", a.Utility, a.Rule))
		}
		byBand := a.ByBand
		if t == nil || t.Flat() {
			byBand = map[string]float64{FlatBand: a.Quantity}
		}
		bands := make([]string, 0, len(byBand))
		for b := range byBand {
			bands = append(bands, b)
		}
		sort.Strings(bands) // F1, F2, F3
		for _, b := range bands {
			l := Line{Kind: LineEnergy, Utility: a.Utility, RuleID: a.RuleID, Rule: a.Rule, Method: a.Method, Band: b,
				Quantity: round3(byBand[b]), Unit: u.Unit, SharePct: math.Round(a.SharePct*10000) / 10000, Estimated: a.Estimated, Note: a.Note}
			if t != nil {
				if _, ok := t.Prices[b]; !ok && !t.Flat() {
					warn = append(warn, fmt.Sprintf("tariff %q has no price for band %s", t.Name, b))
				}
				l.Price, l.VATPct = t.Price(b), t.VATPct
				l.Amount = round2(byBand[b] * l.Price)
			}
			lines = append(lines, l)
		}
	}
	for _, u := range Utilities {
		t := in.Tariffs[u.Key]
		if !used[u.Key] || t == nil || t.FixedMonthly <= 0 || in.Months <= 0 {
			continue
		}
		lines = append(lines, Line{Kind: LineFixed, Utility: u.Key, Quantity: in.Months, Unit: word(in.Lang, "mesi", "months"),
			Price: t.FixedMonthly, Amount: round2(t.FixedMonthly * in.Months), VATPct: t.VATPct,
			Text: word(in.Lang, "Quota fissa ", "Fixed fee ") + t.Name})
	}
	return lines, warn
}

// Total sums the lines: the net, then the VAT of each rate on its net.
func Total(lines []Line) Totals {
	byRate := map[float64]float64{}
	var t Totals
	for i := range lines {
		t.Net += lines[i].Amount
		byRate[lines[i].VATPct] += lines[i].Amount
	}
	rates := make([]float64, 0, len(byRate))
	for r := range byRate {
		rates = append(rates, r)
	}
	sort.Float64s(rates)
	t.ByVAT = []VATRow{}
	for _, r := range rates {
		row := VATRow{Pct: r, Net: round2(byRate[r]), VAT: round2(byRate[r] * r / 100)}
		t.VAT += row.VAT
		t.ByVAT = append(t.ByVAT, row)
	}
	t.Net, t.VAT = round2(t.Net), round2(t.VAT)
	t.Total = round2(t.Net + t.VAT)
	return t
}

// Difference is what a note must add to an issued statement's lines to
// make them the new computation's: one line per line that changed, with the
// change in quantity and amount (negative: credited). A line gone from the
// new computation is credited whole.
func Difference(issued, now []Line) []Line {
	old := map[string]Line{}
	var keys []string
	for i := range issued {
		l := issued[i]
		k := l.key()
		if _, ok := old[k]; !ok {
			keys = append(keys, k)
		}
		o := old[k]
		l.Quantity += o.Quantity
		l.Amount += o.Amount
		old[k] = l
	}
	cur := map[string]Line{}
	for i := range now {
		l := now[i]
		k := l.key()
		if _, ok := cur[k]; !ok {
			if _, inOld := old[k]; !inOld {
				keys = append(keys, k)
			}
		}
		c := cur[k]
		l.Quantity += c.Quantity
		l.Amount += c.Amount
		cur[k] = l
	}
	var out []Line
	for _, k := range keys {
		o, hadOld := old[k]
		n, hasNew := cur[k]
		d := n
		if !hasNew {
			d = o
			d.Quantity, d.Amount = -o.Quantity, -o.Amount
		} else if hadOld {
			d.Quantity = round3(n.Quantity - o.Quantity)
			d.Amount = round2(n.Amount - o.Amount)
		}
		if math.Abs(d.Amount) < 0.005 && math.Abs(d.Quantity) < 0.0005 {
			continue
		}
		out = append(out, d)
	}
	return out
}

// NoteKind is the kind of note a set of difference lines makes.
func NoteKind(lines []Line) string {
	if Total(lines).Total < 0 {
		return KindCreditNote
	}
	return KindDebitNote
}

func word(lang, it, en string) string {
	if lang == "en" {
		return en
	}
	return it
}
