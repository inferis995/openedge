package handlers

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/backup"
)

// BackupHandler is the API of the backups (docs/deploy/BACKUP.md); the work is
// done by internal/backup. Every route is for the administrators of the
// platform: a backup holds every organization's data.
type BackupHandler struct {
	db     *sql.DB
	engine *backup.Engine

	mu      sync.Mutex
	tickets map[string]ticket
	uploads map[string]*upload
}

// NewBackupHandler builds the handler around the engine of this server.
func NewBackupHandler(db *sql.DB, engine *backup.Engine) *BackupHandler {
	return &BackupHandler{db: db, engine: engine, tickets: map[string]ticket{}, uploads: map[string]*upload{}}
}

// backupError answers with the status that fits err. What the administrator
// can do something about is said as it is.
func backupError(c *gin.Context, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, backup.ErrBusy), errors.Is(err, backup.ErrLastBackup), errors.Is(err, backup.ErrUnreadable):
		status = http.StatusConflict
	case errors.Is(err, backup.ErrNoBackup), errors.Is(err, backup.ErrNoSuchPrevious):
		status = http.StatusNotFound
	case errors.Is(err, backup.ErrBadName), errors.Is(err, backup.ErrInvalid), errors.Is(err, backup.ErrNotABackup),
		errors.Is(err, backup.ErrBadIdentity), errors.Is(err, backup.ErrNeedsIdentity), errors.Is(err, backup.ErrWrongIdentity):
		status = http.StatusBadRequest
	case errors.Is(err, backup.ErrNoSpace):
		status = http.StatusInsufficientStorage
	default:
		log.Printf("[BACKUP] %s %s: %v", c.Request.Method, c.FullPath(), err)
	}
	c.JSON(status, gin.H{"error": err.Error()})
}

// long lifts the server's time limits from a request that moves gigabytes or
// waits for an operation.
func long(c *gin.Context) {
	rc := http.NewResponseController(c.Writer)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
}

// Status is the state of the backups: the schedule, the last results, the
// operation under way.
func (h *BackupHandler) Status(c *gin.Context) {
	audit.Skip(c) // the page asks every few seconds
	o, err := h.engine.Overview(c.Request.Context())
	if err != nil {
		backupError(c, err)
		return
	}
	c.JSON(http.StatusOK, o)
}

// answer replies to a request that started an operation: at once with
// ?async=1 (the page follows it with Status), otherwise when it is over.
func (h *BackupHandler) answer(c *gin.Context, job *backup.Job, done <-chan struct{}, err error) (*backup.Job, bool) {
	if err != nil {
		backupError(c, err)
		return nil, false
	}
	if async, _ := strconv.ParseBool(c.Query("async")); async {
		c.JSON(http.StatusAccepted, job)
		return nil, false
	}
	long(c)
	select {
	case <-done:
	case <-c.Request.Context().Done():
		// Whoever asked has gone; the operation goes on.
		return nil, false
	}
	job = h.engine.Current()
	if job.Status == backup.StatusFailed || job.Status == backup.StatusSkipped {
		c.JSON(http.StatusInternalServerError, gin.H{"error": job.Message, "job": job})
		return nil, false
	}
	return job, true
}

// ExportBackup makes a backup and sends the file.
func (h *BackupHandler) ExportBackup(c *gin.Context) {
	_, by := recipesActor(c)
	job, done, err := h.engine.Backup(backup.KindManual, by)
	if ended, ok := h.answer(c, job, done, err); ok {
		h.send(c, ended.Filename, by)
	}
}

// RunBackupNow makes a backup and says how it went.
func (h *BackupHandler) RunBackupNow(c *gin.Context) {
	_, by := recipesActor(c)
	job, done, err := h.engine.Backup(backup.KindManual, by)
	if ended, ok := h.answer(c, job, done, err); ok {
		c.JSON(http.StatusOK, gin.H{"status": "success", "filename": ended.Filename, "size_bytes": ended.SizeBytes, "job": ended})
	}
}

