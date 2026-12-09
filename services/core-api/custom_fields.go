package main

import (
	"context"
	"database/sql"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/mes"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// Custom fields (docs/modules/CUSTOM_FIELDS.md): the definitions and the generic
// values routes (core: every organization has them), and the item master
// (articles, with production orders). The records' own routes take their
// custom values too, through the same engine.

// registerCustomFields mounts /api/custom-fields and /api/articles.
func registerCustomFields(router *gin.Engine, database *sql.DB) {
	customFieldsDB = database
	cf := customfields.For(database)
	h := handlers.NewCustomFieldsHandler(cf)
	articles := &handlers.ArticlesHandler{DB: database, CF: cf}
	h.CreateArticle = articles.Creator
	// A production order whose values changed is published again on its
	// machine (…/_order carries them).
	h.OnChange = func(org int, entity string, id int64) {
		if entity != customfields.ProductionOrder || id <= 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		// Only an active order is the machine's: another one's change must
		// not touch what the machine shows.
		if o, err := (&mes.Store{DB: database, CF: cf}).GetOrder(ctx, org, id); err == nil && mes.Active(o.Status) {
			publishOrder(org, o, "custom", o.Status)
		}
	}
	admin := middleware.RequireRole(models.RoleAdmin)

	grp := router.Group("/api/custom-fields", middleware.GlobalRateLimit())
	grp.Use(middleware.RequireAuth, middleware.OrganizationContext())
	{
		grp.GET("/entities", h.Entities)
		grp.GET("/definitions", h.List)
		grp.POST("/definitions", admin, h.Create)
		grp.GET("/definitions/:id", h.Get)
		grp.PUT("/definitions/:id", admin, h.Update)
		grp.DELETE("/definitions/:id", admin, h.Delete)
		grp.POST("/definitions/:id/restore", admin, h.Restore)
		grp.GET("/definitions/:id/usage", admin, h.Usage)
		grp.GET("/definitions/:id/history", admin, h.History)
		grp.PUT("/order", admin, h.Reorder)
		grp.GET("/presets", admin, h.Presets)
		grp.POST("/presets/:key", admin, h.ApplyPreset)
		grp.GET("/lookup", h.Lookup)
		// The values of one record: any member; each field says who may
		// change it and in which states it is locked.
		grp.GET("/values/:entity/:id", h.GetValues)
		grp.PUT("/values/:entity/:id", h.SetValues)
		grp.GET("/export/:entity", middleware.RequirePermission(database, middleware.PermExportData), h.Export)
		grp.POST("/import/:entity", admin, h.Import)
	}

	art := router.Group("/api/articles", middleware.GlobalRateLimit())
	art.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.ProductionOrders))
	{
		art.GET("", articles.List)
		art.POST("", admin, articles.Create)
		art.GET("/:id", articles.Get)
		art.PUT("/:id", admin, articles.Update)
		art.DELETE("/:id", admin, articles.Delete)
	}
}

// customFieldsDB is the database the namespace reads the definitions from
// (set at start-up).
var customFieldsDB *sql.DB

// publicCustom are the values of a record everybody sees: what the
// namespace carries (nil when none).
func publicCustom(org int, entity string, values map[string]interface{}) map[string]interface{} {
	db := customFieldsDB
	if len(values) == 0 || db == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	defs, err := customfields.For(db).Definitions(ctx, org, entity, false)
	if err != nil {
		return nil
	}
	out := customfields.PublicValues(defs, values)
	if len(out) == 0 {
		return nil
	}
	return out
}
