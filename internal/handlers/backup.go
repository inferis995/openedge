package handlers

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ralph/industrial-edge-middleware/internal/notifications"
)

type BackupHandler struct {
	db         *sql.DB
	mqttClient MQTTClient

	// notifier is optional: when set, a failed backup reaches the operator on
	// the channels they configured instead of only a log line nobody reads.
	notifier *notifications.Dispatcher
}

// SetNotifier wires the out-of-band channels. Separate from the constructor
// because the dispatcher needs the database too, and the wiring order in
// core-api builds it first.
func (h *BackupHandler) SetNotifier(d *notifications.Dispatcher) { h.notifier = d }

func NewBackupHandler(db *sql.DB, mqttClient MQTTClient) *BackupHandler {
	return &BackupHandler{
		db:         db,
		mqttClient: mqttClient,
	}
}

// BackupSettings represents the automatic backup configuration
type BackupSettings struct {
	Enabled    bool   `json:"enabled"`
	Interval   string `json:"interval"`    // "6h", "12h", "24h", "7d"
	BackupType string `json:"backup_type"` // "config" or "full"
	Retention  int    `json:"retention"`   // days to keep
	NextRun    string `json:"next_run"`
	LastRun    string `json:"last_run"`
	LastStatus string `json:"last_status"`
}

// BackupCatalogEntry represents a row in backup_catalog.
type BackupCatalogEntry struct {
	ID            int     `json:"id"`
	Filename      string  `json:"filename"`
	SizeBytes     int64   `json:"size_bytes"`
	SHA256        string  `json:"sha256"`
	Encrypted     bool    `json:"encrypted"`
	SchemaVersion string  `json:"schema_version"`
	Storage       string  `json:"storage"`
	S3Key         *string `json:"s3_key,omitempty"`
	CreatedAt     string  `json:"created_at"`
	DeletedAt     *string `json:"deleted_at,omitempty"`
}

// BackupAuditEntry represents a row in backup_audit.
type BackupAuditEntry struct {
	ID        int    `json:"id"`
	Action    string `json:"action"`
	Filename  string `json:"filename"`
	UserEmail string `json:"user_email"`
	IPAddr    string `json:"ip_addr"`
	Details   string `json:"details"`
	CreatedAt string `json:"created_at"`
}

// logAudit inserts a row into backup_audit. Best-effort — never fails the caller.
func (h *BackupHandler) logAudit(ctx context.Context, action, filename, userEmail, ip, details string) {
	_, err := h.db.ExecContext(ctx, `
		INSERT INTO backup_audit (action, filename, user_email, ip_addr, details)
		VALUES ($1, $2, $3, $4, $5)`,
		action, filename, userEmail, ip, details)
	if err != nil {
		log.Printf("[BACKUP] audit log failed (%s %s): %v", action, filename, err)
	}
}

// emailFromCtx extracts the user email from the Gin context (set by JWT middleware).
func emailFromCtx(c *gin.Context) string {
	if v, ok := c.Get("user_email"); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return "system"
}

// checksumFile computes the SHA-256 hex digest of a file.
func checksumFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// checksumBytes computes the SHA-256 hex digest of a byte slice.
func checksumBytes(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// ExportBackup creates a full backup (config + historian) and streams it as a ZIP download.
func (h *BackupHandler) ExportBackup(c *gin.Context) {
	tempDir, err := os.MkdirTemp("", "backup-*")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create temp directory"})
		return
	}
	defer os.RemoveAll(tempDir)

	pgHost := os.Getenv("DB_HOST")
	pgUser := os.Getenv("DB_USER")
	pgPass := os.Getenv("DB_PASSWORD")
	pgDB := os.Getenv("DB_NAME")

	pgDumpFile := filepath.Join(tempDir, "full_backup.sql")
	// The three --exclude-table flags that used to be here threw the history
	// away.
	//
	// In TimescaleDB a hypertable's rows do not live in the table you named
	// them after: they live in chunk tables under _timescaledb_internal, and
	// the parent is an empty routing shell. Excluding that schema therefore
	// excluded every sample ever recorded, while leaving a dump that looks
	// complete — the CREATE TABLE for tag_history is right there, and so is
	// every configuration row. TestTheInAppBackupContainsTheHistory proved it
	// on a real stack: schema present, seeded row absent.
	//
	// scripts/backup.sh never excluded anything, which is why the script path
	// was correct all along. This now does the same, and ImportRestore wraps
	// the replay in timescaledb_pre_restore/post_restore the way
	// scripts/restore.sh does — dumping the catalog is only safe if the restore
	// suspends the extension while replaying it.
	pgCmd := exec.CommandContext(c.Request.Context(), "pg_dump",
		"-h", pgHost, "-U", pgUser, "-d", pgDB,
		"-F", "p",
		"--create",
		"--clean", "--if-exists",
		"--no-owner", "--no-acl",
		"-f", pgDumpFile)
	pgCmd.Env = append(os.Environ(), fmt.Sprintf("PGPASSWORD=%s", pgPass))

	log.Printf("[BACKUP] Manual export: pg_dump host=%s db=%s", pgHost, pgDB)
	if output, dumpErr := pgCmd.CombinedOutput(); dumpErr != nil {
		log.Printf("pg_dump error: %s", maskCredentials(string(output), pgPass))
		h.logAudit(c.Request.Context(), "export_failed", "", emailFromCtx(c), c.ClientIP(), "pg_dump failed")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Database backup failed"})
		return
	}

	// Build ZIP in memory.
	buf := new(bytes.Buffer)
	zipWriter := zip.NewWriter(buf)

	f, err := os.Open(pgDumpFile)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read backup file"})
		return
	}
	defer f.Close()

	w, err := zipWriter.Create(filepath.Base(pgDumpFile))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create zip entry"})
		return
	}
	if _, err = io.Copy(w, f); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to write zip entry"})
		return
	}
	if err := zipWriter.Close(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to finalize zip"})
		return
	}

	payload := buf.Bytes()
	chk := checksumBytes(payload)
	timestamp := time.Now().UTC().Format("20060102-150405")
	filename := fmt.Sprintf("backup-%s.zip", timestamp)

	h.logAudit(c.Request.Context(), "export_downloaded", filename, emailFromCtx(c), c.ClientIP(),
		fmt.Sprintf("size=%d sha256=%s", len(payload), chk))

	c.Header("Content-Description", "File Transfer")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%s", filename))
	c.Header("X-Checksum-SHA256", chk)
	c.Data(http.StatusOK, "application/zip", payload)
}

