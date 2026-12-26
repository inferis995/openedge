package handlers

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/golang-jwt/jwt/v5"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"
	alarmengine "github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
)

type AlarmHandler struct {
	db         *sql.DB
	mqttClient MQTTClient
}

func NewAlarmHandler(db *sql.DB, mqttClient MQTTClient) *AlarmHandler {
	return &AlarmHandler{
		db:         db,
		mqttClient: mqttClient,
	}
}

// GetTagAlarmConfig returns the alarm configuration for a specific tag
// @Summary Get tag alarm configuration
// @Description Returns the array of alarm definitions configured for the given tag
// @Tags alarms
// @Produce json
// @Param id path int true "Tag ID"
// @Success 200 {array} models.AlarmDefinition
// @Failure 500 {object} map[string]string
// @Router /api/tags/{id}/alarms [get]
func (h *AlarmHandler) GetTagAlarmConfig(c *gin.Context) {
	tagID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid tag ID"})
		return
	}

	// Multi-tenant isolation: a non-global user may only read alarm config for
	// tags that belong to their own organization.
	if !middleware.IsGlobalAdmin(c) {
		orgFilter := middleware.GetOrgFilterForQuery(c)
		if orgFilter == nil || *orgFilter == -1 {
			c.JSON(http.StatusForbidden, gin.H{"error": "Unable to determine organization"})
			return
		}
		var validTag int
		err := h.db.QueryRow(`
			SELECT t.id
			FROM tags t
			JOIN gateways g ON t.gateway_id = g.id
			JOIN areas a ON g.area_id = a.id
			JOIN sites s ON a.site_id = s.id
			WHERE t.id = $1 AND s.org_id = $2
		`, tagID, *orgFilter).Scan(&validTag)
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Tag not found or not in organization"})
			return
		}
	}

	rows, err := h.db.Query(`
		SELECT id, tag_id, alarm_type, threshold, deadband, delay_seconds, severity, message, enabled, created_at, updated_at,
		       priority, cause, consequence, corrective_action, response_time_s, ack_comment_required,
		       escalation_policy_id, suppress_when_not_running, suppress_rule_id
		FROM alarm_definitions
		WHERE tag_id = $1
		ORDER BY id ASC
	`, tagID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to query alarms"})
		return
	}
	defer rows.Close()

	var alarms []models.AlarmDefinition
	for rows.Next() {
		var a models.AlarmDefinition
		if err := rows.Scan(
			&a.ID, &a.TagID, &a.AlarmType, &a.Threshold, &a.Deadband, &a.DelaySeconds,
			&a.Severity, &a.Message, &a.Enabled, &a.CreatedAt, &a.UpdatedAt,
			&a.Priority, &a.Cause, &a.Consequence, &a.CorrectiveAction, &a.ResponseTimeS, &a.AckCommentRequired,
			&a.EscalationPolicyID, &a.SuppressWhenNotRunning, &a.SuppressRuleID,
		); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to scan alarm definition"})
			return
		}
		alarms = append(alarms, a)
	}
	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Query iteration error"})
		return
	}

	// Ensure we return an empty array instead of null
	if alarms == nil {
		alarms = []models.AlarmDefinition{}
	}

	c.JSON(http.StatusOK, alarms)
}

