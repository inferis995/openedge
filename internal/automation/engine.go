package automation

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
)

// Engine carries out the schedules and the scenes.
//
// Every core-api ticks; a tick does its work only on the active server
// (Active) and under a lock no other server holds (Exclusive). Beyond
// that, every event is claimed in the database before it is written
// (Store.ClaimFire moves the schedule's last handled instant with a
// compare-and-set), so an event is written once whatever the servers do —
// two ticking at once, one dying mid-tick, a failover.
//
// An event is written when its tick sees it, normally within Tick of its
// time. One seen later than Grace (no server was running) is written late
// only by a schedule with resync_on_start (trigger catch_up), otherwise it
// is logged as missed. On the first tick a server does — at start and when
// it becomes the active one, i.e. when no server ticked for longer than
// Grace — the schedules with resync_on_start write the value in force now.
type Engine struct {
	Store *Store
	Write Writer
	// Current is a tag's last value, for a scene that restores what it
	// found (nil: nothing is restored).
	Current func(tagID int) (interface{}, bool)
	// Notify tells the organization's channels that writes failed.
	Notify func(org int, severity, subject, message string)
	// Active reports whether this server runs the jobs (nil: always).
	Active func(ctx context.Context) bool
	// Exclusive runs fn unless another server runs the job (nil: runs it).
	Exclusive func(ctx context.Context, name string, fn func(context.Context)) bool
	// Enabled reports whether the organization has the module on (nil: on).
	Enabled func(ctx context.Context, org int) bool
	Grace   time.Duration

	mu         sync.Mutex
	sceneLocks map[int]*sync.Mutex
	lastPrune  time.Time
}

// DefaultGrace is how late an event may be written and still count as on time.
const DefaultGrace = 2 * time.Minute

func (e *Engine) grace() time.Duration {
	if e.Grace > 0 {
		return e.Grace
	}
	return DefaultGrace
}

// Run ticks every period until ctx ends.
func (e *Engine) Run(ctx context.Context, period time.Duration) {
	t := time.NewTicker(period)
	defer t.Stop()
	for {
		e.safeTick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (e *Engine) safeTick(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[AUTOMATION] tick: %v", r)
		}
	}()
	tctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	e.Tick(tctx, time.Now())
}

// Tick handles what is due at now.
func (e *Engine) Tick(ctx context.Context, now time.Time) {
	if e.Active != nil && !e.Active(ctx) {
		return
	}
	run := func(ctx context.Context) { e.tick(ctx, now) }
	if e.Exclusive != nil {
		e.Exclusive(ctx, "automation-schedules", run)
		return
	}
	run(ctx)
}

func (e *Engine) tick(ctx context.Context, now time.Time) {
	// The engine was not running (no server ticked for longer than Grace):
	// this tick is a start or a failover, and the schedules that ask for it
	// write the value in force.
	prev, err := e.Store.Heartbeat(ctx, now)
	if err != nil {
		log.Printf("[AUTOMATION] heartbeat: %v", err)
		return
	}
	takeover := prev.IsZero() || now.Sub(prev) > e.grace()
	list, err := e.Store.EnabledSchedules(ctx)
	if err != nil {
		log.Printf("[AUTOMATION] schedules: %v", err)
		return
	}
	cals := map[int]Calendars{}
	off := map[int]bool{}
	for i := range list {
		s := &list[i]
		if _, seen := off[s.OrgID]; !seen {
			off[s.OrgID] = e.Enabled != nil && !e.Enabled(ctx, s.OrgID)
		}
		if off[s.OrgID] {
			continue
		}
		c, ok := cals[s.OrgID]
		if !ok {
			if c, err = e.Store.CalendarMap(ctx, s.OrgID); err != nil {
				log.Printf("[AUTOMATION] calendars of org %d: %v", s.OrgID, err)
				continue
			}
			cals[s.OrgID] = c
		}
		if takeover && s.ResyncOnStart {
			e.resync(ctx, s, c, now)
			continue
		}
		e.tickSchedule(ctx, s, c, now)
	}
	e.mu.Lock()
	prune := now.Sub(e.lastPrune) > time.Hour
	if prune {
		e.lastPrune = now
	}
	e.mu.Unlock()
	if prune {
		e.Store.PruneRuns(ctx, 180*24*time.Hour)
	}
}

