package alarms

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"

	"github.com/ralph/industrial-edge-middleware/internal/logging"
)

const (
	// alarmDBTimeout bounds every DB call on the alarm firing path. The pool is
	// opened with statement_timeout=30s, which is far too long for a loop that
	// has to scan every tag of a gateway once per poll cycle.
	alarmDBTimeout = 5 * time.Second

	// alarmInsertRetryInterval is the minimum spacing between attempts to
	// persist an alarm whose INSERT failed. tickDelays runs once per second;
	// without this floor an unreachable database would be hammered every tick.
	alarmInsertRetryInterval = 30 * time.Second
)

// MQTT publisher interface expected by AlarmManager
type MQTTPublisher interface {
	PublishWithQoS(topic string, payload interface{}, qos byte, retained bool) error
}

// eventRef carries the alarm_events row id of ONE alarm occurrence. The live
// track and every queued I/O action for that occurrence share the same pointer:
// the ACTIVE write fills the id in, the CLEARED write reads it back when it
// executes. That indirection is what lets a CLEARED transition be decided (and
// the track deleted) while the ACTIVE row is still being written — the clear
// still finds the right row instead of orphaning an ACTIVE event.
//
// Always read/written with Manager.mu held.
type eventRef struct{ id int }

// ActiveAlarmTracks state of an alarm rule that is currently active or in delay
type activeAlarmTrack struct {
	Definition   models.AlarmDefinition
	ActiveSince  time.Time
	Triggered    bool // True if it has passed the delay phase and fired via MQTT
	InitialValue float64
	FiredAt      time.Time // When Triggered became true — the alarm_events.trigger_time
	Event        *eventRef // Database alarm_events.id for CLEARED updates (id==0: not persisted yet)

	// NextInsertRetry throttles re-attempts of a failed ACTIVE insert. Zero
	// means "no write has been attempted yet".
	NextInsertRetry time.Time
}

// alarmIO is one durable side-effect plus notification that a state transition
// decided on. Transitions are computed under Manager.mu and appended to
// Manager.pendingIO; the DB writes and the OnAlarmEvent publish then happen in
// drainIO() with NO lock held, so a Postgres stall or a full MQTT publish queue
// can no longer freeze the scan of the remaining tags on the gateway.
type alarmIO struct {
	tagID       int
	alias       string
	lookupAlias bool // resolve alias from the DB (callers that do not have it)
	def         models.AlarmDefinition
	value       float64
	status      string // "ACTIVE" or "CLEARED"
	ref         *eventRef
	triggeredAt time.Time
	// clearedAt is when the condition cleared (CLEARED only). Zero means now.
	clearedAt time.Time
	// notify is false for insert retries: the operator has already been told
	// about this alarm, only the durable record was missing.
	notify bool
}

type Manager struct {
	db           *sql.DB
	store        alarmStore // durable writes; nil when no DB is attached (tests)
	mqttClient   MQTTPublisher
	gatewayID    int
	orgID        int
	siteName     string
	areaName     string
	gatewayName  string
	definitions  map[int][]models.AlarmDefinition  // tag_id -> definitions
	activeTracks map[int]map[int]*activeAlarmTrack // tag_id -> definition_id -> track
	samples      map[int]*sampleState              // tag_id -> health state, only for tags with a health rule
	readings     map[int]reading                   // tag_id -> last good value, for Reevaluate; also of tags without rules
	pendingIO    []alarmIO                         // ordered queue drained outside the lock
	ioDraining   bool                              // a goroutine is inside drainIO
	restored     bool                              // the alarms still open were read back
	mu           sync.RWMutex

	// OnAlarmEvent is called whenever an alarm state changes (e.g. triggered or cleared)
	// This allows the parent driver to publish the alarm to the cloud (e.g. on sys/alarms).
	//
	// eventID is the alarm_events row this state change refers to: the row this
	// manager just INSERTed on ACTIVE, or the row tracked since the alarm fired on
	// CLEARED. The driver forwards it so core-api knows the row already exists and
	// skips its own INSERT/UPDATE — otherwise every alarm would be persisted twice.
	// It is 0 only when the DB write failed or no DB is attached (tests).
	OnAlarmEvent func(eventID int, tagID int, alias string, def models.AlarmDefinition, val float64, status string)
}

func NewManager(db *sql.DB, mqttClient MQTTPublisher, gatewayID int) *Manager {
	m := &Manager{
		db:           db,
		mqttClient:   mqttClient,
		gatewayID:    gatewayID,
		definitions:  make(map[int][]models.AlarmDefinition),
		activeTracks: make(map[int]map[int]*activeAlarmTrack),
	}
	if db != nil {
		m.store = &sqlStore{db: db}
	}
	m.loadGatewayContext()
	m.LoadDefinitions() // and the alarms still open

	return m
}

