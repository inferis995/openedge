package airport

import (
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/calc"
)

var rome = func() *time.Location {
	l, err := time.LoadLocation("Europe/Rome")
	if err != nil {
		panic(err)
	}
	return l
}()

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, rome)
	if err != nil {
		panic(err)
	}
	return t
}

func tp(s string) *time.Time { t := at(s); return &t }

var params = Params{Lead: 45 * time.Minute, Lag: 15 * time.Minute, ArrivalDwell: 30 * time.Minute, Boarding: 60 * time.Minute,
	MergeGap: 20 * time.Minute}

func TestFlightWindowsWithDelays(t *testing.T) {
	arr := Flight{ID: 1, Direction: Arrival, Scheduled: at("2026-06-10 10:00")}
	w := FlightWindow(&arr, params)
	if !w.Start.Equal(at("2026-06-10 09:15")) || !w.End.Equal(at("2026-06-10 10:45")) {
		t.Errorf("arrival on time: %v – %v", w.Start, w.End)
	}
	// Delayed: the estimate moves the window; the actual time wins over both.
	arr.Estimated = tp("2026-06-10 10:40")
	if w = FlightWindow(&arr, params); !w.Start.Equal(at("2026-06-10 09:55")) {
		t.Errorf("delayed arrival starts %v", w.Start)
	}
	arr.Actual = tp("2026-06-10 10:35")
	if w = FlightWindow(&arr, params); !w.Start.Equal(at("2026-06-10 09:50")) || !w.End.Equal(at("2026-06-10 11:20")) {
		t.Errorf("landed arrival: %v – %v", w.Start, w.End)
	}
	dep := Flight{ID: 2, Direction: Departure, Scheduled: at("2026-06-10 11:30"), Estimated: tp("2026-06-10 11:50")}
	if w = FlightWindow(&dep, params); !w.Start.Equal(at("2026-06-10 10:05")) || !w.End.Equal(at("2026-06-10 12:05")) {
		t.Errorf("delayed departure: %v – %v", w.Start, w.End)
	}
	// Arrival and departure of the same turn make one window; a cancelled
	// flight none; a flight far away a window of its own.
	cnl := Flight{ID: 3, Direction: Arrival, Scheduled: at("2026-06-10 15:00"), Status: "CNL"}
	late := Flight{ID: 4, Direction: Departure, Scheduled: at("2026-06-10 18:00")}
	ws := Windows([]Flight{late, dep, cnl, arr}, params)
	if len(ws) != 2 || !ws[0].Start.Equal(at("2026-06-10 09:50")) || !ws[0].End.Equal(at("2026-06-10 12:05")) ||
		len(ws[0].Flights) != 2 || !ws[1].Start.Equal(at("2026-06-10 16:15")) {
		t.Fatalf("windows %+v", ws)
	}
	if Due(ws, at("2026-06-10 09:49")) != nil || Due(ws, at("2026-06-10 09:50")) == nil || Due(ws, at("2026-06-10 12:05")) != nil {
		t.Error("due at the edges")
	}
	if n := Next(ws, at("2026-06-10 13:00")); n == nil || n.Flights[0] != 4 {
		t.Errorf("next %+v", n)
	}
	// Two windows 15 minutes apart merge (gap 20), 25 minutes apart do not.
	a := Flight{ID: 5, Direction: Departure, Scheduled: at("2026-06-11 08:00")}
	b := Flight{ID: 6, Direction: Arrival, Scheduled: at("2026-06-11 09:15")}
	if ws = Windows([]Flight{a, b}, params); len(ws) != 1 {
		t.Errorf("15 minutes apart: %d windows", len(ws))
	}
	b.Scheduled = at("2026-06-11 09:25")
	if ws = Windows([]Flight{a, b}, params); len(ws) != 2 {
		t.Errorf("25 minutes apart: %d windows", len(ws))
	}
}

