package mes

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/pagecursor"
)

// Reason is a node of an organization's downtime reason tree.
type Reason struct {
	ID        int    `json:"id"`
	ParentID  *int   `json:"parent_id,omitempty"`
	Code      string `json:"code"`
	Name      string `json:"name"`
	Category  string `json:"category"`
	OEELoss   string `json:"oee_loss"`
	Color     string `json:"color"`
	SortOrder int    `json:"sort_order"`
	Active    bool   `json:"active"`
}

var reasonCode = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,39}$`)

// ListReasons lists the organization's reasons (the tree, flat: parent_id
// links them).
func (s *Store) ListReasons(ctx context.Context, org int) ([]Reason, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, parent_id, code, name, category, oee_loss, color, sort_order, active
		FROM downtime_reasons WHERE org_id = $1 ORDER BY sort_order, code`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Reason{}
	for rows.Next() {
		var r Reason
		var p sql.NullInt64
		if err := rows.Scan(&r.ID, &p, &r.Code, &r.Name, &r.Category, &r.OEELoss, &r.Color, &r.SortOrder, &r.Active); err != nil {
			return nil, err
		}
		r.ParentID = intPtr(p)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) checkReason(ctx context.Context, org int, r *Reason, id int) error {
	r.Code, r.Name = strings.TrimSpace(r.Code), strings.TrimSpace(r.Name)
	if !reasonCode.MatchString(r.Code) {
		return invalid("code: 1 to 40 letters, digits, '.', '-' or '_'")
	}
	if r.Name == "" || len(r.Name) > 120 {
		return invalid("name: 1 to 120 characters")
	}
	if r.Category == "" {
		r.Category = CategoryUnplanned
	}
	if r.Category != CategoryPlanned && r.Category != CategoryUnplanned {
		return invalid("category: planned or unplanned")
	}
	if !ValidOEELoss(r.OEELoss) {
		return invalid("oee_loss: one of %s", strings.Join(OEELosses, ", "))
	}
	if r.ParentID != nil && *r.ParentID > 0 {
		// The parent is the organization's, and not the reason itself or
		// one of its descendants.
		p := *r.ParentID
		for depth := 0; p > 0; depth++ {
			if p == id || depth > 10 {
				return invalid("parent_id: the tree would loop or be deeper than 10 levels")
			}
			var next sql.NullInt64
			if err := s.DB.QueryRowContext(ctx, `SELECT parent_id FROM downtime_reasons WHERE id = $1 AND org_id = $2`, p, org).Scan(&next); err != nil {
				return invalid("parent_id: no such reason")
			}
			p = 0
			if next.Valid {
				p = int(next.Int64)
			}
		}
	} else {
		r.ParentID = nil
	}
	return nil
}

// SaveReason creates (id 0) or changes a reason.
func (s *Store) SaveReason(ctx context.Context, org, id int, r *Reason) (*Reason, error) {
	if err := s.checkReason(ctx, org, r, id); err != nil {
		return nil, err
	}
	var err error
	if id == 0 {
		err = s.DB.QueryRowContext(ctx, `INSERT INTO downtime_reasons (org_id, parent_id, code, name, category, oee_loss, color, sort_order, active)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`, org, nullInt(r.ParentID), r.Code, r.Name, r.Category, r.OEELoss,
			r.Color, r.SortOrder, r.Active).Scan(&id)
	} else {
		var res sql.Result
		res, err = s.DB.ExecContext(ctx, `UPDATE downtime_reasons SET parent_id=$3, code=$4, name=$5, category=$6, oee_loss=$7,
			color=$8, sort_order=$9, active=$10 WHERE id = $1 AND org_id = $2`, id, org, nullInt(r.ParentID), r.Code, r.Name,
			r.Category, r.OEELoss, r.Color, r.SortOrder, r.Active)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return nil, ErrNotFound
			}
		}
	}
	if err != nil {
		if pqUnique(err) {
			return nil, invalid("a reason with code %q exists already", r.Code)
		}
		return nil, err
	}
	r.ID = id
	return r, nil
}

