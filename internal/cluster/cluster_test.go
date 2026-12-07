package cluster

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestSingle(t *testing.T) {
	n := &Node{}
	if r, err := n.Role(context.Background()); r != Single || err != nil || n.Enabled() {
		t.Errorf("%s %v", r, err)
	}
}

// Two servers on one database: one holds the lock and is active; when it
// lets go (or dies: its session ends), the other takes over.
func TestSharedElection(t *testing.T) {
	db1, db2 := testDB(t), testDB(t)
	ctx := context.Background()
	a := &Node{DB: db1, Mode: "shared", Name: "a"}
	b := &Node{DB: db2, Mode: "shared", Name: "b"}
	defer a.Release()
	defer b.Release()
	if r, err := a.Role(ctx); r != Active || err != nil {
		t.Fatalf("a: %s %v", r, err)
	}
	if r, err := b.Role(ctx); r != Standby || err != nil {
		t.Fatalf("b: %s %v", r, err)
	}
	if r, _ := a.Role(ctx); r != Active {
		t.Fatalf("a lost the lock it holds: %s", r)
	}
	// a's server dies: its session ends (as when its host goes down and
	// the connection drops).
	var pid int
	a.mu.Lock()
	_ = a.lock.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&pid)
	a.mu.Unlock()
	if _, err := db2.ExecContext(ctx, `SELECT pg_terminate_backend($1)`, pid); err != nil {
		t.Fatal(err)
	}
	// The backend takes a moment to exit; b asks again, as it does every
	// few seconds.
	var r string
	for i := 0; i < 40; i++ {
		if r, _ = b.Role(ctx); r == Active {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if r != Active {
		t.Fatalf("b did not take over: %s", r)
	}
	if r, _ := a.Role(ctx); r != Standby {
		t.Errorf("a back: %s, want standby while b holds it", r)
	}
	// A clean switchover: b lets go, a takes it.
	b.Release()
	if r, _ := a.Role(ctx); r != Active {
		t.Errorf("after b's release a is %s", r)
	}
}

// On a primary database the server is active; Status says so.
func TestReplicaOnPrimary(t *testing.T) {
	db := testDB(t)
	n := &Node{DB: db, Mode: "replica", Name: "p"}
	st := n.Status(context.Background())
	if st.Role != Active || st.InRecovery || st.Error != "" {
		t.Errorf("%+v", st)
	}
}

// A process that follows its server's role (engine-historian) sees it from
// the lock its driver-manager holds, without taking anything: neither server
// changes role because of it.
func TestObserveShared(t *testing.T) {
	db1, db2, db3 := testDB(t), testDB(t), testDB(t)
	ctx := context.Background()
	a := &Node{DB: db1, Mode: "shared", Name: "obs-a"}
	b := &Node{DB: db2, Mode: "shared", Name: "obs-b"}
	defer a.Release()
	defer b.Release()
	oa := &Node{DB: db3, Mode: "shared", Name: "obs-a"}
	ob := &Node{DB: db3, Mode: "shared", Name: "obs-b"}
	if r, err := ob.Observe(ctx); r != Standby || err != nil {
		t.Fatalf("nothing held: %s %v", r, err)
	}
	if r, _ := a.Role(ctx); r != Active {
		t.Fatalf("a: %s", r)
	}
	if r, _ := oa.Observe(ctx); r != Active {
		t.Fatalf("a's observer: %s", r)
	}
	if r, _ := ob.Observe(ctx); r != Standby {
		t.Fatalf("b's observer: %s", r)
	}
	if r, _ := b.Role(ctx); r != Standby {
		t.Fatalf("observing took the lock away from a: b is %s", r)
	}
	a.Release()
	if r, _ := b.Role(ctx); r != Active {
		t.Fatalf("b after a let go: %s", r)
	}
	if r, _ := ob.Observe(ctx); r != Active {
		t.Fatalf("b's observer after the switchover: %s", r)
	}
	if r, _ := (&Node{}).Observe(ctx); r != Single {
		t.Fatalf("single: %s", r)
	}
}

// core-api's /api/system/ha (Status) observes the role: asked before its
// server's driver-manager has taken the lock, it must not take it itself —
// that made the driver-manager of its own server a standby.
func TestStatusSharedTakesNothing(t *testing.T) {
	db1, db2 := testDB(t), testDB(t)
	ctx := context.Background()
	api := &Node{DB: db1, Mode: "shared", Name: "status-a"}
	dm := &Node{DB: db2, Mode: "shared", Name: "status-a"}
	defer api.Release()
	defer dm.Release()
	if st := api.Status(ctx); st.Role != Standby || st.Error != "" {
		t.Fatalf("nobody holds the lock: %+v", st)
	}
	if r, _ := dm.Role(ctx); r != Active {
		t.Fatalf("the status call took the lock: driver-manager is %s", r)
	}
	if st := api.Status(ctx); st.Role != Active {
		t.Errorf("driver-manager holds it for this server: %+v", st)
	}
}
