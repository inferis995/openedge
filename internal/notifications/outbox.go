package notifications

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/telemetry"
)

// Every notification is written to notification_outbox, one row per channel,
// before anything is sent. Each channel has its own workers, so a relay that
// does not answer holds up nothing but itself; what could not be delivered is
// tried again, also after a restart. Delivery is at least once: a server that
// dies between sending and writing it down sends again.
//
// Without a database (or while it does not answer) the queue is in memory:
// the same retries, lost on a restart.

const (
	// Two workers: one message that waits out its timeout does not stop the
	// channel. Messages about the same alarm keep their order (claim).
	workersPerChannel = 2
	attemptTimeout    = 25 * time.Second
	// While a row is being sent it is not due; a server that dies leaves it
	// due again after this.
	claimLease   = 2 * time.Minute
	firstRetry   = 10 * time.Second
	slowestRetry = 2 * time.Minute
	giveUpAfter  = 4 * time.Hour
	// Delivered this late, a message says so.
	lateAfter = 2 * time.Minute

	pollEvery   = 5 * time.Second
	dbTimeout   = 5 * time.Second
	keepSent    = "7 days"
	keepFailed  = "30 days"
	memoryQueue = 500

	// How many of one organization may wait in one channel. Critical ones
	// have more room, so that a storm of warnings does not take their place.
	maxPending         = 2000
	maxPendingCritical = 10000
	// Of all the organizations together: this many times as much.
	maxPendingAll = 10
)

// queued is one notification for one channel.
type queued struct {
	id       int64 // 0: in memory
	channel  string
	event    Event
	attempts int
	created  time.Time

	// Of the memory queue.
	due  time.Time
	busy bool
}

func (d *Dispatcher) backoff(attempts int) time.Duration {
	wait := firstRetry
	if d.retryAfter > 0 {
		wait = d.retryAfter
	}
	for i := 1; i < attempts && wait < slowestRetry; i++ {
		wait *= 2
	}
	return min(wait, slowestRetry)
}

func isCritical(e *Event) bool { return severityRank(e.Severity) >= severityRank("critical") }

// finite keeps the numbers JSON can carry.
func finite(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

// enqueue queues e for each of the channels. attempts is how many times it
// has been tried already.
func (d *Dispatcher) enqueue(e *Event, channels []string, attempts int) {
	if len(channels) == 0 {
		return
	}
	e.Value, e.Threshold = finite(e.Value), finite(e.Threshold)
	wait := time.Duration(0)
	if attempts > 0 {
		wait = d.backoff(attempts)
	}
	kept, err := d.persist(e, channels, attempts, wait)
	if err != nil {
		if d.db != nil {
			log.Printf("[NOTIF] alarm %d: queued in memory only, a restart would lose it: %v", e.AlarmID, err)
		}
		kept = d.remember(e, channels, attempts, wait)
	}
	for _, ch := range channels {
		if !kept[ch] {
			telemetry.NotificationsTotal.WithLabelValues(ch, "dropped").Inc()
			log.Printf("[NOTIF/%s] too many notifications waiting: alarm %d (%s) dropped", ch, e.AlarmID, e.Severity)
			continue
		}
		d.kick(ch)
	}
}

var errNoDatabase = errors.New("no database")

func (d *Dispatcher) persist(e *Event, channels []string, attempts int, wait time.Duration) (map[string]bool, error) {
	if d.db == nil {
		return nil, errNoDatabase
	}
	body, err := json.Marshal(e)
	if err != nil {
		return nil, err
	}
	limit := maxPending
	if isCritical(e) {
		limit = maxPendingCritical
	}
	ctx, cancel := context.WithTimeout(context.Background(), dbTimeout)
	defer cancel()
	rows, err := d.db.QueryContext(ctx, `
		INSERT INTO notification_outbox (org_id, channel, subject_key, critical, event, attempts, next_attempt_at)
		SELECT $1, c, $3, $4, $5, $6, NOW() + make_interval(secs => $7)
		FROM unnest($2::text[]) c
		WHERE (SELECT COUNT(*) FILTER (WHERE p.org_id = $1) < $8 AND COUNT(*) < $9
		       FROM notification_outbox p WHERE p.channel = c AND p.status = 'pending')
		RETURNING channel`,
		e.OrgID, pq.Array(channels), dedupKey(e), isCritical(e), body, attempts, wait.Seconds(), limit, limit*maxPendingAll)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	kept := map[string]bool{}
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		kept[c] = true
	}
	return kept, rows.Err()
}

