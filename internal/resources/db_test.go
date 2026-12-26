package resources

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/buildingstest"
	"github.com/ralph/industrial-edge-middleware/internal/calc"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
)

// The store on a database: organization 1 has the tags 1 to 20 and site 1,
// organization 2 the tag 21 and site 2.

type fix struct {
	t    *testing.T
	ctx  context.Context
	conn *sql.DB
	st   *Store
	// day is today at midnight, UTC.
	day time.Time
}

func newFix(t *testing.T) *fix {
	f := &fix{t: t, ctx: context.Background(), conn: buildingstest.Open(t), day: time.Now().UTC().Truncate(24 * time.Hour)}
	historytest.Extend(t, f.conn)
	f.st = &Store{DB: f.conn}
	s := DefaultSettings()
	s.Timezone = "UTC"
	f.must(f.st.PutSettings(f.ctx, 1, &s))
	return f
}

func (f *fix) must(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *fix) refused(what string, err error) {
	f.t.Helper()
	if !IsValidation(err) {
		f.t.Errorf("%s: %v, want a refusal", what, err)
	}
}

func (f *fix) service(s *Service) *Service {
	f.t.Helper()
	out, err := f.st.SaveService(f.ctx, 1, 0, s)
	f.must(err)
	return out
}

func (f *fix) resource(r *Resource) *Resource {
	f.t.Helper()
	r.Enabled = true
	out, err := f.st.SaveResource(f.ctx, 1, 0, r)
	f.must(err)
	return out
}

// sent has a command go out to the resource as it is now.
func (f *fix) sent(r *Resource, on bool, at time.Time) {
	f.t.Helper()
	now, err := f.st.GetResource(f.ctx, 1, r.ID)
	f.must(err)
	f.command(now, on, at, nil)
}

// command is a command as the round sends it; send answers failure.
func (f *fix) command(r *Resource, on bool, at time.Time, failure error) (fresh bool) {
	f.t.Helper()
	a := &Action{Action: map[bool]string{true: ModeOn, false: ModeOff}[on], Reason: "booking", At: at}
	fresh, err := f.st.Command(f.ctx, 1, r, a, func() error { return failure })
	f.must(err)
	return fresh
}

func (f *fix) state(id int) string {
	f.t.Helper()
	r, err := f.st.GetResource(f.ctx, 1, id)
	f.must(err)
	return r.State
}

// book imports CSV lines under the fields' own names.
func (f *fix) book(lines ...string) *ImportResult {
	f.t.Helper()
	sheet, err := ParseCSV(strings.NewReader("external_id;resource;customer;people;start;end;estimated_start;cancelled\n"+strings.Join(lines, "\n")), ';', nil)
	f.must(err)
	res, err := f.st.Import(f.ctx, 1, sheet.Records, &Format{}, "test")
	f.must(err)
	return res
}

// t0 is today at h:m as a full time.
func (f *fix) t0(h, m int) string { return f.when(h, m).Format(time.RFC3339) }
func (f *fix) when(h, m int) time.Time {
	return f.day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute)
}

func (f *fix) list(resource string) []Booking {
	f.t.Helper()
	out, err := f.st.ListBookings(f.ctx, 1, &BookingFilter{From: f.day, To: f.day.Add(24 * time.Hour), Resource: resource})
	f.must(err)
	return out
}

func intp(i int) *int { return &i }

func counts(r *ImportResult) string { return words(r.Created, r.Updated, r.Unchanged, r.Errors) }

func TestSettings(t *testing.T) {
	f := newFix(t)
	s := DefaultSettings()
	s.EnergyTagID, s.PriceKWh, s.Currency = intp(5), 0.31, "CHF"
	f.must(f.st.PutSettings(f.ctx, 1, &s))
	got, err := f.st.GetSettings(f.ctx, 1)
	f.must(err)
	expect(t, "saved", words(got.Timezone, *got.EnergyTagID, got.PriceKWh, got.Currency), "Europe/Rome 5 0.31 CHF")
	other, err := f.st.GetSettings(f.ctx, 2)
	f.must(err)
	expect(t, "another organization's", words(other.PriceKWh, other.EnergyTagID == nil), "0.2 true")
	for _, c := range []struct {
		what   string
		change func(*Settings)
	}{
		{"another organization's tag", func(s *Settings) { s.EnergyTagID = intp(21) }},
		{"an unknown zone", func(s *Settings) { s.Timezone = "Mars/Base" }},
		{"no zone", func(s *Settings) { s.Timezone = "" }},
		{"the server's zone", func(s *Settings) { s.Timezone = "Local" }},
		{"a negative lead", func(s *Settings) { s.LeadMin = -1 }},
		{"no default length", func(s *Settings) { s.DefaultMin = 0 }},
		{"a negative price", func(s *Settings) { s.PriceKWh = -1 }},
	} {
		bad := DefaultSettings()
		c.change(&bad)
		f.refused(c.what, f.st.PutSettings(f.ctx, 1, &bad))
	}
}