// Effective is a schedule's state at t with its override: the value that
// should be on its points.
func (e *Engine) Effective(s *Schedule, loc *time.Location, cals Calendars, t time.Time) State {
	if s.Override.Active(t) {
		at := s.Override.At
		return State{InForce: true, Value: s.Override.Value, Since: &at, Source: "override"}
	}
	return s.ValueAt(t, loc, cals)
}

// resync writes the value in force at start or failover.
func (e *Engine) resync(ctx context.Context, s *Schedule, cals Calendars, now time.Time) {
	ok, err := e.Store.ClaimResync(ctx, s.ID, now)
	if err != nil {
		log.Printf("[AUTOMATION] schedule %d resync: %v", s.ID, err)
	}
	if err != nil || !ok {
		return
	}
	st := e.Effective(s, e.Store.Location(ctx, s), cals, now)
	if st.Value == nil {
		return
	}
	e.apply(ctx, s, st.Value, TriggerResync, "", nil, "the value in force when the server started or took over")
}

func (e *Engine) tickSchedule(ctx context.Context, s *Schedule, cals Calendars, now time.Time) {
	loc := e.Store.Location(ctx, s)
	// An override that ran out: back to the program, once.
	if s.Override != nil && !s.Override.Active(now) {
		if ok, err := e.Store.TakeOverride(ctx, s.OrgID, s.ID, s.Override.At); err == nil && ok {
			if st := s.ValueAt(now, loc, cals); st.Value != nil {
				e.apply(ctx, s, st.Value, TriggerResume, "", nil, "the override ended: back to the program")
			}
		}
		return
	}
	from := s.LastFiredAt
	if now.Sub(from) > 48*time.Hour {
		from = now.Add(-48 * time.Hour)
	}
	trs := s.Transitions(from, now, loc, cals)
	if len(trs) == 0 {
		// Keep the window short when nothing happens for a long time.
		if now.Sub(s.LastFiredAt) > time.Hour {
			_, _ = e.Store.ClaimFire(ctx, s.ID, s.LastFiredAt, now)
		}
		return
	}
	claimed, err := e.Store.ClaimFire(ctx, s.ID, s.LastFiredAt, now)
	if err != nil || !claimed {
		return // another server handled them
	}
	last := trs[len(trs)-1]
	at := last.At
	switch {
	case s.Override.Active(now):
		e.log(ctx, s, TriggerSchedule, StatusSkipped, last.Value, &at, fmt.Sprintf("held back by the override of %s until %s",
			s.Override.By, s.Override.Until.Format(time.RFC3339)))
	case now.Sub(last.At) > e.grace() && !s.ResyncOnStart:
		e.log(ctx, s, TriggerSchedule, StatusMissed, last.Value, &at, fmt.Sprintf("%d event(s) not written in time (no server was running)", len(trs)))
	case now.Sub(last.At) > e.grace():
		e.apply(ctx, s, last.Value, TriggerCatchUp, "", &at, fmt.Sprintf("written late: %d event(s) due while no server was running", len(trs)))
	default:
		e.apply(ctx, s, last.Value, TriggerSchedule, "", &at, last.Source)
	}
}

func (e *Engine) log(ctx context.Context, s *Schedule, trigger, status string, value interface{}, scheduled *time.Time, detail string) {
	r := &Run{OrgID: s.OrgID, Kind: KindSchedule, RefID: s.ID, RefName: s.Name, Trigger: trigger, Actor: "schedule",
		ScheduledAt: scheduled, Status: status, Value: value, Detail: detail}
	if _, err := e.Store.AddRun(ctx, r); err != nil {
		log.Printf("[AUTOMATION] schedule %d log: %v", s.ID, err)
	}
}