// SaveTagAlarmConfig replaces all alarm configurations for a tag
// @Summary Save tag alarm configuration
// @Description Overwrites the alarm definitions for the given tag
// @Tags alarms
// @Accept json
// @Produce json
// @Param id path int true "Tag ID"
// @Param alarms body []models.AlarmDefinition true "List of alarm definitions"
// @Success 200 {object} map[string]string
// @Failure 400 {object} map[string]string
// GetGatewayAlarmCounts returns the number of alarm definitions for each tag in a gateway
// @Summary Get gateway alarm counts
// @Description Returns a map of tag ID to alarm definition count
// @Tags alarms
// @Produce json
// @Param id path int true "Gateway ID"
// @Success 200 {object} map[string]int
// @Failure 401 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Router /api/gateways/{id}/alarms/count [get]
func (h *AlarmHandler) GetGatewayAlarmCounts(c *gin.Context) {
	gatewayIDStr := c.Param("id")
	gatewayID, err := strconv.Atoi(gatewayIDStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid gateway ID"})
		return
	}

	// Use the middleware helper for organization filtering
	orgFilter := middleware.GetOrgFilterForQuery(c)

	// Double-check gateway belongs to the org (or exists for global admin)
	var validGateway int
	var checkErr error

	if orgFilter == nil {
		// Global admin - just check gateway exists
		checkErr = h.db.QueryRow(`SELECT id FROM gateways WHERE id = $1`, gatewayID).Scan(&validGateway)
	} else {
		// Regular user - verify gateway belongs to their org
		checkErr = h.db.QueryRow(`
			SELECT g.id
			FROM gateways g
			JOIN areas a ON g.area_id = a.id
			JOIN sites s ON a.site_id = s.id
			WHERE g.id = $1 AND s.org_id = $2
		`, gatewayID, *orgFilter).Scan(&validGateway)
	}

	if checkErr != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Gateway not found or access denied"})
		return
	}

	rows, err := h.db.Query(`
		SELECT t.id, COUNT(a.id)
		FROM tags t
		JOIN alarm_definitions a ON t.id = a.tag_id
		WHERE t.gateway_id = $1
		GROUP BY t.id
	`, gatewayID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count alarms"})
		return
	}
	defer rows.Close()

	countsInt := make(map[int]int)
	for rows.Next() {
		var tagID, count int
		if err := rows.Scan(&tagID, &count); err == nil {
			countsInt[tagID] = count
		}
	}
	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count alarms"})
		return
	}

	c.JSON(http.StatusOK, countsInt)
}

// GetAllAlarmCounts returns the number of alarm definitions for all tags in an organization
// @Summary Get all alarm counts
// @Description Returns a map of tag ID to alarm definition count for the organization
// @Tags alarms
// @Produce json
// @Success 200 {object} map[string]int
// @Failure 401 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Router /api/alarms/count/all [get]
func (h *AlarmHandler) GetAllAlarmCounts(c *gin.Context) {
	// Use the middleware helper for organization filtering
	orgFilter := middleware.GetOrgFilterForQuery(c)

	var rows *sql.Rows
	var err error

	if orgFilter == nil {
		// Global admin - get all alarms across all organizations
		rows, err = h.db.Query(`
			SELECT t.id, COUNT(a.id)
			FROM tags t
			JOIN alarm_definitions a ON t.id = a.tag_id
			GROUP BY t.id
		`)
	} else {
		// Regular user - filter by their organization
		rows, err = h.db.Query(`
			SELECT t.id, COUNT(a.id)
			FROM tags t
			JOIN gateways g ON t.gateway_id = g.id
			JOIN areas ar ON g.area_id = ar.id
			JOIN sites s ON ar.site_id = s.id
			JOIN alarm_definitions a ON t.id = a.tag_id
			WHERE s.org_id = $1 AND `+plantscope.From(c).Areas("ar.id")+`
			GROUP BY t.id
		`, *orgFilter)
	}

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count alarms"})
		return
	}
	defer rows.Close()

	countsInt := make(map[int]int)
	for rows.Next() {
		var tagID, count int
		if err := rows.Scan(&tagID, &count); err == nil {
			countsInt[tagID] = count
		}
	}
	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count alarms"})
		return
	}

	c.JSON(http.StatusOK, countsInt)
}

