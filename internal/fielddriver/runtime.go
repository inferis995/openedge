package fielddriver

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	_ "time/tzdata" // the drivers' images have no time zones

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/configwatch"
	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/naming"
	"github.com/ralph/industrial-edge-middleware/internal/otident"
	"github.com/ralph/industrial-edge-middleware/internal/settings"
	"github.com/ralph/industrial-edge-middleware/internal/sparkplug"
	"github.com/ralph/industrial-edge-middleware/internal/tagstore"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

const (
	// healthEvery is how often a driver says that it is there.
	healthEvery = 10 * time.Second
	// firstPause and maxPause bound the wait before a device that does not
	// answer is tried again.
	firstPause = time.Second
	maxPause   = 15 * time.Second
	// checkEvery is how often a gateway without tags is asked whether its
	// device is there.
	checkEvery = 10 * time.Second
	// switchAfter is how long one of a redundant pair can be silent before the
	// other is tried.
	switchAfter = 10 * time.Second
	// senders is how many values can be on their way to the broker at once.
	// Each waits for its acknowledgement: one after the other, a broker 20 ms
	// away would take 50 values a second.
	senders = 32
)

// Runtime runs one gateway.
type Runtime struct {
	Name      string
	GatewayID int
	OrgID     int
	DB        *sql.DB
	MQTT      *mqtt.Client

	proto Protocol
	gate  *gate
	conn  publisher

	load func(ctx context.Context) (*Config, map[int]string, error)

	// mu is held for writing by Configure, for reading by Scan and Write. What
	// a protocol calls (Report, SetConnected, Config) must not take it.
	mu       sync.RWMutex
	cfg      *Config
	groups   []*schedule
	fatal    error // the gateway's configuration is refused
	simulate *simulator
	current  atomic.Pointer[Config]

	stateMu   sync.Mutex
	mode      string // disabled, refused or simulated, when it is not simply reading
	refusal   string
	stats     []*schedule
	up        *bool
	upErr     error
	upSince   time.Time
	backup    bool // the second of a redundant pair is in use
	other     bool // the one to go to, when the runtime is told to switch
	drops     int64
	writesOK  int64
	writesBad int64
	lastWrite string
	started   time.Time

	places map[int]string // the tags' topics, of the configuration in use

	reload  chan struct{}
	swap    chan struct{}
	due     chan struct{}
	writes  chan *models.WriteCommand
	refused chan refusal
	queue   [senders]chan func()
	backlog func() int64
	maxAge  func(ctx context.Context) time.Duration
	stopped chan struct{}
}

// publisher is what the runtime needs of the broker.
type publisher interface {
	PublishQuiet(topic string, payload interface{}, qos byte, retained bool) error
	// PublishNow does not keep what the broker does not take.
	PublishNow(topic string, payload interface{}, qos byte, retained bool) error
}

// quiet lets the namespace's publisher send without a line in the log for each
// value.
type quiet struct{ publisher }

func (q quiet) PublishWithQoS(topic string, payload interface{}, qos byte, retained bool) error {
	return q.PublishQuiet(topic, payload, qos, retained)
}