// ImportRestore handles uploading a backup zip and restoring it with full validation
func (h *BackupHandler) ImportRestore(c *gin.Context) {
	file, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No file uploaded"})
		return
	}

	if file.Size > 500*1024*1024 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Backup file too large (max 500MB)"})
		return
	}

	tempDir, err := os.MkdirTemp("", "restore-*")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create temp dir"})
		return
	}
	defer os.RemoveAll(tempDir)

	zipPath := filepath.Join(tempDir, "restore.zip")
	if err := c.SaveUploadedFile(file, zipPath); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save upload"})
		return
	}

	h.logAudit(c.Request.Context(), "restore_started", file.Filename, emailFromCtx(c), c.ClientIP(),
		fmt.Sprintf("size=%d", file.Size))

	zipReader, err := zip.OpenReader(zipPath)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid zip file"})
		return
	}
	defer zipReader.Close()

	backupFound := false
	sqlFiles := []string{}
	for _, zf := range zipReader.File {
		fpath := filepath.Join(tempDir, zf.Name)
		if zf.Name == "full_backup.sql" || zf.Name == "config_dump.sql" || strings.HasSuffix(zf.Name, ".sql") {
			backupFound = true
			sqlFiles = append(sqlFiles, zf.Name)
		}
		if zf.FileInfo().IsDir() {
			os.MkdirAll(fpath, os.ModePerm)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(fpath), os.ModePerm); err != nil {
			continue
		}
		outFile, err := os.OpenFile(fpath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, zf.Mode())
		if err != nil {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			outFile.Close()
			continue
		}
		_, _ = io.Copy(outFile, rc)
		outFile.Close()
		rc.Close()
	}

	if !backupFound {
		h.logAudit(c.Request.Context(), "restore_failed", file.Filename, emailFromCtx(c), c.ClientIP(), "no SQL file in zip")
		c.JSON(http.StatusBadRequest, gin.H{"error": "No SQL backup file found in zip"})
		return
	}

	messages := []string{}
	var pgDumpFile string
	fullBackupFile := filepath.Join(tempDir, "full_backup.sql")
	if _, statErr := os.Stat(fullBackupFile); statErr == nil {
		pgDumpFile = fullBackupFile
	} else {
		pgDumpFile = filepath.Join(tempDir, sqlFiles[0])
	}

	if err := h.validateBackupFile(pgDumpFile); err != nil {
		h.logAudit(c.Request.Context(), "restore_failed", file.Filename, emailFromCtx(c), c.ClientIP(), err.Error())
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid backup file", "details": err.Error()})
		return
	}
	messages = append(messages, "Backup file validated")

	pgHost := os.Getenv("DB_HOST")
	pgUser := os.Getenv("DB_USER")
	pgPass := os.Getenv("DB_PASSWORD")
	pgDB := os.Getenv("DB_NAME")

	// Step 0: safety backup before dropping anything.
	log.Println("[BACKUP] Step 0: creating pre-restore safety backup")
	safetyPath := filepath.Join(tempDir, "safety_backup.sql")
	// No exclusions here either: a safety backup that cannot restore the
	// history is not a safety backup, and this one is taken at the single
	// moment it will ever be needed — right before DROP SCHEMA public CASCADE.
	safetyCmd := exec.CommandContext(context.Background(), "pg_dump",
		"-h", pgHost, "-U", pgUser, "-d", pgDB,
		"-F", "p", "--no-owner", "--no-acl", "-f", safetyPath)
	safetyCmd.Env = append(os.Environ(), fmt.Sprintf("PGPASSWORD=%s", pgPass))
	if safetyErr := safetyCmd.Run(); safetyErr != nil {
		log.Printf("[BACKUP] safety backup failed: %v — aborting", safetyErr)
		h.logAudit(context.Background(), "restore_failed", file.Filename, emailFromCtx(c), c.ClientIP(), "safety backup failed")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not create safety backup before restore — aborting"})
		return
	}
	messages = append(messages, "Pre-restore safety backup created")

	// Step 1: drop + recreate schema.
	if _, err := h.db.ExecContext(context.Background(),
		"DROP SCHEMA IF EXISTS public CASCADE; CREATE SCHEMA public;"); err != nil {
		log.Printf("[BACKUP] schema reset error: %v", err)
		h.logAudit(context.Background(), "restore_failed", file.Filename, emailFromCtx(c), c.ClientIP(), "schema reset failed")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to reset schema"})
		return
	}
	messages = append(messages, "Schema reset complete")

	// Step 2: restore, with TimescaleDB suspended for the duration.
	//
	// The dump now carries TimescaleDB's own catalog rows — the hypertable,
	// chunk and policy definitions — because that is where the samples are.
	// Replaying them into a live extension makes it try to process each one as
	// a new object while being told the object already exists.
	// timescaledb_pre_restore() suspends that machinery; post_restore() turns
	// it back on and revalidates the catalog.
	//
	// Without the pair the restore either fails partway or, worse, completes
	// with tag_history as an ORDINARY table: the historian is present,
	// queryable, and quietly no longer a hypertable, so compression and
	// retention never run again. This is the sequence scripts/restore.sh
	// performs and that TestBackupCanActuallyBeRestored checks.
	psqlExec := func(sqlText string) error {
		cmd := exec.CommandContext(context.Background(), "psql",
			"-h", pgHost, "-U", pgUser, "-d", pgDB,
			"-v", "ON_ERROR_STOP=1", "-c", sqlText)
		cmd.Env = append(os.Environ(), fmt.Sprintf("PGPASSWORD=%s", pgPass))
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("%s: %w (%s)", sqlText, err, maskCredentials(string(out), pgPass))
		}
		return nil
	}

	if err := psqlExec("CREATE EXTENSION IF NOT EXISTS timescaledb"); err != nil {
		log.Printf("[BACKUP] could not ensure the timescaledb extension: %v", err)
	}
	if err := psqlExec("SELECT timescaledb_pre_restore()"); err != nil {
		// Not fatal: a database without the extension restores fine without it,
		// and failing here would abort a restore that would have worked.
		log.Printf("[BACKUP] timescaledb_pre_restore failed: %v", err)
	}

	pgCmd := exec.CommandContext(context.Background(), "psql",
		"-h", pgHost, "-U", pgUser, "-d", pgDB,
		"-v", "ON_ERROR_STOP=0", "-f", pgDumpFile)
	pgCmd.Env = append(os.Environ(), fmt.Sprintf("PGPASSWORD=%s", pgPass))
	outputBytes, restoreErr := pgCmd.CombinedOutput()

	// post_restore runs whatever the replay did: leaving the extension
	// suspended is worse than a failed restore, because nothing ages or
	// compresses from then on and nothing says so.
	if err := psqlExec("SELECT timescaledb_post_restore()"); err != nil {
		log.Printf("[BACKUP] timescaledb_post_restore failed: %v", err)
	}
	output := string(outputBytes)
	log.Printf("[BACKUP] psql restore completed (err: %v)", restoreErr)

	hasCriticalError := false
	errorLines := []string{}
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if (strings.HasPrefix(trimmed, "ERROR:") || strings.HasPrefix(trimmed, "FATAL:")) &&
			!h.isNonCriticalError(trimmed) {
			hasCriticalError = true
			errorLines = append(errorLines, trimmed)
			log.Printf("[BACKUP] CRITICAL: %s", trimmed)
		}
	}

	if hasCriticalError {
		// Attempt recovery from safety backup.
		log.Println("[BACKUP] restore failed — attempting recovery from safety backup")
		recoveryCmd := exec.CommandContext(context.Background(), "psql",
			"-h", pgHost, "-U", pgUser, "-d", pgDB,
			"-v", "ON_ERROR_STOP=1", "-f", safetyPath)
		recoveryCmd.Env = append(os.Environ(), fmt.Sprintf("PGPASSWORD=%s", pgPass))
		if _, recoveryErr := recoveryCmd.CombinedOutput(); recoveryErr != nil {
			log.Printf("[BACKUP] recovery also failed: %v", recoveryErr)
		}
		h.logAudit(context.Background(), "restore_failed", file.Filename, emailFromCtx(c), c.ClientIP(),
			strings.Join(errorLines, "; "))
		c.JSON(http.StatusInternalServerError, gin.H{
			"error":   "Database restore failed — recovery attempted from safety backup",
			"details": append(messages, errorLines...),
		})
		return
	}
	messages = append(messages, "Database restored from backup")

	// Step 3: TimescaleDB.
	if err := h.EnsureTimescaleDBStructures(); err != nil {
		log.Printf("[BACKUP] TimescaleDB setup: %v", err)
		messages = append(messages, fmt.Sprintf("TimescaleDB warning: %v", err))
	} else {
		messages = append(messages, "TimescaleDB structures verified")
	}

	// Step 4: constraints.
	h.ensureCriticalConstraints()
	messages = append(messages, "Referential integrity verified")

	// Step 5: validate.
	messages = append(messages, h.validateRestoreIntegrity()...)
	if len(messages) == 0 {
		messages = append(messages, "Restore validation passed")
	}

	// Step 6: notify drivers.
	if h.mqttClient != nil {
		if pubErr := h.mqttClient.PublishWithQoS("sys/command/restore-complete", "restore", 1, false); pubErr != nil {
			log.Printf("[BACKUP] MQTT notify failed: %v", pubErr)
		} else {
			messages = append(messages, "Drivers notified to reload configuration")
		}
	}

	h.logAudit(context.Background(), "restore_completed", file.Filename, emailFromCtx(c), c.ClientIP(),
		fmt.Sprintf("steps=%d", len(messages)))
	log.Printf("[BACKUP] restore completed successfully")
	c.JSON(http.StatusOK, gin.H{"message": "Restore completed successfully", "details": messages})
}

