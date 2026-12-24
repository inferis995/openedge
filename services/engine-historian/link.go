package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/gatewayhealth"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

// The link of a gateway, and what its loss does to the history of its tags:
// their values end where it was lost, because nobody read them after, and are
// taken up again where it came back (baselines.end and resume).

// links is the state of each gateway's link, as last heard of.
type links struct {
	mu sync.Mutex
	m  map[int]string
}

func (l *links) get(gatewayID int) (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	s, ok := l.m[gatewayID]
	return s, ok
}

func (l *links) set(gatewayID int, status string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		l.m = map[int]string{}
	}
	l.m[gatewayID] = status
}

// resumeAfter is what a gateway has, after it is back, to send its tags'
// values before those of before are taken up again.
const resumeAfter = 15 * time.Second

func isDown(status string) bool {
	// A driver in error is not reading either: its last values are as stale
	// as an offline one's.
	return status == gatewayhealth.StatusOffline || status == gatewayhealth.StatusError
}

func (s *HistorianService) handleHealthMessage(d mqtt.Delivery) {
	if _, _, ok := topics.ParseHealth(d.Topic); !ok {
		log.Printf("Invalid health topic format: %s", d.Topic)
		d.Ack()
		return
	}
	// A bare word from a driver or a JSON object from driver-manager. The whole
	// JSON object used to be stored as the status and overflowed the column,
	// so driver failures never reached the event log. An empty payload clears
	// a deleted gateway's retained status and is not an event.
	if _, ok := gatewayhealth.ParsePayload(d.Payload); !ok {
		if len(d.Payload) > 0 {
			log.Printf("[HISTORIAN] Ignoring health payload on %s: %.120s", d.Topic, d.Payload)
		}
		d.Ack()
		return
	}
	m, t := received(d), newTicket(d)
	if !s.later(func() {
		rows, err := s.gatewayEvent(m)
		if err != nil {
			s.park(m, t)
		}
		s.addAll(rows)
		t.release()
	}) {
		t.release()
	}
}

func (s *HistorianService) addAll(rows []historyRow) {
	for i := range rows {
		s.history.add(&rows[i])
	}
}