// loadActiveAlarmsFromDB loads currently active alarms from database and restores tracking
// This ensures alarms are properly cleared even after driver restart
func (m *Manager) loadActiveAlarmsFromDB() {
	if m.db == nil {
		return
	}

	query := `
		SELECT ae.id, ae.tag_id, ae.definition_id, COALESCE(ae.value_at_trigger, 0), ae.trigger_time
		FROM alarm_events ae
		JOIN tags t ON ae.tag_id = t.id
		WHERE t.gateway_id = $1 AND ae.status IN ('ACTIVE', 'ACKNOWLEDGED') AND ae.clear_time IS NULL
		  AND ae.definition_id IS NOT NULL
	`
	rows, err := m.db.Query(query, m.gatewayID)
	if err != nil {
		log.Printf("[ALARM-MANAGER] Error loading active alarms from DB: %v", err)
		return
	}
	defer rows.Close()

	type openAlarm struct {
		eventID, tagID, defID int
		triggerValue          float64
		triggerTime           time.Time
	}
	var open []openAlarm
	for rows.Next() {
		var o openAlarm
		if err = rows.Scan(&o.eventID, &o.tagID, &o.defID, &o.triggerValue, &o.triggerTime); err != nil {
			break
		}
		open = append(open, o)
	}
	if err == nil {
		err = rows.Err()
	}
	if err != nil {
		// All or nothing: an alarm left out would never be cleared. The next
		// LoadDefinitions tries again.
		log.Printf("[ALARM-MANAGER] Error loading active alarms from DB: %v", err)
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.restored = true

	count := 0
	for _, o := range open {
		eventID, tagID, defID, triggerValue, triggerTime := o.eventID, o.tagID, o.defID, o.triggerValue, o.triggerTime
		if m.activeTracks[tagID][defID] != nil {
			continue // it fired again meanwhile, on the same row
		}

		// Find the definition for this alarm
		defs := m.definitions[tagID]
		for _, def := range defs {
			if def.ID == defID {
				// Restore tracking state with Triggered=true (already fired)
				if m.activeTracks[tagID] == nil {
					m.activeTracks[tagID] = make(map[int]*activeAlarmTrack)
				}
				m.activeTracks[tagID][defID] = &activeAlarmTrack{
					Definition:   def,
					ActiveSince:  triggerTime,
					Triggered:    true, // Already triggered (loaded from DB)
					InitialValue: triggerValue,
					FiredAt:      triggerTime,
					Event:        &eventRef{id: eventID}, // Critical: load the event ID for proper clearing
				}
				count++
				log.Printf("[ALARM-MANAGER] Restored active alarm tracking: tagID=%d, defID=%d, eventID=%d", tagID, defID, eventID)
				break
			}
		}
	}

	log.Printf("[ALARM-MANAGER] Loaded %d active alarms from database", count)
}

// loadGatewayContext fetches routing info for MQTT topics
func (m *Manager) loadGatewayContext() {
	if m.db == nil {
		return
	}
	query := `
		SELECT o.id, s.name, a.name, g.name
		FROM gateways g
		JOIN areas a ON g.area_id = a.id
		JOIN sites s ON a.site_id = s.id
		JOIN organizations o ON s.org_id = o.id
		WHERE g.id = $1
	`
	err := m.db.QueryRow(query, m.gatewayID).Scan(&m.orgID, &m.siteName, &m.areaName, &m.gatewayName)
	if err != nil {
		log.Printf("[ALARM-MANAGER] Error loading gateway context for %d: %v", m.gatewayID, err)
	}
}

// LoadDefinitions reads the enabled alarm definitions of this gateway's tags,
// but those of the tags switched off: nothing is read of them, and their
// silence is wanted.
func (m *Manager) LoadDefinitions() {
	if m.db == nil {
		log.Printf("[ALARM-MANAGER] Cannot load definitions: db is nil")
		return
	}

	log.Printf("[ALARM-MANAGER] Loading definitions for gateway %d...", m.gatewayID)

	rows, err := m.db.Query(`
		SELECT a.id, a.tag_id, a.alarm_type, a.threshold, a.deadband, a.delay_seconds, a.severity, COALESCE(a.message, ''), a.enabled
		FROM alarm_definitions a
		JOIN tags t ON a.tag_id = t.id
		WHERE t.gateway_id = $1 AND a.enabled = true AND t.enabled
	`, m.gatewayID)

	if err != nil {
		log.Printf("[ALARM-MANAGER] Error loading definitions: %v", err)
		return
	}
	defer rows.Close()

	newDefs := make(map[int][]models.AlarmDefinition)
	count := 0
	for rows.Next() {
		var d models.AlarmDefinition
		if serr := rows.Scan(
			&d.ID, &d.TagID, &d.AlarmType, &d.Threshold, &d.Deadband, &d.DelaySeconds,
			&d.Severity, &d.Message, &d.Enabled,
		); serr != nil {
			log.Printf("[ALARM-MANAGER] A definition is not complete and is left out: %v", serr)
			continue
		}
		newDefs[d.TagID] = append(newDefs[d.TagID], d)
		count++
	}
	if err := rows.Err(); err != nil {
		// Never a part of them: the alarms of the missing rules would be
		// cleared, and the rules not watched until the next change.
		log.Printf("[ALARM-MANAGER] Error loading definitions, keeping the current ones: %v", err)
		return
	}

	m.mu.Lock()
	m.definitions = newDefs
	m.pruneHealthState(newDefs)

	// Clean up active tracks that no longer have definitions
	for tagID, tracks := range m.activeTracks {
		validDefs := newDefs[tagID]
		for defID := range tracks {
			found := false
			for _, vd := range validDefs {
				if vd.ID == defID {
					found = true
					break
				}
			}
			if !found {
				// We must fire CLEAR if the track was triggered but definition is gone.
				// The alias lookup, the UPDATE and the callback all run in drainIO
				// once the lock is released — none of them belongs under m.mu.
				if tracks[defID].Triggered {
					m.queueIO(alarmIO{
						tagID:       tagID,
						lookupAlias: true,
						def:         tracks[defID].Definition,
						value:       tracks[defID].InitialValue,
						status:      "CLEARED",
						ref:         tracks[defID].Event,
						triggeredAt: tracks[defID].FiredAt,
						notify:      true,
					})
				}
				delete(tracks, defID)
			}
		}
	}
	m.mu.Unlock()

	m.drainIO()

	m.mu.Lock()
	restored := m.restored
	m.mu.Unlock()
	if !restored {
		m.loadActiveAlarmsFromDB()
	}

	log.Printf("[ALARM-MANAGER] Loaded %d active alarm rules for %d tags", count, len(newDefs))
}

// StartTicker runs a background loop to constantly evaluate DelaySeconds for tracked alarms
// This ensures that delays trigger on time even if the Modbus value doesn't change/poll frequently
func (m *Manager) StartTicker(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			log.Println("[ALARM-MANAGER] Ticker stopped")
			return
		case <-ticker.C:
			m.tickDelays()
		}
	}
}

