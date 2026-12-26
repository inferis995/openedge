package forecast

import (
	"math"
	"time"
)

// The outlook answers two plain questions about a quantity, days to months
// ahead — past the horizon of the tag's own forecast:
//
//   - when will it reach a value? (the tank empty, the filter clogged, the
//     hours of the next service)
//   - how much will it total by a date, and will it go over a budget?
//
// Both answers come from one idea: the quantity's own past days, played again.
// The history is cut into days, the days that do not count (a refill, a reset,
// a gap) are set aside, and hundreds of possible futures are drawn from what
// is left, a weekday from the same weekdays when the week matters. The answer
// is what those futures say: the date half of them agree on, the range 8 in 10
// fall in. How far to trust it is measured, not assumed: the same method is
// asked about dates of the past whose outcome is known, and the range is
// widened when it proved too narrow there (outlook_model.go).
//
// Nobody has to choose a model, a kind or a parameter.

// Outlook states: what the answer amounts to.
const (
	// OutlookExpected: it will more likely than not happen within LookAheadDays
	// (a total: the budget will more likely than not be exceeded).
	OutlookExpected = "expected"
	// OutlookUnlikely: between 1 in 10 and 1 in 2.
	OutlookUnlikely = "unlikely"
	// OutlookNotExpected: less than 1 in 10; Reason says why.
	OutlookNotExpected = "not_expected"
	// OutlookRecurrent: the value goes there now and then without a trend; the
	// answer is how often, not a date.
	OutlookRecurrent = "recurrent"
	// OutlookReached: it is there already (a total: the budget is spent).
	OutlookReached = "reached"
	// OutlookEstimated: a total without a budget to compare with.
	OutlookEstimated = "estimated"
	// OutlookLearning: not enough history yet; Reason says what is missing.
	OutlookLearning = "learning"
)

// Outlook reasons.
const (
	ReasonShortHistory = "short_history" // fewer usable days than NeededDays
	ReasonNoData       = "no_data"       // no readings at all
	ReasonStale        = "stale"         // the readings stopped
	ReasonStable       = "stable"        // it moves around a level, never got there
	ReasonAway         = "away"          // it is moving the other way
	ReasonBeyond       = "beyond"        // on its way, but past LookAheadDays
	ReasonPaused       = "paused"        // nothing is moving now (an order on hold)
	ReasonChanged      = "changed"       // the tag changed, and the question no longer fits it
)

// Trust is how far an answer deserves to be believed.
const (
	TrustHigh   = "high"
	TrustMedium = "medium"
	TrustLow    = "low"
)

const (
	// MinOutlookDays of usable history are needed before anything is said.
	MinOutlookDays = 3
	// MaxOutlookDays is the longest history read and the most looked back.
	MaxOutlookDays = 180
	// MaxLookAheadDays is the furthest date an answer may give.
	MaxLookAheadDays = 365
	outlookPaths     = 400
	hoursPerDay      = 24
)

// Direction a value is reached from.
type Direction string

const (
	Up   Direction = "up"
	Down Direction = "down"
)

// Valid reports whether d is a direction.
func (d Direction) Valid() bool { return d == Up || d == Down }

func (d Direction) sign() float64 {
	if d == Down {
		return -1
	}
	return 1
}

// Toward is the direction from one value to another.
func Toward(from, to float64) Direction {
	if to < from {
		return Down
	}
	return Up
}