func (d *Dispatcher) remember(e *Event, channels []string, attempts int, wait time.Duration) map[string]bool {
	d.memMu.Lock()
	defer d.memMu.Unlock()
	kept := map[string]bool{}
	for _, ch := range channels {
		if len(d.memory) >= memoryQueue {
			break
		}
		now := time.Now()
		d.memory = append(d.memory, &queued{channel: ch, event: *e, attempts: attempts, created: now, due: now.Add(wait)})
		kept[ch] = true
	}
	return kept
}

// kick wakes a channel's workers, starting them the first time.
func (d *Dispatcher) kick(channel string) {
	d.memMu.Lock()
	wake := d.wake[channel]
	if wake == nil {
		if d.wake == nil {
			d.wake = map[string]chan struct{}{}
		}
		wake = make(chan struct{}, workersPerChannel)
		d.wake[channel] = wake
		for i := 0; i < workersPerChannel; i++ {
			bg.Loop(context.Background(), "notifications "+channel, func(context.Context) {
				t := time.NewTicker(pollEvery)
				defer t.Stop()
				for {
					for d.deliverNext(channel) {
					}
					select {
					case <-wake:
					case <-t.C: // the memory queue's; the database's: watchOutbox
						if !d.due(channel) {
							continue
						}
					}
				}
			})
		}
	}
	d.memMu.Unlock()
	select {
	case wake <- struct{}{}:
	default:
	}
}

// due says whether the memory queue may have something for the channel: the
// database's rows are looked at once for all channels (watchOutbox).
func (d *Dispatcher) due(channel string) bool {
	d.memMu.Lock()
	defer d.memMu.Unlock()
	for _, q := range d.memory {
		if q.channel == channel {
			return true
		}
	}
	return false
}

// deliverNext sends the channel's next due notification. false: none.
func (d *Dispatcher) deliverNext(channel string) bool {
	if d.settingsUnread() {
		return false // not the same as a channel that is not configured
	}
	q := d.claimMemory(channel)
	if q == nil {
		var err error
		if q, err = d.claim(channel); err != nil {
			if !errors.Is(err, sql.ErrNoRows) && !errors.Is(err, errNoDatabase) {
				log.Printf("[NOTIF/%s] reading the queue: %v", channel, err)
			}
			return false
		}
	}
	ch := d.channel(channel)
	if ch == nil || !ch.Enabled() {
		d.finish(q, "dropped", "the channel is not configured any more")
		return true
	}
	e := q.event
	if late := time.Since(q.created); late > lateAfter {
		e.Description = strings.TrimSpace(fmt.Sprintf("%s [delivered %d min late]", e.Description, int(late.Minutes())))
	}
	var err error
	if bg.Guard("notification "+channel, func() {
		ctx, cancel := context.WithTimeout(context.Background(), attemptTimeout)
		defer cancel()
		err = ch.Send(ctx, &e)
	}) {
		d.finish(q, "failed", "internal error (see the log)")
		return true
	}
	q.attempts++
	switch {
	case err == nil:
		if q.attempts > 1 {
			log.Printf("[NOTIF/%s] alarm %d delivered at attempt %d", channel, e.AlarmID, q.attempts)
		}
		d.finish(q, "sent", "")
	case !transient(err):
		log.Printf("[NOTIF/%s] failed for alarm %d: %v", channel, e.AlarmID, err)
		d.finish(q, "failed", err.Error())
	case time.Since(q.created) > giveUpAfter:
		log.Printf("[NOTIF/%s] given up for alarm %d after %d attempts: %v", channel, e.AlarmID, q.attempts, err)
		d.finish(q, "failed", err.Error())
	default:
		wait := d.backoff(q.attempts)
		if q.attempts <= 2 || q.attempts%10 == 0 {
			log.Printf("[NOTIF/%s] failed for alarm %d (attempt %d, next in %s): %v", channel, e.AlarmID, q.attempts, wait, err)
		}
		d.retry(q, wait, err.Error())
	}
	return true
}