// SaveTagAlarmConfig replaces the alarm configuration for a specific tag
// @Summary Save tag alarm configuration
// @Description Updates the alarm rules for a given tag
// @Tags alarms
// @Accept json
// @Produce json
// @Param id path int true "Tag ID"
// @Param alarms body []models.AlarmDefinition true "Alarm Definitions"
// @Success 200 {object} map[string]string
// @Failure 400 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Router /api/tags/{id}/alarms [put]
func (h *AlarmHandler) SaveTagAlarmConfig(c *gin.Context) {
	tagID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid tag ID"})
		return
	}

	// Check if user is global admin
	isGlobalAdmin := middleware.IsGlobalAdmin(c)

	// For regular users, verify tag belongs to their org
	if !isGlobalAdmin {
		orgFilter := middleware.GetOrgFilterForQuery(c)
		if orgFilter == nil || *orgFilter == -1 {
			c.JSON(http.StatusForbidden, gin.H{"error": "Unable to determine organization"})
			return
		}

		// Verify tag belongs to org
		var validTag int
		err := h.db.QueryRow(`
			SELECT t.id
			FROM tags t
			JOIN gateways g ON t.gateway_id = g.id
			JOIN areas a ON g.area_id = a.id
			JOIN sites s ON a.site_id = s.id
			WHERE t.id = $1 AND s.org_id = $2
		`, tagID, *orgFilter).Scan(&validTag)

		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Tag not found or not in organization"})
			return
		}
	} else {
		// Global admin: just verify tag exists
		var validTag int
		err := h.db.QueryRow(`SELECT id FROM tags WHERE id = $1`, tagID).Scan(&validTag)
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Tag not found"})
			return
		}
	}

	var alarms []models.AlarmDefinition
	if err := c.ShouldBindJSON(&alarms); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if errMsg := validateAlarmDefinitions(alarms); errMsg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": errMsg})
		return
	}

	org := tagOrgID(c.Request.Context(), h.db, tagID)
	if msg := h.checkAlarmReferences(c.Request.Context(), org, alarms); msg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return
	}

	tx, err := h.db.BeginTx(c.Request.Context(), nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to start transaction"})
		return
	}
	defer func() { _ = tx.Rollback() }()

	// The definitions are updated in place, by id: an alarm keeps its id
	// across saves, so what hangs on it (its open occurrence, its shelf,
	// its history, the copy on an edge box) stays attached. A definition
	// not sent any more is deleted, and its open alarms are cleared first:
	// nothing will ever clear them. (Every save used to delete and
	// re-create the whole set, clearing every open alarm of the tag.)
	existing := map[int]bool{}
	ctx := c.Request.Context()
	idRows, err := tx.QueryContext(ctx, `SELECT id FROM alarm_definitions WHERE tag_id = $1`, tagID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read alarm definitions"})
		return
	}
	for idRows.Next() {
		var id int
		if idRows.Scan(&id) == nil {
			existing[id] = true
		}
	}
	if err = idRows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read alarm definitions"})
		return
	}
	_ = idRows.Close()
	kept := []int64{}
	for i := range alarms {
		a := &alarms[i]
		if a.ID > 0 && existing[a.ID] {
			_, err = tx.ExecContext(ctx, `
				UPDATE alarm_definitions SET alarm_type = $2, threshold = $3, deadband = $4, delay_seconds = $5, severity = $6,
					message = $7, enabled = $8, priority = $9, cause = $10, consequence = $11, corrective_action = $12,
					response_time_s = $13, ack_comment_required = $14, escalation_policy_id = $15,
					suppress_when_not_running = $16, suppress_rule_id = $17, updated_at = NOW()
				WHERE id = $1`,
				a.ID, a.AlarmType, a.Threshold, a.Deadband, a.DelaySeconds, a.Severity, a.Message, a.Enabled,
				a.Priority, a.Cause, a.Consequence, a.CorrectiveAction, a.ResponseTimeS, a.AckCommentRequired,
				a.EscalationPolicyID, a.SuppressWhenNotRunning, a.SuppressRuleID)
		} else {
			err = tx.QueryRowContext(ctx, `
				INSERT INTO alarm_definitions (tag_id, alarm_type, threshold, deadband, delay_seconds, severity, message, enabled,
					priority, cause, consequence, corrective_action, response_time_s, ack_comment_required, escalation_policy_id,
					suppress_when_not_running, suppress_rule_id)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17) RETURNING id`,
				tagID, a.AlarmType, a.Threshold, a.Deadband, a.DelaySeconds, a.Severity, a.Message, a.Enabled,
				a.Priority, a.Cause, a.Consequence, a.CorrectiveAction, a.ResponseTimeS, a.AckCommentRequired,
				a.EscalationPolicyID, a.SuppressWhenNotRunning, a.SuppressRuleID).Scan(&a.ID)
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save alarm definition"})
			return
		}
		kept = append(kept, int64(a.ID))
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE alarm_events
		SET status = 'CLEARED', clear_time = $1, cleared_by = $3, clear_note = 'alarm definition deleted'
		WHERE tag_id = $2 AND clear_time IS NULL AND definition_id IS NOT NULL AND NOT (definition_id = ANY($4))
	`, time.Now(), tagID, sessionUsername(c), pq.Array(kept))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to clear existing active events"})
		return
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM alarm_definitions WHERE tag_id = $1 AND NOT (id = ANY($2))`, tagID, pq.Array(kept)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to clear old alarms"})
		return
	}

	if err := tx.Commit(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to commit transaction"})
		return
	}

	// 3. Notify the driver to reload alarm definitions
	if h.mqttClient != nil {
		var gatewayID int
		if err := h.db.QueryRow("SELECT gateway_id FROM tags WHERE id = $1", tagID).Scan(&gatewayID); err == nil {
			topic := fmt.Sprintf("sys/command/reload/%d", gatewayID)
			log.Printf("[ALARM-HANDLER] Publishing reload to %s for tag %d", topic, tagID)
			h.mqttClient.PublishWithQoS(topic, "alarm-reload", 1, false)
		} else {
			log.Printf("[ALARM-HANDLER] Failed to find gateway for tag %d: %v", tagID, err)
		}
	} else {
		log.Printf("[ALARM-HANDLER] MQTT client is nil, cannot notify driver")
	}

	c.JSON(http.StatusOK, gin.H{"message": "Alarms saved successfully"})
}

