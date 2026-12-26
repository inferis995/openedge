package handlers

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	schemadb "github.com/ralph/industrial-edge-middleware/internal/db"
)

// schemaRun is one row of schema_migrations.
type schemaRun struct {
	App        string          `json:"app"`
	Version    string          `json:"version"`
	Host       string          `json:"host"`
	StartedAt  time.Time       `json:"started_at"`
	FinishedAt *time.Time      `json:"finished_at,omitempty"`
	Result     string          `json:"result"`
	Executed   int             `json:"executed"`
	Failed     json.RawMessage `json:"failed"`
}

// SchemaStatus handles GET /api/system/schema (platform administrator): the
// state of the database schema as this server knows it, and the last runs of
// the migrations as every service recorded them.
func SchemaStatus(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		runs := []schemaRun{}
		// The table is missing only when not even the first statement of the
		// migrations went through: the state above says so.
		rows, err := db.QueryContext(c.Request.Context(), `
			SELECT app, version, host, started_at, finished_at, result, executed, failed
			FROM schema_migrations ORDER BY id DESC LIMIT 20`)
		if err == nil {
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var r schemaRun
				var failed []byte
				if err := rows.Scan(&r.App, &r.Version, &r.Host, &r.StartedAt, &r.FinishedAt, &r.Result, &r.Executed, &failed); err != nil {
					break
				}
				r.Failed = failed
				runs = append(runs, r)
			}
		}
		c.JSON(http.StatusOK, gin.H{"schema": schemadb.Schema(), "runs": runs})
	}
}