// DeleteReason deletes a reason and its children; the stops it justified
// become unjustified again.
func (s *Store) DeleteReason(ctx context.Context, org, id int) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM downtime_reasons WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DefaultReasons is the tree a new organization may start from.
var DefaultReasons = []struct {
	Code, Name, Category, Loss, Parent string
}{
	{"BRK", "Guasti", CategoryUnplanned, "breakdown", ""},
	{"BRK.MEC", "Guasto meccanico", CategoryUnplanned, "breakdown", "BRK"},
	{"BRK.ELE", "Guasto elettrico", CategoryUnplanned, "breakdown", "BRK"},
	{"MAT", "Mancanza materiale", CategoryUnplanned, "breakdown", ""},
	{"QUA", "Problema qualità", CategoryUnplanned, "breakdown", ""},
	{"SET", "Cambio formato / setup", CategoryPlanned, "setup", ""},
	{"CLN", "Pulizia", CategoryPlanned, "", ""},
	{"BRE", "Pausa", CategoryPlanned, "", ""},
	{"MNT", "Manutenzione programmata", CategoryPlanned, "", ""},
}

// SeedReasons adds the default tree to an organization that has none.
func (s *Store) SeedReasons(ctx context.Context, org int) (int, error) {
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM downtime_reasons WHERE org_id = $1`, org).Scan(&n); err != nil {
		return 0, err
	}
	if n > 0 {
		return 0, invalid("the organization has reasons already")
	}
	ids := map[string]int{}
	for i, d := range DefaultReasons {
		r := &Reason{Code: d.Code, Name: d.Name, Category: d.Category, OEELoss: d.Loss, SortOrder: i * 10, Active: true}
		if d.Parent != "" {
			p := ids[d.Parent]
			r.ParentID = &p
		}
		saved, err := s.SaveReason(ctx, org, 0, r)
		if err != nil {
			return i, err
		}
		ids[d.Code] = saved.ID
	}
	return len(DefaultReasons), nil
}

// Detector configures how a machine's stops are detected.
type DetectorConfig struct {
	ID         int    `json:"id"`
	AssetID    int    `json:"asset_id"`
	AssetName  string `json:"asset_name,omitempty"`
	Source     string `json:"source"` // state | run_tag
	RunTagID   *int   `json:"run_tag_id,omitempty"`
	MinSeconds int    `json:"min_seconds"`
	Enabled    bool   `json:"enabled"`
	OrgID      int    `json:"-"`
}

// ListDetectors lists an organization's detectors (org 0: every
// organization's, for the runtime).
func (s *Store) ListDetectors(ctx context.Context, org int) ([]DetectorConfig, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT d.id, d.org_id, d.asset_id, a.name, d.source, d.run_tag_id, d.min_seconds, d.enabled
		FROM downtime_detectors d JOIN assets a ON a.id = d.asset_id AND a.org_id = d.org_id
		WHERE ($1 = 0 OR d.org_id = $1) ORDER BY a.name`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []DetectorConfig{}
	for rows.Next() {
		var d DetectorConfig
		var tag sql.NullInt64
		if err := rows.Scan(&d.ID, &d.OrgID, &d.AssetID, &d.AssetName, &d.Source, &tag, &d.MinSeconds, &d.Enabled); err != nil {
			return nil, err
		}
		d.RunTagID = intPtr(tag)
		out = append(out, d)
	}
	return out, rows.Err()
}

// SaveDetector creates or replaces a machine's detector.
func (s *Store) SaveDetector(ctx context.Context, org int, d *DetectorConfig) (*DetectorConfig, error) {
	if err := s.assetOf(ctx, org, d.AssetID); err != nil {
		return nil, err
	}
	if d.Source == "" {
		d.Source = "state"
	}
	switch d.Source {
	case "state":
		d.RunTagID = nil
	case "run_tag":
		if d.RunTagID == nil || *d.RunTagID <= 0 {
			return nil, invalid("run_tag_id: the tag that says the machine runs (true / non-zero)")
		}
		if err := s.tagOf(ctx, org, *d.RunTagID); err != nil {
			return nil, err
		}
	default:
		return nil, invalid("source: state (the machine's state, …/_state) or run_tag")
	}
	if d.MinSeconds < 0 || d.MinSeconds > 86400 {
		return nil, invalid("min_seconds: 0 to 86400")
	}
	err := s.DB.QueryRowContext(ctx, `INSERT INTO downtime_detectors (org_id, asset_id, source, run_tag_id, min_seconds, enabled)
		VALUES ($1,$2,$3,$4,$5,$6)
		ON CONFLICT (asset_id) DO UPDATE SET source = EXCLUDED.source, run_tag_id = EXCLUDED.run_tag_id,
			min_seconds = EXCLUDED.min_seconds, enabled = EXCLUDED.enabled
		WHERE downtime_detectors.org_id = EXCLUDED.org_id RETURNING id`,
		org, d.AssetID, d.Source, nullInt(d.RunTagID), d.MinSeconds, d.Enabled).Scan(&d.ID)
	if err != nil {
		return nil, err
	}
	s.kick()
	return d, nil
}

