package nis2reg

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/compliancetest"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/nis2"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// The registers against Postgres: Acme is organization 1 (alice manages, bob
// reads), Rival is organization 2 (eve).

var (
	alice = &Actor{UserID: 1, Username: "alice", Name: "Alice Rossi", Manager: true, Member: true}
	bob   = &Actor{UserID: 2, Username: "bob", Name: "Bob Bianchi", Member: true}
	eve   = &Actor{UserID: 3, Username: "eve", Name: "Eve Verdi", Manager: true, Member: true}
	bg    = context.Background()
)

func open(t *testing.T, today string) (*sql.DB, *Store) {
	t.Helper()
	conn := compliancetest.Open(t, compliancetest.Options{})
	compliancetest.Exec(t, conn, `CREATE TABLE ot_assets (id BIGSERIAL PRIMARY KEY, org_id INT NOT NULL, name TEXT NOT NULL)`,
		`INSERT INTO ot_assets (org_id, name) VALUES (1, 'PLC pressa'), (2, 'PLC rivale')`)
	db.MigrateAssessment(bg, conn)
	db.MigrateNIS2Incidents(bg, conn)
	db.MigrateNIS2Registers(bg, conn)
	db.MigrateNIS2Registers(bg, conn) // idempotent
	st := &Store{DB: conn}
	setDay(st, today)
	return conn, st
}

// setDay sets the clock at ten in the morning of the organization's day.
func setDay(st *Store, d string) {
	t := at(d).Add(10 * time.Hour)
	st.Now = func() time.Time { return t }
}