func TestWindowsAcrossTheClockChange(t *testing.T) {
	// 29 March 2026: in Rome 02:00 becomes 03:00. An arrival at 23:30 and a
	// departure at 03:30 local are 3 hours apart, not 4.
	arr := Flight{ID: 1, Direction: Arrival, Scheduled: at("2026-03-28 23:30")}
	dep := Flight{ID: 2, Direction: Departure, Scheduled: at("2026-03-29 03:30")}
	if d := dep.Best().Sub(arr.Best()); d != 3*time.Hour {
		t.Fatalf("elapsed %v", d)
	}
	p := params
	p.MergeGap = 2 * time.Hour
	ws := Windows([]Flight{arr, dep}, p)
	if len(ws) != 1 || ws[0].End.Sub(ws[0].Start) != 3*time.Hour+45*time.Minute+15*time.Minute {
		t.Fatalf("merged window %v – %v", ws[0].Start, ws[0].End)
	}
	// A fixed schedule from 22:00 to 06:00 runs 7 hours that night and 9 the
	// night the clocks go back (25 October 2026); 05:00–23:00 is 18 hours
	// both days.
	night := FixedSchedule{Start: "22:00", End: "06:00"}
	h := Overlap(night.Windows(at("2026-03-28 12:00"), at("2026-03-29 12:00"), rome), at("2026-03-28 12:00"), at("2026-03-29 12:00"))
	if h != 7*time.Hour {
		t.Errorf("spring night %v", h)
	}
	h = Overlap(night.Windows(at("2026-10-24 12:00"), at("2026-10-25 12:00"), rome), at("2026-10-24 12:00"), at("2026-10-25 12:00"))
	if h != 9*time.Hour {
		t.Errorf("autumn night %v", h)
	}
	day := FixedSchedule{Start: "05:00", End: "23:00"}
	from, to := at("2026-03-29 00:00"), at("2026-03-30 00:00")
	if h = Overlap(day.Windows(from, to, rome), from, to); h != 18*time.Hour {
		t.Errorf("day of the change %v", h)
	}
	if to.Sub(from) != 23*time.Hour {
		t.Errorf("the day itself lasts %v", to.Sub(from))
	}
}

func TestDesiredWithOverride(t *testing.T) {
	ws := []Window{{Start: at("2026-06-10 09:00"), End: at("2026-06-10 11:00")}}
	g := &Gate{Mode: ModeAuto}
	if Desired(g, ws, at("2026-06-10 10:00")) != ModeOn || Desired(g, ws, at("2026-06-10 12:00")) != ModeOff {
		t.Error("auto")
	}
	until := at("2026-06-10 10:30")
	g = &Gate{Mode: ModeOff, ModeUntil: &until}
	if Desired(g, ws, at("2026-06-10 10:00")) != ModeOff || Desired(g, ws, at("2026-06-10 10:31")) != ModeOn {
		t.Error("off until 10:30, then the flights again")
	}
	g = &Gate{Mode: ModeOn}
	if Desired(g, ws, at("2026-06-10 23:00")) != ModeOn {
		t.Error("on until put back to auto")
	}
}

func TestSavings(t *testing.T) {
	// One day, flight windows of 3 h and 2 h, against 05:00–23:00 (18 h),
	// 20 kW at 0.25 €/kWh: 13 h saved, 260 kWh, 65 €.
	from, to := at("2026-06-10 00:00"), at("2026-06-11 00:00")
	ws := []Window{{Start: at("2026-06-10 06:00"), End: at("2026-06-10 09:00")}, {Start: at("2026-06-10 17:00"), End: at("2026-06-10 19:00")}}
	s := SavingsOf(ws, FixedSchedule{Start: "05:00", End: "23:00"}, from, to, rome, 20, 0.25)
	if s.FlightHours != 5 || s.FixedHours != 18 || s.SavedHours != 13 || s.SavedKWh != 260 || s.SavedCost != 65 || s.SavedPct != 72.22 {
		t.Errorf("%+v", s)
	}
	// The windows the HVAC ran in, from its commands.
	run := RunWindows([]Action{{On: false, At: at("2026-06-10 09:00")}, {On: true, At: at("2026-06-10 06:00")},
		{On: true, At: at("2026-06-10 17:00")}}, at("2026-06-10 19:00"))
	if len(run) != 2 || Overlap(run, from, to) != 5*time.Hour {
		t.Errorf("run windows %+v", run)
	}
}

