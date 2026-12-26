package main

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
)

// What goes into the history. When it is wrong nothing fails: there is an
// absence, which on a chart reads as a quiet process, or a line drawn where
// nothing was known.

// fakeCache stands in for Redis.
type fakeCache struct{ values map[string]string }

func (f *fakeCache) Get(key string) (string, error) {
	v, ok := f.values[key]
	if !ok {
		return "", redis.ErrNotFound
	}
	return v, nil
}

// historian builds a service whose only live part is the cache.
func historian(t *testing.T, entries map[string]string) *HistorianService {
	t.Helper()
	s := &HistorianService{cache: &fakeCache{values: entries}, history: newHistoryWriter(nil)}
	s.longest = models.DefaultHistorizeMaxIntervalS * time.Second
	return s
}

// tape plays readings to one tag, each arriving when it was taken, and writes
// what is stored as "second:value", ~ for uncertain, x for the end of a value.
type tape struct {
	t      *testing.T
	b      *baselines
	tag    *TagInfo
	stored []string
	rows   []historyRow
}

var t0 = time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC)

func play(t *testing.T, tag *TagInfo) *tape {
	tag.ID, tag.Historize = 1, true
	return &tape{t: t, b: &baselines{}, tag: tag}
}

func at(second float64) time.Time { return t0.Add(time.Duration(second * float64(time.Second))) }

func (p *tape) note(rows []historyRow) {
	for i := range rows {
		r := &rows[i]
		v := "x"
		switch {
		case r.value.Valid:
			v = fmt.Sprint(r.value.Float64)
		case r.text.Valid:
			v = r.text.String
		}
		if (v == "x") != (r.quality == bad) {
			p.t.Errorf("a row with the value %s has quality %d", v, r.quality)
		}
		if r.quality == uncertain {
			v += "~"
		}
		p.stored = append(p.stored, fmt.Sprintf("%g:%s", r.at.Sub(t0).Seconds(), v))
		if r.done != nil {
			r.done(nil)
		}
	}
	p.rows = append(p.rows, rows...)
}

func (p *tape) read(second float64, v interface{}, q int) *tape { return p.late(second, second, v, q) }

// late is a reading that arrives after it was taken.
func (p *tape) late(arrives, taken float64, v interface{}, q int) *tape {
	p.wait(arrives)
	r := reading{at: at(taken).UnixMilli(), source: "mqtt"}
	r.value, r.quality = usable(v, q, p.tag.DataType)
	p.b.hear(p.tag.ID, at(arrives).UnixMilli(), r.at)
	p.note(p.b.offer(p.tag, nil, r, at(arrives), longest))
	return p
}

// wait lets time pass.
func (p *tape) wait(second float64) *tape {
	p.note(p.b.due(at(second)))
	return p
}

func (p *tape) offline(second float64) *tape {
	p.wait(second)
	return p.lost(second)
}

// lost is a link that was lost at some moment, now that everything else has
// been played.
func (p *tape) lost(second float64) *tape {
	p.note(p.b.end(p.tag, nil, at(second), sourceOffline, longest))
	return p
}

func (p *tape) stop() *tape {
	p.note(p.b.all())
	return p
}

func (p *tape) online(second float64) *tape {
	p.wait(second + resumeAfter.Seconds())
	p.note(p.b.resume(p.tag, nil, at(second)))
	return p
}

func (p *tape) is(want string) {
	p.t.Helper()
	if got := strings.Join(p.stored, " "); got != want {
		p.t.Errorf("stored  %s\nwanted  %s", got, want)
	}
}

const (
	hour    = 3600
	longest = models.DefaultHistorizeMaxIntervalS * time.Second // the installation's
)

