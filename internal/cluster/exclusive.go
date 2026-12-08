package cluster

import (
	"context"
	"database/sql"
)

// jobClass is the first key of the advisory locks the periodic jobs take
// (the two-key form: apart from the active server's lock, a single key).
const jobClass = 0x0E10B

// Exclusive runs fn only if no other server sharing the database is
// running the job of that name right now, and answers whether it ran. It
// is for the periodic jobs (reminders and escalations, labor entries
// stopped at the end of the shift, the work orders of maintenance plans,
// the stops written to the OEE loss tree): every core-api runs their
// tickers — several behind a balancer, or both servers of a pair while
// they switch over — and each tick must be done by one of them. The lock
// is a session advisory lock on a connection of its own, held while fn
// runs and released when it returns or when the server dies (its session
// ends). Each job's own updates stay idempotent: a tick that comes back
// later finds the work done.
func Exclusive(ctx context.Context, db *sql.DB, name string, fn func(context.Context)) (bool, error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = conn.Close() }()
	var got bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1, hashtext($2))`, jobClass, name).Scan(&got); err != nil {
		return false, err
	}
	if !got {
		return false, nil
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1, hashtext($2))`, jobClass, name)
	}()
	fn(ctx)
	return true, nil
}
