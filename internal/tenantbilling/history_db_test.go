package tenantbilling

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
)

// building is a site in Rome with one tenant, who pays the whole of a meter
// on the tag 4 (a counter) or 2 (a power).
type building struct {
	h      *historytest.DB
	sv     *Service
	t      *testing.T
	tenant *Tenant
	loc    *time.Location
}

func newBuilding(t *testing.T, now time.Time) *building {
	t.Helper()
	loc := rome(t)
	h := historytest.New(t)
	ctx := context.Background()
	db.MigrateReports(ctx, h.DB)
	db.MigrateEnergy(ctx, h.DB)
	db.MigrateAutomation(ctx, h.DB)
	db.MigrateTenantBilling(ctx, h.DB)
	h.Exec(`UPDATE organizations SET timezone = 'Europe/Rome' WHERE id = 1`)
	b := &building{h: h, sv: NewService(h.DB), t: t, loc: loc}
	b.sv.Now = func() time.Time { return now }
	var err error
	if b.tenant, err = b.sv.Store.SaveTenant(ctx, 1, &Tenant{SiteID: 1, Name: "Bar", Active: true}); err != nil {
		t.Fatal(err)
	}
	if _, err = b.sv.Store.SaveTariff(ctx, 1, &Tariff{Name: "TOU", Utility: UtilElectricity, Calendar: "it-arera-f123",
		Prices: map[string]float64{"F1": 0.3, "F2": 0.25, "F3": 0.2}, VATPct: 22}); err != nil {
		t.Fatal(err)
	}
	return b
}

// meter adds an electricity meter with a rule of its own.
func (b *building) meter(name string, tag int, mode string, rollover *float64) int {
	b.t.Helper()
	ctx := context.Background()
	var id int
	if err := b.h.QueryRowContext(ctx, `INSERT INTO energy_meters (org_id, site_id, name, kind, carrier, mode, tag_id)
		VALUES (1, 1, $1, 'sub', 'electricity', $2, NULLIF($3, 0)) RETURNING id`, name, mode, tag).Scan(&id); err != nil {
		b.t.Fatal(err)
	}
	if rollover != nil {
		if err := b.sv.Store.SaveMeterOptions(ctx, 1, &MeterOptions{MeterID: id, Utility: UtilElectricity, RolloverAt: rollover}); err != nil {
			b.t.Fatal(err)
		}
	}
	if _, err := b.sv.Store.SaveRule(ctx, 1, &Rule{SiteID: 1, Name: name, Utility: UtilElectricity, Plus: []int{id}, Method: MethodShares,
		Shares: []Share{{TenantID: b.tenant.ID, Pct: 100}}, Enabled: true}); err != nil {
		b.t.Fatal(err)
	}
	return id
}

func (b *building) statement(from, to string) *Statement {
	b.t.Helper()
	list, err := b.sv.Compute(context.Background(), 1, &ComputeRequest{SiteID: 1, From: from, To: to, Lang: "en"})
	if err != nil || len(list) != 1 {
		b.t.Fatalf("compute: %v, %d statements", err, len(list))
	}
	return &list[0]
}

func (b *building) at(day, hour, minute int) time.Time {
	return time.Date(2026, 12, day, hour, minute, 0, 0, b.loc)
}

func text(st *Statement, lang string) string {
	var s strings.Builder
	doc := Document(st, "Acme", "Torre", lang)
	for i := range doc.Blocks {
		s.WriteString(doc.Blocks[i].Text + "\n")
		for _, t := range doc.Blocks[i].Tables {
			for _, r := range t.Rows {
				for _, c := range r {
					s.WriteString(c.Text + " | ")
				}
				s.WriteString("\n")
			}
			s.WriteString(strings.Join(t.Notes, "\n") + "\n")
		}
	}
	return s.String()
}

// resetShop is a meter replaced in the middle of an hour, at 10:25 of the 22nd:
// 1 kWh a minute, read every ten, 60 at midnight of the 18th.
func resetShop(t *testing.T) (b *building, id int) {
	t.Helper()
	b = newBuilding(t, time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC))
	id = b.meter("Shop", 4, "counter", nil)
	reset := b.at(22, 10, 25)
	for x := b.at(17, 23, 0); !x.After(b.at(23, 1, 0)); x = x.Add(10 * time.Minute) {
		v := 60 + x.Sub(b.at(18, 0, 0)).Minutes()
		if x.After(reset) {
			v = x.Sub(reset).Minutes()
		}
		b.h.Put(4, x, v)
	}
	b.h.Refresh()
	return b, id
}

