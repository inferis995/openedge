package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"os"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/batch"
	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/mes"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// ISA-88 batch control (docs/modules/BATCH.md): its routes, its engine, and what it
// says on the namespace, on each unit (machine) a batch runs on:
//
//	…/{machine}/_batch          retained: the batch running on the unit, its phases there
//	…/{machine}/_events/batch   each command, state change, phase transition, deviation, material

// registerBatch mounts the batch routes behind the batch module and starts
// the engine.
func registerBatch(router *gin.Engine, database *sql.DB, rs *reports.Service) {
	ms := &mes.Store{DB: database, CF: customfields.For(database)}
	ms.Hooks = mes.Hooks{OrderChanged: orderChanged, OperationChanged: operationChanged, CurrentValue: currentValue,
		Kick: func() {
			if rt := mesRuntime.Load(); rt != nil {
				rt.Kick()
			}
		}}
	kick := make(chan struct{}, 1)
	st := &batch.Store{DB: database, MES: ms}
	st.Hooks = batch.Hooks{
		Write: batchWrite,
		Value: currentValue,
		Changed: func(org int, b *batch.Batch, event string, ph *batch.PhaseRun, previous string) {
			publishBatch(org, b, event, ph, previous)
		},
		Kick: func() {
			select {
			case kick <- struct{}{}:
			default:
			}
		},
	}
	h := &handlers.BatchHandler{Store: st, Reports: rs}
	admin := middleware.RequireRole(models.RoleAdmin)
	engineer := middleware.RequirePermission(database, middleware.PermManageRecipes)
	operator := middleware.RequirePermission(database, middleware.PermWriteTags)

	equipment := router.Group("/api/batch-equipment", middleware.GlobalRateLimit())
	equipment.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Batch))
	{
		equipment.GET("/classes", h.ListClasses)
		equipment.POST("/classes", admin, h.SaveClass)
		equipment.GET("/classes/:id", h.GetClass)
		equipment.PUT("/classes/:id", admin, h.SaveClass)
		equipment.DELETE("/classes/:id", admin, h.DeleteClass)
	}
	batchRecipes := router.Group("/api/batch-recipes", middleware.GlobalRateLimit())
	batchRecipes.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Batch))
	{
		batchRecipes.GET("", h.ListRecipes)
		batchRecipes.POST("", engineer, h.CreateRecipe)
		batchRecipes.POST("/validate", h.Validate)
		batchRecipes.GET("/:id", h.GetRecipe)
		batchRecipes.PUT("/:id", engineer, h.UpdateRecipe)
		batchRecipes.DELETE("/:id", engineer, h.DeleteRecipe)
		batchRecipes.GET("/:id/compare", h.Compare)
		batchRecipes.POST("/:id/versions", engineer, h.NewVersion)
		batchRecipes.GET("/:id/versions/:v", h.GetVersion)
		batchRecipes.PUT("/:id/versions/:v", engineer, h.UpdateVersion)
		batchRecipes.DELETE("/:id/versions/:v", engineer, h.DeleteVersion)
		batchRecipes.POST("/:id/versions/:v/actions", engineer, h.VersionAction)
	}
	batches := router.Group("/api/batches", middleware.GlobalRateLimit())
	batches.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Batch))
	{
		batches.GET("", h.ListBatches)
		batches.GET("/active", h.ActiveOnUnit)
		batches.GET("/lots/:lot", h.LotBatches)
		batches.POST("", operator, h.CreateBatch)
		batches.GET("/:id", h.GetBatch)
		// The operator's commands and confirmations write to the PLCs: the
		// permission of a tag write (and of a recipe load).
		batches.POST("/:id/commands", operator, h.Command)
		batches.PUT("/:id/parameters", operator, h.SetParameters)
		batches.POST("/:id/phases/:phase/confirm", operator, h.Confirm)
		// Materials, deviations and notes: any member (an operator at the
		// unit); closing a deviation and releasing the record are QA's.
		batches.POST("/:id/materials", h.RecordMaterial)
		batches.POST("/:id/deviations", h.AddDeviation)
		batches.POST("/:id/deviations/:dev/close", engineer, h.CloseDeviation)
		batches.POST("/:id/comments", h.AddComment)
		batches.GET("/:id/record", h.Record)
		batches.POST("/:id/release", engineer, h.Release)
		batches.GET("/:id/report.pdf", h.ReportPDF)
	}

	interval := time.Second
	if d, err := time.ParseDuration(os.Getenv("OPENEDGE_BATCH_TICK")); err == nil && d >= 100*time.Millisecond {
		interval = d
	}
	bg.Loop(context.Background(), "batch", func(ctx context.Context) { st.Run(ctx, interval, kick) })
}

