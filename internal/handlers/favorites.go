package handlers

import (
	"database/sql"
	"errors"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// FavoritesHandler keeps each user's favorite tags and machines, per
// organization: what the mobile home shows first (docs/modules/MOBILE.md). A
// favorite is the caller's own; nobody else can read or change it.
type FavoritesHandler struct{ db *sql.DB }

func NewFavoritesHandler(db *sql.DB) *FavoritesHandler { return &FavoritesHandler{db: db} }

// MaxFavorites bounds one user's favorites in one organization.
const MaxFavorites = 100

// FavoriteTag is a favorite tag as the mobile home shows it.
type FavoriteTag struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Code        string `json:"code"`
	Unit        string `json:"unit"`
	DataType    string `json:"data_type"`
	Decimals    int    `json:"decimals"`
	GatewayID   int    `json:"gateway_id"`
	GatewayName string `json:"gateway_name"`
	// Path is the measure under uns/{org}/ (site/area/line/machine/measure).
	Path string `json:"path,omitempty"`
}

// FavoriteMachine is a favorite machine of the Unified Namespace.
type FavoriteMachine struct {
	// Path is site/area/line/machine under uns/{org}/.
	Path     string `json:"path"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	AssetID  int    `json:"asset_id,omitempty"`
	Measures int    `json:"measures"`
}

// Favorite is one entry of the list.
type Favorite struct {
	ID       int              `json:"id"`
	Kind     string           `json:"kind"`
	Position int              `json:"position"`
	Tag      *FavoriteTag     `json:"tag,omitempty"`
	Machine  *FavoriteMachine `json:"machine,omitempty"`
	// Missing: the machine is no longer in the namespace (renamed away or
	// its tags deleted). Kept so the user sees it and removes it.
	Missing bool `json:"missing,omitempty"`
}

func (h *FavoritesHandler) scope(c *gin.Context) (userID, orgID int, ok bool) {
	userID, ok = middleware.GetUserID(c)
	if !ok || userID <= 0 {
		c.JSON(http.StatusForbidden, gin.H{"error": "no user in the session"})
		return 0, 0, false
	}
	orgID, ok = middleware.GetOrganizationID(c)
	if !ok || orgID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "organization context required (X-Organization-ID)"})
		return 0, 0, false
	}
	return userID, orgID, true
}

// List handles GET /api/favorites.
func (h *FavoritesHandler) List(c *gin.Context) {
	userID, orgID, ok := h.scope(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	rows, err := h.db.QueryContext(ctx, `
		SELECT f.id, f.kind, f.position, f.tag_id, COALESCE(f.machine_path, ''), COALESCE(f.asset_id, 0),
			COALESCE(NULLIF(t.alias, ''), t.code, ''), COALESCE(t.code, ''), COALESCE(t.eu_unit, ''),
			COALESCE(t.data_type, ''), COALESCE(t.eu_decimals, 2), COALESCE(g.id, 0), COALESCE(g.name, '')
		FROM user_favorites f
		LEFT JOIN tags t ON t.id = f.tag_id
		LEFT JOIN gateways g ON g.id = t.gateway_id
		WHERE f.user_id = $1 AND f.org_id = $2
		ORDER BY f.position, f.id`, userID, orgID)
	if err != nil {
		log.Printf("[favorites] list: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list favorites"})
		return
	}
	defer func() { _ = rows.Close() }()
	out := []Favorite{}
	type machineRef struct {
		idx     int
		path    string
		assetID int
	}
	var machines []machineRef
	for rows.Next() {
		var f Favorite
		var tagID sql.NullInt64
		var path string
		var assetID int
		var t FavoriteTag
		if err := rows.Scan(&f.ID, &f.Kind, &f.Position, &tagID, &path, &assetID, &t.Name, &t.Code, &t.Unit,
			&t.DataType, &t.Decimals, &t.GatewayID, &t.GatewayName); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read favorites"})
			return
		}
		if f.Kind == "tag" && tagID.Valid {
			t.ID = int(tagID.Int64)
			f.Tag = &t
		} else if f.Kind == "machine" {
			f.Machine = &FavoriteMachine{Path: path, AssetID: assetID}
			machines = append(machines, machineRef{idx: len(out), path: path, assetID: assetID})
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read favorites"})
		return
	}
	// Where the tags and machines are in the namespace now.
	if len(out) > 0 {
		tags, err := h.namespace(c, orgID)
		if err != nil {
			log.Printf("[favorites] resolve: %v", err)
		}
		tagPath := map[int]string{}
		for i := range tags {
			tagPath[tags[i].ID] = tags[i].Path()
		}
		byPath := map[string]*uns.Machine{}
		byAsset := map[int]*uns.Machine{}
		ms := uns.Machines(tags)
		for i := range ms {
			m := &ms[i]
			byPath[machinePath(m.Node)] = m
			if m.Meta.AssetID > 0 {
				byAsset[m.Meta.AssetID] = m
			}
		}
		for i := range out {
			if out[i].Tag != nil {
				out[i].Tag.Path = tagPath[out[i].Tag.ID]
			}
		}
		for _, ref := range machines {
			fm := out[ref.idx].Machine
			m := byPath[ref.path]
			if ref.assetID > 0 && byAsset[ref.assetID] != nil {
				m = byAsset[ref.assetID] // a machine moved or renamed is still the one starred
			}
			if m == nil {
				out[ref.idx].Missing = true
				fm.Name = lastLevel(ref.path)
				continue
			}
			fm.Path, fm.Name, fm.Type, fm.Measures = machinePath(m.Node), m.Meta.Name, m.Meta.Type, len(m.Meta.Points)
		}
	}
	c.JSON(http.StatusOK, out)
}

// namespace is where the organization's tags are, of the areas the caller may
// see: a machine is looked for by its path, which says nothing to who checks
// ids.
func (h *FavoritesHandler) namespace(c *gin.Context, orgID int) ([]uns.Tag, error) {
	tags, err := uns.ResolveOrg(c.Request.Context(), h.db, orgID)
	if plant := plantscope.From(c); plant.Limited() {
		tags = slices.DeleteFunc(tags, func(t uns.Tag) bool { return !plant.Area(t.AreaID) })
	}
	return tags, err
}

// machinePath is a machine's place under uns/{org}/, as the explorer's
// paths read (site/area/line/machine).
func machinePath(n topics.Node) string { return n.Site + "/" + n.Area + "/" + n.Line + "/" + n.Machine }

func lastLevel(p string) string {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

// Add handles POST /api/favorites: {"kind":"tag","tag_id":12} or
// {"kind":"machine","path":"site/area/line/machine"}. Adding one that is
// there already answers it again (200).
func (h *FavoritesHandler) Add(c *gin.Context) {
	userID, orgID, ok := h.scope(c)
	if !ok {
		return
	}
	var req struct {
		Kind  string `json:"kind"`
		TagID int    `json:"tag_id"`
		Path  string `json:"path"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "body: {kind: tag|machine, tag_id | path}"})
		return
	}
	ctx := c.Request.Context()
	var n int
	if err := h.db.QueryRowContext(ctx, `SELECT count(*) FROM user_favorites WHERE user_id = $1 AND org_id = $2`,
		userID, orgID).Scan(&n); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to add the favorite"})
		return
	}
	if n >= MaxFavorites {
		c.JSON(http.StatusConflict, gin.H{"error": "at most 100 favorites: remove one first"})
		return
	}
	var id int
	var err error
	switch req.Kind {
	case "tag":
		// The tag must be the organization's: another organization's tag is
		// "not found", not "forbidden", so its existence is not revealed.
		var tagOrg int
		if qerr := h.db.QueryRowContext(ctx, `SELECT s.org_id FROM tags t JOIN gateways g ON g.id = t.gateway_id
			JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE t.id = $1`, req.TagID).
			Scan(&tagOrg); qerr != nil || tagOrg != orgID {
			c.JSON(http.StatusNotFound, gin.H{"error": "tag not found"})
			return
		}
		err = h.db.QueryRowContext(ctx, `
			INSERT INTO user_favorites (user_id, org_id, kind, tag_id, position)
			VALUES ($1, $2, 'tag', $3, $4)
			ON CONFLICT (user_id, org_id, tag_id) WHERE kind = 'tag' DO UPDATE SET kind = EXCLUDED.kind
			RETURNING id`, userID, orgID, req.TagID, n).Scan(&id)
	case "machine":
		path := strings.Trim(strings.TrimSpace(req.Path), "/")
		tags, rerr := h.namespace(c, orgID)
		if rerr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the namespace"})
			return
		}
		var found *uns.Machine
		ms := uns.Machines(tags)
		for i := range ms {
			if machinePath(ms[i].Node) == path {
				found = &ms[i]
				break
			}
		}
		if found == nil || path == "" {
			c.JSON(http.StatusNotFound, gin.H{"error": "machine not found"})
			return
		}
		var asset interface{}
		if found.Meta.AssetID > 0 {
			asset = found.Meta.AssetID
		}
		err = h.db.QueryRowContext(ctx, `
			INSERT INTO user_favorites (user_id, org_id, kind, machine_path, asset_id, position)
			VALUES ($1, $2, 'machine', $3, $4, $5)
			ON CONFLICT (user_id, org_id, machine_path) WHERE kind = 'machine' DO UPDATE SET asset_id = EXCLUDED.asset_id
			RETURNING id`, userID, orgID, path, asset, n).Scan(&id)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "kind: tag or machine"})
		return
	}
	if err != nil {
		log.Printf("[favorites] add: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to add the favorite"})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"id": id})
}