// GetCatalog returns backup files from backup_catalog with filesystem fallback.
func (h *BackupHandler) GetCatalog(c *gin.Context) {
	rows, err := h.db.QueryContext(c.Request.Context(), `
		SELECT id, filename, size_bytes, COALESCE(sha256,''), encrypted,
		       COALESCE(schema_version,''), storage, s3_key, created_at, deleted_at
		FROM backup_catalog
		WHERE deleted_at IS NULL
		ORDER BY created_at DESC
		LIMIT 200`)
	if err != nil {
		// Table might not exist yet — fall back to filesystem list.
		h.ListBackups(c)
		return
	}
	defer func() { _ = rows.Close() }()

	entries := make([]BackupCatalogEntry, 0)
	for rows.Next() {
		var e BackupCatalogEntry
		var deletedAt sql.NullString
		var s3Key sql.NullString
		if scanErr := rows.Scan(&e.ID, &e.Filename, &e.SizeBytes, &e.SHA256, &e.Encrypted,
			&e.SchemaVersion, &e.Storage, &s3Key, &e.CreatedAt, &deletedAt); scanErr != nil {
			continue
		}
		if s3Key.Valid {
			e.S3Key = &s3Key.String
		}
		entries = append(entries, e)
	}
	c.JSON(http.StatusOK, entries)
}

// GetAudit returns the last 100 backup audit entries.
func (h *BackupHandler) GetAudit(c *gin.Context) {
	rows, err := h.db.QueryContext(c.Request.Context(), `
		SELECT id, action, COALESCE(filename,''), COALESCE(user_email,''),
		       COALESCE(ip_addr,''), COALESCE(details,''), created_at
		FROM backup_audit
		ORDER BY created_at DESC
		LIMIT 100`)
	if err != nil {
		c.JSON(http.StatusOK, []BackupAuditEntry{})
		return
	}
	defer func() { _ = rows.Close() }()

	entries := make([]BackupAuditEntry, 0)
	for rows.Next() {
		var e BackupAuditEntry
		if scanErr := rows.Scan(&e.ID, &e.Action, &e.Filename, &e.UserEmail,
			&e.IPAddr, &e.Details, &e.CreatedAt); scanErr != nil {
			continue
		}
		entries = append(entries, e)
	}
	c.JSON(http.StatusOK, entries)
}

// validateBackupFile checks if the SQL file contains valid backup content.
func (h *BackupHandler) validateBackupFile(path string) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("cannot read backup file: %w", err)
	}
	if len(content) < 100 {
		return fmt.Errorf("backup file too small or empty")
	}
	s := string(content)
	if !strings.Contains(s, "PostgreSQL database dump") &&
		!strings.Contains(s, "CREATE TABLE") &&
		!strings.Contains(s, "CREATE DATABASE") {
		return fmt.Errorf("file does not appear to be a valid PostgreSQL backup")
	}
	if !strings.Contains(s, "CREATE TABLE") ||
		(!strings.Contains(s, "organizations") && !strings.Contains(s, "sites") && !strings.Contains(s, "gateways")) {
		return fmt.Errorf("backup missing critical table structures")
	}
	return nil
}

// isNonCriticalError checks if a psql error line is safe to ignore.
func (h *BackupHandler) isNonCriticalError(errMsg string) bool {
	lowerErr := strings.ToLower(errMsg)
	for _, pattern := range []string{
		"already exists", "does not exist", "extension",
		"role", "must be owner of table", "cannot drop", "timescaledb",
	} {
		if strings.Contains(lowerErr, pattern) {
			return true
		}
	}
	return false
}

