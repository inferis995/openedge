package energy

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
)

// clock is the present of a test.
type clock struct{ time.Time }

// plant is a historian with its rollups, the pack's tables and its service, in
// Rome. The tags: 1, 2 REAL, 3 BOOL, 4 DINT.
func plant(t *testing.T, now *clock) (*historytest.DB, *Service) {
	t.Helper()
	h := historytest.New(t)
	h.Exec(`ALTER TABLE organizations ADD COLUMN logo BYTEA`)
	h.Exec(`CREATE TABLE organization_modules (org_id INT, module_key TEXT, enabled BOOLEAN)`)
	db.MigrateReports(context.Background(), h.DB)
	db.MigrateEnergy(context.Background(), h.DB)
	h.Exec(`INSERT INTO report_settings (org_id, timezone) VALUES (1, 'Europe/Rome')`)
	svc := NewService(h.DB)
	svc.Now = func() time.Time { return now.Time }
	return h, svc
}

func rome(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Rome")
	if err != nil {
		t.Skip("no tzdata")
	}
	return loc
}

func saveMeter(t *testing.T, svc *Service, m *Meter) int {
	t.Helper()
	m.SiteID, m.Enabled = 1, true
	out, err := svc.Store.SaveMeter(context.Background(), 1, m)
	if err != nil {
		t.Fatal(err)
	}
	return out.ID
}

