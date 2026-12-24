package backup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"filippo.io/age"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
)

// Engine makes and restores backups. One operation at a time: in this process
// (the Job the page follows) and, through an advisory lock, on every server
// that uses the same database.
type Engine struct {
	DB   *sql.DB // the application's pool
	Conn Conn    // the same database, for pg_dump, psql and the maintenance
	Dir  string  // where the files are
	Node string  // this server's name in an HA pair, empty otherwise

	// Active says whether this server is the one that works (HA). The
	// schedule runs only there.
	Active func() bool
	// Notify tells the operator, on the notification channels (Italian).
	Notify func(severity, text string)
	// Migrate brings a restored database to this release's schema.
	Migrate func(ctx context.Context, c Conn) error
	// Restored is called once a restored database is live, to make the
	// services notice.
	Restored func()
	// Now is the clock (tests).
	Now func() time.Time

	base context.Context // ends with the process

	mu  sync.Mutex
	job *Job
	// The key that opens the newest encrypted backup of this process, for its
	// restore test (throwaway in encryption.go).
	verifyName string
	verifyIDs  []age.Identity
}

// Kinds of operation, as stored in backup_runs.
const (
	KindScheduled = "scheduled"
	KindManual    = "manual"
	KindTest      = "test"
	KindRestore   = "restore"
)

// How an operation ended.
const (
	StatusRunning = "running"
	StatusOK      = "ok"
	StatusWarning = "warning" // done, with something to look at
	StatusFailed  = "failed"
	StatusSkipped = "skipped" // a restore test this server has no room or time for
)

