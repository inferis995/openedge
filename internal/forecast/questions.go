package forecast

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// What people ask the outlook, in plain terms, and where it is kept.

// Kinds of question.
const (
	// AskReach: when will the tag get to the target?
	AskReach = "reach"
	// AskTotal: how much will the counter (or the meter) add up to in the
	// period, and will it go over the target?
	AskTotal = "total"
)

// Periods a total may cover; the first four are the current ones and roll over.
const (
	PeriodWeek    = "week"
	PeriodQuarter = "quarter"
	PeriodYear    = "year"
	PeriodCustom  = "custom"
)

// Metrics of an energy meter.
const (
	MetricQuantity = "quantity" // in the carrier's unit: kWh, m³, Sm³
	MetricCost     = "cost"     // in the tariff's currency
)

// Question is a saved question.
type Question struct {
	ID    int    `json:"id"`
	OrgID int    `json:"-"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	// One of the two: a tag, or a meter of the energy module.
	TagID   *int   `json:"tag_id,omitempty"`
	MeterID *int   `json:"meter_id,omitempty"`
	Metric  string `json:"metric,omitempty"`
	// Target is the value to reach, or the budget (optional for a total).
	Target *float64 `json:"target,omitempty"`
	// Direction the target is reached from; empty: from where the value is now.
	Direction Direction `json:"direction,omitempty"`
	// KeepJumps counts the refills and resets as part of the signal's habits.
	// By default they are left out: the answer is "if nobody refills it".
	KeepJumps bool `json:"keep_jumps,omitempty"`
	// Period of a total: week, month, quarter, year, or custom with From and
	// To (days, both included).
	Period string `json:"period,omitempty"`
	From   string `json:"from,omitempty"`
	To     string `json:"to,omitempty"`
	// Notify tells the organization's channels once, when the date gets within
	// NotifyDays or the budget is more likely than not to be exceeded.
	Notify     bool `json:"notify"`
	NotifyDays int  `json:"notify_days"`

	CreatedBy *int      `json:"created_by,omitempty"`
	Author    string    `json:"author,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`

	// What it is about, filled in when read.
	Subject string `json:"subject"`
	Unit    string `json:"unit"`
	Place   string `json:"place,omitempty"`

	Answer     *Outlook   `json:"answer,omitempty"`
	AnsweredAt *time.Time `json:"answered_at,omitempty"`
	alerted    string
}

// QuestionError is a question that cannot be asked, and why: the caller's
// mistake, not ours.
type QuestionError struct{ Msg string }

func (e *QuestionError) Error() string { return e.Msg }

func badQuestion(format string, args ...any) error {
	return &QuestionError{Msg: fmt.Sprintf(format, args...)}
}

// ErrNoQuestion: there is no such question in the organization.
var ErrNoQuestion = errors.New("question not found")

const (
	dayFormat    = "2006-01-02"
	maxQuestions = 200 // per organization
)

// Check validates a question and fills in what may be left out.
func (q *Question) Check() error {
	q.Name = strings.TrimSpace(q.Name)
	if len([]rune(q.Name)) > 160 {
		return badQuestion("name: at most 160 characters")
	}
	if (q.TagID == nil) == (q.MeterID == nil) {
		return badQuestion("give either tag_id or meter_id")
	}
	if q.Target != nil && (math.IsNaN(*q.Target) || math.IsInf(*q.Target, 0)) {
		return badQuestion("target must be a number")
	}
	if q.NotifyDays < 0 || q.NotifyDays > 90 {
		return badQuestion("notify_days must be between 0 and 90")
	}
	switch {
	case q.MeterID == nil:
		q.Metric = ""
	case q.Metric == "":
		q.Metric = MetricQuantity
	case q.Metric != MetricQuantity && q.Metric != MetricCost:
		return badQuestion("metric must be quantity or cost")
	}
	switch q.Kind {
	case AskReach:
		return q.checkReach()
	case AskTotal:
		return q.checkTotal()
	}
	return badQuestion("kind must be reach or total")
}

