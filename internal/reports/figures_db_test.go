package reports

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
)

// plant is a historian at noon of 23 December 2026, in UTC.
func plant(t *testing.T) (*historytest.DB, *DBSource) {
	t.Helper()
	h := historytest.New(t)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	return h, &DBSource{DB: h.DB, OrgID: 1, Now: func() time.Time { return now }}
}

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Skip("no tzdata")
	}
	return loc
}

func (f *Figures) check(t *testing.T, name, agg string, want float64) {
	t.Helper()
	v, ok := f.Of(agg)
	if math.IsNaN(want) {
		if ok {
			t.Errorf("%s: %s = %v, want nothing", name, agg, v)
		}
		return
	}
	if !ok || math.Abs(v-want) > 1e-6*(1+math.Abs(want)) {
		t.Errorf("%s: %s = %v (%v), want %v", name, agg, v, ok, want)
	}
}

func TestFiguresByTime(t *testing.T) {
	h, src := plant(t)
	in := zone(t, "Asia/Kolkata") // +05:30
	day := time.Date(2026, 12, 21, 0, 0, 0, 0, in)
	at := func(hour, minute int) time.Time {
		return day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute)
	}
	// A measure every eight hours, on a straight line: 0 at -4, 8 at 4, 16 at
	// 12, 8 at 20, 0 at 28: at midnight it is 4, at the end of the day 4.
	for i, v := range []float64{0, 8, 16, 8, 0} {
		h.Put(2, at(-4+8*i, 0), v)
	}
	// A pump on since the evening before, off from 10:30 to 11:00.
	h.Put(3, at(-5, 0), 1)
	h.Put(3, at(10, 30), 0)
	h.Put(3, at(11, 0), 1)
	// A counter of 60 an hour, read every ten minutes, set to zero at 9:35;
	// the gateway is away from 10:20 to 11:40.
	for m := -10; m <= 25*60; m += 10 {
		if m > 10*60+20 && m < 11*60+40 {
			continue
		}
		v := float64(1000 + m)
		if m >= 9*60+40 {
			v = float64(m - 9*60 - 35)
		}
		h.Put(4, at(0, m), v)
	}
	h.Bad(4, at(10, 20).Add(time.Second))
	h.Refresh()

	whole := Stretch{{From: at(0, 0), To: at(24, 0)}}
	morning := Stretch{{From: at(8, 0), To: at(10, 0)}, {From: at(14, 30), To: at(16, 0)}} // a band of two parts
	got, err := src.Figures(context.Background(), []int{2, 3, 4, 6}, []Stretch{whole, morning}, map[int]bool{3: true, 4: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got[6]; ok || len(got) != 3 {
		t.Fatalf("tags %v: one of them is another organization's", got)
	}
	lab := got[2]
	// The triangle's area: from 4 up to 16 at noon and down to 4 again.
	lab[0].check(t, "lab", AggAvg, 10)
	lab[0].check(t, "lab", AggIntegral, 240)
	lab[0].check(t, "lab", AggMin, 4)
	lab[0].check(t, "lab", AggMax, 16)
	lab[0].check(t, "lab", AggLast, 4)
	lab[0].check(t, "lab", AggCount, 3)
	lab[0].check(t, "lab", AggSum, 32)
	lab[0].check(t, "lab", AggDelta, math.NaN()) // not asked for
	// 12 to 14 for two hours, 13.5 to 12 for an hour and a half.
	lab[1].check(t, "lab, band", AggIntegral, 26+12.75*1.5)
	lab[1].check(t, "lab, band", AggAvg, (26+12.75*1.5)/3.5)
	lab[1].check(t, "lab, band", AggCount, 0)
	if c := lab[0].Coverage(AggAvg); c != 1 {
		t.Errorf("lab coverage %v", c)
	}

	pump := got[3]
	pump[0].check(t, "pump", AggIntegral, 23.5)
	pump[0].check(t, "pump", AggAvg, 23.5/24)
	pump[1].check(t, "pump, band", AggIntegral, 3.5)
	pump[1].check(t, "pump, band", AggMin, 1)
	pump[0].check(t, "pump, how many starts", AggDelta, 1)
	if len(pump[0].Drops) != 0 {
		t.Errorf("a pump that stopped is told as a counter that was reset: %+v", pump[0].Drops)
	}

	// A tag of whole numbers is held, so each step counts when it is read: 580
	// from the 990 before midnight to the 1570 of 9:30, 5 since the reset at
	// 9:40, 850 more to the reading of 23:50. The outage is in it.
	energy := got[4]
	energy[0].check(t, "energy", AggDelta, 1435)
	if n := len(energy[0].Drops); n != 1 || !energy[0].Drops[0].At.Equal(at(9, 40)) {
		t.Errorf("drops %+v", energy[0].Drops)
	}
	if known, counted := energy[0].Coverage(AggAvg), energy[0].Coverage(AggDelta); math.Abs(known-(1-79.9833/1440)) > 1e-4 || counted != 1 {
		t.Errorf("energy covered %v, counted %v", known, counted)
	}
}

// Nothing is known after now, and what is still to come is not missing.
func TestFiguresOfAPeriodNotOver(t *testing.T) {
	h, src := plant(t)
	now := src.Now()
	h.Put(3, now.Add(-30*time.Hour), 1)
	h.Put(1, now.Add(-90*24*time.Hour), 42) // has not changed since
	h.Put(4, now.Add(-90*24*time.Hour), 7)
	h.Refresh()
	iv := func(from, to time.Duration) Stretch { return Stretch{{From: now.Add(from), To: now.Add(to)}} }
	got, err := src.Figures(context.Background(), []int{1, 2, 3, 4},
		[]Stretch{iv(-time.Hour, 23*time.Hour), iv(time.Hour, 2*time.Hour), iv(-40*time.Hour, -20*time.Hour), nil}, map[int]bool{4: true})
	if err != nil {
		t.Fatal(err)
	}
	pump := got[3]
	pump[0].check(t, "to come", AggIntegral, 1)
	if pump[0].Coverage(AggIntegral) != 1 {
		t.Errorf("covered %v", pump[0].Coverage(AggIntegral))
	}
	pump[1].check(t, "tomorrow", AggAvg, math.NaN())
	pump[2].check(t, "from before the first reading", AggIntegral, 10)
	if c := pump[2].Coverage(AggIntegral); c != 0.5 {
		t.Errorf("covered %v", c)
	}
	pump[3].check(t, "a band with no hours", AggAvg, math.NaN())
	for _, agg := range []string{AggAvg, AggMin, AggMax, AggLast} {
		got[1][0].check(t, "constant", agg, 42)
	}
	got[1][0].check(t, "constant", AggSum, math.NaN())
	got[4][0].check(t, "counter standing still", AggDelta, 0)
	got[2][0].check(t, "a tag without history", AggAvg, math.NaN())
	got[2][0].check(t, "a tag without history", AggCount, math.NaN())
	if c := got[2][0].Coverage(AggAvg); c != 0 {
		t.Errorf("a tag without history is covered %v", c)
	}
}

// The day of 25 hours, in the bands of a calendar.
func TestReportOfTheLongestDay(t *testing.T) {
	h, src := plant(t)
	r := zone(t, "Europe/Rome")
	from := time.Date(2026, 10, 25, 0, 0, 0, 0, r)
	h.Put(3, from.Add(-3*time.Hour), 1)
	h.Put(1, from.Add(-3*time.Hour), 10)
	h.Put(1, from.Add(30*time.Hour), 10)
	h.Exec(`UPDATE tags SET eu_unit = 'kW' WHERE id = 1`)
	h.Refresh()
	cal := Calendar{Bands: []Band{{Key: "day"}, {Key: "night"}}, DefaultBand: "night", Rules: []BandRule{{From: "07:30", To: "21:45", Band: "day"}}}
	def := Definition{Title: "x", Calendar: "calendar:1", Sections: []Section{
		{Type: SectionTable, Tags: []int{1, 3}, Aggregates: []string{AggIntegral}, ByBand: true},
		{Type: SectionChart, Tags: []int{3}, Aggregate: AggIntegral, Interval: "hour"},
	}}
	doc, err := Build(context.Background(), src, &def, &Input{PeriodKind: PeriodDay, From: from, To: from.AddDate(0, 0, 1), Zone: r, Calendar: &cal, GeneratedAt: src.Now()})
	if err != nil {
		t.Fatal(err)
	}
	var rows []string
	for _, r := range doc.Blocks[0].Tables[0].Rows {
		cells := make([]string, len(r))
		for i, c := range r {
			cells[i] = c.Text
		}
		rows = append(rows, strings.Join(cells, " "))
	}
	want := "level kW 250,00 142,50 107,50|pump  25,00 14,25 10,75|Ore nella fascia h 25 14,25 10,75"
	if got := strings.Join(rows, "|"); got != want {
		t.Errorf("rows %s\nwant %s", got, want)
	}
	if v := doc.Blocks[1].Chart.Series[0].Values; len(v) != 25 || *v[2] != 1 || *v[3] != 1 {
		t.Errorf("chart %v", v)
	}
}
