package tenantbilling

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/lib/pq"
)

// Store reads and writes the module's tables. Every method takes the
// organization and every query is scoped by it.
type Store struct {
	DB *sql.DB
}

func isUnique(err error) bool {
	var pe *pq.Error
	return errors.As(err, &pe) && pe.Code == "23505"
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func checkAffected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func nullDate(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}

func dateString(v sql.NullTime) string {
	if !v.Valid {
		return ""
	}
	return v.Time.Format("2006-01-02")
}

func nullIntPtr(p *int) interface{} {
	if p == nil {
		return nil
	}
	return *p
}

func intPtr(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	x := int(v.Int64)
	return &x
}

func ints(a pq.Int64Array) []int {
	out := make([]int, len(a))
	for i, v := range a {
		out[i] = int(v)
	}
	return out
}

func int64s(a []int) pq.Int64Array {
	out := make(pq.Int64Array, len(a))
	for i, v := range a {
		out[i] = int64(v)
	}
	return out
}

// siteOfOrg checks a site is the organization's.
func (s *Store) siteOfOrg(ctx context.Context, org, site int) error {
	var ok bool
	if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sites WHERE id = $1 AND org_id = $2)`, site, org).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return invalid("site %d is not a site of this organization", site)
	}
	return nil
}

// ---- tenants ---------------------------------------------------------------

const tenantCols = `t.id, t.org_id, t.site_id, t.name, t.vat_number, t.fiscal_code, t.contact_name, t.email, t.phone, t.address,
	t.contract_from, t.contract_to, t.billing_cycle, t.notes, t.active,
	COALESCE((SELECT SUM(u.area_m2) FROM tenant_units u WHERE u.tenant_id = t.id), 0)`

func scanTenant(row interface{ Scan(...interface{}) error }) (*Tenant, error) {
	var t Tenant
	var from, to sql.NullTime
	if err := row.Scan(&t.ID, &t.OrgID, &t.SiteID, &t.Name, &t.VATNumber, &t.FiscalCode, &t.ContactName, &t.Email, &t.Phone,
		&t.Address, &from, &to, &t.BillingCycle, &t.Notes, &t.Active, &t.AreaM2); err != nil {
		return nil, err
	}
	t.ContractFrom, t.ContractTo = dateString(from), dateString(to)
	return &t, nil
}

// ListTenants lists the organization's tenants (site 0: every site).
func (s *Store) ListTenants(ctx context.Context, org, site int) ([]Tenant, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+tenantCols+` FROM tenant_tenants t
		WHERE t.org_id = $1 AND ($2 = 0 OR t.site_id = $2) ORDER BY t.name, t.id`, org, site)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Tenant{}
	for rows.Next() {
		t, err := scanTenant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// GetTenant reads one tenant.
func (s *Store) GetTenant(ctx context.Context, org, id int) (*Tenant, error) {
	t, err := scanTenant(s.DB.QueryRowContext(ctx, `SELECT `+tenantCols+` FROM tenant_tenants t WHERE t.org_id = $1 AND t.id = $2`, org, id))
	return t, notFound(err)
}

// SaveTenant creates (ID 0) or replaces a tenant.
func (s *Store) SaveTenant(ctx context.Context, org int, t *Tenant) (*Tenant, error) {
	if err := t.Validate(); err != nil {
		return nil, err
	}
	if err := s.siteOfOrg(ctx, org, t.SiteID); err != nil {
		return nil, err
	}
	args := []interface{}{org, t.SiteID, t.Name, t.VATNumber, t.FiscalCode, t.ContactName, t.Email, t.Phone, t.Address,
		nullDate(t.ContractFrom), nullDate(t.ContractTo), t.BillingCycle, t.Notes, t.Active}
	var err error
	id := t.ID
	if id == 0 {
		err = s.DB.QueryRowContext(ctx, `INSERT INTO tenant_tenants (org_id, site_id, name, vat_number, fiscal_code, contact_name, email,
			phone, address, contract_from, contract_to, billing_cycle, notes, active) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
			RETURNING id`, args...).Scan(&id)
	} else {
		err = checkAffected(s.DB.ExecContext(ctx, `UPDATE tenant_tenants SET site_id = $2, name = $3, vat_number = $4, fiscal_code = $5,
			contact_name = $6, email = $7, phone = $8, address = $9, contract_from = $10, contract_to = $11, billing_cycle = $12,
			notes = $13, active = $14 WHERE org_id = $1 AND id = $15`, append(args, id)...))
	}
	if isUnique(err) {
		return nil, invalid("a tenant named %q exists already on this site", t.Name)
	}
	if err != nil {
		return nil, err
	}
	return s.GetTenant(ctx, org, id)
}

// DeleteTenant deletes a tenant without statements (a tenant that was
// billed stays: set it inactive).
func (s *Store) DeleteTenant(ctx context.Context, org, id int) error {
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM tenant_statements WHERE org_id = $1 AND tenant_id = $2`, org, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return invalid("the tenant has %d statements: set it inactive instead", n)
	}
	return checkAffected(s.DB.ExecContext(ctx, `DELETE FROM tenant_tenants WHERE org_id = $1 AND id = $2`, org, id))
}

