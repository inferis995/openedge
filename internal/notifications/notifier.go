// Package notifications dispatches alarm events to the operator's
// out-of-band channels (email, Telegram, …) so a critical condition is
// seen even when nobody is looking at the UI.
//
// Wiring: core-api's handleAlarmEvent calls Dispatch() right after the
// DB write; Dispatch queues one row per channel and the channels' own workers
// deliver them (outbox.go). Settings are loaded from global_settings on first use and
// re-loaded once a minute, so changes in the admin UI take effect
// without restarting the service.
package notifications

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/telemetry"
)

// Event is the minimum payload the notifier needs to render a message.
// Kept lean on purpose so the package doesn't pull in the full
// models.AlarmEvent (and its DB-dependent tags) — easier to unit-test.
type Event struct {
	AlarmID int // alarm_events.id (0 for synthetic events, e.g. OEE alerts)
	// DefinitionID is alarm_definitions.id — unlike AlarmID it is the same on
	// the ACTIVE and the CLEARED event of one alarm, which is what channels
	// need to correlate the two (see dedupKey in pagerduty.go). 0 when unknown.
	DefinitionID int
	TagAlias     string    // human-friendly tag name
	Severity     string    // info | warning | critical (legacy: low | medium | high)
	Status       string    // ACTIVE | CLEARED
	Threshold    float64   // configured limit
	Value        float64   // measured value that fired the alarm
	Description  string    // free-text from the alarm definition
	OccurredAt   time.Time // when the event happened (UTC)
	OrgID        int       // for multi-tenant scope filtering (0 = on-prem)
	// Channels, when set, limits the event to these channels (by Name):
	// a rule's notification that asks for Telegram only.
	Channels []string
	// UserIDs, when set, are the users a per-user channel (push) reaches:
	// an alarm escalation's.
	UserIDs []int
	// To and Subject make it an email to these people instead of an alarm
	// (Mail): Description is its text.
	To      []string `json:",omitempty"`
	Subject string   `json:",omitempty"`
}

// wants says whether the event goes to channel name.
func (e *Event) wants(name string) bool {
	if len(e.Channels) == 0 {
		return true
	}
	for _, c := range e.Channels {
		if strings.EqualFold(c, name) {
			return true
		}
	}
	return false
}

// named is the channels the event asks for by their queue's name: all of them
// when it names none.
func (e *Event) named() []string {
	if len(e.Channels) == 0 {
		return []string{"email", "telegram", "slack", "teams", "pagerduty", "push"}
	}
	out := make([]string, len(e.Channels))
	for i, c := range e.Channels {
		out[i] = strings.ToLower(c)
	}
	return out
}

// Channel is anything that can deliver a notification. Implementations
// (email, telegram, …) live in their own files so each one is
// independent and skippable when its config is incomplete.
type Channel interface {
	Name() string  // for logs ("email", "telegram", …)
	Enabled() bool // operator switch
	Send(ctx context.Context, e *Event) error
}

// Dispatcher owns the notifier lifecycle: it reads the operator
// configuration from global_settings, wires up the enabled channels,
// applies rate-limiting + severity filtering, and queues what is to be sent
// (outbox.go) so the caller's hot path never waits for a channel.
type Dispatcher struct {
	db *sql.DB
	outboxState

	mu              sync.RWMutex
	channels        []Channel
	minSeverity     int // 0=low … 3=critical
	notifyOnCleared bool
	rateLimit       *rateLimiter
	// unread: the settings have not been read since the start, so which
	// channels there are is not known. Meanwhile events wait in early, and
	// what an earlier run queued stays where it is.
	unread bool
	early  []Event

	// MaintenanceCheck è opzionale: quando settata e ritorna true il
	// Dispatch silenzia le notifiche (gli allarmi restano in DB però).
	// Usata per integrare maintenance_windows senza creare un import
	// cycle handlers ↔ notifications.
	// It gets the event's organization: a window silences its own
	// organization's alarms, not everybody's.
	MaintenanceCheck func(orgID int) bool

	// push is the Web Push service (SetPush), nil until core-api gives it.
	push pushDeliverer

	// Settings are re-fetched on this cadence so the admin UI doesn't
	// require a restart to apply changes.
	refreshInterval time.Duration
}