// DeleteDetector stops detecting a machine's downtime (its events stay).
func (s *Store) DeleteDetector(ctx context.Context, org, id int) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM downtime_detectors WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.kick()
	return nil
}

// DowntimeEvent is one stop of a machine.
type DowntimeEvent struct {
	ID          int64      `json:"id"`
	AssetID     int        `json:"asset_id"`
	AssetName   string     `json:"asset_name"`
	OrderID     *int64     `json:"order_id,omitempty"`
	OrderCode   string     `json:"order_code,omitempty"`
	ShiftID     *int       `json:"shift_id,omitempty"`
	ShiftName   string     `json:"shift_name,omitempty"`
	StartAt     time.Time  `json:"start_at"`
	EndAt       *time.Time `json:"end_at,omitempty"`
	Seconds     float64    `json:"seconds"`
	ReasonID    *int       `json:"reason_id,omitempty"`
	ReasonCode  string     `json:"reason_code,omitempty"`
	ReasonName  string     `json:"reason_name,omitempty"`
	Category    string     `json:"category"`
	OEELoss     string     `json:"oee_loss,omitempty"`
	State       string     `json:"state,omitempty"`
	Comment     string     `json:"comment,omitempty"`
	JustifiedBy string     `json:"justified_by,omitempty"`
	JustifiedAt *time.Time `json:"justified_at,omitempty"`
	Source      string     `json:"source"`
	PlannedTime bool       `json:"planned_time"`
	Justified   bool       `json:"justified"`

	// OperationID is the operation of a routing active on the machine when
	// it stopped: the stop is that operation's loss.
	OperationID   *int64 `json:"operation_id,omitempty"`
	OperationName string `json:"operation_name,omitempty"`
	// Custom are the stop's custom fields (every value stored; a handler
	// keeps those the caller sees).
	Custom map[string]interface{} `json:"custom"`
}

// DowntimeFilter narrows a list.
type DowntimeFilter struct {
	AssetID     int
	ShiftID     int
	ReasonID    int
	From, To    time.Time
	Unjustified bool
	OpenOnly    bool
	// IncludeUnplannedTime keeps the stops outside every shift (by default
	// they are not part of the analyses: nothing was planned then).
	IncludeUnplannedTime bool
	Limit                int
	// Custom filters and sorts by custom fields; Role is whose fields.
	Custom customfields.Query
	Role   string
	// Cursor continues the list after a page (newest first only).
	Cursor string
}

const downtimeCols = `e.id, e.asset_id, a.name, e.order_id, COALESCE(o.code, ''), e.shift_id, COALESCE(sh.name, ''),
	e.start_at, e.end_at, e.reason_id, COALESCE(r.code, ''), COALESCE(r.name, ''), COALESCE(r.category, 'unplanned'),
	COALESCE(NULLIF(r.oee_loss, ''), CASE WHEN e.reason_id IS NULL THEN 'unjustified_stop' ELSE '' END),
	e.state, e.comment, e.justified_by, e.justified_at, e.source, e.planned_time, e.operation_id, COALESCE(op.name, ''), e.custom`

const downtimeFrom = ` FROM downtime_events e JOIN assets a ON a.id = e.asset_id
	LEFT JOIN production_orders o ON o.id = e.order_id LEFT JOIN shifts sh ON sh.id = e.shift_id
	LEFT JOIN downtime_reasons r ON r.id = e.reason_id LEFT JOIN production_order_operations op ON op.id = e.operation_id `

