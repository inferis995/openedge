package handlers

import (
	"context"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/mes"
)

var unknown = math.NaN()

// over is the OEE of a line in [from, to).
//
//nolint:gocritic // a copy: it changes it
func (f *oeeFixture) over(cfg oeeConfig, from, to time.Time) OEESnapshot {
	f.T.Helper()
	cfg.OrgID, cfg.RespectShifts, cfg.RespectMaintenance = 1, true, true
	m, err := f.h.measure(context.Background(), &cfg, []history.Window{{From: from, To: to}})
	if err != nil {
		f.T.Fatal(err)
	}
	return m[0].snapshot()
}

// A line whose run tag is stored when it changes: on since the day before,
// off two hours of a shift of eight with a planned break of half an hour. It
// ran five and a half of the seven and a half planned hours, whatever the
// readings are (two, one of them "on").
func TestAvailabilityIsTimeAndNotReadings(t *testing.T) {
	f := newOEE(t)
	f.shift("Mattina", "06:00", "14:00", "{1,2,3,4,5}")
	day := func(s string) time.Time { return rome(t, "2026-03-03 "+s) } // a Tuesday
	f.runs(runTag, rome(t, "2026-03-02 09:00"), day("11:00"), day("13:00"))
	f.Exec(`INSERT INTO downtime_events (org_id, asset_id, start_at, end_at, reason_id) VALUES (1, 1, $1, $2, 1)`, day("09:00"), day("09:30"))
	cfg := oeeConfig{RunTimeTagID: runTag}
	s := f.over(cfg, day("06:00"), day("14:00"))
	near(t, "availability", s.Availability, 100*5.5/7.5)
	near(t, "coverage", s.Coverage, 100)
	near(t, "OEE", s.OEE, 100*5.5/7.5)
	if s.PlannedMinutes != 450 || s.RunMinutes != 330 || s.DowntimeMinutes != 120 || s.AvailabilitySource != sourceTag {
		t.Errorf("planned %v, run %v, down %v by %s", s.PlannedMinutes, s.RunMinutes, s.DowntimeMinutes, s.AvailabilitySource)
	}
	if !slices.Equal(s.Missing, []string{"performance", "quality"}) || s.PerformanceSource != sourceNone {
		t.Errorf("not measured: %v, performance by %s", s.Missing, s.PerformanceSource)
	}
	// Outside the shift nothing is planned: the same over the whole day, and
	// the line being on all night does not count.
	near(t, "availability of the day", f.over(cfg, day("00:00"), rome(t, "2026-03-04 00:00")).Availability, 100*5.5/7.5)
	// A stop that is half inside the break is lost for its other half.
	f.Exec(`UPDATE downtime_events SET start_at = $1, end_at = $2`, day("12:30"), day("13:30"))
	near(t, "a break over a stop", f.over(cfg, day("06:00"), day("14:00")).Availability, 100*5.5/7)
}

