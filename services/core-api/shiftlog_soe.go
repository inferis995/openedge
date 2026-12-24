package main

import (
	"context"
	"database/sql"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/shiftlog"
	"github.com/ralph/industrial-edge-middleware/internal/soe"
)

// The shift logbook (module shift_log, docs/modules/SHIFT_LOG.md) and the
// sequence of events (module soe, docs/modules/SOE.md).
//
// The logbook's automatic entries follow the audit trail and the alarms on
// the active server (internal/shiftlog). The SOE recorder sees every value of
// the namespace (handleUNSMessage) on every server and keeps the changes of
// the soe tags; two servers write one row per change.

// soeRecorder is the recorder, for the namespace's value handler (the MQTT
// workers start before the routes are registered).
var soeRecorder atomic.Pointer[soe.Recorder]

// soeObserve hands one namespace value to the recorder.
func soeObserve(payload []byte, retained bool) {
	if r := soeRecorder.Load(); r != nil {
		r.Observe(payload, retained, time.Now())
	}
}

func registerShiftLogSOE(router *gin.Engine, database *sql.DB, node *cluster.Node) {
	admin := middleware.RequireRole(models.RoleAdmin)
	// Operators (and administrators) write; an assessor only reads.
	writer := middleware.RequireRole(models.RoleUser)

	slh := handlers.NewShiftLogHandler(database)
	shiftLog := router.Group("/api/shift-log", middleware.GlobalRateLimit())
	shiftLog.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.ShiftLog))
	{
		shiftLog.GET("/entries", slh.ListEntries)
		shiftLog.POST("/entries", writer, slh.AddEntry)
		shiftLog.GET("/entries/:id", slh.GetEntry)
		shiftLog.POST("/entries/:id/ack", writer, slh.AckHandover)
		shiftLog.GET("/current", slh.Current)
		shiftLog.GET("/export.csv", slh.Export)
		shiftLog.GET("/export.pdf", slh.Export)
		shiftLog.GET("/verify", admin, slh.Verify)
		shiftLog.GET("/settings", slh.GetSettings)
		shiftLog.PUT("/settings", admin, slh.SaveSettings)
	}
	follower := &shiftlog.Follower{Store: slh.Store, Active: func(ctx context.Context) bool { return active(ctx, node) }}
	bg.Loop(context.Background(), "shift log", func(ctx context.Context) { follower.Run(ctx, 10*time.Second) })

	rec := soe.NewRecorder(database)
	rec.Start(context.Background(), 30*time.Second)
	soeRecorder.Store(rec)
	sh := &handlers.SOEHandler{DB: database, Reload: func() { rec.Reload(context.Background()) }}
	soeAPI := router.Group("/api/soe", middleware.GlobalRateLimit())
	soeAPI.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.SOE))
	{
		soeAPI.GET("/events", sh.Events)
		soeAPI.GET("/export.csv", sh.Export)
		soeAPI.GET("/export.pdf", sh.Export)
		soeAPI.GET("/tags", sh.Tags)
		soeAPI.PUT("/tags/:id", admin, sh.SetTag)
	}
}