// apply writes a schedule's value to its tags and drives its scene, and
// logs it.
func (e *Engine) apply(ctx context.Context, s *Schedule, value interface{}, trigger, actor string, scheduled *time.Time, detail string) *Run {
	if actor == "" {
		actor = "schedule"
	}
	r := &Run{OrgID: s.OrgID, Kind: KindSchedule, RefID: s.ID, RefName: s.Name, Trigger: trigger, Actor: actor,
		ScheduledAt: scheduled, Value: value, Detail: detail}
	r.Results = e.writeTags(ctx, s.OrgID, s.TagIDs, value, "schedule", fmt.Sprintf("schedule %d (%s) %s by %s", s.ID, s.Name, trigger, actor))
	if s.SceneID != nil {
		sceneTrigger := TriggerSchedule
		var sr *Run
		var err error
		if Truthy(value) {
			sr, err = e.ActivateScene(ctx, s.OrgID, *s.SceneID, sceneTrigger, fmt.Sprintf("schedule %d (%s)", s.ID, s.Name))
		} else {
			sr, err = e.DeactivateScene(ctx, s.OrgID, *s.SceneID, sceneTrigger, fmt.Sprintf("schedule %d (%s)", s.ID, s.Name))
		}
		res := WriteResult{Alias: fmt.Sprintf("scene %d", *s.SceneID), Value: Truthy(value), OK: err == nil}
		if err != nil {
			res.Error = err.Error()
		} else if sr != nil && sr.Status != StatusOK {
			res.OK, res.Error = false, fmt.Sprintf("the scene's run %d is %s", sr.ID, sr.Status)
		}
		r.Results = append(r.Results, res)
	}
	r.Status = statusOf(r.Results)
	if _, err := e.Store.AddRun(ctx, r); err != nil {
		log.Printf("[AUTOMATION] schedule %d log: %v", s.ID, err)
	}
	e.Store.RecordOutcome(ctx, s.ID, value, r.Status, time.Now())
	e.notifyFailures(s.OrgID, "schedule", s.Name, r)
	return r
}

// writeTags writes one value to several tags, each in its type.
func (e *Engine) writeTags(ctx context.Context, org int, ids []int, value interface{}, via, detail string) []WriteResult {
	if len(ids) == 0 {
		return []WriteResult{}
	}
	tags, err := e.Store.Tags(ctx, org, ids)
	if err != nil {
		out := make([]WriteResult, len(ids))
		for i, id := range ids {
			out[i] = WriteResult{TagID: id, Value: value, Error: "reading the tag: " + err.Error()}
		}
		return out
	}
	writes := make([]TagWrite, 0, len(ids))
	var out []WriteResult
	for _, id := range ids {
		t, ok := tags[id]
		if !ok {
			out = append(out, WriteResult{TagID: id, Value: value, Error: "not a tag of this organization any more"})
			continue
		}
		writes = append(writes, TagWrite{TagID: id, Value: ValueFor(t.DataType, value)})
	}
	return append(out, e.write(ctx, org, writes, via, detail)...)
}

func (e *Engine) write(ctx context.Context, org int, writes []TagWrite, via, detail string) []WriteResult {
	if len(writes) == 0 {
		return nil
	}
	if e.Write == nil {
		out := make([]WriteResult, len(writes))
		for i, w := range writes {
			out[i] = WriteResult{TagID: w.TagID, Value: w.Value, Error: "the write path is not ready"}
		}
		return out
	}
	return e.Write(ctx, org, writes, via, detail)
}

func (e *Engine) notifyFailures(org int, kind, name string, r *Run) {
	if e.Notify == nil || r.Status == StatusOK {
		return
	}
	var failed []string
	for i := range r.Results {
		if !r.Results[i].OK {
			who := r.Results[i].Alias
			if who == "" {
				who = fmt.Sprintf("tag %d", r.Results[i].TagID)
			}
			failed = append(failed, who+": "+r.Results[i].Error)
		}
	}
	label := map[string]string{"schedule": "Programma orario", "scene": "Scenario"}[kind]
	e.Notify(org, "warning", fmt.Sprintf("%s %s", label, name),
		fmt.Sprintf("%s %q (%s): scrittura non riuscita — %s", label, name, r.Trigger, strings.Join(failed, "; ")))
}

// ---- operator actions ------------------------------------------------------------

// OverrideRequest is an operator's override: a value for some minutes,
// until the next event, or until a time.
type OverrideRequest struct {
	Value     interface{} `json:"value"`
	Minutes   int         `json:"minutes,omitempty"`
	UntilNext bool        `json:"until_next_event,omitempty"`
	Until     *time.Time  `json:"until,omitempty"`
	Reason    string      `json:"reason,omitempty"`
}

