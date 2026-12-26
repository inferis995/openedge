package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/cmms"
	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/labor"
	"github.com/ralph/industrial-edge-middleware/internal/mes"
	"github.com/ralph/industrial-edge-middleware/internal/mes/spc"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/notifications"
	"github.com/ralph/industrial-edge-middleware/internal/qms"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// Non-conformities and CAPA (module quality_nc, docs/modules/QUALITY_NC.md) and
// operator labor time (module labor, docs/modules/LABOR.md): their routes, each
// group behind its module, the hooks that open NCs from the SPC and the
// lots, and their jobs, which run on the active server and skip the
// organizations that switched the module off:
//
//   - quality: owners reminded of what is overdue, escalations to the
//     quality managers, effectiveness checks due;
//   - labor: entries stopped at the end of their shift, operators warned
//     before.
//
// On the namespace:
//
//	…/{machine}/_events/nc      an NC opened, recurring or moved
//	…/{machine}/_events/labor   a clocking in, out, stopped or corrected, with the operation's labor so far

// qualityLabor is what the hooks and the jobs share.
type qualityLabor struct {
	db    *sql.DB
	node  *cluster.Node
	qms   *qms.Store
	labor *labor.Store
}

var qualityLaborRT *qualityLabor

// registerQualityLabor mounts the routes of quality_nc and labor and starts
// their jobs.
func registerQualityLabor(router *gin.Engine, database *sql.DB, node *cluster.Node) {
	rt := &qualityLabor{db: database, node: node}
	// The lots a disposition moves go through the traceability's own store;
	// its hook sees them like any other lot change.
	lots := &mes.Store{DB: database, CF: customfields.For(database)}
	lots.Hooks.LotStatusChanged = qualityLotHook
	rt.qms = &qms.Store{DB: database, Lots: lots, Changed: publishNC, Notify: rt.notify}
	rt.labor = &labor.Store{DB: database, Hooks: labor.Hooks{Changed: rt.publishLabor, Closed: rt.laborClosed, Notify: rt.notify}}
	qualityLaborRT = rt
	admin := middleware.RequireRole(models.RoleAdmin)

	qh := &handlers.QualityHandler{Store: rt.qms}
	nc := router.Group("/api/nc", middleware.GlobalRateLimit())
	nc.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.QualityNC))
	{
		nc.GET("/me", qh.Me)
		nc.GET("/settings", qh.GetSettings)
		nc.PUT("/settings", admin, qh.PutSettings)
		nc.GET("/people", qh.People)
		nc.GET("/managers", qh.ListRoles)
		nc.POST("/managers", admin, qh.AddRole)
		nc.DELETE("/managers/:id", admin, qh.DeleteRole)
		nc.GET("/defects", qh.ListDefects)
		nc.POST("/defects", qh.SaveDefect)
		nc.POST("/defects/seed", qh.SeedDefects)
		nc.PUT("/defects/:id", qh.SaveDefect)
		nc.DELETE("/defects/:id", qh.DeleteDefect)
		nc.GET("/kpis", qh.KPIs)
		nc.GET("/pareto", qh.Pareto)
		// Any member reports an NC and adds to it; the quality managers
		// assign, dispose and close (checked by the store).
		nc.GET("", qh.ListNC)
		nc.POST("", qh.CreateNC)
		nc.GET("/:id", qh.GetNC)
		nc.PUT("/:id", qh.UpdateNC)
		nc.DELETE("/:id", admin, qh.DeleteNC)
		nc.PUT("/:id/disposition", qh.Disposition)
		nc.POST("/:id/actions", qh.ActNC)
		nc.POST("/:id/attachments", qh.AddAttachment)
		nc.GET("/:id/attachments/:att", qh.GetAttachment)
		nc.DELETE("/:id/attachments/:att", qh.DeleteAttachment)
	}
	capa := router.Group("/api/capa", middleware.GlobalRateLimit())
	capa.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.QualityNC))
	{
		capa.GET("", qh.ListCAPA)
		capa.POST("", qh.CreateCAPA)
		capa.GET("/:id", qh.GetCAPA)
		capa.PUT("/:id", qh.UpdateCAPA)
		capa.POST("/:id/transition", qh.TransitionCAPA)
		capa.GET("/:id/8d.pdf", qh.Report8D)
		capa.POST("/:id/actions", qh.SaveAction)
		capa.PUT("/:id/actions/:aid", qh.SaveAction)
		capa.DELETE("/:id/actions/:aid", qh.DeleteAction)
		capa.POST("/:id/actions/:aid/attachments", qh.AddAttachment)
		capa.GET("/:id/actions/:aid/attachments/:att", qh.GetAttachment)
		capa.DELETE("/:id/actions/:aid/attachments/:att", qh.DeleteAttachment)
		capa.POST("/:id/attachments", qh.AddAttachment)
		capa.GET("/:id/attachments/:att", qh.GetAttachment)
		capa.DELETE("/:id/attachments/:att", qh.DeleteAttachment)
	}

	lh := &handlers.LaborHandler{Store: rt.labor}
	lab := router.Group("/api/labor", middleware.GlobalRateLimit())
	lab.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Labor))
	{
		lab.GET("/settings", lh.GetSettings)
		lab.PUT("/settings", admin, lh.PutSettings)
		lab.GET("/me", lh.Me)
		// Any member clocks: themselves, or an operator by badge at a
		// shared panel; supervisors their area's operators.
		lab.POST("/clock", lh.Clock)
		lab.GET("/scan", lh.Scan)
		lab.GET("/current", lh.Current)
		// What each one sees is decided by the store: their own entries,
		// their areas', everything.
		lab.GET("/entries", lh.ListEntries)
		lab.GET("/entries.csv", lh.ExportCSV)
		lab.POST("/entries", lh.AddEntry)
		lab.GET("/entries/:id", lh.GetEntry)
		lab.PUT("/entries/:id", lh.CorrectEntry)
		lab.GET("/summary", lh.Summary)
		lab.GET("/efficiency", lh.Efficiency)
		lab.GET("/activities", lh.ListActivities)
		lab.POST("/activities", admin, lh.SaveActivity)
		lab.PUT("/activities/:id", admin, lh.SaveActivity)
		lab.DELETE("/activities/:id", admin, lh.DeleteActivity)
		lab.GET("/roles", lh.ListRoles)
		lab.POST("/roles", admin, lh.SaveRole)
		lab.PUT("/roles/:id", admin, lh.SaveRole)
		lab.DELETE("/roles/:id", admin, lh.DeleteRole)
		lab.GET("/operators", lh.ListOperators)
		lab.POST("/operators", admin, lh.SaveOperator)
		lab.PUT("/operators/:id", admin, lh.SaveOperator)
		lab.DELETE("/operators/:id", admin, lh.DeleteOperator)
		lab.GET("/supervisors", lh.ListSupervisors)
		lab.POST("/supervisors", admin, lh.AddSupervisor)
		lab.DELETE("/supervisors/:id", admin, lh.DeleteSupervisor)
	}

	go rt.every("quality-due", envDuration("OPENEDGE_QUALITY_DUE_TICK", 5*time.Minute), func(ctx context.Context) {
		if r, err := rt.qms.RunDue(ctx, modules.OrgsWithout(ctx, database, modules.QualityNC)); err != nil {
			log.Printf("[QUALITY] due dates: %v", err)
		} else if r.Reminded+r.Escalated+r.CheckDue > 0 {
			log.Printf("[QUALITY] %d reminded, %d escalated, %d effectiveness checks due", r.Reminded, r.Escalated, r.CheckDue)
		}
	})
	go rt.every("labor-shift-end", envDuration("OPENEDGE_LABOR_TICK", time.Minute), func(ctx context.Context) {
		if r, err := rt.labor.RunShiftEnd(ctx, modules.OrgsWithout(ctx, database, modules.Labor)); err != nil {
			log.Printf("[LABOR] shift end: %v", err)
		} else if r.Stopped+r.Warned > 0 {
			log.Printf("[LABOR] %d entries stopped at shift end, %d operators warned", r.Stopped, r.Warned)
		}
	})
}

