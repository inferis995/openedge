package alarms

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// A database whose answers end after two rows, with an error when cut is
// set: what a connection lost while reading looks like to database/sql.
type cutDB struct {
	mu   sync.Mutex
	cut  bool
	rows map[string][][]driver.Value
}

func (c *cutDB) setCut(v bool) { c.mu.Lock(); c.cut = v; c.mu.Unlock() }

func (c *cutDB) Connect(context.Context) (driver.Conn, error) { return &cutConn{c}, nil }
func (c *cutDB) Driver() driver.Driver                        { return nil }

type cutConn struct{ db *cutDB }

func (c *cutConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not used") }
func (c *cutConn) Close() error                        { return nil }
func (c *cutConn) Begin() (driver.Tx, error)           { return nil, errors.New("not used") }
func (c *cutConn) QueryContext(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
	c.db.mu.Lock()
	defer c.db.mu.Unlock()
	for table, rows := range c.db.rows {
		if strings.Contains(q, "FROM "+table) {
			if c.db.cut {
				return &cutRows{rows: rows[:1], err: errors.New("connection reset by peer")}, nil
			}
			return &cutRows{rows: rows, err: io.EOF}, nil
		}
	}
	return &cutRows{err: io.EOF}, nil
}

type cutRows struct {
	rows [][]driver.Value
	err  error
}

func (r *cutRows) Columns() []string {
	if len(r.rows) == 0 {
		return []string{"x"}
	}
	return make([]string, len(r.rows[0]))
}
func (r *cutRows) Close() error { return nil }
func (r *cutRows) Next(dest []driver.Value) error {
	if len(r.rows) == 0 {
		return r.err
	}
	copy(dest, r.rows[0])
	r.rows = r.rows[1:]
	return nil
}

// A reload that loses the connection half way keeps every rule: before, the
// alarms of the rules not read were cleared and the rules forgotten.
func TestAReloadCutShortKeepsTheRules(t *testing.T) {
	def := func(id, tag int64) []driver.Value {
		return []driver.Value{id, tag, "HIGH", 80.0, 0.0, int64(0), "critical", "hot", true}
	}
	now := time.Now()
	src := &cutDB{rows: map[string][][]driver.Value{
		"alarm_definitions": {def(1, 11), def(2, 12), def(3, 13)},
		"alarm_events": {
			{int64(100), int64(11), int64(1), 90.0, now},
			{int64(200), int64(12), int64(2), 90.0, now},
			{int64(300), int64(13), int64(3), 90.0, now},
		},
	}}
	db := sql.OpenDB(src)
	defer func() { _ = db.Close() }()

	src.setCut(true)
	m := NewManager(db, nil, 1)
	if len(m.definitions) != 0 || len(m.activeTracks) != 0 {
		t.Fatalf("a partial read was taken: %d definitions, %d open alarms", len(m.definitions), len(m.activeTracks))
	}
	src.setCut(false)
	m.LoadDefinitions() // the next reload reads the open alarms too
	if len(m.definitions) != 3 || len(m.activeTracks) != 3 {
		t.Fatalf("%d definitions, %d open alarms: want 3 and 3", len(m.definitions), len(m.activeTracks))
	}

	var mu sync.Mutex
	var cleared []int
	m.OnAlarmEvent = func(eventID, _ int, _ string, _ models.AlarmDefinition, _ float64, status string) {
		mu.Lock()
		cleared = append(cleared, eventID)
		mu.Unlock()
	}
	src.setCut(true)
	m.LoadDefinitions()
	mu.Lock()
	defer mu.Unlock()
	if len(cleared) != 0 || len(m.definitions) != 3 || len(m.activeTracks) != 3 {
		t.Errorf("after a reload cut short: %d definitions, %d open alarms, cleared %v", len(m.definitions), len(m.activeTracks), cleared)
	}
}
