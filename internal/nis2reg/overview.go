package nis2reg

import (
	"context"
	"sort"
)

// Kinds of a deadline.
const (
	KindDuty     = "duty"
	KindDocument = "document"
	KindSupplier = "supplier"
	KindContract = "contract"
	KindTraining = "training"
)

// Deadline is something due on a day, from any register: the list the page
// shows and the reminders are made from.
type Deadline struct {
	Kind string `json:"kind"`
	// Item names it: "duty:annual_update/2027", "document:4", "supplier:7".
	Item  string `json:"item"`
	Title Text   `json:"title"`
	// Detail says which one of the kind: the occurrence, the person.
	Detail   string `json:"detail,omitempty"`
	From     string `json:"from,omitempty"`
	Due      string `json:"due"`
	DaysLeft int    `json:"days_left"`
	Overdue  bool   `json:"overdue"`
	OwnerID  *int   `json:"owner_id"`
	Owner    string `json:"owner_name"`
}

// registers is everything an overview reads, once.
type registers struct {
	settings  *Settings
	today     string
	duties    []Duty
	documents []Document
	suppliers []Supplier
	trainings []Training
	services  []Service
	users     map[int]string
}

func (s *Store) load(ctx context.Context, org int) (*registers, error) {
	r := &registers{today: s.Today(ctx, org)}
	var err error
	if r.settings, err = s.GetSettings(ctx, org); err != nil {
		return nil, err
	}
	if r.duties, err = s.duties(ctx, org, r.settings); err != nil {
		return nil, err
	}
	if r.documents, err = s.documents(ctx, org, 0); err != nil {
		return nil, err
	}
	if r.suppliers, err = s.suppliers(ctx, org, 0); err != nil {
		return nil, err
	}
	if r.trainings, err = s.trainings(ctx, org, 0); err != nil {
		return nil, err
	}
	if r.services, err = s.services(ctx, org, 0, r.settings); err != nil {
		return nil, err
	}
	r.users, err = s.names(ctx, org)
	return r, err
}

// deadlines gathers what is due from every register, first due first. Pure.
//
//nolint:gocyclo // one block per register
func (r *registers) deadlines() []Deadline {
	out := []Deadline{}
	add := func(d *Deadline) {
		d.DaysLeft = daysBetween(r.today, d.Due)
		d.Overdue = d.Due < r.today
		out = append(out, *d)
	}
	for i := range r.duties {
		if d := &r.duties[i]; d.Status == StatusTodo && d.Due != "" {
			detail := d.EventNote
			if d.Rule == RuleYearly {
				detail = d.Occurrence
			}
			add(&Deadline{Kind: KindDuty, Item: KindDuty + ":" + d.Key + "/" + d.Occurrence, Title: d.Title, Detail: detail, From: d.From, Due: d.Due,
				OwnerID: d.OwnerID, Owner: d.OwnerName})
		}
	}
	same := func(s string) Text { return Text{It: s, En: s} }
	for i := range r.documents {
		if d := &r.documents[i]; !d.Retired && d.NextReviewOn != "" {
			add(&Deadline{Kind: KindDocument, Item: KindDocument + ":" + itoa(d.ID), Title: same(d.Title), Due: d.NextReviewOn, OwnerID: d.OwnerID, Owner: d.OwnerName})
		}
	}
	for i := range r.suppliers {
		x := &r.suppliers[i]
		if x.Ended {
			continue
		}
		if x.NextReviewOn != "" {
			add(&Deadline{Kind: KindSupplier, Item: KindSupplier + ":" + itoa(x.ID), Title: same(x.Name), Due: x.NextReviewOn, OwnerID: x.OwnerID, Owner: x.OwnerName})
		}
		if x.ContractEnd != "" && x.Relevant() {
			add(&Deadline{Kind: KindContract, Item: KindContract + ":" + itoa(x.ID), Title: same(x.Name), Detail: x.ContractRef, Due: x.ContractEnd, OwnerID: x.OwnerID, Owner: x.OwnerName})
		}
	}
	// A course taken again: only the last expiry of the same course counts.
	last := map[string]*Training{}
	for i := range r.trainings {
		t := &r.trainings[i]
		if t.Left {
			continue
		}
		k := t.person() + "\x00" + normHead(t.Course)
		if cur := last[k]; cur == nil || cur.ExpiresOn != "" && (t.ExpiresOn == "" || t.ExpiresOn > cur.ExpiresOn) {
			last[k] = t
		}
	}
	for _, t := range last {
		if t.ExpiresOn != "" {
			add(&Deadline{Kind: KindTraining, Item: KindTraining + ":" + itoa(t.ID), Title: same(t.Course), Detail: t.PersonName, Due: t.ExpiresOn,
				OwnerID: t.UserID, Owner: t.PersonName})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Due != out[j].Due {
			return out[i].Due < out[j].Due
		}
		return out[i].Item < out[j].Item
	})
	return out
}

