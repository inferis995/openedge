package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// StorageHandler shows and changes how the tags are stored: which, when, and
// how much that makes.
type StorageHandler struct {
	db    *sql.DB
	store *history.Store
}

// NewStorageHandler makes a StorageHandler.
func NewStorageHandler(db *sql.DB) *StorageHandler {
	return &StorageHandler{db: db, store: history.New(db)}
}

// TagStorage is how a tag is stored, and what that has made.
type TagStorage struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Code     string `json:"code"`
	Path     string `json:"path"`
	DataType string `json:"data_type"`
	Unit     string `json:"unit"`

	Historize bool `json:"historize"`
	// Mode: change (when it moves by more than the deadband), all (every
	// reading that arrives) or interval (one each min_interval).
	Mode     string  `json:"mode"`
	Deadband float64 `json:"deadband"` // in the tag's unit
	// MinIntervalMs: never more often than this; 0: no limit.
	MinIntervalMs int `json:"min_interval_ms"`
	// MaxIntervalS: at least this often while readings arrive, even if they
	// do not change. null: the installation's; 0: only when they change.
	MaxIntervalS *int `json:"max_interval_s"`
	// TrendLine: auto, linear or step; Line is what auto comes to.
	TrendLine string       `json:"trend_line"`
	Line      history.Line `json:"line"`

	Readings24h int64  `json:"readings_24h"`
	LastAt      *int64 `json:"last_at"` // epoch ms of the last reading stored
}

type storageAnswer struct {
	Tags  []*TagStorage `json:"tags"`
	Total int           `json:"total"`
	// What applies to the whole installation.
	MaxIntervalS  int   `json:"default_max_interval_s"`
	RetentionDays int   `json:"retention_days"` // 0: for ever
	Readings24h   int64 `json:"readings_24h"`   // of all the tags that match
	Historized    int   `json:"historized"`
}

