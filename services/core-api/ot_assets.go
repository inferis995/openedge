package main

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/assessment"
	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/netguard"
	"github.com/ralph/industrial-edge-middleware/internal/otassets"
	"github.com/ralph/industrial-edge-middleware/internal/otident"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// The OT asset inventory with its vulnerabilities, and the IEC 62443-3-2
// zones and conduits, of the Sicurezza OT pack (docs/modules/OT_ASSETS.md). Like
// the assessments, an assessor assigned to the organization works in it
// through these routes (handlers.AssessmentOrgContext): as an assessor,
// whatever its role at home. Customers' users read.
//
// Background jobs (one server at a time, cluster.Exclusive): what OpenEdge
// knows merged into the inventories every 30 minutes, the identify step of
// the gateways that have it on when it is due, the advisory feeds switched
// on once a day.
func registerOTAssets(router *gin.Engine, database *sql.DB, mqttClient *mqtt.Client, rs *reports.Service) {
	access := &assessment.Store{DB: database}
	st := &otassets.Store{DB: database}
	h := &handlers.OTAssetsHandler{Store: st, Access: access, Reports: rs,
		Client: func() *http.Client { return netguard.NewClient(60 * time.Second) }}
	if mqttClient != nil {
		h.Publish = mqttClient.Publish
	}

	ota := router.Group("/api/ot-assets", middleware.GlobalRateLimit())
	ota.Use(middleware.RequireAuth, handlers.AssessmentOrgContext(access), middleware.RequireModule(database, modules.OTAssets))
	{
		ota.GET("/me", h.Me)
		ota.GET("/options", h.Options)
		ota.GET("/people", h.People)
		ota.GET("/export.csv", h.Export)
		ota.GET("/report.pdf", h.Report)
		ota.POST("/report", h.ArchiveReport)
		ota.POST("/sync", h.Sync)
		ota.POST("/import/preview", h.PreviewImport)
		ota.POST("/import/zeek", h.ImportZeek)
		ota.POST("/import/:iid/commit", h.CommitImport)
		ota.GET("/imports", h.Imports)
		ota.GET("/flows", h.Flows)
		// The identify step of the drivers: off per gateway until switched on.
		ota.GET("/identify", h.Identify)
		ota.PUT("/identify/:gateway_id", h.SetIdentify)
		ota.POST("/identify/:gateway_id/run", h.RunIdentify)
		// Advisories, feeds and the vulnerabilities matched to the assets.
		ota.GET("/advisories", h.Advisories)
		ota.POST("/advisories", h.ImportAdvisories)
		ota.GET("/advisories/:aid", h.Advisory)
		ota.DELETE("/advisories/:aid", h.DeleteAdvisory)
		ota.GET("/feeds", h.Feeds)
		ota.POST("/feeds", h.SaveFeed)
		ota.PUT("/feeds/:fid", h.SaveFeed)
		ota.DELETE("/feeds/:fid", h.DeleteFeed)
		ota.POST("/feeds/:fid/fetch", h.FetchFeed)
		ota.GET("/vulnerabilities", h.Vulnerabilities)
		ota.POST("/vulnerabilities/match", h.Match)
		ota.PUT("/vulnerabilities/:mid", h.Decide)
		ota.POST("/vulnerabilities/:mid/action", h.CreateAction)
		// The assets.
		ota.GET("", h.List)
		ota.POST("", h.Create)
		ota.GET("/:id", h.Get)
		ota.PUT("/:id", h.Update)
		ota.DELETE("/:id", h.Delete)
		ota.POST("/:id/resolve", h.Resolve)
		ota.POST("/:id/files", h.AddFile)
		ota.GET("/:id/files/:fid", h.GetFile)
		ota.DELETE("/:id/files/:fid", h.DeleteFile)
	}

	otz := router.Group("/api/ot-zones", middleware.GlobalRateLimit())
	otz.Use(middleware.RequireAuth, handlers.AssessmentOrgContext(access), middleware.RequireModule(database, modules.OTZones))
	{
		otz.GET("/diagram", h.Diagram)
		otz.PUT("/layout", h.SaveLayout)
		otz.GET("/findings", h.Findings)
		otz.POST("/assets", h.MoveAssets)
		otz.GET("/assessment-zones", h.AssessmentZones)
		otz.GET("/conduits", h.Conduits)
		otz.POST("/conduits", h.SaveConduit)
		otz.PUT("/conduits/:cid", h.SaveConduit)
		otz.DELETE("/conduits/:cid", h.DeleteConduit)
		otz.GET("", h.Zones)
		otz.POST("", h.SaveZone)
		otz.GET("/:id", h.Zone)
		otz.PUT("/:id", h.SaveZone)
		otz.DELETE("/:id", h.DeleteZone)
		otz.POST("/:id/link", h.LinkAssessment)
		otz.POST("/:id/sync-sl", h.SyncSL)
	}

	bg.Loop(context.Background(), "ot assets", func(ctx context.Context) { otAssetJobs(ctx, database, st, h.Publish) })
}

