package handlers

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/shifts"
)

// The history of the OEE is written by computing it: every hour the last two
// days again, because a gateway that was away sends what it kept once it is
// back, and any other period on demand (POST /api/oee/recompute).

const (
	// lateData is how far back the hourly job computes the history again.
	lateData = 48 * time.Hour
	// firstHistory is how far back it goes the first time, longestCatchUp
	// after a long stop.
	firstHistory   = 7 * 24 * time.Hour
	longestCatchUp = 31 * 24 * time.Hour
)

// oeePeriod is a period of the history: an hour, a day, or a shift.
type oeePeriod struct {
	history.Window
	size  string
	shift *int // of an hour: the one running at its middle
}

// oeeRow is what a line did (profile nil: all of them) in a period.
type oeeRow struct {
	*oeePeriod
	profile *int
	measure oeeMeasure
}

// known reports that the row says something: that its period was not planned,
// or how some of it went.
func (r *oeeRow) known() bool {
	return r.measure.Planned <= 0 || r.measure.Known > 0 || r.measure.Produced != nil || r.measure.Good != nil
}

// KeepHistory brings the history of every organization up to date: the last
// two days, and what is missing since the last row there is.
func (h *OEEHandler) KeepHistory(ctx context.Context, now time.Time) error {
	profiles, err := h.enabledProfiles(ctx, nil, nil)
	if err != nil {
		return err
	}
	seen := map[int]bool{}
	var orgs []int
	for i := range profiles {
		if org := profiles[i].OrgID; !seen[org] {
			seen[org] = true
			orgs = append(orgs, org)
		}
	}
	if len(orgs) == 0 {
		// The platform's settings: they are the organization's when there is
		// only one, else nobody's (0).
		sole, err := soleOrganization(ctx, h.db)
		if err != nil {
			return err
		}
		orgs = append(orgs, idOrZero(sole))
	}
	// The history of an organization that switched the OEE off stays as it is.
	off := modules.OrgsWithout(ctx, h.db, modules.OEE)
	var failed error
	for _, org := range orgs {
		if off[org] {
			continue
		}
		from, err := h.historyFrom(ctx, org, now)
		if err == nil {
			_, err = h.recompute(ctx, org, from, now, now)
		}
		if err != nil && failed == nil {
			failed = fmt.Errorf("organization %d: %w", org, err)
		}
	}
	return failed
}

// historyFrom is since when the history of an organization has to be
// computed.
func (h *OEEHandler) historyFrom(ctx context.Context, org int, now time.Time) (time.Time, error) {
	var last sql.NullTime
	if err := h.db.QueryRowContext(ctx, `SELECT MAX(bucket_start) FROM oee_history
		WHERE bucket_size = 'hour' AND org_id IS NOT DISTINCT FROM NULLIF($1, 0)`, org).Scan(&last); err != nil {
		return now, fmt.Errorf("reading the OEE history: %w", err)
	}
	from := now.Add(-firstHistory)
	if last.Valid {
		from = last.Time
		if late := now.Add(-lateData); late.Before(from) {
			from = late
		}
	}
	if first := now.Add(-longestCatchUp); from.Before(first) {
		from = first
	}
	// A night shift is of the day it began: that one is computed too.
	list, err := shifts.Load(ctx, h.db, shifts.Scope{OrgID: org, All: org == 0})
	if err != nil {
		return now, fmt.Errorf("reading the shifts: %w", err)
	}
	if sh, start, _ := shifts.ActiveAtIn(list, from, h.zone(ctx, org)); sh != nil && start.Before(from) {
		from = start
	}
	return from, nil
}

