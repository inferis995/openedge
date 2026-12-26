package handlers

import (
	"context"
	"encoding/json"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/forecast"
)

func pieces(n float64) *float64 { return &n }

func TestProjectOEE(t *testing.T) {
	same := func(x, want float64) bool { return math.Abs(x-want) < 1e-9 }
	project := func(m oeeMeasure, next toCome) OEEForecast {
		o := OEEForecast{Missing: []string{}}
		o.project(&m, next, 100)
		return o
	}
	// Half of a shift of eight hours: three running, 290 pieces of which 285
	// good. In the other half four hours running and 410 pieces, 380 good.
	half := oeeMeasure{Planned: 240, Known: 240, Run: 180, Timed: 180, Ideal: 174, Produced: pieces(290), Good: pieces(285), Judged: 290, Passed: 285}
	next := toCome{planned: 240, run: &Band{3, 4, 5}, produced: &Band{310, 410, 460}, good: &Band{300, 380, 430}}
	got := project(half, next)
	if len(got.Missing) != 0 || !same(*got.PlannedHours, 8) || !same(got.Produced.Q50, 700) || !same(got.Good.Q50, 665) || !same(got.RunHours.Q50, 7) {
		t.Fatalf("%+v", got)
	}
	// 700 pieces in 7 hours running is the rate it should have: the hour it
	// stood still is in the availability only. No more than the hours left can
	// be run.
	if !same(got.Availability.Q50, 87.5) || !same(got.Availability.Q90, 87.5) || !same(got.Performance.Q50, 100) || !same(got.Quality.Q50, 95) {
		t.Errorf("A %v P %v Q %v", got.Availability, got.Performance, got.Quality)
	}
	if !same(got.OEE.Q50, 0.875*95) || got.OEE.Q10 >= got.OEE.Q50 || got.OEE.Q90 < got.OEE.Q50 {
		t.Errorf("OEE %+v", got.OEE)
	}

	// The least it may run goes with the most pieces an hour.
	fast := project(half, toCome{planned: 240, run: &Band{2, 3, 4}, produced: &Band{330, 330, 330}})
	if p := fast.Performance; !same(p.Q10, 100*620/700.0) || !same(p.Q50, 100) || !same(p.Q90, 100) || !same(fast.OEE.Q50, 75) {
		t.Errorf("performance %+v OEE %+v", p, fast.OEE)
	}

	// It is not known whether it ran for one of the first four hours: that
	// hour is neither running nor a stop.
	away := half
	away.Known = 180
	if got = project(away, next); !same(got.Availability.Q50, 100) {
		t.Errorf("after an outage: %+v", got.Availability)
	}

	// No forecast for run time or good pieces: left out, as on the OEE page,
	// and said.
	got = project(half, toCome{planned: 240, produced: next.produced})
	if !reflect.DeepEqual(got.Missing, []string{"run_time", "good"}) || !same(got.OEE.Q50, 87.5) ||
		got.Availability != nil || got.Quality != nil || !same(got.Performance.Q50, 87.5) {
		t.Errorf("%+v %+v", got.Missing, got.OEE)
	}
	// In maintenance until the end: the OEE is the one of now.
	next.planned = 0
	if got = project(half, next); !same(got.OEE.Q50, 100*(180/240.0)*(174/180.0)*(285/290.0)) || got.OEE.Q10 != got.OEE.Q90 || !same(got.Produced.Q90, 290) {
		t.Errorf("%+v", got.OEE)
	}
	// Performance and availability never above 100%.
	if got = project(oeeMeasure{}, toCome{planned: 60, run: &Band{2, 2, 2}, produced: &Band{900, 900, 900}}); got.OEE.Q50 != 100 {
		t.Errorf("%+v", got.OEE)
	}
	// Nothing planned: no OEE.
	if got = project(oeeMeasure{}, toCome{produced: next.produced}); got.OEE != nil || !reflect.DeepEqual(got.Missing, []string{"planned_time"}) {
		t.Errorf("%+v", got)
	}
}