// tickDelays evaluates all activeTracks to see if they reached their fire
// duration, and re-attempts the persistence of alarms whose INSERT failed.
//
// Only the state transitions happen under the lock: the writes and the MQTT
// publish are queued and executed by drainIO() afterwards, so a slow database
// can no longer stall the 1 s ticker (and, through it, every other alarm).
func (m *Manager) tickDelays() {
	m.mu.Lock()

	now := time.Now()

	for tagID, tracks := range m.activeTracks {
		for _, track := range tracks {
			switch {
			case !track.Triggered:
				durationSecs := int(now.Sub(track.ActiveSince).Seconds())
				if durationSecs >= track.Definition.DelaySeconds {
					// The alarm became true when the delay ran out, not when this
					// tick noticed: the same instant for a live tag, hours earlier
					// for a condition first seen in a batch of past readings.
					firedAt := track.ActiveSince.Add(time.Duration(track.Definition.DelaySeconds) * time.Second)
					if firedAt.After(now) {
						firedAt = now
					}
					track.Triggered = true
					track.FiredAt = firedAt
					track.NextInsertRetry = now.Add(alarmInsertRetryInterval)
					m.queueIO(alarmIO{
						tagID:       tagID,
						lookupAlias: true,
						def:         track.Definition,
						value:       track.InitialValue,
						status:      "ACTIVE",
						ref:         track.Event,
						triggeredAt: firedAt,
						notify:      true,
					})
				}

			case track.Event.id == 0 && !now.Before(track.NextInsertRetry):
				// The alarm was announced but its INSERT failed, so right now it
				// exists nowhere durable: a restart would lose it and no CLEARED
				// row could ever be written for it. Retry the write.
				//
				// notify=false — the operator was already told when the alarm
				// fired, and a retry must never produce a second notification.
				// NextInsertRetry is pushed forward here, under the lock, so a
				// dead database is retried at most every alarmInsertRetryInterval
				// instead of on every tick.
				track.NextInsertRetry = now.Add(alarmInsertRetryInterval)
				m.queueIO(alarmIO{
					tagID: tagID,
					// No alias lookup: nothing is published for a retry, so the
					// extra SELECT would be pure load on an already sick DB.
					def:         track.Definition,
					value:       track.InitialValue,
					status:      "ACTIVE",
					ref:         track.Event,
					triggeredAt: track.FiredAt,
					notify:      false,
				})
			}
		}
	}

	// After the value tracks, so a health alarm raised on this very tick is not
	// immediately revisited by the insert-retry branch above.
	m.tickHealth(now)

	m.mu.Unlock()

	m.drainIO()
}

// EvaluateTag checks a new tag value against all its alarm rules
func (m *Manager) EvaluateTag(tagID int, alias string, value interface{}, quality int) {
	m.EvaluateTagAt(tagID, alias, value, quality, time.Now())
}

