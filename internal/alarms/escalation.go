package alarms

import (
	"fmt"
	"net/mail"
	"strings"
	"time"
)

// EscalationLevel is one step of an escalation policy: whom to tell, and
// how long after the alarm was raised.
type EscalationLevel struct {
	DelayS      int      `json:"delay_s"`
	UserIDs     []int    `json:"user_ids,omitempty"`
	ScheduleIDs []int    `json:"schedule_ids,omitempty"` // whoever is on call in these schedules
	Channels    []string `json:"channels,omitempty"`     // email, telegram, slack, teams, pagerduty
	Emails      []string `json:"emails,omitempty"`
}

// EscalationPolicy says who hears of an unacknowledged alarm, and when. Its
// levels go out one after another until the alarm is acknowledged (or, with
// StopOnClear, back to normal); then the whole sequence is repeated
// RepeatCount more times, each RepeatIntervalS after the last level.
type EscalationPolicy struct {
	ID              int               `json:"id"`
	Name            string            `json:"name"`
	Description     string            `json:"description"`
	Priorities      []int             `json:"priorities"` // the alarm priorities it covers; empty: all
	Levels          []EscalationLevel `json:"levels"`
	RepeatCount     int               `json:"repeat_count"`
	RepeatIntervalS int               `json:"repeat_interval_s"`
	StopOnClear     bool              `json:"stop_on_clear"`
	Enabled         bool              `json:"enabled"`
}

// Channels an escalation level may name.
var EscalationChannels = []string{"email", "telegram", "slack", "teams", "pagerduty"}

// Validate checks the policy's shape; that its users and schedules belong
// to the organization is checked by the store.
func (p *EscalationPolicy) Validate() error {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" || len(p.Name) > 200 {
		return fmt.Errorf("a policy needs a name (at most 200 characters)")
	}
	for _, pr := range p.Priorities {
		if !ValidPriority(pr) {
			return fmt.Errorf("priorities are 1 to 4")
		}
	}
	if len(p.Levels) == 0 || len(p.Levels) > 10 {
		return fmt.Errorf("a policy has 1 to 10 levels")
	}
	prev := -1
	for i := range p.Levels {
		if err := p.Levels[i].validate(prev); err != nil {
			return fmt.Errorf("level %d: %w", i+1, err)
		}
		prev = p.Levels[i].DelayS
	}
	if p.RepeatCount < 0 || p.RepeatCount > 20 {
		return fmt.Errorf("repeat_count is 0 to 20")
	}
	if p.RepeatCount > 0 && (p.RepeatIntervalS < 1 || p.RepeatIntervalS > 7*24*3600) {
		return fmt.Errorf("repeat_interval_s is 1 s to 7 days when the policy repeats")
	}
	return nil
}

// validate checks a level that comes after one due at prev seconds.
func (l *EscalationLevel) validate(prev int) error {
	if l.DelayS < 0 || l.DelayS > 7*24*3600 {
		return fmt.Errorf("the delay is 0 to 7 days")
	}
	if l.DelayS <= prev {
		return fmt.Errorf("each level comes after the one before")
	}
	if len(l.UserIDs)+len(l.ScheduleIDs)+len(l.Channels)+len(l.Emails) == 0 {
		return fmt.Errorf("tell somebody (users, on-call schedules, channels or addresses)")
	}
	for _, ch := range l.Channels {
		if !validChannel(ch) {
			return fmt.Errorf("unknown channel %q", ch)
		}
	}
	for _, e := range l.Emails {
		if a, err := mail.ParseAddress(e); err != nil || a.Address != e {
			return fmt.Errorf("%q is not an email address", e)
		}
	}
	return nil
}

func validChannel(ch string) bool {
	for _, c := range EscalationChannels {
		if c == ch {
			return true
		}
	}
	return false
}

// Covers says whether the policy applies to an alarm of this priority.
func (p *EscalationPolicy) Covers(priority int) bool {
	if !p.Enabled {
		return false
	}
	if len(p.Priorities) == 0 {
		return true
	}
	for _, x := range p.Priorities {
		if x == priority {
			return true
		}
	}
	return false
}

// EscalationStep is a level of a cycle; {0, 0} is "nothing sent yet".
// Levels count from 1, cycles from 0.
type EscalationStep struct {
	Cycle int `json:"cycle"`
	Level int `json:"level"`
}

func (p *EscalationPolicy) period() time.Duration {
	last := p.Levels[len(p.Levels)-1].DelayS
	return time.Duration(last+p.RepeatIntervalS) * time.Second
}

// At is when step s is due, for an alarm raised at start.
func (p *EscalationPolicy) At(start time.Time, s EscalationStep) time.Time {
	return start.Add(time.Duration(s.Cycle)*p.period() + time.Duration(p.Levels[s.Level-1].DelayS)*time.Second)
}

// Next is the step after done; ok is false when the policy is through.
func (p *EscalationPolicy) Next(done EscalationStep) (EscalationStep, bool) {
	if len(p.Levels) == 0 {
		return EscalationStep{}, false
	}
	if done.Level < len(p.Levels) {
		return EscalationStep{Cycle: done.Cycle, Level: done.Level + 1}, true
	}
	if done.Cycle < p.RepeatCount {
		return EscalationStep{Cycle: done.Cycle + 1, Level: 1}, true
	}
	return EscalationStep{}, false
}

// Due works out what to send at now, for an alarm raised at start of which
// done was the last step sent. fire is the step to send now (only the
// latest due: a server that was down does not send every level it missed
// at once, it sends where the escalation stands); next is the step after
// it and nextAt when that is due (zero when the policy is through).
func (p *EscalationPolicy) Due(start, now time.Time, done EscalationStep) (fire EscalationStep, ok bool, next EscalationStep, nextAt time.Time) {
	cur := done
	for {
		n, more := p.Next(cur)
		if !more {
			return fire, ok, EscalationStep{}, time.Time{}
		}
		at := p.At(start, n)
		if at.After(now) {
			return fire, ok, n, at
		}
		fire, ok, cur = n, true, n
	}
}
