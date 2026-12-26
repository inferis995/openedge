package energy

import (
	"math"
	"math/rand"
	"slices"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

func near(t *testing.T, what string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s = %.6f, want %.6f (±%g)", what, got, want, tol)
	}
}

func ip(v int) *int { return &v }

func amt(q, cost float64, bands map[string]float64) Amount {
	return Amount{Conversion: Conversion{Quantity: q, KWh: q}, Cost: cost, ByBand: bands, Days: 1}
}

func TestBalanceUnmeteredShare(t *testing.T) {
	meters := []Meter{
		{ID: 1, Name: "Generale", Carrier: Electricity, SiteID: 1, CostCenter: "Generale"},
		{ID: 2, Name: "Linea 1", Carrier: Electricity, SiteID: 1, ParentID: ip(1), CostCenter: "Produzione"},
		{ID: 3, Name: "Linea 2", Carrier: Electricity, SiteID: 1, ParentID: ip(1), CostCenter: "Produzione"},
		{ID: 4, Name: "HVAC", Carrier: Electricity, SiteID: 1, ParentID: ip(1)},
		{ID: 5, Name: "UTA 1", Carrier: Electricity, SiteID: 1, ParentID: ip(4), CostCenter: "Servizi"},
		{ID: 6, Name: "Gas", Carrier: NaturalGas, SiteID: 1},
	}
	amounts := map[int]Amount{
		1: amt(1000, 200, map[string]float64{"F1": 600, "F2": 250, "F3": 150}),
		2: amt(400, 80, map[string]float64{"F1": 300, "F2": 60, "F3": 40}),
		3: amt(250, 50, map[string]float64{"F1": 150, "F2": 60, "F3": 40}),
		4: amt(200, 40, map[string]float64{"F1": 100, "F2": 60, "F3": 40}),
		5: amt(150, 30, map[string]float64{"F1": 80, "F2": 40, "F3": 30}),
		6: amt(80, 64, nil),
	}
	roots := Tree(meters, amounts)
	if len(roots) != 2 || roots[0].Meter.Name != "Gas" || roots[1].Meter.Name != "Generale" {
		t.Fatalf("roots: %+v", roots)
	}
	g := roots[1]
	if g.Unmetered == nil || g.UnmeteredPct == nil {
		t.Fatal("the general meter has children: it must have an unmetered share")
	}
	near(t, "unmetered quantity", g.Unmetered.Quantity, 150, 1e-9)
	near(t, "unmetered %", *g.UnmeteredPct, 15, 1e-9)
	near(t, "unmetered F1", g.Unmetered.ByBand["F1"], 50, 1e-9)
	near(t, "unmetered F3", g.Unmetered.ByBand["F3"], 30, 1e-9)
	near(t, "unmetered cost", g.Unmetered.Cost, 30, 1e-9)
	hvac := g.Children[0]
	if hvac.Meter.Name != "HVAC" || hvac.Unmetered == nil {
		t.Fatalf("children in name order with HVAC first: %s", hvac.Meter.Name)
	}
	near(t, "HVAC unmetered", hvac.Unmetered.Quantity, 50, 1e-9)
	if roots[0].Unmetered != nil {
		t.Error("a meter without children has no unmetered share")
	}

	// Cost centers: each share once, the unassigned HVAC remainder goes up
	// to Generale, the totals add up to the roots.
	cc := CostCenters(roots)
	near(t, "Produzione", cc["Produzione"][Electricity].Quantity, 650, 1e-9)
	near(t, "Servizi", cc["Servizi"][Electricity].Quantity, 150, 1e-9)
	near(t, "Generale (its own 150 + HVAC's 50)", cc["Generale"][Electricity].Quantity, 200, 1e-9)
	near(t, "gas unassigned", cc[Unassigned][NaturalGas].Quantity, 80, 1e-9)
	var sum, cost float64
	for _, byC := range cc {
		sum += byC[Electricity].Quantity
		cost += byC[Electricity].Cost
	}
	near(t, "cost centers add up to the root", sum, 1000, 1e-9)
	near(t, "costs add up to the root", cost, 200, 1e-9)
	by := ByCarrier(roots)
	near(t, "electricity by carrier", by[Electricity].Quantity, 1000, 1e-9)
	near(t, "gas by carrier", by[NaturalGas].Quantity, 80, 1e-9)
}