func must[T any](t *testing.T) func(v T, err error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func sp(s string) *string { return &s }

func TestDutiesRecorded(t *testing.T) {
	_, st := open(t, "2027-03-05")
	if _, err := st.SetDuty(bg, 1, "registration", "2027", &DutyInput{Status: sp(StatusDone)}, bob); !errors.Is(err, nis2.ErrForbidden) {
		t.Errorf("a reader closed a duty: %v", err)
	}
	if _, err := st.SetDuty(bg, 1, "registration", "1999", &DutyInput{Note: sp("x")}, alice); !errors.Is(err, nis2.ErrNotFound) {
		t.Errorf("an occurrence that does not exist: %v", err)
	}
	if _, err := st.SetDuty(bg, 1, "registration", "2027", &DutyInput{Status: sp(StatusNotApplicable)}, alice); !nis2.IsValidation(err) {
		t.Errorf("not applicable without a reason: %v", err)
	}
	other := 3
	if _, err := st.SetDuty(bg, 1, "registration", "2027", &DutyInput{OwnerID: &other}, alice); !nis2.IsValidation(err) {
		t.Errorf("a user of another organization as owner: %v", err)
	}
	f := must[*File](t)(st.AddReceipt(bg, 1, "registration", "2027", "../ricevuta.txt", []byte("prot. 1"), alice))
	d := must[*Duty](t)(st.SetDuty(bg, 1, "registration", "2027", &DutyInput{Status: sp(StatusDone), DoneOn: sp("2027-02-20"), Reference: sp("prot. 1")}, alice))
	if d.State != StateDone || d.Late || d.DoneBy != "Alice Rossi" || len(d.Receipts) != 1 || f.Filename != "ricevuta.txt" {
		t.Errorf("done: %+v, file %+v", d, f)
	}
	if err := st.DeleteReceipt(bg, 1, "registration", "2027", f.ID, alice); !nis2.IsState(err) {
		t.Errorf("the receipt of a closed duty: %v", err)
	}
	if _, _, err := st.Receipt(bg, 2, "registration", "2027", f.ID, eve); !errors.Is(err, nis2.ErrNotFound) {
		t.Errorf("another organization read the receipt: %v", err)
	}
	if d := must[*Duty](t)(st.Duty(bg, 2, "registration", "2027", eve)); d.RecordID != 0 {
		t.Errorf("another organization sees the record: %+v", d)
	}

	// Two changes on the same day are two terms.
	a := must[*Duty](t)(st.AddEvent(bg, 1, "change_14d", "2027-03-01", "nuovo IP", nil, alice))
	b := must[*Duty](t)(st.AddEvent(bg, 1, "change_14d", "2027-03-01", "nuovo dominio", nil, alice))
	if a.Due != "2027-03-15" || a.Occurrence == b.Occurrence {
		t.Errorf("changes: %+v %+v", a, b)
	}
	if err := st.DeleteEvent(bg, 2, "change_14d", a.Occurrence, eve); !errors.Is(err, nis2.ErrNotFound) {
		t.Errorf("another organization removed a change: %v", err)
	}
	if err := st.DeleteEvent(bg, 1, "change_14d", a.Occurrence, alice); err != nil {
		t.Error(err)
	}

	id := must[int64](t)(st.SaveCustomDuty(bg, 1, 0, &CustomDutyInput{Title: "Audit fornitori", Recurrence: RuleYearly, DueOn: "2027-06-30"}, alice))
	key := customPrefix + itoa(id)
	must[*Duty](t)(st.SetDuty(bg, 1, key, "2027", &DutyInput{Note: sp("in corso")}, alice))
	if err := st.DeleteCustomDuty(bg, 1, id, alice); !nis2.IsState(err) {
		t.Errorf("a duty with a record removed: %v", err)
	}
	if _, err := st.SaveCustomDuty(bg, 2, id, &CustomDutyInput{Title: "x", DueOn: "2027-06-30"}, eve); !errors.Is(err, nis2.ErrNotFound) {
		t.Errorf("another organization changed the duty: %v", err)
	}
}

//nolint:gocyclo // the life of a document
func TestDocuments(t *testing.T) {
	conn, st := open(t, "2027-03-05")
	d := must[*Document](t)(st.SaveDocument(bg, 1, 0, &DocumentInput{Type: "policies"}, alice))
	if d.Title != "Politiche di sicurezza informatica" || strings.Join(d.MeasureCodes, ",") != "GV.PO-01,GV.PO-02" {
		t.Errorf("from the type: %+v", d)
	}
	_, v1, err := st.SaveVersion(bg, 1, d.ID, 0, &VersionInput{Version: "1.0"}, alice)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = st.SaveVersion(bg, 1, d.ID, 0, &VersionInput{Version: "1.1"}, alice); !nis2.IsState(err) {
		t.Errorf("two drafts: %v", err)
	}
	ap := func() *Approval {
		return &Approval{ApproverName: "Consiglio di amministrazione", ApproverRole: "Organo di amministrazione", ApprovedOn: "2027-03-01"}
	}
	if _, err = st.Approve(bg, 1, d.ID, v1, ap(), alice); !nis2.IsState(err) {
		t.Errorf("approved without a document: %v", err)
	}
	must[*File](t)(st.SetVersionFile(bg, 1, d.ID, v1, "politica.txt", []byte("uno"), alice))
	must[*File](t)(st.SetVersionFile(bg, 1, d.ID, v1, "politica.txt", []byte("due"), alice))
	if _, err = st.Approve(bg, 1, d.ID, v1, ap(), bob); !errors.Is(err, nis2.ErrForbidden) {
		t.Errorf("a reader approved: %v", err)
	}
	if _, err = st.Approve(bg, 2, d.ID, v1, ap(), eve); !errors.Is(err, nis2.ErrNotFound) {
		t.Errorf("another organization approved: %v", err)
	}
	stale := ap()
	stale.SignedHash = "not the content"
	if _, err = st.Approve(bg, 1, d.ID, v1, stale, alice); !nis2.IsState(err) {
		t.Errorf("a draft changed after the signature: %v", err)
	}
	before, author, err := esign.Record(bg, conn, 1, RecordType, itoa(v1))
	if err != nil || author != 1 {
		t.Fatalf("record: author %d, %v", author, err)
	}
	if _, _, err = esign.Record(bg, conn, 2, RecordType, itoa(v1)); !errors.Is(err, esign.ErrNotFound) {
		t.Errorf("another organization's record: %v", err)
	}
	d = must[*Document](t)(st.Approve(bg, 1, d.ID, v1, ap(), alice))
	if v := d.Approved(); v == nil || v.ApproverName != "Consiglio di amministrazione" || v.RecordedBy != "alice" || d.NextReviewOn != "2028-03-01" {
		t.Errorf("approved: %+v", d)
	}

	// The approved version, its file and its history stay as they are.
	if _, _, err = st.SaveVersion(bg, 1, d.ID, v1, &VersionInput{Version: "9"}, alice); !nis2.IsState(err) {
		t.Errorf("an approved version changed: %v", err)
	}
	if _, err = st.SetVersionFile(bg, 1, d.ID, v1, "x.txt", []byte("tre"), alice); !nis2.IsState(err) {
		t.Errorf("the file of an approved version replaced: %v", err)
	}
	if err = st.DeleteDocument(bg, 1, d.ID, alice); !nis2.IsState(err) {
		t.Errorf("an approved document removed: %v", err)
	}
	for _, q := range []string{`UPDATE nis2_document_versions SET approver_name = 'x'`, `UPDATE nis2_document_versions SET state = 'draft'`,
		`DELETE FROM nis2_document_versions`, `DELETE FROM nis2_documents`, `UPDATE nis2_register_files SET data = 'x'`, `DELETE FROM nis2_register_files`} {
		if _, err = conn.ExecContext(bg, q); err == nil {
			t.Errorf("the database accepted: %s", q)
		}
	}

	// A new version replaces it; renaming the document leaves what was signed.
	_, v2, err := st.SaveVersion(bg, 1, d.ID, 0, &VersionInput{Version: "2.0", Location: "archivio, faldone 3"}, alice)
	if err != nil {
		t.Fatal(err)
	}
	none := ap()
	none.NextReviewOn = sp("")
	d = must[*Document](t)(st.Approve(bg, 1, d.ID, v2, none, alice))
	if len(d.Versions) != 2 || d.Versions[0].State != VersionApproved || d.Versions[1].State != VersionSuperseded || d.NextReviewOn != "" {
		t.Errorf("second version: %+v", d)
	}
	in := d.Input()
	in.Title = "Politica nuova"
	must[*Document](t)(st.SaveDocument(bg, 1, d.ID, in, alice))
	after, _, err := esign.Record(bg, conn, 1, RecordType, itoa(v1))
	if err != nil || esign.RecordHash(before) != esign.RecordHash(after) {
		t.Errorf("the signed content changed: %+v, %+v, %v", before, after, err)
	}
	if _, data, err := st.VersionFile(bg, 1, d.ID, v1, bob); err != nil || string(data) != "due" {
		t.Errorf("file: %q, %v", data, err)
	}
	if _, _, err := st.VersionFile(bg, 2, d.ID, v1, eve); !errors.Is(err, nis2.ErrNotFound) {
		t.Errorf("another organization read the file: %v", err)
	}
	if list := must[[]Document](t)(st.Documents(bg, 2, eve)); len(list) != 0 {
		t.Errorf("another organization's documents: %d", len(list))
	}
	// A deleted user does not block, nor does the organization's removal.
	compliancetest.Exec(t, conn, `UPDATE nis2_document_versions SET created_by_id = NULL`, `DELETE FROM organizations WHERE id = 1`)
}

func TestSuppliers(t *testing.T) {
	conn, st := open(t, "2027-03-05")
	in := &SupplierInput{Name: "Automazioni Srl", TaxCode: "01234567890", Country: "IT", CPVCodes: []string{"72000000-5"}, Relevance: RelevanceICT,
		ContactEmail: "sec@example.com", AssetIDs: &[]int64{1}}
	x := must[*Supplier](t)(st.SaveSupplier(bg, 1, 0, in, alice))
	if len(x.Assets) != 1 || x.Assets[0].Name != "PLC pressa" || !x.ReviewOverdue {
		t.Errorf("supplier: %+v", x)
	}
	in.AssetIDs = &[]int64{2}
	if _, err := st.SaveSupplier(bg, 1, x.ID, in, alice); !nis2.IsValidation(err) {
		t.Errorf("an asset of another organization linked: %v", err)
	}
	for what, err := range map[string]error{
		"read":   second(st.Supplier(bg, 2, x.ID, eve)),
		"change": second(st.SaveSupplier(bg, 2, x.ID, &SupplierInput{Name: "x"}, eve)),
		"review": second(st.AddReview(bg, 2, x.ID, &ReviewInput{Outcome: "acceptable"}, eve)),
		"delete": st.DeleteSupplier(bg, 2, x.ID, eve),
	} {
		if !errors.Is(err, nis2.ErrNotFound) {
			t.Errorf("%s from another organization: %v", what, err)
		}
	}
	x = must[*Supplier](t)(st.AddReview(bg, 1, x.ID, &ReviewInput{ReviewedOn: "2027-03-01", Outcome: "acceptable", NextReviewOn: "2028-03-01"}, alice))
	x = must[*Supplier](t)(st.AddReview(bg, 1, x.ID, &ReviewInput{ReviewedOn: "2026-03-01", Outcome: "actions", Note: "MFA sulla VPN", NextReviewOn: "2027-01-01"}, alice))
	if x.LastReview.ReviewedOn != "2027-03-01" || x.NextReviewOn != "2028-03-01" || x.ReviewOverdue {
		t.Errorf("an older review entered later moved the next one: %+v", x)
	}
	if err := st.DeleteSupplier(bg, 1, x.ID, alice); !nis2.IsState(err) {
		t.Errorf("a reviewed supplier removed: %v", err)
	}

	// With the inventory off the links are not shown and not lost.
	compliancetest.Exec(t, conn, `INSERT INTO organization_modules VALUES (1, 'ot_assets', false)`)
	up := x.Input()
	up.AssetIDs = &[]int64{}
	if x = must[*Supplier](t)(st.SaveSupplier(bg, 1, x.ID, up, alice)); len(x.Assets) != 0 {
		t.Errorf("assets shown with the inventory off: %+v", x.Assets)
	}
	compliancetest.Exec(t, conn, `DELETE FROM organization_modules WHERE module_key = 'ot_assets'`)
	if x = must[*Supplier](t)(st.Supplier(bg, 1, x.ID, bob)); len(x.Assets) != 1 {
		t.Errorf("links lost: %+v", x.Assets)
	}
}

func second[T any](_ T, err error) error { return err }

func TestSuppliersImport(t *testing.T) {
	_, st := open(t, "2027-03-05")
	must[*Supplier](t)(st.SaveSupplier(bg, 1, 0, &SupplierInput{Name: "Automazioni Srl", TaxCode: "01234567890", ContactPhone: "+39 02 1"}, alice))
	file := "Denominazione;Codice fiscale;Paese sede legale;Codici CPV;Criterio di rilevanza;Altro\n" +
		"Automazioni S.r.l.;01234567890;IT;72000000-5 48000000-8;Fornitura ICT;x\nNuvola SpA;09876543210;IE;72400000-4;fornitura non fungibile;y\n"
	if _, err := st.ImportSuppliers(bg, 1, "f.csv", []byte(file), false, bob); !errors.Is(err, nis2.ErrForbidden) {
		t.Errorf("a reader imported: %v", err)
	}
	res := must[*ImportResult](t)(st.ImportSuppliers(bg, 1, "f.csv", []byte(file), true, alice))
	if res.Created != 1 || res.Updated != 1 || len(res.Ignored) != 1 || len(must[[]Supplier](t)(st.Suppliers(bg, 1, alice))) != 1 {
		t.Errorf("trial: %+v", res)
	}
	must[*ImportResult](t)(st.ImportSuppliers(bg, 1, "f.csv", []byte(file), false, alice))
	list := must[[]Supplier](t)(st.Suppliers(bg, 1, alice))
	if len(list) != 2 || list[0].Name != "Automazioni S.r.l." || list[0].ContactPhone != "+39 02 1" || list[1].Relevance != RelevanceNonFungible {
		t.Errorf("imported: %+v", list)
	}
	// The whole register out and in again changes nothing.
	out, _, err := st.SuppliersCSV(bg, 1, ColumnsFull, "it", bob)
	if err != nil {
		t.Fatal(err)
	}
	res = must[*ImportResult](t)(st.ImportSuppliers(bg, 1, "f.csv", out, false, alice))
	again := must[[]Supplier](t)(st.Suppliers(bg, 1, alice))
	for i := range list {
		list[i].UpdatedAt, again[i].UpdatedAt = time.Time{}, time.Time{}
	}
	a, _ := json.Marshal(list)
	b, _ := json.Marshal(again)
	if res.Created != 0 || res.Updated != 2 || len(res.Errors) != 0 || !bytes.Equal(a, b) {
		t.Errorf("round trip: %+v\n%s\n%s", res, a, b)
	}
	// One wrong row and nothing is written.
	bad := "Denominazione;Codici CPV\nTerza;72000000\nQuarta;abc\nTerza;72000000\n"
	res = must[*ImportResult](t)(st.ImportSuppliers(bg, 1, "f.csv", []byte(bad), false, alice))
	if len(res.Errors) != 2 || res.Errors[0].Row != 3 || len(must[[]Supplier](t)(st.Suppliers(bg, 1, alice))) != 2 {
		t.Errorf("wrong file: %+v", res)
	}
	if list := must[[]Supplier](t)(st.Suppliers(bg, 2, eve)); len(list) != 0 {
		t.Errorf("another organization's suppliers: %d", len(list))
	}
}

//nolint:gocyclo // both registers, step by step
func TestTrainingAndServices(t *testing.T) {
	_, st := open(t, "2027-03-05")
	uid, other := 2, 3
	if _, err := st.SaveTraining(bg, 1, 0, &TrainingInput{UserID: &other, RoleGroup: GroupStaff, Course: "x", HeldOn: "2027-01-01"}, alice); !nis2.IsValidation(err) {
		t.Errorf("a user of another organization: %v", err)
	}
	tr := must[*Training](t)(st.SaveTraining(bg, 1, 0, &TrainingInput{UserID: &uid, RoleGroup: GroupStaff, Course: "Phishing", HeldOn: "2026-02-01", ExpiresOn: "2027-02-01"}, alice))
	f := must[*File](t)(st.AddTrainingFile(bg, 1, tr.ID, "attestato.txt", []byte("ok"), alice))
	if tr.PersonName != "Bob Bianchi" || tr.Valid {
		t.Errorf("training: %+v", tr)
	}
	if _, _, err := st.TrainingFile(bg, 2, tr.ID, f.ID, eve); !errors.Is(err, nis2.ErrNotFound) {
		t.Errorf("another organization read a certificate: %v", err)
	}
	if err := st.DeleteTraining(bg, 2, tr.ID, eve); !errors.Is(err, nis2.ErrNotFound) {
		t.Errorf("another organization removed a course: %v", err)
	}

	if _, err := st.SaveService(bg, 1, 0, &ServiceInput{Name: "Magazzino", MacroArea: "logistics"}, alice); !nis2.IsValidation(err) {
		t.Errorf("no model and no category: %v", err)
	}
	two := 2
	must[*Settings](t)(st.SaveSettings(bg, 1, &SettingsInput{ACNModel: &two}, alice))
	x := must[*Service](t)(st.SaveService(bg, 1, 0, &ServiceInput{Name: "Magazzino", MacroArea: "logistics", SiteIDs: []int{1},
		NewLevel: &NewLevel{Measure: "fermo", Threshold: "4 ore"}}, alice))
	if x.Category != "minimal" || len(x.Sites) != 1 || x.Level == nil || x.Level.Threshold != "4 ore" {
		t.Errorf("service: %+v", x)
	}
	// One list of expected levels, the incident module's.
	if in := must[*nis2.Settings](t)(st.team().GetSettings(bg, 1)); len(in.ServiceLevels) != 1 || in.ServiceLevels[0].Name != "Magazzino" {
		t.Errorf("incident settings: %+v", in.ServiceLevels)
	}
	in := x.Input()
	in.Category = "high"
	if _, err := st.SaveService(bg, 1, x.ID, in, alice); !nis2.IsValidation(err) {
		t.Errorf("another category without a reason: %v", err)
	}
	in = x.Input()
	in.SiteIDs = []int{2}
	if _, err := st.SaveService(bg, 1, x.ID, in, alice); !nis2.IsValidation(err) {
		t.Errorf("a site of another organization: %v", err)
	}
	if _, err := st.SaveService(bg, 2, x.ID, x.Input(), eve); err == nil {
		t.Error("another organization changed a service")
	}
	if err := st.DeleteService(bg, 2, x.ID, eve); !errors.Is(err, nis2.ErrNotFound) {
		t.Errorf("another organization removed a service: %v", err)
	}
	ev := must[*Evidence](t)(st.Evidence(bg, 1, bob))
	if f := ev.Codes["PR.AT-01"]; len(f) != 2 || f[1].Count != 1 || f[1].Overdue != 1 {
		t.Errorf("training evidence: %+v", f)
	}
	if f := ev.Codes["DE.CM-01"]; len(f) != 1 || f[0].OK != 1 {
		t.Errorf("service level evidence: %+v", f)
	}
	for _, lang := range []string{"it", "en"} {
		def := Template(lang)
		for i := range def.Sections {
			k, _ := reports.Registered(def.Sections[i].Type)
			b, err := k.Render(bg, &reports.SectionEnv{DB: st.DB, OrgID: 1, Language: lang}, &def.Sections[i])
			if err != nil || b.Title == "" {
				t.Errorf("section %s: %v", def.Sections[i].Type, err)
			}
		}
	}
}

// Each threshold once, one message a day, nothing of what was late before
// the registers started, nothing to an organization that is not in scope.
//
//nolint:gocyclo // day after day
func TestReminders(t *testing.T) {
	conn, st := open(t, "2027-01-20")
	var got []*Reminder
	run := func(d string) int {
		t.Helper()
		setDay(st, d)
		got = nil
		if _, err := st.RunReminders(bg, nil, func(_ context.Context, r *Reminder) error { got = append(got, r); return nil }); err != nil {
			t.Fatal(err)
		}
		return len(got)
	}
	if n := run("2027-01-20"); n != 0 {
		t.Errorf("%d reminders to organizations that are not NIS entities", n)
	}
	compliancetest.Exec(t, conn, `INSERT INTO nis2_settings (org_id, entity_type) VALUES (1, 'important')`,
		`INSERT INTO nis2_documents (org_id, doc_type, title, next_review_on, owner_user_id) VALUES (1, 'policies', 'Politiche', '2026-06-01', 2)`)
	if n := run("2027-01-21"); n != 0 {
		t.Errorf("a burst at the start: %+v", got[0].Items)
	}
	// 29 January: thirty days before the end of the registration.
	if n := run("2027-01-29"); n != 1 || len(got[0].Items) != 1 || got[0].Items[0].Item != "duty:registration/2027" || got[0].Items[0].Threshold != 30 || got[0].UserIDs[0] != 1 {
		t.Fatalf("thirty days: %d, %+v", n, got)
	}
	if n := run("2027-01-29") + run("2027-01-30"); n != 0 {
		t.Errorf("the same threshold twice: %d", n)
	}
	// Off for a month: only the most urgent threshold.
	two := 2
	must[*Duty](t)(st.SetDuty(bg, 1, "registration", "2027", &DutyInput{OwnerID: &two}, alice))
	if n := run("2027-02-27"); n != 2 || len(got[0].Items) != 1 || got[0].Items[0].Threshold != 1 || got[1].UserIDs[0] != 2 {
		t.Errorf("after a stop: %d, %+v", n, got)
	}
	if n := run("2027-03-01"); n != 2 || got[0].Items[0].Threshold != 0 {
		t.Errorf("overdue: %d", n)
	}
	if n := run("2027-03-02"); n != 0 {
		t.Errorf("overdue twice: %d", n)
	}
	// Before eight nothing goes out, and a module that is off sends nothing.
	must[int64](t)(st.SaveCustomDuty(bg, 1, 0, &CustomDutyInput{Title: "x", DueOn: "2027-03-05"}, alice))
	early := at("2027-03-04").Add(3 * time.Hour)
	st.Now = func() time.Time { return early }
	if res, err := st.RunReminders(bg, nil, nil); err != nil || res.Organizations != 0 {
		t.Errorf("before eight: %+v, %v", res, err)
	}
	setDay(st, "2027-03-04")
	if res, err := st.RunReminders(bg, map[int]bool{1: true}, nil); err != nil || res.Organizations != 0 {
		t.Errorf("module off: %+v, %v", res, err)
	}
	if n := run("2027-03-04"); n != 1 {
		t.Errorf("next day: %d", n)
	}
	off := false
	must[*Settings](t)(st.SaveSettings(bg, 1, &SettingsInput{Reminders: &off}, alice))
	if n := run("2027-03-06"); n != 0 {
		t.Errorf("reminders off: %d", n)
	}
}
