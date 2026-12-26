// Package tenantbilling is the tenant energy billing of the Energia pack
// (module tenant_billing, docs/modules/TENANT_BILLING.md): the consumption of
// a building's meters allocated to its tenants ("ripartizione consumi") and
// priced into statements ("rendiconti di addebito").
//
// It is built on the platform's own blocks and adds only what allocation
// needs:
//
//   - the meters are the Energia pack's (internal/energy): their tag, mode,
//     multiplier, site and carrier; this package adds the billing utility,
//     the counter's rollover value, manual readings and meter replacements;
//   - the bands are the report calendars (internal/reports: the ARERA
//     F1/F2/F3 preset or one of the organization's), with the holidays of an
//     automation calendar (internal/automation) added when a tariff names one;
//   - the PDF is the reports engine's.
//
// A statement is an allocation tool, NOT a fiscal document: it is not an
// electronic invoice (FatturaPA / SdI are out of scope). Once issued, its
// readings, quantities and amounts are frozen; a correction is a credit or a
// debit note that refers to it.
package tenantbilling

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// Utility keys: what a statement line bills.
const (
	UtilElectricity = "electricity"
	UtilThermal     = "thermal"
	UtilCooling     = "cooling"
	UtilWater       = "water"
	UtilGas         = "gas"
)

// Utility is a billed utility with its unit.
type Utility struct {
	Key  string `json:"key"`
	It   string `json:"it"`
	En   string `json:"en"`
	Unit string `json:"unit"`
}

// Utilities in display order.
var Utilities = []Utility{
	{Key: UtilElectricity, It: "Energia elettrica", En: "Electricity", Unit: "kWh"},
	{Key: UtilThermal, It: "Energia termica", En: "Heating", Unit: "kWh"},
	{Key: UtilCooling, It: "Energia frigorifera", En: "Cooling", Unit: "kWh"},
	{Key: UtilWater, It: "Acqua", En: "Water", Unit: "m³"},
	{Key: UtilGas, It: "Gas", En: "Gas", Unit: "Sm³"},
}

// UtilityByKey finds a utility.
func UtilityByKey(k string) (Utility, bool) {
	for _, u := range Utilities {
		if u.Key == k {
			return u, true
		}
	}
	return Utility{}, false
}

// UtilityOfCarrier is the utility a meter of an energy carrier bills by
// default (a heat meter of a chilled-water circuit is set to cooling).
func UtilityOfCarrier(carrier string) string {
	switch carrier {
	case "electricity":
		return UtilElectricity
	case "heat", "steam":
		return UtilThermal
	case "natural_gas":
		return UtilGas
	case "water":
		return UtilWater
	}
	return ""
}

// Errors.
var (
	ErrNotFound = errors.New("not found")
	// ErrLocked is a change to an issued statement (409).
	ErrLocked = errors.New("the statement is issued: its readings and amounts are frozen; correct it with a credit or debit note")
)

// ValidationError is a request the store refuses (400).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...interface{}) error {
	return &ValidationError{Msg: fmt.Sprintf(format, a...)}
}

// IsValidation says whether err is a ValidationError.
func IsValidation(err error) bool {
	var v *ValidationError
	return errors.As(err, &v)
}

// ---- tenants and units -----------------------------------------------------

// Billing cycles.
const (
	CycleMonthly   = "monthly"
	CycleBimonthly = "bimonthly"
	CycleQuarterly = "quarterly"
	CycleCustom    = "custom"
)

// Tenant is a tenant of a site.
type Tenant struct {
	ID           int    `json:"id"`
	OrgID        int    `json:"org_id"`
	SiteID       int    `json:"site_id"`
	Name         string `json:"name"`
	VATNumber    string `json:"vat_number"`
	FiscalCode   string `json:"fiscal_code"`
	ContactName  string `json:"contact_name"`
	Email        string `json:"email"`
	Phone        string `json:"phone"`
	Address      string `json:"address"`
	ContractFrom string `json:"contract_from"` // YYYY-MM-DD, empty: open
	ContractTo   string `json:"contract_to"`   // YYYY-MM-DD included, empty: open
	BillingCycle string `json:"billing_cycle"`
	Notes        string `json:"notes"`
	Active       bool   `json:"active"`
	// AreaM2 is the area of its units (filled by the store).
	AreaM2 float64 `json:"area_m2"`
}

