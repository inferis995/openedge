package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/airport"
	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/calc"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/cmms"
	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/fdd"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/naming"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// Advanced buildings: HVAC fault detection (module fdd, docs/modules/BUILDINGS.md),
// the Aeroporti pack (module airport, docs/modules/AIRPORT.md) and the CMMS
// (module cmms, docs/modules/CMMS.md). Their routes, each group behind its module,
// and their jobs, which run on the active server and skip the
// organizations that switched the module off:
//
//   - FDD: the rules are automation rules judged by engine-historian; their
//     transitions come back here (runRuleAction, action "fdd") and open or
//     clear the fault, its ISA-18.2 alarm (type fdd) and its events on the
//     namespace. The learning detector runs every few minutes.
//   - Airport: the gates' HVAC follows the flights (writes through the
//     platform's write path, audited), the AODB connectors are pulled on
//     their interval, AGL and BHS states are alarms.
//   - CMMS: the plans make their work orders; every change of a work order
//     is an event on its machine.
//
// On the namespace:
//
//	…/{machine}/_events/fault      a fault opened or cleared
//	…/{machine}/_faults            retained: the machine's active faults and their hourly cost
//	…/{machine}/_events/workorder  a work order created or moved

// buildings is what the jobs and the rule actions share.
type buildings struct {
	db   *sql.DB
	mqtt *mqtt.Client
	node *cluster.Node
	fdd  *fdd.Store
	air  *airport.Store
	cmms *cmms.Store
	// kick wakes the gates' executor.
	kick chan struct{}
}

var buildingsRT *buildings

// envDuration reads a duration from the environment (the acceptance run
// shortens the jobs' periods), with a default.
func envDuration(name string, def time.Duration) time.Duration {
	if v := os.Getenv(name); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return def
}