// Main runs a driver until the process is told to stop.
func Main(name string, newProtocol func(*Runtime) Protocol) {
	log.SetPrefix("[" + strings.ToUpper(name) + "] ")
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	id, err := strconv.Atoi(os.Getenv("GATEWAY_ID"))
	if err != nil || id <= 0 {
		log.Fatal("GATEWAY_ID is not set: a driver runs one gateway")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	err = run(ctx, name, id, newProtocol)
	stop()
	if err != nil {
		log.Fatalf("stopped: %v", err)
	}
}

func run(ctx context.Context, name string, id int, newProtocol func(*Runtime) Protocol) error {
	r := newRuntime(name, id)
	var err error
	if r.DB, err = connectDB(ctx); err != nil {
		return err
	}
	defer func() { _ = r.DB.Close() }()

	// The organization, before the broker: the will and the login's rights are
	// on the organization's topics.
	r.retry(ctx, "the gateway's organization", func() error {
		return r.DB.QueryRowContext(ctx, `SELECT s.org_id FROM gateways g JOIN areas a ON a.id = g.area_id
			JOIN sites s ON s.id = a.site_id WHERE g.id = $1`, id).Scan(&r.OrgID)
	})
	if ctx.Err() != nil {
		return nil
	}

	cfg := mqtt.Config{
		Host: Env("MQTT_HOST", "localhost"), Port: EnvInt("MQTT_PORT", 1883), ClientID: fmt.Sprintf("driver-%s-%d", name, id),
		Username: os.Getenv("MQTT_USERNAME"), Password: os.Getenv("MQTT_PASSWORD"),
		CleanSession: true, AutoReconnect: true, KeepAlive: 30 * time.Second,
		LWTTopic: topics.Health(r.OrgID, id), LWTPayload: "offline", LWTRetained: true, LWTQoS: 1,
		// What the broker does not take waits on disk, across a restart too.
		SpoolPath:     fmt.Sprintf("%s/driver-%s-%d.jsonl", Env("SPOOL_DIR", "/var/lib/openedge/spool"), name, id),
		SpoolMaxBytes: int64(EnvInt("SPOOL_MAX_BYTES", 64<<20)),
	}
	r.MQTT = mqtt.NewClient(cfg)
	r.conn = r.MQTT
	set := settings.NewManager(r.DB)
	pub := sparkplug.NewPublisher(quiet{r.MQTT}, &sparkplug.Setup{MQTT: cfg, Mode: func() models.PublishMode { return set.Get().PublishMode }})
	defer pub.Close()
	r.backlog = r.MQTT.SpoolPending

	rules := alarms.NewManager(r.DB, r.MQTT, id)
	rules.OnAlarmEvent = r.PublishAlarm
	r.gate = newGate(
		func(v models.TagPayload) {
			r.enqueue(v.TagID, func() {
				if err := pub.Send(v); err != nil {
					log.Printf("tag %d was not published: %v", v.TagID, err)
				}
			})
		},
		func(t *models.Tag, value interface{}, at time.Time, live bool) {
			tag, alias := t.ID, t.Alias
			r.enqueue(tag, func() {
				// 192 is "good" to the alarm rules.
				if live {
					rules.EvaluateTagAt(tag, alias, value, 192, at)
				} else {
					rules.EvaluateThresholdsAt(tag, alias, value, 192, at)
				}
			})
		},
		func() (time.Duration, float64) {
			s := set.Get()
			return time.Duration(s.RBEHeartbeatSeconds) * time.Second, s.RBEDeadbandPercent
		})
	r.load = func(ctx context.Context) (*Config, map[int]string, error) {
		c, err := loadConfig(ctx, r.DB, id)
		if err != nil {
			return nil, nil, err
		}
		places, err := pub.Load(ctx, r.DB, id)
		return c, places, err
	}
	r.maxAge = r.commandAge

	r.proto = newProtocol(r)
	watch := configwatch.New(r.DB, id)
	onReload := watch.Start(func(string, []byte) {
		bg.Go("alarm rules", rules.LoadDefinitions)
		r.Reload()
	}, set.Load)
	r.Handle(fmt.Sprintf("sys/command/reload/%d", id), onReload)
	r.Handle("sys/command/settings-reload", func(string, []byte) {
		if err := set.Load(); err != nil {
			log.Printf("settings: %v", err)
		}
	})
	r.Handle(fmt.Sprintf("cmd/write/%d", id), r.onWrite)
	if _, ok := r.proto.(Identifier); ok {
		h := &otident.Handler{DB: r.DB, GatewayID: id, Protocol: name, Read: r.Identify}
		r.Handle(otident.Topic(id), h.OnMessage)
	}
	if err := r.MQTT.Connect(); err != nil {
		log.Printf("the broker does not answer yet, the values wait on disk: %v", err)
	}
	go rules.StartTicker(ctx)
	// A rule somebody changed is judged on the values there are: the next
	// reading of a meter can be hours away.
	go rules.ReevaluateEvery(ctx, 5*time.Minute)
	r.Run(ctx)
	// A connection closed on purpose sends no will.
	_ = r.MQTT.PublishNow(topics.Health(r.OrgID, id), "offline", 1, true)
	r.MQTT.Disconnect(1000)
	return nil
}

func newRuntime(name string, id int) *Runtime {
	r := &Runtime{Name: name, GatewayID: id, started: time.Now(), upSince: time.Now(), reload: make(chan struct{}, 1), swap: make(chan struct{}, 1),
		due: make(chan struct{}, 1), writes: make(chan *models.WriteCommand, 256), refused: make(chan refusal, 1024), backlog: func() int64 { return 0 }, stopped: make(chan struct{})}
	for i := range r.queue {
		r.queue[i] = make(chan func(), 512)
	}
	return r
}

// Handle has the driver receive a topic of the platform's broker: a protocol
// calls it when it is made, for the requests only it answers (a scan of the
// bus). The handler must not block: it runs on the connection.
func (r *Runtime) Handle(topic string, h func(topic string, payload []byte)) {
	if r.MQTT == nil {
		return
	}
	r.MQTT.Handle(topic, func(d mqtt.Delivery) {
		h(d.Topic, d.Payload)
		d.Ack()
	})
}

// Identify asks the devices what they are.
func (r *Runtime) Identify(ctx context.Context) (ids []otident.Identity, err error) {
	p, ok := r.proto.(Identifier)
	if !ok {
		return nil, errors.New("this protocol cannot identify a device")
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	err = safely("identifying", func() error { ids, err = p.Identify(ctx); return err })
	return ids, err
}

// enqueue has a sender do something about a tag, after what was already asked
// about the same tag.
func (r *Runtime) enqueue(tag int, fn func()) {
	select {
	case r.queue[tag%senders] <- fn:
	case <-r.stopped:
	}
}

// Report takes a reading. It can be called from any goroutine, and by a
// protocol that is not scanned at any time. It says whether the reading is the
// tag's current value: not an event older than what is known already. The
// device's clock may be wrong: whoever gets a false asks the device for the
// value it has now.
func (r *Runtime) Report(v Reading) (current bool) { return r.gate.report(&v) } //nolint:gocritic // hugeParam: a literal for each call

// Flush waits until what was reported so far is with the broker or on the
// disk: a protocol calls it before it tells a device to forget what it sent.
// false: ctx or the driver ended first, and the device has to keep it. It takes
// as long as the broker does: not to be called with a lock that Configure,
// Close or Write wait for.
func (r *Runtime) Flush(ctx context.Context) bool {
	done := make(chan struct{}, senders)
	reached := func() { done <- struct{}{} }
	for i := range r.queue {
		select {
		case r.queue[i] <- reached:
		case <-ctx.Done():
			return false
		case <-r.stopped:
			return false
		}
	}
	for range r.queue {
		select {
		case <-done:
		case <-ctx.Done():
			return false
		case <-r.stopped:
			return false
		}
	}
	return true
}

// Resume says that nothing was missed while the connection was down (a broker
// that kept the messages): the values lost with it are what they were, without
// waiting for each source to speak again.
func (r *Runtime) Resume() { r.gate.back() }

// Heard says that the source of a tag is alive, without a new value: a
// heartbeat, a message that does not carry this field.
func (r *Runtime) Heard(tag int) { r.gate.sign(tag) }

// ReadNow has every tag read as soon as possible, whenever it was due: after a
// connection that was lost and is back, the slow ones too.
func (r *Runtime) ReadNow() {
	select {
	case r.due <- struct{}{}:
	default:
	}
}

// Config is the configuration in use, nil before the first.
func (r *Runtime) Config() *Config { return r.current.Load() }

// Run reads, writes and publishes until ctx ends.
func (r *Runtime) Run(ctx context.Context) {
	var senders sync.WaitGroup
	for i := range r.queue {
		senders.Go(func() {
			r.sendLoop(r.queue[i])
		})
	}
	var workers sync.WaitGroup
	for name, loop := range map[string]func(context.Context){"writes": r.writeLoop, "refusals": r.refuseLoop, "state": r.stateLoop, "reading": r.scanLoop} {
		workers.Go(func() {
			for ctx.Err() == nil && bg.Guard(name, func() { loop(ctx) }) {
				time.Sleep(time.Second)
			}
		})
	}
	workers.Wait()
	r.mu.Lock()
	r.proto.Close()
	r.mu.Unlock()
	close(r.stopped)
	senders.Wait()
}

// sendLoop does what is in a queue, and at the end what is left in it.
func (r *Runtime) sendLoop(queue <-chan func()) {
	for {
		select {
		case fn := <-queue:
			bg.Guard("publishing", fn)
			continue
		case <-r.stopped:
		}
		for {
			select {
			case fn := <-queue:
				bg.Guard("publishing", fn)
			default:
				return
			}
		}
	}
}

// stateLoop keeps the time of what happens without a reading.
func (r *Runtime) stateLoop(ctx context.Context) {
	second := time.NewTicker(time.Second)
	defer second.Stop()
	health := time.NewTicker(healthEvery)
	defer health.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-second.C:
			r.gate.tick()
			r.switchOver()
		case <-health.C:
			r.publishState()
		}
	}
}

