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

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/gatewayhealth"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

// The link of a gateway, and what its loss does to the history of its tags:
// their values end where it was lost, because nobody read them after, and are
// taken up again where it came back (baselines.end and resume).
//
// That is decided in memory, the moment the message arrives, whether there is
// a database or not: the tags of an organization are in internal/uns, and a gap
// dated when PostgreSQL came back would be in the middle of good readings. Only
// the event for the log (system_events) waits for the database, on disk like a
// value does.

// linkKey is a gateway as its topic names it: with the organization, or one
// could speak of the gateways of another.
type linkKey struct{ org, gateway int }

// link is the state of a gateway's link: since when, and when last heard of
// (epoch ms, this service's clock).
type link struct {
	status    string
	since, at int64
}

// links is each gateway's, as last heard of.
type links struct {
	mu sync.Mutex
	m  map[linkKey]link
	// slept are the messages of a standby server, by topic.
	slept map[string]message
	// waiting is the last state of each gateway whose tags are not known, for
	// lack of a database.
	waiting map[linkKey]string
}

func (l *links) get(k linkKey) (link, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	s, ok := l.m[k]
	return s, ok
}

// set records what a gateway says. The same again only says it is still so, and
// what it said before the last time does not count.
func (l *links) set(k linkKey, status string, at int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		l.m = map[linkKey]link{}
	}
	delete(l.waiting, k)
	was, ok := l.m[k]
	if ok && at < was.at {
		return
	}
	if ok && was.status == status {
		was.at = at
		l.m[k] = was
		return
	}
	l.m[k] = link{status: status, since: at, at: at}
}

// down is the gateways that are not reading.
func (l *links) down() map[linkKey]link {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := map[linkKey]link{}
	for k, s := range l.m {
		if isDown(s.status) {
			out[k] = s
		}
	}
	return out
}

// wait answers whether a message that could not be followed is to be kept
// until it can. One that says the same again is not: every gateway does so
// every few seconds, and all of it would have to be asked about before the
// values behind it are written.
func (l *links) wait(m message) bool {
	org, gateway, _ := topics.ParseHealth(m.Topic)
	status, _ := gatewayhealth.ParsePayload(m.Payload)
	k := linkKey{org, gateway}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.waiting[k] == status {
		return false
	}
	if l.waiting == nil {
		l.waiting = map[linkKey]string{}
	}
	l.waiting[k] = status
	return true
}

func (l *links) sleep(m message) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.slept == nil {
		l.slept = map[string]message{}
	}
	l.slept[m.Topic] = m
}

// wake forgets what this server knew, and returns what it was told while
// another was the active one.
func (l *links) wake() []message {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]message, 0, len(l.slept))
	for _, m := range l.slept {
		out = append(out, m)
	}
	l.m, l.slept, l.waiting = nil, nil, nil
	return out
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
		s.gatewayMessage(m, t)
		t.release()
	}) {
		t.release()
	}
}

// gatewayMessage does what a gateway's message asks for: the ends of its tags'
// values now, the event when there is a database.
func (s *HistorianService) gatewayMessage(m message, t *ticket) {
	if s.standby.Load() {
		// The other server stores the plant's values. If this one takes over,
		// what its own drivers said last matters again.
		s.links.sleep(m)
		return
	}
	rows, changed, err := s.linkChanged(m)
	if err != nil {
		if s.links.wait(m) {
			s.park(m, t)
		}
		return
	}
	s.addHeld(rows, t)
	if changed {
		m.Done = true
		s.park(m, t)
	}
}

// gatewayEvent does the same for a message that waited (rowsOf). Nothing is
// decided before everything that can fail has worked: it is tried again whole.
func (s *HistorianService) gatewayEvent(m message) ([]historyRow, error) {
	if err := s.recordEvent(m); err != nil || m.Done {
		return nil, err
	}
	rows, _, err := s.linkChanged(m)
	return rows, err
}