// The meter shows less at the end of the period than at its beginning, or a
// little more: it was replaced in between, and nobody wrote it down.
func TestAResetIsNotAShortConsumption(t *testing.T) {
	b, id := resetShop(t)
	m := b.statement("2026-12-18", "2026-12-22").Meters[0]
	// Five days of 1440 minutes, less the five between the last reading before
	// the reset and the reset itself.
	if m.MeterID != id || !near(m.Quantity, 5*1440-5) || m.Method != ConsReadings || m.Resets != 1 || m.Estimated {
		t.Fatalf("meter %+v", m)
	}
	if m.Start.Value != 60 || m.End.Value != 13*60+35 || len(m.Drops) != 1 || m.Drops[0].From != 60+4*1440+10*60+20 || m.Drops[0].To != 5 {
		t.Errorf("registers %+v to %+v, drops %+v", m.Start, m.End, m.Drops)
	}
	// 18 December is a Friday: F1 is 11 hours of three of the five days, with
	// the reset in one of them.
	if !near(m.ByBand["F1"], 3*11*60-5) {
		t.Errorf("bands %+v", m.ByBand)
	}
}

func TestAResetIsWrittenOnTheInvoice(t *testing.T) {
	b, _ := resetShop(t)
	st := b.statement("2026-12-18", "2026-12-22")
	var billed float64
	for _, l := range st.Lines {
		billed += l.Quantity
		if l.Kind == LineEnergy && l.Note != "Shop: the meter was replaced or reset in the period" {
			t.Errorf("line %+v", l)
		}
	}
	if !near(billed, 5*1440-5) {
		t.Errorf("billed %v", billed)
	}
	if r := Document(st, "Acme", "Torre", "it").Blocks[1].Tables[0].Rows[0]; r[2].Num == nil || r[4].Num == nil || r[2].Text != "60,000" {
		t.Errorf("the registers are not numbers, which are never cut: %+v", r)
	}
	if s := text(st, "it"); !strings.Contains(s, "the meter was replaced or reset") || !strings.Contains(s, "22/12/2026 10:30") {
		t.Errorf("the document does not say it:\n%s", s)
	}
	var csv strings.Builder
	if err := WriteCSV(&csv, []Statement{*st}); err != nil || !strings.Contains(csv.String(), "replaced or reset") {
		t.Errorf("csv: %v\n%s", err, csv.String())
	}
}

