// Package occupancy is the occupancy of spaces (module occupancy, Edifici/BMS
// pack, docs/modules/OCCUPANCY.md): each space's state (occupied or vacant)
// and people count, from the platform's tags (people counters, presence and
// PIR points, access-control counts, Wi-Fi/BLE counts arriving over MQTT —
// any protocol) and from calendar bookings pushed over the API.
//
// The raw signal is debounced (a delay before "occupied", a longer one
// before "vacant"); a change of state can activate a scene or override a
// time program of building automation (internal/automation) through its own
// engine — this package keeps no automation of its own. Every minute of
// state is summed per hour, from which come the utilization analytics
// (occupancy, average and peak count against capacity, the weekday × hour
// heatmap, under-used spaces) and the energy per occupant.
package occupancy

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// Source kinds.
const (
	SourcePeopleCounter = "people_counter" // a count of people in the space
	SourcePresence      = "presence"       // a PIR or presence point: on/off
	SourceAccessCount   = "access_count"   // the access control's count of badges in
	SourceWiFiCount     = "wifi_count"     // Wi-Fi / BLE devices counted (an MQTT tag)
)

// Count modes: how several count sources of one space make its count.
const (
	CountMax = "max" // the highest (they see the same people)
	CountSum = "sum" // the sum (they see different doors or zones)
)

// Errors.
var ErrNotFound = errors.New("not found")

// ValidationError is a request the store refuses (400).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...interface{}) error {
	return &ValidationError{Msg: fmt.Sprintf(format, a...)}
}

// IsValidation says whether err is a ValidationError.
func IsValidation(err error) bool {
	var v *ValidationError
	return errors.As(err, &v)
}

// Source is a tag that tells something of a space's occupancy.
type Source struct {
	ID     int    `json:"id"`
	Kind   string `json:"kind"`
	TagID  int    `json:"tag_id"`
	Alias  string `json:"alias,omitempty"`
	Invert bool   `json:"invert"` // a presence point that reads 0 when someone is there
	// Scale multiplies a count (a Wi-Fi count is devices, not people: 0.7).
	Scale float64 `json:"scale"`
}

// IsCount says whether the source gives a number of people.
func (s *Source) IsCount() bool { return s.Kind != SourcePresence }

// Space is a room, a floor, a meeting room: what is occupied or not.
type Space struct {
	ID       int     `json:"id"`
	OrgID    int     `json:"org_id"`
	SiteID   int     `json:"site_id"`
	Name     string  `json:"name"`
	Floor    string  `json:"floor"`
	Capacity int     `json:"capacity"`
	AreaM2   float64 `json:"area_m2"`
	// OnDelayS is how long the raw signal must say "occupied" before the
	// space is; OffDelayS how long it must say "vacant" (a PIR sees no one
	// sitting still).
	OnDelayS  int      `json:"on_delay_s"`
	OffDelayS int      `json:"off_delay_s"`
	CountMode string   `json:"count_mode"`
	Sources   []Source `json:"sources"`
	// Automation hooks (building automation's scenes and programs).
	SceneOccupiedID *int `json:"scene_occupied_id"`
	SceneVacantID   *int `json:"scene_vacant_id"`
	ScheduleID      *int `json:"schedule_id"`
	// OverrideValue is forced on the program while the space is occupied.
	OverrideValue json.RawMessage `json:"override_value,omitempty" swaggertype:"object"`
	// OverrideMaxMin bounds the override (it ends then even if the space
	// is still occupied).
	OverrideMaxMin int `json:"override_max_min"`
	// EnergyMeterID is the Energia pack's meter of the space, for the
	// energy per occupant.
	EnergyMeterID *int `json:"energy_meter_id"`
	// UnderusedPct: below this occupancy of the working hours the space is
	// under-used.
	UnderusedPct float64 `json:"underused_pct"`
	Enabled      bool    `json:"enabled"`
	Notes        string  `json:"notes"`
	// State is the live state (filled on reads).
	State *State `json:"state,omitempty"`
}

// Defaults.
const (
	DefaultOnDelayS     = 60
	DefaultOffDelayS    = 900
	DefaultOverrideMin  = 720
	DefaultUnderusedPct = 30
	MaxSources          = 32
)

