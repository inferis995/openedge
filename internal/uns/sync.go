package uns

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"reflect"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

// Client is what the Syncer publishes with.
type Client interface {
	Publisher
	IsConnected() bool
}

// BatchPublisher publishes many messages without waiting for each one's
// acknowledgement in turn (internal/mqtt's Client). A Syncer whose client
// is one publishes its metadata and clears this way.
type BatchPublisher interface {
	PublishBatch(msgs []mqtt.Message) (int, error)
}

// publishAll publishes msgs, in one batch when the client can, one by one
// otherwise; it returns which ones went out.
func (s *Syncer) publishAll(msgs []mqtt.Message) []bool {
	ok := make([]bool, len(msgs))
	if b, can := s.MQTT.(BatchPublisher); can {
		for start := 0; start < len(msgs); start += batchSize {
			end := min(start+batchSize, len(msgs))
			n, err := b.PublishBatch(msgs[start:end])
			if err != nil {
				// Which ones failed is not known: none counts, the next
				// pass publishes them again.
				log.Printf("[UNS] publishing %d topics: %d acknowledged, %v", end-start, n, err)
				continue
			}
			for i := start; i < end; i++ {
				ok[i] = true
			}
		}
		return ok
	}
	for i := range msgs {
		m := &msgs[i]
		if err := s.MQTT.PublishWithQoS(m.Topic, string(m.Payload), m.QoS, m.Retained); err != nil {
			log.Printf("[UNS] publishing %s: %v", m.Topic, err)
			continue
		}
		ok[i] = true
	}
	return ok
}

// batchSize is how many messages one PublishBatch carries: a failure costs
// at most this many again at the next pass.
const batchSize = 5000

// Syncer keeps the retained part of the namespace true to the configuration.
// core-api runs one.
//
// It publishes the metadata of every measure and every machine, and clears
// every retained topic that no longer names anything: a tag deleted, renamed,
// moved to another machine — the old value would otherwise sit on the broker
// for ever, and a client connecting later would take it for a live measure.
// Topics are compared with uns_retained, the record of what was published, so
// a pass that changes nothing publishes nothing.
//
// A pass runs at start, every Every, and shortly after Request — core-api
// requests one after every change to tags, gateways, machines, sites, areas
// and alarm rules.
type Syncer struct {
	DB   *sql.DB
	MQTT Client
	// LastValue returns the last value payload of a tag (core-api's Redis), to
	// republish a moved tag's value on its new topic at once instead of when it
	// next changes. Optional.
	LastValue func(tagID int) string
	// Changed is told which organization's placements were just written (a
	// directory to invalidate). Optional.
	Changed func(orgID int)
	// Every is the period of the full pass (5 minutes if zero).
	Every time.Duration
	// Reclear is how long after a clear the topic is cleared again, in case a
	// driver that had not reloaded yet published on it once more (10 s if
	// zero).
	Reclear time.Duration

	mu      sync.Mutex
	pending map[int]bool
	all     bool
	held    map[string]string
	strays  map[string]bool
	kick    chan struct{}
}

// Result is what one pass did.
type Result struct {
	Published, Cleared, Moved int
	Gateways                  []int
}

func (s *Syncer) init() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.kick == nil {
		s.kick = make(chan struct{}, 1)
		s.pending = map[int]bool{}
	}
}