// switchOver goes to the other of a redundant pair when the one in use has not
// answered for a while. The one that answers is kept: going back is another
// interruption, for nothing.
func (r *Runtime) switchOver() {
	cfg := r.Config()
	if cfg == nil || len(cfg.backup()) == 0 {
		return
	}
	r.stateMu.Lock()
	due := r.mode == "" && r.up != nil && !*r.up && time.Since(r.upSince) >= switchAfter
	if due {
		r.other, r.upSince = !r.backup, time.Now()
	}
	backup := r.other
	r.stateMu.Unlock()
	if due {
		log.Printf("the device has not answered for %s: %s", switchAfter, map[bool]string{true: "trying the backup", false: "trying the primary"}[backup])
		select {
		case r.swap <- struct{}{}:
		default:
		}
	}
}

// schedule is a group and when it is due.
type schedule struct {
	*Group
	next     time.Time
	last     time.Duration
	longest  time.Duration
	average  time.Duration
	overruns int64
}

func (r *Runtime) scanLoop(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	if r.Config() == nil {
		r.retry(ctx, "the configuration", func() error { return r.configure(ctx) })
	}
	pause := firstPause
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.reload:
			if err := r.configure(ctx); err != nil {
				log.Printf("the new configuration was not read, the previous one stays: %v", err)
				time.AfterFunc(5*time.Second, r.Reload)
			}
			pause = firstPause
			timer.Reset(0)
		case <-r.swap:
			// With the configuration there is: a database that does not answer
			// is no reason to stay on a device that does not either.
			r.stateMu.Lock()
			r.backup = r.other
			r.stateMu.Unlock()
			again := *r.cfg
			again.rejected = nil
			r.apply(ctx, &again, r.places)
			pause = firstPause
			timer.Reset(0)
		case <-r.due:
			r.stateMu.Lock()
			for _, s := range r.groups {
				s.next = time.Time{}
			}
			r.stateMu.Unlock()
			timer.Reset(0)
		case <-timer.C:
			next, err := r.scan(ctx)
			if err != nil {
				// Whatever is due waits: a device that is restarting is asked
				// again soon, one that is off is not asked all the time.
				next, pause = time.Now().Add(pause), min(pause*2, maxPause)
			} else {
				pause = firstPause
			}
			timer.Reset(time.Until(next))
		}
	}
}