// Deadlines lists what is due: overdue items and those due within days (0:
// all).
func (s *Store) Deadlines(ctx context.Context, org, days int, a *Actor) ([]Deadline, error) {
	if err := readable(a); err != nil {
		return nil, err
	}
	r, err := s.load(ctx, org)
	if err != nil {
		return nil, err
	}
	out := []Deadline{}
	list := r.deadlines()
	for i := range list {
		d := &list[i]
		if days <= 0 || d.DaysLeft <= days {
			out = append(out, *d)
		}
	}
	return out, nil
}

// Summary is the state of the registers at a glance.
type Summary struct {
	Today   string         `json:"today"`
	Overdue int            `json:"overdue"`
	Due30   int            `json:"due_30"`
	Duties  map[string]int `json:"duties"` // by state
	// ExpectedDocuments of ACN's list, and how many have a version in force.
	ExpectedDocuments int      `json:"expected_documents"`
	ApprovedDocuments int      `json:"approved_documents"`
	MissingDocuments  []string `json:"missing_documents"` // keys of the types
	Documents         int      `json:"documents"`
	Suppliers         int      `json:"suppliers"`
	RelevantSuppliers int      `json:"relevant_suppliers"`
	ToAssess          int      `json:"suppliers_to_assess"`
	ReviewsOverdue    int      `json:"supplier_reviews_overdue"`
	Trained           int      `json:"trained"` // people with valid training
	WithoutTraining   int      `json:"without_training"`
	Services          int      `json:"services"`
	Listed            bool     `json:"listed"` // the notice's day is set
	RemindersOn       bool     `json:"reminders_on"`
}

func (r *registers) summary() *Summary {
	out := &Summary{Today: r.today, Duties: map[string]int{}, MissingDocuments: []string{}, Listed: r.settings.ListedOn != "", RemindersOn: r.settings.RemindersOn,
		Documents: len(r.documents), Services: len(r.services)}
	due := r.deadlines()
	for i := range due {
		d := &due[i]
		if d.Overdue {
			out.Overdue++
		} else if d.DaysLeft <= 30 {
			out.Due30++
		}
	}
	for i := range r.duties {
		out.Duties[r.duties[i].State]++
	}
	inForce := map[string]bool{}
	for i := range r.documents {
		if d := &r.documents[i]; !d.Retired && d.Approved() != nil {
			inForce[d.Type] = true
		}
	}
	types := MustCatalog().DocumentTypes
	for i := range types {
		t := &types[i]
		out.ExpectedDocuments++
		if inForce[t.Key] {
			out.ApprovedDocuments++
		} else {
			out.MissingDocuments = append(out.MissingDocuments, t.Key)
		}
	}
	for i := range r.suppliers {
		x := &r.suppliers[i]
		if x.Ended {
			continue
		}
		out.Suppliers++
		if x.Relevant() {
			out.RelevantSuppliers++
		}
		if x.Relevance == "" {
			out.ToAssess++
		}
		if x.ReviewOverdue {
			out.ReviewsOverdue++
		}
	}
	valid := map[string]bool{}
	for i := range r.trainings {
		if r.trainings[i].Valid && !r.trainings[i].Left {
			valid[r.trainings[i].person()] = true
		}
	}
	out.Trained = len(valid)
	out.WithoutTraining = len(coverage(r.trainings, r.users).Without)
	return out
}

// Summary is the state of the registers at a glance.
func (s *Store) Summary(ctx context.Context, org int, a *Actor) (*Summary, error) {
	if err := readable(a); err != nil {
		return nil, err
	}
	r, err := s.load(ctx, org)
	if err != nil {
		return nil, err
	}
	return r.summary(), nil
}