// NewDispatcher builds a Dispatcher and starts the background refresh
// loop. Safe to call once at startup; Dispatch() can fire from any
// goroutine afterwards.
func NewDispatcher(db *sql.DB) *Dispatcher {
	d := &Dispatcher{
		db:              db,
		refreshInterval: 60 * time.Second,
		rateLimit:       newRateLimiter(60, time.Minute), // default 60/min per organization
		unread:          true,
	}
	d.reload()
	bg.Loop(context.Background(), "notification settings", func(context.Context) { d.refreshLoop() })
	bg.Loop(context.Background(), "notification queue", d.watchOutbox)
	return d
}

// Dispatch queues an event for every enabled channel that should receive
// it according to the operator's filtering rules. It returns once the event
// is stored; the channels' workers send it.
func (d *Dispatcher) Dispatch(e Event) {
	if !d.tooEarly(&e) {
		d.tell(&e)
	}
}

// Tell is Dispatch for who keeps the event and tries again: it answers whether
// somebody is being told.
func (d *Dispatcher) Tell(e *Event) bool {
	return !d.settingsUnread() && d.tell(e)
}

func (d *Dispatcher) tell(e *Event) bool {
	d.mu.RLock()
	channels := append([]Channel(nil), d.channels...)
	minSev := d.minSeverity
	notifyCleared := d.notifyOnCleared
	d.mu.RUnlock()

	if len(channels) == 0 || severityRank(e.Severity) < minSev || (e.Status == "CLEARED" && !notifyCleared) {
		return false
	}
	// Maintenance window check — silenziamo le notifiche durante le
	// finestre di manutenzione programmata. Il check è fail-open: se la
	// callback non è settata o crasha, l'evento esce comunque.
	if d.MaintenanceCheck != nil && d.MaintenanceCheck(e.OrgID) {
		if e.AlarmID > 0 {
			log.Printf("[NOTIF] maintenance window active, skipping alarm %d (%s)", e.AlarmID, e.Severity)
		}
		return false
	}
	var names []string
	for _, ch := range channels {
		if ch.Enabled() && e.wants(ch.Name()) {
			names = append(names, ch.Name())
		}
	}
	if len(names) == 0 {
		return false
	}
	// One organization's flapping sensor, or a storm of warnings, does not
	// use up what the others and the critical alarms may send.
	if !d.rateLimit.allowKey(fmt.Sprintf("%d/%t", e.OrgID, isCritical(e))) {
		log.Printf("[NOTIF] rate-limited, dropping alarm %d (%s)", e.AlarmID, e.Severity)
		for _, name := range names {
			telemetry.NotificationsTotal.WithLabelValues(name, "dropped").Inc()
		}
		return false
	}
	d.enqueue(e, names, 0)
	return true
}

// tooEarly keeps an event for when the settings have been read.
func (d *Dispatcher) tooEarly(e *Event) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.unread {
		return false
	}
	if len(d.early) < memoryQueue {
		d.early = append(d.early, *e)
	} else {
		log.Printf("[NOTIF] settings not read yet and too many events waiting: alarm %d (%s) dropped", e.AlarmID, e.Severity)
	}
	return true
}

func (d *Dispatcher) settingsUnread() bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.unread
}

var errUnread = errors.New("the notification settings could not be read yet")

