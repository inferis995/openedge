// Package specialsys is the supervision of a building's special systems
// ("sistemi speciali", module special_systems, Edifici/BMS pack,
// docs/modules/SPECIAL_SYSTEMS.md): fire detection, intrusion, access
// control, CCTV/VMS, elevators, emergency lighting and any other system
// that has a state to watch, in one normalized model.
//
// A system is made of points (zones, detectors, doors, cameras, lifts,
// lamps) whose state comes from a tag of any protocol (a Modbus register
// of the fire panel's gateway, a BACnet object, an MQTT tag decoded from a
// JSON payload) or from events the system pushes (a webhook with a JSON
// mapping). Every state is normalized to normal, alarm, fault, disabled,
// test or isolated; a state that needs attention is an ISA-18.2 alarm with
// the priority of what it is (a fire alarm before an intrusion, an
// intrusion before a fault). A point can name the camera that looks at it:
// the event shows its snapshot and a link to the VMS (no video is recorded
// or streamed here).
//
// Supervision is read-only. A command to a panel (reset, silence,
// acknowledge) exists only when an administrator enables it on the system,
// goes through the platform's write path (interlocks, the driver's
// acknowledgement) and is audited. This is supervisory software, NOT a
// certified fire detection system: EN 54 / UNI 9795 compliance, the alarm
// to the occupants and the fire brigade stay with the panel.
package specialsys

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// System kinds.
const (
	KindFire              = "fire"
	KindIntrusion         = "intrusion"
	KindAccess            = "access"
	KindCCTV              = "cctv"
	KindElevator          = "elevator"
	KindEmergencyLighting = "emergency_lighting"
	// KindOther is a system none of the others describes (a conveyor, a
	// lighting circuit): nothing about it is assumed.
	KindOther = "other"
)

// Kinds in display order (and in order of importance).
var Kinds = []string{KindFire, KindIntrusion, KindAccess, KindCCTV, KindElevator, KindEmergencyLighting, KindOther}

// ValidKind says whether k is a system kind.
func ValidKind(k string) bool {
	for _, x := range Kinds {
		if x == k {
			return true
		}
	}
	return false
}

// Normalized states.
const (
	StateNormal   = "normal"
	StateAlarm    = "alarm"
	StateFault    = "fault"
	StateDisabled = "disabled"
	StateTest     = "test"
	StateIsolated = "isolated"
	StateUnknown  = "unknown"
)

// States lists the normalized states.
var States = []string{StateNormal, StateAlarm, StateFault, StateDisabled, StateTest, StateIsolated}

// ValidState says whether s is a normalized state.
func ValidState(s string) bool {
	for _, x := range States {
		if x == s {
			return true
		}
	}
	return false
}

// Point kinds.
var PointKinds = []string{"zone", "detector", "device", "panel", "door", "reader", "camera", "lift", "lamp", "partition"}

// Errors.
var (
	ErrNotFound = errors.New("not found")
	// ErrCommandsOff is a command to a system whose commands are not enabled.
	ErrCommandsOff = errors.New("commands are not enabled on this system: supervision is read-only unless an administrator enables them")
)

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

// StateRule maps a raw value to a state: Match is the value as text ("1",
// "ALARM", case-insensitive), "bit:N" (bit N of an integer is set), or "*"
// (anything else).
type StateRule struct {
	Match string `json:"match"`
	State string `json:"state"`
	Text  string `json:"text,omitempty"`
}

// EventMapping reads the events a system pushes (JSON): dotted paths
// ("event.zone.id", "items.0.state") to the point's code, the state, the
// text and the time (RFC 3339 or epoch milliseconds).
type EventMapping struct {
	PointPath string      `json:"point_path"`
	StatePath string      `json:"state_path"`
	TextPath  string      `json:"text_path,omitempty"`
	TimePath  string      `json:"time_path,omitempty"`
	StateMap  []StateRule `json:"state_map"`
}

// Command is an action on the panel an administrator may enable: a value
// written to a tag (the panel's reset coil, a silence register).
type Command struct {
	Key   string          `json:"key"`
	Label string          `json:"label"`
	TagID int             `json:"tag_id"`
	Value json.RawMessage `json:"value" swaggertype:"object"`
}

