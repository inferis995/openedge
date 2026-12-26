package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/apikeys"
	"github.com/ralph/industrial-edge-middleware/internal/automation"
	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/energy"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/occupancy"
	"github.com/ralph/industrial-edge-middleware/internal/specialsys"
	"github.com/ralph/industrial-edge-middleware/internal/tenantbilling"
)

// Three modules of the building's operator:
//
//   - tenant billing (module tenant_billing, Energia pack,
//     docs/modules/TENANT_BILLING.md): the Energia pack's meters allocated to
//     tenants and priced into statements; no job of its own;
//   - occupancy (module occupancy, Edifici/BMS, docs/modules/OCCUPANCY.md):
//     a tick moves each space's state on from its tags and bookings; a change
//     activates a scene or overrides a time program through building
//     automation's engine (automationRT), never an engine of its own;
//   - special systems (module special_systems, Edifici/BMS,
//     docs/modules/SPECIAL_SYSTEMS.md): a watcher normalizes the tag points'
//     states, the webhook takes pushed events; states that need attention
//     are ISA-18.2 alarms through the path every alarm takes (fanOutAlarm);
//     a command to a panel takes building automation's write path
//     (automationWriter: the gateway accepts writes, the signature check,
//     the interlocks, the driver's acknowledgement, one audit record).
//
// The jobs run on the active server, one at a time (cluster.Exclusive).

