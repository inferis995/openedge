package push

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Preferences say which alarms reach a user's devices.
type Preferences struct {
	Enabled bool `json:"enabled"`
	// MinSeverity is the lowest severity pushed: info, warning or critical.
	MinSeverity string `json:"min_severity"`
	// IncludeCleared also pushes the return to normal.
	IncludeCleared bool `json:"include_cleared"`
	// Quiet hours, "HH:MM" in Timezone (the server's when empty). A window
	// whose end is before its start runs over midnight.
	QuietEnabled bool   `json:"quiet_enabled"`
	QuietStart   string `json:"quiet_start"`
	QuietEnd     string `json:"quiet_end"`
	// QuietAllowCritical lets critical alarms through the quiet hours.
	QuietAllowCritical bool   `json:"quiet_allow_critical"`
	Timezone           string `json:"timezone"`
}

// DefaultPreferences apply to a user who never saved theirs.
func DefaultPreferences() Preferences {
	return Preferences{Enabled: true, MinSeverity: "warning", QuietStart: "22:00", QuietEnd: "07:00", QuietAllowCritical: true}
}

// Validate normalizes and checks the preferences.
func (p *Preferences) Validate() error {
	p.MinSeverity = strings.ToLower(strings.TrimSpace(p.MinSeverity))
	switch p.MinSeverity {
	case "info", "warning", "critical":
	case "":
		p.MinSeverity = "warning"
	default:
		return errors.New("min_severity: info, warning or critical")
	}
	if p.QuietStart == "" {
		p.QuietStart = "22:00"
	}
	if p.QuietEnd == "" {
		p.QuietEnd = "07:00"
	}
	if _, err := minuteOfDay(p.QuietStart); err != nil {
		return fmt.Errorf("quiet_start: %w", err)
	}
	if _, err := minuteOfDay(p.QuietEnd); err != nil {
		return fmt.Errorf("quiet_end: %w", err)
	}
	p.Timezone = strings.TrimSpace(p.Timezone)
	if p.Timezone != "" {
		if _, err := time.LoadLocation(p.Timezone); err != nil {
			return errors.New("timezone: not an IANA time zone (e.g. Europe/Rome)")
		}
	}
	return nil
}

// Rank orders severities: the product's info < warning < critical, with the
// legacy low/medium/high mapped onto them (as internal/notifications does).
func Rank(severity string) int {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "medium", "warning":
		return 1
	case "high":
		return 2
	case "critical":
		return 3
	}
	return 0
}

// Allows says whether an event of this severity and status, at this time,
// goes to the user.
func (p *Preferences) Allows(severity, status string, at time.Time) bool {
	if !p.Enabled {
		return false
	}
	if strings.EqualFold(status, "CLEARED") && !p.IncludeCleared {
		return false
	}
	if Rank(severity) < Rank(p.MinSeverity) {
		return false
	}
	if p.QuietEnabled && p.inQuietHours(at) && (!p.QuietAllowCritical || Rank(severity) < 3) {
		return false
	}
	return true
}

func (p *Preferences) inQuietHours(at time.Time) bool {
	start, err1 := minuteOfDay(p.QuietStart)
	end, err2 := minuteOfDay(p.QuietEnd)
	if err1 != nil || err2 != nil || start == end {
		return false
	}
	loc := time.Local
	if p.Timezone != "" {
		if l, err := time.LoadLocation(p.Timezone); err == nil {
			loc = l
		}
	}
	t := at.In(loc)
	m := t.Hour()*60 + t.Minute()
	if start < end {
		return m >= start && m < end
	}
	return m >= start || m < end // over midnight
}

func minuteOfDay(s string) (int, error) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	if err != nil {
		return 0, errors.New("expected HH:MM")
	}
	return t.Hour()*60 + t.Minute(), nil
}
