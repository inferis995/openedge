package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/mes"
	"github.com/ralph/industrial-edge-middleware/internal/mesroles"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/naming"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// The MES-lite (docs/modules/MES.md): its routes, its runtime (counters, downtime
// detection, automatic SPC samples, loss tree), the scheduled ERP
// connectors, and what it says on the namespace:
//
//	…/{machine}/_order          retained: the machine's current order, with its current operation
//	…/{machine}/_events/order   each change of state of an order or of an operation, each quantity entered

// mesRuntime is the running runtime (nil until started).
var mesRuntime atomic.Pointer[mes.Runtime]

// registerMES mounts the MES routes, each group behind its module, and
// starts the runtime and the ERP scheduler.
func registerMES(router *gin.Engine, database *sql.DB) {
	if d := os.Getenv("OPENEDGE_ERP_DIR"); d != "" {
		mes.ERPDir = d
	}
	st := &mes.Store{DB: database, CF: customfields.For(database)}
	rt := mes.NewRuntime(st)
	st.Hooks = mes.Hooks{OrderChanged: orderChanged, OperationChanged: operationChanged, SPCAlarm: spcAlarm(database), Kick: rt.Kick,
		CurrentValue: currentValue, SampleRecorded: qualitySampleHook, LotStatusChanged: qualityLotHook}
	h := handlers.NewMESHandler(st)
	// An order changed by hand (its custom values among the rest) is
	// published again on its machine.
	h.OrderChanged = func(org int, o *mes.Order) {
		if mes.Active(o.Status) {
			publishOrder(org, o, "update", o.Status)
		}
	}
	admin := middleware.RequireRole(models.RoleAdmin)

	orders := router.Group("/api/production-orders", middleware.GlobalRateLimit())
	orders.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.ProductionOrders))
	{
		orders.GET("", h.ListOrders)
		orders.GET("/current", h.CurrentOrder)
		orders.POST("", h.CreateOrder)
		orders.GET("/:id", h.GetOrder)
		orders.PUT("/:id", h.OrderRole(mesroles.Plan), h.UpdateOrder)
		orders.DELETE("/:id", h.OrderRole(mesroles.Plan), h.DeleteOrder)
		// Who may do what, the report, the scrap reasons.
		orders.GET("/access", h.Access)
		orders.GET("/roles", h.ListRoles)
		orders.POST("/roles", admin, h.AddRole)
		orders.DELETE("/roles/:id", admin, h.DeleteRole)
		orders.GET("/report", h.ProductionReport)
		orders.GET("/scrap-reasons", h.ListScrapReasons)
		orders.POST("/scrap-reasons", h.OrgRole(mesroles.Manage), h.SaveScrapReason)
		orders.POST("/scrap-reasons/seed", h.OrgRole(mesroles.Manage), h.SeedScrapReasons)
		orders.PUT("/scrap-reasons/:id", h.OrgRole(mesroles.Manage), h.SaveScrapReason)
		orders.DELETE("/scrap-reasons/:id", h.OrgRole(mesroles.Manage), h.DeleteScrapReason)
		// The operator's actions: any member of the organization but the
		// read-only ones; calling off, reopening and closing have their roles.
		orders.POST("/:id/actions", h.OrderAction)
		orders.POST("/:id/quantities", h.OrderRole(mesroles.Operate), h.OrderQuantity)
		orders.GET("/:id/events", h.OrderEvents)
		// The routing executed step by step: operations and their actions.
		orders.GET("/current-operation", h.CurrentOperation)
		orders.GET("/:id/operations", h.ListOperations)
		orders.POST("/:id/operations/:op/actions", h.OperationAction)
		orders.POST("/:id/operations/:op/quantities", h.OrderRole(mesroles.Operate), h.OperationQuantity)
	}
	erpGrp := router.Group("/api/erp", middleware.GlobalRateLimit())
	erpGrp.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.ProductionOrders))
	{
		erpGrp.GET("/fields", h.ERPFields)
		erpGrp.GET("/presets", h.ERPPresets)
		erpGrp.GET("/connectors", h.ListConnectors)
		erpGrp.POST("/connectors", admin, h.SaveConnector)
		erpGrp.GET("/connectors/:id", h.GetConnector)
		erpGrp.PUT("/connectors/:id", admin, h.SaveConnector)
		erpGrp.DELETE("/connectors/:id", admin, h.DeleteConnector)
		erpGrp.POST("/connectors/:id/run", admin, h.RunConnector)
		erpGrp.POST("/connectors/:id/requeue", admin, h.RequeueConfirmations)
		erpGrp.POST("/connectors/:id/import", admin, h.ImportCSV)
		erpGrp.GET("/connectors/:id/export.csv", admin, h.ExportCSV)
		erpGrp.GET("/connectors/:id/runs", h.ConnectorRuns)
		erpGrp.POST("/connectors/:id/test", admin, h.TestERPConnector)
		// What was exchanged: the messages sent and the records not taken.
		erpGrp.GET("/messages", h.ERPMessages)
		erpGrp.POST("/messages/:id/resend", admin, h.ResendERPMessage)
		erpGrp.POST("/messages/:id/settle", admin, h.SettleERPMessage)
		erpGrp.GET("/import-errors", h.ERPImportErrors)
		erpGrp.DELETE("/import-errors/:id", admin, h.DismissERPImportError)
	}
	downtime := router.Group("/api/downtime", middleware.GlobalRateLimit())
	downtime.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Downtime))
	{
		downtime.GET("/events", h.ListDowntime)
		downtime.POST("/events", h.RecordDowntime)
		downtime.GET("/events/:id", h.GetDowntime)
		downtime.PUT("/events/:id/justify", h.StopRole(mesroles.Operate), h.JustifyDowntime)
		downtime.PUT("/events/:id", h.StopRole(mesroles.Manage), h.EditDowntime)
		downtime.POST("/events/:id/split", h.StopRole(mesroles.Manage), h.SplitDowntime)
		downtime.POST("/events/:id/void", h.StopRole(mesroles.Manage), h.VoidDowntime)
		downtime.GET("/access", h.Access)
		downtime.GET("/changes", h.DowntimeChanges)
		downtime.GET("/micro-stops", h.MicroStops)
		downtime.GET("/reasons", h.ListReasons)
		downtime.POST("/reasons", h.OrgRole(mesroles.Manage), h.SaveReason)
		downtime.POST("/reasons/seed", h.OrgRole(mesroles.Manage), h.SeedReasons)
		downtime.PUT("/reasons/:id", h.OrgRole(mesroles.Manage), h.SaveReason)
		downtime.DELETE("/reasons/:id", h.OrgRole(mesroles.Manage), h.DeleteReason)
		downtime.GET("/detectors", h.ListDetectors)
		downtime.PUT("/detectors", admin, h.SaveDetector)
		downtime.DELETE("/detectors/:id", admin, h.DeleteDetector)
		downtime.GET("/pareto", h.DowntimePareto)
		downtime.GET("/reliability", h.DowntimeReliability)
	}
	quality := router.Group("/api/quality", middleware.GlobalRateLimit())
	quality.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Quality))
	{
		quality.GET("/characteristics", h.ListCharacteristics)
		quality.POST("/characteristics", admin, h.SaveCharacteristic)
		quality.GET("/characteristics/:id", h.GetCharacteristic)
		quality.PUT("/characteristics/:id", admin, h.SaveCharacteristic)
		quality.DELETE("/characteristics/:id", admin, h.DeleteCharacteristic)
		quality.GET("/characteristics/:id/chart", h.Chart)
		quality.POST("/characteristics/:id/samples", h.OrgRole(mesroles.Operate), h.AddSample)
		quality.POST("/characteristics/:id/baseline", admin, h.SetBaseline)
		quality.GET("/due", h.DueSamples)
	}
	trace := router.Group("/api/traceability", middleware.GlobalRateLimit())
	trace.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Traceability))
	{
		trace.GET("/lots", h.ListLots)
		trace.POST("/lots", h.OrgRole(mesroles.Operate), h.SaveLot)
		trace.GET("/lots/:id", h.GetLot)
		trace.PUT("/lots/:id", h.OrgRole(mesroles.Operate), h.SaveLot)
		trace.DELETE("/lots/:id", admin, h.DeleteLot)
		trace.GET("/lots/:id/trace", h.TraceLot)
		trace.POST("/links", h.OrgRole(mesroles.Operate), h.AddLink)
		trace.DELETE("/links/:id", admin, h.DeleteLink)
	}

	// The machines of the organization with their state (core, the UNS):
	// what the MES pages pick from, whatever vertical module is on.
	unsMachines := router.Group("/api/uns", middleware.GlobalRateLimit())
	unsMachines.Use(middleware.RequireAuth, middleware.OrganizationContext())
	{
		unsMachines.GET("/machines", listMachines(database))
	}

	mesRuntime.Store(rt)
	bg.Go("production orders", func() { rt.Start(context.Background()) })
	bg.Loop(context.Background(), "machine states", func(context.Context) { followMachineStates(rt) })
	bg.Loop(context.Background(), "erp connectors", func(context.Context) { runERPConnectors(st) })
}