func amounts(t *testing.T, svc *Service, from, to string) map[int]Amount {
	t.Helper()
	a, err := svc.Store.Amounts(context.Background(), 1, Period{From: from, To: to})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func compute(t *testing.T, svc *Service, from, to string) ComputeResult {
	t.Helper()
	res, err := svc.Aggregator.Compute(context.Background(), 1, from, to)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// A working day by hand: F1 is 8 to 19, F2 7 to 8 and 19 to 23, F3 the rest.
func TestDayByTime(t *testing.T) {
	loc := rome(t)
	day := time.Date(2026, 12, 21, 0, 0, 0, 0, loc) // a Monday
	at := func(hour, minute int) time.Time {
		return day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute)
	}
	now := &clock{at(60, 0)}
	h, svc := plant(t, now)
	eight := saveMeter(t, svc, &Meter{Name: "read every eight hours", TagID: ip(1)})
	power := saveMeter(t, svc, &Meter{Name: "power", TagID: ip(3), Mode: ModePower, Multiplier: 30})
	count := saveMeter(t, svc, &Meter{Name: "counter", TagID: ip(4), Multiplier: 0.001})
	held := saveMeter(t, svc, &Meter{Name: "held power", TagID: ip(2), Mode: ModePower})
	h.Exec(`UPDATE tags SET trend_line = 'step' WHERE id = 2`)

	// 10 kWh an hour until 14:00, 20 from there on.
	for i, v := range []float64{0, 80, 160, 320, 480} {
		h.Put(1, at(-2+8*i, 0), 5000+v)
	}
	// On since the evening before, off from 10:30 to 11:00.
	h.Put(3, at(-5, 0), 1)
	h.Put(3, at(10, 30), 0)
	h.Put(3, at(11, 0), 1)
	// 60 Wh a minute, read every ten, set to zero at 9:35; nobody could read
	// it from 10:20 to 11:40.
	for m := -10; m <= 25*60; m += 10 {
		if m > 10*60+20 && m < 11*60+40 {
			continue
		}
		v := 60 * float64(100000+m)
		if m >= 9*60+40 {
			v = 60 * float64(m-9*60-35)
		}
		h.Put(4, at(0, m), v)
	}
	h.Bad(4, at(10, 20).Add(time.Second))
	// 10 kW held until 13:05, then 11; the gateway away from 15:00 to 20:00.
	h.Put(2, at(-3, 0), 10)
	h.Put(2, at(13, 5), 11)
	h.Bad(2, at(15, 0))
	h.Put(2, at(20, 0), 11)
	h.Refresh()

	if res := compute(t, svc, "2026-12-21", "2026-12-21"); res.Rows != 12 || res.Kept != 0 {
		t.Errorf("computed %+v", res)
	}
	a := amounts(t, svc, "2026-12-21", "2026-12-22")
	near(t, "eight hours", a[eight].Quantity, 140+200, 1e-9)
	near(t, "eight hours, F1", a[eight].ByBand["F1"], 60+100, 1e-9)
	near(t, "eight hours, F2", a[eight].ByBand["F2"], 10+80, 1e-9)
	near(t, "eight hours, F3", a[eight].ByBand["F3"], 70+20, 1e-9)
	near(t, "eight hours, covered", *a[eight].Part, 1, 1e-9)
	near(t, "power", a[power].Quantity, 23.5*30, 1e-9)
	near(t, "power, F1", a[power].ByBand["F1"], 10.5*30, 1e-9)
	// A minute's 60 Wh for the whole day but the ten minutes of the reset, of
	// which the five after it are known.
	near(t, "counter", a[count].Quantity, (1440-5)*0.060, 1e-9)
	near(t, "counter, F1: the outage and the reset are in it", a[count].ByBand["F1"], (660-5)*0.060, 1e-9)
	near(t, "counter, covered: what it counted while away is known", *a[count].Part, 1, 1e-4)
	near(t, "held power", a[held].Quantity, 10*(13+5.0/60)+11*(1+55.0/60)+11*4, 1e-9)
	near(t, "held power, hours known", a[held].KnownHours, 19, 1e-3)
	near(t, "held power, covered", *a[held].Part, 19.0/24, 1e-4)

	// Two days, of which the second is computed at noon: nothing is missing of
	// the afternoon.
	now.Time = at(36, 0)
	compute(t, svc, "2026-12-22", "2026-12-22")
	a = amounts(t, svc, "2026-12-21", "2026-12-23")
	near(t, "power so far", a[power].Quantity, 35.5*30, 1e-9)
	near(t, "power so far, covered", *a[power].Part, 1, 1e-9)
	near(t, "hours gone by", a[power].PeriodHours, 36, 1e-9)

	pts, err := svc.Store.Profile(context.Background(), 1, eight, "2026-12-21", loc)
	if err != nil || len(pts) != 96 {
		t.Fatal(len(pts), err)
	}
	near(t, "profile at 13:45", *pts[55].AverageKW, 10, 1e-9)
	near(t, "profile at 14:00", *pts[56].Quantity, 5, 1e-9)
	pts, err = svc.Store.Profile(context.Background(), 1, eight, "2026-12-22", loc)
	if err != nil {
		t.Fatal(err)
	}
	if pts[23].Quantity == nil || pts[24].Quantity != nil || pts[95].Quantity != nil {
		t.Errorf("the meter was last read at six: %+v %+v", pts[23], pts[24])
	}
}

// The day of 25 hours.
func TestLongestDay(t *testing.T) {
	loc := rome(t)
	day := time.Date(2026, 10, 25, 0, 0, 0, 0, loc) // a Sunday: F3
	h, svc := plant(t, &clock{day.AddDate(0, 0, 10)})
	power := saveMeter(t, svc, &Meter{Name: "power", TagID: ip(3), Mode: ModePower, Multiplier: 4})
	h.Put(3, day.Add(-5*time.Hour), 1)
	h.Refresh()
	compute(t, svc, "2026-10-24", "2026-10-26")
	a := amounts(t, svc, "2026-10-25", "2026-10-26")
	near(t, "25 hours", a[power].Quantity, 100, 1e-9)
	near(t, "25 hours, F3", a[power].ByBand["F3"], 100, 1e-9)
	near(t, "hours of the day", a[power].PeriodHours, 25, 1e-9)
	near(t, "the evening before", amounts(t, svc, "2026-10-24", "2026-10-25")[power].Quantity, 20, 1e-9)
}

// A day of half past, in Kolkata (+05:30): a power, a meter read every eight
// hours and a setpoint nobody has touched for a week.
func TestDayInAHalfHourZone(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Skip("no tzdata")
	}
	day := time.Date(2026, 12, 21, 0, 0, 0, 0, loc) // a Monday
	at := func(hour float64) time.Time { return day.Add(time.Duration(hour * float64(time.Hour))) }
	h, svc := plant(t, &clock{at(60)})
	h.Exec(`UPDATE report_settings SET timezone = 'Asia/Kolkata'`)
	power := saveMeter(t, svc, &Meter{Name: "power", TagID: ip(3), Mode: ModePower, Multiplier: 4})
	count := saveMeter(t, svc, &Meter{Name: "counter", TagID: ip(1)})
	setpoint := 2
	v, err := svc.Store.SaveVariable(context.Background(), 1, &Variable{Name: "setpoint", Source: VarTag, TagID: &setpoint, Aggregate: "avg"})
	if err != nil {
		t.Fatal(err)
	}
	h.Put(2, at(-7*24), 75)
	h.Put(3, at(-3), 1)
	h.Put(3, at(19.25), 0) // F1 ends at 19
	for x := -2.0; x <= 30; x += 8 {
		h.Put(1, at(x), 1000+10*(x+2))
	}
	h.Refresh()
	compute(t, svc, "2026-12-21", "2026-12-21")
	a := amounts(t, svc, "2026-12-21", "2026-12-22")
	near(t, "power", a[power].Quantity, 19.25*4, 1e-9)
	near(t, "power, F1", a[power].ByBand["F1"], 11*4, 1e-9)
	near(t, "power, F2", a[power].ByBand["F2"], 1.25*4, 1e-9)
	near(t, "counter", a[count].Quantity, 240, 1e-9)
	near(t, "counter, F1", a[count].ByBand["F1"], 110, 1e-9)
	series, err := svc.Store.variableSeries(context.Background(), 1, []int{v.ID}, Period{From: "2026-12-21", To: "2026-12-22"})
	if err != nil {
		t.Fatal(err)
	}
	near(t, "the setpoint", series[v.ID]["2026-12-21"], 75, 1e-9)
}

