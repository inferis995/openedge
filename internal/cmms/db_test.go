package cmms

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/buildingstest"
)

// A work order from opening to closing: its checklist gates completion,
// parts leave the stock, labor and parts make its cost, a photo within the
// limit is kept and one over it is refused; a run-hours plan makes its
// work order once; MTTR comes out of the repairs; another organization
// reaches none of it.
func TestWorkOrders(t *testing.T) {
	conn := buildingstest.Open(t)
	ctx := context.Background()
	var events []string
	reading := 1000.0
	st := &Store{DB: conn, Changed: func(org int, w *WorkOrder, action, from string) { events = append(events, action+":"+w.Status) },
		Current: func(tag int) (float64, bool) { return reading, tag == 9 }}
	if err := st.PutSettings(ctx, 1, Settings{LaborRate: 50, Currency: "EUR", PhotoMaxKB: 64}); err != nil {
		t.Fatal(err)
	}
	machine := 1
	a, err := st.SaveAsset(ctx, 1, 0, &Asset{Code: "UTA-01", Name: "UTA 1", MachineID: &machine, RunHoursTagID: intp(9)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveAsset(ctx, 2, 0, &Asset{Code: "X", Name: "Spia", MachineID: &machine}); !IsValidation(err) {
		t.Errorf("rival asset on our machine: %v", err)
	}
	if got := st.AssetFor(ctx, 1, nil, &machine, nil); got == nil || *got != a.ID {
		t.Errorf("asset of the machine %v", got)
	}
	p, err := st.SavePart(ctx, 1, 0, &Part{Code: "FLT-592", Name: "Filtro F7", Stock: 4, MinStock: 2, UnitCost: 35})
	if err != nil {
		t.Fatal(err)
	}
	w, err := st.CreateWorkOrder(ctx, 1, &WOInput{Title: "Filtro intasato", AssetID: &a.ID, Source: SourceFDD, SourceRef: i64(77),
		Priority: "high", Checklist: []string{"Sostituire il filtro", "Verificare la pressione differenziale"}}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if w.Number == "" || w.Status != StatusOpen || len(w.Checklist) != 2 || w.MachineID == nil || w.Kind != "corrective" {
		t.Fatalf("created %+v", w)
	}
	var ce *ConflictError
	if _, err := st.CreateWorkOrder(ctx, 1, &WOInput{Title: "Ancora", Source: SourceFDD, SourceRef: i64(77)}, "admin"); !errors.As(err, &ce) || ce.ID != w.ID {
		t.Errorf("a second work order for the same fault: %v", err)
	}
	// The technician's flow.
	if w, err = st.Act(ctx, 1, w.ID, ActionInput{Action: ActAssign, Assignee: "tecnico"}, "admin"); err != nil || w.Status != StatusAssigned {
		t.Fatalf("assign %v", err)
	}
	if w, err = st.Act(ctx, 1, w.ID, ActionInput{Action: ActStart}, "tecnico"); err != nil || w.StartedAt == nil {
		t.Fatalf("start %v", err)
	}
	if _, err = st.Act(ctx, 1, w.ID, ActionInput{Action: ActComplete}, "tecnico"); !errors.As(err, &ce) {
		t.Errorf("completed with the checklist undone: %v", err)
	}
	for _, c := range w.Checklist {
		if w, err = st.CheckItem(ctx, 1, w.ID, c.ID, true, "ok", "tecnico"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = st.UsePart(ctx, 1, w.ID, p.ID, 5, false, "tecnico"); !errors.As(err, &ce) {
		t.Errorf("more parts than in stock: %v", err)
	}
	if w, err = st.UsePart(ctx, 1, w.ID, p.ID, 1, false, "tecnico"); err != nil || w.PartsCost != 35 {
		t.Fatalf("part %v %+v", err, w)
	}
	if w, err = st.AddLabor(ctx, 1, w.ID, "tecnico", 1.5, nil, ""); err != nil || w.LaborCost != 75 || w.TotalCost != 110 {
		t.Fatalf("labor %v %+v", err, w)
	}
	if _, err = st.AddPhoto(ctx, 1, w.ID, "a.jpg", "image/jpeg", make([]byte, 65*1024), "tecnico"); !IsValidation(err) {
		t.Errorf("a photo over the limit: %v", err)
	}
	if _, err = st.AddPhoto(ctx, 1, w.ID, "a.exe", "application/octet-stream", []byte("MZ"), "tecnico"); !IsValidation(err) {
		t.Errorf("not a photo: %v", err)
	}
	ph, err := st.AddPhoto(ctx, 1, w.ID, "filtro.jpg", "image/jpeg", []byte{0xff, 0xd8, 0xff, 0xe0, 1, 2, 3}, "tecnico")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Photo(ctx, 2, w.ID, ph.ID); err != ErrNotFound {
		t.Errorf("rival reads our photo: %v", err)
	}
	if w, err = st.Act(ctx, 1, w.ID, ActionInput{Action: ActComplete, Notes: "filtro sostituito"}, "tecnico"); err != nil || w.Status != StatusCompleted || w.Notes != "filtro sostituito" {
		t.Fatalf("complete %v %+v", err, w)
	}
	if w, err = st.Act(ctx, 1, w.ID, ActionInput{Action: ActClose}, "admin"); err != nil || w.ClosedAt == nil || len(w.Events) != 5 || w.Photos != 1 {
		t.Fatalf("close %v %+v", err, w)
	}
	if _, err = st.UsePart(ctx, 1, w.ID, p.ID, 1, false, "tecnico"); !errors.As(err, &ce) {
		t.Errorf("parts on a closed work order: %v", err)
	}
	if parts, _ := st.ListParts(ctx, 1, false); parts[0].Stock != 3 {
		t.Errorf("stock %v", parts[0].Stock)
	}
	if len(events) != 5 || events[len(events)-1] != "close:closed" {
		t.Errorf("events %v", events)
	}
	if _, err := st.GetWorkOrder(ctx, 2, w.ID); err != ErrNotFound {
		t.Errorf("rival reads our work order: %v", err)
	}
	if _, err := st.Act(ctx, 2, w.ID, ActionInput{Action: ActReopen}, "spia"); err != ErrNotFound {
		t.Errorf("rival acts on our work order: %v", err)
	}
	// A plan every 500 run hours: the first pass starts the count at 1000,
	// at 1520 it makes one work order, the next pass none more.
	plan, err := st.SavePlan(ctx, 1, 0, &Plan{AssetID: a.ID, Title: "Revisione 500 h", Kind: PlanRunHours, IntervalValue: f64(500), Enabled: true,
		Checklist: []string{"Cinghie"}})
	if err != nil {
		t.Fatal(err)
	}
	if made, _ := st.RunPlans(ctx, nil, time.Now()); len(made) != 0 {
		t.Errorf("first pass made %d", len(made))
	}
	reading = 1520
	made, err := st.RunPlans(ctx, nil, time.Now())
	if err != nil || len(made) != 1 || made[0].Source != SourceCondition || made[0].Kind != "preventive" || *made[0].PlanID != plan.ID {
		t.Fatalf("plan due %v %+v", err, made)
	}
	if again, _ := st.RunPlans(ctx, nil, time.Now()); len(again) != 0 {
		t.Errorf("the plan piled up %d", len(again))
	}
	if skipped, _ := st.RunPlans(ctx, map[int]bool{1: true}, time.Now()); len(skipped) != 0 {
		t.Error("an organization with the module off")
	}
	k, err := st.KPIsOver(ctx, 1, time.Now().Add(-time.Hour), time.Now().Add(time.Minute))
	if err != nil || k.Created != 2 || k.Completed != 1 || k.Backlog.Open != 1 || len(k.Reliability) != 1 || k.Reliability[0].Failures != 1 {
		t.Errorf("kpis %v %+v", err, k)
	}
}

func i64(v int64) *int64     { return &v }
func intp(v int) *int        { return &v }
func f64(v float64) *float64 { return &v }
