package history

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"
)

func (f *fixture) meters(line Line, largest float64, w ...Window) []Meter {
	f.t.Helper()
	tag := *f.tag(4)
	tag.Line = line
	out, err := f.Meters(context.Background(), []*Tag{&tag}, w, map[int]float64{4: largest})
	if err != nil {
		f.t.Fatal(err)
	}
	return out[0]
}

func (m *Meter) String() string {
	reg := func(r *Register) string {
		if r == nil {
			return "-"
		}
		return fmt.Sprintf("%.6g@%s", r.Value, r.At.UTC().Format("15:04"))
	}
	return fmt.Sprintf("%.6g from %s to %s, %d resets %d rollovers, %d good %d bad %d across, %d readings", m.Increase, reg(m.Start), reg(m.End),
		m.Resets(), m.Rollovers(), m.GoodMs/60000, m.BadMs/60000, m.AcrossMs/60000, m.Count)
}

func sameMeters(t *testing.T, name string, got []Meter, want ...string) {
	t.Helper()
	for i := range want {
		if s := got[i].String(); s != want[i] {
			t.Errorf("%s, window %d:\n got %s\nwant %s", name, i, s, want[i])
		}
	}
}

// Read at 22, 6, 14 and 22: the register at midnight is between two readings.
func TestMeterReadEveryEightHours(t *testing.T) {
	f := testStore(t)
	d := testNow.Add(-72 * time.Hour).Truncate(24 * time.Hour)
	at := func(h float64) time.Time { return d.Add(time.Duration(h * float64(time.Hour))) }
	for h, v := range map[float64]float64{-2: 1000, 6: 1080, 14: 1160, 22: 1320, 30: 1400} {
		f.h.Put(4, at(h), v)
	}
	w := []Window{{at(0), at(24)}, {at(8), at(12)}, {at(6), at(14)}, {at(22), at(48)}}
	sameMeters(t, "straight", f.meters(Linear, 0, w...),
		"320 from 1020@00:00 to 1340@00:00, 0 resets 0 rollovers, 1440 good 0 bad 0 across, 3 readings",
		"40 from 1100@08:00 to 1140@12:00, 0 resets 0 rollovers, 240 good 0 bad 0 across, 0 readings",
		"80 from 1080@06:00 to 1160@14:00, 0 resets 0 rollovers, 480 good 0 bad 0 across, 1 readings",
		"80 from 1320@22:00 to 1400@06:00, 0 resets 0 rollovers, 1560 good 0 bad 0 across, 2 readings")
	// Held, a jump belongs to the period it is read in.
	sameMeters(t, "held", f.meters(Step, 0, w...),
		"320 from 1000@22:00 to 1320@22:00, 0 resets 0 rollovers, 1440 good 0 bad 0 across, 3 readings",
		"0 from 1080@06:00 to 1080@06:00, 0 resets 0 rollovers, 240 good 0 bad 0 across, 0 readings",
		"80 from 1000@22:00 to 1080@06:00, 0 resets 0 rollovers, 480 good 0 bad 0 across, 1 readings")
}

// Away from 10:20 to 11:40: what was counted meanwhile is in the total, and
// the time is not taken for measured.
func TestMeterAcrossAnOutage(t *testing.T) {
	f := testStore(t)
	d := testNow.Add(-48 * time.Hour).Truncate(24 * time.Hour)
	at := func(h, m int) time.Time { return d.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute) }
	f.h.Put(4, at(9, 0), 100)
	f.h.Put(4, at(10, 20), 140)
	f.h.Bad(4, at(10, 20).Add(time.Second))
	f.h.Bad(4, at(11, 0))
	f.h.Put(4, at(11, 40), 220)
	f.h.Put(4, at(12, 40), 250)
	for _, refreshed := range []bool{false, true} {
		if refreshed {
			f.refresh()
		}
		w := []Window{{at(9, 0), at(12, 0)}, {at(11, 0), at(12, 0)}, {at(10, 40), at(11, 20)}, {at(0, 0), at(10, 40)}}
		sameMeters(t, "straight", f.meters(Linear, 0, w...),
			"130 from 100@09:00 to 230@12:00, 0 resets 0 rollovers, 100 good 79 bad 79 across, 3 readings",
			"50 from 180@11:00 to 230@12:00, 0 resets 0 rollovers, 20 good 40 bad 40 across, 1 readings",
			"40 from 160@10:40 to 200@11:20, 0 resets 0 rollovers, 0 good 40 bad 40 across, 0 readings",
			"60 from 100@09:00 to 160@10:40, 0 resets 0 rollovers, 80 good 19 bad 19 across, 2 readings")
		sameMeters(t, "held", f.meters(Step, 0, w...),
			"120 from 100@09:00 to 220@11:40, 0 resets 0 rollovers, 100 good 79 bad 79 across, 3 readings",
			"80 from 140@10:20 to 220@11:40, 0 resets 0 rollovers, 20 good 40 bad 40 across, 1 readings",
			"NaN from 140@10:20 to 140@10:20, 0 resets 0 rollovers, 0 good 40 bad 0 across, 0 readings",
			"40 from 100@09:00 to 140@10:20, 0 resets 0 rollovers, 80 good 19 bad 0 across, 2 readings")
	}
}

