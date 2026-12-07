package alarms

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// OnCallSchedule is a rotation of people: each takes a day or a week in
// turn, handing over at a time of day in the schedule's time zone.
//
// Days are counted on the calendar of that zone, never as 24-hour spans, so
// a handover at 08:00 stays at 08:00 across the changes to and from summer
// time (the shift that contains the change is 23 or 25 hours long).
type OnCallSchedule struct {
	Timezone string `json:"timezone"` // IANA, e.g. Europe/Rome
	Rotation string `json:"rotation"` // daily | weekly
	// HandoffTime "HH:MM", local.
	HandoffTime string `json:"handoff_time"`
	// HandoffWeekday for weekly rotations: 0 Sunday … 6 Saturday.
	HandoffWeekday int `json:"handoff_weekday"`
	// StartDate "YYYY-MM-DD": the first handover is on that day (weekly: on
	// the first handoff weekday from that day on). Nobody is on call before.
	StartDate string `json:"start_date"`
	// Participants, user ids, in turn.
	Participants []int `json:"participants"`
}

// OnCallOverride puts somebody else on call for a while (a swap, a holiday).
type OnCallOverride struct {
	UserID int       `json:"user_id"`
	Start  time.Time `json:"starts_at"`
	End    time.Time `json:"ends_at"`
}

// OnCall is who is on call at an instant, and for how long.
type OnCall struct {
	UserID   int       `json:"user_id"`
	From     time.Time `json:"from"`
	Until    time.Time `json:"until"`
	Override bool      `json:"override"`
}

func parseHHMM(s string) (int, int, error) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("handoff_time is HH:MM")
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, fmt.Errorf("handoff_time is HH:MM")
	}
	return h, m, nil
}

// Validate checks the schedule.
func (s *OnCallSchedule) Validate() error {
	if _, err := time.LoadLocation(s.Timezone); err != nil || s.Timezone == "" {
		return fmt.Errorf("unknown time zone %q", s.Timezone)
	}
	if s.Rotation != "daily" && s.Rotation != "weekly" {
		return fmt.Errorf("rotation is daily or weekly")
	}
	if _, _, err := parseHHMM(s.HandoffTime); err != nil {
		return err
	}
	if s.HandoffWeekday < 0 || s.HandoffWeekday > 6 {
		return fmt.Errorf("handoff_weekday is 0 (Sunday) to 6 (Saturday)")
	}
	if _, err := time.Parse("2006-01-02", s.StartDate); err != nil {
		return fmt.Errorf("start_date is YYYY-MM-DD")
	}
	if len(s.Participants) == 0 || len(s.Participants) > 100 {
		return fmt.Errorf("a rotation has 1 to 100 participants")
	}
	return nil
}

// civil is a calendar day as a day count (1970-01-01 is 0).
func civil(y int, m time.Month, d int) int64 {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400
}

func civilDate(day int64) (int, time.Month, int) {
	return time.Unix(day*86400, 0).UTC().Date()
}

// weekdayOf: 0 Sunday … 6 Saturday (1970-01-01 was a Thursday).
func weekdayOf(day int64) int {
	return int(((day+4)%7 + 7) % 7)
}

// At says who is on call at t: an override covering t (the latest one
// given wins), else the rotation. ok is false before the schedule starts
// or when it has nobody.
func (s *OnCallSchedule) At(t time.Time, overrides []OnCallOverride) (OnCall, bool) {
	for i := len(overrides) - 1; i >= 0; i-- {
		o := overrides[i]
		if !t.Before(o.Start) && t.Before(o.End) {
			return OnCall{UserID: o.UserID, From: o.Start, Until: o.End, Override: true}, true
		}
	}
	return s.rotationAt(t)
}

func (s *OnCallSchedule) rotationAt(t time.Time) (OnCall, bool) {
	loc, err := time.LoadLocation(s.Timezone)
	if err != nil || len(s.Participants) == 0 {
		return OnCall{}, false
	}
	hh, mm, err := parseHHMM(s.HandoffTime)
	if err != nil {
		return OnCall{}, false
	}
	start, err := time.Parse("2006-01-02", s.StartDate)
	if err != nil {
		return OnCall{}, false
	}
	handoff := func(day int64) time.Time {
		y, m, d := civilDate(day)
		return time.Date(y, m, d, hh, mm, 0, 0, loc)
	}
	lt := t.In(loc)
	day := civil(lt.Date())
	// Before today's handover it is still yesterday's shift. Compared as
	// instants, so a handover at a time the clocks skip or repeat is one
	// boundary, the same for every caller.
	if t.Before(handoff(day)) {
		day--
	}
	anchor := civil(start.Date())
	period := int64(1)
	if s.Rotation == "weekly" {
		period = 7
		anchor += int64((s.HandoffWeekday - weekdayOf(anchor) + 7) % 7)
		day -= int64((weekdayOf(day) - s.HandoffWeekday + 7) % 7)
	}
	if day < anchor {
		return OnCall{}, false
	}
	idx := ((day - anchor) / period) % int64(len(s.Participants))
	return OnCall{UserID: s.Participants[idx], From: handoff(day), Until: handoff(day + period)}, true
}