// registerBuildings mounts the routes of fdd, airport and cmms and starts
// their jobs.
func registerBuildings(router *gin.Engine, database *sql.DB, mqttClient *mqtt.Client, node *cluster.Node) {
	b := &buildings{db: database, mqtt: mqttClient, node: node, kick: make(chan struct{}, 1)}
	b.fdd = &fdd.Store{DB: database, Current: currentValue, Reload: func() {
		if mqttClient != nil {
			_ = mqttClient.Publish(calc.ReloadTopic, "reload")
		}
	}}
	b.air = &airport.Store{DB: database}
	b.cmms = &cmms.Store{DB: database, Current: currentValue, Changed: publishWorkOrder}
	buildingsRT = b
	admin := middleware.RequireRole(models.RoleAdmin)
	learn := fdd.LearnConfig{BucketS: envInt("OPENEDGE_FDD_BUCKET_S", fdd.DefaultBucket)}

	fh := &handlers.FDDHandler{Store: b.fdd, CMMS: b.cmms, Fanout: b.faultFanout, Learn: learn}
	fddGrp := router.Group("/api/fdd", middleware.GlobalRateLimit())
	fddGrp.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.FDD))
	{
		fddGrp.GET("/templates", fh.Templates)
		fddGrp.GET("/rules", fh.Rules)
		fddGrp.POST("/match", admin, fh.Match)
		fddGrp.GET("/settings", fh.GetSettings)
		fddGrp.PUT("/settings", admin, fh.PutSettings)
		fddGrp.GET("/equipment", fh.ListEquipment)
		fddGrp.POST("/equipment", admin, fh.SaveEquipment)
		fddGrp.GET("/equipment/:id", fh.GetEquipment)
		fddGrp.PUT("/equipment/:id", admin, fh.SaveEquipment)
		fddGrp.DELETE("/equipment/:id", admin, fh.DeleteEquipment)
		fddGrp.PUT("/equipment/:id/rules/:key", admin, fh.UpdateRule)
		fddGrp.POST("/equipment/:id/replay", fh.Replay)
		fddGrp.POST("/equipment/:id/learn", admin, fh.LearnNow)
		fddGrp.GET("/faults", fh.ListFaults)
		fddGrp.GET("/faults/:id", fh.GetFault)
		fddGrp.POST("/faults/:id/work-order", fh.WorkOrderForFault)
	}

	ah := &handlers.AirportHandler{Store: b.air, Current: currentValue, Kick: b.wake, SystemCleared: b.systemCleared}
	airGrp := router.Group("/api/airport", middleware.GlobalRateLimit())
	airGrp.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Airport))
	{
		airGrp.GET("/settings", ah.GetSettings)
		airGrp.PUT("/settings", admin, ah.PutSettings)
		airGrp.GET("/gates", ah.ListGates)
		airGrp.POST("/gates", admin, ah.SaveGate)
		airGrp.PUT("/gates/:id", admin, ah.SaveGate)
		airGrp.DELETE("/gates/:id", admin, ah.DeleteGate)
		// The operator's override: any member of the organization.
		airGrp.PUT("/gates/:id/mode", ah.SetMode)
		airGrp.GET("/gates/:id/plan", ah.GatePlan)
		airGrp.GET("/flights", ah.ListFlights)
		airGrp.POST("/flights", admin, ah.SaveFlight)
		airGrp.PUT("/flights/:id/passengers", ah.SetPassengers)
		airGrp.DELETE("/flights/:id", admin, ah.DeleteFlight)
		airGrp.GET("/fields", ah.Fields)
		airGrp.GET("/connectors", ah.ListConnectors)
		airGrp.POST("/connectors", admin, ah.SaveConnector)
		airGrp.GET("/connectors/:id", ah.GetConnector)
		airGrp.PUT("/connectors/:id", admin, ah.SaveConnector)
		airGrp.DELETE("/connectors/:id", admin, ah.DeleteConnector)
		airGrp.POST("/connectors/:id/run", admin, ah.RunConnector)
		airGrp.POST("/connectors/:id/import", admin, ah.ImportCSV)
		airGrp.POST("/connectors/:id/push", admin, ah.Push)
		airGrp.GET("/systems", ah.ListSystems)
		airGrp.POST("/systems", admin, ah.SaveSystem)
		airGrp.PUT("/systems/:id", admin, ah.SaveSystem)
		airGrp.DELETE("/systems/:id", admin, ah.DeleteSystem)
		airGrp.GET("/chargeback", ah.Chargeback)
		airGrp.GET("/savings", ah.Savings)
		airGrp.GET("/kpis", ah.KPIs)
		airGrp.GET("/actions", ah.Actions)
	}

	ch := &handlers.CMMSHandler{Store: b.cmms, FDD: b.fdd}
	cmmsGrp := router.Group("/api/cmms", middleware.GlobalRateLimit())
	cmmsGrp.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.CMMS))
	{
		cmmsGrp.GET("/settings", ch.GetSettings)
		cmmsGrp.PUT("/settings", admin, ch.PutSettings)
		cmmsGrp.GET("/assets", ch.ListAssets)
		cmmsGrp.POST("/assets", admin, ch.SaveAsset)
		cmmsGrp.GET("/assets/:id", ch.GetAsset)
		cmmsGrp.PUT("/assets/:id", admin, ch.SaveAsset)
		cmmsGrp.DELETE("/assets/:id", admin, ch.DeleteAsset)
		cmmsGrp.GET("/parts", ch.ListParts)
		cmmsGrp.POST("/parts", admin, ch.SavePart)
		cmmsGrp.PUT("/parts/:id", admin, ch.SavePart)
		cmmsGrp.DELETE("/parts/:id", admin, ch.DeletePart)
		cmmsGrp.POST("/parts/:id/stock", admin, ch.AdjustStock)
		cmmsGrp.GET("/plans", ch.ListPlans)
		cmmsGrp.POST("/plans", admin, ch.SavePlan)
		cmmsGrp.PUT("/plans/:id", admin, ch.SavePlan)
		cmmsGrp.DELETE("/plans/:id", admin, ch.DeletePlan)
		cmmsGrp.GET("/kpis", ch.KPIs)
		// Work orders: any member opens one and works on it (the
		// technician's flow); changing its terms or deleting it is the
		// administrators'.
		cmmsGrp.GET("/work-orders", ch.ListWorkOrders)
		cmmsGrp.POST("/work-orders", ch.CreateWorkOrder)
		cmmsGrp.GET("/work-orders/:id", ch.GetWorkOrder)
		cmmsGrp.PUT("/work-orders/:id", admin, ch.UpdateWorkOrder)
		cmmsGrp.DELETE("/work-orders/:id", admin, ch.DeleteWorkOrder)
		cmmsGrp.POST("/work-orders/:id/actions", ch.Act)
		cmmsGrp.POST("/work-orders/:id/checklist", ch.AddCheckItem)
		cmmsGrp.PUT("/work-orders/:id/checklist/:item", ch.CheckItem)
		cmmsGrp.POST("/work-orders/:id/parts", ch.UsePart)
		cmmsGrp.DELETE("/work-orders/:id/parts/:line", ch.ReturnPart)
		cmmsGrp.POST("/work-orders/:id/labor", ch.AddLabor)
		cmmsGrp.POST("/work-orders/:id/photos", ch.AddPhoto)
		cmmsGrp.GET("/work-orders/:id/photos/:photo", ch.GetPhoto)
		cmmsGrp.DELETE("/work-orders/:id/photos/:photo", ch.DeletePhoto)
	}

	go b.every("fdd-learning", envDuration("OPENEDGE_FDD_LEARN_INTERVAL", 5*time.Minute), func(ctx context.Context) { b.runLearning(ctx, learn) })
	go b.every("fdd-faults-summary", envDuration("OPENEDGE_FDD_SUMMARY_INTERVAL", time.Minute), b.publishFaultSummaries)
	go b.gateLoop(envDuration("OPENEDGE_AIRPORT_TICK", 30*time.Second))
	go b.every("airport-aodb", envDuration("OPENEDGE_AIRPORT_AODB_TICK", time.Minute), b.runConnectors)
	go b.every("airport-systems", envDuration("OPENEDGE_AIRPORT_SYSTEMS_TICK", 5*time.Second), b.watchSystems)
	go b.every("cmms-plans", envDuration("OPENEDGE_CMMS_PLAN_INTERVAL", 5*time.Minute), b.runPlans)
}

