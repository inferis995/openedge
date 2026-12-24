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
	"github.com/ralph/industrial-edge-middleware/internal/netguard"
	"github.com/ralph/industrial-edge-middleware/internal/nis2"
	"github.com/ralph/industrial-edge-middleware/internal/otassets"
	"github.com/ralph/industrial-edge-middleware/internal/otids"
	"github.com/ralph/industrial-edge-middleware/internal/otrisk"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// The passive IDS (docs/modules/OT_IDS.md) and the risk assessment (docs/modules/OT_RISK.md)
// of the Sicurezza OT pack. Like the inventory, an assessor assigned to the
// organization works in them through these routes; customers' users read.
// The sensors post their batches to /api/ot-ids/ingest with their own
// token (no user session), gated by the module like every other route.
//
// The IDS's detections become alarms through alarm_events and the path
// every alarm takes (fanOutAlarm); the NIS2 incident module opens their
// incidents (nis2.IDSIncidentOpener, for the organizations that have it on).
//
// Background jobs (one server at a time): a sensor silent longer than its
// organization allows is a detection, checked every minute; the batches'
// record and old detections are pruned once a day.
func registerOTIDSRisk(router *gin.Engine, database *sql.DB, rs *reports.Service) {
	access := &assessment.Store{DB: database}
	base := &handlers.OTAssetsHandler{Store: &otassets.Store{DB: database}, Access: access, Reports: rs,
		Client: func() *http.Client { return netguard.NewClient(60 * time.Second) }}
	ids := &otids.Store{DB: database, Alarms: &otids.DBAlarms{DB: database,
		Fanout: func(ctx context.Context, eventID, tagID int, status, severity, message string, value float64, at time.Time) {
			fanOutAlarm(ctx, database, eventID, tagID, status, otids.AlarmType, severity, message, value, at)
		}}}
	hi := &handlers.OTIDSHandler{OTAssetsHandler: base, IDS: ids}
	hr := &handlers.OTRiskHandler{OTAssetsHandler: base, Risk: &otrisk.Store{DB: database}}

	// The sensors' ingestion: the token says the sensor and its organization.
	otidsIngest := router.Group("/api/ot-ids/ingest", middleware.GlobalRateLimit())
	otidsIngest.Use(hi.SensorAuth, middleware.RequireModule(database, modules.OTIDS))
	{
		otidsIngest.POST("", hi.Ingest)
	}

	otidsGrp := router.Group("/api/ot-ids", middleware.GlobalRateLimit())
	otidsGrp.Use(middleware.RequireAuth, handlers.AssessmentOrgContext(access), middleware.RequireModule(database, modules.OTIDS))
	{
		otidsGrp.GET("/me", hi.Me)
		otidsGrp.GET("/summary", hi.Summary)
		otidsGrp.GET("/settings", hi.Settings)
		otidsGrp.PUT("/settings", hi.SaveSettings)
		otidsGrp.POST("/learn", hi.Learn)
		otidsGrp.GET("/sensors", hi.Sensors)
		otidsGrp.POST("/sensors", hi.SaveSensor)
		otidsGrp.PUT("/sensors/:sid", hi.SaveSensor)
		otidsGrp.DELETE("/sensors/:sid", hi.DeleteSensor)
		otidsGrp.POST("/sensors/:sid/token", hi.RotateToken)
		otidsGrp.GET("/detections", hi.Detections)
		otidsGrp.POST("/detections/bulk", hi.Bulk)
		otidsGrp.GET("/detections/:did", hi.Detection)
		otidsGrp.POST("/detections/:did/action", hi.Act)
		otidsGrp.POST("/detections/:did/incident", hi.Incident)
		otidsGrp.GET("/baseline", hi.Baseline)
		otidsGrp.DELETE("/baseline/:bid", hi.DeleteBaseline)
	}

	otriskGrp := router.Group("/api/ot-risk", middleware.GlobalRateLimit())
	otriskGrp.Use(middleware.RequireAuth, handlers.AssessmentOrgContext(access), middleware.RequireModule(database, modules.OTRisk))
	{
		otriskGrp.GET("/me", hr.Me)
		otriskGrp.GET("/settings", hr.Settings)
		otriskGrp.PUT("/settings", hr.SaveSettings)
		otriskGrp.GET("/threats", hr.Threats)
		otriskGrp.POST("/threats", hr.SaveThreat)
		otriskGrp.PUT("/threats/:tid", hr.SaveThreat)
		otriskGrp.DELETE("/threats/:tid", hr.DeleteThreat)
		otriskGrp.GET("/countermeasure-options", hr.Options)
		otriskGrp.GET("/heatmap", hr.HeatMap)
		otriskGrp.GET("/sl", hr.SL)
		otriskGrp.POST("/sl/:zid/apply", hr.ApplySL)
		otriskGrp.GET("/reviews", hr.Reviews)
		otriskGrp.POST("/reviews", hr.CreateReview)
		otriskGrp.GET("/reviews/:vid", hr.Review)
		otriskGrp.GET("/report.pdf", hr.Report)
		otriskGrp.POST("/report", hr.ArchiveReport)
		otriskGrp.GET("/risks", hr.List)
		otriskGrp.POST("/risks", hr.Save)
		otriskGrp.GET("/risks/:rid", hr.Get)
		otriskGrp.PUT("/risks/:rid", hr.Save)
		otriskGrp.DELETE("/risks/:rid", hr.Delete)
		otriskGrp.POST("/risks/:rid/accept", hr.Accept)
		otriskGrp.POST("/risks/:rid/revoke", hr.Revoke)
		otriskGrp.POST("/risks/:rid/actions", hr.AddAction)
	}

	// The NIS2 incident module opens the detections' incidents (docs/modules/OT_IDS.md).
	otids.SetIncidentOpener(nis2.IDSIncidentOpener(database))

	bg.Loop(context.Background(), "ot monitoring", func(ctx context.Context) { otIDSJobs(ctx, database, ids) })
}

// otIDSJobs runs the IDS's periodic work.
func otIDSJobs(ctx context.Context, db *sql.DB, st *otids.Store) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	var lastPrune time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		_, _ = cluster.Exclusive(ctx, db, "ot-ids-offline", func(ctx context.Context) {
			if err := st.CheckOffline(ctx, func(org int) bool { return modules.Enabled(ctx, db, org, modules.OTIDS) }); err != nil {
				log.Printf("[OT-IDS] offline sensors: %v", err)
			}
		})
		if time.Since(lastPrune) >= 24*time.Hour {
			lastPrune = time.Now()
			_, _ = cluster.Exclusive(ctx, db, "ot-ids-prune", func(ctx context.Context) {
				if err := st.Prune(ctx); err != nil {
					log.Printf("[OT-IDS] prune: %v", err)
				}
			})
		}
	}
}