// EvaluateTagAt evaluates a sample taken at `at`. An alarm it raises is
// stamped with that time: a device that reports a reading hours after taking
// it raised alarms stamped with the arrival, so the alarm history put an
// overtemperature hours after it happened. The health rules still count the
// arrival as the sign of life, since that is what they watch for.
func (m *Manager) EvaluateTagAt(tagID int, alias string, value interface{}, quality int, at time.Time) {
	m.evaluate(tagID, alias, value, quality, at, true)
}

// EvaluateThresholdsAt judges a value that is no sign of life of its device:
// one a person forced, or one of before the last, that came late. Frozen and
// comm_loss go on counting the real silence.
func (m *Manager) EvaluateThresholdsAt(tagID int, alias string, value interface{}, quality int, at time.Time) {
	m.evaluate(tagID, alias, value, quality, at, false)
}

func (m *Manager) evaluate(tagID int, alias string, value interface{}, quality int, at time.Time, live bool) {
	floatVal, isNumeric := toFloat(value)
	if quality != qualityGood || !isNumeric {
		// Bad quality, or a type the value rules cannot compare. Nothing here
		// can be judged; the health rules will notice on the next tick.
		return
	}
	if at.IsZero() {
		at = time.Now()
	}

	m.mu.Lock()
	if live || !at.Before(m.readings[tagID].at) {
		m.remember(tagID, reading{alias: alias, value: floatVal, at: at})
	}
	if defs := m.definitions[tagID]; len(defs) > 0 {
		if live {
			// The sign of life the health rules wait for.
			m.recordGoodSample(tagID, defs, floatVal, time.Now())
		}
		m.judge(tagID, alias, defs, floatVal, at)
	}
	m.mu.Unlock()

	// Everything that can block — the DB writes and the MQTT publish done by
	// OnAlarmEvent — happens here, with the lock released.
	m.drainIO()
}

// judge runs one reading, taken at `at`, through the value rules of a tag.
// MUST be called with m.mu held.
func (m *Manager) judge(tagID int, alias string, defs []models.AlarmDefinition, v float64, at time.Time) {
	for i := range defs {
		// Health rules are judged on the clock in tickDelays. Letting one fall
		// through here would be worse than ignoring it: isConditionViolated
		// does not know these types, so every incoming sample would look like
		// a recovery and clear an alarm that is still perfectly true.
		if !isHealthAlarm(defs[i].AlarmType) {
			m.judgeRule(tagID, alias, &defs[i], v, at)
		}
	}
}

// judgeRule advances one value rule by one reading.
// MUST be called with m.mu held.
func (m *Manager) judgeRule(tagID int, alias string, def *models.AlarmDefinition, v float64, at time.Time) {
	tracks := m.activeTracks[tagID]
	if tracks == nil {
		tracks = make(map[int]*activeAlarmTrack)
		m.activeTracks[tagID] = tracks
	}
	track, isTracking := tracks[def.ID]
	isViolating := isConditionViolated(*def, v)

	logging.Debugf("[ALARM-MANAGER-DEBUG] tagID=%d, defID=%d, type=%s, val=%v, isViolating=%v, isTracking=%v, Triggered=%v",
		tagID, def.ID, def.AlarmType, v, isViolating, isTracking, track != nil && track.Triggered)

	switch {
	case isViolating && !isTracking:
		// Condition just met. Start tracking; a delay is counted by the
		// StartTicker background loop.
		track = &activeAlarmTrack{Definition: *def, ActiveSince: at, InitialValue: v, Event: &eventRef{}}
		tracks[def.ID] = track
		if def.DelaySeconds == 0 {
			track.Triggered = true
			track.FiredAt = at
			track.NextInsertRetry = at.Add(alarmInsertRetryInterval)
			m.queueIO(alarmIO{
				tagID: tagID, alias: alias, def: *def, value: v,
				status: "ACTIVE", ref: track.Event, triggeredAt: at, notify: true,
			})
		}

	case isViolating || !isTracking:
		// Still violated, or still in spec: nothing changes.

	case !track.Triggered:
		// Still inside the delay window and the condition has already
		// stopped being violated: cancel the pending alarm.
		//
		// A delay exists precisely to require the condition to PERSIST,
		// but the clearing test uses the deadband, so a value between
		// (threshold - deadband) and threshold was neither "violating"
		// nor "cleared" and left the track in place — tickDelays then
		// raised a full alarm on a process that had been back in spec
		// for almost the whole delay. Hysteresis is only meaningful
		// once an alarm has actually been announced.
		delete(tracks, def.ID)

	case isCleared(*def, v):
		// It was fired, so the database is updated and a CLEAR event is
		// published. Both happen in drainIO, DB first: the callback publishes
		// downstream and consumers must never see a still-ACTIVE row for a
		// cleared alarm.
		if at.Before(track.FiredAt) {
			// The rule was changed after the reading: with a delay, the alarm
			// is younger than the reading that ends it.
			at = track.FiredAt
		}
		m.queueIO(alarmIO{
			tagID: tagID, alias: alias, def: *def, value: v,
			status: "CLEARED", ref: track.Event, triggeredAt: track.FiredAt, clearedAt: at, notify: true,
		})
		delete(tracks, def.ID)
	}
}