// active says whether this server runs the jobs (the active one; a single
// server always is).
func (b *buildings) active(ctx context.Context) bool {
	if b.node == nil {
		return true
	}
	role, err := b.node.Observe(ctx)
	return err == nil && role != cluster.Standby
}

// every runs fn on the active server every period.
func (b *buildings) every(name string, period time.Duration, fn func(context.Context)) {
	t := time.NewTicker(period)
	defer t.Stop()
	for range t.C {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		if b.active(ctx) {
			func() {
				defer func() {
					if r := recover(); r != nil {
						log.Printf("[BUILDINGS] %s: %v", name, r)
					}
				}()
				fn(ctx)
			}()
		}
		cancel()
	}
}

// ---- FDD -------------------------------------------------------------------

// fddRuleAction is the action of an FDD rule's transition: open or clear
// the fault, then its alarm and its events.
func fddRuleAction(ctx context.Context, db *sql.DB, org, ruleID int, to string, at time.Time) ruleOutcome {
	out := ruleOutcome{Type: calc.ActionFDD}
	b := buildingsRT
	if b == nil {
		out.Detail = "FDD is not running"
		return out
	}
	if !modules.Enabled(ctx, db, org, modules.FDD) {
		out.OK, out.Detail = true, "the FDD module is switched off for this organization"
		return out
	}
	tr, err := b.fdd.OnRuleTransition(ctx, org, ruleID, to, at)
	if err != nil {
		out.Detail = err.Error()
		return out
	}
	b.faultFanout(ctx, org, tr)
	out.OK = true
	if tr.Fault != nil {
		out.Detail = fmt.Sprintf("fault %d %s", tr.Fault.ID, tr.Action)
	} else {
		out.Detail = tr.Action
	}
	return out
}