// linkChanged follows a gateway's link, and returns the rows that end its
// tags' values when it was lost. changed is false for what is known already:
// drivers repeat their state (every few seconds, and the broker at every
// connection of ours). An error means the gateway's tags are not known, for
// lack of a database, and nothing was done.
func (s *HistorianService) linkChanged(m message) (rows []historyRow, changed bool, err error) {
	org, gateway, ok := topics.ParseHealth(m.Topic)
	status, valid := gatewayhealth.ParsePayload(m.Payload)
	if !ok || !valid {
		return nil, false, nil
	}
	k := linkKey{org, gateway}
	was, seen := s.links.get(k)
	if seen && was.status == status && m.At >= was.since { // also one that waited
		s.links.set(k, status, m.At)
		return nil, false, nil
	}
	// It waited for the database, and the link has changed since: its gap is
	// history, and the state is the later one.
	late := seen && m.At < was.at

	// The first time it is heard of since the start, also what is not a
	// change is gone through: the process before may have stopped half way.
	switch {
	case isDown(status):
		tags, unknown := s.gatewayTags(k)
		if unknown != nil {
			return nil, false, unknown
		}
		s.recall(tags)
		for i := range tags {
			rows = append(rows, s.endValue(&tags[i], time.UnixMilli(m.At))...)
		}
	case !late:
		s.resumeLater(k, m.At)
	case !isDown(was.status):
		if rows, err = s.resumeValues(k, time.UnixMilli(m.At)); err != nil {
			return nil, false, err
		}
	}
	s.links.set(k, status, m.At)
	return rows, true, nil
}

// recordEvent writes a change of a gateway's link to the event log. An error
// means the database could not be used and it is to be tried again.
func (s *HistorianService) recordEvent(m message) error {
	// Both topic shapes: sys/health/{gateway} and sys/health/{org}/{gateway}.
	// This read parts[2] as the gateway, which in the newer shape is the
	// organization — every event was filed against the wrong gateway, and
	// "offline" marked the wrong gateway's tags BAD.
	orgID, gatewayID, ok := topics.ParseHealth(m.Topic)
	status, valid := gatewayhealth.ParsePayload(m.Payload)
	if !ok || !valid {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	at := time.UnixMilli(m.At)
	var gatewayName string
	var gatewayOrg int
	var recorded sql.NullString
	err := s.db.QueryRowContext(ctx,
		`SELECT g.name, COALESCE(s.org_id, 0),
		        (SELECT e.status FROM system_events e WHERE e.gateway_id = g.id AND e.time <= $2 ORDER BY e.time DESC LIMIT 1)
		 FROM gateways g
		 LEFT JOIN areas a ON a.id = g.area_id
		 LEFT JOIN sites s ON s.id = a.site_id
		 WHERE g.id = $1`, gatewayID, at).Scan(&gatewayName, &gatewayOrg, &recorded)
	if errors.Is(err, sql.ErrNoRows) {
		log.Printf("[HISTORIAN] Ignoring health for gateway %d: it does not exist", gatewayID)
		return nil
	}
	if err != nil {
		return err
	}
	// The organization in the topic must be the gateway's own; otherwise one
	// tenant could write events for another's gateway.
	if orgID > 0 && gatewayOrg != orgID {
		log.Printf("[HISTORIAN] Ignoring health for gateway %d on %s: it belongs to org %d",
			gatewayID, m.Topic, gatewayOrg)
		return nil
	}
	if recorded.String == status {
		return nil
	}
	log.Printf("[HISTORIAN] gateway %d (%s): %s", gatewayID, gatewayName, status)
	text := map[string]string{gatewayhealth.StatusOnline: "Gateway connected", gatewayhealth.StatusError: "Gateway error"}[status]
	if text == "" {
		text = "Gateway disconnected"
	}
	// At the time it was heard of, with the name: it outlives the gateway.
	_, err = s.db.ExecContext(ctx, `INSERT INTO system_events (time, gateway_id, status, message) VALUES ($1, $2, $3, $4)`,
		at, gatewayID, status, fmt.Sprintf("%s (%s)", text, gatewayName))
	if refused(err) {
		log.Printf("[HISTORIAN] ERROR inserting system event to PostgreSQL: %v", err)
		return nil
	}
	return err
}

// endValue gives a tag's live value a bad quality and ends its value in the
// history, if it has one. The calculated tags that read it are told either
// way: nothing arrives that would say so.
func (s *HistorianService) endValue(t *TagInfo, at time.Time) []historyRow {
	// Read since, by when it arrived and not by its own time, which a device's
	// clock may put ahead: the event had to wait, and the gateway is back.
	last := s.base.lastHeard(t.ID)
	if last.at <= at.UnixMilli() {
		s.endLive(t.ID)
		s.calc.observe(t.ID, nil, max(at.UnixMilli(), last.taken+1), bad)
	}
	if !t.Historize {
		return nil
	}
	longest, _ := s.storing()
	return s.base.end(t, s.cacheOrRedis(), at, sourceOffline, longest)
}

func (s *HistorianService) endLive(tagID int) {
	s.markLive(tagID, func(v *liveValue) bool {
		if v.quality >= bad {
			return false
		}
		v.quality, v.reason, v.lost = bad, reasonLost, true
		return true
	})
}

// resumeLater takes up again the values of a gateway that is back, when it
// has had the time to send them itself.
func (s *HistorianService) resumeLater(k linkKey, at int64) {
	time.AfterFunc(resumeAfter, func() {
		select {
		case <-s.shutdown:
			return // the next process hears of the gateway again
		default:
		}
		s.later(func() {
			if l, ok := s.links.get(k); ok && (l.since != at || isDown(l.status)) {
				return // lost again: its next return takes care of them
			}
			rows, err := s.resumeValues(k, time.UnixMilli(at))
			if err != nil {
				s.resumeLater(k, at)
				return
			}
			s.addAll(rows)
		})
	})
}

func (s *HistorianService) resumeValues(k linkKey, at time.Time) ([]historyRow, error) {
	tags, err := s.gatewayTags(k)
	if err != nil {
		return nil, err
	}
	s.recall(tags)
	var rows []historyRow
	for i := range tags {
		t := &tags[i]
		var back *liveValue
		s.markLive(t.ID, func(v *liveValue) bool {
			back = v
			if !v.lost {
				return false
			}
			v.quality, v.reason, v.lost = uncertain, reasonStale, false
			return true
		})
		// The calculated tags were told it was lost. What the gateway kept and
		// sent since is from before that: they have not taken it for news.
		if back != nil && back.quality < bad && back.ts < at.UnixMilli() {
			s.calc.observe(t.ID, back.value, max(at.UnixMilli(), s.base.lastHeard(t.ID).taken), back.quality)
		}
		if t.Historize {
			rows = append(rows, s.base.resume(t, s.cacheOrRedis(), at)...)
		}
	}
	return rows, nil
}

// gatewayTags is every tag of a gateway: none if it is not of the
// organization it was named with.
func (s *HistorianService) gatewayTags(k linkKey) ([]TagInfo, error) {
	if k.org == 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := s.db.QueryRowContext(ctx, `SELECT s.org_id FROM gateways g JOIN areas a ON a.id = g.area_id
			JOIN sites s ON s.id = a.site_id WHERE g.id = $1`, k.gateway).Scan(&k.org)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
	}
	placed, err := s.uns.Gateway(k.org, k.gateway)
	if err != nil {
		return nil, err
	}
	out := make([]TagInfo, len(placed))
	for i := range placed {
		out[i] = *tagInfoOf(&placed[i])
		s.sourced(&out[i], "")
	}
	return out, nil
}

