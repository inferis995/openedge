package main

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// What does not come in order: a gateway that sends what it kept, a reading
// that is corrected, a source that says nothing while nothing changes, a
// process that was killed.

func (p *tape) lateReadings(arrives float64, step float64, readings ...float64) *tape {
	for i := 0; i < len(readings); i += 2 {
		p.late(arrives+float64(i/2)*step, readings[i], readings[i+1], 0)
	}
	return p
}

// What a gateway read while its link was lost comes when it is back, or a
// quarter of an hour later. The value taken up again is the last of that, or a
// meter would go back to what it was and count it all a second time.
func TestWhatWasReadWhileTheLinkWasLost(t *testing.T) {
	meter := func() *tape {
		return play(t, &TagInfo{MaxIntervalS: -1}).read(0, 90, 0).read(50, 100, 0).offline(100)
	}
	increase := func(p *tape) (sum float64) {
		last := math.NaN()
		for _, r := range inOrder(p.rows) {
			if r.value.Valid {
				if r.value.Float64 > last {
					sum += r.value.Float64 - last
				}
				last = r.value.Float64
			}
		}
		return sum
	}
	// It comes before the value is taken up again,
	p := meter()
	p.lateReadings(3602, 1, 1200, 110.0, 2400, 120.0, 3590, 130.0).online(3600).read(3660, 131, 0)
	p.is("0:90 50:100 100:x 1200:110 2400:120 3590:130 3660:131")
	if got := increase(p); got != 41 {
		t.Errorf("the meter counted %g, not 41", got)
	}
	// after that,
	p = meter().online(3600)
	p.lateReadings(3620, 1, 1200, 110.0, 2400, 120.0, 3590, 130.0).read(3660, 131, 0)
	p.is("0:90 50:100 100:x 3600:100~ 1200:110 3600:110~ 2400:120 3600:120~ 3590:130 3600:130~ 3660:131")
	if got := increase(p); got != 41 {
		t.Errorf("the meter counted %g, not 41", got)
	}
	// or when the live readings have begun again.
	p = meter().online(3600).read(3630, 131, 0)
	p.lateReadings(3631, 1, 1200, 110.0, 2400, 120.0, 3590, 130.0)
	if got := increase(p); got != 41 {
		t.Errorf("the meter counted %g, not 41: %v", got, p.stored)
	}
	// A cut of a minute: what was read before the broker noticed it.
	play(t, &TagInfo{}).read(0, 100, 0).offline(100).lateReadings(111, 1, 80, 130.0).online(110).
		is("0:100 100:x 80:130 110:130~")
	// It was not to be read at the end.
	play(t, &TagInfo{}).read(0, 100, 0).offline(100).online(110).late(130, 105, nil, 2).
		is("0:100 100:x 110:100~ 105:x 110:x")
}

// inOrder is the rows as the history has them: one for each instant, the last
// one that was to take its place.
func inOrder(rows []historyRow) []historyRow {
	var out []historyRow
next:
	for n := range rows {
		r, at := &rows[n], len(out)
		for i := range out {
			if out[i].at.Equal(r.at) {
				if r.replace {
					out[i] = *r
				}
				continue next
			}
			if out[i].at.After(r.at) {
				at = i
				break
			}
		}
		out = append(out[:at], append([]historyRow{*r}, out[at:]...)...)
	}
	return out
}

// A reading that is stored late may come between one that is stored and those
// after it that were not, for being like it.
func TestALateReadingAndTheOnesLeftOut(t *testing.T) {
	// A correction of the last one, with another waiting.
	play(t, &TagInfo{MinIntervalMs: 1000}).read(0, 40, 0).read(0.5, 80, 0).late(0.7, 0, 41, 0).wait(100).is("0:40 0:41 0.5:80")
	play(t, &TagInfo{}).read(0, 5, 0).read(300, 5, 0).late(301, 0, 6, 0).is("0:5 0:6 300:5")
	// Bad at 10 and at 20, and good in between.
	play(t, &TagInfo{}).read(0, 5, 0).read(10, nil, 2).read(20, nil, 2).late(21, 15, 6, 0).is("0:5 10:x 15:6 20:x")
	// An hour of 5, and one 6 after the first minute.
	play(t, &TagInfo{MaxIntervalS: 0}).read(0, 5, 0).read(60, 5, 0).read(3600, 5, 0).late(3601, 50, 6, 0).is("0:5 50:6 60:5")
}