// Point is one reading of a tag, taken at At.
type Point struct {
	Value interface{}
	At    time.Time
}

// EvaluateTagSeries runs a batch of past readings, oldest first, through the
// alarm rules as if they had arrived live: delays are measured between the
// readings' own times, and every alarm is recorded with the time it became
// true and the time it cleared.
//
// A device that reports every few hours used to be judged on its newest
// reading only, so a threshold crossed for half an hour between two reports
// left a trace in the history and none in the alarm log. Now it is in the
// log, with its real start and end.
//
// Notifications are about the present: an alarm still active at the newest
// reading is notified, and so is the end of one the operator had already been
// told about. An excursion that started and ended inside the batch is only
// recorded — waking somebody for something that ended hours ago helps nobody.
func (m *Manager) EvaluateTagSeries(tagID int, alias string, points []Point, quality int) {
	if len(points) == 0 || quality != qualityGood {
		return
	}
	sorted := append([]Point(nil), points...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].At.Before(sorted[j].At) })

	newest, isNumeric := toFloat(sorted[len(sorted)-1].Value)

	m.mu.Lock()
	if isNumeric {
		m.remember(tagID, reading{alias: alias, value: newest, at: sorted[len(sorted)-1].At})
	}
	defs := m.definitions[tagID]
	if len(defs) == 0 {
		m.mu.Unlock()
		return
	}
	if isNumeric {
		m.recordGoodSample(tagID, defs, newest, time.Now())
	}
	if m.activeTracks[tagID] == nil {
		m.activeTracks[tagID] = make(map[int]*activeAlarmTrack)
	}
	tracks := m.activeTracks[tagID]
	// Alarms the operator already knows about (fired before this batch).
	known := make(map[int]bool)
	for id, t := range tracks {
		if t.Triggered {
			known[id] = true
		}
	}
	firstIO := len(m.pendingIO)

	for _, p := range sorted {
		v, ok := toFloat(p.Value)
		if !ok {
			continue
		}
		for i := range defs {
			if !isHealthAlarm(defs[i].AlarmType) {
				m.seriesStep(tagID, alias, tracks, &defs[i], p.At, v, known[defs[i].ID])
			}
		}
	}

	// An alarm raised in this batch and still active at the newest reading is
	// news: notify it.
	for i := firstIO; i < len(m.pendingIO); i++ {
		io := &m.pendingIO[i]
		if io.tagID != tagID || io.status != "ACTIVE" {
			continue
		}
		if t, ok := tracks[io.def.ID]; ok && t.Event == io.ref {
			io.notify = true
		}
	}

	m.mu.Unlock()
	m.drainIO()
}

// seriesStep advances one alarm rule by one reading of a batch, taken at `at`.
// known: the operator was told about this alarm before the batch, so its end
// is news. MUST be called with m.mu held.
func (m *Manager) seriesStep(tagID int, alias string, tracks map[int]*activeAlarmTrack, def *models.AlarmDefinition, at time.Time, v float64, known bool) {
	track, tracking := tracks[def.ID]
	if isConditionViolated(*def, v) {
		if !tracking {
			track = &activeAlarmTrack{Definition: *def, ActiveSince: at, InitialValue: v, Event: &eventRef{}}
			tracks[def.ID] = track
		}
		delay := time.Duration(def.DelaySeconds) * time.Second
		if !track.Triggered && at.Sub(track.ActiveSince) >= delay {
			firedAt := track.ActiveSince.Add(delay)
			track.Triggered = true
			track.FiredAt = firedAt
			track.NextInsertRetry = time.Now().Add(alarmInsertRetryInterval)
			m.queueIO(alarmIO{
				tagID: tagID, alias: alias, def: *def, value: track.InitialValue,
				status: "ACTIVE", ref: track.Event, triggeredAt: firedAt,
				notify: false, // decided once the batch is through
			})
		}
		return
	}
	if !tracking {
		return
	}
	if !track.Triggered {
		delete(tracks, def.ID) // back in spec before the delay ran out
		return
	}
	if isCleared(*def, v) {
		if !at.After(track.FiredAt) {
			// Zero-duration occurrence: fired and cleared on the same sample.
			// A real process cannot violate and recover in zero time — this
			// is a batch-replay artifact (one point re-evaluated after every
			// restart), and writing it stacked the duplicate CLEARED rows.
			// Drop it silently; the track is gone either way. The ACTIVE
			// queued a moment ago for this same track has not drained yet,
			// so pull it back out of the queue instead of orphaning an
			// ACTIVE row that could never clear.
			kept := m.pendingIO[:0]
			for i := range m.pendingIO {
				queued := &m.pendingIO[i]
				if queued.tagID != tagID || queued.def.ID != def.ID || queued.ref != track.Event {
					kept = append(kept, *queued)
				}
			}
			for i := len(kept); i < len(m.pendingIO); i++ {
				m.pendingIO[i] = alarmIO{}
			}
			m.pendingIO = kept
			delete(tracks, def.ID)
			return
		}
		m.queueIO(alarmIO{
			tagID: tagID, alias: alias, def: *def, value: v,
			status: "CLEARED", ref: track.Event, triggeredAt: track.FiredAt, clearedAt: at,
			notify: known,
		})
		delete(tracks, def.ID)
	}
}

