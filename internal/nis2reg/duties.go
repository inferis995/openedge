package nis2reg

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strconv"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/nis2"
)

// Statuses a person records on an occurrence of a duty.
const (
	StatusTodo          = "todo"
	StatusDone          = "done"
	StatusNotApplicable = "not_applicable"
)

// States an occurrence shows, from its status and the day.
const (
	StateUpcoming      = "upcoming" // the window has not opened
	StateOpen          = "open"
	StateOverdue       = "overdue"
	StateDone          = "done"
	StateNotApplicable = "not_applicable"
	// StateNoDate: the term runs from the listing notice, whose day is not
	// in the settings.
	StateNoDate = "no_date"
)

// customPrefix marks the key of an organization's own duty: "custom:12".
const customPrefix = "custom:"

// Duty is an occurrence of a duty: a year's window, or the only one.
type Duty struct {
	Key         string `json:"key"`
	Occurrence  string `json:"occurrence"`
	CustomID    int64  `json:"custom_id,omitempty"`
	Rule        string `json:"rule"`
	Title       Text   `json:"title"`
	Description Text   `json:"description"`
	Refs        []Ref  `json:"refs"`
	// Uncertain: the day comes from the general rule, for a year the
	// determinations read do not cover.
	Uncertain bool   `json:"uncertain,omitempty"`
	From      string `json:"from"`
	Due       string `json:"due"`
	State     string `json:"state"`
	DaysLeft  *int   `json:"days_left,omitempty"`
	// Late: done after the end of the window.
	Late bool `json:"late,omitempty"`

	RecordID  int64  `json:"record_id,omitempty"`
	Status    string `json:"status"`
	Reason    string `json:"reason"`
	OwnerID   *int   `json:"owner_id"`
	OwnerName string `json:"owner_name"`
	EventOn   string `json:"event_on,omitempty"`
	EventNote string `json:"event_note,omitempty"`
	DoneOn    string `json:"done_on"`
	DoneBy    string `json:"done_by"`
	Note      string `json:"note"`
	Reference string `json:"reference"`
	UpdatedBy string `json:"updated_by,omitempty"`
	Receipts  []File `json:"receipts"`
}

// record is what the organization wrote on an occurrence.
type record struct {
	id                              int64
	key, occurrence                 string
	eventOn, eventNote              string
	status, reason                  string
	owner                           *int
	ownerName                       string
	doneOn, doneBy, note, reference string
	updatedBy                       string
}

// CustomDuty is a duty the organization added.
type CustomDuty struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Reference   string `json:"reference"`
	Recurrence  string `json:"recurrence"` // once | yearly
	StartOn     string `json:"start_on"`
	DueOn       string `json:"due_on"`
	OwnerID     *int   `json:"owner_id"`
	// Ended: no new occurrences; what was recorded stays.
	Ended bool `json:"ended"`
}

func (r *record) fill(d *Duty) {
	d.RecordID, d.Status, d.Reason, d.OwnerName = r.id, r.status, r.reason, r.ownerName
	if r.owner != nil {
		d.OwnerID = r.owner
	}
	d.EventOn, d.EventNote, d.DoneOn, d.DoneBy, d.Note, d.Reference, d.UpdatedBy = r.eventOn, r.eventNote, r.doneOn, r.doneBy, r.note, r.reference, r.updatedBy
}

func (d *Duty) settle(today string) {
	d.Receipts = []File{}
	if d.Status == "" {
		d.Status = StatusTodo
	}
	switch {
	case d.Status == StatusDone:
		d.State = StateDone
		d.Late = d.Due != "" && d.DoneOn > d.Due
		return
	case d.Status == StatusNotApplicable:
		d.State = StateNotApplicable
		return
	case d.Due == "":
		d.State = StateNoDate
		return
	case today > d.Due:
		d.State = StateOverdue
	case d.From != "" && today < d.From:
		d.State = StateUpcoming
	default:
		d.State = StateOpen
	}
	left := daysBetween(today, d.Due)
	d.DaysLeft = &left
}

