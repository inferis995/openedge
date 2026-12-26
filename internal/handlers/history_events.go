package handlers

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/history"
)

// HistoryEvent is something that happened to a gateway: it went away, it came
// back.
type HistoryEvent struct {
	Timestamp int64  `json:"timestamp"` // epoch ms
	Type      string `json:"type"`
	Source    string `json:"source"` // the gateway's name
	GatewayID int    `json:"gateway_id"`
	Status    string `json:"status"`
	Message   string `json:"message"`
}

const maxHistoryEvents = 5000

// QueryEvents lists what happened to the gateways over a period.
//
// @Summary Gateway events
// @Description Connections and disconnections of the gateways over a period, oldest first. When there are more than the limit, the most recent ones are returned and the X-Truncated header is set.
// @Tags history
// @Produce json
// @Param X-Organization-ID header int false "Organization"
// @Param start query string false "As in /api/history/query"
// @Param end query string false "As in /api/history/query"
// @Param tz query string false "IANA time zone of start and end (default: the plant's)"
// @Param gateway_id query int false "Of one gateway"
// @Param limit query int false "Up to 5000 (the default)"
// @Success 200 {array} HistoryEvent
// @Failure 400 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Header 200 {string} X-Truncated "true when there are more than the limit"
// @Router /api/history/events [get]
func (h *HistoryHandler) QueryEvents(c *gin.Context) {
	who, ok := historyCaller(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	loc, err := h.zone(ctx, c.Query("tz"), who.Org, nil)
	if err != nil {
		badHistory(c, "time_zone", err)
		return
	}
	a := asked{historyRequest: historyRequest{Start: c.Query("start"), End: c.Query("end")}, now: time.Now(), loc: loc}
	if err = a.window(24 * time.Hour); err != nil {
		badHistory(c, "period", err)
		return
	}
	limit, gateway := maxHistoryEvents, 0
	if s := c.Query("limit"); s != "" {
		if limit, err = strconv.Atoi(s); err != nil || limit < 1 || limit > maxHistoryEvents {
			c.JSON(http.StatusBadRequest, gin.H{"error": "limit must be between 1 and 5000", "code": "bad_request"})
			return
		}
	}
	if s := c.Query("gateway_id"); s != "" {
		if gateway, err = strconv.Atoi(s); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "gateway_id must be a number", "code": "bad_request"})
			return
		}
	}
	//nolint:gosec // history.Visible is a constant; every value is an argument
	rows, err := h.db.QueryContext(ctx, `
		SELECT e.time, e.status, COALESCE(e.message, ''), g.id, g.name
		FROM system_events e
		JOIN gateways g ON g.id = e.gateway_id
		JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id
		WHERE e.time >= $1 AND `+history.Visible+` AND e.time < $4 AND ($5 = 0 OR g.id = $5)
		ORDER BY e.time DESC LIMIT $6`, a.start, who.Org, who.User, a.end, gateway, limit+1)
	if err != nil {
		historyFailed(c, "events", err)
		return
	}
	defer func() { _ = rows.Close() }()
	events := []HistoryEvent{}
	for rows.Next() {
		var t time.Time
		e := HistoryEvent{Type: "connection"}
		if err := rows.Scan(&t, &e.Status, &e.Message, &e.GatewayID, &e.Source); err != nil {
			historyFailed(c, "events", err)
			return
		}
		e.Timestamp = t.UnixMilli()
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		historyFailed(c, "events", err)
		return
	}
	if len(events) > limit {
		events = events[:limit]
		c.Header("X-Truncated", "true")
	}
	for i, j := 0, len(events)-1; i < j; i, j = i+1, j-1 {
		events[i], events[j] = events[j], events[i]
	}
	c.JSON(http.StatusOK, events)
}