func TestCSVImportWithMappingAndLocalTimes(t *testing.T) {
	csv := "Volo;Tipo;Data;Prev;Stim;Eff;Porta;Vettore;Aeromobile;Pax;Stato\n" +
		"AZ 1234;ARR;29/03/2026;01:30;01:50;;b12;;A320;150;\n" +
		"AZ1235;PAR;29/03/2026;03:30;;;B12;AZ;A320;;\n" +
		"FR7;DEP;28/03/2026;23:50;00:20;;C3;;B738;;\n" +
		"XX1;?;28/03/2026;10:00;;;C3;;;;\n"
	m := Mapping{FFlight: "Volo", FDirection: "Tipo", FDate: "Data", FScheduled: "Prev", FEstimated: "Stim", FActual: "Eff",
		FGate: "Porta", FAirline: "Vettore", FAircraft: "Aeromobile", FPassengers: "Pax", FStatus: "Stato"}
	recs, err := ParseCSV(strings.NewReader(csv), ';', m)
	if err != nil || len(recs) != 4 {
		t.Fatalf("%v %d", err, len(recs))
	}
	f := &Format{DateLayout: "02/01/2006", Departure: []string{"PAR", "DEP"}}
	a, err := recs[0].ToFlight(f, rome)
	if err != nil {
		t.Fatal(err)
	}
	// 01:30 on the day of the change is still winter time (UTC+1).
	if a.Flight.Flight != "AZ1234" || a.Direction != Arrival || a.Gate != "B12" || a.Airline != "AZ" || *a.Passengers != 150 ||
		a.Scheduled.UTC().Format("15:04") != "00:30" || a.Estimated.Sub(a.Scheduled) != 20*time.Minute || a.SchedDate != "2026-03-29" {
		t.Errorf("arrival %+v", a)
	}
	d, err := recs[1].ToFlight(f, rome)
	if err != nil {
		t.Fatal(err)
	}
	// 03:30 is summer time (UTC+2): two hours after the arrival's 01:30, one
	// of them skipped.
	if d.Direction != Departure || d.Scheduled.UTC().Format("15:04") != "01:30" || d.Scheduled.Sub(a.Scheduled) != time.Hour {
		t.Errorf("departure %+v", d)
	}
	// An estimate past midnight belongs to the next day.
	late, err := recs[2].ToFlight(f, rome)
	if err != nil {
		t.Fatal(err)
	}
	if late.Estimated.Sub(late.Scheduled) != 30*time.Minute || late.Airline != "FR" {
		t.Errorf("late departure %+v", late)
	}
	if _, err := recs[3].ToFlight(f, rome); err == nil {
		t.Error("an unknown direction is refused")
	}
	// A JSON push with separate STA/ETA columns.
	doc := `{"flights":[{"no":"U2 4567","arr":{"sta":"2026-06-10T10:00:00+02:00","eta":"2026-06-10T10:25:00+02:00"},"gate":"A1"}]}`
	jr, err := ParseJSON([]byte(doc), "flights", Mapping{FFlight: "no", FSTA: "arr.sta", FETA: "arr.eta"})
	if err != nil || len(jr) != 1 {
		t.Fatalf("%v %v", err, jr)
	}
	jf, err := jr[0].ToFlight(&Format{}, rome)
	if err != nil || jf.Direction != Arrival || jf.Airline != "U2" || jf.Estimated.Sub(jf.Scheduled) != 25*time.Minute || jf.Gate != "A1" {
		t.Errorf("json %+v %v", jf, err)
	}
	if err := (Mapping{"nonsense": "x"}).Validate(); err == nil {
		t.Error("unknown mapping field accepted")
	}
}

