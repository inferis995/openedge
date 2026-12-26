package forecast

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"time"

	"github.com/lib/pq"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

var (
	metricRunSeconds = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "openedge_forecast_run_seconds",
		Help:    "Duration of one forecast run (one batch of due tags).",
		Buckets: prometheus.ExponentialBuckets(0.05, 2, 12),
	})
	metricResults = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "openedge_forecast_results_total",
		Help: "Tag forecasts written, by status and engine.",
	}, []string{"status", "engine"})
	metricEngineErrors = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "openedge_forecast_engine_errors_total",
		Help: "Batches an engine failed to forecast.",
	}, []string{"engine"})
)

// advisoryLockKey keeps two core-api replicas from forecasting the same tags.
const advisoryLockKey = 0x0E_F0_2E_CA

// outlooksLockKey does the same for the outlooks.
const outlooksLockKey = advisoryLockKey + 1

// Runner forecasts the tags that are due, in batches, and stores the result in
// tag_forecasts. One runs inside core-api.
type Runner struct {
	DB *sql.DB
	// Hist tells for how long a state was on and what a counter counted.
	Hist    *history.Store
	Engines []Forecaster
	// Tick is how often due tags are looked for.
	Tick time.Duration
	// Batch is the most tags forecast in one run.
	Batch int
	// Now is the clock (tests).
	Now func() time.Time
	// OnRisk, when set, is told of every predicted alarm that has just become
	// likely or almost certain (see RiskNotice).
	OnRisk func(RiskNotice)
	// Outlooks answers the questions people ask weeks ahead, and the ones other
	// modules' data ask by themselves; OnOutlook, when set, is told of the
	// answers that deserve a notification (see OutlookNotice).
	Outlooks  *Outlooks
	OnOutlook func(OutlookNotice)
	lastAuto  time.Time
}

// AutomaticEvery is how often the automatic predictions are worked out again.
const AutomaticEvery = 30 * time.Minute

// NewRunner returns a runner with the statistical engine and, when url is not
// empty, the model served there.
func NewRunner(db *sql.DB, url string) *Runner {
	engines := []Forecaster{Statistical{}}
	if url != "" {
		engines = append(engines, NewRemote(url, "", 2*time.Minute))
	}
	return &Runner{DB: db, Hist: history.New(db), Engines: engines, Tick: time.Minute, Batch: 200, Now: time.Now, Outlooks: &Outlooks{DB: db}}
}

// Start runs until ctx is done.
func (r *Runner) Start(ctx context.Context) {
	names := make([]string, len(r.Engines))
	for i, e := range r.Engines {
		names[i] = e.Name()
	}
	log.Printf("[FORECAST] runner started (engines: %v, every %s)", names, r.Tick)
	t := time.NewTicker(r.Tick)
	defer t.Stop()
	for {
		if n, err := r.RunDue(ctx); err != nil {
			log.Printf("[FORECAST] run failed: %v", err)
		} else if n > 0 {
			log.Printf("[FORECAST] %d tags forecast", n)
		}
		logOutlooks("outlooks", r.RunOutlooks(ctx))
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// RunDue forecasts up to Batch tags whose turn has come. It does nothing (and
// returns 0) when another replica holds the lock.
func (r *Runner) RunDue(ctx context.Context) (n int, err error) {
	err = r.alone(ctx, advisoryLockKey, func() error {
		tags, dueErr := r.dueTags(ctx, nil)
		if dueErr != nil {
			return dueErr
		}
		tags = r.skipUnchanged(ctx, tags)
		n = len(tags)
		return r.forecast(ctx, tags)
	})
	return n, err
}

// alone runs f unless another replica is running it: then it does nothing.
func (r *Runner) alone(ctx context.Context, key int64, f func() error) error {
	conn, err := r.DB.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	var got bool
	if err = conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, key).Scan(&got); err != nil {
		return err
	}
	if !got {
		return nil
	}
	defer func() {
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, key)
	}()
	return f()
}

// RunOutlooks answers the questions that are due and, every AutomaticEvery,
// works out the automatic predictions.
func (r *Runner) RunOutlooks(ctx context.Context) error {
	if r.Outlooks == nil {
		return nil
	}
	return r.alone(ctx, outlooksLockKey, func() error {
		off := modules.OrgsWithout(ctx, r.DB, modules.Forecast)
		notices, err := r.Outlooks.RunDue(ctx, off)
		for i := range notices {
			r.tell(&notices[i])
		}
		if now := r.Now(); now.Sub(r.lastAuto) >= AutomaticEvery {
			r.lastAuto = now
			err = errors.Join(err, r.Outlooks.RunAutomatic(ctx, off))
		}
		return err
	})
}

