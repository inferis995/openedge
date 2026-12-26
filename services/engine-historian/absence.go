package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/gatewayhealth"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

// The time the server was off.
//
// While this process alone is away the broker keeps the values for it, and
// nothing is missing. A power cut takes the broker too: nobody was there to be
// told anything, not even that the gateways were gone, and the history held
// each tag's last value until the next one, hours of a plant that may have
// been standing still. Those values end where the broker was last seen, as
// those of a gateway whose link is lost do, and are taken up again the same
// way. What a gateway kept meanwhile and sends goes to its place, in the gap.
//
// The broker itself says since when it is there ($SYS/broker/uptime), and this
// process when it last saw it: in memory, and on disk for the next one.

const (
	topicUptime = "$SYS/broker/uptime"
	// absenceWorth: a restart of the server's programs is not a gap.
	absenceWorth = time.Minute
	seenEvery    = 10 * time.Second // how often it is written to disk
	seenFile     = "broker_seen"
	// uptimeWithin: a broker that has not said it by then is not one that does.
	uptimeWithin = time.Minute
)

// presence is when the broker was there, and this process with it.
type presence struct {
	path string // "" for no disk

	mu        sync.Mutex
	started   time.Time // the broker, as it said last
	startedAt time.Time // when it said so

	// The rest is keepPresence's.
	seen    time.Time // last connected to the broker
	saved   time.Time
	before  time.Time // seen before the connection of now; zero when that is settled
	joined  time.Time // when the connection of now was noticed
	present bool
}

// said takes the broker's word: "12345 seconds".
func (p *presence) said(payload []byte, now time.Time) {
	n, _, _ := strings.Cut(strings.TrimSpace(string(payload)), " ")
	up, err := strconv.ParseInt(n, 10, 64)
	if err != nil || up < 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.started, p.startedAt = now.Add(-time.Duration(up)*time.Second), now
}

// step is told every second whether the broker is there. away is true when
// there was none between two instants, until settled is called.
func (p *presence) step(now time.Time, connected bool) (from, to time.Time, away bool) {
	if !connected {
		p.present = false
		return from, to, false
	}
	if !p.present {
		p.present, p.joined = true, now
		if p.before.IsZero() {
			p.before = p.seen
		}
	}
	p.seen = now
	if p.before.IsZero() {
		return from, to, false
	}
	p.mu.Lock()
	started, said := p.started, p.startedAt
	p.mu.Unlock()
	switch {
	case said.Before(p.joined): // not in this connection
		if now.Sub(p.joined) > uptimeWithin {
			p.before = time.Time{}
		}
	case started.Sub(p.before) >= absenceWorth:
		return p.before, started, true
	default:
		p.before = time.Time{}
	}
	return from, to, false
}

func (p *presence) settled() { p.before = time.Time{} }

// load reads what the process before left.
func (p *presence) load(dir string) {
	if dir == "" {
		return
	}
	p.path = filepath.Join(dir, seenFile)
	raw, err := os.ReadFile(p.path)
	if err != nil {
		return
	}
	if ms, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64); err == nil && ms > 0 {
		p.seen = time.UnixMilli(ms)
	}
}

// save writes it for the next process, now and then, and only once the last
// absence is settled: a server that goes off again meanwhile would forget it.
func (p *presence) save(now time.Time, sure bool) {
	if p.path == "" || !p.before.IsZero() || p.seen.IsZero() || !sure && now.Sub(p.saved) < seenEvery {
		return
	}
	p.saved = now
	if err := writeSafely(p.path, strconv.FormatInt(p.seen.UnixMilli(), 10)); err != nil {
		log.Printf("[HISTORIAN] %v: a power cut now would not be marked in the history", err)
	}
}

// writeSafely replaces a small file: after a power cut there is the old one or
// the new one, whole.
func writeSafely(path, text string) error {
	f, err := os.OpenFile(path+".new", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) //nolint:gosec // in the spool's directory, from the configuration
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

func (s *HistorianService) handleUptime(d mqtt.Delivery) {
	s.presence.said(d.Payload, time.Now())
	d.Ack()
}

// keepPresence follows the broker, and marks the time there was none.
func (s *HistorianService) keepPresence() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	p := &s.presence
	var tried time.Time
	for {
		select {
		case <-s.shutdown:
			p.save(time.Now(), true)
			return
		case <-t.C:
		}
		now := time.Now()
		from, to, away := p.step(now, s.mqttClient.IsConnected())
		switch {
		case !away:
		case s.standby.Load():
			p.settled() // the other server was there
		case s.history.health.databaseUp() && now.Sub(tried) > 10*time.Second:
			tried = now
			if s.markAbsence(from, to) {
				p.settled()
			}
		}
		p.save(now, false)
	}
}

