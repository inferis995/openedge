package assessment

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Remediation actions: what is done about a gap. There is one generic
// table (remediation_actions) whose source names where the action comes
// from — an assessment's gap here, a vulnerability or an incident in later
// blocks — rather than one more kind of task per module. CAPA actions
// (quality_nc) need a CAPA and its 8D, CMMS work orders an asset and the
// maintenance module: neither fits a governance gap of an organization
// that may use no other module (a consultancy-only organization).
//
// The actions of an incident (source 'incident', module nis2_incidents) are
// the incident team's: they are neither listed nor changed here.

// Action statuses.
const (
	ActionOpen       = "open"
	ActionInProgress = "in_progress"
	ActionDone       = "done"
	ActionCancelled  = "cancelled"
)

// Action is a remediation action.
type Action struct {
	ID               int64      `json:"id"`
	Source           string     `json:"source"`
	AssessmentID     *int64     `json:"assessment_id,omitempty"`
	AssessmentNumber string     `json:"assessment_number,omitempty"`
	Framework        string     `json:"framework,omitempty"`
	QuestionID       string     `json:"question_id,omitempty"`
	ZoneName         string     `json:"zone,omitempty"`
	Title            string     `json:"title"`
	Description      string     `json:"description"`
	OwnerID          *int       `json:"owner_id,omitempty"`
	Owner            string     `json:"owner"`
	DueAt            *string    `json:"due_at,omitempty"`
	Status           string     `json:"status"`
	Horizon          string     `json:"horizon"`
	Risk             float64    `json:"risk"`
	EffortDays       float64    `json:"effort_days"`
	Notes            string     `json:"notes"`
	Overdue          bool       `json:"overdue"`
	CreatedBy        string     `json:"created_by"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
	DoneAt           *time.Time `json:"done_at,omitempty"`
}

const actionCols = `x.id, x.source, x.assessment_id, COALESCE(a.number, ''), x.framework, x.question_id, x.zone_name, x.title, x.description,
	x.owner_id, x.owner_name, to_char(x.due_at, 'YYYY-MM-DD'), x.status, x.horizon, x.risk, x.effort_days, x.notes,
	(x.status IN ('open','in_progress') AND COALESCE(x.due_at < CURRENT_DATE, FALSE)), x.created_by, x.created_at, x.updated_at, x.done_at`

const actionFrom = ` FROM remediation_actions x LEFT JOIN assessments a ON a.id = x.assessment_id AND a.org_id = x.org_id `

func scanAction(r scanner) (*Action, error) {
	var x Action
	var aid sql.NullInt64
	var owner sql.NullInt64
	var due sql.NullString
	if err := r.Scan(&x.ID, &x.Source, &aid, &x.AssessmentNumber, &x.Framework, &x.QuestionID, &x.ZoneName, &x.Title, &x.Description,
		&owner, &x.Owner, &due, &x.Status, &x.Horizon, &x.Risk, &x.EffortDays, &x.Notes, &x.Overdue, &x.CreatedBy, &x.CreatedAt,
		&x.UpdatedAt, &x.DoneAt); err != nil {
		return nil, err
	}
	if aid.Valid {
		x.AssessmentID = &aid.Int64
	}
	if owner.Valid {
		v := int(owner.Int64)
		x.OwnerID = &v
	}
	if due.Valid {
		x.DueAt = &due.String
	}
	return &x, nil
}

// ActionFilter narrows the list.
type ActionFilter struct {
	AssessmentID int64
	Status       string
	OwnerID      int
	Overdue      bool
}

// ListActions lists the organization's actions: highest risk first, then
// due date.
func (s *Store) ListActions(ctx context.Context, org int, f ActionFilter) ([]Action, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+actionCols+actionFrom+` WHERE x.org_id = $1 AND x.source <> 'incident'
		AND ($2 = 0 OR x.assessment_id = $2) AND ($3 = '' OR x.status = ANY(string_to_array($3, ',')))
		AND ($4 = 0 OR x.owner_id = $4) AND (NOT $5 OR (x.status IN ('open','in_progress') AND x.due_at < CURRENT_DATE))
		ORDER BY (x.status IN ('done','cancelled')), x.risk DESC, x.due_at NULLS LAST, x.id`, org, f.AssessmentID, f.Status, f.OwnerID, f.Overdue)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Action{}
	for rows.Next() {
		x, err := scanAction(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *x)
	}
	return out, rows.Err()
}

// GetAction returns one action.
func (s *Store) GetAction(ctx context.Context, org int, aid int64) (*Action, error) {
	x, err := scanAction(s.DB.QueryRowContext(ctx, `SELECT `+actionCols+actionFrom+` WHERE x.id = $1 AND x.org_id = $2 AND x.source <> 'incident'`, aid, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return x, err
}

// ownerName checks an owner is the organization's (or one of its
// assessors) and returns their name.
func (s *Store) ownerName(ctx context.Context, org, uid int) (string, error) {
	var name string
	err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(full_name, ''), username) FROM users WHERE id = $1
		AND (org_id = $2 OR id IN (SELECT user_id FROM assessment_assignments WHERE org_id = $2))`, uid, org).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", invalid("user %d is not a user of this organization", uid)
	}
	return name, err
}