// tell hands a notice over; a channel that fails must not stop the runner.
func (r *Runner) tell(n *OutlookNotice) {
	if r.OnOutlook == nil {
		return
	}
	defer func() {
		if p := recover(); p != nil {
			log.Printf("[FORECAST] outlook notice: %v", p)
		}
	}()
	r.OnOutlook(*n)
}

// skipUnchanged drops the due tags that have no reading newer than the one
// their forecast was made from, and puts them back in the queue. A data
// logger that delivers every 8 hours otherwise had the same data judged again
// every hour on a window that kept shifting into the empty hours since its
// last frame — and its verdict flipped with nothing new to go on. The forecast
// made when the data arrived stands until more data does.
//
// Only reliable and unreliable forecasts are kept like this: learning, error
// and disabled ones run on their own schedule. A profile or machine change
// clears data_until, so it is always forecast again. So is a state, which is
// stored when it changes and goes on in the meantime, and a total whose period
// is over.
func (r *Runner) skipUnchanged(ctx context.Context, tags []tagRow) []tagRow {
	if len(tags) == 0 {
		return tags
	}
	ids := make([]int, 0, len(tags))
	for _, t := range tags {
		if !t.isBool {
			ids = append(ids, t.id)
		}
	}
	rows, err := r.DB.QueryContext(ctx, `
		SELECT f.tag_id FROM tag_forecasts f
		WHERE f.tag_id = ANY($1) AND f.status IN ('ok', 'unreliable')
		  AND f.details ? 'data_until' AND f.details->>'data_until' IS NOT NULL
		  AND NOT EXISTS (SELECT 1 FROM tag_history h
		                  WHERE h.tag_id = f.tag_id AND h.time > (f.details->>'data_until')::timestamptz)
		  AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements(f.periods) p WHERE (p->>'end')::timestamptz <= $2)`,
		pq.Array(ids), r.Now())
	if err != nil {
		return tags // cannot tell: forecast them all, as before
	}
	same := map[int]bool{}
	var skipped []int64
	for rows.Next() {
		var id int
		if rows.Scan(&id) == nil {
			same[id] = true
			skipped = append(skipped, int64(id))
		}
	}
	_ = rows.Close()
	if len(skipped) == 0 {
		return tags
	}
	// Back in the queue on the usual cadence for its step.
	if _, err := r.DB.ExecContext(ctx, `
		UPDATE tag_forecasts
		SET next_run_at = $2::timestamptz + make_interval(secs => LEAST(GREATEST(4 * step_seconds, 900), 21600))
		WHERE tag_id = ANY($1)`, pq.Array(skipped), r.Now()); err != nil {
		log.Printf("[FORECAST] reschedule unchanged: %v", err)
	}
	out := tags[:0]
	for _, t := range tags {
		if !same[t.id] {
			out = append(out, t)
		}
	}
	return out
}

// RunTags forecasts the given tags now, due or not.
func (r *Runner) RunTags(ctx context.Context, ids []int) error {
	tags, err := r.dueTags(ctx, ids)
	if err != nil {
		return err
	}
	return r.forecast(ctx, tags)
}

type tagRow struct {
	id, gateway, area, site, org int
	isBool                       bool
	alias                        string
}