// The question this began with: one message every eight hours.
func TestATagThatIsReadEveryEightHours(t *testing.T) {
	for _, mode := range []string{models.HistorizeOnChange, models.HistorizeAll, models.HistorizeInterval} {
		tag := &TagInfo{Mode: mode, MaxIntervalS: -1, Linear: true}
		if mode == models.HistorizeInterval {
			tag.MinIntervalMs = 60000
		}
		p := play(t, tag)
		// Not even an unchanged one is left out, for it was read again.
		p.read(0, 12.5, 0).read(8*hour, 12.5, 0).read(16*hour, 13.1, 0).read(24*hour, 13.1, 0)
		p.is("0:12.5 28800:12.5 57600:13.1 86400:13.1")
	}
	// Only when it changes, for who asks for that: the line stays flat until
	// the reading before the change.
	p := play(t, &TagInfo{MaxIntervalS: 0, Linear: true})
	p.read(0, 12.5, 0).read(8*hour, 12.5, 0).read(16*hour, 13.1, 0).read(24*hour, 13.1, 0)
	p.is("0:12.5 28800:12.5 57600:13.1")
}

func TestOnChange(t *testing.T) {
	quiet := func(tag *TagInfo) *tape { tag.MaxIntervalS = 0; return play(t, tag) }
	// Every change, and nothing that is none.
	quiet(&TagInfo{}).read(0, 5, 0).read(1, 5, 0).read(2, 6, 0).read(3, 5, 0).read(4, 5, 0).is("0:5 2:6 3:5")
	// A deadband counts from the last one stored, so a slow drift is seen.
	quiet(&TagInfo{HistorizeDeadband: 1}).read(0, 20, 0).read(1, 20.6, 0).read(2, 21.2, 0).read(3, 21.8, 0).read(4, 22.2, 0).is("0:20 2:21.2 4:22.2")
	// Its edge is a change, down as well as up.
	quiet(&TagInfo{HistorizeDeadband: 5}).read(0, 20, 0).read(1, 24.999, 0).read(2, 25, 0).read(3, 20, 0).is("0:20 2:25 3:20")
	// Text and states have no distance: see TestADeadbandIsForQuantities.
	quiet(&TagInfo{DataType: "STRING"}).read(0, "A", 0).read(1, "A", 0).read(2, "B", 0).is("0:A 2:B")
}

// An hour at 40 and then 80 is a step, not a climb of an hour; where the value
// is held until the next one there is nothing to add.
func TestTheReadingBeforeAChange(t *testing.T) {
	tag := func(linear bool) *TagInfo { return &TagInfo{Linear: linear, HistorizeDeadband: 1} }
	play(t, tag(true)).read(0, 40, 0).read(100, 40, 0).read(200, 40.5, 0).read(201, 80, 0).read(202, 90, 0).is("0:40 200:40.5 201:80 202:90")
	play(t, tag(false)).read(0, 40, 0).read(100, 40, 0).read(200, 40, 0).read(201, 80, 0).is("0:40 201:80")
	// Nor does it have to be a change of value: a level that was read for
	// an hour, and then could not be, was known until its last reading.
	play(t, tag(true)).read(0, 40, 0).read(200, 40, 0).read(300, nil, 2).is("0:40 200:40 300:x")
}

// While readings arrive one is stored now and then, changed or not: what is
// known to be steady is told from what went silent.
func TestAtLeastEvery(t *testing.T) {
	p := play(t, &TagInfo{MaxIntervalS: -1}) // the installation's: ten minutes
	for s := range 1500 {
		p.read(float64(s), 7, 0)
	}
	p.is("0:7 600:7 1200:7")
	p = play(t, &TagInfo{MaxIntervalS: 60, HistorizeDeadband: 5})
	for s := range 130 {
		p.read(float64(s), 7+float64(s%2), 0)
	}
	p.is("0:7 60:7 120:7")
}