// faultFanout raises or clears a fault's alarm (type fdd, under the first
// tag of its evidence) through the path every alarm takes, and publishes its
// event and its machine's summary.
func (b *buildings) faultFanout(ctx context.Context, org int, tr fdd.Transition) {
	f := tr.Fault
	if f == nil || (tr.Action != "opened" && tr.Action != "cleared") {
		return
	}
	tag := f.PrimaryTag()
	switch {
	case tr.Action == "opened" && tag > 0:
		msg := fmt.Sprintf("%s (%.2f %s/h)", f.Message, f.CostPerHour, f.Currency)
		id, err := alarms.OpenEvent(ctx, b.db, tag, "fdd", f.Severity, msg, f.CostPerHour, f.StartedAt)
		if err != nil {
			log.Printf("[FDD] fault %d alarm: %v", f.ID, err)
			break
		}
		_ = b.fdd.SetAlarm(ctx, org, f.ID, id)
		fanOutAlarm(ctx, b.db, id, tag, "ACTIVE", "fdd", f.Severity, msg, f.CostPerHour, f.StartedAt)
	case tr.Action == "cleared" && f.AlarmEventID != nil:
		at := time.Now()
		if f.ClearedAt != nil {
			at = *f.ClearedAt
		}
		if err := alarms.ClearEvent(ctx, b.db, *f.AlarmEventID, at); err != nil {
			log.Printf("[FDD] fault %d clear: %v", f.ID, err)
			break
		}
		fanOutAlarm(ctx, b.db, *f.AlarmEventID, tag, "CLEARED", "fdd", f.Severity, f.Message+": rientrato", f.CostPerHour, at)
	}
	b.publishFault(ctx, org, f, tr.Action)
}

// fanOutAlarm sends an alarm whose row is written already through the path
// every alarm takes (handleAlarmEvent): notifications, webhooks, the
// namespace event, the workflow.
func fanOutAlarm(ctx context.Context, db *sql.DB, eventID, tagID int, status, alarmType, severity, message string, value float64, at time.Time) {
	var alias, site, area, gw string
	var org int
	if err := db.QueryRowContext(ctx, `
		SELECT t.alias, s.name, ar.name, g.name, s.org_id FROM tags t JOIN gateways g ON g.id = t.gateway_id
		JOIN areas ar ON ar.id = g.area_id JOIN sites s ON s.id = ar.site_id WHERE t.id = $1`, tagID).
		Scan(&alias, &site, &area, &gw, &org); err != nil {
		log.Printf("[BUILDINGS] alarm %d: %v", eventID, err)
		return
	}
	payload, _ := json.Marshal(map[string]interface{}{
		"event_id": eventID, "tag_id": tagID, "status": status, "alarm_type": alarmType, "severity": severity,
		"message": message, "value_at_trigger": value, "tag_alias": alias, "timestamp": at.UnixMilli(),
	})
	topic := fmt.Sprintf("sys/alarms/%d/%s/%s/%s/%s", org, naming.Slug(site), naming.Slug(area), naming.Slug(gw), naming.Slug(alias))
	handleAlarmEvent(topic, payload, db)
}