// Validate checks and tidies a space.
func (s *Space) Validate() error {
	s.Name = strings.TrimSpace(s.Name)
	if s.Name == "" || len(s.Name) > 120 || len(s.Floor) > 32 || len(s.Notes) > 2000 {
		return invalid("a space needs a name of 1 to 120 characters")
	}
	if s.SiteID <= 0 {
		return invalid("choose the space's site")
	}
	if s.Capacity < 0 || s.Capacity > 100000 || math.IsNaN(s.AreaM2) || s.AreaM2 < 0 {
		return invalid("capacity and area are 0 or more")
	}
	if s.OnDelayS < 0 || s.OnDelayS > 3600 || s.OffDelayS < 0 || s.OffDelayS > 86400 {
		return invalid("on_delay_s is 0 to 3600, off_delay_s 0 to 86400")
	}
	if s.CountMode == "" {
		s.CountMode = CountMax
	}
	if s.CountMode != CountMax && s.CountMode != CountSum {
		return invalid("count_mode is max or sum")
	}
	if err := s.validateHooks(); err != nil {
		return err
	}
	return s.validateSources()
}

// validateHooks checks the automation hooks and the thresholds.
func (s *Space) validateHooks() error {
	if s.OverrideMaxMin <= 0 {
		s.OverrideMaxMin = DefaultOverrideMin
	}
	if s.OverrideMaxMin > 31*24*60 {
		return invalid("override_max_min is at most 31 days")
	}
	if s.UnderusedPct <= 0 {
		s.UnderusedPct = DefaultUnderusedPct
	}
	if s.UnderusedPct > 100 {
		return invalid("underused_pct is at most 100")
	}
	if s.ScheduleID != nil && len(s.OverrideValue) == 0 {
		return invalid("a program to override needs the value to force while occupied")
	}
	return nil
}

// validateSources checks the sources.
func (s *Space) validateSources() error {
	if len(s.Sources) > MaxSources {
		return invalid("at most %d sources", MaxSources)
	}
	if s.Sources == nil {
		s.Sources = []Source{}
	}
	for i := range s.Sources {
		src := &s.Sources[i]
		switch src.Kind {
		case SourcePeopleCounter, SourcePresence, SourceAccessCount, SourceWiFiCount:
		default:
			return invalid("source %d: kind is people_counter, presence, access_count or wifi_count", i+1)
		}
		if src.TagID <= 0 {
			return invalid("source %d: choose its tag", i+1)
		}
		if src.Scale == 0 {
			src.Scale = 1
		}
		if math.IsNaN(src.Scale) || src.Scale < 0 || src.Scale > 100 {
			return invalid("source %d: scale is 0 to 100", i+1)
		}
	}
	return nil
}

// HasSensors says whether any tag tells the space's occupancy (otherwise
// its bookings do).
func (s *Space) HasSensors() bool { return len(s.Sources) > 0 }

// State is a space's live state.
type State struct {
	Occupied bool      `json:"occupied"`
	Count    int       `json:"count"`
	Booked   bool      `json:"booked"`
	Raw      bool      `json:"raw"`
	RawSince time.Time `json:"raw_since"`
	Since    time.Time `json:"since"`
	// Stale: no source answered (the state is held as it was).
	Stale     bool      `json:"stale"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Booking is a reservation of a space from a calendar (Exchange, Google,
// a room-booking tool) pushed over the API.
type Booking struct {
	ID         int       `json:"id"`
	OrgID      int       `json:"org_id"`
	SpaceID    int       `json:"space_id"`
	ExternalID string    `json:"external_id"`
	Title      string    `json:"title"`
	Organizer  string    `json:"organizer"`
	StartsAt   time.Time `json:"starts_at"`
	EndsAt     time.Time `json:"ends_at"`
	Attendees  int       `json:"attendees"`
	Cancelled  bool      `json:"cancelled"`
	Source     string    `json:"source"`
}

// Validate checks a booking.
func (b *Booking) Validate() error {
	b.ExternalID, b.Title = strings.TrimSpace(b.ExternalID), strings.TrimSpace(b.Title)
	if b.SpaceID <= 0 {
		return invalid("a booking needs its space")
	}
	if b.StartsAt.IsZero() || !b.EndsAt.After(b.StartsAt) || b.EndsAt.Sub(b.StartsAt) > 7*24*time.Hour {
		return invalid("a booking starts before it ends, within a week")
	}
	if len(b.ExternalID) > 200 || len(b.Title) > 300 || len(b.Organizer) > 200 || len(b.Source) > 64 {
		return invalid("a field of the booking is too long")
	}
	if b.Attendees < 0 || b.Attendees > 100000 {
		return invalid("attendees is 0 or more")
	}
	return nil
}