// dueFor is the default due date of a horizon.
func dueFor(h string, now time.Time) string {
	days := 90
	switch h {
	case HorizonQuickWin:
		days = 30
	case Horizon12Months:
		days = 365
	}
	return now.AddDate(0, 0, days).Format("2006-01-02")
}

// GapActionsInput turns gaps into actions.
type GapActionsInput struct {
	// Keys are the gaps (framework|question|zone id); all gaps when empty.
	Keys    []string `json:"keys"`
	OwnerID *int     `json:"owner_id"`
	// MinRisk: only the gaps with at least this risk (when Keys is empty).
	MinRisk float64 `json:"min_risk"`
}

// ActionsFromGaps makes one action per gap of the assessment (a gap that
// has one keeps it): the remediation hint as title, the question and the
// assessor's notes as description, due by the gap's horizon.
func (s *Store) ActionsFromGaps(ctx context.Context, org int, id int64, in *GapActionsInput, a *Actor) ([]Action, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	cur, err := s.Get(ctx, org, id, a)
	if err != nil {
		return nil, err
	}
	res, err := s.Score(ctx, org, id)
	if err != nil {
		return nil, err
	}
	owner := ""
	if in.OwnerID != nil {
		if owner, err = s.ownerName(ctx, org, *in.OwnerID); err != nil {
			return nil, err
		}
	}
	known := map[string]bool{}
	for gi := range res.Gaps {
		known[AnswerKey(res.Gaps[gi].Framework, res.Gaps[gi].QuestionID, res.Gaps[gi].ZoneID)] = true
	}
	want := map[string]bool{}
	for _, k := range in.Keys {
		if !known[k] {
			return nil, invalid("%s is not a gap of this assessment", k)
		}
		want[k] = true
	}
	now := time.Now()
	out := []Action{}
	for gi := range res.Gaps {
		g := &res.Gaps[gi]
		k := AnswerKey(g.Framework, g.QuestionID, g.ZoneID)
		if len(want) > 0 && !want[k] || len(want) == 0 && g.Risk < in.MinRisk {
			continue
		}
		title := "[" + g.QuestionID + "] " + g.Remediation.In(cur.Language)
		if g.Zone != "" {
			title += " (" + g.Zone + ")"
		}
		if len(title) > 300 {
			title = title[:297] + "…"
		}
		desc := g.Text.In(cur.Language)
		if g.Notes != "" {
			desc += "\n\n" + g.Notes
		}
		var aid int64
		err = s.DB.QueryRowContext(ctx, `INSERT INTO remediation_actions (org_id, source, assessment_id, framework, question_id, zone_name, title,
			description, owner_id, owner_name, due_at, horizon, risk, effort_days, created_by)
			VALUES ($1, 'assessment', $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
			ON CONFLICT (assessment_id, framework, question_id, zone_name) WHERE assessment_id IS NOT NULL AND status <> 'cancelled' DO NOTHING
			RETURNING id`, org, id, g.Framework, g.QuestionID, g.Zone, title, desc, in.OwnerID, owner, dueFor(g.Horizon, now), g.Horizon,
			g.Risk, g.EffortDays, a.Username).Scan(&aid)
		if errors.Is(err, sql.ErrNoRows) {
			// It had one already.
			err = s.DB.QueryRowContext(ctx, `SELECT id FROM remediation_actions WHERE org_id = $1 AND assessment_id = $2 AND framework = $3
				AND question_id = $4 AND zone_name = $5 AND status <> 'cancelled'`, org, id, g.Framework, g.QuestionID, g.Zone).Scan(&aid)
		}
		if err != nil {
			return nil, err
		}
		x, err := s.GetAction(ctx, org, aid)
		if err != nil {
			return nil, err
		}
		out = append(out, *x)
	}
	return out, nil
}

// ActionInput creates or changes an action. Nil fields are left as they
// are; OwnerID 0 clears the owner, DueAt "" clears the date.
type ActionInput struct {
	Title       *string `json:"title"`
	Description *string `json:"description"`
	OwnerID     *int    `json:"owner_id"`
	DueAt       *string `json:"due_at"`
	Status      *string `json:"status"`
	Notes       *string `json:"notes"`
	Horizon     *string `json:"horizon"`
}

