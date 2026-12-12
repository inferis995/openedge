package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/occupancy"
)

// OccupancyHandler serves /api/occupancy (module occupancy,
// docs/modules/OCCUPANCY.md): spaces with their live state, bookings, the
// log of changes and the utilization analytics. Reading and booking are
// every member's; changing a space is the administrators'. A calendar
// pushes bookings with an API key (/api/occupancy/ingest/bookings).
type OccupancyHandler struct {
	Store *occupancy.Store
	// Zone is a site's time zone (the heatmap's clock).
	Zone func(ctx context.Context, org, site int) *time.Location
	// Energy is an energy meter's kWh over days [from, to) (false: none).
	Energy func(ctx context.Context, org, meter int, from, to string) (float64, bool)
}

func (h *OccupancyHandler) fail(c *gin.Context, err error) {
	storeError(c, err, occupancy.ErrNotFound, occupancy.IsValidation)
}

// ListSpaces GET /api/occupancy/spaces?site_id=: with their live state.
func (h *OccupancyHandler) ListSpaces(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.Store.ListSpaces(c.Request.Context(), org, queryInt(c, "site_id"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// GetSpace GET /api/occupancy/spaces/:id.
func (h *OccupancyHandler) GetSpace(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	sp, err := h.Store.GetSpace(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, sp)
}

// SaveSpace POST /api/occupancy/spaces and PUT …/:id.
func (h *OccupancyHandler) SaveSpace(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	var sp occupancy.Space
	if err := c.ShouldBindJSON(&sp); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	sp.ID = 0
	if c.Param("id") != "" {
		if sp.ID, ok = intParam(c, "id"); !ok {
			return
		}
	}
	out, err := h.Store.SaveSpace(c.Request.Context(), org, &sp)
	if err != nil {
		h.fail(c, err)
		return
	}
	audit.Log(c, h.Store.DB, audit.Entry{Action: "occupancy.space.save", Success: true, Details: map[string]interface{}{"org_id": org,
		"space_id": out.ID, "name": out.Name, "sources": len(out.Sources), "scene_occupied_id": out.SceneOccupiedID,
		"scene_vacant_id": out.SceneVacantID, "schedule_id": out.ScheduleID}})
	c.JSON(http.StatusOK, out)
}

// DeleteSpace DELETE /api/occupancy/spaces/:id.
func (h *OccupancyHandler) DeleteSpace(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DeleteSpace(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	audit.Log(c, h.Store.DB, audit.Entry{Action: "occupancy.space.delete", Success: true, Details: map[string]interface{}{"org_id": org, "space_id": id}})
	c.Status(http.StatusNoContent)
}

// Events GET /api/occupancy/events?space_id=&limit=: the changes of state
// and what the automation did.
func (h *OccupancyHandler) Events(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.Store.Events(c.Request.Context(), org, queryInt(c, "space_id"), queryInt(c, "limit"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// occupancyPeriod reads from and to (RFC 3339 or a day), by default the last 7 days.
func occupancyPeriod(c *gin.Context, loc *time.Location, days int) (time.Time, time.Time, bool) {
	to, err1 := parseWhen(c.Query("to"), loc)
	from, err2 := parseWhen(c.Query("from"), loc)
	if err1 != nil || err2 != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "from and to are RFC 3339 or YYYY-MM-DD"})
		return time.Time{}, time.Time{}, false
	}
	t := time.Now()
	if to != nil {
		t = *to
	}
	f := t.AddDate(0, 0, -days)
	if from != nil {
		f = *from
	}
	if !f.Before(t) || t.Sub(f) > 400*24*time.Hour {
		c.JSON(http.StatusBadRequest, gin.H{"error": "from must be before to, at most 400 days"})
		return time.Time{}, time.Time{}, false
	}
	return f, t, true
}

// ListBookings GET /api/occupancy/bookings?space_id=&from=&to= (default:
// from now, the next 7 days).
func (h *OccupancyHandler) ListBookings(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	from, to := time.Now().Add(-time.Hour), time.Now().AddDate(0, 0, 7)
	if c.Query("from") != "" || c.Query("to") != "" {
		if from, to, ok = occupancyPeriod(c, time.UTC, 7); !ok {
			return
		}
	}
	list, err := h.Store.Bookings(c.Request.Context(), org, queryInt(c, "space_id"), from, to)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SaveBooking POST /api/occupancy/bookings: a booking (any member), or
// with an external id the update of one a calendar pushed before.
func (h *OccupancyHandler) SaveBooking(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	var b occupancy.Booking
	if err := c.ShouldBindJSON(&b); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if b.Organizer == "" {
		b.Organizer = username(c)
	}
	out, err := h.Store.SaveBooking(c.Request.Context(), org, &b)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// DeleteBooking DELETE /api/occupancy/bookings/:id.
func (h *OccupancyHandler) DeleteBooking(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DeleteBooking(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// IngestBookings POST /api/occupancy/ingest/bookings (X-API-Key): one
// booking or an array, from a calendar; the same source and external id
// update the booking.
func (h *OccupancyHandler) IngestBookings(c *gin.Context) {
	org, ok := middleware.GetOrganizationID(c)
	if !ok || org <= 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "an organization's API key is required"})
		return
	}
	var raw json.RawMessage
	if err := c.ShouldBindJSON(&raw); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	var list []occupancy.Booking
	if err := json.Unmarshal(raw, &list); err != nil {
		var one occupancy.Booking
		if err := json.Unmarshal(raw, &one); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "a booking or an array of bookings"})
			return
		}
		list = []occupancy.Booking{one}
	}
	if len(list) > 1000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "at most 1000 bookings at a time"})
		return
	}
	saved := 0
	var errs []string
	for i := range list {
		if list[i].Source == "" {
			list[i].Source = "calendar"
		}
		if _, err := h.Store.SaveBooking(c.Request.Context(), org, &list[i]); err != nil {
			errs = append(errs, err.Error())
			continue
		}
		saved++
	}
	if errs == nil {
		errs = []string{}
	}
	c.JSON(http.StatusOK, gin.H{"saved": saved, "errors": errs})
}

