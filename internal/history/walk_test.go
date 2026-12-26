package history

import (
	"math"
	"math/rand"
	"testing"
)

func near(a, b float64) bool {
	if math.IsNaN(a) || math.IsNaN(b) {
		return math.IsNaN(a) && math.IsNaN(b)
	}
	return math.Abs(a-b) <= 1e-6*(1+math.Abs(a)+math.Abs(b))
}

const h = int64(msPerHour)

// run walks readings (time, value; NaN is bad) over bounds.
func run(line Line, bounds []int64, now int64, rs ...[2]float64) []Bucket {
	w := newWalker(line, bounds, now)
	var next *group
	for _, r := range rs {
		t, v := int64(r[0]), r[1]
		g := badReading(t)
		if !math.IsNaN(v) {
			g = reading(t, v, false)
		}
		switch {
		case t < w.start():
			w.before(t, v)
		case t >= w.end():
			if next == nil {
				next = &g
			}
		default:
			w.add(&g)
		}
	}
	w.after(next)
	return w.buckets
}

// A tag that sends one message every eight hours has a value in every hour.
func TestOneReadingEveryEightHours(t *testing.T) {
	var bounds []int64
	for i := int64(0); i <= 24; i++ {
		bounds = append(bounds, i*h)
	}
	rs := [][2]float64{{float64(-3 * h), 7}, {float64(5 * h), 8}, {float64(13 * h), 6}, {float64(21 * h), 9}}
	held := run(Step, bounds, 100*h, rs...)
	for i, b := range held {
		want := 7.0
		switch {
		case i >= 21:
			want = 9
		case i >= 13:
			want = 6
		case i >= 5:
			want = 8
		}
		if !near(b.Avg(), want) || !near(b.At, want) || b.GoodMs != h || b.PercentGood() != 100 {
			t.Errorf("hour %d: avg %v at %v good %v, want %v", i, b.Avg(), b.At, b.GoodMs, want)
		}
	}
	line := run(Linear, bounds, 100*h, append(rs, [2]float64{float64(29 * h), 5})...)
	if !near(line[9].At, 7) || !near(line[23].Last, 9-4*3.0/8) || !near(line[0].At, 7+3.0/8) {
		t.Errorf("straight line: at 9 h %v, at the end %v, at the start %v", line[9].At, line[23].Last, line[0].At)
	}
}

func TestBadReadingEndsAValue(t *testing.T) {
	nan := math.NaN()
	for _, line := range []Line{Step, Linear} {
		b := run(line, []int64{0, 10 * h}, 100*h,
			[2]float64{0, 4}, [2]float64{float64(2 * h), nan}, [2]float64{float64(6 * h), 8})[0]
		if b.GoodMs != 6*h || b.BadMs != 4*h || !near(b.Avg(), (4*2+8*4)/6.0) || b.Count != 2 || b.Bad != 1 {
			t.Errorf("%s: %+v avg %v", line, b, b.Avg())
		}
		if !near(b.PercentGood(), 60) {
			t.Errorf("%s: %v %% good", line, b.PercentGood())
		}
	}
}

// Nothing is known before the first reading there ever was, nor after now.
func TestUnknownTimeIsNotGoodNorBad(t *testing.T) {
	b := run(Step, []int64{0, 10 * h}, 7*h, [2]float64{float64(3 * h), 5})[0]
	if b.GoodMs != 4*h || b.BadMs != 0 || !near(b.Avg(), 5) || !math.IsNaN(b.At) {
		t.Errorf("%+v", b)
	}
	if e := run(Step, []int64{0, h}, 5*h)[0]; e.GoodMs != 0 || !math.IsNaN(e.Avg()) || !math.IsNaN(e.PercentGood()) {
		t.Errorf("no readings: %+v", e)
	}
}

func TestCounterResets(t *testing.T) {
	rs := [][2]float64{{0, 100}, {float64(2 * h), 140}, {float64(4 * h), 10}, {float64(6 * h), 30}}
	// 40 up, reset and 10, 20 up.
	if b := run(Step, []int64{0, 8 * h}, 100*h, rs...)[0]; !near(b.Counter, 70) {
		t.Errorf("counter %v, want 70", b.Counter)
	}
	bounds := []int64{0, h, 2 * h, 3 * h, 4 * h, 8 * h}
	want := []float64{20, 20, 5, 5, 20}
	for i, b := range run(Linear, bounds, 100*h, rs...) {
		if !near(b.Counter, want[i]) {
			t.Errorf("interval %d: %v, want %v", i, b.Counter, want[i])
		}
	}
}