func TestNoMoreOftenThan(t *testing.T) {
	// Of what comes sooner the last one is stored, when nothing follows it:
	// the 80 would otherwise not be there, and 40 would, for eight hours.
	tag := func(mode string) *TagInfo { return &TagInfo{Mode: mode, MinIntervalMs: 1000, Linear: true} }
	for _, mode := range []string{models.HistorizeOnChange, models.HistorizeAll} {
		play(t, tag(mode)).read(0, 40, 0).read(0.5, 80, 0).wait(1.4).is("0:40")
		play(t, tag(mode)).read(0, 40, 0).read(0.5, 80, 0).wait(1.5).read(8*hour, 81, 0).is("0:40 0.5:80 28800:81")
		// What follows takes its place.
		play(t, tag(mode)).read(0, 40, 0).read(0.5, 80, 0).read(1.1, 81, 0).wait(100).is("0:40 1.1:81")
	}
	// A value that is back where it was has nothing to say.
	play(t, tag(models.HistorizeOnChange)).read(0, 40, 0).read(0.3, 80, 0).read(0.6, 40, 0).wait(100).is("0:40")
	// Quality does not wait.
	play(t, tag(models.HistorizeOnChange)).read(0, 40, 0).read(0.3, 80, 0).read(0.6, nil, 2).read(0.7, 80, 0).is("0:40 0.3:80 0.6:x 0.7:80")
	// Nor does a stop: what waits is stored.
	p := play(t, tag(models.HistorizeOnChange)).read(0, 40, 0).read(0.5, 80, 0)
	p.stop()
	p.is("0:40 0.5:80")
}

func TestAtAnInterval(t *testing.T) {
	p := play(t, &TagInfo{Mode: models.HistorizeInterval, MinIntervalMs: 60000})
	for s := 0; s < 300; s += 7 { // never at the minute
		p.read(float64(s), s, 0)
	}
	p.is("0:0 63:63 126:126 182:182 245:245")
	// The source goes silent in the middle of one.
	play(t, &TagInfo{Mode: models.HistorizeInterval, MinIntervalMs: hour * 1000}).
		read(0, 5, 0).read(600, 80, 0).wait(8 * hour).is("0:5 600:80")
}

// ── Quality ──────────────────────────────────────────────────────────────────

func TestABadPeriodIsOneRow(t *testing.T) {
	for _, mode := range []string{models.HistorizeOnChange, models.HistorizeAll, models.HistorizeInterval} {
		play(t, &TagInfo{Mode: mode}).read(0, 5, 0).
			read(1, 0, 2).read(2, nil, 2).read(3, 0, 2).read(4000, nil, 2). // some drivers send 0 with it, some nothing
			read(4001, 5, 0).
			is("0:5 1:x 4001:5") // and it is over with the first good one, the same as before
	}
}

func TestAnUncertainValueIsAValue(t *testing.T) {
	play(t, &TagInfo{}).read(0, 5, 0).read(1, 5, 1).read(2, 5, 1).read(3, 6, 1).read(4, 6, 0).is("0:5 1:5~ 3:6~ 4:6")
}

func TestWhatIsNoValueIsBad(t *testing.T) {
	for _, c := range []struct {
		dataType string
		in       interface{}
		want     interface{}
	}{
		{"REAL", 20.5, 20.5}, {"REAL", float32(20.5), 20.5}, {"INT", int32(20), 20.0}, {"DINT", uint64(20), 20.0},
		{"REAL", " 20.5 ", 20.5}, {"BOOL", true, 1.0}, {"BOOL", false, 0.0}, {"REAL", 0.0, 0.0},
		{"BOOL", "ON", 1.0}, {"BOOL", "false", 0.0}, {"BOOL", " True ", 1.0}, {"INT", "off", 0.0},
		{"REAL", "on", nil}, {"REAL", "ERR", nil}, {"BOOL", "perhaps", nil}, {"REAL", nil, nil}, {"REAL", "", nil},
		{"REAL", math.NaN(), nil}, {"REAL", math.Inf(-1), nil}, {"REAL", "NaN", nil},
		// One of these stopped the rollups of every organization.
		{"REAL", 1e308, nil}, {"REAL", -1e101, nil}, {"REAL", 3.4e38, 3.4e38},
		{"REAL", map[string]interface{}{"a": 1}, nil},
		{"STRING", "ciclo A", "ciclo A"}, {"STRING", "", ""}, {"STRING", 7.0, "7"}, {"STRING", true, "true"}, {"STRING", nil, nil},
		{"STRING", "a\x00b\xff", "ab\uFFFD"},
	} {
		got, q := usable(c.in, 0, c.dataType)
		if got != c.want || (q == bad) != (c.want == nil) {
			t.Errorf("%v for a %s is %v with quality %d, wanted %v", c.in, c.dataType, got, q, c.want)
		}
	}
	if s, _ := usable(strings.Repeat("à", 5000), 0, "STRING"); len([]rune(s.(string))) != maxText {
		t.Errorf("a text of %d characters kept", len([]rune(s.(string))))
	}
	if v, q := usable(5.0, 1, "REAL"); v != 5.0 || q != uncertain {
		t.Errorf("an uncertain 5 is %v with quality %d", v, q)
	}
	if v, q := usable(5.0, 2, "REAL"); v != nil || q != bad {
		t.Errorf("a bad 5 is %v with quality %d", v, q)
	}
}