func registerTenantsOccupancySpecial(router *gin.Engine, database *sql.DB, node *cluster.Node) {
	admin := middleware.RequireRole(models.RoleAdmin)
	operate := middleware.RequirePermission(database, middleware.PermWriteTags)
	zone := func(ctx context.Context, org, site int) *time.Location {
		return tenantbilling.NewService(database).Zone(ctx, org, site)
	}

	tb := &handlers.TenantBillingHandler{Service: tenantbilling.NewService(database)}
	tenantGrp := router.Group("/api/tenant-billing", middleware.GlobalRateLimit())
	tenantGrp.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.TenantBilling))
	{
		tenantGrp.GET("/meta", tb.Meta)
		tenantGrp.GET("/tenants", tb.ListTenants)
		tenantGrp.POST("/tenants", admin, tb.SaveTenant)
		tenantGrp.PUT("/tenants/:id", admin, tb.SaveTenant)
		tenantGrp.DELETE("/tenants/:id", admin, tb.DeleteTenant)
		tenantGrp.GET("/units", tb.ListUnits)
		tenantGrp.POST("/units", admin, tb.SaveUnit)
		tenantGrp.PUT("/units/:id", admin, tb.SaveUnit)
		tenantGrp.DELETE("/units/:id", admin, tb.DeleteUnit)
		tenantGrp.GET("/meters", tb.ListMeters)
		tenantGrp.PUT("/meters/:id", admin, tb.SaveMeter)
		tenantGrp.GET("/readings", tb.ListReadings)
		tenantGrp.POST("/readings", admin, tb.AddReading)
		tenantGrp.DELETE("/readings/:id", admin, tb.DeleteReading)
		tenantGrp.GET("/rules", tb.ListRules)
		tenantGrp.POST("/rules", admin, tb.SaveRule)
		tenantGrp.PUT("/rules/:id", admin, tb.SaveRule)
		tenantGrp.DELETE("/rules/:id", admin, tb.DeleteRule)
		tenantGrp.GET("/tariffs", tb.ListTariffs)
		tenantGrp.POST("/tariffs", admin, tb.SaveTariff)
		tenantGrp.PUT("/tariffs/:id", admin, tb.SaveTariff)
		tenantGrp.DELETE("/tariffs/:id", admin, tb.DeleteTariff)
		tenantGrp.POST("/preview", tb.Preview)
		tenantGrp.POST("/statements/generate", admin, tb.Generate)
		tenantGrp.GET("/statements", tb.ListStatements)
		tenantGrp.GET("/statements/export.csv", tb.ExportCSV)
		tenantGrp.GET("/statements/:id", tb.GetStatement)
		tenantGrp.GET("/statements/:id/pdf", tb.StatementPDF)
		tenantGrp.POST("/statements/:id/recompute", admin, tb.Recompute)
		tenantGrp.POST("/statements/:id/issue", admin, tb.Issue)
		tenantGrp.POST("/statements/:id/correct", admin, tb.Correct)
		tenantGrp.DELETE("/statements/:id", admin, tb.DeleteStatement)
	}

	occStore := &occupancy.Store{DB: database}
	oh := &handlers.OccupancyHandler{Store: occStore, Zone: zone, Energy: func(ctx context.Context, org, meter int, from, to string) (float64, bool) {
		p, err := energy.ParsePeriod(from, to)
		if err != nil {
			return 0, false
		}
		amounts, err := (&energy.Store{DB: database}).Amounts(ctx, org, p)
		if err != nil {
			return 0, false
		}
		a, ok := amounts[meter]
		return a.KWh, ok && a.Days > 0
	}}
	occupancyGrp := router.Group("/api/occupancy", middleware.GlobalRateLimit())
	occupancyGrp.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Occupancy))
	{
		occupancyGrp.GET("/spaces", oh.ListSpaces)
		occupancyGrp.POST("/spaces", admin, oh.SaveSpace)
		occupancyGrp.GET("/spaces/:id", oh.GetSpace)
		occupancyGrp.PUT("/spaces/:id", admin, oh.SaveSpace)
		occupancyGrp.DELETE("/spaces/:id", admin, oh.DeleteSpace)
		occupancyGrp.GET("/events", oh.Events)
		occupancyGrp.GET("/bookings", oh.ListBookings)
		occupancyGrp.POST("/bookings", oh.SaveBooking)
		occupancyGrp.DELETE("/bookings/:id", admin, oh.DeleteBooking)
		occupancyGrp.GET("/analytics", oh.Analytics)
	}
	// Calendars push their bookings with an organization's API key.
	occupancyIngestGrp := router.Group("/api/occupancy/ingest", middleware.GlobalRateLimit())
	occupancyIngestGrp.Use(middleware.RequireAPIKey(database, apikeys.Occupancy), apiKeyOrganization(), middleware.RequireModule(database, modules.Occupancy))
	{
		occupancyIngestGrp.POST("/bookings", oh.IngestBookings)
	}

	ssStore := &specialsys.Store{DB: database, Alarms: specialAlarms{db: database}}
	writer := automationWriter(database)
	sh := &handlers.SpecialSystemsHandler{Store: ssStore, Command: func(ctx context.Context, org, tagID int, value interface{}, detail string) (bool, string) {
		res := writer(ctx, org, []automation.TagWrite{{TagID: tagID, Value: value}}, "special_systems", detail)
		if len(res) == 0 {
			return false, "nothing was written"
		}
		return res[0].OK, res[0].Error
	}}
	specialGrp := router.Group("/api/special-systems", middleware.GlobalRateLimit())
	specialGrp.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.SpecialSystems))
	{
		specialGrp.GET("/meta", sh.Meta)
		specialGrp.GET("/dashboard", sh.Dashboard)
		specialGrp.GET("/systems", sh.ListSystems)
		specialGrp.POST("/systems", admin, sh.SaveSystem)
		specialGrp.GET("/systems/:id", sh.GetSystem)
		specialGrp.PUT("/systems/:id", admin, sh.SaveSystem)
		specialGrp.DELETE("/systems/:id", admin, sh.DeleteSystem)
		specialGrp.POST("/systems/:id/events", admin, sh.PushEvents)
		specialGrp.POST("/systems/:id/commands/:key", admin, operate, sh.RunCommand)
		specialGrp.GET("/points", sh.ListPoints)
		specialGrp.POST("/points", admin, sh.SavePoint)
		specialGrp.PUT("/points/:id", admin, sh.SavePoint)
		specialGrp.DELETE("/points/:id", admin, sh.DeletePoint)
		specialGrp.GET("/cameras", sh.ListCameras)
		specialGrp.POST("/cameras", admin, sh.SaveCamera)
		specialGrp.PUT("/cameras/:id", admin, sh.SaveCamera)
		specialGrp.DELETE("/cameras/:id", admin, sh.DeleteCamera)
		specialGrp.GET("/events", sh.Events)
	}
	// Systems (or their gateways) push their events with an API key.
	specialIngestGrp := router.Group("/api/special-systems/ingest", middleware.GlobalRateLimit())
	specialIngestGrp.Use(middleware.RequireAPIKey(database, apikeys.SpecialSystems), apiKeyOrganization(), middleware.RequireModule(database, modules.SpecialSystems))
	{
		specialIngestGrp.POST("/:key", sh.Ingest)
	}

	occEngine := &occupancy.Engine{Store: occStore, Current: currentValue, Hook: occupancyHook(database),
		Off: func(ctx context.Context) map[int]bool { return modules.OrgsWithout(ctx, database, modules.Occupancy) }}
	go runJob(database, node, "occupancy", envDuration("OPENEDGE_OCCUPANCY_TICK", 15*time.Second), func(ctx context.Context) {
		occEngine.Tick(ctx, time.Now())
	})
	go runJob(database, node, "special-systems", envDuration("OPENEDGE_SPECIAL_SYSTEMS_TICK", 5*time.Second), func(ctx context.Context) {
		ssStore.Watch(ctx, rawValue, modules.OrgsWithout(ctx, database, modules.SpecialSystems), time.Now())
	})
}

// apiKeyOrganization puts the API key's organization where the module
// gate and the handlers read it.
func apiKeyOrganization() gin.HandlerFunc {
	return func(c *gin.Context) {
		if org, ok := c.Get(middleware.APIKeyContextKey); ok {
			c.Set(middleware.ContextKeyOrganizationID, org)
		}
		c.Next()
	}
}

