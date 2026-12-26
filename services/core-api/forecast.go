package main

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/forecast"
	"github.com/ralph/industrial-edge-middleware/internal/notifications"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
)

// announceOutlook tells the organization's channels the answer to a question
// somebody asked to be told about (internal/forecast/outlooks.go): the date is
// close, the budget will probably be exceeded, or it has happened. Like a
// predicted alarm, it is an advisory and not an alarm.
func announceOutlook(db *sql.DB, d *notifications.Dispatcher, n *forecast.OutlookNotice) {
	if d == nil || n.Question.Answer == nil {
		return
	}
	loc := orgzone.Load(context.Background(), db, n.OrgID).Location(0, time.Local)
	ev := notifications.Event{
		TagAlias:    "previsione/" + n.Question.Subject,
		Severity:    "warning",
		Status:      "ACTIVE",
		Description: outlookText(&n.Question, loc),
		OccurredAt:  time.Now().UTC(),
		OrgID:       n.OrgID,
	}
	if n.Question.Target != nil {
		ev.Threshold = *n.Question.Target
	}
	d.Dispatch(ev)
}

// outlookText says an answer in a sentence.
func outlookText(q *forecast.Question, loc *time.Location) string {
	o := q.Answer
	day := func(t *time.Time) string { return t.In(loc).Format("02/01/2006") }
	amount := func(v *float64) string {
		if v == nil {
			return "?"
		}
		return strings.TrimSpace(readable(*v) + " " + q.Unit)
	}
	var b strings.Builder
	b.WriteString("Previsione: ")
	switch {
	case q.Kind == forecast.AskTotal && o.State == forecast.OutlookReached:
		fmt.Fprintf(&b, "%s ha già superato %s (ora %s)", q.Subject, amount(q.Target), amount(o.Current))
	case q.Kind == forecast.AskTotal:
		fmt.Fprintf(&b, "%s supererà probabilmente %s", q.Subject, amount(q.Target))
		if o.P50 != nil {
			fmt.Fprintf(&b, " intorno al %s", day(o.P50))
		}
		if o.PeriodEnd != nil {
			last := o.PeriodEnd.Add(-time.Second)
			fmt.Fprintf(&b, "; totale previsto al %s: %s", day(&last), amount(o.Q50))
		}
	case o.State == forecast.OutlookReached:
		fmt.Fprintf(&b, "%s ha raggiunto %s", q.Subject, amount(q.Target))
	default:
		fmt.Fprintf(&b, "%s arriverà a %s intorno al %s", q.Subject, amount(q.Target), day(o.P50))
		if o.P10 != nil && o.P90 != nil && day(o.P10) != day(o.P90) {
			fmt.Fprintf(&b, " (tra il %s e il %s)", day(o.P10), day(o.P90))
		}
	}
	b.WriteString(".")
	if o.Trust == forecast.TrustLow {
		b.WriteString(" Affidabilità bassa: da prendere come indicazione.")
	}
	if q.Name != "" {
		b.WriteString(" " + q.Name)
	}
	return b.String()
}

// readable writes a number the way it is read aloud: no more digits than say
// something, a comma for the decimals.
func readable(v float64) string {
	digits := 0
	if a := math.Abs(v); a < 10 {
		digits = 2
	} else if a < 1000 {
		digits = 1
	}
	s := strconv.FormatFloat(v, 'f', digits, 64)
	if digits > 0 {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return strings.Replace(s, ".", ",", 1)
}
