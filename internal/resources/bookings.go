package resources

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"
)

const bookingCols = `id, external_id, title, resource, customer, people, status, cancelled, start_at, end_at, estimated_start, estimated_end,
	actual_start, actual_end, from_at, to_at, source, updated_at`

func scanBooking(sc interface{ Scan(...interface{}) error }) (Booking, error) {
	var b Booking
	var people sql.NullInt64
	var ts [6]sql.NullTime
	if err := sc.Scan(&b.ID, &b.ExternalID, &b.Title, &b.Resource, &b.Customer, &people, &b.Status, &b.Cancelled, &ts[0], &ts[1], &ts[2],
		&ts[3], &ts[4], &ts[5], &b.From, &b.To, &b.Source, &b.UpdatedAt); err != nil {
		return b, err
	}
	b.People = intPtr(people)
	for i, p := range []**time.Time{&b.Start, &b.End, &b.EstimatedStart, &b.EstimatedEnd, &b.ActualStart, &b.ActualEnd} {
		if ts[i].Valid {
			t := ts[i].Time
			*p = &t
		}
	}
	return b, nil
}

// bookings reads the bookings of a condition.
func bookings(ctx context.Context, x querier, where string, args ...interface{}) ([]Booking, error) {
	rows, err := x.QueryContext(ctx, `SELECT `+bookingCols+` FROM resource_bookings `+where, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Booking{}
	for rows.Next() {
		b, err := scanBooking(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// BookingFilter narrows a list of bookings.
type BookingFilter struct {
	From, To time.Time
	Resource string
	Customer string
	// Not are the codes of the resources left out: those elsewhere than where
	// the account is limited to.
	Not []string
	// Limit is 0 for every one.
	Limit int
}

// ListBookings lists the bookings that take their resource at some time in
// [from, to), by time.
func (st *Store) ListBookings(ctx context.Context, org int, f *BookingFilter) ([]Booking, error) {
	if strings.ContainsRune(f.Resource+f.Customer, 0) {
		return []Booking{}, nil
	}
	q := `WHERE org_id = $1 AND to_at > $2 AND from_at < $3`
	args := []interface{}{org, f.From, f.To}
	if f.Resource != "" {
		args = append(args, code(f.Resource))
		q += fmt.Sprintf(" AND resource = $%d", len(args))
	}
	if f.Customer != "" {
		args = append(args, strings.TrimSpace(f.Customer))
		q += fmt.Sprintf(" AND lower(customer) = lower($%d)", len(args))
	}
	if len(f.Not) > 0 {
		args = append(args, pq.Array(f.Not))
		q += fmt.Sprintf(" AND resource <> ALL($%d)", len(args))
	}
	q += ` ORDER BY from_at, id`
	if f.Limit > 0 {
		q += fmt.Sprintf(" LIMIT %d", f.Limit)
	}
	return bookings(ctx, st.DB, q, args...)
}

// Customers are the names the bookings of [from, to) are charged to, each
// once, the last to book first; not are the codes of the resources left out.
func (st *Store) Customers(ctx context.Context, org int, from, to time.Time, not []string) ([]string, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT customer FROM resource_bookings WHERE org_id = $1 AND to_at > $2 AND from_at < $3 AND customer <> ''
		AND resource <> ALL($4) GROUP BY customer ORDER BY max(from_at) DESC, customer LIMIT 2000`, org, from, to, pq.Array(append([]string{}, not...)))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []string{}
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetBooking reads one booking.
func (st *Store) GetBooking(ctx context.Context, org int, id int64) (*Booking, error) {
	return oneBooking(ctx, st.DB, `WHERE id = $1 AND org_id = $2`, id, org)
}

func oneBooking(ctx context.Context, x querier, where string, args ...interface{}) (*Booking, error) {
	list, err := bookings(ctx, x, where, args...)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return &list[0], nil
}

// ImportResult says what an import did: the records read and, of the
// bookings they name, how many are new, changed or as they were.
type ImportResult struct {
	Records   int      `json:"records"`
	Created   int      `json:"created"`
	Updated   int      `json:"updated"`
	Unchanged int      `json:"unchanged"`
	Errors    int      `json:"errors"`
	Notes     []string `json:"notes,omitempty"`
	// UnknownResources are the codes the records name that no resource has
	// (the first 20): their bookings are kept, and switch nothing on.
	UnknownResources []string `json:"unknown_resources,omitempty"`
}

func (r *ImportResult) fail(format string, a ...interface{}) {
	r.Errors++
	if len(r.Notes) < 50 {
		r.Notes = append(r.Notes, fmt.Sprintf(format, a...))
	}
}

// chunk is how many bookings one transaction of an import touches.
const chunk = 1000

// Import stores records as bookings: new ones created, known ones updated in
// the fields the records carry, the same records again changing nothing.
func (st *Store) Import(ctx context.Context, org int, recs []Record, f *Format, source string) (*ImportResult, error) {
	return st.importAll(ctx, org, &Sheet{Records: recs}, f, source)
}

// importAll is Import, with the lines that could not be read told in the
// result.
func (st *Store) importAll(ctx context.Context, org int, sheet *Sheet, f *Format, source string) (*ImportResult, error) {
	s, err := st.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	res := &ImportResult{Records: len(sheet.Records) + len(sheet.Bad)}
	for _, e := range sheet.Bad {
		res.fail("%v", e)
	}
	byID := map[string][]*Change{}
	named := map[string]bool{}
	var ids []string
	for i, r := range sheet.Records {
		c, bad := r.Change(f, s.Location())
		if bad != nil {
			res.fail("%s: %v", sheet.place(i), bad)
			continue
		}
		id := c.Booking.ExternalID
		if byID[id] == nil {
			ids = append(ids, id)
		}
		byID[id] = append(byID[id], c)
		if c.Booking.Resource != "" {
			named[c.Booking.Resource] = true
		}
	}
	for len(ids) > 0 {
		n := min(chunk, len(ids))
		part := ids[:n]
		ids = ids[n:]
		if err = st.inTx(ctx, func(tx *sql.Tx) error { return importChunk(ctx, tx, org, part, byID, source, res) }); err != nil {
			return res, err
		}
	}
	res.UnknownResources, err = st.unknown(ctx, org, named)
	return res, err
}

// unknown is the first 20 of the codes that no resource has.
func (st *Store) unknown(ctx context.Context, org int, codes map[string]bool) ([]string, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT c FROM unnest($2::text[]) c WHERE NOT EXISTS (SELECT 1 FROM resources WHERE org_id = $1 AND code = c)
		ORDER BY c LIMIT 20`, org, pq.Array(slices.Collect(maps.Keys(codes))))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func importChunk(ctx context.Context, tx *sql.Tx, org int, ids []string, byID map[string][]*Change, source string, res *ImportResult) error {
	if err := lock(ctx, tx, org); err != nil {
		return err
	}
	s, err := settings(ctx, tx, org)
	if err != nil {
		return err
	}
	list, err := bookings(ctx, tx, `WHERE org_id = $1 AND external_id = ANY($2) FOR UPDATE`, org, pq.Array(ids))
	if err != nil {
		return err
	}
	stored := map[string]*Booking{}
	for i := range list {
		stored[list[i].ExternalID] = &list[i]
	}
	for _, id := range ids {
		var next Booking
		was := stored[id]
		if was != nil {
			next = *was
		}
		for _, c := range byID[id] {
			c.Merge(&next)
		}
		if err := next.validate(); err != nil {
			res.fail("%v", err)
			continue
		}
		if was != nil && same(was, &next) {
			res.Unchanged++
			continue
		}
		if was == nil || !sameTimes(was, &next) {
			next.From, next.To = next.Occupied(minutes(s.DefaultMin))
		}
		if was == nil || source != Manual {
			next.Source = source
		}
		if err := save(ctx, tx, org, &next); err != nil {
			return err
		}
		if was == nil {
			res.Created++
		} else {
			res.Updated++
		}
	}
	return nil
}

// save writes a booking (id 0: a new one).
func save(ctx context.Context, tx *sql.Tx, org int, b *Booking) error {
	args := []interface{}{org, b.ExternalID, b.Title, b.Resource, b.Customer, b.People, b.Status, b.Cancelled, b.Start, b.End, b.EstimatedStart,
		b.EstimatedEnd, b.ActualStart, b.ActualEnd, b.From, b.To, b.Source}
	if b.ID == 0 {
		return tx.QueryRowContext(ctx, `INSERT INTO resource_bookings (org_id, external_id, title, resource, customer, people, status, cancelled,
			start_at, end_at, estimated_start, estimated_end, actual_start, actual_end, from_at, to_at, source)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17) RETURNING id`, args...).Scan(&b.ID)
	}
	_, err := tx.ExecContext(ctx, `UPDATE resource_bookings SET title = $3, resource = $4, customer = $5, people = $6, status = $7, cancelled = $8,
		start_at = $9, end_at = $10, estimated_start = $11, estimated_end = $12, actual_start = $13, actual_end = $14, from_at = $15, to_at = $16,
		source = $17, updated_at = now() WHERE org_id = $1 AND external_id = $2`, args...)
	return err
}

// Manual is the source of a booking entered by hand. One of another system
// changed by hand keeps its own.
const Manual = "manual"

// Saved is a booking stored by hand.
type Saved struct {
	Booking
	New bool `json:"new"`
	// UnknownResource says no resource has the code given.
	UnknownResource bool `json:"unknown_resource,omitempty"`
	// Overlaps are the other bookings of the resource in the same time: a
	// resource may be shared, so they are told, not refused.
	Overlaps []Booking `json:"overlaps"`
}

// SaveBooking stores one booking given by its fields (RecordOf): a new one
// when it names none or one that is not there, else a change of the fields
// given.
func (st *Store) SaveBooking(ctx context.Context, org int, rec Record, source string) (*Saved, error) {
	if rec[FExternalID] == "" {
		id := make([]byte, 8)
		if _, err := rand.Read(id); err != nil {
			return nil, err
		}
		rec[FExternalID] = "oe-" + hex.EncodeToString(id)
	}
	res, err := st.Import(ctx, org, []Record{rec}, &Format{}, source)
	if err != nil {
		return nil, err
	}
	if res.Errors > 0 {
		return nil, invalid("%s", strings.TrimPrefix(res.Notes[0], "record 1: "))
	}
	b, err := oneBooking(ctx, st.DB, `WHERE org_id = $1 AND external_id = $2`, org, strings.TrimSpace(rec[FExternalID]))
	if err != nil {
		return nil, err
	}
	out := &Saved{Booking: *b, New: res.Created > 0, UnknownResource: len(res.UnknownResources) > 0, Overlaps: []Booking{}}
	if b.Resource != "" && !b.Cancelled {
		out.Overlaps, err = bookings(ctx, st.DB, `WHERE org_id = $1 AND resource = $2 AND to_at > $3 AND from_at < $4 AND id <> $5 AND NOT cancelled
			ORDER BY from_at, id LIMIT 20`, org, b.Resource, b.From, b.To, b.ID)
	}
	return out, err
}

// About is the codes of the resources a booking saved with these fields takes
// or took: the one it names, and the one of the booking it changes.
func (st *Store) About(ctx context.Context, org int, rec Record) ([]string, error) {
	var out []string
	if c := code(rec[FResource]); c != "" {
		out = append(out, c)
	}
	id := strings.TrimSpace(rec[FExternalID])
	if id == "" || strings.ContainsRune(id, 0) {
		return out, nil
	}
	b, err := oneBooking(ctx, st.DB, `WHERE org_id = $1 AND external_id = $2`, org, id)
	switch {
	case errors.Is(err, ErrNotFound):
		return out, nil
	case err != nil:
		return nil, err
	case b.Resource != "":
		out = append(out, b.Resource)
	}
	return out, nil
}

// DeleteBooking deletes a booking.
func (st *Store) DeleteBooking(ctx context.Context, org int, id int64) error {
	return affected(st.DB.ExecContext(ctx, `DELETE FROM resource_bookings WHERE id = $1 AND org_id = $2`, id, org))
}

// ---- the plan ---------------------------------------------------------------

// Plan is a resource's bookings, its windows and its commands over a period.
type Plan struct {
	Resource Resource  `json:"resource"`
	Bookings []Booking `json:"bookings"`
	Windows  []Window  `json:"windows"`
	Actions  []Action  `json:"actions"`
	// Before is the last command that went through before the period: on, off,
	// or "" for none.
	Before string `json:"before"`
	// Desired and Next are of now, also when it is not in the period.
	Desired string  `json:"desired"`
	Next    *Window `json:"next,omitempty"`
}

// Plan is a resource's plan over [from, to): the windows that touch it, with
// the bookings that call for them, and its commands.
func (st *Store) Plan(ctx context.Context, org int, r *Resource, s *Settings, from, to, now time.Time) (*Plan, error) {
	p := s.Params(r)
	margin := p.Lead + p.Lag + p.MergeGap
	list, err := st.ListBookings(ctx, org, &BookingFilter{From: from.Add(-margin), To: to.Add(margin), Resource: r.Code})
	if err != nil {
		return nil, err
	}
	actions, err := st.ListActions(ctx, org, r.ID, from, to)
	if err != nil {
		return nil, err
	}
	ws := within(Windows(list, p), from, to)
	out := &Plan{Resource: *r, Bookings: calling(list, ws), Windows: ws, Actions: actions}
	if out.Before, err = st.lastBefore(ctx, org, r.ID, from); err != nil {
		return nil, err
	}
	if now.Before(from) || to.Before(now.Add(24*time.Hour)) {
		// The windows of now are not all in the period.
		if list, err = st.ListBookings(ctx, org, &BookingFilter{From: now.Add(-margin), To: now.Add(margin + 24*time.Hour), Resource: r.Code}); err != nil {
			return nil, err
		}
		ws = Windows(list, p)
	}
	out.Desired, out.Next = Desired(r, ws, now), Next(ws, now)
	return out, nil
}

// within is the windows that touch [from, to).
func within(ws []Window, from, to time.Time) []Window {
	out := []Window{}
	for _, w := range ws {
		if w.End.After(from) && w.Start.Before(to) {
			out = append(out, w)
		}
	}
	return out
}

// calling is the bookings of the windows, and the cancelled ones among them.
func calling(list []Booking, ws []Window) []Booking {
	in := map[int64]bool{}
	for _, w := range ws {
		for _, id := range w.Bookings {
			in[id] = true
		}
	}
	out := []Booking{}
	for i := range list {
		if in[list[i].ID] || list[i].Cancelled {
			out = append(out, list[i])
		}
	}
	return out
}

// Desired is the state a resource should be in at now: the hand override
// while it lasts, else on within a window.
func Desired(r *Resource, ws []Window, now time.Time) string {
	if r.Mode == ModeOn || r.Mode == ModeOff {
		if r.ModeUntil == nil || now.Before(*r.ModeUntil) {
			return r.Mode
		}
	}
	if Due(ws, now) != nil {
		return ModeOn
	}
	return ModeOff
}

// Status is a resource with the state it should be in now, the window it is
// in and its next one.
type Status struct {
	Resource
	Desired string  `json:"desired"`
	Window  *Window `json:"window,omitempty"`
	Next    *Window `json:"next,omitempty"`
}

// Overview is every resource's status at now, its windows looked for within
// ahead of now, before and after; the bookings of all of them are one query.
func (st *Store) Overview(ctx context.Context, org int, now time.Time, ahead time.Duration) ([]Status, error) {
	s, err := st.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	list, err := st.ListResources(ctx, org)
	if err != nil {
		return nil, err
	}
	var margin time.Duration
	for i := range list {
		p := s.Params(&list[i])
		margin = max(margin, p.Lead+p.MergeGap, p.Lag+p.MergeGap)
	}
	margin += ahead + time.Second
	all, err := st.ListBookings(ctx, org, &BookingFilter{From: now.Add(-margin), To: now.Add(margin)})
	if err != nil {
		return nil, err
	}
	by := map[string][]Booking{}
	for i := range all {
		by[all[i].Resource] = append(by[all[i].Resource], all[i])
	}
	out := make([]Status, 0, len(list))
	for i := range list {
		r := &list[i]
		ws := Windows(by[r.Code], s.Params(r))
		out = append(out, Status{Resource: *r, Desired: Desired(r, ws, now), Window: Due(ws, now), Next: Next(ws, now)})
	}
	return out, nil
}

// Orgs lists the organizations with resources to command.
func (st *Store) Orgs(ctx context.Context) ([]int, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT DISTINCT org_id FROM resources WHERE enabled AND command_tag_id IS NOT NULL ORDER BY org_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []int
	for rows.Next() {
		var o int
		if err := rows.Scan(&o); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