// GetActiveAlarms returns all currently active unacknowledged or uncleared alarms,
// each with the name of its tag (the alias, else the address): the alarm
// console and the command palette show it, and an event without it made both
// look the tag up in a second list of their own.
// @Summary Get active alarms
// @Description Returns list of active alarm events
// @Tags alarms
// @Produce json
// @Success 200 {array} models.AlarmEvent
// @Failure 500 {object} map[string]string
func (h *AlarmHandler) GetActiveAlarms(c *gin.Context) {
	orgFilter := middleware.GetOrgFilterForQuery(c)

	var rows *sql.Rows
	var err error

	if orgFilter == nil {
		// Global admin - get all alarms across all organizations
		rows, err = h.db.Query(`
			SELECT e.id, e.tag_id, e.definition_id, e.status, e.alarm_type, e.severity, e.message, e.value_at_trigger, e.trigger_time, e.clear_time, e.bg_ack_user, e.ack_time,
				COALESCE(NULLIF(t.alias, ''), t.code, '')
			FROM alarm_events e
			LEFT JOIN tags t ON e.tag_id = t.id
			WHERE e.status IN ('ACTIVE', 'ACKNOWLEDGED')
			ORDER BY e.trigger_time DESC
		`)
	} else {
		// Regular user - filter by their organization
		rows, err = h.db.Query(`
			SELECT e.id, e.tag_id, e.definition_id, e.status, e.alarm_type, e.severity, e.message, e.value_at_trigger, e.trigger_time, e.clear_time, e.bg_ack_user, e.ack_time,
				COALESCE(NULLIF(t.alias, ''), t.code, '')
			FROM alarm_events e
			JOIN tags t ON e.tag_id = t.id
			JOIN gateways g ON t.gateway_id = g.id
			JOIN areas a ON g.area_id = a.id
			JOIN sites s ON a.site_id = s.id
			WHERE s.org_id = $1 AND `+plantscope.From(c).Areas("a.id")+` AND e.status IN ('ACTIVE', 'ACKNOWLEDGED')
			ORDER BY e.trigger_time DESC
		`, *orgFilter)
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to query active alarms"})
		return
	}
	defer rows.Close()

	var events []models.AlarmEvent
	for rows.Next() {
		var e models.AlarmEvent
		if err := rows.Scan(
			&e.ID, &e.TagID, &e.DefinitionID, &e.Status, &e.AlarmType, &e.Severity,
			&e.Message, &e.ValueAtTrigger, &e.TriggerTime, &e.ClearTime, &e.BgAckUser, &e.AckTime, &e.TagName,
		); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to scan alarm event"})
			return
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Query iteration error"})
		return
	}

	// Ensure we return an empty array instead of null
	if events == nil {
		events = []models.AlarmEvent{}
	}

	c.JSON(http.StatusOK, events)
}

