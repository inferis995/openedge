package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/apikeys"
	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/resources"
)

// The module resources (docs/modules/RESOURCES.md): its routes and its two
// jobs, on the active server, one at a time:
//
//   - the commands: every resource is put in the state its bookings (or the
//     override) call for, through the platform's write path, audited;
//   - the connectors: the bookings are read from the other systems, each on
//     its interval.

// bookedResources is what the jobs share.
type bookedResources struct {
	db    *sql.DB
	mqtt  *mqtt.Client
	store *resources.Store
	// kick has the resources commanded at once.
	kick chan struct{}
}

func registerResources(router *gin.Engine, database *sql.DB, mqttClient *mqtt.Client, node *cluster.Node) {
	b := &bookedResources{db: database, mqtt: mqttClient, store: &resources.Store{DB: database}, kick: make(chan struct{}, 1)}
	h := &handlers.ResourcesHandler{Store: b.store, Kick: b.wake}
	admin := middleware.RequireRole(models.RoleAdmin)
	resourcesGroup := router.Group("/api/resources", middleware.GlobalRateLimit())
	resourcesGroup.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Resources))
	{
		resourcesGroup.GET("", h.ListResources)
		resourcesGroup.POST("", admin, h.SaveResource)
		resourcesGroup.PUT("/:id", admin, h.SaveResource)
		resourcesGroup.DELETE("/:id", admin, h.DeleteResource)
		// The operator's override writes the plant.
		resourcesGroup.PUT("/:id/mode", middleware.RequirePermission(database, middleware.PermWriteTags), h.SetMode)
		resourcesGroup.GET("/:id/plan", h.Plan)
		resourcesGroup.GET("/actions", h.Actions)
		resourcesGroup.GET("/settings", h.GetSettings)
		resourcesGroup.PUT("/settings", admin, h.PutSettings)
		resourcesGroup.GET("/services", h.ListServices)
		resourcesGroup.POST("/services", admin, h.SaveService)
		resourcesGroup.PUT("/services/:id", admin, h.SaveService)
		resourcesGroup.DELETE("/services/:id", admin, h.DeleteService)
		resourcesGroup.GET("/bookings", h.ListBookings)
		// A member books, and what is booked is made ready.
		resourcesGroup.POST("/bookings", h.SaveBooking)
		resourcesGroup.PUT("/bookings/:id", h.SaveBooking)
		resourcesGroup.DELETE("/bookings/:id", admin, h.DeleteBooking)
		resourcesGroup.GET("/customers", h.Customers)
		resourcesGroup.GET("/fields", h.Fields)
		resourcesGroup.GET("/connectors", h.ListConnectors)
		resourcesGroup.POST("/connectors", admin, h.SaveConnector)
		resourcesGroup.GET("/connectors/:id", h.GetConnector)
		resourcesGroup.PUT("/connectors/:id", admin, h.SaveConnector)
		resourcesGroup.DELETE("/connectors/:id", admin, h.DeleteConnector)
		resourcesGroup.POST("/connectors/:id/run", admin, h.RunConnector)
		resourcesGroup.POST("/connectors/:id/import", admin, h.ImportFile)
		resourcesGroup.GET("/charges", h.Charges)
		resourcesGroup.GET("/savings", h.Savings)
		resourcesGroup.GET("/kpis", h.KPIs)
	}
	// The system that keeps the bookings sends them with an organization's
	// API key.
	ingest := router.Group("/api/resources/ingest", middleware.GlobalRateLimit())
	ingest.Use(middleware.RequireAPIKey(database, apikeys.Resources), apiKeyOrganization(), middleware.RequireModule(database, modules.Resources))
	{
		ingest.POST("/bookings", h.IngestBookings)
		ingest.POST("/connectors/:id", h.IngestConnector)
	}

	go runJobKicked(database, node, "resources", envDuration("OPENEDGE_RESOURCES_TICK", 30*time.Second), b.kick, b.run)
	go runJob(database, node, "resources-pull", envDuration("OPENEDGE_RESOURCES_PULL_TICK", time.Minute), b.pull)
}

func (b *bookedResources) wake() {
	select {
	case b.kick <- struct{}{}:
	default:
	}
}

// run commands every resource that is not in the state its bookings (or the
// override) call for. A command that fails is tried again at the next tick.
func (b *bookedResources) run(ctx context.Context) {
	now := time.Now()
	if err := b.store.EndOverrides(ctx, now); err != nil {
		log.Printf("[RESOURCES] overrides: %v", err)
	}
	orgs, err := b.store.Orgs(ctx)
	if err != nil {
		log.Printf("[RESOURCES] %v", err)
		return
	}
	off := modules.OrgsWithout(ctx, b.db, modules.Resources)
	for _, org := range orgs {
		if off[org] {
			continue
		}
		list, err := b.store.Overview(ctx, org, now, 0)
		if err != nil {
			log.Printf("[RESOURCES] organization %d: %v", org, err)
			continue
		}
		for i := range list {
			if r := &list[i]; r.Enabled && r.CommandTagID != nil && r.Desired != r.State {
				b.command(ctx, org, r, now)
			}
		}
	}
}

