package history

import (
	"context"
	"math"
	"testing"
	"time"
)

func TestAdvance(t *testing.T) {
	for _, c := range []struct {
		name               string
		prev, cur, largest float64
		want               float64
	}{
		{"up", 10, 14, 0, 4},
		{"still", 10, 10, 0, 0},
		{"reset", 10, 5, 0, 5},
		{"reset to zero", 5000, 0, 0, 0},
		{"16 bits", 65530, 4, 0, 10},
		{"32 bits", math.MaxUint32, 9, 0, 10},
		{"16 bits with a sign", 32767, -32768, 0, 1},
		{"six digits", 999_998, 1, 999_999, 3},
		{"above its largest value", 120, 7, 99, 7},
		{"trembles", 1000, 999.9, 0, 0},
		{"trembles, with a largest value", 1000, 999.9, 9999, 0},
		{"after a bad one", math.NaN(), 7, 0, 0},
	} {
		if got := Advance(c.prev, c.cur, c.largest); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func (f *fixture) windows(id int, in map[int]Band, w ...Window) []Bucket {
	f.t.Helper()
	out, err := f.Windows(context.Background(), []*Tag{f.tag(id)}, w, in)
	if err != nil {
		f.t.Fatal(err)
	}
	return out[0]
}

// A measure every eight hours: 10 at 6, 20 at 14, 40 at 22. The shift from 8
// to 16 begins and ends between two of them.
func TestWindowBetweenRareReadings(t *testing.T) {
	f := testStore(t)
	d := testNow.Add(-48 * time.Hour).Truncate(24 * time.Hour)
	at := func(h int) time.Time { return d.Add(time.Duration(h) * time.Hour) }
	f.h.Put(2, at(6), 10)
	f.h.Put(2, at(14), 20)
	f.h.Put(2, at(22), 40)
	shift := Window{at(8), at(16)}
	b := f.windows(2, map[int]Band{2: {15, 100}}, shift)[0]
	if v := Average.Of(&b); !within(v, 17.8125, 1e-9) {
		t.Errorf("average %v", v)
	}
	if v := time.Duration(b.InMs) * time.Millisecond; v != 6*time.Hour { // from 10, when the line reaches 15
		t.Errorf("%v above 15", v)
	}
	// The same values, held.
	tag := *f.tag(2)
	tag.Line = Step
	out, err := f.Windows(context.Background(), []*Tag{&tag}, []Window{shift}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v := Average.Of(&out[0][0]); !within(v, 12.5, 1e-9) {
		t.Errorf("held average %v", v)
	}
	if b := out[0][0]; b.GoodMs != (8*time.Hour).Milliseconds() || b.Count != 1 {
		t.Errorf("%+v", b)
	}
}

func TestWindowsApartAndOverlapping(t *testing.T) {
	f := testStore(t)
	d := testNow.Add(-48 * time.Hour).Truncate(24 * time.Hour)
	at := func(h float64) time.Time { return d.Add(time.Duration(h * float64(time.Hour))) }
	// On from the evening before to 3, from 5 to 6, and from 20 on; the
	// gateway is away from 22 to 23.
	f.h.Put(3, at(-4), 1)
	f.h.Put(3, at(3), 0)
	f.h.Put(3, at(5), 1)
	f.h.Put(3, at(6), 0)
	f.h.Put(3, at(20), 1)
	f.h.Bad(3, at(22))
	f.h.Put(3, at(23), 1)
	on := map[int]Band{3: {1, 1}}
	bs := f.windows(3, on, Window{at(0), at(24)}, Window{at(1), at(2)}, Window{at(4), at(5.5)}, Window{at(10), at(12)})
	hour := time.Hour.Milliseconds()
	for i, want := range []struct{ in, good, bad int64 }{{7 * hour, 23 * hour, hour}, {hour, hour, 0}, {hour / 2, hour * 3 / 2, 0}, {0, 2 * hour, 0}} {
		if b := bs[i]; b.InMs != want.in || b.GoodMs != want.good || b.BadMs != want.bad {
			t.Errorf("window %d: %+v, want %+v", i, b, want)
		}
	}
	// Before there was anything, and after now.
	b := f.windows(3, on, Window{at(-10), at(-5)}, Window{testNow.Add(-time.Hour), testNow.Add(time.Hour)})
	if b[0].GoodMs != 0 || !math.IsNaN(Average.Of(&b[0])) || !math.IsNaN(Increase.Of(&b[0])) {
		t.Errorf("before the first reading: %+v", b[0])
	}
	if b[1].GoodMs != hour || b[1].InMs != hour {
		t.Errorf("the hour to come is not known: %+v", b[1])
	}
}

func TestWindowOfACounter(t *testing.T) {
	f := testStore(t)
	d := testNow.Add(-48 * time.Hour).Truncate(24 * time.Hour)
	at := func(h int) time.Time { return d.Add(time.Duration(h) * time.Hour) }
	f.h.Put(4, at(-2), 100)
	f.h.Put(4, at(5), 130)
	f.h.Put(4, at(9), 7) // a new meter
	f.h.Put(4, at(10), 9)
	b := f.windows(4, nil, Window{at(0), at(8)}, Window{at(8), at(16)}, Window{at(16), at(24)})
	for i, want := range []float64{30, 9, 0} {
		if v := Increase.Of(&b[i]); v != want {
			t.Errorf("window %d: %v, want %v", i, v, want)
		}
	}
	if b[0].At != 100 || b[0].Last != 130 || b[2].At != 9 {
		t.Errorf("the registers: %+v", b)
	}
	if _, err := f.Windows(context.Background(), []*Tag{f.tag(4)}, []Window{{at(8), at(8)}}, nil); err == nil {
		t.Error("an empty window")
	}
}