// machineNode is a machine's place on the namespace, when known.
func machineNode(org, assetID int) (*topics.Node, uns.Publisher) {
	m := machineEventsNow()
	if m == nil || m.pub == nil {
		return nil, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.assets[assetID]
	if a == nil || a.orgID != org || a.node == nil {
		return nil, nil
	}
	n := *a.node
	return &n, m.pub
}

// publishFault publishes …/{machine}/_events/fault and the machine's
// …/_faults summary, for a unit bound to a machine.
func (b *buildings) publishFault(ctx context.Context, org int, f *fdd.Fault, action string) {
	if f.AssetID == nil {
		return
	}
	node, pub := machineNode(org, *f.AssetID)
	if node == nil {
		return
	}
	_ = uns.PublishEvent(pub, node.Event("fault"), map[string]interface{}{
		"fault_id": f.ID, "equipment_id": f.EquipmentID, "equipment": f.Equipment, "rule": f.RuleKey, "name": f.NameIt,
		"source": f.Source, "event": action, "status": f.Status, "severity": f.Severity, "cost_per_hour": f.CostPerHour,
		"currency": f.Currency, "confidence": f.Confidence, "since": f.StartedAt.UnixMilli(), "ts": time.Now().UnixMilli()})
	b.publishSummary(ctx, org, *f.AssetID, node, pub)
}

// summaries remembers the last …/_faults published per machine.
var summaries sync.Map

func (b *buildings) publishSummary(ctx context.Context, org, assetID int, node *topics.Node, pub uns.Publisher) {
	s, err := b.fdd.ActiveByAsset(ctx, org, assetID)
	if err != nil {
		return
	}
	doc, _ := json.Marshal(s)
	key := node.Faults()
	if last, ok := summaries.Load(key); ok && last.(string) == string(doc) {
		return
	}
	payload := map[string]interface{}{}
	_ = json.Unmarshal(doc, &payload)
	payload["ts"] = time.Now().UnixMilli()
	out, _ := json.Marshal(payload)
	if err := uns.PublishRetained(pub, key, out); err == nil {
		summaries.Store(key, string(doc))
	}
}

// publishFaultSummaries keeps every machine's …/_faults current (a fault
// cleared while core-api was down, a cost that changed).
func (b *buildings) publishFaultSummaries(ctx context.Context) {
	by, err := b.fdd.AssetsWithUnits(ctx)
	if err != nil {
		return
	}
	off := modules.OrgsWithout(ctx, b.db, modules.FDD)
	for org, assets := range by {
		if off[org] {
			continue
		}
		for _, a := range assets {
			if node, pub := machineNode(org, a); node != nil {
				b.publishSummary(ctx, org, a, node, pub)
			}
		}
	}
}

// runLearning runs the learning detector over every unit with learning on,
// for the organizations with the module and learning on.
func (b *buildings) runLearning(ctx context.Context, cfg fdd.LearnConfig) {
	units, err := b.fdd.LearningUnits(ctx)
	if err != nil {
		log.Printf("[FDD] learning: %v", err)
		return
	}
	off := modules.OrgsWithout(ctx, b.db, modules.FDD)
	settings := map[int]fdd.Settings{}
	for i := range units {
		e := &units[i]
		if off[e.OrgID] {
			continue
		}
		s, ok := settings[e.OrgID]
		if !ok {
			if s, err = b.fdd.GetSettings(ctx, e.OrgID); err != nil {
				continue
			}
			settings[e.OrgID] = s
		}
		if !s.LearningEnabled {
			continue
		}
		tr, _, err := b.fdd.Learn(ctx, e, s, time.Now(), cfg)
		if err != nil {
			log.Printf("[FDD] learning %s: %v", e.Name, err)
			continue
		}
		b.faultFanout(ctx, e.OrgID, tr)
	}
}

// ---- Airport ---------------------------------------------------------------

func (b *buildings) wake() {
	select {
	case b.kick <- struct{}{}:
	default:
	}
}

// gateLoop runs the gates' executor every tick, and at once after an
// override.
func (b *buildings) gateLoop(tick time.Duration) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-t.C:
		case <-b.kick:
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		if b.active(ctx) {
			b.runGates(ctx)
		}
		cancel()
	}
}

// runGates puts every gate's HVAC in the state its flights (or the
// override) call for: a write of the on value, or the off value (or a
// release) through the platform's write path, audited as airport:org-{id},
// and logged in airport_hvac_actions. A failed command is tried again at the
// next tick.
func (b *buildings) runGates(ctx context.Context) {
	rows, err := b.db.QueryContext(ctx, `SELECT DISTINCT org_id FROM airport_gates WHERE enabled AND hvac_tag_id IS NOT NULL`)
	if err != nil {
		return
	}
	var orgs []int
	for rows.Next() {
		var o int
		if rows.Scan(&o) == nil {
			orgs = append(orgs, o)
		}
	}
	_ = rows.Close()
	off := modules.OrgsWithout(ctx, b.db, modules.Airport)
	now := time.Now()
	for _, org := range orgs {
		if off[org] {
			continue
		}
		s, err := b.air.GetSettings(ctx, org)
		if err != nil {
			continue
		}
		gates, err := b.air.ListGates(ctx, org)
		if err != nil {
			continue
		}
		for i := range gates {
			g := &gates[i]
			if !g.Enabled || g.HVACTag == nil {
				continue
			}
			if g.ModeUntil != nil && !now.Before(*g.ModeUntil) && g.Mode != airport.ModeAuto {
				_, _ = b.air.SetMode(ctx, org, g.ID, airport.ModeAuto, nil, "expired")
				g.Mode, g.ModeUntil = airport.ModeAuto, nil
			}
			plan, err := b.air.Plan(ctx, org, g, &s, now.Add(-time.Hour), now.Add(time.Hour), now)
			if err != nil {
				continue
			}
			if plan.Desired == g.HVACState {
				continue
			}
			b.commandGate(ctx, org, g, plan, now)
		}
	}
}

