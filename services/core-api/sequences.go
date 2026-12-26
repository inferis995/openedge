package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
	"github.com/ralph/industrial-edge-middleware/internal/sequences"
)

// Supervisory interlocks and start/stop sequences (internal/sequences,
// docs/modules/SEQUENCES.md). The engine runs here, on the active server:
// it acts through sendWrite (the checks, the scaling, the signatures, the
// audit as interlock:org-{id} and sequence:org-{id}) and files its alarms as
// the rules do. Every platform write passes its check (handlers.InterlockGuard).

// seqEngine is the engine, for the rules' sequence action.
var seqEngine atomic.Pointer[sequences.Engine]

func registerSequences(router *gin.Engine, database *sql.DB, mqttClient *mqtt.Client, rc *redis.Client, node *cluster.Node) {
	hooks := sequences.Hooks{
		Write: func(ctx context.Context, org, tagID int, value float64, via, detail string) error {
			return sequenceWrite(ctx, database, mqttClient, org, tagID, value, via, detail)
		},
		Alarm: func(ctx context.Context, org, tagID int, severity, message string, value float64) (int, error) {
			return sequenceAlarm(ctx, database, org, tagID, severity, message, value)
		},
		ClearAlarm: func(ctx context.Context, org, alarmID int) { sequenceAlarmClear(ctx, database, org, alarmID) },
		Active:     func(ctx context.Context) bool { return active(ctx, node) },
	}
	if rc != nil {
		hooks.Values = sequences.Values(handlers.RedisCurrentValues(rc))
	}
	engine := sequences.New(database, hooks)
	engine.Go = bg.Go
	seqEngine.Store(engine)
	handlers.InterlockGuard = engine.Check

	h := &handlers.SequencesHandler{DB: database, Engine: engine}
	admin := middleware.RequireRole(models.RoleAdmin)
	// Reset, bypass and the commands of a run act on the plant: the
	// permission of a tag write, as a batch's commands.
	operator := middleware.RequirePermission(database, middleware.PermWriteTags)

	interlocks := router.Group("/api/interlocks", middleware.GlobalRateLimit())
	interlocks.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Sequences))
	{
		interlocks.GET("", h.ListInterlocks)
		interlocks.POST("", admin, h.SaveInterlock)
		interlocks.GET("/:id", h.GetInterlock)
		interlocks.PUT("/:id", admin, h.SaveInterlock)
		interlocks.DELETE("/:id", admin, h.DeleteInterlock)
		interlocks.GET("/:id/events", h.InterlockEvents)
		interlocks.POST("/:id/reset", operator, h.ResetInterlock)
		interlocks.POST("/:id/bypass", operator, h.BypassInterlock)
		interlocks.DELETE("/:id/bypass", operator, h.EndBypass)
	}
	seqDefs := router.Group("/api/sequences", middleware.GlobalRateLimit())
	seqDefs.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Sequences))
	{
		seqDefs.GET("", h.ListSequences)
		seqDefs.POST("", admin, h.SaveSequence)
		seqDefs.GET("/:id", h.GetSequence)
		seqDefs.PUT("/:id", admin, h.SaveSequence)
		seqDefs.DELETE("/:id", admin, h.DeleteSequence)
		seqDefs.POST("/:id/start", operator, h.StartSequence)
		seqDefs.POST("/:id/abort", operator, h.AbortSequence)
	}
	seqRuns := router.Group("/api/sequence-runs", middleware.GlobalRateLimit())
	seqRuns.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Sequences))
	{
		seqRuns.GET("", h.ListRuns)
		seqRuns.GET("/:id", h.GetRun)
		seqRuns.POST("/:id/commands", operator, h.RunCommand)
	}

	interval := time.Second
	if d, err := time.ParseDuration(os.Getenv("OPENEDGE_SEQUENCES_TICK")); err == nil && d >= 100*time.Millisecond {
		interval = d
	}
	bg.Loop(context.Background(), "sequences", func(ctx context.Context) { engine.Run(ctx, interval) })
}

// sequenceWrite writes through the platform's write path, to a tag of the
// organization.
func sequenceWrite(ctx context.Context, db *sql.DB, mqttClient *mqtt.Client, org, tagID int, value float64, via, detail string) error {
	var t writeTarget
	var tagOrg int
	if err := db.QueryRowContext(ctx, `
		SELECT t.id, t.gateway_id, t.code, t.data_type, s.org_id FROM tags t JOIN gateways g ON g.id = t.gateway_id
		JOIN areas ar ON ar.id = g.area_id JOIN sites s ON s.id = ar.site_id WHERE t.id = $1`, tagID).
		Scan(&t.ID, &t.GatewayID, &t.Code, &t.DataType, &tagOrg); err != nil || tagOrg != org {
		return fmt.Errorf("tag %d is not a tag of this organization", tagID)
	}
	if mqttClient == nil {
		return fmt.Errorf("MQTT is not available")
	}
	return sendWrite(db, mqttClient, t, value, time.Now().UnixMilli(), via, org, detail)
}

// sequenceAlarm opens an alarm under a tag of the organization and fans it
// out like every alarm (notifications, webhooks, the namespace event).
func sequenceAlarm(ctx context.Context, db *sql.DB, org, tagID int, severity, message string, value float64) (int, error) {
	at := time.Now()
	id, err := alarms.OpenEvent(ctx, db, tagID, "interlock", severity, message, value, at)
	if err != nil {
		return 0, err
	}
	alarmFanout(ctx, db, "interlock", org, tagID, id, "ACTIVE", severity, message, value, at)
	return id, nil
}

func sequenceAlarmClear(ctx context.Context, db *sql.DB, org, alarmID int) {
	var tagID int
	var severity, message string
	var value sql.NullFloat64
	if err := db.QueryRowContext(ctx, `SELECT tag_id, severity, COALESCE(message, ''), value_at_trigger FROM alarm_events
		WHERE id = $1 AND clear_time IS NULL`, alarmID).Scan(&tagID, &severity, &message, &value); err != nil {
		return
	}
	at := time.Now()
	if err := alarms.ClearEvent(ctx, db, alarmID, at); err != nil {
		log.Printf("[SEQUENCES] clearing alarm %d: %v", alarmID, err)
		return
	}
	alarmFanout(ctx, db, "interlock", org, tagID, alarmID, "CLEARED", severity, message, value.Float64, at)
}

// sequenceRuleAction is a rule's sequence action (start or abort).
func sequenceRuleAction(ctx context.Context, org, ruleID int, rule string, sequenceID int, command string) ruleOutcome {
	out := ruleOutcome{Type: "sequence"}
	e := seqEngine.Load()
	if e == nil {
		out.Detail = "the sequences are not available"
		return out
	}
	if !modules.Enabled(ctx, e.DB, org, modules.Sequences) {
		out.Detail = "the sequences module is off for this organization"
		return out
	}
	detail, err := e.RuleCommand(ctx, org, sequenceID, command, fmt.Sprintf("rule:org-%d rule %d (%s)", org, ruleID, rule))
	if err != nil {
		out.Detail = err.Error()
		return out
	}
	out.OK, out.Detail = true, detail
	return out
}
