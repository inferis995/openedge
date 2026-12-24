package selfcheck

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// Keys of what is checked. The diagnostics page translates the part before
// the colon (services/web-ui/src/i18n/locales/*/admin.json, selfcheck_*).
const (
	KeyDatabase      = "database"
	KeyBroker        = "broker"
	KeyRedis         = "redis"
	KeyHistorian     = "historian"
	KeyHistorianLoss = "historian_loss"
	KeyDisk          = "disk"
	KeyBackup        = "backup"
	KeyClock         = "clock"
)

const lookTimeout = 5 * time.Second

// Config is what the checks look at.
type Config struct {
	DB     *sql.DB
	Broker func() bool  // connected to the MQTT broker; nil: not checked
	Redis  func() error // answers a ping; nil: not checked
	// HistorianURL is where engine-historian serves /health and /metrics; ""
	// does not check it.
	HistorianURL string
	// Disks are directories; two on the same disk are one.
	Disks []string
	// Standby says whether this is the server of the pair that waits: its
	// database is read-only and it makes no backup. nil: never.
	Standby func(ctx context.Context) bool
	// Skip are the names of the checks to leave out.
	Skip []string
}

// Checks builds the checks for cfg, for a scan every 30 seconds.
func Checks(cfg *Config) []Check {
	loss := &lossCheck{url: cfg.HistorianURL}
	all := []Check{
		{Name: KeyDatabase, Raise: 3, Clear: 2, Look: cfg.database},
		{Name: KeyDisk, Raise: 2, Clear: 2, Every: time.Minute, Look: cfg.disks},
		{Name: KeyBackup, Raise: 2, Clear: 1, Every: 10 * time.Minute, Look: cfg.backup},
		{Name: KeyClock, Raise: 3, Clear: 1, Every: 10 * time.Minute, Look: clock},
	}
	if cfg.Broker != nil {
		all = append(all, Check{Name: KeyBroker, Raise: 4, Clear: 2, Look: cfg.broker})
	}
	if cfg.Redis != nil {
		all = append(all, Check{Name: KeyRedis, Raise: 4, Clear: 2, Look: cfg.redis})
	}
	if cfg.HistorianURL != "" {
		all = append(all,
			Check{Name: KeyHistorian, Raise: 6, Clear: 2, Look: cfg.historian},
			Check{Name: KeyHistorianLoss, Raise: 1, Clear: 1, Look: loss.look})
	}
	out := all[:0]
	for _, c := range all {
		skip := false
		for _, name := range cfg.Skip {
			skip = skip || strings.EqualFold(strings.TrimSpace(name), c.Name)
		}
		if !skip {
			out = append(out, c)
		}
	}
	return out
}

func (cfg *Config) standby(ctx context.Context) bool {
	return cfg.Standby != nil && cfg.Standby(ctx)
}

func (cfg *Config) database(ctx context.Context, _ Levels) []State {
	ctx, cancel := context.WithTimeout(ctx, lookTimeout)
	defer cancel()
	start := time.Now()
	var one int
	if err := cfg.DB.QueryRowContext(ctx, `SELECT 1`).Scan(&one); err != nil {
		return []State{{Key: KeyDatabase, Level: Critical, Value: short(err),
			Message: "Il database non risponde: nessuno può accedere e i valori dell'impianto non arrivano allo storico (" + short(err) + ")."}}
	}
	return []State{{Key: KeyDatabase, Value: fmt.Sprintf("%d ms", time.Since(start).Milliseconds())}}
}

func (cfg *Config) broker(context.Context, Levels) []State {
	if !cfg.Broker() {
		return []State{{Key: KeyBroker, Level: Critical,
			Message: "Il server non è collegato al broker MQTT: non arrivano valori né allarmi e non partono comandi."}}
	}
	return []State{{Key: KeyBroker}}
}

func (cfg *Config) redis(context.Context, Levels) []State {
	if err := cfg.Redis(); err != nil {
		return []State{{Key: KeyRedis, Level: Critical, Value: short(err),
			Message: "Redis non risponde: i valori in tempo reale mostrati nelle pagine non sono aggiornati (" + short(err) + ")."}}
	}
	return []State{{Key: KeyRedis}}
}

// historian asks engine-historian how it is. What it blames on the database or
// on the broker is not said twice when core-api sees the same thing.
func (cfg *Config) historian(ctx context.Context, levels Levels) []State {
	s := State{Key: KeyHistorian}
	code, body, err := get(ctx, cfg.HistorianURL+"/health")
	switch {
	case err != nil:
		s.Level, s.Value = Critical, short(err)
		s.Message = "Lo storico (engine-historian) non risponde: i valori dell'impianto non vengono salvati (" + s.Value + ")."
	case code != http.StatusOK:
		if levels(KeyDatabase) > OK || levels(KeyBroker) > OK || cfg.standby(ctx) {
			s.Level = Unknown
			return []State{s}
		}
		s.Level, s.Value = Critical, reasons(code, body)
		s.Message = "Lo storico (engine-historian) segnala un guasto: i valori dell'impianto non vengono salvati (" + s.Value + ")."
	}
	return []State{s}
}