// occurrences lays the calendar out: for each duty the years from the
// registers' first one to the next, the terms of the listing notice, the
// changes recorded, and the organization's own duties; each with what was
// recorded on it. Pure: tested without a database.
//
//nolint:gocyclo // one branch per rule
func occurrences(cat *Catalog, st *Settings, customs []CustomDuty, recs []record, today string) []Duty {
	byKey := map[string]*record{}
	minYear := yearOf(today)
	if y := st.StartedAt.Year(); y < minYear {
		minYear = y
	}
	for i := range recs {
		byKey[recs[i].key+"/"+recs[i].occurrence] = &recs[i]
	}
	out := []Duty{}
	used := map[string]bool{}
	add := func(d *Duty) {
		id := d.Key + "/" + d.Occurrence
		if used[id] {
			return
		}
		used[id] = true
		if r := byKey[id]; r != nil {
			r.fill(d)
		}
		if d.Refs == nil {
			d.Refs = []Ref{}
		}
		d.settle(today)
		out = append(out, *d)
	}
	// years of a yearly duty: those shown to everybody, and any other one
	// something was recorded on.
	years := func(key string) []int {
		set := map[int]bool{}
		for y := minYear; y <= yearOf(today)+1; y++ {
			set[y] = true
		}
		for i := range recs {
			if y, err := strconv.Atoi(recs[i].occurrence); err == nil && recs[i].key == key {
				set[y] = true
			}
		}
		list := make([]int, 0, len(set))
		for y := range set {
			list = append(list, y)
		}
		sort.Ints(list)
		return list
	}
	for i := range cat.Duties {
		def := &cat.Duties[i]
		mk := func(occ, from, due string) Duty {
			return Duty{Key: def.Key, Occurrence: occ, Rule: def.Rule, Title: def.Title, Description: def.Description, Refs: def.Refs, From: from, Due: due}
		}
		recorded := func(occ string) bool { return byKey[def.Key+"/"+occ] != nil }
		switch def.Rule {
		case RuleYearly:
			for _, y := range years(def.Key) {
				occ := strconv.Itoa(y)
				from, due := occ+"-"+def.From, occ+"-"+def.To
				asked := st.inScope() && y >= def.FirstYear && (!def.Listed || st.ListedOn == "" || due >= st.ListedOn)
				if !asked && !recorded(occ) {
					continue
				}
				d := mk(occ, from, due)
				add(&d)
			}
		case RuleListingYearEnd, RuleAfterListing:
			if !st.inScope() && !recorded(RuleOnce) {
				continue
			}
			d := mk(RuleOnce, st.ListedOn, "")
			if st.ListedOn != "" {
				y := yearOf(st.ListedOn)
				switch {
				case def.Rule == RuleListingYearEnd:
					d.Due = strconv.Itoa(y) + "-12-31"
				case def.Fixed[y] != "":
					d.Due = def.Fixed[y]
				default:
					d.Due = addMonths(st.ListedOn, def.Months)
					d.Uncertain = def.KnownUntil > 0 && y > def.KnownUntil
				}
			}
			add(&d)
		case RuleEvent:
			for j := range recs {
				if recs[j].key == def.Key {
					d := mk(recs[j].occurrence, recs[j].eventOn, addDays(recs[j].eventOn, def.Days))
					add(&d)
				}
			}
		}
	}
	for i := range customs {
		c := &customs[i]
		key := customPrefix + strconv.FormatInt(c.ID, 10)
		mk := func(occ, from, due string) Duty {
			d := Duty{Key: key, Occurrence: occ, CustomID: c.ID, Rule: c.Recurrence, Title: Text{It: c.Title, En: c.Title},
				Description: Text{It: c.Description, En: c.Description}, From: from, Due: due, OwnerID: c.OwnerID}
			if c.Reference != "" {
				d.Refs = []Ref{{Ref: c.Reference}}
			}
			return d
		}
		if c.Recurrence == RuleOnce {
			if !c.Ended || byKey[key+"/"+RuleOnce] != nil {
				d := mk(RuleOnce, c.StartOn, c.DueOn)
				add(&d)
			}
			continue
		}
		first := yearOf(c.DueOn)
		for _, y := range years(key) {
			occ := strconv.Itoa(y)
			if (y < first || c.Ended) && byKey[key+"/"+occ] == nil {
				continue
			}
			shift := (y - first) * 12
			d := mk(occ, addMonths(c.StartOn, shift), addMonths(c.DueOn, shift))
			add(&d)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].Due, out[j].Due
		if (a == "") != (b == "") {
			return a == ""
		}
		if a != b {
			return a < b
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// Duties lists the occurrences of the calendar and of the organization's own
// duties.
func (s *Store) Duties(ctx context.Context, org int, a *Actor) ([]Duty, error) {
	if err := readable(a); err != nil {
		return nil, err
	}
	st, err := s.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	return s.duties(ctx, org, st)
}

func (s *Store) duties(ctx context.Context, org int, st *Settings) ([]Duty, error) {
	customs, err := s.customDuties(ctx, org)
	if err != nil {
		return nil, err
	}
	recs, err := s.records(ctx, org)
	if err != nil {
		return nil, err
	}
	files, err := s.filesOf(ctx, org, ownerDuty)
	if err != nil {
		return nil, err
	}
	names, err := s.names(ctx, org)
	if err != nil {
		return nil, err
	}
	list := occurrences(MustCatalog(), st, customs, recs, s.Today(ctx, org))
	for i := range list {
		if f := files[list[i].RecordID]; list[i].RecordID > 0 && f != nil {
			list[i].Receipts = f
		}
		if list[i].OwnerID != nil && list[i].OwnerName == "" {
			list[i].OwnerName = names[*list[i].OwnerID]
		}
	}
	return list, nil
}

// names maps the organization's people to their names.
func (s *Store) names(ctx context.Context, org int) (map[int]string, error) {
	people, err := s.team().People(ctx, org)
	if err != nil {
		return nil, err
	}
	out := map[int]string{}
	for _, p := range people {
		out[p.ID] = p.Name
	}
	return out, nil
}

func (s *Store) customDuties(ctx context.Context, org int) ([]CustomDuty, error) {
	//nolint:gosec // G202: fixed column names, no text from outside
	rows, err := s.DB.QueryContext(ctx, `SELECT id, title, description, reference, recurrence, `+day("start_on")+`, `+day("due_on")+`, owner_user_id, ended
		FROM nis2_custom_duties WHERE org_id = $1 ORDER BY id`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []CustomDuty{}
	for rows.Next() {
		var c CustomDuty
		if err := rows.Scan(&c.ID, &c.Title, &c.Description, &c.Reference, &c.Recurrence, &c.StartOn, &c.DueOn, &c.OwnerID, &c.Ended); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) records(ctx context.Context, org int) ([]record, error) {
	//nolint:gosec // G202: fixed column names, no text from outside
	rows, err := s.DB.QueryContext(ctx, `SELECT r.id, r.duty_key, r.occurrence, `+day("r.event_on")+`, r.event_note, r.status, r.reason, r.owner_user_id,
		COALESCE(NULLIF(u.full_name, ''), u.username, ''), `+day("r.done_on")+`, r.done_by, r.note, r.reference, r.updated_by
		FROM nis2_duty_records r LEFT JOIN users u ON u.id = r.owner_user_id WHERE r.org_id = $1 ORDER BY r.id`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []record{}
	for rows.Next() {
		var r record
		if err := rows.Scan(&r.id, &r.key, &r.occurrence, &r.eventOn, &r.eventNote, &r.status, &r.reason, &r.owner, &r.ownerName,
			&r.doneOn, &r.doneBy, &r.note, &r.reference, &r.updatedBy); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Duty is one occurrence.
func (s *Store) Duty(ctx context.Context, org int, key, occurrence string, a *Actor) (*Duty, error) {
	list, err := s.Duties(ctx, org, a)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].Key == key && list[i].Occurrence == occurrence {
			return &list[i], nil
		}
	}
	return nil, nis2.ErrNotFound
}

// DutyInput records something on an occurrence; nil leaves a field as it is.
type DutyInput struct {
	Status    *string `json:"status"`
	Reason    *string `json:"reason"`
	OwnerID   *int    `json:"owner_id"` // 0 removes the owner
	DoneOn    *string `json:"done_on"`
	DoneBy    *string `json:"done_by"`
	Note      *string `json:"note"`
	Reference *string `json:"reference"`
}

// Closes says whether the input closes the duty: that is a person's
// statement, which the API takes from a person's own session only.
func (in *DutyInput) Closes() bool {
	return in.Status != nil && *in.Status != StatusTodo
}

// SetDuty records on an occurrence of the calendar (managers).
//
//nolint:gocyclo // one check per field
func (s *Store) SetDuty(ctx context.Context, org int, key, occurrence string, in *DutyInput, a *Actor) (*Duty, error) {
	if err := writable(a); err != nil {
		return nil, err
	}
	d, err := s.Duty(ctx, org, key, occurrence, a)
	if err != nil {
		return nil, err
	}
	if in.Status != nil {
		if !oneOf(*in.Status, StatusTodo, StatusDone, StatusNotApplicable) {
			return nil, invalid("status: todo, done or not_applicable")
		}
		if *in.Status == StatusDone && d.Status != StatusDone {
			// Who marks it done, today, unless the request says otherwise.
			d.DoneOn, d.DoneBy = s.Today(ctx, org), a.Name
		}
		d.Status = *in.Status
	}
	for _, f := range []struct {
		dst, src *string
		max      int
		name     string
	}{{&d.Reason, in.Reason, 1000, "reason"}, {&d.DoneBy, in.DoneBy, 200, "done_by"}, {&d.Note, in.Note, 4000, "note"},
		{&d.Reference, in.Reference, 200, "reference"}} {
		if f.src != nil {
			*f.dst = *f.src
		}
		if err := text(f.dst, f.max, f.name); err != nil {
			return nil, err
		}
	}
	if in.DoneOn != nil {
		d.DoneOn = *in.DoneOn
	}
	if err := optDay(&d.DoneOn, "done_on"); err != nil {
		return nil, err
	}
	switch {
	case d.Status != StatusDone:
		d.DoneOn, d.DoneBy = "", ""
	case d.DoneOn == "" || d.DoneBy == "":
		return nil, invalid("a duty done has its day (done_on) and who did it (done_by)")
	case d.DoneOn > s.Today(ctx, org):
		return nil, invalid("done_on: not in the future")
	}
	if d.Status == StatusNotApplicable && d.Reason == "" {
		return nil, invalid("reason: say why the duty does not apply")
	}
	if in.OwnerID != nil {
		if err := s.checkOwner(ctx, org, in.OwnerID); err != nil {
			return nil, err
		}
		d.OwnerID = in.OwnerID
	}
	if err := s.start(ctx, org); err != nil {
		return nil, err
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO nis2_duty_records (org_id, duty_key, occurrence, status, reason, owner_user_id, done_on, done_by, note, reference, updated_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) ON CONFLICT (org_id, duty_key, occurrence) DO UPDATE SET status = EXCLUDED.status,
		reason = EXCLUDED.reason, owner_user_id = EXCLUDED.owner_user_id, done_on = EXCLUDED.done_on, done_by = EXCLUDED.done_by,
		note = EXCLUDED.note, reference = EXCLUDED.reference, updated_by = EXCLUDED.updated_by, updated_at = NOW()`,
		org, key, occurrence, d.Status, d.Reason, ownerArg(d.OwnerID), null(d.DoneOn), d.DoneBy, d.Note, d.Reference, a.Username); err != nil {
		return nil, err
	}
	return s.Duty(ctx, org, key, occurrence, a)
}

// AddEvent records a change that must be notified within the days of an
// event duty (managers): a new occurrence, due from that day.
func (s *Store) AddEvent(ctx context.Context, org int, key, on, note string, owner *int, a *Actor) (*Duty, error) {
	if err := writable(a); err != nil {
		return nil, err
	}
	def := MustCatalog().duty(key)
	if def == nil || def.Rule != RuleEvent {
		return nil, invalid("duty: not one that starts from a change")
	}
	on = strings.TrimSpace(on)
	if _, err := parseDay(on); err != nil {
		return nil, invalid("happened_on: a day, YYYY-MM-DD")
	}
	if on > s.Today(ctx, org) {
		return nil, invalid("happened_on: not in the future")
	}
	if err := text(&note, 1000, "note"); err != nil {
		return nil, err
	}
	if note == "" {
		return nil, invalid("note: say what changed")
	}
	if err := s.checkOwner(ctx, org, owner); err != nil {
		return nil, err
	}
	// Two changes of the same day are two occurrences.
	for n := 1; n <= 50; n++ {
		occ := on
		if n > 1 {
			occ += "-" + strconv.Itoa(n)
		}
		var id int64
		err := s.DB.QueryRowContext(ctx, `INSERT INTO nis2_duty_records (org_id, duty_key, occurrence, event_on, event_note, owner_user_id, updated_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT DO NOTHING RETURNING id`, org, key, occ, on, note, ownerArg(owner), a.Username).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return s.Duty(ctx, org, key, occ, a)
	}
	return nil, state("too many changes recorded on the same day")
}

// DeleteEvent removes a change recorded by mistake: only while nothing was
// done on it (managers).
func (s *Store) DeleteEvent(ctx context.Context, org int, key, occurrence string, a *Actor) error {
	if err := writable(a); err != nil {
		return err
	}
	d, err := s.Duty(ctx, org, key, occurrence, a)
	if err != nil {
		return err
	}
	if d.Rule != RuleEvent {
		return state("only a change recorded by hand can be removed")
	}
	if d.Status != StatusTodo || len(d.Receipts) > 0 {
		return state("this change was already handled: it stays in the register")
	}
	return found(s.DB.ExecContext(ctx, `DELETE FROM nis2_duty_records WHERE org_id = $1 AND id = $2`, org, d.RecordID))
}

// CustomDutyInput is a duty of the organization's own.
type CustomDutyInput struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Reference   string `json:"reference"`
	Recurrence  string `json:"recurrence"`
	StartOn     string `json:"start_on"`
	DueOn       string `json:"due_on"`
	OwnerID     *int   `json:"owner_id"`
	Ended       bool   `json:"ended"`
}

// Input is the duty as an input: what a partial change starts from.
func (c *CustomDuty) Input() *CustomDutyInput {
	return &CustomDutyInput{Title: c.Title, Description: c.Description, Reference: c.Reference, Recurrence: c.Recurrence, StartOn: c.StartOn,
		DueOn: c.DueOn, OwnerID: c.OwnerID, Ended: c.Ended}
}

// SaveCustomDuty adds (id 0) or changes a duty of the organization's own
// (managers).
func (s *Store) SaveCustomDuty(ctx context.Context, org int, id int64, in *CustomDutyInput, a *Actor) (int64, error) {
	if err := writable(a); err != nil {
		return 0, err
	}
	for _, f := range []struct {
		p    *string
		max  int
		name string
	}{{&in.Title, 200, "title"}, {&in.Description, 4000, "description"}, {&in.Reference, 300, "reference"}} {
		if err := text(f.p, f.max, f.name); err != nil {
			return 0, err
		}
	}
	if in.Title == "" {
		return 0, invalid("title: required")
	}
	if in.Recurrence == "" {
		in.Recurrence = RuleOnce
	}
	if !oneOf(in.Recurrence, RuleOnce, RuleYearly) {
		return 0, invalid("recurrence: once or yearly")
	}
	if err := optDay(&in.DueOn, "due_on"); err != nil {
		return 0, err
	}
	if in.DueOn == "" {
		return 0, invalid("due_on: required")
	}
	if err := optDay(&in.StartOn, "start_on"); err != nil {
		return 0, err
	}
	if in.StartOn == "" {
		in.StartOn = in.DueOn
	}
	if in.StartOn > in.DueOn {
		return 0, invalid("start_on: after due_on")
	}
	if in.Recurrence == RuleYearly && addMonths(in.StartOn, 12) <= in.DueOn {
		return 0, invalid("the window of a yearly duty is shorter than a year")
	}
	if err := s.checkOwner(ctx, org, in.OwnerID); err != nil {
		return 0, err
	}
	if id == 0 {
		err := s.DB.QueryRowContext(ctx, `INSERT INTO nis2_custom_duties (org_id, title, description, reference, recurrence, start_on, due_on, owner_user_id, ended, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`, org, in.Title, in.Description, in.Reference, in.Recurrence, in.StartOn, in.DueOn,
			ownerArg(in.OwnerID), in.Ended, a.Username).Scan(&id)
		return id, err
	}
	// The recurrence names the occurrences already recorded: it does not
	// change once there are some.
	var rec string
	if err := s.DB.QueryRowContext(ctx, `SELECT recurrence FROM nis2_custom_duties WHERE org_id = $1 AND id = $2`, org, id).Scan(&rec); err != nil {
		return 0, notFound(err)
	}
	if rec != in.Recurrence {
		if used, err := s.customUsed(ctx, org, id); err != nil {
			return 0, err
		} else if used {
			return 0, state("something was already recorded on this duty: its recurrence no longer changes")
		}
	}
	return id, found(s.DB.ExecContext(ctx, `UPDATE nis2_custom_duties SET title = $3, description = $4, reference = $5, recurrence = $6, start_on = $7,
		due_on = $8, owner_user_id = $9, ended = $10, updated_at = NOW() WHERE org_id = $1 AND id = $2`, org, id, in.Title, in.Description, in.Reference,
		in.Recurrence, in.StartOn, in.DueOn, ownerArg(in.OwnerID), in.Ended))
}

func (s *Store) customUsed(ctx context.Context, org int, id int64) (bool, error) {
	var used bool
	err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM nis2_duty_records WHERE org_id = $1 AND duty_key = $2)`,
		org, customPrefix+strconv.FormatInt(id, 10)).Scan(&used)
	return used, err
}

// DeleteCustomDuty removes a duty of the organization's own on which nothing
// was recorded; otherwise it is ended, not removed (managers).
func (s *Store) DeleteCustomDuty(ctx context.Context, org int, id int64, a *Actor) error {
	if err := writable(a); err != nil {
		return err
	}
	used, err := s.customUsed(ctx, org, id)
	if err != nil {
		return err
	}
	if used {
		return state("something was already recorded on this duty: end it instead of removing it")
	}
	return found(s.DB.ExecContext(ctx, `DELETE FROM nis2_custom_duties WHERE org_id = $1 AND id = $2`, org, id))
}

// CustomDuties lists the organization's own duties.
func (s *Store) CustomDuties(ctx context.Context, org int, a *Actor) ([]CustomDuty, error) {
	if err := readable(a); err != nil {
		return nil, err
	}
	return s.customDuties(ctx, org)
}

// AddReceipt keeps a receipt of an occurrence (managers).
func (s *Store) AddReceipt(ctx context.Context, org int, key, occurrence, filename string, data []byte, a *Actor) (*File, error) {
	d, err := s.SetDuty(ctx, org, key, occurrence, &DutyInput{}, a) // the record the file hangs on
	if err != nil {
		return nil, err
	}
	return addFile(ctx, s.DB, org, ownerDuty, d.RecordID, filename, data, a)
}

// Receipt reads a receipt.
func (s *Store) Receipt(ctx context.Context, org int, key, occurrence string, id int64, a *Actor) (*File, []byte, error) {
	d, err := s.Duty(ctx, org, key, occurrence, a)
	if err != nil {
		return nil, nil, err
	}
	return s.readFile(ctx, org, ownerDuty, d.RecordID, id)
}

// DeleteReceipt removes a receipt uploaded by mistake (managers): the duty
// must be open again first, a duty done keeps its proof.
func (s *Store) DeleteReceipt(ctx context.Context, org int, key, occurrence string, id int64, a *Actor) error {
	if err := writable(a); err != nil {
		return err
	}
	d, err := s.Duty(ctx, org, key, occurrence, a)
	if err != nil {
		return err
	}
	if d.Status != StatusTodo {
		return state("the duty is closed: open it again to change its receipts")
	}
	return found(s.DB.ExecContext(ctx, `DELETE FROM nis2_register_files WHERE org_id = $1 AND duty_id = $2 AND id = $3`, org, d.RecordID, id))
}
