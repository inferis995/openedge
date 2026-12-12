package main

import (
	"database/sql"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
)

// Bulk engineering (internal/engineering, docs/modules/ENGINEERING.md):
// point templates instantiated in bulk, BACnet EDE import, Project Haystack
// tagging, export and import, bulk rename, retag and delete, and a
// read-only Haystack API. Previews are open to whoever sees the module;
// applying anything is for administrators.
func registerEngineering(router *gin.Engine, database *sql.DB, mqttClient *mqtt.Client) {
	h := &handlers.EngineeringHandler{DB: database}
	if mqttClient != nil {
		h.MQTT = mqttClient
	}
	admin := middleware.RequireRole(models.RoleAdmin)

	engGrp := router.Group("/api/engineering", middleware.GlobalRateLimit())
	engGrp.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Engineering))
	{
		engGrp.GET("/templates", h.ListTemplates)
		engGrp.GET("/templates/draft", h.DraftTemplate)
		engGrp.GET("/templates/:key", h.GetTemplate)
		engGrp.POST("/templates", admin, h.SaveTemplate)
		engGrp.DELETE("/templates/:key", admin, h.DeleteTemplate)
		engGrp.POST("/preview", h.PreviewInstances)
		engGrp.POST("/apply", admin, h.ApplyInstances)
		engGrp.POST("/ede/preview", h.PreviewEDE)
		engGrp.POST("/ede/apply", admin, h.ApplyEDE)
		engGrp.POST("/bacnet/preview", h.PreviewScan)
		engGrp.POST("/bacnet/apply", admin, h.ApplyScan)
		engGrp.POST("/haystack/preview", h.PreviewHaystack)
		engGrp.POST("/haystack/apply", admin, h.ApplyHaystack)
		engGrp.GET("/haystack/export", h.ExportHaystack)
		engGrp.GET("/haystack/mapping", h.HaystackMapping)
		engGrp.PUT("/haystack/mapping", admin, h.SaveHaystackMapping)
		engGrp.PUT("/points/:id/haystack", admin, h.SetPointMarkers)
		engGrp.PUT("/machines/:id/haystack", admin, h.SetMachineMarkers)
		engGrp.POST("/rename/preview", h.PreviewRename)
		engGrp.POST("/rename/apply", admin, h.ApplyRename)
		engGrp.POST("/delete/preview", h.PreviewDelete)
		engGrp.POST("/delete/apply", admin, h.ApplyDelete)
		engGrp.GET("/runs", h.Runs)
	}
	// The read-only subset of the Haystack HTTP API: about and read by filter.
	haystackGrp := router.Group("/api/haystack", middleware.GlobalRateLimit())
	haystackGrp.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Engineering))
	{
		haystackGrp.GET("/about", h.HaystackAbout)
		haystackGrp.GET("/read", h.HaystackRead)
	}
}