// active says whether this server runs the jobs (the active one; a single
// server always is).
func (rt *qualityLabor) active(ctx context.Context) bool {
	if rt.node == nil {
		return true
	}
	role, err := rt.node.Observe(ctx)
	return err == nil && role != cluster.Standby
}

func (rt *qualityLabor) every(name string, period time.Duration, fn func(context.Context)) {
	t := time.NewTicker(period)
	defer t.Stop()
	for range t.C {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		if rt.active(ctx) {
			// One server a tick, even when several share the database.
			if _, err := cluster.Exclusive(ctx, rt.db, name, func(ctx context.Context) {
				bg.Guard(name, func() { fn(ctx) })
			}); err != nil {
				log.Printf("[QUALITY/LABOR] %s: %v", name, err)
			}
		}
		cancel()
	}
}

// notify reaches users by email (the platform's SMTP relay) and on their
// phones (Web Push): an assignment, a reminder, an escalation, the end of a
// shift. Neither configured is no error.
func (rt *qualityLabor) notify(ctx context.Context, org int, userIDs []int, subject, body, link string) {
	if len(userIDs) == 0 {
		return
	}
	bg.Go("quality and labor notices", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if notifications.SMTPConfigured(rt.db) {
			var to []string
			rows, err := rt.db.QueryContext(ctx, `SELECT email FROM users WHERE id = ANY($1) AND org_id = $2 AND COALESCE(email, '') <> ''`,
				pq.Array(userIDs), org)
			if err == nil {
				for rows.Next() {
					var e string
					if rows.Scan(&e) == nil {
						to = append(to, e)
					}
				}
				_ = rows.Close()
			}
			if len(to) > 0 {
				msg := body
				if link != "" {
					msg += "\n\n" + link
				}
				if err := notifications.SendMail(ctx, rt.db, to, "OpenEdge: "+subject, msg, nil); err != nil {
					log.Printf("[QUALITY/LABOR] email to %d users: %v", len(to), err)
				}
			}
		}
		if notifDispatcher != nil {
			err := notifDispatcher.Escalate(ctx, &notifications.Event{TagAlias: subject, Severity: "warning", Status: "ACTIVE",
				Description: body, OccurredAt: time.Now().UTC(), OrgID: org, Channels: []string{"push"}, UserIDs: userIDs})
			if err != nil && !strings.Contains(err.Error(), "not configured") && !strings.Contains(err.Error(), "maintenance") {
				log.Printf("[QUALITY/LABOR] push: %v", err)
			}
		}
	})
}