// ensureCriticalConstraints recreates critical foreign key constraints after restore.
func (h *BackupHandler) ensureCriticalConstraints() {
	type constraint struct{ name, drop, add string }
	for _, c := range []constraint{
		{
			"tags_gateway_id_fkey",
			`ALTER TABLE tags DROP CONSTRAINT IF EXISTS tags_gateway_id_fkey`,
			`ALTER TABLE tags ADD CONSTRAINT tags_gateway_id_fkey FOREIGN KEY (gateway_id) REFERENCES gateways(id) ON DELETE CASCADE`,
		},
		{
			"alarm_definitions_tag_id_fkey",
			`ALTER TABLE alarm_definitions DROP CONSTRAINT IF EXISTS alarm_definitions_tag_id_fkey`,
			`ALTER TABLE alarm_definitions ADD CONSTRAINT alarm_definitions_tag_id_fkey FOREIGN KEY (tag_id) REFERENCES tags(id) ON DELETE CASCADE`,
		},
		{
			"alarm_events_tag_id_fkey",
			`ALTER TABLE alarm_events DROP CONSTRAINT IF EXISTS alarm_events_tag_id_fkey`,
			`ALTER TABLE alarm_events ADD CONSTRAINT alarm_events_tag_id_fkey FOREIGN KEY (tag_id) REFERENCES tags(id) ON DELETE CASCADE`,
		},
		// The two that were missing, and the ones that matter most: the
		// historian and the gateway event log are the tables that grow. Without
		// the cascade, every tag an operator ever deletes leaves its samples
		// behind — invisible, unqueryable through the UI, and still counted by
		// retention and compression.
		{
			"tag_history_tag_id_fkey",
			`ALTER TABLE tag_history DROP CONSTRAINT IF EXISTS tag_history_tag_id_fkey`,
			`ALTER TABLE tag_history ADD CONSTRAINT tag_history_tag_id_fkey FOREIGN KEY (tag_id) REFERENCES tags(id) ON DELETE CASCADE`,
		},
		{
			"system_events_gateway_id_fkey",
			`ALTER TABLE system_events DROP CONSTRAINT IF EXISTS system_events_gateway_id_fkey`,
			`ALTER TABLE system_events ADD CONSTRAINT system_events_gateway_id_fkey FOREIGN KEY (gateway_id) REFERENCES gateways(id) ON DELETE CASCADE`,
		},
	} {
		if _, err := h.db.ExecContext(context.Background(), c.drop); err != nil {
			log.Printf("[BACKUP] Warning: could not drop constraint %s: %v", c.name, err)
		}
		if _, err := h.db.ExecContext(context.Background(), c.add); err != nil {
			log.Printf("[BACKUP] Warning: could not add constraint %s: %v", c.name, err)
		}
	}
}

// validateRestoreIntegrity reports what actually came back after a restore.
//
// It used to check only that eight tables EXISTED, and then print "All 8
// critical tables verified". A restore that recreated the schema and brought
// back not one row passed that check and told the operator everything was fine.
// Table existence is the one thing a restore cannot really fail at: the schema
// is at the top of the dump, and it lands long before any COPY does.
//
// So this now counts rows and puts the numbers in front of the operator. It
// deliberately does not turn an empty table into a failure — a restore into a
// new installation legitimately has no history, and a check that cried wolf
// there would be switched off within a week. What it will not do any more is
// say "verified" over an empty historian.
func (h *BackupHandler) validateRestoreIntegrity() []string {
	messages := []string{}
	counts := map[string]int64{}

	for _, table := range []string{
		"organizations", "sites", "areas", "gateways", "tags",
		"alarm_definitions", "alarm_events", "tag_history",
	} {
		var exists bool
		if err := h.db.QueryRowContext(context.Background(), `
			SELECT EXISTS (SELECT FROM information_schema.tables WHERE table_name = $1)`, table).
			Scan(&exists); err != nil || !exists {
			messages = append(messages, fmt.Sprintf("WARNING: Table '%s' missing after restore", table))
			continue
		}

		var n int64
		// The table name comes from the literal list above, never from input.
		if err := h.db.QueryRowContext(context.Background(),
			fmt.Sprintf(`SELECT COUNT(*) FROM %s`, table)).Scan(&n); err != nil {
			messages = append(messages, fmt.Sprintf("WARNING: Table '%s' exists but could not be counted: %v", table, err))
			continue
		}
		counts[table] = n
	}

	for _, table := range []string{
		"organizations", "sites", "areas", "gateways", "tags",
		"alarm_definitions", "alarm_events", "tag_history",
	} {
		if n, ok := counts[table]; ok {
			messages = append(messages, fmt.Sprintf("%s: %d rows", table, n))
		}
	}

	// The historian is the one an operator restores a backup FOR, and the one
	// whose loss is invisible until somebody opens a trend from last month.
	if n, ok := counts["tag_history"]; ok && n == 0 {
		messages = append(messages, "WARNING: tag_history came back with 0 rows — "+
			"expected on a restore into a new installation, but if this backup was "+
			"taken from a running plant the history did NOT come back")
	}

	return messages
}

// BackupFileInfo represents a backup file on disk (legacy list endpoint).
type BackupFileInfo struct {
	Filename  string `json:"filename"`
	Size      int64  `json:"size"`
	CreatedAt string `json:"created_at"`
	Type      string `json:"type"`
}

// GetBackupSettings returns the current automatic backup configuration.
func (h *BackupHandler) GetBackupSettings(c *gin.Context) {
	settings := BackupSettings{
		Enabled:    false,
		Interval:   "24h",
		BackupType: "full",
		Retention:  7,
	}
	var enabled bool
	var interval, backupType string
	var retention int
	var lastRun, lastStatus sql.NullString
	if err := h.db.QueryRowContext(c.Request.Context(), `
		SELECT enabled, interval_hours, backup_type, retention_days, last_run, last_status
		FROM backup_settings WHERE id = 1`).
		Scan(&enabled, &interval, &backupType, &retention, &lastRun, &lastStatus); err == nil {
		settings.Enabled = enabled
		settings.Interval = interval
		settings.BackupType = backupType
		settings.Retention = retention
		if lastRun.Valid {
			settings.LastRun = lastRun.String
		}
		if lastStatus.Valid {
			settings.LastStatus = lastStatus.String
		}
	}
	if settings.Enabled {
		if lastRun.Valid {
			if last, err := time.Parse(time.RFC3339, lastRun.String); err == nil {
				settings.NextRun = last.Add(parseBackupInterval(settings.Interval)).Format(time.RFC3339)
			}
		} else {
			settings.NextRun = time.Now().Add(parseBackupInterval(settings.Interval)).Format(time.RFC3339)
		}
	}
	c.JSON(http.StatusOK, settings)
}

// UpdateBackupSettings updates the automatic backup configuration.
func (h *BackupHandler) UpdateBackupSettings(c *gin.Context) {
	var req BackupSettings
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if _, err := h.db.ExecContext(c.Request.Context(), `
		INSERT INTO backup_settings (id, enabled, interval_hours, backup_type, retention_days)
		VALUES (1, $1, $2, $3, $4)
		ON CONFLICT (id) DO UPDATE SET
			enabled = $1, interval_hours = $2, backup_type = $3, retention_days = $4`,
		req.Enabled, req.Interval, req.BackupType, req.Retention); err != nil {
		log.Printf("[BACKUP] update settings error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Backup settings updated"})
}

