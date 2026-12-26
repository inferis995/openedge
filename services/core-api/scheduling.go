package main

import (
	"context"
	"database/sql"
	"log"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/mes"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/scheduling"
)

// Production scheduling (docs/modules/SCHEDULING.md): plans, the Gantt's moves,
// publishing. A published plan writes the planned start and end of the
// orders and operations; the namespace's …/_order carries them.

// plannedOps are the planned start and end of the operations of the
// published plans, by operation id (nil until loaded).
var plannedOps atomic.Pointer[map[int64][2]time.Time]

// plannedOf is an operation's planned start and end, when a published plan has it.
func plannedOf(opID int64) (*time.Time, *time.Time) {
	m := plannedOps.Load()
	if m == nil {
		return nil, nil
	}
	v, ok := (*m)[opID]
	if !ok {
		return nil, nil
	}
	a, b := v[0], v[1]
	return &a, &b
}

func refreshPlannedOps(st *scheduling.Store) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	m, err := st.PlannedOperations(ctx)
	if err != nil {
		log.Printf("[SCHED] planned operations: %v", err)
		return
	}
	plannedOps.Store(&m)
}

// registerScheduling mounts /api/scheduling behind its module. Reading is
// every member's (operators see the plan and their machine's queue);
// planning is the administrators' and the organization's planners'.
func registerScheduling(router *gin.Engine, database *sql.DB) {
	st := &scheduling.Store{DB: database}
	mesStore := &mes.Store{DB: database, CF: customfields.For(database)}
	st.Published = func(org int, _ int64) {
		refreshPlannedOps(st)
		republishActiveOrders(mesStore, org)
	}
	// Every minute too: a plan published through another core-api.
	bg.Loop(context.Background(), "planned operations", func(context.Context) {
		refreshPlannedOps(st)
		for range time.Tick(time.Minute) {
			refreshPlannedOps(st)
		}
	})
	h := handlers.NewSchedulingHandler(st)
	admin := middleware.RequireRole(models.RoleAdmin)
	planner := h.RequirePlanner()

	sched := router.Group("/api/scheduling", middleware.GlobalRateLimit())
	sched.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Scheduling))
	{
		sched.GET("/me", h.Me)
		sched.GET("/settings", h.GetSettings)
		sched.PUT("/settings", admin, h.SaveSettings)
		sched.GET("/resources", h.ListMachines)
		sched.PUT("/resources/:id", planner, h.SaveMachine)
		sched.GET("/setup-matrix", h.GetMatrix)
		sched.PUT("/setup-matrix", planner, h.SaveMatrix)
		sched.GET("/blocks", h.ListBlocks)
		sched.POST("/blocks", planner, h.AddBlock)
		sched.DELETE("/blocks/:id", planner, h.DeleteBlock)
		sched.PUT("/orders/:id", planner, h.SetOrderTerms)
		sched.GET("/orders/:id/materials", h.GetMaterials)
		sched.PUT("/orders/:id/materials", planner, h.SetMaterials)
		sched.PUT("/operations/:id", planner, h.SetOperationTerms)
		sched.GET("/plans", h.ListPlans)
		sched.POST("/plans", planner, h.CreatePlan)
		sched.GET("/plans/compare", h.Compare)
		sched.GET("/plans/:id", h.GetPlan)
		sched.PUT("/plans/:id", planner, h.UpdatePlan)
		sched.DELETE("/plans/:id", planner, h.DeletePlan)
		sched.POST("/plans/:id/run", planner, h.RunPlan)
		sched.POST("/plans/:id/moves", planner, h.MoveOp)
		sched.POST("/plans/:id/pins", planner, h.PinOp)
		sched.POST("/plans/:id/publish", planner, h.Publish)
		sched.GET("/status", h.Status)
		sched.GET("/machines/:id/queue", h.Queue)
	}
}

// republishActiveOrders publishes again the current order of every
// machine of the organization: their planned times changed.
func republishActiveOrders(st *mes.Store, org int) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	list, err := st.ListOrders(ctx, org, mes.OrderFilter{Status: []string{mes.StatusRunning, mes.StatusPaused}, Limit: 1000})
	if err != nil {
		log.Printf("[SCHED] active orders of %d: %v", org, err)
		return
	}
	for i := range list {
		o, err := st.GetOrder(ctx, org, list[i].ID)
		if err != nil {
			continue
		}
		publishOrder(org, o, "plan", o.Status)
		if op := o.CurrentOperation; op != nil && op.AssetID != nil && (o.AssetID == nil || *op.AssetID != *o.AssetID) {
			publishOperation(org, o, op, "plan", op.Status)
		}
	}
}