func scanDowntime(sc interface{ Scan(...interface{}) error }, now time.Time) (*DowntimeEvent, error) {
	var e DowntimeEvent
	var order, shift, reason, op sql.NullInt64
	var end, just sql.NullTime
	var custom []byte
	if err := sc.Scan(&e.ID, &e.AssetID, &e.AssetName, &order, &e.OrderCode, &shift, &e.ShiftName, &e.StartAt, &end,
		&reason, &e.ReasonCode, &e.ReasonName, &e.Category, &e.OEELoss, &e.State, &e.Comment, &e.JustifiedBy, &just,
		&e.Source, &e.PlannedTime, &op, &e.OperationName, &custom); err != nil {
		return nil, err
	}
	e.Custom = customfields.Decode(custom)
	if op.Valid {
		v := op.Int64
		e.OperationID = &v
	}
	if order.Valid {
		v := order.Int64
		e.OrderID = &v
	}
	e.ShiftID, e.ReasonID, e.EndAt, e.JustifiedAt = intPtr(shift), intPtr(reason), timePtr(end), timePtr(just)
	e.Justified = e.ReasonID != nil
	stop := now
	if e.EndAt != nil {
		stop = *e.EndAt
	}
	e.Seconds = stop.Sub(e.StartAt).Seconds()
	if e.Seconds < 0 {
		e.Seconds = 0
	}
	return &e, nil
}

