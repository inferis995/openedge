package sequences

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/calc"
	"github.com/ralph/industrial-edge-middleware/internal/db"
)

// testPlant is a database in a schema of its own on OPENEDGE_TEST_DSN, with
// organization 1 and its tags 1–3, and a write path that counts.
type testPlant struct {
	db     *sql.DB
	mu     sync.Mutex
	values map[int]float64
	writes map[int]int
}

func newTestPlant(t *testing.T) *testPlant {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("sequences_test_%d", time.Now().UnixNano())
	if _, err = admin.ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(ctx, `DROP SCHEMA `+schema+` CASCADE`)
		_ = admin.Close()
	})
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	conn, err := sql.Open("postgres", dsn+sep+"search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(10)
	t.Cleanup(func() { _ = conn.Close() })
	for _, q := range []string{
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT)`,
		`CREATE TABLE users (id SERIAL PRIMARY KEY, username TEXT)`,
		`CREATE TABLE organization_modules (org_id INT, module_key TEXT, enabled BOOLEAN)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, alias TEXT)`,
		`INSERT INTO organizations (name) VALUES ('plant')`,
		`INSERT INTO tags (alias) VALUES ('damper'), ('feedback'), ('freeze')`,
	} {
		if _, err = conn.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	db.MigrateSequences(ctx, conn)
	db.MigrateSequences(ctx, conn) // idempotent
	return &testPlant{db: conn, values: map[int]float64{}, writes: map[int]int{}}
}

func (p *testPlant) engine(id string) *Engine {
	e := New(p.db, Hooks{
		Write: func(_ context.Context, _, tag int, v float64, _, _ string) error {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.writes[tag]++
			p.values[tag] = v
			return nil
		},
		Values: func(id int) (calc.Sample, bool) {
			p.mu.Lock()
			defer p.mu.Unlock()
			v, ok := p.values[id]
			return calc.Sample{V: v}, ok
		},
	})
	e.ID = id
	return e
}

func (p *testPlant) count(tag int) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.writes[tag]
}

// Several engines (core-api replicas) tick at once: a step's writes and an
// interlock's safe value are written once.
func TestWritesExactlyOnceAcrossEngines(t *testing.T) {
	p := newTestPlant(t)
	ctx := context.Background()
	engines := []*Engine{p.engine("a"), p.engine("b"), p.engine("c")}
	e := engines[0]
	s, in := p.define(t, e)
	run, err := e.Start(ctx, 1, s.ID, nil, "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.Start(ctx, 1, s.ID, nil, "test"); err != ErrBusy {
		t.Fatalf("a second run of a one-at-a-time sequence: %v", err)
	}
	tickAll(ctx, engines, 5)
	if n := p.count(1); n != 1 {
		t.Fatalf("the step's write was sent %d times", n)
	}
	// Frost: the interlock trips once, whoever evaluates it.
	p.mu.Lock()
	p.values[3] = 2
	p.mu.Unlock()
	tickAll(ctx, engines, 5)
	if n := p.count(1); n != 2 || p.values[1] != 0 {
		t.Fatalf("the safe value: %d writes in all, value %v", n, p.values[1])
	}
	p.checkTripped(t, e, in.ID)
	p.checkTakeover(t, e, run.ID)
}

func (p *testPlant) define(t *testing.T, e *Engine) (*Sequence, *Interlock) {
	t.Helper()
	ctx := context.Background()
	s := &Sequence{OrgID: 1, Name: "open", Enabled: true, Steps: []Step{
		{Name: "open damper", Writes: []StepWrite{{TagID: 1, Value: 1}}, WaitUntil: "t2 == 1"},
	}}
	if err := s.Normalize(); err != nil {
		t.Fatal(err)
	}
	if _, err := e.SaveSequence(ctx, s, nil); err != nil {
		t.Fatal(err)
	}
	in := &Interlock{OrgID: 1, Name: "freeze", TargetTagID: 1, SafeValue: 0, Enabled: true, Latching: true,
		Trips: []Condition{{Name: "frost", Expression: "t3 < 5"}}}
	if err := in.Normalize(); err != nil {
		t.Fatal(err)
	}
	if _, err := e.SaveInterlock(ctx, in, nil); err != nil {
		t.Fatal(err)
	}
	p.values[3] = 20
	return s, in
}

func tickAll(ctx context.Context, engines []*Engine, rounds int) {
	var wg sync.WaitGroup
	for _, en := range engines {
		wg.Add(1)
		go func(en *Engine) {
			defer wg.Done()
			for i := 0; i < rounds; i++ {
				en.Tick(ctx)
			}
		}(en)
	}
	wg.Wait()
}

func (p *testPlant) checkTripped(t *testing.T, e *Engine, id int) {
	t.Helper()
	ctx := context.Background()
	v, err := e.GetInterlock(ctx, 1, id)
	if err != nil || v.State.Status != StatusTripped || !v.State.SafeWritten {
		t.Fatalf("interlock state: %+v %v", v.State, err)
	}
	// The permissive check refuses opening the damper while tripped.
	err = e.Check(ctx, 1, 1.0, "test")
	if b, ok := err.(*BlockedError); !ok || b.Condition != "frost" {
		t.Fatalf("a tripped interlock: %v", err)
	}
	if err = e.Check(ctx, 1, false, "test"); err != nil {
		t.Fatalf("the safe value was refused: %v", err)
	}
}

// The run's owner stops: its heartbeat goes stale; another engine takes the
// run over and, by default, holds it.
func (p *testPlant) checkTakeover(t *testing.T, e *Engine, runID int64) {
	t.Helper()
	ctx := context.Background()
	var owner string
	err := p.db.QueryRowContext(ctx, `SELECT owner FROM sequence_runs WHERE id = $1`, runID).Scan(&owner)
	if err != nil || owner == "" {
		t.Fatalf("owner: %q %v", owner, err)
	}
	if _, err = p.db.ExecContext(ctx, `UPDATE sequence_engines SET heartbeat_at = NOW() - interval '1 minute' WHERE id = $1`, owner); err != nil {
		t.Fatal(err)
	}
	other := p.engine("d")
	other.Tick(ctx)
	r, err := e.GetRun(ctx, 1, runID)
	if err != nil || r.Status != RunHeld || r.Owner != "d" {
		t.Fatalf("takeover: %+v %v", r, err)
	}
	if _, err = other.Command(ctx, 1, runID, CmdAbort, nil); err != nil {
		t.Fatal(err)
	}
	lg, err := e.RunLog(ctx, 1, runID)
	if err != nil || len(lg) < 4 {
		t.Fatalf("run log: %v %v", lg, err)
	}
}
