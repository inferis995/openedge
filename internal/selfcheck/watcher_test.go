package selfcheck

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

// spy records what the operators would have been told.
type spy struct {
	said []string
	away bool // nobody to tell
}

func (s *spy) Problem(p *Problem, done func(told bool)) {
	if !s.away {
		s.said = append(s.said, p.Severity+" "+p.Key)
	}
	done(!s.away)
}
func (s *spy) Resolved(p *Problem) { s.said = append(s.said, "resolved "+p.Key) }

// memory is a Store that survives the Watcher, as the database does.
type memory struct {
	down bool
	rows map[string]Problem
}

func (m *memory) Open(context.Context) ([]Problem, error) {
	if m.down {
		return nil, errors.New("down")
	}
	var out []Problem
	for _, p := range m.rows {
		if p.ResolvedAt == nil {
			out = append(out, Problem{Key: p.Key, Severity: p.Severity, Message: p.Message, StartedAt: p.StartedAt, told: p.told})
		}
	}
	return out, nil
}

func (m *memory) Save(_ context.Context, p *Problem) error {
	if m.down {
		return errors.New("down")
	}
	if m.rows == nil {
		m.rows = map[string]Problem{}
	}
	m.rows[p.Key+p.StartedAt.String()] = *p
	return nil
}

func (m *memory) open() (n int) {
	for _, p := range m.rows {
		if p.ResolvedAt == nil {
			n++
		}
	}
	return n
}

var start = time.Date(2026, 1, 10, 3, 0, 0, 0, time.UTC)

// scan runs one scan every 30 seconds, one for each level of the series.
func scan(w *Watcher, level *Level, from time.Time, series ...Level) time.Time {
	for _, l := range series {
		*level = l
		from = from.Add(30 * time.Second)
		w.Scan(context.Background(), from)
	}
	return from
}

func one(level *Level, raise, clearAfter int) []Check {
	return []Check{{Name: "x", Raise: raise, Clear: clearAfter, Look: func(context.Context, Levels) []State {
		return []State{{Key: "x", Level: *level, Message: "x is broken"}}
	}}}
}

func expect(t *testing.T, s *spy, want ...string) {
	t.Helper()
	if len(s.said) != len(want) || (len(want) > 0 && !reflect.DeepEqual(s.said, want)) {
		t.Fatalf("operators were told %q, want %q", s.said, want)
	}
}

func TestOneNoticeForOneProblemHoweverLong(t *testing.T) {
	var l Level
	s := &spy{}
	w := New(one(&l, 3, 2), &memory{}, s)
	at := scan(w, &l, start, OK, Critical, Critical, OK, Critical, Critical)
	expect(t, s) // two bad looks in a row are a restart
	at = scan(w, &l, at, Critical, Critical, Critical, Critical, Critical, Critical)
	expect(t, s, "critical x")
	at = scan(w, &l, at, OK, Critical, OK)
	expect(t, s, "critical x")
	scan(w, &l, at, OK, OK, OK)
	expect(t, s, "critical x", "resolved x")
}

func TestWorseIsSaidAgainBetterIsNot(t *testing.T) {
	var l Level
	s := &spy{}
	w := New(one(&l, 2, 2), &memory{}, s)
	scan(w, &l, start, Warning, Warning, Warning, Critical, Critical, Critical, Warning, Warning, Warning, Warning, OK, OK)
	expect(t, s, "warning x", "critical x", "resolved x")
}

func TestWhatCannotBeSeenChangesNothing(t *testing.T) {
	var l Level
	s := &spy{}
	w := New(one(&l, 2, 2), &memory{}, s)
	scan(w, &l, start, Critical, Critical, Unknown, Unknown, Unknown, Unknown)
	expect(t, s, "critical x")
	if st := w.Status(); len(st) != 1 || st[0].Level != "critical" || st[0].Since == nil {
		t.Fatalf("the page shows %+v", st)
	}
}