func TestCheckTree(t *testing.T) {
	ok := []Meter{{ID: 1, Name: "a", Carrier: Electricity, SiteID: 1}, {ID: 2, Name: "b", Carrier: Electricity, SiteID: 1, ParentID: ip(1)}}
	if err := CheckTree(ok); err != nil {
		t.Fatal(err)
	}
	cycle := []Meter{{ID: 1, Name: "a", Carrier: Electricity, SiteID: 1, ParentID: ip(2)}, {ID: 2, Name: "b", Carrier: Electricity, SiteID: 1, ParentID: ip(1)}}
	if CheckTree(cycle) == nil {
		t.Error("a cycle must be refused")
	}
	carrier := []Meter{{ID: 1, Name: "a", Carrier: Electricity, SiteID: 1}, {ID: 2, Name: "b", Carrier: NaturalGas, SiteID: 1, ParentID: ip(1)}}
	if CheckTree(carrier) == nil {
		t.Error("a gas meter under an electricity meter must be refused")
	}
	site := []Meter{{ID: 1, Name: "a", Carrier: Electricity, SiteID: 1}, {ID: 2, Name: "b", Carrier: Electricity, SiteID: 2, ParentID: ip(1)}}
	if CheckTree(site) == nil {
		t.Error("a meter under a meter of another site must be refused")
	}
}

func TestCarrierConversion(t *testing.T) {
	org := 7
	mkt := 0.45
	rows := []Factor{
		{Carrier: Electricity, Year: 2023, KWhPerUnit: 1, PrimaryFactor: 2.42, TEPPerUnit: 0.000187, CO2Location: 0.25, CO2Market: &mkt, Scope: 2},
		{Carrier: Electricity, Year: 2025, KWhPerUnit: 1, PrimaryFactor: 2.42, TEPPerUnit: 0.000187, CO2Location: 0.235, Scope: 2},
		{OrgID: &org, Carrier: Electricity, Year: 2025, KWhPerUnit: 1, PrimaryFactor: 2.42, TEPPerUnit: 0.000187, CO2Location: 0.1, Scope: 2},
		{Carrier: NaturalGas, Year: 2023, KWhPerUnit: 9.59, PrimaryFactor: 1.05, TEPPerUnit: 0.000836, CO2Location: 1.94, Scope: 1},
	}
	fs := NewFactorSet(rows)
	f, _ := fs.For(Electricity, 2024)
	if f.Year != 2023 {
		t.Errorf("2024 takes the latest year before it: got %d", f.Year)
	}
	f, _ = fs.For(Electricity, 2025)
	if f.CO2Location != 0.1 {
		t.Errorf("the organization's own factor wins: got %v", f.CO2Location)
	}
	f, _ = fs.For(NaturalGas, 2019)
	if f.Year != 2023 {
		t.Errorf("a year before every row takes the earliest: got %d", f.Year)
	}
	if _, ok := fs.For(Steam, 2025); ok {
		t.Error("a carrier without factors has none")
	}

	e, _ := fs.For(Electricity, 2023)
	c := Convert(10000, &e) // 10 MWh
	near(t, "kWh", c.KWh, 10000, 1e-9)
	near(t, "primary kWh", c.PrimaryKWh, 24200, 1e-9)
	near(t, "TEP", c.TEP, 1.87, 1e-9)
	near(t, "CO2 location", c.CO2Location, 2500, 1e-9)
	near(t, "CO2 market", c.CO2Market, 4500, 1e-9)
	g, _ := fs.For(NaturalGas, 2023)
	c = Convert(1000, &g) // 1000 Sm³
	near(t, "gas kWh", c.KWh, 9590, 1e-9)
	near(t, "gas primary", c.PrimaryKWh, 10069.5, 1e-9)
	near(t, "gas TEP", c.TEP, 0.836, 1e-9)
	near(t, "gas CO2 (market = location without a market factor)", c.CO2Market, 1940, 1e-9)
}