// A period that could not be read is one row in a backlog too, and another one
// is another row.
func TestTheBadPeriodsOfABacklog(t *testing.T) {
	play(t, &TagInfo{}).read(0, 5, 0).read(10, 5, 2).read(20, 6, 0).read(30, 7, 0).read(100, 8, 0).
		late(101, 60, 9, 0).late(102, 50, nil, 2).is("0:5 10:x 20:6 30:7 100:8 60:9 50:x")
	// With what is going on now in between.
	play(t, &TagInfo{}).read(1000, 7, 0).late(1001, 10, nil, 2).read(1002, 8, 0).late(1003, 20, nil, 2).read(1004, 9, 0).late(1005, 30, nil, 2).
		is("1000:7 10:x 1002:8 1004:9")
}

// Bad with the time of the last good reading, as some drivers say it.
func TestBadAtTheTimeOfTheLastReading(t *testing.T) {
	p := play(t, &TagInfo{}).read(0, 5, 0).read(60, 5, 0)
	p.late(100, 60, 5, 2).late(160, 60, 5, 2).read(200, 5, 0)
	p.is("0:5 100:x 200:5")
}

// ── A source that says only what changed ─────────────────────────────────────

func TestASourceThatSendsOnlyChanges(t *testing.T) {
	tag := func() *TagInfo { return &TagInfo{Linear: true, ByException: true, ScanMs: 1000, SourceBand: 0.5} }
	// An hour at 40: nothing came, for nothing changed.
	play(t, tag()).read(0, 40, 0).read(hour, 80, 0).read(hour+1, 90, 0).is("0:40 3599:40 3600:80 3601:90")
	all := tag()
	all.Mode = models.HistorizeAll
	play(t, all).read(0, 40, 0).read(hour, 80, 0).is("0:40 3599:40 3600:80")
	// A slow climb comes step by step, each as large as what is a change.
	play(t, tag()).read(0, 40, 0).read(100, 40.2, 0).read(200, 40.4, 0).read(300, 40.7, 0).is("0:40 100:40.2 200:40.4 300:40.7")
	// Whoever sends when it likes may have been silent, and nobody knows.
	play(t, &TagInfo{Linear: true}).read(0, 40, 0).read(hour, 80, 0).is("0:40 3600:80")
	// What was heard last was a bad one, or its gateway went away.
	play(t, tag()).read(0, 40, 0).read(10, nil, 2).read(hour, 80, 0).is("0:40 10:x 3600:80")
	play(t, tag()).read(0, 40, 0).offline(100).online(200).read(hour, 80, 0).is("0:40 100:x 200:40~ 3599:40~ 3600:80")
	// Where the value is held until the next one there is nothing to add.
	held := tag()
	held.Linear = false
	play(t, held).read(0, 40, 0).read(hour, 80, 0).is("0:40 3600:80")
	// A tag read once a minute was not silent in between, whatever the rate of
	// its gateway; and one with a deadband of its own goes by steps of that.
	s := historian(t, nil)
	s.sources = map[int]source{1: {scanMs: 1000, polled: true}}
	slow := &TagInfo{Linear: true, GatewayID: 1, OwnScanMs: 60_000}
	s.sourced(slow, "mqtt")
	play(t, slow).read(0, 10, 0).read(60, 20, 0).read(120, 30, 0).is("0:10 60:20 120:30")
	steps := &TagInfo{Linear: true, GatewayID: 1, PublishDeadband: 5}
	s.sourced(steps, "mqtt")
	play(t, steps).read(0, 10, 0).read(100, 16, 0).read(200, 40, 0).is("0:10 100:16 199:16 200:40")
}