// ---- hooks from the MES ------------------------------------------------------

// qualitySampleHook opens the NC of an SPC subgroup out of control or out
// of its specification (the organization's settings decide).
func qualitySampleHook(ctx context.Context, org int, c *mes.Characteristic, r *mes.SampleResult) {
	rt := qualityLaborRT
	if rt == nil || r == nil || !modules.Enabled(ctx, rt.db, org, modules.QualityNC) {
		return
	}
	in := &qms.SampleInfo{CharacteristicID: c.ID, Characteristic: c.Name, AssetID: c.AssetID, OrderID: r.Sample.OrderID,
		LotID: r.Sample.LotID, SampleID: r.Sample.ID, Violations: r.Violations, Values: r.Sample.Values, LSL: c.LSL, USL: c.USL, Unit: c.Unit}
	for _, v := range r.Violations {
		in.Rules = append(in.Rules, fmt.Sprintf("%s (regola %d)", spc.RuleNamesIt[v], v))
	}
	if _, err := rt.qms.OnSample(ctx, org, in); err != nil {
		log.Printf("[QUALITY] NC from sample %d of %s: %v", r.Sample.ID, c.Name, err)
	}
}

// qualityLotHook opens the NC of a lot put in quarantine.
func qualityLotHook(ctx context.Context, org int, l *mes.Lot, previous string) {
	rt := qualityLaborRT
	if rt == nil || l == nil || !modules.Enabled(ctx, rt.db, org, modules.QualityNC) {
		return
	}
	if _, err := rt.qms.OnLotStatus(ctx, org, &qms.LotInfo{ID: l.ID, Code: l.Code, Item: l.Item, Supplier: l.Supplier, Qty: l.Quantity,
		UOM: l.UOM, Status: l.Status, Previous: previous}); err != nil {
		log.Printf("[QUALITY] NC from lot %s: %v", l.Code, err)
	}
}

// ---- the namespace ----------------------------------------------------------

// publishNC publishes …/{machine}/_events/nc for an NC of a machine.
func publishNC(org int, n *qms.NC, event, previous string) {
	if n.AssetID == nil {
		return
	}
	node, pub := machineNode(org, *n.AssetID)
	if node == nil {
		return
	}
	defects := []string{}
	for _, d := range n.Defects {
		defects = append(defects, d.Code)
	}
	_ = uns.PublishEvent(pub, node.Event("nc"), map[string]interface{}{
		"nc_id": n.ID, "number": n.Number, "title": n.Title, "event": event, "status": n.Status, "previous": previous,
		"severity": n.Severity, "source": n.Source, "defects": defects, "qty": n.QtyAffected, "uom": n.UOM, "lot": n.LotCode,
		"order": n.OrderCode, "occurrences": n.Occurrences, "custom": publicCustom(org, qms.EntityNC, n.Custom), "ts": time.Now().UnixMilli()})
}

