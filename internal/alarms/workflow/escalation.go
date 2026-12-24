package workflow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/bg"
)

// ── Policies ────────────────────────────────────────────────────────────

const policySelect = `SELECT id, name, description, priorities, levels, repeat_count, repeat_interval_s, stop_on_clear, enabled
	FROM alarm_escalation_policies`

func scanPolicy(row interface{ Scan(...interface{}) error }) (*alarms.EscalationPolicy, error) {
	var p alarms.EscalationPolicy
	var prios pq.Int64Array
	var levels []byte
	if err := row.Scan(&p.ID, &p.Name, &p.Description, &prios, &levels, &p.RepeatCount, &p.RepeatIntervalS, &p.StopOnClear, &p.Enabled); err != nil {
		return nil, err
	}
	p.Priorities = []int{}
	for _, x := range prios {
		p.Priorities = append(p.Priorities, int(x))
	}
	if err := json.Unmarshal(levels, &p.Levels); err != nil {
		return nil, err
	}
	return &p, nil
}

// Policies lists the organization's escalation policies.
func (s *Service) Policies(ctx context.Context, org int) ([]alarms.EscalationPolicy, error) {
	rows, err := s.DB.QueryContext(ctx, policySelect+` WHERE org_id = $1 ORDER BY id`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []alarms.EscalationPolicy{}
	for rows.Next() {
		p, err := scanPolicy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// Policy reads one.
func (s *Service) Policy(ctx context.Context, org, id int) (*alarms.EscalationPolicy, error) {
	p, err := scanPolicy(s.DB.QueryRowContext(ctx, policySelect+` WHERE org_id = $1 AND id = $2`, org, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return p, err
}

// checkRecipients: the users and schedules a policy names are the
// organization's.
func (s *Service) checkRecipients(ctx context.Context, org int, p *alarms.EscalationPolicy) error {
	for i, l := range p.Levels {
		if len(l.UserIDs) > 0 {
			var n int
			if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE org_id = $1 AND id = ANY($2)`,
				org, pq.Array(l.UserIDs)).Scan(&n); err != nil {
				return err
			}
			if n != len(uniq(l.UserIDs)) {
				return coded("invalid_policy", fmt.Errorf("level %d: a user is not of this organization", i+1))
			}
		}
		if len(l.ScheduleIDs) > 0 {
			var n int
			if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM oncall_schedules WHERE org_id = $1 AND id = ANY($2)`,
				org, pq.Array(l.ScheduleIDs)).Scan(&n); err != nil {
				return err
			}
			if n != len(uniq(l.ScheduleIDs)) {
				return coded("invalid_policy", fmt.Errorf("level %d: an on-call schedule is not of this organization", i+1))
			}
		}
	}
	return nil
}

func uniq(ids []int) []int {
	seen := map[int]bool{}
	var out []int
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// SavePolicy creates (id 0) or replaces a policy.
func (s *Service) SavePolicy(ctx context.Context, org int, p *alarms.EscalationPolicy) (*alarms.EscalationPolicy, error) {
	if err := p.Validate(); err != nil {
		return nil, coded("invalid_policy", err)
	}
	if err := s.checkRecipients(ctx, org, p); err != nil {
		return nil, err
	}
	if p.Priorities == nil {
		p.Priorities = []int{}
	}
	levels, _ := json.Marshal(p.Levels)
	var err error
	if p.ID == 0 {
		err = s.DB.QueryRowContext(ctx, `INSERT INTO alarm_escalation_policies
			(org_id, name, description, priorities, levels, repeat_count, repeat_interval_s, stop_on_clear, enabled)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`,
			org, p.Name, p.Description, pq.Array(p.Priorities), string(levels), p.RepeatCount, p.RepeatIntervalS, p.StopOnClear, p.Enabled).Scan(&p.ID)
	} else {
		var res sql.Result
		res, err = s.DB.ExecContext(ctx, `UPDATE alarm_escalation_policies SET name = $3, description = $4, priorities = $5,
			levels = $6, repeat_count = $7, repeat_interval_s = $8, stop_on_clear = $9, enabled = $10, updated_at = NOW()
			WHERE org_id = $1 AND id = $2`,
			org, p.ID, p.Name, p.Description, pq.Array(p.Priorities), string(levels), p.RepeatCount, p.RepeatIntervalS, p.StopOnClear, p.Enabled)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return nil, ErrNotFound
			}
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "unique") || strings.Contains(err.Error(), "duplicate") {
			return nil, coded("duplicate", fmt.Errorf("a policy named %q exists already", p.Name))
		}
		return nil, err
	}
	return p, nil
}

// DeletePolicy deletes a policy; the escalations running under it stop.
func (s *Service) DeletePolicy(ctx context.Context, org, id int) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM alarm_escalation_policies WHERE org_id = $1 AND id = $2`, org, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// policyFor is the policy an alarm escalates by: its definition's, else the
// organization's first enabled one that covers its priority.
func (s *Service) policyFor(ctx context.Context, e *event) *alarms.EscalationPolicy {
	if e.DefPolicy != nil {
		if p, err := s.Policy(ctx, e.OrgID, *e.DefPolicy); err == nil && p.Enabled {
			return p
		}
	}
	rows, err := s.DB.QueryContext(ctx, policySelect+` WHERE org_id = $1 AND enabled ORDER BY id`, e.OrgID)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if p, err := scanPolicy(rows); err == nil && p.Covers(e.Priority) {
			return p
		}
	}
	if err := rows.Err(); err != nil {
		log.Printf("[ALARM-WF] the escalation policy of alarm %d: %v", e.ID, err)
	}
	return nil
}

// startEscalation starts (or restarts, when the alarm comes back on the
// screen) the escalation of an occurrence, now.
func (s *Service) startEscalation(ctx context.Context, e *event) {
	p := s.policyFor(ctx, e)
	if p == nil || len(p.Levels) == 0 {
		return
	}
	now := s.now()
	first := p.At(now, alarms.EscalationStep{Cycle: 0, Level: 1})
	if _, err := s.DB.ExecContext(ctx, `
		INSERT INTO alarm_escalations (event_id, org_id, policy_id, started_at, cycle, level, next_at, stopped_at, stop_reason)
		VALUES ($1, $2, $3, $4, 0, 0, $5, NULL, '')
		ON CONFLICT (event_id) DO UPDATE SET policy_id = EXCLUDED.policy_id, started_at = EXCLUDED.started_at,
			cycle = 0, level = 0, next_at = EXCLUDED.next_at, stopped_at = NULL, stop_reason = ''`,
		e.ID, e.OrgID, p.ID, now, first); err != nil {
		log.Printf("[ALARM-WF] starting the escalation of alarm %d: %v", e.ID, err)
		return
	}
	s.wake()
}

// stopEscalation stops an occurrence's escalation, saying why.
func (s *Service) stopEscalation(ctx context.Context, eventID int, why string) {
	if _, err := s.DB.ExecContext(ctx, `UPDATE alarm_escalations SET stopped_at = $2, stop_reason = $3, next_at = NULL
		WHERE event_id = $1 AND stopped_at IS NULL`, eventID, s.now(), why); err != nil {
		log.Printf("[ALARM-WF] stopping the escalation of alarm %d: %v", eventID, err)
	}
}

// sendJob is one level to send, decided under the row lock and sent after.
type sendJob struct {
	e      *event
	policy *alarms.EscalationPolicy
	step   alarms.EscalationStep
}

// escalate sends the levels that are due. Rows are claimed FOR UPDATE SKIP
// LOCKED: two servers on one database never send a level twice.
func (s *Service) escalate(ctx context.Context) {
	now := s.now()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, `SELECT event_id, org_id, policy_id, started_at, cycle, level FROM alarm_escalations
		WHERE stopped_at IS NULL AND next_at IS NOT NULL AND next_at <= $1 ORDER BY next_at LIMIT 50 FOR UPDATE SKIP LOCKED`, now)
	if err != nil {
		log.Printf("[ALARM-WF] escalations: %v", err)
		return
	}
	type due struct {
		event, org int
		policy     sql.NullInt64
		start      time.Time
		done       alarms.EscalationStep
	}
	var list []due
	for rows.Next() {
		var d due
		if rows.Scan(&d.event, &d.org, &d.policy, &d.start, &d.done.Cycle, &d.done.Level) == nil {
			list = append(list, d)
		}
	}
	if err := rows.Err(); err != nil {
		log.Printf("[ALARM-WF] escalations due: %v", err)
	}
	_ = rows.Close()
	var jobs []sendJob
	stop := func(id int, why string) {
		_, _ = tx.ExecContext(ctx, `UPDATE alarm_escalations SET stopped_at = $2, stop_reason = $3, next_at = NULL WHERE event_id = $1`, id, now, why)
	}
	for _, d := range list {
		e, err := loadEvent(ctx, tx, d.org, d.event)
		if err != nil {
			stop(d.event, "alarm gone")
			continue
		}
		if !d.policy.Valid {
			stop(d.event, "policy deleted")
			continue
		}
		p, err := scanPolicy(tx.QueryRowContext(ctx, policySelect+` WHERE org_id = $1 AND id = $2`, d.org, d.policy.Int64))
		switch {
		case err != nil || !p.Enabled:
			stop(d.event, "policy disabled")
			continue
		case e.Acked != nil:
			stop(d.event, "acknowledged")
			continue
		case e.Cleared != nil && (p.StopOnClear || !e.occ().Open()):
			stop(d.event, "cleared")
			continue
		case e.Hidden != "":
			stop(d.event, e.Hidden)
			continue
		}
		fire, ok, _, nextAt := p.Due(d.start, now, d.done)
		var next interface{}
		if !nextAt.IsZero() {
			next = nextAt
		}
		if ok {
			_, err = tx.ExecContext(ctx, `UPDATE alarm_escalations SET cycle = $2, level = $3, next_at = $4, last_sent_at = $5,
				stopped_at = CASE WHEN $4::timestamptz IS NULL THEN $5::timestamptz END,
				stop_reason = CASE WHEN $4::timestamptz IS NULL THEN 'completed' ELSE '' END
				WHERE event_id = $1`, d.event, fire.Cycle, fire.Level, next, now)
			jobs = append(jobs, sendJob{e: e, policy: p, step: fire})
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE alarm_escalations SET next_at = $2 WHERE event_id = $1`, d.event, next)
		}
		if err != nil {
			log.Printf("[ALARM-WF] escalation of alarm %d: %v", d.event, err)
		}
	}
	if err := tx.Commit(); err != nil {
		log.Printf("[ALARM-WF] escalations: %v", err)
		return
	}
	for _, j := range jobs {
		s.send(ctx, j)
	}
}

