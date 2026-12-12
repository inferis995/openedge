package tenantbilling

import (
	"math"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/automation"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func rome(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Rome")
	if err != nil {
		t.Skip("no tzdata")
	}
	return loc
}

func TestReadingConsumption(t *testing.T) {
	at := time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC)
	cases := []struct {
		name              string
		start, end, roll  float64
		repl              []Replacement
		want              float64
		rollovers, resets int
	}{
		{"plain growth", 1000, 1350, 0, nil, 350, 0, 0},
		{"rollover of a six-digit register", 999_900, 150, 1_000_000, nil, 250, 1, 0},
		{"a drop without rollover set is a reset: counted from zero", 5000, 120, 0, nil, 120, 0, 1},
		{"a replacement: old meter to its last reading, new meter from its first", 1000, 40,
			0, []Replacement{{At: at, OldFinal: 1200, NewInitial: 10}}, 230, 0, 0},
		{"two replacements out of order are sorted", 100, 30, 0,
			[]Replacement{{At: at.Add(time.Hour), OldFinal: 25, NewInitial: 0}, {At: at, OldFinal: 150, NewInitial: 5}}, 50 + 20 + 30, 0, 0},
	}
	for _, c := range cases {
		q, ro, re := ReadingConsumption(c.start, c.end, c.repl, c.roll)
		if !near(q, c.want) || ro != c.rollovers || re != c.resets {
			t.Errorf("%s: got %v (rollovers %d, resets %d), want %v (%d, %d)", c.name, q, ro, re, c.want, c.rollovers, c.resets)
		}
	}
	if got := EstimateFromAverage(300, 30, 31); !near(got, 310) {
		t.Errorf("estimate %v, want 310", got)
	}
	if got := EstimateFromAverage(300, 0, 31); got != 0 {
		t.Errorf("estimate without a reference %v, want 0", got)
	}
}

func TestReplacementsPairing(t *testing.T) {
	from := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 1, 0)
	at := from.Add(240 * time.Hour)
	list := []ManualReading{
		{Kind: ReadingReplaceOld, At: from.Add(-time.Hour), Value: 1}, // before the period
		{Kind: ReadingManual, At: at.Add(-time.Hour), Value: 500},
		{Kind: ReadingReplaceOld, At: at, Value: 900},
		{Kind: ReadingReplaceNew, At: at, Value: 3},
	}
	got := Replacements(list, from, to)
	if len(got) != 1 || got[0].OldFinal != 900 || got[0].NewInitial != 3 {
		t.Fatalf("replacements %+v", got)
	}
}

// A virtual meter (main minus the tenants' sub-meters) split by area, the
// sub-meters by shares, and the common heating by consumption ratio.
func TestAllocate(t *testing.T) {
	meters := map[int]*MeterResult{
		1: {MeterID: 1, ByBand: map[string]float64{"F1": 600, "F2": 300, "F3": 100}}, // main
		2: {MeterID: 2, ByBand: map[string]float64{"F1": 300, "F2": 100, "F3": 0}},   // tenant A
		3: {MeterID: 3, ByBand: map[string]float64{"F1": 100, "F2": 100, "F3": 50}},  // tenant B
		4: {MeterID: 4, ByBand: map[string]float64{FlatBand: 90}, Estimated: true},   // heat
	}
	rules := []Rule{
		{ID: 10, Name: "Comuni", Utility: UtilElectricity, SiteID: 1, Plus: []int{1}, Minus: []int{2, 3}, Method: MethodArea, IncludeVacant: true},
		{ID: 11, Name: "A", Utility: UtilElectricity, SiteID: 1, Plus: []int{2}, Method: MethodShares, Shares: []Share{{TenantID: 100, Pct: 100}}},
		{ID: 12, Name: "B", Utility: UtilElectricity, SiteID: 1, Plus: []int{3}, Method: MethodShares, Shares: []Share{{TenantID: 200, Pct: 80}}},
		{ID: 13, Name: "Calore", Utility: UtilElectricity, SiteID: 1, Plus: []int{4}, Method: MethodConsumption},
	}
	parties := map[int][]Party{1: {{TenantID: 100, AreaM2: 300}, {TenantID: 200, AreaM2: 100}}}
	allocs, warn := Allocate(rules, meters, parties, map[int]float64{1: 100})
	if len(warn) != 0 {
		t.Fatalf("warnings %v", warn)
	}
	got := map[[2]int]Allocation{}
	for _, a := range allocs {
		got[[2]int{a.RuleID, a.TenantID}] = a
	}
	// Common areas: 1000 − 400 − 250 = 350, by area over 500 m² with the vacant 100.
	if a := got[[2]int{10, 100}]; !near(a.Quantity, 350*0.6) || !near(a.ByBand["F1"], 200*0.6) || !near(a.SharePct, 60) {
		t.Errorf("common areas A %+v", a)
	}
	if a := got[[2]int{10, 200}]; !near(a.Quantity, 350*0.2) || !near(a.ByBand["F3"], 50*0.2) {
		t.Errorf("common areas B %+v", a)
	}
	if a := got[[2]int{12, 200}]; !near(a.Quantity, 250*0.8) {
		t.Errorf("B's own meter at 80 %%: %+v", a)
	}
	// Heat by consumption ratio of what shares gave each: A 400, B 200.
	if a := got[[2]int{13, 100}]; !near(a.Quantity, 60) || !a.Estimated {
		t.Errorf("heat A %+v", a)
	}
	if a := got[[2]int{13, 200}]; !near(a.Quantity, 30) {
		t.Errorf("heat B %+v", a)
	}

	// Sub-meters measuring more than the main: zero, with a warning.
	meters[2].ByBand["F3"] = 120
	_, warn = Allocate(rules[:1], meters, parties, nil)
	if len(warn) != 1 {
		t.Errorf("a negative band gave %v", warn)
	}
	// Nobody with an area: the rule is not divided, and says why.
	_, warn = Allocate(rules[:1], meters, map[int][]Party{1: {{TenantID: 100}}}, nil)
	if len(warn) == 0 {
		t.Error("an area split without areas gave no warning")
	}
}

