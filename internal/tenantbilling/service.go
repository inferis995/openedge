package tenantbilling

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/automation"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// Service computes statements from the database: the meters' readings and
// interval data, the rules, the tariffs, the tenants.
type Service struct {
	Store   *Store
	Reports *reports.Store
	// Now is the clock (time.Now when nil): nothing is known after it.
	Now func() time.Time
}

func (sv *Service) now() time.Time {
	if sv.Now != nil {
		return sv.Now()
	}
	return time.Now()
}

// NewService builds a service on a database.
func NewService(db *sql.DB) *Service {
	return &Service{Store: &Store{DB: db}, Reports: &reports.Store{DB: db}}
}

// ComputeRequest is a period of a site to compute.
type ComputeRequest struct {
	SiteID int    `json:"site_id"`
	From   string `json:"from"`
	To     string `json:"to"`
	// TenantIDs: only these tenants (empty: every tenant of the site whose
	// contract overlaps the period).
	TenantIDs []int  `json:"tenant_ids"`
	Lang      string `json:"lang"`
	By        string `json:"-"`
}

// Zone is a site's time zone (the report settings, the site's, the
// organization's, else the server's).
func (sv *Service) Zone(ctx context.Context, org, site int) *time.Location {
	rset, _ := sv.Reports.GetSettings(ctx, org) // the defaults when it cannot be read
	loc, err := rset.ZoneOr("", site, orgzone.Load(ctx, sv.Store.DB, org).Names(site)...)
	if err != nil || loc == nil {
		return reports.ServerZone()
	}
	return loc
}

// calc is what one computation shares.
type calc struct {
	org        int
	req        *ComputeRequest
	loc        *time.Location
	start, end time.Time
	tariffs    map[string]*Tariff
	upTo       time.Time                     // the end, or now when the period is not over
	intervals  map[string][]reports.Interval // per utility: nil for a flat tariff
	warnings   []string
}

// Compute works out the statements of a site's tenants for a period,
// without storing them (a preview, or the drafts the caller saves).
func (sv *Service) Compute(ctx context.Context, org int, req *ComputeRequest) ([]Statement, error) {
	if err := sv.Store.siteOfOrg(ctx, org, req.SiteID); err != nil {
		return nil, err
	}
	c := &calc{org: org, req: req, loc: sv.Zone(ctx, org, req.SiteID), tariffs: map[string]*Tariff{}, intervals: map[string][]reports.Interval{}}
	var err error
	if c.start, c.end, err = PeriodBounds(req.From, req.To, c.loc); err != nil {
		return nil, err
	}
	if c.end.Sub(c.start) > 400*24*time.Hour {
		return nil, invalid("a period is at most 400 days")
	}
	c.upTo = c.end
	if now := sv.now(); now.Before(c.end) {
		c.upTo = now
		c.warnings = append(c.warnings, word(req.Lang, "il periodo non è finito: i consumi sono quelli fino al ", "the period is not over: the consumption is up to ")+
			now.In(c.loc).Format("02/01/2006 15:04"))
	}
	tenants, parties, vacant, err := sv.parties(ctx, org, req)
	if err != nil {
		return nil, err
	}
	rules, err := sv.Store.ListRules(ctx, org, req.SiteID)
	if err != nil {
		return nil, err
	}
	enabled := rules[:0]
	for i := range rules {
		if rules[i].Enabled {
			enabled = append(enabled, rules[i])
		}
	}
	if err = sv.loadTariffs(ctx, c, enabled); err != nil {
		return nil, err
	}
	meters, err := sv.measure(ctx, c, enabled)
	if err != nil {
		return nil, err
	}
	allocs, warn := Allocate(enabled, meters, map[int][]Party{req.SiteID: parties}, map[int]float64{req.SiteID: vacant})
	c.warnings = append(c.warnings, warn...)
	months, err := MonthsIn(req.From, req.To)
	if err != nil {
		return nil, err
	}
	out := make([]Statement, 0, len(tenants))
	for i := range tenants {
		out = append(out, sv.statementOf(c, &tenants[i], allocs, meters, enabled, months))
	}
	return out, nil
}

// parties are the site's tenants in the period (those asked for) with
// their area, and the vacant area.
func (sv *Service) parties(ctx context.Context, org int, req *ComputeRequest) ([]Tenant, []Party, float64, error) {
	all, err := sv.Store.ListTenants(ctx, org, req.SiteID)
	if err != nil {
		return nil, nil, 0, err
	}
	units, err := sv.Store.ListUnits(ctx, org, req.SiteID)
	if err != nil {
		return nil, nil, 0, err
	}
	want := map[int]bool{}
	for _, id := range req.TenantIDs {
		want[id] = true
	}
	var tenants []Tenant
	var parties []Party
	in := map[int]bool{}
	for i := range all {
		t := &all[i]
		if ok, _ := t.Overlaps(req.From, req.To); !ok || !t.Active {
			continue
		}
		in[t.ID] = true
		parties = append(parties, Party{TenantID: t.ID, AreaM2: t.AreaM2})
		if len(want) == 0 || want[t.ID] {
			tenants = append(tenants, *t)
		}
	}
	vacant := 0.0
	for _, u := range units {
		if u.TenantID == nil || !in[*u.TenantID] {
			vacant += u.AreaM2
		}
	}
	return tenants, parties, vacant, nil
}