// Readings that arrive late, and readings that are no longer there.
func TestLateAndGone(t *testing.T) {
	loc := rome(t)
	day := func(d int) time.Time { return time.Date(2026, 12, d, 0, 0, 0, 0, loc) }
	now := &clock{day(21).Add(8 * time.Hour)}
	h, svc := plant(t, now)
	m := saveMeter(t, svc, &Meter{Name: "counter", TagID: ip(1)})
	tag := 2
	v, err := svc.Store.SaveVariable(context.Background(), 1, &Variable{Name: "pieces", Source: VarTag, TagID: &tag, Aggregate: "delta"})
	if err != nil {
		t.Fatal(err)
	}
	put := func(tag int, d time.Time, hours ...int) { // 10 an hour since the first of the month
		for _, x := range hours {
			at := d.Add(time.Duration(x) * time.Hour)
			h.Put(tag, at, 10*at.Sub(day(1)).Hours())
		}
	}
	run := func(at time.Time) {
		t.Helper()
		h.Refresh()
		now.Time = at
		svc.RunDaily(context.Background())
	}
	q := func(d int) float64 {
		a := amounts(t, svc, day(d).Format("2006-01-02"), day(d+1).Format("2006-01-02"))[m]
		if a.Days == 0 {
			return math.NaN()
		}
		return a.Quantity
	}
	put(1, day(10), 0, 6, 12, 18)
	put(2, day(10), 0, 6, 12, 18)
	h.Bad(1, day(10).Add(18*time.Hour))
	h.Bad(2, day(10).Add(18*time.Hour))
	put(1, day(21), 0, 6)
	put(2, day(21), 0, 6)
	h.Exec(`DELETE FROM tag_history WHERE tag_id = 1 AND time = $1`, day(10).Add(18*time.Hour))
	h.Bad(1, day(10).Add(12*time.Hour+time.Second))
	run(day(21).Add(8 * time.Hour))
	// The outage from the 10th to the 21st is spread over the days between.
	near(t, "the 10th", q(10), 240, 1e-6)
	near(t, "the 15th, spread", q(15), 240, 1e-6)
	if !math.IsNaN(q(9)) {
		t.Errorf("the 9th, before the first reading: %v", q(9))
	}

	// The gateway sends what it kept of the 15th: 100 less in the morning.
	h.Put(1, day(15).Add(12*time.Hour), 10*day(15).Add(12*time.Hour).Sub(day(1)).Hours()-60)
	run(day(21).Add(8*time.Hour + 30*time.Minute))
	near(t, "too early to look again", q(15), 240, 1e-6)
	run(day(21).Add(9*time.Hour + 30*time.Minute))
	// From the 10th at noon 1200−60 in 120 hours, then 1320+60 in 132.
	near(t, "the 14th, after the late reading", q(14), 24*1140/120.0, 1e-6)
	near(t, "the 15th, after the late reading", q(15), 12*1140/120.0+12*1380/132.0, 1e-6)

	// The readings go (a retention, a mistake): the days that are stored stay.
	h.Exec(`DELETE FROM tag_history`)
	h.Refresh()
	before := q(15)
	if res := compute(t, svc, "2026-12-09", "2026-12-21"); res.Kept != 12 || res.Rows != 0 {
		t.Errorf("computed %+v", res)
	}
	near(t, "the 15th, without its readings", q(15), before, 1e-9)
	series, err := svc.Store.variableSeries(context.Background(), 1, []int{v.ID}, Period{From: "2026-12-10", To: "2026-12-22"})
	if err != nil {
		t.Fatal(err)
	}
	near(t, "the variable of the 10th", series[v.ID]["2026-12-10"], 240, 1e-6)
}

