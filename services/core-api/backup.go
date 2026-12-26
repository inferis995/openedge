package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/backup"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/notifications"
)

// startBackups builds the backup engine, starts its schedule and mounts its
// routes on /api/system (docs/deploy/BACKUP.md).
func startBackups(api, system *gin.RouterGroup, database *sql.DB, cfg *db.Config, node *cluster.Node,
	mqtt handlers.MQTTClient, notifier *notifications.Dispatcher) {
	// Backups are made, and above all restored, as the owner of the tables: a
	// server role of its own may not create a database.
	owner := cfg.Owner()
	e := &backup.Engine{
		DB:   database,
		Conn: backup.Conn{Host: owner.Host, Port: owner.Port, User: owner.User, Password: owner.Password, Database: owner.Database},
		Dir:  getEnv("BACKUP_PATH", "/backups"),
		Active: func() bool {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			role, err := node.Observe(ctx)
			return err == nil && role != cluster.Standby
		},
		Notify: func(severity, text string) {
			notifier.Dispatch(notifications.Event{
				TagAlias: "sistema/backup", Severity: severity, Status: "ACTIVE", Description: text, OccurredAt: time.Now().UTC(),
			})
		},
		Migrate: func(_ context.Context, c backup.Conn) error {
			restored := *cfg
			restored.Database = c.Database
			return db.MigrateOther(restored)
		},
		Restored: func() { afterRestore(database, mqtt) },
	}
	if node.Enabled() {
		e.Node = node.Name
	}
	backup.ProtectStoredSecret(context.Background(), database)
	ctx, _ := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM) //nolint:govet // as long as the process
	e.Start(ctx)

	h := handlers.NewBackupHandler(database, e)
	if err := h.EnsureTimescaleDBStructures(); err != nil {
		log.Printf("Warning: TimescaleDB structures: %v", err)
	}
	admin := system.Group("", middleware.RequireGlobalAdmin())
	admin.GET("/backup", h.ExportBackup)
	admin.GET("/backup/status", h.Status)
	admin.GET("/backup/settings", h.GetBackupSettings)
	admin.PUT("/backup/settings", h.UpdateBackupSettings)
	admin.GET("/backup/list", h.ListBackups)
	admin.GET("/backup/catalog", h.GetCatalog)
	admin.GET("/backup/runs", h.GetRuns)
	admin.GET("/backup/audit", h.GetAudit)
	admin.POST("/backup/run", h.RunBackupNow)
	admin.POST("/backup/test", h.RunRestoreTest)
	admin.GET("/backup/files/:filename", h.DownloadBackup)
	admin.POST("/backup/files/:filename/link", h.DownloadLink)
	admin.DELETE("/backup/files/:filename", h.DeleteBackup)
	admin.GET("/backup/remote", h.ListRemote)
	admin.POST("/backup/s3/test", h.TestS3)
	admin.POST("/restore", h.ImportRestore)
	admin.POST("/restore/uploads", h.StartUpload)
	admin.PUT("/restore/uploads/:id", h.AppendUpload)
	admin.DELETE("/restore/uploads/:id", h.CancelUpload)
	admin.POST("/restore/start", h.StartRestore)
	admin.POST("/restore/restart", h.PostRestore)
	admin.DELETE("/restore/previous/:name", h.DropPrevious)
	// No session: the address is given to a global administrator, works once
	// and for two minutes.
	api.GET("/backup-download/:ticket", h.DownloadByLink)
}

// afterRestore tells the services that the database is another one. They
// reconnect by themselves (their connections were closed); what they must be
// told is to read their configuration again. core-api keeps too much in memory
// to do the same: it starts again, in place.
func afterRestore(database *sql.DB, mqtt handlers.MQTTClient) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tell := func(topic, payload string) {
		if mqtt == nil {
			return
		}
		if err := mqtt.PublishWithQoS(topic, payload, 1, false); err != nil {
			log.Printf("[BACKUP] telling the services on %s: %v", topic, err)
		}
	}
	tell("sys/command/restore-complete", "restore-complete")
	tell("sys/command/settings-reload", `{"command":"settings-reload"}`)
	rows, err := database.QueryContext(ctx, `SELECT id FROM gateways WHERE enabled`)
	if err != nil {
		log.Printf("[BACKUP] reading the gateways to reload: %v", err)
	} else {
		for rows.Next() {
			var id int
			if rows.Scan(&id) == nil {
				tell(fmt.Sprintf("sys/command/reload/%d", id), "reload")
			}
		}
		if err := rows.Err(); err != nil {
			log.Printf("[BACKUP] reading the gateways to reload: %v", err)
		}
		_ = rows.Close()
	}
	log.Println("[BACKUP] the database was replaced: starting core-api again")
	restartWanted.Store(true)
	go func() {
		time.Sleep(3 * time.Second) // the page asks once more and hears it went well
		if p, err := os.FindProcess(os.Getpid()); err == nil {
			_ = p.Signal(syscall.SIGTERM)
		}
	}()
}

var restartWanted atomic.Bool

// restartIfWanted runs the program again in the place of this one (same
// process, same container), at the end of an orderly shutdown.
func restartIfWanted() {
	if !restartWanted.Load() {
		return
	}
	self, err := os.Executable()
	if err == nil {
		// #nosec G204 G702 -- this same program, with the arguments it was started with.
		err = syscall.Exec(self, os.Args, os.Environ())
	}
	// Still here: whoever supervises the process starts it (the restart
	// policy of the compose files).
	log.Printf("[BACKUP] starting again in place: %v", err)
	os.Exit(1)
}