// claim takes the channel's next due row: critical ones first, then the
// oldest, and never one that has an older one about the same alarm still to
// be delivered (CLEARED must not arrive before ACTIVE).
func (d *Dispatcher) claim(channel string) (*queued, error) {
	if d.db == nil {
		return nil, errNoDatabase
	}
	ctx, cancel := context.WithTimeout(context.Background(), dbTimeout)
	defer cancel()
	q := &queued{channel: channel}
	var body []byte
	err := d.db.QueryRowContext(ctx, `
		UPDATE notification_outbox SET next_attempt_at = NOW() + make_interval(secs => $2)
		WHERE id = (
			SELECT p.id FROM notification_outbox p
			WHERE p.channel = $1 AND p.status = 'pending' AND p.next_attempt_at <= NOW()
			  AND NOT EXISTS (SELECT 1 FROM notification_outbox o WHERE o.channel = p.channel
			                  AND o.subject_key = p.subject_key AND o.org_id = p.org_id AND o.status = 'pending' AND o.id < p.id)
			ORDER BY p.critical DESC, p.id LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING id, event, attempts, created_at`, channel, claimLease.Seconds()).Scan(&q.id, &body, &q.attempts, &q.created)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(body, &q.event); err != nil {
		d.finish(q, "failed", "unreadable: "+err.Error())
		return nil, fmt.Errorf("row %d: %w", q.id, err)
	}
	return q, nil
}

func (d *Dispatcher) claimMemory(channel string) *queued {
	d.memMu.Lock()
	defer d.memMu.Unlock()
	now := time.Now()
	waiting := map[string]bool{}
	for _, q := range d.memory {
		if q.channel != channel {
			continue
		}
		key := fmt.Sprintf("%d %s", q.event.OrgID, dedupKey(&q.event))
		if !q.busy && !waiting[key] && !q.due.After(now) {
			q.busy = true
			return q
		}
		waiting[key] = true
	}
	return nil
}

func (d *Dispatcher) finish(q *queued, status, reason string) {
	telemetry.NotificationsTotal.WithLabelValues(q.channel, status).Inc()
	if q.id == 0 {
		d.memMu.Lock()
		defer d.memMu.Unlock()
		for i, m := range d.memory {
			if m == q {
				d.memory = append(d.memory[:i], d.memory[i+1:]...)
				break
			}
		}
		return
	}
	d.write(q, `UPDATE notification_outbox SET status = $2, attempts = $3, finished_at = NOW(),
		last_error = CASE WHEN $4 = '' THEN last_error ELSE $4 END,
		last_error_at = CASE WHEN $4 = '' THEN last_error_at ELSE NOW() END WHERE id = $1`, q.id, status, q.attempts, reason)
}

func (d *Dispatcher) retry(q *queued, wait time.Duration, reason string) {
	telemetry.NotificationsTotal.WithLabelValues(q.channel, "retry").Inc()
	if q.id == 0 {
		d.memMu.Lock()
		defer d.memMu.Unlock()
		q.busy, q.due = false, time.Now().Add(wait)
		time.AfterFunc(wait, func() { d.kick(q.channel) })
		return
	}
	d.write(q, `UPDATE notification_outbox SET attempts = $2, next_attempt_at = NOW() + make_interval(secs => $3),
		last_error = $4, last_error_at = NOW() WHERE id = $1`, q.id, q.attempts, wait.Seconds(), reason)
}

func (d *Dispatcher) write(q *queued, query string, args ...interface{}) {
	ctx, cancel := context.WithTimeout(context.Background(), dbTimeout)
	defer cancel()
	if _, err := d.db.ExecContext(ctx, query, args...); err != nil {
		log.Printf("[NOTIF/%s] writing down the delivery of alarm %d (it may be sent twice): %v", q.channel, q.event.AlarmID, err)
	}
}

