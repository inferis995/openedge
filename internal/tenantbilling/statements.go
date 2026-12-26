package tenantbilling

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const statementCols = `id, org_id, site_id, tenant_id, kind, ref_id, COALESCE(number, ''), status, period_from, period_to, currency,
	tenant, lines, meters, totals, estimated, warnings, notes, zone, created_by, created_at, issued_by, issued_at`

func scanStatement(row interface{ Scan(...interface{}) error }) (*Statement, error) {
	var st Statement
	var ref sql.NullInt64
	var from, to time.Time
	var tenant, lines, meters, totals, warnings []byte
	var issued sql.NullTime
	if err := row.Scan(&st.ID, &st.OrgID, &st.SiteID, &st.TenantID, &st.Kind, &ref, &st.Number, &st.Status, &from, &to, &st.Currency,
		&tenant, &lines, &meters, &totals, &st.Estimated, &warnings, &st.Notes, &st.Zone, &st.CreatedBy, &st.CreatedAt, &st.IssuedBy, &issued); err != nil {
		return nil, err
	}
	st.RefID = intPtr(ref)
	st.PeriodFrom, st.PeriodTo = from.Format("2006-01-02"), to.Format("2006-01-02")
	_ = json.Unmarshal(tenant, &st.Tenant)
	_ = json.Unmarshal(lines, &st.Lines)
	_ = json.Unmarshal(meters, &st.Meters)
	_ = json.Unmarshal(totals, &st.Totals)
	_ = json.Unmarshal(warnings, &st.Warnings)
	st.TenantName = st.Tenant.Name
	if st.Lines == nil {
		st.Lines = []Line{}
	}
	if st.Meters == nil {
		st.Meters = []MeterResult{}
	}
	if st.Warnings == nil {
		st.Warnings = []string{}
	}
	if issued.Valid {
		t := issued.Time
		st.IssuedAt = &t
	}
	return &st, nil
}

// StatementFilter narrows the list.
type StatementFilter struct {
	SiteID, TenantID int
	Status, Kind     string
	// From and To bound the period's start (YYYY-MM-DD, both included).
	From, To string
}

// ListStatements lists statements and notes, newest period first.
func (s *Store) ListStatements(ctx context.Context, org int, f *StatementFilter) ([]Statement, error) {
	q := `SELECT ` + statementCols + ` FROM tenant_statements WHERE org_id = $1`
	args := []interface{}{org}
	add := func(cond string, v interface{}) {
		args = append(args, v)
		q += fmt.Sprintf(" AND "+cond, len(args))
	}
	if f.SiteID > 0 {
		add("site_id = $%d", f.SiteID)
	}
	if f.TenantID > 0 {
		add("tenant_id = $%d", f.TenantID)
	}
	if f.Status != "" {
		add("status = $%d", f.Status)
	}
	if f.Kind != "" {
		add("kind = $%d", f.Kind)
	}
	if f.From != "" {
		add("period_from >= $%d", f.From)
	}
	if f.To != "" {
		add("period_from <= $%d", f.To)
	}
	rows, err := s.DB.QueryContext(ctx, q+` ORDER BY period_from DESC, id DESC LIMIT 2000`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Statement{}
	for rows.Next() {
		st, err := scanStatement(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *st)
	}
	return out, rows.Err()
}

// GetStatement reads one statement.
func (s *Store) GetStatement(ctx context.Context, org, id int) (*Statement, error) {
	st, err := scanStatement(s.DB.QueryRowContext(ctx, `SELECT `+statementCols+` FROM tenant_statements WHERE org_id = $1 AND id = $2`, org, id))
	return st, notFound(err)
}

func statementJSON(st *Statement) (tenant, lines, meters, totals, warnings []byte) {
	tenant, _ = json.Marshal(st.Tenant)
	lines, _ = json.Marshal(st.Lines)
	meters, _ = json.Marshal(st.Meters)
	totals, _ = json.Marshal(st.Totals)
	warnings, _ = json.Marshal(st.Warnings)
	return
}

// SaveDraft stores a computed statement as the tenant's draft for its
// period, replacing an earlier draft; refused when the period's statement
// is issued already.
func (s *Store) SaveDraft(ctx context.Context, org int, st *Statement) (*Statement, error) {
	tenant, lines, meters, totals, warnings := statementJSON(st)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var id int
	var status string
	err = tx.QueryRowContext(ctx, `SELECT id, status FROM tenant_statements WHERE org_id = $1 AND tenant_id = $2 AND kind = 'statement'
		AND period_from = $3 AND period_to = $4 FOR UPDATE`, org, st.TenantID, st.PeriodFrom, st.PeriodTo).Scan(&id, &status)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		err = tx.QueryRowContext(ctx, `INSERT INTO tenant_statements (org_id, site_id, tenant_id, kind, status, period_from, period_to, currency,
			tenant, lines, meters, totals, estimated, warnings, notes, zone, created_by)
			VALUES ($1,$2,$3,'statement','draft',$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15) RETURNING id`,
			org, st.SiteID, st.TenantID, st.PeriodFrom, st.PeriodTo, st.Currency, tenant, lines, meters, totals, st.Estimated, warnings,
			st.Notes, st.Zone, st.CreatedBy).Scan(&id)
	case err != nil:
	case status == StatusIssued:
		return nil, ErrLocked
	default:
		_, err = tx.ExecContext(ctx, `UPDATE tenant_statements SET site_id = $2, currency = $3, tenant = $4, lines = $5, meters = $6, totals = $7,
			estimated = $8, warnings = $9, notes = $10, zone = $11, created_by = $12, created_at = now() WHERE id = $1 AND status = 'draft'`,
			id, st.SiteID, st.Currency, tenant, lines, meters, totals, st.Estimated, warnings, st.Notes, st.Zone, st.CreatedBy)
	}
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetStatement(ctx, org, id)
}