// Outlook is an answer.
type Outlook struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`

	// Current is the latest value (a total: what was counted so far), at At.
	Current *float64   `json:"current,omitempty"`
	At      *time.Time `json:"at,omitempty"`
	// Target is the value to reach, or the budget of a total.
	Target    *float64  `json:"target,omitempty"`
	Direction Direction `json:"direction,omitempty"`

	// Probability that it happens within LookAheadDays (a total: that the
	// budget is exceeded by the end of the period).
	Probability   *float64 `json:"probability,omitempty"`
	LookAheadDays int      `json:"look_ahead_days,omitempty"`
	// When: the date half of the possible futures have it by (P50), and the
	// ones 1 in 10 and 9 in 10 have it by. A date too few futures reach is
	// missing.
	P10 *time.Time `json:"p10,omitempty"`
	P50 *time.Time `json:"p50,omitempty"`
	P90 *time.Time `json:"p90,omitempty"`

	// Total by the end of the period: median and the 8-in-10 range.
	PeriodStart *time.Time `json:"period_start,omitempty"`
	PeriodEnd   *time.Time `json:"period_end,omitempty"`
	Q10         *float64   `json:"q10,omitempty"`
	Q50         *float64   `json:"q50,omitempty"`
	Q90         *float64   `json:"q90,omitempty"`
	// Previous is the total of the period before, when the history has it.
	Previous *float64 `json:"previous,omitempty"`
	// Partial: part of the period has no readings (the history starts after it
	// did, or they stopped for a while), so Current misses it.
	Partial bool `json:"partial,omitempty"`

	// Trust: high, medium or low. TypicalError is the average error the same
	// method made on the past (0.12 = 12%), over Tests known outcomes.
	Trust        string   `json:"trust,omitempty"`
	TypicalError *float64 `json:"typical_error,omitempty"`
	Tests        int      `json:"tests,omitempty"`
	HistoryDays  int      `json:"history_days"`
	// NeededDays of history before an answer, while it is learning.
	NeededDays int `json:"needed_days,omitempty"`

	// PerDay is the usual change in a day.
	PerDay *float64 `json:"per_day,omitempty"`
	// Skipped are the sudden moves the other way that were left out (refills,
	// replacements, resets), and when the last one was.
	Skipped     int        `json:"skipped,omitempty"`
	LastSkipped *time.Time `json:"last_skipped,omitempty"`
	// Times it got there in the history and, when it does so regularly, about
	// every how many days.
	Times     int      `json:"times,omitempty"`
	EveryDays *float64 `json:"every_days,omitempty"`
	// Low and High are the range it moved in (the 2nd and 98th percentile of
	// the hourly values).
	Low  *float64 `json:"low,omitempty"`
	High *float64 `json:"high,omitempty"`

	// Past and Ahead draw the answer.
	Past  []OutlookPoint `json:"past,omitempty"`
	Ahead []OutlookPoint `json:"ahead,omitempty"`
}

// OutlookPoint is one point of an answer's chart; Past has only V.
type OutlookPoint struct {
	T   time.Time `json:"t"`
	V   *float64  `json:"v,omitempty"`
	Q10 *float64  `json:"q10,omitempty"`
	Q50 *float64  `json:"q50,omitempty"`
	Q90 *float64  `json:"q90,omitempty"`
}

// ReachQuery asks when a value is reached.
type ReachQuery struct {
	Target    float64
	Direction Direction // empty: from the current value towards Target
	// SkipJumps leaves out the sudden moves away from the target (refills,
	// replacements): the answer is then "if nobody refills it".
	SkipJumps bool
	// Scale multiplies the usual pace (1 or 0: as is).
	Scale float64
}

// TotalQuery asks how much is counted between From and To.
type TotalQuery struct {
	From, To time.Time
	Budget   *float64
}

// Hours is a history with one value per hour: Values[i] covers the hour from
// Start + i h. NaN: no reading. A counter gives the highest value of the hour
// (a reading lost to zero does not look like a reset), anything else the mean.
type Hours struct {
	Start   time.Time
	Values  []float64
	Counter bool
	Loc     *time.Location
	// Now is the clock; Last, when known, the latest raw reading.
	Now  time.Time
	Last *float64
	// rate: the counter was made by adding up a rate, which nobody knows while
	// it is not read (a counter goes on counting).
	rate bool
}

// Days is a history of daily amounts (a meter's kWh, the pieces withdrawn from
// a stock): Totals[i] is the local day First + i days, all of them complete.
// NaN: no data. Today is what the day under way had counted at Until; a zero
// Until: nothing is known of it.
type Days struct {
	First  time.Time
	Totals []float64
	Today  float64
	Until  time.Time
	Loc    *time.Location
	Now    time.Time
}

func ptrTo[T any](v T) *T { return &v }

func finiteOrNil(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}

// learning is no answer yet: days of history there are, last the end of the
// readings when they stopped.
func learning(reason string, days int, last *time.Time) *Outlook {
	return &Outlook{State: OutlookLearning, Reason: reason, HistoryDays: days, At: last}
}
