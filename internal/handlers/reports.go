// Package handlers — reports.
//
// Operator-facing CSV exports. CSV (not PDF) is deliberate: every
// shop-floor PC has Excel / LibreOffice; CSVs survive email, fit in
// spreadsheets, and can be re-imported into BI tools. PDF reports come
// in a separate iteration once we wire a headless chromium renderer.
//
// All endpoints are org-scoped via the existing middleware chain.
// Range is required (start + end) so we never accidentally stream the
// whole DB when an operator forgets a filter.
package handlers

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/csvsafe"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
)

// ReportsHandler exposes the CSV export endpoints.
type ReportsHandler struct {
	db *sql.DB
}

func NewReportsHandler(db *sql.DB) *ReportsHandler {
	return &ReportsHandler{db: db}
}

// parseRange resolves ?start=...&end=... ISO-8601 (RFC3339) timestamps
// and applies sensible bounds: end defaults to now, start to end-24h,
// max range 90 days to keep the export bounded.
func parseRange(c *gin.Context) (time.Time, time.Time, error) {
	now := time.Now().UTC()
	end := now
	if e := c.Query("end"); e != "" {
		t, err := time.Parse(time.RFC3339, e)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("invalid end (RFC3339): %w", err)
		}
		end = t.UTC()
	}
	start := end.Add(-24 * time.Hour)
	if s := c.Query("start"); s != "" {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("invalid start (RFC3339): %w", err)
		}
		start = t.UTC()
	}
	if !start.Before(end) {
		return time.Time{}, time.Time{}, fmt.Errorf("start must be before end")
	}
	if end.Sub(start) > 90*24*time.Hour {
		return time.Time{}, time.Time{}, fmt.Errorf("range cannot exceed 90 days")
	}
	return start, end, nil
}

// reportTimeout bounds one report: longer than the pool's statement_timeout,
// which used to cut a long file half way, after its first rows had gone out
// with a 200.
const reportTimeout = 4 * time.Minute

// csvReport writes a query's rows to a file and then sends it: a failure is
// an error, never a file that ends early and looks complete.
func (h *ReportsHandler) csvReport(c *gin.Context, name string, header []string, query string, args []interface{}, row func(*sql.Rows) ([]string, error)) {
	fail := func(err error) {
		if c.Request.Context().Err() != nil {
			return // the caller went away
		}
		log.Printf("[REPORTS] %s: %v", name, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "the report could not be made"})
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), reportTimeout)
	defer cancel()
	f, err := os.CreateTemp("", "report-*")
	if err != nil {
		fail(err)
		return
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	if err = h.writeCSV(ctx, f, header, query, args, row); err != nil {
		fail(err)
		return
	}
	size, err := f.Seek(0, io.SeekCurrent)
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		fail(err)
		return
	}
	c.DataFromReader(http.StatusOK, size, "text/csv; charset=utf-8", f, map[string]string{
		"Content-Disposition": fmt.Sprintf("attachment; filename=%q", fmt.Sprintf("%s-%s.csv", name, time.Now().UTC().Format("20060102-150405"))),
	})
}

func (h *ReportsHandler) writeCSV(ctx context.Context, f io.Writer, header []string, query string, args []interface{}, row func(*sql.Rows) ([]string, error)) error {
	tx, err := h.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, fmt.Sprintf(`SET LOCAL statement_timeout = %d`, reportTimeout.Milliseconds())); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	w := csvsafe.NewWriter(f)
	if err := w.Write(header); err != nil {
		return err
	}
	for rows.Next() {
		cells, err := row(rows)
		if err != nil {
			return err
		}
		if err := w.Write(cells); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	w.Flush()
	return w.Error()
}

// AlarmsCSV exports alarm_events for the caller's org over the range.
func (h *ReportsHandler) AlarmsCSV(c *gin.Context) {
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "Organization context not found"})
		return
	}
	start, end, err := parseRange(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	h.csvReport(c, "alarms", []string{"id", "trigger_utc", "clear_utc", "status", "severity", "type",
		"message", "tag_alias", "tag_code", "value_at_trigger"}, `
		SELECT e.id, e.trigger_time, e.clear_time, e.status, e.severity, e.alarm_type,
		       COALESCE(e.message,''), COALESCE(t.alias,''), COALESCE(t.code,''), e.value_at_trigger
		FROM alarm_events e
		JOIN tags t ON t.id = e.tag_id
		JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id
		WHERE s.org_id = $1 AND `+plantscope.From(c).Areas("a.id")+` AND e.trigger_time BETWEEN $2 AND $3
		ORDER BY e.trigger_time DESC`, []interface{}{orgID, start, end}, func(rows *sql.Rows) ([]string, error) {
		var (
			id                               int64
			trig                             time.Time
			clear                            sql.NullTime
			status, severity, alarmType, msg string
			alias, code                      string
			val                              sql.NullFloat64
		)
		if err := rows.Scan(&id, &trig, &clear, &status, &severity, &alarmType, &msg, &alias, &code, &val); err != nil {
			return nil, err
		}
		clearStr, valStr := "", ""
		if clear.Valid {
			clearStr = clear.Time.UTC().Format(time.RFC3339)
		}
		if val.Valid {
			valStr = strconv.FormatFloat(val.Float64, 'f', -1, 64)
		}
		return []string{strconv.FormatInt(id, 10), trig.UTC().Format(time.RFC3339), clearStr,
			status, severity, alarmType, msg, alias, code, valStr}, nil
	})
}

// AuditCSV exports audit_logs for the caller's org. Global-admin only —
// the audit log spans every action and may carry sensitive details
// (failed login attempts, write values). Org admins see only their own
// scoped data through other UI surfaces.
func (h *ReportsHandler) AuditCSV(c *gin.Context) {
	start, end, err := parseRange(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	// Defense in depth: the route already carries RequireGlobalAdmin, but
	// audit_logs itself has no org_id column — the only org linkage is the
	// actor (audit_logs.user_id → users.org_id). For a non-global caller
	// (orgFilter != nil) scope the export through it, so relaxing the route
	// middleware can never leak another tenant's trail. Rows with no user
	// (e.g. failed logins for unknown accounts) are not attributable to an
	// organization and are therefore excluded for org-scoped callers.
	orgFilter := middleware.GetOrgFilterForQuery(c)
	h.csvReport(c, "audit", []string{"id", "user_id", "username", "action", "ip", "user_agent", "details", "success", "created_utc"}, `
		SELECT al.id, COALESCE(al.user_id,0), COALESCE(al.username,''), al.action,
		       COALESCE(al.ip_address,''), COALESCE(al.user_agent,''), COALESCE(al.details::text,''), al.success, al.created_at
		FROM audit_logs al
		WHERE al.created_at BETWEEN $1 AND $2
		  AND ($3::int IS NULL OR al.user_id IN (SELECT u.id FROM users u WHERE u.org_id = $3))
		ORDER BY al.created_at DESC`, []interface{}{start, end, orgFilter}, func(rows *sql.Rows) ([]string, error) {
		var (
			id                              int64
			uid                             int
			uname, action, ip, ua, detailed string
			success                         bool
			created                         time.Time
		)
		if err := rows.Scan(&id, &uid, &uname, &action, &ip, &ua, &detailed, &success, &created); err != nil {
			return nil, err
		}
		return []string{strconv.FormatInt(id, 10), strconv.Itoa(uid), uname, action, ip, ua,
			detailed, strconv.FormatBool(success), created.UTC().Format(time.RFC3339)}, nil
	})
}