// machineItem is one machine in GET /api/uns/machines.
type machineItem struct {
	ID            int    `json:"id"`
	Name          string `json:"name"`
	Line          string `json:"line"`
	EquipmentType string `json:"equipment_type"`
	State         string `json:"state"`
	Since         int64  `json:"since,omitempty"`
}

// listMachines answers GET /api/uns/machines: the organization's machines
// with their current state (…/_state).
func listMachines(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		org, ok := middleware.GetOrganizationID(c)
		if !ok || org <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "select an organization first"})
			return
		}
		rows, err := db.QueryContext(c.Request.Context(), `SELECT id, name, COALESCE(line, ''), COALESCE(equipment_type, '')
			FROM assets WHERE org_id = $1 ORDER BY name`, org)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the machines"})
			return
		}
		defer func() { _ = rows.Close() }()
		out := []machineItem{}
		for rows.Next() {
			var m machineItem
			if rows.Scan(&m.ID, &m.Name, &m.Line, &m.EquipmentType) != nil {
				continue
			}
			m.State = "unknown"
			if s, found := machineEventsNow().current(m.ID); found {
				m.State, m.Since = s.State, s.Since
			}
			out = append(out, m)
		}
		c.JSON(http.StatusOK, out)
	}
}

// mesOnValue hands a namespace value to the runtime when its organization
// has anything the runtime follows.
func mesOnValue(topic string, payload []byte, retained bool) {
	rt := mesRuntime.Load()
	if rt == nil {
		return
	}
	org, ok := topics.OrgOf(topic)
	if !ok || !rt.WantsOrg(org) {
		return
	}
	var p models.TagPayload
	if json.Unmarshal(payload, &p) != nil || p.TagID <= 0 {
		return
	}
	if mesReadings.again(&p, retained) {
		return
	}
	rt.OnValue(p.TagID, p.Value, p.Quality, p.Timestamp)
}

