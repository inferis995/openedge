package backup

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

// A chunk of the history refers to tags: to drop it, a job needs tags for
// itself, and waits for a dump that reads it. Nobody else may wait with it.
func TestDumpDoesNotStopThePlant(t *testing.T) {
	r := newRig(t)
	if !r.timescale {
		t.Skip("this PostgreSQL has no TimescaleDB")
	}
	r.exec(`CREATE TABLE old_history (time TIMESTAMPTZ NOT NULL, tag_id INT NOT NULL REFERENCES tags(id), value DOUBLE PRECISION)`)
	r.exec(`SELECT create_hypertable('old_history', 'time')`)
	r.exec(`INSERT INTO old_history VALUES (NOW(), 1, 1), (NOW() - INTERVAL '400 days', 1, 1)`)

	// core-api's own cleanup of the history, on a connection without limits.
	cleanup := func(t *testing.T) func() {
		return func() {
			d := r.session(t)
			ended := make(chan error, 1)
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				_, err := d.ExecContext(ctx, `SELECT drop_chunks('old_history', older_than => NOW() - INTERVAL '365 days')`)
				ended <- err
			}()
			time.Sleep(300 * time.Millisecond)
			r.readsTags(t)
			if err := <-ended; err == nil {
				t.Error("the chunk was dropped while pg_dump was reading its table: the test shows nothing")
			}
		}
	}
	t.Run("the cleanup of the history", func(t *testing.T) { r.whileDumping(t, cleanup(t)) })
	t.Run("scripts/backup.sh", func(t *testing.T) {
		r.whileDumpingWith(t, func() (func(), error) {
			cmd, out := r.script(t, "backup.sh")
			return func() {
				if err := cmd.Wait(); err != nil {
					t.Errorf("%v\n%s", err, out)
				}
			}, cmd.Start()
		}, cleanup(t))
	})

	// TimescaleDB's own scheduler, when the server has a worker left for it.
	r.exec(`SELECT add_retention_policy('old_history', INTERVAL '365 days', initial_start => NOW() + INTERVAL '1 hour')`)
	const job = `SELECT job_id FROM timescaledb_information.jobs WHERE hypertable_name = 'old_history'`
	if !r.eventually(10*time.Second, `SELECT count(*) > 0 FROM pg_stat_activity WHERE datname = current_database() AND backend_type LIKE 'TimescaleDB%Scheduler'`) {
		t.Log("no background worker left on this server for TimescaleDB's jobs: not tried with one")
		return
	}
	t.Run("a job that is due during the dump", func(t *testing.T) {
		r.exec(`SELECT alter_job((` + job + `), next_start => NOW() + INTERVAL '3 seconds')`)
		runs := r.count(`SELECT total_runs FROM timescaledb_information.job_stats WHERE job_id = (` + job + `)`)
		r.whileDumping(t, func() {
			time.Sleep(6 * time.Second)
			r.readsTags(t)
		})
		// Failed jobs wake somebody up: this one is put off, not made to fail.
		if n := r.count(`SELECT total_runs FROM timescaledb_information.job_stats WHERE job_id = (` + job + `)`); n != runs {
			t.Error("the job started during the dump")
		}
		if n := r.count(`SELECT count(*) FROM timescaledb_information.jobs WHERE job_id = (` + job + `)
			AND next_start BETWEEN NOW() AND NOW() + INTERVAL '10 minutes'`); n != 1 {
			t.Error("the job does not run once the dump is over")
		}
	})
}