// Validate checks and tidies a tenant.
func (t *Tenant) Validate() error {
	t.Name = strings.TrimSpace(t.Name)
	t.VATNumber = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(t.VATNumber), " ", ""))
	t.FiscalCode = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(t.FiscalCode), " ", ""))
	if t.Name == "" || len(t.Name) > 200 {
		return invalid("a tenant needs a name of 1 to 200 characters")
	}
	if t.SiteID <= 0 {
		return invalid("choose the tenant's site")
	}
	if len(t.VATNumber) > 32 || len(t.FiscalCode) > 32 || len(t.ContactName) > 200 || len(t.Email) > 200 ||
		len(t.Phone) > 64 || len(t.Address) > 500 || len(t.Notes) > 4000 {
		return invalid("a field of the tenant is too long")
	}
	if t.BillingCycle == "" {
		t.BillingCycle = CycleMonthly
	}
	switch t.BillingCycle {
	case CycleMonthly, CycleBimonthly, CycleQuarterly, CycleCustom:
	default:
		return invalid("billing_cycle is monthly, bimonthly, quarterly or custom")
	}
	return checkDates(t.ContractFrom, t.ContractTo, "contract")
}

// Overlaps says whether the tenant's contract overlaps the days [from, to]
// (both included, YYYY-MM-DD), and whether it covers them whole.
func (t *Tenant) Overlaps(from, to string) (overlaps, whole bool) {
	if t.ContractFrom != "" && t.ContractFrom > to {
		return false, false
	}
	if t.ContractTo != "" && t.ContractTo < from {
		return false, false
	}
	whole = (t.ContractFrom == "" || t.ContractFrom <= from) && (t.ContractTo == "" || t.ContractTo >= to)
	return true, whole
}

// Unit is a leased space (unità immobiliare): its area is what an
// allocation by area divides by. A unit without a tenant is vacant.
type Unit struct {
	ID       int     `json:"id"`
	OrgID    int     `json:"org_id"`
	SiteID   int     `json:"site_id"`
	TenantID *int    `json:"tenant_id"`
	Name     string  `json:"name"`
	Floor    string  `json:"floor"`
	AreaM2   float64 `json:"area_m2"`
	Notes    string  `json:"notes"`
}

// Validate checks a unit.
func (u *Unit) Validate() error {
	u.Name = strings.TrimSpace(u.Name)
	if u.Name == "" || len(u.Name) > 120 || len(u.Floor) > 32 || len(u.Notes) > 2000 {
		return invalid("a unit needs a name of 1 to 120 characters")
	}
	if u.SiteID <= 0 {
		return invalid("choose the unit's site")
	}
	if math.IsNaN(u.AreaM2) || u.AreaM2 < 0 || u.AreaM2 > 1e7 {
		return invalid("area_m2 must be 0 or more")
	}
	return nil
}

// ---- meters and readings ----------------------------------------------------

// MeterOptions is what billing adds to an energy meter.
type MeterOptions struct {
	MeterID int    `json:"meter_id"`
	OrgID   int    `json:"org_id"`
	Utility string `json:"utility"`
	// RolloverAt is the value at which the counter's register goes back to
	// zero (1000000 for six digits): a lower reading after a higher one is a
	// rollover, not a reset. nil: a lower reading is a reset (or a
	// replacement nobody recorded) and the new reading counts from zero.
	RolloverAt *float64 `json:"rollover_at"`
}

// Validate checks the options.
func (o *MeterOptions) Validate() error {
	if _, ok := UtilityByKey(o.Utility); !ok {
		return invalid("unknown utility %q", o.Utility)
	}
	if o.RolloverAt != nil && (*o.RolloverAt <= 0 || math.IsNaN(*o.RolloverAt) || *o.RolloverAt > 1e15) {
		return invalid("rollover_at must be greater than zero")
	}
	return nil
}

// Reading kinds.
const (
	ReadingManual     = "reading"     // read on site
	ReadingReplaceOld = "replace_old" // the old meter's last reading, when it was taken away
	ReadingReplaceNew = "replace_new" // the new meter's first reading, when it was fitted
)