// Analytics GET /api/occupancy/analytics?site_id=&space_id=&from=&to=: the
// utilization of every space (default: the last 28 days), under-used
// first, with the heatmap and the energy per occupant.
func (h *OccupancyHandler) Analytics(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	site := queryInt(c, "site_id")
	loc := time.UTC
	if h.Zone != nil {
		loc = h.Zone(ctx, org, site)
	}
	from, to, ok := occupancyPeriod(c, loc, 28)
	if !ok {
		return
	}
	spaces, err := h.Store.ListSpaces(ctx, org, site)
	if err != nil {
		h.fail(c, err)
		return
	}
	only := queryInt(c, "space_id")
	var ids []int
	for i := range spaces {
		if only == 0 || spaces[i].ID == only {
			ids = append(ids, spaces[i].ID)
		}
	}
	hours, err := h.Store.Hours(ctx, org, ids, from, to)
	if err != nil {
		h.fail(c, err)
		return
	}
	out := []occupancy.Utilization{}
	for i := range spaces {
		sp := &spaces[i]
		if only != 0 && sp.ID != only {
			continue
		}
		u := occupancy.Analyze(sp, hours[sp.ID], loc)
		if sp.EnergyMeterID != nil && h.Energy != nil {
			if kwh, ok := h.Energy(ctx, org, *sp.EnergyMeterID, from.In(loc).Format("2006-01-02"), to.In(loc).Format("2006-01-02")); ok {
				u.WithEnergy(kwh)
			}
		}
		out = append(out, u)
	}
	occupancy.SortUnderusedFirst(out)
	c.JSON(http.StatusOK, gin.H{"from": from, "to": to, "zone": loc.String(), "spaces": out})
}