// The pieces are compared with the time the line ran, and the counters may
// start again from zero in the middle of the shift. The figures are those a
// production order would have.
func TestPerformanceIsAboutTheRunningTime(t *testing.T) {
	f := newOEE(t)
	day := func(s string) time.Time { return rome(t, "2026-03-03 "+s) }
	f.runs(runTag, day("05:00"), day("10:00"), day("12:00"))
	for _, r := range []struct {
		at             string
		produced, good float64
	}{
		{"05:30", 940, 900}, // what the shift starts from
		{"06:30", 980, 936}, {"07:00", 1000, 954}, {"08:00", 1100, 1044}, {"09:00", 1200, 1134}, {"09:59", 1240, 1170},
		{"12:01", 0, 0}, // switched on again: the registers restart
		{"12:30", 60, 54}, {"13:00", 100, 90}, {"13:59", 180, 162},
		{"14:05", 200, 180}, // of the next shift
	} {
		f.Put(producedTag, day(r.at), r.produced)
		f.Put(goodTag, day(r.at), r.good)
	}
	cfg := oeeConfig{RunTimeTagID: runTag, ProducedTagID: producedTag, GoodTagID: goodTag, TargetPPH: 100}
	s := f.over(cfg, day("06:00"), day("14:00"))
	const produced, good = 60 + 240 + 180, 54 + 216 + 162
	near(t, "produced", s.PiecesProduced, produced)
	near(t, "good", s.PiecesGood, good)
	// 480 pieces at 100 an hour take 4.8 h; the line ran 6 of its 8 h.
	near(t, "performance", s.Performance, 80)
	near(t, "quality", s.Quality, 90)
	near(t, "OEE", s.OEE, 100*0.75*0.8*0.9)
	order := mes.ComputeOEEIdeal(8*3600, 0, 2*3600, produced*36, mes.Quantities{Total: produced, Good: good})
	near(t, "the order's performance", s.Performance, *order.Performance)
	near(t, "the order's quality", s.Quality, *order.Quality)
	near(t, "the order's OEE", s.OEE, *order.OEE)
	if len(s.Missing)+len(s.Notes) != 0 {
		t.Errorf("missing %v, notes %v", s.Missing, s.Notes)
	}

	// More pieces than the target allows: 100% and a word about it.
	cfg.TargetPPH = 40
	s = f.over(cfg, day("06:00"), day("14:00"))
	near(t, "above the target", s.Performance, 100)
	if !slices.Equal(s.Notes, []string{noteAboveTarget}) {
		t.Errorf("notes %v", s.Notes)
	}
	// More good pieces than pieces: the counters are the wrong way round.
	cfg.TargetPPH, cfg.ProducedTagID, cfg.GoodTagID = 100, goodTag, producedTag
	s = f.over(cfg, day("06:00"), day("14:00"))
	near(t, "quality with the counters swapped", s.Quality, 100)
	if !slices.Equal(s.Notes, []string{noteGoodExceeds}) {
		t.Errorf("notes %v", s.Notes)
	}
}

// The first piece counted in a shift is counted from the value the shift
// began with, also when the counter was last read long before.
func TestPiecesAreCountedFromTheValueHeldAtTheStart(t *testing.T) {
	f := newOEE(t)
	day := func(s string) time.Time { return rome(t, "2026-03-03 "+s) }
	f.runs(runTag, day("00:00"))
	f.Put(producedTag, day("01:00"), 10)
	for m := 1; m <= 8; m++ {
		f.Put(producedTag, day("06:00").Add(time.Duration(m)*time.Minute), 10+float64(m))
	}
	s := f.over(oeeConfig{RunTimeTagID: runTag, ProducedTagID: producedTag, TargetPPH: 8}, day("06:00"), day("07:00"))
	near(t, "produced", s.PiecesProduced, 8)
	near(t, "performance", s.Performance, 100)
}

// A line that runs and makes nothing has a performance of zero; one without
// a counter has none.
func TestNoPiecesIsNotNoCounter(t *testing.T) {
	f := newOEE(t)
	day := func(s string) time.Time { return rome(t, "2026-03-03 "+s) }
	f.runs(runTag, day("00:00"))
	f.Put(producedTag, day("01:00"), 10)
	f.Put(producedTag, day("09:00"), 10)
	s := f.over(oeeConfig{RunTimeTagID: runTag, ProducedTagID: producedTag, GoodTagID: goodTag, TargetPPH: 60}, day("06:00"), day("14:00"))
	near(t, "performance", s.Performance, 0)
	near(t, "OEE", s.OEE, 0)
	near(t, "quality", s.Quality, unknown)
	if s.QualitySource != sourceNoData {
		t.Errorf("quality by %s", s.QualitySource)
	}
	// A line that never ran lost all of its availability, and nothing else.
	s = f.over(oeeConfig{RunTimeTagID: runTag, RunFrom: ptr(5.0), ProducedTagID: producedTag, TargetPPH: 60}, day("06:00"), day("14:00"))
	near(t, "availability", s.Availability, 0)
	near(t, "performance of a line that did not run", s.Performance, unknown)
	near(t, "OEE of a line that did not run", s.OEE, 0)
	s = f.over(oeeConfig{RunTimeTagID: runTag}, day("06:00"), day("14:00"))
	near(t, "performance without a counter", s.Performance, unknown)
	near(t, "OEE without a counter", s.OEE, 100)
}

