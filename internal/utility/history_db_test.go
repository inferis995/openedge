package utility

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
)

// day is a Monday in Rome.
var day = func() time.Time {
	loc, err := time.LoadLocation("Europe/Rome")
	if err != nil {
		loc = time.FixedZone("CET", 3600)
	}
	return time.Date(2026, 12, 21, 0, 0, 0, 0, loc)
}()

func at(hour, minute int) time.Time {
	return day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute)
}

// waterworks is a historian at an instant, with the tables of the pack. The
// tags 1 and 2 are REAL (held here), 4 is a counter, 6 is another
// organization's.
func waterworks(t *testing.T, now *time.Time) (*historytest.DB, *history.Store) {
	t.Helper()
	h := historytest.New(t)
	h.Exec(`UPDATE tags SET trend_line = 'step' WHERE id IN (1, 2)`)
	h.Exec(`CREATE TABLE water_mnf (district_id INT NOT NULL, night DATE NOT NULL, mnf_m3h FLOAT8 NOT NULL, mnf_at TIMESTAMPTZ,
		avg_m3h FLOAT8 NOT NULL, buckets INT NOT NULL, over BOOLEAN NOT NULL DEFAULT false, computed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		PRIMARY KEY (district_id, night))`)
	return h, history.NewAt(h.DB, func() time.Time { return *now })
}

func same(t *testing.T, what string, got *float64, want float64) {
	t.Helper()
	switch {
	case got == nil && math.IsNaN(want):
	case got == nil:
		t.Errorf("%s: not known, want %v", what, want)
	case math.Abs(*got-want) > 1e-4:
		t.Errorf("%s: %v, want %v", what, *got, want)
	}
}

var unknown = math.NaN()