// What the OEE page measured of the shift, and the forecast of the rest of it:
// the shift has a planned stop still to come, and a forecast made an hour ago.
func TestTheOutlookIsTheOEEPageAndTheRest(t *testing.T) {
	f := newOEE(t)
	f.Exec(`CREATE TABLE tag_forecasts (tag_id INT PRIMARY KEY, status TEXT, generated_at TIMESTAMPTZ, periods JSONB)`)
	now := time.Now().Truncate(time.Minute)
	start, end := now.Add(-2*time.Hour), now.Add(2*time.Hour)
	f.profile("Linea", runTag, producedTag, goodTag, 100)
	f.Exec(`UPDATE oee_profiles SET respect_shifts = false, target_oee = 80`)
	f.runs(runTag, start.Add(-time.Hour), start.Add(90*time.Minute)) // and stopped since
	for i := 0; i <= 12; i++ {
		at := start.Add(time.Duration(600*i-1) * time.Second)
		f.Put(producedTag, at, float64(12*i))
		f.Put(goodTag, at, float64(9*i))
	}
	f.Exec(`INSERT INTO maintenance_windows (title, start_at, end_at, org_id) VALUES ('Filtri', $1, $2, 1)`, now.Add(time.Hour), now.Add(90*time.Minute))
	expect := func(tag int, soFar, total float64) {
		p, _ := json.Marshal([]forecast.PeriodTotal{
			{Period: forecast.PeriodShift, Name: "Mattino", Start: start, End: end, SoFar: soFar, Q10: total, Q50: total, Q90: total},
			{Period: forecast.PeriodDay, Start: start.Add(-time.Hour), End: end.Add(time.Hour), Q10: 1, Q50: 1, Q90: 1},
		})
		f.Exec(`INSERT INTO tag_forecasts VALUES ($1, 'ok', $2, $3) ON CONFLICT (tag_id) DO UPDATE SET periods = EXCLUDED.periods`, tag, now.Add(-time.Hour), string(p))
	}
	expect(runTag, 1, 2.5) // of the hour and a half in three hours, an hour is still to come
	expect(producedTag, 70, 220)
	expect(goodTag, 50, 140)
	h := NewForecastHandler(f.DB.DB, nil)
	list, err := h.oeeForecasts(context.Background(), 1, nil, now)
	if err != nil || len(list) != 1 {
		t.Fatalf("%v %+v", err, list)
	}
	o := list[0]
	if o.PeriodName != "Mattino" || len(o.Missing) != 0 || o.OEE == nil {
		t.Fatalf("%+v", o)
	}
	near(t, "planned hours", o.PlannedHours, 3.5)
	near(t, "running hours", &o.RunHours.Q50, 2.5)
	near(t, "pieces", &o.Produced.Q50, 144+100)
	near(t, "good pieces", &o.Good.Q50, 108+60)
	near(t, "availability", &o.Availability.Q50, 100*2.5/3.5)
	near(t, "performance", &o.Performance.Q50, 100*244/250.0)
	near(t, "quality", &o.Quality.Q50, 100*168/244.0)
	near(t, "OEE", &o.OEE.Q50, 100*168/350.0)

	// A line that runs between two speeds: on and off do not say it.
	f.Exec(`UPDATE oee_profiles SET run_from = 5`)
	if list, err = h.oeeForecasts(context.Background(), 1, nil, now); err != nil || !reflect.DeepEqual(list[0].Missing, []string{"run_time"}) {
		t.Errorf("%v %+v", err, list)
	}
	// Forecasts of a shift that is over say nothing of this one.
	if list, err = h.oeeForecasts(context.Background(), 1, nil, end.Add(2*time.Hour)); err != nil || list[0].OEE != nil || list[0].Missing[0] != "produced" {
		t.Errorf("%v %+v", err, list)
	}
	// Another organization's lines are not in it.
	if list, err = h.oeeForecasts(context.Background(), 2, nil, now); err != nil || len(list) != 0 {
		t.Errorf("%v %+v", err, list)
	}
}