// RunRestoreTest restores the newest backup into a temporary database.
func (h *BackupHandler) RunRestoreTest(c *gin.Context) {
	_, by := recipesActor(c)
	job, done, err := h.engine.Test(by)
	if ended, ok := h.answer(c, job, done, err); ok {
		c.JSON(http.StatusOK, gin.H{"status": "success", "job": ended})
	}
}

// legacySettings is the shape /backup/settings has always had. The settings
// themselves are the backup_* keys of /api/system/settings.
type legacySettings struct {
	Enabled    bool   `json:"enabled"`
	Interval   string `json:"interval"` // 6h, 12h, 24h, 7d; custom when schedule is something else
	Schedule   string `json:"schedule"` // cron, in timezone
	TimeZone   string `json:"timezone"`
	BackupType string `json:"backup_type"` // always "full"
	Retention  int    `json:"retention"`   // days
	NextRun    string `json:"next_run"`
	LastRun    string `json:"last_run"`
	LastStatus string `json:"last_status"`
}

// GetBackupSettings returns the automatic backup's configuration.
func (h *BackupHandler) GetBackupSettings(c *gin.Context) {
	audit.Skip(c)
	s, err := backup.LoadSettings(c.Request.Context(), h.db)
	if err != nil {
		backupError(c, err)
		return
	}
	o, err := h.engine.Overview(c.Request.Context())
	if err != nil {
		backupError(c, err)
		return
	}
	out := legacySettings{
		Enabled: s.Enabled, Interval: intervalOf(s.Schedule), Schedule: s.Schedule, TimeZone: o.TimeZone,
		BackupType: "full", Retention: s.RetentionDays,
	}
	if o.NextRun != nil {
		out.NextRun = o.NextRun.Format(time.RFC3339)
	}
	if o.LastBackup != nil {
		out.LastRun, out.LastStatus = o.LastBackup.StartedAt.Format(time.RFC3339), "success"
		if o.LastBackup.Status == backup.StatusFailed {
			out.LastStatus = "failed"
		}
	}
	c.JSON(http.StatusOK, out)
}

func intervalOf(cron string) string {
	f := strings.Fields(cron)
	if len(f) != 5 || f[2] != "*" || f[3] != "*" {
		return "custom"
	}
	if _, err := strconv.Atoi(f[1]); err != nil {
		switch {
		case f[1] == "*/6" && f[4] == "*":
			return "6h"
		case f[1] == "*/12" && f[4] == "*":
			return "12h"
		}
		return "custom"
	}
	if f[4] == "*" {
		return "24h"
	}
	if _, err := strconv.Atoi(f[4]); err == nil {
		return "7d"
	}
	return "custom"
}