func TestADeadbandIsForQuantities(t *testing.T) {
	for _, c := range []struct {
		dataType string
		labeled  bool
		want     float64
	}{{"REAL", false, 5}, {"INT", false, 5}, {"INT", true, 0}, {"BOOL", false, 0}, {"STRING", false, 0}} {
		var tag TagInfo
		tag.stored(models.Historizing{Deadband: 5}, c.dataType, "auto", c.labeled)
		if tag.HistorizeDeadband != c.want || tag.Linear != (c.dataType == "REAL") {
			t.Errorf("%+v: deadband %g, straight line %v", c, tag.HistorizeDeadband, tag.Linear)
		}
	}
}

// ── Order ────────────────────────────────────────────────────────────────────

func TestReadingsThatComeLate(t *testing.T) {
	// A meter sends four hours of quarters in one message.
	p := play(t, &TagInfo{MaxIntervalS: -1, HistorizeDeadband: 5})
	for q := range 5 {
		p.late(5*hour, float64(q)*900, 20.0, 0)
	}
	p.is("0:20 900:20 1800:20 2700:20 3600:20")
	// A link that was down sends what it kept after what is going on now.
	play(t, &TagInfo{}).read(0, 5, 0).read(100, 7, 0).late(101, 50, 6, 0).late(102, 60, 5, 0).read(103, 7, 0).read(104, 8, 0).
		is("0:5 100:7 50:6 60:5 104:8")
	// The newer one was left out for being like the last: not any more.
	play(t, &TagInfo{}).read(0, 5, 0).read(100, 5, 0).late(101, 50, 6, 0).is("0:5 50:6 100:5")
}

func TestTheSameInstant(t *testing.T) {
	p := play(t, &TagInfo{Mode: models.HistorizeAll}).read(0, 5, 0).read(0, 5, 0).read(0, 6, 0).read(0, 6, 0)
	p.is("0:5 0:6")
	if p.rows[0].replace || !p.rows[1].replace {
		t.Error("a correction takes the place of what is there, a first reading does not")
	}
}

// ── The gateway's link ───────────────────────────────────────────────────────

