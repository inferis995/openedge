package calc

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/lib/pq"
)

// DBStore is the engine's Store on the platform's database.
type DBStore struct{ DB *sql.DB }

// Load reads every calculated tag, every rule and the tags of every
// organization that has either. A calculated tag counts only when its tag is
// still the organization's (a tag moved to another organization's gateway
// leaves its definition behind).
func (s *DBStore) Load(ctx context.Context) ([]Definition, []RuleDef, map[int]*TagSet, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT c.tag_id, c.org_id, c.expression, c.bindings, c.trigger, c.period_ms, c.enabled, c.updated_at
		FROM calculated_tags c
		JOIN tags t ON t.id = c.tag_id
		JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id
		JOIN sites si ON si.id = a.site_id
		WHERE si.org_id = c.org_id`)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("reading the calculated tags: %w", err)
	}
	var defs []Definition
	orgs := map[int]bool{}
	for rows.Next() {
		var d Definition
		var b []byte
		if err = rows.Scan(&d.TagID, &d.OrgID, &d.Expression, &b, &d.Trigger, &d.PeriodMs, &d.Enabled, &d.UpdatedAt); err != nil {
			_ = rows.Close()
			return nil, nil, nil, err
		}
		_ = json.Unmarshal(b, &d.Bindings)
		defs = append(defs, d)
		orgs[d.OrgID] = true
	}
	_ = rows.Close()
	if err = rows.Err(); err != nil {
		return nil, nil, nil, err
	}

	rows, err = s.DB.QueryContext(ctx, `
		SELECT id, org_id, name, condition, clear_condition, bindings, for_ms, clear_for_ms, throttle_ms, enabled, updated_at
		FROM automation_rules`)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("reading the rules: %w", err)
	}
	var rules []RuleDef
	for rows.Next() {
		var r RuleDef
		var b []byte
		if err = rows.Scan(&r.ID, &r.OrgID, &r.Name, &r.Condition, &r.ClearCondition, &b,
			&r.Timing.For, &r.Timing.ClearFor, &r.Timing.Throttle, &r.Enabled, &r.UpdatedAt); err != nil {
			_ = rows.Close()
			return nil, nil, nil, err
		}
		_ = json.Unmarshal(b, &r.Bindings)
		rules = append(rules, r)
		orgs[r.OrgID] = true
	}
	_ = rows.Close()
	if err = rows.Err(); err != nil {
		return nil, nil, nil, err
	}

	sets := map[int]*TagSet{}
	if len(orgs) == 0 {
		return defs, rules, sets, nil
	}
	ids := make([]int64, 0, len(orgs))
	for o := range orgs {
		ids = append(ids, int64(o))
		sets[o] = NewTagSet()
	}
	rows, err = s.DB.QueryContext(ctx, `
		SELECT t.id, si.org_id, t.alias FROM tags t
		JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id
		JOIN sites si ON si.id = a.site_id
		WHERE si.org_id = ANY($1)`, pq.Array(ids))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("reading the organizations' tags: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, org int
		var alias string
		if err := rows.Scan(&id, &org, &alias); err != nil {
			return nil, nil, nil, err
		}
		sets[org].Add(id, alias)
	}
	return defs, rules, sets, rows.Err()
}

// OrgTags reads one organization's tags.
func OrgTags(ctx context.Context, db *sql.DB, orgID int) (*TagSet, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT t.id, t.alias FROM tags t
		JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id
		JOIN sites si ON si.id = a.site_id
		WHERE si.org_id = $1`, orgID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	set := NewTagSet()
	for rows.Next() {
		var id int
		var alias string
		if err := rows.Scan(&id, &alias); err != nil {
			return nil, err
		}
		set.Add(id, alias)
	}
	return set, rows.Err()
}

// Querier is a database or a transaction.
type Querier interface {
	QueryContext(ctx context.Context, query string, args ...interface{}) (*sql.Rows, error)
}

// OrgDependencies reads an organization's calculated tags and what each
// reads, for the cycle check.
func OrgDependencies(ctx context.Context, db Querier, orgID int) (map[int][]int, error) {
	rows, err := db.QueryContext(ctx, `SELECT tag_id, inputs FROM calculated_tags WHERE org_id = $1`, orgID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int][]int{}
	for rows.Next() {
		var id int
		var in pq.Int64Array
		if err := rows.Scan(&id, &in); err != nil {
			return nil, err
		}
		ins := make([]int, len(in))
		for i, x := range in {
			ins[i] = int(x)
		}
		out[id] = ins
	}
	return out, rows.Err()
}