// queueIO appends a durable side-effect to the pending queue.
// MUST be called with m.mu held.
func (m *Manager) queueIO(io alarmIO) {
	m.pendingIO = append(m.pendingIO, io)
	// The queue is deliberately unbounded — dropping an industrial alarm to save
	// memory is never the right trade — but a backlog this size means the DB or
	// the broker has been unresponsive for a long time and the operator should
	// know before the process runs out of memory.
	if n := len(m.pendingIO); n == 1000 || n%10000 == 0 {
		log.Printf("[ALARM-MANAGER] %d alarm writes/publishes are backed up — database or broker is not keeping up", n)
	}
}

// drainIO executes the queued alarm I/O with m.mu released.
//
// Ordering: actions are appended under m.mu in the exact order the transitions
// were decided, popped FIFO here, and at most one goroutine drains at a time
// (m.ioDraining). So the ACTIVE and CLEARED writes of the same alarm can never
// overtake each other, and a CLEARED row is always written before its callback
// fires — the guarantees that used to come from holding m.mu across the I/O.
//
// A caller that finds another goroutine already draining returns immediately
// instead of blocking: its actions are already in the queue, and the active
// drainer re-checks the queue under m.mu before clearing the flag, so there is
// no window in which work is left stranded. That is what keeps a stalled
// database off the poll loop, rather than merely moving the stall from m.mu
// onto another mutex.
func (m *Manager) drainIO() {
	m.mu.Lock()
	if m.ioDraining {
		m.mu.Unlock()
		return
	}
	m.ioDraining = true

	for len(m.pendingIO) > 0 {
		act := m.pendingIO[0]
		m.pendingIO = m.pendingIO[1:]
		m.mu.Unlock()

		m.executeIO(act)

		m.mu.Lock()
	}

	m.ioDraining = false
	m.mu.Unlock()
}

// executeIO performs the durable write and the notification for one action.
// It runs with NO lock held; m.mu is taken only for the short reads/writes of
// the shared eventRef and the track.
func (m *Manager) executeIO(act alarmIO) {
	alias := act.alias
	if act.lookupAlias && m.store != nil {
		if resolved, err := m.store.TagAlias(act.tagID); err != nil {
			log.Printf("[ALARM-MANAGER] Could not resolve alias for tag %d: %v", act.tagID, err)
		} else {
			alias = resolved
		}
	}

	if m.store != nil {
		switch act.status {
		case "ACTIVE":
			m.persistActive(act)
		case "CLEARED":
			m.persistCleared(act)
		}
	}

	if act.notify && m.OnAlarmEvent != nil {
		m.mu.Lock()
		eventID := act.ref.id
		m.mu.Unlock()
		m.OnAlarmEvent(eventID, act.tagID, alias, act.def, act.value, act.status)
	}
}

// persistActive writes (or re-writes) the ACTIVE alarm_events row.
func (m *Manager) persistActive(act alarmIO) {
	m.mu.Lock()
	alreadyPersisted := act.ref.id > 0
	m.mu.Unlock()
	if alreadyPersisted {
		// A retry was queued while the first INSERT was still in flight against
		// a slow database and that INSERT has since landed. Writing again here
		// would create the duplicate ACTIVE row we are trying to prevent.
		return
	}

	id, err := m.store.InsertActive(act.tagID, act.def, act.value, act.triggeredAt)
	if err != nil {
		// The alarm is announced but NOT durably recorded. ref.id stays 0, which
		// is precisely what makes tickDelays retry it: the failure is no longer
		// swallowed and the event is not lost. NextInsertRetry was already
		// pushed forward by the caller, so the retry is throttled.
		log.Printf("[ALARM-MANAGER] Failed to persist ACTIVE alarm (tag=%d def=%d) — will retry: %v",
			act.tagID, act.def.ID, err)
		return
	}

	m.mu.Lock()
	act.ref.id = id
	m.mu.Unlock()
}