// UpdateBackupSettings changes them. What the request does not carry stays as
// it is.
func (h *BackupHandler) UpdateBackupSettings(c *gin.Context) {
	var req struct {
		Enabled   *bool   `json:"enabled"`
		Interval  *string `json:"interval"`
		Schedule  *string `json:"schedule"`
		Retention *int    `json:"retention"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	s, err := backup.LoadSettings(c.Request.Context(), h.db)
	if err != nil {
		backupError(c, err)
		return
	}
	kv := map[string]string{}
	if req.Enabled != nil {
		kv[backup.KeyEnabled] = strconv.FormatBool(*req.Enabled)
	}
	if req.Retention != nil {
		kv[backup.KeyRetention] = strconv.Itoa(*req.Retention)
	}
	switch {
	case req.Schedule != nil && *req.Schedule != "" && *req.Schedule != s.Schedule:
		kv[backup.KeySchedule] = *req.Schedule
	case req.Interval != nil && *req.Interval != "" && *req.Interval != intervalOf(s.Schedule):
		cron, ok := map[string]string{"6h": "0 */6 * * *", "12h": "0 */12 * * *", "24h": backup.DefaultSchedule, "7d": "0 3 * * 0"}[*req.Interval]
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "interval must be 6h, 12h, 24h or 7d; anything else goes in schedule, as a cron expression"})
			return
		}
		kv[backup.KeySchedule] = cron
	}
	if kv, err = backup.Normalize(kv); err == nil {
		err = backup.SaveSettings(c.Request.Context(), h.db, kv)
	}
	if err != nil {
		backupError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Backup settings updated"})
}

// ListBackups lists the files in this server's folder.
func (h *BackupHandler) ListBackups(c *gin.Context) {
	audit.Skip(c)
	list, err := h.list(c)
	if err != nil {
		backupError(c, err)
		return
	}
	out := make([]gin.H, 0, len(list))
	for i := range list {
		if list[i].Here {
			out = append(out, gin.H{"filename": list[i].Filename, "size": list[i].SizeBytes, "created_at": list[i].CreatedAt.Format(time.RFC3339),
				"type": "full", "encrypted": list[i].Encrypted})
		}
	}
	c.JSON(http.StatusOK, out)
}

func (h *BackupHandler) list(c *gin.Context) ([]backup.Entry, error) {
	// The folder has the last word: files come and go without asking.
	if err := h.engine.Reconcile(c.Request.Context()); err != nil {
		log.Printf("[BACKUP] reading the folder: %v", err)
	}
	return h.engine.List(c.Request.Context())
}

// GetCatalog lists the backups with all that is known about them.
func (h *BackupHandler) GetCatalog(c *gin.Context) {
	audit.Skip(c)
	list, err := h.list(c)
	if err != nil {
		backupError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// GetRuns lists the last operations.
func (h *BackupHandler) GetRuns(c *gin.Context) {
	audit.Skip(c)
	runs, err := h.engine.Runs(c.Request.Context(), 100)
	if err != nil {
		backupError(c, err)
		return
	}
	c.JSON(http.StatusOK, runs)
}

// BackupAuditEntry represents a row in backup_audit.
type BackupAuditEntry struct {
	ID        int64  `json:"id"`
	Action    string `json:"action"`
	Filename  string `json:"filename"`
	UserEmail string `json:"user_email"`
	IPAddr    string `json:"ip_addr"`
	Details   string `json:"details"`
	CreatedAt string `json:"created_at"`
}

// GetAudit returns the last 100 backup audit entries.
func (h *BackupHandler) GetAudit(c *gin.Context) {
	audit.Skip(c)
	rows, err := h.db.QueryContext(c.Request.Context(), `
		SELECT id, action, COALESCE(filename,''), COALESCE(user_email,''),
		       COALESCE(ip_addr,''), COALESCE(details,''), created_at
		FROM backup_audit
		ORDER BY created_at DESC
		LIMIT 100`)
	if err != nil {
		backupError(c, err)
		return
	}
	defer func() { _ = rows.Close() }()
	entries := make([]BackupAuditEntry, 0)
	for rows.Next() {
		var e BackupAuditEntry
		if err := rows.Scan(&e.ID, &e.Action, &e.Filename, &e.UserEmail, &e.IPAddr, &e.Details, &e.CreatedAt); err != nil {
			backupError(c, err)
			return
		}
		entries = append(entries, e)
	}
	c.JSON(http.StatusOK, entries)
}

// ticket lets a browser fetch one file, once: a link cannot carry the
// session's header, and a file of gigabytes does not go through the page's
// memory.
type ticket struct {
	file, by string
	until    time.Time
}

const ticketLife = 2 * time.Minute

func randomID() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// DownloadLink gives the address a browser can download a backup from. It
// works once, for two minutes.
func (h *BackupHandler) DownloadLink(c *gin.Context) {
	name := c.Param("filename")
	if _, err := h.engine.Path(name); err != nil {
		backupError(c, err)
		return
	}
	_, by := recipesActor(c)
	id, now := randomID(), time.Now()
	h.mu.Lock()
	for k, t := range h.tickets {
		if now.After(t.until) {
			delete(h.tickets, k)
		}
	}
	h.tickets[id] = ticket{file: name, by: by, until: now.Add(ticketLife)}
	h.mu.Unlock()
	audit.Skip(c) // the download is what counts
	c.JSON(http.StatusOK, gin.H{"url": "/api/backup-download/" + id})
}

// DownloadByLink sends the file of a DownloadLink. The route has no session:
// the address is the permission.
func (h *BackupHandler) DownloadByLink(c *gin.Context) {
	id := c.Param("ticket")
	h.mu.Lock()
	t, ok := h.tickets[id]
	delete(h.tickets, id)
	h.mu.Unlock()
	if !ok || time.Now().After(t.until) {
		c.JSON(http.StatusNotFound, gin.H{"error": "This link has expired: ask for the download again"})
		return
	}
	h.send(c, t.file, t.by)
}

// DownloadBackup sends a backup.
func (h *BackupHandler) DownloadBackup(c *gin.Context) {
	_, by := recipesActor(c)
	h.send(c, c.Param("filename"), by)
}

func (h *BackupHandler) send(c *gin.Context, name, by string) {
	path, err := h.engine.Path(name)
	if err != nil {
		backupError(c, err)
		return
	}
	long(c)
	var sum string
	_ = h.db.QueryRowContext(c.Request.Context(), `SELECT COALESCE(sha256, '') FROM backup_catalog WHERE filename = $1`, name).Scan(&sum)
	if sum != "" {
		c.Header("X-Checksum-SHA256", sum)
	}
	h.engine.Record(c.Request.Context(), "backup_downloaded", name, by, c.ClientIP(), "sha256="+sum)
	audit.Log(c, h.db, audit.Entry{Action: "backup_download", Success: true, Details: map[string]any{"filename": name, "username": by}})
	c.Header("Content-Type", "application/octet-stream")
	c.Header("Content-Disposition", "attachment; filename="+strconv.Quote(name))
	c.File(path)
}

// DeleteBackup deletes a backup file.
func (h *BackupHandler) DeleteBackup(c *gin.Context) {
	long(c) // it may read the other backups
	name := c.Param("filename")
	if err := h.engine.Delete(c.Request.Context(), name); err != nil {
		backupError(c, err)
		return
	}
	_, by := recipesActor(c)
	h.engine.Record(c.Request.Context(), "backup_deleted", name, by, c.ClientIP(), "")
	c.JSON(http.StatusOK, gin.H{"message": "Backup deleted"})
}

// ListRemote lists the copies in the S3 storage.
func (h *BackupHandler) ListRemote(c *gin.Context) {
	audit.Skip(c)
	files, err := h.engine.Remote(c.Request.Context())
	if err != nil {
		// Not this server's fault: the storage's answer is the message.
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, files)
}

// TestS3 tries the S3 storage with the settings in the request.
func (h *BackupHandler) TestS3(c *gin.Context) {
	var req map[string]string
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 25*time.Second)
	defer cancel()
	audit.Skip(c)
	noDelete, err := h.engine.TestS3(ctx, req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			err = errors.New("the storage does not answer: check the address and the firewall")
		}
		c.JSON(http.StatusOK, gin.H{"ok": false, "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "delete_refused": noDelete})
}

// DropPrevious deletes a database a restore replaced.
func (h *BackupHandler) DropPrevious(c *gin.Context) {
	name := c.Param("name")
	long(c)
	if err := h.engine.DropPrevious(c.Request.Context(), name); err != nil {
		backupError(c, err)
		return
	}
	_, by := recipesActor(c)
	h.engine.Record(c.Request.Context(), "previous_database_deleted", name, by, c.ClientIP(), "")
	c.JSON(http.StatusOK, gin.H{"message": "Database deleted"})
}

// EnsureTimescaleDBStructures creates TimescaleDB hypertables if they don't exist.
// (Called once at startup to guarantee schema correctness after a fresh DB.)
func (h *BackupHandler) EnsureTimescaleDBStructures() error {
	if _, err := h.db.ExecContext(context.Background(),
		`CREATE EXTENSION IF NOT EXISTS timescaledb CASCADE`); err != nil {
		return fmt.Errorf("failed to enable timescaledb: %w", err)
	}

	for _, stmt := range []string{
		// The foreign key is not decoration. Without it, deleting a tag leaves
		// its history behind forever: rows no query joins, that retention still
		// ages, and that nobody can see or remove. This definition used to omit
		// it while migrations/20250308_schema.sql declared it, so the same table
		// had two shapes depending on which path created it.
		`CREATE TABLE IF NOT EXISTS tag_history (
			id        BIGSERIAL,
			time      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			tag_id    INT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
			value     DOUBLE PRECISION,
			source    VARCHAR(20) DEFAULT 'mqtt',
			PRIMARY KEY (time, id)
		)`,
		`SELECT create_hypertable('tag_history','time',chunk_time_interval=>INTERVAL '1 day',if_not_exists=>TRUE,create_default_indexes=>FALSE)`,
		`CREATE INDEX IF NOT EXISTS idx_tag_history_tag_time ON tag_history (tag_id, time DESC)`,
		`CREATE TABLE IF NOT EXISTS system_events (
			id         BIGSERIAL,
			time       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			gateway_id INT NOT NULL REFERENCES gateways(id) ON DELETE CASCADE,
			status     VARCHAR(20) NOT NULL,
			message    TEXT
		)`,
		`SELECT create_hypertable('system_events','time',if_not_exists=>TRUE)`,
		`CREATE INDEX IF NOT EXISTS idx_system_events_gw ON system_events (gateway_id, time DESC)`,
		`CREATE TABLE IF NOT EXISTS alarm_definitions (
			id SERIAL PRIMARY KEY,
			tag_id INT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
			alarm_type VARCHAR(20) NOT NULL,
			threshold DOUBLE PRECISION,
			deadband DOUBLE PRECISION DEFAULT 0,
			delay_seconds INT DEFAULT 0,
			severity VARCHAR(20) DEFAULT 'warning',
			message TEXT,
			enabled BOOLEAN DEFAULT true,
			created_at TIMESTAMPTZ DEFAULT NOW(),
			updated_at TIMESTAMPTZ DEFAULT NOW()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_alarm_def_tag ON alarm_definitions(tag_id)`,
		`CREATE TABLE IF NOT EXISTS alarm_events (
			id SERIAL,
			tag_id INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
			definition_id INTEGER REFERENCES alarm_definitions(id) ON DELETE SET NULL,
			status VARCHAR(50) NOT NULL,
			alarm_type VARCHAR(50) NOT NULL,
			severity VARCHAR(50) NOT NULL,
			message TEXT,
			value_at_trigger DOUBLE PRECISION,
			trigger_time TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			clear_time TIMESTAMPTZ,
			bg_ack_user VARCHAR(100),
			ack_time TIMESTAMPTZ,
			PRIMARY KEY (id, trigger_time)
		)`,
		`SELECT create_hypertable('alarm_events','trigger_time',if_not_exists=>TRUE)`,
		`CREATE INDEX IF NOT EXISTS idx_alarm_events_status ON alarm_events(status)`,
		`CREATE INDEX IF NOT EXISTS idx_alarm_events_tag    ON alarm_events(tag_id)`,
		`CREATE INDEX IF NOT EXISTS idx_alarm_events_time   ON alarm_events(trigger_time DESC)`,
	} {
		if _, err := h.db.ExecContext(context.Background(), stmt); err != nil {
			log.Printf("[BACKUP] EnsureTimescaleDB warning (%s…): %v", stmt[:min(40, len(stmt))], err)
		}
	}
	return nil
}