func dayNight() *reports.Calendar {
	return &reports.Calendar{
		Bands:       []reports.Band{{Key: "D"}, {Key: "N"}},
		Rules:       []reports.BandRule{{From: "08:00", To: "20:00", Band: "D"}},
		DefaultBand: "N",
	}
}

// The days the clocks change: 23 and 25 hours, each hour in its band, the
// band edges in local time.
func TestBandSplitAcrossDST(t *testing.T) {
	rome, err := time.LoadLocation("Europe/Rome")
	if err != nil {
		t.Skip("no tzdata")
	}
	fs := NewFactorSet([]Factor{{Carrier: Electricity, Year: 2025, KWhPerUnit: 1, Scope: 2}})
	tariff := &Tariff{ID: 3, Prices: map[string]float64{"D": 0.20, "N": 0.10}, FixedPerUnit: 0.05}
	for _, c := range []struct {
		day          string
		hours        int
		dayH, nightH float64
	}{
		{"2025-03-30", 23, 12, 11},
		{"2025-10-26", 25, 12, 13},
		{"2025-06-10", 24, 12, 12},
	} {
		start, end, _ := DayBounds(c.day, rome)
		if h := int(end.Sub(start).Hours()); h != c.hours {
			t.Fatalf("%s has %d hours, want %d", c.day, h, c.hours)
		}
		cal := dayNight()
		p := meterDay{m: &Meter{ID: 1, Carrier: Electricity, Mode: ModePower, Multiplier: 1}, day: c.day, tariff: tariff, cal: cal,
			intervals: cal.Split(start, end, rome)}
		var got []measured
		for _, iv := range p.intervals { // 10 kW
			got = append(got, measured{quantity: 10 * iv.To.Sub(iv.From).Hours(), known: iv.To.Sub(iv.From)})
		}
		rows := map[string]DayRow{}
		var known time.Duration
		for _, r := range rowsOf(&p, got, fs) {
			rows[r.Band] = r
			known += r.Known
		}
		near(t, c.day+" D kWh", rows["D"].Conv.Quantity, c.dayH*10, 1e-9)
		near(t, c.day+" N kWh", rows["N"].Conv.Quantity, c.nightH*10, 1e-9)
		near(t, c.day+" D cost", rows["D"].Cost, c.dayH*10*0.25, 1e-9)
		near(t, c.day+" N cost", rows["N"].Cost, c.nightH*10*0.15, 1e-9)
		near(t, c.day+" hours known", known.Hours(), float64(c.hours), 1e-9)
	}

	// Nothing is known of the morning, and nothing of the whole day.
	start, end, _ := DayBounds("2025-06-10", rome)
	cal := dayNight()
	p := meterDay{m: &Meter{ID: 1, Carrier: Electricity, Mode: ModeCounter, Multiplier: 0.001}, day: "2025-06-10", cal: cal,
		intervals: cal.Split(start, end, rome)}
	got := []measured{nothing(), {quantity: 36000, known: 12 * time.Hour}, {quantity: 4000, known: 4 * time.Hour}}
	rows := rowsOf(&p, got, fs)
	if len(rows) != 2 {
		t.Fatalf("rows %+v", rows)
	}
	near(t, "counter in Wh, D", rows[0].Conv.Quantity, 36, 1e-9)
	near(t, "counter in Wh, N", rows[1].Conv.Quantity, 4, 1e-9)
	near(t, "N known", rows[1].Known.Hours(), 4, 1e-9)
	if rows[0].Cost != 0 {
		t.Error("no tariff: no cost")
	}
	if rows := rowsOf(&p, []measured{nothing(), nothing(), nothing()}, fs); rows != nil {
		t.Errorf("a day of which nothing is known has rows: %+v", rows)
	}
}

