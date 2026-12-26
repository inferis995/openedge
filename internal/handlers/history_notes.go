package handlers

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// TrendNote is what someone wrote on a trend: at an instant, or over a
// period; of one tag, or of the whole plant.
type TrendNote struct {
	ID        int       `json:"id"`
	TagID     *int      `json:"tag_id"`
	Start     int64     `json:"start"` // epoch ms
	End       *int64    `json:"end"`
	Body      string    `json:"body"`
	CreatedBy string    `json:"created_by"`
	UpdatedAt time.Time `json:"updated_at"`
	// Editable: the caller wrote it, or is an administrator.
	Editable bool `json:"editable"`
}

type trendNoteRequest struct {
	TagID *int   `json:"tag_id"`
	Start int64  `json:"start" binding:"required"` // epoch ms
	End   *int64 `json:"end"`
	Body  string `json:"body" binding:"required"`
}

const maxNote = 2000

// noteCaller is who asks, always inside one organization.
func noteCaller(c *gin.Context) (history.Caller, bool) {
	who, ok := historyCaller(c)
	if ok && who.Org == 0 {
		c.JSON(http.StatusForbidden, gin.H{"error": "organization context required"})
		return who, false
	}
	return who, ok
}

// ListNotes returns the notes of a period.
//
// @Summary Notes on the trends
// @Description Notes of a period: those of the tags asked for, and those of no tag.
// @Tags history
// @Produce json
// @Param X-Organization-ID header int false "Organization"
// @Param start query string false "As in /api/history/query"
// @Param end query string false "As in /api/history/query"
// @Param tz query string false "IANA time zone of start and end (default: the plant's)"
// @Param tag_ids query string false "Tag ids, separated by commas; left out: the notes of every tag"
// @Success 200 {array} TrendNote
// @Failure 400 {object} map[string]string
// @Router /api/history/notes [get]
func (h *HistoryHandler) ListNotes(c *gin.Context) {
	who, ok := noteCaller(c)
	if !ok {
		return
	}
	r, err := bindHistory(c)
	if err != nil {
		badHistory(c, "bad_request", err)
		return
	}
	a := asked{historyRequest: r, now: time.Now()}
	if a.loc, err = h.zone(c.Request.Context(), r.TZ, who.Org, nil); err != nil {
		badHistory(c, "time_zone", err)
		return
	}
	if err = a.window(24 * time.Hour); err != nil {
		badHistory(c, "period", err)
		return
	}
	user, _ := middleware.GetUsername(c)
	//nolint:gosec // history.Visible is a constant; every value is an argument
	rows, err := h.db.QueryContext(c.Request.Context(), `
		SELECT n.id, n.tag_id, n.start_time, n.end_time, n.body, n.created_by, n.updated_at
		FROM trend_notes n
		LEFT JOIN tags t ON t.id = n.tag_id
		LEFT JOIN gateways g ON g.id = t.gateway_id
		LEFT JOIN areas a ON a.id = g.area_id
		LEFT JOIN sites s ON s.id = a.site_id
		WHERE n.org_id = $2 AND n.start_time < $5 AND COALESCE(n.end_time, n.start_time) >= $4
		  AND (n.tag_id IS NULL OR ((cardinality($1::int[]) = 0 OR n.tag_id = ANY($1)) AND `+history.Visible+`))
		ORDER BY n.start_time LIMIT 1000`, pq.Array(append([]int{}, r.TagIDs...)), who.Org, who.User, a.start, a.end)
	if err != nil {
		historyFailed(c, "notes", err)
		return
	}
	defer func() { _ = rows.Close() }()
	out := []TrendNote{}
	for rows.Next() {
		var (
			n     TrendNote
			tag   sql.NullInt64
			start time.Time
			end   sql.NullTime
		)
		if err := rows.Scan(&n.ID, &tag, &start, &end, &n.Body, &n.CreatedBy, &n.UpdatedAt); err != nil {
			historyFailed(c, "notes", err)
			return
		}
		if tag.Valid {
			id := int(tag.Int64)
			n.TagID = &id
		}
		n.Start = start.UnixMilli()
		if end.Valid {
			ms := end.Time.UnixMilli()
			n.End = &ms
		}
		n.Editable = callerIsAdmin(c) || user != "" && user == n.CreatedBy
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		historyFailed(c, "notes", err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// note reads and checks a note, answering itself when it is not usable.
func (h *HistoryHandler) note(c *gin.Context, who history.Caller) (r trendNoteRequest, start time.Time, end any, ok bool) {
	if err := c.ShouldBindJSON(&r); err != nil {
		badHistory(c, "bad_request", errors.New("start (epoch ms) and body are required"))
		return
	}
	if r.Body = strings.TrimSpace(r.Body); r.Body == "" || len([]rune(r.Body)) > maxNote {
		badHistory(c, "bad_request", errors.New("the note must be 1 to 2000 characters"))
		return
	}
	start = time.UnixMilli(r.Start)
	if start.Year() < 1970 || start.Year() > 2200 {
		badHistory(c, "period", errors.New("start is not a time"))
		return
	}
	if r.End != nil {
		if *r.End < r.Start || time.UnixMilli(*r.End).Year() > 2200 {
			badHistory(c, "period", errors.New("the end must be after the start"))
			return
		}
		end = time.UnixMilli(*r.End)
	}
	if r.TagID != nil {
		tags, _, err := h.store.Tags(c.Request.Context(), who, []int{*r.TagID})
		if err != nil {
			historyFailed(c, "note", err)
			return
		}
		if len(tags) == 0 {
			c.JSON(http.StatusForbidden, gin.H{"error": "tag not found or access denied", "code": "tags_not_found"})
			return
		}
	}
	return r, start, end, true
}

// CreateNote writes a note.
//
// @Summary Write a note on the trends
// @Tags history
// @Accept json
// @Produce json
// @Param X-Organization-ID header int false "Organization"
// @Param note body trendNoteRequest true "Note: start (epoch ms) and body, and end and tag_id when it has them"
// @Success 201 {object} map[string]int
// @Failure 400 {object} map[string]string
// @Router /api/history/notes [post]
func (h *HistoryHandler) CreateNote(c *gin.Context) {
	who, ok := noteCaller(c)
	if !ok {
		return
	}
	r, start, end, ok := h.note(c, who)
	if !ok {
		return
	}
	user, _ := middleware.GetUsername(c)
	var id int
	if err := h.db.QueryRowContext(c.Request.Context(), `
		INSERT INTO trend_notes (org_id, tag_id, start_time, end_time, body, created_by) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		who.Org, r.TagID, start, end, r.Body, user).Scan(&id); err != nil {
		historyFailed(c, "note", err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"id": id})
}

// mine finds a note the caller may change, answering itself otherwise.
func (h *HistoryHandler) mine(c *gin.Context, who history.Caller) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		badHistory(c, "bad_request", errors.New("invalid id"))
		return 0, false
	}
	var author string
	err = h.db.QueryRowContext(c.Request.Context(), `SELECT created_by FROM trend_notes WHERE id = $1 AND org_id = $2`, id, who.Org).Scan(&author)
	if errors.Is(err, sql.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "note not found"})
		return 0, false
	}
	if err != nil {
		historyFailed(c, "note", err)
		return 0, false
	}
	if user, _ := middleware.GetUsername(c); !callerIsAdmin(c) && (user == "" || user != author) {
		c.JSON(http.StatusForbidden, gin.H{"error": "only its author or an administrator can change this note"})
		return 0, false
	}
	return id, true
}

// UpdateNote rewrites a note (its author or an administrator).
//
// @Summary Change a note on the trends
// @Tags history
// @Accept json
// @Produce json
// @Param X-Organization-ID header int false "Organization"
// @Param id path int true "Note"
// @Param note body trendNoteRequest true "The whole note, as when it is written"
// @Success 200 {object} map[string]int
// @Failure 400 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Router /api/history/notes/{id} [put]
func (h *HistoryHandler) UpdateNote(c *gin.Context) {
	who, ok := noteCaller(c)
	if !ok {
		return
	}
	id, ok := h.mine(c, who)
	if !ok {
		return
	}
	r, start, end, ok := h.note(c, who)
	if !ok {
		return
	}
	if _, err := h.db.ExecContext(c.Request.Context(), `
		UPDATE trend_notes SET tag_id = $1, start_time = $2, end_time = $3, body = $4, updated_at = now() WHERE id = $5 AND org_id = $6`,
		r.TagID, start, end, r.Body, id, who.Org); err != nil {
		historyFailed(c, "note", err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id})
}

// DeleteNote removes a note (its author or an administrator).
//
// @Summary Delete a note on the trends
// @Tags history
// @Param X-Organization-ID header int false "Organization"
// @Param id path int true "Note"
// @Success 204
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Router /api/history/notes/{id} [delete]
func (h *HistoryHandler) DeleteNote(c *gin.Context) {
	who, ok := noteCaller(c)
	if !ok {
		return
	}
	id, ok := h.mine(c, who)
	if !ok {
		return
	}
	if _, err := h.db.ExecContext(c.Request.Context(), `DELETE FROM trend_notes WHERE id = $1 AND org_id = $2`, id, who.Org); err != nil {
		historyFailed(c, "note", err)
		return
	}
	c.Status(http.StatusNoContent)
}
