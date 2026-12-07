package cmms

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/buildingstest"
)

// A work order from opening to closing: its checklist gates completion,
// parts leave the stock, labor and parts make its cost, a photo within the
// limit is kept and one over it is refused; a run-hours plan makes its
// work order once; MTTR comes out of the repairs; another organization
// reaches none of it.

type cmmsFix struct {
	t       *testing.T
	ctx     context.Context
	st      *Store
	events  []string
	reading float64
	asset   *Asset
	part    *Part
	wo      *WorkOrder
}

func expect(t *testing.T, what string, got interface{}, want string) {
	t.Helper()
	if s := fmt.Sprint(got); s != want {
		t.Errorf("%s: %s, want %s", what, s, want)
	}
}

func words(v ...interface{}) string { return strings.TrimSuffix(fmt.Sprintln(v...), "\n") }

func isConflict(err error) bool {
	var ce *ConflictError
	return errors.As(err, &ce)
}

func TestWorkOrders(t *testing.T) {
	f := &cmmsFix{t: t, ctx: context.Background(), reading: 1000}
	f.st = &Store{DB: buildingstest.Open(t),
		Changed: func(org int, w *WorkOrder, action, from string) { f.events = append(f.events, action+":"+w.Status) },
		Current: func(tag int) (float64, bool) { return f.reading, tag == 9 }}
	f.registry()
	f.create()
	f.technician()
	f.photosAndClose()
	f.plansAndKPIs()
}

func (f *cmmsFix) registry() {
	t, ctx, st := f.t, f.ctx, f.st
	if err := st.PutSettings(ctx, 1, Settings{LaborRate: 50, Currency: "EUR", PhotoMaxKB: 64}); err != nil {
		t.Fatal(err)
	}
	machine := 1
	a, err := st.SaveAsset(ctx, 1, 0, &Asset{Code: "UTA-01", Name: "UTA 1", MachineID: &machine, RunHoursTagID: intp(9)})
	if err != nil {
		t.Fatal(err)
	}
	f.asset = a
	_, err = st.SaveAsset(ctx, 2, 0, &Asset{Code: "X", Name: "Spia", MachineID: &machine})
	expect(t, "rival asset on our machine refused", IsValidation(err), "true")
	got := st.AssetFor(ctx, 1, nil, &machine, nil)
	expect(t, "asset of the machine", got != nil && *got == a.ID, "true")
	if f.part, err = st.SavePart(ctx, 1, 0, &Part{Code: "FLT-592", Name: "Filtro F7", Stock: 4, MinStock: 2, UnitCost: 35}); err != nil {
		t.Fatal(err)
	}
}