// ListBackups returns backup files from the filesystem (legacy — use GetCatalog for richer data).
func (h *BackupHandler) ListBackups(c *gin.Context) {
	backupPath := os.Getenv("BACKUP_PATH")
	if backupPath == "" {
		backupPath = "/backups"
	}
	files, err := os.ReadDir(backupPath)
	if err != nil {
		c.JSON(http.StatusOK, []BackupFileInfo{})
		return
	}
	var backups []BackupFileInfo
	for _, f := range files {
		if f.IsDir() || (!strings.HasSuffix(f.Name(), ".zip") &&
			!strings.HasSuffix(f.Name(), ".dump") &&
			!strings.HasSuffix(f.Name(), ".dump.age")) {
			continue
		}
		info, err := f.Info()
		if err != nil {
			continue
		}
		backups = append(backups, BackupFileInfo{
			Filename:  f.Name(),
			Size:      info.Size(),
			CreatedAt: info.ModTime().Format(time.RFC3339),
			Type:      "full",
		})
	}
	for i, j := 0, len(backups)-1; i < j; i, j = i+1, j-1 {
		backups[i], backups[j] = backups[j], backups[i]
	}
	c.JSON(http.StatusOK, backups)
}

// DownloadBackup downloads a specific backup file with SHA-256 integrity header.
func (h *BackupHandler) DownloadBackup(c *gin.Context) {
	filename := c.Param("filename")
	cleanFilename := filepath.Base(filename)
	if cleanFilename != filename {
		log.Printf("[SECURITY] Path traversal attempt in DownloadBackup: %s", filename)
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid filename"})
		return
	}
	backupPath := os.Getenv("BACKUP_PATH")
	if backupPath == "" {
		backupPath = "/backups"
	}
	basePath, err := filepath.Abs(backupPath)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Backup path error"})
		return
	}
	filePath := filepath.Join(basePath, cleanFilename)
	resolvedPath, err := filepath.Abs(filePath)
	if err != nil || !strings.HasPrefix(resolvedPath, basePath+string(filepath.Separator)) {
		log.Printf("[SECURITY] Path traversal blocked in DownloadBackup: %s", filename)
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	// Attach SHA-256 if we have it in catalog or sidecar file.
	var chk string
	if err := h.db.QueryRowContext(c.Request.Context(),
		`SELECT COALESCE(sha256,'') FROM backup_catalog WHERE filename = $1`, cleanFilename).
		Scan(&chk); err != nil || chk == "" {
		// Try sidecar file written by backup-now.sh.
		if sidecar, readErr := os.ReadFile(resolvedPath + ".sha256"); readErr == nil {
			parts := strings.Fields(string(sidecar))
			if len(parts) > 0 {
				chk = parts[0]
			}
		}
		// Fall back to computing on-the-fly.
		if chk == "" {
			if computed, compErr := checksumFile(resolvedPath); compErr == nil {
				chk = computed
			}
		}
	}
	if chk != "" {
		c.Header("X-Checksum-SHA256", chk)
	}

	h.logAudit(c.Request.Context(), "backup_downloaded", cleanFilename, emailFromCtx(c), c.ClientIP(),
		fmt.Sprintf("sha256=%s", chk))

	c.Header("Content-Description", "File Transfer")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%s", cleanFilename))
	c.File(resolvedPath)
}

// DeleteBackup deletes a backup file and marks it deleted in the catalog.
func (h *BackupHandler) DeleteBackup(c *gin.Context) {
	filename := c.Param("filename")
	cleanFilename := filepath.Base(filename)
	if cleanFilename != filename {
		log.Printf("[SECURITY] Path traversal attempt in DeleteBackup: %s", filename)
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid filename"})
		return
	}
	backupPath := os.Getenv("BACKUP_PATH")
	if backupPath == "" {
		backupPath = "/backups"
	}
	basePath, err := filepath.Abs(backupPath)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Backup path error"})
		return
	}
	filePath := filepath.Join(basePath, cleanFilename)
	resolvedPath, err := filepath.Abs(filePath)
	if err != nil || !strings.HasPrefix(resolvedPath, basePath+string(filepath.Separator)) {
		log.Printf("[SECURITY] Path traversal blocked in DeleteBackup: %s", filename)
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	if err := os.Remove(resolvedPath); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	// Best-effort: remove sidecar sha256 file too.
	_ = os.Remove(resolvedPath + ".sha256")
	// Mark deleted in catalog.
	_, _ = h.db.ExecContext(c.Request.Context(),
		`UPDATE backup_catalog SET deleted_at = NOW() WHERE filename = $1`, cleanFilename)

	h.logAudit(c.Request.Context(), "backup_deleted", cleanFilename, emailFromCtx(c), c.ClientIP(), "")
	c.JSON(http.StatusOK, gin.H{"message": "Backup deleted"})
}

// Thresholds for the automatic backup. All three exist because a backup that
// fails loudly is worth far more than one that fails quietly.
const (
	// backupMinFreeBytes is the floor below which a backup is refused before it
	// starts. A pg_dump that runs out of disk halfway does not report anything
	// an operator notices: it leaves a file that exists, has a plausible name,
	// and stops in the middle of a COPY.
	backupMinFreeBytes = 256 << 20

	// backupMinZipBytes: an archive carrying even an empty OpenEdge schema is
	// far larger than this. Anything smaller is a truncated write.
	backupMinZipBytes = 1024

	// backupMinDumpBytes is the same floor applied to the SQL inside the
	// archive, after decompression.
	backupMinDumpBytes = 4096

	// backupHeadroomFactor is how many further backups must still fit after a
	// successful one before the operator is warned. Three is roughly "you have
	// until the weekend".
	backupHeadroomFactor = 3
)

// RunScheduledBackup takes the automatic backup when the schedule says it is due.
func (h *BackupHandler) RunScheduledBackup() error {
	var enabled bool
	var interval, backupType string
	var retention int
	var lastRun sql.NullTime
	if err := h.db.QueryRowContext(context.Background(), `
		SELECT enabled, interval_hours, backup_type, retention_days, last_run
		FROM backup_settings WHERE id = 1`).
		Scan(&enabled, &interval, &backupType, &retention, &lastRun); err != nil || !enabled {
		return nil
	}

	if lastRun.Valid && lastRun.Time.After(time.Now().Add(-parseBackupInterval(interval))) {
		return nil
	}

	return h.performBackup(retention)
}

