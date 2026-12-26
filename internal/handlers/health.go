package handlers

import (
	"cmp"
	"context"
	"database/sql"
	"log"
	"net/http"
	"runtime"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"
	schemadb "github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/edgesync"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	internalredis "github.com/ralph/industrial-edge-middleware/internal/redis"
	"github.com/ralph/industrial-edge-middleware/internal/version"
)

var processStart = time.Now()

// HealthHandler provides liveness, readiness, and detailed diagnostics endpoints.
type HealthHandler struct {
	db    *sql.DB
	redis *internalredis.Client

	// Broker reports what is wrong with the connection to the MQTT broker,
	// "" when nothing is (nil: not checked).
	Broker func() string
}

// NewHealthHandler creates a HealthHandler. redis may be nil if Redis is unavailable.
func NewHealthHandler(db *sql.DB, redis *internalredis.Client) *HealthHandler {
	return &HealthHandler{db: db, redis: redis}
}

// Live handles GET /health — liveness probe. Always 200 if process is alive.
func (h *HealthHandler) Live(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok", "ts": time.Now().Unix()})
}

// Ready handles GET /ready — readiness probe. Checks DB and Redis: without
// them it answers 503. Without the MQTT broker the API still serves everything
// it stores, so taking it out of rotation would only add to the outage: the
// answer stays 200, with status "degraded" and what is wrong.
func (h *HealthHandler) Ready(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()

	if err := h.db.PingContext(ctx); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"status": "not_ready",
			"error":  "db: " + err.Error(),
		})
		return
	}

	// The upgrade of the database: 503 until every statement this release
	// needs has gone through (internal/db/schema.go).
	if ok, reason := schemadb.SchemaUsable(); !ok {
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not_ready", "error": "schema: " + reason})
		return
	}

	if h.redis != nil {
		if err := h.redis.Ping(); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"status": "not_ready",
				"error":  "redis: " + err.Error(),
			})
			return
		}
	}

	out := gin.H{"status": "ready", "db": "ok"}
	if h.redis != nil {
		out["redis"] = "ok"
	}
	if h.Broker != nil {
		out["mqtt"] = "ok"
		if problem := h.Broker(); problem != "" {
			out["status"], out["mqtt"] = "degraded", problem
		}
	}
	c.JSON(http.StatusOK, out)
}

// Detailed handles GET /api/health/detailed — full diagnostics (requires auth).
func (h *HealthHandler) Detailed(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()

	// DB latency + stats
	dbStart := time.Now()
	dbOk := h.db.PingContext(ctx) == nil
	dbLatency := time.Since(dbStart).Milliseconds()
	dbStats := h.db.Stats()

	dbInfo := gin.H{
		"ok":               dbOk,
		"latency_ms":       dbLatency,
		"open_connections": dbStats.OpenConnections,
		"in_use":           dbStats.InUse,
	}

	// Redis latency
	var redisInfo interface{}
	if h.redis != nil {
		redisStart := time.Now()
		redisOk := h.redis.Ping() == nil
		redisLatency := time.Since(redisStart).Milliseconds()
		redisInfo = gin.H{
			"ok":         redisOk,
			"latency_ms": redisLatency,
		}
	}

	var mqttInfo interface{}
	if h.Broker != nil {
		problem := h.Broker()
		mqttInfo = gin.H{"ok": problem == "", "problem": problem}
	}

	// Memory stats
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)

	memInfo := gin.H{
		"alloc_mb": float64(mem.Alloc) / 1024 / 1024,
		"sys_mb":   float64(mem.Sys) / 1024 / 1024,
		"num_gc":   mem.NumGC,
	}

	c.JSON(http.StatusOK, gin.H{
		"db":             dbInfo,
		"redis":          redisInfo,
		"mqtt":           mqttInfo,
		"memory":         memInfo,
		"goroutines":     runtime.NumGoroutine(),
		"uptime_seconds": int64(time.Since(processStart).Seconds()),
		"version":        version.Get(),
	})
}

// dbTable is a table with how much it holds.
type dbTable struct {
	Table  string  `json:"table"`
	Rows   int64   `json:"rows"` // about
	SizeMB float64 `json:"size_mb"`
}

// dbStats is the size of the database. The numbers of rows are the
// database's own estimates: counting a historian takes minutes.
type dbStats struct {
	DBSizeMB        float64    `json:"db_size_mb"`
	HistorianRows   int64      `json:"historian_rows"` // about
	HistorianSizeMB float64    `json:"historian_size_mb"`
	OldestTS        *time.Time `json:"oldest_ts,omitempty"`
	NewestTS        *time.Time `json:"newest_ts,omitempty"`
	Tables          []dbTable  `json:"tables"` // the largest
}

// plainTables are the tables of the database, with the planner's estimate of
// their rows.
const plainTables = `
	SELECT c.relname::text AS name, GREATEST(c.reltuples, 0)::bigint AS rows, pg_total_relation_size(c.oid) AS bytes
	FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
	WHERE c.relkind = 'r' AND n.nspname NOT IN ('pg_catalog', 'information_schema') AND pg_table_is_visible(c.oid)`

// timescaleTables are the same where some are hypertables: one row for all the
// chunks of one, a continuous aggregate by its own name.
const timescaleTables = plainTables + `
	  AND NOT EXISTS (SELECT 1 FROM timescaledb_information.hypertables h WHERE h.hypertable_schema = n.nspname AND h.hypertable_name = c.relname)
	UNION ALL
	SELECT t.name, approximate_row_count(t.id), hypertable_size(t.id) FROM (
		SELECT hypertable_name::text AS name, format('%I.%I', hypertable_schema, hypertable_name)::regclass AS id
		FROM timescaledb_information.hypertables
		WHERE pg_table_is_visible(format('%I.%I', hypertable_schema, hypertable_name)::regclass)
		UNION ALL
		SELECT view_name::text, format('%I.%I', materialization_hypertable_schema, materialization_hypertable_name)::regclass
		FROM timescaledb_information.continuous_aggregates
		WHERE pg_table_is_visible(format('%I.%I', view_schema, view_name)::regclass)
	) t`