// ---- units -----------------------------------------------------------------

// ListUnits lists the organization's units (site 0: every site).
func (s *Store) ListUnits(ctx context.Context, org, site int) ([]Unit, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, org_id, site_id, tenant_id, name, floor, area_m2, notes FROM tenant_units
		WHERE org_id = $1 AND ($2 = 0 OR site_id = $2) ORDER BY name, id`, org, site)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Unit{}
	for rows.Next() {
		var u Unit
		var tenant sql.NullInt64
		if err := rows.Scan(&u.ID, &u.OrgID, &u.SiteID, &tenant, &u.Name, &u.Floor, &u.AreaM2, &u.Notes); err != nil {
			return nil, err
		}
		u.TenantID = intPtr(tenant)
		out = append(out, u)
	}
	return out, rows.Err()
}

// SaveUnit creates (ID 0) or replaces a unit.
func (s *Store) SaveUnit(ctx context.Context, org int, u *Unit) (*Unit, error) {
	if err := u.Validate(); err != nil {
		return nil, err
	}
	if err := s.siteOfOrg(ctx, org, u.SiteID); err != nil {
		return nil, err
	}
	if u.TenantID != nil {
		t, err := s.GetTenant(ctx, org, *u.TenantID)
		if err != nil {
			return nil, invalid("tenant %d is not a tenant of this organization", *u.TenantID)
		}
		if t.SiteID != u.SiteID {
			return nil, invalid("the tenant is on another site")
		}
	}
	var err error
	if u.ID == 0 {
		err = s.DB.QueryRowContext(ctx, `INSERT INTO tenant_units (org_id, site_id, tenant_id, name, floor, area_m2, notes)
			VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`, org, u.SiteID, nullIntPtr(u.TenantID), u.Name, u.Floor, u.AreaM2, u.Notes).Scan(&u.ID)
	} else {
		err = checkAffected(s.DB.ExecContext(ctx, `UPDATE tenant_units SET site_id = $3, tenant_id = $4, name = $5, floor = $6, area_m2 = $7,
			notes = $8 WHERE org_id = $1 AND id = $2`, org, u.ID, u.SiteID, nullIntPtr(u.TenantID), u.Name, u.Floor, u.AreaM2, u.Notes))
	}
	if isUnique(err) {
		return nil, invalid("a unit named %q exists already on this site", u.Name)
	}
	if err != nil {
		return nil, err
	}
	u.OrgID = org
	return u, nil
}

// DeleteUnit deletes a unit.
func (s *Store) DeleteUnit(ctx context.Context, org, id int) error {
	return checkAffected(s.DB.ExecContext(ctx, `DELETE FROM tenant_units WHERE org_id = $1 AND id = $2`, org, id))
}

// ---- meters and readings ----------------------------------------------------

// BillingMeter is an energy meter with its billing options.
type BillingMeter struct {
	MeterID    int      `json:"meter_id"`
	SiteID     int      `json:"site_id"`
	Name       string   `json:"name"`
	Code       string   `json:"code"`
	Carrier    string   `json:"carrier"`
	Kind       string   `json:"kind"`
	Mode       string   `json:"mode"`
	TagID      *int     `json:"tag_id"`
	Multiplier float64  `json:"multiplier"`
	Enabled    bool     `json:"enabled"`
	Utility    string   `json:"utility"`
	RolloverAt *float64 `json:"rollover_at"`
	// Configured says whether the options were saved (otherwise the utility
	// is the carrier's default).
	Configured bool `json:"configured"`
}

// ListMeters lists the organization's energy meters with their billing
// options (site 0: every site).
func (s *Store) ListMeters(ctx context.Context, org, site int) ([]BillingMeter, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT m.id, m.site_id, m.name, m.code, m.carrier, m.kind, m.mode, m.tag_id, m.multiplier, m.enabled,
		o.utility, o.rollover_at FROM energy_meters m LEFT JOIN tenant_meters o ON o.meter_id = m.id AND o.org_id = m.org_id
		WHERE m.org_id = $1 AND ($2 = 0 OR m.site_id = $2) ORDER BY m.name, m.id`, org, site)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []BillingMeter{}
	for rows.Next() {
		var m BillingMeter
		var tag sql.NullInt64
		var util sql.NullString
		var roll sql.NullFloat64
		if err := rows.Scan(&m.MeterID, &m.SiteID, &m.Name, &m.Code, &m.Carrier, &m.Kind, &m.Mode, &tag, &m.Multiplier, &m.Enabled, &util, &roll); err != nil {
			return nil, err
		}
		m.TagID = intPtr(tag)
		m.Utility, m.Configured = UtilityOfCarrier(m.Carrier), util.Valid
		if util.Valid {
			m.Utility = util.String
		}
		if roll.Valid {
			v := roll.Float64
			m.RolloverAt = &v
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SaveMeterOptions sets an energy meter's billing options.
func (s *Store) SaveMeterOptions(ctx context.Context, org int, o *MeterOptions) error {
	if err := o.Validate(); err != nil {
		return err
	}
	var ok bool
	if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM energy_meters WHERE id = $1 AND org_id = $2)`, o.MeterID, org).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO tenant_meters (meter_id, org_id, utility, rollover_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT (meter_id) DO UPDATE SET utility = EXCLUDED.utility, rollover_at = EXCLUDED.rollover_at`,
		o.MeterID, org, o.Utility, o.RolloverAt)
	return err
}