// RuleStates reads where each rule stood.
func (s *DBStore) RuleStates(ctx context.Context) (map[int]RuleState, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT rule_id, state, since, last_fired_at, active_fired FROM rule_state`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int]RuleState{}
	for rows.Next() {
		var id int
		var st RuleState
		var since, fired sql.NullTime
		if err := rows.Scan(&id, &st.State, &since, &fired, &st.ActiveFired); err != nil {
			return nil, err
		}
		if since.Valid {
			st.Since = since.Time.UnixMilli()
		}
		if fired.Valid {
			st.LastFired = fired.Time.UnixMilli()
		}
		out[id] = st
	}
	return out, rows.Err()
}

// History reads a tag's stored samples for (from, to], led by the one held
// at from. A NULL value is a gap (bad quality).
func (s *DBStore) History(ctx context.Context, tagID int, from, to int64, limit int) ([]Sample, error) {
	return History(ctx, s.DB, tagID, from, to, limit)
}

// History reads a tag's stored samples for (from, to], led by the one held at
// from, at most limit (the latest).
func History(ctx context.Context, db *sql.DB, tagID int, from, to int64, limit int) ([]Sample, error) {
	rows, err := db.QueryContext(ctx, `
		(SELECT time, value FROM tag_history WHERE tag_id = $1 AND time <= $2 ORDER BY time DESC LIMIT 1)
		UNION ALL
		(SELECT time, value FROM (
			SELECT time, value FROM tag_history WHERE tag_id = $1 AND time > $2 AND time <= $3
			ORDER BY time DESC LIMIT $4) w)
		ORDER BY 1`, tagID, time.UnixMilli(from).UTC(), time.UnixMilli(to).UTC(), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Sample
	for rows.Next() {
		var t time.Time
		var v sql.NullFloat64
		if err := rows.Scan(&t, &v); err != nil {
			return nil, err
		}
		smp := Sample{Ts: t.UnixMilli(), V: v.Float64}
		if !v.Valid {
			smp.Q = Bad
		}
		out = append(out, smp)
	}
	return out, rows.Err()
}

// SaveStatus writes the status of what was evaluated, in two statements.
func (s *DBStore) SaveStatus(ctx context.Context, calcs []CalcStatus, rules []RuleStatus) error {
	if len(calcs) > 0 {
		ids := make([]int64, len(calcs))
		vals := make([]float64, len(calcs))
		qs := make([]int64, len(calcs))
		ats := make([]string, len(calcs))
		errs := make([]string, len(calcs))
		evals := make([]int64, len(calcs))
		for i, c := range calcs {
			ids[i], vals[i], qs[i] = int64(c.TagID), c.Sample.V, int64(c.Sample.Q)
			ats[i], errs[i], evals[i] = c.EvalAt.UTC().Format(time.RFC3339Nano), c.Error, c.Evaluations
		}
		// Only tags that still exist: one deleted since has no row to keep.
		if _, err := s.DB.ExecContext(ctx, `
			INSERT INTO calc_status (tag_id, last_value, last_quality, last_eval_at, last_error, evaluations, updated_at)
			SELECT u.id, u.v, u.q, u.at::timestamptz, u.err, u.n, now()
			FROM unnest($1::int[], $2::float8[], $3::int[], $4::text[], $5::text[], $6::bigint[]) AS u(id, v, q, at, err, n)
			WHERE EXISTS (SELECT 1 FROM tags t WHERE t.id = u.id)
			ON CONFLICT (tag_id) DO UPDATE SET last_value = EXCLUDED.last_value, last_quality = EXCLUDED.last_quality,
				last_eval_at = EXCLUDED.last_eval_at, last_error = EXCLUDED.last_error,
				evaluations = GREATEST(calc_status.evaluations, EXCLUDED.evaluations), updated_at = now()`,
			pq.Array(ids), pq.Array(vals), pq.Array(qs), pq.Array(ats), pq.Array(errs), pq.Array(evals)); err != nil {
			return fmt.Errorf("calc_status: %w", err)
		}
	}
	if len(rules) > 0 {
		ids := make([]int64, len(rules))
		vals := make([]float64, len(rules))
		ats := make([]string, len(rules))
		errs := make([]string, len(rules))
		for i, r := range rules {
			ids[i], vals[i], ats[i], errs[i] = int64(r.RuleID), r.Value, r.EvalAt.UTC().Format(time.RFC3339Nano), r.Error
		}
		if _, err := s.DB.ExecContext(ctx, `
			INSERT INTO rule_state (rule_id, last_value, last_eval_at, last_error, updated_at)
			SELECT u.id, u.v, u.at::timestamptz, u.err, now()
			FROM unnest($1::int[], $2::float8[], $3::text[], $4::text[]) AS u(id, v, at, err)
			WHERE EXISTS (SELECT 1 FROM automation_rules r WHERE r.id = u.id)
			ON CONFLICT (rule_id) DO UPDATE SET last_value = EXCLUDED.last_value, last_eval_at = EXCLUDED.last_eval_at,
				last_error = EXCLUDED.last_error, updated_at = now()`,
			pq.Array(ids), pq.Array(vals), pq.Array(ats), pq.Array(errs)); err != nil {
			return fmt.Errorf("rule_state: %w", err)
		}
	}
	return nil
}

func msTime(ms int64) interface{} {
	if ms <= 0 {
		return nil
	}
	return time.UnixMilli(ms).UTC()
}

// RecordTransition stores a transition and the rule's new state, in one
// transaction.
func (s *DBStore) RecordTransition(ctx context.Context, ev *RuleEvent) (int64, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var id int64
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO rule_events (rule_id, org_id, from_state, to_state, fired, value, at)
		SELECT $1, $2, $3, $4, $5, $6, $7 WHERE EXISTS (SELECT 1 FROM automation_rules WHERE id = $1 AND org_id = $2)
		RETURNING id`, ev.RuleID, ev.OrgID, ev.From, ev.To, ev.Fired, ev.Value, msTime(ev.At)).Scan(&id); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO rule_state (rule_id, state, since, last_fired_at, active_fired, updated_at)
		VALUES ($1, $2, $3, $4, $5, now())
		ON CONFLICT (rule_id) DO UPDATE SET state = EXCLUDED.state, since = EXCLUDED.since,
			last_fired_at = EXCLUDED.last_fired_at, active_fired = EXCLUDED.active_fired, updated_at = now()`,
		ev.RuleID, ev.State.State, msTime(ev.State.Since), msTime(ev.State.LastFired), ev.State.ActiveFired); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}
