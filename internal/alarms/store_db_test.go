package alarms

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// The drivers' own write of an alarm, against a real Postgres
// (OPENEDGE_TEST_DSN): the open row is inserted once, a second opener adopts
// it, and the clear closes that same row. The advisory lock used to be
// called with three arguments, a function Postgres does not have: every
// insert failed, and the clear of an alarm wrote a second row while the
// first stayed open.
func TestSQLStoreOpensAndClearsOneRow(t *testing.T) {
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("alarm_store_test_%d", time.Now().UnixNano())
	if _, cerr := admin.ExecContext(ctx, `CREATE SCHEMA `+schema); cerr != nil {
		t.Fatal(cerr)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(ctx, `DROP SCHEMA `+schema+` CASCADE`)
		_ = admin.Close()
	})
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	db, err := sql.Open("postgres", dsn+sep+"search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, cerr := db.ExecContext(ctx, `CREATE TABLE alarm_events (id SERIAL, tag_id INT NOT NULL, definition_id INT, status VARCHAR(50) NOT NULL,
		alarm_type VARCHAR(50) NOT NULL, severity VARCHAR(50) NOT NULL, message TEXT, value_at_trigger DOUBLE PRECISION,
		trigger_time TIMESTAMPTZ NOT NULL DEFAULT NOW(), clear_time TIMESTAMPTZ, bg_ack_user VARCHAR(100), ack_time TIMESTAMPTZ)`); cerr != nil {
		t.Fatal(cerr)
	}
	st := &sqlStore{db: db}
	def := models.AlarmDefinition{ID: 7, AlarmType: "high", Severity: "critical", Message: "alta"}
	at := time.Now().Truncate(time.Second)
	id, err := st.InsertActive(3, def, 60, at)
	if err != nil || id == 0 {
		t.Fatalf("insert: %d %v", id, err)
	}
	again, err := st.InsertActive(3, def, 61, at.Add(time.Second))
	if err != nil || again != id {
		t.Fatalf("a second opener adopts the open row: %d %v, want %d", again, err, id)
	}
	if err := st.MarkCleared(id, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	var rows, open int
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(*) FILTER (WHERE clear_time IS NULL) FROM alarm_events`).Scan(&rows, &open)
	if rows != 1 || open != 0 {
		t.Errorf("%d rows, %d open: want one row, closed", rows, open)
	}
}