func (r *Runner) dueTags(ctx context.Context, ids []int) ([]tagRow, error) {
	q := `
		SELECT t.id, t.data_type = 'BOOL', t.gateway_id, g.area_id, a.site_id, s.org_id, COALESCE(t.alias, '')
		FROM tags t
		JOIN gateways g ON g.id = t.gateway_id
		JOIN areas    a ON a.id = g.area_id
		JOIN sites    s ON s.id = a.site_id
		LEFT JOIN tag_forecasts f ON f.tag_id = t.id
		WHERE t.historize = TRUE AND t.data_type IN ('INT', 'DINT', 'REAL', 'BOOL')`
	var args []any
	if ids != nil {
		q += ` AND t.id = ANY($1) ORDER BY t.id`
		args = append(args, pq.Array(ids))
	} else {
		q += ` AND (f.tag_id IS NULL OR f.next_run_at <= $2)
		ORDER BY f.next_run_at NULLS FIRST, t.id LIMIT $1`
		args = append(args, r.Batch, r.Now())
	}
	rows, err := r.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("due tags: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []tagRow
	for rows.Next() {
		var t tagRow
		if err := rows.Scan(&t.id, &t.isBool, &t.gateway, &t.area, &t.site, &t.org, &t.alias); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r *Runner) forecast(ctx context.Context, tags []tagRow) error {
	if len(tags) == 0 {
		return nil
	}
	start := time.Now()
	defer func() { metricRunSeconds.Observe(time.Since(start).Seconds()) }()

	profiles, err := LoadProfiles(ctx, r.DB, orgsOf(tags))
	if err != nil {
		return err
	}
	// Organizations that switched the forecast module off: nothing is
	// computed for them (internal/modules).
	off := modules.OrgsWithout(ctx, r.DB, modules.Forecast)
	now := r.Now()
	ids := make([]int, len(tags))
	for i, t := range tags {
		ids[i] = t.id
	}
	states := r.stateTags(ctx, ids)
	cals := r.calendars(ctx, orgsOf(tags), now)
	jobs := make([]Job, 0, len(tags))
	for _, t := range tags {
		eff := profiles.Effective(t.org, t.site, t.area, t.gateway, t.id)
		if off[t.org] {
			eff.Enabled = false
		}
		j := Job{TagID: t.id, IsBool: t.isBool, Settings: eff, Calendar: cals[t.org]}
		if eff.Enabled {
			s, err := r.history(ctx, &t, eff, now)
			if err != nil {
				log.Printf("[FORECAST] tag %d: history: %v", t.id, err)
			}
			if st, ok := states[t.id]; ok && len(s.Values) > 0 {
				// Its machine says when it runs: learn from running time only.
				if state, serr := r.dutyAt(ctx, st, s.Step, len(s.Values), now); serr == nil {
					MaskStopped(&s, state)
					j.StateTagID = st
				}
			}
			j.Series = s
		}
		jobs = append(jobs, j)
	}
	rules := r.thresholds(ctx, ids)
	prev := r.previousForecasts(ctx, ids)
	results := Run(ctx, jobs, r.Engines)
	// Machines: their members forecast together, when an engine can, and kept
	// per member only where that did better.
	for _, e := range r.Engines {
		if je, ok := e.(JointForecaster); ok {
			if groups := r.machineGroups(ctx, tags); len(groups) > 0 {
				RunJoint(ctx, je, groups, jobs, results)
			}
		}
	}
	var notices []RiskNotice
	for i := range results {
		t := tags[i]
		p := prev[t.id]
		assess(&results[i], &jobs[i], rules[t.id], &p)
		results[i].Periods = r.periods(ctx, &results[i], &jobs[i], now)
		notices = append(notices, newNotices(t.org, t.id, t.alias, results[i].Risks, prev[t.id].risks)...)
	}
	for _, e := range r.Engines {
		for k := range results {
			if _, failed := results[k].Errors[e.Name()]; failed {
				metricEngineErrors.WithLabelValues(e.Name()).Inc()
				break
			}
		}
	}
	for i := range results {
		res := &results[i]
		if err := r.store(ctx, res, jobs[i].Series.Step, now); err != nil {
			log.Printf("[FORECAST] tag %d: store: %v", res.TagID, err)
			continue
		}
		metricResults.WithLabelValues(res.Status, res.Engine).Inc()
	}
	r.notify(notices)
	return nil
}

func orgsOf(tags []tagRow) []int {
	seen := map[int]bool{}
	var out []int
	for _, t := range tags {
		if !seen[t.org] {
			seen[t.org] = true
			out = append(out, t.org)
		}
	}
	return out
}

// history reads a tag's past at the step its measurements call for, from the
// narrowest continuous aggregate that has it, or from the raw table; of a
// state, for how much of each step it was on.
func (r *Runner) history(ctx context.Context, tag *tagRow, eff Effective, now time.Time) (Series, error) {
	var times []time.Time
	rows, err := r.DB.QueryContext(ctx, `
		SELECT time FROM tag_history
		WHERE tag_id = $1 AND value IS NOT NULL
		ORDER BY time DESC LIMIT 200`, tag.id)
	if err != nil {
		return Series{}, err
	}
	for rows.Next() {
		var t time.Time
		if err = rows.Scan(&t); err != nil {
			_ = rows.Close()
			return Series{}, err
		}
		times = append(times, t)
	}
	_ = rows.Close()
	if len(times) == 0 {
		return Series{Step: time.Hour, Start: now}, nil
	}
	step := ChooseStep(times)
	if tag.isBool {
		return r.dutyAt(ctx, tag.id, step, ContextSteps(eff.ContextDays, step), now)
	}
	return r.seriesAt(ctx, tag.id, step, ContextSteps(eff.ContextDays, step), now)
}

// stateRows is how many readings of a state are gone through for a forecast;
// beyond that, the averages of its minutes do.
const stateRows = 50_000

// stateOn are the values of a state that is on, whatever its type.
var stateOn = history.Band{Low: 0.5, High: math.Inf(1)}

// state is the history of a tag read as a state: it lasts until the next
// reading, however long that takes to come.
func (r *Runner) state(ctx context.Context, tagID int, windows []history.Window) ([]history.Bucket, error) {
	tags, _, err := r.Hist.Tags(ctx, history.Caller{}, []int{tagID})
	if err != nil || len(tags) == 0 {
		return nil, err
	}
	tags[0].Line = history.Step
	b, err := r.Hist.TimeInBand(ctx, tags, windows, map[int]history.Band{tagID: stateOn}, stateRows)
	if err != nil {
		return nil, err
	}
	return b[0], nil
}

// dutyAt is for how much of each of n steps ending now a state was on, NaN
// where it is not known.
func (r *Runner) dutyAt(ctx context.Context, tagID int, step time.Duration, n int, now time.Time) (Series, error) {
	end := now.Truncate(step)
	if !end.Equal(now) {
		end = end.Add(step)
	}
	windows := make([]history.Window, n)
	for i := range windows {
		from := end.Add(-time.Duration(n-i) * step)
		windows[i] = history.Window{From: from, To: from.Add(step)}
	}
	b, err := r.state(ctx, tagID, windows)
	if err != nil {
		return Series{}, err
	}
	samples := make([]Sample, 0, n)
	for i := range b {
		if b[i].GoodMs > 0 {
			samples = append(samples, Sample{T: windows[i].From, V: float64(b[i].InMs) / float64(b[i].GoodMs)})
		}
	}
	return Resample(samples, step, now, n), nil
}

// seriesAt reads n steps of a tag's past at the given step, ending now.
func (r *Runner) seriesAt(ctx context.Context, tagID int, step time.Duration, n int, now time.Time) (Series, error) {
	from := now.Add(-time.Duration(n) * step)
	stride := fmt.Sprintf("%d seconds", int(step.Seconds()))

	var table string
	switch {
	case step >= 24*time.Hour:
		table = "tag_history_1d"
	case step >= time.Hour:
		table = "tag_history_1h"
	default:
		table = "tag_history_1m"
	}
	samples, err := r.buckets(ctx, fmt.Sprintf(`
		SELECT date_bin($2::interval, bucket, TIMESTAMPTZ 'epoch') AS b,
		       SUM(avg_value * sample_count) / NULLIF(SUM(sample_count), 0)
		FROM %s
		WHERE tag_id = $1 AND bucket >= $3 AND avg_value IS NOT NULL
		GROUP BY b ORDER BY b`, table), tagID, stride, from)
	if err != nil {
		// No continuous aggregates (plain Postgres): bucket the raw rows.
		samples, err = r.buckets(ctx, `
			SELECT date_bin($2::interval, time, TIMESTAMPTZ 'epoch') AS b, AVG(value)
			FROM tag_history
			WHERE tag_id = $1 AND time >= $3 AND value IS NOT NULL
			GROUP BY b ORDER BY b`, tagID, stride, from)
		if err != nil {
			return Series{}, err
		}
	}
	return Resample(samples, step, now, n), nil
}

func (r *Runner) buckets(ctx context.Context, q string, args ...any) ([]Sample, error) {
	rows, err := r.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Sample
	for rows.Next() {
		var s Sample
		var v sql.NullFloat64
		if err := rows.Scan(&s.T, &v); err != nil {
			return nil, err
		}
		if v.Valid {
			s.V = v.Float64
			out = append(out, s)
		}
	}
	return out, rows.Err()
}

// Refresh is how long until a tag is forecast again, by outcome.
func Refresh(status string, step time.Duration) time.Duration {
	switch status {
	case StatusDisabled:
		return 6 * time.Hour
	case StatusLearning:
		return time.Hour
	case StatusError:
		return 15 * time.Minute
	}
	d := 4 * step
	if d < 15*time.Minute {
		d = 15 * time.Minute
	}
	if d > 6*time.Hour {
		d = 6 * time.Hour
	}
	return d
}

// Quantiles is how a forecast's bands are stored and served.
type Quantiles struct {
	Q10 nullFloats `json:"q10"`
	Q50 nullFloats `json:"q50"`
	Q90 nullFloats `json:"q90"`
}

type details struct {
	Period  int               `json:"period,omitempty"`
	Engines map[string]Score  `json:"engines,omitempty"`
	Errors  map[string]string `json:"errors,omitempty"`
	Model   string            `json:"model,omitempty"`
	// StateTagID: forecast from running time only, as said by this tag.
	StateTagID int `json:"state_tag_id,omitempty"`
	// Stable: reliable as "it stays around where it is" (Result.Stable).
	Stable bool `json:"stable,omitempty"`
	// data_until, the time of the newest reading the forecast had, is added
	// by store's SQL: a run with nothing newer is skipped (skipUnchanged).
}

func (r *Runner) store(ctx context.Context, res *Result, step time.Duration, now time.Time) error {
	d := details{Period: res.Period, Engines: res.Engines, Errors: res.Errors, StateTagID: res.StateTagID, Stable: res.Stable}
	for _, e := range r.Engines {
		if rm, ok := e.(*Remote); ok && res.Engine == rm.Name() {
			d.Model = rm.Model
		}
	}
	detailsJSON, err := json.Marshal(d)
	if err != nil {
		return err
	}
	var (
		startAt         any
		quantiles       any
		skill, coverage any
	)
	if res.Status == StatusOK || res.Status == StatusUnreliable {
		startAt = res.Forecast.Start
		qj, qerr := json.Marshal(Quantiles{Q10: res.Forecast.Q10, Q50: res.Forecast.Q50, Q90: res.Forecast.Q90})
		if qerr != nil {
			return qerr
		}
		quantiles = string(qj)
		if !math.IsNaN(res.Score.Skill) {
			skill = res.Score.Skill
		}
		coverage = res.Score.Coverage
	}
	next := now.Add(Refresh(res.Status, step))
	risks := res.Risks
	if risks == nil {
		risks = []Risk{}
	}
	risksJSON, _ := json.Marshal(risks)
	periods := res.Periods
	if periods == nil {
		periods = []PeriodTotal{}
	}
	periodsJSON, _ := json.Marshal(periods)
	var anomaly any
	if res.Anomaly != nil {
		aj, _ := json.Marshal(res.Anomaly)
		anomaly = string(aj)
	}
	_, err = r.DB.ExecContext(ctx, `
		INSERT INTO tag_forecasts (tag_id, status, reason, kind, engine, step_seconds, start_at,
		                           quantiles, skill, coverage, details, generated_at, next_run_at,
		                           risks, anomaly, periods)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb, $9, $10,
		        $11::jsonb || jsonb_build_object('data_until',
		            (SELECT max(time) FROM tag_history WHERE tag_id = $1 AND time <= $12)),
		        $12, $13, $14::jsonb, $15::jsonb, $16::jsonb)
		ON CONFLICT (tag_id) DO UPDATE SET
			status = EXCLUDED.status, reason = EXCLUDED.reason, kind = EXCLUDED.kind,
			engine = EXCLUDED.engine, step_seconds = EXCLUDED.step_seconds,
			start_at = EXCLUDED.start_at, quantiles = EXCLUDED.quantiles,
			skill = EXCLUDED.skill, coverage = EXCLUDED.coverage, details = EXCLUDED.details,
			generated_at = EXCLUDED.generated_at, next_run_at = EXCLUDED.next_run_at,
			risks = EXCLUDED.risks, anomaly = EXCLUDED.anomaly, periods = EXCLUDED.periods`,
		res.TagID, res.Status, res.Reason, string(res.Kind), res.Engine, int(step.Seconds()),
		startAt, quantiles, skill, coverage, string(detailsJSON), now, next, string(risksJSON), anomaly, string(periodsJSON))
	return err
}