// Recipients is who an escalation level reached.
type Recipients struct {
	Users    []string `json:"users,omitempty"`
	Emails   []string `json:"emails,omitempty"`
	Channels []string `json:"channels,omitempty"`
	OnCall   []string `json:"on_call,omitempty"`
	Errors   []string `json:"errors,omitempty"`
}

// send resolves a level's recipients and sends it.
func (s *Service) send(ctx context.Context, j sendJob) {
	l := j.policy.Levels[j.step.Level-1]
	now := s.now()
	var rc Recipients
	emails := map[string]bool{}
	var userIDs []int
	addUser := func(id int) {
		var name, email string
		if err := s.DB.QueryRowContext(ctx, `SELECT username, COALESCE(email, '') FROM users WHERE id = $1 AND org_id = $2`,
			id, j.e.OrgID).Scan(&name, &email); err != nil {
			return
		}
		rc.Users = append(rc.Users, name)
		userIDs = append(userIDs, id)
		if email != "" {
			emails[email] = true
		} else {
			rc.Errors = append(rc.Errors, name+" has no email address")
		}
	}
	for _, id := range l.UserIDs {
		addUser(id)
	}
	for _, sid := range l.ScheduleIDs {
		oc, ok, err := s.onCall(ctx, j.e.OrgID, sid, now)
		if err != nil || !ok {
			rc.Errors = append(rc.Errors, fmt.Sprintf("nobody on call in schedule %d", sid))
			continue
		}
		n := len(rc.Users)
		addUser(oc.UserID)
		if len(rc.Users) > n {
			rc.OnCall = append(rc.OnCall, rc.Users[len(rc.Users)-1])
		}
	}
	for _, e := range l.Emails {
		emails[e] = true
	}
	for e := range emails {
		rc.Emails = append(rc.Emails, e)
	}
	sort.Strings(rc.Emails)
	rc.Channels = l.Channels
	msg := s.message(ctx, j)
	if s.Notify != nil {
		sctx, cancel := context.WithTimeout(ctx, time.Minute)
		// At the same time: a mail relay that does not answer must not use up
		// the time of the others.
		var mu sync.Mutex
		var wg sync.WaitGroup
		send := func(prefix string, fn func() error) {
			wg.Add(1)
			bg.Go("alarm escalation", func() {
				defer wg.Done()
				if err := fn(); err != nil {
					mu.Lock()
					rc.Errors = append(rc.Errors, prefix+err.Error())
					mu.Unlock()
				}
			})
		}
		if len(rc.Emails) > 0 {
			send("email: ", func() error { return s.Notify.Email(sctx, rc.Emails, msg.Subject, msg.Body) })
		}
		if len(rc.Channels) > 0 {
			send("", func() error { return s.Notify.Channels(sctx, rc.Channels, &msg) })
		}
		// The users reached by email also get it on their phones.
		if len(userIDs) > 0 {
			send("push: ", func() error { return s.Notify.Push(sctx, userIDs, &msg) })
		}
		wg.Wait()
		cancel()
	}
	st := j.e.occ().State()
	t := j.e.transition(alarms.ActEscalate, st, "system", fmt.Sprintf("%s: level %d", j.policy.Name, j.step.Level), now)
	t.Level = j.step.Level
	record(ctx, s.DB, &t, map[string]interface{}{"policy_id": j.policy.ID, "policy": j.policy.Name, "level": j.step.Level,
		"cycle": j.step.Cycle, "recipients": rc})
	s.publish(&t)
}