// commandGate sends one gate's command.
func (b *buildings) commandGate(ctx context.Context, org int, g *airport.Gate, plan *airport.GatePlan, now time.Time) {
	on := plan.Desired == airport.ModeOn
	reason := "flight"
	if g.Mode != airport.ModeAuto {
		reason = "manual:" + g.ModeBy
	}
	var flight *int64
	if w := airport.Due(plan.Windows, now); w != nil && len(w.Flights) > 0 {
		f := w.Flights[0]
		flight = &f
	}
	var t writeTarget
	var tagOrg int
	err := b.db.QueryRowContext(ctx, `SELECT t.id, t.gateway_id, t.code, t.data_type, s.org_id FROM tags t
		JOIN gateways gw ON gw.id = t.gateway_id JOIN areas a ON a.id = gw.area_id JOIN sites s ON s.id = a.site_id
		WHERE t.id = $1`, *g.HVACTag).Scan(&t.ID, &t.GatewayID, &t.Code, &t.DataType, &tagOrg)
	if err != nil || tagOrg != org {
		_ = b.air.RecordAction(ctx, org, g, on, reason, flight, false, "the HVAC tag is not a tag of this organization", now)
		return
	}
	detail := fmt.Sprintf("gate %s %s (%s)", g.Code, plan.Desired, reason)
	switch {
	case b.mqtt == nil:
		err = fmt.Errorf("no broker")
	case !on && g.OffMode == "release":
		err = sendRelease(b.db, b.mqtt, t, "airport", org, detail)
	default:
		value := g.OffValue
		if on {
			value = g.OnValue
		}
		var v interface{} = value
		if t.DataType == "BOOL" {
			v = value != 0
		}
		err = sendWrite(b.db, b.mqtt, t, v, now.UnixMilli(), "airport", org, detail)
	}
	msg := detail
	if err != nil {
		msg = err.Error()
	}
	if rerr := b.air.RecordAction(ctx, org, g, on, reason, flight, err == nil, msg, now); rerr != nil {
		log.Printf("[AIRPORT] gate %s: %v", g.Code, rerr)
	}
}

// sendRelease gives back the command the platform holds on a BACnet point
// (the point returns to its schedule or relinquish default), with the same
// checks and audit as a write.
func sendRelease(db *sql.DB, mqttClient *mqtt.Client, tag writeTarget, via string, orgID int, detail string) error {
	if err := handlers.GatewayAcceptsWrites(context.Background(), db, tag.GatewayID, tag.Code); err != nil {
		return err
	}
	// Giving a point back changes what the device does, as a write does: a
	// tag whose writes need a signature is refused here too, and audited.
	if handlers.Signatures.WriteNeedsSignature(context.Background(), orgID, tag.ID) {
		err := errors.New("writes to this tag need an electronic signature (Compliance pack): write it from the OpenEdge interface")
		log.Printf("[WRITE CMD] REJECTED release of tag %d: %v", tag.ID, err)
		audit.LogSystem(db, fmt.Sprintf("%s:org-%d", via, orgID), audit.Entry{Action: "tag.release", Success: false, Details: map[string]interface{}{
			"org_id": orgID, "tag_id": tag.ID, "code": tag.Code, "via": via, "topic": detail, "error": err.Error()}})
		return err
	}
	cmd := models.NewWriteCommand(tag.ID, tag.Code, nil, tag.DataType)
	cmd.Release = true
	payload, _ := json.Marshal(cmd)
	err := mqttClient.Publish(fmt.Sprintf("cmd/write/%d", tag.GatewayID), string(payload))
	details := map[string]interface{}{"tag_id": tag.ID, "code": tag.Code, "gateway_id": tag.GatewayID, "via": via, "topic": detail}
	if err != nil {
		details["error"] = err.Error()
	}
	audit.LogSystem(db, fmt.Sprintf("%s:org-%d", via, orgID), audit.Entry{Action: "tag.release", Success: err == nil, Details: details})
	return err
}

// runConnectors pulls the AODB connectors whose interval is up.
func (b *buildings) runConnectors(ctx context.Context) {
	list, err := b.air.DueConnectors(ctx, time.Now())
	if err != nil {
		return
	}
	off := modules.OrgsWithout(ctx, b.db, modules.Airport)
	for i := range list {
		c := &list[i]
		if off[c.OrgID] {
			continue
		}
		if res, err := b.air.Pull(ctx, c.OrgID, c); err != nil {
			log.Printf("[AIRPORT] connector %s: %v", c.Name, err)
		} else if res.Created+res.Updated > 0 {
			log.Printf("[AIRPORT] connector %s: %d new, %d updated", c.Name, res.Created, res.Updated)
			b.wake()
		}
	}
}