// Against a value looked up every minute: random readings, intervals and gaps.
//
//nolint:gocyclo // every figure of a bucket against the slow way
func TestAgainstBruteForce(t *testing.T) {
	const minute = int64(60_000)
	rng := rand.New(rand.NewSource(1)) // #nosec G404 -- test data
	for round := 0; round < 300; round++ {
		line := []Line{Step, Linear}[round%2]
		bounds := []int64{0}
		for bounds[len(bounds)-1] < 2000*minute {
			bounds = append(bounds, bounds[len(bounds)-1]+int64(1+rng.Intn(300))*minute)
		}
		now := int64(rng.Intn(4000)) * minute
		if round%3 > 0 {
			now = 1 << 50
		}
		var rs [][2]float64
		for at := int64(-500+rng.Intn(1500)) * minute; at < 3000*minute; at += int64(1+rng.Intn(1+rng.Intn(400))) * minute {
			if at > now {
				break
			}
			v := math.Round(rng.Float64()*1000) / 10
			if rng.Intn(7) == 0 {
				v = math.NaN()
			}
			rs = append(rs, [2]float64{float64(at), v})
		}
		// The value over the minute that begins at t, as its average.
		value := func(t int64) (v float64, known bool) {
			i := -1
			for i+1 < len(rs) && int64(rs[i+1][0]) <= t {
				i++
			}
			if i < 0 || t >= now && i == len(rs)-1 {
				return 0, false
			}
			v = rs[i][1]
			if line == Linear && i+1 < len(rs) && !math.IsNaN(rs[i+1][1]) {
				v += (rs[i+1][1] - v) * (float64(t+minute/2) - rs[i][0]) / (rs[i+1][0] - rs[i][0])
			}
			return v, true
		}
		for i, b := range run(line, bounds, now, rs...) {
			var sum float64
			var good, bad int64
			for t := b.Start; t < b.End; t += minute {
				v, known := value(t)
				switch {
				case !known:
				case math.IsNaN(v):
					bad += minute
				default:
					good += minute
					sum += v
				}
			}
			avg := math.NaN()
			if good > 0 {
				avg = sum / float64(good/minute)
			}
			if good != b.GoodMs || bad != b.BadMs || good > 0 && !near(avg, b.Avg()) {
				t.Fatalf("round %d %s interval %d: good %d bad %d avg %v, want %d %d %v", round, line, i, b.GoodMs, b.BadMs, b.Avg(), good, bad, avg)
			}
		}
	}
}

// A rollup's buckets give what its readings give, but for the instants inside.
func TestGroupsOfReadings(t *testing.T) {
	const s = int64(1000)
	var raw []group
	for i := int64(0); i < 3600; i++ {
		raw = append(raw, reading(i*s, 50+10*math.Sin(float64(i)/200), false))
	}
	one, minutes := newWalker(Linear, []int64{0, h / 2, h}, h), newWalker(Linear, []int64{0, h / 2, h}, h)
	for i := range raw {
		g := raw[i]
		one.add(&g)
	}
	for i := 0; i < len(raw); i += 60 {
		g := raw[i]
		for _, r := range raw[i+1 : i+60] {
			g.t1, g.last = r.t1, r.last
			g.sum, g.sumSq, g.n = g.sum+r.sum, g.sumSq+r.sumSq, g.n+1
			g.min, g.max = math.Min(g.min, r.min), math.Max(g.max, r.max)
		}
		minutes.add(&g)
	}
	one.after(nil)
	minutes.after(nil)
	for i := range one.buckets {
		a, b := one.buckets[i], minutes.buckets[i]
		if math.Abs(a.Avg()-b.Avg()) > 1e-3 || a.Min != b.Min || a.Max != b.Max || a.Count != b.Count || a.GoodMs != b.GoodMs ||
			math.Abs(a.StdDev()-b.StdDev()) > 1e-2 {
			t.Errorf("half %d: %+v avg %v sd %v\n%+v avg %v sd %v", i, a, a.Avg(), a.StdDev(), b, b.Avg(), b.StdDev())
		}
	}
}