// loadTariffs picks each utility's tariff at the period's start and cuts
// the period into its bands.
func (sv *Service) loadTariffs(ctx context.Context, c *calc, rules []Rule) error {
	list, err := sv.Store.ListTariffs(ctx, c.org)
	if err != nil {
		return err
	}
	for i := range rules {
		u := rules[i].Utility
		if _, done := c.tariffs[u]; done {
			continue
		}
		t := PickTariff(list, u, c.req.SiteID, c.req.From)
		c.tariffs[u] = t
		if t == nil || t.Flat() {
			continue
		}
		if t.ValidTo != "" && t.ValidTo < c.req.To {
			c.warnings = append(c.warnings, fmt.Sprintf("tariff %q ends on %s, before the period: its prices are used for the whole period", t.Name, t.ValidTo))
		}
		cal, err := sv.Reports.ResolveCalendar(ctx, c.org, t.Calendar)
		if err != nil || cal == nil {
			return invalid("tariff %q: calendar %q not found", t.Name, t.Calendar)
		}
		var hol *automation.Calendar
		if t.HolidayCalendarID != nil {
			if hol, err = (&automation.Store{DB: sv.Store.DB}).GetCalendar(ctx, c.org, *t.HolidayCalendarID); err != nil {
				c.warnings = append(c.warnings, fmt.Sprintf("tariff %q: holiday calendar %d not found, its days are not holidays", t.Name, *t.HolidayCalendarID))
				hol = nil
			}
		}
		c.intervals[u] = WithHolidays(cal, hol, c.start, c.end).Split(c.start, c.end, c.loc)
	}
	return nil
}

// measure works out what every meter the rules name measured.
func (sv *Service) measure(ctx context.Context, c *calc, rules []Rule) (map[int]*MeterResult, error) {
	list, err := sv.Store.ListMeters(ctx, c.org, c.req.SiteID)
	if err != nil {
		return nil, err
	}
	byID := map[int]*BillingMeter{}
	for i := range list {
		byID[list[i].MeterID] = &list[i]
	}
	out := map[int]*MeterResult{}
	for i := range rules {
		r := &rules[i]
		for _, id := range append(append([]int{}, r.Plus...), r.Minus...) {
			m := byID[id]
			if m == nil {
				c.warnings = append(c.warnings, fmt.Sprintf("rule %q: meter %d is not on the site any more", r.Name, id))
				continue
			}
			if m.Utility != r.Utility {
				c.warnings = append(c.warnings, fmt.Sprintf("rule %q (%s) uses meter %q of %s", r.Name, r.Utility, m.Name, m.Utility))
			}
			if out[id] != nil {
				continue
			}
			res, err := sv.meterResult(ctx, c, m)
			if err != nil {
				return nil, err
			}
			out[id] = res
		}
	}
	return out, nil
}

// statementOf is one tenant's statement from the allocations.
func (sv *Service) statementOf(c *calc, t *Tenant, allocs []Allocation, meters map[int]*MeterResult, rules []Rule, months float64) Statement {
	var mine []Allocation
	ruleIDs := map[int]bool{}
	for i := range allocs {
		if allocs[i].TenantID == t.ID {
			mine = append(mine, allocs[i])
			ruleIDs[allocs[i].RuleID] = true
		}
	}
	lines, warn := Price(&PriceInput{Allocations: mine, Tariffs: c.tariffs, Months: months, Lang: c.req.Lang})
	if lines == nil {
		lines = []Line{}
	}
	st := Statement{OrgID: c.org, SiteID: c.req.SiteID, TenantID: t.ID, TenantName: t.Name, Kind: KindStatement, Status: StatusDraft,
		PeriodFrom: c.req.From, PeriodTo: c.req.To, Currency: "EUR", Tenant: *t, Lines: lines, Totals: Total(lines),
		Warnings: []string{}, CreatedBy: c.req.By, CreatedAt: sv.now(), Zone: c.loc.String()}
	for _, tr := range c.tariffs {
		if tr != nil && tr.Currency != "" {
			st.Currency = tr.Currency
			break
		}
	}
	seen := map[int]bool{}
	for i := range rules {
		if !ruleIDs[rules[i].ID] {
			continue
		}
		for _, id := range append(append([]int{}, rules[i].Plus...), rules[i].Minus...) {
			if m := meters[id]; m != nil && !seen[id] {
				seen[id] = true
				st.Meters = append(st.Meters, *m)
				st.Estimated = st.Estimated || m.Estimated
				if m.incomplete() {
					st.Warnings = append(st.Warnings, reports.CoverageNote(m.Name, *m.Coverage, c.req.Lang))
				}
			}
		}
	}
	sort.Slice(st.Meters, func(i, j int) bool { return st.Meters[i].Name < st.Meters[j].Name })
	if st.Meters == nil {
		st.Meters = []MeterResult{}
	}
	if _, whole := t.Overlaps(c.req.From, c.req.To); !whole {
		st.Warnings = append(st.Warnings, "the tenant's contract covers only part of the period: the shares are not prorated")
	}
	for _, w := range append(append([]string{}, c.warnings...), warn...) {
		if relevant(w, mine) {
			st.Warnings = append(st.Warnings, w)
		}
	}
	if len(mine) == 0 {
		st.Warnings = append(st.Warnings, "no rule allocates anything to this tenant")
	}
	return st
}