// ListDowntime lists stops, newest first. A stop overlapping [From, To] is
// in; zero times leave that side open.
func (s *Store) ListDowntime(ctx context.Context, org int, f *DowntimeFilter) ([]DowntimeEvent, error) {
	limit := f.Limit
	if limit <= 0 || limit > 5000 {
		limit = 500
	}
	var from, to interface{}
	if !f.From.IsZero() {
		from = f.From
	}
	if !f.To.IsZero() {
		to = f.To
	}
	var cl customfields.Clause
	if !f.Custom.Empty() {
		defs, err := s.cf().Definitions(ctx, org, customfields.DowntimeEvent, false)
		if err != nil {
			return nil, err
		}
		role := f.Role
		if role == "" {
			role = customfields.RoleAdmin
		}
		cq := f.Custom
		cq.Search = ""
		if cl, err = customfields.Build(defs, role, customfields.DowntimeEvent, "e", "$1", 11, cq); err != nil {
			return nil, err
		}
	}
	order := `e.start_at DESC, e.id DESC`
	if cl.Order != "" {
		order = cl.Order + `, e.start_at DESC`
	}
	args := append([]interface{}{org, f.AssetID, f.ShiftID, f.ReasonID, from, to, f.Unjustified, f.OpenOnly, f.IncludeUnplannedTime, limit},
		cl.Args...)
	after := ""
	if f.Cursor != "" && cl.Order == "" {
		at, id, ok := pagecursor.Decode(f.Cursor)
		if !ok {
			return nil, invalid("cursor: not one this list gave")
		}
		args = append(args, at, id)
		after = fmt.Sprintf(` AND (e.start_at, e.id) < ($%d, $%d)`, len(args)-1, len(args))
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+downtimeCols+downtimeFrom+`
		WHERE e.org_id = $1 AND ($2 = 0 OR e.asset_id = $2) AND ($3 = 0 OR e.shift_id = $3) AND ($4 = 0 OR e.reason_id = $4)
		AND ($5::timestamptz IS NULL OR COALESCE(e.end_at, NOW()) > $5) AND ($6::timestamptz IS NULL OR e.start_at < $6)
		AND (NOT $7 OR e.reason_id IS NULL) AND (NOT $8 OR e.end_at IS NULL) AND ($9 OR e.planned_time)`+cl.Where+after+`
		ORDER BY `+order+` LIMIT $10`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []DowntimeEvent{}
	now := s.now()
	for rows.Next() {
		e, err := scanDowntime(rows, now)
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
	}
	return out, rows.Err()
}

// GetDowntime reads one stop.
func (s *Store) GetDowntime(ctx context.Context, org int, id int64) (*DowntimeEvent, error) {
	e, err := scanDowntime(s.DB.QueryRowContext(ctx, `SELECT `+downtimeCols+downtimeFrom+` WHERE e.id = $1 AND e.org_id = $2`, id, org), s.now())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return e, err
}

// Justify gives a stop its reason (an operator's justification). A reason
// of 0 takes the justification back.
func (s *Store) Justify(ctx context.Context, org int, id int64, reasonID int, comment, by string) (*DowntimeEvent, error) {
	comment = strings.TrimSpace(comment)
	if len(comment) > 1000 {
		return nil, invalid("comment: at most 1000 characters")
	}
	if reasonID > 0 {
		var active bool
		if err := s.DB.QueryRowContext(ctx, `SELECT active FROM downtime_reasons WHERE id = $1 AND org_id = $2`, reasonID, org).Scan(&active); err != nil {
			return nil, invalid("reason %d is not a reason of this organization", reasonID)
		}
		if !active {
			return nil, invalid("reason %d is not active", reasonID)
		}
	}
	err := s.changeStop(ctx, org, id, StopJustified, "", by, func(tx *sql.Tx, _ *DowntimeEvent) ([]int64, error) {
		if reasonID == 0 {
			_, err := tx.ExecContext(ctx, `UPDATE downtime_events SET reason_id = NULL, comment = $2, justified_by = '', justified_at = NULL
				WHERE id = $1`, id, comment)
			return []int64{id}, err
		}
		_, err := tx.ExecContext(ctx, `UPDATE downtime_events SET reason_id = $2, comment = $3, justified_by = $4, justified_at = NOW()
			WHERE id = $1`, id, reasonID, comment, by)
		return []int64{id}, err
	})
	if err != nil {
		return nil, err
	}
	return s.GetDowntime(ctx, org, id)
}

// RecordDowntime records a stop by hand (a machine without detection, a
// stop the detector missed).
func (s *Store) RecordDowntime(ctx context.Context, org, asset int, start, end time.Time, reasonID int, comment, by string) (*DowntimeEvent, error) {
	if err := s.assetOf(ctx, org, asset); err != nil {
		return nil, err
	}
	if err := s.checkSpan(start, &end); err != nil {
		return nil, err
	}
	shift, planned := s.shiftAt(ctx, org, start)
	orderID, opID := s.stopOwner(ctx, org, asset)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err = lockMachine(ctx, tx, asset); err != nil {
		return nil, err
	}
	if err = stopSpanFree(ctx, tx, asset, 0, start, &end); err != nil {
		return nil, err
	}
	var id int64
	if err = tx.QueryRowContext(ctx, `INSERT INTO downtime_events (org_id, asset_id, order_id, operation_id, shift_id, start_at, end_at, source, planned_time)
		VALUES ($1,$2,$3,$4,$5,$6,$7,'manual',$8) RETURNING id`, org, asset, orderID, opID, nullInt(&shift), start, end, planned).Scan(&id); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if reasonID > 0 || comment != "" {
		return s.Justify(ctx, org, id, reasonID, comment, by)
	}
	return s.GetDowntime(ctx, org, id)
}

// OpenStop records the start of a detected stop. One open stop per machine:
// a second is refused by the database and answered with the open one.
func (s *Store) OpenStop(ctx context.Context, org, asset int, at time.Time, state string) (int64, error) {
	shift, planned := s.shiftAt(ctx, org, at)
	orderID, opID := s.stopOwner(ctx, org, asset)
	// A detected stop gets the fields' defaults (nobody fills a required
	// one: the operator does when justifying it).
	custom, _ := s.cf().Check(ctx, org, customfields.DowntimeEvent, customfields.Write{Actor: customfields.SystemActor,
		Creating: true, Automatic: true})
	var id int64
	err := s.DB.QueryRowContext(ctx, `INSERT INTO downtime_events (org_id, asset_id, order_id, operation_id, shift_id, start_at, state, source,
		planned_time, custom) VALUES ($1,$2,$3,$4,$5,$6,$7,'auto',$8,$9) RETURNING id`, org, asset, orderID, opID, nullInt(&shift), at, state,
		planned, customfields.Encode(custom)).Scan(&id)
	if pqUnique(err) {
		err = s.DB.QueryRowContext(ctx, `SELECT id FROM downtime_events WHERE asset_id = $1 AND end_at IS NULL`, asset).Scan(&id)
	}
	return id, err
}

// stopOwner is what a machine's stop is attributed to: the operation of a
// routing active on it (and its order), else the machine's active order.
func (s *Store) stopOwner(ctx context.Context, org, asset int) (orderID, opID interface{}) {
	if op, _ := s.OperationOn(ctx, org, asset); op != nil {
		return op.OrderID, op.ID
	}
	if o, _ := s.ActiveOrderOn(ctx, org, asset); o != nil {
		return o.ID, nil
	}
	return nil, nil
}

// CloseStop ends a machine's open stop.
func (s *Store) CloseStop(ctx context.Context, asset int, at time.Time) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE downtime_events SET end_at = GREATEST($2, start_at) WHERE asset_id = $1 AND end_at IS NULL`, asset, at)
	return err
}

// OpenStops are the machines with a stop still open, and since when.
func (s *Store) OpenStops(ctx context.Context) (map[int]time.Time, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT asset_id, start_at FROM downtime_events WHERE end_at IS NULL`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int]time.Time{}
	for rows.Next() {
		var a int
		var t time.Time
		if rows.Scan(&a, &t) == nil {
			out[a] = t
		}
	}
	return out, rows.Err()
}

