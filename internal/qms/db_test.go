package qms

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/mes"
	"github.com/ralph/industrial-edge-middleware/internal/qms/qmstest"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// The life of non-conformities against Postgres: an NC naming a lot puts
// it in quarantine and the lot's own hook opens no second one; SPC signals
// and failed samples open one NC per cause with occurrences; a disposition
// that does not add up is refused, an approved one moves the lot (scrap
// leaves it, rework holds it until the NC closes, a lot scrapped whole is
// scrapped); the two-person rule; a CAPA from two NCs through its 8D steps
// to the 8D report; the KPIs and the Pareto; overdue reminders and the
// escalation, once each; another organization reaches none of it.

type fixture struct {
	t        *testing.T
	ctx      context.Context
	db       *sql.DB
	st       *Store
	lots     *mes.Store
	notified []string
	changes  []string
}

var (
	manager = Actor{Name: "alice", UserID: 1, Manager: true, CF: customfields.SystemActor}
	bob     = Actor{Name: "bob", UserID: 2, CF: customfields.Actor{Role: customfields.RoleUser}}
	carla   = Actor{Name: "carla", UserID: 3, Manager: true, CF: customfields.SystemActor}
)

func newFixture(t *testing.T) *fixture {
	f := &fixture{t: t, ctx: context.Background(), db: qmstest.Open(t)}
	f.lots = &mes.Store{DB: f.db}
	f.st = &Store{DB: f.db, Lots: f.lots,
		Notify: func(_ context.Context, org int, users []int, subject, _, _ string) {
			f.notified = append(f.notified, fmt.Sprintf("%d:%v:%s", org, users, subject))
		},
		Changed: func(org int, n *NC, ev, _ string) { f.changes = append(f.changes, ev+":"+n.Status) }}
	// The lot's hook, as core-api wires it.
	f.lots.Hooks.LotStatusChanged = func(ctx context.Context, org int, l *mes.Lot, prev string) {
		if _, err := f.st.OnLotStatus(ctx, org, &LotInfo{ID: l.ID, Code: l.Code, Item: l.Item, Supplier: l.Supplier, Qty: l.Quantity,
			UOM: l.UOM, Status: l.Status, Previous: prev}); err != nil {
			t.Errorf("lot hook: %v", err)
		}
	}
	return f
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func expect(t *testing.T, what string, got interface{}, want string) {
	t.Helper()
	if s := fmt.Sprint(got); s != want {
		t.Errorf("%s: %s, want %s", what, s, want)
	}
}

func sp(s string) *string   { return &s }
func fp(v float64) *float64 { return &v }
func ip(v int) *int         { return &v }
func i64(v int64) *int64    { return &v }

func (f *fixture) lot(code string, qty float64) *mes.Lot {
	f.t.Helper()
	l, err := f.lots.SaveLot(f.ctx, 1, 0, &mes.Lot{Code: code, Item: "ART-7", Quantity: qty, UOM: "pz", Supplier: "Fonderia Sud"})
	must(f.t, err)
	return l
}

func (f *fixture) countNC(where string, args ...interface{}) int {
	var n int
	must(f.t, f.db.QueryRowContext(f.ctx, `SELECT count(*) FROM quality_nc WHERE `+where, args...).Scan(&n))
	return n
}

func TestNonConformities(t *testing.T) {
	f := newFixture(t)
	ctx, st := f.ctx, f.st
	n, err := st.SeedDefects(ctx, 1)
	must(t, err)
	expect(t, "seeded defects", n > 5, "true")
	n2, _ := st.SeedDefects(ctx, 1)
	expect(t, "seed is idempotent", n2, "0")

	// An operator reports an NC on a lot: the lot goes to quarantine and its
	// hook does not open a second NC.
	l := f.lot("L-100", 100)
	nc, err := st.CreateNC(ctx, 1, &NCInput{Title: sp("Bave sui pezzi"), LotID: &l.ID, QtyAffected: fp(20), UnitCost: fp(2.5),
		Defects: []DefectQty{{Code: "BAV", Qty: 12}, {Code: "DIM", Qty: 8}}}, bob)
	must(t, err)
	expect(t, "number", strings.HasPrefix(nc.Number, fmt.Sprintf("NC-%d-", time.Now().Year())), "true")
	expect(t, "article and supplier from the lot", nc.Article+"/"+nc.Supplier, "ART-7/Fonderia Sud")
	expect(t, "due from the severity", nc.DueAt != nil && nc.DueAt.Sub(nc.CreatedAt) > 13*24*time.Hour, "true")
	l2, _ := f.lots.GetLot(ctx, 1, l.ID)
	expect(t, "lot in quarantine", l2.Status, "quarantine")
	expect(t, "one NC on the lot", f.countNC("lot_id = $1", l.ID), "1")
	expect(t, "defects", len(nc.Defects), "2")

	// A lot put in quarantine by hand opens its NC, once.
	l3 := f.lot("L-200", 50)
	l3.Status = "quarantine"
	_, err = f.lots.SaveLot(ctx, 1, l3.ID, l3)
	must(t, err)
	expect(t, "NC of the quarantined lot", f.countNC("lot_id = $1 AND source = 'lot_quarantine'", l3.ID), "1")
	again, err := st.OnLotStatus(ctx, 1, &LotInfo{ID: l3.ID, Code: l3.Code, Status: "quarantine", Previous: "available"})
	must(t, err)
	expect(t, "the same NC again", f.countNC("lot_id = $1", l3.ID), "1")
	expect(t, "answers the open one", again.LotID != nil && *again.LotID == l3.ID, "true")

	// SPC: one NC per characteristic out of control, occurrences counted;
	// a sample out of specification opens its own.
	char := f.characteristic()
	usl := 10.5
	for i := 0; i < 2; i++ {
		_, err = st.OnSample(ctx, 1, &SampleInfo{CharacteristicID: char, Characteristic: "Diametro", AssetID: ip(1), SampleID: int64(100 + i),
			Violations: []int{1}, Rules: []string{"1 beyond 3σ"}, Values: []float64{10.2, 10.9}, USL: &usl})
		must(t, err)
	}
	expect(t, "one SPC NC", f.countNC("source = 'spc'"), "1")
	expect(t, "one failed-sample NC", f.countNC("source = 'sample_failed'"), "1")
	var occ int
	must(t, f.db.QueryRowContext(ctx, `SELECT occurrences FROM quality_nc WHERE source = 'spc'`).Scan(&occ))
	expect(t, "occurrences", occ, "2")
	spcNC, _ := st.ListNC(ctx, 1, &NCFilter{Source: SourceSPC})
	expect(t, "the SPC NC is on the machine", spcNC[0].AssetID != nil && *spcNC[0].AssetID == 1, "true")

	// Disposition: the lines must add up to the quantity affected.
	_, err = st.ProposeDisposition(ctx, 1, nc.ID, &DispositionInput{Lines: []Line{{Decision: DecScrap, Qty: 10}}}, manager)
	expect(t, "lines not adding up", IsValidation(err), "true")
	_, err = st.ProposeDisposition(ctx, 1, nc.ID, &DispositionInput{Lines: []Line{{Decision: DecScrap, Qty: 15}, {Decision: DecRework, Qty: 5, Cost: 40}}}, bob)
	expect(t, "an operator who is not the owner cannot propose", errors.Is(err, ErrForbidden), "true")
	nc, err = st.ProposeDisposition(ctx, 1, nc.ID, &DispositionInput{Lines: []Line{{Decision: DecScrap, Qty: 15}, {Decision: DecRework, Qty: 5, Cost: 40}}}, manager)
	must(t, err)
	expect(t, "state", nc.Status, StatusDisposition)
	expect(t, "scrap cost from the unit cost", nc.Cost.Scrap, "37.5")
	must(t, st.PutSettings(ctx, 1, &Settings{AutoSPC: true, AutoSampleFailed: true, AutoLotQuarantine: true, QuarantineOnOpen: true,
		AutoSeverity: "major", DueDays: map[string]int{"major": 14}, EscalateAfterDays: 2, TwoPerson: true, EffectivenessDays: 0,
		Currency: "EUR", AttachmentMaxKB: 64}))
	_, err = st.Act(ctx, 1, nc.ID, &ActInput{Action: ActApprove}, manager)
	var ce *ConflictError
	expect(t, "two-person rule", errors.As(err, &ce), "true")
	_, err = st.Act(ctx, 1, nc.ID, &ActInput{Action: ActApprove}, bob)
	expect(t, "an operator cannot approve", errors.Is(err, ErrForbidden), "true")
	nc, err = st.Act(ctx, 1, nc.ID, &ActInput{Action: ActApprove, SignatureID: i64(7)}, carla)
	must(t, err)
	l2, _ = f.lots.GetLot(ctx, 1, l.ID)
	expect(t, "scrap left the lot, rework holds it", fmt.Sprint(l2.Quantity, " ", l2.Status), "85 quarantine")
	expect(t, "the effect recorded", nc.LotEffect != nil && nc.LotEffect.Held && nc.LotEffect.Scrapped == 15, "true")
	expect(t, "the signature kept", nc.ApprovalSigID != nil && *nc.ApprovalSigID == 7, "true")
	nc, err = st.Act(ctx, 1, nc.ID, &ActInput{Action: ActClose}, manager)
	must(t, err)
	l2, _ = f.lots.GetLot(ctx, 1, l.ID)
	expect(t, "closed: the lot released", l2.Status, "released")
	expect(t, "history", len(nc.Events) >= 4, "true")

	// A lot scrapped whole.
	full, _ := st.ListNC(ctx, 1, &NCFilter{LotID: l3.ID})
	_, err = st.ProposeDisposition(ctx, 1, full[0].ID, &DispositionInput{Lines: []Line{{Decision: DecScrap, Qty: 50}}}, manager)
	must(t, err)
	_, err = st.Act(ctx, 1, full[0].ID, &ActInput{Action: ActApprove}, carla)
	must(t, err)
	l4, _ := f.lots.GetLot(ctx, 1, l3.ID)
	expect(t, "a lot scrapped whole", fmt.Sprint(l4.Quantity, " ", l4.Status), "0 scrapped")

	// Close without disposition: only when nothing physical is affected.
	_, err = st.Act(ctx, 1, spcNC[0].ID, &ActInput{Action: ActClose}, manager)
	expect(t, "an SPC signal without quantity closes after investigation", err, "<nil>")
	failed, _ := st.ListNC(ctx, 1, &NCFilter{Source: SourceSampleFailed})
	_, err = st.Act(ctx, 1, failed[0].ID, &ActInput{Action: ActClose}, manager)
	expect(t, "a failed sample with a quantity needs a disposition", IsValidation(err), "true")
	_, err = st.Act(ctx, 1, failed[0].ID, &ActInput{Action: ActCancel}, manager)
	expect(t, "cancel needs a reason", IsValidation(err), "true")

	// A new SPC signal after the NC closed opens a new one.
	_, err = st.OnSample(ctx, 1, &SampleInfo{CharacteristicID: char, Characteristic: "Diametro", SampleID: 200, Violations: []int{2}})
	must(t, err)
	expect(t, "a new SPC NC after the first closed", f.countNC("source = 'spc'"), "2")

	f.capa(nc.ID, failed[0].ID)
	f.kpis()
	f.overdue(failed[0].ID)
	f.isolation(nc.ID, l.ID)
	expect(t, "namespace events", len(f.changes) > 5, "true")
}

// TestReworkOfALotOfUnknownQuantity: a lot nobody gave a quantity to is held
// for its rework and released when the NC closes, as any other.
func TestReworkOfALotOfUnknownQuantity(t *testing.T) {
	f := newFixture(t)
	ctx, st := f.ctx, f.st
	unknown := f.lot("L-300", 0)
	held, err := st.CreateNC(ctx, 1, &NCInput{Title: sp("Fuori quota"), LotID: &unknown.ID, QtyAffected: fp(5)}, bob)
	must(t, err)
	_, err = st.ProposeDisposition(ctx, 1, held.ID, &DispositionInput{Lines: []Line{{Decision: DecRework, Qty: 5}}}, manager)
	must(t, err)
	_, err = st.Act(ctx, 1, held.ID, &ActInput{Action: ActApprove}, carla)
	must(t, err)
	l5, _ := f.lots.GetLot(ctx, 1, unknown.ID)
	expect(t, "held", fmt.Sprint(l5.Quantity, " ", l5.Status), "0 quarantine")
	_, err = st.Act(ctx, 1, held.ID, &ActInput{Action: ActClose}, manager)
	must(t, err)
	l5, _ = f.lots.GetLot(ctx, 1, unknown.ID)
	expect(t, "reworked", l5.Status, "released")
}

// Two non-conformities on one lot: scrapped whole by the first, it is not
// back with the second's rework.
func TestScrappedLotStaysScrapped(t *testing.T) {
	f := newFixture(t)
	ctx, st := f.ctx, f.st
	l := f.lot("L-400", 100)
	open := func(title string, qty float64) *NC {
		n, err := st.CreateNC(ctx, 1, &NCInput{Title: &title, LotID: &l.ID, QtyAffected: &qty}, bob)
		must(t, err)
		return n
	}
	first, second := open("Cricche", 100), open("Bave", 5)
	for _, c := range []struct {
		nc   int64
		line Line
	}{{first.ID, Line{Decision: DecScrap, Qty: 100}}, {second.ID, Line{Decision: DecRework, Qty: 5}}} {
		_, err := st.ProposeDisposition(ctx, 1, c.nc, &DispositionInput{Lines: []Line{c.line}}, manager)
		must(t, err)
		for _, a := range []string{ActApprove, ActClose} {
			_, err = st.Act(ctx, 1, c.nc, &ActInput{Action: a}, carla)
			must(t, err)
			now, _ := f.lots.GetLot(ctx, 1, l.ID)
			expect(t, "after "+a+" of "+c.line.Decision, fmt.Sprint(now.Quantity, " ", now.Status), "0 scrapped")
		}
	}
}

// Pieces made into a lot while quality moves it are not lost.
func TestLotFilledWhileQualityMovesIt(t *testing.T) {
	f := newFixture(t)
	ctx, st := f.ctx, f.st
	l := f.lot("L-500", 100)
	meanwhile := func(move func() error) {
		t.Helper()
		tx, err := f.db.BeginTx(ctx, nil)
		must(t, err)
		defer func() { _ = tx.Rollback() }()
		_, err = tx.ExecContext(ctx, `UPDATE lots SET quantity = quantity + 50 WHERE id = $1`, l.ID)
		must(t, err)
		done := make(chan error, 1)
		go func() { done <- move() }()
		time.Sleep(300 * time.Millisecond)
		must(t, tx.Commit())
		must(t, <-done)
	}
	is := func(want string) {
		t.Helper()
		now, err := f.lots.GetLot(ctx, 1, l.ID)
		must(t, err)
		expect(t, "the lot", fmt.Sprint(now.Quantity, " ", now.Status), want)
	}
	var nc *NC
	meanwhile(func() (err error) {
		nc, err = st.CreateNC(ctx, 1, &NCInput{Title: sp("Bave"), LotID: &l.ID, QtyAffected: fp(15)}, bob)
		return err
	})
	is("150 quarantine")
	_, err := st.ProposeDisposition(ctx, 1, nc.ID, &DispositionInput{Lines: []Line{{Decision: DecScrap, Qty: 10}, {Decision: DecRework, Qty: 5}}}, manager)
	must(t, err)
	act := func(action string) func() error {
		return func() error {
			_, aerr := st.Act(ctx, 1, nc.ID, &ActInput{Action: action}, carla)
			return aerr
		}
	}
	meanwhile(act(ActApprove))
	is("190 quarantine")
	meanwhile(act(ActClose))
	is("240 released")
}

// What is approved is approved once, as it was read: of two approvals that
// arrive together one moves the lot, and a disposition proposed again (or a
// cancelled NC) meanwhile is not what was approved.
func TestADispositionIsApprovedOnce(t *testing.T) {
	f := newFixture(t)
	ctx, st := f.ctx, f.st
	approve := func(id int64) error {
		_, err := st.Act(ctx, 1, id, &ActInput{Action: ActApprove}, carla)
		return err
	}
	propose := func(id int64, scrap float64) error {
		_, err := st.ProposeDisposition(ctx, 1, id, &DispositionInput{Lines: []Line{{Decision: DecScrap, Qty: scrap},
			{Decision: DecRework, Qty: 30 - scrap}}}, manager)
		return err
	}
	for i, c := range []struct {
		name      string
		meanwhile func(id int64) error
		lot, nc   string
	}{
		{"two approvals", approve, "80 quarantine", "approved"},
		{"proposed again", func(id int64) error { return propose(id, 25) }, "100 quarantine", "disposition"},
		{"cancelled", func(id int64) error {
			_, err := st.Act(ctx, 1, id, &ActInput{Action: ActCancel, Note: "doppia"}, carla)
			return err
		}, "100 quarantine", "cancelled"},
	} {
		l := f.lot(fmt.Sprint("L-60", i), 100)
		n, err := st.CreateNC(ctx, 1, &NCInput{Title: sp("Bave"), LotID: &l.ID, QtyAffected: fp(30)}, bob)
		must(t, err)
		must(t, propose(n.ID, 20))
		// A movement being recorded holds the lot: the approval waits there.
		tx, err := f.db.BeginTx(ctx, nil)
		must(t, err)
		_, err = tx.ExecContext(ctx, `SELECT 1 FROM lots WHERE id = $1 FOR UPDATE`, l.ID)
		must(t, err)
		done := make(chan error, 2)
		go func() { done <- approve(n.ID) }()
		time.Sleep(200 * time.Millisecond)
		go func() { done <- c.meanwhile(n.ID) }()
		time.Sleep(200 * time.Millisecond)
		must(t, tx.Rollback())
		refused := 0
		for range 2 {
			var conflict *ConflictError
			if err = <-done; errors.As(err, &conflict) {
				refused++
			} else {
				must(t, err)
			}
		}
		now, err := f.lots.GetLot(ctx, 1, l.ID)
		must(t, err)
		n, err = st.GetNC(ctx, 1, n.ID)
		must(t, err)
		expect(t, c.name, fmt.Sprint(refused, " refused, lot ", now.Quantity, " ", now.Status, ", NC ", n.Status),
			"1 refused, lot "+c.lot+", NC "+c.nc)
	}
}

func (f *fixture) characteristic() int {
	var id int
	must(f.t, f.db.QueryRowContext(f.ctx, `INSERT INTO quality_characteristics (org_id, name, chart, subgroup_size, asset_id)
		VALUES (1, 'Diametro', 'imr', 1, 1) RETURNING id`).Scan(&id))
	return id
}

func (f *fixture) capa(nc1, nc2 int64) {
	t, ctx, st := f.t, f.ctx, f.st
	_, err := st.CreateCAPA(ctx, 1, &CapaInput{Title: sp("Bave")}, bob)
	expect(t, "an operator does not open a CAPA", errors.Is(err, ErrForbidden), "true")
	c, err := st.CreateCAPA(ctx, 1, &CapaInput{Title: sp("Bave ricorrenti sulla pressa"), NCIDs: []int64{nc1, nc2}, OwnerID: ip(2),
		Team: []string{"Alice Rossi", "Bob Bianchi"}, Problem: sp("Bave su 20 pezzi")}, manager)
	must(t, err)
	expect(t, "CAPA with its NCs", len(c.NCs), "2")
	expect(t, "the owner is told", strings.Contains(strings.Join(f.notified, ","), c.Number), "true")
	_, err = st.ActCAPA(ctx, 1, c.ID, &CapaActInput{Action: CapaActPlan}, bob)
	expect(t, "no plan without a root cause", IsValidation(err), "true")
	c, err = st.UpdateCAPA(ctx, 1, c.ID, &CapaInput{RootCause: sp("Stampo usurato"), Whys: []Why{{"Perché le bave?", "Stampo usurato"},
		{"Perché usurato?", "Manutenzione non pianificata"}}, Ishikawa: map[string][]string{"machine": {"Stampo usurato"}, "method": {"Nessun piano"}}}, bob)
	must(t, err)
	_, err = st.UpdateCAPA(ctx, 1, c.ID, &CapaInput{Ishikawa: map[string][]string{"luck": {"x"}}}, bob)
	expect(t, "unknown 6M category", IsValidation(err), "true")
	c, err = st.ActCAPA(ctx, 1, c.ID, &CapaActInput{Action: CapaActPlan}, bob)
	must(t, err)
	expect(t, "state", c.Status, CapaActions)
	a, err := st.SaveAction(ctx, 1, c.ID, 0, &ActionInput{Kind: sp("corrective"), Description: sp("Sostituire lo stampo"), OwnerID: ip(4)}, bob)
	must(t, err)
	_, err = st.ActCAPA(ctx, 1, c.ID, &CapaActInput{Action: CapaActVerify}, bob)
	expect(t, "actions still open", IsValidation(err), "true")
	dario := Actor{Name: "dario", UserID: 4, CF: customfields.Actor{Role: customfields.RoleUser}}
	_, err = st.SaveAction(ctx, 1, c.ID, a.ID, &ActionInput{Status: sp("done")}, dario)
	expect(t, "done needs evidence", IsValidation(err), "true")
	_, err = st.SaveAction(ctx, 1, c.ID, a.ID, &ActionInput{Description: sp("altro")}, dario)
	expect(t, "the action's owner only completes it", errors.Is(err, ErrForbidden), "true")
	a, err = st.SaveAction(ctx, 1, c.ID, a.ID, &ActionInput{Status: sp("done"), Evidence: sp("Stampo S-12 montato")}, dario)
	must(t, err)
	expect(t, "done by", a.DoneBy, "dario")
	c, err = st.ActCAPA(ctx, 1, c.ID, &CapaActInput{Action: CapaActVerify}, bob)
	must(t, err)
	expect(t, "verification, check due now (0 days)", c.Status+" "+fmt.Sprint(c.EffectivenessDueAt != nil), "verification true")
	_, err = st.ActCAPA(ctx, 1, c.ID, &CapaActInput{Action: CapaActClose}, manager)
	expect(t, "no close before the check", IsValidation(err), "true")
	c, err = st.ActCAPA(ctx, 1, c.ID, &CapaActInput{Action: CapaActEffectiveness, Result: "effective", Notes: "Nessuna bava in 30 giorni"}, bob)
	must(t, err)
	_, err = st.ActCAPA(ctx, 1, c.ID, &CapaActInput{Action: CapaActClose}, bob)
	expect(t, "an owner who is not a manager does not close", errors.Is(err, ErrForbidden), "true")
	c, err = st.ActCAPA(ctx, 1, c.ID, &CapaActInput{Action: CapaActClose, SignatureID: i64(9)}, manager)
	must(t, err)
	expect(t, "closed", c.Status+" "+c.ClosedBy, "closed alice")
	_, err = st.UpdateCAPA(ctx, 1, c.ID, &CapaInput{RootCause: sp("x")}, manager)
	expect(t, "a closed CAPA does not change", IsValidation(err), "true")

	// The 8D report through the report registry.
	_, err = f.db.ExecContext(ctx, `INSERT INTO esign_signatures (id, org_id, printed_name, meaning) VALUES (9, 1, 'Alice Rossi', 'approved')`)
	must(t, err)
	svc := &reports.Service{DB: f.db, Store: &reports.Store{DB: f.db}}
	def := Template8DFor(c.ID, "it")
	doc, err := reports.Build(ctx, &reports.DBSource{DB: f.db, OrgID: 1}, def, &reports.Input{From: c.CreatedAt, To: time.Now(), Zone: time.UTC})
	must(t, err)
	expect(t, "eight disciplines", len(doc.Blocks), "8")
	d4 := doc.Blocks[3].Text
	expect(t, "D4 has the root cause, the 5 whys and the fishbone", strings.Contains(d4, "Stampo usurato") &&
		strings.Contains(d4, "2. Perché usurato? → Manutenzione non pianificata") && strings.Contains(d4, "Metodo: Nessun piano"), "true")
	expect(t, "D5 the corrective action, done with its evidence", strings.Contains(doc.Blocks[4].Text, "Sostituire lo stampo") &&
		strings.Contains(doc.Blocks[4].Text, "Stampo S-12 montato"), "true")
	expect(t, "D2 the NCs", strings.Contains(doc.Blocks[1].Text, "L-100"), "true")
	expect(t, "D8 the signature", len(doc.Blocks[7].Tables) == 1 && doc.Blocks[7].Tables[0].Rows[0][0].Text == "Alice Rossi", "true")
	g, err := svc.Generate(ctx, 1, def, reports.PeriodCustom, c.CreatedAt, time.Now(), time.UTC, []string{"pdf"})
	must(t, err)
	expect(t, "a PDF", strings.HasPrefix(string(g.Files["pdf"]), "%PDF"), "true")
	// Another organization's 8D says it found nothing.
	doc, err = reports.Build(ctx, &reports.DBSource{DB: f.db, OrgID: 2}, def, &reports.Input{From: c.CreatedAt, To: time.Now(), Zone: time.UTC})
	must(t, err)
	expect(t, "another organization's 8D", doc.Blocks[0].Text, "CAPA non trovata.")
}

func (f *fixture) kpis() {
	t, ctx, st := f.t, f.ctx, f.st
	from, to := time.Now().Add(-24*time.Hour), time.Now().Add(time.Hour)
	k, err := st.KPIsOver(ctx, 1, from, to)
	must(t, err)
	expect(t, "opened", k.Opened, "5")
	expect(t, "closed", k.Closed, "2")
	// Scrap 15×2.5 + 50×0 (no unit cost), rework 40.
	expect(t, "cost of poor quality", fmt.Sprint(k.COPQ.Scrap, " ", k.COPQ.Rework, " ", k.COPQ.Total), "37.5 40 77.5")
	expect(t, "CAPA closed on time", k.CAPAClosed == 1 && k.CAPAOnTimeRate != nil && *k.CAPAOnTimeRate == 100, "true")
	expect(t, "effectiveness", k.EffectivenessRate != nil && *k.EffectivenessRate == 100, "true")
	bars, err := st.Pareto(ctx, 1, "defect", "qty", from, to)
	must(t, err)
	expect(t, "Pareto by defect quantity", fmt.Sprint(bars[0].Key, " ", bars[0].Qty, " ", int(bars[1].Cumulative)), "BAV 12 100")
	bars, err = st.Pareto(ctx, 1, "source", "count", from, to)
	must(t, err)
	expect(t, "Pareto by source: three kinds and the operator's", len(bars), "4")
	_, err = st.Pareto(ctx, 1, "color", "count", from, to)
	expect(t, "unknown group", IsValidation(err), "true")
}

func (f *fixture) overdue(id int64) {
	t, ctx, st := f.t, f.ctx, f.st
	_, err := st.Act(ctx, 1, id, &ActInput{Action: ActAssign, OwnerID: ip(2), DueAt: func() *time.Time { x := time.Now().Add(-72 * time.Hour); return &x }()}, manager)
	must(t, err)
	f.notified = nil
	r, err := st.RunDue(ctx, nil)
	must(t, err)
	expect(t, "reminded and escalated once", fmt.Sprint(r.Reminded, " ", r.Escalated), "1 1")
	joined := strings.Join(f.notified, "|")
	expect(t, "the owner reminded, the managers (alice, carla as admin and manager) escalated", strings.Contains(joined, "1:[2]:Scaduta") &&
		strings.Contains(joined, "Escalation"), "true")
	r, err = st.RunDue(ctx, nil)
	must(t, err)
	expect(t, "nothing twice", r.Reminded+r.Escalated, "0")
	r, err = st.RunDue(ctx, map[int]bool{1: true})
	must(t, err)
	expect(t, "an organization without the module is skipped", r.Organizations, "0")
	n, err := st.GetNC(ctx, 1, id)
	must(t, err)
	var escalated bool
	for _, e := range n.Events {
		escalated = escalated || e.Action == "escalated"
	}
	expect(t, "the escalation in the history", escalated, "true")
}

func (f *fixture) isolation(nc, lot int64) {
	t, ctx, st := f.t, f.ctx, f.st
	eve := Actor{Name: "eve", UserID: 5, Manager: true, CF: customfields.SystemActor}
	_, err := st.GetNC(ctx, 2, nc)
	expect(t, "another organization's NC not found", errors.Is(err, ErrNotFound), "true")
	_, err = st.CreateNC(ctx, 2, &NCInput{Title: sp("Spia"), LotID: &lot}, eve)
	expect(t, "another organization's lot refused", IsValidation(err), "true")
	_, err = st.CreateNC(ctx, 2, &NCInput{Title: sp("Spia"), AssetID: ip(1)}, eve)
	expect(t, "another organization's machine refused", IsValidation(err), "true")
	_, err = st.CreateNC(ctx, 2, &NCInput{Title: sp("Spia"), OwnerID: ip(2)}, eve)
	expect(t, "another organization's user refused", IsValidation(err), "true")
	list, err := st.ListNC(ctx, 2, &NCFilter{})
	must(t, err)
	expect(t, "org 2 lists none of ours", len(list), "0")
	k, err := st.KPIsOver(ctx, 2, time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	must(t, err)
	expect(t, "org 2 KPIs", k.Opened, "0")
	_, err = st.AddAttachment(ctx, 2, "nc", nc, "x.png", []byte("\x89PNG\r\n\x1a\n0000"), "eve")
	expect(t, "attach to another organization's NC", errors.Is(err, ErrNotFound), "true")
	a, err := st.AddAttachment(ctx, 1, "nc", nc, "foto.png", append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 100)...), "bob")
	must(t, err)
	expect(t, "a photo", a.ContentType, "image/png")
	_, err = st.AddAttachment(ctx, 1, "nc", nc, "x.exe", []byte("MZ\x90\x00binary"), "bob")
	expect(t, "an executable refused", IsValidation(err), "true")
	_, _, err = st.GetAttachment(ctx, 2, "nc", nc, a.ID)
	expect(t, "another organization's photo", errors.Is(err, ErrNotFound), "true")
	// The history is append-only.
	_, err = f.db.ExecContext(ctx, `UPDATE quality_nc_events SET note = 'x'`)
	expect(t, "history rewritten", err != nil && strings.Contains(err.Error(), "append-only"), "true")
	var raw []byte
	must(t, f.db.QueryRowContext(ctx, `SELECT lot_effect FROM quality_nc WHERE id = $1`, nc).Scan(&raw))
	var e LotEffect
	must(t, json.Unmarshal(raw, &e))
	expect(t, "effect stored", e.LotCode, "L-100")
}