// publishLabor publishes …/{machine}/_events/labor: the clocking (by
// operator id, never by name: the namespace is read by machines and other
// systems) and the labor of its operation so far.
func (rt *qualityLabor) publishLabor(org int, e *labor.Entry, event string) {
	if e.AssetID == nil {
		return
	}
	node, pub := machineNode(org, *e.AssetID)
	if node == nil {
		return
	}
	payload := map[string]interface{}{"event": event, "entry_id": e.ID, "operator_id": e.OperatorID, "activity": e.Activity,
		"kind": e.Kind, "order": e.OrderCode, "operation": e.OperationName, "start": e.StartAt.UnixMilli(), "ts": time.Now().UnixMilli()}
	if e.EndAt != nil {
		payload["end"] = e.EndAt.UnixMilli()
		payload["credited_s"] = e.CreditedS
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if e.OrderID != nil {
		if eff, err := rt.labor.Efficiency(ctx, org, *e.OrderID, false); err == nil {
			for _, op := range eff.Operations {
				if (e.OperationID == nil && op.OperationID == nil) || (e.OperationID != nil && op.OperationID != nil && *op.OperationID == *e.OperationID) {
					crew, _ := rt.labor.CrewOn(ctx, org, *e.AssetID, 0)
					payload["summary"] = map[string]interface{}{"operation_id": op.OperationID, "standard_s": op.StandardS,
						"actual_s": op.ActualS, "setup_s": op.SetupS, "operators": op.Operators, "efficiency": op.Efficiency, "clocked_now": len(crew)}
				}
			}
		}
	}
	_ = uns.PublishEvent(pub, node.Event("labor"), payload)
}

// laborClosed adds the hours clocked on a maintenance work order to its
// labor (CMMS), when the organization wants it and has the module.
func (rt *qualityLabor) laborClosed(ctx context.Context, org int, e *labor.Entry, st *labor.Settings) {
	if e.WorkOrderID == nil || !st.PostToWorkOrders || e.CreditedS < 60 || !modules.Enabled(ctx, rt.db, org, modules.CMMS) {
		return
	}
	hours := e.CreditedS / 3600
	if hours > 24 {
		hours = 24
	}
	note := fmt.Sprintf("Timbratura #%d (%s)", e.ID, e.ActivityName)
	if _, err := (&cmms.Store{DB: rt.db}).AddLabor(ctx, org, *e.WorkOrderID, e.Operator, float64(int(hours*100+0.5))/100, nil, note); err != nil {
		log.Printf("[LABOR] entry %d to work order %d: %v", e.ID, *e.WorkOrderID, err)
	}
}

// ---- the end of work: nobody left clocked on it -------------------------

// orderChanged is the MES's hook for an order: published on its machine,
// and once completed or closed, the labor entries still open on it stopped.
func orderChanged(org int, o *mes.Order, action, previous string) {
	publishOrder(org, o, action, previous)
	if action == mes.ActionComplete || action == mes.ActionClose || action == mes.ActionCancel {
		laborWorkEnded(org, o.ID, 0)
	}
}

// operationChanged is the MES's hook for an operation: published on its
// machine, and once completed, the labor entries still open on it stopped.
func operationChanged(org int, o *mes.Order, op *mes.Operation, event, previous string) {
	publishOperation(org, o, op, event, previous)
	if event == mes.ActionComplete && op.Status == mes.OpCompleted {
		laborWorkEnded(org, o.ID, op.ID)
	}
}

func laborWorkEnded(org int, orderID, operationID int64) {
	rt := qualityLaborRT
	if rt == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if !modules.Enabled(ctx, rt.db, org, modules.Labor) {
		return
	}
	if n, err := rt.labor.StopOnWork(ctx, org, orderID, operationID); err != nil {
		log.Printf("[LABOR] entries on order %d operation %d: %v", orderID, operationID, err)
	} else if n > 0 {
		log.Printf("[LABOR] %d entries stopped: order %d operation %d ended", n, orderID, operationID)
	}
}