// ParetoQuery is what a Pareto groups by and over.
type ParetoQuery struct {
	GroupBy  string // reason (default), machine, shift, category, loss
	AssetID  int
	ShiftID  int
	From, To time.Time
}

// ParetoResult is a Pareto with the totals it was made from.
type ParetoResult struct {
	GroupBy           string      `json:"group_by"`
	Bars              []ParetoBar `json:"bars"`
	Stops             int         `json:"stops"`
	Seconds           float64     `json:"seconds"`
	UnjustifiedStops  int         `json:"unjustified_stops"`
	UnjustifiedSecond float64     `json:"unjustified_seconds"`
}

// stopNames are the names a Pareto labels its bars with.
type stopNames struct {
	machines, shifts, losses map[int]string
}

// stopGroup is the stops of a period of one machine, reason and shift: how
// many, and how long inside the period.
type stopGroup struct {
	Stop  // AssetID, ShiftID, ReasonID (0: not justified), Reason, Category
	Count int
	Secs  float64
}

// stops sums a period's stops (every one of them: a year of a plant is a
// few hundred thousand) by machine, reason and shift, each clipped to the
// period, in the database: the analyses need counts and durations, not the
// rows. The names of the machines, shifts and reasons are read once.
//
//nolint:gocyclo // the filters, the clipping, the names
func (s *Store) stops(ctx context.Context, org int, q *ParetoQuery) ([]stopGroup, *stopNames, error) {
	var from, to interface{}
	if !q.From.IsZero() {
		from = q.From
	}
	if !q.To.IsZero() {
		to = q.To
	}
	type reason struct{ name, category, loss string }
	reasons := map[int]reason{}
	names := &stopNames{machines: map[int]string{}, shifts: map[int]string{}, losses: map[int]string{}}
	for _, nq := range []struct {
		q    string
		scan func(*sql.Rows) error
	}{
		{`SELECT id, name, category, oee_loss FROM downtime_reasons WHERE org_id = $1`, func(r *sql.Rows) error {
			var id int
			var x reason
			if err := r.Scan(&id, &x.name, &x.category, &x.loss); err != nil {
				return err
			}
			reasons[id] = x
			names.losses[id] = x.loss
			return nil
		}},
		{`SELECT id, name FROM assets WHERE org_id = $1`, func(r *sql.Rows) error {
			var id int
			var n string
			if err := r.Scan(&id, &n); err != nil {
				return err
			}
			names.machines[id] = n
			return nil
		}},
		{`SELECT id, name FROM shifts WHERE org_id = $1 OR org_id IS NULL`, func(r *sql.Rows) error {
			var id int
			var n string
			if err := r.Scan(&id, &n); err != nil {
				return err
			}
			names.shifts[id] = n
			return nil
		}},
	} {
		rows, err := s.DB.QueryContext(ctx, nq.q, org)
		if err != nil {
			return nil, nil, err
		}
		for rows.Next() {
			if err = nq.scan(rows); err != nil {
				_ = rows.Close()
				return nil, nil, err
			}
		}
		_ = rows.Close()
	}
	// Each stop from its start to its end (now while open), clipped to the
	// period; those with nothing left inside it are out.
	rows, err := s.DB.QueryContext(ctx, `
		SELECT e.asset_id, COALESCE(e.reason_id, 0), COALESCE(e.shift_id, 0), COUNT(*),
			SUM(EXTRACT(EPOCH FROM LEAST(COALESCE(e.end_at, $6), COALESCE($5, 'infinity'::timestamptz))
				- GREATEST(e.start_at, COALESCE($4, '-infinity'::timestamptz))))::float8
		FROM downtime_events e
		WHERE e.org_id = $1 AND ($2 = 0 OR e.asset_id = $2) AND ($3 = 0 OR e.shift_id = $3)
		AND ($4::timestamptz IS NULL OR COALESCE(e.end_at, 'infinity'::timestamptz) > $4) AND ($5::timestamptz IS NULL OR e.start_at < $5)
		AND e.planned_time
		AND LEAST(COALESCE(e.end_at, $6), COALESCE($5, 'infinity'::timestamptz)) > GREATEST(e.start_at, COALESCE($4, '-infinity'::timestamptz))
		GROUP BY 1, 2, 3`, org, q.AssetID, q.ShiftID, from, to, s.now())
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []stopGroup{}
	for rows.Next() {
		var g stopGroup
		if err := rows.Scan(&g.AssetID, &g.ReasonID, &g.ShiftID, &g.Count, &g.Secs); err != nil {
			return nil, nil, err
		}
		if r, ok := reasons[g.ReasonID]; ok && g.ReasonID != 0 {
			g.Reason, g.Category = r.name, r.category
		} else {
			g.ReasonID, g.Category = 0, CategoryUnplanned
		}
		out = append(out, g)
	}
	return out, names, rows.Err()
}

