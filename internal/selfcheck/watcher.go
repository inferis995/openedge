// Package selfcheck watches what an OpenEdge server depends on — database,
// broker, Redis, historian, disks, backups, clock — and tells the operators on
// their notification channels when something breaks.
//
// It exists for the installations that do not run the monitoring profile: most
// plants on one small server. It does not replace Prometheus: it cannot tell
// anybody that core-api itself, or the whole server, is off
// (docs/deploy/MONITORING.md).
//
// One problem is one notification when it starts and one when it ends, however
// long it lasts and however many times the server restarts meanwhile. While
// nobody can be told (no channel yet, a maintenance window) it waits.
package selfcheck

import (
	"context"
	"log"
	"sync"
	"time"
)

// Level is how bad something is.
type Level int

const (
	// Unknown: it could not be looked at. What was known stays as it was.
	Unknown Level = iota - 1
	OK
	Warning
	Critical
)

func (l Level) String() string {
	return map[Level]string{Unknown: "unknown", OK: "ok", Warning: "warning", Critical: "critical"}[l]
}

// State is one thing at one look.
type State struct {
	Key   string // which one: "disk:/backups"
	Level Level
	// Value is what was measured, readable in any language ("3% (4.1 GB)").
	Value string
	// Message is what the operators are told when it is a problem.
	Message string
}

// Levels says how things stand: what this scan has found so far, or failing
// that what is already open.
type Levels func(key string) Level

// Check looks at one or more things.
type Check struct {
	Name string
	// Raise and Clear are how many looks in a row it takes to call something
	// broken, and to call it mended: a restart is not an outage.
	Raise, Clear int
	// Every is the least time between two looks; 0 looks at every scan.
	Every time.Duration
	Look  func(ctx context.Context, levels Levels) []State
}

