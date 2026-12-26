package resources

import (
	"encoding/json"
	"fmt"
	"slices"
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

// expect fails the test when got does not read as want.
func expect(t *testing.T, what string, got interface{}, want string) {
	t.Helper()
	if s := fmt.Sprint(got); s != want {
		t.Errorf("%s: %s, want %s", what, s, want)
	}
}

// words is the values separated by spaces.
func words(v ...interface{}) string { return strings.TrimSuffix(fmt.Sprintln(v...), "\n") }

// span reads a booking's occupied interval as "10:00-11:30", local.
func span(b *Booking) string {
	from, to := b.Occupied(time.Hour)
	return from.In(rome).Format("15:04") + "-" + to.In(rome).Format("15:04")
}

// A booking occupies its resource from its best known start to its best
// known end; the time it does not carry follows from the one it does.
func TestOccupied(t *testing.T) {
	for _, c := range []struct {
		name string
		b    Booking
		want string
	}{
		{"as planned", Booking{Start: tp("2026-06-10 10:00"), End: tp("2026-06-10 11:30")}, "10:00-11:30"},
		{"a start alone lasts the default", Booking{Start: tp("2026-06-10 10:00")}, "10:00-11:00"},
		{"an end alone starts the default before", Booking{End: tp("2026-06-10 10:00")}, "09:00-10:00"},
		{"a late start moves the end by as much", Booking{Start: tp("2026-06-10 10:00"), End: tp("2026-06-10 11:30"),
			EstimatedStart: tp("2026-06-10 10:40")}, "10:40-12:10"},
		{"an early start does not", Booking{Start: tp("2026-06-10 10:00"), End: tp("2026-06-10 11:30"),
			ActualStart: tp("2026-06-10 09:45")}, "09:45-11:30"},
		{"the end's own estimate wins", Booking{Start: tp("2026-06-10 10:00"), End: tp("2026-06-10 11:30"),
			EstimatedStart: tp("2026-06-10 10:40"), EstimatedEnd: tp("2026-06-10 11:45")}, "10:40-11:45"},
		{"actual before estimated", Booking{Start: tp("2026-06-10 10:00"), EstimatedStart: tp("2026-06-10 10:40"),
			ActualStart: tp("2026-06-10 10:35")}, "10:35-11:35"},
		{"ended before its planned start: it took its planned time", Booking{Start: tp("2026-06-10 10:00"), End: tp("2026-06-10 10:30"),
			ActualEnd: tp("2026-06-10 09:50")}, "09:20-09:50"},
		{"a stale estimated end, passed by the start", Booking{Start: tp("2026-06-10 10:00"), End: tp("2026-06-10 10:30"),
			EstimatedEnd: tp("2026-06-10 10:30"), ActualStart: tp("2026-06-10 11:00")}, "11:00-11:30"},
	} {
		if got := span(&c.b); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

var params = Params{Lead: 45 * time.Minute, Lag: 15 * time.Minute, MergeGap: 20 * time.Minute}

// booked is a booking with its occupied interval set, as the store reads it.
func booked(id int64, from, to string) Booking {
	b := Booking{ID: id, Start: tp(from), End: tp(to)}
	b.From, b.To = b.Occupied(time.Hour)
	return b
}

func TestWindows(t *testing.T) {
	a := booked(1, "2026-06-10 10:00", "2026-06-10 11:00")
	b := booked(2, "2026-06-10 12:00", "2026-06-10 13:00") // its window starts 11:15, as a's ends
	gone := booked(3, "2026-06-10 15:00", "2026-06-10 16:00")
	gone.Cancelled = true
	far := booked(4, "2026-06-10 18:00", "2026-06-10 19:00")
	ws := Windows([]Booking{far, b, gone, a}, params)
	if len(ws) != 2 || !ws[0].Start.Equal(at("2026-06-10 09:15")) || !ws[0].End.Equal(at("2026-06-10 13:15")) ||
		len(ws[0].Bookings) != 2 || !ws[1].Start.Equal(at("2026-06-10 17:15")) {
		t.Fatalf("windows %+v", ws)
	}
	if Due(ws, at("2026-06-10 09:14")) != nil || Due(ws, at("2026-06-10 09:15")) == nil || Due(ws, at("2026-06-10 13:15")) != nil {
		t.Error("due at the edges")
	}
	if n := Next(ws, at("2026-06-10 13:30")); n == nil || n.Bookings[0] != 4 {
		t.Errorf("next %+v", n)
	}
	// Windows 20 minutes apart are one, 21 are two.
	b = booked(2, "2026-06-10 12:20", "2026-06-10 13:00")
	expect(t, "20 minutes apart", len(Windows([]Booking{a, b}, params)), "1")
	b = booked(2, "2026-06-10 12:21", "2026-06-10 13:00")
	expect(t, "21 minutes apart", len(Windows([]Booking{a, b}, params)), "2")
}

func TestAcrossTheClockChange(t *testing.T) {
	// 29 March 2026: in Rome 02:00 becomes 03:00. From 23:30 to 03:30 local
	// is 3 hours, not 4.
	b := booked(1, "2026-03-28 23:30", "2026-03-29 03:30")
	if d := b.To.Sub(b.From); d != 3*time.Hour {
		t.Fatalf("elapsed %v", d)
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
	r := &Resource{Mode: ModeAuto}
	if Desired(r, ws, at("2026-06-10 10:00")) != ModeOn || Desired(r, ws, at("2026-06-10 12:00")) != ModeOff {
		t.Error("auto")
	}
	until := at("2026-06-10 10:30")
	r = &Resource{Mode: ModeOff, ModeUntil: &until}
	if Desired(r, ws, at("2026-06-10 10:00")) != ModeOff || Desired(r, ws, at("2026-06-10 10:31")) != ModeOn {
		t.Error("off until 10:30, then the bookings again")
	}
	r = &Resource{Mode: ModeOn}
	if Desired(r, ws, at("2026-06-10 23:00")) != ModeOn {
		t.Error("on until put back to auto")
	}
}

func TestSavings(t *testing.T) {
	// One day, windows of 3 h and 2 h, against 05:00–23:00 (18 h), 20 kW at
	// 0.25/kWh: 13 h saved, 260 kWh, 65.
	from, to := at("2026-06-10 00:00"), at("2026-06-11 00:00")
	ws := []Window{{Start: at("2026-06-10 06:00"), End: at("2026-06-10 09:00")}, {Start: at("2026-06-10 17:00"), End: at("2026-06-10 19:00")}}
	s := SavingsOf(ws, FixedSchedule{Start: "05:00", End: "23:00"}, from, to, rome, 20, 0.25)
	if s.RunHours != 5 || s.FixedHours != 18 || s.SavedHours != 13 || s.SavedKWh != 260 || s.SavedCost != 65 || s.SavedPct != 72.22 {
		t.Errorf("%+v", s)
	}
	// The windows it ran in, from its commands.
	run := RunWindows([]Command{{On: false, At: at("2026-06-10 09:00")}, {On: true, At: at("2026-06-10 06:00")},
		{On: true, At: at("2026-06-10 17:00")}}, at("2026-06-10 19:00"))
	if len(run) != 2 || Overlap(run, from, to) != 5*time.Hour {
		t.Errorf("run windows %+v", run)
	}
}

// The clocks of some zones change at midnight: that day has no 00:00, and
// the schedule's days still follow each other.
func TestFixedScheduleWhereMidnightIsSkipped(t *testing.T) {
	for zone, day := range map[string]string{"Atlantic/Azores": "2026-03-29", "America/Santiago": "2026-09-06", "America/Havana": "2026-03-08"} {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		d, _ := time.Parse("2006-01-02", day)
		from := time.Date(d.Year(), d.Month(), d.Day()-2, 0, 0, 0, 0, loc)
		to := time.Date(d.Year(), d.Month(), d.Day()+3, 0, 0, 0, 0, loc)
		done := make(chan []Window, 1)
		go func() { done <- FixedSchedule{Start: "08:00", End: "20:00"}.Windows(from, to, loc) }()
		select {
		case ws := <-done:
			expect(t, zone, words(len(ws), Overlap(ws, from, to)), "5 60h0m0s")
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: it never ends", zone)
		}
	}
}

// A resource closed at the weekend is not open there: a night's hours belong
// to the day they start on.
func TestFixedScheduleDays(t *testing.T) {
	// 2026-06-12 is a Friday.
	from, to := at("2026-06-12 00:00"), at("2026-06-16 00:00")
	office := FixedSchedule{Start: "08:00", End: "18:00", Days: []int{1, 2, 3, 4, 5}}
	expect(t, "office", Overlap(office.Windows(from, to, rome), from, to), "20h0m0s")
	night := FixedSchedule{Start: "22:00", End: "02:00", Days: []int{5}}
	ws := night.Windows(from, to, rome)
	expect(t, "Friday night", words(len(ws), ws[0].End.In(rome).Format("Mon 15:04")), "1 Sat 02:00")
	expect(t, "every day", Overlap(FixedSchedule{Start: "08:00", End: "18:00"}.Windows(from, to, rome), from, to), "40h0m0s")
}

// read turns a CSV into bookings through a mapping and a format.
func read(t *testing.T, csv string, m Mapping, f *Format) ([]*Change, []error) {
	t.Helper()
	sheet, err := ParseCSV(strings.NewReader(csv), ';', m)
	if err != nil {
		t.Fatal(err)
	}
	var out []*Change
	errs := sheet.Bad
	for _, r := range sheet.Records {
		c, err := r.Change(f, rome)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out = append(out, c)
	}
	return out, errs
}

// A calendar's export: one row per booking, a start and an end, times of
// the day on the row's date.
func TestRecordsWithStartAndEnd(t *testing.T) {
	csv := "Codice;Sala;Giorno;Dalle;Alle;Cliente;Persone;Stato\n" +
		"P1;sala 3;29/03/2026;01:30;04:00;Rossi;12;confermata\n" +
		"P2;sala 3;28/03/2026;22:00;02:00;Bianchi;;ANNULLATO\n" +
		"P3;sala 3;28/03/2026;08:00;21:30;Verdi;;\n" +
		";sala 3;28/03/2026;08:00;21:30;Nessuno;;\n" +
		"P5;sala 3;28/03/2026;11:00;;Neri;molte;\n"
	m := Mapping{FExternalID: "Codice", FResource: "Sala", FDate: "Giorno", FStart: "Dalle", FEnd: "Alle", FCustomer: "Cliente",
		FPeople: "Persone", FStatus: "Stato"}
	cs, errs := read(t, csv, m, &Format{DateLayout: "02/01/2006"})
	if len(cs) != 3 || len(errs) != 2 {
		t.Fatalf("%d read, errors %v", len(cs), errs)
	}
	a := cs[0].Booking
	// 01:30 on the day of the change is winter time, 04:00 summer time: an
	// hour and a half apart.
	expect(t, "first", words(a.ExternalID, a.Resource, a.Customer, *a.People, a.Start.UTC().Format("15:04"), a.End.Sub(*a.Start), a.Cancelled),
		"P1 SALA 3 Rossi 12 00:30 1h30m0s false")
	b := cs[1].Booking
	expect(t, "an end past midnight is the next day's", words(b.End.Sub(*b.Start), b.Cancelled), "4h0m0s true")
	c := cs[2].Booking
	expect(t, "a long day stays on its day", c.End.Sub(*c.Start), "13h30m0s")
	expect(t, "no identifier", strings.Contains(errs[0].Error(), "external_id"), "true")
	expect(t, "unreadable people", strings.Contains(errs[1].Error(), "people"), "true")
}

// A feed with a row per event (in, out): the two rows of a stay are one
// booking's start and end.
func TestRecordsWithEvents(t *testing.T) {
	csv := "Mezzo;Mov;Data;Prev;Stim;Eff;Baia\n" +
		"AB123;IN;10/06/2026;23:50;00:20;;b2\n" +
		"AB123;USCITA;11/06/2026;02:00;;;b2\n" +
		"AB123;?;11/06/2026;02:00;;;b2\n"
	m := Mapping{FExternalID: "Mezzo", FEvent: "Mov", FDate: "Data", FTime: "Prev", FEstimated: "Stim", FActual: "Eff", FResource: "Baia"}
	cs, errs := read(t, csv, m, &Format{DateLayout: "02/01/2006"})
	if len(cs) != 2 || len(errs) != 1 {
		t.Fatalf("%d read, errors %v", len(cs), errs)
	}
	in, out := cs[0].Booking, cs[1].Booking
	expect(t, "an estimate past midnight is the next day's", in.EstimatedStart.Sub(*in.Start), "30m0s")
	expect(t, "in: no end; out: no start", words(in.End == nil, out.Start == nil, out.End.Format("15:04")), "true true 02:00")
	// The feed's own words.
	cs, _ = read(t, "Mezzo;Mov;Prev\nX1;Prenotato;2026-06-10 10:00\n", m, &Format{StartValues: []string{"prenotato"}})
	expect(t, "own words for the start", len(cs), "1")
}

// Several columns together can name a booking when none does alone.
func TestIdentifierFromSeveralColumns(t *testing.T) {
	m := Mapping{FExternalID: "Targa+Data", FStart: "Ora", FDate: "Data"}
	cs, errs := read(t, "Targa;Data;Ora\nAB123;2026-06-10;10:00\n;2026-06-10;10:00\n", m, &Format{})
	if len(cs) != 1 || len(errs) != 1 {
		t.Fatalf("%d read, errors %v", len(cs), errs)
	}
	expect(t, "identifier", cs[0].Booking.ExternalID, "AB123|2026-06-10")
}

func TestJSONRecords(t *testing.T) {
	doc := `{"data":{"items":[{"id":77,"when":{"from":"2026-06-10T10:00:00+02:00","eta":"2026-06-10T10:25:00+02:00"},"dock":"A1","deleted":true}]}}`
	jr, err := ParseJSON([]byte(doc), "data.items", Mapping{FExternalID: "id", FStart: "when.from", FEstimatedStart: "when.eta",
		FResource: "dock", FCancelled: "deleted"})
	if err != nil || len(jr) != 1 {
		t.Fatalf("%v %v", err, jr)
	}
	c, err := jr[0].Change(&Format{}, rome)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "json", words(c.Booking.ExternalID, c.Booking.EstimatedStart.Sub(*c.Booking.Start), c.Booking.Resource, c.Booking.Cancelled), "77 25m0s A1 true")
	expect(t, "unknown mapping field refused", (Mapping{"nonsense": "x"}).Validate() != nil, "true")
}

// What a record does not carry stays as it was; an empty value sent by hand
// clears; the status says whether a booking is cancelled, unless the record
// does.
func TestMerge(t *testing.T) {
	base := Booking{ExternalID: "1", Title: "Riunione", Customer: "Rossi", Start: tp("2026-06-10 10:00"), EstimatedStart: tp("2026-06-10 10:30")}
	apply := func(b Booking, r Record) Booking {
		c, err := r.Change(&Format{}, rome)
		if err != nil {
			t.Fatal(err)
		}
		c.Merge(&b)
		return b
	}
	b := apply(base, Record{FExternalID: "1", FStatus: "Cancelled"})
	expect(t, "cancelled, the rest kept", words(b.Cancelled, b.Customer, b.EstimatedStart != nil), "true Rossi true")
	b = apply(b, Record{FExternalID: "1", FStatus: "confirmed"})
	expect(t, "confirmed again", b.Cancelled, "false")
	b = apply(b, Record{FExternalID: "1", FCustomer: "", FEstimatedStart: ""})
	expect(t, "cleared", words(b.Customer == "", b.EstimatedStart == nil, b.Title), "true true Riunione")
	b = apply(b, Record{FExternalID: "1", FStatus: "confirmed", FCancelled: "1"})
	expect(t, "cancelled wins over the status", b.Cancelled, "true")
	for name, bad := range map[string]Booking{
		"no time at all":            {ExternalID: "1"},
		"it ends before it starts":  {ExternalID: "1", Start: tp("2026-06-10 10:00"), End: tp("2026-06-10 10:00")},
		"it ended before it starts": {ExternalID: "1", Start: tp("2026-06-10 10:00"), ActualStart: tp("2026-06-10 10:00"), ActualEnd: tp("2026-06-10 09:00")},
	} {
		if bad.validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestUsageAndCharges(t *testing.T) {
	t0 := at("2026-06-10 00:00")
	ms := func(h float64) int64 { return t0.Add(time.Duration(h * float64(time.Hour))).UnixMilli() }
	end := t0.Add(24 * time.Hour)
	// Air at bay 1: 9:30–11:00 at 60 kW, 14:00–14:30 at 40 kW.
	run := []calc.Sample{{Ts: ms(0), V: 0}, {Ts: ms(9.5), V: 1}, {Ts: ms(11), V: 0}, {Ts: ms(14), V: 1}, {Ts: ms(14.5), V: 0}}
	power := []calc.Sample{{Ts: ms(0), V: 0}, {Ts: ms(9.5), V: 60}, {Ts: ms(11), V: 0}, {Ts: ms(14), V: 40}, {Ts: ms(14.5), V: 0}}
	air := Sessions(run, power, 0.5, t0, end)
	if len(air) != 2 {
		t.Fatalf("sessions %+v", air)
	}
	expect(t, "sessions", words(air[0].Hours, air[0].KWh, air[1].KWh), "1.5 90 20")
	// Power without a running tag: on while above the service's threshold.
	plugged := []calc.Sample{{Ts: ms(0), V: 0.1}, {Ts: ms(9.75), V: 30}, {Ts: ms(10.75), V: 0.2}}
	plug := Sessions(nil, plugged, 0.5, t0, end)
	if len(plug) != 1 {
		t.Fatalf("sessions %+v", plug)
	}
	expect(t, "session from the power", words(plug[0].Hours, plug[0].KWh), "1 30")
	expect(t, "a lamp of 200 W, threshold 0.15 kW", words(Sessions(nil, []calc.Sample{{Ts: ms(9), V: 0.2}, {Ts: ms(10), V: 0}}, 0.15, t0, end)[0].Hours), "1")
	bookings := []Booking{booked(2, "2026-06-10 09:40", "2026-06-10 10:50"), booked(3, "2026-06-10 14:10", "2026-06-10 14:40"),
		booked(4, "2026-06-10 13:30", "2026-06-10 14:30")}
	bookings[0].Title, bookings[0].Customer = "Consegna 1", "Rossi"
	bookings[1].Title, bookings[1].Customer = "Consegna 2", "Bianchi"
	bookings[2].Cancelled = true // it would overlap most
	air, plug = Attribute(air, power, bookings, 30*time.Minute), Attribute(plug, plugged, bookings, 30*time.Minute)
	for i := range air {
		air[i].Service = "AIR"
	}
	plug[0].Service = "PLUG"
	sessions := slices.Concat(air, plug)
	expect(t, "attributed", words(len(sessions), sessions[0].Booking, sessions[1].Booking, sessions[2].Customer), "3 Consegna 1 Consegna 2 Rossi")
	// A session no booking overlaps.
	night := Attribute([]Session{{Resource: "BAIA1", Service: "AIR", Start: t0.Add(3 * time.Hour), End: t0.Add(4 * time.Hour)}}, []calc.Sample{{Ts: ms(2), V: 1}}, bookings, 30*time.Minute)
	expect(t, "at night, unattributed", words(night[0].Customer == "", night[0].BookingID), "true 0")
	cheap := 0.1
	byCustomer, byBooking := Charges(append(sessions, night...), []Service{{Code: "AIR", Name: "Aria", RatePerHour: 30},
		{Code: "PLUG", Name: "Presa", RatePerHour: 20, PriceKWh: &cheap}}, 0.25)
	if len(byCustomer) != 3 || len(byBooking) != 3 {
		t.Fatalf("by customer %+v by booking %+v", byCustomer, byBooking)
	}
	// Rossi: air 1.5 h 90 kWh → 22.5 + 45; plug 1 h 30 kWh at its own 0.1 →
	// 3 + 20. Bianchi: air 0.5 h 20 kWh → 5 + 15. The night: 0.25 + 30.
	ro := byCustomer[0]
	expect(t, "Rossi", words(ro.Customer, ro.EnergyCost, ro.TimeCost, ro.Total, ro.Sessions, len(ro.Lines)), "Rossi 25.5 65 90.5 2 2")
	expect(t, "his plug", words(ro.Lines[1].Name, ro.Lines[1].Hours, ro.Lines[1].KWh, ro.Lines[1].EnergyCost, ro.Lines[1].Total), "Presa 1 30 3 23")
	expect(t, "nobody's, last", words(byCustomer[2].Customer == "", byCustomer[2].Total), "true 30.25")
	expect(t, "by booking, in time order", words(byBooking[0].Booking, byBooking[1].Booking), "Consegna 1 Consegna 2")
	expect(t, "without one, by resource", words(byBooking[2].BookingID, byBooking[2].Resource, byBooking[2].Total), "0 BAIA1 30.25")
}

// A service that runs on across several bookings is cut at their edges: each
// pays the time it had the resource, with a little before and after, the
// hours nobody had it are nobody's.
func TestASessionIsSharedAmongItsBookings(t *testing.T) {
	t0 := at("2026-06-10 00:00")
	ms := func(h float64) int64 { return t0.Add(time.Duration(h * float64(time.Hour))).UnixMilli() }
	// On from 7 to 20: 10 kW until noon, 20 after.
	power := []calc.Sample{{Ts: ms(7), V: 10}, {Ts: ms(12), V: 20}, {Ts: ms(20), V: 0}}
	bookings := []Booking{booked(1, "2026-06-10 09:00", "2026-06-10 10:00"),
		// Twenty minutes later, and it goes on past noon.
		booked(2, "2026-06-10 10:20", "2026-06-10 13:00"),
		// It overlaps the one before: that one was there first.
		booked(3, "2026-06-10 12:30", "2026-06-10 14:00"),
		booked(4, "2026-06-10 12:35", "2026-06-10 12:50")}
	var got []string
	for _, s := range Attribute(Sessions(nil, power, 0.5, t0, t0.Add(24*time.Hour)), power, bookings, 30*time.Minute) {
		got = append(got, words(s.Start.In(rome).Format("15:04")+"-"+s.End.In(rome).Format("15:04"), s.BookingID, r3(s.Hours), r3(s.KWh)))
	}
	expect(t, "pieces", strings.Join(got, "; "), "07:00-08:30 0 1.5 15; 08:30-10:10 1 1.667 16.667; 10:10-13:00 2 2.833 38.333; "+
		"13:00-14:30 3 1.5 30; 14:30-20:00 0 5.5 110")
}

// What the customers pay adds up: the lines to the bookings, the bookings
// to the customers, to the cent.
func TestChargesAddUp(t *testing.T) {
	t0 := at("2026-06-10 00:00")
	var ss []Session
	for i := 0; i < 7; i++ {
		ss = append(ss, Session{Service: "AIR", Start: t0, End: t0.Add(time.Minute), Hours: 1.0 / 60, KWh: 0.333, BookingID: int64(1 + i), Customer: "Rossi"})
	}
	byCustomer, byBooking := Charges(ss, []Service{{Code: "AIR", RatePerHour: 10}}, 0.21)
	var sum float64
	for _, b := range byBooking {
		sum += b.Total
		if d := b.Total - b.EnergyCost - b.TimeCost; d > 1e-9 || d < -1e-9 {
			t.Errorf("a booking of %v is not its energy and time", b.Total)
		}
	}
	// What nobody booked is told resource by resource.
	_, byBooking = Charges([]Session{{Resource: "B1", Hours: 1}, {Resource: "B2", Hours: 1}, {Resource: "B1", Hours: 1}}, nil, 0.21)
	expect(t, "without a booking", words(len(byBooking), byBooking[0].Resource, byBooking[0].Hours, byBooking[1].Resource), "2 B1 2 B2")
	expect(t, "customer = its bookings", fmt.Sprintf("%.2f", byCustomer[0].Total), fmt.Sprintf("%.2f", sum))
}

// A Unix time is read as one, unless the feed has a layout of its own: ten
// digits are then a date and an hour.
func TestUnixTimes(t *testing.T) {
	for _, c := range []struct{ value, layout, want string }{
		{"1785571200", "", "2026-08-01T08:00:00Z"},
		{"1785571200000", "", "2026-08-01T08:00:00Z"},
		{"2026080110", "2006010215", "2026-08-01T08:00:00Z"},
	} {
		at, _, err := (&Format{TimeLayout: c.layout}).readTime(c.value, &around{}, rome)
		expect(t, c.value, words(at.UTC().Format(time.RFC3339), err), c.want+" <nil>")
	}
}

// A cell can say a time in more ways than one, each read for what it is.
func TestTimesAsFeedsWriteThem(t *testing.T) {
	start := func(csv string, m Mapping, f *Format) string {
		t.Helper()
		cs, errs := read(t, csv, m, f)
		if len(errs) > 0 || len(cs) != 1 {
			return words(len(cs), errs)
		}
		out := "none"
		for _, x := range []*time.Time{cs[0].Booking.Start, cs[0].Booking.End} {
			if x != nil {
				out += x.In(rome).Format(" 02/01 15:04:05.999999")
			}
		}
		return strings.TrimPrefix(out, "none ")
	}
	day := Mapping{FExternalID: "id", FDate: "g", FStart: "s", FEnd: "e"}
	for _, c := range []struct {
		what, csv string
		m         Mapping
		f         Format
		want      string
	}{
		{"a layout that is a time of the day", "id;g;s;e\nA;2026-06-10;9h30;25h00\n", day, Format{TimeLayout: "15h04"}, "0 [A: end: unreadable date \"25h00\"]"},
		{"on the row's date, past midnight", "id;g;s;e\nA;2026-06-10;22h30;01h15\n", day, Format{TimeLayout: "15h04"}, "10/06 22:30:00 11/06 01:15:00"},
		{"the clock of twelve hours", "id;g;s;e\nA;2026-06-10;9:30 am;3:04:05 PM\n", day, Format{}, "10/06 09:30:00 10/06 15:04:05"},
		{"a layout without the year", "id;s\nA;10/06 09:30\n", Mapping{FExternalID: "id", FStart: "s"}, Format{TimeLayout: "02/01 15:04"},
			"0 [A: start: \"10/06 09:30\" has no year]"},
		{"day and hour in two columns each", "id;gi;oi;gf;of\nA;10/06/2026;09:30;12/06/2026;11:00\n",
			Mapping{FExternalID: "id", FStart: "gi+oi", FEnd: "gf + of"}, Format{}, "10/06 09:30:00 12/06 11:00:00"},
		{"two columns, a day of its own layout", "id;gi;oi\nA;10.06.2026;09:30\n", Mapping{FExternalID: "id", FStart: "gi+oi"}, Format{DateLayout: "02.01.2006"},
			"10/06 09:30:00"},
		{"two columns, one empty", "id;gi;oi;e\nA;10/06/2026;;2026-06-10 11:00\n", Mapping{FExternalID: "id", FStart: "gi+oi", FEnd: "e"}, Format{}, "10/06 11:00:00"},
		{"from a day to a day, both whole", "id;s;e\nA;2026-06-10;12/06/2026\n", Mapping{FExternalID: "id", FStart: "s", FEnd: "e"}, Format{}, "10/06 00:00:00 13/06 00:00:00"},
		{"a day of its own layout", "id;s;e\nA;10.06.2026;10.06.2026\n", Mapping{FExternalID: "id", FStart: "s", FEnd: "e"}, Format{TimeLayout: "02.01.2006"},
			"10/06 00:00:00 11/06 00:00:00"},
		{"until midnight, said as a time", "id;s;e\nA;2026-06-10 09:00;2026-06-11T00:00:00\n", Mapping{FExternalID: "id", FStart: "s", FEnd: "e"}, Format{},
			"10/06 09:00:00 11/06 00:00:00"},
		{"seven decimals", "id;s\nA;2026-06-10T09:30:00.1234567+02:00\n", Mapping{FExternalID: "id", FStart: "s"}, Format{}, "10/06 09:30:00.123456"},
	} {
		expect(t, c.what, start(c.csv, c.m, &c.f), c.want)
	}
}

// An hour beside a planned time is of the planned time's day, whatever the
// row's date is and even when all that is planned is a day.
func TestAnHourBesideThePlannedTime(t *testing.T) {
	m := Mapping{FExternalID: "id", FDate: "g", FStart: "s", FEnd: "e", FEstimatedStart: "es", FActualEnd: "ae"}
	for _, c := range []struct{ what, row, want string }{
		{"a day planned, the hour of arrival", "14/12/2026;14/12/2026;16/12/2026;15:00;", "14/12 15:00 17/12 00:00"},
		{"to a day included, gone in its morning", "16/12/2026;14/12/2026;16/12/2026;;10:30", "14/12 00:00 16/12 10:30"},
		{"days after the row's date", "14/12/2026;14/12/2026 14:00;17/12/2026 11:00;;10:30", "14/12 14:00 17/12 10:30"},
		{"no date in the row", ";14/12/2026 23:50;15/12/2026 08:00;00:20;07:55", "15/12 00:20 15/12 07:55"},
		{"past midnight", "14/12/2026;14/12/2026 09:00;14/12/2026 23:30;;00:10", "14/12 09:00 15/12 00:10"},
	} {
		cs, errs := read(t, "id;g;s;e;es;ae\nA;"+c.row+"\n", m, &Format{})
		if len(errs) > 0 || len(cs) != 1 {
			t.Errorf("%s: %v", c.what, errs)
			continue
		}
		from, to := cs[0].Booking.Occupied(time.Hour)
		expect(t, c.what, from.In(rome).Format("02/01 15:04 ")+to.In(rome).Format("02/01 15:04"), c.want)
	}
}

// What another system writes for "no time" is an empty cell.
func TestTimesThatMeanNone(t *testing.T) {
	for _, v := range []string{"0001-01-01T00:00:00Z", "0001-01-01T00:00:00", "1900-01-01 00:00:00", "01/01/1900", "1970-01-01T00:00:00Z",
		"/Date(-62135596800000)/", "0000-00-00 00:00:00", "0000000000"} {
		cs, errs := read(t, "id;start;end\nA;2026-06-10 09:00;"+v+"\n", Mapping{FExternalID: "id"}, &Format{})
		if len(errs) > 0 {
			t.Errorf("%s: %v", v, errs)
			continue
		}
		expect(t, v, words(cs[0].Booking.End == nil, cs[0].Set[FEnd]), "true false")
	}
	for _, v := range []string{"/Date()/", "/Date("} {
		_, errs := read(t, "id;start\nA;"+v+"\n", Mapping{FExternalID: "id"}, &Format{})
		expect(t, v+" is told", len(errs), "1")
	}
}

// Times nobody can mean are refused: a resource taken until the year 9999
// would never be put off.
func TestTimesOutOfReach(t *testing.T) {
	now := time.Now().Truncate(time.Hour)
	in := func(d time.Duration) *time.Time { x := now.Add(d); return &x }
	const days = 24 * time.Hour
	far := time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
	for what, b := range map[string]Booking{
		"an end in 9999":                {Start: in(0), End: &far},
		"a start six years ago":         {Start: in(-6 * 365 * days)},
		"an estimate three months away": {Start: in(0), EstimatedStart: in(90 * days)},
		"it ended three months before":  {End: in(0), ActualEnd: in(-90 * days)},
	} {
		if b.validate() == nil {
			t.Errorf("%s: accepted", what)
		}
	}
	for what, b := range map[string]Booking{
		"next year, a month long": {Start: in(365 * days), End: in(395 * days)},
		"three days late":         {Start: in(0), EstimatedStart: in(3 * days)},
	} {
		if err := b.validate(); err != nil {
			t.Errorf("%s: %v", what, err)
		}
	}
}

// A document whose columns are not the mapping's is refused, not read as one
// without bookings.
func TestTheWrongDocumentIsRefused(t *testing.T) {
	joined := Mapping{FExternalID: "targa+data"}
	for _, c := range []struct {
		what, csv string
		m         Mapping
		want      string
	}{
		{"the wrong delimiter", "external_id,resource,start\nA,SALA 1,2026-06-10 09:00\n", nil, `no column "external_id" (external_id): the columns are "external_id,resource,start"`},
		{"a line before the header", "sep=;\nexternal_id;start\nA;2026-06-10 09:00\n", nil, `no column "external_id"`},
		{"one of the columns joined", "Targa;Giorno\nAB123;2026-06-10\n", joined, `no column "targa+data"`},
		{"both, in capitals", "TARGA;DATA\nAB123;2026-06-10\n", joined, ""},
		{"nothing but the header", "external_id;start\n", nil, ""},
	} {
		_, err := ParseCSV(strings.NewReader(c.csv), ';', c.m)
		if got := fmt.Sprint(err); c.want == "" && err != nil || !strings.Contains(got, c.want) {
			t.Errorf("%s: %v, want %q", c.what, err, c.want)
		}
	}
	for doc, want := range map[string]string{
		`[{"Code":"A","From":"2026-06-10"},{"Code":"B"}]`: `none of the 2 items has a key of the mapping: the first has "Code", "From"`,
		`["A"]`: "none of the 1 items", `[]`: "", `[{"x":1},{"code":"B"}]`: "",
	} {
		_, err := ParseJSON([]byte(doc), "", Mapping{FExternalID: "code", FStart: "from"})
		if got := fmt.Sprint(err); want == "" && err != nil || !strings.Contains(got, want) {
			t.Errorf("%s: %v, want %q", doc, err, want)
		}
	}
}

// Emptying the status says nothing of the cancellation.
func TestAnEmptyStatusCancelsNothingAndGivesNothingBack(t *testing.T) {
	for v, want := range map[string]string{"": "true", "confermata": "false", "annullata": "true"} {
		c, err := Record{FExternalID: "A", FStart: "2026-06-10 09:00", FStatus: v}.Change(&Format{}, rome)
		if err != nil {
			t.Fatal(err)
		}
		b := Booking{ExternalID: "A", Status: "disdetta", Cancelled: true}
		c.Merge(&b)
		expect(t, "a cancelled booking, status now \""+v+"\"", words(b.Cancelled, b.Status == v), want+" true")
	}
}

// A cancelled column says yes or no in the usual words: any other word is
// told, not taken for a yes.
func TestCancelledWords(t *testing.T) {
	for v, want := range map[string]string{"": "false", "0": "false", "Falso": "false", "NO": "false", "n": "false", "1": "true", "true": "true",
		"Sì": "true", "si": "true", "VERO": "true", "x": "true", "Attiva": "refused", "2026-01-01": "refused"} {
		c, err := Record{FExternalID: "A", FStart: "2026-06-10 09:00", FCancelled: v}.Change(&Format{}, rome)
		got := "refused"
		if err == nil {
			got = words(c.Booking.Cancelled)
		}
		expect(t, "cancelled "+v, got, want)
	}
}

// A file is read line by line: one that cannot be is told with its number,
// the others go in, and an empty cell of a tab-separated file stays empty.
func TestCSVLines(t *testing.T) {
	sheet, err := ParseCSV(strings.NewReader("\ufeff\"id\";title;start\nA;Riunione;2026-06-10 09:00\nB;il \"solito\" gruppo;2026-06-10 10:00\n;;\nC;x;2026-06-10 11:00\n"), ';',
		Mapping{FExternalID: "id"})
	if err != nil || len(sheet.Records) != 2 || len(sheet.Bad) != 1 {
		t.Fatalf("%+v %v", sheet, err)
	}
	expect(t, "the first and the last", words(sheet.Records[0][FExternalID], sheet.Records[1][FExternalID], sheet.Lines), "A C [2 5]")
	expect(t, "the bad line", strings.HasPrefix(sheet.Bad[0].Error(), "line 3: "), "true")
	sheet, err = ParseCSV(strings.NewReader("external_id\ttitle\tcustomer\tstart\nA\t\tRossi\t2026-06-10 09:00\n"), '\t', nil)
	if err != nil {
		t.Fatal(err)
	}
	tabs := sheet.Records[0]
	expect(t, "tabs", words(tabs[FTitle] == "", tabs[FCustomer], tabs[FStart]), "true Rossi 2026-06-10 09:00")
	_, err = ParseCSV(strings.NewReader("external_id;customer\nA;Universit\xe0\n"), ';', nil)
	expect(t, "Latin-1", strings.Contains(fmt.Sprint(err), "UTF-8"), "true")
	if _, err = (Record{FExternalID: "A\x00", FStart: "2026-06-10 09:00"}).Change(&Format{}, rome); err == nil {
		t.Error("a zero byte: accepted")
	}
}

// The numbers a program sends are the text they are written as.
func TestNumbersInJSON(t *testing.T) {
	for in, want := range map[string]string{"9007199254740993": "9007199254740993", "4.0": "4", "1e3": "1000", "12.5": "12.5",
		"123456789012345678901": "123456789012345678901"} {
		expect(t, in, scalar(json.Number(in)), want)
	}
}

// Moving a booking leaves behind what was known of the time it had.
func TestAMovedBookingForgetsItsEstimate(t *testing.T) {
	was := Booking{ExternalID: "1", Start: tp("2026-06-10 10:00"), End: tp("2026-06-10 11:00"), EstimatedStart: tp("2026-06-10 10:30"), EstimatedEnd: tp("2026-06-10 11:20")}
	apply := func(r Record) string {
		b := was
		r[FExternalID] = "1"
		c, err := r.Change(&Format{}, rome)
		if err != nil {
			t.Fatal(err)
		}
		c.Merge(&b)
		show := func(x *time.Time) string {
			if x == nil {
				return "-"
			}
			return x.In(rome).Format("02 15:04")
		}
		return strings.Join([]string{show(b.Start), show(b.EstimatedStart), show(b.End), show(b.EstimatedEnd)}, ", ")
	}
	expect(t, "to the day after", apply(Record{FStart: "2026-06-11 10:00", FEnd: "2026-06-11 11:00"}), "11 10:00, -, 11 11:00, -")
	expect(t, "with a new estimate", apply(Record{FStart: "2026-06-11 10:00", FEstimatedStart: "2026-06-11 10:15"}), "11 10:00, 11 10:15, 10 11:00, 10 11:20")
	expect(t, "sent again as it was", apply(Record{FStart: "2026-06-10 10:00", FEnd: "2026-06-10 11:00"}), "10 10:00, 10 10:30, 10 11:00, 10 11:20")
}

// A letter is not a word of the event nor of the status: a feed that uses
// letters says which.
func TestUsualWords(t *testing.T) {
	for _, w := range []string{"A", "D", "ARR", "DEP"} {
		if _, err := (Record{FExternalID: "1", FEvent: w, FTime: "2026-06-10 10:00"}).Change(&Format{}, rome); err == nil {
			t.Errorf("event %s: taken for one of the usual words", w)
		}
	}
	c, err := Record{FExternalID: "1", FEvent: "arrivo", FTime: "2026-06-10 10:00", FStatus: "CX"}.Change(&Format{}, rome)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "arrivo, CX", words(c.Booking.Start != nil, c.Booking.Cancelled), "true false")
}