func (s *Service) message(ctx context.Context, j sendJob) EscalationMessage {
	e := j.e
	var cause, consequence, action string
	if e.DefinitionID != nil {
		_ = s.DB.QueryRowContext(ctx, `SELECT cause, consequence, corrective_action FROM alarm_definitions WHERE id = $1`,
			*e.DefinitionID).Scan(&cause, &consequence, &action)
	}
	var v float64
	if e.Value != nil {
		v = *e.Value
	}
	m := EscalationMessage{OrgID: e.OrgID, EventID: e.ID, Level: j.step.Level, Cycle: j.step.Cycle, Policy: j.policy.Name,
		TagAlias: e.Alias, Severity: e.Severity, Priority: e.Priority, Message: e.Message, Value: v, RaisedAt: e.Raised}
	if e.DefinitionID != nil {
		m.DefinitionID = *e.DefinitionID
	}
	m.Subject = fmt.Sprintf("[OpenEdge][%s] Escalation level %d — %s: %s", fmtPriority(e.Priority), j.step.Level, e.Alias, e.Message)
	var b strings.Builder
	fmt.Fprintf(&b, "Alarm not acknowledged: escalation level %d of %q", j.step.Level, j.policy.Name)
	if j.step.Cycle > 0 {
		fmt.Fprintf(&b, " (repeat %d)", j.step.Cycle)
	}
	fmt.Fprintf(&b, ".\n\nPriority: %s (%s)\nTag:      %s\nMessage:  %s\nValue:    %g\nRaised:   %s\nState:    %s\nAlarm id: %d\n",
		fmtPriority(e.Priority), alarms.PriorityName(e.Priority), e.Alias, e.Message, v, e.Raised.UTC().Format(time.RFC3339), e.occ().State(), e.ID)
	for _, x := range [][2]string{{"Cause", cause}, {"Consequence", consequence}, {"Corrective action", action}} {
		if x[1] != "" {
			fmt.Fprintf(&b, "\n%s: %s", x[0], x[1])
		}
	}
	b.WriteString("\n\nAcknowledge the alarm to stop the escalation.\n")
	m.Body = b.String()
	return m
}