// relevant says whether a warning concerns one of the tenant's rules (or
// none in particular).
func relevant(w string, mine []Allocation) bool {
	if !strings.HasPrefix(w, "rule \"") {
		return true
	}
	for i := range mine {
		if strings.HasPrefix(w, "rule "+strconv.Quote(mine[i].Rule)) {
			return true
		}
	}
	return false
}

// Generate computes and stores the drafts of a period; tenants whose
// statement is issued already are skipped (named in the result).
func (sv *Service) Generate(ctx context.Context, org int, req *ComputeRequest) ([]Statement, []string, error) {
	list, err := sv.Compute(ctx, org, req)
	if err != nil {
		return nil, nil, err
	}
	var out []Statement
	var skipped []string
	for i := range list {
		st, err := sv.Store.SaveDraft(ctx, org, &list[i])
		if errors.Is(err, ErrLocked) {
			skipped = append(skipped, list[i].TenantName)
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		out = append(out, *st)
	}
	if out == nil {
		out = []Statement{}
	}
	return out, skipped, nil
}

// Recompute computes a draft again (readings added, a rule changed).
func (sv *Service) Recompute(ctx context.Context, org, id int, by, lang string) (*Statement, error) {
	st, err := sv.Store.GetStatement(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if st.Status == StatusIssued {
		return nil, ErrLocked
	}
	if st.Kind != KindStatement {
		return nil, invalid("a note is not recomputed: delete it and make it again")
	}
	list, err := sv.Compute(ctx, org, &ComputeRequest{SiteID: st.SiteID, From: st.PeriodFrom, To: st.PeriodTo, TenantIDs: []int{st.TenantID}, Lang: lang, By: by})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, invalid("the tenant is no longer active in the period")
	}
	list[0].Notes = st.Notes
	return sv.Store.SaveDraft(ctx, org, &list[0])
}

// CorrectRequest is a note on an issued statement: the difference with a
// new computation of its period, and adjustments typed by hand.
type CorrectRequest struct {
	Adjustments []Line `json:"adjustments"`
	// NoRecompute leaves the computation out: the note is the adjustments
	// alone.
	NoRecompute bool   `json:"no_recompute"`
	Notes       string `json:"notes"`
	Lang        string `json:"lang"`
}

// Correct makes the draft note that brings an issued statement (and the
// notes already issued on it) to what its period computes now, plus the
// adjustments: a credit note when the total goes down, a debit note when
// it goes up.
func (sv *Service) Correct(ctx context.Context, org, id int, req *CorrectRequest, by string) (*Statement, error) {
	ref, err := sv.Store.GetStatement(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if ref.Status != StatusIssued || ref.Kind != KindStatement {
		return nil, invalid("only an issued statement is corrected with a note (a draft is recomputed)")
	}
	notes, err := sv.Store.Notes(ctx, org, id)
	if err != nil {
		return nil, err
	}
	base := append([]Line{}, ref.Lines...)
	for i := range notes {
		if notes[i].Status == StatusIssued {
			base = append(base, notes[i].Lines...)
		}
	}
	var diff []Line
	var meters []MeterResult
	var warnings []string
	estimated := false
	if !req.NoRecompute {
		list, err := sv.Compute(ctx, org, &ComputeRequest{SiteID: ref.SiteID, From: ref.PeriodFrom, To: ref.PeriodTo, TenantIDs: []int{ref.TenantID},
			Lang: req.Lang, By: by})
		if err != nil {
			return nil, err
		}
		var now []Line
		if len(list) > 0 {
			now, meters, warnings, estimated = list[0].Lines, list[0].Meters, list[0].Warnings, list[0].Estimated
		}
		diff = Difference(base, now)
	}
	for i := range req.Adjustments {
		a := req.Adjustments[i]
		a.Kind = LineAdjustment
		a.Amount = round2(a.Amount)
		if a.Text == "" || len(a.Text) > 500 || a.VATPct < 0 || a.VATPct > 100 {
			return nil, invalid("an adjustment needs a text (at most 500 characters) and a VAT of 0 to 100 %%")
		}
		diff = append(diff, a)
	}
	if len(diff) == 0 {
		return nil, invalid("nothing to correct: the period computes as issued")
	}
	if meters == nil {
		meters = []MeterResult{}
	}
	if warnings == nil {
		warnings = []string{}
	}
	note := &Statement{Kind: NoteKind(diff), RefID: &ref.ID, Tenant: ref.Tenant, Lines: diff, Totals: Total(diff), Meters: meters,
		Warnings: warnings, Estimated: estimated, Notes: req.Notes, CreatedBy: by}
	return sv.Store.SaveNote(ctx, org, note)
}