// scan reads the groups that are due and says when the next one is.
func (r *Runtime) scan(ctx context.Context) (next time.Time, err error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	next = time.Now().Add(time.Minute)
	scanner, ok := r.proto.(Scanner)
	if r.simulate != nil {
		scanner, ok = r.simulate, true
	}
	if !ok || r.fatal != nil || r.cfg == nil || !r.cfg.Gateway.Enabled {
		return next, nil
	}
	for _, s := range r.groups {
		start := time.Now()
		if s.next.After(start) {
			next = earliest(next, s.next)
			continue
		}
		if ctx.Err() != nil {
			return next, nil
		}
		r.gate.scanning(start)
		err := safely("reading", func() error { return scanner.Scan(ctx, s.Group) })
		overtaken := r.gate.scanning(time.Time{})
		took := time.Since(start)
		r.stateMu.Lock()
		s.last, s.longest = took, max(s.longest, took)
		if s.average == 0 {
			s.average = took
		}
		s.average += (took - s.average) / 10
		if err != nil {
			s.next = time.Time{} // as soon as it is tried again
			r.stateMu.Unlock()
			if ctx.Err() == nil {
				r.SetConnected(false, err)
			}
			return next, err
		}
		// The rhythm is kept: what is due every second is due every second,
		// not a second after the last one ended.
		if s.next.IsZero() {
			s.next = start
		}
		s.next = s.next.Add(s.Every)
		if late := time.Since(s.next); late > 0 {
			missed := int64(late/s.Every) + 1
			if len(s.Tags) > 0 {
				s.overruns += missed
			}
			s.next = s.next.Add(time.Duration(missed) * s.Every)
		}
		if overtaken {
			s.next = start
		}
		if r.up != nil && !*r.up {
			// It is back, and every tag was made bad: the slow ones are not
			// left so until their turn.
			for _, o := range r.groups {
				if o != s {
					o.next = time.Time{}
				}
			}
			next = start
		}
		r.stateMu.Unlock()
		r.SetConnected(true, nil)
		next = earliest(next, s.next)
	}
	return next, nil
}