// List says how the tags are stored.
//
// @Summary Storage settings of the tags
// @Description For each tag: whether and when its readings are stored (on change, every one, at an interval; deadband; shortest and longest time between two), how its trend is drawn, the readings of the last 24 hours and the time of the last one.
// @Tags history
// @Produce json
// @Param X-Organization-ID header int false "Organization"
// @Param tag_ids query string false "Tag ids, separated by commas"
// @Param gateway_id query int false "Of one gateway"
// @Param q query string false "Part of the name, the address or the gateway"
// @Param limit query int false "Up to 1000 (default 200)"
// @Param offset query int false "For the next page"
// @Success 200 {object} storageAnswer
// @Router /api/history/storage [get]
func (h *StorageHandler) List(c *gin.Context) {
	who, ok := historyCaller(c)
	if !ok {
		return
	}
	var (
		ctx                    = c.Request.Context()
		ids                    = []int{}
		gateway, limit, offset = 0, 200, 0
	)
	for _, p := range []struct {
		name     string
		to       *int
		min, max int
	}{{"gateway_id", &gateway, 1, math.MaxInt32}, {"limit", &limit, 1, 1000}, {"offset", &offset, 0, math.MaxInt32}} {
		if s := c.Query(p.name); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n < p.min || n > p.max {
				badHistory(c, "bad_request", fmt.Errorf("%s must be between %d and %d", p.name, p.min, p.max))
				return
			}
			*p.to = n
		}
	}
	if s := c.Query("tag_ids"); s != "" {
		for _, x := range strings.Split(s, ",") {
			n, err := strconv.Atoi(strings.TrimSpace(x))
			if err != nil {
				badHistory(c, "bad_request", errors.New("tag_ids must be numbers separated by commas"))
				return
			}
			ids = append(ids, n)
		}
	}
	like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.TrimSpace(c.Query("q"))) + "%"
	const from = `
		FROM tags t
		JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id
		WHERE (cardinality($1::int[]) = 0 OR t.id = ANY($1)) AND ` + history.Visible + `
		  AND ($4 = 0 OR g.id = $4) AND (COALESCE(t.alias, '') ILIKE $5 OR t.code ILIKE $5 OR g.name ILIKE $5)`
	args := []any{pq.Array(ids), who.Org, who.User, gateway, like}

	out := storageAnswer{Tags: []*TagStorage{}, MaxIntervalS: models.DefaultHistorizeMaxIntervalS, RetentionDays: 365}
	rows, err := h.db.QueryContext(ctx, `SELECT t.id, COALESCE(t.historize, false)`+from, args...)
	if err != nil {
		historyFailed(c, "storage", err)
		return
	}
	var all []int
	for rows.Next() {
		var id int
		var on bool
		if err := rows.Scan(&id, &on); err != nil {
			_ = rows.Close()
			historyFailed(c, "storage", err)
			return
		}
		all = append(all, id)
		if on {
			out.Historized++
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		historyFailed(c, "storage", err)
		return
	}
	out.Total = len(all)

	rows, err = h.db.QueryContext(ctx, `
		SELECT t.id, COALESCE(NULLIF(t.alias, ''), t.code), t.code, s.name || ' / ' || a.name || ' / ' || g.name, t.data_type, COALESCE(t.eu_unit, ''),
		       COALESCE(t.historize, false), t.historize_mode, COALESCE(t.historize_deadband, 0), t.historize_min_interval_ms, t.historize_max_interval_s,
		       t.trend_line, t.value_labels`+from+`
		ORDER BY s.name, a.name, g.name, COALESCE(NULLIF(t.alias, ''), t.code), t.id LIMIT $6 OFFSET $7`, append(args, limit, offset)...)
	if err != nil {
		historyFailed(c, "storage", err)
		return
	}
	byID := map[int]*TagStorage{}
	page := []int{}
	for rows.Next() {
		var t TagStorage
		var most sql.NullInt64
		var labels models.ValueLabels
		if err := rows.Scan(&t.ID, &t.Name, &t.Code, &t.Path, &t.DataType, &t.Unit, &t.Historize, &t.Mode, &t.Deadband, &t.MinIntervalMs, &most,
			&t.TrendLine, &labels); err != nil {
			_ = rows.Close()
			historyFailed(c, "storage", err)
			return
		}
		if most.Valid {
			n := int(most.Int64)
			t.MaxIntervalS = &n
		}
		t.Line = history.LineOf(t.TrendLine, strings.ToUpper(t.DataType), labels)
		out.Tags = append(out.Tags, &t)
		byID[t.ID] = &t
		page = append(page, t.ID)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		historyFailed(c, "storage", err)
		return
	}

	if err := h.activity(ctx, &out, all, page, byID); err != nil {
		historyFailed(c, "storage", err)
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *StorageHandler) activity(ctx context.Context, out *storageAnswer, all, page []int, byID map[int]*TagStorage) error {
	counts, err := h.store.Activity(ctx, all, time.Now().Add(-24*time.Hour))
	if err != nil {
		return err
	}
	for id, n := range counts {
		out.Readings24h += n
		if t := byID[id]; t != nil {
			t.Readings24h = n
		}
	}
	rows, err := h.db.QueryContext(ctx, `
		SELECT t.id, l.time FROM unnest($1::int[]) t(id)
		CROSS JOIN LATERAL (SELECT time FROM tag_history WHERE tag_id = t.id AND time <= now() + interval '1 minute' ORDER BY time DESC LIMIT 1) l`, pq.Array(page))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int
		var at time.Time
		if err := rows.Scan(&id, &at); err != nil {
			return err
		}
		ms := at.UnixMilli()
		byID[id].LastAt = &ms
	}
	if err := rows.Err(); err != nil {
		return err
	}
	settings, err := h.db.QueryContext(ctx, `SELECT key, value FROM global_settings WHERE key IN ('historian_retention_days', 'historian_max_interval_s')`)
	if err != nil {
		return err
	}
	defer func() { _ = settings.Close() }()
	for settings.Next() {
		var k, v string
		if err := settings.Scan(&k, &v); err != nil {
			return err
		}
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 {
			if k == "historian_retention_days" {
				out.RetentionDays = n
			} else {
				out.MaxIntervalS = n
			}
		}
	}
	return settings.Err()
}

// storageChange is what to change: what is left out stays as it is.
type storageChange struct {
	TagIDs        []int           `json:"tag_ids"`
	Historize     *bool           `json:"historize"`
	Mode          *string         `json:"mode"`
	Deadband      *float64        `json:"deadband"`
	MinIntervalMs *int            `json:"min_interval_ms"`
	MaxIntervalS  json.RawMessage `json:"max_interval_s" swaggertype:"integer"` // null: the installation's
	TrendLine     *string         `json:"trend_line"`
}