// recompute works out the history of an organization (0: the platform's) in
// the days from and to are in, and answers how many rows it is made of. A day
// at a time: what is read of a tag, and what is held in memory, stay small.
func (h *OEEHandler) recompute(ctx context.Context, org int, from, to, now time.Time) (int, error) {
	loc := h.zone(ctx, org)
	if to.After(now) {
		to = now
	}
	cfgs, profiles, err := h.historyConfigs(ctx, org)
	if err != nil || len(cfgs) == 0 {
		return 0, err
	}
	list, err := shifts.Load(ctx, h.db, shifts.Scope{OrgID: org, All: org == 0})
	if err != nil {
		return 0, fmt.Errorf("reading the shifts: %w", err)
	}
	n := 0
	from = from.In(loc)
	for d := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, loc); d.Before(to); {
		next := time.Date(d.Year(), d.Month(), d.Day()+1, 0, 0, 0, 0, loc)
		rows, err := h.day(ctx, cfgs, profiles, list, history.Window{From: d, To: next}, now)
		if err != nil {
			return n, err
		}
		written, err := h.writeDay(ctx, org, profiles, rows, d, next)
		if err != nil {
			return n, fmt.Errorf("writing the OEE history: %w", err)
		}
		n += written
		d = next
	}
	return n, nil
}

// historyConfigs are the lines an organization's history is of: its enabled
// profiles, or the platform's settings (profile nil) when there are none.
func (h *OEEHandler) historyConfigs(ctx context.Context, org int) (cfgs []oeeConfig, ids []*int, err error) {
	var filter *int
	if org > 0 {
		filter = &org
	}
	profiles, err := h.enabledProfiles(ctx, filter, nil)
	if err != nil {
		return nil, nil, err
	}
	for i := range profiles {
		cfgs, ids = append(cfgs, profiles[i].config()), append(ids, &profiles[i].ID)
	}
	if len(cfgs) > 0 {
		return cfgs, ids, nil
	}
	cfg, err := h.legacyConfigFor(ctx, filter)
	if err != nil || cfg == nil {
		return nil, nil, err
	}
	return []oeeConfig{*cfg}, []*int{nil}, nil
}

// periodsOf are the periods that begin in a day: its hours that have ended,
// the day itself and its shifts, a night shift whole. Those that have not
// begun are not there.
func periodsOf(day history.Window, list []shifts.Shift, now time.Time) []oeePeriod {
	loc := day.From.Location()
	out := []oeePeriod{{Window: day, size: bucketDay}}
	for i := range list {
		// Wide enough for the shift to be whole, and for those of the day
		// before and after, which are not of this day.
		for _, s := range shifts.SpansIn(list[i:i+1], day.From.AddDate(0, 0, -1), day.To.AddDate(0, 0, 2), loc) {
			if !s.From.Before(day.From) && s.From.Before(day.To) && s.From.Before(now) {
				out = append(out, oeePeriod{Window: history.Window{From: s.From, To: s.To}, size: bucketShift, shift: &list[i].ID})
			}
		}
	}
	for from := day.From; from.Before(day.To); {
		to := from.Add(time.Hour)
		if to.After(day.To) {
			to = day.To
		}
		if to.After(now) {
			break
		}
		p := oeePeriod{Window: history.Window{From: from, To: to}, size: bucketHour}
		if sh, _, _ := shifts.ActiveAtIn(list, from.Add(to.Sub(from)/2), loc); sh != nil {
			id := sh.ID
			p.shift = &id
		}
		out = append(out, p)
		from = to
	}
	return out
}

// day works out the rows of a day.
func (h *OEEHandler) day(ctx context.Context, cfgs []oeeConfig, profiles []*int, list []shifts.Shift, day history.Window, now time.Time) ([]oeeRow, error) {
	periods := periodsOf(day, list, now)
	windows := make([]history.Window, len(periods))
	for i := range periods {
		windows[i] = periods[i].Window
	}
	var out []oeeRow
	of := make([][]oeeMeasure, len(periods)) // of all the lines
	for i := range cfgs {
		m, err := h.measure(ctx, &cfgs[i], windows)
		if err != nil {
			return nil, err
		}
		for p := range periods {
			of[p] = append(of[p], m[p])
			if profiles[i] != nil {
				out = append(out, oeeRow{oeePeriod: &periods[p], profile: profiles[i], measure: m[p]})
			}
		}
	}
	for p := range periods {
		if periods[p].size == bucketShift && profiles[0] != nil {
			continue // pooled when they are read (OEEHandler.period)
		}
		all := of[p][0]
		if profiles[0] != nil {
			all = lines(of[p])
		}
		out = append(out, oeeRow{oeePeriod: &periods[p], measure: all})
	}
	return out, nil
}