func TestServicesAndResources(t *testing.T) {
	f := newFix(t)
	price := 0.5
	air := f.service(&Service{Code: "aria", Name: "Aria condizionata", RatePerHour: 25, RunThresholdKW: 0.15})
	power := f.service(&Service{Code: "pwr", Name: "Corrente", PriceKWh: &price})
	expect(t, "code, threshold", words(air.Code, air.RunThresholdKW), "ARIA 0.15")
	_, err := f.st.SaveService(f.ctx, 1, 0, &Service{Code: "Aria"})
	f.refused("the same code twice", err)
	r := f.resource(&Resource{Code: "baia 3", Name: "Baia 3", Kind: "Banchina di carico", SiteID: intp(1), CommandTagID: intp(1), OnValue: 1, PowerKW: 20, FixedDays: []int{5, 1},
		Services: []ServicePoint{{ServiceID: power.ID, PowerTagID: intp(3)}, {ServiceID: air.ID, RunTagID: intp(2)}}})
	expect(t, "resource", words(r.Code, r.Kind, r.OffMode, r.FixedStart, r.Mode, len(r.Services), r.Services[0].Code, *r.Services[1].PowerTagID), "BAIA 3 Banchina di carico write 05:00 auto 2 ARIA 3")
	expect(t, "its days", words(r.FixedDays), "[1 5]")
	for _, c := range []struct {
		what   string
		change func(*Resource)
	}{
		{"the same code", func(r *Resource) { r.Code = "Baia 3" }},
		{"no code", func(r *Resource) { r.Code = " " }},
		{"a zero byte", func(r *Resource) { r.Name = "a\x00b" }},
		{"another organization's tag", func(r *Resource) { r.CommandTagID = intp(21) }},
		{"another organization's service tag", func(r *Resource) { r.Services = []ServicePoint{{ServiceID: air.ID, RunTagID: intp(21)}} }},
		{"another organization's site", func(r *Resource) { r.SiteID = intp(2) }},
		{"an unknown service", func(r *Resource) { r.Services = []ServicePoint{{ServiceID: 999, RunTagID: intp(2)}} }},
		{"a service twice", func(r *Resource) {
			r.Services = []ServicePoint{{ServiceID: air.ID, RunTagID: intp(2)}, {ServiceID: air.ID, RunTagID: intp(3)}}
		}},
		{"a service without tags", func(r *Resource) { r.Services = []ServicePoint{{ServiceID: air.ID}} }},
		{"an unknown off mode", func(r *Resource) { r.OffMode = "boost" }},
		{"a schedule that is not one", func(r *Resource) { r.FixedStart = "25:00" }},
		{"an eighth day", func(r *Resource) { r.FixedDays = []int{1, 7} }},
		{"a day twice", func(r *Resource) { r.FixedDays = []int{1, 1} }},
	} {
		bad := Resource{Code: "X"}
		c.change(&bad)
		_, err = f.st.SaveResource(f.ctx, 1, 0, &bad)
		f.refused(c.what, err)
	}
	_, err = f.st.SaveResource(f.ctx, 2, r.ID, &Resource{Code: "MIA"})
	expect(t, "the rival changing it", err, ErrNotFound.Error())
	f.refused("a service in use", f.st.DeleteService(f.ctx, 1, air.ID))
	expect(t, "the rival deleting the service", f.st.DeleteService(f.ctx, 2, air.ID), ErrNotFound.Error())
	// A resource saved again keeps its override; its services are those given.
	until := time.Now().Add(time.Hour)
	_, err = f.st.SetMode(f.ctx, 1, r.ID, ModeOff, &until, "mario")
	f.must(err)
	r, err = f.st.SaveResource(f.ctx, 1, r.ID, &Resource{Code: "BAIA 3", Services: []ServicePoint{{ServiceID: power.ID, PowerTagID: intp(3)}}})
	f.must(err)
	expect(t, "saved again", words(r.Mode, r.ModeBy, len(r.Services), r.FixedDays), "off mario 1 [0 1 2 3 4 5 6]")
	f.must(f.st.DeleteService(f.ctx, 1, air.ID))
	f.must(f.st.DeleteResource(f.ctx, 1, r.ID))
	expect(t, "deleted", f.st.DeleteResource(f.ctx, 1, r.ID), ErrNotFound.Error())
}

func TestImport(t *testing.T) {
	f := newFix(t)
	plan := []string{
		"A1;b1;Rossi;12;" + f.t0(8, 0) + ";" + f.t0(9, 0) + ";;",
		"A2;b1;Bianchi;5;" + f.t0(14, 0) + ";" + f.t0(15, 0) + ";;",
	}
	expect(t, "first time", counts(f.book(plan...)), "2 0 0 0")
	expect(t, "again", counts(f.book(plan...)), "0 0 2 0")
	late := "A2;b1;Bianchi;5;" + f.t0(14, 0) + ";" + f.t0(15, 0) + ";" + f.t0(14, 30) + ";"
	expect(t, "one late", counts(f.book(plan[0], late)), "0 1 1 0")
	got := f.list("B1")
	if len(got) != 2 {
		t.Fatalf("bookings %+v", got)
	}
	expect(t, "the late one", words(got[1].Customer, *got[1].People, got[1].From.Equal(f.when(14, 30)), got[1].To.Equal(f.when(15, 30)), got[1].Source), "Bianchi 5 true true test")
	// Two lines of one booking in the same list count once; a line that
	// cannot be read is told, the others go in.
	res := f.book("A3;b2;;;"+f.t0(10, 0)+";;;", "A3;b2;Verdi;;;"+f.t0(11, 30)+";;", ";b2;;;"+f.t0(10, 0)+";;;", "A4;b2;;;;;;", "A5;b2;;molti;"+f.t0(10, 0)+";;;")
	expect(t, "a list with errors", counts(res), "1 0 0 3")
	got = f.list("B2")
	expect(t, "the two lines together", words(len(got), got[0].Customer, got[0].To.Sub(got[0].From)), "1 Verdi 1h30m0s")
	expect(t, "cancelled", counts(f.book("A1;;;;;;;yes")), "0 1 0 0")
	expect(t, "still there", words(len(f.list("B1")), f.list("B1")[0].Cancelled, f.list("B1")[0].Customer), "2 true Rossi")
	rival, err := f.st.ListBookings(f.ctx, 2, &BookingFilter{From: f.day, To: f.day.Add(24 * time.Hour)})
	f.must(err)
	expect(t, "the rival sees", len(rival), "0")
	mine, err := f.st.ListBookings(f.ctx, 1, &BookingFilter{From: f.when(14, 45), To: f.when(14, 50), Customer: "bianchi"})
	f.must(err)
	expect(t, "under way within the period, by customer", len(mine), "1")
}

