// Package handlers — OEE alert rules.
//
// Permette all'admin di definire regole "OEE Linea A < 70% per 60 min →
// avviso warning via email/Telegram". Valutate dal cron worker ogni 5
// minuti su oee_history (bucket=hour).
//
// Anti-spam: una regola scatta una sola volta finché resta violata. Solo
// quando la condizione "si ripiega" (last_state diventa 'normal'), un
// nuovo trigger può fare scattare un altro alert.
//
// La notifica usa il Dispatcher esistente (internal/notifications/notifier.go)
// — la regola sintetizza un Event con Severity + Description e lo passa al
// dispatcher, che applica i filtri solo-sopra-soglia / rate limit / fuori
// maintenance. Niente nuovo channel da implementare.
package handlers

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/notifications"
)

// AlertsHandler espone CRUD regole + evaluator (chiamato dal cron).
type AlertsHandler struct {
	db         *sql.DB
	dispatcher *notifications.Dispatcher
}

func NewAlertsHandler(db *sql.DB, dispatcher *notifications.Dispatcher) *AlertsHandler {
	return &AlertsHandler{db: db, dispatcher: dispatcher}
}

// AlertRule è la row della tabella oee_alert_rules.
type AlertRule struct {
	ID               int        `json:"id"`
	OrgID            *int       `json:"org_id,omitempty"`
	ProfileID        *int       `json:"profile_id,omitempty"`
	Name             string     `json:"name"`
	Metric           string     `json:"metric"`
	Op               string     `json:"op"`
	Threshold        float64    `json:"threshold"`
	SustainedMinutes int        `json:"sustained_minutes"`
	Severity         string     `json:"severity"`
	Enabled          bool       `json:"enabled"`
	LastNotifiedAt   *time.Time `json:"last_notified_at,omitempty"`
	LastState        string     `json:"last_state"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// AlertRuleRequest è il body di POST/PUT.
type AlertRuleRequest struct {
	ProfileID        *int    `json:"profile_id,omitempty"`
	Name             string  `json:"name" binding:"required"`
	Metric           string  `json:"metric" binding:"required"`
	Op               string  `json:"op" binding:"required"`
	Threshold        float64 `json:"threshold"`
	SustainedMinutes int     `json:"sustained_minutes"`
	Severity         string  `json:"severity" binding:"required"`
	Enabled          *bool   `json:"enabled,omitempty"`
}

const alertRuleColumns = `id, org_id, profile_id, name, metric, op, threshold, sustained_minutes,
	severity, enabled, last_notified_at, last_state, created_at, updated_at`

func scanAlertRule(sc interface{ Scan(...interface{}) error }) (AlertRule, error) {
	var r AlertRule
	err := sc.Scan(
		&r.ID, &r.OrgID, &r.ProfileID, &r.Name, &r.Metric, &r.Op, &r.Threshold,
		&r.SustainedMinutes, &r.Severity, &r.Enabled,
		&r.LastNotifiedAt, &r.LastState, &r.CreatedAt, &r.UpdatedAt,
	)
	return r, err
}

// List GET /api/oee/alert-rules — the caller's organization's rules (every
// organization's for the global administrator with none selected).
func (h *AlertsHandler) List(c *gin.Context) {
	rows, err := h.db.QueryContext(c.Request.Context(), `
		SELECT `+alertRuleColumns+`
		FROM oee_alert_rules
		WHERE ($1::int IS NULL OR org_id = $1)
		ORDER BY profile_id NULLS FIRST, id`, oeeOrg(c))
	if err != nil {
		oeeFailed(c, "OEE alert rules", err)
		return
	}
	defer func() { _ = rows.Close() }()
	out := []AlertRule{}
	for rows.Next() {
		r, err := scanAlertRule(rows)
		if err != nil {
			oeeFailed(c, "OEE alert rules", err)
			return
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		oeeFailed(c, "OEE alert rules", err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// ruleOrg is the organization a rule on profileID belongs to: the profile's,
// which must be visible to the caller, or for a factory rule (no profile)
// the caller's own. A global administrator with no organization selected
// cannot make a factory rule: it would have no rollup to watch. On false
// the response is written.
func (h *AlertsHandler) ruleOrg(c *gin.Context, profileID *int) (int, bool) {
	if profileID != nil {
		var org int
		if err := h.db.QueryRowContext(c.Request.Context(),
			`SELECT org_id FROM oee_profiles WHERE id = $1 AND ($2::int IS NULL OR org_id = $2)`,
			*profileID, middleware.GetOrgFilterForQuery(c)).Scan(&org); err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "profile not found"})
			return 0, false
		}
		return org, true
	}
	org := oeeOrg(c)
	if org == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "organization context required for a factory rule"})
		return 0, false
	}
	return *org, true
}

// CreateAlertRule POST /api/oee/alert-rules
func (h *AlertsHandler) Create(c *gin.Context) {
	var req AlertRuleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := validateAlertRule(req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.SustainedMinutes < 60 {
		req.SustainedMinutes = 60
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	org, ok := h.ruleOrg(c, req.ProfileID)
	if !ok {
		return
	}
	var id int
	err := h.db.QueryRowContext(c.Request.Context(), `
		INSERT INTO oee_alert_rules
			(org_id, profile_id, name, metric, op, threshold, sustained_minutes, severity, enabled)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`,
		org, req.ProfileID, req.Name, req.Metric, req.Op, req.Threshold,
		req.SustainedMinutes, req.Severity, enabled,
	).Scan(&id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	rule, _ := h.loadRule(c, id, nil)
	c.JSON(http.StatusCreated, rule)
}

// UpdateAlertRule PUT /api/oee/alert-rules/:id — only a rule of the
// caller's organization, and only onto a profile the caller can see.
func (h *AlertsHandler) Update(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	var req AlertRuleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := validateAlertRule(req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.SustainedMinutes < 60 {
		req.SustainedMinutes = 60
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	callerOrg := oeeOrg(c)
	if _, err = h.loadRule(c, id, callerOrg); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	org, ok := h.ruleOrg(c, req.ProfileID)
	if !ok {
		return
	}
	res, err := h.db.ExecContext(c.Request.Context(), `
		UPDATE oee_alert_rules SET
			org_id=$2, profile_id=$3, name=$4, metric=$5, op=$6, threshold=$7,
			sustained_minutes=$8, severity=$9, enabled=$10, updated_at=NOW()
		WHERE id=$1 AND ($11::int IS NULL OR org_id=$11)`,
		id, org, req.ProfileID, req.Name, req.Metric, req.Op, req.Threshold,
		req.SustainedMinutes, req.Severity, enabled, callerOrg,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	rule, err := h.loadRule(c, id, nil)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	c.JSON(http.StatusOK, rule)
}

// DeleteAlertRule DELETE /api/oee/alert-rules/:id — a rule of another
// organization is not found (it was deleted, whoever it belonged to).
func (h *AlertsHandler) Delete(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	res, err := h.db.ExecContext(c.Request.Context(),
		`DELETE FROM oee_alert_rules WHERE id=$1 AND ($2::int IS NULL OR org_id=$2)`, id, oeeOrg(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	c.Status(http.StatusNoContent)
}

// loadRule reads a rule of org (nil: of any organization).
func (h *AlertsHandler) loadRule(c *gin.Context, id int, org *int) (AlertRule, error) {
	return scanAlertRule(h.db.QueryRowContext(c.Request.Context(), `
		SELECT `+alertRuleColumns+`
		FROM oee_alert_rules WHERE id = $1 AND ($2::int IS NULL OR org_id = $2)`, id, org))
}

func validateAlertRule(r AlertRuleRequest) error {
	switch r.Metric {
	case "oee", "availability", "performance", "quality":
	default:
		return errMsg("metric must be oee|availability|performance|quality")
	}
	if r.Op != "<" && r.Op != ">" {
		return errMsg("op must be < or >")
	}
	if r.Threshold < 0 || r.Threshold > 100 {
		return errMsg("threshold must be 0-100")
	}
	switch r.Severity {
	case "info", "warning", "critical":
	default:
		return errMsg("severity must be info|warning|critical")
	}
	return nil
}

// ── Evaluator (chiamato dal cron ogni 5 minuti) ─────────────────────────

// alertRuleNow is a rule to be evaluated.
type alertRuleNow struct {
	id, sustainedMin                      int
	orgID, profileID                      *int
	name, metric, op, severity, lastState string
	threshold                             float64
	lastNotified                          *time.Time
}

// hours is how many hours in a row have to be beyond the threshold.
func (r *alertRuleNow) hours() int { return max(1, (r.sustainedMin+59)/60) }

// EvaluateAlertRules checks every enabled rule against the last planned hours
// of the OEE history (hours without a shift are not in it). All of them
// beyond the threshold: the rule is violated and notified, again every two
// hours for as long as it lasts. A single one that is not beyond ends it.
//
// Nothing is decided, and the rule stays as it is, when an hour's figure is
// not known, and when the hour that just ended is not in the history: a line
// off shift since Friday is not notified all weekend long.
func EvaluateAlertRules(ctx context.Context, db *sql.DB, dispatcher *notifications.Dispatcher, now time.Time) error {
	if dispatcher == nil {
		return nil
	}
	rules, err := enabledAlertRules(ctx, db)
	if err != nil {
		return err
	}
	// Rules of organizations that switched OEE off are not evaluated.
	off := modules.OrgsWithout(ctx, db, modules.OEE)
	var failed error
	for i := range rules {
		r := &rules[i]
		if r.orgID != nil && off[*r.orgID] {
			continue
		}
		if err := r.evaluate(ctx, db, dispatcher, now); err != nil && failed == nil {
			failed = fmt.Errorf("rule %d: %w", r.id, err)
		}
	}
	return failed
}

func enabledAlertRules(ctx context.Context, db *sql.DB) ([]alertRuleNow, error) {
	// A rule is its organization's, one on a profile the profile's.
	rows, err := db.QueryContext(ctx, `
		SELECT r.id, COALESCE(r.org_id, p.org_id), r.profile_id, r.name, r.metric, r.op,
			r.threshold, r.sustained_minutes, r.severity, r.last_notified_at, r.last_state
		FROM oee_alert_rules r
		LEFT JOIN oee_profiles p ON p.id = r.profile_id
		WHERE r.enabled = true`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []alertRuleNow
	for rows.Next() {
		var r alertRuleNow
		if err := rows.Scan(
			&r.id, &r.orgID, &r.profileID, &r.name, &r.metric, &r.op, &r.threshold,
			&r.sustainedMin, &r.severity, &r.lastNotified, &r.lastState,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// judge says whether the rule is violated, and the figure of the last hour;
// ok is false when it cannot be told.
func (r *alertRuleNow) judge(ctx context.Context, db *sql.DB, now time.Time) (violated bool, last float64, ok bool, err error) {
	rows, err := db.QueryContext(ctx, `
		SELECT oee, availability, performance, quality, COALESCE(bucket_end, bucket_start + INTERVAL '1 hour')
		FROM oee_history
		WHERE bucket_size = 'hour' AND profile_id IS NOT DISTINCT FROM $1::int
		  AND ($1::int IS NOT NULL OR org_id IS NOT DISTINCT FROM $2::int)
		ORDER BY bucket_start DESC LIMIT $3`, r.profileID, r.orgID, r.hours())
	if err != nil {
		return false, 0, false, err
	}
	defer func() { _ = rows.Close() }()
	n := 0
	violated, ok = true, true
	for rows.Next() {
		var o, a, p, q *float64
		var end time.Time
		if err := rows.Scan(&o, &a, &p, &q, &end); err != nil {
			return false, 0, false, err
		}
		v := pickMetric(o, a, p, q, r.metric)
		// An hour is written when one ends in UTC: half an hour later where
		// the clocks are half an hour off.
		if v == nil || n == 0 && now.Sub(end) > 95*time.Minute {
			ok = false
			break
		}
		if n == 0 {
			last = *v
		}
		n++
		violated = violated && evalCondition(*v, r.op, r.threshold)
	}
	if err := rows.Err(); err != nil {
		return false, 0, false, err
	}
	// Fewer hours than it takes are not a violation yet.
	return violated && n == r.hours(), last, ok && n > 0, nil
}

func (r *alertRuleNow) evaluate(ctx context.Context, db *sql.DB, dispatcher *notifications.Dispatcher, now time.Time) error {
	violated, last, ok, err := r.judge(ctx, db, now)
	if err != nil || !ok {
		return err
	}
	if !violated {
		if r.lastState != "violating" {
			return nil
		}
		// Back to normal: noted, not notified.
		_, err = db.ExecContext(ctx, `UPDATE oee_alert_rules SET last_state = 'normal', updated_at = NOW() WHERE id = $1`, r.id)
		return err
	}
	if r.lastNotified != nil && now.Sub(*r.lastNotified) < 2*time.Hour {
		return nil
	}
	line := "Fabbrica (tutte le linee)"
	if r.profileID != nil {
		if err := db.QueryRowContext(ctx, `SELECT name FROM oee_profiles WHERE id = $1`, *r.profileID).Scan(&line); err != nil {
			return err
		}
	}
	dispatcher.Dispatch(notifications.Event{
		AlarmID:   0, // no row in alarm_events
		TagAlias:  "OEE/" + r.metric,
		Severity:  r.severity,
		Status:    "ACTIVE",
		Threshold: r.threshold,
		Value:     last,
		Description: fmt.Sprintf("Regola \"%s\": %s di %s %s %.1f%% per %d min (ultima ora: %.1f%%)",
			r.name, r.metric, line, r.op, r.threshold, r.sustainedMin, last),
		OccurredAt: now,
		OrgID:      idOrZero(r.orgID),
	})
	_, err = db.ExecContext(ctx, `UPDATE oee_alert_rules
		SET last_notified_at = $2, last_state = 'violating', updated_at = NOW() WHERE id = $1`, r.id, now)
	return err
}

// idOrZero is an id that may not be set: 0 is none, or the platform's.
func idOrZero(id *int) int {
	if id == nil {
		return 0
	}
	return *id
}

func pickMetric(o, a, p, q *float64, name string) *float64 {
	switch name {
	case "availability":
		return a
	case "performance":
		return p
	case "quality":
		return q
	default:
		return o
	}
}

func evalCondition(v float64, op string, threshold float64) bool {
	if op == "<" {
		return v < threshold
	}
	return v > threshold
}