// GetAlarmHistory returns historical alarm events
// @Summary Get alarm history
// @Description Returns paginated history of alarm events
// @Tags alarms
// @Produce json
// @Param limit query int false "Limit" default(100)
// @Param offset query int false "Offset" default(0)
// @Success 200 {array} models.AlarmEvent
// @Failure 500 {object} map[string]string
// @Router /api/alarms/history [get]
func (h *AlarmHandler) GetAlarmHistory(c *gin.Context) {
	orgFilter := middleware.GetOrgFilterForQuery(c)

	limit := 100
	if limitStr := c.Query("limit"); limitStr != "" {
		if l, err := strconv.Atoi(limitStr); err == nil {
			limit = l
		}
	}

	offset := 0
	if offsetStr := c.Query("offset"); offsetStr != "" {
		if o, err := strconv.Atoi(offsetStr); err == nil {
			offset = o
		}
	}

	// Optional filters, for the trend's time axis: events of these tags that
	// overlap [start, end] (raised before its end, not cleared before its
	// start). Without them the latest events, as before.
	where := []string{}
	args := []interface{}{}
	arg := func(v interface{}) string { args = append(args, v); return fmt.Sprintf("$%d", len(args)) }
	if orgFilter != nil {
		where = append(where, "s.org_id = "+arg(*orgFilter), plantscope.From(c).Areas("a.id"))
	}
	if raw := c.Query("tag_ids"); raw != "" {
		ids := []int64{}
		for _, part := range strings.Split(raw, ",") {
			id, convErr := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
			if convErr != nil || id <= 0 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "tag_ids must be a comma-separated list of ids"})
				return
			}
			ids = append(ids, id)
		}
		if len(ids) > 100 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "at most 100 tag_ids"})
			return
		}
		where = append(where, "e.tag_id = ANY("+arg(pq.Array(ids))+")")
	}
	for _, f := range []struct{ param, cond string }{
		{"end", "e.trigger_time <= %s"},
		{"start", "(e.clear_time IS NULL OR e.clear_time >= %s)"},
	} {
		if v := c.Query(f.param); v != "" {
			t, parseErr := time.Parse(time.RFC3339, v)
			if parseErr != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": f.param + " must be RFC 3339"})
				return
			}
			where = append(where, fmt.Sprintf(f.cond, arg(t)))
		}
	}
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	query := `
		SELECT e.id, e.tag_id, e.definition_id, e.status, e.alarm_type, e.severity, e.message, e.value_at_trigger, e.trigger_time, e.clear_time, e.bg_ack_user, e.ack_time
		FROM alarm_events e`
	if orgFilter != nil {
		query += `
		JOIN tags t ON e.tag_id = t.id
		JOIN gateways g ON t.gateway_id = g.id
		JOIN areas a ON g.area_id = a.id
		JOIN sites s ON a.site_id = s.id`
	}
	if len(where) > 0 {
		query += "\n\t\tWHERE " + strings.Join(where, " AND ")
	}
	query += "\n\t\tORDER BY e.trigger_time DESC LIMIT " + arg(limit) + " OFFSET " + arg(offset)

	// #nosec G202 -- the WHERE list is built from fixed fragments; every value is a bind parameter.
	rows, err := h.db.QueryContext(c.Request.Context(), query, args...)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to query alarm history"})
		return
	}
	defer rows.Close()

	var events []models.AlarmEvent
	for rows.Next() {
		var e models.AlarmEvent
		if err := rows.Scan(
			&e.ID, &e.TagID, &e.DefinitionID, &e.Status, &e.AlarmType, &e.Severity,
			&e.Message, &e.ValueAtTrigger, &e.TriggerTime, &e.ClearTime, &e.BgAckUser, &e.AckTime,
		); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to scan alarm event"})
			return
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Query iteration error"})
		return
	}

	// Ensure we return an empty array instead of null
	if events == nil {
		events = []models.AlarmEvent{}
	}

	c.JSON(http.StatusOK, events)
}

// AcknowledgeAlarm marks an active alarm as acknowledged
// @Summary Acknowledge an alarm
// @Description Sets an active alarm to ACKNOWLEDGED state
// @Tags alarms
// @Produce json
// @Param id path int true "Alarm Event ID"
// @Success 200 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Router /api/alarms/{id}/ack [post]
// OnAlarmAcknowledged is told of every acknowledgement given here: core-api
// publishes it on the Unified Namespace as an alarm state transition.
var OnAlarmAcknowledged func(eventID int, by string)