// markAbsence does it among the events of the gateways, and waits for it.
func (s *HistorianService) markAbsence(from, to time.Time) bool {
	done := make(chan error, 1)
	if !s.later(func() { done <- s.wasOff(from, to) }) {
		return false
	}
	select {
	case <-s.shutdown:
		return false
	case err := <-done:
		if err != nil {
			s.eventLog.printf("[HISTORIAN] marking the time the server was off: %v (tried again)", err)
		}
		return err == nil
	}
}

// wasOff ends every value where the broker was last seen, and has those of the
// gateways that are back taken up again. What can fail comes first: it is
// tried again whole.
func (s *HistorianService) wasOff(from, to time.Time) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	gateways, silent, err := s.allGateways(ctx)
	if err != nil {
		return err
	}
	// It wrote when it saw the broker every few seconds: what was stored after
	// that is from before the stop too.
	last, err := s.storedWithin(ctx, from, from.Add(seenEvery+5*time.Second))
	if err != nil {
		return err
	}
	tags := make(map[linkKey][]TagInfo, len(gateways))
	for _, k := range gateways {
		if tags[k], err = s.gatewayTags(k); err != nil {
			return err
		}
	}
	if _, err = s.db.ExecContext(ctx, `
		INSERT INTO system_events (time, gateway_id, status, message)
		SELECT $1, g.id, $2, 'OpenEdge was off (' || g.name || ')'
		FROM gateways g CROSS JOIN LATERAL (
			SELECT status FROM system_events e WHERE e.gateway_id = g.id AND e.time <= $1 ORDER BY e.time DESC LIMIT 1) before
		WHERE before.status = $3`, from, gatewayhealth.StatusOffline, gatewayhealth.StatusOnline); err != nil {
		return err
	}
	log.Printf("[HISTORIAN] the server was off from %s to %s: the values of %d gateways end there",
		from.UTC().Format(time.RFC3339), to.UTC().Format(time.RFC3339), len(gateways))
	for _, k := range gateways {
		s.recall(tags[k])
		var quiet []TagInfo // stored nothing after
		for i := range tags[k] {
			if l, ok := last[tags[k][i].ID]; ok {
				s.addAll(s.endValues(tags[k][i:i+1], l.Add(time.Millisecond)))
			} else {
				quiet = append(quiet, tags[k][i])
			}
		}
		s.addAll(s.endValues(quiet, from))
		// One that has not been heard of since is taken up when it is, unless
		// it never says how it is: a program that publishes its values itself.
		if silent[k] {
			s.resumeLater(k, to.UnixMilli())
		} else if since, ok := s.links.backSince(k, to.UnixMilli()); ok {
			back := message{Topic: topics.Health(k.org, k.gateway), Payload: []byte(gatewayhealth.StatusOnline), At: since}
			if err := s.recordEvent(back); err != nil {
				s.eventLog.printf("[HISTORIAN] gateway %d is back: %v", k.gateway, err)
			}
			s.resumeLater(k, since)
		}
	}
	return nil
}

// backSince is since when a gateway that is up has been, after an instant
// nobody was there before. One heard of only before that is forgotten: its next
// message is news.
func (l *links) backSince(k linkKey, instant int64) (int64, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	was, ok := l.m[k]
	switch {
	case !ok || isDown(was.status):
		return 0, false
	case was.at < instant:
		delete(l.m, k)
		return 0, false
	}
	if was.since < instant {
		was.since = was.at
		l.m[k] = was
	}
	return was.since, true
}

// allGateways is every organization's; silent has those whose link was never
// heard of.
func (s *HistorianService) allGateways(ctx context.Context) (all []linkKey, silent map[linkKey]bool, err error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.org_id, g.id, NOT EXISTS (SELECT 1 FROM system_events e WHERE e.gateway_id = g.id)
		FROM gateways g JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id ORDER BY g.id`)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	silent = map[linkKey]bool{}
	for rows.Next() {
		var k linkKey
		var never bool
		if err := rows.Scan(&k.org, &k.gateway, &never); err != nil {
			return nil, nil, err
		}
		all = append(all, k)
		if _, known := s.links.get(k); never && !known {
			silent[k] = true
		}
	}
	return all, silent, rows.Err()
}

// storedWithin is each tag's last row between two instants.
func (s *HistorianService) storedWithin(ctx context.Context, from, to time.Time) (map[int]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT tag_id, max(time) FROM tag_history WHERE time > $1 AND time <= $2 GROUP BY tag_id`, from, to)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int]time.Time{}
	for rows.Next() {
		var id int
		var at time.Time
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = at
	}
	return out, rows.Err()
}
