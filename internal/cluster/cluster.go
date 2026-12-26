// Package cluster says whether this OpenEdge server is the active one of
// an active/standby pair, and how the pair stands.
//
// Two modes (OPENEDGE_HA_MODE):
//
//	replica  each server has its own Postgres; the standby's is a streaming
//	         replica of the active's. The active server is the one whose
//	         database is the primary: promoting the standby's database
//	         (a failover) makes it the active server, and nothing else has
//	         to be told.
//	shared   both servers use one database (a managed or clustered
//	         Postgres behind one address). The active server is the one
//	         holding a session advisory lock; when it dies its session ends,
//	         the lock is released, and the standby takes it.
//
// Unset, the server is a single node and always active.
//
// Only the active server runs drivers (driver-manager asks before every
// sync): two servers polling the same PLCs would double every write.
package cluster

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"sync"
	"time"

	database "github.com/ralph/industrial-edge-middleware/internal/db"
)

// Roles.
const (
	Single  = "single"
	Active  = "active"
	Standby = "standby"
)

// lockKey is the advisory lock the active server holds in shared mode.
const lockKey int64 = 0x0E_C1_A5_7E

// Node is this server in the pair.
type Node struct {
	DB   *sql.DB
	Mode string // "", "replica" or "shared"
	Name string
	// Peer is the other server's database (replica mode, optional): when
	// both are primaries, the one promoted later (a higher timeline) is the
	// active one and this one steps down. That is the server that comes
	// back after a failover with its old database still a primary: without
	// the check two servers would drive the plant.
	Peer *sql.DB

	mu   sync.Mutex
	lock *sql.Conn // shared mode: the session holding the lock
}

// FromEnv reads OPENEDGE_HA_MODE, OPENEDGE_NODE_NAME (the host name by
// default) and OPENEDGE_HA_PEER_DSN (the other server's database).
func FromEnv(db *sql.DB) *Node {
	name := strings.TrimSpace(os.Getenv("OPENEDGE_NODE_NAME"))
	if name == "" {
		name, _ = os.Hostname()
	}
	n := &Node{DB: db, Mode: strings.ToLower(strings.TrimSpace(os.Getenv("OPENEDGE_HA_MODE"))), Name: name}
	if dsn := strings.TrimSpace(os.Getenv("OPENEDGE_HA_PEER_DSN")); dsn != "" && n.Mode == "replica" {
		if peer, err := database.Open(dsn); err == nil {
			peer.SetMaxOpenConns(2)
			peer.SetConnMaxLifetime(time.Minute)
			n.Peer = peer
		}
	}
	return n
}

// Enabled reports whether the server is one of a pair.
func (n *Node) Enabled() bool { return n.Mode == "replica" || n.Mode == "shared" }

// Role says what this server is now. An error (the database unreachable)
// comes with Standby: a server that cannot see its database must not drive
// the plant.
func (n *Node) Role(ctx context.Context) (string, error) {
	switch n.Mode {
	case "replica":
		var recovery bool
		if err := n.DB.QueryRowContext(ctx, `SELECT pg_is_in_recovery()`).Scan(&recovery); err != nil {
			return Standby, err
		}
		if recovery {
			return Standby, nil
		}
		if n.Peer != nil && n.supersededByPeer(ctx) {
			return Standby, nil
		}
		return Active, nil
	case "shared":
		return n.sharedRole(ctx)
	}
	return Single, nil
}

// timelineQuery is the timeline of the WAL being written: it goes up by one
// at every promotion, at once (pg_control's waits for a checkpoint).
const timelineQuery = `SELECT ('x' || substr(pg_walfile_name(pg_current_wal_lsn()), 1, 8))::bit(32)::int`

// supersededByPeer: the peer's database is a primary too, promoted after
// ours. An unreachable peer says nothing (the usual case after a failover:
// it is the one that died).
func (n *Node) supersededByPeer(ctx context.Context) bool {
	pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var peerRecovery bool
	if err := n.Peer.QueryRowContext(pctx, `SELECT pg_is_in_recovery()`).Scan(&peerRecovery); err != nil || peerRecovery {
		return false
	}
	var ours, theirs int
	if err := n.DB.QueryRowContext(ctx, timelineQuery).Scan(&ours); err != nil {
		return false
	}
	if err := n.Peer.QueryRowContext(pctx, timelineQuery).Scan(&theirs); err != nil {
		return false
	}
	return theirs > ours
}