// The gateway was away for an hour: whether the line ran is not known. The
// hour is neither running nor a stop, and the answer says how much is known.
// The pieces the counter shows when it is back were made, nobody knows how
// fast.
func TestTimeNothingIsKnownOf(t *testing.T) {
	f := newOEE(t)
	day := func(s string) time.Time { return rome(t, "2026-03-03 "+s) }
	f.Put(runTag, day("05:00"), 1)
	f.Bad(runTag, day("08:00"))
	f.Bad(producedTag, day("08:00"))
	f.Put(runTag, day("09:00"), 1)
	f.Put(runTag, day("10:00"), 0)
	f.Put(runTag, day("11:00"), 1)
	for at, pieces := range map[string]float64{"05:00": 0, "06:10": 8, "07:00": 60, "07:59": 120,
		"09:00": 200, // 80 while it was away
		"10:00": 260, "11:30": 300, "12:30": 360, "13:00": 400, "13:59": 440} {
		f.Put(producedTag, day(at), pieces)
	}
	cfg := oeeConfig{RunTimeTagID: runTag, ProducedTagID: producedTag, TargetPPH: 60}
	s := f.over(cfg, day("06:00"), day("14:00"))
	near(t, "availability", s.Availability, 100*6/7.0)
	near(t, "coverage", s.Coverage, 100*7/8.0)
	near(t, "produced", s.PiecesProduced, 440)
	near(t, "performance", s.Performance, 100)
	// A tag that has never been read says nothing: no figure, not 100%.
	s = f.over(oeeConfig{RunTimeTagID: goodTag, ProducedTagID: goodTag, TargetPPH: 60}, day("06:00"), day("14:00"))
	near(t, "OEE without data", s.OEE, unknown)
	near(t, "availability without data", s.Availability, unknown)
	near(t, "coverage without data", s.Coverage, 0)
	if s.AvailabilitySource != sourceNoData || s.PerformanceSource != sourceNoData || s.Unplanned {
		t.Errorf("without data: %s, %s, unplanned %v", s.AvailabilitySource, s.PerformanceSource, s.Unplanned)
	}
	// Before the first reading there ever was.
	near(t, "coverage of the first day", f.over(cfg, day("04:00"), day("06:00")).Coverage, 50)
	// The rest of today is not known yet, and not a loss.
	now := time.Now()
	f.Put(runTag, now.Add(-2*time.Hour), 1)
	s = f.over(oeeConfig{RunTimeTagID: runTag}, now.Add(-time.Hour), now.Add(5*time.Hour))
	near(t, "availability of an hour just begun", s.Availability, 100)
	if math.Abs(s.PlannedMinutes-60) > 1 {
		t.Errorf("planned so far %v min, want 60", s.PlannedMinutes)
	}
}

// The good pieces are counted by another gateway, which was away for the last
// two hours of four: their quality is the one of the pieces of the first two.
func TestQualityIsAboutTheSamePieces(t *testing.T) {
	f := newOEE(t)
	day := func(s string) time.Time { return rome(t, "2026-03-03 "+s) }
	for at, pieces := range map[string]float64{"05:59": 0, "06:30": 25, "07:00": 50, "07:30": 75, "07:59": 100, "08:30": 125, "09:00": 150, "09:59": 200} {
		f.Put(producedTag, day(at), pieces)
	}
	for at, pieces := range map[string]float64{"05:59": 0, "06:15": 12, "06:30": 24, "07:00": 48, "07:15": 60, "07:30": 73, "07:59": 98} {
		f.Put(goodTag, day(at), pieces)
	}
	f.Bad(goodTag, day("08:00"))
	s := f.over(oeeConfig{ProducedTagID: producedTag, GoodTagID: goodTag, TargetPPH: 60}, day("06:00"), day("10:00"))
	near(t, "produced", s.PiecesProduced, 200)
	near(t, "good", s.PiecesGood, 98)
	near(t, "quality", s.Quality, 98)
	near(t, "checked", s.PiecesChecked, 100)
	// Back at eleven, the counter tells of all of them.
	f.Put(goodTag, day("11:00"), 197)
	f.Put(producedTag, day("11:00"), 200)
	s = f.over(oeeConfig{ProducedTagID: producedTag, GoodTagID: goodTag, TargetPPH: 60}, day("06:00"), day("12:00"))
	near(t, "good, when the counter is back", s.PiecesGood, 197)
	near(t, "quality, when the counter is back", s.Quality, 98.5)
	// Next to a line without a counter of good pieces.
	f.Put(runTag, day("05:00"), 100)
	f.Put(runTag, day("11:59"), 400)
	cfgs := []oeeConfig{{ProducedTagID: producedTag, GoodTagID: goodTag}, {ProducedTagID: runTag}}
	var of []oeeMeasure
	for i := range cfgs {
		cfgs[i].OrgID = 1
		m, err := f.h.measure(context.Background(), &cfgs[i], []history.Window{{From: day("06:00"), To: day("12:00")}})
		if err != nil {
			t.Fatal(err)
		}
		of = append(of, m[0])
	}
	both := lines(of)
	s = both.snapshot()
	near(t, "good of both lines", s.PiecesGood, 197)
	near(t, "checked of both lines", s.PiecesChecked, 200)
	near(t, "quality of both lines", s.Quality, 98.5)
	if *s.PiecesProduced < 400 {
		t.Errorf("produced by both lines: %v", *s.PiecesProduced)
	}
}