// The list read again changes nothing, even after the length of a booking
// without an end changed: what was charged stays.
func TestImportAgainAfterAnotherLength(t *testing.T) {
	f := newFix(t)
	y := func(h int) string { return f.when(h-48, 0).Format(time.RFC3339) }
	line := "A1;b1;Rossi;;" + y(8) + ";;;"
	f.book(line)
	s, err := f.st.GetSettings(f.ctx, 1)
	f.must(err)
	s.DefaultMin = 90
	f.must(f.st.PutSettings(f.ctx, 1, &s))
	expect(t, "again", counts(f.book(line)), "0 0 1 0")
	expect(t, "another customer", counts(f.book("A1;b1;Verdi;;"+y(8)+";;;")), "0 1 0 0")
	list, err := f.st.ListBookings(f.ctx, 1, &BookingFilter{From: f.when(-72, 0), To: f.when(0, 0)})
	f.must(err)
	expect(t, "as long as it was", list[0].To.Sub(list[0].From), "1h0m0s")
	f.book("A1;b1;Verdi;;" + y(9) + ";;;")
	list, err = f.st.ListBookings(f.ctx, 1, &BookingFilter{From: f.when(-72, 0), To: f.when(0, 0)})
	f.must(err)
	expect(t, "moved", list[0].To.Sub(list[0].From), "1h30m0s")
}

// The codes no resource has are told: bookings for them switch nothing on.
// The note on a wrong row says where it is in the file, in a list from a
// program which one it is.
func TestTheNotesSayWhichRow(t *testing.T) {
	f := newFix(t)
	c, err := f.st.SaveConnector(f.ctx, 1, 0, &ConnectorInput{Name: "Lista", Kind: "csv", Config: ConnectorConfig{Delimiter: ";"}})
	f.must(err)
	res, err := f.st.ImportCSV(f.ctx, 1, c, strings.NewReader("external_id;title;start\nA;x;"+f.t0(8, 0)+"\nB;il \"solito\";"+f.t0(9, 0)+"\n;;\nC;x;domani\n"))
	f.must(err)
	if len(res.Notes) != 2 || !strings.HasPrefix(res.Notes[0], "line 3: ") || !strings.HasPrefix(res.Notes[1], "line 5: C: start: ") {
		t.Errorf("notes %q", res.Notes)
	}
	res, err = f.st.ImportJSON(f.ctx, 1, c, []byte(`[{"external_id":"A","start":"`+f.t0(8, 0)+`"},{"external_id":"C","start":"domani"}]`))
	f.must(err)
	if len(res.Notes) != 1 || !strings.HasPrefix(res.Notes[0], "record 2: C: start: ") {
		t.Errorf("notes %q", res.Notes)
	}
}

func TestImportNamesUnknownResources(t *testing.T) {
	f := newFix(t)
	f.resource(&Resource{Code: "SALA 1"})
	res := f.book("A;sala 1;;;"+f.t0(8, 0)+";;;", "B;sala uno;;;"+f.t0(8, 0)+";;;", "C;Sala Uno;;;"+f.t0(9, 0)+";;;", "D;;;;"+f.t0(8, 0)+";;;")
	expect(t, "unknown", words(res.UnknownResources), "[SALA UNO]")
	expect(t, "none unknown", len(f.book("A;sala 1;;;"+f.t0(8, 0)+";;;").UnknownResources), "0")
}

// The same list from two senders at once: every booking once, no error.
func TestImportAtOnce(t *testing.T) {
	f := newFix(t)
	var recs []Record
	for i := 0; i < 200; i++ {
		recs = append(recs, Record{FExternalID: words("X", i), FResource: "R", FStart: f.t0(8, 0)})
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	created := 0
	for range 3 {
		wg.Go(func() {
			res, err := f.st.Import(f.ctx, 1, recs, &Format{}, "x")
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				t.Error(err)
				return
			}
			created += res.Created
		})
	}
	wg.Wait()
	expect(t, "created, there", words(created, len(f.list(""))), "200 200")
}

func TestSaveBooking(t *testing.T) {
	f := newFix(t)
	rec := func(js string) Record {
		var o map[string]interface{}
		f.must(json.Unmarshal([]byte(js), &o))
		r, err := RecordOf(o)
		f.must(err)
		return r
	}
	b, err := f.st.SaveBooking(f.ctx, 1, rec(`{"resource":"sala 1","title":"Riunione","customer":"Rossi","start":"`+f.t0(23, 0)+`"}`), "mario")
	f.must(err)
	expect(t, "new", words(b.New, strings.HasPrefix(b.ExternalID, "oe-"), b.Resource, b.To.Sub(b.From), b.Source, len(b.Overlaps)), "true true SALA 1 1h0m0s mario 0")
	b, err = f.st.SaveBooking(f.ctx, 1, rec(`{"external_id":"`+b.ExternalID+`","customer":null,"people":7}`), "anna")
	f.must(err)
	expect(t, "changed", words(b.New, b.Title, b.Customer == "", *b.People), "false Riunione true 7")
	_, err = f.st.SaveBooking(f.ctx, 1, rec(`{"resource":"sala 1"}`), "mario")
	f.refused("a booking without times", err)
	// In the same time on the same resource: kept, and told.
	two, err := f.st.SaveBooking(f.ctx, 1, rec(`{"external_id":"C2","resource":"SALA 1","start":"`+f.t0(23, 30)+`"}`), "mario")
	f.must(err)
	expect(t, "overlaps", words(len(two.Overlaps), two.Overlaps[0].Title), "1 Riunione")
	two, err = f.st.SaveBooking(f.ctx, 1, rec(`{"external_id":"C2","cancelled":true}`), "mario")
	f.must(err)
	expect(t, "cancelled", len(two.Overlaps), "0")
	// A longer default length moves the bookings to come without an end.
	s, err := f.st.GetSettings(f.ctx, 1)
	f.must(err)
	s.DefaultMin = 90
	f.must(f.st.PutSettings(f.ctx, 1, &s))
	got, err := f.st.GetBooking(f.ctx, 1, b.ID)
	f.must(err)
	expect(t, "after the setting", got.To.Sub(got.From), "1h30m0s")
	expect(t, "the rival deleting it", f.st.DeleteBooking(f.ctx, 2, b.ID), ErrNotFound.Error())
	f.must(f.st.DeleteBooking(f.ctx, 1, b.ID))
	_, err = f.st.GetBooking(f.ctx, 1, b.ID)
	expect(t, "deleted", err, ErrNotFound.Error())
}