// ManualReading is a reading typed in: read on site, or one of the two of
// a meter replacement.
type ManualReading struct {
	ID      int       `json:"id"`
	OrgID   int       `json:"org_id"`
	MeterID int       `json:"meter_id"`
	At      time.Time `json:"at"`
	Value   float64   `json:"value"`
	Kind    string    `json:"kind"`
	Note    string    `json:"note"`
	By      string    `json:"by"`
}

// Validate checks a reading.
func (r *ManualReading) Validate() error {
	if r.Kind == "" {
		r.Kind = ReadingManual
	}
	switch r.Kind {
	case ReadingManual, ReadingReplaceOld, ReadingReplaceNew:
	default:
		return invalid("kind is reading, replace_old or replace_new")
	}
	if r.MeterID <= 0 || r.At.IsZero() {
		return invalid("a reading needs its meter and its time")
	}
	if math.IsNaN(r.Value) || math.IsInf(r.Value, 0) || r.Value < 0 {
		return invalid("a reading is a number of 0 or more")
	}
	if len(r.Note) > 1000 {
		return invalid("the note is at most 1000 characters")
	}
	return nil
}

// ---- allocation rules ------------------------------------------------------

// Allocation methods: how a rule's quantity is divided among tenants.
const (
	MethodShares      = "shares"      // fixed percentages per tenant
	MethodArea        = "area"        // by the area (m²) of the tenants' units
	MethodConsumption = "consumption" // by the tenants' own metered consumption of the utility
)

// Share is a tenant's percentage of a rule.
type Share struct {
	TenantID int     `json:"tenant_id"`
	Pct      float64 `json:"pct"`
}

// Rule allocates a quantity to tenants. The quantity is a formula of
// meters: the sum of Plus minus the sum of Minus ("virtual meter": the main
// meter minus the tenants' sub-meters is the common areas' consumption).
type Rule struct {
	ID      int     `json:"id"`
	OrgID   int     `json:"org_id"`
	SiteID  int     `json:"site_id"`
	Name    string  `json:"name"`
	Utility string  `json:"utility"`
	Plus    []int   `json:"plus"`
	Minus   []int   `json:"minus"`
	Method  string  `json:"method"`
	Shares  []Share `json:"shares"`
	// TenantIDs restricts an area or consumption split to these tenants
	// (empty: every tenant of the site in the period).
	TenantIDs []int `json:"tenant_ids"`
	// IncludeVacant counts the vacant units in an area split: their share
	// stays with the owner (not billed).
	IncludeVacant bool   `json:"include_vacant"`
	Enabled       bool   `json:"enabled"`
	Notes         string `json:"notes"`
}

// Validate checks a rule alone (that its meters and tenants are the
// organization's is the store's check).
func (r *Rule) Validate() error {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" || len(r.Name) > 120 || len(r.Notes) > 2000 {
		return invalid("a rule needs a name of 1 to 120 characters")
	}
	if r.SiteID <= 0 {
		return invalid("choose the rule's site")
	}
	if _, ok := UtilityByKey(r.Utility); !ok {
		return invalid("unknown utility %q", r.Utility)
	}
	if len(r.Plus) == 0 {
		return invalid("a rule needs at least one meter to add")
	}
	if len(r.Plus)+len(r.Minus) > 200 {
		return invalid("at most 200 meters in a rule")
	}
	seen := map[int]bool{}
	for _, id := range append(append([]int{}, r.Plus...), r.Minus...) {
		if id <= 0 || seen[id] {
			return invalid("a meter appears twice in the rule")
		}
		seen[id] = true
	}
	if r.Shares == nil {
		r.Shares = []Share{}
	}
	if r.TenantIDs == nil {
		r.TenantIDs = []int{}
	}
	switch r.Method {
	case MethodShares:
		return r.validateShares()
	case MethodArea, MethodConsumption:
		r.Shares = []Share{}
	default:
		return invalid("method is shares, area or consumption")
	}
	return nil
}

func (r *Rule) validateShares() error {
	if len(r.Shares) == 0 {
		return invalid("a rule by shares needs at least one tenant's share")
	}
	total := 0.0
	seen := map[int]bool{}
	for _, s := range r.Shares {
		if s.TenantID <= 0 || seen[s.TenantID] {
			return invalid("a tenant appears twice in the shares")
		}
		seen[s.TenantID] = true
		if math.IsNaN(s.Pct) || s.Pct <= 0 || s.Pct > 100 {
			return invalid("a share is more than 0 and at most 100 %%")
		}
		total += s.Pct
	}
	if total > 100+1e-6 {
		return invalid("the shares add up to %.4g %%, more than 100 %%", total)
	}
	return nil
}