func (h *AlarmHandler) AcknowledgeAlarm(c *gin.Context) {
	if AlarmWorkflow != nil {
		// Comments where required, the state machine, the escalation
		// stopped, the transition published.
		NewAlarmWorkflowHandler(h.db, AlarmWorkflow, h.mqttClient).AckOne(c)
		return
	}
	eventID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid alarm ID"})
		return
	}

	// Who acknowledged, from the session's claims. This read c.Get("username"),
	// which nothing sets: every acknowledgement was recorded as "System
	// Admin", whoever gave it.
	username := sessionUsername(c)
	if username == "" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Cannot determine user from session"})
		return
	}
	// An optional comment: what the operator found or did (the mobile app's
	// acknowledge form). The body may be absent, as it always was.
	comment, ok := ackComment(c)
	if !ok {
		return
	}

	// Multi-tenant isolation: a non-global user may only acknowledge alarms
	// whose tag belongs to their own organization.
	var (
		result sql.Result
	)
	// A global admin with an organization selected stays inside it.
	orgFilter := middleware.GetOrgFilterForQuery(c)
	if orgFilter == nil {
		result, err = h.db.Exec(`
			UPDATE alarm_events
			SET status = 'ACKNOWLEDGED', bg_ack_user = $1, ack_time = $2, ack_comment = $4
			WHERE id = $3 AND ack_time IS NULL AND clear_time IS NULL
		`, username, time.Now(), eventID, comment)
	} else {
		if *orgFilter == -1 {
			c.JSON(http.StatusForbidden, gin.H{"error": "Unable to determine organization"})
			return
		}
		result, err = h.db.Exec(`
			UPDATE alarm_events
			SET status = 'ACKNOWLEDGED', bg_ack_user = $1, ack_time = $2, ack_comment = $5
			WHERE id = $3 AND ack_time IS NULL AND clear_time IS NULL
			  AND tag_id IN (
				SELECT t.id FROM tags t
				JOIN gateways g ON t.gateway_id = g.id
				JOIN areas a ON g.area_id = a.id
				JOIN sites s ON a.site_id = s.id
				WHERE s.org_id = $4
			)
		`, username, time.Now(), eventID, *orgFilter, comment)
	}

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to acknowledge alarm"})
		return
	}

	rowsAffected, _ := result.RowsAffected()
	if rowsAffected == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Alarm not found or already acknowledged"})
		return
	}
	forwardBACnetAck(c.Request.Context(), h.db, h.mqttClient, eventID, username)
	if OnAlarmAcknowledged != nil {
		OnAlarmAcknowledged(eventID, username)
	}

	c.JSON(http.StatusOK, gin.H{"message": "Alarm acknowledged successfully"})
}

// DeleteAlarmHistory deletes an alarm event from history
// @Summary Delete alarm history
// @Description Deletes an alarm event by ID
// @Tags alarms
// @Produce json
// @Param id path int true "Alarm Event ID"
// @Success 200 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Router /api/alarms/history/{id} [delete]
func (h *AlarmHandler) DeleteAlarmHistory(c *gin.Context) {
	eventID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid ID"})
		return
	}

	// nil only for a global admin with no organization selected.
	orgFilter := middleware.GetOrgFilterForQuery(c)

	var result sql.Result
	if orgFilter == nil {
		// Global admin - can delete any alarm event
		result, err = h.db.Exec(`DELETE FROM alarm_events WHERE id = $1`, eventID)
	} else {
		// Scoped to the organization (own, or the one a global admin selected)
		if *orgFilter == -1 {
			c.JSON(http.StatusForbidden, gin.H{"error": "Unable to determine organization"})
			return
		}

		// Verify the event belongs to this org before deleting
		result, err = h.db.Exec(`
			DELETE FROM alarm_events
			WHERE id = $1 AND tag_id IN (
				SELECT t.id FROM tags t
				JOIN gateways g ON t.gateway_id = g.id
				JOIN areas a ON g.area_id = a.id
				JOIN sites s ON a.site_id = s.id
				WHERE s.org_id = $2
			)
		`, eventID, *orgFilter)
	}

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete alarm history"})
		return
	}

	rowsAffected, _ := result.RowsAffected()
	if rowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Alarm not found or not in organization"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Alarm history deleted successfully"})
}