// A booking of another system corrected by hand is still that system's: its
// next reading will write it again.
func TestAHandChangeKeepsTheSource(t *testing.T) {
	f := newFix(t)
	f.book("A1;b1;Rossi;;" + f.t0(8, 0) + ";;;")
	b, err := f.st.SaveBooking(f.ctx, 1, Record{FExternalID: "A1", FCustomer: "Verdi"}, Manual)
	f.must(err)
	expect(t, "changed by hand", words(b.Customer, b.Source), "Verdi test")
	b, err = f.st.SaveBooking(f.ctx, 1, Record{FStart: f.t0(9, 0)}, Manual)
	f.must(err)
	expect(t, "entered by hand", b.Source, "manual")
	f.must(f.st.DeleteBooking(f.ctx, 1, b.ID))
}

func TestRenameTakesTheBookingsAlong(t *testing.T) {
	f := newFix(t)
	r := f.resource(&Resource{Code: "S1", CommandTagID: intp(1)})
	f.book("A1;s1;;;" + f.t0(8, 0) + ";" + f.t0(9, 0) + ";;")
	f.sent(r, true, f.when(8, 0))
	r, err := f.st.SaveResource(f.ctx, 1, r.ID, &Resource{Code: "Sala 1", CommandTagID: intp(1), Enabled: true})
	f.must(err)
	expect(t, "renamed", words(len(f.list("SALA 1")), len(f.list("S1")), r.State), "1 0 on")
}

func TestPlanAndSavings(t *testing.T) {
	f := newFix(t)
	r := f.resource(&Resource{Code: "B1", CommandTagID: intp(1), OnValue: 1, PowerKW: 20})
	f.resource(&Resource{Code: "SOLO", PowerKW: 5})
	// 08:00-09:30 (two bookings) and 14:40-15:00, 30 minutes before, 10 after.
	f.book("A1;b1;;;"+f.t0(8, 0)+";"+f.t0(9, 0)+";;", "A2;b1;;;"+f.t0(8, 45)+";"+f.t0(9, 30)+";;",
		"A3;b1;;;"+f.t0(14, 40)+";"+f.t0(15, 0)+";;", "A4;b1;;;"+f.t0(20, 0)+";"+f.t0(21, 0)+";;yes")
	s, err := f.st.GetSettings(f.ctx, 1)
	f.must(err)
	end := f.day.Add(24 * time.Hour)
	p, err := f.st.Plan(f.ctx, 1, r, &s, f.day, end, f.when(7, 45))
	f.must(err)
	if len(p.Windows) != 2 {
		t.Fatalf("windows %+v", p.Windows)
	}
	expect(t, "windows", words(p.Windows[0].Start.Sub(f.day), p.Windows[0].End.Sub(f.day), p.Windows[1].Start.Sub(f.day), p.Windows[1].End.Sub(f.day)), "7h30m0s 9h40m0s 14h10m0s 15h10m0s")
	expect(t, "at 07:45", words(p.Desired, len(p.Bookings), p.Next.Start.Equal(f.when(14, 10))), "on 4 true")
	now, err := f.st.Overview(f.ctx, 1, f.when(7, 45), 24*time.Hour)
	f.must(err)
	expect(t, "overview", words(len(now), now[0].Code, now[0].Desired, now[0].Window.End.Equal(f.when(9, 40)), now[0].Next.Start.Equal(f.when(14, 10)), now[1].Desired), "2 B1 on true true off")
	now, err = f.st.Overview(f.ctx, 1, f.when(7, 31), 0)
	f.must(err)
	expect(t, "overview for the commands", now[0].Desired, "on")
	saving := func(what, want string) {
		t.Helper()
		sv, err := f.st.SavingsOver(f.ctx, 1, f.day.Add(-24*time.Hour), f.day)
		f.must(err)
		if len(sv.Resources) != 1 {
			t.Fatalf("savings %+v", sv)
		}
		g := sv.Resources[0]
		expect(t, what, words(g.Basis, g.RunHours, g.FixedHours, g.SavedKWh, g.SavedCost, sv.Total.SavedPct), want)
	}
	// Yesterday had no booking: planned off for the 18 hours of the schedule.
	saving("planned", "plan 0 18 360 72 100")
	// Commands from 07:30 yesterday on: 2h10 and 1h of the 15h30 since.
	for _, a := range []struct {
		on   bool
		h, m int
	}{{true, 7, 30}, {false, 9, 40}, {true, 14, 10}, {false, 15, 10}} {
		f.sent(r, a.on, f.when(a.h-24, a.m))
	}
	saving("commanded", "commands 3.167 15.5 246.667 49.33 79.57")
	// The plan says how the resource was when its period begins.
	before := func(at time.Time) string {
		t.Helper()
		p, err := f.st.Plan(f.ctx, 1, r, &s, at, end, f.when(7, 45))
		f.must(err)
		return p.Before
	}
	expect(t, "before", words(before(f.when(7-24, 30)), before(f.when(8-24, 0)), before(f.day)), " on off")
}