// reasons reads why the historian is not well from its answer.
func reasons(code int, body []byte) string {
	var b struct {
		Reasons []string `json:"reasons"`
	}
	if json.Unmarshal(body, &b) == nil && len(b.Reasons) > 0 {
		return strings.Join(b.Reasons, "; ")
	}
	return fmt.Sprintf("HTTP %d", code)
}

// lossCheck sees the values the historian had to throw away: the counter in
// its metrics went up. It stays a problem for ten minutes after the last one.
// Values the database rejects do not count: a tag deleted while its values are
// on the way leaves some.
type lossCheck struct {
	url  string
	seen bool
	last float64 // the counter at the last look
	from float64 // the counter when this loss began
	at   time.Time
}

const lossQuiet = 10 * time.Minute

func (l *lossCheck) look(ctx context.Context, _ Levels) []State {
	s := State{Key: KeyHistorianLoss}
	code, body, err := get(ctx, l.url+"/metrics")
	if err != nil || code != http.StatusOK {
		s.Level = Unknown
		return []State{s}
	}
	return []State{l.judge(sumMetric(body, "openedge_historian_rows_dropped_total", `reason="rejected"`), time.Now())}
}

func (l *lossCheck) judge(total float64, now time.Time) State {
	switch {
	case !l.seen || total < l.last: // the first look, or the historian restarted
		l.seen = true
		l.from = total
		if total < l.last && total > 0 {
			l.from, l.at = 0, now
		}
	case total > l.last:
		if l.at.IsZero() || now.Sub(l.at) > lossQuiet {
			l.from = l.last
		}
		l.at = now
	}
	l.last = total
	s := State{Key: KeyHistorianLoss, Value: "0"}
	if !l.at.IsZero() && now.Sub(l.at) <= lossQuiet {
		s.Level, s.Value = Critical, strconv.FormatFloat(total-l.from, 'f', 0, 64)
		s.Message = "Lo storico sta perdendo valori: " + s.Value + " non salvati finora. Mancheranno dai grafici."
	}
	return s
}

// Free space, in percent: the same thresholds as monitoring/alert.rules.yml.
// A problem is over two points above the one that raised it, or a disk around
// the threshold would say so all day.
const (
	diskWarning  = 15
	diskCritical = 5
	diskMargin   = 2
)

func (cfg *Config) disks(_ context.Context, levels Levels) []State {
	var out []State
	seen := map[uint64]bool{}
	for _, path := range cfg.Disks {
		total, free, ok := diskSpace(path)
		if !ok || total == 0 || seen[total] {
			continue // not mounted, or the disk of a path already looked at
		}
		seen[total] = true
		key := KeyDisk + ":" + path
		out = append(out, diskState(key, path, total, free, levels(key)))
	}
	return out
}

func diskState(key, path string, total, free uint64, open Level) State {
	pct := float64(free) * 100 / float64(total)
	s := State{Key: key, Value: fmt.Sprintf("%.0f%% (%s)", pct, bytesText(free))}
	limit := func(l Level, at float64) float64 {
		if open >= l {
			return at + diskMargin
		}
		return at
	}
	what := "Il disco del server"
	if path != "/" {
		what = "Il disco di " + path
	}
	switch {
	case pct < limit(Critical, diskCritical):
		s.Level = Critical
		s.Message = what + " è quasi pieno: ne resta libero il " + s.Value + ". Quando è pieno il database si ferma: liberare spazio subito."
	case pct < limit(Warning, diskWarning):
		s.Level = Warning
		s.Message = what + " si sta riempiendo: ne resta libero il " + s.Value + "."
	}
	return s
}

var backupInterval = promauto.NewGauge(prometheus.GaugeOpts{
	Name: "openedge_backup_interval_seconds",
	Help: "The longest time between two backups in the configured schedule; 0 while unknown.",
})