func (f *cmmsFix) create() {
	t, ctx, st := f.t, f.ctx, f.st
	w, err := st.CreateWorkOrder(ctx, 1, &WOInput{Title: "Filtro intasato", AssetID: &f.asset.ID, Source: SourceFDD, SourceRef: i64(77),
		Priority: "high", Checklist: []string{"Sostituire il filtro", "Verificare la pressione differenziale"}}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	f.wo = w
	expect(t, "created", words(w.Number != "", w.Status, len(w.Checklist), w.MachineID != nil, w.Kind), "true open 2 true corrective")
	_, err = st.CreateWorkOrder(ctx, 1, &WOInput{Title: "Ancora", Source: SourceFDD, SourceRef: i64(77)}, "admin")
	var ce *ConflictError
	expect(t, "a second work order for the same fault", errors.As(err, &ce) && ce.ID == w.ID, "true")
}

func (f *cmmsFix) technician() {
	t, ctx, st := f.t, f.ctx, f.st
	w, err := st.Act(ctx, 1, f.wo.ID, ActionInput{Action: ActAssign, Assignee: "tecnico"}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "assigned", w.Status, StatusAssigned)
	if w, err = st.Act(ctx, 1, w.ID, ActionInput{Action: ActStart}, "tecnico"); err != nil {
		t.Fatal(err)
	}
	expect(t, "started", w.StartedAt != nil, "true")
	_, err = st.Act(ctx, 1, w.ID, ActionInput{Action: ActComplete}, "tecnico")
	expect(t, "completed with the checklist undone refused", isConflict(err), "true")
	for _, c := range w.Checklist {
		if w, err = st.CheckItem(ctx, 1, w.ID, c.ID, true, "ok", "tecnico"); err != nil {
			t.Fatal(err)
		}
	}
	_, err = st.UsePart(ctx, 1, w.ID, f.part.ID, 5, false, "tecnico")
	expect(t, "more parts than in stock refused", isConflict(err), "true")
	if w, err = st.UsePart(ctx, 1, w.ID, f.part.ID, 1, false, "tecnico"); err != nil {
		t.Fatal(err)
	}
	expect(t, "parts cost", w.PartsCost, "35")
	if w, err = st.AddLabor(ctx, 1, w.ID, "tecnico", 1.5, nil, ""); err != nil {
		t.Fatal(err)
	}
	expect(t, "labor and total", words(w.LaborCost, w.TotalCost), "75 110")
	f.wo = w
}

func (f *cmmsFix) photosAndClose() {
	t, ctx, st, w := f.t, f.ctx, f.st, f.wo
	_, err := st.AddPhoto(ctx, 1, w.ID, "a.jpg", "image/jpeg", make([]byte, 65*1024), "tecnico")
	expect(t, "a photo over the limit refused", IsValidation(err), "true")
	_, err = st.AddPhoto(ctx, 1, w.ID, "a.exe", "application/octet-stream", []byte("MZ"), "tecnico")
	expect(t, "not a photo refused", IsValidation(err), "true")
	ph, err := st.AddPhoto(ctx, 1, w.ID, "filtro.jpg", "image/jpeg", []byte{0xff, 0xd8, 0xff, 0xe0, 1, 2, 3}, "tecnico")
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = st.Photo(ctx, 2, w.ID, ph.ID)
	expect(t, "rival reads our photo", err, ErrNotFound.Error())
	if w, err = st.Act(ctx, 1, w.ID, ActionInput{Action: ActComplete, Notes: "filtro sostituito"}, "tecnico"); err != nil {
		t.Fatal(err)
	}
	expect(t, "completed", words(w.Status, w.Notes), "completed filtro sostituito")
	if w, err = st.Act(ctx, 1, w.ID, ActionInput{Action: ActClose}, "admin"); err != nil {
		t.Fatal(err)
	}
	expect(t, "closed: stamp, events, photos", words(w.ClosedAt != nil, len(w.Events), w.Photos), "true 5 1")
	_, err = st.UsePart(ctx, 1, w.ID, f.part.ID, 1, false, "tecnico")
	expect(t, "parts on a closed work order refused", isConflict(err), "true")
	parts, _ := st.ListParts(ctx, 1, false)
	expect(t, "stock", parts[0].Stock, "3")
	expect(t, "events", words(len(f.events), f.events[len(f.events)-1]), "5 close:closed")
	_, err = st.GetWorkOrder(ctx, 2, w.ID)
	expect(t, "rival reads our work order", err, ErrNotFound.Error())
	_, err = st.Act(ctx, 2, w.ID, ActionInput{Action: ActReopen}, "spia")
	expect(t, "rival acts on our work order", err, ErrNotFound.Error())
}

func (f *cmmsFix) plansAndKPIs() {
	t, ctx, st := f.t, f.ctx, f.st
	// A plan every 500 run hours: the first pass starts the count at 1000,
	// at 1520 it makes one work order, the next pass none more.
	plan, err := st.SavePlan(ctx, 1, 0, &Plan{AssetID: f.asset.ID, Title: "Revisione 500 h", Kind: PlanRunHours, IntervalValue: f64(500), Enabled: true,
		Checklist: []string{"Cinghie"}})
	if err != nil {
		t.Fatal(err)
	}
	made, _ := st.RunPlans(ctx, nil, time.Now())
	expect(t, "first pass", len(made), "0")
	f.reading = 1520
	made, err = st.RunPlans(ctx, nil, time.Now())
	if err != nil || len(made) != 1 {
		t.Fatalf("plan due %v %+v", err, made)
	}
	expect(t, "the plan's work order", words(made[0].Source, made[0].Kind, *made[0].PlanID == plan.ID), "condition preventive true")
	again, _ := st.RunPlans(ctx, nil, time.Now())
	expect(t, "the plan does not pile up", len(again), "0")
	skipped, _ := st.RunPlans(ctx, map[int]bool{1: true}, time.Now())
	expect(t, "an organization with the module off", len(skipped), "0")
	k, err := st.KPIsOver(ctx, 1, time.Now().Add(-time.Hour), time.Now().Add(time.Minute))
	if err != nil || len(k.Reliability) != 1 {
		t.Fatalf("kpis %v %+v", err, k)
	}
	expect(t, "kpis", words(k.Created, k.Completed, k.Backlog.Open, k.Reliability[0].Failures), "2 1 1 1")
}

func i64(v int64) *int64     { return &v }
func intp(v int) *int        { return &v }
func f64(v float64) *float64 { return &v }