// safely runs a piece of a protocol. A defect in it is an error like the
// others, that people see on the gateway: a driver that restarted in silence
// left on the screens values it was no longer reading.
func safely(what string, fn func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			bg.Recovered(what, p)
			err = fmt.Errorf("a defect of the driver while %s: %v", what, p)
		}
	}()
	return fn()
}

func earliest(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

// configure reads the configuration and puts it to work.
func (r *Runtime) configure(ctx context.Context) error {
	cfg, places, err := r.load(ctx)
	if err != nil {
		return err
	}
	r.apply(ctx, cfg, places)
	return nil
}

// apply puts a configuration to work.
//
//nolint:gocyclo // the whole configuration, one part after the other
func (r *Runtime) apply(ctx context.Context, cfg *Config, places map[int]string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	old := r.cfg
	r.stateMu.Lock()
	r.backup = r.backup && len(cfg.backup()) > 0
	cfg.connect(r.backup)
	r.stateMu.Unlock()
	cfg.ConnectionChanged = old == nil || r.fatal != nil || !old.Gateway.Enabled ||
		!reflect.DeepEqual(old.connection, cfg.connection) || old.Gateway.ZeroBased != cfg.Gateway.ZeroBased
	r.cfg, r.places, r.groups, r.fatal = cfg, places, nil, nil
	r.current.Store(cfg)
	simulated, _ := cfg.connection["simulation"].(bool)
	simulated = simulated && cfg.Gateway.Enabled
	if r.simulate != nil && !simulated {
		r.simulate, cfg.ConnectionChanged = nil, true
	}
	if cfg.ConnectionChanged {
		r.stateMu.Lock()
		r.up, r.upErr = nil, nil
		r.stateMu.Unlock()
	}
	// Before the protocol: what it subscribes to may answer at once.
	r.gate.configure(cfg, places)
	mode := ""
	switch {
	case !cfg.Gateway.Enabled:
		mode = "disabled"
	case simulated:
		mode = "simulated"
	}
	if mode != "" {
		if old != nil {
			r.proto.Close()
		}
		if simulated && r.simulate == nil {
			r.simulate = newSimulator(r)
		}
	} else if err := safely("configuring", func() error { return r.set(ctx, cfg, old != nil) }); err != nil {
		r.fatal, mode = err, "refused"
		log.Printf("the gateway is not configured properly: %v", err)
	}
	r.gate.reject(cfg)
	r.groups = groupsOf(cfg)
	r.stateMu.Lock()
	r.mode, r.refusal, r.stats = mode, "", r.groups
	if r.fatal != nil {
		r.refusal = r.fatal.Error()
	}
	down, upErr := r.up != nil && !*r.up, r.upErr
	r.stateMu.Unlock()
	switch {
	case r.fatal != nil:
		r.gate.lost(models.ReasonConfig, r.fatal.Error())
	case down && upErr != nil:
		r.gate.lost(reasonOr(upErr), upErr.Error())
	}
	log.Printf("gateway %q: %d tags read, %d refused, %d switched off", cfg.Gateway.Name, len(cfg.Tags)-len(cfg.rejected),
		len(cfg.rejected), len(cfg.all)-len(cfg.Tags))
	for id, err := range cfg.rejected {
		if t := cfg.Tag(id); t != nil {
			log.Printf("tag %q (%s) is not read: %v", t.Alias, t.Code, err)
		}
	}
	go r.publishState()
}

// set gives the protocol its configuration, unless a secret of it is lost: a
// device asked with no password answers that the password is wrong, or shuts
// the account out.
func (r *Runtime) set(ctx context.Context, cfg *Config, running bool) error {
	if len(cfg.lost) == 0 {
		return r.proto.Configure(ctx, cfg)
	}
	if running {
		r.proto.Close()
	}
	return fmt.Errorf("%s: stored with another ENCRYPTION_KEY than the one in use, it cannot be read: enter it again in the gateway's settings",
		strings.Join(cfg.lost, ", "))
}

// groupsOf puts together the tags read at the same rate, the fastest first.
func groupsOf(cfg *Config) []*schedule {
	byRate := map[int]*schedule{}
	for _, t := range cfg.Accepted() {
		ms := cfg.Gateway.ScanRateMs
		if t.ScanRateMs != nil {
			ms = *t.ScanRateMs
		}
		ms = min(max(ms, models.MinScanRateMs), models.MaxScanRateMs)
		if byRate[ms] == nil {
			byRate[ms] = &schedule{Group: &Group{Every: time.Duration(ms) * time.Millisecond}}
		}
		byRate[ms].Tags = append(byRate[ms].Tags, t)
	}
	if len(byRate) == 0 {
		return []*schedule{{Group: &Group{Every: checkEvery}}}
	}
	out := make([]*schedule, 0, len(byRate))
	for _, s := range byRate {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Every < out[j].Every })
	return out
}