// System is one special system of a site.
type System struct {
	ID     int    `json:"id"`
	OrgID  int    `json:"org_id"`
	SiteID int    `json:"site_id"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Vendor string `json:"vendor"`
	Model  string `json:"model"`
	Notes  string `json:"notes"`
	// IngestKey names the system in the webhook path (letters, digits, - _).
	IngestKey string       `json:"ingest_key"`
	Mapping   EventMapping `json:"mapping"`
	// AutoCreate makes a point for an event whose code is unknown.
	AutoCreate bool `json:"auto_create"`
	// CommandsEnabled allows the commands (off by default).
	CommandsEnabled bool      `json:"commands_enabled"`
	Commands        []Command `json:"commands"`
	Enabled         bool      `json:"enabled"`
	AlarmTagID      *int      `json:"alarm_tag_id"`
	// Counts by state (filled on reads).
	Counts map[string]int `json:"counts,omitempty"`
}

var keyOK = func(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		letter := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
		if !letter && (r < '0' || r > '9') && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

// Validate checks and tidies a system.
func (s *System) Validate() error {
	s.Name = strings.TrimSpace(s.Name)
	s.IngestKey = strings.TrimSpace(s.IngestKey)
	if !ValidKind(s.Kind) {
		return invalid("kind is one of %s", strings.Join(Kinds, ", "))
	}
	if s.Name == "" || len(s.Name) > 120 || len(s.Vendor) > 120 || len(s.Model) > 120 || len(s.Notes) > 2000 {
		return invalid("a system needs a name of 1 to 120 characters")
	}
	if s.SiteID <= 0 {
		return invalid("choose the system's site")
	}
	if s.IngestKey != "" && !keyOK(s.IngestKey) {
		return invalid("ingest_key is 1 to 64 letters, digits, - or _")
	}
	if err := validateRules(s.Mapping.StateMap); err != nil {
		return err
	}
	if s.Mapping.StateMap == nil {
		s.Mapping.StateMap = []StateRule{}
	}
	if s.Commands == nil {
		s.Commands = []Command{}
	}
	if len(s.Commands) > 16 {
		return invalid("at most 16 commands")
	}
	seen := map[string]bool{}
	for i := range s.Commands {
		c := &s.Commands[i]
		if !keyOK(c.Key) || seen[c.Key] || c.TagID <= 0 || len(c.Value) == 0 || len(c.Label) > 120 {
			return invalid("command %d needs a unique key, a tag and a value", i+1)
		}
		seen[c.Key] = true
	}
	return nil
}

func validateRules(rules []StateRule) error {
	if len(rules) > 64 {
		return invalid("at most 64 state rules")
	}
	for i := range rules {
		r := &rules[i]
		r.Match = strings.TrimSpace(r.Match)
		if r.Match == "" || len(r.Match) > 64 || len(r.Text) > 200 {
			return invalid("state rule %d needs what it matches", i+1)
		}
		if !ValidState(r.State) {
			return invalid("state rule %d: the state is one of %s", i+1, strings.Join(States, ", "))
		}
	}
	return nil
}

// Point is a zone, a detector, a door, a camera, a lift, a lamp.
type Point struct {
	ID       int    `json:"id"`
	OrgID    int    `json:"org_id"`
	SystemID int    `json:"system_id"`
	Kind     string `json:"kind"`
	// Code is the point's identifier in the system's events (zone 12,
	// loop 1 address 34, door D-03).
	Code     string      `json:"code"`
	Name     string      `json:"name"`
	Location string      `json:"location"`
	TagID    *int        `json:"tag_id"`
	StateMap []StateRule `json:"state_map"`
	CameraID *int        `json:"camera_id"`
	// The live state.
	State        string     `json:"state"`
	StateText    string     `json:"state_text"`
	Since        *time.Time `json:"since"`
	AlarmEventID *int       `json:"alarm_event_id"`
	LastValue    string     `json:"last_value"`
}

// Validate checks and tidies a point.
func (p *Point) Validate() error {
	p.Name, p.Code = strings.TrimSpace(p.Name), strings.TrimSpace(p.Code)
	if p.Kind == "" {
		p.Kind = "zone"
	}
	ok := false
	for _, k := range PointKinds {
		ok = ok || k == p.Kind
	}
	if !ok {
		return invalid("point kind is one of %s", strings.Join(PointKinds, ", "))
	}
	if p.Name == "" {
		p.Name = p.Code
	}
	if p.Name == "" || len(p.Name) > 120 || len(p.Code) > 120 || len(p.Location) > 200 {
		return invalid("a point needs a name or a code of at most 120 characters")
	}
	if p.StateMap == nil {
		p.StateMap = []StateRule{}
	}
	return validateRules(p.StateMap)
}

// Camera is a camera of the VMS: a link to its live view, its snapshot.
type Camera struct {
	ID          int    `json:"id"`
	OrgID       int    `json:"org_id"`
	SiteID      int    `json:"site_id"`
	Name        string `json:"name"`
	SnapshotURL string `json:"snapshot_url"`
	StreamURL   string `json:"stream_url"` // an HLS (or RTSP-to-HLS) stream
	VMSURL      string `json:"vms_url"`    // the camera in the VMS's web client
	Notes       string `json:"notes"`
}

// Validate checks a camera's links: http(s), or rtsp for the stream.
func (c *Camera) Validate() error {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || len(c.Name) > 120 || len(c.Notes) > 2000 {
		return invalid("a camera needs a name of 1 to 120 characters")
	}
	if c.SiteID <= 0 {
		return invalid("choose the camera's site")
	}
	for name, u := range map[string]string{"snapshot_url": c.SnapshotURL, "stream_url": c.StreamURL, "vms_url": c.VMSURL} {
		if u == "" {
			continue
		}
		p, err := url.Parse(u)
		if err != nil || p.Host == "" || len(u) > 1000 {
			return invalid("%s is not a URL", name)
		}
		rtsp := name == "stream_url" && (p.Scheme == "rtsp" || p.Scheme == "rtsps")
		if p.Scheme != "http" && p.Scheme != "https" && !rtsp {
			return invalid("%s must be http or https", name)
		}
	}
	return nil
}

// Event is a change of a point's state.
type Event struct {
	ID       int64     `json:"id"`
	OrgID    int       `json:"org_id"`
	SystemID int       `json:"system_id"`
	System   string    `json:"system"`
	Kind     string    `json:"kind"`
	PointID  int       `json:"point_id"`
	Point    string    `json:"point"`
	Code     string    `json:"code"`
	State    string    `json:"state"`
	Prev     string    `json:"prev"`
	Text     string    `json:"text"`
	At       time.Time `json:"at"`
	Source   string    `json:"source"`
	Severity string    `json:"severity"`
	// AlarmEventID is the ISA-18.2 alarm it opened.
	AlarmEventID *int    `json:"alarm_event_id"`
	Camera       *Camera `json:"camera,omitempty"`
}
