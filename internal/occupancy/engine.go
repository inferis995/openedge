package occupancy

import (
	"context"
	"fmt"
	"log"
	"time"
)

// Engine moves every space's state on, tick by tick: it reads the sources'
// current values, combines them with the bookings, debounces, stores the
// state and the hour, and on a change of state calls the hooks (building
// automation's scenes and programs) and logs what they did.
type Engine struct {
	Store *Store
	// Current is a tag's current value (false: none, or bad quality).
	Current func(tagID int) (float64, bool)
	// Hook runs a space's automation on a change of state and says what it
	// did (nil: nothing runs).
	Hook func(ctx context.Context, sp *Space, occupied bool, now time.Time) string
	// Off lists the organizations with the module switched off.
	Off func(ctx context.Context) map[int]bool
	// MaxGap bounds the time one tick accounts for (a server that was
	// down does not book its whole absence to the last state).
	MaxGap time.Duration
}

// Tick moves every enabled space on to now.
func (e *Engine) Tick(ctx context.Context, now time.Time) {
	spaces, err := e.Store.ListSpaces(ctx, 0, 0)
	if err != nil {
		log.Printf("[OCCUPANCY] spaces: %v", err)
		return
	}
	bookings, err := e.Store.Bookings(ctx, 0, 0, now, now.Add(time.Second))
	if err != nil {
		log.Printf("[OCCUPANCY] bookings: %v", err)
		return
	}
	booked := map[int]bool{}
	for i := range bookings {
		booked[bookings[i].SpaceID] = true
	}
	var off map[int]bool
	if e.Off != nil {
		off = e.Off(ctx)
	}
	for i := range spaces {
		sp := &spaces[i]
		if off[sp.OrgID] {
			continue
		}
		if err := e.step(ctx, sp, booked[sp.ID], now); err != nil {
			log.Printf("[OCCUPANCY] space %d: %v", sp.ID, err)
		}
	}
}

// step moves one space on.
func (e *Engine) step(ctx context.Context, sp *Space, booked bool, now time.Time) error {
	values := map[int]Value{}
	for _, src := range sp.Sources {
		if e.Current != nil {
			v, ok := e.Current(src.TagID)
			values[src.TagID] = Value{Value: v, OK: ok}
		}
	}
	raw, count, ok := Combine(sp, values, booked)
	prev := State{}
	if sp.State != nil {
		prev = *sp.State
	}
	gap := e.MaxGap
	if gap <= 0 {
		gap = 5 * time.Minute
	}
	// The time since the last tick belongs to the state the space was in.
	if !prev.UpdatedAt.IsZero() && now.After(prev.UpdatedAt) {
		dt := now.Sub(prev.UpdatedAt)
		if dt > gap {
			dt = gap
		}
		if !prev.Stale {
			if err := e.Store.AddHour(ctx, sp.OrgID, sp.ID, hourOf(&prev, now, dt)); err != nil {
				return err
			}
		}
	}
	if !ok {
		prev.Stale, prev.UpdatedAt = true, now
		if prev.RawSince.IsZero() {
			prev.RawSince, prev.Since = now, now
		}
		return e.Store.SaveState(ctx, sp.OrgID, sp.ID, &prev)
	}
	next := prev
	changed := Step(&next, raw, count, booked, now, time.Duration(sp.OnDelayS)*time.Second, time.Duration(sp.OffDelayS)*time.Second)
	if err := e.Store.SaveState(ctx, sp.OrgID, sp.ID, &next); err != nil {
		return err
	}
	if !changed {
		return nil
	}
	detail := ""
	if e.Hook != nil {
		detail = e.Hook(ctx, sp, next.Occupied, now)
	}
	if detail == "" {
		detail = "no automation"
	}
	return e.Store.AddEvent(ctx, sp.OrgID, &Event{SpaceID: sp.ID, At: now, Occupied: next.Occupied, Count: next.Count, Detail: detail})
}

// hourOf is the seconds dt (ending at now) of state s, booked to the hour
// now falls in.
func hourOf(s *State, now time.Time, dt time.Duration) *HourRow {
	sec := dt.Seconds()
	r := &HourRow{Hour: now.Truncate(time.Hour), ObservedS: sec, MaxCount: s.Count}
	if s.Occupied {
		r.OccupiedS = sec
		r.CountS = float64(s.Count) * sec
	}
	if s.Booked {
		r.BookedS = sec
		if !s.Occupied {
			r.BookedVacantS = sec
		}
	}
	return r
}

// HookText names what a hook did, for the log.
func HookText(kind string, id int, err error) string {
	if err != nil {
		return fmt.Sprintf("%s %d: %v", kind, id, err)
	}
	return fmt.Sprintf("%s %d: ok", kind, id)
}
