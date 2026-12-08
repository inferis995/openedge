package qms

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/mesroles"
)

// DueReport is what one run of the due-date job did.
type DueReport struct {
	Reminded      int `json:"reminded"`
	Escalated     int `json:"escalated"`
	CheckDue      int `json:"check_due"`
	Organizations int `json:"organizations"`
}

type dueRow struct {
	org    int
	kind   string // nc, capa, action
	id     int64
	capa   int64
	number string
	title  string
	owner  sql.NullInt64
	due    time.Time
}

// RunDue reminds the owners of what is overdue (once), escalates what has
// been overdue escalate_after_days to the quality managers and the
// administrators (once), and tells a CAPA's owner its effectiveness check is
// due. skip: the organizations without the module.
//
//nolint:gocyclo // remind, escalate and the effectiveness checks, once each
func (s *Store) RunDue(ctx context.Context, skip map[int]bool) (DueReport, error) {
	var r DueReport
	now := s.now()
	rows, err := s.DB.QueryContext(ctx, `
		SELECT org_id, 'nc', id, 0::bigint, number, title, owner_id, due_at FROM quality_nc
			WHERE due_at < $1 AND status NOT IN ('closed','cancelled') AND (notified_due_at IS NULL OR escalated_at IS NULL)
		UNION ALL
		SELECT org_id, 'capa', id, id, number, title, owner_id, due_at FROM quality_capa
			WHERE due_at < $1 AND status NOT IN ('closed','cancelled') AND (notified_due_at IS NULL OR escalated_at IS NULL)
		UNION ALL
		SELECT a.org_id, 'action', a.id, a.capa_id, c.number, a.description, a.owner_id, a.due_at FROM quality_capa_actions a
			JOIN quality_capa c ON c.id = a.capa_id
			WHERE a.due_at < $1 AND a.status = 'open' AND c.status NOT IN ('closed','cancelled')
			AND (a.notified_due_at IS NULL OR a.escalated_at IS NULL)
		ORDER BY 1`, now)
	if err != nil {
		return r, err
	}
	var due []dueRow
	for rows.Next() {
		var d dueRow
		if err = rows.Scan(&d.org, &d.kind, &d.id, &d.capa, &d.number, &d.title, &d.owner, &d.due); err != nil {
			_ = rows.Close()
			return r, err
		}
		due = append(due, d)
	}
	_ = rows.Close()
	settings := map[int]Settings{}
	orgs := map[int]bool{}
	for _, d := range due {
		if skip[d.org] {
			continue
		}
		orgs[d.org] = true
		st, ok := settings[d.org]
		if !ok {
			if st, err = s.GetSettings(ctx, d.org); err != nil {
				continue
			}
			settings[d.org] = st
		}
		table := map[string]string{"nc": "quality_nc", "capa": "quality_capa", "action": "quality_capa_actions"}[d.kind]
		link := ncLink(d.id)
		what := "La non conformità " + d.number
		switch d.kind {
		case "capa":
			link, what = capaLink(d.id), "La CAPA "+d.number
		case "action":
			link, what = capaLink(d.capa), "Un'azione della CAPA "+d.number
		}
		// The owner, once.
		res, uerr := s.DB.ExecContext(ctx, `UPDATE `+table+` SET notified_due_at = $2 WHERE id = $1 AND notified_due_at IS NULL`, d.id, now)
		if uerr == nil {
			if n, _ := res.RowsAffected(); n > 0 && d.owner.Valid {
				s.notify(ctx, d.org, []int{int(d.owner.Int64)}, fmt.Sprintf("Scaduta: %s", d.number),
					fmt.Sprintf("%s (%s) è scaduta il %s.", what, d.title, d.due.Format("2006-01-02")), link)
				r.Reminded++
			}
		}
		// The managers, once, after the grace period.
		if now.Sub(d.due) < time.Duration(st.EscalateAfterDays)*24*time.Hour {
			continue
		}
		res, uerr = s.DB.ExecContext(ctx, `UPDATE `+table+` SET escalated_at = $2 WHERE id = $1 AND escalated_at IS NULL`, d.id, now)
		if uerr != nil {
			continue
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue
		}
		users, _ := mesroles.Users(ctx, s.DB, d.org, mesroles.QualityManager)
		s.notify(ctx, d.org, users, fmt.Sprintf("Escalation: %s in ritardo", d.number),
			fmt.Sprintf("%s (%s) è in ritardo dal %s.", what, d.title, d.due.Format("2006-01-02")), link)
		if d.kind == "nc" {
			_ = ncEvent(ctx, s.DB, d.org, d.id, "system", "escalated", "", "", "", map[string]interface{}{"users": users})
		}
		r.Escalated++
	}
	// Effectiveness checks that are due, once.
	rows, err = s.DB.QueryContext(ctx, `UPDATE quality_capa SET effectiveness_notified_at = $1
		WHERE status = 'verification' AND effectiveness_result = '' AND effectiveness_due_at <= $1 AND effectiveness_notified_at IS NULL
		RETURNING org_id, id, number, title, owner_id`, now)
	if err != nil {
		return r, err
	}
	type check struct {
		org           int
		id            int64
		number, title string
		owner         sql.NullInt64
	}
	var checks []check
	for rows.Next() {
		var c check
		if err = rows.Scan(&c.org, &c.id, &c.number, &c.title, &c.owner); err != nil {
			break
		}
		checks = append(checks, c)
	}
	_ = rows.Close()
	for _, c := range checks {
		if skip[c.org] {
			continue
		}
		orgs[c.org] = true
		users := []int{}
		if c.owner.Valid {
			users = append(users, int(c.owner.Int64))
		} else {
			users, _ = mesroles.Users(ctx, s.DB, c.org, mesroles.QualityManager)
		}
		s.notify(ctx, c.org, users, fmt.Sprintf("%s: verifica di efficacia", c.number),
			fmt.Sprintf("È il momento di verificare l'efficacia delle azioni della CAPA %s (%s).", c.number, c.title), capaLink(c.id))
		r.CheckDue++
	}
	r.Organizations = len(orgs)
	return r, nil
}