// readings tells a reading from a repetition of it. The broker sends the kept
// value of every topic again at each connection, and whenever the live values
// are read again; it may deliver a message twice, too. To the screens it is
// the same value; in a sample of a control chart it is one measurement more.
type readings struct {
	mu   sync.Mutex
	last map[int]reading
}

type reading struct {
	at      int64
	value   interface{}
	quality int
}

var mesReadings readings

// again answers whether this reading was already handed on, and remembers it.
func (r *readings) again(p *models.TagPayload, retained bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	was, known := r.last[p.TagID]
	if known && p.Timestamp > 0 {
		if retained && p.Timestamp <= was.at {
			return true
		}
		if p.Timestamp == was.at && p.Quality == was.quality && fmt.Sprint(p.Value) == fmt.Sprint(was.value) {
			return true
		}
	}
	if r.last == nil {
		r.last = map[int]reading{}
	}
	r.last[p.TagID] = reading{p.Timestamp, p.Value, p.Quality}
	return false
}

// followMachineStates feeds the machines' states (…/_state, kept by
// machineEvents) to the downtime detectors every second. A detector reads
// the time a state began (since), so a stop is dated when the machine
// stopped, not when it was seen.
func followMachineStates(rt *mes.Runtime) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for range t.C {
		m := machineEventsNow()
		if m == nil {
			continue
		}
		type st struct {
			org, asset int
			state      string
			since      int64
		}
		var list []st
		m.mu.Lock()
		for id, a := range m.assets {
			list = append(list, st{a.orgID, id, a.cur.State, a.cur.Since})
		}
		m.mu.Unlock()
		for _, s := range list {
			at := time.Now()
			if s.since > 0 {
				at = time.UnixMilli(s.since)
			}
			rt.OnMachineState(s.org, s.asset, s.state, at)
		}
	}
}