func TestGroundPowerChargeback(t *testing.T) {
	t0 := at("2026-06-10 00:00")
	ms := func(h float64) int64 { return t0.Add(time.Duration(h * float64(time.Hour))).UnixMilli() }
	// PCA at gate B12: on 9:30–11:00 at 60 kW, on 14:00–14:30 at 40 kW.
	run := []calc.Sample{{Ts: ms(0), V: 0}, {Ts: ms(9.5), V: 1}, {Ts: ms(11), V: 0}, {Ts: ms(14), V: 1}, {Ts: ms(14.5), V: 0}}
	power := []calc.Sample{{Ts: ms(0), V: 0}, {Ts: ms(9.5), V: 60}, {Ts: ms(11), V: 0}, {Ts: ms(14), V: 40}, {Ts: ms(14.5), V: 0}}
	pca := Sessions(run, power, t0, t0.Add(24*time.Hour))
	if len(pca) != 2 || pca[0].Hours != 1.5 || pca[0].KWh != 90 || pca[1].KWh != 20 {
		t.Fatalf("pca sessions %+v", pca)
	}
	// The 400 Hz without a running tag: on while its power is above 0.5 kW.
	gpuP := []calc.Sample{{Ts: ms(0), V: 0.1}, {Ts: ms(9.75), V: 30}, {Ts: ms(10.75), V: 0.2}}
	gpu := Sessions(nil, gpuP, t0, t0.Add(24*time.Hour))
	if len(gpu) != 1 || gpu[0].Hours != 1 || gpu[0].KWh != 30 {
		t.Fatalf("gpu sessions %+v", gpu)
	}
	for i := range pca {
		pca[i].Kind = KindPCA
	}
	gpu[0].Kind = KindGPU
	// AZ turns the aircraft 9:40–10:50 (arrival AZ1234, departure AZ1235);
	// FR arrives at 14:10 and nothing departs.
	flights := []Flight{
		{ID: 1, Flight: "AZ1234", Airline: "AZ", Direction: Arrival, Scheduled: t0.Add(9*time.Hour + 40*time.Minute)},
		{ID: 2, Flight: "AZ1235", Airline: "AZ", Direction: Departure, Scheduled: t0.Add(10*time.Hour + 50*time.Minute)},
		{ID: 3, Flight: "FR7", Airline: "FR", Direction: Arrival, Scheduled: t0.Add(14*time.Hour + 10*time.Minute)},
		{ID: 4, Flight: "XX9", Airline: "XX", Direction: Arrival, Scheduled: t0.Add(20 * time.Hour), Status: "CNL"},
	}
	turns := Turns(flights, params)
	if len(turns) != 2 || turns[0].Airline() != "AZ" || turns[0].Flight().ID != 2 {
		t.Fatalf("turns %+v", turns)
	}
	sessions := Attribute(append(pca, gpu...), turns, 30*time.Minute)
	if sessions[0].Flight != "AZ1235" || sessions[1].Flight != "FR7" || sessions[2].Airline != "AZ" {
		t.Fatalf("attributed %+v", sessions)
	}
	byAirline, byFlight := Chargeback(sessions, Rates{EURPerKWh: 0.25, PCAPerHour: 30, GPUPerHour: 20})
	// AZ: PCA 1.5 h 90 kWh, GPU 1 h 30 kWh → energy 30 €, time 45 + 20 = 65 €.
	// FR: PCA 0.5 h 20 kWh → energy 5 €, time 15 €.
	if len(byAirline) != 2 || byAirline[0].Airline != "AZ" || byAirline[0].EnergyCost != 30 || byAirline[0].TimeCost != 65 ||
		byAirline[0].Total != 95 || byAirline[1].Total != 20 || byAirline[0].Sessions != 2 {
		t.Errorf("by airline %+v", byAirline)
	}
	if len(byFlight) != 2 || byFlight[0].Flight != "AZ1235" || byFlight[1].Flight != "FR7" {
		t.Errorf("by flight %+v", byFlight)
	}
	// A session at night that overlaps no turn is unattributed.
	night := Attribute([]Session{{Kind: KindPCA, Start: t0.Add(3 * time.Hour), End: t0.Add(4 * time.Hour), Hours: 1}}, turns, 30*time.Minute)
	if night[0].Airline != "" || night[0].FlightID != 0 {
		t.Errorf("night session attributed: %+v", night[0])
	}
}