// The planned time is the window less the union of what is not planned: a
// planned stop inside a maintenance window counts once. A changeover is a
// loss, and planned; an unplanned stop is a loss; another organization's
// window is not ours.
func TestPlannedTimeIsTheWindowLessTheUnion(t *testing.T) {
	f := newOEE(t)
	at := func(m int) time.Time { return rome(t, "2026-03-03 08:00").Add(time.Duration(m) * time.Minute) }
	f.runs(runTag, at(-60))
	planned := func() float64 { return f.over(oeeConfig{RunTimeTagID: runTag}, at(0), at(60)).PlannedMinutes }
	// Maintenance 08:10-08:30; planned stops 08:20-08:40 (over it),
	// 08:40-08:45 (after it), 08:12-08:18 (inside it).
	f.Exec(`INSERT INTO maintenance_windows (title, start_at, end_at, org_id) VALUES
		('Lubrificazione', $1, $2, 1), ('Cambio stampo', $3, $4, 1), ('Altro', $5, $6, 2)`, at(10), at(30), at(0), at(5), at(45), at(60))
	f.Exec(`INSERT INTO downtime_events (org_id, asset_id, start_at, end_at, reason_id) VALUES
		(1, 1, $1, $2, 1), (1, 1, $3, $4, 1), (1, 1, $5, $6, 1), (1, 1, $7, $8, 2)`,
		at(20), at(40), at(40), at(45), at(12), at(18), at(50), at(55))
	if got := planned(); got != 25 {
		t.Errorf("planned %v min, want 25", got)
	}
	// A shift until 08:50, and a planned stop 08:48-08:52 over its end.
	f.shift("Mattina", "06:00", "08:50", "{1,2,3,4,5}")
	f.Exec(`INSERT INTO downtime_events (org_id, asset_id, start_at, end_at, reason_id) VALUES (1, 1, $1, $2, 1)`, at(48), at(52))
	if got := planned(); got != 13 {
		t.Errorf("planned within the shift %v min, want 13", got)
	}
	// The shifts are on the clock of the plant, wherever the server is.
	f.Exec(`UPDATE organizations SET timezone = 'Etc/GMT-2' WHERE id = 1`)
	if got := planned(); got != 0 {
		t.Errorf("planned on another clock %v min, want 0", got)
	}
}

// With nothing planned there is no OEE, neither 0 nor 100%; the shifts nobody
// chose plan nothing.
func TestAWindowWithoutPlannedTime(t *testing.T) {
	f := newOEE(t)
	sat := func(s string) time.Time { return rome(t, "2026-03-07 "+s) }
	f.runs(runTag, sat("00:00"))
	f.shift("Giorno", "08:00", "17:00", "{1,2,3,4,5}")
	s := f.over(oeeConfig{RunTimeTagID: runTag}, sat("09:00"), sat("10:00"))
	if near(t, "OEE", s.OEE, unknown); !s.Unplanned || s.Coverage != nil || s.Availability != nil {
		t.Errorf("a Saturday off: %+v", s)
	}
	f.Exec(`DELETE FROM shifts`)
	f.Exec(`INSERT INTO shifts (name, start_time, end_time, weekdays) VALUES
		('Mattina','06:00','14:00','{1,2,3,4,5}'), ('Pomeriggio','14:00','22:00','{1,2,3,4,5}'), ('Notte','22:00','06:00','{1,2,3,4,5}')`)
	if s := f.over(oeeConfig{RunTimeTagID: runTag}, sat("09:00"), sat("10:00")); s.PlannedMinutes != 60 {
		t.Errorf("on the factory shifts: planned %v min, want 60", s.PlannedMinutes)
	}
}