// recall reads from the history itself the last rows of the tags whose state
// is not known, or not for sure (Redis did not have it, or the last process
// was killed), before it is decided on: the value of a gateway that is lost
// would otherwise stand as it was for as long as it is away.
func (s *HistorianService) recall(tags []TagInfo) {
	cache := s.cacheOrRedis()
	s.base.load(tags, cache)
	ids := s.base.doubtful(tags, cache)
	if len(ids) == 0 || !s.history.health.databaseUp() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := s.db.QueryContext(ctx, `
		SELECT t.id, h.time, h.value, h.text_value, h.quality, COALESCE(h.source, '')
		FROM unnest($1::int[]) AS t(id) CROSS JOIN LATERAL (
			SELECT time, value, text_value, quality, source FROM tag_history
			WHERE tag_id = t.id ORDER BY time DESC LIMIT 3) h
		ORDER BY t.id, h.time DESC`, pq.Array(ids))
	if err != nil {
		s.eventLog.printf("[HISTORIAN] reading the last rows of %d tags: %v", len(ids), err)
		return
	}
	defer func() { _ = res.Close() }()
	rows := map[int][]reading{}
	for res.Next() {
		var id int
		var at time.Time
		var v sql.NullFloat64
		var text sql.NullString
		var r reading
		if err = res.Scan(&id, &at, &v, &text, &r.quality, &r.source); err != nil {
			return
		}
		r.at = at.UnixMilli()
		switch {
		case text.Valid:
			r.value = text.String
		case v.Valid:
			r.value = v.Float64
		}
		rows[id] = append(rows[id], r)
	}
	if res.Err() != nil {
		return
	}
	for _, id := range ids {
		s.base.adopt(int(id), rows[int(id)])
	}
}