// writeDay replaces the rows of a day. A period nothing is known of any more
// (its readings are gone: the historian keeps them for so long) leaves the
// row there was; one that was not planned has none.
func (h *OEEHandler) writeDay(ctx context.Context, org int, profiles []*int, rows []oeeRow, from, to time.Time) (n int, err error) {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	// One at a time: the hourly job and a request may meet.
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('oee_history'), $1)`, org); err != nil {
		return 0, err
	}
	type key struct {
		profile, shift int
		size           string
		start          int64
	}
	of := func(profile, shift *int, size string, start time.Time) key {
		k := key{profile: idOrZero(profile), size: size, start: start.UnixMilli()}
		if size == bucketShift {
			k.shift = idOrZero(shift)
		}
		return k
	}
	kept := map[key]bool{}
	for i := range rows {
		if r := &rows[i]; !r.known() {
			kept[of(r.profile, r.shift, r.size, r.From)] = true
		}
	}
	old, err := storedRows(ctx, tx, org, profiles, from, to)
	if err != nil {
		return 0, err
	}
	var gone []int64
	there := map[key]bool{}
	for _, o := range old {
		k := of(o.profile, o.shift, o.size, o.start)
		if kept[k] && o.known {
			there[k] = true
			continue
		}
		gone = append(gone, o.id)
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM oee_history WHERE id = ANY($1)`, pq.Array(gone)); err != nil {
		return 0, err
	}
	insert, err := tx.PrepareContext(ctx, `
		INSERT INTO oee_history (profile_id, org_id, bucket_start, bucket_end, bucket_size, shift_id,
			oee, availability, performance, quality,
			planned_min, known_min, run_min, downtime_min, timed_min, ideal_min,
			pieces_produced, pieces_good, pieces_judged, pieces_passed,
			availability_source, performance_source, quality_source, notes)
		VALUES ($1, NULLIF($2, 0), $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24)
		ON CONFLICT DO NOTHING`)
	if err != nil {
		return 0, err
	}
	defer func() { _ = insert.Close() }()
	for i := range rows {
		r := &rows[i]
		m := &r.measure
		if m.Planned <= 0 || there[of(r.profile, r.shift, r.size, r.From)] {
			continue
		}
		s := m.snapshot()
		if _, err := insert.ExecContext(ctx, r.profile, org, r.From, r.To, r.size, r.shift,
			s.OEE, s.Availability, s.Performance, s.Quality,
			m.Planned, m.Known, m.Run, m.Known-m.Run, m.Timed, m.Ideal,
			m.Produced, m.Good, m.Judged, m.Passed,
			m.Availability, m.Performance, m.Quality, pq.Array(s.Notes)); err != nil {
			return 0, err
		}
		n++
	}
	return n, tx.Commit()
}

// storedRow is a row there already is.
type storedRow struct {
	id             int64
	profile, shift *int
	size           string
	start          time.Time
	known          bool
}

// storedRows are the rows of a day of the lines that are being computed. The
// ones of a profile that is no longer in use stay as they are.
func storedRows(ctx context.Context, tx *sql.Tx, org int, profiles []*int, from, to time.Time) ([]storedRow, error) {
	ids := []int64{}
	for _, p := range profiles {
		if p != nil {
			ids = append(ids, int64(*p))
		}
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT id, profile_id, shift_id, bucket_size, bucket_start,
			COALESCE(known_min, 0) > 0 OR pieces_produced IS NOT NULL OR pieces_good IS NOT NULL
		FROM oee_history
		WHERE org_id IS NOT DISTINCT FROM NULLIF($1, 0) AND bucket_start >= $2 AND bucket_start < $3
		  AND (profile_id IS NULL OR profile_id = ANY($4))`, org, from, to, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []storedRow
	for rows.Next() {
		var r storedRow
		if err := rows.Scan(&r.id, &r.profile, &r.shift, &r.size, &r.start, &r.known); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
