package modules

import (
	"context"
	"database/sql"
)

// Querier is what reading module state needs: a *sql.DB or a *sql.Tx.
type Querier interface {
	QueryContext(ctx context.Context, query string, args ...interface{}) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row
}

// Enabled reports whether an organization may use a module. Core modules
// are always enabled; a vertical one is enabled unless a row says
// otherwise. A read error counts as enabled: a missing table (an old schema,
// a migration not yet run) must not switch features off.
func Enabled(ctx context.Context, q Querier, orgID int, key string) bool {
	if !Gateable(key) || isNil(q) {
		return true
	}
	var enabled bool
	err := q.QueryRowContext(ctx,
		`SELECT enabled FROM organization_modules WHERE org_id = $1 AND module_key = $2`,
		orgID, key).Scan(&enabled)
	if err != nil {
		return true
	}
	return enabled
}

// Disabled returns the vertical modules an organization switched off, in
// catalog order. Stored rows for core or unknown keys are ignored.
func Disabled(ctx context.Context, q Querier, orgID int) ([]string, error) {
	if isNil(q) {
		return []string{}, nil
	}
	rows, err := q.QueryContext(ctx,
		`SELECT module_key FROM organization_modules WHERE org_id = $1 AND enabled = false`, orgID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	off := map[string]bool{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err == nil {
			off[k] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []string{}
	for i := range Catalog {
		if m := &Catalog[i]; !m.Core && off[m.Key] {
			out = append(out, m.Key)
		}
	}
	return out, nil
}

// OrgsWithout returns the organizations that switched a module off, for the
// background jobs of vertical modules: they skip these and run for everyone
// else. Empty for a core module. A read error yields an empty set, so the
// jobs keep running as before rather than stopping for everyone.
func OrgsWithout(ctx context.Context, q Querier, key string) map[int]bool {
	off := map[int]bool{}
	if !Gateable(key) || isNil(q) {
		return off
	}
	rows, err := q.QueryContext(ctx,
		`SELECT org_id FROM organization_modules WHERE module_key = $1 AND enabled = false`, key)
	if err != nil {
		return off
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err == nil {
			off[id] = true
		}
	}
	return off
}

// isNil reports a missing database (tests, a handler built without one):
// nothing is stored, so everything is on.
func isNil(q Querier) bool {
	if q == nil {
		return true
	}
	switch v := q.(type) {
	case *sql.DB:
		return v == nil
	case *sql.Tx:
		return v == nil
	}
	return false
}
