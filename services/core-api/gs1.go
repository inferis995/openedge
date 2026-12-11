package main

import (
	"database/sql"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/mes"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// registerGS1 mounts GS1 identification (docs/modules/GS1.md): the settings and
// the reading of a scanned code with the item master, the labels of
// articles and lots behind their modules.
func registerGS1(router *gin.Engine, database *sql.DB) {
	h := &handlers.GS1Handler{DB: database, Store: &mes.Store{DB: database, CF: customfields.For(database)}}
	admin := middleware.RequireRole(models.RoleAdmin)

	gs1Grp := router.Group("/api/gs1", middleware.GlobalRateLimit())
	gs1Grp.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.ProductionOrders))
	{
		gs1Grp.GET("/settings", h.GetSettings)
		gs1Grp.PUT("/settings", admin, h.SaveSettings)
		gs1Grp.POST("/parse", h.Parse)
	}
	gs1Art := router.Group("/api/articles", middleware.GlobalRateLimit())
	gs1Art.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.ProductionOrders))
	gs1Art.GET("/:id/gs1", h.ArticleLabel)

	gs1Trace := router.Group("/api/traceability", middleware.GlobalRateLimit())
	gs1Trace.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Traceability))
	gs1Trace.GET("/lots/:id/gs1", h.LotLabel)
}