// TimescaleDB empties a chunk it compresses with TRUNCATE, which every snapshot
// sees: compressed between the snapshot of the dump and its lock, the chunk was
// in the backup neither as it was nor as it became.
func TestCompressionAtTheStartOfADumpLosesNothing(t *testing.T) {
	for name, dump := range map[string]func(*rig, *testing.T, func()){
		"engine": (*rig).whileDumping,
		"scripts/backup.sh": func(r *rig, t *testing.T, fn func()) {
			r.whileDumpingWith(t, func() (func(), error) {
				cmd, out := r.script(t, "backup.sh")
				return func() {
					if err := cmd.Wait(); err != nil {
						t.Errorf("%v\n%s", err, out)
					}
				}, cmd.Start()
			}, fn)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			if !r.timescale {
				t.Skip("this PostgreSQL has no TimescaleDB")
			}
			history := r.count(`SELECT count(*) FROM tag_history`)
			d := r.session(t)
			// The dump has begun, and waits for a table that comes before the chunks.
			dump(r, t, func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				var n int
				if err := d.QueryRowContext(ctx, `SELECT count(compress_chunk(c, if_not_compressed => true)) FROM show_chunks('tag_history',
					older_than => INTERVAL '3 days', newer_than => INTERVAL '9 days') c`).Scan(&n); err != nil || n == 0 {
					t.Errorf("%d chunks compressed (%v): the test shows nothing", n, err)
				}
			})
			files, err := filepath.Glob(filepath.Join(r.e.Dir, "openedge_*.gz"))
			if err != nil || len(files) != 1 {
				t.Fatalf("backups: %v, %v", files, err)
			}
			if j := r.wait(r.e.Restore(Source{File: filepath.Base(files[0])}, "", "admin")); j.Status != StatusOK {
				t.Fatalf("restore: %+v", j)
			}
			if n := r.count(`SELECT count(*) FROM tag_history`); n != history {
				t.Errorf("the backup has %d values of the history, want %d", n, history)
			}
		})
	}
}

// whileDumping runs fn while pg_dump holds its locks: it waits for a table
// that comes after tags, and which fn leaves alone.
func (r *rig) whileDumping(t *testing.T, fn func()) {
	t.Helper()
	r.whileDumpingWith(t, func() (func(), error) {
		job, done, err := r.e.Backup(KindManual, "")
		return func() {
			if j := r.wait(job, done, nil); j.Status != StatusOK {
				t.Errorf("the backup: %+v", j)
			}
			time.Sleep(time.Second) // the next one gets another name
		}, err
	}, fn)
}

// whileDumpingWith does it with a dump somebody else starts; start gives what
// waits for its end.
func (r *rig) whileDumpingWith(t *testing.T, start func() (func(), error), fn func()) {
	t.Helper()
	ctx := context.Background()
	tx, err := r.session(t).BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `LOCK TABLE audit_logs IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	wait, err := start()
	if err != nil {
		t.Fatal(err)
	}
	if !r.eventually(20*time.Second, `SELECT count(*) > 0 FROM pg_locks l JOIN pg_stat_activity a USING (pid)
		WHERE l.relation = 'tags'::regclass AND l.granted AND a.wait_event_type = 'Lock'`) {
		t.Fatal("pg_dump did not get to the table that stops it")
	}
	fn()
	_ = tx.Rollback()
	wait()
}

func (r *rig) session(t *testing.T) *sql.DB {
	t.Helper()
	d, err := r.e.Conn.open(r.e.Conn.Database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func (r *rig) eventually(within time.Duration, q string) bool {
	r.t.Helper()
	for end := time.Now().Add(within); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		var ok bool
		if err := r.db.QueryRowContext(context.Background(), q).Scan(&ok); err != nil {
			r.t.Fatalf("%.80s: %v", q, err)
		}
		if ok {
			return true
		}
	}
	return false
}

// readsTags is what every page and every new value of the history does.
func (r *rig) readsTags(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	start := time.Now()
	if _, err := r.db.ExecContext(ctx, `SELECT count(*) FROM tags`); err != nil {
		t.Errorf("reading tags during the dump: %v after %s", err, time.Since(start).Round(time.Second))
	}
	t.Logf("reading tags took %s", time.Since(start).Round(10*time.Millisecond))
}
