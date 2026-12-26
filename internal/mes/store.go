package mes

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
	"github.com/ralph/industrial-edge-middleware/internal/shifts"
)

// Errors a handler turns into status codes.
var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
)

// ValidationError is a request the store refuses as invalid (400).
type ValidationError struct {
	Msg string
	// Code says which refusal it is, for a client ("" for most).
	Code string
}

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...interface{}) error {
	return &ValidationError{Msg: fmt.Sprintf(format, a...)}
}

func codedInvalid(code, format string, a ...interface{}) error {
	return &ValidationError{Msg: fmt.Sprintf(format, a...), Code: code}
}

// ErrorCode is the code of a refusal of the store, "" when it has none.
func ErrorCode(err error) string {
	var v *ValidationError
	var c *ConflictError
	switch {
	case errors.As(err, &v):
		return v.Code
	case errors.As(err, &c):
		return c.Code
	}
	return ""
}

// IsValidation reports a ValidationError.
func IsValidation(err error) bool {
	var v *ValidationError
	return errors.As(err, &v)
}

// Hooks are what the store tells the rest of core-api: the namespace and
// the alarms live there. Every hook may be nil.
type Hooks struct {
	// OrderChanged: an order changed state or quantities; event is the
	// transition ("start", "pause", …) or "quantity".
	OrderChanged func(org int, o *Order, event, previous string)
	// OperationChanged: an operation of an order's routing changed state
	// ("ready", "start", "pause", "resume", "complete") or quantities
	// ("quantity"); previous is its state before.
	OperationChanged func(org int, o *Order, op *Operation, event, previous string)
	// SPCAlarm opens (open true) or clears an alarm for a characteristic,
	// filed under tagID, and answers the alarm event's id.
	SPCAlarm func(ctx context.Context, org, tagID int, open bool, eventID int, severity, message string, value float64, at time.Time) (int, error)
	// Kick: the configuration the runtime follows changed.
	Kick func()
	// CurrentValue is a tag's current good value (core-api's real-time
	// cache): where an order's counters start when it starts or resumes.
	CurrentValue func(tagID int) (float64, bool)
	// SampleRecorded: a subgroup was recorded and judged (the
	// non-conformities of module quality_nc open from it).
	SampleRecorded func(ctx context.Context, org int, c *Characteristic, r *SampleResult)
	// LotStatusChanged: a lot was created in, or moved to, a state
	// (previous "" for a new lot): a lot put in quarantine opens its NC.
	LotStatusChanged func(ctx context.Context, org int, l *Lot, previous string)
}

// Store reads and writes the MES tables. Every method is scoped to one
// organization: an id of another organization is not found.
type Store struct {
	DB    *sql.DB
	Hooks Hooks
	// Now is the clock (tests); time.Now when nil.
	Now func() time.Time
	// CF checks the custom fields of orders, operations, lots, stops and
	// samples (one made on the database when nil).
	CF     *customfields.Service
	cfOnce sync.Once
}

// Fields is the custom fields service the store checks values with.
func (s *Store) Fields() *customfields.Service { return s.cf() }

// cf is the custom fields service.
func (s *Store) cf() *customfields.Service {
	s.cfOnce.Do(func() {
		if s.CF == nil {
			s.CF = customfields.For(s.DB)
		}
	})
	return s.CF
}

// actorOr is who writes custom values: an internal writer (the ERP import)
// acts as an administrator.
func actorOr(a customfields.Actor) customfields.Actor {
	if a.Role == "" {
		return customfields.SystemActor
	}
	return a
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Store) kick() {
	if s.Hooks.Kick != nil {
		s.Hooks.Kick()
	}
}

// shiftAt is the organization's shift running at a time, 0 for none.
func (s *Store) shiftAt(ctx context.Context, org int, at time.Time) (int, bool) {
	list, err := shifts.Load(ctx, s.DB, shifts.Scope{OrgID: org})
	if err != nil || len(list) == 0 || shifts.FactoryDefault(list) {
		// No shifts chosen: every hour is planned, none is a shift.
		return 0, true
	}
	sh, _, _ := shifts.ActiveAtIn(list, at, s.zone(ctx, org))
	if sh == nil {
		return 0, false
	}
	return sh.ID, true
}

// assetOf checks a machine is the organization's.
func (s *Store) assetOf(ctx context.Context, org, id int) error {
	var one int
	if err := s.DB.QueryRowContext(ctx, `SELECT 1 FROM assets WHERE id = $1 AND org_id = $2`, id, org).Scan(&one); err != nil {
		return invalid("machine %d is not a machine of this organization", id)
	}
	return nil
}

// tagOf checks a tag is the organization's.
func (s *Store) tagOf(ctx context.Context, org, id int) error {
	var one int
	if err := s.DB.QueryRowContext(ctx, `
		SELECT 1 FROM tags t JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id
		JOIN sites si ON si.id = a.site_id WHERE t.id = $1 AND si.org_id = $2`, id, org).Scan(&one); err != nil {
		return invalid("tag %d is not a tag of this organization", id)
	}
	return nil
}

// PlannedSeconds is the planned production time of [from, to): what the
// organization's shifts cover, or all of it without shifts chosen.
func (s *Store) PlannedSeconds(ctx context.Context, org int, from, to time.Time) float64 {
	if !to.After(from) {
		return 0
	}
	list, err := shifts.Load(ctx, s.DB, shifts.Scope{OrgID: org})
	if err != nil || len(list) == 0 || shifts.FactoryDefault(list) {
		return to.Sub(from).Seconds()
	}
	return shifts.PlannedMinutesIn(list, from, to, s.zone(ctx, org)) * 60
}

// zone is the clock of the organization's shifts: its own time zone, else the
// server's (TZ), as before the organization had one.
func (s *Store) zone(ctx context.Context, org int) *time.Location {
	return orgzone.Load(ctx, s.DB, org).Location(0, reports.ServerZone())
}

func nullInt(p *int) interface{} {
	if p == nil || *p <= 0 {
		return nil
	}
	return *p
}

func intPtr(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	i := int(v.Int64)
	return &i
}

func floatPtr(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	f := v.Float64
	return &f
}

func timePtr(v sql.NullTime) *time.Time {
	if !v.Valid {
		return nil
	}
	t := v.Time
	return &t
}
