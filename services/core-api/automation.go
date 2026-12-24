package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/automation"
	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/calc"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/notifications"
)

// Building automation (module building_automation, docs/modules/AUTOMATION.md):
// time programs, holiday calendars, scenes and overrides on points of any
// protocol. The engine ticks on every core-api, works on the active one
// under a lock, and claims each event in the database before writing it
// (internal/automation). Its writes take the recipe load's path — the
// gateway must accept writes, the value is scaled for the device and its
// type checked, the driver acknowledges (and reads back where it can) —
// refuse a tag whose writes need a signature, and are audited as
// schedule:org-{id} or scene:org-{id}.

// automationRT is the engine, for the rules' scene action.
var automationRT *automation.Engine

func registerAutomation(router *gin.Engine, database *sql.DB, node *cluster.Node) {
	st := &automation.Store{DB: database, Writable: func(ctx context.Context, gatewayID int, code string) error {
		return handlers.GatewayAcceptsWrites(ctx, database, gatewayID, code)
	}}
	eng := &automation.Engine{
		Store: st,
		Write: automationWriter(database),
		Current: func(tagID int) (interface{}, bool) {
			m := machineEventsNow()
			if m == nil {
				return nil, false
			}
			v, q, _ := m.lastValue(tagID)
			return v, q == 0 && v != nil
		},
		Notify: func(org int, severity, subject, message string) {
			if notifDispatcher == nil {
				return
			}
			notifDispatcher.Dispatch(notifications.Event{TagAlias: subject, Severity: severity, Status: "ACTIVE",
				Description: message, OccurredAt: time.Now().UTC(), OrgID: org})
		},
		Active: func(ctx context.Context) bool {
			if node == nil {
				return true
			}
			role, err := node.Observe(ctx)
			return err == nil && role != cluster.Standby
		},
		Exclusive: func(ctx context.Context, name string, fn func(context.Context)) bool {
			ran, err := cluster.Exclusive(ctx, database, name, fn)
			return err == nil && ran
		},
		Enabled: func(ctx context.Context, org int) bool {
			return modules.Enabled(ctx, database, org, modules.BuildingAutomation)
		},
		Grace: envDuration("OPENEDGE_AUTOMATION_GRACE", automation.DefaultGrace),
	}
	automationRT = eng

	h := &handlers.AutomationHandler{Engine: eng}
	admin := middleware.RequireRole(models.RoleAdmin)
	// Forcing, applying and activating write to the plant: the permission
	// of a tag write.
	operate := middleware.RequirePermission(database, middleware.PermWriteTags)
	automationGrp := router.Group("/api/automation", middleware.GlobalRateLimit())
	automationGrp.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.BuildingAutomation))
	{
		automationGrp.GET("/calendar-presets", h.CalendarPresets)
		automationGrp.GET("/calendars", h.ListCalendars)
		automationGrp.POST("/calendars", admin, h.SaveCalendar)
		automationGrp.GET("/calendars/:id", h.GetCalendar)
		automationGrp.PUT("/calendars/:id", admin, h.SaveCalendar)
		automationGrp.DELETE("/calendars/:id", admin, h.DeleteCalendar)
		automationGrp.GET("/schedules", h.ListSchedules)
		automationGrp.POST("/schedules", admin, h.SaveSchedule)
		automationGrp.GET("/schedules/:id", h.GetSchedule)
		automationGrp.PUT("/schedules/:id", admin, h.SaveSchedule)
		automationGrp.DELETE("/schedules/:id", admin, h.DeleteSchedule)
		automationGrp.GET("/schedules/:id/preview", h.Preview)
		automationGrp.POST("/schedules/:id/override", operate, h.Override)
		automationGrp.DELETE("/schedules/:id/override", operate, h.CancelOverride)
		automationGrp.POST("/schedules/:id/apply", operate, h.Apply)
		automationGrp.GET("/scenes", h.ListScenes)
		automationGrp.POST("/scenes", admin, h.SaveScene)
		automationGrp.GET("/scenes/:id", h.GetScene)
		automationGrp.PUT("/scenes/:id", admin, h.SaveScene)
		automationGrp.DELETE("/scenes/:id", admin, h.DeleteScene)
		automationGrp.POST("/scenes/:id/activate", operate, h.ActivateScene)
		automationGrp.POST("/scenes/:id/deactivate", operate, h.DeactivateScene)
		automationGrp.GET("/runs", h.Runs)
	}

	bg.Loop(context.Background(), "automation", func(ctx context.Context) { eng.Run(ctx, envDuration("OPENEDGE_AUTOMATION_TICK", 10*time.Second)) })
}