// CreateAction makes an action by hand (not from a gap).
func (s *Store) CreateAction(ctx context.Context, org int, in *ActionInput, a *Actor) (*Action, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	if in.Title == nil || strings.TrimSpace(*in.Title) == "" {
		return nil, invalid("title required")
	}
	var id int64
	if err := s.DB.QueryRowContext(ctx, `INSERT INTO remediation_actions (org_id, source, title, created_by) VALUES ($1, 'manual', $2, $3) RETURNING id`,
		org, strings.TrimSpace(*in.Title), a.Username).Scan(&id); err != nil {
		return nil, err
	}
	in.Title = nil
	return s.UpdateAction(ctx, org, id, in, a)
}

// UpdateAction changes an action: an assessor or administrator anything,
// its owner the status and the notes.
//
//nolint:gocyclo // one block per field
func (s *Store) UpdateAction(ctx context.Context, org int, aid int64, in *ActionInput, a *Actor) (*Action, error) {
	cur, err := s.GetAction(ctx, org, aid)
	if err != nil {
		return nil, err
	}
	owner := cur.OwnerID != nil && *cur.OwnerID == a.UserID
	statusOnly := in.Title == nil && in.Description == nil && in.OwnerID == nil && in.DueAt == nil && in.Horizon == nil
	if !a.Writer && (!owner || !statusOnly) {
		return nil, ErrForbidden
	}
	sets := []string{}
	args := []interface{}{aid, org}
	add := func(col string, v interface{}) {
		args = append(args, v)
		sets = append(sets, col+" = $"+itoa(int64(len(args))))
	}
	if in.Title != nil {
		t := strings.TrimSpace(*in.Title)
		if t == "" || len(t) > 300 {
			return nil, invalid("title: 1 to 300 characters")
		}
		add("title", t)
	}
	if in.Description != nil {
		add("description", *in.Description)
	}
	if in.Notes != nil {
		add("notes", *in.Notes)
	}
	if in.OwnerID != nil {
		if *in.OwnerID == 0 {
			add("owner_id", nil)
			add("owner_name", "")
		} else {
			name, err := s.ownerName(ctx, org, *in.OwnerID)
			if err != nil {
				return nil, err
			}
			add("owner_id", *in.OwnerID)
			add("owner_name", name)
		}
	}
	if in.DueAt != nil {
		if *in.DueAt == "" {
			add("due_at", nil)
		} else {
			d, err := time.Parse("2006-01-02", (*in.DueAt)[:min(10, len(*in.DueAt))])
			if err != nil {
				return nil, invalid("due_at: YYYY-MM-DD")
			}
			add("due_at", d.Format("2006-01-02"))
		}
	}
	if in.Horizon != nil {
		switch *in.Horizon {
		case "", HorizonQuickWin, Horizon3Months, Horizon12Months:
			add("horizon", *in.Horizon)
		default:
			return nil, invalid("horizon: quick_win, 3_months or 12_months")
		}
	}
	if in.Status != nil {
		switch *in.Status {
		case ActionOpen, ActionInProgress, ActionCancelled:
			add("status", *in.Status)
			sets = append(sets, "done_at = NULL")
		case ActionDone:
			add("status", *in.Status)
			sets = append(sets, "done_at = COALESCE(done_at, NOW())")
		default:
			return nil, invalid("status: open, in_progress, done or cancelled")
		}
	}
	if len(sets) > 0 {
		sets = append(sets, "updated_at = NOW()")
		if _, err := s.DB.ExecContext(ctx, `UPDATE remediation_actions SET `+strings.Join(sets, ", ")+` WHERE id = $1 AND org_id = $2`, args...); err != nil {
			if strings.Contains(err.Error(), "duplicate key") {
				return nil, invalid("the gap has another open action")
			}
			return nil, err
		}
	}
	return s.GetAction(ctx, org, aid)
}

// DeleteAction removes an action.
func (s *Store) DeleteAction(ctx context.Context, org int, aid int64, a *Actor) error {
	if !a.Writer {
		return ErrForbidden
	}
	res, err := s.DB.ExecContext(ctx, `DELETE FROM remediation_actions WHERE id = $1 AND org_id = $2 AND source <> 'incident'`, aid, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Person is someone an action can be given to.
type Person struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	Role string `json:"role"`
}

// People are the organization's users and its assessors: the owners an
// action may have.
func (s *Store) People(ctx context.Context, org int) ([]Person, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, COALESCE(NULLIF(full_name, ''), username), role FROM users
		WHERE org_id = $1 OR id IN (SELECT user_id FROM assessment_assignments WHERE org_id = $1) ORDER BY 2`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Person{}
	for rows.Next() {
		var p Person
		if err := rows.Scan(&p.ID, &p.Name, &p.Role); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