// ---- tariffs ---------------------------------------------------------------

// FlatBand is the band key of a flat tariff.
const FlatBand = "flat"

// Tariff prices a utility for tenants: per band of a calendar (time of use:
// F1/F2/F3), or flat; a fixed fee per month; VAT.
type Tariff struct {
	ID     int    `json:"id"`
	OrgID  int    `json:"org_id"`
	SiteID *int   `json:"site_id"` // nil: every site
	Name   string `json:"name"`
	// Utility is the utility it prices.
	Utility string `json:"utility"`
	// Calendar is a report calendar ("it-arera-f123", "calendar:<id>"); empty
	// for a flat tariff.
	Calendar string `json:"calendar"`
	// HolidayCalendarID adds an automation calendar's days to the band
	// calendar's holidays (a local patron saint, a closure).
	HolidayCalendarID *int `json:"holiday_calendar_id"`
	// Prices per unit by band key ("flat" for a flat tariff).
	Prices       map[string]float64 `json:"prices"`
	FixedMonthly float64            `json:"fixed_monthly"`
	VATPct       float64            `json:"vat_pct"`
	ValidFrom    string             `json:"valid_from"`
	ValidTo      string             `json:"valid_to"`
	Currency     string             `json:"currency"`
}

// Flat says whether the tariff has one price whatever the time.
func (t *Tariff) Flat() bool { return t.Calendar == "" }

// Validate checks a tariff alone.
func (t *Tariff) Validate() error {
	t.Name = strings.TrimSpace(t.Name)
	if t.Currency == "" {
		t.Currency = "EUR"
	}
	if t.Name == "" || len(t.Name) > 120 || len(t.Currency) > 8 {
		return invalid("a tariff needs a name of 1 to 120 characters")
	}
	if _, ok := UtilityByKey(t.Utility); !ok {
		return invalid("unknown utility %q", t.Utility)
	}
	if err := t.validatePrices(); err != nil {
		return err
	}
	return checkDates(t.ValidFrom, t.ValidTo, "validity")
}

// validatePrices checks the prices, the fixed fee and the VAT.
func (t *Tariff) validatePrices() error {
	if len(t.Prices) == 0 || len(t.Prices) > 12 {
		return invalid("give 1 to 12 prices")
	}
	if t.Flat() {
		if _, ok := t.Prices[FlatBand]; !ok || len(t.Prices) != 1 {
			return invalid("a flat tariff has one price, under the key %q", FlatBand)
		}
	}
	for k, v := range t.Prices {
		if k == "" || len(k) > 32 || math.IsNaN(v) || v < 0 || v > 1e5 {
			return invalid("price of band %q out of range", k)
		}
	}
	if math.IsNaN(t.FixedMonthly) || t.FixedMonthly < 0 || t.FixedMonthly > 1e7 {
		return invalid("fixed_monthly must be 0 or more")
	}
	if math.IsNaN(t.VATPct) || t.VATPct < 0 || t.VATPct > 100 {
		return invalid("vat_pct is 0 to 100")
	}
	return nil
}

// Price is the price of one unit consumed in a band.
func (t *Tariff) Price(band string) float64 {
	if t.Flat() {
		return t.Prices[FlatBand]
	}
	return t.Prices[band]
}

// ValidOn says whether the tariff applies on a day (YYYY-MM-DD).
func (t *Tariff) ValidOn(day string) bool {
	return (t.ValidFrom == "" || day >= t.ValidFrom) && (t.ValidTo == "" || day <= t.ValidTo)
}

// PickTariff is the tariff of a utility on a site on a day: the site's own
// before the organization's, then the one that started last.
func PickTariff(list []Tariff, utility string, siteID int, day string) *Tariff {
	var best *Tariff
	better := func(a, b *Tariff) bool { // a better than b
		if (a.SiteID != nil) != (b.SiteID != nil) {
			return a.SiteID != nil
		}
		if a.ValidFrom != b.ValidFrom {
			return a.ValidFrom > b.ValidFrom
		}
		return a.ID > b.ID
	}
	for i := range list {
		t := &list[i]
		if t.Utility != utility || !t.ValidOn(day) || (t.SiteID != nil && *t.SiteID != siteID) {
			continue
		}
		if best == nil || better(t, best) {
			best = t
		}
	}
	return best
}

