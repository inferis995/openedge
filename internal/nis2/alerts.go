package nis2

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/lib/pq"
)

// Alert is a deadline warning to the security contacts.
type Alert struct {
	OrgID      int
	IncidentID int64
	Number     string
	Title      string
	Severity   string
	Stage      string
	StageName  string
	DueAt      time.Time
	// Threshold in hours before the deadline; 0 is the deadline passed.
	Threshold int
	Drill     bool
	UserIDs   []int
	Channels  []string
	Language  string
	Timezone  *time.Location
}

// Subject is the alert's one-line text.
func (al *Alert) Subject() string {
	prefix := ""
	if al.Drill {
		prefix = "[ESERCITAZIONE] "
	}
	if al.Threshold == 0 {
		return fmt.Sprintf("%sNIS2 %s: %s SCADUTA (%s)", prefix, al.Number, al.StageName, al.DueAt.In(al.Timezone).Format("02/01 15:04"))
	}
	return fmt.Sprintf("%sNIS2 %s: %s entro %d h (%s)", prefix, al.Number, al.StageName, al.Threshold, al.DueAt.In(al.Timezone).Format("02/01 15:04"))
}

// Body is the alert's text.
func (al *Alert) Body() string {
	b := fmt.Sprintf("Incidente %s — %s (gravità %s)\n%s: scadenza %s.\n", al.Number, al.Title, al.Severity, al.StageName,
		al.DueAt.In(al.Timezone).Format("2006-01-02 15:04 MST"))
	if al.Threshold == 0 {
		b += "La scadenza è passata e la comunicazione non risulta inviata.\n"
	}
	portal := "sul portale ACN"
	if al.Stage == StageGDPR {
		portal = "al Garante per la protezione dei dati personali, con la sua procedura online,"
	}
	b += "Prepara la bozza in OpenEdge (Sicurezza OT › Incidenti NIS2 › «Cosa inviare ora»), inviala " + portal + " e registra l'invio con il numero di protocollo.\n"
	if al.Drill {
		b += "Esercitazione: non inviare nulla all'autorità.\n"
	}
	return b
}

// Notifier delivers an alert; an error is logged and the alert is not
// retried (it is recorded as attempted).
type Notifier func(ctx context.Context, al *Alert) error

// RunResult says what a run did.
type RunResult struct {
	Checked int
	Sent    int
}

// dueThresholds are the thresholds a deadline has reached now, most
// urgent last: every threshold h with remaining ≤ h, and 0 once it passed
// (when overdue alerts are on).
func dueThresholds(remaining time.Duration, hours []int, overdue bool) []int {
	hs := append([]int(nil), hours...)
	sort.Sort(sort.Reverse(sort.IntSlice(hs)))
	var out []int
	for _, h := range hs {
		if remaining <= time.Duration(h)*time.Hour {
			out = append(out, h)
		}
	}
	if remaining <= 0 && overdue {
		out = append(out, 0)
	}
	return out
}