// ── On-call schedules ───────────────────────────────────────────────────

// Schedule is an on-call rotation of the organization.
type Schedule struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	alarms.OnCallSchedule
	Overrides []Override `json:"overrides"`
}

// Override is a schedule's override, as stored.
type Override struct {
	ID         int       `json:"id"`
	ScheduleID int       `json:"schedule_id"`
	UserID     int       `json:"user_id"`
	Username   string    `json:"username"`
	StartsAt   time.Time `json:"starts_at"`
	EndsAt     time.Time `json:"ends_at"`
	Reason     string    `json:"reason"`
	CreatedBy  string    `json:"created_by"`
}

const scheduleSelect = `SELECT id, name, description, enabled, timezone, rotation, handoff_time, handoff_weekday,
	to_char(start_date, 'YYYY-MM-DD'), participants FROM oncall_schedules`

func scanSchedule(row interface{ Scan(...interface{}) error }) (*Schedule, error) {
	var sc Schedule
	var parts pq.Int64Array
	if err := row.Scan(&sc.ID, &sc.Name, &sc.Description, &sc.Enabled, &sc.Timezone, &sc.Rotation, &sc.HandoffTime,
		&sc.HandoffWeekday, &sc.StartDate, &parts); err != nil {
		return nil, err
	}
	sc.Participants = []int{}
	for _, p := range parts {
		sc.Participants = append(sc.Participants, int(p))
	}
	sc.Overrides = []Override{}
	return &sc, nil
}

