package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
)

// OEEProfile is what the OEE of a line is worked out from. Its tags may be on
// different gateways of the organization; the gateways they are on are the
// ones whose critical alarms are its breakdowns (oee_losses.go).
type OEEProfile struct {
	ID            int    `json:"id"`
	OrgID         int    `json:"org_id"`
	Name          string `json:"name"`
	Description   string `json:"description,omitempty"`
	AreaID        *int   `json:"area_id,omitempty"`
	AreaName      string `json:"area_name,omitempty"`
	GatewayID     *int   `json:"gateway_id,omitempty"`
	RunTimeTagID  *int   `json:"run_time_tag_id,omitempty"`
	ProducedTagID *int   `json:"produced_tag_id,omitempty"`
	GoodTagID     *int   `json:"good_tag_id,omitempty"`
	// The line runs while the value of its run tag is between RunFrom and
	// RunTo, both included and both optional. With neither: while it is more
	// than zero.
	RunFrom             *float64 `json:"run_from,omitempty"`
	RunTo               *float64 `json:"run_to,omitempty"`
	TargetPiecesPerHour float64  `json:"target_pieces_per_hour"`
	WindowMinutes       int      `json:"window_minutes"`
	TargetOEE           float64  `json:"target_oee"`
	DisplayOrder        int      `json:"display_order"`
	Enabled             bool     `json:"enabled"`
	RespectShifts       bool     `json:"respect_shifts"`
	RespectMaintenance  bool     `json:"respect_maintenance"`
	AvailabilityMode    string   `json:"availability_mode"`
}

func (p *OEEProfile) config() oeeConfig {
	return oeeConfig{
		ProfileID: p.ID, OrgID: p.OrgID,
		WindowMin: p.WindowMinutes, Target: p.TargetOEE, TargetPPH: p.TargetPiecesPerHour,
		RespectShifts: p.RespectShifts, RespectMaintenance: p.RespectMaintenance,
		AreaID: idOrZero(p.AreaID), GatewayID: idOrZero(p.GatewayID),
		RunTimeTagID: idOrZero(p.RunTimeTagID), RunFrom: p.RunFrom, RunTo: p.RunTo,
		ProducedTagID: idOrZero(p.ProducedTagID), GoodTagID: idOrZero(p.GoodTagID),
		AvailabilityMode: p.AvailabilityMode,
	}
}