// ---- evidence for the measures -------------------------------------------------

// Fact is what a register holds for a measure.
type Fact struct {
	Register string `json:"register"` // documents | suppliers | supplier_clauses | …
	Title    Text   `json:"title"`
	// Count of the entries, and how many of them are in order (approved,
	// complete, reviewed, valid).
	Count int `json:"count"`
	OK    int `json:"ok"`
	// OldestReview is the oldest approval, review or course among them.
	OldestReview string `json:"oldest_review,omitempty"`
	Overdue      int    `json:"overdue"`
}

// Evidence says, per measure code, what the registers hold. It states facts,
// not that the measure is met: that is the assessment's judgment.
type Evidence struct {
	AsOf  string            `json:"as_of"`
	Codes map[string][]Fact `json:"codes"`
	Ref   Ref               `json:"ref"`
}

func (f *Fact) seen(day string) {
	if day != "" && (f.OldestReview == "" || day < f.OldestReview) {
		f.OldestReview = day
	}
}

//nolint:gocyclo // one block per register
func (r *registers) evidence() *Evidence {
	cat := MustCatalog()
	out := &Evidence{AsOf: r.today, Codes: map[string][]Fact{}, Ref: cat.EvidenceRef}
	docs := map[string]*Fact{}
	codes := map[string]bool{}
	for i := range cat.DocumentTypes {
		for _, c := range cat.DocumentTypes[i].Codes {
			codes[c] = true
		}
	}
	for i := range r.documents {
		for _, c := range r.documents[i].MeasureCodes {
			codes[c] = true
		}
	}
	for c := range codes {
		docs[c] = &Fact{Register: "documents", Title: Text{It: "Documenti del registro", En: "Documents of the register"}}
	}
	for i := range r.documents {
		d := &r.documents[i]
		if d.Retired {
			continue
		}
		for _, c := range d.MeasureCodes {
			f := docs[c]
			f.Count++
			if v := d.Approved(); v != nil {
				f.OK++
				f.seen(v.ApprovedOn)
			}
			if d.ReviewOverdue {
				f.Overdue++
			}
		}
	}
	for c, f := range docs {
		out.Codes[c] = append(out.Codes[c], *f)
	}
	for _, def := range cat.Evidence {
		f := Fact{Register: def.Register, Title: def.Title}
		switch def.Register {
		case "suppliers", "supplier_clauses", "supplier_reviews":
			for i := range r.suppliers {
				x := &r.suppliers[i]
				if x.Ended || def.Register != "suppliers" && !x.Relevant() {
					continue
				}
				f.Count++
				switch def.Register {
				case "suppliers":
					if x.Relevance != "" && (x.ContactName != "" || x.ContactEmail != "") {
						f.OK++
					}
				case "supplier_clauses":
					if x.ClausesDone == len(cat.Clauses) {
						f.OK++
					}
					if x.ContractEnd != "" && x.ContractEnd < r.today {
						f.Overdue++
					}
				case "supplier_reviews":
					if x.LastReview != nil {
						f.seen(x.LastReview.ReviewedOn)
					}
					if x.ReviewOverdue {
						f.Overdue++
					} else if x.LastReview != nil {
						f.OK++
					}
				}
			}
		case "training", "training_specialist":
			valid, people := map[string]bool{}, map[string]bool{}
			for i := range r.trainings {
				t := &r.trainings[i]
				if t.Left || def.Register == "training_specialist" && t.RoleGroup != GroupSpecialist {
					continue
				}
				people[t.person()] = true
				if t.Valid {
					valid[t.person()] = true
					f.seen(t.HeldOn)
				}
			}
			f.Count, f.OK = len(people), len(valid)
			f.Overdue = f.Count - f.OK
		case "service_levels":
			f.Count = len(r.services)
			for i := range r.services {
				if r.services[i].Level != nil {
					f.OK++
				}
			}
		}
		out.Codes[def.Code] = append(out.Codes[def.Code], f)
	}
	return out
}

// Evidence is what the registers hold for each measure code.
func (s *Store) Evidence(ctx context.Context, org int, a *Actor) (*Evidence, error) {
	if err := readable(a); err != nil {
		return nil, err
	}
	r, err := s.load(ctx, org)
	if err != nil {
		return nil, err
	}
	return r.evidence(), nil
}