// Request asks for a pass over one organization (every one, for 0) soon.
// Requests that arrive close together become one pass.
func (s *Syncer) Request(orgID int) {
	s.init()
	s.mu.Lock()
	if orgID <= 0 {
		s.all = true
	} else {
		s.pending[orgID] = true
	}
	s.mu.Unlock()
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// Held tells the Syncer which metadata the broker has, by topic, with the
// Digest of each document. What uns_retained says was published and the
// broker does not have is published again: the record is in the database, the
// messages on a broker that may have lost them, or be another one.
func (s *Syncer) Held(docs map[string]string) {
	s.init()
	s.mu.Lock()
	s.held = docs
	s.mu.Unlock()
	s.Request(0)
}

// forgetLost strikes from the record the metadata the broker does not have,
// so that the pass that follows publishes it. It reports whether there was
// any.
func (s *Syncer) forgetLost(ctx context.Context) (bool, error) {
	s.mu.Lock()
	held := s.held
	s.mu.Unlock()
	if held == nil {
		return false, nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT topic, digest FROM uns_retained WHERE kind IN ('meta', 'machine') AND digest <> ''`)
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	var lost []string
	for rows.Next() {
		var topic, digest string
		if err := rows.Scan(&topic, &digest); err != nil {
			return false, err
		}
		if held[topic] != digest {
			lost = append(lost, topic)
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	if len(lost) > 0 {
		if _, err := s.DB.ExecContext(ctx, `UPDATE uns_retained SET digest = '' WHERE topic = ANY($1)`, pq.Array(lost)); err != nil {
			return false, err
		}
		log.Printf("[UNS] the broker does not have %d of the metadata topics published before: publishing them again", len(lost))
	}
	s.mu.Lock()
	// Only what was looked at: a newer connection may have reported since.
	if sameMap(s.held, held) {
		s.held = nil
	}
	s.mu.Unlock()
	return len(lost) > 0, nil
}

func sameMap(a, b map[string]string) bool {
	return reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer()
}

// Run runs passes until ctx ends.
func (s *Syncer) Run(ctx context.Context) {
	s.init()
	every := s.Every
	if every <= 0 {
		every = 5 * time.Minute
	}
	s.Request(0)
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.Request(0)
		case <-s.kick:
			// Gather the burst: one save in the web UI is often several
			// requests (the tag, then its alarm rules).
			select {
			case <-ctx.Done():
				return
			case <-time.After(500 * time.Millisecond):
			}
			s.mu.Lock()
			all, orgs := s.all, s.pending
			s.all, s.pending = false, map[int]bool{}
			s.mu.Unlock()
			if !s.ready(ctx) {
				// No broker, or a standby's read-only database: try again
				// later rather than lose the request.
				s.mu.Lock()
				s.all = s.all || all
				for o := range orgs {
					s.pending[o] = true
				}
				s.mu.Unlock()
				time.AfterFunc(5*time.Second, func() {
					select {
					case s.kick <- struct{}{}:
					default:
					}
				})
				continue
			}
			if lost, err := s.forgetLost(ctx); err != nil {
				log.Printf("[UNS] comparing with the broker: %v", err)
			} else if lost {
				all = true
			}
			if all {
				if err := s.SyncAll(ctx); err != nil {
					log.Printf("[UNS] sync: %v", err)
				}
				continue
			}
			for o := range orgs {
				if _, err := s.SyncOrg(ctx, o); err != nil {
					log.Printf("[UNS] sync of organization %d: %v", o, err)
				}
			}
		}
	}
}

// ready: a broker to publish on and a database that takes writes.
func (s *Syncer) ready(ctx context.Context) bool {
	if s.MQTT == nil || !s.MQTT.IsConnected() || s.DB == nil {
		return false
	}
	var standby bool
	if err := s.DB.QueryRowContext(ctx, `SELECT pg_is_in_recovery()`).Scan(&standby); err != nil || standby {
		return false
	}
	return true
}

// SyncAll runs a pass over every organization, and clears everything left of
// organizations that no longer exist.
func (s *Syncer) SyncAll(ctx context.Context) error {
	orgs, err := s.ints(ctx, `SELECT id FROM organizations ORDER BY id`)
	if err != nil {
		return err
	}
	for _, o := range orgs {
		if _, syncErr := s.SyncOrg(ctx, o); syncErr != nil {
			log.Printf("[UNS] sync of organization %d: %v", o, syncErr)
		}
	}
	stale, err := s.strings(ctx, `SELECT topic FROM uns_retained WHERE org_id NOT IN (SELECT id FROM organizations)`)
	if err != nil || len(stale) == 0 {
		return err
	}
	s.clear(stale)
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM uns_retained WHERE topic = ANY($1)`, pq.Array(stale)); err != nil {
		return err
	}
	log.Printf("[UNS] cleared %d topics of deleted organizations", len(stale))
	return nil
}

func (s *Syncer) ints(ctx context.Context, q string) ([]int, error) {
	rows, err := s.DB.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []int
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Syncer) strings(ctx context.Context, q string, args ...interface{}) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

type want struct {
	kind    string
	tagID   int
	gateway int
	doc     []byte
	digest  string
}

type have struct {
	kind    string
	tagID   int
	gateway int
	digest  string
}

// syncLock keeps two core-api (two servers, or a restart overlapping) from
// running a pass over the same organization at once.
const syncLock = 0x554e53 // "UNS"

// pass is one organization's pass, step by step.
type pass struct {
	s      *Syncer
	org    int
	tags   []Tag
	byTag  map[int]*Tag
	wanted map[string]want
	had    map[string]have
	res    Result

	stale   []string
	reload  map[int]bool
	movedTo map[int]string
	upserts upserts
}

type upserts struct {
	topic, kind, digest []string
	tag, gateway        []sql.NullInt64
}

// SyncOrg runs a pass over one organization.
func (s *Syncer) SyncOrg(ctx context.Context, org int) (Result, error) {
	conn, err := s.DB.Conn(ctx)
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = conn.Close() }()
	if _, err = conn.ExecContext(ctx, `SELECT pg_advisory_lock($1, $2)`, syncLock, org); err != nil {
		return Result{}, err
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1, $2)`, syncLock, org)
	}()

	p := &pass{s: s, org: org, reload: map[int]bool{}, movedTo: map[int]string{}}
	if err = p.placeMachines(ctx, conn); err != nil {
		return p.res, err
	}
	if err = p.want(ctx); err != nil {
		return p.res, err
	}
	if err = p.recorded(ctx, conn); err != nil {
		return p.res, err
	}
	p.findStale()
	// Clear first, then publish: a topic renamed back and forth within one
	// pass is never both.
	s.clear(p.stale)
	p.res.Cleared = len(p.stale)
	p.publish()
	p.moveValues()
	if err = p.record(ctx, conn); err != nil {
		return p.res, err
	}
	p.reloadGateways()
	if len(p.stale) > 0 {
		s.reclearLater(p.stale)
	}
	if s.Changed != nil && (len(p.stale) > 0 || len(p.upserts.topic) > 0) {
		s.Changed(org)
	}
	if p.res.Published > 0 || p.res.Cleared > 0 {
		log.Printf("[UNS] organization %d: %d tags, %d topics published, %d cleared, %d tags moved",
			org, len(p.tags), p.res.Published, p.res.Cleared, p.res.Moved)
	}
	return p.res, nil
}

// placeMachines pins a machine once: the area of its first tag's gateway, the
// first time the platform sees it without one. It stays there afterwards.
func (p *pass) placeMachines(ctx context.Context, conn *sql.Conn) error {
	if _, err := conn.ExecContext(ctx, `
		UPDATE assets x SET area_id = sub.area_id FROM (
			SELECT DISTINCT ON (at.asset_id) at.asset_id, g.area_id
			FROM asset_tags at JOIN tags t ON t.id = at.tag_id JOIN gateways g ON g.id = t.gateway_id
			JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
			WHERE s.org_id = $1 ORDER BY at.asset_id, t.id) sub
		WHERE x.id = sub.asset_id AND x.org_id = $1 AND x.area_id IS NULL`, p.org); err != nil {
		return fmt.Errorf("placing machines: %w", err)
	}
	return nil
}

// want is what the configuration calls for: a value and a metadata topic
// per tag, a metadata topic per machine.
func (p *pass) want(ctx context.Context) error {
	tags, err := ResolveOrg(ctx, p.s.DB, p.org)
	if err != nil {
		return err
	}
	limits, err := p.s.limits(ctx, p.org)
	if err != nil {
		return err
	}
	p.tags = tags
	p.wanted = make(map[string]want, 2*len(tags))
	p.byTag = make(map[int]*Tag, len(tags))
	for i := range tags {
		t := &tags[i]
		p.byTag[t.ID] = t
		p.wanted[t.Topic] = want{kind: "value", tagID: t.ID, gateway: t.GatewayID}
		doc, digest := encode(t.Meta(limits[t.ID]))
		p.wanted[t.Node.MeasureMeta(t.Measure)] = want{kind: "meta", tagID: t.ID, gateway: t.GatewayID, doc: doc, digest: digest}
	}
	machines := Machines(tags)
	for i := range machines {
		n := machines[i].Node
		doc, digest := encode(machines[i].Meta)
		p.wanted[n.Meta()] = want{kind: "machine", doc: doc, digest: digest}
		// What core-api publishes retained about the machine and its area
		// (its state, its OEE, the shift): not published here, but recorded,
		// so that a machine or an area renamed or gone has them cleared.
		p.wanted[n.State()] = want{kind: "state"}
		p.wanted[n.OEE()] = want{kind: "oee"}
		p.wanted[n.Order()] = want{kind: "order"}
		p.wanted[n.Faults()] = want{kind: "faults"}
		p.wanted[n.Batch()] = want{kind: "batch"}
		p.wanted[topics.AreaState(n.OrgID, n.Site, n.Area)] = want{kind: "area"}
	}
	return nil
}

// recorded is what was published before.
func (p *pass) recorded(ctx context.Context, conn *sql.Conn) error {
	rows, err := conn.QueryContext(ctx, `SELECT topic, kind, COALESCE(tag_id, 0), COALESCE(gateway_id, 0), digest
		FROM uns_retained WHERE org_id = $1`, p.org)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	p.had = map[string]have{}
	for rows.Next() {
		var topic string
		var h have
		if err := rows.Scan(&topic, &h.kind, &h.tagID, &h.gateway, &h.digest); err != nil {
			return err
		}
		p.had[topic] = h
	}
	return rows.Err()
}

// findStale: what was published and is no longer called for. The value
// topic of a tag that still exists means the tag moved (renamed, another
// machine, another line): its driver must publish on the new topic from now
// on, and the value it had goes there now.
func (p *pass) findStale() {
	for topic, h := range p.had {
		if _, ok := p.wanted[topic]; ok {
			continue
		}
		p.stale = append(p.stale, topic)
		if h.kind != "value" {
			continue
		}
		if h.gateway > 0 {
			p.reload[h.gateway] = true
		}
		if t, ok := p.byTag[h.tagID]; ok {
			p.reload[t.GatewayID] = true
			p.movedTo[t.ID] = t.Topic
		}
	}
	sort.Strings(p.stale)
}

// publish publishes the metadata that changed and lists what to record.
// One batch: with QoS 1 a publish that waits for its acknowledgement before
// the next goes out is bounded by the round trip, and the first pass of a
// plant of 100,000 tags publishes 100,000 documents
// (docs/adr/0002-sparkplug-on-every-driver.md has the numbers).
func (p *pass) publish() {
	topics := make([]string, 0, len(p.wanted))
	for topic := range p.wanted {
		topics = append(topics, topic)
	}
	sort.Strings(topics)
	var msgs []mqtt.Message
	var sent []string
	var keep []string
	for _, topic := range topics {
		w := p.wanted[topic]
		h, ok := p.had[topic]
		if ok && h.digest == w.digest && h.tagID == w.tagID && h.gateway == w.gateway {
			continue
		}
		if w.doc != nil && (!ok || h.digest != w.digest) {
			msgs = append(msgs, mqtt.Message{Topic: topic, Payload: w.doc, QoS: ValueQoS, Retained: true})
			sent = append(sent, topic)
			continue
		}
		keep = append(keep, topic)
	}
	for i, ok := range p.s.publishAll(msgs) {
		if ok {
			// Not recorded when it failed: the next pass tries again.
			p.res.Published++
			keep = append(keep, sent[i])
		}
	}
	u := &p.upserts
	for _, topic := range keep {
		w := p.wanted[topic]
		u.topic, u.kind, u.digest = append(u.topic, topic), append(u.kind, w.kind), append(u.digest, w.digest)
		u.tag = append(u.tag, sql.NullInt64{Int64: int64(w.tagID), Valid: w.tagID > 0})
		u.gateway = append(u.gateway, sql.NullInt64{Int64: int64(w.gateway), Valid: w.gateway > 0})
	}
}

// moveValues republishes the last value of every moved tag on its new topic.
func (p *pass) moveValues() {
	for tagID, topic := range p.movedTo {
		p.res.Moved++
		if p.s.LastValue == nil {
			continue
		}
		if v := p.s.LastValue(tagID); v != "" {
			if err := p.s.MQTT.PublishWithQoS(topic, v, ValueQoS, true); err != nil {
				log.Printf("[UNS] moving the value of tag %d to %s: %v", tagID, topic, err)
			}
		}
	}
}

// record writes down what is now published.
func (p *pass) record(ctx context.Context, conn *sql.Conn) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if len(p.stale) > 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM uns_retained WHERE topic = ANY($1)`, pq.Array(p.stale)); err != nil {
			return err
		}
	}
	if u := &p.upserts; len(u.topic) > 0 {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO uns_retained (topic, org_id, kind, tag_id, gateway_id, digest, updated_at)
			SELECT u.topic, $1, u.kind, u.tag_id, u.gateway_id, u.digest, NOW()
			FROM unnest($2::text[], $3::text[], $4::int[], $5::int[], $6::text[])
				AS u(topic, kind, tag_id, gateway_id, digest)
			ON CONFLICT (topic) DO UPDATE SET org_id = EXCLUDED.org_id, kind = EXCLUDED.kind,
				tag_id = EXCLUDED.tag_id, gateway_id = EXCLUDED.gateway_id, digest = EXCLUDED.digest,
				updated_at = NOW()`,
			p.org, pq.Array(u.topic), pq.Array(u.kind), pq.Array(u.tag), pq.Array(u.gateway), pq.Array(u.digest)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// reloadGateways asks the drivers whose tags moved to reload.
func (p *pass) reloadGateways() {
	for gw := range p.reload {
		p.res.Gateways = append(p.res.Gateways, gw)
		if err := p.s.MQTT.PublishWithQoS(fmt.Sprintf("sys/command/reload/%d", gw), "reload", 1, false); err != nil {
			log.Printf("[UNS] asking gateway %d to reload: %v", gw, err)
		}
	}
	sort.Ints(p.res.Gateways)
}

func (s *Syncer) clear(topics []string) {
	msgs := make([]mqtt.Message, len(topics))
	for i, t := range topics {
		msgs[i] = mqtt.Message{Topic: t, QoS: ValueQoS, Retained: true}
	}
	s.publishAll(msgs)
}

func (s *Syncer) reclearAfter() time.Duration {
	if s.Reclear <= 0 {
		return 10 * time.Second
	}
	return s.Reclear
}

// reclearLater clears the topics again a little later, unless a pass made
// one of them current again meanwhile. A driver that had not reloaded yet may
// have published once more on its old topic.
func (s *Syncer) reclearLater(stale []string) {
	time.AfterFunc(s.reclearAfter(), func() { bg.Guard("namespace sync", func() { s.reclear(stale) }) })
}

func (s *Syncer) reclear(stale []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// Read whole or not at all: a topic missing from this list is cleared.
	list, err := s.strings(ctx, `SELECT topic FROM uns_retained WHERE topic = ANY($1)`, pq.Array(stale))
	if err != nil {
		log.Printf("[UNS] clearing %d topics once more: %v", len(stale), err)
		return
	}
	current := map[string]bool{}
	for _, t := range list {
		current[t] = true
	}
	var again []string
	for _, t := range stale {
		if !current[t] {
			again = append(again, t)
		}
	}
	s.clear(again)
}

// maxStrays bounds the topics looked at in one go: the others are met again,
// at the latest when core-api connects next and the broker sends what it kept.
const maxStrays = 10000

// Stray tells the Syncer of a topic that may have a value and no tag. The pass
// clears the topics it knows; between two changes made one after the other (a
// tag renamed, then its gateway) a driver may have used one that was never
// recorded, and the broker would keep its last value for ever. It is looked at
// after Reclear, when the names have settled, and cleared if still nobody's.
func (s *Syncer) Stray(topic string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.strays[topic] || len(s.strays) >= maxStrays {
		return
	}
	if s.strays == nil {
		s.strays = map[string]bool{}
		time.AfterFunc(s.reclearAfter(), func() { bg.Guard("namespace sync", s.clearStrays) })
	}
	s.strays[topic] = true
}

func (s *Syncer) clearStrays() {
	s.mu.Lock()
	strays := s.strays
	s.strays = nil
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	byOrg := map[int][]string{}
	for topic := range strays {
		if org, ok := topics.OrgOf(topic); ok {
			byOrg[org] = append(byOrg[org], topic)
		}
	}
	for org, list := range byOrg {
		tags, err := ResolveOrg(ctx, s.DB, org)
		if err != nil {
			// They come back: not known to be nobody's, they are left.
			log.Printf("[UNS] looking at %d topics without a tag: %v", len(list), err)
			continue
		}
		lived := make(map[string]bool, len(tags))
		for i := range tags {
			lived[tags[i].Topic] = true
		}
		list = slices.DeleteFunc(list, func(topic string) bool { return lived[topic] })
		if len(list) == 0 {
			continue
		}
		s.clear(list)
		log.Printf("[UNS] organization %d: cleared %d topics no tag lives on", org, len(list))
	}
}

// limits are the enabled alarm rules of an organization's tags.
func (s *Syncer) limits(ctx context.Context, org int) (map[int][]Limit, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT d.tag_id, d.alarm_type, d.threshold, COALESCE(d.severity, '')
		FROM alarm_definitions d JOIN tags t ON t.id = d.tag_id JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE s.org_id = $1 AND COALESCE(d.enabled, true) ORDER BY d.tag_id, d.id`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int][]Limit{}
	for rows.Next() {
		var tag int
		var l Limit
		var th sql.NullFloat64
		if err := rows.Scan(&tag, &l.Type, &th, &l.Severity); err != nil {
			return nil, err
		}
		if th.Valid {
			v := th.Float64
			l.Threshold = &v
		}
		out[tag] = append(out[tag], l)
	}
	return out, rows.Err()
}