// performBackup takes the backup, reads it back, and only then publishes it —
// or reports the failure everywhere an operator might look.
//
// It is separate from the schedule check so the "run now" button can reach it
// without pretending a backup is due.
func (h *BackupHandler) performBackup(retentionDays int) error {
	backupPath := os.Getenv("BACKUP_PATH")
	if backupPath == "" {
		backupPath = "/backups"
	}
	if err := os.MkdirAll(backupPath, 0o755); err != nil {
		return h.backupFailed("creating the backup directory", err)
	}
	if err := h.checkRoomToWrite(backupPath); err != nil {
		return h.backupFailed("checking free space", err)
	}

	tempDir, err := os.MkdirTemp("", "backup-*")
	if err != nil {
		return h.backupFailed("creating a temporary directory", err)
	}
	defer os.RemoveAll(tempDir)

	pgHost := os.Getenv("DB_HOST")
	pgUser := os.Getenv("DB_USER")
	pgPass := os.Getenv("DB_PASSWORD")
	pgDB := os.Getenv("DB_NAME")

	pgDumpFile := filepath.Join(tempDir, "full_backup.sql")

	// No --exclude-table here, deliberately.
	//
	// This path used to exclude _timescaledb_internal.*, exactly as the download
	// endpoint did until that was fixed: in TimescaleDB the rows of a hypertable
	// physically live in the chunk tables under that schema, and the table they
	// are named after is an empty routing shell. Excluding it produced a dump
	// that looks complete — the CREATE TABLE for tag_history is there, and so is
	// every configuration row — and restores an empty historian.
	//
	// The fix landed on the endpoint an operator presses by hand and not on the
	// one that runs unattended every night, which is the one people actually
	// rely on. The TimescaleDB catalog is dumped with it; scripts/restore.sh and
	// ImportRestore both replay between timescaledb_pre_restore() and
	// post_restore(), which is what makes that safe.
	pgCmd := exec.CommandContext(context.Background(), "pg_dump",
		"-h", pgHost, "-U", pgUser, "-d", pgDB,
		"-F", "p", "--create", "--clean", "--if-exists",
		"--no-owner", "--no-acl",
		"-f", pgDumpFile)
	pgCmd.Env = append(os.Environ(), fmt.Sprintf("PGPASSWORD=%s", pgPass))

	if output, dumpErr := pgCmd.CombinedOutput(); dumpErr != nil {
		return h.backupFailed("pg_dump",
			fmt.Errorf("%w: %s", dumpErr, maskCredentials(string(output), pgPass)))
	}

	timestamp := time.Now().UTC().Format("20060102-150405")
	finalPath := filepath.Join(backupPath, fmt.Sprintf("full-backup-%s.zip", timestamp))

	// Written under a hidden temporary name in the SAME directory and renamed
	// only once it has been read back. The rename is atomic within a
	// filesystem, so neither the backup catalog nor the file listing can show a
	// half-written archive: it does not carry its final name until it is known
	// to be good. scripts/backup.sh has always worked this way; this path
	// published the file first and never looked at it again.
	tmpPath := filepath.Join(backupPath, "."+filepath.Base(finalPath)+".partial")
	defer func() { _ = os.Remove(tmpPath) }() // a no-op once the rename has succeeded

	if err := writeDumpZip(tmpPath, pgDumpFile); err != nil {
		return h.backupFailed("writing the archive", err)
	}
	if err := verifyBackupZip(tmpPath); err != nil {
		return h.backupFailed("verifying the archive", err)
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		return h.backupFailed("publishing the archive", err)
	}

	chk, checksumErr := checksumFile(finalPath)
	if checksumErr != nil {
		log.Printf("[BACKUP] SHA-256 computation failed: %v", checksumErr)
		chk = ""
	}

	var sizeBytes int64
	if info, statErr := os.Stat(finalPath); statErr == nil {
		sizeBytes = info.Size()
	}

	_, _ = h.db.ExecContext(context.Background(), `
		INSERT INTO backup_catalog (filename, size_bytes, sha256, encrypted, storage)
		VALUES ($1, $2, $3, false, 'local')
		ON CONFLICT (filename) DO UPDATE SET size_bytes = $2, sha256 = $3`,
		filepath.Base(finalPath), sizeBytes, chk)

	h.logAudit(context.Background(), "backup_created", filepath.Base(finalPath), "system", "",
		fmt.Sprintf("size=%d sha256=%s", sizeBytes, chk))

	log.Printf("[BACKUP] Scheduled backup: %s (%d bytes, sha256=%s)", finalPath, sizeBytes, chk)
	h.updateBackupStatus("success")
	h.cleanupOldBackups(backupPath, retentionDays)
	h.warnIfDiskIsRunningOut(backupPath, sizeBytes)
	return nil
}

// Operator-facing wording. The UI and every notification channel are in
// Italian; the code around them is not.
const backupFailedSubject = "Backup pianificato FALLITO"

// backupFailed records a failed backup everywhere an operator might look, and
// tells them out of band.
//
// Only pg_dump's own failure used to be recorded. Every later step — creating
// the file, copying into the archive, closing it — returned an error to a
// caller that discarded it, so the run left no audit row, no failed status, and
// the settings page went on showing the last success. A disk that filled up on
// Tuesday was discovered by whoever needed to restore on Friday.
//
// Note that updateBackupStatus moves last_run forward even on a failure, so the
// next attempt waits a full interval. That is deliberate: a disk that is full at
// 02:00 is still full at 03:00, and an hourly retry would be an hourly
// notification.
func (h *BackupHandler) backupFailed(step string, err error) error {
	wrapped := fmt.Errorf("%s: %w", step, err)
	log.Printf("[BACKUP] FAILED while %s: %v", step, err)
	h.updateBackupStatus("failed")
	h.logAudit(context.Background(), "backup_failed", "", "system", "", wrapped.Error())
	h.notifyOperator("critical", backupFailedSubject+" ("+step+"): "+err.Error())
	return wrapped
}

// notifyOperator sends a system-level event through the configured channels.
//
// TagAlias carries the subsystem rather than a tag: these events have no tag,
// and every channel renders that field as the subject line, so it is where the
// operator's eye lands first.
func (h *BackupHandler) notifyOperator(severity, description string) {
	if h.notifier == nil {
		return
	}
	h.notifier.Dispatch(notifications.Event{
		AlarmID:     0, // synthetic: there is no row in alarm_events
		TagAlias:    "sistema/backup",
		Severity:    severity,
		Status:      "ACTIVE",
		Description: description,
		OccurredAt:  time.Now().UTC(),
		OrgID:       0,
	})
}

// writeDumpZip packs one SQL dump into an archive, closing things in the order
// that makes a close error mean something: the central directory is written by
// the zip writer's Close, and the bytes only reach the disk on the file's own.
// Deferring both swallows exactly the two failures worth reporting.
func writeDumpZip(zipPath, dumpPath string) error {
	src, err := os.Open(dumpPath)
	if err != nil {
		return fmt.Errorf("open dump: %w", err)
	}
	defer func() { _ = src.Close() }()

	out, err := os.Create(zipPath)
	if err != nil {
		return fmt.Errorf("create archive: %w", err)
	}
	// On every error path below this closes the descriptor and the caller
	// removes the file; on the happy path Close has already run and this one
	// fails harmlessly.
	defer func() { _ = out.Close() }()

	zw := zip.NewWriter(out)
	w, err := zw.Create(filepath.Base(dumpPath))
	if err != nil {
		return fmt.Errorf("create archive entry: %w", err)
	}
	if _, err := io.Copy(w, src); err != nil {
		return fmt.Errorf("copy the dump into the archive: %w", err)
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("finalize the archive: %w", err)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("close the archive: %w", err)
	}
	return nil
}