func (q *Question) checkReach() error {
	if q.TagID == nil {
		return badQuestion("reach is asked of a tag; ask a meter for a total")
	}
	if q.Target == nil {
		return badQuestion("target is required")
	}
	if q.Direction != "" && !q.Direction.Valid() {
		return badQuestion("direction must be up or down")
	}
	q.Period, q.From, q.To = "", "", ""
	return nil
}

func (q *Question) checkTotal() error {
	q.Direction, q.KeepJumps = "", false
	q.Notify = q.Notify && q.Target != nil // without a limit there is nothing to tell
	if q.Target != nil && *q.Target <= 0 {
		return badQuestion("a total's target must be greater than zero")
	}
	switch q.Period {
	case "":
		q.Period = PeriodMonth
	case PeriodWeek, PeriodMonth, PeriodQuarter, PeriodYear:
	case PeriodCustom:
		from, err1 := time.Parse(dayFormat, q.From)
		to, err2 := time.Parse(dayFormat, q.To)
		switch {
		case err1 != nil || err2 != nil:
			return badQuestion("a custom period needs from and to as YYYY-MM-DD")
		case to.Before(from):
			return badQuestion("the period ends before it starts")
		case to.Sub(from) > MaxLookAheadDays*24*time.Hour:
			return badQuestion("a period is at most a year long")
		}
		return nil
	default:
		return badQuestion("period must be week, month, quarter, year or custom")
	}
	q.From, q.To = "", ""
	return nil
}

// window is the period the question is about at now, in local time.
func (q *Question) window(now time.Time, loc *time.Location) (from, to time.Time) {
	lt := now.In(loc)
	day := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, loc) }
	switch q.Period {
	case PeriodWeek:
		back := (int(lt.Weekday()) + 6) % 7 // since Monday
		from = day(lt.Year(), lt.Month(), lt.Day()-back)
		return from, from.AddDate(0, 0, 7)
	case PeriodQuarter:
		first := time.Month((int(lt.Month())-1)/3*3 + 1)
		from = day(lt.Year(), first, 1)
		return from, from.AddDate(0, 3, 0)
	case PeriodYear:
		from = day(lt.Year(), 1, 1)
		return from, from.AddDate(1, 0, 0)
	case PeriodCustom:
		a, _ := time.Parse(dayFormat, q.From)
		b, _ := time.Parse(dayFormat, q.To)
		return day(a.Year(), a.Month(), a.Day()), day(b.Year(), b.Month(), b.Day()+1)
	}
	from = day(lt.Year(), lt.Month(), 1)
	return from, from.AddDate(0, 1, 0)
}

const questionCols = `
	SELECT q.id, q.org_id, q.name, q.kind, q.tag_id, q.meter_id, q.metric, q.target, q.direction, q.keep_jumps,
	       q.period, q.from_day, q.to_day, q.notify, q.notify_days, q.created_by,
	       COALESCE(u.full_name, u.username, ''), q.updated_at, q.answer, q.answered_at, q.alerted,` + subjectCols + `
	FROM forecast_questions q LEFT JOIN users u ON u.id = q.created_by
	LEFT JOIN tags t ON t.id = q.tag_id` + subjectJoins

func scanQuestion(row interface{ Scan(...any) error }) (Question, *subject, error) {
	var (
		q               Question
		s               subject
		tag, meter, by  sql.NullInt64
		target          sql.NullFloat64
		from, to, asked sql.NullTime
		answer          []byte
	)
	err := row.Scan(append([]any{&q.ID, &q.OrgID, &q.Name, &q.Kind, &tag, &meter, &q.Metric, &target, &q.Direction,
		&q.KeepJumps, &q.Period, &from, &to, &q.Notify, &q.NotifyDays, &by, &q.Author, &q.UpdatedAt, &answer, &asked,
		&q.alerted}, s.fields()...)...)
	if err != nil {
		return q, nil, err
	}
	optional := func(v sql.NullInt64) *int {
		if !v.Valid {
			return nil
		}
		return ptrTo(int(v.Int64))
	}
	q.TagID, q.MeterID, q.CreatedBy = optional(tag), optional(meter), optional(by)
	if target.Valid {
		q.Target = &target.Float64
	}
	if from.Valid && to.Valid {
		q.From, q.To = from.Time.Format(dayFormat), to.Time.Format(dayFormat)
	}
	if asked.Valid {
		q.AnsweredAt = &asked.Time
	}
	if len(answer) > 0 {
		var o Outlook
		if json.Unmarshal(answer, &o) == nil {
			q.Answer = &o
		}
	}
	q.about(&s)
	return q, &s, nil
}