// DBStats handles GET /api/db/stats: how large the database and the historian
// are, and the period the historian covers.
func (h *HealthHandler) DBStats(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	out, err := h.dbStats(ctx)
	if err != nil {
		log.Printf("[HEALTH] database statistics: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "the statistics of the database could not be read"})
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *HealthHandler) dbStats(ctx context.Context) (*dbStats, error) {
	var timescale bool
	out := &dbStats{Tables: []dbTable{}}
	// A reading with a time in the future is a clock that is wrong, not the
	// newest one; and a year of five digits cannot even be written in JSON.
	if err := h.db.QueryRowContext(ctx, `
		SELECT pg_database_size(current_database()) / 1048576.0, EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'timescaledb'),
		       (SELECT min(time) FROM tag_history WHERE time <= now()), (SELECT max(time) FROM tag_history WHERE time <= now())`,
	).Scan(&out.DBSizeMB, &timescale, &out.OldestTS, &out.NewestTS); err != nil {
		return nil, err
	}
	tables := plainTables
	if timescale {
		tables = timescaleTables
	}
	rows, err := h.db.QueryContext(ctx, `SELECT name, rows, bytes / 1048576.0 FROM (`+tables+`) t
		ORDER BY name <> 'tag_history', bytes DESC NULLS LAST LIMIT 7`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var t dbTable
		var size sql.NullFloat64
		if err := rows.Scan(&t.Table, &t.Rows, &size); err != nil {
			return nil, err
		}
		t.SizeMB = size.Float64
		if t.Table == "tag_history" {
			out.HistorianRows, out.HistorianSizeMB = t.Rows, t.SizeMB
		}
		out.Tables = append(out.Tables, t)
	}
	slices.SortStableFunc(out.Tables, func(a, b dbTable) int { return cmp.Compare(b.SizeMB, a.SizeMB) })
	return out, rows.Err()
}

// EdgeHeartbeat handles POST /api/edge/heartbeat.
//
// Authenticated with the box's API key, which is also what says which box it
// is. It used to sit behind RequireAuth and read the organization out of the
// request body — two problems in one line. The body is written by the caller,
// so any authenticated user of any tenant could refresh another organization's
// gateways and make a dead plant look alive; and the only thing that ever calls
// this sends an API key, which RequireAuth parses as a JWT and rejects. The
// heartbeat has never once arrived.
func (h *HealthHandler) EdgeHeartbeat(c *gin.Context) {
	orgRaw, ok := c.Get(middleware.APIKeyContextKey)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing org context"})
		return
	}
	orgID, _ := orgRaw.(int)
	agentRaw, _ := c.Get(middleware.APIKeyAgentContextKey)
	agentID, _ := agentRaw.(int)

	var body struct {
		AgentVersion string `json:"agent_version"`
		Ts           int64  `json:"ts"`
	}
	// A missing or malformed body is not a reason to lose the heartbeat: what
	// it proves — that this box is alive — is carried by the credential.
	_ = c.ShouldBindJSON(&body)

	ctx := c.Request.Context()

	if agentID > 0 {
		if _, err := h.db.ExecContext(ctx,
			`UPDATE edge_agents SET last_seen_at = NOW(), agent_version = $2
			 WHERE id = $1 AND org_id = $3`,
			agentID, body.AgentVersion, orgID); err != nil {
			log.Printf("[HEARTBEAT] recording agent %d: %v", agentID, err)
		}
	}

	// A box vouches for the gateways it polls, and for no others. Refreshing
	// every gateway of the organization is how two dead boxes out of three were
	// made to look alive by the survivor — and, now that the server polls too,
	// how a box would vouch for PLCs it has never been asked to read.
	var err error
	if agentID == edgesync.Server {
		// A key minted before boxes had identities: it polls everything, so
		// it vouches for everything, as it always did.
		_, err = h.db.ExecContext(ctx,
			`UPDATE gateways SET last_seen_at = NOW(), agent_version = $1
			 WHERE area_id IN (
			   SELECT a.id FROM areas a
			   JOIN sites s ON s.id = a.site_id
			   WHERE s.org_id = $2
			 )`, body.AgentVersion, orgID)
	} else {
		var owned []int64
		owned, err = h.gatewaysOwnedBy(ctx, orgID, agentID)
		if err == nil && len(owned) > 0 {
			_, err = h.db.ExecContext(ctx,
				`UPDATE gateways SET last_seen_at = NOW(), agent_version = $1
				 WHERE id = ANY($2)`, body.AgentVersion, pq.Array(owned))
		}
	}
	if err != nil {
		log.Printf("[HEARTBEAT] recording the gateways of org %d: %v", orgID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"ok": true, "agent_id": agentID})
}

// gatewaysOwnedBy returns the ids of the gateways of orgID that box agentID
// polls, by the same rule the box's configuration is built with.
func (h *HealthHandler) gatewaysOwnedBy(ctx context.Context, orgID, agentID int) ([]int64, error) {
	boxes, err := edgesync.LoadBoxes(ctx, h.db, orgID)
	if err != nil {
		return nil, err
	}
	gateways, err := orgGatewayOwners(ctx, h.db, orgID)
	if err != nil {
		return nil, err
	}
	var owned []int64
	for i := range gateways {
		if edgesync.Owner(&gateways[i], boxes) == agentID {
			owned = append(owned, int64(gateways[i].ID))
		}
	}
	return owned, nil
}