// verifyBackupZip reads back what was just written and reports whether it is a
// backup at all.
//
// scripts/backup.sh has always tested its output with gzip -t and a minimum
// size. The scheduled backup inside the application wrote an archive and never
// opened it again, so an archive whose central directory never reached the disk
// was indistinguishable from a good one until somebody tried to restore it.
//
// The entry is fully decompressed rather than merely listed: the size in the
// header is what the writer intended to write, and a CRC error is the only
// thing that tells you it did not.
func verifyBackupZip(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat: %w", err)
	}
	if info.Size() < backupMinZipBytes {
		return fmt.Errorf("the archive is %d bytes, under the %d-byte floor — a truncated write, not a backup",
			info.Size(), backupMinZipBytes)
	}

	r, err := zip.OpenReader(path)
	if err != nil {
		return fmt.Errorf("the archive does not open: %w", err)
	}
	defer func() { _ = r.Close() }()

	for _, f := range r.File {
		if !strings.HasSuffix(f.Name, ".sql") {
			continue
		}
		rc, openErr := f.Open()
		if openErr != nil {
			return fmt.Errorf("entry %s does not open: %w", f.Name, openErr)
		}
		n, copyErr := io.Copy(io.Discard, rc)
		_ = rc.Close()
		if copyErr != nil {
			return fmt.Errorf("entry %s does not decompress: %w", f.Name, copyErr)
		}
		if n < backupMinDumpBytes {
			return fmt.Errorf("the dump inside the archive is %d bytes — too small to be a database", n)
		}
		return nil
	}
	return errors.New("the archive contains no .sql dump")
}

// checkRoomToWrite refuses to start a backup the disk cannot hold.
//
// Refusing up front is the only unambiguous outcome available: running out of
// space mid-dump leaves something that looks like a backup, and finding out
// costs a restore.
func (h *BackupHandler) checkRoomToWrite(backupPath string) error {
	free, err := freeSpaceBytes(backupPath)
	if err != nil {
		// Unknown is not the same as insufficient. A platform that cannot
		// answer must not be a platform that cannot back up.
		log.Printf("[BACKUP] free space unknown for %s: %v", backupPath, err)
		return nil
	}

	need := uint64(backupMinFreeBytes)
	if last := h.lastBackupSize(); last > 0 {
		if twice := uint64(last) * 2; twice > need {
			need = twice
		}
	}

	if free < need {
		return fmt.Errorf("%s has %s free and this backup needs about %s",
			backupPath, humanBytes(free), humanBytes(need))
	}
	return nil
}

// warnIfDiskIsRunningOut tells the operator before the disk decides for them.
//
// The warning is sent after a SUCCESSFUL backup on purpose: that is the moment
// the true size of one is known, and the moment there is still time to act.
func (h *BackupHandler) warnIfDiskIsRunningOut(backupPath string, lastSize int64) {
	if lastSize <= 0 {
		return
	}
	free, err := freeSpaceBytes(backupPath)
	if err != nil {
		return
	}
	remaining := free / uint64(lastSize)
	if remaining >= backupHeadroomFactor {
		return
	}
	h.notifyOperator("warning", fmt.Sprintf(
		"Spazio quasi esaurito su %s: restano %s e un backup ne occupa %s. "+
			"Ci stanno ancora %d backup, poi la copia pianificata inizierà a fallire.",
		backupPath, humanBytes(free), humanBytes(uint64(lastSize)), remaining))
}

// lastBackupSize is the size of the most recent backup still on disk, or 0 when
// there has never been one.
func (h *BackupHandler) lastBackupSize() int64 {
	var size sql.NullInt64
	_ = h.db.QueryRowContext(context.Background(), `
		SELECT size_bytes FROM backup_catalog
		WHERE deleted_at IS NULL
		ORDER BY created_at DESC LIMIT 1`).Scan(&size)
	if !size.Valid {
		return 0
	}
	return size.Int64
}

// humanBytes renders a byte count the way an operator reading an alert reads
// one. Exact figures belong in the audit trail, not in a message someone is
// looking at on a phone at two in the morning.
func humanBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for rest := n / unit; rest >= unit && exp < 3; rest /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGT"[exp])
}

// probeWritable finds out whether a directory can actually be written to, by
// writing to it. Nothing else settles the question: the directory can exist, be
// listable, and still refuse every create.
func probeWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".openedge-write-probe-*")
	if err != nil {
		return err
	}
	name := f.Name()
	closeErr := f.Close()
	rmErr := os.Remove(name)
	if closeErr != nil {
		return closeErr
	}
	return rmErr
}

// CheckBackupPathWritable probes the backup directory once, at startup.
//
// It is here because of what it found. core-api runs unprivileged and the
// backup directory was a bind mount Docker had created as root, so the
// scheduled backup could not write a single byte — and os.Create's error went
// to a caller that discarded it. Every Docker install had been failing to back
// itself up, silently, for as long as the feature had existed.
//
// Finding that out at three in the morning, from a backup that is not there, is
// the expensive way to find it out.
func (h *BackupHandler) CheckBackupPathWritable() {
	backupPath := os.Getenv("BACKUP_PATH")
	if backupPath == "" {
		backupPath = "/backups"
	}
	if err := os.MkdirAll(backupPath, 0o755); err != nil {
		log.Printf("[BACKUP] %s cannot be created: %v — no backup will ever be written", backupPath, err)
		h.notifyOperator("critical", fmt.Sprintf(
			"Cartella dei backup %s non creabile: %v. Nessun backup verrà scritto.", backupPath, err))
		return
	}
	if err := probeWritable(backupPath); err != nil {
		log.Printf("[BACKUP] %s is not writable: %v — no backup will ever be written", backupPath, err)
		h.notifyOperator("critical", fmt.Sprintf(
			"Cartella dei backup %s non scrivibile: %v. Nessun backup verrà scritto: "+
				"finché non si risolve, questa installazione non ha copie di sicurezza.", backupPath, err))
		return
	}
	log.Printf("[BACKUP] %s is writable", backupPath)
}

