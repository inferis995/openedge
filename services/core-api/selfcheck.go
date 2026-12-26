package main

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/notifications"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
	"github.com/ralph/industrial-edge-middleware/internal/selfcheck"
)

// startSelfCheck watches the server core-api runs on and tells the operators
// when something breaks, also where the monitoring profile is not running
// (docs/deploy/MONITORING.md).
func startSelfCheck(system *gin.RouterGroup, db *sql.DB, mqttClient *mqtt.Client, redisClient *redis.Client, node *cluster.Node, d *notifications.Dispatcher) {
	cfg := &selfcheck.Config{
		DB:           db,
		HistorianURL: strings.TrimRight(strings.TrimSpace(os.Getenv("HISTORIAN_URL")), "/"),
		Disks:        []string{"/", getEnv("BACKUP_PATH", "/backups")},
		Skip:         strings.Split(os.Getenv("OPENEDGE_SELFCHECK_SKIP"), ","),
	}
	if mqttClient != nil {
		cfg.Broker = mqttClient.IsConnected
	}
	if redisClient != nil {
		cfg.Redis = redisClient.Ping
	}
	// The name only where it tells two servers apart: a container's own changes
	// at every update, and the problems left open would be lost with it.
	store, server := &selfcheck.DBStore{DB: db}, ""
	if node.Enabled() {
		store.Node, server = node.Name, " ("+node.Name+")"
		cfg.Standby = func(ctx context.Context) bool {
			role, err := node.Observe(ctx)
			return err == nil && role == cluster.Standby
		}
	}
	w := selfcheck.New(selfcheck.Checks(cfg), store, selfcheckAnnouncer{d: d, server: server})
	system.GET("/problems", middleware.RequireGlobalAdmin(), handlers.SystemProblems(w, store))
	bg.Loop(context.Background(), "self-check", func(ctx context.Context) { w.Run(ctx, 30*time.Second) })
}

// selfcheckAnnouncer sends the problems on the alarms' channels, in the
// language of the other system notices.
type selfcheckAnnouncer struct {
	d      *notifications.Dispatcher
	server string // which one of a pair
}

func (a selfcheckAnnouncer) Problem(p *selfcheck.Problem, done func(told bool)) {
	a.send(p, "ACTIVE", p.Message, done)
}

// Resolved keeps the severity of the problem: whoever was told of a critical
// one is told that it is over, whatever the least severity they asked for.
func (a selfcheckAnnouncer) Resolved(p *selfcheck.Problem) {
	lasted := p.ResolvedAt.Sub(p.StartedAt).Round(time.Minute)
	a.send(p, "CLEARED", "Rientrato dopo "+strings.TrimSuffix(max(lasted, time.Minute).String(), "0s")+". Era: "+p.Message, func(bool) {})
}

func (a selfcheckAnnouncer) send(p *selfcheck.Problem, status, text string, done func(told bool)) {
	e := notifications.Event{
		TagAlias:    "sistema/" + p.Key + a.server,
		Severity:    p.Severity,
		Status:      status,
		Description: text,
		OccurredAt:  time.Now().UTC(),
	}
	// On its own: with the database hanging, the look for a maintenance window
	// takes its time, and the checks must go on.
	bg.Go("self-check notice "+p.Key, func() { done(a.d.Tell(&e)) })
}