func TestChargesAndKPIs(t *testing.T) {
	f := newFix(t)
	price := 0.5
	air := f.service(&Service{Code: "air", Name: "Aria", RatePerHour: 10})
	power := f.service(&Service{Code: "pwr", Name: "Corrente", PriceKWh: &price})
	f.resource(&Resource{Code: "B1", FixedStart: "06:00", FixedEnd: "16:00", AvailTagID: intp(4),
		Services: []ServicePoint{{ServiceID: air.ID, RunTagID: intp(2), PowerTagID: intp(3)}, {ServiceID: power.ID, PowerTagID: intp(6)}}})
	day := f.day.Add(-24 * time.Hour)
	at := func(h, m int) time.Time { return f.when(h-24, m) }
	f.book("A1;b1;Rossi;12;"+at(8, 0).Format(time.RFC3339)+";"+at(9, 0).Format(time.RFC3339)+";;",
		"A2;b1;Bianchi;8;"+at(12, 0).Format(time.RFC3339)+";"+at(14, 0).Format(time.RFC3339)+";;",
		"A3;b1;Verdi;50;"+at(15, 0).Format(time.RFC3339)+";"+at(16, 0).Format(time.RFC3339)+";;yes")
	h := func(tag int, m map[time.Time]float64) { buildingstest.History(t, f.conn, tag, m) }
	h(2, map[time.Time]float64{day: 0, at(8, 0): 1, at(9, 0): 0, at(20, 0): 1, at(20, 30): 0})
	h(3, map[time.Time]float64{day: 0, at(8, 0): 30, at(9, 0): 0, at(20, 0): 10, at(20, 30): 0})
	h(4, map[time.Time]float64{day: 1, at(12, 0): 0, at(18, 0): 1})
	h(6, map[time.Time]float64{day: 0, at(12, 0): 4, at(14, 0): 0})
	h(7, map[time.Time]float64{day: 100, at(12, 0): 160, at(23, 59): 200})
	// Read a few samples at a time: the figures are the same.
	defer func(n int) { maxSamples = n }(maxSamples)
	maxSamples = 3
	c, err := f.st.ChargesOver(f.ctx, 1, day, f.day)
	f.must(err)
	var got []string
	for _, x := range c.ByCustomer {
		for _, l := range x.Lines {
			got = append(got, words(x.Customer, l.Name, l.Hours, l.KWh, l.EnergyCost, l.TimeCost, l.Total))
		}
	}
	// Air: 0.2 €/kWh and 10 €/h; power its own price alone. The run at
	// 20:00 is nobody's.
	expect(t, "charges", strings.Join(got, "; "), "Rossi Aria 1 30 6 10 16; Bianchi Corrente 2 8 4 0 4;  Aria 0.5 5 1 5 6")
	expect(t, "total, sessions, price", words(c.Total, len(c.Sessions), c.PriceKWh, c.PriceSource), "26 3 0.2 configured")
	s, err := f.st.GetSettings(f.ctx, 1)
	f.must(err)
	s.EnergyTagID = intp(7)
	f.must(f.st.PutSettings(f.ctx, 1, &s))
	k, err := f.st.KPIsOver(f.ctx, 1, day, f.day)
	f.must(err)
	expect(t, "kpis", words(k.Bookings, k.Cancelled, k.People, *k.EnergyKWh, k.EnergySource, *k.KWhPerPerson, k.Availability["B1"], k.Utilization["B1"], *k.UtilizationMean),
		"2 1 20 100 counter 5 75 30 30")
	// A period not over yet stops at now: the service off since 20:30 does not
	// run on to its end, nor is the resource available in the days to come.
	h(2, map[time.Time]float64{f.day: 1})
	now := time.Now()
	c, err = f.st.ChargesOver(f.ctx, 1, f.day, f.day.Add(240*time.Hour))
	f.must(err)
	if ran := now.Sub(f.day).Hours(); len(c.Sessions) != 1 || c.Sessions[0].Hours < ran-0.01 || c.Sessions[0].Hours > ran+0.1 || !c.To.Equal(f.day.Add(240*time.Hour)) {
		t.Errorf("running since midnight, %.3f hours: %+v to %v", ran, c.Sessions, c.To)
	}
	c, err = f.st.ChargesOver(f.ctx, 1, f.day.Add(48*time.Hour), f.day.Add(72*time.Hour))
	f.must(err)
	expect(t, "the day after tomorrow", words(len(c.Sessions), len(c.ByCustomer), c.Total), "0 0 0")
	h(4, map[time.Time]float64{f.day.Add(-time.Minute): 0, f.day: 1})
	k, err = f.st.KPIsOver(f.ctx, 1, f.day, f.day.Add(240*time.Hour))
	f.must(err)
	expect(t, "availability so far", k.Availability["B1"], "100")
	k, err = f.st.KPIsOver(f.ctx, 1, f.day.Add(48*time.Hour), f.day.Add(72*time.Hour))
	f.must(err)
	expect(t, "availability of the future", len(k.Availability), "0")
	rival, err := f.st.ChargesOver(f.ctx, 2, day, f.day)
	f.must(err)
	expect(t, "the rival's", words(rival.Total, len(rival.Services)), "0 0")
}

// A long period is read a few days at a time, in order.
func TestStretches(t *testing.T) {
	f := newFix(t)
	from, at := f.day.Add(-12*24*time.Hour), f.day.Add(-12*24*time.Hour)
	var got []string
	f.must(f.st.stretches(f.ctx, []*int{intp(2)}, from, f.day, func(_ [][]calc.Sample, from, to time.Time) {
		if !from.Equal(at) {
			t.Errorf("from %v, want %v", from, at)
		}
		at = to
		got = append(got, words(to.Sub(from).Hours()))
	}))
	expect(t, "hours at a time", strings.Join(got, " "), "120 120 48")
	expect(t, "to the end", at.Equal(f.day), "true")
}

// The next window is of now, wherever the period asked for ends.
func TestPlanTellsTheNextWindowOfNow(t *testing.T) {
	f := newFix(t)
	r := f.resource(&Resource{Code: "SALA 1", CommandTagID: intp(1)})
	f.book("A;SALA 1;;;" + f.t0(32, 0) + ";" + f.t0(33, 0) + ";;")
	s, err := f.st.GetSettings(f.ctx, 1)
	f.must(err)
	for _, days := range []int{0, 1, -3} {
		from := f.day.Add(time.Duration(days) * 24 * time.Hour)
		p, err := f.st.Plan(f.ctx, 1, r, &s, from, from.Add(24*time.Hour), f.when(22, 30))
		f.must(err)
		if p.Next == nil || !p.Next.Start.Equal(f.when(31, 30)) {
			t.Errorf("the plan of day %+d: next %+v, want tomorrow at 07:30", days, p.Next)
		}
	}
}