// SetOverride forces a value on a schedule's points and holds its events
// back until the override ends; the value is written at once.
func (e *Engine) SetOverride(ctx context.Context, org, id int, req *OverrideRequest, by string, now time.Time) (*Schedule, *Run, error) {
	s, err := e.Store.GetSchedule(ctx, org, id)
	if err != nil {
		return nil, nil, err
	}
	v, err := s.CheckValue(req.Value)
	if err != nil {
		return nil, nil, validation("%v", err)
	}
	var until time.Time
	switch {
	case req.Until != nil:
		until = *req.Until
	case req.Minutes > 0:
		until = now.Add(time.Duration(req.Minutes) * time.Minute)
	case req.UntilNext:
		cals, err := e.Store.CalendarMap(ctx, org)
		if err != nil {
			return nil, nil, err
		}
		next := s.Next(now, e.Store.Location(ctx, s), cals)
		if next == nil {
			return nil, nil, validation("the program has no next event: give minutes or a time")
		}
		until = next.At
	default:
		return nil, nil, validation("say how long: minutes, until_next_event or until")
	}
	if !until.After(now) {
		return nil, nil, validation("the override must end in the future")
	}
	if until.Sub(now) > 31*24*time.Hour {
		return nil, nil, validation("an override lasts at most 31 days")
	}
	o := &Override{Value: v, Until: until, By: by, At: now.Truncate(time.Microsecond), Reason: strings.TrimSpace(req.Reason)}
	if len(o.Reason) > 500 {
		o.Reason = o.Reason[:500]
	}
	if err := e.Store.SetOverride(ctx, org, id, o); err != nil {
		return nil, nil, err
	}
	s.Override = o
	r := e.apply(ctx, s, v, TriggerOverride, by, nil, fmt.Sprintf("forced until %s%s", until.Format(time.RFC3339), reasonSuffix(o.Reason)))
	return s, r, nil
}

func reasonSuffix(r string) string {
	if r == "" {
		return ""
	}
	return ": " + r
}

// CancelOverride ends an override now: the value in force is written again.
func (e *Engine) CancelOverride(ctx context.Context, org, id int, by string, now time.Time) (*Schedule, *Run, error) {
	s, err := e.Store.GetSchedule(ctx, org, id)
	if err != nil {
		return nil, nil, err
	}
	if s.Override == nil {
		return s, nil, nil
	}
	ok, err := e.Store.TakeOverride(ctx, org, id, s.Override.At)
	if err != nil || !ok {
		return s, nil, err
	}
	s.Override = nil
	cals, err := e.Store.CalendarMap(ctx, org)
	if err != nil {
		return s, nil, err
	}
	st := s.ValueAt(now, e.Store.Location(ctx, s), cals)
	if st.Value == nil {
		return s, nil, nil
	}
	return s, e.apply(ctx, s, st.Value, TriggerResume, by, nil, "override cancelled: back to the program"), nil
}

// ApplyNow writes the value in force now (with its override).
func (e *Engine) ApplyNow(ctx context.Context, org, id int, by string, now time.Time) (*Run, error) {
	s, err := e.Store.GetSchedule(ctx, org, id)
	if err != nil {
		return nil, err
	}
	cals, err := e.Store.CalendarMap(ctx, org)
	if err != nil {
		return nil, err
	}
	st := e.Effective(s, e.Store.Location(ctx, s), cals, now)
	if st.Value == nil {
		return nil, validation("the program gives no value now")
	}
	return e.apply(ctx, s, st.Value, TriggerManual, by, nil, "the value in force, written on request"), nil
}

// ---- scenes ------------------------------------------------------------------------

func (e *Engine) sceneLock(id int) *sync.Mutex {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sceneLocks == nil {
		e.sceneLocks = map[int]*sync.Mutex{}
	}
	if e.sceneLocks[id] == nil {
		e.sceneLocks[id] = &sync.Mutex{}
	}
	return e.sceneLocks[id]
}