// about fills in what the question is about.
func (q *Question) about(s *subject) {
	q.Subject, q.Place, q.Unit = s.name, s.place, s.unitFor(q)
}

func (a *Outlooks) questions(ctx context.Context, where string, args ...any) ([]Question, []*subject, error) {
	rows, err := a.DB.QueryContext(ctx, questionCols+where, args...)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	out, subjects := []Question{}, []*subject{}
	for rows.Next() {
		q, s, err := scanQuestion(rows)
		if err != nil {
			return nil, nil, err
		}
		out, subjects = append(out, q), append(subjects, s)
	}
	return out, subjects, rows.Err()
}

// Questions are the organization's saved questions with their latest answer.
func (a *Outlooks) Questions(ctx context.Context, org int) ([]Question, error) {
	out, _, err := a.questions(ctx, ` WHERE q.org_id = $1 ORDER BY q.id`, org)
	return out, err
}

// Question reads one.
func (a *Outlooks) Question(ctx context.Context, org, id int) (*Question, error) {
	out, _, err := a.questions(ctx, ` WHERE q.org_id = $1 AND q.id = $2`, org, id)
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, ErrNoQuestion
	}
	return &out[0], nil
}

func nullDay(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Save answers a question and writes it: a new one when its ID is 0, over the
// one it replaces otherwise. A question that cannot be asked is refused.
func (a *Outlooks) Save(ctx context.Context, q *Question) (*Question, error) {
	if err := a.Ask(ctx, q); err != nil {
		return nil, err
	}
	answer, err := json.Marshal(q.Answer)
	if err != nil {
		return nil, err
	}
	next := a.now().Add(refreshAnswer(q.Answer))
	args := []any{q.OrgID, q.Name, q.Kind, q.TagID, q.MeterID, q.Metric, q.Target, string(q.Direction), q.KeepJumps,
		q.Period, nullDay(q.From), nullDay(q.To), q.Notify, q.NotifyDays, string(answer), a.now(), next}
	if q.ID == 0 {
		err = a.DB.QueryRowContext(ctx, `
			INSERT INTO forecast_questions (org_id, name, kind, tag_id, meter_id, metric, target, direction, keep_jumps,
				period, from_day, to_day, notify, notify_days, answer, answered_at, next_run_at, created_by)
			SELECT $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15::jsonb, $16, $17, $18
			WHERE (SELECT count(*) FROM forecast_questions WHERE org_id = $1) < $19
			RETURNING id`, append(args, q.CreatedBy, maxQuestions)...).Scan(&q.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, badQuestion("at most %d questions per organization: delete one first", maxQuestions)
		}
	} else {
		var res sql.Result
		// A changed question may notify again.
		res, err = a.DB.ExecContext(ctx, `
			UPDATE forecast_questions SET name = $2, kind = $3, tag_id = $4, meter_id = $5, metric = $6, target = $7,
				direction = $8, keep_jumps = $9, period = $10, from_day = $11, to_day = $12, notify = $13,
				notify_days = $14, answer = $15::jsonb, answered_at = $16, next_run_at = $17, alerted = '', updated_at = NOW()
			WHERE org_id = $1 AND id = $18`, append(args, q.ID)...)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return nil, ErrNoQuestion
			}
		}
	}
	if err != nil {
		return nil, err
	}
	return a.Question(ctx, q.OrgID, q.ID)
}

// Delete removes one.
func (a *Outlooks) Delete(ctx context.Context, org, id int) error {
	res, err := a.DB.ExecContext(ctx, `DELETE FROM forecast_questions WHERE org_id = $1 AND id = $2`, org, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNoQuestion
	}
	return nil
}