// currentValue is a tag's current good value from core-api's Redis.
func currentValue(tagID int) (float64, bool) {
	m := machineEventsNow()
	if m == nil {
		return 0, false
	}
	v, q, _ := m.lastValue(tagID)
	if q != 0 {
		return 0, false
	}
	switch x := v.(type) {
	case float64:
		return x, true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

// OrderPayload is …/{machine}/_order.
type OrderPayload struct {
	OrderID   int64      `json:"order_id"`
	Code      string     `json:"code"`
	Item      string     `json:"item"`
	Status    string     `json:"status"`
	Quantity  float64    `json:"quantity"`
	Good      float64    `json:"good"`
	Scrap     float64    `json:"scrap"`
	UOM       string     `json:"uom"`
	Progress  float64    `json:"progress"`
	StartedAt *time.Time `json:"started_at,omitempty"`
	// PlannedStart and PlannedEnd are the published plan's
	// (docs/modules/SCHEDULING.md).
	PlannedStart *time.Time `json:"planned_start,omitempty"`
	PlannedEnd   *time.Time `json:"planned_end,omitempty"`
	// Operation is the operation of the order's routing at this machine
	// (or the order's current one on the order's machine).
	Operation *OperationPayload `json:"operation,omitempty"`
	// Custom are the order's custom fields everybody sees
	// (docs/modules/CUSTOM_FIELDS.md), by key.
	Custom map[string]interface{} `json:"custom,omitempty"`
	Ts     int64                  `json:"ts"`
}

// OperationPayload is an operation in …/_order and in the events.
type OperationPayload struct {
	ID          int64   `json:"id"`
	Seq         int     `json:"seq"`
	Name        string  `json:"name"`
	WorkCenter  string  `json:"work_center,omitempty"`
	Machine     string  `json:"machine,omitempty"`
	Status      string  `json:"status"`
	Quantity    float64 `json:"quantity"`
	Good        float64 `json:"good"`
	Scrap       float64 `json:"scrap"`
	Progress    float64 `json:"progress"`
	ExternalRef string  `json:"external_ref,omitempty"`
	// PlannedStart and PlannedEnd are the published plan's.
	PlannedStart *time.Time `json:"planned_start,omitempty"`
	PlannedEnd   *time.Time `json:"planned_end,omitempty"`
	// Custom are the operation's custom fields everybody sees.
	Custom map[string]interface{} `json:"custom,omitempty"`
}

func operationPayload(org int, op *mes.Operation) *OperationPayload {
	if op == nil {
		return nil
	}
	ps, pe := plannedOf(op.ID)
	return &OperationPayload{ID: op.ID, Seq: op.Seq, Name: op.Name, WorkCenter: op.WorkCenter, Machine: op.AssetName, Status: op.Status,
		Quantity: op.Quantity, Good: op.Good, Scrap: op.Scrap, Progress: op.Progress, ExternalRef: op.ExternalRef,
		PlannedStart: ps, PlannedEnd: pe, Custom: publicCustom(org, customfields.OrderOperation, op.Custom)}
}

// mesMachineNode is a machine's place on the namespace, nil when core-api has
// none for it (or it is another organization's).
func mesMachineNode(org, asset int) (*machineEvents, *topics.Node) {
	m := machineEventsNow()
	if m == nil || m.pub == nil {
		return nil, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.assets[asset]
	if a == nil || a.orgID != org || a.node == nil {
		return m, nil
	}
	n := *a.node
	return m, &n
}

// publishOperation publishes an operation's change on its machine: the
// event "operation.<event>" and, while the operation is active there, the
// retained …/_order (the order with this operation); once it is not, the
// machine shows the order's current operation when it is the order's own
// machine and the order is still active, none otherwise. A ready operation
// does not take the machine: only its event is published. The order's own
// machine, when another, shows the order's current operation.
func publishOperation(org int, o *mes.Order, op *mes.Operation, event, previous string) {
	now := time.Now().UnixMilli()
	if op.AssetID != nil {
		if m, node := mesMachineNode(org, *op.AssetID); node != nil {
			var cur *OrderPayload
			switch {
			case event == mes.ActionCancel:
				cur = &OrderPayload{Status: "none", Ts: now}
			case mes.OpActive(op.Status):
				p := orderPayload(o, now)
				p.Operation = operationPayload(org, op)
				cur = &p
			case op.Status == mes.OpCompleted && event == mes.ActionComplete:
				p := OrderPayload{Status: "none", Ts: now}
				if o.AssetID != nil && *o.AssetID == *op.AssetID && mes.Active(o.Status) {
					p = orderPayload(o, now)
					p.Operation = operationPayload(org, o.CurrentOperation)
				}
				cur = &p
			}
			if cur != nil {
				if doc, err := json.Marshal(cur); err == nil {
					if err := uns.PublishRetained(m.pub, node.Order(), doc); err != nil {
						log.Printf("[MES] %s: %v", node.Order(), err)
					}
				}
			}
			_ = uns.PublishEvent(m.pub, node.Event("order"), map[string]interface{}{"order_id": o.ID, "code": o.Code, "item": o.Item,
				"event": "operation." + event, "status": op.Status, "previous": previous, "order_status": o.Status,
				"operation": operationPayload(org, op), "good": o.Good, "scrap": o.Scrap, "ts": now})
		}
	}
	if o.AssetID != nil && (op.AssetID == nil || *op.AssetID != *o.AssetID) && mes.Active(o.Status) {
		if m, node := mesMachineNode(org, *o.AssetID); node != nil {
			cur := orderPayload(o, now)
			cur.Operation = operationPayload(org, o.CurrentOperation)
			if doc, err := json.Marshal(cur); err == nil {
				_ = uns.PublishRetained(m.pub, node.Order(), doc)
			}
		}
	}
}

func orderPayload(o *mes.Order, now int64) OrderPayload {
	return OrderPayload{OrderID: o.ID, Code: o.Code, Item: o.Item, Status: o.Status, Quantity: o.Quantity, Good: o.Good,
		Scrap: o.Scrap, UOM: o.UOM, Progress: o.Progress, StartedAt: o.StartedAt, PlannedStart: o.PlannedStart, PlannedEnd: o.PlannedEnd, Ts: now,
		Custom: publicCustom(o.OrgID, customfields.ProductionOrder, o.Custom)}
}

// publishOrder publishes a machine's current order, retained, and the
// change as an event. An order that stops being active (completed, closed)
// leaves the machine with no order: {"status": "none"}.
func publishOrder(org int, o *mes.Order, event, previous string) {
	m := machineEventsNow()
	if m == nil || m.pub == nil || o.AssetID == nil {
		return
	}
	m.mu.Lock()
	a := m.assets[*o.AssetID]
	var node *topics.Node
	if a != nil && a.orgID == org && a.node != nil {
		n := *a.node
		node = &n
	}
	m.mu.Unlock()
	if node == nil {
		return
	}
	now := time.Now().UnixMilli()
	cur := orderPayload(o, now)
	cur.Operation = operationPayload(org, o.CurrentOperation)
	if !mes.Active(o.Status) {
		cur = OrderPayload{Status: "none", Ts: now}
	}
	// An order that neither had the machine nor takes it (released, cancelled
	// before it started) leaves there the one that has it.
	if doc, err := json.Marshal(cur); err == nil && (mes.Active(o.Status) || mes.Active(previous)) {
		if err := uns.PublishRetained(m.pub, node.Order(), doc); err != nil {
			log.Printf("[MES] %s: %v", node.Order(), err)
		}
	}
	if event == "quantity" && previous == o.Status && o.Status == mes.StatusRunning {
		// Counter increments update the retained state; only quantities
		// entered by hand are events (the runtime calls with "quantity"
		// too, but throttled — both are worth an event).
		_ = uns.PublishEvent(m.pub, node.Event("order"), map[string]interface{}{"order_id": o.ID, "code": o.Code,
			"event": "quantity", "good": o.Good, "scrap": o.Scrap, "ts": now})
		return
	}
	_ = uns.PublishEvent(m.pub, node.Event("order"), map[string]interface{}{"order_id": o.ID, "code": o.Code, "item": o.Item,
		"event": event, "status": o.Status, "previous": previous, "good": o.Good, "scrap": o.Scrap, "quantity": o.Quantity,
		"custom": publicCustom(org, customfields.ProductionOrder, o.Custom), "ts": now})
}

// spcAlarm files an SPC rule violation as an alarm under the
// characteristic's tag and fans it out like every alarm (notifications,
// webhooks, the namespace event); the ISA-18.2 workflow takes it from there.
func spcAlarm(db *sql.DB) func(ctx context.Context, org, tagID int, open bool, eventID int, severity, message string, value float64, at time.Time) (int, error) {
	return func(ctx context.Context, org, tagID int, open bool, eventID int, severity, message string, value float64, at time.Time) (int, error) {
		var alias, site, area, gw string
		var tagOrg int
		if err := db.QueryRowContext(ctx, `
			SELECT t.alias, s.name, ar.name, g.name, s.org_id FROM tags t JOIN gateways g ON g.id = t.gateway_id
			JOIN areas ar ON ar.id = g.area_id JOIN sites s ON s.id = ar.site_id WHERE t.id = $1`, tagID).
			Scan(&alias, &site, &area, &gw, &tagOrg); err != nil || tagOrg != org {
			return 0, fmt.Errorf("tag %d is not a tag of this organization", tagID)
		}
		status := "ACTIVE"
		if open {
			id, err := alarms.OpenEvent(ctx, db, tagID, "spc", severity, message, value, at)
			if err != nil {
				return 0, err
			}
			eventID = id
		} else {
			status = "CLEARED"
			if err := alarms.ClearEvent(ctx, db, eventID, at); err != nil {
				return 0, err
			}
		}
		payload, _ := json.Marshal(map[string]interface{}{
			"event_id": eventID, "tag_id": tagID, "status": status, "alarm_type": "spc", "severity": severity,
			"message": message, "value_at_trigger": value, "tag_alias": alias, "timestamp": at.UnixMilli(),
		})
		topic := fmt.Sprintf("sys/alarms/%d/%s/%s/%s/%s", org, naming.Slug(site), naming.Slug(area), naming.Slug(gw), naming.Slug(alias))
		handleAlarmEvent(topic, payload, db)
		return eventID, nil
	}
}

// runERPConnectors runs the scheduled connectors: each one whose interval
// has passed is claimed (one core-api runs it, even with several) and run,
// unless its organization switched production orders off.
func runERPConnectors(st *mes.Store) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for range t.C {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		off := modules.OrgsWithout(ctx, st.DB, modules.ProductionOrders)
		list, err := st.ListConnectors(ctx, 0)
		if err != nil {
			cancel()
			continue
		}
		for i := range list {
			c := &list[i]
			if !c.Enabled || c.IntervalS <= 0 || off[c.OrgID] {
				continue
			}
			var claimed int
			if err := st.DB.QueryRowContext(ctx, `UPDATE erp_connectors SET last_run_at = NOW()
				WHERE id = $1 AND (last_run_at IS NULL OR last_run_at <= NOW() - make_interval(secs => $2)) RETURNING id`,
				c.ID, c.IntervalS).Scan(&claimed); err != nil {
				continue
			}
			if _, err := st.Run(ctx, c.OrgID, c, "erp:"+c.Name); err != nil {
				log.Printf("[ERP] connector %d (%s): %v", c.ID, c.Name, err)
			}
		}
		cancel()
	}
}