// Two rules can read the same meter: the export says it once.
func TestNotesOfTheExport(t *testing.T) {
	st := Statement{Lines: []Line{{Note: "main: replaced; cold room: data for 40.0 % of the time"}, {}, {Note: "cold room: data for 40.0 % of the time"}}}
	if got, want := lineNotes(&st), "main: replaced; cold room: data for 40.0 % of the time"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// Written down, a replacement says what the old meter counted after its last
// reading, and is not told twice.
func TestAResetSomebodyWroteDown(t *testing.T) {
	b, id := resetShop(t)
	for _, r := range []ManualReading{{MeterID: id, At: b.at(22, 10, 0), Kind: ReadingReplaceOld, Value: 60 + 4*1440 + 10*60 + 25},
		{MeterID: id, At: b.at(22, 10, 0), Kind: ReadingReplaceNew, Value: 0}} {
		if _, err := b.sv.Store.AddReading(context.Background(), 1, &r); err != nil {
			t.Fatal(err)
		}
	}
	m := b.statement("2026-12-18", "2026-12-22").Meters[0]
	if !near(m.Quantity, 5*1440) || m.Resets != 0 || len(m.Replacements) != 1 || len(m.Drops) != 0 {
		t.Errorf("%+v", m)
	}
}

// The ends of the period read by hand, and the counter back to zero twice in
// between: at the end of its five digits, and when it was replaced.
func TestHandReadingsAroundDrops(t *testing.T) {
	b := newBuilding(t, time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC))
	roll := 100_000.0
	id := b.meter("Shop", 4, "counter", &roll)
	ctx := context.Background()
	for _, r := range []ManualReading{{MeterID: id, At: b.at(14, 8, 0), Value: 99_000}, {MeterID: id, At: b.at(19, 8, 0), Value: 700}} {
		if _, err := b.sv.Store.AddReading(ctx, 1, &r); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []struct {
		day int
		v   float64
	}{{13, 98_800}, {14, 99_100}, {15, 99_900}, {16, 300}, {17, 1_300}, {18, 200}, {19, 600}, {20, 1_100}} {
		b.h.Put(4, b.at(r.day, 12, 0), r.v)
	}
	b.h.Refresh()
	m := b.statement("2026-12-14", "2026-12-18").Meters[0]
	// 1000 to the end of the register, 1300 to the last reading before the
	// replacement, 700 from there.
	if !near(m.Quantity, 1000+1300+700) || m.Rollovers != 1 || m.Resets != 1 || m.Estimated || m.Coverage != nil {
		t.Errorf("%+v", m)
	}
	if m.Start.Source != SourceManual || m.End.Source != SourceManual {
		t.Errorf("ends %+v %+v", m.Start, m.End)
	}
	if !strings.Contains(m.Note, "rolled over on 16/12/2026") || !strings.Contains(m.Note, "replaced or reset on 18/12/2026") {
		t.Errorf("note %q", m.Note)
	}
	// Without the history nobody knows when it was: said, and marked.
	b.h.Exec(`UPDATE energy_meters SET tag_id = NULL`)
	m = b.statement("2026-12-14", "2026-12-18").Meters[0]
	if !near(m.Quantity, 1700) || m.Rollovers != 1 {
		t.Errorf("by hand alone: %+v", m)
	}
	b.h.Exec(`UPDATE tenant_meters SET rollover_at = NULL`)
	if m = b.statement("2026-12-14", "2026-12-18").Meters[0]; !near(m.Quantity, 700) || !m.Estimated || !strings.Contains(m.Note, "not known") {
		t.Errorf("by hand alone, reset: %+v", m)
	}
}

// 24 kWh a day in November; the shop opens in December and uses 240 a day, and
// its gateway dies on the 11th at midnight. The ten days read are billed as
// they were read, by band too, and the five that follow at the average.
func TestReadingsBeforeAGatewayDied(t *testing.T) {
	b := newBuilding(t, time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC))
	b.meter("Shop", 4, "counter", nil)
	v := 1000.0
	for x := b.at(-30, 0, 0); !x.After(b.at(11, 0, 0)); x = x.Add(time.Hour) {
		b.h.Put(4, x, v)
		if v++; !x.Before(b.at(1, 0, 0)) {
			v += 9
		}
	}
	b.h.Refresh()
	st := b.statement("2026-12-01", "2026-12-15")
	m := st.Meters[0]
	// 2400 read; 720 in the 30 days before.
	rest := (2400.0 + 720) / 40 * 5
	if !near(m.Quantity, 2400+rest) || m.Method != ConsEstimate || !m.Estimated || !m.End.At.Equal(b.at(11, 0, 0)) {
		t.Fatalf("%+v", m)
	}
	if !strings.Contains(m.Note, "read up to 11/12/2026 00:00") || !strings.Contains(m.Note, "40 days") || m.Coverage != nil {
		t.Errorf("note %q", m.Note)
	}
	// F1 is 11 hours of seven of the ten days read (the 8th is a holiday), and
	// of three of the five that follow.
	if !near(m.ByBand["F1"], 7*110+rest*3*11/120) {
		t.Errorf("bands %+v", m.ByBand)
	}

	// With nothing to estimate from the rest is not counted, and it is said.
	b.h.Exec(`DELETE FROM tag_history WHERE time < $1`, b.at(8, 0, 0))
	b.h.Refresh()
	m = b.statement("2026-12-08", "2026-12-15").Meters[0]
	if !near(m.Quantity, 720) || !m.Estimated || m.Coverage == nil || !near(*m.Coverage, 0.375) || !strings.Contains(m.Note, "counted up to there") {
		t.Errorf("%+v", m)
	}
}

