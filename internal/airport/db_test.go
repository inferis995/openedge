package airport

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/buildingstest"
)

// The plan imported twice changes nothing, an update changes one flight, a
// gate's plan follows the flights, the commands make the savings, the PCA's
// history is billed to the airline, and another organization sees none of
// it.
func TestAirportStore(t *testing.T) {
	conn := buildingstest.Open(t)
	ctx := context.Background()
	st := &Store{DB: conn}
	s := DefaultSettings()
	s.Timezone, s.LeadMin, s.LagMin, s.PriceEURKWh, s.PCARatePerHour = "UTC", 30, 10, 0.2, 25
	if err := st.PutSettings(ctx, 1, s); err != nil {
		t.Fatal(err)
	}
	bad := s
	bad.EnergyTagID = intp(21)
	if err := st.PutSettings(ctx, 1, bad); !IsValidation(err) {
		t.Errorf("another organization's energy tag: %v", err)
	}
	g, err := st.SaveGate(ctx, 1, 0, &Gate{Code: "b12", HVACTag: intp(1), OnValue: 1, HVACKW: 20, FixedStart: "05:00", FixedEnd: "23:00",
		PCARunTag: intp(2), PCAPowerTag: intp(3), AvailTag: intp(4), Enabled: true})
	if err != nil || g.Code != "B12" {
		t.Fatalf("%v %+v", err, g)
	}
	if _, err := st.SaveGate(ctx, 1, 0, &Gate{Code: "C1", HVACTag: intp(21)}); !IsValidation(err) {
		t.Errorf("a gate on another organization's tag: %v", err)
	}
	cn, err := st.SaveConnector(ctx, 1, 0, &ConnectorInput{Name: "AODB", Kind: "csv",
		Mapping: Mapping{FFlight: "FLT", FDirection: "AD", FScheduled: "STx", FEstimated: "ETx", FGate: "GATE", FPassengers: "PAX"},
		Config:  ConnectorConfig{Delimiter: ","}})
	if err != nil {
		t.Fatal(err)
	}
	day := time.Now().UTC().Truncate(24 * time.Hour)
	at := func(h, m int) string {
		return day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute).Format(time.RFC3339)
	}
	csv := "FLT,AD,STx,ETx,GATE,PAX\n" +
		"AZ100,A," + at(8, 0) + ",," + "B12,120\n" +
		"AZ101,D," + at(9, 30) + ",," + "B12,130\n" +
		"FR200,A," + at(14, 0) + ",," + "B12,180\n"
	res, err := st.ImportCSV(ctx, 1, cn, strings.NewReader(csv))
	if err != nil || res.Created != 3 || res.Errors != 0 {
		t.Fatalf("first import %v %+v", err, res)
	}
	if res, _ = st.ImportCSV(ctx, 1, cn, strings.NewReader(csv)); res.Created != 0 || res.Unchanged != 3 {
		t.Errorf("same plan again: %+v", res)
	}
	delayed := strings.Replace(csv, at(14, 0)+",,", at(14, 0)+","+at(14, 40)+",", 1)
	if res, _ = st.ImportCSV(ctx, 1, cn, strings.NewReader(delayed)); res.Updated != 1 || res.Unchanged != 2 {
		t.Errorf("one delay: %+v", res)
	}
	flights, err := st.ListFlights(ctx, 1, FlightFilter{From: day, To: day.Add(24 * time.Hour), Gate: "b12"})
	if err != nil || len(flights) != 3 || flights[0].Airline != "AZ" || *flights[2].Passengers != 180 || flights[2].Estimated == nil {
		t.Fatalf("flights %v %+v", err, flights)
	}
	if rf, _ := st.ListFlights(ctx, 2, FlightFilter{From: day, To: day.Add(24 * time.Hour)}); len(rf) != 0 {
		t.Errorf("rival sees %d flights", len(rf))
	}
	// The plan: AZ100+AZ101 one window (07:30–09:40), FR200 delayed
	// (14:10–15:20, 30 min dwell).
	plan, err := st.Plan(ctx, 1, g, &s, day, day.Add(24*time.Hour), day.Add(8*time.Hour))
	if err != nil || len(plan.Windows) != 2 || plan.Desired != ModeOn {
		t.Fatalf("plan %v %+v", err, plan)
	}
	if !plan.Windows[0].Start.Equal(day.Add(7*time.Hour+30*time.Minute)) || !plan.Windows[1].End.Equal(day.Add(15*time.Hour+20*time.Minute)) {
		t.Errorf("windows %+v", plan.Windows)
	}
	// The executor's commands, as it would log them.
	for _, a := range []struct {
		on bool
		h  time.Duration
	}{{true, 7*time.Hour + 30*time.Minute}, {false, 9*time.Hour + 40*time.Minute}, {true, 14*time.Hour + 10*time.Minute}, {false, 15*time.Hour + 20*time.Minute}} {
		if err := st.RecordAction(ctx, 1, g, a.on, "flight", nil, true, "", day.Add(a.h)); err != nil {
			t.Fatal(err)
		}
	}
	sv, err := st.SavingsOver(ctx, 1, day, day.Add(24*time.Hour))
	if err != nil || len(sv.Gates) != 1 {
		t.Fatalf("savings %v %+v", err, sv)
	}
	// 2h10 + 1h10 = 3.333 h against 18 h, 20 kW at 0.2 €/kWh.
	if gs := sv.Gates[0]; gs.Basis != "commands" || gs.FlightHours != 3.333 || gs.FixedHours != 18 || gs.SavedKWh != 293.333 || gs.SavedCost != 58.67 {
		t.Errorf("gate savings %+v", gs)
	}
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
	buildingstest.History(t, conn, 2, hist)
	buildingstest.History(t, conn, 3, pw)
	buildingstest.History(t, conn, 4, map[time.Time]float64{day: 1, day.Add(12 * time.Hour): 0, day.Add(18 * time.Hour): 1})
	cb, err := st.Chargeback(ctx, 1, day, day.Add(24*time.Hour))
	if err != nil || len(cb.Sessions) != 2 || len(cb.ByAirline) != 2 {
		t.Fatalf("chargeback %v %+v", err, cb)
	}
	if cb.Sessions[0].Flight != "AZ101" || cb.Sessions[1].Flight != "FR200" || cb.ByAirline[0].Airline != "AZ" {
		t.Errorf("attribution %+v", cb.Sessions)
	}
	// AZ: 1.4167 h, 70.833 kWh → 14.17 € energy + 35.42 € time.
	if a := cb.ByAirline[0]; a.PCAKWh != 70.833 || a.EnergyCost != 14.17 || a.TimeCost != 35.42 || a.Total != 49.59 {
		t.Errorf("AZ bill %+v", a)
	}
	k, err := st.KPIsOver(ctx, 1, day, day.Add(24*time.Hour))
	if err != nil || k.Movements != 3 || k.Passengers != 430 || k.Availability["B12"] != 75 {
		t.Errorf("kpis %v %+v", err, k)
	}
	// Overrides.
	until := time.Now().Add(time.Hour)
	if g, err = st.SetMode(ctx, 1, g.ID, ModeOff, &until, "mario"); err != nil || g.Mode != ModeOff {
		t.Fatalf("override %v", err)
	}
	if _, err = st.SetMode(ctx, 2, g.ID, ModeOn, nil, "spia"); err != ErrNotFound {
		t.Errorf("rival override: %v", err)
	}
	if _, err = st.SetMode(ctx, 1, g.ID, "boost", nil, "mario"); !IsValidation(err) {
		t.Errorf("unknown mode: %v", err)
	}
	// AGL: a fault state, a text.
	sys, err := st.SaveSystem(ctx, 1, 0, &System{Kind: SystemAGL, Name: "RWY 16", StateTagID: 5, FaultValues: []float64{2, 3},
		StateTexts: map[string]string{"1": "ok", "2": "lampade guaste"}})
	if err != nil || !sys.IsFault(2) || sys.IsFault(1) || sys.Text(2) != "lampade guaste" {
		t.Fatalf("system %v %+v", err, sys)
	}
	if _, err := st.SaveSystem(ctx, 2, 0, &System{Kind: SystemBHS, Name: "Spia", StateTagID: 5}); !IsValidation(err) {
		t.Errorf("rival's system on our tag: %v", err)
	}
}

func intp(i int) *int { return &i }