// automationWriter writes through the recipe load's path, one audit
// record per write.
func automationWriter(db *sql.DB) automation.Writer {
	return func(ctx context.Context, org int, writes []automation.TagWrite, via, detail string) []automation.WriteResult {
		out := make([]automation.WriteResult, 0, len(writes))
		if len(writes) == 0 {
			return out
		}
		ids := make([]int, len(writes))
		for i, w := range writes {
			ids[i] = w.TagID
		}
		type tagRow struct {
			alias, code, dataType string
			gateway               int
		}
		tags := map[int]tagRow{}
		rows, err := db.QueryContext(ctx, `
			SELECT t.id, t.alias, t.code, t.data_type, t.gateway_id FROM tags t JOIN gateways g ON g.id = t.gateway_id
			JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE t.id = ANY($1) AND s.org_id = $2`, pq.Array(ids), org)
		if err == nil {
			for rows.Next() {
				var id int
				var t tagRow
				if rows.Scan(&id, &t.alias, &t.code, &t.dataType, &t.gateway) == nil {
					tags[id] = t
				}
			}
			_ = rows.Close()
		}
		source := fmt.Sprintf("%s:org-%d", via, org)
		values := map[int]interface{}{}
		var list []handlers.TagValue
		for _, w := range writes {
			t, ok := tags[w.TagID]
			res := automation.WriteResult{TagID: w.TagID, Alias: t.alias, Value: w.Value}
			switch {
			case !ok:
				res.Error = "not a tag of this organization"
			case handlers.Signatures.WriteNeedsSignature(ctx, org, w.TagID):
				res.Error = "writes to this tag need an electronic signature (Compliance pack): write it from the OpenEdge interface"
				audit.LogSystem(db, source, audit.Entry{Action: "tag.write", Success: false, Details: map[string]interface{}{
					"org_id": org, "tag_id": w.TagID, "code": t.code, "value": w.Value, "via": via, "topic": detail, "error": res.Error}})
			case handlers.Recipes == nil:
				res.Error = "the write path is not ready"
			default:
				values[w.TagID] = w.Value
				list = append(list, handlers.TagValue{TagID: w.TagID, Value: writeText(w.Value)})
				continue
			}
			out = append(out, res)
		}
		if len(list) == 0 {
			return out
		}
		for _, r := range handlers.Recipes.WriteTagValues(handlers.WithWriteSource(ctx, source), org, list) {
			t := tags[r.TagID]
			details := map[string]interface{}{"org_id": org, "tag_id": r.TagID, "code": t.code, "data_type": t.dataType,
				"value": values[r.TagID], "gateway_id": t.gateway, "via": via, "topic": detail}
			if !r.OK {
				details["error"] = r.Error
			}
			audit.LogSystem(db, source, audit.Entry{Action: "tag.write", Success: r.OK, Details: details})
			out = append(out, automation.WriteResult{TagID: r.TagID, Alias: t.alias, Value: values[r.TagID], OK: r.OK, Error: r.Error})
		}
		return out
	}
}

// writeText is a value as the recipe path takes it.
func writeText(v interface{}) string {
	switch x := v.(type) {
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case string:
		return x
	}
	return fmt.Sprint(v)
}

// sceneRuleAction is a rule's scene action: activate the scene (or
// deactivate it, value false) as the rule.
func sceneRuleAction(ctx context.Context, db *sql.DB, org, ruleID int, name string, a *calc.Action) ruleOutcome {
	out := ruleOutcome{Type: calc.ActionScene}
	if automationRT == nil {
		out.Detail = "building automation is not running"
		return out
	}
	if !modules.Enabled(ctx, db, org, modules.BuildingAutomation) {
		out.Detail = "the building automation module is switched off for this organization"
		return out
	}
	actor := fmt.Sprintf("rule %d (%s)", ruleID, name)
	type result struct {
		run *automation.Run
		err error
	}
	// A scene with delays outlives the rule's handling: it goes on in the
	// background and its log has the result.
	done := make(chan result, 1)
	go func() {
		r := result{err: errors.New("the scene stopped on an internal error")}
		bg.Guard("automation scene", func() {
			sctx, cancel := context.WithTimeout(context.Background(), automation.MaxSceneTotal+time.Minute)
			defer cancel()
			if b, ok := a.Value.(bool); ok && !b {
				r.run, r.err = automationRT.DeactivateScene(sctx, org, a.SceneID, automation.TriggerRule, actor)
			} else {
				r.run, r.err = automationRT.ActivateScene(sctx, org, a.SceneID, automation.TriggerRule, actor)
			}
		})
		done <- r
	}()
	select {
	case r := <-done:
		if r.err != nil {
			out.Detail = r.err.Error()
			log.Printf("[RULES] rule %d scene %d: %v", ruleID, a.SceneID, r.err)
			return out
		}
		out.OK = r.run.Status == automation.StatusOK
		out.Detail = fmt.Sprintf("scene %d: run %d %s", a.SceneID, r.run.ID, r.run.Status)
	case <-time.After(20 * time.Second):
		out.OK, out.Detail = true, fmt.Sprintf("scene %d still running: its result will be in the automation log", a.SceneID)
	case <-ctx.Done():
		out.OK, out.Detail = true, fmt.Sprintf("scene %d still running: its result will be in the automation log", a.SceneID)
	}
	return out
}