// profiles reads the profiles that match a condition on oee_profiles p.
func (h *OEEHandler) profiles(ctx context.Context, where string, args ...any) ([]OEEProfile, error) {
	//nolint:gosec // where is a constant of the callers, or a condition of numbers (profilesIn); every value is an argument
	rows, err := h.db.QueryContext(ctx, `
		SELECT p.id, p.org_id, p.name, COALESCE(p.description,''),
			p.area_id, COALESCE(a.name,''),
			p.gateway_id, p.run_time_tag_id, p.produced_tag_id, p.good_tag_id,
			p.run_from, p.run_to,
			p.target_pieces_per_hour, p.window_minutes, p.target_oee,
			p.display_order, p.enabled,
			COALESCE(p.respect_shifts, true), COALESCE(p.respect_maintenance, true),
			COALESCE(p.availability_mode, 'values')
		FROM oee_profiles p
		LEFT JOIN areas a ON a.id = p.area_id
		WHERE `+where+`
		ORDER BY p.display_order, p.name, p.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("reading the OEE profiles: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []OEEProfile{}
	for rows.Next() {
		var p OEEProfile
		if err := rows.Scan(
			&p.ID, &p.OrgID, &p.Name, &p.Description,
			&p.AreaID, &p.AreaName,
			&p.GatewayID, &p.RunTimeTagID, &p.ProducedTagID, &p.GoodTagID,
			&p.RunFrom, &p.RunTo,
			&p.TargetPiecesPerHour, &p.WindowMinutes, &p.TargetOEE,
			&p.DisplayOrder, &p.Enabled,
			&p.RespectShifts, &p.RespectMaintenance,
			&p.AvailabilityMode,
		); err != nil {
			return nil, fmt.Errorf("reading the OEE profiles: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// enabledProfiles are the profiles in use of org, or of every organization
// when org is nil; of those, the ones inside plant for an account limited to
// some sites or areas.
func (h *OEEHandler) enabledProfiles(ctx context.Context, org *int, plant *plantscope.Scope) ([]OEEProfile, error) {
	return h.profiles(ctx, `p.enabled AND ($1::int IS NULL OR p.org_id = $1) AND `+profilesIn(plant), org)
}

// profilesIn is the condition that a profile p names nothing outside plant.
func profilesIn(plant *plantscope.Scope) string {
	return plant.Row("p.area_id", "p.gateway_id", "p.run_time_tag_id", "p.produced_tag_id", "p.good_tag_id")
}

// profile reads one of org's (nil: of any organization), sql.ErrNoRows when
// there is none.
func (h *OEEHandler) profile(ctx context.Context, id int, org *int) (*OEEProfile, error) {
	list, err := h.profiles(ctx, `p.id = $1 AND ($2::int IS NULL OR p.org_id = $2)`, id, org)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, sql.ErrNoRows
	}
	return &list[0], nil
}

// profileFailed answers a request about a profile that could not be read.
func profileFailed(c *gin.Context, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "profile not found"})
		return
	}
	oeeFailed(c, "OEE profile", err)
}

// ListProfiles GET /api/oee/profiles — the caller's organization's (every
// one for the global administrator with none selected).
func (h *OEEHandler) ListProfiles(c *gin.Context) {
	out, err := h.profiles(c.Request.Context(), `($1::int IS NULL OR p.org_id = $1)`, middleware.GetOrgFilterForQuery(c))
	if err != nil {
		oeeFailed(c, "OEE profiles", err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// ProfileRequest is the body of POST and PUT.
type ProfileRequest struct {
	Name                string   `json:"name" binding:"required"`
	Description         string   `json:"description,omitempty"`
	AreaID              *int     `json:"area_id,omitempty"`
	GatewayID           *int     `json:"gateway_id,omitempty"`
	RunTimeTagID        *int     `json:"run_time_tag_id,omitempty"`
	ProducedTagID       *int     `json:"produced_tag_id,omitempty"`
	GoodTagID           *int     `json:"good_tag_id,omitempty"`
	RunFrom             *float64 `json:"run_from,omitempty"`
	RunTo               *float64 `json:"run_to,omitempty"`
	TargetPiecesPerHour float64  `json:"target_pieces_per_hour"`
	WindowMinutes       int      `json:"window_minutes"`
	TargetOEE           float64  `json:"target_oee"`
	DisplayOrder        int      `json:"display_order"`
	Enabled             *bool    `json:"enabled,omitempty"`
	RespectShifts       *bool    `json:"respect_shifts,omitempty"`
	RespectMaintenance  *bool    `json:"respect_maintenance,omitempty"`
	AvailabilityMode    string   `json:"availability_mode,omitempty"`
}

// maxWindowMinutes bounds a profile's window: a month.
const maxWindowMinutes = 31 * 24 * 60

// check fills in what was left out and refuses what cannot be worked out.
func (r *ProfileRequest) check() error {
	if r.WindowMinutes <= 0 {
		r.WindowMinutes = 480
	}
	if r.WindowMinutes > maxWindowMinutes {
		return fmt.Errorf("window_minutes must be at most %d", maxWindowMinutes)
	}
	if r.TargetOEE <= 0 {
		r.TargetOEE = 85
	}
	if r.TargetPiecesPerHour < 0 || math.IsInf(r.TargetPiecesPerHour, 0) {
		return errors.New("target_pieces_per_hour must not be negative")
	}
	if r.RunFrom != nil && r.RunTo != nil && *r.RunFrom > *r.RunTo {
		return errors.New("run_from must not be above run_to")
	}
	yes := true
	for _, b := range []**bool{&r.Enabled, &r.RespectShifts, &r.RespectMaintenance} {
		if *b == nil {
			*b = &yes
		}
	}
	switch r.AvailabilityMode {
	case "":
		r.AvailabilityMode = sourceValues
	case sourceValues, sourceAlarms:
	default:
		return errors.New("availability_mode must be values or alarms")
	}
	return nil
}

// bind reads and checks the body. On false the response is written.
func (r *ProfileRequest) bind(c *gin.Context) bool {
	err := c.ShouldBindJSON(r)
	if err == nil {
		err = r.check()
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return false
	}
	return true
}

// CreateProfile POST /api/oee/profiles — admin only.
func (h *OEEHandler) CreateProfile(c *gin.Context) {
	var req ProfileRequest
	if !req.bind(c) {
		return
	}
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "organization context required"})
		return
	}
	if !h.profileRefsBelong(c, orgID, &req) {
		return
	}
	var id int
	err := h.db.QueryRowContext(c.Request.Context(), `
		INSERT INTO oee_profiles (
			org_id, name, description, area_id, gateway_id,
			run_time_tag_id, produced_tag_id, good_tag_id, run_from, run_to,
			target_pieces_per_hour, window_minutes, target_oee,
			display_order, enabled, respect_shifts, respect_maintenance,
			availability_mode
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
		RETURNING id`,
		orgID, req.Name, req.Description, req.AreaID, req.GatewayID,
		req.RunTimeTagID, req.ProducedTagID, req.GoodTagID, req.RunFrom, req.RunTo,
		req.TargetPiecesPerHour, req.WindowMinutes, req.TargetOEE,
		req.DisplayOrder, *req.Enabled, *req.RespectShifts, *req.RespectMaintenance, req.AvailabilityMode,
	).Scan(&id)
	if err != nil {
		oeeFailed(c, "saving the OEE profile", err)
		return
	}
	h.answerProfile(c, http.StatusCreated, id)
}

// answerProfile answers with a profile that was just written.
func (h *OEEHandler) answerProfile(c *gin.Context, status, id int) {
	p, err := h.profile(c.Request.Context(), id, middleware.GetOrgFilterForQuery(c))
	if err != nil {
		profileFailed(c, err)
		return
	}
	h.changed(p.OrgID, p.ID)
	c.JSON(status, p)
}

// changed drops the figures worked out from a profile as it was.
func (h *OEEHandler) changed(org, profile int) {
	for _, key := range []int{0, org} {
		h.current.Forget(key)
		h.trends.Forget([2]int{key, 0})
	}
	h.trends.Forget([2]int{org, profile})
}

// UpdateProfile PUT /api/oee/profiles/:id — admin only. A profile of another
// organization is not found.
func (h *OEEHandler) UpdateProfile(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	var req ProfileRequest
	if !req.bind(c) {
		return
	}
	current, err := h.profile(c.Request.Context(), id, middleware.GetOrgFilterForQuery(c))
	if err != nil {
		profileFailed(c, err)
		return
	}
	if !h.profileRefsBelong(c, current.OrgID, &req) {
		return
	}
	if _, err := h.db.ExecContext(c.Request.Context(), `
		UPDATE oee_profiles SET
			name=$3, description=$4, area_id=$5, gateway_id=$6,
			run_time_tag_id=$7, produced_tag_id=$8, good_tag_id=$9, run_from=$10, run_to=$11,
			target_pieces_per_hour=$12, window_minutes=$13, target_oee=$14,
			display_order=$15, enabled=$16,
			respect_shifts=$17, respect_maintenance=$18,
			availability_mode=$19,
			updated_at=NOW()
		WHERE id=$1 AND org_id=$2`,
		id, current.OrgID, req.Name, req.Description, req.AreaID, req.GatewayID,
		req.RunTimeTagID, req.ProducedTagID, req.GoodTagID, req.RunFrom, req.RunTo,
		req.TargetPiecesPerHour, req.WindowMinutes, req.TargetOEE,
		req.DisplayOrder, *req.Enabled, *req.RespectShifts, *req.RespectMaintenance, req.AvailabilityMode,
	); err != nil {
		oeeFailed(c, "saving the OEE profile", err)
		return
	}
	h.answerProfile(c, http.StatusOK, id)
}

// profileRefsBelong says whether the tags, area and gateway a profile names
// are the organization's. On false the response is written.
func (h *OEEHandler) profileRefsBelong(c *gin.Context, org int, req *ProfileRequest) bool {
	var tagIDs []int64
	for _, id := range []*int{req.RunTimeTagID, req.ProducedTagID, req.GoodTagID} {
		if id != nil && *id > 0 {
			tagIDs = append(tagIDs, int64(*id))
		}
	}
	var ok bool
	if err := h.db.QueryRowContext(c.Request.Context(), `
		SELECT
			(SELECT count(DISTINCT t.id) FROM tags t
				JOIN gateways g ON g.id = t.gateway_id
				JOIN areas a ON a.id = g.area_id
				JOIN sites s ON s.id = a.site_id
				WHERE t.id = ANY($2) AND s.org_id = $1)
				= (SELECT count(DISTINCT x) FROM unnest($2::bigint[]) x)
			AND ($3::int IS NULL OR EXISTS (
				SELECT 1 FROM areas a JOIN sites s ON s.id = a.site_id
				WHERE a.id = $3 AND s.org_id = $1))
			AND ($4::int IS NULL OR EXISTS (
				SELECT 1 FROM gateways g
				JOIN areas a ON a.id = g.area_id
				JOIN sites s ON s.id = a.site_id
				WHERE g.id = $4 AND s.org_id = $1))`,
		org, pq.Array(tagIDs), req.AreaID, req.GatewayID,
	).Scan(&ok); err != nil {
		oeeFailed(c, "checking the OEE profile", err)
		return false
	}
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tag, area or gateway not found in the organization"})
	}
	return ok
}

// DeleteProfile DELETE /api/oee/profiles/:id — admin only. A profile of
// another organization is not found.
func (h *OEEHandler) DeleteProfile(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	var org int
	err = h.db.QueryRowContext(c.Request.Context(),
		`DELETE FROM oee_profiles WHERE id=$1 AND ($2::int IS NULL OR org_id=$2) RETURNING org_id`,
		id, middleware.GetOrgFilterForQuery(c)).Scan(&org)
	if err != nil {
		profileFailed(c, err)
		return
	}
	h.changed(org, id)
	c.Status(http.StatusNoContent)
}