func (s *Service) overrides(ctx context.Context, org, scheduleID int, after time.Time) ([]Override, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT o.id, o.schedule_id, o.user_id, u.username, o.starts_at, o.ends_at, o.reason, o.created_by
		FROM oncall_overrides o JOIN users u ON u.id = o.user_id
		WHERE o.org_id = $1 AND o.schedule_id = $2 AND o.ends_at > $3 ORDER BY o.id`, org, scheduleID, after)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Override{}
	for rows.Next() {
		var o Override
		if err := rows.Scan(&o.ID, &o.ScheduleID, &o.UserID, &o.Username, &o.StartsAt, &o.EndsAt, &o.Reason, &o.CreatedBy); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// Schedules lists the organization's on-call schedules, with the overrides
// not over yet.
func (s *Service) Schedules(ctx context.Context, org int) ([]Schedule, error) {
	rows, err := s.DB.QueryContext(ctx, scheduleSelect+` WHERE org_id = $1 ORDER BY id`, org)
	if err != nil {
		return nil, err
	}
	var out []Schedule
	for rows.Next() {
		sc, serr := scanSchedule(rows)
		if serr != nil {
			_ = rows.Close()
			return nil, serr
		}
		out = append(out, *sc)
	}
	_ = rows.Close()
	if out == nil {
		out = []Schedule{}
	}
	for i := range out {
		if out[i].Overrides, err = s.overrides(ctx, org, out[i].ID, s.now()); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// GetSchedule reads one.
func (s *Service) GetSchedule(ctx context.Context, org, id int) (*Schedule, error) {
	sc, err := scanSchedule(s.DB.QueryRowContext(ctx, scheduleSelect+` WHERE org_id = $1 AND id = $2`, org, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	sc.Overrides, err = s.overrides(ctx, org, id, s.now())
	return sc, err
}

func (s *Service) checkUsers(ctx context.Context, org int, ids []int) error {
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE org_id = $1 AND id = ANY($2)`, org, pq.Array(ids)).Scan(&n); err != nil {
		return err
	}
	if n != len(uniq(ids)) {
		return coded("invalid_schedule", errors.New("a participant is not a user of this organization"))
	}
	return nil
}

// SaveSchedule creates (id 0) or replaces a schedule (its overrides stay).
func (s *Service) SaveSchedule(ctx context.Context, org int, sc *Schedule) (*Schedule, error) {
	sc.Name = strings.TrimSpace(sc.Name)
	if sc.Name == "" || len(sc.Name) > 200 {
		return nil, coded("invalid_schedule", errors.New("a schedule needs a name (at most 200 characters)"))
	}
	if err := sc.Validate(); err != nil {
		return nil, coded("invalid_schedule", err)
	}
	if err := s.checkUsers(ctx, org, sc.Participants); err != nil {
		return nil, err
	}
	var err error
	if sc.ID == 0 {
		err = s.DB.QueryRowContext(ctx, `INSERT INTO oncall_schedules (org_id, name, description, timezone, rotation, handoff_time,
			handoff_weekday, start_date, participants, enabled) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`,
			org, sc.Name, sc.Description, sc.Timezone, sc.Rotation, sc.HandoffTime, sc.HandoffWeekday, sc.StartDate,
			pq.Array(sc.Participants), sc.Enabled).Scan(&sc.ID)
	} else {
		var res sql.Result
		res, err = s.DB.ExecContext(ctx, `UPDATE oncall_schedules SET name = $3, description = $4, timezone = $5, rotation = $6,
			handoff_time = $7, handoff_weekday = $8, start_date = $9, participants = $10, enabled = $11, updated_at = NOW()
			WHERE org_id = $1 AND id = $2`, org, sc.ID, sc.Name, sc.Description, sc.Timezone, sc.Rotation, sc.HandoffTime,
			sc.HandoffWeekday, sc.StartDate, pq.Array(sc.Participants), sc.Enabled)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return nil, ErrNotFound
			}
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "unique") || strings.Contains(err.Error(), "duplicate") {
			return nil, coded("duplicate", fmt.Errorf("a schedule named %q exists already", sc.Name))
		}
		return nil, err
	}
	return s.GetSchedule(ctx, org, sc.ID)
}