// Delete handles DELETE /api/favorites/:id.
func (h *FavoritesHandler) Delete(c *gin.Context) {
	userID, orgID, ok := h.scope(c)
	if !ok {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	res, err := h.db.ExecContext(c.Request.Context(),
		`DELETE FROM user_favorites WHERE id = $1 AND user_id = $2 AND org_id = $3`, id, userID, orgID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to remove the favorite"})
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "favorite not found"})
		return
	}
	c.Status(http.StatusNoContent)
}

// Reorder handles PUT /api/favorites/order {"ids": [...]}: the caller's
// favorites in this order (ids not theirs are ignored).
func (h *FavoritesHandler) Reorder(c *gin.Context) {
	userID, orgID, ok := h.scope(c)
	if !ok {
		return
	}
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.IDs) > MaxFavorites {
		c.JSON(http.StatusBadRequest, gin.H{"error": "body: {ids: [...]}"})
		return
	}
	_, err := h.db.ExecContext(c.Request.Context(), `
		UPDATE user_favorites f SET position = o.pos - 1
		FROM unnest($3::bigint[]) WITH ORDINALITY AS o(id, pos)
		WHERE f.id = o.id AND f.user_id = $1 AND f.org_id = $2`, userID, orgID, pq.Array(req.IDs))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to reorder"})
		return
	}
	c.Status(http.StatusNoContent)
}