// ListReadings lists a meter's manual readings and replacements in [from, to)
// (zero times: no bound), oldest first (meter 0: every meter).
func (s *Store) ListReadings(ctx context.Context, org, meter int, from, to time.Time) ([]ManualReading, error) {
	q := `SELECT id, org_id, meter_id, at, value, kind, note, created_by FROM tenant_readings WHERE org_id = $1 AND ($2 = 0 OR meter_id = $2)`
	args := []interface{}{org, meter}
	if !from.IsZero() {
		args = append(args, from)
		q += fmt.Sprintf(" AND at >= $%d", len(args))
	}
	if !to.IsZero() {
		args = append(args, to)
		q += fmt.Sprintf(" AND at < $%d", len(args))
	}
	rows, err := s.DB.QueryContext(ctx, q+` ORDER BY at, id LIMIT 5000`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []ManualReading{}
	for rows.Next() {
		var r ManualReading
		if err := rows.Scan(&r.ID, &r.OrgID, &r.MeterID, &r.At, &r.Value, &r.Kind, &r.Note, &r.By); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AddReading records a manual reading (or one half of a replacement). A
// reading inside the period of an issued statement does not change it:
// the statement keeps the readings it was issued with.
func (s *Store) AddReading(ctx context.Context, org int, r *ManualReading) (*ManualReading, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	var ok bool
	if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM energy_meters WHERE id = $1 AND org_id = $2)`, r.MeterID, org).Scan(&ok); err != nil {
		return nil, err
	}
	if !ok {
		return nil, invalid("meter %d is not a meter of this organization", r.MeterID)
	}
	err := s.DB.QueryRowContext(ctx, `INSERT INTO tenant_readings (org_id, meter_id, at, value, kind, note, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`, org, r.MeterID, r.At, r.Value, r.Kind, r.Note, r.By).Scan(&r.ID)
	if isUnique(err) {
		return nil, invalid("the meter has a %s at that time already", r.Kind)
	}
	r.OrgID = org
	return r, err
}

// DeleteReading deletes a manual reading.
func (s *Store) DeleteReading(ctx context.Context, org, id int) error {
	return checkAffected(s.DB.ExecContext(ctx, `DELETE FROM tenant_readings WHERE org_id = $1 AND id = $2`, org, id))
}

// ---- rules -----------------------------------------------------------------

const ruleCols = `id, org_id, site_id, name, utility, plus, minus, method, shares, tenant_ids, include_vacant, enabled, notes`

func scanRule(row interface{ Scan(...interface{}) error }) (*Rule, error) {
	var r Rule
	var plus, minus, tenants pq.Int64Array
	var shares []byte
	if err := row.Scan(&r.ID, &r.OrgID, &r.SiteID, &r.Name, &r.Utility, &plus, &minus, &r.Method, &shares, &tenants,
		&r.IncludeVacant, &r.Enabled, &r.Notes); err != nil {
		return nil, err
	}
	r.Plus, r.Minus, r.TenantIDs = ints(plus), ints(minus), ints(tenants)
	_ = json.Unmarshal(shares, &r.Shares)
	if r.Shares == nil {
		r.Shares = []Share{}
	}
	return &r, nil
}

// ListRules lists the organization's rules (site 0: every site).
func (s *Store) ListRules(ctx context.Context, org, site int) ([]Rule, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+ruleCols+` FROM tenant_rules WHERE org_id = $1 AND ($2 = 0 OR site_id = $2) ORDER BY name, id`, org, site)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Rule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// GetRule reads one rule.
func (s *Store) GetRule(ctx context.Context, org, id int) (*Rule, error) {
	r, err := scanRule(s.DB.QueryRowContext(ctx, `SELECT `+ruleCols+` FROM tenant_rules WHERE org_id = $1 AND id = $2`, org, id))
	return r, notFound(err)
}

// checkRuleRefs checks the rule's meters are the organization's on its
// site, and its tenants are the organization's.
func (s *Store) checkRuleRefs(ctx context.Context, org int, r *Rule) error {
	ids := append(append([]int{}, r.Plus...), r.Minus...)
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM energy_meters WHERE org_id = $1 AND site_id = $2 AND id = ANY($3)`,
		org, r.SiteID, int64s(ids)).Scan(&n); err != nil {
		return err
	}
	if n != len(ids) {
		return invalid("every meter of the rule must be a meter of this organization on the rule's site")
	}
	tenants := append([]int{}, r.TenantIDs...)
	for _, sh := range r.Shares {
		tenants = append(tenants, sh.TenantID)
	}
	if len(tenants) == 0 {
		return nil
	}
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(DISTINCT id) FROM tenant_tenants WHERE org_id = $1 AND site_id = $2 AND id = ANY($3)`,
		org, r.SiteID, int64s(tenants)).Scan(&n); err != nil {
		return err
	}
	distinct := map[int]bool{}
	for _, t := range tenants {
		distinct[t] = true
	}
	if n != len(distinct) {
		return invalid("every tenant of the rule must be a tenant of this organization on the rule's site")
	}
	return nil
}

// SaveRule creates (ID 0) or replaces a rule.
func (s *Store) SaveRule(ctx context.Context, org int, r *Rule) (*Rule, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	if err := s.siteOfOrg(ctx, org, r.SiteID); err != nil {
		return nil, err
	}
	if err := s.checkRuleRefs(ctx, org, r); err != nil {
		return nil, err
	}
	shares, _ := json.Marshal(r.Shares)
	args := []interface{}{org, r.SiteID, r.Name, r.Utility, int64s(r.Plus), int64s(r.Minus), r.Method, shares, int64s(r.TenantIDs),
		r.IncludeVacant, r.Enabled, r.Notes}
	var err error
	id := r.ID
	if id == 0 {
		err = s.DB.QueryRowContext(ctx, `INSERT INTO tenant_rules (org_id, site_id, name, utility, plus, minus, method, shares, tenant_ids,
			include_vacant, enabled, notes) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING id`, args...).Scan(&id)
	} else {
		err = checkAffected(s.DB.ExecContext(ctx, `UPDATE tenant_rules SET site_id = $2, name = $3, utility = $4, plus = $5, minus = $6,
			method = $7, shares = $8, tenant_ids = $9, include_vacant = $10, enabled = $11, notes = $12 WHERE org_id = $1 AND id = $13`,
			append(args, id)...))
	}
	if isUnique(err) {
		return nil, invalid("a rule named %q exists already", r.Name)
	}
	if err != nil {
		return nil, err
	}
	return s.GetRule(ctx, org, id)
}

// DeleteRule deletes a rule (issued statements keep their lines).
func (s *Store) DeleteRule(ctx context.Context, org, id int) error {
	return checkAffected(s.DB.ExecContext(ctx, `DELETE FROM tenant_rules WHERE org_id = $1 AND id = $2`, org, id))
}

// ---- tariffs ---------------------------------------------------------------

const tariffCols = `id, org_id, site_id, name, utility, calendar, holiday_calendar_id, prices, fixed_monthly, vat_pct, valid_from, valid_to, currency`

func scanTariff(row interface{ Scan(...interface{}) error }) (*Tariff, error) {
	var t Tariff
	var site, hol sql.NullInt64
	var prices []byte
	var from, to sql.NullTime
	if err := row.Scan(&t.ID, &t.OrgID, &site, &t.Name, &t.Utility, &t.Calendar, &hol, &prices, &t.FixedMonthly, &t.VATPct,
		&from, &to, &t.Currency); err != nil {
		return nil, err
	}
	t.SiteID, t.HolidayCalendarID = intPtr(site), intPtr(hol)
	t.ValidFrom, t.ValidTo = dateString(from), dateString(to)
	_ = json.Unmarshal(prices, &t.Prices)
	return &t, nil
}

// ListTariffs lists the organization's tariffs.
func (s *Store) ListTariffs(ctx context.Context, org int) ([]Tariff, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+tariffCols+` FROM tenant_tariffs WHERE org_id = $1 ORDER BY utility, name, id`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Tariff{}
	for rows.Next() {
		t, err := scanTariff(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// GetTariff reads one tariff.
func (s *Store) GetTariff(ctx context.Context, org, id int) (*Tariff, error) {
	t, err := scanTariff(s.DB.QueryRowContext(ctx, `SELECT `+tariffCols+` FROM tenant_tariffs WHERE org_id = $1 AND id = $2`, org, id))
	return t, notFound(err)
}

// SaveTariff creates (ID 0) or replaces a tariff.
func (s *Store) SaveTariff(ctx context.Context, org int, t *Tariff) (*Tariff, error) {
	if err := t.Validate(); err != nil {
		return nil, err
	}
	if t.SiteID != nil {
		if err := s.siteOfOrg(ctx, org, *t.SiteID); err != nil {
			return nil, err
		}
	}
	if t.HolidayCalendarID != nil {
		var ok bool
		if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM automation_calendars WHERE id = $1 AND org_id = $2)`,
			*t.HolidayCalendarID, org).Scan(&ok); err != nil || !ok {
			return nil, invalid("holiday calendar %d is not a calendar of this organization", *t.HolidayCalendarID)
		}
	}
	prices, _ := json.Marshal(t.Prices)
	args := []interface{}{org, nullIntPtr(t.SiteID), t.Name, t.Utility, t.Calendar, nullIntPtr(t.HolidayCalendarID), prices, t.FixedMonthly,
		t.VATPct, nullDate(t.ValidFrom), nullDate(t.ValidTo), t.Currency}
	var err error
	id := t.ID
	if id == 0 {
		err = s.DB.QueryRowContext(ctx, `INSERT INTO tenant_tariffs (org_id, site_id, name, utility, calendar, holiday_calendar_id, prices,
			fixed_monthly, vat_pct, valid_from, valid_to, currency) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING id`, args...).Scan(&id)
	} else {
		err = checkAffected(s.DB.ExecContext(ctx, `UPDATE tenant_tariffs SET site_id = $2, name = $3, utility = $4, calendar = $5,
			holiday_calendar_id = $6, prices = $7, fixed_monthly = $8, vat_pct = $9, valid_from = $10, valid_to = $11, currency = $12
			WHERE org_id = $1 AND id = $13`, append(args, id)...))
	}
	if isUnique(err) {
		return nil, invalid("a tariff named %q exists already", t.Name)
	}
	if err != nil {
		return nil, err
	}
	return s.GetTariff(ctx, org, id)
}

// DeleteTariff deletes a tariff (issued statements keep their prices).
func (s *Store) DeleteTariff(ctx context.Context, org, id int) error {
	return checkAffected(s.DB.ExecContext(ctx, `DELETE FROM tenant_tariffs WHERE org_id = $1 AND id = $2`, org, id))
}