// command sends one resource's command: a write of its on value, or of its
// off value (or a release), audited as resources:org-{id} and logged in
// resource_actions. A failure is audited when it begins, not at every round
// it repeats.
func (b *bookedResources) command(ctx context.Context, org int, r *resources.Status, now time.Time) {
	on := r.Desired == resources.ModeOn
	a := &resources.Action{Action: r.Desired, Reason: "booking", At: now}
	switch {
	case r.Mode != resources.ModeAuto:
		a.Reason = "manual:" + r.ModeBy
	case r.Window != nil:
		a.BookingID = &r.Window.Bookings[0]
	}
	what := fmt.Sprintf("resource %s %s (%s)", r.Code, r.Desired, a.Reason)
	a.Detail = what
	fresh, err := b.store.Command(ctx, org, &r.Resource, a, func() error { return b.send(ctx, org, &r.Resource, on, now, what) })
	if err != nil {
		log.Printf("[RESOURCES] %s: %v", r.Code, err)
	}
	if fresh && !a.OK {
		action := "tag.write"
		if !on && r.Releases() {
			action = "tag.release"
		}
		audit.LogSystem(b.db, fmt.Sprintf("resources:org-%d", org), audit.Entry{Action: action, Success: false, Details: map[string]interface{}{
			"org_id": org, "tag_id": *r.CommandTagID, "via": "resources", "topic": what, "error": a.Detail}})
	}
}

func (b *bookedResources) send(ctx context.Context, org int, r *resources.Resource, on bool, now time.Time, detail string) error {
	t := writeTarget{QuietFailure: true}
	var driver string
	err := b.db.QueryRowContext(ctx, `SELECT t.id, t.gateway_id, t.code, t.data_type, gw.driver_type FROM tags t
		JOIN gateways gw ON gw.id = t.gateway_id JOIN areas a ON a.id = gw.area_id JOIN sites s ON s.id = a.site_id
		WHERE t.id = $1 AND s.org_id = $2`, *r.CommandTagID, org).Scan(&t.ID, &t.GatewayID, &t.Code, &t.DataType, &driver)
	release := !on && r.Releases()
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return errors.New("the command tag is not a tag of this organization")
	case err != nil:
		return err
	case release && driver != resources.BACnet:
		return fmt.Errorf("a %s point cannot be released: choose off_mode write", driver)
	case b.mqtt == nil:
		return errors.New("no broker")
	case release:
		return sendRelease(b.db, b.mqtt, t, "resources", org, detail)
	}
	value := r.OffValue
	if on {
		value = r.OnValue
	}
	var v interface{} = value
	if t.DataType == "BOOL" {
		v = value != 0
	}
	return sendWrite(b.db, b.mqtt, t, v, now.UnixMilli(), "resources", org, detail)
}

// pull reads the bookings of the connectors whose interval is up.
func (b *bookedResources) pull(ctx context.Context) {
	list, err := b.store.DueConnectors(ctx, time.Now())
	if err != nil {
		log.Printf("[RESOURCES] connectors: %v", err)
		return
	}
	off := modules.OrgsWithout(ctx, b.db, modules.Resources)
	for i := range list {
		c := &list[i]
		if off[c.OrgID] {
			continue
		}
		res, err := b.pullOne(ctx, c)
		if err != nil {
			log.Printf("[RESOURCES] connector %s: %v", c.Name, err)
			continue
		}
		if res.Created+res.Updated > 0 {
			log.Printf("[RESOURCES] connector %s: %d new, %d updated", c.Name, res.Created, res.Updated)
			b.wake()
		}
	}
}

// pullOne reads one connector's bookings: whatever its answer does to the
// reading, the other connectors have their turn.
func (b *bookedResources) pullOne(ctx context.Context, c *resources.Connector) (res *resources.ImportResult, err error) {
	defer func() {
		if p := recover(); p != nil {
			bg.Recovered("resources-pull", p)
			err = fmt.Errorf("reading it: %v", p)
		}
	}()
	return b.store.Pull(ctx, c.OrgID, c)
}

// sendRelease gives back the command the platform holds on a BACnet point
// (the point returns to its schedule or relinquish default), with the same
// checks as a write; a failure is the caller's to audit.
func sendRelease(db *sql.DB, mqttClient *mqtt.Client, tag writeTarget, via string, orgID int, detail string) error {
	if err := handlers.GatewayAcceptsWrites(context.Background(), db, tag.GatewayID, tag.Code); err != nil {
		return err
	}
	// Giving a point back changes what the device does, as a write does: a
	// tag whose writes need a signature is refused here too.
	if handlers.Signatures.WriteNeedsSignature(context.Background(), orgID, tag.ID) {
		log.Printf("[WRITE CMD] REJECTED release of tag %d: it needs a signature", tag.ID)
		return errors.New("writes to this tag need an electronic signature (Compliance pack): write it from the OpenEdge interface")
	}
	cmd := models.NewWriteCommand(tag.ID, tag.Code, nil, tag.DataType)
	cmd.Release = true
	payload, _ := json.Marshal(cmd)
	if err := mqttClient.Publish(fmt.Sprintf("cmd/write/%d", tag.GatewayID), string(payload)); err != nil {
		return err
	}
	audit.LogSystem(db, fmt.Sprintf("%s:org-%d", via, orgID), audit.Entry{Action: "tag.release", Success: true, Details: map[string]interface{}{
		"tag_id": tag.ID, "code": tag.Code, "gateway_id": tag.GatewayID, "via": via, "topic": detail}})
	return nil
}