// Job is an operation under way, or the last one, as the API gives it.
type Job struct {
	ID          int64      `json:"id"`
	Kind        string     `json:"kind"`
	Status      string     `json:"status"`
	Phase       string     `json:"phase,omitempty"`
	Percent     int        `json:"percent"`
	StartedAt   time.Time  `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
	Filename    string     `json:"filename,omitempty"`
	SizeBytes   int64      `json:"size_bytes,omitempty"`
	Message     string     `json:"message,omitempty"`
	Report      *Report    `json:"report,omitempty"`
	Node        string     `json:"node,omitempty"`
	RequestedBy string     `json:"requested_by,omitempty"`

	done chan struct{}
}

// ErrBusy is a second operation while one is running.
var ErrBusy = errors.New("another backup or restore is running")

// ErrNoBackup is a name the folder does not have.
var ErrNoBackup = errors.New("no such backup")

// Limits after which an operation is given up: a tool waiting for something
// that never comes must not keep every later backup from running.
const (
	backupLimit  = 12 * time.Hour
	testLimit    = 4 * time.Hour
	restoreLimit = 48 * time.Hour
)

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Engine) baseCtx() context.Context {
	if e.base != nil {
		return e.base
	}
	return context.Background()
}

func (e *Engine) active() bool { return e.Active == nil || e.Active() }

func (e *Engine) notify(severity, text string) {
	if e.Notify != nil {
		e.Notify(severity, text)
	}
}

// Current is the operation under way, or the last one of this process.
func (e *Engine) Current() *Job {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.job == nil {
		return nil
	}
	c := *e.job
	return &c
}

func (e *Engine) update(fn func(j *Job)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	fn(e.job)
}

func (e *Engine) progress(phase string, pct int) {
	e.update(func(j *Job) { j.Phase, j.Percent = phase, pct })
}

// lockName is taken in the maintenance database: advisory locks belong to a
// database, and a restore replaces the live one while it holds this.
func (e *Engine) lockName() string { return "backup:" + e.Conn.Database }

// begin starts work in the background, or says ErrBusy. The returned channel
// is closed when it is over.
func (e *Engine) begin(j *Job, limit time.Duration, work func(ctx context.Context) error) (*Job, <-chan struct{}, error) {
	e.mu.Lock()
	if e.job != nil && e.job.Status == StatusRunning {
		e.mu.Unlock()
		return nil, nil, ErrBusy
	}
	prev := e.job
	j.Status, j.StartedAt, j.Node, j.done = StatusRunning, e.now(), e.Node, make(chan struct{})
	e.job = j
	e.mu.Unlock()

	giveUp := func(err error) (*Job, <-chan struct{}, error) {
		e.mu.Lock()
		e.job = prev
		e.mu.Unlock()
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(e.baseCtx(), limit)
	admin, err := e.Conn.open(maintenanceDB)
	if err != nil {
		cancel()
		return giveUp(err)
	}
	started := make(chan error, 1)
	go func() {
		defer cancel()
		defer func() { _ = admin.Close() }()
		got, err := cluster.Exclusive(ctx, admin, e.lockName(), func(ctx context.Context) {
			id, ierr := e.insertRun(ctx, j)
			if ierr != nil {
				started <- fmt.Errorf("the database does not accept the operation: %w", ierr)
				return
			}
			e.update(func(j *Job) { j.ID = id })
			started <- nil
			e.carryOut(ctx, work)
		})
		switch {
		case err != nil:
			started <- err
		case !got:
			started <- ErrBusy
		}
	}()
	if err := <-started; err != nil {
		return giveUp(err)
	}
	return e.Current(), j.done, nil
}

// carryOut runs work and records how it ended.
func (e *Engine) carryOut(ctx context.Context, work func(ctx context.Context) error) {
	var err error
	func() {
		defer func() {
			// A bug here must not take the plant's API down with it.
			if r := recover(); r != nil {
				err = fmt.Errorf("internal error: %v", r)
			}
		}()
		err = work(ctx)
	}()
	if err != nil && e.baseCtx().Err() != nil {
		err = fmt.Errorf("%w: the server was stopped", errInterrupted)
	} else if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("given up after the time limit (%w)", err)
	}
	now := e.now()
	var done chan struct{}
	e.update(func(j *Job) {
		j.FinishedAt = &now
		var skip *skipped
		switch {
		case errors.As(err, &skip):
			j.Status, j.Message = StatusSkipped, skip.reason
		case err != nil:
			j.Status, j.Message = StatusFailed, err.Error()
		case j.Status == StatusRunning:
			j.Status = StatusOK
		}
		if err == nil {
			j.Phase, j.Percent = "", 100
		}
		done = j.done
	})
	j := e.Current()
	e.finishRun(context.WithoutCancel(ctx), j)
	e.logEnd(j)
	e.observe(context.WithoutCancel(ctx))
	close(done)
	if j.Kind == KindRestore && j.Status != StatusFailed && e.Restored != nil {
		e.Restored()
	}
}

// skipped ends an operation that was not worth starting, or finishing.
type skipped struct{ reason string }

func (s *skipped) Error() string { return s.reason }

var errInterrupted = errors.New("interrupted")

func (e *Engine) logEnd(j *Job) {
	log.Printf("[BACKUP] %s %s: %s %s (%s)", j.Kind, j.Status, j.Filename, j.Message, j.FinishedAt.Sub(j.StartedAt).Round(time.Second))
	details := map[string]any{"kind": j.Kind, "status": j.Status, "filename": j.Filename, "requested_by": j.RequestedBy}
	if j.SizeBytes > 0 {
		details["size_bytes"] = j.SizeBytes
	}
	if j.Message != "" {
		details["message"] = j.Message
	}
	action := map[string]string{KindTest: "backup_restore_test", KindRestore: "backup_restore"}[j.Kind]
	if action == "" {
		action = "backup"
	}
	audit.LogSystem(e.DB, "backup", audit.Entry{Action: action, Success: j.Status == StatusOK || j.Status == StatusWarning, Details: details})
}

// Backup makes a backup now. The channel closes when it is over; Current says
// how.
func (e *Engine) Backup(kind, by string) (*Job, <-chan struct{}, error) {
	s, err := LoadSettings(e.baseCtx(), e.DB)
	if err != nil {
		return nil, nil, err
	}
	return e.begin(&Job{Kind: kind, RequestedBy: by}, backupLimit, func(ctx context.Context) error {
		_, err := e.backup(ctx, &s, kind)
		return err
	})
}

// backup writes one file, catalogs it, copies it off site and removes what is
// too old: in this order, so that nothing is deleted before its successor is
// safe.
func (e *Engine) backup(ctx context.Context, s *Settings, kind string) (*made, error) {
	e.CleanPartials()
	m, err := e.dump(ctx, s, e.progress)
	if err != nil {
		return nil, err
	}
	e.update(func(j *Job) { j.Filename, j.SizeBytes = m.Name, m.Size })
	if m.Encrypted {
		e.mu.Lock()
		e.verifyName, e.verifyIDs = m.Name, m.verify
		e.mu.Unlock()
	}
	if err := e.catalog(ctx, m, kind); err != nil {
		// The file is there and good: the next listing finds it.
		log.Printf("[BACKUP] recording %s: %v", m.Name, err)
	}
	var problems []string
	if s.S3.Enabled {
		if err := e.copyOffSite(ctx, s); err != nil {
			problems = append(problems, "the copy to the S3 storage failed: "+err.Error())
		}
	}
	e.progress(PhaseCleanup, 0)
	if err := e.applyRetention(ctx, s.RetentionDays, m.Name); err != nil {
		problems = append(problems, "removing the old backups failed: "+err.Error())
	}
	if w := e.lowSpace(m.Size); w != "" {
		problems = append(problems, w)
	}
	if len(problems) > 0 {
		e.update(func(j *Job) {
			j.Status = StatusWarning
			for i, p := range problems {
				if i > 0 {
					j.Message += "; "
				}
				j.Message += p
			}
		})
	}
	return m, nil
}

// lowSpace says when the next backups will not fit any more, while there is
// still time to do something.
func (e *Engine) lowSpace(size int64) string {
	free, err := FreeBytes(e.Dir)
	if err != nil || size <= 0 {
		return ""
	}
	if n := int64(free-min(free, minFree)) / size; n < headroom {
		return fmt.Sprintf("the backup folder is filling up: %s free, room for %d more backups", HumanBytes(free), n)
	}
	return ""
}

// Source says which backup to restore: one of the three.
type Source struct {
	File   string // in the backup folder
	Upload string // path of a file just uploaded, removed when it is over
	Name   string // of the uploaded file, as it was on the administrator's computer
	Remote string // in the S3 storage
}

// Restore replaces the live database with a backup's. identity is the age
// private key of an encrypted one; it stays in memory and is forgotten at the
// end. Everything that can be refused at once is refused before returning.
func (e *Engine) Restore(src Source, identity, by string) (*Job, <-chan struct{}, error) {
	ids, err := parseIdentity(identity)
	if err != nil {
		return nil, nil, err
	}
	var path, name string
	var from *remote
	switch {
	case src.Upload != "":
		path, name = src.Upload, src.Name
	case src.File != "":
		if path, err = resolve(e.Dir, src.File); err != nil {
			return nil, nil, err
		}
		if _, err := os.Stat(path); err != nil {
			return nil, nil, ErrNoBackup
		}
		name = src.File
	default:
		if _, err := resolve(e.Dir, src.Remote); err != nil {
			return nil, nil, err
		}
		s, err := LoadSettings(e.baseCtx(), e.DB)
		if err != nil {
			return nil, nil, err
		}
		if from, err = newRemote(&s.S3); err != nil {
			return nil, nil, err
		}
		name, path = src.Remote, filepath.Join(e.Dir, "."+src.Remote+".download"+extPartial)
	}
	if from == nil {
		// What the first bytes tell is told at once: a mistyped key costs a
		// second, not another upload.
		o, err := openBackup(path, ids, nil)
		if err != nil {
			return nil, nil, err
		}
		_ = o.Close()
	}
	return e.begin(&Job{Kind: KindRestore, Filename: name, RequestedBy: by}, restoreLimit, func(ctx context.Context) error {
		if src.File == "" {
			defer func() { _ = os.Remove(path) }()
		}
		if from != nil {
			e.progress("download", 0)
			if err := from.download(ctx, name, path, func(p int) { e.progress("download", p) }); err != nil {
				return fmt.Errorf("fetching the backup from the S3 storage: %w", err)
			}
		}
		return e.restore(ctx, path, name, ids)
	})
}

func (e *Engine) restore(ctx context.Context, path, name string, ids []age.Identity) error {
	rep, err := e.load(ctx, &target{
		path: path, ids: ids, name: e.dbName(restoreInfix, e.now().In(Location())),
		databaseBytes: e.sizeOfSource(ctx, name), progress: e.progress,
	})
	e.update(func(j *Job) { j.Report = rep })
	if err != nil {
		return err
	}
	e.progress(PhaseSwap, 0)
	prev := e.dbName(beforeInfix, e.now().In(Location()))
	down, err := e.swap(ctx, rep.RestoredDB, prev)
	if err != nil {
		if admin, aerr := e.Conn.open(maintenanceDB); aerr == nil {
			e.drop(context.WithoutCancel(ctx), admin, rep.RestoredDB)
			_ = admin.Close()
		}
		return err
	}
	// The restored database is live: what follows is tidying up, and its
	// failures are warnings.
	ctx = context.WithoutCancel(ctx)
	rep.Previous, rep.Downtime = prev, down.Seconds()
	e.progress(PhaseCleanup, 0)
	e.settle(ctx, rep)
	// This operation was recorded in the database that is no longer live.
	j := e.Current()
	j.Report = rep
	// The dump was taken while its own backup ran, and says so: that one ended
	// well, or there would be no file.
	if _, err = e.DB.ExecContext(ctx, `UPDATE backup_runs SET status = 'ok', finished_at = started_at, filename = $1, size_bytes = NULLIF($2, 0)
		WHERE status = 'running' AND kind IN ('scheduled', 'manual')`, name, j.SizeBytes); err != nil {
		log.Printf("[BACKUP] recording the backup this database came from: %v", err)
	}
	id, err := e.insertRun(ctx, j)
	if err != nil {
		rep.Warnings = append(rep.Warnings, "the restore could not be recorded in the restored database: "+err.Error())
	}
	e.update(func(j *Job) {
		j.ID, j.Report = id, rep
		if len(rep.Warnings) > 0 {
			j.Status, j.Message = StatusWarning, rep.Warnings[0]
		}
	})
	return nil
}

// settle finishes what the swap leaves: the application's pool, TimescaleDB's
// jobs, the older previous databases, the catalog.
func (e *Engine) settle(ctx context.Context, rep *Report) {
	// Every connection of the pool is dead: closed here, or each of the next
	// requests would find one.
	e.DB.SetMaxIdleConns(0)
	e.DB.SetMaxIdleConns(10)
	if err := e.Conn.inDatabase(ctx, e.Conn.Database, func(d *sql.DB) error { setWorkers(ctx, d, true); return nil }); err != nil {
		rep.Warnings = append(rep.Warnings, "TimescaleDB's background jobs were not started: restart the postgres container ("+err.Error()+")")
	}
	admin, err := e.Conn.open(maintenanceDB)
	if err == nil {
		// One step back is kept, not the whole history of steps.
		var olds []Previous
		if olds, err = e.previous(ctx, admin); err == nil {
			for _, p := range olds {
				if p.Name != rep.Previous {
					e.drop(ctx, admin, p.Name)
				}
			}
		}
		_ = admin.Close()
	}
	if err != nil {
		rep.Warnings = append(rep.Warnings, "the older previous databases were not removed: "+err.Error())
	}
	if err := e.Reconcile(ctx); err != nil {
		log.Printf("[BACKUP] updating the catalog after the restore: %v", err)
	}
}

// Test restores the newest backup into a database of its own, checks it and
// drops it: the only proof that a backup can be restored, and the measure of
// how long it takes. When the newest one is encrypted and this process did not
// make it, nobody here can open it: a new one is made and tested.
func (e *Engine) Test(by string) (*Job, <-chan struct{}, error) {
	s, err := LoadSettings(e.baseCtx(), e.DB)
	if err != nil {
		return nil, nil, err
	}
	return e.begin(&Job{Kind: KindTest, RequestedBy: by}, testLimit, func(ctx context.Context) error {
		err := e.test(ctx, &s)
		if err != nil && errors.Is(err, ErrNoSpace) {
			return &skipped{reason: err.Error()}
		}
		if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return &skipped{reason: fmt.Sprintf("restoring this database takes more than %.0f hours: run the test by hand on another machine", testLimit.Hours())}
		}
		return err
	})
}

func (e *Engine) test(ctx context.Context, s *Settings) error {
	name, ids := e.testable(ctx)
	if name == "" {
		m, err := e.backup(ctx, s, KindManual)
		if err != nil {
			return fmt.Errorf("making the backup to test: %w", err)
		}
		// Its warnings are the backup's, not the test's.
		e.update(func(j *Job) { j.Status, j.Message = StatusRunning, "" })
		name, ids = m.Name, m.verify
	}
	path := filepath.Join(e.Dir, name)
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	e.update(func(j *Job) { j.Filename, j.SizeBytes = name, st.Size() })
	rep, err := e.load(ctx, &target{
		path: path, ids: ids, test: true, name: e.dbName(testInfix, e.now().In(Location())),
		databaseBytes: e.sizeOfSource(ctx, name), progress: e.progress,
	})
	e.update(func(j *Job) { j.Report = rep })
	if err != nil {
		return err
	}
	e.progress(PhaseCleanup, 0)
	admin, err := e.Conn.open(maintenanceDB)
	if err != nil {
		return err
	}
	defer func() { _ = admin.Close() }()
	e.drop(ctx, admin, rep.RestoredDB)
	_, err = e.DB.ExecContext(ctx, `UPDATE backup_catalog SET tested_at = $2 WHERE filename = $1`, name, e.now())
	return err
}

func marshal(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("null")
	}
	return b
}