// RunBackupNow takes a backup immediately, ignoring the schedule.
//
// An operator who turns on automatic backups has no way to find out whether
// they work other than waiting for the small hours and looking at the status
// afterwards. This is that button — and it runs exactly the same code the
// scheduler runs, which is the only version of it worth having.
func (h *BackupHandler) RunBackupNow(c *gin.Context) {
	var retention int
	if err := h.db.QueryRowContext(c.Request.Context(),
		`SELECT retention_days FROM backup_settings WHERE id = 1`).Scan(&retention); err != nil {
		retention = 7
	}

	if err := h.performBackup(retention); err != nil {
		// performBackup has already logged, audited and notified. The operator
		// pressed the button, so they also get the reason on screen.
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	var filename string
	var sizeBytes int64
	_ = h.db.QueryRowContext(c.Request.Context(), `
		SELECT filename, size_bytes FROM backup_catalog
		WHERE deleted_at IS NULL ORDER BY created_at DESC LIMIT 1`).Scan(&filename, &sizeBytes)

	c.JSON(http.StatusOK, gin.H{
		"status":     "success",
		"filename":   filename,
		"size_bytes": sizeBytes,
	})
}

// cleanupOldBackups removes backups older than retentionDays.
func (h *BackupHandler) cleanupOldBackups(backupPath string, retentionDays int) {
	files, err := os.ReadDir(backupPath)
	if err != nil {
		return
	}
	cutoff := time.Now().AddDate(0, 0, -retentionDays)
	for _, f := range files {
		if f.IsDir() {
			continue
		}
		info, err := f.Info()
		if err != nil || !info.ModTime().Before(cutoff) {
			continue
		}
		fullPath := filepath.Join(backupPath, f.Name())
		if removeErr := os.Remove(fullPath); removeErr == nil {
			log.Printf("[BACKUP] Pruned old backup: %s", f.Name())
			_ = os.Remove(fullPath + ".sha256")
			_, _ = h.db.ExecContext(context.Background(),
				`UPDATE backup_catalog SET deleted_at = NOW() WHERE filename = $1`, f.Name())
		}
	}
}

// updateBackupStatus updates last_run and last_status.
func (h *BackupHandler) updateBackupStatus(status string) {
	_, _ = h.db.ExecContext(context.Background(), `
		UPDATE backup_settings SET last_run = NOW(), last_status = $1 WHERE id = 1`, status)
}

// maskCredentials redacts sensitive values from log output.
func maskCredentials(output, password string) string {
	if password != "" {
		return strings.ReplaceAll(output, password, "****")
	}
	return output
}

// parseBackupInterval converts a string like "6h" to a time.Duration.
func parseBackupInterval(s string) time.Duration {
	switch s {
	case "6h":
		return 6 * time.Hour
	case "12h":
		return 12 * time.Hour
	case "24h":
		return 24 * time.Hour
	case "7d":
		return 7 * 24 * time.Hour
	default:
		return 24 * time.Hour
	}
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
		`SELECT create_hypertable('tag_history','time',if_not_exists=>TRUE)`,
		`CREATE INDEX IF NOT EXISTS idx_tag_history_tag_id ON tag_history (tag_id, time DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_tag_history_time   ON tag_history (time DESC)`,
		`CREATE TABLE IF NOT EXISTS system_events (
			id         BIGSERIAL,
			time       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			gateway_id INT NOT NULL REFERENCES gateways(id) ON DELETE CASCADE,
			status     VARCHAR(20) NOT NULL,
			message    TEXT
		)`,
		`SELECT create_hypertable('system_events','time',if_not_exists=>TRUE)`,
		`CREATE INDEX IF NOT EXISTS idx_system_events_gw ON system_events (gateway_id, time DESC)`,
		`CREATE TABLE IF NOT EXISTS backup_settings (
			id INTEGER PRIMARY KEY DEFAULT 1,
			enabled BOOLEAN DEFAULT FALSE,
			interval_hours VARCHAR(10) DEFAULT '24h',
			backup_type VARCHAR(10) DEFAULT 'full',
			retention_days INTEGER DEFAULT 7,
			last_run TIMESTAMPTZ,
			last_status VARCHAR(20)
		)`,
		`INSERT INTO backup_settings (id) VALUES (1) ON CONFLICT (id) DO NOTHING`,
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
			log.Printf("[BACKUP] EnsureTimescaleDB warning (%s…): %v", stmt[:intMin(40, len(stmt))], err)
		}
	}
	return nil
}

func intMin(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ServiceStatus represents the health status of a service.
type ServiceStatus struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

// PostRestoreResponse represents the response from PostRestore.
type PostRestoreResponse struct {
	Message string          `json:"message"`
	Steps   []ServiceStatus `json:"steps"`
}

// postRestoreContainers are the containers PostRestore restarts, in order:
// the stack's own names (docker-compose.yml container_name), core-api last
// because restarting it ends this request. OPENEDGE_RESTORE_CONTAINERS (comma
// separated) replaces the list where the containers are named otherwise
// (Coolify, a renamed project).
func postRestoreContainers() []string {
	if v := strings.TrimSpace(os.Getenv("OPENEDGE_RESTORE_CONTAINERS")); v != "" {
		var out []string
		for _, n := range strings.Split(v, ",") {
			if n = strings.TrimSpace(n); n != "" {
				out = append(out, n)
			}
		}
		return out
	}
	return []string{
		"openedge-postgres", "openedge-redis", "openedge-mosquitto",
		"openedge-driver-manager", "openedge-engine-historian", "openedge-web-ui",
		"openedge-core-api",
	}
}

// containerReady reports whether a container is up: healthy when it has a
// health check, running when it has none.
func containerReady(name string) bool {
	out, err := exec.CommandContext(context.Background(), "docker", "inspect",
		"--format={{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}", name).Output()
	if err != nil {
		return false
	}
	st := strings.TrimSpace(string(out))
	return st == "healthy" || st == "running"
}

// PostRestore restarts all services in the correct order after a restore.
func (h *BackupHandler) PostRestore(c *gin.Context) {
	log.Println("[POST-RESTORE] Starting post-restore service restart...")
	services := postRestoreContainers()
	results := make([]ServiceStatus, 0, len(services))

	for _, svc := range services {
		if svc == "openedge-core-api" {
			// Restarting core-api ends this process: answer first, restart
			// it a moment later.
			results = append(results, ServiceStatus{Name: svc, Status: "restarting"})
			go func(name string) {
				time.Sleep(2 * time.Second)
				log.Printf("[POST-RESTORE] Restarting %s...", name)
				_ = exec.CommandContext(context.Background(), "docker", "restart", name).Run()
			}(svc)
			continue
		}
		log.Printf("[POST-RESTORE] Restarting %s...", svc)
		if err := exec.CommandContext(context.Background(), "docker", "restart", svc).Run(); err != nil {
			log.Printf("[POST-RESTORE] Failed to restart %s: %v", svc, err)
			results = append(results, ServiceStatus{Name: svc, Status: "error"})
			continue
		}
		healthy := false
		for i := 0; i < 30; i++ {
			time.Sleep(2 * time.Second)
			if containerReady(svc) {
				healthy = true
				break
			}
		}
		status := "healthy"
		if !healthy {
			status = "error"
		}
		log.Printf("[POST-RESTORE] %s → %s", svc, status)
		results = append(results, ServiceStatus{Name: svc, Status: status})
	}

	allHealthy := true
	for _, r := range results {
		if r.Status != "healthy" && r.Status != "restarting" {
			allHealthy = false
			break
		}
	}

	h.logAudit(context.Background(), "post_restore_restart", "", emailFromCtx(c), c.ClientIP(),
		fmt.Sprintf("all_healthy=%v", allHealthy))

	if allHealthy {
		c.JSON(http.StatusOK, PostRestoreResponse{Message: "All services restarted successfully", Steps: results})
	} else {
		c.JSON(http.StatusMultiStatus, PostRestoreResponse{Message: "Post-restore completed with some errors", Steps: results})
	}
}