// DeleteSchedule deletes a schedule and its overrides.
func (s *Service) DeleteSchedule(ctx context.Context, org, id int) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM oncall_schedules WHERE org_id = $1 AND id = $2`, org, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// AddOverride puts a user of the organization on call for a while.
func (s *Service) AddOverride(ctx context.Context, org, scheduleID int, o *Override, by string) (*Override, error) {
	if _, err := s.GetSchedule(ctx, org, scheduleID); err != nil {
		return nil, err
	}
	if !o.EndsAt.After(o.StartsAt) {
		return nil, coded("invalid_override", errors.New("an override ends after it starts"))
	}
	if o.EndsAt.Sub(o.StartsAt) > 90*24*time.Hour {
		return nil, coded("invalid_override", errors.New("an override lasts at most 90 days"))
	}
	if err := s.checkUsers(ctx, org, []int{o.UserID}); err != nil {
		return nil, err
	}
	o.ScheduleID, o.CreatedBy = scheduleID, by
	err := s.DB.QueryRowContext(ctx, `INSERT INTO oncall_overrides (schedule_id, org_id, user_id, starts_at, ends_at, reason, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`, scheduleID, org, o.UserID, o.StartsAt, o.EndsAt, strings.TrimSpace(o.Reason), by).Scan(&o.ID)
	if err != nil {
		return nil, err
	}
	_ = s.DB.QueryRowContext(ctx, `SELECT username FROM users WHERE id = $1`, o.UserID).Scan(&o.Username)
	return o, nil
}

// DeleteOverride removes an override.
func (s *Service) DeleteOverride(ctx context.Context, org, scheduleID, id int) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM oncall_overrides WHERE org_id = $1 AND schedule_id = $2 AND id = $3`, org, scheduleID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Service) onCall(ctx context.Context, org, scheduleID int, at time.Time) (alarms.OnCall, bool, error) {
	sc, err := s.GetSchedule(ctx, org, scheduleID)
	if err != nil {
		return alarms.OnCall{}, false, err
	}
	if !sc.Enabled {
		return alarms.OnCall{}, false, nil
	}
	ov, err := s.overrides(ctx, org, scheduleID, at.Add(-90*24*time.Hour))
	if err != nil {
		return alarms.OnCall{}, false, err
	}
	list := make([]alarms.OnCallOverride, 0, len(ov))
	for _, o := range ov {
		list = append(list, alarms.OnCallOverride{UserID: o.UserID, Start: o.StartsAt, End: o.EndsAt})
	}
	oc, ok := sc.At(at, list)
	return oc, ok, nil
}

// OnCallNow is who is on call in a schedule at an instant.
type OnCallNow struct {
	ScheduleID int        `json:"schedule_id"`
	Schedule   string     `json:"schedule"`
	Timezone   string     `json:"timezone"`
	OnCall     bool       `json:"on_call"`
	UserID     int        `json:"user_id,omitempty"`
	Username   string     `json:"username,omitempty"`
	FullName   string     `json:"full_name,omitempty"`
	Email      string     `json:"email,omitempty"`
	From       *time.Time `json:"from,omitempty"`
	Until      *time.Time `json:"until,omitempty"`
	Override   bool       `json:"override"`
}

// WhoIsOnCall answers, for every enabled schedule of the organization (or
// only scheduleID), who is on call at at.
func (s *Service) WhoIsOnCall(ctx context.Context, org, scheduleID int, at time.Time) ([]OnCallNow, error) {
	list, err := s.Schedules(ctx, org)
	if err != nil {
		return nil, err
	}
	out := []OnCallNow{}
	for i := range list {
		sc := &list[i]
		if (scheduleID > 0 && sc.ID != scheduleID) || (scheduleID == 0 && !sc.Enabled) {
			continue
		}
		r := OnCallNow{ScheduleID: sc.ID, Schedule: sc.Name, Timezone: sc.Timezone}
		oc, ok, err := s.onCall(ctx, org, sc.ID, at)
		if err != nil {
			return nil, err
		}
		if ok {
			r.OnCall, r.UserID, r.Override = true, oc.UserID, oc.Override
			from, until := oc.From, oc.Until
			r.From, r.Until = &from, &until
			_ = s.DB.QueryRowContext(ctx, `SELECT username, COALESCE(full_name, ''), COALESCE(email, '') FROM users WHERE id = $1`,
				oc.UserID).Scan(&r.Username, &r.FullName, &r.Email)
		}
		out = append(out, r)
	}
	if scheduleID > 0 && len(out) == 0 {
		return nil, ErrNotFound
	}
	return out, nil
}