// Read every eight hours, at 6, 14 and 22: the registers at midnight and the
// split by band are between two readings.
func TestMeterReadEveryEightHours(t *testing.T) {
	b := newBuilding(t, time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC))
	b.meter("Shop", 4, "counter", nil)
	// 10 kWh an hour.
	for x := b.at(20, 22, 0); !x.After(b.at(22, 6, 0)); x = x.Add(8 * time.Hour) {
		b.h.Put(4, x, 1000+10*x.Sub(b.at(21, 0, 0)).Hours())
	}
	b.h.Refresh()
	m := b.statement("2026-12-21", "2026-12-21").Meters[0]
	if !near(m.Quantity, 240) || m.Start.Value != 1000 || m.End.Value != 1240 || m.Estimated || m.Note != "" {
		t.Errorf("%+v", m)
	}
	if !near(m.ByBand["F1"], 110) || !near(m.ByBand["F2"], 50) || !near(m.ByBand["F3"], 80) || m.BandSource != BandsInterval {
		t.Errorf("bands %+v from %s", m.ByBand, m.BandSource)
	}
}

// A power held since the evening before, and the gateway away for six hours:
// what is not known is not billed, and the line says so.
func TestPowerWithAHole(t *testing.T) {
	b := newBuilding(t, time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC))
	b.meter("Chiller", 2, "power", nil)
	b.h.Put(2, b.at(20, 19, 0), 10)
	b.h.Bad(2, b.at(21, 12, 0))
	b.h.Put(2, b.at(21, 18, 0), 10)
	b.h.Refresh()
	st := b.statement("2026-12-21", "2026-12-21")
	m := st.Meters[0]
	if !near(m.Quantity, 180) || m.Method != ConsIntegral || m.Coverage == nil || !near(*m.Coverage, 0.75) {
		t.Fatalf("%+v", m)
	}
	if n := st.Lines[0].Note; n != "Chiller: data for 75.0 % of the time" {
		t.Errorf("line note %q", n)
	}
	if !strings.Contains(strings.Join(st.Warnings, "\n"), "Chiller: data for 75.0 % of the period") {
		t.Errorf("warnings %q", st.Warnings)
	}
	if !strings.Contains(text(st, "en"), "the rest is not counted") {
		t.Error("the document does not say it")
	}

	// Nothing known at all is not a zero.
	st = b.statement("2026-12-10", "2026-12-11")
	if m := st.Meters[0]; m.Method != ConsMissing || !strings.Contains(text(st, "en"), "DATA MISSING") || !strings.Contains(text(st, "en"), " — | kWh") {
		t.Errorf("%+v\n%s", m, text(st, "en"))
	}
}

// A period that goes on after now counts what there is, and one of which
// nothing is known yet has no number that cannot be written.
func TestPeriodNotOver(t *testing.T) {
	now := time.Date(2026, 12, 16, 11, 0, 0, 0, time.UTC) // noon
	b := newBuilding(t, now)
	b.meter("Shop", 4, "counter", nil)
	b.meter("Chiller", 2, "power", nil)
	for x := b.at(14, 0, 0); !x.After(now); x = x.Add(time.Hour) {
		b.h.Put(4, x, x.Sub(b.at(14, 0, 0)).Hours())
	}
	b.h.Put(2, b.at(14, 0, 0), 5)
	b.h.Refresh()
	st := b.statement("2026-12-15", "2026-12-31")
	for _, m := range st.Meters {
		want := 36.0
		if m.Name == "Chiller" {
			want = 5 * 36
		}
		if !near(m.Quantity, want) || m.Coverage == nil || !near(*m.Coverage, 1) || m.Estimated {
			t.Errorf("%s: %+v", m.Name, m)
		}
	}
	if !strings.Contains(strings.Join(st.Warnings, "\n"), "up to 16/12/2026 12:00") {
		t.Errorf("warnings %q", st.Warnings)
	}
	for _, m := range b.statement("2027-01-01", "2027-01-31").Meters {
		if math.IsNaN(m.Quantity) || m.Quantity != 0 {
			t.Errorf("a period to come: %+v", m)
		}
	}
}