// Ten seconds without a gateway were eight hours without a value.
func TestALinkThatIsLostForAMoment(t *testing.T) {
	play(t, &TagInfo{Linear: true}).read(0, 5, 0).offline(100).offline(160).online(110).online(200).read(8*hour, 5, 0).
		is("0:5 100:x 110:5~ 28800:5")
	// The gateway sends its values itself: nothing to take up again.
	play(t, &TagInfo{}).read(0, 5, 0).offline(100).read(111, 6, 0).online(110).is("0:5 100:x 111:6")
	// It is back, and cannot read this one.
	play(t, &TagInfo{}).read(0, 5, 0).offline(100).read(111, nil, 2).online(110).is("0:5 100:x")
	// It could not before.
	play(t, &TagInfo{}).read(0, 5, 0).read(50, nil, 2).offline(100).online(110).is("0:5 50:x")
	// What was read last is known until it was read, not only until it was
	// stored; and one that waited is not lost.
	play(t, &TagInfo{Linear: true}).read(0, 5, 0).read(90, 5, 0).offline(100).is("0:5 90:5 100:x")
	play(t, &TagInfo{MinIntervalMs: 1000}).read(0, 5, 0).read(0.5, 6, 0).offline(0.6).online(10).is("0:5 0.5:6 0.6:x 10:6~")
	// A tag nobody has heard from has nothing to end.
	play(t, &TagInfo{}).offline(100).online(110).is("")
	// A device whose clock is a little ahead.
	play(t, &TagInfo{}).late(99, 101, 5, 0).offline(100).is("101:5 101.001:x")
}

// The event waited for the database, and the gateway was back meanwhile.
func TestALinkLostInThePast(t *testing.T) {
	p := play(t, &TagInfo{}).read(0, 5, 0).read(200, 6, 0)
	p.lost(100).read(201, 6, 0).is("0:5 200:6 100:x")
}

// ── The switch ───────────────────────────────────────────────────────────────

func TestSwitchingTheHistory(t *testing.T) {
	p := play(t, &TagInfo{}).read(0, 5, 0)
	live := reading{at: at(0).UnixMilli(), value: 5.0, source: "mqtt"}
	p.note(p.b.end(p.tag, nil, at(100), sourceOff, longest))
	p.note(p.b.end(p.tag, nil, at(150), sourceOff, longest))
	p.note(p.b.begin(p.tag, nil, live, at(200)))
	p.note(p.b.begin(p.tag, nil, live, at(250)))
	p.read(300, 5, 0).is("0:5 100:x 200:5")
	// Never stored before: it is its own reading, of its own time.
	p = play(t, &TagInfo{})
	p.note(p.b.begin(p.tag, nil, live, at(200)))
	p.is("0:5")
	// Switched off while its gateway was away: that does not bring it back.
	p = play(t, &TagInfo{}).read(0, 5, 0).offline(50)
	p.note(p.b.end(p.tag, nil, at(100), sourceOff, longest))
	p.online(110).is("0:5 50:x")
}

// ── The next process ─────────────────────────────────────────────────────────

// memStore is a Redis of a map.
type memStore struct{ m map[string]string }

func (r *memStore) SetMany(values map[string]string, _ time.Duration) error {
	for k, v := range values {
		r.m[k] = v
	}
	return nil
}

func (r *memStore) Get(key string) (string, error) { return (&fakeCache{r.m}).Get(key) }

func (r *memStore) SetFields(key string, fields map[string]string) error {
	all := r.GetFields(key)
	for f, v := range fields {
		all[f] = v
	}
	return r.setFields(key, all)
}

func (r *memStore) DeleteFields(key string, fields []string) error {
	all := r.GetFields(key)
	for _, f := range fields {
		delete(all, f)
	}
	return r.setFields(key, all)
}

func (r *memStore) GetFields(key string) map[string]string {
	all := map[string]string{}
	_ = json.Unmarshal([]byte(r.m[key]), &all)
	return all
}

func (r *memStore) setFields(key string, all map[string]string) error {
	b, err := json.Marshal(all)
	r.m[key] = string(b)
	return err
}