func checkDates(from, to, what string) error {
	var f, t time.Time
	var err error
	if from != "" {
		if f, err = time.Parse("2006-01-02", from); err != nil {
			return invalid("%s start is YYYY-MM-DD", what)
		}
	}
	if to != "" {
		if t, err = time.Parse("2006-01-02", to); err != nil {
			return invalid("%s end is YYYY-MM-DD", what)
		}
	}
	if !f.IsZero() && !t.IsZero() && t.Before(f) {
		return invalid("the %s ends before it starts", what)
	}
	return nil
}

// ---- statements ------------------------------------------------------------

// Statement kinds.
const (
	KindStatement  = "statement"
	KindCreditNote = "credit_note"
	KindDebitNote  = "debit_note"
)

// Statement statuses.
const (
	StatusDraft  = "draft"
	StatusIssued = "issued"
)

// Line kinds.
const (
	LineEnergy     = "energy"     // a quantity times a price
	LineFixed      = "fixed"      // a tariff's fixed fee for the period
	LineAdjustment = "adjustment" // a correction typed by hand on a note
)

// Line is one line of a statement.
type Line struct {
	Kind     string  `json:"kind"`
	Utility  string  `json:"utility"`
	RuleID   int     `json:"rule_id,omitempty"`
	Rule     string  `json:"rule,omitempty"`
	Method   string  `json:"method,omitempty"`
	Band     string  `json:"band,omitempty"`
	Quantity float64 `json:"quantity"`
	Unit     string  `json:"unit,omitempty"`
	// SharePct is the tenant's share of the rule's quantity.
	SharePct  float64 `json:"share_pct,omitempty"`
	Price     float64 `json:"price"`
	Amount    float64 `json:"amount"`
	VATPct    float64 `json:"vat_pct"`
	Estimated bool    `json:"estimated,omitempty"`
	Text      string  `json:"text,omitempty"`
	// Note is what the reader of the line has to know of the meters behind it:
	// one was replaced or reset, some data is missing.
	Note string `json:"note,omitempty"`
}

// key identifies a line across two computations of the same period.
func (l *Line) key() string {
	return fmt.Sprintf("%s|%s|%d|%s", l.Kind, l.Utility, l.RuleID, l.Band)
}

// VATRow is the VAT of one rate.
type VATRow struct {
	Pct float64 `json:"pct"`
	Net float64 `json:"net"`
	VAT float64 `json:"vat"`
}

// Totals are a statement's sums.
type Totals struct {
	Net   float64  `json:"net"`
	VAT   float64  `json:"vat"`
	Total float64  `json:"total"`
	ByVAT []VATRow `json:"by_vat"`
}

// Statement is what a tenant is charged for a period: a draft until it is
// issued, then frozen. A note (credit or debit) corrects an issued one.
type Statement struct {
	ID         int    `json:"id"`
	OrgID      int    `json:"org_id"`
	SiteID     int    `json:"site_id"`
	TenantID   int    `json:"tenant_id"`
	TenantName string `json:"tenant_name"`
	Kind       string `json:"kind"`
	RefID      *int   `json:"ref_id"`
	Number     string `json:"number"`
	Status     string `json:"status"`
	// PeriodFrom and PeriodTo are days, both included.
	PeriodFrom string `json:"period_from"`
	PeriodTo   string `json:"period_to"`
	Currency   string `json:"currency"`
	// Tenant is the tenant as it was when the statement was computed (its
	// fiscal data are frozen with the statement).
	Tenant    Tenant        `json:"tenant"`
	Lines     []Line        `json:"lines"`
	Meters    []MeterResult `json:"meters"`
	Totals    Totals        `json:"totals"`
	Estimated bool          `json:"estimated"`
	Warnings  []string      `json:"warnings"`
	Notes     string        `json:"notes"`
	CreatedBy string        `json:"created_by"`
	CreatedAt time.Time     `json:"created_at"`
	IssuedBy  string        `json:"issued_by,omitempty"`
	IssuedAt  *time.Time    `json:"issued_at,omitempty"`
	Zone      string        `json:"zone"`
}
