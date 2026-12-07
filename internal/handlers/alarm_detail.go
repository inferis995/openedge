package handlers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// maxAckComment bounds the comment given with an acknowledgement.
const maxAckComment = 500

// ackComment reads the optional {"comment": "..."} of an acknowledgement.
// An empty body is no comment; a body that is not that JSON is refused (400
// written, ok false).
func ackComment(c *gin.Context) (string, bool) {
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, 8192))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "could not read the request"})
		return "", false
	}
	if strings.TrimSpace(string(raw)) == "" {
		return "", true
	}
	var body struct {
		Comment string `json:"comment"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "body: {\"comment\": \"...\"}"})
		return "", false
	}
	comment := strings.TrimSpace(body.Comment)
	if utf8.RuneCountInString(comment) > maxAckComment {
		c.JSON(http.StatusBadRequest, gin.H{"error": "comment: at most 500 characters"})
		return "", false
	}
	return comment, true
}

// AlarmDetail is one alarm event with where it comes from: what the mobile
// alarm page shows (and what a push notification opens).
type AlarmDetail struct {
	ID             int        `json:"id"`
	TagID          int        `json:"tag_id"`
	DefinitionID   *int       `json:"definition_id,omitempty"`
	Status         string     `json:"status"`
	AlarmType      string     `json:"alarm_type"`
	Severity       string     `json:"severity"`
	Message        string     `json:"message"`
	ValueAtTrigger *float64   `json:"value_at_trigger,omitempty"`
	TriggerTime    time.Time  `json:"trigger_time"`
	ClearTime      *time.Time `json:"clear_time,omitempty"`
	AckUser        *string    `json:"bg_ack_user,omitempty"`
	AckTime        *time.Time `json:"ack_time,omitempty"`
	AckComment     string     `json:"ack_comment"`
	TagName        string     `json:"tag_name"`
	TagCode        string     `json:"tag_code"`
	Unit           string     `json:"unit"`
	GatewayID      int        `json:"gateway_id"`
	GatewayName    string     `json:"gateway_name"`
	AreaName       string     `json:"area_name"`
	SiteName       string     `json:"site_name"`
	OrgID          int        `json:"org_id"`
}

// GetAlarm handles GET /api/alarms/:id: one event, of the caller's
// organization (any organization for a global administrator; another
// organization's event is not found).
func (h *AlarmHandler) GetAlarm(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid alarm ID"})
		return
	}
	// 0: every organization (a global administrator). A user without an
	// organization gets -1 from the filter and sees nothing.
	org := 0
	if f := middleware.GetOrgFilterForQuery(c); f != nil {
		org = *f
	}
	if AlarmWorkflow != nil {
		// One detail for the console and the mobile page: these fields, the
		// ISA-18.2 state, priority, comment_required, shelf, escalation and log.
		if org < 0 {
			c.JSON(http.StatusNotFound, gin.H{"error": "Alarm not found"})
			return
		}
		d, werr := AlarmWorkflow.Get(c.Request.Context(), org, id)
		if werr != nil {
			flowError(c, werr)
			return
		}
		c.JSON(http.StatusOK, d)
		return
	}
	var d AlarmDetail
	var def sql.NullInt64
	err = h.db.QueryRowContext(c.Request.Context(), `
		SELECT e.id, e.tag_id, e.definition_id, e.status, COALESCE(e.alarm_type, ''), COALESCE(e.severity, ''),
			COALESCE(e.message, ''), e.value_at_trigger, e.trigger_time, e.clear_time, e.bg_ack_user, e.ack_time,
			COALESCE(e.ack_comment, ''), COALESCE(NULLIF(t.alias, ''), t.code, ''), COALESCE(t.code, ''),
			COALESCE(t.eu_unit, ''), g.id, g.name, a.name, s.name, s.org_id
		FROM alarm_events e
		JOIN tags t ON t.id = e.tag_id
		JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id
		WHERE e.id = $1 AND ($2 = 0 OR s.org_id = $2)`, id, org).Scan(
		&d.ID, &d.TagID, &def, &d.Status, &d.AlarmType, &d.Severity, &d.Message, &d.ValueAtTrigger, &d.TriggerTime,
		&d.ClearTime, &d.AckUser, &d.AckTime, &d.AckComment, &d.TagName, &d.TagCode, &d.Unit, &d.GatewayID,
		&d.GatewayName, &d.AreaName, &d.SiteName, &d.OrgID)
	if errors.Is(err, sql.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Alarm not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read the alarm"})
		return
	}
	if def.Valid {
		v := int(def.Int64)
		d.DefinitionID = &v
	}
	c.JSON(http.StatusOK, d)
}