// The names to choose from are each customer once, the last to book first.
func TestCustomers(t *testing.T) {
	f := newFix(t)
	f.book("A;SALA 1;Rossi;;"+f.t0(8, 0)+";;;", "B;SALA 1;Bianchi;;"+f.t0(12, 0)+";;;", "C;SALA 2;Rossi;;"+f.t0(10, 0)+";;;",
		"D;SALA 1;;;"+f.t0(13, 0)+";;;", "E;SALA 1;Verdi;;"+f.t0(60, 0)+";;;")
	_, err := f.st.SaveBooking(f.ctx, 2, Record{FExternalID: "A", FCustomer: "Rivale", FStart: f.t0(9, 0)}, "test")
	f.must(err)
	got, err := f.st.Customers(f.ctx, 1, f.day, f.day.Add(24*time.Hour), nil)
	f.must(err)
	expect(t, "customers", words(got), "[Bianchi Rossi]")
}

// The tariff of the Energia pack counts when it is in the currency of the
// module's settings.
func TestPriceInItsCurrency(t *testing.T) {
	f := newFix(t)
	db.MigrateEnergy(f.ctx, f.conn)
	if _, err := f.conn.ExecContext(f.ctx, `UPDATE organization_modules SET enabled = true WHERE org_id = 1 AND module_key = 'energy'`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.conn.ExecContext(f.ctx, `INSERT INTO energy_tariffs (org_id, name, carrier, currency, valid_from, prices)
		VALUES (1, 'Luce', 'electricity', 'CHF', '2020-01-01', '{"": 0.3}')`); err != nil {
		t.Fatal(err)
	}
	price := func() string {
		c, err := f.st.ChargesOver(f.ctx, 1, f.day.Add(-24*time.Hour), f.day)
		f.must(err)
		return words(c.PriceKWh, c.PriceSource, c.Currency)
	}
	expect(t, "francs for euros", price(), "0.2 configured EUR")
	s := DefaultSettings()
	s.Currency = "chf"
	f.must(f.st.PutSettings(f.ctx, 1, &s))
	expect(t, "francs", price(), "0.3 energy CHF")
}

// A plan of another day still says what the resource should be doing now.
func TestPlanOfAnotherDay(t *testing.T) {
	f := newFix(t)
	r := f.resource(&Resource{Code: "B1", CommandTagID: intp(1)})
	f.book("A1;b1;;;"+f.t0(8, 0)+";"+f.t0(9, 0)+";;", "A2;b1;;;"+f.t0(14, 0)+";"+f.t0(15, 0)+";;")
	s, err := f.st.GetSettings(f.ctx, 1)
	f.must(err)
	p, err := f.st.Plan(f.ctx, 1, r, &s, f.day.Add(48*time.Hour), f.day.Add(72*time.Hour), f.when(8, 30))
	f.must(err)
	if p.Next == nil {
		t.Fatalf("%+v", p)
	}
	expect(t, "at 08:30", words(p.Desired, len(p.Windows), p.Next.Start.Equal(f.when(13, 30))), "on 0 true")
}

func TestOverrideAndActions(t *testing.T) {
	f := newFix(t)
	r := f.resource(&Resource{Code: "B1", CommandTagID: intp(1)})
	past, soon := time.Now().Add(-time.Minute), time.Now().Add(time.Hour)
	_, err := f.st.SetMode(f.ctx, 1, r.ID, ModeOn, &past, "mario")
	f.refused("an override over already", err)
	_, err = f.st.SetMode(f.ctx, 1, r.ID, "boost", nil, "mario")
	f.refused("an unknown mode", err)
	_, err = f.st.SetMode(f.ctx, 2, r.ID, ModeOn, nil, "spia")
	expect(t, "the rival's override", err, ErrNotFound.Error())
	_, err = f.st.SetMode(f.ctx, 1, r.ID, ModeOn, &soon, "mario")
	f.must(err)
	f.must(f.st.EndOverrides(f.ctx, soon.Add(-time.Minute)))
	r, err = f.st.GetResource(f.ctx, 1, r.ID)
	f.must(err)
	expect(t, "before its end", r.Mode, "on")
	f.must(f.st.EndOverrides(f.ctx, soon))
	r, err = f.st.GetResource(f.ctx, 1, r.ID)
	f.must(err)
	expect(t, "at its end", words(r.Mode, r.ModeUntil == nil), "auto true")
	// The same failure at every round is one line, a new one another.
	for i, detail := range []string{"no answer", "no answer", "no answer", "refused"} {
		fresh := f.command(r, true, f.when(8, i), errors.New(detail))
		expect(t, fmt.Sprintf("failure %d is news", i), fresh, words(i == 0 || i == 3))
	}
	r, err = f.st.GetResource(f.ctx, 1, r.ID)
	f.must(err)
	expect(t, "state after failures", r.State == "", "true")
	f.sent(r, true, f.when(8, 5))
	r, err = f.st.GetResource(f.ctx, 1, r.ID)
	f.must(err)
	f.command(r, false, f.when(9, 0), errors.New("no answer"))
	acts, err := f.st.ListActions(f.ctx, 1, r.ID, f.day, f.day.Add(24*time.Hour))
	f.must(err)
	var got []string
	for _, a := range acts {
		got = append(got, words(a.Resource, a.Action, a.OK, a.Attempts, a.At.Sub(f.day)))
	}
	expect(t, "commands", strings.Join(got, "; "), "B1 on false 3 8h2m0s; B1 on false 1 8h3m0s; B1 on true 1 8h5m0s; B1 off false 1 9h0m0s")
	rival, err := f.st.ListActions(f.ctx, 2, 0, f.day, f.day.Add(24*time.Hour))
	f.must(err)
	expect(t, "the rival's", len(rival), "0")
	orgs, err := f.st.Orgs(f.ctx)
	f.must(err)
	expect(t, "organizations to command", words(orgs), "[1]")
}

// A resource keeps being told what to do when what it is told changes: a
// new value is sent, and the point it was switched on with is not left on.
func TestTheCommandInForceFollowsItsResource(t *testing.T) {
	f := newFix(t)
	r := f.resource(&Resource{Code: "B1", CommandTagID: intp(1), OnValue: 21, OffValue: 16})
	save := func(change func(*Resource)) error {
		next, err := f.st.GetResource(f.ctx, 1, r.ID)
		f.must(err)
		change(next)
		out, err := f.st.SaveResource(f.ctx, 1, r.ID, next)
		if err == nil {
			r = out
		}
		return err
	}
	f.sent(r, true, f.when(8, 0))
	f.must(save(func(r *Resource) { r.Name, r.OffValue = "Baia", 15 }))
	expect(t, "on, the off value changed", r.State, "on")
	f.must(save(func(r *Resource) { r.OnValue = 22 }))
	expect(t, "on, the on value changed: sent again", r.State == "", "true")
	f.refused("another tag while the first is on", save(func(r *Resource) { r.CommandTagID = intp(2) }))
	f.refused("no tag while the first is on", save(func(r *Resource) { r.CommandTagID = nil }))
	f.refused("deleted while it is on", f.st.DeleteResource(f.ctx, 1, r.ID))
	f.sent(r, true, f.when(8, 1))
	f.refused("another tag while it is on", save(func(r *Resource) { r.CommandTagID = intp(2) }))
	f.sent(r, false, f.when(9, 0))
	f.must(save(func(r *Resource) { r.OnValue = 23 }))
	expect(t, "off, the on value changed", r.State, "off")
	f.must(save(func(r *Resource) { r.OffValue = 14 }))
	expect(t, "off, the off value changed: sent again", r.State == "", "true")
	f.sent(r, false, f.when(9, 1))
	f.must(save(func(r *Resource) { r.OffMode = "release" }))
	expect(t, "off, now by a release: sent again", r.State == "", "true")
	f.sent(r, false, f.when(9, 2))
	f.must(save(func(r *Resource) { r.CommandTagID = intp(2) }))
	expect(t, "another tag while it is off", r.State == "", "true")
	// A resource whose commands are suspended is in the hands of who
	// suspended them: once they are back, its state is not known.
	f.sent(r, true, f.when(9, 4))
	f.must(save(func(r *Resource) { r.Enabled = false }))
	expect(t, "suspended", r.State, "on")
	f.must(save(func(r *Resource) { r.Enabled = true }))
	expect(t, "commanded again", r.State == "", "true")
	f.must(save(func(r *Resource) { r.Enabled = false }))
	f.must(save(func(r *Resource) { r.CommandTagID, r.Enabled = intp(3), true }))
	// What it was told on another tag does not hold it on this one.
	r, err := f.st.GetResource(f.ctx, 1, r.ID)
	f.must(err)
	f.command(r, true, f.when(9, 5), errors.New("not writable"))
	f.must(save(func(r *Resource) { r.CommandTagID = intp(4) }))
	f.must(f.st.DeleteResource(f.ctx, 1, r.ID))
}

// Who changes a resource while a command goes out waits for it, and a command
// decided before a change is not sent.
func TestACommandAndAChangeDoNotCross(t *testing.T) {
	f := newFix(t)
	r := f.resource(&Resource{Code: "B1", CommandTagID: intp(1)})
	f.sent(r, false, f.when(8, 0))
	r, err := f.st.GetResource(f.ctx, 1, r.ID)
	f.must(err)
	forced := make(chan error, 1)
	_, err = f.st.Command(f.ctx, 1, r, &Action{Action: ModeOn, Reason: "booking", At: f.when(9, 0)}, func() error {
		go func() {
			_, ferr := f.st.SetMode(f.ctx, 1, r.ID, ModeOff, nil, "mario")
			forced <- ferr
		}()
		select {
		case ferr := <-forced:
			t.Error("the resource changed under its command")
			forced <- ferr
		case <-time.After(200 * time.Millisecond):
		}
		return nil
	})
	f.must(err)
	f.must(<-forced)
	expect(t, "on goes out, then off by hand: off is still to be sent", f.state(r.ID), "on")
	for what, change := range map[string]func(*Resource) error{
		"the mode": func(r *Resource) error { _, err := f.st.SetMode(f.ctx, 1, r.ID, ModeOn, nil, "mario"); return err },
		"the value": func(r *Resource) error {
			next := *r
			next.OnValue = 7
			_, err := f.st.SaveResource(f.ctx, 1, r.ID, &next)
			return err
		},
		"nothing left": func(r *Resource) error { return f.st.DeleteResource(f.ctx, 1, r.ID) },
	} {
		old := f.resource(&Resource{Code: "X " + what, CommandTagID: intp(2)})
		f.must(change(old))
		a := &Action{Action: ModeOn, At: f.when(9, 0)}
		fresh, err := f.st.Command(f.ctx, 1, old, a, func() error { t.Errorf("sent after a change of %s", what); return nil })
		f.must(err)
		expect(t, "left to the next round: "+what, words(fresh, a.OK), "false false")
		_, _ = f.conn.ExecContext(f.ctx, `DELETE FROM resources WHERE id = $1`, old.ID)
	}
}

// Off by hand holds the off value even where the bookings' off gives the
// point back to its schedule, which could have it run.
func TestForcedOffHoldsTheOffValue(t *testing.T) {
	f := newFix(t)
	r := f.resource(&Resource{Code: "B1", CommandTagID: intp(1), OffMode: "release"})
	expect(t, "off for the bookings", r.Releases(), "true")
	f.sent(r, false, f.when(8, 0))
	until := time.Now().Add(time.Hour)
	r, err := f.st.SetMode(f.ctx, 1, r.ID, ModeOff, &until, "mario")
	f.must(err)
	expect(t, "forced off after a release: sent again, written", words(r.State == "", r.Releases()), "true false")
	f.sent(r, false, f.when(8, 1))
	r, err = f.st.SetMode(f.ctx, 1, r.ID, ModeOff, &until, "luigi")
	f.must(err)
	expect(t, "forced off again", r.State, "off")
	// Without the resource nobody would give the point back.
	f.refused("deleted while the point is held off", f.st.DeleteResource(f.ctx, 1, r.ID))
	moved := *r
	moved.CommandTagID = intp(3)
	_, err = f.st.SaveResource(f.ctx, 1, r.ID, &moved)
	f.refused("another tag while the point is held off", err)
	f.must(f.st.EndOverrides(f.ctx, until))
	expect(t, "the override over: released", f.state(r.ID) == "", "true")
	f.refused("deleted before the point is given back", f.st.DeleteResource(f.ctx, 1, r.ID))
	f.sent(r, false, f.when(8, 2))
	f.must(f.st.DeleteResource(f.ctx, 1, r.ID))
	w := f.resource(&Resource{Code: "B2", CommandTagID: intp(2)})
	f.sent(w, false, f.when(8, 0))
	w, err = f.st.SetMode(f.ctx, 1, w.ID, ModeOff, nil, "mario")
	f.must(err)
	expect(t, "written either way", words(w.State, w.Releases()), "off false")
}

// Two resources on one point would switch it off under each other.
func TestACommandTagIsOneResources(t *testing.T) {
	f := newFix(t)
	f.resource(&Resource{Code: "B1", CommandTagID: intp(1)})
	_, err := f.st.SaveResource(f.ctx, 1, 0, &Resource{Code: "B2", CommandTagID: intp(1)})
	f.refused("the tag of another resource", err)
	expect(t, "it says whose", strings.Contains(fmt.Sprint(err), "B1"), "true")
	f.resource(&Resource{Code: "B2"})
	f.resource(&Resource{Code: "B3"})
}

func TestReleaseIsForBACnet(t *testing.T) {
	f := newFix(t)
	if _, err := f.conn.ExecContext(f.ctx, `UPDATE gateways SET driver_type = 'MODBUS_TCP' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	_, err := f.st.SaveResource(f.ctx, 1, 0, &Resource{Code: "B1", CommandTagID: intp(1), OffMode: "release"})
	f.refused("a release on Modbus", err)
	f.resource(&Resource{Code: "B1", CommandTagID: intp(1)})
	f.resource(&Resource{Code: "B2", OffMode: "release"})
}

// answer serves one body to every request, and keeps the last one.
type answer struct {
	body string
	code int
	last *http.Request
	// cut ends the body with an error, after before.
	cut    bool
	before func()
}

func (a *answer) RoundTrip(r *http.Request) (*http.Response, error) {
	a.last = r
	var body io.Reader = strings.NewReader(a.body)
	if a.cut {
		a.before()
		body = iotest.ErrReader(io.ErrUnexpectedEOF)
	}
	return &http.Response{StatusCode: a.code, Body: io.NopCloser(body), Header: http.Header{}, Request: r}, nil
}

func TestConnectors(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	f := newFix(t)
	secret := "s3cret"
	in := &ConnectorInput{Name: "Gestionale", Kind: "rest", Secret: &secret,
		Config:  ConnectorConfig{URL: "https://bookings.example.com/v1", ItemsPath: "data", IntervalMin: 5},
		Mapping: Mapping{FExternalID: "code", FResource: "room.name", FStart: "from", FEnd: "to", FCustomer: "company"}}
	c, err := f.st.SaveConnector(f.ctx, 1, 0, in)
	f.must(err)
	expect(t, "saved", words(c.Name, c.HasSecret, c.Enabled), "Gestionale true true")
	due, err := f.st.DueConnectors(f.ctx, time.Now())
	f.must(err)
	if len(due) != 1 {
		t.Fatalf("due %+v", due)
	}
	srv := &answer{code: 200, body: `{"data":[{"code":77,"room":{"name":"sala 1"},"from":"` + f.t0(8, 0) + `","to":"` + f.t0(9, 0) + `","company":"Rossi"}]}`}
	was := feedHTTP
	feedHTTP = &http.Client{Transport: srv}
	defer func() { feedHTTP = was }()
	res, err := f.st.Pull(f.ctx, 1, &due[0])
	f.must(err)
	expect(t, "pulled", words(counts(res), srv.last.Header.Get("Authorization")), "1 0 0 0 Bearer s3cret")
	expect(t, "booking", words(f.list("")[0].ExternalID, f.list("")[0].Resource, f.list("")[0].Source), "77 SALA 1 connector:Gestionale")
	due, err = f.st.DueConnectors(f.ctx, time.Now())
	f.must(err)
	expect(t, "just run", len(due), "0")
	due, err = f.st.DueConnectors(f.ctx, time.Now().Add(4*time.Minute+45*time.Second))
	f.must(err)
	expect(t, "due at the tick nearest to its interval", len(due), "1")
	srv.code = 503
	if _, err = f.st.Pull(f.ctx, 1, c); err == nil {
		t.Error("a server that answers 503 is a failure")
	}
	c, err = f.st.GetConnector(f.ctx, 1, c.ID)
	f.must(err)
	expect(t, "told", c.LastStatus, "error: pull: the server answered 503")
	// The other end hangs up halfway, and the request is over by then.
	srv.code, srv.cut = 200, true
	gone, cancel := context.WithCancel(f.ctx)
	srv.before = cancel
	if _, err = f.st.Pull(gone, 1, c); err == nil {
		t.Error("half an answer is a failure")
	}
	c, err = f.st.GetConnector(f.ctx, 1, c.ID)
	f.must(err)
	expect(t, "told too", c.LastStatus, "error: pull: the answer was cut short")
	in.Mapping = Mapping{"voto": "x"}
	_, err = f.st.SaveConnector(f.ctx, 1, 0, in)
	f.refused("an unknown field", err)
	_, err = f.st.GetConnector(f.ctx, 2, c.ID)
	expect(t, "the rival's", err, ErrNotFound.Error())
}