// DeleteAllAlarmHistory deletes all alarm events for the organization from history
// @Summary Delete all alarm history
// @Description Deletes all alarm events for the current organization
// @Tags alarms
// @Produce json
// @Success 200 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Router /api/alarms/history/all [delete]
func (h *AlarmHandler) DeleteAllAlarmHistory(c *gin.Context) {
	// nil only for a global admin with no organization selected: clearing
	// "all" with an organization selected clears that organization only.
	orgFilter := middleware.GetOrgFilterForQuery(c)

	var result sql.Result
	var err error

	if orgFilter == nil {
		// Global admin - delete all alarm events
		result, err = h.db.Exec(`DELETE FROM alarm_events`)
	} else {
		if *orgFilter == -1 {
			c.JSON(http.StatusForbidden, gin.H{"error": "Unable to determine organization"})
			return
		}

		result, err = h.db.Exec(`
			DELETE FROM alarm_events
			WHERE tag_id IN (
				SELECT t.id FROM tags t
				JOIN gateways g ON t.gateway_id = g.id
				JOIN areas a ON g.area_id = a.id
				JOIN sites s ON a.site_id = s.id
				WHERE s.org_id = $1
			)
		`, *orgFilter)
	}

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to clear alarm history"})
		return
	}

	rowsAffected, _ := result.RowsAffected()
	c.JSON(http.StatusOK, gin.H{
		"message":       "Alarm history cleared successfully",
		"rows_affected": rowsAffected,
	})
}

// validateAlarmDefinitions checks alarm_type, severity, and numeric fields.
// Returns a non-empty error message string if invalid, empty string if OK.
func validateAlarmDefinitions(alarms []models.AlarmDefinition) string {
	validTypes := map[string]bool{
		"bool_true": true, "bool_false": true,
		"high": true, "low": true, "high_high": true, "low_low": true,
		// Health rules. They carry no threshold: what they watch is the link,
		// not the value, and their delay is the silence they tolerate.
		alarmengine.AlarmCommLoss: true, alarmengine.AlarmFrozen: true,
	}
	validSeverities := map[string]bool{"info": true, "warning": true, "critical": true}

	for _, a := range alarms {
		if !validTypes[a.AlarmType] {
			return "Invalid alarm_type: " + a.AlarmType
		}
		if !validSeverities[a.Severity] {
			return "Invalid severity: " + a.Severity
		}
		if a.Threshold != nil && (math.IsNaN(*a.Threshold) || math.IsInf(*a.Threshold, 0)) {
			return "threshold must be a finite number"
		}
		if math.IsNaN(a.Deadband) || math.IsInf(a.Deadband, 0) || a.Deadband < 0 {
			return "deadband must be a non-negative finite number"
		}
		if a.Priority != nil && !alarmengine.ValidPriority(*a.Priority) {
			return "priority is 1 (critical) to 4 (low)"
		}
		if a.ResponseTimeS != nil && (*a.ResponseTimeS < 0 || *a.ResponseTimeS > 7*24*3600) {
			return "response_time_s is 0 to 7 days"
		}
		if len(a.Cause) > 4000 || len(a.Consequence) > 4000 || len(a.CorrectiveAction) > 4000 || len(a.Message) > 4000 {
			return "cause, consequence, corrective action and message are at most 4000 characters"
		}
	}
	return ""
}

// tagOrgID is the organization of a tag (0 when unknown).
func tagOrgID(ctx context.Context, db *sql.DB, tagID int) int {
	var org int
	_ = db.QueryRowContext(ctx, `SELECT s.org_id FROM tags t JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id WHERE t.id = $1`, tagID).Scan(&org)
	return org
}

// checkAlarmReferences: the escalation policy and the suppressing rule a
// definition names are its tag's organization's.
func (h *AlarmHandler) checkAlarmReferences(ctx context.Context, org int, list []models.AlarmDefinition) string {
	for i := range list {
		a := &list[i]
		if a.EscalationPolicyID != nil {
			var ok bool
			_ = h.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM alarm_escalation_policies WHERE id = $1 AND org_id = $2)`,
				*a.EscalationPolicyID, org).Scan(&ok)
			if !ok {
				return "escalation_policy_id: no such escalation policy in this organization"
			}
		}
		if a.SuppressRuleID != nil {
			var ok bool
			_ = h.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM automation_rules WHERE id = $1 AND org_id = $2)`,
				*a.SuppressRuleID, org).Scan(&ok)
			if !ok {
				return "suppress_rule_id: no such rule in this organization"
			}
		}
	}
	return ""
}

// sessionUsername is the username in the request's JWT claims, or "".
func sessionUsername(c *gin.Context) string {
	raw, ok := c.Get(middleware.UserKey)
	if !ok {
		return ""
	}
	claims, ok := raw.(jwt.MapClaims)
	if !ok {
		return ""
	}
	u, _ := claims["username"].(string)
	return u
}