// runJob runs fn every period on the active server, one server at a time.
func runJob(db *sql.DB, node *cluster.Node, name string, period time.Duration, fn func(context.Context)) {
	runJobKicked(db, node, name, period, nil, fn)
}

// runJobKicked is runJob, and at once at every kick.
func runJobKicked(db *sql.DB, node *cluster.Node, name string, period time.Duration, kick <-chan struct{}, fn func(context.Context)) {
	t := time.NewTicker(period)
	defer t.Stop()
	for {
		select {
		case <-t.C:
		case <-kick:
		}
		bg.Guard(name, func() {
			ctx, cancel := context.WithTimeout(context.Background(), period+time.Minute)
			defer cancel()
			if node != nil {
				if role, err := node.Observe(ctx); err != nil || role == cluster.Standby {
					return
				}
			}
			if _, err := cluster.Exclusive(ctx, db, name, fn); err != nil {
				log.Printf("[%s] %v", name, err)
			}
		})
	}
}

// rawValue is a tag's last good value as it is (a number, a boolean, a
// text): a panel's state can be a word.
func rawValue(tagID int) (interface{}, bool) {
	m := machineEventsNow()
	if m == nil {
		return nil, false
	}
	v, q, _ := m.lastValue(tagID)
	return v, q == 0 && v != nil
}

// occupancyHook runs a space's automation through building automation's
// engine: occupied activates its scene and forces its program's value
// (for at most its override_max_min); vacant activates its vacant scene
// (or deactivates the occupied one, restoring what it found) and ends the
// override.
func occupancyHook(db *sql.DB) func(ctx context.Context, sp *occupancy.Space, occupied bool, now time.Time) string {
	return func(ctx context.Context, sp *occupancy.Space, occupied bool, now time.Time) string {
		if sp.SceneOccupiedID == nil && sp.SceneVacantID == nil && sp.ScheduleID == nil {
			return ""
		}
		if automationRT == nil || !modules.Enabled(ctx, db, sp.OrgID, modules.BuildingAutomation) {
			return "building automation is off: no scene or program run"
		}
		actor := fmt.Sprintf("occupancy: %s", sp.Name)
		var out []string
		scene := func(id int, activate bool) {
			var err error
			if activate {
				_, err = automationRT.ActivateScene(ctx, sp.OrgID, id, automation.TriggerOccupancy, actor)
			} else {
				_, err = automationRT.DeactivateScene(ctx, sp.OrgID, id, automation.TriggerOccupancy, actor)
			}
			out = append(out, occupancy.HookText(map[bool]string{true: "scene", false: "scene off"}[activate], id, err))
		}
		switch {
		case occupied && sp.SceneOccupiedID != nil:
			scene(*sp.SceneOccupiedID, true)
		case !occupied && sp.SceneVacantID != nil:
			scene(*sp.SceneVacantID, true)
		case !occupied && sp.SceneOccupiedID != nil:
			scene(*sp.SceneOccupiedID, false)
		}
		if sp.ScheduleID != nil {
			var err error
			if occupied {
				var v interface{}
				_ = json.Unmarshal(sp.OverrideValue, &v)
				_, _, err = automationRT.SetOverride(ctx, sp.OrgID, *sp.ScheduleID, &automation.OverrideRequest{Value: v, Minutes: sp.OverrideMaxMin,
					Reason: "occupied"}, actor, now)
			} else {
				_, _, err = automationRT.CancelOverride(ctx, sp.OrgID, *sp.ScheduleID, actor, now)
			}
			out = append(out, occupancy.HookText(map[bool]string{true: "override", false: "override end"}[occupied], *sp.ScheduleID, err))
		}
		text := ""
		for i, s := range out {
			if i > 0 {
				text += "; "
			}
			text += s
		}
		return text
	}
}

// specialAlarms files the special systems' alarms as alarm_events rows
// and sends each change through the path every alarm takes.
type specialAlarms struct{ db *sql.DB }

func (a specialAlarms) Open(ctx context.Context, tagID int, alarmType, severity, message string, at time.Time) (int, error) {
	id, err := alarms.OpenEvent(ctx, a.db, tagID, alarmType, severity, message, 1, at)
	if err != nil {
		return 0, err
	}
	fanOutAlarm(ctx, a.db, id, tagID, "ACTIVE", alarmType, severity, message, 1, at)
	return id, nil
}

func (a specialAlarms) Clear(ctx context.Context, eventID int, message string, at time.Time) error {
	if err := alarms.ClearEvent(ctx, a.db, eventID, at); err != nil {
		return err
	}
	var tag int
	var typ, sev string
	if a.db.QueryRowContext(ctx, `SELECT tag_id, alarm_type, severity FROM alarm_events WHERE id = $1 LIMIT 1`, eventID).Scan(&tag, &typ, &sev) == nil {
		fanOutAlarm(ctx, a.db, eventID, tag, "CLEARED", typ, sev, message, 0, at)
	}
	return nil
}