// A meter read every half hour, always at 100 kW: a quarter with a reading in
// it is no peak of 200, and one without is no zero.
func TestQuartersOfASlowMeter(t *testing.T) {
	loc := rome(t)
	start := time.Date(2026, 12, 21, 8, 0, 0, 0, loc)
	now := &clock{start}
	h, svc := plant(t, now)
	threshold := 150.0
	m := saveMeter(t, svc, &Meter{Name: "slow", TagID: ip(4), PeakThresholdKW: &threshold})
	fast := saveMeter(t, svc, &Meter{Name: "fast", TagID: ip(1), PeakThresholdKW: &threshold})
	opened := map[int][]string{}
	svc.Alarms.Open = func(_ context.Context, _, tag int, _, msg string, _ float64, _ time.Time) (int, error) {
		opened[tag] = append(opened[tag], msg)
		return len(opened), nil
	}
	svc.Alarms.Clear = func(context.Context, int, int, int, string, string, float64, time.Time) error { return nil }
	h.Put(4, start.Add(-30*time.Minute), 950)
	kwh := 5000.0
	h.Put(1, start.Add(-time.Minute), kwh)
	for minute := 0; minute < 120; minute++ {
		now.Time = start.Add(time.Duration(minute) * time.Minute)
		if minute%30 == 0 {
			h.Put(4, now.Time, 1000+100*float64(minute)/60)
		}
		// The other is read every minute: 120 kW, and 300 from 9:35 to 9:40.
		kw := 120.0
		if minute > 95 && minute <= 100 {
			kw = 300
		}
		kwh += kw / 60
		h.Put(1, now.Time, kwh)
		svc.RunPeak(context.Background())
	}
	if len(opened[4]) != 0 {
		t.Errorf("a steady load under the threshold raised %q", opened[4])
	}
	if len(opened[1]) != 1 || opened[1][0] != "Potenza media prevista nel quarto d'ora 09:30–09:45: 240 kW, soglia 150 kW (contatore fast)" {
		t.Errorf("the load that went up raised %q", opened[1])
	}
	checkSlowQuarters(t, svc, start, m, fast)
}

func checkSlowQuarters(t *testing.T, svc *Service, start time.Time, m, fast int) {
	t.Helper()
	f, err := svc.CurrentForecasts(context.Background(), 1)
	if err != nil || len(f) != 2 {
		t.Fatal(f, err)
	}
	for _, x := range f {
		if q, _ := x["forecast"].(QuarterForecast); q.HasData != (x["meter_id"] == fast) {
			t.Errorf("forecast %+v", x)
		}
	}
	// The quarters before the last reading of each, whatever they were when
	// they ended.
	peaks, err := svc.Store.Peaks(context.Background(), 1, m, start, start.Add(2*time.Hour), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(peaks) != 6 {
		t.Fatalf("quarters %+v", peaks)
	}
	for _, p := range peaks {
		if p.AverageKW != 100 || p.Exceeded {
			t.Errorf("quarter %+v", p)
		}
	}
	peaks, err = svc.Store.Peaks(context.Background(), 1, fast, start, start.Add(2*time.Hour), 10)
	if err != nil || len(peaks) != 7 {
		t.Fatal(peaks, err)
	}
	if p := peaks[0]; p.AverageKW != 180 || !p.Exceeded || p.AlarmEventID == nil || !p.QuarterStart.Equal(start.Add(90*time.Minute)) {
		t.Errorf("the highest quarter %+v", p)
	}
}

// A quarter of which less than half is known is not recorded.
func TestQuarterMostlyUnknown(t *testing.T) {
	loc := rome(t)
	start := time.Date(2026, 12, 21, 8, 0, 0, 0, loc)
	now := &clock{start.Add(46 * time.Minute)}
	h, svc := plant(t, now)
	threshold := 0.5
	m := saveMeter(t, svc, &Meter{Name: "power", TagID: ip(3), Mode: ModePower, PeakThresholdKW: &threshold})
	h.Put(3, start.Add(-time.Hour), 1)
	h.Bad(3, start.Add(10*time.Minute)) // ten of fifteen minutes
	h.Put(3, start.Add(40*time.Minute), 1)
	h.Refresh()
	pms, err := svc.peakMeters(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.recordQuarters(context.Background(), 1, &pms[0], start, start.Add(time.Hour), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Errorf("quarters %v", got)
	}
	peaks, err := svc.Store.Peaks(context.Background(), 1, m, start, start.Add(time.Hour), 10)
	if err != nil || len(peaks) != 1 || peaks[0].AverageKW != 1 || !peaks[0].Exceeded {
		t.Errorf("peaks %+v %v", peaks, err)
	}
}