// Redis hears of a value after its row is safe, never before; the next process
// goes on from there, and doubts it when the last one was killed.
func TestTheNextProcessGoesOnFromWhatWasStored(t *testing.T) {
	store := &memStore{m: map[string]string{}}
	tag := &TagInfo{ID: 1, Historize: true}
	offer := func(b *baselines, second float64, v interface{}) []historyRow {
		return b.offer(tag, store, reading{at: at(second).UnixMilli(), value: v}, at(second), 0)
	}
	var first baselines
	rows := offer(&first, 0, 5.0)
	if err := first.save(store); err != nil || len(rows) != 1 || len(store.m) != 0 {
		t.Fatalf("Redis was told of a value that is not stored: %v %v", store.m, err)
	}
	rows[0].done(nil)
	if err := first.save(store); err != nil || len(store.m) != 1 {
		t.Fatalf("Redis was not told of a stored value: %v %v", store.m, err)
	}
	if n := len(offer(&baselines{}, 1, 5.0)); n != 0 {
		t.Error("an unchanged value kept after a clean stop")
	}
	killed := &baselines{suspect: true}
	if n := len(offer(killed, 0, 5.0)); n != 0 {
		t.Error("the very row Redis has, kept again")
	}
	if n := len(offer(killed, 1, 5.0)); n != 1 {
		t.Error("after a crash the last stored value is not known for sure, and the next one was left out")
	}
	if n := len(offer(killed, 2, 5.0)); n != 0 {
		t.Error("and the one after it is compared as always")
	}

	// The gateway was away when the process stopped, and is back.
	for _, r := range first.end(tag, store, at(10), sourceOffline, 0) {
		r.done(nil)
	}
	if err := first.save(store); err != nil {
		t.Fatal(err)
	}
	p := play(t, &TagInfo{})
	p.note(p.b.resume(p.tag, store, at(20)))
	p.is("20:5~")
	// Rubbish costs no reading.
	store.m[lastRowKey(1)] = "{not json"
	if n := len(offer(&baselines{}, 30, 5.0)); n != 1 {
		t.Error("an unreadable entry cost a reading")
	}
}

// ── All together ─────────────────────────────────────────────────────────────

// Whatever the settings, what is stored says what was read: at the instant of
// every reading the stored rows give its value, within the deadband, and none
// where there was none. (Where the line is straight, within twice as much: it
// goes from one end of the deadband to the other, past a reading that was at
// the first.)
func TestTheRowsSayWhatWasRead(t *testing.T) {
	for seed := range uint64(2000) {
		r := rand.New(rand.NewPCG(seed, 1))
		tag := &TagInfo{Linear: r.IntN(2) == 0, MaxIntervalS: []int{-1, 0, 30}[r.IntN(3)], HistorizeDeadband: []float64{0, 1, 3}[r.IntN(3)]}
		p := play(t, tag)
		allowed := tag.HistorizeDeadband
		if tag.Linear {
			allowed *= 2
		}
		type read struct {
			ms int64
			v  float64
			q  int
		}
		var all []read
		second, v := 0.0, 50.0
		for range 200 {
			second += []float64{0.1, 1, 10, 700}[r.IntN(4)]
			if r.IntN(3) == 0 {
				v += float64(r.IntN(9) - 4)
			}
			q := 0
			if r.IntN(12) == 0 {
				q = 1 + r.IntN(2)
			}
			p.read(second, v, q)
			all = append(all, read{at(second).UnixMilli(), v, q})
		}
		for _, x := range all {
			got, q := valueAt(p.rows, x.ms, tag.Linear)
			if q != x.q || q != bad && math.Abs(got-x.v) > allowed+1e-9 {
				js, _ := json.Marshal(tag)
				t.Fatalf("seed %d, %s: at %d the rows say %g (quality %d), it was %g (%d)", seed, js, x.ms-t0.UnixMilli(), got, q, x.v, x.q)
			}
		}
	}
}

// valueAt reads the rows as internal/history does.
func valueAt(rows []historyRow, ms int64, linear bool) (float64, int) {
	i := -1
	for j := range rows {
		if rows[j].at.UnixMilli() <= ms {
			i = j
		}
	}
	a := &rows[i]
	if !linear || a.quality == bad || i+1 == len(rows) || rows[i+1].quality == bad {
		return a.value.Float64, a.quality
	}
	b := &rows[i+1]
	x := float64(ms-a.at.UnixMilli()) / float64(b.at.UnixMilli()-a.at.UnixMilli())
	return a.value.Float64 + x*(b.value.Float64-a.value.Float64), a.quality
}