// Problem is something that broke.
type Problem struct {
	Key        string     `json:"key"`
	Severity   string     `json:"severity"`
	Value      string     `json:"value"`
	Message    string     `json:"message"`
	StartedAt  time.Time  `json:"started_at"`
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`

	level   Level
	saved   bool
	told    bool // the operators know, at this level
	telling bool // on its way to them
}

// Store keeps the problems across restarts.
type Store interface {
	Open(ctx context.Context) ([]Problem, error)
	Save(ctx context.Context, p *Problem) error
}

// Announcer tells the operators.
type Announcer interface {
	// Problem answers, at once or later, whether there was anybody to tell.
	// If not it is called again at the next scan.
	Problem(p *Problem, done func(told bool))
	Resolved(p *Problem)
}

// Status is one thing as the diagnostics page shows it.
type Status struct {
	Key   string     `json:"key"`
	Level string     `json:"level"`
	Value string     `json:"value"`
	Since *time.Time `json:"since,omitempty"` // when the open problem started
}

type counter struct {
	bad, good int
	since     time.Time // the first of the bad looks
}

// Watcher runs the checks and keeps what is broken.
type Watcher struct {
	checks   []Check
	store    Store
	announce Announcer

	mu      sync.Mutex
	loaded  bool
	open    map[string]*Problem
	unsaved []*Problem // resolved while the database could not be written
	counts  map[string]*counter
	states  []State // of the last look at each thing, in the order of the checks
	looked  map[string]time.Time
	last    map[string][]State // by check
}

// New builds a Watcher. store may be nil: then nothing survives a restart.
func New(checks []Check, store Store, a Announcer) *Watcher {
	return &Watcher{
		checks: checks, store: store, announce: a,
		open: map[string]*Problem{}, counts: map[string]*counter{},
		looked: map[string]time.Time{}, last: map[string][]State{},
	}
}

// Run looks every interval until the context is canceled.
func (w *Watcher) Run(ctx context.Context, every time.Duration) {
	log.Printf("[SELFCHECK] watching the server every %s", every)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		w.Scan(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Scan looks at everything that is due and announces what changed.
func (w *Watcher) Scan(ctx context.Context, now time.Time) {
	w.load(ctx)
	fresh := map[string]Level{}
	levels := func(key string) Level {
		if l, ok := fresh[key]; ok {
			return l
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.level(key)
	}
	var all []State
	for i := range w.checks {
		c := &w.checks[i]
		if c.Every > 0 && now.Sub(w.looked[c.Name]) < c.Every {
			all = append(all, w.last[c.Name]...)
			continue
		}
		w.looked[c.Name] = now
		// Without the lock: a look can take seconds, and the page must not wait.
		states := c.Look(ctx, levels)
		w.last[c.Name] = states
		all = append(all, states...)
		w.mu.Lock()
		for i := range states {
			fresh[states[i].Key] = states[i].Level
			w.judge(c, &states[i], now)
		}
		w.mu.Unlock()
	}
	w.mu.Lock()
	w.states = all
	w.dropGone(all, now)
	w.mu.Unlock()
	w.tell()
	w.save(ctx)
}

// tell announces the open problems nobody has been told of.
func (w *Watcher) tell() {
	if w.announce == nil {
		return
	}
	w.mu.Lock()
	var news []Problem
	for _, p := range w.open {
		if !p.told && !p.telling {
			p.telling = true
			news = append(news, *p)
		}
	}
	w.mu.Unlock()
	for i := range news {
		n := &news[i]
		w.announce.Problem(n, func(told bool) {
			w.mu.Lock()
			defer w.mu.Unlock()
			p := w.open[n.Key]
			if p == nil || !p.StartedAt.Equal(n.StartedAt) {
				return
			}
			p.telling = false
			// Worse meanwhile: that is still to be said.
			if told && p.level == n.level {
				p.told, p.saved = true, false
			}
		})
	}
}

// level is that of the open problem, OK when there is none.
func (w *Watcher) level(key string) Level {
	if p := w.open[key]; p != nil {
		return p.level
	}
	return OK
}

func (w *Watcher) judge(c *Check, s *State, now time.Time) {
	n := w.counts[s.Key]
	if n == nil {
		n = &counter{}
		w.counts[s.Key] = n
	}
	p := w.open[s.Key]
	switch {
	case s.Level == Unknown:
		return
	case s.Level > w.level(s.Key):
		n.good = 0
		if n.bad == 0 {
			n.since = now
		}
		if n.bad++; n.bad < c.Raise {
			return
		}
		// New, or worse than what was said: a problem that eases stays at its
		// worst until it is over.
		if p == nil {
			p = &Problem{Key: s.Key, StartedAt: n.since.UTC().Truncate(time.Second)}
			w.open[s.Key] = p
		}
		p.level, p.Severity, p.Value, p.Message, p.saved, p.told = s.Level, s.Level.String(), s.Value, s.Message, false, false
		n.bad = 0
		log.Printf("[SELFCHECK] %s: %s", p.Severity, p.Message)
	case s.Level == OK && p != nil:
		n.bad = 0
		if n.good++; n.good < c.Clear {
			return
		}
		w.resolve(p, now)
		log.Printf("[SELFCHECK] resolved: %s", p.Key)
		if w.announce != nil && (p.told || p.telling) {
			w.announce.Resolved(p)
		}
	default:
		n.bad, n.good = 0, 0
	}
}

func (w *Watcher) resolve(p *Problem, now time.Time) {
	at := now.UTC().Truncate(time.Second)
	p.ResolvedAt, p.saved = &at, false
	delete(w.open, p.Key)
	delete(w.counts, p.Key)
	w.unsaved = append(w.unsaved, p)
}

// dropGone closes, without a word, the problems of things that are not looked
// at any more: a disk unmounted, a check switched off.
func (w *Watcher) dropGone(all []State, now time.Time) {
	seen := map[string]bool{}
	for i := range all {
		seen[all[i].Key] = true
	}
	for key, p := range w.open {
		if !seen[key] {
			w.resolve(p, now)
		}
	}
}

// load reads the problems that were open when the server stopped, so that a
// restart does not announce them again. Tried until the database answers.
func (w *Watcher) load(ctx context.Context) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.loaded || w.store == nil {
		return
	}
	open, err := w.store.Open(ctx)
	if err != nil {
		return
	}
	w.loaded = true
	for i := range open {
		p := open[i]
		p.saved = true
		p.level = Warning
		if p.Severity == Critical.String() {
			p.level = Critical
		}
		if cur := w.open[p.Key]; cur != nil {
			// Broken again before the database could be read: two problems.
			at := cur.StartedAt
			p.ResolvedAt, p.saved = &at, false
			w.unsaved = append(w.unsaved, &p)
			continue
		}
		w.open[p.Key] = &p
	}
}

// save writes what changed. With the database down (the very thing that may
// have been announced) it stays to be written at the next scan.
func (w *Watcher) save(ctx context.Context) {
	if w.store == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.loaded {
		return
	}
	for _, p := range w.open {
		if !p.saved {
			if err := w.store.Save(ctx, p); err != nil {
				return
			}
			p.saved = true
		}
	}
	for len(w.unsaved) > 0 {
		if err := w.store.Save(ctx, w.unsaved[0]); err != nil {
			return
		}
		w.unsaved = w.unsaved[1:]
	}
}

// Status is how everything stands, for the diagnostics page.
func (w *Watcher) Status() []Status {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]Status, 0, len(w.states))
	for i := range w.states {
		s := &w.states[i]
		st := Status{Key: s.Key, Level: s.Level.String(), Value: s.Value}
		if p := w.open[s.Key]; p != nil {
			since := p.StartedAt
			st.Since = &since
			if s.Level <= OK {
				st.Level = p.Severity // not over until it has been good for a while
			}
		}
		out = append(out, st)
	}
	return out
}
