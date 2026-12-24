package cmd

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// The answers about the weeks ahead, in words for a terminal.

func amountText(v *float64, unit string) string {
	if v == nil {
		return "—"
	}
	if math.Abs(*v) < 1000 {
		return strings.TrimSpace(strconv.FormatFloat(*v, 'g', 4, 64) + " " + unit)
	}
	s := strconv.FormatFloat(math.Abs(*v), 'f', 0, 64)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if *v < 0 {
		s = "-" + s
	}
	return strings.TrimSpace(s + " " + unit)
}

func paceText(v float64, unit string) string {
	s := amountText(&v, unit)
	if v > 0 {
		s = "+" + s
	}
	return s
}

func errorText(share float64) string {
	if share < 0.01 {
		return "under 1%"
	}
	return fmt.Sprintf("%.0f%%", share*100)
}

// dayOf is a moment of an answer: with its time only when it is near, further
// than that the hour would promise too much.
func dayOf(t *time.Time) string {
	if t == nil {
		return "—"
	}
	if d := time.Until(*t); d > 72*time.Hour || d < -72*time.Hour {
		return t.Local().Format("Mon 2006-01-02")
	}
	return t.Local().Format("Mon 2006-01-02 15:04")
}

func dayRange(from, to *time.Time) string {
	a, b := dayOf(from), dayOf(to)
	if a == b {
		return "on " + a
	}
	return "between " + a + " and " + b
}

func timesInTen(p *float64) int {
	if p == nil {
		return 0
	}
	return int(math.Max(1, math.Round(*p*10)))
}

// answerText says an answer in one line, and answerNotes what stands behind it.
func answerText(kind string, o *outlookOut, unit string) string {
	switch {
	case o == nil:
		return "no answer yet"
	case o.State == "learning":
		return learningText(o)
	case kind == "total":
		return totalText(o, unit)
	}
	return reachText(o, unit)
}

func learningText(o *outlookOut) string {
	switch o.Reason {
	case "no_data":
		return "still learning: no values in the history yet"
	case "stale":
		return "still learning: the readings stopped"
	}
	return fmt.Sprintf("still learning: %d days of history, it takes at least %d", o.HistoryDays, o.NeededDays)
}

func reachText(o *outlookOut, unit string) string {
	switch o.State {
	case "reached":
		return "already there, now " + amountText(o.Current, unit)
	case "recurrent":
		if o.EveryDays != nil {
			return fmt.Sprintf("it gets there about every %.2g days (%d times in %d days): no single date to give",
				*o.EveryDays, o.Times, o.HistoryDays)
		}
		return "it gets there regularly: no single date to give"
	case "expected":
		switch {
		case o.P10 == nil:
			return dayOf(o.P50)
		case o.P90 == nil:
			return dayOf(o.P50) + ", not before " + dayOf(o.P10)
		}
		return fmt.Sprintf("%s, %s 8 times in 10", dayOf(o.P50), dayRange(o.P10, o.P90))
	case "unlikely":
		return fmt.Sprintf("unlikely: %d chances in 10 within %d days", timesInTen(o.Probability), o.LookAheadDays)
	}
	switch o.Reason {
	case "stable":
		return fmt.Sprintf("not expected: it moves between %s and %s with no trend", amountText(o.Low, unit), amountText(o.High, unit))
	case "away":
		return "not expected: it is going the other way"
	}
	return fmt.Sprintf("not within %d days: further than that nobody can tell", o.LookAheadDays)
}

func totalText(o *outlookOut, unit string) string {
	s := "about " + amountText(o.Q50, unit)
	if o.Q10 != nil && o.Q90 != nil && *o.Q90 > *o.Q10 {
		s += fmt.Sprintf(", between %s and %s 8 times in 10", amountText(o.Q10, unit), amountText(o.Q90, unit))
	}
	if o.PeriodEnd != nil {
		// The period ends at midnight: its last day is the one before.
		s += " by the end of " + o.PeriodEnd.Add(-time.Second).Local().Format("Mon 2006-01-02")
	}
	if l := limitText(o, unit); l != "" {
		s += ": " + l
	}
	return s
}

func limitText(o *outlookOut, unit string) string {
	if o.Target == nil {
		return ""
	}
	limit := amountText(o.Target, unit)
	switch o.State {
	case "reached":
		return "already over the limit of " + limit
	case "expected":
		if o.P50 != nil {
			return "over the limit of " + limit + ", likely on " + dayOf(o.P50)
		}
		return "over the limit of " + limit
	case "unlikely":
		return fmt.Sprintf("%d chances in 10 of going over %s", timesInTen(o.Probability), limit)
	}
	return "under the limit of " + limit
}

func answerNotes(kind string, o *outlookOut, unit string) []string {
	if o == nil || o.State == "learning" {
		return nil
	}
	var out []string
	if kind == "total" {
		line := "So far " + amountText(o.Current, unit)
		if o.Previous != nil {
			line += ", the period before " + amountText(o.Previous, unit)
		}
		out = append(out, line)
	} else if o.Current != nil && o.PerDay != nil && o.State != "reached" {
		out = append(out, fmt.Sprintf("Now %s, usually %s a day", amountText(o.Current, unit), paceText(*o.PerDay, unit)))
	}
	if o.Skipped > 0 {
		out = append(out, fmt.Sprintf("%d sudden jumps left out (the last %s), like refills or resets: the date holds if there are no more (--keep-jumps counts them)",
			o.Skipped, dayOf(o.LastSkipped)))
	}
	if o.Partial {
		out = append(out, "The history starts after the period did: the first part is missing")
	}
	how := fmt.Sprintf("%d days of history", o.HistoryDays)
	if o.TypicalError != nil && o.Tests > 0 {
		how = fmt.Sprintf("average error %s in %d tests on the past, %s", errorText(*o.TypicalError), o.Tests, how)
	}
	if o.Trust != "" {
		how = "Trust " + o.Trust + ": " + how
	}
	return append(out, how)
}

func askedText(q *questionOut) string {
	switch {
	case q.Kind == "reach":
		how := map[string]string{"up": "rise to", "down": "fall to"}[q.Direction]
		if how == "" {
			how = "reach"
		}
		return fmt.Sprintf("When does %s %s %s?", q.Subject, how, amountText(q.Target, q.Unit))
	case q.Period == "custom":
		return fmt.Sprintf("How much for %s from %s to %s?", q.Subject, q.From, q.To)
	case q.Metric == "cost":
		return fmt.Sprintf("How much does %s cost this %s?", q.Subject, q.Period)
	}
	return fmt.Sprintf("How much for %s this %s?", q.Subject, q.Period)
}

func printQuestion(raw []byte) {
	if flagJSON {
		fmt.Println(prettyJSON(raw))
		return
	}
	var q questionOut
	if err := json.Unmarshal(raw, &q); err != nil {
		fmt.Println(string(raw))
		return
	}
	fmt.Println(ColorBold + askedText(&q) + ColorReset)
	fmt.Println(answerText(q.Kind, q.Answer, q.Unit))
	for _, n := range answerNotes(q.Kind, q.Answer, q.Unit) {
		fmt.Println("  " + n)
	}
	if q.ID != 0 {
		PrintSuccess("Question %d saved", q.ID)
	}
}
