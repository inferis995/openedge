package workflow

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"time"

	"github.com/lib/pq"
)

// judgeSuppression decides which definitions are suppressed by design now
// (all that ask for it, or only ids), records it in alarm_suppressions and
// brings the open occurrences of those that changed up to date.
//
// A definition is suppressed while the machine of its tag is not running
// (suppress_when_not_running; a machine whose state nobody knows is not
// suppressed: an alarm is never hidden on a guess), or while its rule
// (suppress_rule_id, internal/calc) is active.
func (s *Service) judgeSuppression(ctx context.Context, ids []int) {
	wanted, err := s.wantedSuppressions(ctx, ids)
	if err != nil {
		log.Printf("[ALARM-WF] suppression: %v", err)
		return
	}
	cur, err := s.currentSuppressions(ctx, ids)
	if err != nil {
		return
	}
	var changed []int
	for id, w := range wanted {
		reason, ok := cur[id]
		switch {
		case !ok:
			if _, err := s.DB.ExecContext(ctx, `INSERT INTO alarm_suppressions (definition_id, org_id, reason, since) VALUES ($1, $2, $3, $4)
				ON CONFLICT (definition_id) DO UPDATE SET reason = EXCLUDED.reason`, id, w.org, w.reason, s.now()); err == nil {
				changed = append(changed, id)
			}
		case reason != w.reason:
			_, _ = s.DB.ExecContext(ctx, `UPDATE alarm_suppressions SET reason = $2 WHERE definition_id = $1`, id, w.reason)
		}
	}
	for id := range cur {
		if _, ok := wanted[id]; !ok {
			if _, err := s.DB.ExecContext(ctx, `DELETE FROM alarm_suppressions WHERE definition_id = $1`, id); err == nil {
				changed = append(changed, id)
			}
		}
	}
	if len(changed) == 0 {
		return
	}
	reason := "suppression by design"
	if len(changed) == 1 {
		if w, ok := wanted[changed[0]]; ok {
			reason = w.reason
		} else {
			reason = "no longer " + cur[changed[0]]
		}
	}
	s.refreshOverlay(ctx, "e.definition_id = ANY($1)", []interface{}{pq.Array(changed)}, reason, "system", true)
}

type suppression struct {
	org    int
	reason string
}

// wantedSuppressions: the definitions that should be suppressed now.
func (s *Service) wantedSuppressions(ctx context.Context, ids []int) (map[int]suppression, error) {
	q := `
		SELECT d.id, s.org_id, d.suppress_when_not_running, COALESCE(ar.name, ''), COALESCE(rs.state, ''),
		       (SELECT at.asset_id FROM asset_tags at JOIN assets x ON x.id = at.asset_id AND x.org_id = s.org_id
		        WHERE at.tag_id = d.tag_id ORDER BY at.asset_id LIMIT 1)
		FROM alarm_definitions d
		JOIN tags t ON t.id = d.tag_id JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		LEFT JOIN automation_rules ar ON ar.id = d.suppress_rule_id AND ar.org_id = s.org_id
		LEFT JOIN rule_state rs ON rs.rule_id = ar.id
		WHERE (d.suppress_when_not_running OR d.suppress_rule_id IS NOT NULL)`
	args := []interface{}{}
	if ids != nil {
		q += ` AND d.id = ANY($1)`
		args = append(args, pq.Array(ids))
	}
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	wanted := map[int]suppression{}
	for rows.Next() {
		var id, org int
		var notRunning bool
		var rule, ruleState string
		var asset sql.NullInt64
		if rows.Scan(&id, &org, &notRunning, &rule, &ruleState, &asset) != nil {
			continue
		}
		if ruleState == "active" {
			wanted[id] = suppression{org, fmt.Sprintf("rule %q active", rule)}
			continue
		}
		if notRunning && asset.Valid && s.MachineState != nil {
			if st, ok := s.MachineState(org, int(asset.Int64)); ok && st != "running" {
				wanted[id] = suppression{org, "machine " + st}
			}
		}
	}
	return wanted, rows.Err()
}

// currentSuppressions: what alarm_suppressions says.
func (s *Service) currentSuppressions(ctx context.Context, ids []int) (map[int]string, error) {
	q := `SELECT definition_id, reason FROM alarm_suppressions`
	args := []interface{}{}
	if ids != nil {
		q += ` WHERE definition_id = ANY($1)`
		args = append(args, pq.Array(ids))
	}
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	cur := map[int]string{}
	for rows.Next() {
		var id int
		var reason string
		if rows.Scan(&id, &reason) == nil {
			cur[id] = reason
		}
	}
	return cur, rows.Err()
}

// Worker runs the timed part of the workflow: shelves that expire,
// suppression by design, escalations. Active says whether this server is
// the one that runs it (high availability); nil: always.
type Worker struct {
	Service *Service
	Active  func(ctx context.Context) bool
	// Tick is how often escalations are looked at (1 s by default).
	Tick time.Duration
}

// Run works until ctx ends.
func (w *Worker) Run(ctx context.Context) {
	tick := w.Tick
	if tick <= 0 {
		tick = time.Second
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	n := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-w.Service.kick:
		}
		if w.Active != nil && !w.Active(ctx) {
			continue
		}
		n++
		w.Once(ctx, n%2 == 1)
	}
}

// Once runs one pass; judge also re-judges the suppressions.
func (w *Worker) Once(ctx context.Context, judge bool) {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	s := w.Service
	s.expireShelves(cctx)
	if judge {
		s.judgeSuppression(cctx, nil)
	}
	s.escalate(cctx)
}