// ActivateScene writes a scene's steps in order, waiting each step's delay,
// and logs it. With restore_on_deactivate the values found first are kept.
func (e *Engine) ActivateScene(ctx context.Context, org, id int, trigger, actor string) (*Run, error) {
	sc, err := e.Store.GetScene(ctx, org, id)
	if err != nil {
		return nil, err
	}
	lock := e.sceneLock(id)
	lock.Lock()
	defer lock.Unlock()
	r := &Run{OrgID: org, Kind: KindScene, RefID: id, RefName: sc.Name, Trigger: trigger, Actor: actor, Status: StatusRunning, Value: true}
	if _, err := e.Store.AddRun(ctx, r); err != nil {
		return nil, err
	}
	var saved map[int]interface{}
	if sc.RestoreOnDeactivate && e.Current != nil {
		saved = map[int]interface{}{}
		if sc.Active && sc.SavedValues != nil {
			saved = sc.SavedValues // activated again: keep what was there before the first time
		} else {
			for _, st := range sc.Steps {
				if v, ok := e.Current(st.TagID); ok {
					saved[st.TagID] = v
				}
			}
		}
	}
	detail := fmt.Sprintf("scene %d (%s) activated by %s", sc.ID, sc.Name, actor)
	results := []WriteResult{}
	var batch []TagWrite
	flush := func() {
		results = append(results, e.write(ctx, org, batch, "scene", detail)...)
		batch = nil
	}
	for i, st := range sc.Steps {
		if st.DelayMs > 0 && i > 0 {
			flush()
			select {
			case <-ctx.Done():
				results = append(results, WriteResult{TagID: st.TagID, Alias: st.Alias, Value: st.Value, Error: "cancelled before this step"})
				r.Results, r.Status, r.Detail = results, StatusFailed, "interrupted"
				_ = e.Store.FinishRun(context.Background(), r)
				return r, ctx.Err()
			case <-time.After(time.Duration(st.DelayMs) * time.Millisecond):
			}
		}
		batch = append(batch, TagWrite{TagID: st.TagID, Value: ValueFor(st.DataType, st.Value)})
	}
	flush()
	fillAliases(results, sc.Steps)
	r.Results, r.Status = results, statusOf(results)
	if err := e.Store.setSceneState(ctx, org, id, true, actor, saved); err != nil {
		log.Printf("[AUTOMATION] scene %d state: %v", id, err)
	}
	if err := e.Store.FinishRun(ctx, r); err != nil {
		log.Printf("[AUTOMATION] scene %d log: %v", id, err)
	}
	e.notifyFailures(org, "scene", sc.Name, r)
	return r, nil
}

// DeactivateScene marks a scene inactive and, with restore_on_deactivate,
// writes back the values it found.
func (e *Engine) DeactivateScene(ctx context.Context, org, id int, trigger, actor string) (*Run, error) {
	sc, err := e.Store.GetScene(ctx, org, id)
	if err != nil {
		return nil, err
	}
	lock := e.sceneLock(id)
	lock.Lock()
	defer lock.Unlock()
	r := &Run{OrgID: org, Kind: KindScene, RefID: id, RefName: sc.Name, Trigger: TriggerDeactivate, Actor: actor, Value: false,
		Results: []WriteResult{}}
	if trigger != TriggerManual {
		r.Detail = "by " + trigger
	}
	switch {
	case !sc.RestoreOnDeactivate:
		r.Status, r.Detail = StatusOK, strings.TrimSpace(r.Detail+" (nothing to restore)")
	case len(sc.SavedValues) == 0:
		r.Status, r.Detail = StatusOK, strings.TrimSpace(r.Detail+" (no previous values kept)")
	default:
		var writes []TagWrite
		for _, st := range sc.Steps {
			if v, ok := sc.SavedValues[st.TagID]; ok {
				writes = append(writes, TagWrite{TagID: st.TagID, Value: ValueFor(st.DataType, v)})
				delete(sc.SavedValues, st.TagID) // one write per tag
			}
		}
		r.Results = e.write(ctx, org, writes, "scene", fmt.Sprintf("scene %d (%s) deactivated by %s: previous values", sc.ID, sc.Name, actor))
		fillAliases(r.Results, sc.Steps)
		r.Status = statusOf(r.Results)
	}
	if err := e.Store.setSceneState(ctx, org, id, false, actor, nil); err != nil {
		log.Printf("[AUTOMATION] scene %d state: %v", id, err)
	}
	if _, err := e.Store.AddRun(ctx, r); err != nil {
		log.Printf("[AUTOMATION] scene %d log: %v", id, err)
	}
	e.notifyFailures(org, "scene", sc.Name, r)
	return r, nil
}

func fillAliases(results []WriteResult, steps []SceneStep) {
	alias := map[int]string{}
	for _, st := range steps {
		alias[st.TagID] = st.Alias
	}
	for i := range results {
		if results[i].Alias == "" {
			results[i].Alias = alias[results[i].TagID]
		}
	}
}