// otAssetJobs runs the inventory's periodic work.
func otAssetJobs(ctx context.Context, db *sql.DB, st *otassets.Store, publish func(string, interface{}) error) {
	tick := time.NewTicker(5 * time.Minute)
	defer tick.Stop()
	var lastSync, lastFeeds time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		now := time.Now()
		if publish != nil {
			_, _ = cluster.Exclusive(ctx, db, "ot-identify", func(ctx context.Context) { otIdentifyDue(ctx, db, publish) })
		}
		if now.Sub(lastSync) >= 30*time.Minute {
			lastSync = now
			_, _ = cluster.Exclusive(ctx, db, "ot-sync", func(ctx context.Context) { otSyncAll(ctx, db, st) })
		}
		if now.Sub(lastFeeds) >= time.Hour {
			lastFeeds = now
			_, _ = cluster.Exclusive(ctx, db, "ot-feeds", func(ctx context.Context) { otFetchFeeds(ctx, db, st) })
		}
	}
}

// otOrgOfGateway answers a gateway's organization.
func otOrgOfGateway(ctx context.Context, db *sql.DB, gw int) int {
	var org int
	_ = db.QueryRowContext(ctx, `SELECT s.org_id FROM gateways g JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE g.id = $1`, gw).Scan(&org)
	return org
}

func otIdentifyDue(ctx context.Context, db *sql.DB, publish func(string, interface{}) error) {
	due, err := otassets.DueIdentify(ctx, db)
	if err != nil {
		log.Printf("[OT] identify: %v", err)
		return
	}
	for _, gw := range due {
		if org := otOrgOfGateway(ctx, db, gw); org == 0 || !modules.Enabled(ctx, db, org, modules.OTAssets) {
			continue
		}
		if err := publish(otident.Topic(gw), "{}"); err != nil {
			log.Printf("[OT] identify gateway %d: %v", gw, err)
		}
	}
}

func otSyncAll(ctx context.Context, db *sql.DB, st *otassets.Store) {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT s.org_id FROM gateways g JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE EXISTS (SELECT 1 FROM ot_assets x WHERE x.org_id = s.org_id) ORDER BY 1`)
	if err != nil {
		log.Printf("[OT] sync: %v", err)
		return
	}
	var orgs []int
	for rows.Next() {
		var o int
		if rows.Scan(&o) == nil {
			orgs = append(orgs, o)
		}
	}
	_ = rows.Close()
	for _, org := range orgs {
		if !modules.Enabled(ctx, db, org, modules.OTAssets) {
			continue
		}
		// Only organizations that started an inventory: the first sync is a
		// person's (Sincronizza da OpenEdge).
		if _, err := st.Sync(ctx, org, "system"); err != nil {
			log.Printf("[OT] sync org %d: %v", org, err)
			continue
		}
		if _, err := st.RunMatching(ctx, org); err != nil {
			log.Printf("[OT] matching org %d: %v", org, err)
		}
	}
}

func otFetchFeeds(ctx context.Context, db *sql.DB, st *otassets.Store) {
	due, err := otassets.DueFeeds(ctx, db)
	if err != nil {
		log.Printf("[OT] feeds: %v", err)
		return
	}
	client := netguard.NewClient(60 * time.Second)
	for _, f := range due {
		org := int(f[0])
		if !modules.Enabled(ctx, db, org, modules.OTAssets) {
			continue
		}
		if _, err := st.Fetch(ctx, org, f[1], client, nil); err != nil {
			log.Printf("[OT] feed %d of org %d: %v", f[1], org, err)
		}
	}
}