// loadConfig reads a gateway and its tags.
func loadConfig(ctx context.Context, database *sql.DB, id int) (*Config, error) {
	var c Config
	var raw []byte
	g := &c.Gateway
	err := database.QueryRowContext(ctx, `
		SELECT g.id, g.area_id, g.name, g.driver_type, COALESCE(g.connection_config, '{}'), COALESCE(g.scan_rate_ms, 1000), COALESCE(g.enabled, true),
		       COALESCE(g.zero_based, false), o.id, o.name, s.name, a.name
		FROM gateways g JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id JOIN organizations o ON o.id = s.org_id
		WHERE g.id = $1`, id).Scan(&g.ID, &g.AreaID, &g.Name, &g.DriverType, &raw, &g.ScanRateMs, &g.Enabled, &g.ZeroBased,
		&c.OrgID, &c.OrgName, &c.Site, &c.Area)
	if err != nil {
		return nil, fmt.Errorf("gateway %d: %w", id, err)
	}
	if err = json.Unmarshal(raw, &g.ConnectionConfig); err != nil {
		return nil, fmt.Errorf("connection_config: %w", err)
	}
	g.ConnectionConfig, c.lost = g.ConnectionConfig.Open(crypto.DriverKey(id))
	if c.all, err = tagstore.List(ctx, database, `WHERE t.gateway_id = $1 ORDER BY t.id`, id); err != nil {
		return nil, fmt.Errorf("tags: %w", err)
	}
	for i := range c.all {
		if c.all[i].Enabled {
			c.Tags = append(c.Tags, c.all[i])
		}
	}
	return &c, nil
}

