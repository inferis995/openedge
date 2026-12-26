package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/livevalue"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Where a tag's current value was read.
const (
	SourceLive     = "live"     // as the driver last sent it
	SourceHistoric = "historic" // the last one stored, when Redis has none
	SourceUnknown  = "unknown"  // it never had one
)

// TagShadowResponse is the current value of a tag, or the last there was. Its
// quality (0 good, 1 uncertain, 2 bad) and reason are the driver's word, which
// marks what it can no longer read.
type TagShadowResponse struct {
	TagID   int         `json:"tag_id"`
	Value   interface{} `json:"value"`
	Quality int         `json:"quality"`
	Reason  string      `json:"reason,omitempty"`
	Ts      int64       `json:"ts"`
	Source  string      `json:"source"`
}

// CurrentValueResponse is the current value of a tag as the drivers write it.
type CurrentValueResponse struct {
	V  interface{} `json:"v"`
	Ts int64       `json:"ts"`
	Q  int         `json:"q"`
	Qr string      `json:"qr,omitempty"`
}

// GetCurrentValue handles GET /api/tags/{id}/current
// @Summary Get current tag value
// @Description The current value of a tag: q is 0 good, 1 uncertain, 2 bad, and qr says why
// @Tags tags
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param id path int true "Tag ID"
// @Success 200 {object} CurrentValueResponse
// @Failure 404 {object} map[string]string "Tag not found"
// @Router /api/tags/{id}/current [get]
func (h *TagsHandler) GetCurrentValue(c *gin.Context) {
	if v, ok := h.oneValue(c); ok {
		c.JSON(http.StatusOK, CurrentValueResponse{V: v.Value, Ts: v.Ts, Q: v.Quality, Qr: v.Reason})
	}
}

// GetShadow handles GET /api/tags/{id}/shadow
// @Summary Get a tag's last known value
// @Description The current value of a tag with where it was read: live, historic (from the history) or unknown
// @Tags tags
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param id path int true "Tag ID"
// @Success 200 {object} TagShadowResponse
// @Failure 404 {object} map[string]string "Tag not found"
// @Router /api/tags/{id}/shadow [get]
func (h *TagsHandler) GetShadow(c *gin.Context) {
	if v, ok := h.oneValue(c); ok {
		c.JSON(http.StatusOK, v)
	}
}

// oneValue is the current value of the tag in the path. It writes the error
// response itself.
func (h *TagsHandler) oneValue(c *gin.Context) (TagShadowResponse, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid tag id"})
		return TagShadowResponse{}, false
	}
	if _, _, ok := h.tagInScope(c, id); !ok {
		return TagShadowResponse{}, false
	}
	values, err := readCurrent(c.Request.Context(), h.db, h.redisClient, []int{id})
	if err != nil {
		slog.Error("the current value of a tag", "tag", id, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "the value could not be read"})
		return TagShadowResponse{}, false
	}
	return values[id], true
}

// GetShadowBatch handles GET /api/tags/shadows
// @Summary Get the last known values of many tags
// @Description Of the tags named in ids, of one gateway, or of the whole organization
// @Tags tags
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param ids query string false "Tag IDs, separated by commas"
// @Param gateway_id query int false "Gateway ID"
// @Success 200 {array} TagShadowResponse
// @Failure 400 {object} map[string]string "Invalid request"
// @Router /api/tags/shadows [get]
func (h *TagsHandler) GetShadowBatch(c *gin.Context) {
	var gateway sql.NullInt64
	if q := c.Query("gateway_id"); q != "" {
		id, err := strconv.Atoi(q)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid gateway_id"})
			return
		}
		gateway = sql.NullInt64{Int64: int64(id), Valid: true}
	}
	var named pq.Int64Array
	if q := c.Query("ids"); q != "" {
		for part := range strings.SplitSeq(q, ",") {
			id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 32)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "ids are numbers separated by commas"})
				return
			}
			named = append(named, id)
		}
	}
	ctx := c.Request.Context()
	fail := func(err error) {
		slog.Error("the current values of the tags", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "the values could not be read"})
	}
	ids, err := h.tagIDs(ctx, middleware.GetOrgFilterForQuery(c), gateway, named)
	if err != nil {
		fail(err)
		return
	}
	values, err := readCurrent(ctx, h.db, h.redisClient, ids)
	if err != nil {
		fail(err)
		return
	}
	out := make([]TagShadowResponse, len(ids))
	for i, id := range ids {
		out[i] = values[id]
	}
	c.JSON(http.StatusOK, out)
}

// tagIDs is the tags of an organization (nil: all), of one gateway or of the
// ones named when given.
func (h *TagsHandler) tagIDs(ctx context.Context, org *int, gateway sql.NullInt64, named pq.Int64Array) ([]int, error) {
	rows, err := h.db.QueryContext(ctx, `
		SELECT t.id FROM tags t
		JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id
		WHERE ($1::int IS NULL OR s.org_id = $1)
		  AND ($2::int IS NULL OR t.gateway_id = $2)
		  AND ($3::int[] IS NULL OR t.id = ANY($3))
		ORDER BY t.id`, org, gateway, named)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// readCurrent is the current value of each tag: Redis has them, all in a
// trip or two; the ones it does not have, which are all of them after it lost
// its data, are the last the history stored.
func readCurrent(ctx context.Context, db *sql.DB, rdb livevalue.Reader, ids []int) (map[int]TagShadowResponse, error) {
	out := make(map[int]TagShadowResponse, len(ids))
	var live map[int]models.TagPayload
	err := errors.New("there is no Redis")
	if rdb != nil {
		live, err = livevalue.Get(rdb, ids)
	}
	if err != nil {
		slog.Warn("current values: read from the history", "error", err)
	}
	var missing []int64
	for _, id := range ids {
		if p, ok := live[id]; ok {
			out[id] = TagShadowResponse{TagID: id, Value: p.Value, Quality: p.Quality, Reason: p.Reason, Ts: p.Timestamp, Source: SourceLive}
			continue
		}
		out[id] = TagShadowResponse{TagID: id, Quality: models.QualityBad, Reason: models.ReasonNoData, Source: SourceUnknown}
		missing = append(missing, int64(id))
	}
	last, err := lastReadings(ctx, db, missing)
	for id, r := range last {
		out[id] = r.shadow(id)
	}
	return out, err
}