// A driver reads every second and sends what is a change to it: at each of its
// readings, sent or not, the rows give the value within twice of that, but for
// the ten seconds before a change.
func TestTheRowsSayWhatWasNotSent(t *testing.T) {
	const band = 1.0
	for seed := range uint64(500) {
		r := rand.New(rand.NewPCG(seed, 3))
		p := play(t, &TagInfo{Linear: true, MaxIntervalS: []int{-1, 0}[r.IntN(2)], ByException: true, ScanMs: 1000, HistorizeDeadband: band})
		type scan struct {
			second int
			v      float64
			change int // the second of the next reading sent
		}
		var scans []scan
		v, slope, sent := 50.0, 0.0, math.Inf(1)
		for s := range 5000 {
			switch r.IntN(400) {
			case 0:
				v += float64(r.IntN(80) - 40)
			case 1:
				slope = float64(r.IntN(3)-1) / 100
			}
			v += slope
			scans = append(scans, scan{second: s, v: v, change: math.MaxInt})
			if math.Abs(v-sent) >= band {
				p.read(float64(s), v, 0)
				sent = v
				for i := len(scans) - 1; i >= 0 && scans[i].change == math.MaxInt; i-- {
					scans[i].change = s
				}
			}
		}
		rows := inOrder(p.rows)
		for _, x := range scans {
			if d := x.change - x.second; d > 0 && d <= 11 {
				continue
			}
			if got, _ := valueAt(rows, at(float64(x.second)).UnixMilli(), true); math.Abs(got-x.v) > 3*band {
				t.Fatalf("seed %d: at %d the rows say %g, it was %g\n%v", seed, x.second, got, x.v, p.stored)
			}
		}
	}
}

// ── The next process ─────────────────────────────────────────────────────────

// restarted is the tape with the next process, that has what Redis was told.
func (p *tape) restarted(store *memStore, killed bool) *tape {
	p.t.Helper()
	if !killed {
		p.stop()
	}
	if err := p.b.save(store); err != nil {
		p.t.Fatal(err)
	}
	if err := p.b.saveWaiting(store); err != nil {
		p.t.Fatal(err)
	}
	p.b = &baselines{suspect: killed}
	p.b.takeWaiting(store.GetFields(waitingKey), store)
	p.b.get(p.tag.ID, store)
	return p
}

func TestARestart(t *testing.T) {
	redis := func() *memStore { return &memStore{m: map[string]string{}} }
	// Killed while the gateway was away: the mark is written again, for the
	// state may be older than the rows, and the value is not forgotten.
	play(t, &TagInfo{}).read(0, 5, 0).offline(100).restarted(redis(), true).offline(200).online(300).
		is("0:5 100:x 200:x 300:5~")
	play(t, &TagInfo{}).read(0, 5, 0).offline(100).restarted(redis(), false).offline(200).online(300).
		is("0:5 100:x 300:5~")
	// What was read meanwhile, after the restart.
	play(t, &TagInfo{}).read(0, 5, 0).offline(100).online(300).restarted(redis(), false).late(400, 250, 7, 0).
		is("0:5 100:x 300:5~ 250:7 300:7~")
	// Killed with a reading that had to wait an hour.
	hourly := func() *TagInfo { return &TagInfo{Mode: models.HistorizeAll, MinIntervalMs: hour * 1000} }
	play(t, hourly()).read(0, 40, 0).read(1, 80, 0).restarted(redis(), true).wait(hour).wait(8 * hour).is("0:40 1:80")
	store := redis()
	play(t, hourly()).read(0, 40, 0).read(1, 80, 0).restarted(store, false).wait(8 * hour).is("0:40 1:80")
	if left := store.GetFields(waitingKey); len(left) != 0 {
		t.Errorf("still waiting for the next process: %v", left)
	}
	// Three days at 40 and a jump: the 40 was read until a minute before. An
	// ordinary restart is not worth a row for every tag.
	steady := &TagInfo{Linear: true}
	p := play(t, steady)
	for s := range 100 {
		p.read(float64(s)*3000, 40, 0)
	}
	p.restarted(redis(), false).read(300_000, 80, 0).is("0:40 297000:40 300000:80")
	play(t, &TagInfo{Linear: true}).read(0, 40, 0).read(60, 40, 0).restarted(redis(), false).is("0:40")
}

// A row that waited on disk is written after those that did not, and Redis is
// not told of it any more.
func TestRedisIsNotSetBack(t *testing.T) {
	store := &memStore{m: map[string]string{}}
	b, tag := &baselines{}, &TagInfo{ID: 1, Historize: true}
	offer := func(second, v float64) historyRow {
		return b.offer(tag, store, reading{at: at(second).UnixMilli(), value: v}, at(second), 0)[0]
	}
	five, six := offer(0, 5), offer(1, 6)
	six.done(nil)
	if err := b.save(store); err != nil {
		t.Fatal(err)
	}
	five.done(nil)
	if err := b.save(store); err != nil {
		t.Fatal(err)
	}
	if last := (&baselines{}).get(1, store); last.value != 6.0 {
		t.Errorf("Redis has %v, the last one stored is 6", last.value)
	}
}