// watchSystems turns the AGL circuits' and BHS lines' fault states into
// alarms (type agl or bhs) and clears them when the state is back.
func (b *buildings) watchSystems(ctx context.Context) {
	list, err := b.air.ListSystems(ctx, 0)
	if err != nil {
		return
	}
	off := modules.OrgsWithout(ctx, b.db, modules.Airport)
	now := time.Now()
	for i := range list {
		s := &list[i]
		if off[s.OrgID] {
			continue
		}
		v, ok := currentValue(s.StateTagID)
		if !ok {
			continue
		}
		fault := s.IsFault(v)
		switch {
		case fault && s.AlarmEventID == nil:
			msg := fmt.Sprintf("%s %s: %s", map[string]string{airport.SystemAGL: "AGL", airport.SystemBHS: "BHS"}[s.Kind], s.Name, s.Text(v))
			id, err := alarms.OpenEvent(ctx, b.db, s.StateTagID, s.Kind, s.Severity, msg, v, now)
			if err != nil {
				continue
			}
			_ = b.air.SetSystemAlarm(ctx, s.ID, &id)
			fanOutAlarm(ctx, b.db, id, s.StateTagID, "ACTIVE", s.Kind, s.Severity, msg, v, now)
		case !fault && s.AlarmEventID != nil:
			id := *s.AlarmEventID
			if err := alarms.ClearEvent(ctx, b.db, id, now); err != nil {
				continue
			}
			_ = b.air.SetSystemAlarm(ctx, s.ID, nil)
			fanOutAlarm(ctx, b.db, id, s.StateTagID, "CLEARED", s.Kind, s.Severity, s.Name+": "+s.Text(v), v, now)
		}
	}
}

// systemCleared clears the alarm of a system being deleted.
func (b *buildings) systemCleared(ctx context.Context, org int, s *airport.System, alarmID int) {
	var tag int
	if b.db.QueryRowContext(ctx, `SELECT tag_id FROM alarm_events WHERE id = $1 AND clear_time IS NULL LIMIT 1`, alarmID).Scan(&tag) != nil {
		return
	}
	now := time.Now()
	if alarms.ClearEvent(ctx, b.db, alarmID, now) == nil {
		fanOutAlarm(ctx, b.db, alarmID, tag, "CLEARED", "agl", "warning", "system removed", 0, now)
	}
}

// ---- CMMS ------------------------------------------------------------------

// runPlans makes the work orders of the plans due, on one server at a time
// (two making the same plan's work order at once would make it twice).
func (b *buildings) runPlans(ctx context.Context) {
	var made []cmms.WorkOrder
	var err error
	if _, lerr := cluster.Exclusive(ctx, b.db, "cmms-plans", func(ctx context.Context) {
		made, err = b.cmms.RunPlans(ctx, modules.OrgsWithout(ctx, b.db, modules.CMMS), time.Now())
	}); lerr != nil {
		err = lerr
	}
	if err != nil {
		log.Printf("[CMMS] plans: %v", err)
	}
	for i := range made {
		log.Printf("[CMMS] plan made %s (%s)", made[i].Number, made[i].Title)
	}
}

// publishWorkOrder publishes …/{machine}/_events/workorder for a work order
// of an asset bound to a machine.
func publishWorkOrder(org int, w *cmms.WorkOrder, action, from string) {
	if w.MachineID == nil {
		return
	}
	node, pub := machineNode(org, *w.MachineID)
	if node == nil {
		return
	}
	_ = uns.PublishEvent(pub, node.Event("workorder"), map[string]interface{}{
		"work_order_id": w.ID, "number": w.Number, "title": w.Title, "event": action, "status": w.Status, "previous": from,
		"priority": w.Priority, "source": w.Source, "source_ref": w.SourceRef, "assignee": w.Assignee, "asset": w.Asset,
		"custom": publicCustom(org, customfields.WorkOrder, w.Custom), "ts": time.Now().UnixMilli()})
}