// retry does something until it works or ctx ends. A driver that gave up while
// the database was still starting was a gateway that read nothing until
// somebody restarted it.
func (r *Runtime) retry(ctx context.Context, what string, fn func() error) {
	for wait := firstPause; ctx.Err() == nil; wait = min(wait*2, maxPause) {
		err := fn()
		if err == nil {
			return
		}
		if errors.Is(err, sql.ErrNoRows) {
			err = fmt.Errorf("gateway %d is not in the database", r.GatewayID)
		}
		log.Printf("%s: %v; again in %s", what, err, wait)
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

func connectDB(ctx context.Context) (*sql.DB, error) {
	cfg := db.Config{Host: Env("DB_HOST", "postgres"), Port: EnvInt("DB_PORT", 5432), User: Env("DB_USER", "postgres"),
		Password: Env("DB_PASSWORD", "postgres"), Database: Env("DB_NAME", "industrial_edge")}
	for wait := firstPause; ; wait = min(wait*2, maxPause) {
		database, err := db.Connect(db.ForDriver(&cfg))
		if err == nil {
			return database, nil
		}
		log.Printf("the database does not answer: %v; again in %s", err, wait)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
}

// Env is an environment variable, or def when it is not set.
func Env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// EnvInt is Env for a number.
func EnvInt(key string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return n
	}
	return def
}

// alarmEvent is the body of sys/alarms/…: one change of state of one alarm.
type alarmEvent struct {
	EventID        int     `json:"event_id"`
	TagID          int     `json:"tag_id"`
	DefinitionID   int     `json:"definition_id"`
	Status         string  `json:"status"`
	AlarmType      string  `json:"alarm_type"`
	Severity       string  `json:"severity"`
	Message        string  `json:"message"`
	ValueAtTrigger float64 `json:"value_at_trigger"`
	Threshold      float64 `json:"threshold"`
	TagAlias       string  `json:"tag_alias"`
	Timestamp      int64   `json:"timestamp"`
}

// PublishAlarm tells core-api, which notifies the people, about an alarm. The
// tags' rules call it; a driver does for the alarms the device itself raises.
// On its own topic: on the tag's it was taken for the tag's value.
func (r *Runtime) PublishAlarm(eventID, tagID int, alias string, def models.AlarmDefinition, value float64, status string) { //nolint:gocritic // hugeParam: what the alarm rules call it with
	cfg := r.Config()
	if cfg == nil || r.conn == nil {
		return
	}
	e := alarmEvent{EventID: eventID, TagID: tagID, DefinitionID: def.ID, Status: status, AlarmType: def.AlarmType,
		Severity: def.Severity, Message: def.Message, ValueAtTrigger: value, TagAlias: alias, Timestamp: time.Now().UnixMilli()}
	if def.Threshold != nil {
		e.Threshold = *def.Threshold
	}
	topic := fmt.Sprintf("sys/alarms/%d/%s/%s/%s/%s", cfg.OrgID, naming.Slug(cfg.Site), naming.Slug(cfg.Area),
		naming.Slug(cfg.Gateway.Name), naming.Slug(alias))
	payload, err := json.Marshal(e)
	if err == nil {
		err = r.conn.PublishQuiet(topic, payload, 1, false)
	}
	if err != nil {
		log.Printf("the alarm of %q was not sent: %v", alias, err)
	}
}
