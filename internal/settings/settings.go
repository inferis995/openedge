package settings

import (
	"context"
	"database/sql"
	"log"
	"strconv"
	"sync"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// DriverKeys are the settings the drivers read. An edge box gets them from the
// platform with its configuration.
var DriverKeys = []string{"publish_mode", "rbe_heartbeat_seconds", "rbe_deadband_percent", "write_command_max_age_seconds"}

// ForDrivers reads the settings of DriverKeys that are set.
func ForDrivers(ctx context.Context, db *sql.DB) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT key, value FROM global_settings WHERE key = ANY($1)`, pq.Array(DriverKeys))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// Manager keeps the settings the drivers read.
type Manager struct {
	db     *sql.DB
	mu     sync.RWMutex
	config models.GlobalSettings
}

// NewManager reads the settings; the defaults, when the database is not there.
func NewManager(db *sql.DB) *Manager {
	m := &Manager{db: db, config: parse(nil)}
	if err := m.Load(); err != nil {
		log.Printf("[SETTINGS] not read, using the defaults: %v", err)
	}
	return m
}

// Load reads the settings again.
func (m *Manager) Load() error {
	values, err := ForDrivers(context.Background(), m.db)
	if err != nil {
		return err
	}
	c := parse(values)
	m.mu.Lock()
	m.config = c
	m.mu.Unlock()
	log.Printf("[SETTINGS] publish_mode=%s heartbeat=%ds deadband=%.1f%%", c.PublishMode, c.RBEHeartbeatSeconds, c.RBEDeadbandPercent)
	return nil
}

// Get is the settings now.
func (m *Manager) Get() *models.GlobalSettings {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c := m.config
	return &c
}

func parse(values map[string]string) models.GlobalSettings {
	c := models.GlobalSettings{
		PublishMode:               models.PublishMode(values["publish_mode"]),
		RBEHeartbeatSeconds:       parseInt(values["rbe_heartbeat_seconds"], 60),
		RBEDeadbandPercent:        parseFloat(values["rbe_deadband_percent"], 0),
		WriteCommandMaxAgeSeconds: parseInt(values["write_command_max_age_seconds"], 0),
	}
	if !c.PublishMode.IsValid() {
		c.PublishMode = models.PublishModeDual
	}
	return c
}

func parseInt(s string, def int) int {
	val, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return val
}

func parseFloat(s string, def float64) float64 {
	val, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return def
	}
	return val
}