// RunDeadlines warns the security contacts of the deadlines coming up (at
// the organization's thresholds, e.g. 6 h and 1 h before) and of those
// passed: once per deadline and threshold, whichever server runs it, and
// only the most urgent warning when several are reached at once. Drills
// are warned too, marked as such. Organizations in skip (module off) are
// left out. An incident judged not significant is still looked at when it
// involved personal data: that notification does not depend on NIS2.
//
//nolint:gocyclo // per incident, per deadline, per threshold
func (s *Store) RunDeadlines(ctx context.Context, skipOrgs map[int]bool, notify Notifier) (RunResult, error) {
	var res RunResult
	skip := make([]int, 0, len(skipOrgs))
	for o, off := range skipOrgs {
		if off {
			skip = append(skip, o)
		}
	}
	// A closed incident still owes what was not sent: closing it before the
	// final report, or with a breach the authority was not told of, is normal.
	rows, err := s.DB.QueryContext(ctx, `SELECT `+incidentCols+incidentFrom+` WHERE x.status <> 'dismissed'
		AND (x.significant IS TRUE OR x.significant IS NULL AND x.status <> 'closed' OR x.impact->>'personal_data' = 'yes')
		AND NOT (x.org_id = ANY($1))`, pq.Array(skip))
	if err != nil {
		return res, err
	}
	list := []Incident{}
	for rows.Next() {
		x, serr := scanIncident(rows)
		if serr != nil {
			_ = rows.Close()
			return res, serr
		}
		list = append(list, *x)
	}
	if err = rows.Err(); err != nil {
		return res, err
	}
	if err = rows.Close(); err != nil {
		return res, err
	}
	settings := map[int]*Settings{}
	now := s.now()
	for i := range list {
		x := &list[i]
		res.Checked++
		st, ok := settings[x.OrgID]
		if !ok {
			if st, err = s.GetSettings(ctx, x.OrgID); err != nil {
				return res, err
			}
			settings[x.OrgID] = st
		}
		loc := s.Location(ctx, x.OrgID)
		subs, err := s.submissions(ctx, x.OrgID, x.ID)
		if err != nil {
			return res, err
		}
		ds := x.timeline(subs, loc, now)
		latest := latestOverdue(ds, StageProgress)
		for di := range ds {
			d := &ds[di]
			if d.DueAt == nil || !d.Required || (d.State != DeadlinePending && d.State != DeadlineOverdue) {
				continue
			}
			ths := dueThresholds(d.DueAt.Sub(now), st.AlertHours, st.AlertOverdue)
			if len(ths) == 0 {
				continue
			}
			fire := false
			for j, th := range ths {
				r, ierr := s.DB.ExecContext(ctx, `INSERT INTO incident_deadline_alerts (incident_id, stage, due_at, threshold) VALUES ($1, $2, $3, $4)
					ON CONFLICT DO NOTHING`, x.ID, d.Stage, *d.DueAt, th)
				if ierr != nil {
					return res, ierr
				}
				if n, _ := r.RowsAffected(); n > 0 && j == len(ths)-1 {
					fire = true
				}
			}
			// Months of progress reports missed together (the server was off,
			// the module was just switched on) are one warning, the latest's:
			// one report answers them all.
			if d.Stage == StageProgress && di < latest {
				fire = false
			}
			if !fire || notify == nil {
				continue
			}
			al := &Alert{OrgID: x.OrgID, IncidentID: x.ID, Number: x.Number, Title: x.Title, Severity: x.Severity, Stage: d.Stage,
				StageName: StageInfos[d.Stage].Name.In(st.Language), DueAt: *d.DueAt, Threshold: ths[len(ths)-1], Drill: x.Drill,
				Channels: st.AlertChannels, Language: st.Language, Timezone: loc}
			if al.UserIDs, err = s.contacts(ctx, x); err != nil {
				return res, err
			}
			result := "sent"
			if err := notify(ctx, al); err != nil {
				result = "error: " + err.Error()
			} else {
				res.Sent++
			}
			_, _ = s.DB.ExecContext(ctx, `UPDATE incident_deadline_alerts SET result = $5 WHERE incident_id = $1 AND stage = $2 AND due_at = $3 AND threshold = $4`,
				x.ID, d.Stage, *d.DueAt, al.Threshold, result)
			_ = s.addTimeline(ctx, s.DB, x.OrgID, x.ID, now, "alert", al.Subject(), map[string]interface{}{"stage": d.Stage, "threshold": al.Threshold,
				"result": result, "users": len(al.UserIDs)}, nil)
		}
	}
	return res, nil
}

// latestOverdue is the index of the last overdue deadline of a stage (-1:
// none).
func latestOverdue(ds []Deadline, stage string) int {
	last := -1
	for i := range ds {
		if ds[i].Stage == stage && ds[i].State == DeadlineOverdue {
			last = i
		}
	}
	return last
}

// contacts are who a deadline warning reaches: the team's contacts and
// the incident's handler; without any, the organization's administrators.
func (s *Store) contacts(ctx context.Context, x *Incident) ([]int, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT user_id FROM nis2_team WHERE org_id = $1 AND contact
		UNION SELECT handler_user_id FROM incidents WHERE id = $2 AND handler_user_id IS NOT NULL`, x.OrgID, x.ID)
	if err != nil {
		return nil, err
	}
	var ids []int
	for rows.Next() {
		var id int
		if err = rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	if len(ids) > 0 {
		return ids, nil
	}
	rows, err = s.DB.QueryContext(ctx, `SELECT id FROM users WHERE org_id = $1 AND role = 'admin'`, x.OrgID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