// channel is the configured channel with this name, nil when there is none.
func (d *Dispatcher) channel(name string) Channel {
	if name == mailName {
		return mailChannel{db: d.db}
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	for _, ch := range d.channels {
		if ch.Name() == name {
			return ch
		}
	}
	return nil
}

// Escalate sends an alarm escalation to the channels it names
// (e.Channels), now and whatever the severity filter, the cleared filter and
// the rate limit say: the escalation policy decided who must hear of it. A
// maintenance window of the organization still silences it.
func (d *Dispatcher) Escalate(ctx context.Context, e *Event) error {
	d.mu.RLock()
	channels := append([]Channel(nil), d.channels...)
	d.mu.RUnlock()
	if d.MaintenanceCheck != nil && d.MaintenanceCheck(e.OrgID) {
		return fmt.Errorf("maintenance window active: not sent")
	}
	if d.settingsUnread() {
		again := *e
		d.enqueue(&again, e.named(), 1)
		return fmt.Errorf("%w (will be tried again)", errUnread)
	}
	var errs []string
	var to []Channel
	for _, ch := range channels {
		if !e.wants(ch.Name()) {
			continue
		}
		if !ch.Enabled() {
			errs = append(errs, ch.Name()+": not configured")
			continue
		}
		to = append(to, ch)
	}
	if len(to) == 0 && len(errs) == 0 {
		return fmt.Errorf("no such channel")
	}
	for i, err := range sendAll(ctx, to, e) {
		if err == nil {
			telemetry.NotificationsTotal.WithLabelValues(to[i].Name(), "sent").Inc()
			continue
		}
		errs = append(errs, to[i].Name()+": "+d.later(e, to[i].Name(), err).Error())
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

// later queues e again for a channel that failed for a reason that may pass,
// and says so in the error the caller records.
func (d *Dispatcher) later(e *Event, channel string, err error) error {
	if !transient(err) {
		telemetry.NotificationsTotal.WithLabelValues(channel, "failed").Inc()
		return err
	}
	telemetry.NotificationsTotal.WithLabelValues(channel, "retry").Inc()
	again := *e
	d.enqueue(&again, []string{channel}, 1)
	return fmt.Errorf("%w (will be tried again)", err)
}

// Mail sends an email to these people now, through the relay of the alarms'
// email; a relay that is only away for a while gets it later.
func (d *Dispatcher) Mail(ctx context.Context, to []string, subject, body string) error {
	e := &Event{TagAlias: subject, To: to, Subject: subject, Description: body, OccurredAt: time.Now().UTC(), Severity: "critical"}
	ctx, cancel := context.WithTimeout(ctx, attemptTimeout)
	defer cancel()
	err := mailChannel{db: d.db}.Send(ctx, e)
	if err == nil {
		telemetry.NotificationsTotal.WithLabelValues(mailName, "sent").Inc()
		return nil
	}
	return d.later(e, mailName, err)
}

// mailName is the queue of Mail's messages. Not one of the channels an
// alarm goes to: its messages carry their own recipients.
const mailName = "mail"

type mailChannel struct{ db *sql.DB }

func (mailChannel) Name() string  { return mailName }
func (mailChannel) Enabled() bool { return true }
func (m mailChannel) Send(ctx context.Context, e *Event) error {
	return SendMail(ctx, m.db, e.To, e.Subject, e.Description, nil)
}

// sendAll sends e to the channels at the same time, each with its own
// timeout, and answers their errors in the same order.
func sendAll(ctx context.Context, to []Channel, e *Event) []error {
	errs := make([]error, len(to))
	var wg sync.WaitGroup
	for i, ch := range to {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = errors.New("internal error (see the log)")
			bg.Guard("notification "+ch.Name(), func() {
				actx, cancel := context.WithTimeout(ctx, attemptTimeout)
				defer cancel()
				errs[i] = ch.Send(actx, e)
			})
		}()
	}
	wg.Wait()
	return errs
}

// TestSend bypasses the rate limiter and severity filter and pushes a
// synthetic event to every enabled channel. Used by the admin UI
// "Send test" button.
func (d *Dispatcher) TestSend(ctx context.Context) []error {
	if d.settingsUnread() {
		return []error{errUnread}
	}
	e := Event{
		AlarmID:     0,
		TagAlias:    "test.alarm",
		Severity:    "high",
		Status:      "ACTIVE",
		Threshold:   100,
		Value:       150,
		Description: "Test notification from OpenEdge",
		OccurredAt:  time.Now().UTC(),
	}
	d.mu.RLock()
	channels := append([]Channel(nil), d.channels...)
	d.mu.RUnlock()

	var errs []error
	var to []Channel
	for _, ch := range channels {
		if !ch.Enabled() {
			errs = append(errs, fmt.Errorf("%s: not enabled", ch.Name()))
			continue
		}
		to = append(to, ch)
	}
	for i, err := range sendAll(ctx, to, &e) {
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", to[i].Name(), err))
		}
	}
	return errs
}

func (d *Dispatcher) refreshLoop() {
	for {
		wait := d.refreshInterval
		if d.settingsUnread() {
			wait = min(wait, unreadRetry)
		}
		time.Sleep(wait)
		d.reload()
	}
}

const unreadRetry = 3 * time.Second

// reload rebuilds the channel list + filters from global_settings.
// Conservative: if a setting fails to parse, we keep the previous value
// rather than silently disabling notifications. The admin sees the
// stale value in the UI but doesn't lose alerts.
func (d *Dispatcher) reload() {
	cfg, err := loadSettings(d.db)
	if err != nil {
		log.Printf("[NOTIF] reading the settings (keeping the current ones): %v", err)
		return
	}
	d.mu.RLock()
	pushSvc := d.push
	d.mu.RUnlock()

	channels := []Channel{
		newEmailChannel(cfg),
		newTelegramChannel(cfg),
		newSlackChannel(cfg),
		newTeamsChannel(cfg),
		newPagerDutyChannel(cfg),
		newPushChannel(pushSvc, cfg),
	}

	rateMax := 60
	if cfg["notif_rate_limit_per_min"] != "" {
		if n, err := strconv.Atoi(cfg["notif_rate_limit_per_min"]); err == nil && n > 0 {
			rateMax = n
		}
	}

	d.mu.Lock()
	d.channels = channels
	d.minSeverity = severityRank(cfg["notif_min_severity"])
	d.notifyOnCleared = strings.EqualFold(cfg["notif_on_cleared"], "true")
	d.rateLimit.setMax(rateMax)
	d.unread = false
	early := d.early
	d.early = nil
	d.mu.Unlock()
	for i := range early {
		d.Dispatch(early[i])
	}
}

// severityRank turns the severity string into a comparable int so the
// minimum-severity filter is a simple ≥ check.
//
// Two vocabularies reach this function. Alarms actually carry the product
// vocabulary — info | warning | critical (see the alarm_definitions CHECK
// constraint and the UI default 'warning') — while notif_min_severity and the
// older OEE rules still speak low | medium | high | critical. They are mapped
// onto the same scale by tier, so the shipped default notif_min_severity=
// 'medium' lets warning and critical through instead of silently dropping
// every alarm the product can actually produce.
//
// Unknown values map to the lowest rank so an unrecognised severity is never
// promoted above the operator's threshold.
func severityRank(s string) int {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "low", "info": // informational tier
		return 0
	case "medium", "warning": // warning tier
		return 1
	case "high": // legacy tier between warning and critical
		return 2
	case "critical": // highest tier
		return 3
	}
	return 0
}

// loadSettings fetches every key under the notif_* prefix in one query.
// Missing keys translate to empty strings, which the channel constructors
// interpret as "disabled": a failed or partial read is an error, not a map
// with less in it.
func loadSettings(db *sql.DB) (map[string]string, error) {
	out := map[string]string{}
	ctx, cancel := context.WithTimeout(context.Background(), dbTimeout)
	defer cancel()
	rows, err := db.QueryContext(ctx, `SELECT key, COALESCE(value, '') FROM global_settings WHERE key LIKE 'notif\_%' ESCAPE '\'`)
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return out, err
		}
		// The settings API encrypts what has "password" in its name.
		if strings.Contains(k, "password") {
			plain, err := crypto.Decrypt(v)
			if err != nil {
				log.Printf("[NOTIF] %s cannot be decrypted (was ENCRYPTION_KEY changed?): enter it again: %v", k, err)
				plain = ""
			}
			v = plain
		}
		out[k] = v
	}
	return out, rows.Err()
}