// The state of a tag, from its rows.
func TestATagIsKnownFromItsRows(t *testing.T) {
	r := func(second float64, v interface{}, q int, source string) reading {
		return reading{at: at(second).UnixMilli(), value: v, quality: q, source: source}
	}
	next := func(rows ...reading) *tape {
		p := play(t, &TagInfo{})
		p.b.suspect = true
		p.b.adopt(1, rows)
		return p
	}
	next(r(100, nil, bad, sourceOffline), r(50, 7.0, good, "mqtt")).offline(200).online(300).is("300:7~")
	next(r(100, 7.0, uncertain, sourceHeld), r(90, nil, bad, sourceOffline), r(50, 7.0, good, "mqtt")).late(200, 70, 8, 0).is("70:8 100:8~")
	next(r(100, 7.0, good, "mqtt"), r(50, 8.0, good, "mqtt")).read(200, 7, 0).offline(300).is("200:7 300:x")
	next(r(100, nil, bad, sourceOff), r(50, 7.0, good, "mqtt")).offline(200).online(300).is("")
	next(r(100, nil, bad, "mqtt"), r(50, 7.0, good, "mqtt")).offline(200).online(300).is("")
	next().read(200, 7, 0).offline(300).is("200:7 300:x")
}

// ── All together ─────────────────────────────────────────────────────────────

// Whatever comes late, twice or corrected: at the instant of every reading the
// rows give its value.
func TestTheRowsSayWhatWasReadWhateverTheOrder(t *testing.T) {
	for seed := range uint64(3000) {
		r := rand.New(rand.NewPCG(seed, 2))
		tag := &TagInfo{MaxIntervalS: []int{-1, 0, 30}[r.IntN(3)], Linear: r.IntN(2) == 0}
		p := play(t, tag)
		type read struct {
			second, v float64
			q         int
		}
		var all []read
		second, v := 0.0, 50.0
		for range 60 {
			second += []float64{1, 10, 700}[r.IntN(3)]
			if r.IntN(2) == 0 {
				v = float64(r.IntN(4))
			}
			q := good
			if r.IntN(8) == 0 {
				q = bad
			}
			all = append(all, read{second, v, q})
		}
		// Runs of them are kept somewhere and arrive after the ones that follow.
		order := append([]read(nil), all...)
		late := map[float64]bool{}
		for range 5 {
			from, n, by := r.IntN(40), 1+r.IntN(8), 1+r.IntN(10)
			run := append([]read(nil), order[from:from+n]...)
			rest := append(append([]read(nil), order[:from]...), order[from+n:]...)
			order = append(append(append([]read(nil), rest[:from+by]...), run...), rest[from+by:]...)
			for _, x := range run {
				late[x.second] = true
			}
		}
		now := 0.0
		for _, x := range order {
			now = max(now, x.second)
			p.late(now, x.second, x.v, x.q)
			if r.IntN(10) == 0 {
				p.late(now, x.second, x.v, x.q)
			}
		}
		rows := inOrder(p.rows)
		// Between a reading that came late and the rows around it one may have
		// been left out for being like the row before, and forgotten since.
		for _, x := range all {
			if besideALateRow(rows, at(x.second), late, tag.Linear) {
				continue
			}
			got, q := valueAt(rows, at(x.second).UnixMilli(), tag.Linear)
			if (q == bad) != (x.q == bad) || q != bad && math.Abs(got-x.v) > 1e-9 {
				t.Fatalf("seed %d, linear %v, at least every %d: at %g the rows say %g (quality %d), it was %g (%d)\norder %v\nstored %v",
					seed, tag.Linear, tag.MaxIntervalS, x.second, got, q, x.v, x.q, order, p.stored)
			}
		}
	}
}

// besideALateRow: the row before an instant came late, or the one after it
// where the line goes to that. A row at the instant is beside nothing.
func besideALateRow(rows []historyRow, t time.Time, late map[float64]bool, linear bool) bool {
	isLate := func(r *historyRow) bool { return late[r.at.Sub(t0).Seconds()] }
	for i := range rows {
		switch {
		case rows[i].at.Equal(t):
			return false
		case rows[i].at.After(t):
			return i > 0 && isLate(&rows[i-1]) || linear && isLate(&rows[i])
		}
	}
	return len(rows) > 0 && isLate(&rows[len(rows)-1])
}