// SaveNote stores a draft credit or debit note on an issued statement.
func (s *Store) SaveNote(ctx context.Context, org int, note *Statement) (*Statement, error) {
	if note.Kind != KindCreditNote && note.Kind != KindDebitNote {
		return nil, invalid("a note is a credit_note or a debit_note")
	}
	if note.RefID == nil {
		return nil, invalid("a note refers to an issued statement")
	}
	ref, err := s.GetStatement(ctx, org, *note.RefID)
	if err != nil {
		return nil, err
	}
	if ref.Status != StatusIssued || ref.Kind != KindStatement {
		return nil, invalid("a note corrects an issued statement")
	}
	tenant, lines, meters, totals, warnings := statementJSON(note)
	var id int
	err = s.DB.QueryRowContext(ctx, `INSERT INTO tenant_statements (org_id, site_id, tenant_id, kind, ref_id, status, period_from, period_to,
		currency, tenant, lines, meters, totals, estimated, warnings, notes, zone, created_by)
		VALUES ($1,$2,$3,$4,$5,'draft',$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17) RETURNING id`,
		org, ref.SiteID, ref.TenantID, note.Kind, ref.ID, ref.PeriodFrom, ref.PeriodTo, ref.Currency, tenant, lines, meters, totals,
		note.Estimated, warnings, note.Notes, ref.Zone, note.CreatedBy).Scan(&id)
	if err != nil {
		return nil, err
	}
	return s.GetStatement(ctx, org, id)
}

// numberPrefix is the prefix of a kind's numbers: R (rendiconto), NC
// (nota di credito), ND (nota di debito).
func numberPrefix(kind string) string {
	switch kind {
	case KindCreditNote:
		return "NC"
	case KindDebitNote:
		return "ND"
	}
	return "R"
}

// Issue freezes a draft: it takes the next number of its kind and of the year
// it is in at the site (R-2026-0001, NC-2026-0001…) and can never be changed or deleted again.
func (s *Store) Issue(ctx context.Context, org, id int, by string, now time.Time) (*Statement, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var kind, status, zone string
	if err = tx.QueryRowContext(ctx, `SELECT kind, status, zone FROM tenant_statements WHERE org_id = $1 AND id = $2 FOR UPDATE`, org, id).
		Scan(&kind, &status, &zone); err != nil {
		return nil, notFound(err)
	}
	if status == StatusIssued {
		return nil, ErrLocked
	}
	year := now.In(zoneOf(zone)).Year()
	var n int
	if err = tx.QueryRowContext(ctx, `INSERT INTO tenant_counters (org_id, kind, year, last) VALUES ($1, $2, $3, 1)
		ON CONFLICT (org_id, kind, year) DO UPDATE SET last = tenant_counters.last + 1 RETURNING last`, org, kind, year).Scan(&n); err != nil {
		return nil, err
	}
	number := fmt.Sprintf("%s-%d-%04d", numberPrefix(kind), year, n)
	if _, err = tx.ExecContext(ctx, `UPDATE tenant_statements SET status = 'issued', number = $3, issued_by = $4, issued_at = $5
		WHERE org_id = $1 AND id = $2 AND status = 'draft'`, org, id, number, by, now); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetStatement(ctx, org, id)
}

// DeleteDraft deletes a draft; an issued statement is refused.
func (s *Store) DeleteDraft(ctx context.Context, org, id int) error {
	st, err := s.GetStatement(ctx, org, id)
	if err != nil {
		return err
	}
	if st.Status == StatusIssued {
		return ErrLocked
	}
	return checkAffected(s.DB.ExecContext(ctx, `DELETE FROM tenant_statements WHERE org_id = $1 AND id = $2 AND status = 'draft'`, org, id))
}

// Notes lists the notes that refer to a statement.
func (s *Store) Notes(ctx context.Context, org, id int) ([]Statement, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+statementCols+` FROM tenant_statements WHERE org_id = $1 AND ref_id = $2 ORDER BY id`, org, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Statement{}
	for rows.Next() {
		st, err := scanStatement(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *st)
	}
	return out, rows.Err()
}
