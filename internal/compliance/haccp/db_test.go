package haccp

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/compliancetest"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// A cold room above its limit: a record when it crosses, a deviation once
// the delay has passed, an alarm raised; the corrective action recorded;
// back within the limit the alarm clears and the deviation closes; the
// HACCP log lists it all.
func TestColdRoomDeviation(t *testing.T) { //nolint:gocyclo // one scenario, checked step by step
	db := compliancetest.Open(t, compliancetest.Options{})
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	value := 3.0
	var raised, cleared []int
	st := &Store{DB: db, Now: func() time.Time { return now }, Hooks: Hooks{
		Current: func(int) (float64, time.Time, bool) { return value, now, true },
		Raise: func(_ context.Context, c *CCP, d *Deviation, v float64) (int, error) {
			raised = append(raised, d.CCPID)
			return 500 + len(raised), nil
		},
		Clear: func(_ context.Context, c *CCP, id int, v float64) { cleared = append(cleared, id) },
	}}
	tag := 1
	c := &CCP{Name: "Cella 1", Kind: "cold_room", TagID: &tag, LimitMax: f(4), IntervalMinutes: 15, DeviationDelayS: 60, Enabled: true}
	if err := st.SaveCCP(ctx, 1, c, "qa"); err != nil {
		t.Fatal(err)
	}
	other := 4
	if err := st.SaveCCP(ctx, 1, &CCP{Name: "x", TagID: &other, LimitMax: f(4)}, "qa"); err == nil {
		t.Fatal("another organization's tag")
	}
	step := func(d time.Duration, v float64) {
		t.Helper()
		now, value = now.Add(d), v
		if err := st.Tick(ctx, nil); err != nil {
			t.Fatal(err)
		}
	}
	step(0, 3)           // first record
	step(time.Minute, 3) // not due
	step(time.Minute, 6) // crosses: a record, excursion starts
	step(30*time.Second, 7)
	if len(raised) != 0 {
		t.Fatal("deviation before the delay")
	}
	step(40*time.Second, 8) // 70 s out: deviation and alarm
	if len(raised) != 1 {
		t.Fatalf("raised %v", raised)
	}
	recs, _ := st.Records(ctx, 1, &RecordFilter{})
	if len(recs) != 2 || recs[0].Within || !recs[1].Within {
		t.Fatalf("records %+v", recs)
	}
	stat, _ := st.Status(ctx, 1)
	if stat[0].State != "deviation" || stat[0].ActionsRequired != 1 {
		t.Fatalf("status %+v", stat[0])
	}
	devs, _ := st.Deviations(ctx, 1, &DeviationFilter{Status: "pending"})
	if len(devs) != 1 || devs[0].PeakValue != 8 || devs[0].AlarmEventID == nil || *devs[0].AlarmEventID != 501 {
		t.Fatalf("deviation %+v", devs)
	}
	d := &devs[0]
	in := &ActionInput{ActionTaken: "Porta della cella chiusa, prodotto spostato in cella 2", ProductDisposition: "held", DispositionNote: "in attesa di analisi"}
	if err := in.Validate(); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RecordAction(ctx, 1, d, in, "bob", "Bob Bianchi", nil); err != nil {
		t.Fatal(err)
	}
	if d, _ = st.GetDeviation(ctx, 1, d.ID); d.Status != "action_recorded" {
		t.Fatalf("an action while still out: %s", d.Status)
	}
	if _, err := st.GetDeviation(ctx, 2, d.ID); err == nil {
		t.Fatal("another organization reads our deviation")
	}
	step(time.Minute, 9)   // peak follows
	step(time.Minute, 3.5) // back within: record, alarm cleared, deviation closed
	if len(cleared) != 1 || cleared[0] != 501 {
		t.Fatalf("cleared %v", cleared)
	}
	if d, _ = st.GetDeviation(ctx, 1, d.ID); d.Status != "closed" || d.EndedAt == nil || d.PeakValue != 9 || len(d.Actions) != 1 {
		t.Fatalf("closed %+v", d)
	}
	// Records are never changed.
	if _, err := db.ExecContext(ctx, `UPDATE haccp_records SET value = 2`); err == nil {
		t.Fatal("a HACCP record changed")
	}

	// A manual reading out of the limits opens a deviation at once.
	manual := &CCP{Name: "Abbattitore", Kind: "blast_chiller", LimitMax: f(3), IntervalMinutes: 240, Enabled: true}
	if err := st.SaveCCP(ctx, 1, manual, "qa"); err != nil {
		t.Fatal(err)
	}
	_, dev, err := st.ManualReading(ctx, 1, manual.ID, 5.2, "bob", "sonda")
	if err != nil || dev == nil || dev.Source != "manual" || dev.AlarmEventID != nil {
		t.Fatalf("manual deviation %+v %v", dev, err)
	}

	// The log, through the report engine's section.
	b, err := renderLog(ctx, &reports.SectionEnv{DB: db, OrgID: 1, From: now.Add(-time.Hour), To: now.Add(time.Hour), Zone: time.UTC, Language: "it"},
		&reports.Section{Type: SectionLog})
	if err != nil {
		t.Fatal(err)
	}
	var all strings.Builder
	for _, tb := range b.Tables {
		for _, r := range tb.Rows {
			for _, c := range r {
				all.WriteString(c.Text + "|")
			}
		}
	}
	s := all.String() + b.Text
	for _, want := range []string{"Cella 1", "NON CONFORME", "Porta della cella chiusa", "trattenuto", "Bob Bianchi", "chiusa", "AZIONE CORRETTIVA RICHIESTA", "Abbattitore"} {
		if !strings.Contains(s, want) {
			t.Errorf("the log misses %q", want)
		}
	}
	doc := &reports.Document{Title: "Registro HACCP", Language: "it", GeneratedAt: now, Blocks: []reports.Block{b}}
	if pdf, err := reports.RenderPDF(doc); err != nil || len(pdf) < 1000 {
		t.Fatalf("PDF: %d bytes, %v", len(pdf), err)
	}
	// Switched off, the section says so.
	compliancetest.Exec(t, db, `INSERT INTO organization_modules VALUES (1, 'haccp', false)`)
	b, _ = renderLog(ctx, &reports.SectionEnv{DB: db, OrgID: 1, From: now, To: now.Add(time.Hour), Zone: time.UTC, Language: "it"}, &reports.Section{Type: SectionLog})
	if !strings.Contains(b.Text, "spento") {
		t.Fatalf("module off: %q", b.Text)
	}
}
