package batch

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/mes"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// plant is a test database: in a schema of its own on OPENEDGE_TEST_DSN,
// the plant tables the MES and the batches join to, the MES, custom-field
// and batch migrations (the batch one twice: idempotent). Organization 1 has
// the reactor (machine 1) with tags 1–4 and a second reactor (machine 2)
// with tags 5–8; organization 2 has machine 3 and tag 9.
type plant struct {
	st     *Store
	db     *sql.DB
	mu     sync.Mutex
	clock  time.Time
	values map[int]float64
	writes []TagWrite
	fail   map[int]string
	events []string
}

func newPlant(t *testing.T) *plant {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := sql.Open("postgres", dsn)
	must(t, err)
	schema := fmt.Sprintf("batch_test_%d", time.Now().UnixNano())
	if _, err = admin.ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(ctx, `DROP SCHEMA `+schema+` CASCADE`)
		_ = admin.Close()
	})
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	conn, err := sql.Open("postgres", dsn+sep+"search_path="+schema)
	must(t, err)
	conn.SetMaxOpenConns(6)
	t.Cleanup(func() { _ = conn.Close() })
	for _, q := range []string{
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT)`,
		`CREATE TABLE organization_modules (org_id INT, module_key TEXT, enabled BOOLEAN)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT, driver_type TEXT)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, alias TEXT, eu_unit TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE tag_history (time TIMESTAMPTZ NOT NULL, tag_id INT, value FLOAT8)`,
		`CREATE TABLE assets (id SERIAL PRIMARY KEY, org_id INT, name TEXT, equipment_type TEXT)`,
		`CREATE TABLE asset_tags (asset_id INT, tag_id INT)`,
		`CREATE TABLE shifts (id SERIAL PRIMARY KEY, org_id INT, name TEXT, start_time TIME, end_time TIME, weekdays INT[], active BOOLEAN)`,
		`CREATE TABLE oee_profiles (id SERIAL PRIMARY KEY, org_id INT, enabled BOOLEAN, run_time_tag_id INT, produced_tag_id INT, good_tag_id INT,
			respect_maintenance BOOLEAN DEFAULT true)`,
		`CREATE TABLE maintenance_windows (id SERIAL PRIMARY KEY, org_id INT, title TEXT, start_at TIMESTAMPTZ, end_at TIMESTAMPTZ)`,
		`CREATE TABLE oee_loss_categories (id SERIAL PRIMARY KEY, code TEXT UNIQUE, loss_pillar TEXT, display_label TEXT, color TEXT)`,
		`CREATE TABLE oee_loss_events (id BIGSERIAL PRIMARY KEY, profile_id INT, category_id INT, start_at TIMESTAMPTZ, end_at TIMESTAMPTZ,
			duration_min FLOAT8, source TEXT NOT NULL, source_ref BIGINT, notes TEXT, UNIQUE (profile_id, source, source_ref))`,
		`CREATE TABLE audit_logs (id BIGSERIAL PRIMARY KEY, user_id INT, username TEXT, action TEXT, ip_address TEXT, user_agent TEXT,
			details JSONB, success BOOLEAN, org_id INT, created_at TIMESTAMPTZ DEFAULT NOW())`,
		`INSERT INTO organizations (name) VALUES ('Acme'), ('Rival')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'Plant'), (2, 'Plant')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'Line'), (2, 'Line')`,
		`INSERT INTO gateways (area_id, name, driver_type) VALUES (1, 'PLC', 'MODBUS_TCP'), (2, 'PLC', 'S7')`,
		`INSERT INTO tags (gateway_id, alias) VALUES (1, 'r1_sp'), (1, 'r1_cmd'), (1, 'r1_done'), (1, 'r1_pv'),
			(1, 'r2_sp'), (1, 'r2_cmd'), (1, 'r2_done'), (1, 'r2_pv'), (2, 'rival')`,
		`INSERT INTO assets (org_id, name) VALUES (1, 'Reattore 1'), (1, 'Reattore 2'), (2, 'Rival press')`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.MigrateMES(ctx, conn)
	db.MigrateCustomFields(ctx, conn)
	db.MigrateBatch(ctx, conn)
	db.MigrateBatch(ctx, conn)
	p := &plant{db: conn, clock: time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC), values: map[int]float64{}, fail: map[int]string{}}
	p.st = &Store{DB: conn, MES: &mes.Store{DB: conn}}
	p.st.Now = func() time.Time { p.mu.Lock(); defer p.mu.Unlock(); return p.clock }
	p.st.Hooks = Hooks{
		Write: func(_ context.Context, _ int, w []TagWrite) []WriteResult {
			p.mu.Lock()
			defer p.mu.Unlock()
			out := make([]WriteResult, len(w))
			for i, x := range w {
				p.writes = append(p.writes, x)
				out[i] = WriteResult{TagID: x.TagID, Value: x.Value, OK: p.fail[x.TagID] == ""}
				out[i].Error = p.fail[x.TagID]
			}
			return out
		},
		Value: func(tag int) (float64, bool) {
			p.mu.Lock()
			defer p.mu.Unlock()
			v, ok := p.values[tag]
			return v, ok
		},
		Changed: func(_ int, b *Batch, ev string, ph *PhaseRun, prev string) {
			p.mu.Lock()
			defer p.mu.Unlock()
			s := ev + ":" + b.Status
			if ph != nil {
				s += ":" + ph.Key + "=" + ph.State
			}
			p.events = append(p.events, s)
		},
	}
	return p
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (p *plant) advance(d time.Duration) {
	p.mu.Lock()
	p.clock = p.clock.Add(d)
	p.mu.Unlock()
}

func (p *plant) set(tag int, v float64) {
	p.mu.Lock()
	p.values[tag] = v
	p.mu.Unlock()
}

func (p *plant) written() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var s []string
	for _, w := range p.writes {
		s = append(s, fmt.Sprintf("%d=%s", w.TagID, w.Value))
	}
	p.writes = nil
	return strings.Join(s, " ")
}

func states(t *testing.T, p *plant, id int64) string {
	t.Helper()
	b, err := p.st.GetBatch(context.Background(), 1, id)
	must(t, err)
	var s []string
	for i := range b.Phases {
		s = append(s, b.Phases[i].Key+"="+b.Phases[i].State)
	}
	return b.Status + " " + strings.Join(s, " ")
}

var engineer = Actor{ID: 10, Name: "ing"}
var operator = Actor{ID: 11, Name: "op"}
var qa = Actor{ID: 12, Name: "qa"}

// approvedRecipe makes the reactor class (both reactors) and the sample
// recipe, approved.
func approvedRecipe(t *testing.T, p *plant) (*EquipmentClass, *Recipe) {
	t.Helper()
	ctx := context.Background()
	cl, err := p.st.SaveClass(ctx, 1, 0, &ClassInput{Name: "Reattore", TagKeys: []string{"sp", "cmd", "done", "pv"}, Units: []Unit{
		{AssetID: 1, Tags: map[string]int{"sp": 1, "cmd": 2, "done": 3, "pv": 4}},
	}})
	must(t, err)
	proc := sample()
	proc.UnitProcedures[0].EquipmentClassID = cl.ID
	r, v, err := p.st.CreateRecipe(ctx, 1, &RecipeInput{Code: "YOG", Name: "Yogurt", Product: "ART-Y", Procedure: &proc, BatchSize: 100, UOM: "kg"}, engineer)
	must(t, err)
	if v.Status != VersionDraft || len(v.Problems) != 0 || v.ContentHash == "" {
		t.Fatalf("first version: %+v", v)
	}
	_, err = p.st.VersionAction(ctx, 1, r.ID, 1, ActSubmit, "", engineer, nil)
	must(t, err)
	_, err = p.st.VersionAction(ctx, 1, r.ID, 1, ActApprove, "ok", qa, nil)
	must(t, err)
	return cl, r
}

// Who is limited to an area makes batches on its units only: the one next door
// is neither chosen nor taken when asked for.
func TestBatchUnitsOfALimitedAccount(t *testing.T) {
	p := newPlant(t)
	ctx := t.Context()
	cl, r := approvedRecipe(t, p)
	for _, q := range []string{
		`CREATE TABLE users (id INT PRIMARY KEY, org_id INT)`,
		`CREATE TABLE user_sites (user_id INT, site_id INT)`,
		`CREATE TABLE user_areas (user_id INT, area_id INT)`,
		`INSERT INTO areas (id, site_id, name) VALUES (50, 1, 'Line 2')`,
		`INSERT INTO gateways (id, area_id, name, driver_type) VALUES (50, 50, 'PLC 2', 'MODBUS_TCP')`,
		`UPDATE tags SET gateway_id = 50 WHERE alias LIKE 'r2_%'`,
		`ALTER TABLE assets ADD COLUMN IF NOT EXISTS area_id INT, ADD COLUMN IF NOT EXISTS state_tag_id INT`,
		`UPDATE assets SET area_id = CASE id WHEN 1 THEN 1 WHEN 2 THEN 50 END WHERE org_id = 1`,
		`INSERT INTO users VALUES (1, 1), (2, 1)`,
		`INSERT INTO user_areas VALUES (1, 1), (2, 50)`,
	} {
		if _, err := p.db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	one, err := plantscope.Load(ctx, p.db, 1)
	must(t, err)
	two, err := plantscope.Load(ctx, p.db, 2)
	must(t, err)
	refused := func(in *BatchInput, code string) {
		t.Helper()
		var inv *InvalidError
		if _, cerr := p.st.CreateBatch(ctx, 1, in, operator); !errors.As(cerr, &inv) || inv.Code != code {
			t.Errorf("%+v: %v, want %s", in, cerr, code)
		}
	}
	// The class has the reactor of line 1 only: chosen for everybody but who
	// is on line 2.
	refused(&BatchInput{RecipeID: r.ID, Plant: two}, "unit_required")
	refused(&BatchInput{RecipeID: r.ID, Plant: two, Units: map[string]int{"up1": 1}}, "unit_not_in_class")
	_, err = p.st.SaveClass(ctx, 1, cl.ID, &ClassInput{Name: "Reattore", TagKeys: []string{"sp", "cmd", "done", "pv"}, Units: []Unit{
		{AssetID: 1, Tags: map[string]int{"sp": 1, "cmd": 2, "done": 3, "pv": 4}},
		{AssetID: 2, Tags: map[string]int{"sp": 5, "cmd": 6, "done": 7, "pv": 8}},
	}})
	must(t, err)
	refused(&BatchInput{RecipeID: r.ID}, "unit_required") // two of them, for who sees both
	refused(&BatchInput{RecipeID: r.ID, Plant: one, Units: map[string]int{"up1": 2}}, "unit_not_in_class")
	for want, plant := range map[int]*plantscope.Scope{1: one, 2: two} {
		b, cerr := p.st.CreateBatch(ctx, 1, &BatchInput{RecipeID: r.ID, Plant: plant}, operator)
		must(t, cerr)
		if b.Units["up1"] != want {
			t.Errorf("chosen %v, want %d", b.Units, want)
		}
	}
	// A unit whose machine is here and one of whose tags is there is not.
	if _, err = p.db.ExecContext(ctx, `UPDATE tags SET gateway_id = 50 WHERE alias = 'r1_pv'`); err != nil {
		t.Fatal(err)
	}
	refused(&BatchInput{RecipeID: r.ID, Plant: one, Units: map[string]int{"up1": 1}}, "unit_not_in_class")
}

// Recipes: drafts saved incomplete but not submitted, the workflow, one
// approved version at a time, the history, the comparison, another
// organization kept out.
func TestRecipeWorkflow(t *testing.T) { //nolint:gocyclo // one story, step by step
	p := newPlant(t)
	ctx := context.Background()
	// An incomplete draft is kept, and says why it cannot be submitted.
	r, v, err := p.st.CreateRecipe(ctx, 1, &RecipeInput{Code: "R1", Name: "Ricetta"}, engineer)
	must(t, err)
	if len(v.Problems) == 0 {
		t.Fatal("an empty procedure has no problems")
	}
	var inv *InvalidError
	if _, err = p.st.VersionAction(ctx, 1, r.ID, 1, ActSubmit, "", engineer, nil); !errors.As(err, &inv) || inv.Code != "recipe_invalid" {
		t.Fatalf("submitting an incomplete draft: %v", err)
	}
	if _, _, err = p.st.CreateRecipe(ctx, 1, &RecipeInput{Code: "R1", Name: "x"}, engineer); !errors.As(err, &inv) {
		t.Fatalf("a duplicate code: %v", err)
	}
	cl, err := p.st.SaveClass(ctx, 1, 0, &ClassInput{Name: "Reattore", TagKeys: []string{"sp", "cmd", "done", "pv"},
		Units: []Unit{{AssetID: 1, Tags: map[string]int{"sp": 1, "cmd": 2, "done": 3, "pv": 4}}}})
	must(t, err)
	// Another organization's machine or tag in a class: refused.
	if _, err = p.st.SaveClass(ctx, 1, 0, &ClassInput{Name: "X", TagKeys: []string{"sp"}, Units: []Unit{{AssetID: 3}}}); !errors.As(err, &inv) {
		t.Errorf("a rival machine: %v", err)
	}
	if _, err = p.st.SaveClass(ctx, 1, 0, &ClassInput{Name: "Y", TagKeys: []string{"sp"}, Units: []Unit{{AssetID: 2, Tags: map[string]int{"sp": 9}}}}); !errors.As(err, &inv) {
		t.Errorf("a rival tag: %v", err)
	}
	proc := sample()
	proc.UnitProcedures[0].EquipmentClassID = cl.ID
	v, err = p.st.UpdateVersion(ctx, 1, r.ID, 1, &VersionInput{Procedure: &proc}, engineer)
	must(t, err)
	if len(v.Problems) != 0 {
		t.Fatalf("problems: %v", v.Problems)
	}
	_, err = p.st.VersionAction(ctx, 1, r.ID, 1, ActSubmit, "", engineer, nil)
	must(t, err)
	var conf *ConflictError
	if _, err = p.st.UpdateVersion(ctx, 1, r.ID, 1, &VersionInput{Notes: strp("x")}, engineer); !errors.As(err, &conf) {
		t.Errorf("changing a version in review: %v", err)
	}
	if _, err = p.st.VersionAction(ctx, 1, r.ID, 1, ActReject, "", qa, nil); !errors.As(err, &inv) {
		t.Errorf("rejecting without a reason: %v", err)
	}
	_, err = p.st.VersionAction(ctx, 1, r.ID, 1, ActReject, "manca il pH", qa, nil)
	must(t, err)
	_, err = p.st.VersionAction(ctx, 1, r.ID, 1, ActSubmit, "", engineer, nil)
	must(t, err)
	sig := int64(77)
	v1, err := p.st.VersionAction(ctx, 1, r.ID, 1, ActApprove, "", qa, &sig)
	must(t, err)
	if v1.Status != VersionApproved || v1.ApprovedBy != "qa" || v1.SignatureID == nil || *v1.SignatureID != 77 {
		t.Fatalf("approved: %+v", v1)
	}
	if _, err = p.st.UpdateVersion(ctx, 1, r.ID, 1, &VersionInput{Notes: strp("x")}, engineer); !errors.As(err, &conf) {
		t.Errorf("changing an approved version: %v", err)
	}
	// Version 2 from 1: a draft, a second one refused while it is open.
	v2, err := p.st.NewVersion(ctx, 1, r.ID, 0, engineer)
	must(t, err)
	if v2.Version != 2 || v2.Status != VersionDraft {
		t.Fatalf("version 2: %+v", v2)
	}
	if _, err = p.st.NewVersion(ctx, 1, r.ID, 1, engineer); !errors.As(err, &conf) {
		t.Errorf("a second open version: %v", err)
	}
	proc.Formula[0].Max = fp(95)
	_, err = p.st.UpdateVersion(ctx, 1, r.ID, 2, &VersionInput{Procedure: &proc, BatchSize: fp(120)}, engineer)
	must(t, err)
	changes, err := p.st.Compare(ctx, 1, r.ID, 1, 2)
	must(t, err)
	paths := map[string]bool{}
	for _, c := range changes {
		paths[c.Path] = true
	}
	if !paths["batch_size"] || !paths["procedure.formula.temp.max"] || len(changes) != 2 {
		t.Errorf("changes 1→2: %+v", changes)
	}
	_, err = p.st.VersionAction(ctx, 1, r.ID, 2, ActSubmit, "", engineer, nil)
	must(t, err)
	_, err = p.st.VersionAction(ctx, 1, r.ID, 2, ActApprove, "", qa, nil)
	must(t, err)
	old, err := p.st.GetVersion(ctx, 1, r.ID, 1)
	must(t, err)
	if old.Status != VersionObsolete || old.ObsoletedAt == nil {
		t.Errorf("version 1 after 2 approved: %s", old.Status)
	}
	rec, err := p.st.GetRecipe(ctx, 1, r.ID)
	must(t, err)
	if rec.Approved == nil || rec.Approved.Version != 2 || len(rec.Versions) != 2 {
		t.Errorf("recipe: %+v", rec)
	}
	hist, err := p.st.RecipeHistory(ctx, 1, r.ID)
	must(t, err)
	if len(hist) != 9 || hist[0].Action != ActApprove {
		t.Errorf("history: %d entries, newest %s", len(hist), hist[0].Action)
	}
	// The history is append-only.
	if _, err = p.db.ExecContext(ctx, `UPDATE batch_recipe_history SET comment = 'x'`); err == nil {
		t.Error("the history was changed")
	}
	// The class is in use: not deleted. Another organization sees nothing.
	if err = p.st.DeleteClass(ctx, 1, cl.ID); !errors.As(err, &conf) {
		t.Errorf("deleting a class in use: %v", err)
	}
	if _, err = p.st.GetRecipe(ctx, 2, r.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("rival reads our recipe: %v", err)
	}
	if list, _ := p.st.ListRecipes(ctx, 2, ""); len(list) != 0 {
		t.Errorf("rival lists %d recipes", len(list))
	}
	if err = p.st.DeleteRecipe(ctx, 1, r.ID); !errors.As(err, &conf) {
		t.Errorf("deleting an approved recipe: %v", err)
	}
}

func strp(s string) *string { return &s }

// A batch from its creation to its release: the formula within limits, the
// unit chosen, its order, phases in sequence and in parallel, a
// confirmation with a value out of limits, downloads with the formula's
// values, a tag condition, a timer that does not count while held, hold and
// restart with their values, materials and lots, the order following, the
// release refused with deviations open, and the record's chain verified
// then found altered.
func TestBatchLifecycle(t *testing.T) { //nolint:gocyclo // one batch from creation to release, step by step
	p := newPlant(t)
	ctx := context.Background()
	_, r := approvedRecipe(t, p)
	var inv *InvalidError
	var conf *ConflictError
	if _, err := p.st.CreateBatch(ctx, 1, &BatchInput{RecipeID: r.ID, Parameters: map[string]string{"temp": "95"}}, operator); !errors.As(err, &inv) ||
		inv.Code != "parameter_out_of_limits" {
		t.Fatalf("an override out of limits: %v", err)
	}
	if _, err := p.st.CreateBatch(ctx, 1, &BatchInput{RecipeID: r.ID, Units: map[string]int{"up1": 2}}, operator); !errors.As(err, &inv) ||
		inv.Code != "unit_not_in_class" {
		t.Fatalf("a machine not of the class: %v", err)
	}
	b, err := p.st.CreateBatch(ctx, 1, &BatchInput{RecipeID: r.ID, Code: "L-001", Size: 200, Parameters: map[string]string{"temp": "85"}}, operator)
	must(t, err)
	if b.Status != StateIdle || b.Units["up1"] != 1 || b.OrderID == nil || b.OrderCode != "L-001" || len(b.Phases) != 4 {
		t.Fatalf("batch: %+v", b)
	}
	if b.Materials[0].Planned != 200 || b.Materials[1].Planned != 190 {
		t.Errorf("materials scaled to 200 kg: %+v", b.Materials)
	}
	o, err := p.st.MES.GetOrder(ctx, 1, *b.OrderID)
	must(t, err)
	if o.Status != mes.StatusPlanned || o.Item != "ART-Y" || o.Quantity != 200 || o.Source != "batch" {
		t.Fatalf("its order: %+v", o)
	}
	if _, err = p.st.RecordMaterial(ctx, 1, b.ID, &MaterialInput{Material: "milk", LotCode: "M1", Quantity: 1}, operator); !errors.As(err, &conf) {
		t.Errorf("a material before the start: %v", err)
	}

	// Start: the first phase waits for the operator.
	b, err = p.st.Command(ctx, 1, b.ID, CmdStart, "", operator, nil)
	must(t, err)
	must(t, p.st.Step(ctx, 1, b.ID))
	if got := states(t, p, b.ID); got != "running load=running heat=idle mix=idle hold=idle" {
		t.Fatalf("after start: %s", got)
	}
	if o, _ = p.st.MES.GetOrder(ctx, 1, *b.OrderID); o.Status != mes.StatusRunning {
		t.Errorf("the order did not start with the batch: %s", o.Status)
	}
	// The order cannot be completed by hand while its batch runs.
	var ce *mes.ConflictError
	if _, cerr := p.st.MES.ApplyAction(ctx, 1, *b.OrderID, mes.ActionComplete, "op", ""); !errors.As(cerr, &ce) {
		t.Fatalf("order completed under its running batch: %v", cerr)
	}
	// A second batch on the same unit cannot start.
	b2, err := p.st.CreateBatch(ctx, 1, &BatchInput{RecipeID: r.ID, Code: "L-002"}, operator)
	must(t, err)
	if _, err = p.st.Command(ctx, 1, b2.ID, CmdStart, "", operator, nil); !errors.As(err, &conf) || conf.Code != "unit_busy" {
		t.Errorf("a second batch on a busy unit: %v", err)
	}
	// Materials: the lot must exist, be of the article and available.
	if _, err = p.st.RecordMaterial(ctx, 1, b.ID, &MaterialInput{Material: "milk", LotCode: "M-NONE", Quantity: 10}, operator); !errors.As(err, &inv) {
		t.Errorf("a lot nobody received: %v", err)
	}
	_, err = p.st.MES.SaveLot(ctx, 1, 0, &mes.Lot{Code: "SUGAR", Item: "ART-S", Kind: "raw"})
	must(t, err)
	_, err = p.st.MES.SaveLot(ctx, 1, 0, &mes.Lot{Code: "M-Q", Item: "ART-M", Kind: "raw", Status: "quarantine"})
	must(t, err)
	_, err = p.st.MES.SaveLot(ctx, 1, 0, &mes.Lot{Code: "M-OK", Item: "ART-M", Kind: "raw", Quantity: 500})
	must(t, err)
	if _, err = p.st.RecordMaterial(ctx, 1, b.ID, &MaterialInput{Material: "milk", LotCode: "SUGAR", Quantity: 10}, operator); !errors.As(err, &conf) ||
		conf.Code != "wrong_material" {
		t.Errorf("the wrong article: %v", err)
	}
	if _, err = p.st.RecordMaterial(ctx, 1, b.ID, &MaterialInput{Material: "milk", LotCode: "M-Q", Quantity: 10}, operator); !errors.As(err, &conf) ||
		conf.Code != "lot_not_available" {
		t.Errorf("a lot in quarantine: %v", err)
	}
	past := "2020-01-01"
	_, err = p.st.MES.SaveLot(ctx, 1, 0, &mes.Lot{Code: "M-OLD", Item: "ART-M", Quantity: 100, ExpiryDate: &past})
	must(t, err)
	if _, err = p.st.RecordMaterial(ctx, 1, b.ID, &MaterialInput{Material: "milk", LotCode: "M-OLD", Quantity: 10}, operator); !errors.As(err, &conf) ||
		conf.Code != "lot_expired" {
		t.Errorf("expired: %v", err)
	}
	if _, err = p.st.RecordMaterial(ctx, 1, b.ID, &MaterialInput{Material: "milk", LotCode: "M-OK", Quantity: 1e6}, operator); !errors.As(err, &conf) ||
		conf.Code != "lot_quantity" {
		t.Errorf("more than the lot has: %v", err)
	}
	b, err = p.st.RecordMaterial(ctx, 1, b.ID, &MaterialInput{Material: "milk", LotCode: "M-OK", Quantity: 150}, operator)
	must(t, err)
	b, err = p.st.RecordMaterial(ctx, 1, b.ID, &MaterialInput{Material: "milk", LotCode: "M-OK", Quantity: 65}, operator)
	must(t, err)
	if b.Materials[0].Actual != 215 || b.OpenDeviations != 1 {
		t.Errorf("215 kg of 200 ±5%%: actual %v, deviations %d", b.Materials[0].Actual, b.OpenDeviations)
	}

	// The confirmation: pH required, 9.1 out of limits is a deviation.
	if _, err = p.st.Confirm(ctx, 1, b.ID, "load", map[string]string{}, "", operator, nil); !errors.As(err, &inv) {
		t.Errorf("confirming without the required value: %v", err)
	}
	if _, err = p.st.Confirm(ctx, 1, b.ID, "heat", nil, "", operator, nil); !errors.As(err, &conf) {
		t.Errorf("confirming a phase that does not wait: %v", err)
	}
	b, err = p.st.Confirm(ctx, 1, b.ID, "load", map[string]string{"ph": "9.1"}, "acido", operator, nil)
	must(t, err)
	if b.OpenDeviations != 2 {
		t.Errorf("deviations after pH 9.1: %d", b.OpenDeviations)
	}
	// Heat and mix start together; heat downloads the batch's temperature.
	must(t, p.st.Step(ctx, 1, b.ID))
	if got := states(t, p, b.ID); got != "running load=complete heat=running mix=running hold=idle" {
		t.Fatalf("after the confirmation: %s", got)
	}
	if w := p.written(); w != "1=85 2=1" {
		t.Errorf("downloaded %q, want the formula's 85 and the command", w)
	}
	// Hold: the timer stops, the hold value goes to the unit.
	p.advance(time.Second)
	_, err = p.st.Command(ctx, 1, b.ID, CmdHold, "controllo", operator, nil)
	must(t, err)
	if got := states(t, p, b.ID); got != "held load=complete heat=held mix=held hold=idle" {
		t.Fatalf("held: %s", got)
	}
	if w := p.written(); w != "2=0" {
		t.Errorf("hold wrote %q", w)
	}
	p.advance(time.Hour) // held: does not count
	must(t, p.st.Step(ctx, 1, b.ID))
	_, err = p.st.Command(ctx, 1, b.ID, CmdRestart, "", operator, nil)
	must(t, err)
	if w := p.written(); w != "2=1" {
		t.Errorf("restart wrote %q", w)
	}
	p.advance(500 * time.Millisecond)
	must(t, p.st.Step(ctx, 1, b.ID))
	if got := states(t, p, b.ID); got != "running load=complete heat=running mix=running hold=idle" {
		t.Fatalf("1.5 s of a 2 s timer: %s", got)
	}
	p.advance(600 * time.Millisecond)
	p.set(3, 1) // done
	must(t, p.st.Step(ctx, 1, b.ID))
	// hold waits for the temperature (pv >= 85).
	p.set(4, 80)
	must(t, p.st.Step(ctx, 1, b.ID))
	if got := states(t, p, b.ID); got != "running load=complete heat=complete mix=complete hold=idle" {
		t.Fatalf("waiting for the temperature: %s", got)
	}
	p.set(4, 85.2)
	must(t, p.st.Step(ctx, 1, b.ID))
	p.advance(5 * time.Second)
	must(t, p.st.Step(ctx, 1, b.ID))
	if got := states(t, p, b.ID); got != "complete load=complete heat=complete mix=complete hold=complete" {
		t.Fatalf("at the end: %s", got)
	}
	b, err = p.st.GetBatch(ctx, 1, b.ID)
	must(t, err)
	for _, ph := range b.Phases {
		if ph.Key == "mix" && (ph.RunSeconds < 2 || ph.RunSeconds > 2.2) {
			t.Errorf("mix ran %v s (the hour held left out)", ph.RunSeconds)
		}
	}
	if o, _ = p.st.MES.GetOrder(ctx, 1, *b.OrderID); o.Status != mes.StatusCompleted {
		t.Errorf("the order did not complete with the batch: %s", o.Status)
	}
	// The output's lot: the batch's own, made on the way, linked to the order.
	b, err = p.st.RecordMaterial(ctx, 1, b.ID, &MaterialInput{Material: "yog", Quantity: 188}, operator)
	must(t, err)
	if rec := b.Materials[1].Records; len(rec) != 1 || rec[0].LotCode != "L-001-yog" {
		t.Errorf("output lot: %+v", b.Materials[1].Records)
	}
	var links int
	must(t, p.db.QueryRowContext(ctx, `SELECT count(*) FROM lot_links WHERE order_id = $1`, *b.OrderID).Scan(&links))
	if links != 3 {
		t.Errorf("%d lot links on the order, want 3", links)
	}
	lot, err := p.st.MES.LotByCode(ctx, 1, "M-OK")
	must(t, err)
	tr, err := p.st.MES.TraceLot(ctx, 1, lot.ID, "forward", 5, false)
	must(t, err)
	if len(tr.Nodes) < 3 {
		t.Errorf("the milk's trace reaches %d nodes", len(tr.Nodes))
	}

	// Release: refused with deviations open, then signed.
	if _, err = p.st.Release(ctx, 1, b.ID, "", qa, nil); !errors.As(err, &conf) || conf.Code != "open_deviations" {
		t.Fatalf("released with deviations open: %v", err)
	}
	for _, d := range b.Deviations {
		if d.Status == "open" {
			_, err = p.st.CloseDeviation(ctx, 1, b.ID, d.ID, "valutato", qa)
			must(t, err)
		}
	}
	sig := int64(5)
	b, err = p.st.Release(ctx, 1, b.ID, "conforme", qa, &sig)
	must(t, err)
	if b.ReleasedBy != "qa" || b.SignatureID == nil {
		t.Errorf("released: %+v", b)
	}
	if _, err = p.st.AddComment(ctx, 1, b.ID, "dopo", "", operator); !errors.As(err, &conf) {
		t.Errorf("a note after the release: %v", err)
	}
	rc, author, err := p.st.ReleaseContentOf(ctx, 1, b.ID)
	must(t, err)
	if rc.Events != b.EBRSeq-1 || author != operator.ID {
		t.Errorf("release content %+v, author %d", rc, author)
	}

	// The record: every kind there, the chain holds, the audit has it.
	events, err := p.st.Events(ctx, 1, b.ID)
	must(t, err)
	kinds := map[string]int{}
	for _, e := range events {
		kinds[e.Kind]++
	}
	for _, k := range []string{EvCreated, EvCommand, EvPhase, EvDownload, EvWrite, EvConfirm, EvDeviation, EvDevClosed, EvMaterial, EvState, EvOrder, EvRelease} {
		if kinds[k] == 0 {
			t.Errorf("no %s event in the record: %v", k, kinds)
		}
	}
	v, err := p.st.Verify(ctx, 1, b.ID)
	must(t, err)
	if !v.OK || v.Events != len(events) || v.Head != b.EBRHash {
		t.Fatalf("verification: %+v", v)
	}
	var audited int
	must(t, p.db.QueryRowContext(ctx, `SELECT count(*) FROM audit_logs WHERE org_id = 1 AND action LIKE 'batch.%' AND details->>'batch_id' = $1`,
		fmt.Sprint(b.ID)).Scan(&audited))
	if audited != len(events) {
		t.Errorf("%d audit records for %d events", audited, len(events))
	}
	if _, err = p.db.ExecContext(ctx, `UPDATE batch_events SET by_user = 'eve' WHERE batch_id = $1 AND seq = 3`, b.ID); err == nil {
		t.Fatal("the record was changed")
	}
	if _, err = p.db.ExecContext(ctx, `DELETE FROM batch_events WHERE batch_id = $1`, b.ID); err == nil {
		t.Fatal("the record was deleted")
	}
	// Behind the trigger's back (a database owner): found at its event.
	_, err = p.db.ExecContext(ctx, `ALTER TABLE batch_events DISABLE TRIGGER batch_events_append_only`)
	must(t, err)
	_, err = p.db.ExecContext(ctx, `UPDATE batch_events SET data = jsonb_set(data, '{values,ph}', '"7.0"') WHERE batch_id = $1 AND kind = 'confirm'`, b.ID)
	must(t, err)
	v, err = p.st.Verify(ctx, 1, b.ID)
	must(t, err)
	var confirmSeq int
	for _, e := range events {
		if e.Kind == EvConfirm {
			confirmSeq = e.Seq
		}
	}
	if v.OK || v.BrokenAt != confirmSeq {
		t.Errorf("an altered pH found at %d (%s), want %d", v.BrokenAt, v.Reason, confirmSeq)
	}
	// The PDF of the record.
	doc, err := reports.Build(ctx, &reports.DBSource{DB: p.db, OrgID: 1}, RecordDefinition(b, "it"),
		&reports.Input{From: b.CreatedAt, To: time.Now(), GeneratedAt: time.Now()})
	must(t, err)
	if len(doc.Blocks) != 1 || len(doc.Blocks[0].Tables) < 6 {
		t.Fatalf("record report: %+v", doc.Blocks)
	}
	if !strings.Contains(fmt.Sprint(doc.Blocks[0].Tables[0].Rows), "NON integra") {
		t.Error("the report does not say the chain is broken")
	}
	if pdf, perr := reports.RenderPDF(doc); perr != nil || len(pdf) < 2000 {
		t.Errorf("PDF: %d bytes, %v", len(pdf), perr)
	}
	// Another organization: nothing of ours.
	if _, err = p.st.GetBatch(ctx, 2, b.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("rival reads our batch: %v", err)
	}
	if _, err = p.st.Command(ctx, 2, b2.ID, CmdStart, "", operator, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("rival starts our batch: %v", err)
	}
	if _, err = p.st.Events(ctx, 2, b.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("rival reads our record: %v", err)
	}
	if list, _ := p.st.ListBatches(ctx, 2, BatchFilter{}); len(list) != 0 {
		t.Errorf("rival lists %d batches", len(list))
	}
	if _, err = p.st.CreateBatch(ctx, 2, &BatchInput{RecipeID: r.ID}, operator); !errors.As(err, &inv) {
		t.Errorf("rival runs our recipe: %v", err)
	}
}

// A download the unit refuses holds the batch with a critical deviation;
// restarted, it is downloaded again. Abort writes the abort values and the
// order pauses.
func TestDownloadFailureAndAbort(t *testing.T) {
	p := newPlant(t)
	ctx := context.Background()
	_, r := approvedRecipe(t, p)
	b, err := p.st.CreateBatch(ctx, 1, &BatchInput{RecipeID: r.ID, Code: "F-1"}, operator)
	must(t, err)
	_, err = p.st.Command(ctx, 1, b.ID, CmdStart, "", operator, nil)
	must(t, err)
	must(t, p.st.Step(ctx, 1, b.ID))
	_, err = p.st.Confirm(ctx, 1, b.ID, "load", map[string]string{"ph": "7"}, "", operator, nil)
	must(t, err)
	p.mu.Lock()
	p.fail[1] = "illegal data value"
	p.mu.Unlock()
	must(t, p.st.Step(ctx, 1, b.ID))
	if got := states(t, p, b.ID); got != "held load=complete heat=held mix=held hold=idle" {
		t.Fatalf("after a refused download: %s", got)
	}
	b, err = p.st.GetBatch(ctx, 1, b.ID)
	must(t, err)
	if b.OpenDeviations != 1 || b.Deviations[0].Severity != "critical" || !strings.Contains(b.Deviations[0].Description, "illegal data value") {
		t.Errorf("deviation: %+v", b.Deviations)
	}
	p.mu.Lock()
	delete(p.fail, 1)
	p.mu.Unlock()
	p.written()
	_, err = p.st.Command(ctx, 1, b.ID, CmdRestart, "corretto", operator, nil)
	must(t, err)
	must(t, p.st.Step(ctx, 1, b.ID))
	if w := p.written(); !strings.Contains(w, "1=80 2=1") {
		t.Errorf("downloaded again: %q", w)
	}
	if got := states(t, p, b.ID); got != "running load=complete heat=running mix=running hold=idle" {
		t.Fatalf("restarted: %s", got)
	}
	_, err = p.st.Command(ctx, 1, b.ID, CmdAbort, "contaminazione", operator, nil)
	must(t, err)
	must(t, p.st.Step(ctx, 1, b.ID))
	if got := states(t, p, b.ID); got != "aborted load=complete heat=aborted mix=aborted hold=idle" {
		t.Fatalf("aborted: %s", got)
	}
	if w := p.written(); w != "2=0" {
		t.Errorf("abort wrote %q", w)
	}
	o, err := p.st.MES.GetOrder(ctx, 1, *b.OrderID)
	must(t, err)
	if o.Status != mes.StatusPaused {
		t.Errorf("the order of an aborted batch: %s", o.Status)
	}
	var conf *ConflictError
	if _, err = p.st.Command(ctx, 1, b.ID, CmdRestart, "", operator, nil); !errors.As(err, &conf) {
		t.Errorf("restarting an aborted batch: %v", err)
	}
	if v, verr := p.st.Verify(ctx, 1, b.ID); verr != nil || !v.OK {
		t.Errorf("verification: %+v %v", v, verr)
	}
	// The namespace heard each change.
	p.mu.Lock()
	ev := strings.Join(p.events, " ")
	p.mu.Unlock()
	for _, want := range []string{"command:running", "phase:held:heat=held", "command:aborting", "state:aborted"} {
		if !strings.Contains(ev, want) {
			t.Errorf("no %q in %s", want, ev)
		}
	}
}

// Two engines on one database (high availability) work a batch once: each
// phase downloaded once.
func TestTwoEngines(t *testing.T) {
	p := newPlant(t)
	ctx := context.Background()
	_, r := approvedRecipe(t, p)
	b, err := p.st.CreateBatch(ctx, 1, &BatchInput{RecipeID: r.ID, Code: "HA-1"}, operator)
	must(t, err)
	_, err = p.st.Command(ctx, 1, b.ID, CmdStart, "", operator, nil)
	must(t, err)
	must(t, p.st.Step(ctx, 1, b.ID))
	_, err = p.st.Confirm(ctx, 1, b.ID, "load", map[string]string{"ph": "7"}, "", operator, nil)
	must(t, err)
	other := &Store{DB: p.db, MES: p.st.MES, Now: p.st.Now, Hooks: p.st.Hooks}
	var wg sync.WaitGroup
	for _, s := range []*Store{p.st, other, p.st, other} {
		wg.Add(1)
		go func(s *Store) {
			defer wg.Done()
			s.Tick(ctx)
		}(s)
	}
	wg.Wait()
	if w := p.written(); w != "1=80 2=1" {
		t.Errorf("four ticks of two engines wrote %q, want one download", w)
	}
}

// finish brings a running batch to its end through the engine, as if its
// phases had run.
func finish(t *testing.T, p *plant, id int64) {
	t.Helper()
	_, err := p.db.ExecContext(context.Background(), `UPDATE batch_phases SET state = 'complete' WHERE batch_id = $1`, id)
	must(t, err)
	must(t, p.st.Step(context.Background(), 1, id))
	if b, err := p.st.GetBatch(context.Background(), 1, id); err != nil || b.Status != StateComplete {
		t.Fatalf("batch %d is %s (%v)", id, b.Status, err)
	}
}

// An order made in several batches: completed by the one that makes its
// quantity, not by the first; paused when a batch is stopped and nothing
// else of it runs, resumed by the next.
func TestAnOrderOfSeveralBatches(t *testing.T) {
	p := newPlant(t)
	ctx := context.Background()
	_, r := approvedRecipe(t, p)
	qty, uom := 400.0, "kg"
	o, err := p.st.MES.CreateOrder(ctx, 1, &mes.OrderInput{Code: strp("CAMPAGNA"), Quantity: &qty, UOM: &uom}, "t", "", 0, "")
	must(t, err)
	batch := func(code string) int64 {
		t.Helper()
		b, failed := p.st.CreateBatch(ctx, 1, &BatchInput{RecipeID: r.ID, Code: code, Size: 200, OrderID: &o.ID}, operator)
		must(t, failed)
		return b.ID
	}
	command := func(id int64, cmd string) {
		t.Helper()
		_, failed := p.st.Command(ctx, 1, id, cmd, "prova", operator, nil)
		must(t, failed)
		if cmd != CmdStart {
			must(t, p.st.Step(ctx, 1, id))
		}
	}
	is := func(when, want string) {
		t.Helper()
		got, failed := p.st.MES.GetOrder(ctx, 1, o.ID)
		must(t, failed)
		if got.Status != want {
			t.Errorf("%s: the order is %s, want %s", when, got.Status, want)
		}
	}
	first := batch("C-1")
	command(first, CmdStart)
	finish(t, p, first)
	is("200 of 400 kg made", mes.StatusRunning)

	stopped := batch("C-2")
	command(stopped, CmdStart)
	command(stopped, CmdStop)
	is("the second batch stopped", mes.StatusPaused)

	last := batch("C-3")
	command(last, CmdStart)
	is("the next batch started", mes.StatusRunning)
	finish(t, p, last)
	is("400 of 400 kg made", mes.StatusCompleted)

	// Nothing more under an order that ended.
	var conf *ConflictError
	if _, err = p.st.CreateBatch(ctx, 1, &BatchInput{RecipeID: r.ID, Code: "C-4", OrderID: &o.ID}, operator); !errors.As(err, &conf) ||
		conf.Code != "order_closed" {
		t.Errorf("a batch of a completed order: %v", err)
	}
	_, err = p.st.MES.ApplyAction(ctx, 1, o.ID, mes.ActionReopen, "t", "")
	must(t, err)
	late := batch("C-5")
	_, err = p.db.ExecContext(ctx, `UPDATE production_orders SET status = 'completed'`)
	must(t, err)
	if _, err = p.st.Command(ctx, 1, late, CmdStart, "", operator, nil); !errors.As(err, &conf) || conf.Code != "order_closed" {
		t.Errorf("a batch started under a completed order: %v", err)
	}
}

func TestOrderActionAfterABatch(t *testing.T) {
	order := func(status string, qty float64, uom string) *mes.Order {
		return &mes.Order{Status: status, Quantity: qty, UOM: uom}
	}
	kg := orderBatches{made: 200, uoms: []string{"kg"}, complete: 1}
	with := func(b orderBatches, f func(*orderBatches)) orderBatches { f(&b); return b }
	for _, c := range []struct {
		name    string
		batch   string
		o       *mes.Order
		batches orderBatches
		want    string
	}{
		{"its quantity made", StateComplete, order(mes.StatusRunning, 200, "kg"), kg, mes.ActionComplete},
		{"part of it", StateComplete, order(mes.StatusRunning, 201, "KG"), kg, ""},
		{"all of it, another batch waits", StateComplete, order(mes.StatusRunning, 200, "kg"), with(kg, func(b *orderBatches) { b.idle = 1 }), ""},
		{"no quantity: its batches ended", StateComplete, order(mes.StatusRunning, 0, ""), kg, mes.ActionComplete},
		{"no quantity: another runs", StateComplete, order(mes.StatusRunning, 0, ""), with(kg, func(b *orderBatches) { b.active = 1 }), ""},
		{"counted in pieces: somebody decides", StateComplete, order(mes.StatusRunning, 200, "pz"), kg, ""},
		{"no unit on the order", StateComplete, order(mes.StatusRunning, 200, ""), kg, mes.ActionComplete},
		{"paused by hand, made all the same", StateComplete, order(mes.StatusPaused, 200, "kg"), kg, mes.ActionComplete},
		{"stopped", StateStopped, order(mes.StatusRunning, 200, "kg"), orderBatches{}, mes.ActionPause},
		{"aborted, no quantity", StateAborted, order(mes.StatusRunning, 0, ""), orderBatches{}, mes.ActionPause},
		{"aborted while another runs", StateAborted, order(mes.StatusRunning, 200, "kg"), orderBatches{active: 1}, ""},
		{"aborted, paused already", StateAborted, order(mes.StatusPaused, 200, "kg"), orderBatches{}, ""},
		{"aborted before it started", StateAborted, order(mes.StatusReleased, 200, "kg"), orderBatches{}, ""},
		{"the last one dropped, the others made it", StateAborted, order(mes.StatusRunning, 200, "kg"), kg, mes.ActionComplete},
		{"completed already", StateComplete, order(mes.StatusCompleted, 200, "kg"), kg, ""},
	} {
		if got := orderAction(c.batch, c.o, c.batches); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