// Without a run tag: the critical alarms, two open together being one stop,
// or the time the tags spent in their usual band.
func TestAvailabilityWithoutARunTag(t *testing.T) {
	f := newOEE(t)
	day := func(s string) time.Time { return rome(t, "2026-03-03 "+s) }
	f.Exec(`INSERT INTO alarm_events (tag_id, severity, trigger_time, clear_time) VALUES
		(1, 'CRITICAL', $1, $2), (2, 'critical', $3, $4), (1, 'high', $1, $4), (6, 'critical', $1, $4)`,
		day("08:00"), day("09:00"), day("08:30"), day("10:00"))
	cfg := oeeConfig{AvailabilityMode: sourceAlarms}
	s := f.over(cfg, day("06:00"), day("14:00"))
	near(t, "by the alarms", s.Availability, 75)
	if s.AvailabilitySource != sourceAlarms || s.DowntimeMinutes != 120 {
		t.Errorf("by %s, down %v min", s.AvailabilitySource, s.DowntimeMinutes)
	}
	// In the part of the stop that was planned, nothing is lost.
	f.Exec(`INSERT INTO maintenance_windows (title, start_at, end_at, org_id) VALUES ('Pulizia', $1, $2, 1)`, day("09:00"), day("10:00"))
	near(t, "by the alarms, one hour planned", f.over(cfg, day("06:00"), day("14:00")).Availability, 100*6/7.0)
	f.Exec(`DELETE FROM maintenance_windows`)

	cfg.AvailabilityMode = sourceValues
	if s = f.over(cfg, day("06:00"), day("14:00")); s.AvailabilitySource != sourceNone || s.OEE != nil || s.Coverage != nil {
		t.Errorf("without a band learned: %+v", s)
	}
	f.Exec(`INSERT INTO tag_bands (tag_id, band_low, band_high) VALUES (1, 2, 6), (2, 2, 6), (6, 2, 6)`)
	// One tag read once a minute, out of its band for two hours; the other
	// every eight hours, always in it. They are worth the same.
	for at := day("05:00"); at.Before(day("14:00")); at = at.Add(time.Minute) {
		v := 4.0
		if !at.Before(day("07:00")) && at.Before(day("09:00")) {
			v = 0
		}
		f.Put(1, at, v)
	}
	f.Put(2, day("01:00"), 3)
	f.Put(2, day("09:00"), 3)
	f.Exec(`UPDATE tags SET trend_line = 'step' WHERE id IN (1, 2)`)
	near(t, "by the bands", f.over(cfg, day("06:00"), day("14:00")).Availability, 100*(6+8)/16.0)
	near(t, "by the bands, of an hour without a reading", f.over(cfg, day("10:00"), day("11:00")).Availability, 100)

	// With a counter alone, the pieces are compared with the planned time.
	f.Exec(`DELETE FROM tag_bands`)
	f.Put(producedTag, day("06:00"), 0)
	f.Put(producedTag, day("13:00"), 400)
	s = f.over(oeeConfig{ProducedTagID: producedTag, TargetPPH: 100, AvailabilityMode: sourceValues}, day("06:00"), day("14:00"))
	near(t, "performance over the planned time", s.Performance, 50)
	if !slices.Contains(s.Notes, noteRunAssumed) || !slices.Contains(s.Missing, "availability") {
		t.Errorf("notes %v, missing %v", s.Notes, s.Missing)
	}
}