func balance(t *testing.T, d *District, h *history.Store, from, to time.Time) Balance {
	t.Helper()
	b, err := d.Balance(context.Background(), h, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := json.Marshal(b); err != nil {
		t.Fatal(err)
	}
	return b
}

// 100 m³/h come in, held since the evening before; the meter's gateway is away
// from 10:20 to 16:20. 80 go out all day.
func TestBalanceWithAMeterAway(t *testing.T) {
	now := at(30, 0)
	db, h := waterworks(t, &now)
	db.Put(1, at(-6, 0), 100)
	db.Bad(1, at(10, 20))
	db.Put(1, at(16, 20), 100)
	db.Put(2, at(-6, 0), 80)
	db.Refresh()
	d := &District{OrgID: 1, Inputs: []int{1}, Outputs: []int{2}, Measure: "flow"}
	b := balance(t, d, h, at(0, 0), at(24, 0))
	same(t, "in", b.InputM3, 1800)
	same(t, "out, while both are known", b.OutputM3, 1440)
	same(t, "loss", b.LossM3, 360)
	same(t, "loss %", b.LossPct, 20)
	if b.Coverage != 0.75 || len(b.Meters) != 2 || b.Meters[0].Coverage != 0.75 || b.Meters[1].Coverage != 1 || b.Meters[1].Role != "output" {
		t.Errorf("%+v", b)
	}
	same(t, "all that went out", b.Meters[1].M3, 1920)

	// The same over a month, read by the hour, and over a quarter, by the day.
	for _, days := range []int{20, 90} {
		long := balance(t, &District{OrgID: 1, Inputs: []int{1}, Measure: "flow"}, h, at(-24*days, 0), at(24, 0))
		same(t, "in, since the evening before", long.InputM3, 600+1800)
	}
}

// What is still to come has not flowed, and is not missing.
func TestBalanceBeyondNow(t *testing.T) {
	now := at(12, 0)
	db, h := waterworks(t, &now)
	db.Put(1, at(9, 0), 100)
	db.Refresh()
	d := &District{OrgID: 1, Inputs: []int{1}, Measure: "flow"}
	b := balance(t, d, h, at(11, 0), at(35, 0))
	same(t, "in", b.InputM3, 100)
	if b.Coverage != 1 {
		t.Errorf("coverage %v", b.Coverage)
	}
	b = balance(t, d, h, at(13, 0), at(14, 0))
	same(t, "tomorrow", b.InputM3, unknown)
	// A meter nobody has heard of, or of another organization: no loss can be
	// told, and no zero.
	for _, id := range []int{2, 6, 99} {
		b = balance(t, &District{OrgID: 1, Inputs: []int{1}, Outputs: []int{id}, Measure: "flow"}, h, at(9, 0), at(12, 0))
		same(t, "loss", b.LossM3, unknown)
		same(t, "input meter alone", b.Meters[0].M3, 300)
		if b.Coverage != 0 || b.Meters[1].M3 != nil {
			t.Errorf("tag %d: %+v", id, b)
		}
	}
}

// Totalizers: one replaced at 9:05, one read every eight hours, both away for
// a while.
func TestBalanceOfTotalizers(t *testing.T) {
	now := at(30, 0)
	db, h := waterworks(t, &now)
	db.Exec(`INSERT INTO tags (gateway_id, code, alias, data_type) VALUES (1, '7', 'out', 'DINT')`)
	// 2 m³ a minute, read every ten.
	for m := -60; m <= 25*60; m += 10 {
		if m > 10*60+20 && m < 11*60+40 {
			continue
		}
		v := float64(50000 + 2*m)
		if m > 9*60+5 {
			v = float64(2 * (m - 9*60 - 5))
		}
		db.Put(4, at(0, m), v)
	}
	db.Bad(4, at(10, 21))
	// 100 m³/h.
	for hour := -2; hour <= 30; hour += 8 {
		db.Put(7, at(hour, 0), 1000+100*float64(hour))
	}
	db.Refresh()
	d := &District{OrgID: 1, Inputs: []int{4}, Outputs: []int{7}, Measure: "volume"}
	b := balance(t, d, h, at(0, 0), at(24, 0))
	same(t, "in: ten minutes to the reset are gone, five of them known", b.InputM3, 2*(1440-5))
	same(t, "out", b.OutputM3, 2400)
	if b.Coverage != 1 {
		t.Errorf("coverage %v", b.Coverage)
	}
}

// The input is read every ten minutes, 100 m³/h; the output is a logger that
// sends its 80 m³/h at six, once a day. What flowed since is not known yet, and
// is no loss.
func TestBalanceSinceTheLastReading(t *testing.T) {
	now := at(12, 0)
	db, h := waterworks(t, &now)
	db.Exec(`INSERT INTO tags (gateway_id, code, alias, data_type) VALUES (1, '7', 'out', 'DINT')`)
	for m := -36 * 60; m <= 12*60; m += 10 {
		db.Put(4, at(0, m), math.Round(float64(m)*100/60)+90_000)
	}
	for hour := -42; hour <= 6; hour += 24 {
		db.Put(7, at(hour, 0), 9000+80*float64(hour))
	}
	db.Refresh()
	d := &District{OrgID: 1, Inputs: []int{4}, Outputs: []int{7}, Measure: "volume"}
	b := balance(t, d, h, at(-12, 0), at(12, 0))
	same(t, "in", b.InputM3, 1800)
	same(t, "out", b.OutputM3, 1440)
	same(t, "loss %", b.LossPct, 20)
	if b.Coverage != 0.75 {
		t.Errorf("coverage %v", b.Coverage)
	}
	b = balance(t, d, h, at(7, 0), at(12, 0))
	same(t, "since then", b.LossM3, unknown)
	same(t, "the input alone", b.Meters[0].M3, 500)

	// Of the last quarter of an hour of the night only the first minutes were
	// read: it is not the lowest flow of the night.
	now = at(4, 1)
	db.Exec(`DELETE FROM tag_history WHERE tag_id = 4 AND time > $1`, at(3, 50))
	night := &District{OrgID: 1, Inputs: []int{4}, Measure: "volume", NightStart: 120, NightEnd: 240, BucketMin: 15, TimeZone: "Europe/Rome"}
	nf, err := night.Night(context.Background(), h, day)
	if err != nil || math.Abs(nf.MNF-100) > 4 || nf.Buckets != 7 {
		t.Errorf("night: %+v, %v", nf, err)
	}

	// Silent for more than a day: the valve is closed.
	now = at(31, 0)
	b = balance(t, &District{OrgID: 1, Inputs: []int{7}, Measure: "volume"}, h, at(6, 0), at(30, 0))
	same(t, "closed", b.InputM3, 0)
}

func TestNight(t *testing.T) {
	now := at(24, 0)
	db, h := waterworks(t, &now)
	limit := 10.0
	d := &District{ID: 5, OrgID: 1, Inputs: []int{1}, Outputs: []int{2}, Measure: "flow", NightStart: 120, NightEnd: 240, BucketMin: 15,
		TimeZone: "Europe/Rome", Threshold: &limit}
	ctx := context.Background()
	// In 30 m³/h, 12 from 3:00 to 3:15; out 4 since the evening.
	db.Put(1, at(-2, 0), 30)
	db.Put(2, at(-2, 0), 4)
	if _, err := d.Night(ctx, h, day); !errors.Is(err, ErrNightNotIn) {
		t.Errorf("held since the evening: %v", err)
	}
	db.Put(1, at(3, 0), 12)
	db.Put(1, at(3, 15), 30)
	db.Put(1, at(6, 0), 30)
	if _, err := d.Night(ctx, h, day); !errors.Is(err, ErrNightNotIn) {
		t.Errorf("one meter still silent: %v", err)
	}
	db.Put(2, at(6, 0), 4)
	nf, err := d.Night(ctx, h, day)
	if err != nil || nf.MNF != 8 || !nf.At.Equal(at(3, 0)) || nf.Buckets != 8 || nf.Expected != 8 || math.Abs(nf.Avg-(7*26+8)/8.0) > 1e-6 || !nf.Enough() {
		t.Errorf("%+v, %v", nf, err)
	}
	// Away from 2:10 to 3:40: three quarters of the hour are left.
	db.Exec(`DELETE FROM tag_history WHERE tag_id = 1 AND time >= $1 AND time < $2`, at(2, 0), at(4, 0))
	db.Bad(1, at(2, 10))
	db.Put(1, at(3, 40), 20)
	nf, err = d.Night(ctx, h, day)
	if err != nil || nf.MNF != 16 || nf.Buckets != 1 || nf.Enough() {
		t.Errorf("with a hole: %+v, %v", nf, err)
	}
	db.Exec(`DELETE FROM tag_history WHERE tag_id = 1 AND time = $1`, at(3, 40))
	if _, err = d.Night(ctx, h, day); !errors.Is(err, ErrNoNightData) {
		t.Errorf("away all night: %v", err)
	}
}

// A totalizer read once a shift, and one nobody could read: the first gives
// the same flow all night, the second none, not a zero.
func TestNightOfTotalizers(t *testing.T) {
	now := at(30, 0)
	db, h := waterworks(t, &now)
	d := &District{ID: 5, OrgID: 1, Inputs: []int{4}, Measure: "volume", NightStart: 120, NightEnd: 240, BucketMin: 15, TimeZone: "Europe/Rome"}
	db.Put(4, at(-2, 0), 1000)
	db.Put(4, at(6, 0), 1096)
	nf, err := d.Night(context.Background(), h, day)
	if err != nil || nf.MNF != 12 || nf.Buckets != 8 {
		t.Errorf("%+v, %v", nf, err)
	}
	db.Exec(`DELETE FROM tag_history`)
	db.Bad(4, at(-3, 0))
	db.Bad(4, at(5, 0))
	if nf, err := d.Night(context.Background(), h, day); !errors.Is(err, ErrNoNightData) {
		t.Errorf("away: %+v, %v", nf, err)
	}
}

// The day the clocks change the night still ends at four.
func TestNightByTheClockOnTheWall(t *testing.T) {
	d := &District{NightStart: 120, NightEnd: 240, BucketMin: 15, TimeZone: "Europe/Rome"}
	for date, hours := range map[string]float64{"2026-10-25": 2, "2026-10-26": 2, "2026-03-29": 1} {
		night, _ := time.ParseInLocation(dayFormat, date, d.Location())
		from, to := d.NightWindow(night)
		if to.Sub(from).Hours() != hours || from.In(d.Location()).Hour() < 2 || to.In(d.Location()).Hour() != 4 {
			t.Errorf("%s: %s to %s", date, from, to)
		}
	}
}

// nightShift is a district with a flow on the tag 1, and whoever looks at its
// nights.
type nightShift struct {
	*historytest.DB
	h   *history.Store
	d   *District
	w   *Nights
	now time.Time
}

// newNightShift has a reading of 5 m³/h every hour, until the evening before.
func newNightShift(t *testing.T) *nightShift {
	t.Helper()
	s := &nightShift{now: at(4, 5)}
	s.DB, s.h = waterworks(t, &s.now)
	limit := 10.0
	s.d = &District{ID: 5, OrgID: 1, Inputs: []int{1}, Measure: "flow", NightStart: 120, NightEnd: 240, BucketMin: 15, TimeZone: "Europe/Rome", Threshold: &limit}
	s.w = NewNights(s.DB.DB, s.h)
	s.flow(at(-7*24, 0), at(-2, 0), 5)
	return s
}

func (s *nightShift) flow(from, to time.Time, v float64) {
	for x := from; x.Before(to); x = x.Add(time.Hour) {
		s.Put(1, x, v)
	}
}

// look works out the nights that are due at that time, by date.
func (s *nightShift) look(at time.Time) map[string]error {
	s.T.Helper()
	s.now = at
	s.Refresh()
	due, err := s.w.Due(context.Background(), s.d)
	if err != nil {
		s.T.Fatal(err)
	}
	out := map[string]error{}
	for _, n := range due {
		_, err := s.d.Record(context.Background(), s.DB.DB, s.h, n)
		out[n.Format(dayFormat)] = err
	}
	return out
}

func (s *nightShift) stored(night string) (mnf float64, over bool) {
	s.T.Helper()
	if err := s.QueryRowContext(context.Background(), `SELECT mnf_m3h, over FROM water_mnf WHERE night = $1::date`, night).Scan(&mnf, &over); err != nil {
		s.T.Fatalf("%s: %v", night, err)
	}
	return mnf, over
}

// A logger that sends the night in the morning.
func TestNightsWaitForTheirReadings(t *testing.T) {
	s := newNightShift(t)
	got := s.look(at(4, 5))
	if len(got) != 7 || !errors.Is(got["2026-12-21"], ErrNightNotIn) || got["2026-12-20"] != nil {
		t.Errorf("first look: %v", got)
	}
	if got = s.look(at(4, 15)); len(got) != 0 {
		t.Errorf("nothing came, and yet %v", got)
	}
	s.flow(at(-2, 0), at(7, 0), 12)
	if got = s.look(at(7, 0)); got["2026-12-21"] != nil || len(got) < 1 {
		t.Errorf("after the logger: %v", got)
	}
	if mnf, over := s.stored("2026-12-21"); mnf != 12 || !over {
		t.Errorf("last night: %v %v", mnf, over)
	}
	// What goes on coming is looked at once an hour.
	s.Put(1, at(7, 5), 12)
	if got = s.look(at(7, 10)); len(got) != 0 {
		t.Errorf("ten minutes later: %v", got)
	}
	if got = s.look(at(8, 10)); len(got) == 0 {
		t.Error("an hour later nothing is due")
	}
}

// A closed valve, whose zero is stored when it changes only: it is waited for a
// day, and then it is what it was.
func TestAMeterThatStandsStill(t *testing.T) {
	s := newNightShift(t)
	s.d.Outputs = []int{2}
	s.Put(2, at(-9*24, 0), 0)
	s.flow(at(-2, 0), at(5, 0), 12)
	if got := s.look(at(6, 0)); !errors.Is(got["2026-12-21"], ErrNightNotIn) || got["2026-12-20"] != nil {
		t.Errorf("in the morning: %v", got)
	}
	if got := s.look(at(20, 0)); len(got) != 0 {
		t.Errorf("in the evening: %v", got)
	}
	got := s.look(at(28, 5))
	if err, ok := got["2026-12-21"]; !ok || err != nil {
		t.Errorf("after a day: %v", got)
	}
	if mnf, _ := s.stored("2026-12-21"); mnf != 12 {
		t.Errorf("the night: %v", mnf)
	}

	// Nobody is heard of any more: after a week the night is what the history
	// holds.
	s.Exec(`DELETE FROM tag_history WHERE time >= $1`, at(-2, 0))
	for days, want := range map[int]error{6: ErrNightNotIn, 8: nil} {
		s.now = at(days*24, 0)
		if nf, err := s.d.Night(context.Background(), s.h, day); !errors.Is(err, want) || err == nil && nf.MNF != 5 {
			t.Errorf("after %d days: %+v, %v", days, nf, err)
		}
	}
}

// Three days late, a dip in a night already worked out; the nights far from it
// stay as they are.
func TestANightIsWorkedOutAgain(t *testing.T) {
	s := newNightShift(t)
	s.flow(at(-2, 0), at(7, 0), 12)
	s.look(at(7, 0))
	s.Put(1, at(-3*24+2, 30), 2)
	s.Put(1, at(-3*24+3, 30), 5)
	got := s.look(at(9, 20))
	if _, ok := got["2026-12-18"]; !ok {
		t.Errorf("late readings: %v", got)
	}
	if _, ok := got["2026-12-15"]; ok {
		t.Errorf("a night nothing came for: %v", got)
	}
	if mnf, _ := s.stored("2026-12-18"); mnf != 2 {
		t.Errorf("night with late readings: %v", mnf)
	}
	r, err := s.d.Record(context.Background(), s.DB.DB, s.h, at(-24, 0))
	if err != nil || r.Latest || r.Again {
		t.Errorf("an earlier night: %+v, %v", r, err)
	}
	r, err = s.d.Record(context.Background(), s.DB.DB, s.h, day)
	if err != nil || !r.Latest || !r.Again || !r.Over {
		t.Errorf("last night again: %+v, %v", r, err)
	}
	// After a start all of them are looked at once.
	s.w = NewNights(s.DB.DB, s.h)
	if got = s.look(at(9, 25)); len(got) != 7 {
		t.Errorf("after a start: %v", got)
	}
}

// Sun of 600 W/m² from 8 to 16, the plant gives 50 kW and trips from 10 to 12;
// the sensor of the irradiance is away from 13 to 14.
func TestPlantDay(t *testing.T) {
	now := at(36, 0)
	db, h := waterworks(t, &now)
	one, two, four := 1, 2, 4
	p := &Plant{OrgID: 1, PeakKWp: 100, IrradianceTagID: &one, PowerTagID: &two, PowerUnit: "kW", EnergyUnit: "kWh", ThresholdWm2: 50}
	db.Put(1, at(-4, 0), 0)
	db.Put(1, at(8, 0), 600)
	db.Bad(1, at(13, 0))
	db.Put(1, at(14, 0), 600)
	db.Put(1, at(16, 0), 0)
	db.Put(2, at(-4, 0), 0)
	db.Put(2, at(8, 0), 50)
	db.Put(2, at(10, 0), 0)
	db.Put(2, at(12, 0), 50)
	db.Put(2, at(16, 0), 0)
	db.Refresh()
	ctx := context.Background()
	total, days, err := p.ByDay(ctx, h, at(-24, 0), at(48, 0), day.Location())
	if err != nil || len(days) != 3 {
		t.Fatalf("%d days, %v", len(days), err)
	}
	d := days[1]
	same(t, "energy", d.EnergyKWh, 300)
	same(t, "irradiation: seven hours of 600", d.IrradiationKWhM2, 4.2)
	same(t, "specific yield", d.FinalYieldKWhKWp, 3)
	same(t, "performance ratio, without the hour nobody knows the sun of", d.PerformanceRatio, 2.5/4.2)
	same(t, "sun", d.SunHours, 7)
	same(t, "producing", d.ProducingSunHours, 5)
	same(t, "availability", d.AvailabilityPct, 100*5.0/7)
	same(t, "exported", d.ExportKWh, unknown)
	same(t, "covered", d.Coverage, 23.0/24)
	same(t, "energy covered", d.EnergyCoverage, 1)
	// The day before begins to be known at 20:00; today is known up to now.
	same(t, "the day before", days[0].Coverage, 4.0/24)
	same(t, "nothing given in the dark", days[0].EnergyKWh, 0)
	same(t, "no sun, no availability", days[0].AvailabilityPct, unknown)
	same(t, "no sun, no ratio", days[0].PerformanceRatio, unknown)
	same(t, "today", days[2].Coverage, 1)
	same(t, "in all", total.EnergyKWh, 300)

	// The same energy from a counter in Wh read every six hours: what it says is
	// spread evenly, what it adds up to is exact.
	db.Put(4, at(-6, 0), 1_000_000)
	db.Put(4, at(6, 0), 1_000_000)
	db.Put(4, at(18, 0), 1_300_000)
	db.Put(4, at(30, 0), 1_300_000)
	db.Refresh()
	p.EnergyTagID, p.EnergyUnit, p.ExportTagID, p.ExportUnit = &four, "Wh", &four, "Wh"
	c, err := p.Performance(ctx, h, at(0, 0), at(24, 0))
	if err != nil {
		t.Fatal(err)
	}
	same(t, "counted", c.EnergyKWh, 300)
	same(t, "exported", c.ExportKWh, 300)
	same(t, "ratio over the 23 hours", c.PerformanceRatio, (300-300.0/12)/100/4.2)
	// A quarter is read by the hour.
	if c, err = p.Performance(ctx, h, at(-24*80, 0), at(24, 0)); err != nil {
		t.Fatal(err)
	}
	same(t, "over a quarter", c.EnergyKWh, 300)
	same(t, "sun over a quarter", c.SunHours, 7)

	// Nothing known: no figure at all, and it can be written.
	c, err = p.Performance(ctx, h, at(-24*30, 0), at(-24*29, 0))
	if err != nil || c.EnergyKWh != nil || c.SunHours != nil || c.PerformanceRatio != nil || *c.Coverage != 0 {
		t.Errorf("%+v, %v", c, err)
	}
	if _, err := json.Marshal(c); err != nil {
		t.Error(err)
	}
}

// Half past five: a day in Kolkata begins at 18:30 UTC.
func TestPlantDayInAHalfHourZone(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Skip("no tzdata")
	}
	from := time.Date(2026, 12, 20, 0, 0, 0, 0, loc)
	now := from.AddDate(0, 0, 3)
	db, h := waterworks(t, &now)
	one, two := 1, 2
	p := &Plant{OrgID: 1, PeakKWp: 10, IrradianceTagID: &one, PowerTagID: &two, PowerUnit: "kW"}
	db.Put(1, from.Add(-time.Hour), 0)
	db.Put(2, from.Add(-time.Hour), 0)
	for i := 0; i < 2; i++ {
		db.Put(2, from.AddDate(0, 0, i).Add(23*time.Hour+45*time.Minute), float64(4*i+4)) // 4 kW, 8 from the next evening
	}
	db.Refresh()
	_, days, err := p.ByDay(context.Background(), h, from, from.AddDate(0, 0, 2), loc)
	if err != nil || len(days) != 2 || days[0].Day != "2026-12-20" {
		t.Fatalf("%+v, %v", days, err)
	}
	same(t, "first day", days[0].EnergyKWh, 1)
	same(t, "second day", days[1].EnergyKWh, 4*23.75+8*0.25)
}