// What a meter-day keeps when it is computed again.
func TestKeepStored(t *testing.T) {
	h := time.Hour
	for _, c := range []struct {
		what          string
		known, stored time.Duration
		some, old     bool
		want          bool
	}{
		{"nothing stored", 24 * h, 0, true, false, false},
		{"nothing known now", 0, 24 * h, false, false, true},
		{"nothing known, nothing stored", 0, 0, false, true, false},
		{"less known, the readings are kept", 10 * h, 24 * h, true, false, false},
		{"less known, the readings are being deleted", 10 * h, 24 * h, true, true, true},
		{"as much known from the rollups", 24 * h, 24 * h, true, true, false},
	} {
		if got := keepStored(c.known, c.some, c.stored, c.old); got != c.want {
			t.Errorf("%s: kept %v", c.what, got)
		}
	}
}

func TestPickTariff(t *testing.T) {
	site := 2
	ts := []Tariff{
		{ID: 1, Name: "2024", Carrier: Electricity, ValidFrom: "2024-01-01", ValidTo: "2024-12-31"},
		{ID: 2, Name: "2025", Carrier: Electricity, ValidFrom: "2025-01-01"},
		{ID: 3, Name: "2025 site", Carrier: Electricity, SiteID: &site, ValidFrom: "2025-01-01"},
		{ID: 4, Name: "gas", Carrier: NaturalGas},
	}
	cases := []struct {
		carrier string
		site    int
		day     string
		want    int
	}{
		{Electricity, 1, "2024-06-01", 1},
		{Electricity, 1, "2025-06-01", 2},
		{Electricity, 2, "2025-06-01", 3},
		{Electricity, 1, "2023-06-01", 0},
		{NaturalGas, 1, "2020-01-01", 4},
	}
	for _, c := range cases {
		got := PickTariff(ts, c.carrier, c.site, c.day)
		id := 0
		if got != nil {
			id = got.ID
		}
		if id != c.want {
			t.Errorf("%s site %d %s: tariff %d, want %d", c.carrier, c.site, c.day, id, c.want)
		}
	}
	if RoundCents(12.345) != 12.35 || RoundCents(-0.005) != -0.01 {
		t.Error("RoundCents rounds half away from zero")
	}
}

func TestRegressionAndBaseline(t *testing.T) {
	// y = 500 + 20·HDD + 0.5·pieces, exactly: the fit finds the coefficients.
	var xs [][]float64
	var ys []float64
	for i := 0; i < 60; i++ {
		hdd := float64(i % 17)
		pieces := float64(100 + (i*37)%200)
		xs = append(xs, []float64{hdd, pieces})
		ys = append(ys, 500+20*hdd+0.5*pieces)
	}
	m, err := Fit(xs, ys)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "intercept", m.Intercept, 500, 1e-6)
	near(t, "HDD coefficient", m.Coef[0], 20, 1e-9)
	near(t, "pieces coefficient", m.Coef[1], 0.5, 1e-9)
	near(t, "R² of an exact fit", m.R2, 1, 1e-12)
	near(t, "CV(RMSE) of an exact fit", m.CVRMSE, 0, 1e-9)

	// CV(RMSE) by hand: residuals ±10 around a mean of 1000, n = 4, p = 1
	// (no variable: the model is the mean).
	m, err = Fit([][]float64{{}, {}, {}, {}}, []float64{990, 1010, 990, 1010})
	if err != nil {
		t.Fatal(err)
	}
	near(t, "mean model", m.Intercept, 1000, 1e-9)
	near(t, "RMSE with n − p degrees of freedom", m.RMSE, math.Sqrt(400.0/3), 1e-9)
	near(t, "CV(RMSE)", m.CVRMSE, math.Sqrt(400.0/3)/1000, 1e-12)

	// Noise: R² below 1, CV(RMSE) about the noise over the mean.
	r := rand.New(rand.NewSource(1))
	xs, ys = nil, nil
	for i := 0; i < 200; i++ {
		hdd := r.Float64() * 15
		xs = append(xs, []float64{hdd})
		ys = append(ys, 800+25*hdd+r.NormFloat64()*20)
	}
	m, err = Fit(xs, ys)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "noisy slope", m.Coef[0], 25, 1)
	if m.R2 < 0.9 || m.R2 >= 1 {
		t.Errorf("R² = %v", m.R2)
	}
	near(t, "noisy CV(RMSE)", m.CVRMSE, 20/m.MeanY, 0.005)
	if ok, why := DefaultThresholds.Accepts(m); !ok {
		t.Errorf("a good model is accepted: %s", why)
	}
	bad := &Model{Coef: []float64{1}, R2: 0.5, CVRMSE: 0.1}
	if ok, _ := DefaultThresholds.Accepts(bad); ok {
		t.Error("R² 0.5 is refused")
	}
	bad = &Model{Coef: []float64{1}, R2: 0.9, CVRMSE: 0.3}
	if ok, _ := DefaultThresholds.Accepts(bad); ok {
		t.Error("CV(RMSE) 30 % is refused")
	}

	if _, err := Fit([][]float64{{1}, {1}, {1}, {1}}, []float64{1, 2, 3, 4}); err == nil {
		t.Error("a constant variable cannot be fitted")
	}
	if _, err := Fit([][]float64{{1}, {2}}, []float64{1, 2}); err != ErrTooFewPoints {
		t.Errorf("two points, two parameters: %v", err)
	}
	near(t, "HDD", HeatingDegreeDays(5, 18), 13, 1e-12)
	near(t, "HDD above the base", HeatingDegreeDays(20, 18), 0, 1e-12)
	near(t, "CDD", CoolingDegreeDays(27, 22), 5, 1e-12)
}

