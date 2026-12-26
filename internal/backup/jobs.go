package backup

import (
	"context"
	"log"
	"time"
)

// dumpApp is the name pg_dump's connection has on the server.
const dumpApp = "openedge-backup-dump"

// giveWayEvery is the longest the plant waits behind a job that got in the way.
const giveWayEvery = 2 * time.Second

// putOffJobs moves the jobs that are about to start to when the dump may be
// over, again and again until it is. The new time is not in the dump, and if
// this process dies they run a few minutes later. '-infinity' is a job that is
// running.
const putOffJobs = `SELECT alter_job(job_id, next_start => NOW() + INTERVAL '10 minutes') FROM timescaledb_information.jobs
	WHERE proc_name IN ('policy_retention', 'policy_compression') AND scheduled
	AND next_start > '-infinity' AND next_start < NOW() + INTERVAL '5 minutes'`

// cancelWaiting ends what waits for the dump and is only maintenance: the jobs
// that were running already, and core-api's own cleanup of the history. Both
// come back later by themselves. (The cancellation is in the list of columns:
// among the conditions it could be tried first, on everybody.)
const cancelWaiting = `SELECT COALESCE(NULLIF(w.application_name, ''), 'cleanup of the history'), pg_cancel_backend(w.pid) FROM pg_stat_activity w
	WHERE w.datname = current_database() AND w.wait_event_type = 'Lock'
	AND (w.backend_type <> 'client backend' OR w.query ~* '^\s*SELECT\s+drop_chunks\s*\(')
	AND EXISTS (SELECT 1 FROM pg_stat_activity d WHERE d.datname = w.datname AND d.application_name = $1
		AND d.pid = ANY (pg_blocking_pids(w.pid)))`

// giveWay keeps the maintenance of the history from stopping the plant while a
// dump runs. Dropping a chunk needs its table, and tags it refers to, for the
// job alone; pg_dump reads both until its end; and whoever wants to read tags
// queues behind the job: every page, and every new value of the history. The
// returned function ends it.
func (e *Engine) giveWay(ctx context.Context) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		d, err := e.Conn.open(e.Conn.Database)
		if err != nil {
			log.Printf("[BACKUP] watching the jobs of TimescaleDB: %v", err)
			return
		}
		defer func() { _ = d.Close() }()
		var timescale bool
		if err := d.QueryRowContext(ctx, `SELECT to_regclass('timescaledb_information.jobs') IS NOT NULL`).Scan(&timescale); err != nil || !timescale {
			return
		}
		t := time.NewTicker(giveWayEvery)
		defer t.Stop()
		said := map[string]bool{}
		complain := func(err error) {
			if err != nil && ctx.Err() == nil && !said[err.Error()] {
				said[err.Error()] = true
				log.Printf("[BACKUP] watching the jobs of TimescaleDB: %v", err)
			}
		}
		for {
			_, err := d.ExecContext(ctx, putOffJobs)
			complain(err)
			rows, err := d.QueryContext(ctx, cancelWaiting, dumpApp)
			complain(err)
			if err == nil {
				for rows.Next() {
					var name string
					var ended bool
					if rows.Scan(&name, &ended) == nil && ended {
						log.Printf("[BACKUP] %s stopped: it waited for the backup, and everybody else for it. It runs again later", name)
					}
				}
				complain(rows.Err())
				_ = rows.Close()
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	return func() { cancel(); <-done }
}
