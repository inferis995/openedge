package backup

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

const (
	tick = time.Minute
	// startDelay is left to a server that has just started (after a power cut the
	// whole plant starts with it) before a missed backup is made up for.
	startDelay = 5 * time.Minute
	// A restore test runs only between these hours, on the server's clock.
	nightFrom, nightTo = 0, 6
)

// retryAfter is how long after a failed scheduled backup it is tried again:
// a full disk somebody is emptying, a database that was restarting. Then the
// next one on the schedule.
var retryAfter = []time.Duration{30 * time.Minute, 2 * time.Hour}

// attempt is a scheduled backup that was started.
type attempt struct {
	at time.Time
	ok bool
}

// nextBackup says when the next scheduled backup is due; in the past, it is
// due now. last are the latest attempts, the newest first. A backup missed
// because the server was off is due as soon as it is back: the time is counted
// from the last attempt, not from now.
func nextBackup(s *Settings, last []attempt, loc *time.Location) (time.Time, error) {
	c, err := reports.ParseCron(s.Schedule)
	if err != nil {
		return time.Time{}, err
	}
	if len(last) == 0 || s.ChangedAt.After(last[0].at) {
		return nextRun(c, s.ChangedAt, loc), nil
	}
	next := nextRun(c, last[0].at, loc)
	failed := 0
	for failed < len(last) && !last[failed].ok && last[failed].at.After(s.ChangedAt) {
		failed++
	}
	if failed > 0 && failed <= len(retryAfter) {
		if again := last[0].at.Add(retryAfter[failed-1]); again.Before(next) {
			return again, nil
		}
	}
	return next, nil
}

// nextRun is the schedule's next time after a given one. reports.Cron leaves out
// a time that does not exist, 02:00 on the night the clocks go forward: a report
// can wait for the next day, a weekly backup would wait another week. It is made
// at the first minute there is.
func nextRun(c *reports.Cron, after time.Time, loc *time.Location) time.Time {
	next := c.Next(after, loc)
	for t := after; ; {
		_, change := t.In(loc).ZoneBounds()
		if change.IsZero() || !change.Before(next) {
			return next
		}
		before := change.Add(-time.Minute)
		_, was := before.In(loc).Zone()
		_, is := change.In(loc).Zone()
		if is > was {
			// As if the clocks had not moved.
			lost := c.Next(before, time.FixedZone("", was))
			if lost.Before(change.Add(time.Duration(is-was) * time.Second)) {
				return change
			}
		}
		t = change
	}
}

// testDue says whether a restore test should run now. backup is when the next
// backup is due: with one coming tonight, the test waits for it and tests that
// one.
func testDue(every string, now, lastTest, backup time.Time, lastOK bool) bool {
	period := map[string]time.Duration{TestWeekly: 7 * 24 * time.Hour, TestMonthly: 30 * 24 * time.Hour}[every]
	if period == 0 || now.Hour() < nightFrom || now.Hour() >= nightTo {
		return false
	}
	if !lastOK {
		// Failed, or no room for it: again tomorrow, with a newer backup.
		period = 24 * time.Hour
	}
	// Half a day of slack, or each test would slip to the following night.
	if !lastTest.IsZero() && now.Sub(lastTest) < period-12*time.Hour {
		return false
	}
	morning := time.Date(now.Year(), now.Month(), now.Day(), nightTo, 0, 0, 0, now.Location())
	return !backup.Before(morning)
}

// Start runs the schedule until ctx ends, which also stops an operation under
// way.
func (e *Engine) Start(ctx context.Context) {
	e.base = ctx
	started := e.now()
	go func() {
		if err := e.CheckFolder(); err != nil {
			// Said now, not at three in the morning.
			log.Printf("[BACKUP] WARNING: %s is NOT WRITABLE (%v): every backup will fail until it is", e.Dir, err)
			e.notify("critical", fmt.Sprintf("Cartella dei backup %s non scrivibile: %v. Finché non si risolve, questa installazione non ha copie di sicurezza.", e.Dir, err))
		}
		e.closeInterrupted(ctx)
		e.observe(ctx)
		t := time.NewTicker(tick)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			e.followRestore(ctx)
			e.closeInterrupted(ctx)
			if e.now().Sub(started) >= startDelay {
				e.tick(ctx)
			}
			e.observe(ctx)
		}
	}()
}

