package alarms

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/logging"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// storedReadingsTimeout bounds the read of the history in a sweep.
const storedReadingsTimeout = 30 * time.Second

// reading is a good value of a tag in engineering units, taken at `at`.
type reading struct {
	alias string
	value float64
	at    time.Time
}

// remember keeps the reading a tag's alarms were judged on last. It is kept
// for tags without rules too, so that a new rule has something to judge.
// MUST be called with m.mu held.
func (m *Manager) remember(tagID int, r reading) {
	if m.readings == nil {
		m.readings = make(map[int]reading)
	}
	m.readings[tagID] = r
}

// ReevaluateEvery runs Reevaluate on a timer until ctx ends.
func (m *Manager) ReevaluateEvery(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.Reevaluate(ctx)
		}
	}
}

// Reevaluate judges the value rules again on the last reading of every tag:
// a rule saved after that reading takes effect without waiting for the next
// one, which on some devices is hours away. It is no sign of life: frozen and
// comm_loss go on counting the real silence.
//
// The reading is the last one RECEIVED. The history does not have every
// reading (a tag can be stored once a minute, or only when it moves by more
// than a deadband), so its last row can contradict an alarm that is true: it
// is used only for the tags not heard since this process started.
func (m *Manager) Reevaluate(ctx context.Context) {
	var silent []int64
	judged := 0

	m.mu.Lock()
	for tagID, defs := range m.definitions {
		if !hasValueAlarm(defs) {
			continue
		}
		r, heard := m.readings[tagID]
		if !heard {
			silent = append(silent, int64(tagID))
			continue
		}
		m.judge(tagID, r.alias, defs, r.value, r.at)
		judged++
	}
	m.mu.Unlock()
	m.drainIO()

	if len(silent) > 0 && m.db != nil {
		stored, err := storedReadings(ctx, m.db, silent)
		if err != nil {
			log.Printf("[ALARM-MANAGER] The stored values of gateway %d were not judged again: %v", m.gatewayID, err)
		}
		for i := range stored {
			m.judgeStored(&stored[i])
		}
		judged += len(stored)
	}
	logging.Debugf("[ALARM-MANAGER] %d tags of gateway %d judged again", judged, m.gatewayID)
}

// storedReading is the last value the history has of a tag.
type storedReading struct {
	reading
	tagID int
	// clearedLater holds the rules whose alarm ended after this reading: a
	// later one, not stored, was in spec.
	clearedLater map[int]bool
}

func storedReadings(ctx context.Context, db *sql.DB, tagIDs []int64) ([]storedReading, error) {
	ctx, cancel := context.WithTimeout(ctx, storedReadingsTimeout)
	defer cancel()
	// clear_time has microseconds, the time of a row milliseconds.
	rows, err := db.QueryContext(ctx, `
		SELECT t.id, t.alias, h.value, h.time, ARRAY(
			SELECT DISTINCT e.definition_id FROM alarm_events e
			WHERE e.tag_id = t.id AND e.definition_id IS NOT NULL
			  AND date_trunc('milliseconds', e.clear_time) > h.time)
		FROM tags t
		JOIN LATERAL (
			SELECT value, time FROM tag_history
			WHERE tag_id = t.id AND value IS NOT NULL
			ORDER BY time DESC LIMIT 1
		) h ON true
		WHERE t.id = ANY($1)`, pq.Array(tagIDs))
	if err != nil {
		return nil, fmt.Errorf("last stored values: %w", err)
	}
	defer func() { _ = rows.Close() }()

	// All of them before any is judged: that can write alarm events, and a
	// driver has two connections (db.ForDriver).
	var out []storedReading
	for rows.Next() {
		var s storedReading
		var cleared pq.Int64Array
		if err := rows.Scan(&s.tagID, &s.alias, &s.value, &s.at, &cleared); err != nil {
			return nil, fmt.Errorf("last stored values: %w", err)
		}
		s.clearedLater = make(map[int]bool, len(cleared))
		for _, id := range cleared {
			s.clearedLater[int(id)] = true
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("last stored values: %w", err)
	}
	return out, nil
}

// judgeStored judges a stored value, except by the rules that already know
// better: one with an alarm that began after it, or that ended after it.
func (m *Manager) judgeStored(s *storedReading) {
	m.mu.Lock()
	if _, heard := m.readings[s.tagID]; !heard {
		defs := m.definitions[s.tagID]
		for i := range defs {
			def := &defs[i]
			if isHealthAlarm(def.AlarmType) || s.clearedLater[def.ID] {
				continue
			}
			if t := m.activeTracks[s.tagID][def.ID]; t != nil && t.ActiveSince.After(s.at) {
				continue
			}
			m.judgeRule(s.tagID, s.alias, def, s.value, s.at)
		}
	}
	m.mu.Unlock()
	m.drainIO()
}

// hasValueAlarm reports whether any of a tag's rules is judged on its value.
func hasValueAlarm(defs []models.AlarmDefinition) bool {
	for i := range defs {
		if !isHealthAlarm(defs[i].AlarmType) {
			return true
		}
	}
	return false
}