// A 10 % saving introduced after the baseline period shows as a 10 %
// saving and a CUSUM going down.
func TestCusumDetectsSaving(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	var xs [][]float64
	var ys []float64
	for i := 0; i < 90; i++ {
		hdd := 2 + r.Float64()*14
		xs = append(xs, []float64{hdd})
		ys = append(ys, (800+25*hdd)*(1+r.NormFloat64()*0.01))
	}
	m, err := Fit(xs, ys)
	if err != nil {
		t.Fatal(err)
	}
	var days []string
	var act, exp []float64
	for i := 0; i < 30; i++ {
		hdd := 2 + r.Float64()*14
		days = append(days, time.Date(2025, 1, i+1, 0, 0, 0, 0, time.UTC).Format("2006-01-02"))
		act = append(act, 0.9*(800+25*hdd)*(1+r.NormFloat64()*0.01))
		exp = append(exp, m.Predict([]float64{hdd}))
	}
	c := Cusum(days, act, exp)
	if c.SavingsPct == nil || *c.SavingsPct < 9 || *c.SavingsPct > 11 {
		t.Fatalf("savings %v, want 9–11 %%", c.SavingsPct)
	}
	if c.Points[len(c.Points)-1].Cusum >= c.Points[0].Cusum {
		t.Error("a saving makes the CUSUM go down")
	}
	near(t, "the CUSUM ends at −savings", c.Points[len(c.Points)-1].Cusum, -c.Savings, 1e-9)
	near(t, "first deviation", c.Points[0].Deviation, act[0]-exp[0], 1e-12)
}

// A period's EnPI is made of the days that have what it needs.
func TestEnPIOfAPeriod(t *testing.T) {
	v := func(x float64) *float64 { return &x }
	rep := EnPIReport{Points: []EnPIPoint{
		{Energy: 90, Variable: v(10), Expected: v(100)},
		{Energy: 110, Variable: v(10), Expected: v(100)},
		{Energy: 40, Variable: v(5)}, // not over, not judged
		{Energy: 100},                // nobody wrote the pieces down
	}}
	rep.summarize(true)
	near(t, "energy", rep.Energy, 340, 1e-9)
	near(t, "variable", *rep.Variable, 25, 1e-9)
	near(t, "value", *rep.Value, 240.0/25, 1e-9)
	near(t, "expected", *rep.Expected, 200, 1e-9)
	near(t, "baseline value", *rep.BaselineValue, 10, 1e-9)
	near(t, "improvement", *rep.ImprovementPct, 0, 1e-9)

	rep = EnPIReport{Points: []EnPIPoint{{Energy: 90, Expected: v(100)}, {Energy: 40}}}
	rep.summarize(false)
	near(t, "value, not normalized", *rep.Value, 130, 1e-9)
	near(t, "improvement, not normalized", *rep.ImprovementPct, 10, 1e-9)

	rep = EnPIReport{}
	rep.summarize(false)
	if rep.Value != nil || rep.ImprovementPct != nil {
		t.Errorf("the EnPI of nothing: %v %v", rep.Value, rep.ImprovementPct)
	}
}