func TestMeterStillAwayAndNotYetThere(t *testing.T) {
	f := testStore(t)
	d := testNow.Truncate(24 * time.Hour)
	at := func(h int) time.Time { return d.Add(time.Duration(h) * time.Hour) }
	f.h.Put(4, at(2), 10)
	f.h.Put(4, at(4), 30)
	f.h.Bad(4, at(6))
	// testNow is 10:00.
	w := []Window{{at(0), at(24)}, {at(6), at(9)}, {at(-24), at(0)}, {at(3), at(24)}}
	for _, line := range []Line{Linear, Step} {
		got := f.meters(line, 0, w...)
		sameMeters(t, string(line), got,
			"20 from 10@02:00 to 30@04:00, 0 resets 0 rollovers, 240 good 240 bad 0 across, 2 readings",
			"NaN from 30@04:00 to 30@04:00, 0 resets 0 rollovers, 0 good 180 bad 0 across, 0 readings",
			"NaN from - to -, 0 resets 0 rollovers, 0 good 0 bad 0 across, 0 readings")
		if got[1].CoveredMs() != 0 || got[0].CoveredMs() != 4*h {
			t.Errorf("%s: covered %d and %d", line, got[0].CoveredMs(), got[1].CoveredMs())
		}
	}
	sameMeters(t, "from the middle", f.meters(Linear, 0, w[3]), "10 from 20@03:00 to 30@04:00, 0 resets 0 rollovers, 180 good 240 bad 0 across, 1 readings")
}

// Reset in the middle of an hour, twice in another, and past where it was: a
// rollup has only the ends and the extremes of an hour.
func TestMeterResets(t *testing.T) {
	f := testStore(t)
	d := testNow.Add(-72 * time.Hour).Truncate(24 * time.Hour)
	at := func(h, m int) time.Time { return d.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute) }
	// 2 a minute from 1000 at 8:00; set to zero at 9:30, at 11:15 and at 11:20, when it starts from 500.
	v, want := 1000.0, 0.0
	for i := 0; i < 6*60; i++ {
		switch i {
		case 90, 195:
			v = 0
		case 200:
			v = 500
			want += 500 - 8
		default:
			if i > 0 {
				v += 2
				want += 2
			}
		}
		f.h.Put(4, at(8, i), v)
	}
	want += 2 // to the reading after the window
	f.h.Put(4, at(14, 0), v+2)
	f.refresh()
	day := Window{at(8, 0), at(14, 0)}
	for _, budget := range []string{"readings", "minutes", "hours"} {
		m := f.metersWithin(t, budget, day)
		if math.Abs(m.Increase-want) > 1e-6 || m.Resets() != 2 || m.Rollovers() != 0 {
			t.Errorf("%s: %s, want %v", budget, m.String(), want)
		}
		if m.Resets() == 2 && (!m.Drops[0].At.Equal(at(9, 30)) || m.Drops[0].From != 1178 || !m.Drops[1].At.Equal(at(11, 15))) {
			t.Errorf("%s: %+v", budget, m.Drops)
		}
	}
}

// metersWithin reads the counter from its readings, or from a rollup.
func (f *fixture) metersWithin(t *testing.T, source string, w Window) *Meter {
	t.Helper()
	tag := *f.tag(4)
	tag.Line = Linear
	budget := int64(calculationRows)
	if source != "readings" {
		budget, f.minutes = 10, minuteRows
	}
	if source == "hours" {
		f.minutes = 10
	}
	from, to := w.From.UnixMilli(), w.To.UnixMilli()
	m, err := f.meter(context.Background(), &tag, []int64{from, to}, 0, budget)
	if err != nil {
		t.Fatal(err)
	}
	if source == "hours" && f.timescale && len(m.again) != 2 {
		t.Fatalf("%d hours gone through again", len(m.again))
	}
	out := m.window(from, to)
	return &out
}