// persistCleared closes the alarm_events row of an alarm that has cleared.
// The DB write happens BEFORE the caller publishes the event downstream.
func (m *Manager) persistCleared(act alarmIO) {
	m.mu.Lock()
	eventID := act.ref.id
	m.mu.Unlock()

	clearedAt := act.clearedAt
	if clearedAt.IsZero() {
		clearedAt = time.Now()
	}
	if eventID > 0 {
		if err := m.store.MarkCleared(eventID, clearedAt); err != nil {
			log.Printf("[ALARM-MANAGER] Failed to update alarm event %d as CLEARED: %v", eventID, err)
		}
		return
	}

	// The ACTIVE insert never succeeded and the condition cleared before a retry
	// could land. Record the whole occurrence as a single already-closed row so
	// the operator still has a history entry, instead of no trace at all.
	id, err := m.store.InsertCleared(act.tagID, act.def, act.value, act.triggeredAt, clearedAt)
	if err != nil {
		log.Printf("[ALARM-MANAGER] Failed to record unpersisted alarm as CLEARED (tag=%d def=%d): %v",
			act.tagID, act.def.ID, err)
		return
	}

	m.mu.Lock()
	act.ref.id = id
	m.mu.Unlock()
}

// alarmStore is the durable side of the alarm pipeline. It is an interface so
// the retry/durability semantics can be exercised against a store that fails on
// demand; production always uses sqlStore.
type alarmStore interface {
	// InsertActive creates the ACTIVE row for an alarm occurrence, or returns
	// the id of the one that is already open for this tag+definition.
	InsertActive(tagID int, def models.AlarmDefinition, val float64, triggerTime time.Time) (int, error)
	// InsertCleared records an already-closed occurrence in a single row.
	InsertCleared(tagID int, def models.AlarmDefinition, val float64, triggerTime, clearTime time.Time) (int, error)
	// MarkCleared closes an existing ACTIVE row at clearTime.
	MarkCleared(eventID int, clearTime time.Time) error
	// TagAlias resolves the human-readable name of a tag.
	TagAlias(tagID int) (string, error)
}

type sqlStore struct{ db *sql.DB }

// InsertActive creates a new ACTIVE alarm event record in the database.
//
// The INSERT is conditional (WHERE NOT EXISTS) rather than a plain INSERT whose
// error string is inspected afterwards: the partial unique index this code used
// to rely on (alarm_events_active_unique) existed in no migration, so nothing at
// all prevented duplicate open rows for the same tag+definition. The index is
// now created by runAutoMigrations, but only as a backstop — on TimescaleDB
// alarm_events is a hypertable and a unique index there must contain the
// partitioning column, so the index cannot always be installed. The conditional
// INSERT enforces the invariant regardless of which of the two the deployment
// got.
//
// If a row is already open, its id is returned with no error: that is exactly
// what the caller needs in order to CLEAR it later.
func (s *sqlStore) InsertActive(tagID int, def models.AlarmDefinition, val float64, triggerTime time.Time) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), alarmDBTimeout)
	defer cancel()

	// One open row per (tag, definition), across ALL processes: several
	// drivers (mqtt/redis/modbus/opcua) plus batch replays can probe the
	// same alarm at once, and WHERE NOT EXISTS is not atomic across
	// connections — both inserts passed the check and stacked a duplicate
	// open row (the "25 rows for 16 alarms" the operator saw). The table is
	// a TimescaleDB hypertable, so no unique index can cover this; instead
	// the insert takes a transaction-scoped advisory lock on the (tag, def)
	// key, serializing every opener of this alarm on every connection.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("failed to begin alarm insert tx: %w", err)
	}
	// Rollback is a no-op after a successful commit.
	defer tx.Rollback() //nolint:errcheck

	// pg_advisory_xact_lock takes one bigint or two ints: the (tag,
	// definition) pair is folded into the second key. The three-argument
	// call this used to make does not exist, so every INSERT failed, the
	// alarm reached core-api without an event_id and was inserted there,
	// and its clear then wrote a second, closed row while the first stayed
	// open for ever.
	if _, lockErr := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('alarm-open'), hashtext($1::text || '/' || $2::text))`,
		tagID, def.ID); lockErr != nil {
		return 0, fmt.Errorf("failed to lock alarm open slot: %w", lockErr)
	}

	var eventID int
	err = tx.QueryRowContext(ctx, `
		INSERT INTO alarm_events (tag_id, definition_id, status, alarm_type, severity, message, value_at_trigger, trigger_time)
		SELECT $1, $2, 'ACTIVE', $3, $4, $5, $6, $7
		WHERE NOT EXISTS (
			SELECT 1 FROM alarm_events
			WHERE tag_id = $1 AND definition_id = $2 AND status IN ('ACTIVE','ACKNOWLEDGED') AND clear_time IS NULL
		)
		RETURNING id
	`, tagID, def.ID, def.AlarmType, def.Severity, def.Message, val, triggerTime).Scan(&eventID)

	switch {
	case err == nil:
		if commitErr := tx.Commit(); commitErr != nil {
			return 0, fmt.Errorf("failed to commit alarm event: %w", commitErr)
		}
		return eventID, nil

	case errors.Is(err, sql.ErrNoRows):
		// Nothing inserted: an open row for this tag+definition is already
		// there — ACTIVE or ACKNOWLEDGED (an acknowledged alarm is still
		// open). Adopt the latest instead of stacking a duplicate.
		err = tx.QueryRowContext(ctx, `
			SELECT id FROM alarm_events
			WHERE tag_id = $1 AND definition_id = $2 AND status IN ('ACTIVE','ACKNOWLEDGED') AND clear_time IS NULL
			ORDER BY trigger_time DESC LIMIT 1
		`, tagID, def.ID).Scan(&eventID)
		if err != nil {
			return 0, fmt.Errorf("open alarm event not found for tag %d def %d: %w", tagID, def.ID, err)
		}
		if commitErr := tx.Commit(); commitErr != nil {
			return 0, fmt.Errorf("failed to commit alarm adopt: %w", commitErr)
		}
		return eventID, nil

	default:
		return 0, fmt.Errorf("failed to insert alarm event: %w", err)
	}
}

// InsertCleared writes a single already-closed alarm_events row.
func (s *sqlStore) InsertCleared(tagID int, def models.AlarmDefinition, val float64, triggerTime, clearTime time.Time) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), alarmDBTimeout)
	defer cancel()

	var eventID int
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO alarm_events (tag_id, definition_id, status, alarm_type, severity, message, value_at_trigger, trigger_time, clear_time)
		SELECT $1, $2, 'CLEARED', $3, $4, $5, $6, $7, $8
		WHERE NOT EXISTS (
			SELECT 1 FROM alarm_events
			WHERE tag_id = $1 AND definition_id = $2 AND trigger_time = $7 AND clear_time IS NOT NULL
		)
		RETURNING id
	`, tagID, def.ID, def.AlarmType, def.Severity, def.Message, val, triggerTime, clearTime).Scan(&eventID)
	if errors.Is(err, sql.ErrNoRows) {
		// This exact occurrence was already recorded (a batch replay of the
		// same history re-fires the same trigger_time). Return the existing
		// row instead of stacking a duplicate CLEARED row.
		err = s.db.QueryRowContext(ctx, `
			SELECT id FROM alarm_events
			WHERE tag_id = $1 AND definition_id = $2 AND trigger_time = $3 AND clear_time IS NOT NULL
			ORDER BY id DESC LIMIT 1
		`, tagID, def.ID, triggerTime).Scan(&eventID)
	}
	if err != nil {
		return 0, fmt.Errorf("failed to insert cleared alarm event: %w", err)
	}
	return eventID, nil
}