// closeInterrupted looks for what an operation stopped half way left: its line
// among the runs, which would pass for a good backup, and the copy a restore was
// loading, which is as large as the database. At the start and every minute: the
// process that died may be the other server's, and the lock may be taken now.
func (e *Engine) closeInterrupted(ctx context.Context) {
	if !e.active() || e.running() {
		return
	}
	var left bool
	if err := e.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM backup_runs WHERE status = 'running')`).Scan(&left); err != nil {
		log.Printf("[BACKUP] looking for interrupted operations: %v", err)
		return
	}
	if e.tidied && !left {
		return
	}
	lock, err := e.Conn.open(maintenanceDB) // one connection, and the lock keeps it
	if err != nil {
		return
	}
	defer func() { _ = lock.Close() }()
	admin, err := e.Conn.open(maintenanceDB)
	if err != nil {
		return
	}
	defer func() { _ = admin.Close() }()
	_, err = cluster.Exclusive(ctx, lock, e.lockName(), func(ctx context.Context) {
		if err := e.failInterrupted(ctx); err != nil {
			log.Printf("[BACKUP] closing the interrupted operations: %v", err)
			return
		}
		if err := e.dropLeftovers(ctx, admin); err != nil {
			log.Printf("[BACKUP] removing what an interrupted restore left: %v", err)
			return
		}
		e.tidied = true
	})
	if err != nil {
		log.Printf("[BACKUP] looking for interrupted operations: %v", err)
	}
}

// followRestore makes the other server of an HA pair notice a restore. The new
// names of the databases reach it with the replication, but no open connection
// moves with them: its services would go on in the previous database, and write
// there from the day this server becomes the active one. Closed, they connect
// again by name; core-api starts again, as it does where the restore ran.
func (e *Engine) followRestore(ctx context.Context) {
	if e.Node == "" || e.running() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	admin, err := e.Conn.open(maintenanceDB)
	if err != nil {
		return
	}
	defer func() { _ = admin.Close() }()
	var n int
	if err := admin.QueryRowContext(ctx, `SELECT count(pg_terminate_backend(pid)) FROM pg_stat_activity WHERE starts_with(datname, $1)`,
		e.dbPrefix(beforeInfix)).Scan(&n); err != nil {
		log.Printf("[BACKUP] looking for connections to the previous database: %v", err)
		return
	}
	if n == 0 {
		return
	}
	log.Printf("[BACKUP] the database was restored on the other server: %d connections to the previous one closed", n)
	if e.Restored != nil {
		e.Restored()
	}
}

// tick does what is due, if anything. The settings are read every time: a
// change on the page needs no restart.
func (e *Engine) tick(ctx context.Context) {
	if !e.active() || e.running() {
		return
	}
	s, err := LoadSettings(ctx, e.DB)
	if err != nil {
		log.Printf("[BACKUP] %v", err)
		return
	}
	if !s.Enabled {
		return
	}
	last, err := e.attempts(ctx)
	if err != nil {
		log.Printf("[BACKUP] reading the last runs: %v", err)
		return
	}
	next, err := nextBackup(&s, last, Location())
	if err != nil {
		log.Printf("[BACKUP] the schedule cannot be read: %v", err)
		return
	}
	now := e.now().In(Location())
	if !next.IsZero() && !now.Before(next) {
		e.scheduled(ctx, last)
		return
	}
	test, err := e.lastRun(ctx, `kind = 'test'`)
	if err != nil {
		log.Printf("[BACKUP] reading the last restore test: %v", err)
		return
	}
	var at time.Time
	ok := true
	if test != nil {
		at, ok = test.StartedAt, test.Status == StatusOK || test.Status == StatusWarning
	}
	if testDue(s.Test, now, at, next, ok) {
		e.scheduledTest(ctx, ok)
	}
}

func (e *Engine) running() bool {
	j := e.Current()
	return j != nil && j.Status == StatusRunning
}

// attempts are the latest scheduled backups, the newest first. Those dated in
// the future (the clock was wrong that day) would postpone the next one until
// then, and do not count.
func (e *Engine) attempts(ctx context.Context) ([]attempt, error) {
	rows, err := e.DB.QueryContext(ctx, `SELECT started_at, status IN ('ok', 'warning', 'running') FROM backup_runs
		WHERE kind = 'scheduled' AND started_at < NOW() + INTERVAL '1 hour' ORDER BY started_at DESC LIMIT 4`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []attempt
	for rows.Next() {
		var a attempt
		if err := rows.Scan(&a.at, &a.ok); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (e *Engine) scheduled(ctx context.Context, last []attempt) {
	_, done, err := e.Backup(KindScheduled, "")
	if err != nil {
		log.Printf("[BACKUP] the scheduled backup did not start: %v", err)
		return
	}
	select {
	case <-done:
	case <-ctx.Done():
		return
	}
	j := e.Current()
	before := len(last) == 0 || last[0].ok
	switch j.Status {
	case StatusFailed:
		// Once per night: the retries of a backup that already failed say
		// nothing new.
		if before || j.StartedAt.Sub(last[0].at) > retryAfter[len(retryAfter)-1]+time.Hour {
			e.notify("critical", fmt.Sprintf("Backup automatico FALLITO: %s. Finché non riesce, l'ultimo backup buono è quello precedente.", j.Message))
		}
	case StatusWarning:
		e.notify("warning", fmt.Sprintf("Backup automatico riuscito (%s), ma con un problema: %s", j.Filename, j.Message))
	default:
		if !before {
			e.notify("info", fmt.Sprintf("Backup automatico di nuovo riuscito: %s (%s).", j.Filename, HumanBytes(uint64(j.SizeBytes))))
		}
	}
}

func (e *Engine) scheduledTest(ctx context.Context, before bool) {
	_, done, err := e.Test("")
	if err != nil {
		log.Printf("[BACKUP] the restore test did not start: %v", err)
		return
	}
	select {
	case <-done:
	case <-ctx.Done():
		return
	}
	j := e.Current()
	switch {
	case j.Status == StatusFailed:
		e.notify("critical", fmt.Sprintf("Prova di ripristino FALLITA: il backup %s non si ripristina: %s", j.Filename, j.Message))
	case j.Status == StatusSkipped && before:
		e.notify("warning", "Prova di ripristino del backup non eseguita: "+j.Message)
	case !before && j.Status != StatusSkipped:
		e.notify("info", fmt.Sprintf("Prova di ripristino riuscita: %s ripristinato in %s.", j.Filename, time.Duration(j.Report.Seconds*float64(time.Second)).Round(time.Second)))
	}
}

// The state of the backups for Prometheus (monitoring/alert.rules.yml). It is
// read from the database, so it survives a restart of the server.
var (
	metricEnabled = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "openedge_backup_enabled", Help: "1 when automatic backups are on.",
	})
	metricSuccess = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "openedge_backup_last_success_timestamp_seconds", Help: "When the last backup made by core-api was verified. 0: never.",
	})
	metricFailed = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "openedge_backup_last_run_failed", Help: "1 when the last backup failed.",
	})
	metricInterval = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "openedge_backup_interval_seconds", Help: "The longest time between two backups on the configured schedule.",
	})
	metricNotCopied = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "openedge_backup_offsite_missing", Help: "Backups of the last 7 days that are not in the off-site storage. 0 when it is not configured.",
	})
	metricTestAt = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "openedge_backup_restore_test_last_success_timestamp_seconds", Help: "When a backup was last restored successfully in a test. 0: never.",
	})
	metricTestInterval = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "openedge_backup_restore_test_interval_seconds", Help: "How often a backup is restored in a test. 0: never.",
	})
	metricTestSeconds = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "openedge_backup_restore_test_duration_seconds", Help: "How long the last successful restore test took.",
	})
)

// observe brings the metrics up to date. What cannot be read stays as it was.
func (e *Engine) observe(ctx context.Context) {
	if s, err := LoadSettings(ctx, e.DB); err == nil {
		metricEnabled.Set(b2f(s.Enabled))
		metricInterval.Set(longestWait(s.Schedule, e.now(), Location()).Seconds())
		metricTestInterval.Set(testInterval(s.Test).Seconds())
		var missing float64
		if s.S3.Enabled {
			err = e.DB.QueryRowContext(ctx, `SELECT count(*) FROM backup_catalog
				WHERE deleted_at IS NULL AND s3_key IS NULL AND node = $1 AND created_at > $2`, e.Node, e.now().Add(-catchUp)).Scan(&missing)
		}
		if err == nil {
			metricNotCopied.Set(missing)
		}
	}
	last, err := e.lastRun(ctx, `kind IN ('scheduled', 'manual')`)
	if err == nil && last != nil {
		metricFailed.Set(b2f(last.Status == StatusFailed))
	}
	good, err := e.lastRun(ctx, `kind IN ('scheduled', 'manual') AND status IN ('ok', 'warning')`)
	if err == nil && good != nil && good.FinishedAt != nil {
		metricSuccess.Set(float64(good.FinishedAt.Unix()))
	}
	test, err := e.lastRun(ctx, `kind = 'test' AND status IN ('ok', 'warning')`)
	if err == nil && test != nil && test.FinishedAt != nil {
		metricTestAt.Set(float64(test.FinishedAt.Unix()))
		if test.Report != nil {
			metricTestSeconds.Set(test.Report.Seconds)
		}
	}
}

// testInterval is the longest wait between two restore tests, 0 when they are
// off.
func testInterval(every string) time.Duration {
	switch every {
	case TestWeekly:
		return 7 * 24 * time.Hour
	case TestMonthly:
		return 31 * 24 * time.Hour
	}
	return 0
}

// longestWait is the longest gap of a schedule over the coming month: a day
// for every night, three for the nights of the working week.
func longestWait(schedule string, now time.Time, loc *time.Location) time.Duration {
	c, err := reports.ParseCron(schedule)
	if err != nil {
		return 0
	}
	var longest time.Duration
	at := nextRun(c, now, loc)
	for end := now.AddDate(0, 0, 35); !at.IsZero(); {
		next := nextRun(c, at, loc)
		if next.IsZero() {
			break
		}
		longest = max(longest, next.Sub(at))
		if at = next; at.After(end) {
			break
		}
	}
	return longest
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// Overview is the state of the backups, for the page.
type Overview struct {
	Enabled      bool       `json:"enabled"`
	Schedule     string     `json:"schedule"`
	TimeZone     string     `json:"timezone"`
	NextRun      *time.Time `json:"next_run"`
	Active       bool       `json:"active"` // false on the standby of an HA pair
	Encrypted    bool       `json:"encrypted"`
	OffSite      bool       `json:"offsite"`
	TestSchedule string     `json:"test_schedule"`
	Job          *Job       `json:"job"`          // under way, or the last one of this process
	LastBackup   *Job       `json:"last_backup"`  // however it ended
	LastSuccess  *Job       `json:"last_success"` // that made a good file
	LastTest     *Job       `json:"last_test"`
	LastRestore  *Job       `json:"last_restore"`
	Previous     []Previous `json:"previous_databases"`
	FreeBytes    uint64     `json:"free_bytes"`
	Writable     bool       `json:"writable"`
}

// Overview reads the state of the backups.
func (e *Engine) Overview(ctx context.Context) (*Overview, error) {
	o := &Overview{Job: e.Current(), TimeZone: Location().String(), Active: e.active(), Writable: true, Previous: []Previous{}}
	if o.Job != nil && o.Job.Status == StatusRunning && o.Job.Phase == PhaseSwap {
		// The database is changing under our feet: the job is all there is to
		// say.
		return o, nil
	}
	s, err := LoadSettings(ctx, e.DB)
	if err != nil {
		return nil, err
	}
	o.Enabled, o.Schedule, o.TestSchedule = s.Enabled, s.Schedule, s.Test
	o.Encrypted, o.OffSite = s.AgeRecipient != "", s.S3.Enabled
	last, err := e.attempts(ctx)
	if err != nil {
		return nil, err
	}
	if s.Enabled {
		if next, nerr := nextBackup(&s, last, Location()); nerr == nil && !next.IsZero() {
			o.NextRun = &next
		}
	}
	for _, q := range []struct {
		to    **Job
		where string
	}{
		{&o.LastBackup, `kind IN ('scheduled', 'manual')`},
		{&o.LastSuccess, `kind IN ('scheduled', 'manual') AND status IN ('ok', 'warning')`},
		{&o.LastTest, `kind = 'test'`},
		{&o.LastRestore, `kind = 'restore'`},
	} {
		if *q.to, err = e.lastRun(ctx, q.where); err != nil {
			return nil, err
		}
	}
	if p, err := e.PreviousDatabases(ctx); err == nil {
		o.Previous = p
	}
	if free, err := FreeBytes(e.Dir); err == nil {
		o.FreeBytes = free
	}
	o.Writable = e.CheckFolder() == nil
	return o, nil
}