// check refuses what the database would refuse, saying why.
func (r *storageChange) check() (most *int, err error) {
	if len(r.TagIDs) == 0 || len(r.TagIDs) > 1000 {
		return nil, errors.New("tag_ids: between 1 and 1000 tags")
	}
	if r.Mode != nil && !models.ValidHistorizeMode(*r.Mode) {
		return nil, errors.New("mode must be change, all or interval")
	}
	if r.Deadband != nil && (*r.Deadband < 0 || math.IsNaN(*r.Deadband) || math.IsInf(*r.Deadband, 0)) {
		return nil, errors.New("deadband must be 0 or more")
	}
	if r.MinIntervalMs != nil && (*r.MinIntervalMs < 0 || *r.MinIntervalMs > models.MaxHistorizeMinIntervalMs) {
		return nil, errors.New("min_interval_ms must be between 0 and 86400000 (a day)")
	}
	if r.TrendLine != nil && !models.ValidTrendLine(*r.TrendLine) {
		return nil, errors.New("trend_line must be auto, linear or step")
	}
	if s := string(r.MaxIntervalS); s != "" && s != "null" {
		var n int
		if err := json.Unmarshal(r.MaxIntervalS, &n); err != nil || n < 0 || n > models.MaxHistorizeMaxIntervalS {
			return nil, errors.New("max_interval_s must be null, or between 0 and 31536000 (a year)")
		}
		most = &n
	}
	if r.Historize == nil && r.Mode == nil && r.Deadband == nil && r.MinIntervalMs == nil && r.MaxIntervalS == nil && r.TrendLine == nil {
		return nil, errors.New("nothing to change")
	}
	return most, nil
}

// Update changes how some tags are stored, all or none.
//
// @Summary Change the storage settings of some tags
// @Description Changes only what is given, for up to 1000 tags at once (all or none). An interval mode needs min_interval_ms.
// @Tags history
// @Accept json
// @Produce json
// @Param X-Organization-ID header int false "Organization"
// @Param change body storageChange true "tag_ids and what to change"
// @Success 200 {object} map[string]int
// @Failure 400 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Router /api/history/storage [put]
func (h *StorageHandler) Update(c *gin.Context) {
	who, ok := historyCaller(c)
	if !ok {
		return
	}
	var r storageChange
	d := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(&r); err != nil {
		badHistory(c, "bad_request", fmt.Errorf("the request is not valid: %w", err))
		return
	}
	most, err := r.check()
	if err != nil {
		badHistory(c, "bad_request", err)
		return
	}
	ctx := c.Request.Context()
	tags, missing, err := h.store.Tags(ctx, who, r.TagIDs)
	if err != nil {
		historyFailed(c, "storage", err)
		return
	}
	if len(missing) > 0 {
		c.JSON(http.StatusForbidden, gin.H{"error": fmt.Sprintf("tags not found or access denied: %v", missing), "code": "tags_not_found", "tag_ids": missing})
		return
	}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		historyFailed(c, "storage", err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
		UPDATE tags SET
			historize = COALESCE($2, historize),
			historize_mode = COALESCE($3, historize_mode),
			historize_deadband = COALESCE($4, historize_deadband),
			historize_min_interval_ms = COALESCE($5, historize_min_interval_ms),
			historize_max_interval_s = CASE WHEN $6 THEN $7::int ELSE historize_max_interval_s END,
			trend_line = COALESCE($8, trend_line)
		WHERE id = ANY($1)`,
		pq.Array(r.TagIDs), r.Historize, r.Mode, r.Deadband, r.MinIntervalMs, r.MaxIntervalS != nil, most, r.TrendLine); err != nil {
		historyFailed(c, "storage", err)
		return
	}
	var without int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM tags WHERE id = ANY($1) AND historize_mode = 'interval' AND historize_min_interval_ms = 0`,
		pq.Array(r.TagIDs)).Scan(&without); err != nil {
		historyFailed(c, "storage", err)
		return
	}
	if without > 0 {
		badHistory(c, "bad_request", errors.New("mode interval needs min_interval_ms: how often a reading is stored"))
		return
	}
	if err := tx.Commit(); err != nil {
		historyFailed(c, "storage", err)
		return
	}
	details := map[string]interface{}{"tag_ids": r.TagIDs}
	if b, err := json.Marshal(r); err == nil {
		_ = json.Unmarshal(b, &details)
	}
	for k, v := range details {
		if v == nil && k != "max_interval_s" {
			delete(details, k)
		}
	}
	if r.MaxIntervalS == nil {
		delete(details, "max_interval_s")
	}
	audit.Log(c, h.db, audit.Entry{Action: "history.storage", Success: true, Details: details})
	c.JSON(http.StatusOK, gin.H{"updated": len(tags)})
}