func (n *Node) sharedRole(ctx context.Context) (string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.lock != nil {
		// Still ours while the session lives.
		if err := n.lock.PingContext(ctx); err == nil {
			var held bool
			if err := n.lock.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks
				WHERE locktype = 'advisory' AND pid = pg_backend_pid() AND granted
				AND ((classid::bigint << 32) | objid::bigint) = $1)`, lockKey).Scan(&held); err == nil && held {
				return Active, nil
			}
		}
		_ = n.lock.Close()
		n.lock = nil
	}
	conn, err := n.DB.Conn(ctx)
	if err != nil {
		return Standby, err
	}
	var got bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, lockKey).Scan(&got); err != nil {
		_ = conn.Close()
		return Standby, err
	}
	if !got {
		_ = conn.Close()
		return Standby, nil
	}
	// The session says whose lock it is, for the processes of this server
	// that only observe the role (Observe).
	_, _ = conn.ExecContext(ctx, `SELECT set_config('application_name', $1, false)`, holderName(n.Name))
	n.lock = conn
	return Active, nil
}

// holderName is the application_name of the session holding the lock for
// the server named name.
func holderName(name string) string { return "openedge-active:" + name }

// Observe says what this server is, taking nothing: in shared mode it reads
// whether the lock is held by this server's session (OPENEDGE_NODE_NAME)
// instead of trying to take it. For a process that must follow the role of
// its server — not compete with driver-manager for it: a second process
// taking the lock would make its own server's driver-manager a standby.
func (n *Node) Observe(ctx context.Context) (string, error) {
	if n.Mode != "shared" {
		return n.Role(ctx)
	}
	var held bool
	err := n.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks l JOIN pg_stat_activity a ON a.pid = l.pid
		WHERE l.locktype = 'advisory' AND l.granted AND ((l.classid::bigint << 32) | l.objid::bigint) = $1
		AND a.application_name = $2)`, lockKey, holderName(n.Name)).Scan(&held)
	if err != nil {
		return Standby, err
	}
	if held {
		return Active, nil
	}
	return Standby, nil
}

// Release gives the lock up (shared mode), for a clean switchover.
func (n *Node) Release() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.lock != nil {
		_, _ = n.lock.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, lockKey)
		_ = n.lock.Close()
		n.lock = nil
	}
}

// Replica is a standby streaming from this server's database.
type Replica struct {
	Address string   `json:"address"`
	State   string   `json:"state"`
	Sync    string   `json:"sync_state"`
	LagS    *float64 `json:"replay_lag_s"`
}

// Status is how the pair stands, from this server.
type Status struct {
	Mode       string    `json:"mode"`
	Node       string    `json:"node"`
	Role       string    `json:"role"`
	InRecovery bool      `json:"db_in_recovery"`
	LagS       *float64  `json:"replication_lag_s,omitempty"` // standby: how far its database is behind
	Replicas   []Replica `json:"replicas,omitempty"`          // active (replica mode): who streams from it
	Error      string    `json:"error,omitempty"`
}

// Status reads the role and the replication's state. The role is
// observed (Observe), never taken: Status is asked by core-api, and a
// core-api taking shared mode's lock would make its own server's
// driver-manager a standby — every driver stopped by a page load.
func (n *Node) Status(ctx context.Context) Status {
	st := Status{Mode: n.Mode, Node: n.Name}
	if st.Mode == "" {
		st.Mode = "single"
	}
	role, err := n.Observe(ctx)
	st.Role = role
	if err != nil {
		st.Error = err.Error()
		return st
	}
	_ = n.DB.QueryRowContext(ctx, `SELECT pg_is_in_recovery()`).Scan(&st.InRecovery)
	if st.InRecovery {
		var lag sql.NullFloat64
		if n.DB.QueryRowContext(ctx, `SELECT EXTRACT(EPOCH FROM now() - pg_last_xact_replay_timestamp())`).Scan(&lag) == nil && lag.Valid {
			st.LagS = &lag.Float64
		}
		return st
	}
	rows, err := n.DB.QueryContext(ctx, `SELECT COALESCE(client_addr::text, application_name), state, sync_state,
		EXTRACT(EPOCH FROM replay_lag) FROM pg_stat_replication`)
	if err != nil {
		return st
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var r Replica
		var lag sql.NullFloat64
		if rows.Scan(&r.Address, &r.State, &r.Sync, &lag) == nil {
			if lag.Valid {
				v := lag.Float64
				r.LagS = &v
			}
			st.Replicas = append(st.Replicas, r)
		}
	}
	return st
}

// Watch calls onChange whenever the role changes, checking every interval,
// until ctx ends. The first role is reported too.
func (n *Node) Watch(ctx context.Context, interval time.Duration, onChange func(role string, err error)) {
	n.watch(ctx, interval, n.Role, onChange)
}

// WatchObserved is Watch with Observe: it follows the role, taking nothing.
func (n *Node) WatchObserved(ctx context.Context, interval time.Duration, onChange func(role string, err error)) {
	n.watch(ctx, interval, n.Observe, onChange)
}

func (n *Node) watch(ctx context.Context, interval time.Duration, roleOf func(context.Context) (string, error),
	onChange func(role string, err error)) {
	last := ""
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		cctx, cancel := context.WithTimeout(ctx, interval)
		role, err := roleOf(cctx)
		cancel()
		if role != last {
			onChange(role, err)
			last = role
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
