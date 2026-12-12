// Package automation is the protocol-independent building automation of
// the platform (module building_automation, docs/modules/AUTOMATION.md):
// time programs that write points of any protocol at the times of a week,
// with holiday calendars and exceptions; scenes, named sets of writes; the
// operator's override; the log of what was written.
//
// It runs on the server, not in a device: a point on Modbus, KNX, OPC UA,
// MQTT or BACnet is written through the platform's write path (the
// gateway must accept writes, the value is scaled for the device, the
// write is audited and acknowledged by the driver). The BACnet schedules
// of internal/bacnet edit the programs inside a BACnet controller instead.
package automation

import (
	"context"
	"time"
)

// Schedule is a time program of an organization and what it drives: tags,
// a scene, or both.
type Schedule struct {
	ID          int    `json:"id"`
	OrgID       int    `json:"org_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	// SiteID gives the zone (the site's, then the organization's) when
	// Timezone is empty.
	SiteID   *int   `json:"site_id,omitempty"`
	Timezone string `json:"timezone,omitempty"`
	TagIDs   []int  `json:"tag_ids"`
	// SceneID: an event whose value is on activates the scene, off
	// deactivates it (bool programs only).
	SceneID *int `json:"scene_id,omitempty"`
	// ResyncOnStart: when the server starts or takes over (failover), write
	// the value that should be in force now.
	ResyncOnStart bool `json:"resync_on_start"`
	Program
	Override    *Override   `json:"override,omitempty"`
	LastFiredAt time.Time   `json:"last_fired_at"`
	LastValue   interface{} `json:"last_value,omitempty"`
	LastRunAt   *time.Time  `json:"last_run_at,omitempty"`
	LastStatus  string      `json:"last_status,omitempty"`
	CreatedBy   string      `json:"created_by,omitempty"`
	CreatedAt   time.Time   `json:"created_at"`
	UpdatedAt   time.Time   `json:"updated_at"`
}

// Override is a value an operator forced on a schedule until a time: the
// schedule's events are held back until then, and the value in force is
// written again when it ends.
type Override struct {
	Value  interface{} `json:"value"`
	Until  time.Time   `json:"until"`
	By     string      `json:"by"`
	At     time.Time   `json:"at"`
	Reason string      `json:"reason,omitempty"`
}

// Active reports whether the override holds at t.
func (o *Override) Active(t time.Time) bool { return o != nil && t.Before(o.Until) }

// SceneStep is one write of a scene, after a delay from the step before.
type SceneStep struct {
	TagID   int         `json:"tag_id"`
	Value   interface{} `json:"value"`
	DelayMs int         `json:"delay_ms,omitempty"`
	// Filled on reading: the tag's alias and type.
	Alias    string `json:"alias,omitempty"`
	DataType string `json:"data_type,omitempty"`
}

// Scene is a named set of writes, in order, optionally with delays between
// them, and optionally restoring the values found when it is deactivated.
type Scene struct {
	ID                  int         `json:"id"`
	OrgID               int         `json:"org_id"`
	Name                string      `json:"name"`
	Description         string      `json:"description"`
	Steps               []SceneStep `json:"steps"`
	RestoreOnDeactivate bool        `json:"restore_on_deactivate"`
	Active              bool        `json:"active"`
	ActivatedAt         *time.Time  `json:"activated_at,omitempty"`
	ActivatedBy         string      `json:"activated_by,omitempty"`
	// SavedValues are the values found before the last activation (tag id
	// → value), written back on deactivation.
	SavedValues map[int]interface{} `json:"saved_values,omitempty"`
	CreatedAt   time.Time           `json:"created_at"`
	UpdatedAt   time.Time           `json:"updated_at"`
}

// Scene limits.
const (
	MaxSceneSteps  = 100
	MaxStepDelayMs = 10 * 60 * 1000
	MaxSceneTotal  = time.Hour
)

// Run kinds, triggers and statuses of the log.
const (
	KindSchedule = "schedule"
	KindScene    = "scene"

	TriggerSchedule   = "schedule"   // an event of the program
	TriggerCatchUp    = "catch_up"   // an event missed while no server ran, written late
	TriggerResync     = "resync"     // the value in force, written at start or failover
	TriggerOverride   = "override"   // an operator forced a value
	TriggerResume     = "resume"     // an override ended: back to the program
	TriggerManual     = "manual"     // written now from the API, the UI, the CLI or MCP
	TriggerRule       = "rule"       // a rule's scene action
	TriggerDeactivate = "deactivate" // a scene deactivated
	TriggerOccupancy  = "occupancy"  // a space became occupied or vacant (internal/occupancy)

	StatusOK      = "ok"
	StatusPartial = "partial"
	StatusFailed  = "failed"
	StatusSkipped = "skipped"
	StatusMissed  = "missed"
	StatusRunning = "running"
)

// Run is one entry of the execution log: what was written, to what, with
// what result, and who or what triggered it.
type Run struct {
	ID          int64         `json:"id"`
	OrgID       int           `json:"org_id"`
	Kind        string        `json:"kind"`
	RefID       int           `json:"ref_id"`
	RefName     string        `json:"ref_name"`
	Trigger     string        `json:"trigger"`
	Actor       string        `json:"actor"`
	At          time.Time     `json:"at"`
	ScheduledAt *time.Time    `json:"scheduled_at,omitempty"`
	Status      string        `json:"status"`
	Value       interface{}   `json:"value,omitempty"`
	Results     []WriteResult `json:"results"`
	Detail      string        `json:"detail,omitempty"`
}

// TagWrite is a value to write to a tag, in engineering units.
type TagWrite struct {
	TagID int
	Value interface{}
}

// WriteResult is what became of one write.
type WriteResult struct {
	TagID int         `json:"tag_id"`
	Alias string      `json:"alias,omitempty"`
	Value interface{} `json:"value"`
	OK    bool        `json:"ok"`
	Error string      `json:"error,omitempty"`
}

// Writer writes values to tags of an organization through the platform's
// write path and reports each one's result. via is the audit source
// (schedule, scene), detail says why.
type Writer func(ctx context.Context, org int, writes []TagWrite, via, detail string) []WriteResult

// statusOf sums up a set of results.
func statusOf(results []WriteResult) string {
	ok := 0
	for i := range results {
		if results[i].OK {
			ok++
		}
	}
	switch {
	case ok == len(results):
		return StatusOK
	case ok == 0:
		return StatusFailed
	}
	return StatusPartial
}