func TestRuleValidation(t *testing.T) {
	ok := Rule{Name: "x", SiteID: 1, Utility: UtilWater, Plus: []int{1}, Method: MethodShares, Shares: []Share{{TenantID: 1, Pct: 60}, {TenantID: 2, Pct: 40}}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, r := range map[string]Rule{
		"over 100 %":     {Name: "x", SiteID: 1, Utility: UtilWater, Plus: []int{1}, Method: MethodShares, Shares: []Share{{TenantID: 1, Pct: 60}, {TenantID: 2, Pct: 50}}},
		"meter twice":    {Name: "x", SiteID: 1, Utility: UtilWater, Plus: []int{1}, Minus: []int{1}, Method: MethodArea},
		"no meter":       {Name: "x", SiteID: 1, Utility: UtilWater, Method: MethodArea},
		"unknown method": {Name: "x", SiteID: 1, Utility: UtilWater, Plus: []int{1}, Method: "guess"},
	} {
		if err := r.Validate(); err == nil || !IsValidation(err) {
			t.Errorf("%s accepted: %v", name, err)
		}
	}
}

// F1/F2/F3 on the site's wall clock: a weekday, a Saturday, a national
// holiday, a holiday of the building's own calendar, and the two days the
// clocks change.
func TestBandsWithHolidaysAndDST(t *testing.T) {
	loc := rome(t)
	base := reports.Presets["it-arera-f123"].Calendar
	santAmbrogio := &automation.Calendar{Name: "Milano", Entries: []automation.CalendarEntry{{Kind: automation.EntryYearly, Date: "12-07", Name: "Sant'Ambrogio"}}}
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, loc)
	cal := WithHolidays(&base, santAmbrogio, from, from.AddDate(1, 0, 0))
	if len(base.Holidays.Dates) != 0 {
		t.Fatal("WithHolidays changed the preset")
	}
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{time.Date(2026, 12, 9, 10, 0, 0, 0, loc), "F1"},  // Wednesday morning
		{time.Date(2026, 12, 9, 7, 30, 0, 0, loc), "F2"},  // Wednesday 07:30
		{time.Date(2026, 12, 9, 23, 30, 0, 0, loc), "F3"}, // Wednesday night
		{time.Date(2026, 12, 12, 10, 0, 0, 0, loc), "F2"}, // Saturday
		{time.Date(2026, 12, 13, 10, 0, 0, 0, loc), "F3"}, // Sunday
		{time.Date(2026, 12, 8, 10, 0, 0, 0, loc), "F3"},  // Immacolata (national)
		{time.Date(2026, 12, 7, 10, 0, 0, 0, loc), "F3"},  // Monday, Sant'Ambrogio: the building's calendar
		{time.Date(2026, 4, 6, 10, 0, 0, 0, loc), "F3"},   // Easter Monday
	} {
		if got := BandAt(cal, c.at, loc); got != c.want {
			t.Errorf("%s: %s, want %s", c.at, got, c.want)
		}
	}
	if got := BandAt(&base, time.Date(2026, 12, 7, 10, 0, 0, 0, loc), loc); got != "F1" {
		t.Errorf("without the building's calendar 7 December is F1, got %s", got)
	}
	// The clocks go forward on Sunday 29 March 2026 and back on Sunday 25
	// October: a Monday-to-Sunday week has 167 and 169 hours, and the
	// missing (or extra) hour is in F3 (the night of a Sunday).
	for _, c := range []struct {
		from, to string
		hours    float64
	}{{"2026-03-23", "2026-03-29", 167}, {"2026-10-19", "2026-10-25", 169}} {
		s, e, err := PeriodBounds(c.from, c.to, loc)
		if err != nil {
			t.Fatal(err)
		}
		iv := cal.Split(s, e, loc)
		if got := reports.Duration(iv, "").Hours(); got != c.hours {
			t.Errorf("week %s: %v hours, want %v", c.from, got, c.hours)
		}
		if got := reports.Duration(iv, "F1").Hours(); got != 55 { // 11 h × 5 weekdays
			t.Errorf("week %s: F1 %v hours, want 55", c.from, got)
		}
		if got := reports.Duration(iv, "F2").Hours(); got != 5*5+16 { // 07–08 and 19–23 on weekdays, Saturday 07–23
			t.Errorf("week %s: F2 %v hours", c.from, got)
		}
		shares := TimeShares(iv)
		if !near(shares["F1"]+shares["F2"]+shares["F3"], 1) {
			t.Errorf("time shares %v", shares)
		}
	}
}