// DowntimePareto groups a period's stops.
func (s *Store) DowntimePareto(ctx context.Context, org int, q *ParetoQuery) (*ParetoResult, error) {
	if q.GroupBy == "" {
		q.GroupBy = "reason"
	}
	switch q.GroupBy {
	case "reason", "machine", "shift", "category", "loss":
	default:
		return nil, invalid("group_by: reason, machine, shift, category or loss")
	}
	groups, n, err := s.stops(ctx, org, q)
	if err != nil {
		return nil, err
	}
	key := func(st *Stop) (string, string) {
		switch q.GroupBy {
		case "machine":
			return strconv.Itoa(st.AssetID), n.machines[st.AssetID]
		case "shift":
			if st.ShiftID == 0 {
				return "0", ""
			}
			return strconv.Itoa(st.ShiftID), n.shifts[st.ShiftID]
		case "category":
			if st.ReasonID == 0 {
				return "unjustified", ""
			}
			return st.Category, st.Category
		case "loss":
			if st.ReasonID == 0 {
				return "unjustified_stop", "unjustified_stop"
			}
			l := n.losses[st.ReasonID]
			return l, l
		}
		if st.ReasonID == 0 {
			return "unjustified", ""
		}
		return strconv.Itoa(st.ReasonID), st.Reason
	}
	res := &ParetoResult{GroupBy: q.GroupBy}
	by := map[string]*ParetoBar{}
	for i := range groups {
		g := &groups[i]
		k, label := key(&g.Stop)
		b := by[k]
		if b == nil {
			b = &ParetoBar{Key: k, Label: label}
			by[k] = b
		}
		b.Count += g.Count
		b.Seconds += g.Secs
		res.Stops += g.Count
		res.Seconds += g.Secs
		if g.ReasonID == 0 {
			res.UnjustifiedStops += g.Count
			res.UnjustifiedSecond += g.Secs
		}
	}
	res.Bars = rankBars(by, res.Seconds)
	return res, nil
}

// MachineReliability is MTBF/MTTR of a machine (or of all, asset 0) over a
// period, planned time from the shifts: as ComputeReliability, from the
// stops summed in the database.
func (s *Store) MachineReliability(ctx context.Context, org int, q *ParetoQuery, plannedSeconds float64) (Reliability, error) {
	groups, _, err := s.stops(ctx, org, q)
	if err != nil {
		return Reliability{}, err
	}
	r := Reliability{}
	var down float64
	for i := range groups {
		g := &groups[i]
		down += g.Secs
		if g.Category != CategoryPlanned {
			r.Failures += g.Count
			r.RepairSeconds += g.Secs
		}
	}
	r.UptimeSeconds = plannedSeconds - down
	if r.UptimeSeconds < 0 {
		r.UptimeSeconds = 0
	}
	if r.Failures > 0 {
		r.MTBFSeconds = r.UptimeSeconds / float64(r.Failures)
		r.MTTRSeconds = r.RepairSeconds / float64(r.Failures)
	}
	return r, nil
}
