package nis2reg

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/lib/pq"
)

// Reminder is a message about what is due: one a day per recipient at most,
// with every item that reached a threshold since the last one. A register
// imported with a hundred reviews to do is one message, not a hundred.
type Reminder struct {
	OrgID    int
	Name     string // the entity's
	Language string
	Items    []Due
	UserIDs  []int
	Channels []string
}

// Due is an item with the threshold it reached (0: overdue).
type Due struct {
	Deadline
	Threshold int
}

// Urgent: something is due by tomorrow, or overdue.
func (r *Reminder) Urgent() bool {
	for i := range r.Items {
		if r.Items[i].Threshold <= 1 {
			return true
		}
	}
	return false
}

func (r *Reminder) w(it, en string) string { return Text{It: it, En: en}.In(r.Language) }

var kindNames = map[string]Text{
	KindDuty:     {It: "Adempimento", En: "Duty"},
	KindDocument: {It: "Revisione del documento", En: "Document review"},
	KindSupplier: {It: "Riesame del fornitore", En: "Supplier review"},
	KindContract: {It: "Fine del contratto", En: "Contract end"},
	KindTraining: {It: "Formazione in scadenza", En: "Training expiring"},
}

func (r *Reminder) line(d *Due) string {
	b := kindNames[d.Kind].In(r.Language) + ": " + d.Title.In(r.Language)
	if d.Detail != "" {
		b += " (" + d.Detail + ")"
	}
	// One line, whatever was typed: it is also a mail's subject.
	return strings.Join(strings.Fields(b), " ")
}

// Subject is the reminder's one-line text.
func (r *Reminder) Subject() string {
	if len(r.Items) == 1 {
		d := &r.Items[0]
		if d.Threshold == 0 {
			return fmt.Sprintf(r.w("NIS2: %s — SCADUTO il %s", "NIS2: %s — OVERDUE since %s"), r.line(d), d.Due)
		}
		return fmt.Sprintf(r.w("NIS2: %s — entro il %s", "NIS2: %s — due by %s"), r.line(d), d.Due)
	}
	late := 0
	for i := range r.Items {
		if r.Items[i].Threshold == 0 {
			late++
		}
	}
	s := fmt.Sprintf(r.w("NIS2: %d scadenze nei registri", "NIS2: %d deadlines in the registers"), len(r.Items))
	if late > 0 {
		s += fmt.Sprintf(r.w(", %d scadute", ", %d overdue"), late)
	}
	return s
}

// Body is the reminder's text.
func (r *Reminder) Body() string {
	var b strings.Builder
	b.WriteString(r.Name + "\n\n")
	const max = 50
	for i := range r.Items {
		if i == max {
			fmt.Fprintf(&b, r.w("… e altre %d.\n", "… and %d more.\n"), len(r.Items)-max)
			break
		}
		d := &r.Items[i]
		when := fmt.Sprintf(r.w("entro il %s", "due by %s"), d.Due)
		switch {
		case d.Threshold == 0:
			when = fmt.Sprintf(r.w("SCADUTO il %s", "OVERDUE since %s"), d.Due)
		case d.DaysLeft == 0:
			when = r.w("scade oggi", "due today")
		}
		b.WriteString("- " + r.line(d) + ": " + when + "\n")
	}
	b.WriteString("\n" + r.w("I registri sono in OpenEdge, Sicurezza OT › Registri NIS2. Dopo un invio sul portale ACN segna l'adempimento come fatto e allega la ricevuta.",
		"The registers are in OpenEdge, OT security › NIS2 registers. After a submission on the ACN portal mark the duty as done and attach the receipt.") + "\n")
	return b.String()
}

// Notifier delivers a reminder; an error is recorded with its items, which
// are not tried again at the same threshold (the next one will be).
type Notifier func(ctx context.Context, r *Reminder) error

// sendHour is when the day's reminders go out, in the organization's time:
// nobody is woken up by a term in thirty days.
const sendHour = 8

// reached is the most urgent threshold an item has reached, if it reached it
// since the registers started: what was already behind when the module
// arrived (an upgrade, a page opened for the first time) is shown on the
// page, not sent.
func reached(d *Deadline, days []int, overdue bool, started string) (int, bool) {
	best, ok := 0, false
	if d.Overdue {
		if !overdue {
			return 0, false
		}
		// Overdue from the day after.
		return 0, addDays(d.Due, 1) >= started
	}
	for _, n := range days {
		if d.DaysLeft <= n && (!ok || n < best) {
			best, ok = n, true
		}
	}
	return best, ok && addDays(d.Due, -best) >= started
}

// RunResult says what a run did.
type RunResult struct {
	Organizations int
	Sent          int
}