// backup says whether the automatic backups are on and still being made. That
// one has failed is said by the backup itself.
func (cfg *Config) backup(ctx context.Context, _ Levels) []State {
	if cfg.standby(ctx) {
		return nil // the active server makes them
	}
	s := State{Key: KeyBackup, Level: Unknown}
	ctx, cancel := context.WithTimeout(ctx, lookTimeout)
	defer cancel()
	var enabled, schedule string
	var installed time.Time
	err := cfg.DB.QueryRowContext(ctx, `SELECT
		COALESCE((SELECT value FROM global_settings WHERE key = 'backup_enabled'), ''),
		COALESCE((SELECT value FROM global_settings WHERE key = 'backup_schedule'), ''),
		COALESCE((SELECT MIN(created_at) FROM users), NOW())`).Scan(&enabled, &schedule, &installed)
	if err != nil {
		return []State{s}
	}
	interval := scheduleInterval(schedule, time.Now())
	backupInterval.Set(interval.Seconds())
	return []State{backupState(strings.EqualFold(enabled, "true"), interval, lastBackup(), installed, time.Now())}
}

func backupState(enabled bool, interval time.Duration, last, installed, now time.Time) State {
	s := State{Key: KeyBackup, Value: "-"}
	if !last.IsZero() {
		s.Value = last.UTC().Format("2006-01-02 15:04 UTC")
	}
	since := last
	if since.IsZero() {
		since = installed
	}
	switch {
	case !enabled:
		s.Level = Warning
		s.Message = "I backup automatici sono disattivati: se si rompe il disco del server, configurazione e storico sono persi."
	case interval > 0 && now.Sub(since) > interval+interval/2:
		s.Level = Warning
		s.Message = "Nessun backup riuscito da troppo tempo: l'ultimo è del " + s.Value + "."
		if last.IsZero() {
			s.Message = "Non è mai stato fatto un backup di questo server."
		}
	}
	return s
}

// lastBackup reads the metrics core-api exports: the last backup that was
// verified, or the newest file on an installation that has not made one yet.
func lastBackup() time.Time {
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		return time.Time{}
	}
	at := map[string]float64{}
	for _, f := range families {
		if m := f.GetMetric(); len(m) == 1 {
			at[f.GetName()] = m[0].GetGauge().GetValue()
		}
	}
	for _, name := range []string{"openedge_backup_last_success_timestamp_seconds", "openedge_backup_last_timestamp_seconds"} {
		if v := at[name]; v > 0 {
			return time.Unix(int64(v), 0)
		}
	}
	return time.Time{}
}

// scheduleInterval is the longest wait between two runs of a cron expression:
// three days for "Monday to Friday". 0 when it cannot be read.
func scheduleInterval(expr string, now time.Time) time.Duration {
	c, err := reports.ParseCron(expr)
	if err != nil {
		return 0
	}
	var longest time.Duration
	prev := c.Next(now, time.UTC)
	for i := 0; i < 32 && !prev.IsZero(); i++ {
		next := c.Next(prev, time.UTC)
		if next.IsZero() {
			break
		}
		longest = max(longest, next.Sub(prev))
		prev = next
	}
	return longest
}

// unsynchronized is the error the kernel ascribes to a clock nobody corrects.
const unsynchronized = 16 * time.Second

func clock(context.Context, Levels) []State {
	s := State{Key: KeyClock, Level: Unknown}
	if maxError, ok := clockError(); ok {
		s.Level = OK
		if maxError >= unsynchronized {
			s.Level = Warning
			s.Message = "L'orologio del server non è sincronizzato: gli orari di allarmi, storico e registro delle modifiche si allontanano da quelli reali."
		}
	}
	return []State{s}
}

var client = &http.Client{Timeout: lookTimeout}

func get(ctx context.Context, url string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return 0, nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, body, err
}

// sumMetric adds up the series of a metric in Prometheus's text format, without
// those with the label except.
func sumMetric(body []byte, name, except string) float64 {
	var sum float64
	sc := bufio.NewScanner(strings.NewReader(string(body)))
	for sc.Scan() {
		rest, ok := strings.CutPrefix(sc.Text(), name)
		if !ok || rest == "" || (rest[0] != '{' && rest[0] != ' ') || strings.Contains(rest, except) {
			continue
		}
		fields := strings.Fields(rest[strings.LastIndexByte(rest, '}')+1:])
		if len(fields) == 0 {
			continue
		}
		if v, err := strconv.ParseFloat(fields[0], 64); err == nil {
			sum += v
		}
	}
	return sum
}

// short is an error without the address and the wrapping around it.
func short(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded), os.IsTimeout(err):
		return "timeout"
	case strings.Contains(err.Error(), "connection refused"):
		return "connection refused"
	case strings.Contains(err.Error(), "no such host"):
		return "no such host"
	}
	msg := err.Error()
	if len(msg) > 120 {
		msg = msg[:120]
	}
	return msg
}

func bytesText(n uint64) string {
	switch {
	case n >= 1<<40:
		return fmt.Sprintf("%.1f TB", float64(n)/(1<<40))
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	}
	return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
}