// MarkCleared updates an existing alarm event with CLEARED status
func (s *sqlStore) MarkCleared(eventID int, clearTime time.Time) error {
	ctx, cancel := context.WithTimeout(context.Background(), alarmDBTimeout)
	defer cancel()

	_, err := s.db.ExecContext(ctx, `
		UPDATE alarm_events
		SET status = 'CLEARED', clear_time = $1
		WHERE id = $2
	`, clearTime, eventID)

	if err != nil {
		return fmt.Errorf("failed to update alarm event: %w", err)
	}

	return nil
}

// TagAlias resolves the display name of a tag.
func (s *sqlStore) TagAlias(tagID int) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), alarmDBTimeout)
	defer cancel()

	var alias string
	if err := s.db.QueryRowContext(ctx, `SELECT alias FROM tags WHERE id = $1`, tagID).Scan(&alias); err != nil {
		return "", err
	}
	return alias, nil
}

// Helpers

func isConditionViolated(def models.AlarmDefinition, val float64) bool {
	switch def.AlarmType {
	case "bool_true":
		return val != 0
	case "bool_false":
		return val == 0
	case "high", "high_high":
		return def.Threshold != nil && val > *def.Threshold
	case "low", "low_low":
		return def.Threshold != nil && val < *def.Threshold
	}
	return false
}

func isCleared(def models.AlarmDefinition, val float64) bool {
	switch def.AlarmType {
	case "bool_true":
		return val == 0
	case "bool_false":
		return val != 0
	case "high", "high_high":
		// Clear only when it drops below threshold minus deadband
		return def.Threshold != nil && val <= (*def.Threshold-def.Deadband)
	case "low", "low_low":
		// Clear only when it rises above threshold plus deadband
		return def.Threshold != nil && val >= (*def.Threshold+def.Deadband)
	}
	return true
}

// toFloat answers false for what the rules cannot compare: a text, and the
// NaN or infinity of a transmitter in fault, which is no reading at all.
func toFloat(val interface{}) (float64, bool) {
	switch v := val.(type) {
	case float64:
		return v, !math.IsNaN(v) && !math.IsInf(v, 0)
	case float32:
		return toFloat(float64(v))
	case int:
		return float64(v), true
	case int16:
		return float64(v), true
	case int32:
		return float64(v), true
	case int64:
		return float64(v), true
	case uint16:
		return float64(v), true
	case uint32:
		return float64(v), true
	case uint64:
		return float64(v), true
	case bool:
		if v {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}