// watchOutbox wakes the workers of the channels that have something due,
// keeps the count of what is waiting, and forgets old rows. On a standby's
// replica it does nothing: the active server delivers.
func (d *Dispatcher) watchOutbox(ctx context.Context) {
	t := time.NewTicker(pollEvery)
	defer t.Stop()
	seen := map[string]bool{}
	var cleaned time.Time
	for {
		if waiting, err := d.waiting(ctx); err == nil {
			for ch := range seen {
				if _, ok := waiting[ch]; !ok {
					telemetry.NotificationsPending.WithLabelValues(ch).Set(0)
				}
			}
			for ch, w := range waiting {
				seen[ch] = true
				telemetry.NotificationsPending.WithLabelValues(ch).Set(float64(w.pending))
				if w.due {
					d.kick(ch)
				}
			}
		}
		if time.Since(cleaned) > time.Hour {
			cleaned = time.Now()
			d.forgetOld(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (d *Dispatcher) forgetOld(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var standby bool
	if err := d.db.QueryRowContext(ctx, `SELECT pg_is_in_recovery()`).Scan(&standby); err != nil || standby {
		return
	}
	if _, err := d.db.ExecContext(ctx, `DELETE FROM notification_outbox
		WHERE (status = 'sent' AND created_at < NOW() - $1::interval)
		   OR (status IN ('failed', 'dropped') AND created_at < NOW() - $2::interval)`, keepSent, keepFailed); err != nil {
		log.Printf("[NOTIF] cleaning the queue: %v", err)
	}
}

type waitingCount struct {
	pending int
	due     bool
}

func (d *Dispatcher) waiting(ctx context.Context) (map[string]waitingCount, error) {
	ctx, cancel := context.WithTimeout(ctx, dbTimeout)
	defer cancel()
	rows, err := d.db.QueryContext(ctx, `SELECT channel, COUNT(*), BOOL_OR(next_attempt_at <= NOW()) FROM notification_outbox
		WHERE status = 'pending' AND NOT pg_is_in_recovery() GROUP BY channel`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]waitingCount{}
	for rows.Next() {
		var ch string
		var w waitingCount
		if err := rows.Scan(&ch, &w.pending, &w.due); err != nil {
			return nil, err
		}
		out[ch] = w
	}
	return out, rows.Err()
}

// ChannelStatus is how a channel is doing, for the notifications page.
type ChannelStatus struct {
	Channel       string     `json:"channel"`
	Enabled       bool       `json:"enabled"`
	Pending       int        `json:"pending"`
	OldestPending *time.Time `json:"oldest_pending_at"`
	LastSent      *time.Time `json:"last_sent_at"`
	LastError     string     `json:"last_error"`
	LastErrorAt   *time.Time `json:"last_error_at"`
	Sent24h       int        `json:"sent_24h"`
	Failed24h     int        `json:"failed_24h"`
}

// Status answers how each channel is doing.
func (d *Dispatcher) Status(ctx context.Context) ([]ChannelStatus, error) {
	d.mu.RLock()
	out := make([]ChannelStatus, 0, len(d.channels)+1)
	for _, ch := range d.channels {
		out = append(out, ChannelStatus{Channel: ch.Name(), Enabled: ch.Enabled()})
	}
	d.mu.RUnlock()
	// Escalations sent by email to people go through the same relay as the
	// alarms' email: one line for both.
	byName := map[string]*ChannelStatus{}
	for i := range out {
		byName[out[i].Channel] = &out[i]
	}
	if d.db == nil {
		return out, nil
	}
	rows, err := d.db.QueryContext(ctx, `
		SELECT CASE WHEN channel = 'mail' THEN 'email' ELSE channel END,
		       COUNT(*) FILTER (WHERE status = 'pending'), MIN(created_at) FILTER (WHERE status = 'pending'),
		       MAX(finished_at) FILTER (WHERE status = 'sent'), MAX(last_error_at),
		       COALESCE((ARRAY_AGG(last_error ORDER BY last_error_at DESC NULLS LAST))[1], ''),
		       COUNT(*) FILTER (WHERE status = 'sent' AND created_at > NOW() - INTERVAL '24 hours'),
		       COUNT(*) FILTER (WHERE status IN ('failed', 'dropped') AND created_at > NOW() - INTERVAL '24 hours')
		FROM notification_outbox GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var s ChannelStatus
		if err := rows.Scan(&s.Channel, &s.Pending, &s.OldestPending, &s.LastSent, &s.LastErrorAt, &s.LastError, &s.Sent24h, &s.Failed24h); err != nil {
			return nil, err
		}
		if c := byName[s.Channel]; c != nil {
			s.Enabled = c.Enabled
			*c = s
		}
	}
	return out, rows.Err()
}

// outboxState is the Dispatcher's part of the queue.
type outboxState struct {
	memMu  sync.Mutex
	memory []*queued
	wake   map[string]chan struct{}

	retryAfter time.Duration // instead of firstRetry, for the tests
}
