package push

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
)

// MaxDevicesPerUser bounds the subscriptions one user keeps.
const MaxDevicesPerUser = 20

// Service owns the key pair, the subscriptions and the sending.
type Service struct {
	db     *sql.DB
	keys   *VAPID
	reason string // why push is off, when keys is nil

	// client sends the pushes: a timeout, and no redirect followed (an
	// endpoint is a URL a browser gave us; a redirect could point anywhere).
	client  webpush.HTTPClient
	subject string
	now     func() time.Time
}

// NewService loads (or generates) the key pair. Without ENCRYPTION_KEY, or
// with keys that cannot be read, it returns a Service that is off and says
// why: subscribing answers that, and the alarm channel stays silent.
func NewService(ctx context.Context, db *sql.DB) *Service {
	s := newService(db, nil)
	keys, err := EnsureVAPID(ctx, db)
	if err != nil {
		s.reason = err.Error()
		log.Printf("[PUSH] %v", err)
		return s
	}
	s.keys = keys
	return s
}

// NewServiceWithKeys is for tests and tools that bring their own pair.
func NewServiceWithKeys(db *sql.DB, keys *VAPID, client webpush.HTTPClient) *Service {
	return newService(db, keys, client)
}

func newService(db *sql.DB, keys *VAPID, client ...webpush.HTTPClient) *Service {
	s := &Service{db: db, keys: keys, subject: Subject(), now: time.Now}
	if len(client) > 0 && client[0] != nil {
		s.client = client[0]
	} else {
		s.client = &http.Client{
			Timeout:       15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	return s
}

// Enabled says whether pushes can be sent.
func (s *Service) Enabled() bool { return s != nil && s.keys != nil }

// DisabledReason is why push is off ("" when it is on).
func (s *Service) DisabledReason() string {
	if s == nil {
		return "Web Push is not available"
	}
	return s.reason
}

// PublicKey is the applicationServerKey browsers subscribe with.
func (s *Service) PublicKey() string {
	if !s.Enabled() {
		return ""
	}
	return s.keys.Public
}

// StoredSubscription is a subscription as the user's device list shows it.
type StoredSubscription struct {
	ID            int64      `json:"id"`
	Endpoint      string     `json:"endpoint"`
	DeviceName    string     `json:"device_name"`
	UserAgent     string     `json:"user_agent"`
	CreatedAt     time.Time  `json:"created_at"`
	LastSuccessAt *time.Time `json:"last_success_at,omitempty"`
	LastError     string     `json:"last_error,omitempty"`
	LastErrorAt   *time.Time `json:"last_error_at,omitempty"`

	p256dh, auth string
	userID       int
}

// ErrTooManyDevices is returned when a user already has MaxDevicesPerUser.
var ErrTooManyDevices = fmt.Errorf("at most %d devices per user: remove one first", MaxDevicesPerUser)

// Subscribe stores (or refreshes) a device of a user. A known endpoint is
// moved to this user: a phone that signs in as somebody else must stop
// receiving the previous user's alarms.
func (s *Service) Subscribe(ctx context.Context, userID int, sub *Subscription) (int64, error) {
	if err := sub.Validate(); err != nil {
		return 0, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	// Serialize a user's subscribes so the device limit holds.
	if _, err := tx.ExecContext(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, userID); err != nil {
		return 0, err
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM push_subscriptions WHERE user_id = $1 AND endpoint <> $2`,
		userID, sub.Endpoint).Scan(&n); err != nil {
		return 0, err
	}
	if n >= MaxDevicesPerUser {
		return 0, ErrTooManyDevices
	}
	var id int64
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO push_subscriptions (user_id, endpoint, p256dh, auth, device_name, user_agent)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (endpoint) DO UPDATE SET user_id = EXCLUDED.user_id, p256dh = EXCLUDED.p256dh,
			auth = EXCLUDED.auth, user_agent = EXCLUDED.user_agent,
			device_name = COALESCE(NULLIF(EXCLUDED.device_name, ''), push_subscriptions.device_name),
			last_error = '', last_error_at = NULL
		RETURNING id`, userID, sub.Endpoint, sub.P256dh, sub.Auth, sub.DeviceName, sub.UserAgent).Scan(&id); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// List gives a user's devices.
func (s *Service) List(ctx context.Context, userID int) ([]StoredSubscription, error) {
	return s.query(ctx, `WHERE ps.user_id = $1 ORDER BY ps.created_at`, userID)
}

// Unsubscribe removes one of the user's devices, by id. Another user's id
// is not found.
func (s *Service) Unsubscribe(ctx context.Context, userID int, id int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// UnsubscribeEndpoint removes the user's subscription with this endpoint
// (the device signing out).
func (s *Service) UnsubscribeEndpoint(ctx context.Context, userID int, endpoint string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE endpoint = $1 AND user_id = $2`,
		strings.TrimSpace(endpoint), userID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// GetPreferences gives the user's preferences, the defaults when unsaved.
func (s *Service) GetPreferences(ctx context.Context, userID int) (Preferences, error) {
	p := DefaultPreferences()
	err := s.db.QueryRowContext(ctx, `SELECT enabled, min_severity, include_cleared, quiet_enabled, quiet_start,
		quiet_end, quiet_allow_critical, timezone FROM push_preferences WHERE user_id = $1`, userID).
		Scan(&p.Enabled, &p.MinSeverity, &p.IncludeCleared, &p.QuietEnabled, &p.QuietStart, &p.QuietEnd,
			&p.QuietAllowCritical, &p.Timezone)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultPreferences(), nil
	}
	return p, err
}

// SetPreferences validates and stores the user's preferences.
func (s *Service) SetPreferences(ctx context.Context, userID int, p *Preferences) (Preferences, error) {
	if err := p.Validate(); err != nil {
		return *p, err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO push_preferences (user_id, enabled, min_severity, include_cleared, quiet_enabled, quiet_start,
			quiet_end, quiet_allow_critical, timezone, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NOW())
		ON CONFLICT (user_id) DO UPDATE SET enabled = EXCLUDED.enabled, min_severity = EXCLUDED.min_severity,
			include_cleared = EXCLUDED.include_cleared, quiet_enabled = EXCLUDED.quiet_enabled,
			quiet_start = EXCLUDED.quiet_start, quiet_end = EXCLUDED.quiet_end,
			quiet_allow_critical = EXCLUDED.quiet_allow_critical, timezone = EXCLUDED.timezone, updated_at = NOW()`,
		userID, p.Enabled, p.MinSeverity, p.IncludeCleared, p.QuietEnabled, p.QuietStart, p.QuietEnd,
		p.QuietAllowCritical, p.Timezone)
	return *p, err
}

// Result is what one push gave.
type Result struct {
	SubscriptionID int64  `json:"subscription_id"`
	Status         int    `json:"status"`
	OK             bool   `json:"ok"`
	Removed        bool   `json:"removed,omitempty"`
	Error          string `json:"error,omitempty"`
}

// Report sums a delivery.
type Report struct {
	Recipients int `json:"recipients"`
	Sent       int `json:"sent"`
	Failed     int `json:"failed"`
	Removed    int `json:"removed"`
	Skipped    int `json:"skipped"`
}

// recipientsQuery: the subscriptions of the users who may see an
// organization's alarms — its own users and the global administrators, who
// see every organization — with their preferences. Organization 0 is the
// platform itself (a gateway or the database in trouble): global
// administrators only. A user limited to some sites or areas gets the alarms
// raised there ($2 is the alarm; internal/plantscope has the same rule for the
// pages), and nothing that is about no place at all.
const recipientsQuery = `
	SELECT ps.id, ps.user_id, ps.endpoint, ps.p256dh, ps.auth, ps.device_name, ps.user_agent, ps.created_at,
		ps.last_success_at, ps.last_error, ps.last_error_at,
		COALESCE(pp.enabled, TRUE), COALESCE(pp.min_severity, 'warning'), COALESCE(pp.include_cleared, FALSE),
		COALESCE(pp.quiet_enabled, FALSE), COALESCE(pp.quiet_start, '22:00'), COALESCE(pp.quiet_end, '07:00'),
		COALESCE(pp.quiet_allow_critical, TRUE), COALESCE(pp.timezone, '')
	FROM push_subscriptions ps
	JOIN users u ON u.id = ps.user_id
	LEFT JOIN push_preferences pp ON pp.user_id = u.id
	LEFT JOIN LATERAL (SELECT g.area_id, a.site_id FROM alarm_events e JOIN tags t ON t.id = e.tag_id
		JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id WHERE e.id = $2) at ON TRUE
	WHERE (u.org_id IS NULL AND u.role = 'admin') OR (u.org_id = $1 AND $1 > 0
		AND (NOT EXISTS (SELECT 1 FROM user_sites x WHERE x.user_id = u.id)
			OR at.site_id IN (SELECT x.site_id FROM user_sites x WHERE x.user_id = u.id))
		AND (NOT EXISTS (SELECT 1 FROM user_areas x WHERE x.user_id = u.id)
			OR at.area_id IN (SELECT x.area_id FROM user_areas x WHERE x.user_id = u.id)))
	ORDER BY ps.id`

type recipient struct {
	sub   StoredSubscription
	prefs Preferences
}

// Deliver pushes an alert to every device of the users of its organization
// whose preferences let it through. Subscriptions the push service says are
// gone (404, 410) are deleted.
func (s *Service) Deliver(ctx context.Context, a *Alert) (Report, error) {
	var rep Report
	if !s.Enabled() {
		return rep, errors.New(s.DisabledReason())
	}
	org := a.OrgID
	if org == 0 && a.AlarmID > 0 {
		org = s.alarmOrg(ctx, a.AlarmID)
	}
	rows, err := s.db.QueryContext(ctx, recipientsQuery, org, a.AlarmID)
	if err != nil {
		return rep, fmt.Errorf("push: reading the recipients: %w", err)
	}
	var list []recipient
	for rows.Next() {
		var r recipient
		var lastOK, lastErrAt sql.NullTime
		if err := rows.Scan(&r.sub.ID, &r.sub.userID, &r.sub.Endpoint, &r.sub.p256dh, &r.sub.auth, &r.sub.DeviceName,
			&r.sub.UserAgent, &r.sub.CreatedAt, &lastOK, &r.sub.LastError, &lastErrAt,
			&r.prefs.Enabled, &r.prefs.MinSeverity, &r.prefs.IncludeCleared, &r.prefs.QuietEnabled,
			&r.prefs.QuietStart, &r.prefs.QuietEnd, &r.prefs.QuietAllowCritical, &r.prefs.Timezone); err != nil {
			_ = rows.Close()
			return rep, fmt.Errorf("push: reading the recipients: %w", err)
		}
		list = append(list, r)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return rep, err
	}
	// Quiet hours are those of the moment the push goes out.
	only := map[int]bool{}
	for _, id := range a.UserIDs {
		only[id] = true
	}
	var targets []StoredSubscription
	for i := range list {
		r := &list[i]
		if len(only) > 0 {
			// An escalation names its users: their devices, and nobody else's.
			if only[r.sub.userID] {
				targets = append(targets, r.sub)
			}
			continue
		}
		if !r.prefs.Allows(a.Severity, a.Status, s.now()) {
			rep.Skipped++
			continue
		}
		targets = append(targets, r.sub)
	}
	rep.Recipients = len(targets)
	payload := NewPayload(a)
	for _, res := range s.sendAll(ctx, targets, &payload, Urgency(a.Severity)) {
		switch {
		case res.OK:
			rep.Sent++
		default:
			rep.Failed++
		}
		if res.Removed {
			rep.Removed++
		}
	}
	return rep, nil
}

// SendTest pushes a test message to one user's devices (or to one of them),
// whatever their preferences: the button that checks a phone receives.
func (s *Service) SendTest(ctx context.Context, userID int, id int64) ([]Result, error) {
	if !s.Enabled() {
		return nil, errors.New(s.DisabledReason())
	}
	subs, err := s.query(ctx, `WHERE ps.user_id = $1 AND ($2 = 0 OR ps.id = $2) ORDER BY ps.id`, userID, id)
	if err != nil {
		return nil, err
	}
	p := Payload{Title: "OpenEdge", Body: "Test notification / Notifica di prova", Tag: "openedge-test",
		URL: "/m", Severity: "info", Status: "ACTIVE", TS: s.now().UnixMilli(), Test: true}
	return s.sendAll(ctx, subs, &p, "normal"), nil
}

func (s *Service) query(ctx context.Context, where string, args ...interface{}) ([]StoredSubscription, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT ps.id, ps.user_id, ps.endpoint, ps.p256dh, ps.auth, ps.device_name,
		ps.user_agent, ps.created_at, ps.last_success_at, ps.last_error, ps.last_error_at
		FROM push_subscriptions ps `+where, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []StoredSubscription{}
	for rows.Next() {
		var x StoredSubscription
		var lastOK, lastErrAt sql.NullTime
		if err := rows.Scan(&x.ID, &x.userID, &x.Endpoint, &x.p256dh, &x.auth, &x.DeviceName, &x.UserAgent,
			&x.CreatedAt, &lastOK, &x.LastError, &lastErrAt); err != nil {
			return nil, err
		}
		if lastOK.Valid {
			x.LastSuccessAt = &lastOK.Time
		}
		if lastErrAt.Valid {
			x.LastErrorAt = &lastErrAt.Time
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// alarmOrg finds the organization of an alarm_events row: its tag's site's
// (gateways have no org_id of their own).
func (s *Service) alarmOrg(ctx context.Context, alarmID int) int {
	var org int
	if err := s.db.QueryRowContext(ctx, `SELECT s.org_id FROM alarm_events e JOIN tags t ON t.id = e.tag_id
		JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE e.id = $1`, alarmID).Scan(&org); err != nil {
		// Unknown: nobody but the global administrators gets it.
		return 0
	}
	return org
}

// sendConcurrency bounds the pushes in flight for one event.
const sendConcurrency = 8

func (s *Service) sendAll(ctx context.Context, subs []StoredSubscription, p *Payload, urgency string) []Result {
	body, err := p.Encode()
	out := make([]Result, len(subs))
	if err != nil {
		for i := range subs {
			out[i] = Result{SubscriptionID: subs[i].ID, Error: err.Error()}
		}
		return out
	}
	// The library pads the message where it lies when there is room after it:
	// with none left, each sending pads a copy of its own.
	body = slices.Clip(body)
	sem := make(chan struct{}, sendConcurrency)
	var wg sync.WaitGroup
	for i := range subs {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int) {
			defer func() { <-sem; wg.Done() }()
			out[i] = Result{SubscriptionID: subs[i].ID, Error: "internal error"}
			bg.Guard("push", func() { out[i] = s.sendOne(ctx, &subs[i], body, p.Topic(), urgency) })
		}(i)
	}
	wg.Wait()
	return out
}

// pushTTL is how long a push service keeps a message for a device that is
// offline: an alarm older than this is better read in the app.
const pushTTL = 12 * 3600

func (s *Service) sendOne(ctx context.Context, sub *StoredSubscription, body []byte, topic, urgency string) Result {
	res := Result{SubscriptionID: sub.ID}
	// A subscription stored before the allow-list changed is not sent to.
	if err := EndpointAllowed(sub.Endpoint); err != nil {
		res.Error = err.Error()
		s.recordError(ctx, sub.ID, res.Error)
		return res
	}
	resp, err := webpush.SendNotificationWithContext(ctx, body, &webpush.Subscription{
		Endpoint: sub.Endpoint, Keys: webpush.Keys{P256dh: sub.p256dh, Auth: sub.auth},
	}, &webpush.Options{
		HTTPClient: s.client, Subscriber: s.subject, Topic: topic, TTL: pushTTL,
		Urgency: webpush.Urgency(urgency), VAPIDPublicKey: s.keys.Public, VAPIDPrivateKey: s.keys.Private,
		VapidExpiration: s.now().Add(12 * time.Hour),
	})
	if err != nil {
		res.Error = err.Error()
		s.recordError(ctx, sub.ID, res.Error)
		return res
	}
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	_ = resp.Body.Close()
	res.Status = resp.StatusCode
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		res.OK = true
		_, _ = s.db.ExecContext(ctx, `UPDATE push_subscriptions SET last_success_at = NOW(), last_error = '',
			last_error_at = NULL WHERE id = $1`, sub.ID)
	case resp.StatusCode == http.StatusGone || resp.StatusCode == http.StatusNotFound:
		// The browser dropped the subscription (app uninstalled, permission
		// revoked, expired): it will never work again.
		res.Removed = true
		res.Error = "subscription expired"
		_, _ = s.db.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE id = $1`, sub.ID)
		log.Printf("[PUSH] subscription %d expired (%d): removed", sub.ID, resp.StatusCode)
	default:
		res.Error = fmt.Sprintf("push service answered %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
		s.recordError(ctx, sub.ID, res.Error)
	}
	return res
}

func (s *Service) recordError(ctx context.Context, id int64, msg string) {
	_, _ = s.db.ExecContext(ctx, `UPDATE push_subscriptions SET last_error = $2, last_error_at = NOW() WHERE id = $1`,
		id, clip(msg, 300))
}