// The values of the run tag that mean running are the profile's to say.
func TestTheRunTagsRange(t *testing.T) {
	f := newOEE(t)
	day := func(s string) time.Time { return rome(t, "2026-03-03 "+s) }
	f.Exec(`UPDATE tags SET data_type = 'INT' WHERE id = 1`)
	for i, v := range []float64{0, 1, 2, 3} { // idle, setup, running, fault: two hours each
		f.Put(1, day("06:00").Add(time.Duration(2*i)*time.Hour), v)
	}
	near(t, "above zero", f.over(oeeConfig{RunTimeTagID: 1}, day("06:00"), day("14:00")).Availability, 75)
	near(t, "state 2", f.over(oeeConfig{RunTimeTagID: 1, RunFrom: ptr(2.0), RunTo: ptr(2.0)}, day("06:00"), day("14:00")).Availability, 25)
}

// Lines and periods are added up: a line that ran an hour does not weigh as
// much as one that ran a day.
func TestTogetherIsNotTheMeanOfThePercentages(t *testing.T) {
	a := oeeMeasure{Planned: 480, Known: 480, Run: 240, Timed: 240, Ideal: 120, Produced: ptr(200.0), Good: ptr(150.0), Judged: 200, Passed: 150,
		Availability: sourceTag, Performance: sourceTag, Quality: sourceTag}
	b := oeeMeasure{Planned: 60, Known: 60, Run: 60, Timed: 60, Ideal: 90, Produced: ptr(100.0), Good: ptr(120.0), Judged: 100, Passed: 120,
		Availability: sourceTag, Performance: sourceTag, Quality: sourceTag}
	off := oeeMeasure{Availability: sourceTag, Performance: sourceTag, Quality: sourceTag}
	parts := []oeeMeasure{a, b, off}
	all := lines(parts)
	s := all.snapshot()
	near(t, "availability", s.Availability, 100*300/540.0)
	near(t, "performance", s.Performance, 100*(120+60)/300.0) // the second is as good as it can be, not better
	near(t, "quality", s.Quality, 100*(150+100)/300.0)
	near(t, "pieces", s.PiecesProduced, 300)
	if s.AvailabilitySource != sourceRollup || s.PlannedMinutes != 540 {
		t.Errorf("by %s, planned %v", s.AvailabilitySource, s.PlannedMinutes)
	}
	if parts[1].Ideal != 90 {
		t.Error("the lines were changed")
	}
	// The parts of a period make up for each other.
	all = pool(parts)
	near(t, "performance of the two hours", all.snapshot().Performance, 100*(120+90)/300.0)
	all = lines([]oeeMeasure{off, off})
	if s := all.snapshot(); !s.Unplanned || s.OEE != nil {
		t.Errorf("all off: %+v", s)
	}
	// One line without a counter does not hide the other's.
	b.Performance, b.Timed, b.Ideal = sourceNone, 0, 0
	all = lines([]oeeMeasure{b, a})
	if s := all.snapshot(); s.PerformanceSource != sourceRollup || len(s.Missing) != 0 {
		t.Errorf("performance by %s, missing %v", s.PerformanceSource, s.Missing)
	}
}

// All the lines together are held to what each of them is held to.
func TestTheTargetOfAllTheLines(t *testing.T) {
	line := func(target float64, window int) OEEProfile {
		return OEEProfile{TargetOEE: target, WindowMinutes: window}
	}
	for name, c := range map[string]struct {
		profiles []OEEProfile
		planned  []float64
		window   int
		target   *float64
	}{
		"the same":            {[]OEEProfile{line(80, 480), line(80, 480)}, []float64{480, 60}, 480, ptr(80.0)},
		"by the planned time": {[]OEEProfile{line(90, 480), line(60, 60)}, []float64{450, 50}, 0, ptr(87.0)},
		"off shift":           {[]OEEProfile{line(90, 480), line(60, 480)}, []float64{0, 0}, 480, ptr(75.0)},
		"one without":         {[]OEEProfile{line(0, 480), line(60, 480)}, []float64{480, 480}, 480, ptr(60.0)},
		"none":                {[]OEEProfile{line(0, 480)}, []float64{480}, 480, nil},
	} {
		now := linesNow{profiles: c.profiles}
		for _, p := range c.planned {
			now.measures = append(now.measures, oeeMeasure{Planned: p})
		}
		window, target := now.aim()
		if window != c.window || (target == nil) != (c.target == nil) || target != nil && *target != *c.target {
			t.Errorf("%s: %d, %v", name, window, target)
		}
	}
}