// RunReminders sends the day's reminders: for each organization with them
// on, once a day after sendHour, the items that reached a threshold. The
// incident team's contacts get them all, on the channels of the incident
// settings; an item's owner who is not a contact gets its own by email and
// push. Organizations in skip (module off) are left out.
//
//nolint:gocyclo // per organization, per item, per recipient
func (s *Store) RunReminders(ctx context.Context, skipOrgs map[int]bool, notify Notifier) (RunResult, error) {
	var res RunResult
	orgs, err := s.reminderOrgs(ctx)
	if err != nil {
		return res, err
	}
	for _, org := range orgs {
		if skipOrgs[org] {
			continue
		}
		if s.now().In(s.team().Location(ctx, org)).Hour() < sendHour {
			continue
		}
		if err := s.start(ctx, org); err != nil {
			return res, err
		}
		// The day is taken by one run, whichever server makes it.
		today := s.Today(ctx, org)
		r, err := s.DB.ExecContext(ctx, `UPDATE nis2_register_settings SET last_run_on = $2 WHERE org_id = $1 AND (last_run_on IS NULL OR last_run_on < $2::date)`, org, today)
		if err != nil {
			return res, err
		}
		if n, _ := r.RowsAffected(); n == 0 {
			continue
		}
		res.Organizations++
		reg, err := s.load(ctx, org)
		if err != nil {
			return res, err
		}
		st := reg.settings
		started := st.StartedAt.In(s.team().Location(ctx, org)).Format(dayLayout)
		var due []Due
		items := reg.deadlines()
		for i := range items {
			d := &items[i]
			th, ok := reached(d, st.AlertDays, st.AlertOverdue, started)
			if !ok {
				continue
			}
			ins, ierr := s.DB.ExecContext(ctx, `INSERT INTO nis2_register_alerts (org_id, item, due_on, threshold) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`,
				org, d.Item, d.Due, th)
			if ierr != nil {
				return res, ierr
			}
			if n, _ := ins.RowsAffected(); n > 0 {
				due = append(due, Due{Deadline: *d, Threshold: th})
			}
		}
		if len(due) == 0 || notify == nil {
			continue
		}
		contacts, err := s.team().Contacts(ctx, org)
		if err != nil {
			return res, err
		}
		for _, rem := range split(due, contacts, reg.users, st.Channels) {
			rem.OrgID, rem.Name, rem.Language = org, st.EntityName, st.Language
			result := "sent"
			if err := notify(ctx, rem); err != nil {
				result = "error: " + err.Error()
			} else {
				res.Sent++
			}
			names := make([]string, 0, len(rem.Items))
			for i := range rem.Items {
				names = append(names, rem.Items[i].Item)
			}
			// The contacts' message comes first and is the one recorded.
			if _, err := s.DB.ExecContext(ctx, `UPDATE nis2_register_alerts SET result = $3 WHERE org_id = $1 AND item = ANY($2) AND result = ''`,
				org, pq.Array(names), result); err != nil {
				return res, err
			}
		}
	}
	return res, nil
}

// split makes the messages: everything to the contacts, then to each owner
// who is not one of them the owner's own items, on the personal channels
// only (the others belong to the whole organization and had the first). An
// owner who is no longer of the organization (users) gets nothing.
func split(due []Due, contacts []int, users map[int]string, channels []string) []*Reminder {
	out := []*Reminder{{Items: due, UserIDs: contacts, Channels: channels}}
	var personal []string
	for _, c := range channels {
		if c == "email" || c == "push" {
			personal = append(personal, c)
		}
	}
	if len(personal) == 0 {
		return out
	}
	isContact := map[int]bool{}
	for _, id := range contacts {
		isContact[id] = true
	}
	own := map[int][]Due{}
	for i := range due {
		if o := due[i].OwnerID; o != nil && !isContact[*o] && users[*o] != "" {
			own[*o] = append(own[*o], due[i])
		}
	}
	ids := make([]int, 0, len(own))
	for id := range own {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	for _, id := range ids {
		out = append(out, &Reminder{Items: own[id], UserIDs: []int{id}, Channels: personal})
	}
	return out
}

// reminderOrgs are the organizations with the reminders on: those that asked
// for them, and the essential and important entities that did not say no.
func (s *Store) reminderOrgs(ctx context.Context) ([]int, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT o.id FROM organizations o LEFT JOIN nis2_register_settings r ON r.org_id = o.id
		LEFT JOIN nis2_settings n ON n.org_id = o.id
		WHERE COALESCE(r.reminders, n.entity_type IN ('essential','important'), FALSE) ORDER BY o.id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