// gatewayEvent records a change of a gateway's link: the event, and for one
// that stopped reading the rows that end its tags' values. An error means the
// database could not be used and it is to be tried again.
//
// Drivers repeat their state (every minute, and the broker at every
// connection of ours): only a change is an event.
func (s *HistorianService) gatewayEvent(m message) ([]historyRow, error) {
	// Both topic shapes: sys/health/{gateway} and sys/health/{org}/{gateway}.
	// This read parts[2] as the gateway, which in the newer shape is the
	// organization — every event was filed against the wrong gateway, and
	// "offline" marked the wrong gateway's tags BAD.
	orgID, gatewayID, ok := topics.ParseHealth(m.Topic)
	if !ok {
		return nil, nil
	}
	status, ok := gatewayhealth.ParsePayload(m.Payload)
	if !ok {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var gatewayName string
	var gatewayOrg int
	var recorded sql.NullString
	err := s.db.QueryRowContext(ctx,
		`SELECT g.name, COALESCE(s.org_id, 0),
		        (SELECT e.status FROM system_events e WHERE e.gateway_id = g.id ORDER BY e.time DESC LIMIT 1)
		 FROM gateways g
		 LEFT JOIN areas a ON a.id = g.area_id
		 LEFT JOIN sites s ON s.id = a.site_id
		 WHERE g.id = $1`, gatewayID).Scan(&gatewayName, &gatewayOrg, &recorded)
	if errors.Is(err, sql.ErrNoRows) {
		log.Printf("[HISTORIAN] Ignoring health for gateway %d: it does not exist", gatewayID)
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// The organization in the topic must be the gateway's own; otherwise one
	// tenant could write events, and mark tags BAD, for another's gateway.
	if orgID > 0 && gatewayOrg != orgID {
		log.Printf("[HISTORIAN] Ignoring health for gateway %d on %s: it belongs to org %d",
			gatewayID, m.Topic, gatewayOrg)
		return nil, nil
	}

	was, seen := s.links.get(gatewayID)
	if !seen {
		was = recorded.String
	}
	if seen && was == status {
		return nil, nil
	}
	var tags []gatewayTag
	if isDown(status) {
		if tags, err = s.gatewayTags(ctx, gatewayID); err != nil {
			return nil, err
		}
	}
	if was != status {
		log.Printf("[HISTORIAN] gateway %d (%s): %s", gatewayID, gatewayName, status)
		text := map[string]string{gatewayhealth.StatusOnline: "Gateway connected", gatewayhealth.StatusError: "Gateway error"}[status]
		if text == "" {
			text = "Gateway disconnected"
		}
		// At the time it was heard of, with the name: it outlives the gateway.
		if _, err = s.db.ExecContext(ctx, `INSERT INTO system_events (time, gateway_id, status, message) VALUES ($1, $2, $3, $4)`,
			time.UnixMilli(m.At), gatewayID, status, fmt.Sprintf("%s (%s)", text, gatewayName)); err != nil && !refused(err) {
			return nil, err
		} else if err != nil {
			log.Printf("[HISTORIAN] ERROR inserting system event to PostgreSQL: %v", err)
		}
	}
	s.links.set(gatewayID, status)

	// The first time it is heard of since the start, also what is not a
	// change is gone through: the process before may have stopped half way.
	if !isDown(status) {
		s.resumeLater(gatewayID, time.UnixMilli(m.At))
		return nil, nil
	}
	var rows []historyRow
	for _, t := range tags {
		rows = append(rows, s.endValue(t, time.UnixMilli(m.At))...)
	}
	return rows, nil
}

// endValue gives a tag's live value a bad quality and ends its value in the
// history, if it has one. The calculated tags that read it are told either
// way: nothing arrives that would say so.
func (s *HistorianService) endValue(t gatewayTag, at time.Time) []historyRow {
	s.markLive(t.id, func(v *liveValue) bool {
		// A value read since (the event waited for the database, and the
		// gateway is back) is left alone.
		if v.quality >= bad || v.ts > at.UnixMilli() {
			return false
		}
		v.quality, v.reason, v.lost = bad, reasonLost, true
		return true
	})
	ended := at
	var rows []historyRow
	if t.historized {
		rows = s.base.end(t.id, s.cacheOrRedis(), at, sourceOffline)
	}
	if n := len(rows); n > 0 {
		ended = rows[n-1].at // after the last value, whatever the device's clock
	}
	s.calc.observe(t.id, nil, ended.UnixMilli(), bad)
	return rows
}

// resumeLater takes up again the values of a gateway that is back, when it
// has had the time to send them itself.
func (s *HistorianService) resumeLater(gatewayID int, at time.Time) {
	time.AfterFunc(resumeAfter, func() {
		select {
		case <-s.shutdown:
			return // the next process hears of the gateway again
		default:
		}
		s.later(func() {
			if err := s.resumeValues(gatewayID, at); err != nil {
				s.resumeLater(gatewayID, at)
			}
		})
	})
}

func (s *HistorianService) resumeValues(gatewayID int, at time.Time) error {
	if status, _ := s.links.get(gatewayID); isDown(status) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tags, err := s.gatewayTags(ctx, gatewayID)
	if err != nil {
		return err
	}
	for _, t := range tags {
		s.markLive(t.id, func(v *liveValue) bool {
			if !v.lost {
				return false
			}
			v.quality, v.reason, v.lost = uncertain, reasonStale, false
			s.calc.observe(t.id, v.value, at.UnixMilli(), uncertain)
			return true
		})
		if t.historized {
			s.addAll(s.base.resume(t.id, s.cacheOrRedis(), at))
		}
	}
	return nil
}

type gatewayTag struct {
	id         int
	historized bool
}

// gatewayTags is every tag of a gateway.
func (s *HistorianService) gatewayTags(ctx context.Context, gatewayID int) ([]gatewayTag, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, COALESCE(historize, false) FROM tags WHERE gateway_id = $1`, gatewayID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []gatewayTag
	for rows.Next() {
		var t gatewayTag
		if err := rows.Scan(&t.id, &t.historized); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ── The live value ───────────────────────────────────────────────────────────

// Why a live value has the quality it has, when it is this service that gave
// it: the payload's "qr", as the drivers fill it.
const (
	reasonLost  = "comm_failure"
	reasonStale = "stale"
)

// liveValue is the part of a tag's live value this service may change.
type liveValue struct {
	value   interface{}
	ts      int64
	quality int
	reason  string
	// lost says it was given a bad quality here, for its gateway's link: a
	// device its driver cannot reach has the same reason, and is not back when
	// the gateway is.
	lost bool
}

// markLive changes the quality of a tag's live value, and leaves the rest of
// it as its writer stored it. The time stays the reading's: stamping now
// would make a reading delivered late look older than the mark, and the value
// would not get its quality back. change says whether there is something to
// write.
func (s *HistorianService) markLive(tagID int, change func(*liveValue) bool) {
	if s.redisClient == nil || s.redisAway() {
		return
	}
	key := liveKey(tagID)
	raw, err := s.redisClient.Get(key)
	if s.noteRedis(err) || err != nil || raw == "" {
		return
	}
	var all map[string]json.RawMessage
	var now struct {
		V    interface{} `json:"v"`
		Ts   int64       `json:"ts"`
		Q    int         `json:"q"`
		Qr   string      `json:"qr"`
		Lost bool        `json:"lost"`
	}
	if json.Unmarshal([]byte(raw), &all) != nil || json.Unmarshal([]byte(raw), &now) != nil {
		return
	}
	v := liveValue{value: now.V, ts: now.Ts, quality: now.Q, reason: now.Qr, lost: now.Lost}
	if !change(&v) {
		return
	}
	all["q"], _ = json.Marshal(v.quality)
	all["qr"], _ = json.Marshal(v.reason)
	delete(all, "lost")
	if v.lost {
		all["lost"] = json.RawMessage("true")
	}
	marked, err := json.Marshal(all)
	if err != nil {
		return
	}
	s.noteRedis(s.redisClient.Set(key, string(marked), realtimeCacheTTL*time.Second))
}

// liveKey has a tag's live value in Redis.
func liveKey(tagID int) string { return fmt.Sprintf("realtime:%d", tagID) }
