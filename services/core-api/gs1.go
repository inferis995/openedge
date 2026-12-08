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

// registerGS1 mounts GS1 identification (docs/GS1.md): the settings and
// the reading of a scanned code with the item master, the labels of
// articles and lots behind their modules.
func registerGS1(router *gin.Engine, database *sql.DB) {
	h := &handlers.GS1Handler{DB: database, Store: &mes.Store{DB: database, CF: customfields.For(database)}}
	admin := middleware.RequireRole(models.RoleAdmin)

	grp := router.Group("/api/gs1", middleware.GlobalRateLimit())
	grp.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.ProductionOrders))
	{
		grp.GET("/settings", h.GetSettings)
		grp.PUT("/settings", admin, h.SaveSettings)
		grp.POST("/parse", h.Parse)
	}
	art := router.Group("/api/articles", middleware.GlobalRateLimit())
	art.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.ProductionOrders))
	art.GET("/:id/gs1", h.ArticleLabel)

	trace := router.Group("/api/traceability", middleware.GlobalRateLimit())
	trace.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Traceability))
	trace.GET("/lots/:id/gs1", h.LotLabel)
}