// A server restarted every hour while its disk is full is still one problem.
func TestARestartDoesNotAnnounceAgain(t *testing.T) {
	var l Level
	db := &memory{}
	first := &spy{}
	at := scan(New(one(&l, 2, 2), db, first), &l, start, Critical, Critical, Critical)
	expect(t, first, "critical x")

	second := &spy{}
	w := New(one(&l, 2, 2), db, second)
	at = scan(w, &l, at, Critical, Critical, Critical, Critical)
	expect(t, second)
	scan(w, &l, at, OK, OK)
	expect(t, second, "resolved x")
	if db.open() != 0 || len(db.rows) != 1 {
		t.Fatalf("stored: %+v", db.rows)
	}
}

// The database down is announced while it is down, and written when it is back.
func TestTheDatabaseBeingDownIsKeptAndWrittenLater(t *testing.T) {
	var l Level
	db := &memory{}
	s := &spy{}
	w := New(one(&l, 2, 2), db, s)
	at := scan(w, &l, start, OK)
	db.down = true
	at = scan(w, &l, at, Critical, Critical, Critical)
	expect(t, s, "critical x")
	if len(db.rows) != 0 {
		t.Fatal("written with the database down")
	}
	db.down = false
	scan(w, &l, at, OK, OK)
	expect(t, s, "critical x", "resolved x")
	if len(db.rows) != 1 || db.open() != 0 {
		t.Fatalf("stored: %+v", db.rows)
	}
}

// core-api that starts with the database down, for a problem that was already
// open before: neither stays open for ever.
func TestStartingWithTheDatabaseDown(t *testing.T) {
	var l Level
	db := &memory{rows: map[string]Problem{"old": {Key: "x", Severity: "warning", StartedAt: start.Add(-time.Hour)}}, down: true}
	s := &spy{}
	w := New(one(&l, 2, 2), db, s)
	at := scan(w, &l, start, Critical, Critical)
	expect(t, s, "critical x")
	db.down = false
	at = scan(w, &l, at, Critical)
	delete(db.rows, "old") // the store writes it under its own key
	scan(w, &l, at, OK, OK)
	expect(t, s, "critical x", "resolved x")
	if len(db.rows) != 2 || db.open() != 0 {
		t.Fatalf("stored: %+v", db.rows)
	}
}

func TestACheckSwitchedOffClosesItsProblemInSilence(t *testing.T) {
	db := &memory{rows: map[string]Problem{"old": {Key: "disk:/gone", Severity: "critical", StartedAt: start}}}
	s := &spy{}
	var l Level
	w := New(one(&l, 2, 2), db, s)
	scan(w, &l, start, OK)
	delete(db.rows, "old")
	expect(t, s)
	if len(w.open) != 0 || db.open() != 0 {
		t.Fatalf("still open: %+v", w.open)
	}
}

func TestACheckIsNotRunBeforeItsTime(t *testing.T) {
	looks := 0
	w := New([]Check{{Name: "x", Raise: 1, Clear: 1, Every: 10 * time.Minute, Look: func(context.Context, Levels) []State {
		looks++
		return []State{{Key: "x"}}
	}}}, nil, nil)
	for i := 0; i < 60; i++ { // half an hour
		w.Scan(context.Background(), start.Add(time.Duration(i)*30*time.Second))
	}
	if looks != 3 {
		t.Fatalf("%d looks in half an hour, want 3", looks)
	}
	if len(w.Status()) != 1 {
		t.Fatal("the page loses it between two looks")
	}
}

// In a maintenance window, or before the first channel is set up, a problem
// waits: it is told when somebody can be, once, also across a restart.
func TestAProblemNobodyCouldBeToldOf(t *testing.T) {
	var level Level
	s, db := &spy{away: true}, &memory{}
	w := New(one(&level, 1, 1), db, s)
	at := scan(w, &level, start, Critical, Critical)
	expect(t, s)

	w = New(one(&level, 1, 1), db, s) // core-api restarts
	at = scan(w, &level, at, Critical)
	expect(t, s)
	s.away = false
	at = scan(w, &level, at, Critical, Critical, Critical)
	expect(t, s, "critical x")
	w = New(one(&level, 1, 1), db, s)
	at = scan(w, &level, at, Critical, OK)
	expect(t, s, "critical x", "resolved x")

	// Over before anybody could be told: there is nothing to take back.
	s.said, s.away = nil, true
	at = scan(w, &level, at, Warning)
	s.away = false
	scan(w, &level, at, OK)
	expect(t, s)
}