func TestMeterRollover(t *testing.T) {
	f := testStore(t)
	d := testNow.Add(-72 * time.Hour).Truncate(24 * time.Hour)
	at := func(h int) time.Time { return d.Add(time.Duration(h) * time.Hour) }
	for h, v := range map[int]float64{0: 99_980, 1: 99_990, 2: 5, 3: 15, 4: 40_015, 5: 3} {
		f.h.Put(4, at(h), v)
	}
	w := []Window{{at(0), at(3)}, {at(3), at(5)}, {at(1), at(2)}, {at(2), at(3)}}
	sameMeters(t, "five digits", f.meters(Linear, 99_999, w...),
		"35 from 99980@00:00 to 15@03:00, 0 resets 1 rollovers, 180 good 0 bad 0 across, 3 readings",
		"40003 from 15@03:00 to 3@05:00, 1 resets 0 rollovers, 120 good 0 bad 0 across, 2 readings",
		"15 from 99990@01:00 to 5@02:00, 0 resets 1 rollovers, 60 good 0 bad 0 across, 1 readings",
		"10 from 5@02:00 to 15@03:00, 0 resets 0 rollovers, 60 good 0 bad 0 across, 1 readings")
	// Nobody said how large it gets.
	sameMeters(t, "not known", f.meters(Linear, 0, w[0]), "25 from 99980@00:00 to 15@03:00, 1 resets 0 rollovers, 180 good 0 bad 0 across, 3 readings")
}

// A gateway that left long ago: the last good reading is many bad ones back.
func TestMeterGoodReadingFarAway(t *testing.T) {
	f := testStore(t)
	d := testNow.Add(-10 * 24 * time.Hour).Truncate(24 * time.Hour)
	at := func(h int) time.Time { return d.Add(time.Duration(h) * time.Hour) }
	f.h.Put(4, at(5), 100)
	f.exec(`INSERT INTO tag_history (time, tag_id, quality, source) SELECT $1::timestamptz + make_interval(hours => g), 4, 2, 'offline' FROM generate_series(6, 149) g`, d)
	f.h.Put(4, at(150), 390)
	for _, refreshed := range []bool{false, true} {
		if refreshed {
			f.refresh()
		}
		sameMeters(t, "a day in the middle", f.meters(Linear, 0, Window{at(48), at(72)}),
			"48 from 186@00:00 to 234@00:00, 0 resets 0 rollovers, 0 good 1440 bad 1440 across, 0 readings")
	}
}

func TestAddMeters(t *testing.T) {
	f := testStore(t)
	d := testNow.Add(-48 * time.Hour).Truncate(24 * time.Hour)
	at := func(h int) time.Time { return d.Add(time.Duration(h) * time.Hour) }
	f.h.Put(4, at(0), 0)
	f.h.Put(4, at(10), 100)
	f.h.Put(4, at(12), 10) // reset
	f.h.Put(4, at(24), 130)
	ms := f.meters(Linear, 0, Window{at(1), at(3)}, Window{at(9), at(11)}, Window{at(11), at(13)})
	sum := AddMeters(ms)
	sameMeters(t, "three", []Meter{sum}, "50 from 10@01:00 to 20@13:00, 1 resets 0 rollovers, 360 good 0 bad 0 across, 2 readings")
	if none := AddMeters(nil); !math.IsNaN(none.Increase) || none.Start != nil {
		t.Errorf("nothing: %+v", none)
	}
}

func TestTogether(t *testing.T) {
	f := testStore(t)
	d := testNow.Add(-48 * time.Hour).Truncate(24 * time.Hour)
	at := func(h int) time.Time { return d.Add(time.Duration(h) * time.Hour) }
	f.h.Put(3, at(-5), 1)
	f.h.Put(3, at(2), 0)
	f.h.Put(3, at(11), 1)
	b := Together(f.windows(3, nil, Window{at(0), at(4)}, Window{at(10), at(12)}))
	if Average.Of(&b) != 0.5 || Integral.Of(&b) != 3 || b.At != 1 || b.Last != 1 || Count.Of(&b) != 2 {
		t.Errorf("%+v", b)
	}
	if none := Together(nil); !math.IsNaN(Average.Of(&none)) || !math.IsNaN(Increase.Of(&none)) {
		t.Errorf("nothing: %+v", none)
	}
}

func TestDayMarks(t *testing.T) {
	f := testStore(t)
	d := testNow.Add(-72 * time.Hour).Truncate(24 * time.Hour)
	f.h.Put(4, d.Add(time.Hour), 10)
	f.h.Put(4, d.Add(30*time.Hour), 12)
	f.h.Bad(4, d.Add(31*time.Hour))
	f.h.Put(1, d.Add(time.Hour), 7)
	marks := func() string {
		out, err := f.DayMarks(context.Background(), []int{4}, d.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		s := ""
		for _, m := range out[4] {
			s += fmt.Sprintf("%d:%d:%g ", int(m.Day.Sub(d).Hours()), m.Readings, m.Sum)
		}
		return s + fmt.Sprint(len(out))
	}
	if s := marks(); s != "0:1:10 24:2:12 1" {
		t.Errorf("marks %s", s)
	}
	f.h.Put(4, d.Add(2*time.Hour), 11) // late
	f.refresh()
	if s := marks(); s != "0:2:21 24:2:12 1" {
		t.Errorf("marks after a late reading %s", s)
	}
}
