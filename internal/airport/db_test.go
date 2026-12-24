package airport

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/buildingstest"
	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
)

// The plan imported twice changes nothing, an update changes one flight, a
// gate's plan follows the flights, the commands make the savings, the PCA's
// history is billed to the airline, and another organization sees none of
// it.

type airFix struct {
	t    *testing.T
	ctx  context.Context
	conn *sql.DB
	st   *Store
	s    Settings
	g    *Gate
	day  time.Time
}

// expect fails the test when got does not read as want.
func expect(t *testing.T, what string, got interface{}, want string) {
	t.Helper()
	if s := fmt.Sprint(got); s != want {
		t.Errorf("%s: %s, want %s", what, s, want)
	}
}

func TestAirportStore(t *testing.T) {
	f := &airFix{t: t, ctx: context.Background(), conn: buildingstest.Open(t)}
	historytest.Extend(t, f.conn)
	f.st = &Store{DB: f.conn}
	// Yesterday: a whole day, all of it gone by.
	f.day = time.Now().UTC().Truncate(24 * time.Hour).AddDate(0, 0, -1)
	f.setup()
	f.importPlan()
	f.planAndSavings()
	f.chargebackAndKPIs()
	f.overridesAndSystems()
}

func (f *airFix) setup() {
	t, ctx, st := f.t, f.ctx, f.st
	f.s = DefaultSettings()
	f.s.Timezone, f.s.LeadMin, f.s.LagMin, f.s.PriceEURKWh, f.s.PCARatePerHour = "UTC", 30, 10, 0.2, 25
	if err := st.PutSettings(ctx, 1, &f.s); err != nil {
		t.Fatal(err)
	}
	bad := f.s
	bad.EnergyTagID = intp(21)
	expect(t, "another organization's energy tag refused", IsValidation(st.PutSettings(ctx, 1, &bad)), "true")
	g, err := st.SaveGate(ctx, 1, 0, &Gate{Code: "b12", HVACTag: intp(1), OnValue: 1, HVACKW: 20, FixedStart: "05:00", FixedEnd: "23:00",
		PCARunTag: intp(2), PCAPowerTag: intp(3), AvailTag: intp(4), Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	f.g = g
	expect(t, "gate code", g.Code, "B12")
	_, err = st.SaveGate(ctx, 1, 0, &Gate{Code: "C1", HVACTag: intp(21)})
	expect(t, "a gate on another organization's tag refused", IsValidation(err), "true")
}

func (f *airFix) at(h, m int) string {
	return f.day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute).Format(time.RFC3339)
}

func (f *airFix) importPlan() {
	t, ctx, st := f.t, f.ctx, f.st
	cn, err := st.SaveConnector(ctx, 1, 0, &ConnectorInput{Name: "AODB", Kind: "csv",
		Mapping: Mapping{FFlight: "FLT", FDirection: "AD", FScheduled: "STx", FEstimated: "ETx", FGate: "GATE", FPassengers: "PAX"},
		Config:  ConnectorConfig{Delimiter: ","}})
	if err != nil {
		t.Fatal(err)
	}
	csv := "FLT,AD,STx,ETx,GATE,PAX\n" +
		"AZ100,A," + f.at(8, 0) + ",," + "B12,120\n" +
		"AZ101,D," + f.at(9, 30) + ",," + "B12,130\n" +
		"FR200,A," + f.at(14, 0) + ",," + "B12,180\n"
	res, err := st.ImportCSV(ctx, 1, cn, strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "first import: created, errors", words(res.Created, res.Errors), "3 0")
	res, _ = st.ImportCSV(ctx, 1, cn, strings.NewReader(csv))
	expect(t, "same plan again: created, unchanged", words(res.Created, res.Unchanged), "0 3")
	delayed := strings.Replace(csv, f.at(14, 0)+",,", f.at(14, 0)+","+f.at(14, 40)+",", 1)
	res, _ = st.ImportCSV(ctx, 1, cn, strings.NewReader(delayed))
	expect(t, "one delay: updated, unchanged", words(res.Updated, res.Unchanged), "1 2")
	flights, err := st.ListFlights(ctx, 1, &FlightFilter{From: f.day, To: f.day.Add(24 * time.Hour), Gate: "b12"})
	if err != nil || len(flights) != 3 {
		t.Fatalf("flights %v %+v", err, flights)
	}
	expect(t, "flights: airline, passengers, estimate", words(flights[0].Airline, *flights[2].Passengers, flights[2].Estimated != nil), "AZ 180 true")
	rf, _ := st.ListFlights(ctx, 2, &FlightFilter{From: f.day, To: f.day.Add(24 * time.Hour)})
	expect(t, "flights the rival sees", len(rf), "0")
}

func (f *airFix) planAndSavings() {
	t, ctx, st, day := f.t, f.ctx, f.st, f.day
	// The plan: AZ100+AZ101 one window (07:30–09:40), FR200 delayed
	// (14:10–15:20, 30 min dwell).
	plan, err := st.Plan(ctx, 1, f.g, &f.s, day, day.Add(24*time.Hour), day.Add(8*time.Hour))
	if err != nil || len(plan.Windows) != 2 {
		t.Fatalf("plan %v %+v", err, plan)
	}
	expect(t, "desired at 08:00", plan.Desired, ModeOn)
	expect(t, "windows", words(plan.Windows[0].Start.Sub(day), plan.Windows[1].End.Sub(day)), "7h30m0s 15h20m0s")
	// The executor's commands, as it would log them.
	for _, a := range []struct {
		on bool
		h  time.Duration
	}{{true, 7*time.Hour + 30*time.Minute}, {false, 9*time.Hour + 40*time.Minute}, {true, 14*time.Hour + 10*time.Minute}, {false, 15*time.Hour + 20*time.Minute}} {
		if err = st.RecordAction(ctx, 1, f.g, a.on, "flight", nil, true, "", day.Add(a.h)); err != nil {
			t.Fatal(err)
		}
	}
	sv, err := st.SavingsOver(ctx, 1, day, day.Add(24*time.Hour))
	if err != nil || len(sv.Gates) != 1 {
		t.Fatalf("savings %v %+v", err, sv)
	}
	// 2h10 + 1h10 = 3.333 h against 18 h, 20 kW at 0.2 €/kWh.
	gs := sv.Gates[0]
	expect(t, "gate savings", words(gs.Basis, gs.FlightHours, gs.FixedHours, gs.SavedKWh, gs.SavedCost), "commands 3.333 18 293.333 58.67")
}

func (f *airFix) chargebackAndKPIs() {
	t, ctx, st, day := f.t, f.ctx, f.st, f.day
	// The PCA ran 07:55–09:20 at 50 kW and 14:45–15:05 at 30 kW.
	hist := map[time.Time]float64{}
	pw := map[time.Time]float64{}
	for _, x := range []struct {
		h, m int
		run  float64
		kw   float64
	}{{0, 0, 0, 0}, {7, 55, 1, 50}, {9, 20, 0, 0}, {14, 45, 1, 30}, {15, 5, 0, 0}} {
		ts := day.Add(time.Duration(x.h)*time.Hour + time.Duration(x.m)*time.Minute)
		hist[ts], pw[ts] = x.run, x.kw
	}
	buildingstest.History(t, f.conn, 2, hist)
	buildingstest.History(t, f.conn, 3, pw)
	buildingstest.History(t, f.conn, 4, map[time.Time]float64{day: 1, day.Add(12 * time.Hour): 0, day.Add(18 * time.Hour): 1})
	cb, err := st.Chargeback(ctx, 1, day, day.Add(24*time.Hour))
	if err != nil || len(cb.Sessions) != 2 || len(cb.ByAirline) != 2 {
		t.Fatalf("chargeback %v %+v", err, cb)
	}
	expect(t, "attribution", words(cb.Sessions[0].Flight, cb.Sessions[1].Flight, cb.ByAirline[0].Airline), "AZ101 FR200 AZ")
	// AZ: 1.4167 h, 70.833 kWh → 14.17 € energy + 35.42 € time.
	a := cb.ByAirline[0]
	expect(t, "AZ bill", words(a.PCAKWh, a.EnergyCost, a.TimeCost, a.Total), "70.833 14.17 35.42 49.59")
	k, err := st.KPIsOver(ctx, 1, day, day.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "kpis: movements, passengers, availability", words(k.Movements, k.Passengers, k.Availability["B12"]), "3 430 75")
}

func (f *airFix) overridesAndSystems() {
	t, ctx, st := f.t, f.ctx, f.st
	until := time.Now().Add(time.Hour)
	g, err := st.SetMode(ctx, 1, f.g.ID, ModeOff, &until, "mario")
	if err != nil {
		t.Fatalf("override %v", err)
	}
	expect(t, "override mode", g.Mode, ModeOff)
	_, err = st.SetMode(ctx, 2, g.ID, ModeOn, nil, "spia")
	expect(t, "rival override", err, ErrNotFound.Error())
	_, err = st.SetMode(ctx, 1, g.ID, "boost", nil, "mario")
	expect(t, "unknown mode refused", IsValidation(err), "true")
	// AGL: a fault state, a text.
	sys, err := st.SaveSystem(ctx, 1, 0, &System{Kind: SystemAGL, Name: "RWY 16", StateTagID: 5, FaultValues: []float64{2, 3},
		StateTexts: map[string]string{"1": "ok", "2": "lampade guaste"}})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "system states", words(sys.IsFault(2), sys.IsFault(1), sys.Text(2)), "true false lampade guaste")
	_, err = st.SaveSystem(ctx, 2, 0, &System{Kind: SystemBHS, Name: "Spia", StateTagID: 5})
	expect(t, "rival's system on our tag refused", IsValidation(err), "true")
}

func intp(i int) *int { return &i }

// words is the values separated by spaces.
func words(v ...interface{}) string { return strings.TrimSuffix(fmt.Sprintln(v...), "\n") }