func TestPeakForecast(t *testing.T) {
	q0 := time.Date(2025, 5, 6, 10, 0, 0, 0, time.UTC)
	at := func(m float64) time.Time { return q0.Add(time.Duration(m * float64(time.Minute))) }
	power := func(kwh, minutes float64) *measured {
		d := time.Duration(minutes * float64(time.Minute))
		return &measured{quantity: kwh, known: d, read: d}
	}
	// 0 kW until 10:03, then 900 kW: at 10:05 the energy so far is
	// 900 × 2/60 = 30 kWh, the average so far 120 kW, the forecast
	// (30 + 900 × 10/60) / 0.25 = 720 kW.
	f := forecastQuarter(at(5), power(30, 5), 900)
	near(t, "energy so far", f.EnergyKWh, 30, 1e-9)
	near(t, "average so far", f.AverageKW, 120, 1e-9)
	near(t, "forecast", f.ForecastKW, 720, 1e-9)
	near(t, "current", f.CurrentKW, 900, 1e-9)

	// The alarm comes before the average reaches the threshold: threshold
	// 600, the forecast is there at 10:05 while the average is at 120.
	if d := DecidePeak(false, &f, 600, 2*time.Minute); d != PeakRaise {
		t.Errorf("decision %v, want raise", d)
	}
	if f.AverageKW >= 600 {
		t.Error("the alarm must come before the average itself reaches the threshold")
	}
	if d := DecidePeak(false, &f, 600, 6*time.Minute); d != PeakKeep {
		t.Error("before min_elapsed nothing is raised")
	}
	if d := DecidePeak(false, &f, 800, 0); d != PeakKeep {
		t.Error("below the threshold nothing is raised")
	}
	if d := DecidePeak(true, &f, 740, 0); d != PeakKeep {
		t.Error("within 5 % under the threshold an open alarm stays")
	}
	if d := DecidePeak(true, &f, 800, 0); d != PeakClear {
		t.Error("more than 5 % under the threshold an open alarm clears")
	}

	// The load is shed at 10:08 (100 kW): 900 × 5/60 + 100 × 1/60 = 76.667
	// kWh, + 100 × 6/60 = 86.667 → 346.67 kW.
	f = forecastQuarter(at(9), power(900*5.0/60+100*1.0/60, 9), 100)
	near(t, "after shedding", f.ForecastKW, 86.6666667/0.25, 1e-6)

	// Two minutes of the first ten were lost: they are taken as the others.
	f = forecastQuarter(at(10), power(80, 8), 600)
	near(t, "energy with a hole", f.EnergyKWh, 100, 1e-9)
	near(t, "forecast with a hole", f.ForecastKW, 600, 1e-9)

	// Less than half of the time gone by is known: no forecast, nothing
	// raised, and an open alarm stays.
	for what, m := range map[string]*measured{"nothing": {quantity: math.NaN()}, "four minutes of ten": power(400, 4)} {
		f = forecastQuarter(at(10), m, 6000)
		if f.HasData || DecidePeak(false, &f, 1, 0) != PeakKeep || DecidePeak(true, &f, 1, 0) != PeakKeep {
			t.Errorf("%s: %+v", what, f)
		}
	}

	// A counter read every five minutes, 50 kWh in the first five at a
	// steady 600 kW: at 10:08 the last three minutes are still to be told.
	m := power(50, 5)
	m.known, m.last = 8*time.Minute, at(5)
	f = forecastQuarter(at(8), m, 600)
	near(t, "counter energy", f.EnergyKWh, 50, 1e-9)
	near(t, "counter forecast", f.ForecastKW, 600, 1e-6)
	near(t, "counter known", f.KnownS, 300, 1e-9)
}