//nolint:gocyclo // one period priced, then corrected, step by step
func TestPricingTotalsAndNotes(t *testing.T) {
	tou := &Tariff{Name: "Uffici", Utility: UtilElectricity, Calendar: "it-arera-f123", Prices: map[string]float64{"F1": 0.30, "F2": 0.25, "F3": 0.20},
		FixedMonthly: 15, VATPct: 22}
	water := &Tariff{Name: "Acqua", Utility: UtilWater, Prices: map[string]float64{FlatBand: 2}, VATPct: 10}
	allocs := []Allocation{
		{RuleID: 1, Rule: "A", Method: MethodShares, Utility: UtilElectricity, SharePct: 100, ByBand: map[string]float64{"F1": 100, "F2": 50, "F3": 10}, Quantity: 160},
		{RuleID: 2, Rule: "Acqua", Method: MethodArea, Utility: UtilWater, SharePct: 50, ByBand: map[string]float64{FlatBand: 12.5}, Quantity: 12.5},
	}
	months, err := MonthsIn("2026-02-01", "2026-03-31")
	if err != nil || months != 2 {
		t.Fatalf("two whole months: %v %v", months, err)
	}
	if m, _ := MonthsIn("2026-03-16", "2026-03-31"); !near(m, 16.0/31) {
		t.Errorf("half of March: %v", m)
	}
	lines, warn := Price(&PriceInput{Allocations: allocs, Tariffs: map[string]*Tariff{UtilElectricity: tou, UtilWater: water}, Months: months})
	if len(warn) != 0 {
		t.Fatal(warn)
	}
	// F1, F2, F3, water, fixed fee.
	if len(lines) != 5 || lines[0].Band != "F1" || lines[0].Amount != 30 || lines[3].Amount != 25 || lines[4].Kind != LineFixed || lines[4].Amount != 30 {
		t.Fatalf("lines %+v", lines)
	}
	tot := Total(lines)
	// Electricity 30 + 12.5 + 2 + 30 = 74.5 at 22 %; water 25 at 10 %.
	if tot.Net != 99.5 || tot.VAT != round2(74.5*0.22)+2.5 || tot.Total != round2(99.5+tot.VAT) || len(tot.ByVAT) != 2 {
		t.Errorf("totals %+v", tot)
	}

	// The same period computed again with a corrected reading: F1 down by
	// 20 kWh, the water unchanged.
	allocs[0].ByBand["F1"] = 80
	again, _ := Price(&PriceInput{Allocations: allocs, Tariffs: map[string]*Tariff{UtilElectricity: tou, UtilWater: water}, Months: months})
	diff := Difference(lines, again)
	if len(diff) != 1 || diff[0].Band != "F1" || diff[0].Quantity != -20 || diff[0].Amount != -6 {
		t.Fatalf("difference %+v", diff)
	}
	if NoteKind(diff) != KindCreditNote {
		t.Error("a lower total is a credit note")
	}
	// Issued + credit note = the new computation.
	if Total(append(append([]Line{}, lines...), diff...)).Total != Total(again).Total {
		t.Error("statement plus note is not the new total")
	}
	if Difference(lines, lines) != nil {
		t.Error("no change gave a difference")
	}
	// A rule gone from the new computation is credited whole.
	gone := Difference(lines, again[:3])
	var credited float64
	for _, l := range gone {
		credited += l.Amount
	}
	if !near(credited, -6-25-30) {
		t.Errorf("removed lines credited %v", credited)
	}
	if NoteKind([]Line{{Amount: 5, VATPct: 22}}) != KindDebitNote {
		t.Error("a higher total is a debit note")
	}
}

func TestPeriodOf(t *testing.T) {
	for _, c := range []struct{ cycle, day, from, to string }{
		{CycleMonthly, "2026-02-14", "2026-02-01", "2026-02-28"},
		{CycleBimonthly, "2026-04-30", "2026-03-01", "2026-04-30"},
		{CycleQuarterly, "2026-12-12", "2026-10-01", "2026-12-31"},
	} {
		f, to, err := PeriodOf(c.cycle, c.day)
		if err != nil || f != c.from || to != c.to {
			t.Errorf("%s %s: %s–%s %v", c.cycle, c.day, f, to, err)
		}
	}
}