// ── What is lost stays marked ────────────────────────────────────────────────

const lostEvery = time.Minute

// keepLost goes over the tags of the gateways and devices that are away, now
// and then and when Redis answers again. Their live values can turn good while
// nothing changed: core-api starts again and is given the broker's copies, or
// Redis comes back empty, or was not there when they were lost.
func (s *HistorianService) keepLost() {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	last, down := time.Now(), s.redisDownAt.Load()
	for {
		select {
		case <-s.shutdown:
			return
		case <-t.C:
		}
		d := s.redisDownAt.Load()
		if s.standby.Load() || s.redisAway() || d == down && time.Since(last) < lostEvery {
			continue
		}
		last, down = time.Now(), d
		s.later(s.markLost)
	}
}

func (s *HistorianService) markLost() {
	for k, l := range s.links.down() {
		if tags, err := s.gatewayTags(k); err == nil {
			s.endAgain(tags, l.since)
		}
	}
	for _, d := range s.devices.gone() {
		s.endAgain(d.tags, d.at)
	}
}

// endAgain ends the values that are still good of tags lost at an instant.
func (s *HistorianService) endAgain(tags []TagInfo, at int64) {
	s.recall(tags)
	live := s.goodLive(tags)
	longest, _ := s.storing()
	for i := range tags {
		t := &tags[i]
		if s.base.lastHeard(t.ID).at > at {
			continue
		}
		if live[t.ID] {
			s.endLive(t.ID)
		}
		if t.Historize {
			s.addAll(s.base.end(t, s.cacheOrRedis(), time.UnixMilli(at), sourceOffline, longest))
		}
	}
}

// goodLive says which tags have a live value that is not bad.
func (s *HistorianService) goodLive(tags []TagInfo) map[int]bool {
	if s.redisClient == nil || s.redisAway() || len(tags) == 0 {
		return nil
	}
	keys := make([]string, len(tags))
	for i := range tags {
		keys[i] = liveKey(tags[i].ID)
	}
	values, err := s.redisClient.GetMany(keys)
	if s.noteRedis(err) {
		return nil
	}
	out := map[int]bool{}
	for i := range tags {
		var v RealtimeValue
		if raw := values[keys[i]]; raw != "" && json.Unmarshal([]byte(raw), &v) == nil && v.Q < bad {
			out[tags[i].ID] = true
		}
	}
	return out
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
// write. A value that arrives at that moment is left alone: change is asked
// again, about that one.
func (s *HistorianService) markLive(tagID int, change func(*liveValue) bool) {
	if s.redisClient == nil || s.redisAway() {
		return
	}
	key := liveKey(tagID)
	for range 3 {
		raw, err := s.redisClient.Get(key)
		if s.noteRedis(err) || err != nil || raw == "" {
			return
		}
		marked, ok := markedLive(raw, change)
		if !ok {
			return
		}
		done, err := s.redisClient.Replace(key, raw, marked, realtimeCacheTTL*time.Second)
		if s.noteRedis(err) || done {
			return
		}
	}
}

// markedLive is a live value with what change does to it; false for nothing.
func markedLive(raw string, change func(*liveValue) bool) (string, bool) {
	var all map[string]json.RawMessage
	var now struct {
		V    interface{} `json:"v"`
		Ts   int64       `json:"ts"`
		Q    int         `json:"q"`
		Qr   string      `json:"qr"`
		Lost bool        `json:"lost"`
	}
	if json.Unmarshal([]byte(raw), &all) != nil || json.Unmarshal([]byte(raw), &now) != nil {
		return "", false
	}
	v := liveValue{value: now.V, ts: now.Ts, quality: now.Q, reason: now.Qr, lost: now.Lost}
	if !change(&v) {
		return "", false
	}
	all["q"], _ = json.Marshal(v.quality)
	all["qr"], _ = json.Marshal(v.reason)
	delete(all, "lost")
	if v.lost {
		all["lost"] = json.RawMessage("true")
	}
	marked, err := json.Marshal(all)
	return string(marked), err == nil
}

// liveKey has a tag's live value in Redis.
func liveKey(tagID int) string { return fmt.Sprintf("realtime:%d", tagID) }
