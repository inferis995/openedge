// Package configwatch makes a driver notice that its configuration changed.
//
// core-api says so on sys/command/reload/{gateway}. That message is not kept
// by the broker: sent while the broker, or the driver's connection to it, is
// down, it is gone, and the driver went on polling the old tags with the old
// alarm limits until somebody changed something else. So the message is only
// the fast way: a driver also compares, once a minute, a fingerprint of what
// it reads from the database.
package configwatch

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/settings"
)

const queryTimeout = 10 * time.Second

// Every is how often the database is looked at.
const Every = time.Minute

// What a driver reads: its gateway and where it is, its tags, their alarm
// rules, the machines they belong to (their topics). Not what changes by
// itself, such as the gateway's last contact.
const gatewayQuery = `SELECT md5(concat_ws('#',
	(SELECT to_jsonb(x)::text FROM (
		SELECT g.name, g.driver_type, g.connection_config, g.scan_rate_ms, g.enabled, g.zero_based,
		       a.id AS area_id, a.name AS area, s.id AS site_id, s.name AS site, o.id AS org_id, o.name AS org
		FROM gateways g LEFT JOIN areas a ON a.id = g.area_id LEFT JOIN sites s ON s.id = a.site_id
		LEFT JOIN organizations o ON o.id = s.org_id WHERE g.id = $1) x),
	(SELECT string_agg(md5((to_jsonb(t) - 'created_at' - 'sort_order')::text), '' ORDER BY t.id) FROM tags t WHERE t.gateway_id = $1),
	(SELECT string_agg(md5((to_jsonb(d) - 'created_at' - 'updated_at')::text), '' ORDER BY d.id)
		FROM alarm_definitions d JOIN tags t ON t.id = d.tag_id WHERE t.gateway_id = $1),
	(SELECT string_agg(concat_ws(':', at.tag_id, x.id, x.name, x.line, ar.name, si.name), '|' ORDER BY at.tag_id, x.id)
		FROM asset_tags at JOIN tags t ON t.id = at.tag_id JOIN assets x ON x.id = at.asset_id
		LEFT JOIN areas ar ON ar.id = x.area_id LEFT JOIN sites si ON si.id = ar.site_id WHERE t.gateway_id = $1)))`

// The settings a driver reads: settings.DriverKeys.
const settingsQuery = `SELECT md5(COALESCE(string_agg(key || '=' || COALESCE(value, ''), '|' ORDER BY key), '')) FROM global_settings
	WHERE key = ANY($1)`

// Watcher watches the configuration of one gateway.
type Watcher struct {
	db      *sql.DB
	gateway int
	every   time.Duration

	mu     sync.Mutex
	config string // of the configuration the driver has; "" when unknown
	set    string // of the settings
	down   bool

	reload       func(topic string, payload []byte)
	loadSettings func() error
}

// New takes note of the configuration as it is now. Call it before reading
// the configuration, so that a change made in between is not missed.
func New(db *sql.DB, gateway int) *Watcher {
	w := &Watcher{db: db, gateway: gateway, every: Every}
	w.config, _ = w.read(gatewayQuery, gateway)
	w.set, _ = w.read(settingsQuery, pq.Array(settings.DriverKeys))
	return w
}

// Start begins to watch: reload is called when the gateway's configuration
// has changed, loadSettings when the publishing settings have. It answers the
// handler to subscribe to the gateway's reload topic.
func (w *Watcher) Start(reload func(topic string, payload []byte), loadSettings func() error) func(topic string, payload []byte) {
	w.reload, w.loadSettings = reload, loadSettings
	bg.Loop(context.Background(), "configuration watch", func(ctx context.Context) {
		t := time.NewTicker(w.every)
		defer t.Stop()
		for range t.C {
			w.check()
		}
	})
	return func(topic string, payload []byte) {
		w.mu.Lock()
		defer w.mu.Unlock()
		// Before the driver reads it: a change that arrives meanwhile is
		// seen by the next check. Unreadable, it is "" and the next check
		// that can read reloads again, as this reload may have failed too.
		w.config, _ = w.read(gatewayQuery, w.gateway)
		w.reload(topic, payload)
	}
}

func (w *Watcher) check() {
	w.mu.Lock()
	defer w.mu.Unlock()
	config, err := w.read(gatewayQuery, w.gateway)
	if err != nil {
		if !w.down {
			log.Printf("[CONFIG] the configuration cannot be checked for changes: %v", err)
		}
		w.down = true
		return
	}
	w.down = false
	if config != w.config {
		log.Printf("[CONFIG] the configuration of gateway %d changed: reloading", w.gateway)
		w.config = config
		w.reload(fmt.Sprintf("sys/command/reload/%d", w.gateway), []byte("reload"))
	}
	if w.loadSettings == nil {
		return
	}
	if s, err := w.read(settingsQuery, pq.Array(settings.DriverKeys)); err == nil && s != w.set {
		if err := w.loadSettings(); err != nil {
			log.Printf("[CONFIG] settings: %v", err)
			return
		}
		w.set = s
	}
}

func (w *Watcher) read(query string, args ...interface{}) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()
	var v string
	err := w.db.QueryRowContext(ctx, query, args...).Scan(&v)
	return v, err
}