// The days a late reading changes: from the reading before it to the one
// after, and a day more on both sides, for a plant's day has hours of two UTC
// days.
func TestChangedDays(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2025, 6, d, 0, 0, 0, 0, time.UTC) }
	marks := func(days ...int) map[int]map[time.Time]history.DayMark {
		out := map[time.Time]history.DayMark{}
		for _, d := range days {
			out[day(d)] = history.DayMark{Day: day(d), Readings: 3, Sum: 30}
		}
		return map[int]map[time.Time]history.DayMark{7: out}
	}
	was := marks(1, 2, 3, 4, 10, 20, 21)
	if got := changedDays(was, marks(1, 2, 3, 4, 10, 20, 21), "2025-06-01", "2025-06-25"); len(got) != 0 {
		t.Errorf("nothing changed: %v", got)
	}
	if got := changedDays(was, marks(1, 2, 3, 4, 10, 15, 20, 21), "2025-06-01", "2025-06-25"); len(got) != 1 || got[0] != (Period{From: "2025-06-09", To: "2025-06-22"}) {
		t.Errorf("a reading on the 15th: %v", got)
	}
	is := marks(1, 2, 3, 4, 10, 20, 21)
	is[7][day(3)] = history.DayMark{Day: day(3), Readings: 4, Sum: 40}
	is[7][day(20)] = history.DayMark{Day: day(20), Readings: 3, Sum: 31}
	want := []Period{{From: "2025-06-01", To: "2025-06-06"}, {From: "2025-06-09", To: "2025-06-21"}}
	if got := changedDays(was, is, "2025-06-01", "2025-06-21"); !slices.Equal(got, want) {
		t.Errorf("two days changed: %v, want %v", got, want)
	}
	// A meter seen for the first time: everything up to its reading.
	is[8] = map[time.Time]history.DayMark{day(12): {Day: day(12), Readings: 1, Sum: 5}}
	if got := changedDays(is, is, "2025-06-01", "2025-06-21"); len(got) != 0 {
		t.Errorf("nothing changed: %v", got)
	}
	if got := changedDays(marks(1, 2, 3, 4, 10, 20, 21), marks(1, 2, 3, 4, 10, 20, 21), "2025-06-01", "2025-06-21"); len(got) != 0 {
		t.Errorf("nothing changed: %v", got)
	}
}

func TestValidation(t *testing.T) {
	m := Meter{Name: "x", SiteID: 1}
	m.Normalize()
	if err := m.Validate(); err != nil || m.Kind != KindGeneral || m.Mode != ModeCounter || m.Multiplier != 1 {
		t.Errorf("defaults: %+v %v", m, err)
	}
	m = Meter{Name: "v", SiteID: 1, Kind: KindVirtual}
	m.Normalize()
	if m.Validate() == nil {
		t.Error("a virtual meter without its calculated tag is refused")
	}
	m = Meter{Name: "x", SiteID: 1, Carrier: "plutonium"}
	m.Normalize()
	if m.Validate() == nil {
		t.Error("an unknown carrier is refused")
	}
	tf := Tariff{Name: "t", Prices: map[string]float64{"F1": 0.2}, ValidFrom: "2025-02-01", ValidTo: "2025-01-01"}
	tf.Normalize()
	if tf.Validate() == nil {
		t.Error("valid_to before valid_from is refused")
	}
	tf = Tariff{Name: "t", Prices: map[string]float64{"F1": 0.2}, Calendar: "nope"}
	tf.Normalize()
	if tf.Validate() == nil {
		t.Error("an unknown calendar is refused")
	}
	s := DefaultSettings()
	if err := s.Validate(); err != nil {
		t.Error(err)
	}
}