// batchWrite downloads a phase's values through the recipe load's path:
// the driver's acknowledgement for each value.
func batchWrite(ctx context.Context, org int, writes []batch.TagWrite) []batch.WriteResult {
	out := make([]batch.WriteResult, 0, len(writes))
	rh := handlers.Recipes
	if rh == nil {
		for _, w := range writes {
			out = append(out, batch.WriteResult{TagID: w.TagID, Value: w.Value, Error: "the write path is not ready"})
		}
		return out
	}
	list := make([]handlers.TagValue, len(writes))
	vals := map[int]string{}
	for i, w := range writes {
		list[i] = handlers.TagValue{TagID: w.TagID, Value: w.Value}
		vals[w.TagID] = w.Value
	}
	for _, r := range rh.WriteTagValues(handlers.WithWriteSource(ctx, "batch:org-"+strconv.Itoa(org)), org, list) {
		out = append(out, batch.WriteResult{TagID: r.TagID, Alias: r.TagAlias, Value: vals[r.TagID], OK: r.OK, Error: r.Error})
	}
	return out
}

// BatchPhasePayload is a phase in …/_batch and in the events.
type BatchPhasePayload struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	State   string `json:"state"`
	Waiting bool   `json:"waiting,omitempty"`
}

// BatchPayload is …/{machine}/_batch.
type BatchPayload struct {
	BatchID   int64               `json:"batch_id,omitempty"`
	Code      string              `json:"code,omitempty"`
	Recipe    string              `json:"recipe,omitempty"`
	Version   int                 `json:"version,omitempty"`
	Product   string              `json:"product,omitempty"`
	Order     string              `json:"order,omitempty"`
	Status    string              `json:"status"`
	Unit      string              `json:"unit_procedure,omitempty"`
	Progress  float64             `json:"progress"`
	Phases    []BatchPhasePayload `json:"phases,omitempty"`
	StartedAt *time.Time          `json:"started_at,omitempty"`
	Ts        int64               `json:"ts"`
}

// publishBatch publishes a batch's change on each of its units: the
// retained …/_batch (none once the batch has ended) and the event.
func publishBatch(org int, b *batch.Batch, event string, ph *batch.PhaseRun, previous string) {
	now := time.Now().UnixMilli()
	for up, asset := range b.Units {
		m, node := mesMachineNode(org, asset)
		if node == nil {
			continue
		}
		cur := BatchPayload{Status: "none", Ts: now}
		if batch.Active(b.Status) || b.Status == batch.StateIdle && event != batch.EvCreated {
			cur = BatchPayload{BatchID: b.ID, Code: b.Code, Recipe: b.RecipeCode, Version: b.Version, Product: b.Product, Order: b.OrderCode,
				Status: b.Status, Unit: up, Progress: b.Progress, StartedAt: b.StartedAt, Ts: now}
			for i := range b.Phases {
				p := &b.Phases[i]
				if p.UPKey == up {
					cur.Phases = append(cur.Phases, BatchPhasePayload{Key: p.Key, Name: p.Name, State: p.State, Waiting: p.Waiting})
				}
			}
		}
		if batch.Active(b.Status) || batch.Final(b.Status) {
			if doc, err := json.Marshal(cur); err == nil {
				if err := uns.PublishRetained(m.pub, node.Batch(), doc); err != nil {
					log.Printf("[BATCH] %s: %v", node.Batch(), err)
				}
			}
		}
		if ph != nil && ph.UPKey != up {
			continue // a phase's event goes to its own unit
		}
		ev := map[string]interface{}{"batch_id": b.ID, "code": b.Code, "recipe": b.RecipeCode, "version": b.Version, "event": event,
			"status": b.Status, "previous": previous, "ts": now}
		if ph != nil {
			ev["phase"] = BatchPhasePayload{Key: ph.Key, Name: ph.Name, State: ph.State, Waiting: ph.Waiting}
		}
		_ = uns.PublishEvent(m.pub, node.Event("batch"), ev)
	}
}
