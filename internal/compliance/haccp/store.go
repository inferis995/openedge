package haccp

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Errors a caller tells apart.
var (
	ErrInvalid  = errors.New("invalid")
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
)

// Hooks connect the module to the rest of the platform (core-api): the
// alarm a deviation raises and clears, the current value of a tag.
type Hooks struct {
	// Raise opens the deviation's ISA-18.2 alarm on the point's tag and
	// returns its id.
	Raise func(ctx context.Context, c *CCP, d *Deviation, value float64) (int, error)
	// Clear clears it when the value is back within the limits.
	Clear func(ctx context.Context, c *CCP, alarmID int, value float64)
	// Current reads a tag's current value and when it was read.
	Current func(tagID int) (float64, time.Time, bool)
}

// Store reads and writes the HACCP records.
type Store struct {
	DB    *sql.DB
	Hooks Hooks
	Now   func() time.Time
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// ---- control points --------------------------------------------------------

const ccpColumns = `c.id, c.org_id, c.name, c.kind, c.hazard, c.location, c.tag_id, COALESCE(t.alias, t.code, ''), c.unit,
	c.limit_min, c.limit_max, c.interval_minutes, c.deviation_delay_s, c.monitoring, c.corrective_plan, c.enabled, c.out_since, c.created_by`

func scanCCP(sc interface{ Scan(...interface{}) error }) (CCP, error) {
	var c CCP
	var tag sql.NullInt64
	var lmin, lmax sql.NullFloat64
	var out sql.NullTime
	err := sc.Scan(&c.ID, &c.OrgID, &c.Name, &c.Kind, &c.Hazard, &c.Location, &tag, &c.TagAlias, &c.Unit,
		&lmin, &lmax, &c.IntervalMinutes, &c.DeviationDelayS, &c.Monitoring, &c.CorrectivePlan, &c.Enabled, &out, &c.CreatedBy)
	if tag.Valid {
		v := int(tag.Int64)
		c.TagID = &v
	}
	if lmin.Valid {
		v := lmin.Float64
		c.LimitMin = &v
	}
	if lmax.Valid {
		v := lmax.Float64
		c.LimitMax = &v
	}
	if out.Valid {
		t := out.Time
		c.OutSince = &t
	}
	return c, err
}

// CCPs lists an organization's points (org 0: every organization's).
func (s *Store) CCPs(ctx context.Context, org int) ([]CCP, error) {
	q := `SELECT ` + ccpColumns + ` FROM haccp_ccps c LEFT JOIN tags t ON t.id = c.tag_id`
	args := []interface{}{}
	if org > 0 {
		q += ` WHERE c.org_id = $1`
		args = append(args, org)
	}
	rows, err := s.DB.QueryContext(ctx, q+` ORDER BY c.org_id, c.name`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []CCP{}
	for rows.Next() {
		c, err := scanCCP(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetCCP reads one point of the organization.
func (s *Store) GetCCP(ctx context.Context, org, id int) (*CCP, error) {
	c, err := scanCCP(s.DB.QueryRowContext(ctx, `SELECT `+ccpColumns+` FROM haccp_ccps c LEFT JOIN tags t ON t.id = c.tag_id
		WHERE c.id = $1 AND c.org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &c, err
}

func validKind(k string) bool {
	for _, x := range Kinds {
		if x == k {
			return true
		}
	}
	return false
}

func finite(p *float64) bool { return p == nil || (!math.IsNaN(*p) && !math.IsInf(*p, 0)) }

// SaveCCP creates (ID 0) or replaces a point.
func (s *Store) SaveCCP(ctx context.Context, org int, c *CCP, by string) error {
	if err := c.normalize(); err != nil {
		return err
	}
	if c.TagID != nil {
		if err := s.checkTag(ctx, org, c); err != nil {
			return err
		}
	}
	if c.ID == 0 {
		err := s.DB.QueryRowContext(ctx, `INSERT INTO haccp_ccps (org_id, name, kind, hazard, location, tag_id, unit, limit_min, limit_max,
			interval_minutes, deviation_delay_s, monitoring, corrective_plan, enabled, created_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15) RETURNING id`,
			org, c.Name, c.Kind, c.Hazard, c.Location, c.TagID, c.Unit, c.LimitMin, c.LimitMax, c.IntervalMinutes, c.DeviationDelayS,
			c.Monitoring, c.CorrectivePlan, c.Enabled, by).Scan(&c.ID)
		if err != nil && strings.Contains(err.Error(), "unique") {
			return fmt.Errorf("%w: the name is already used", ErrInvalid)
		}
		c.OrgID = org
		return err
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE haccp_ccps SET name = $3, kind = $4, hazard = $5, location = $6, tag_id = $7, unit = $8,
		limit_min = $9, limit_max = $10, interval_minutes = $11, deviation_delay_s = $12, monitoring = $13, corrective_plan = $14,
		enabled = $15, updated_at = NOW() WHERE id = $1 AND org_id = $2`,
		c.ID, org, c.Name, c.Kind, c.Hazard, c.Location, c.TagID, c.Unit, c.LimitMin, c.LimitMax, c.IntervalMinutes, c.DeviationDelayS,
		c.Monitoring, c.CorrectivePlan, c.Enabled)
	if err != nil {
		if strings.Contains(err.Error(), "unique") {
			return fmt.Errorf("%w: the name is already used", ErrInvalid)
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	c.OrgID = org
	return nil
}

// normalize fills a point's defaults and checks its fields.
func (c *CCP) normalize() error {
	c.Name = strings.TrimSpace(c.Name)
	if c.Kind == "" {
		c.Kind = "other"
	}
	if c.Unit == "" {
		c.Unit = "°C"
	}
	if c.IntervalMinutes == 0 {
		c.IntervalMinutes = 60
	}
	switch {
	case c.Name == "" || len(c.Name) > 120:
		return fmt.Errorf("%w: a name of 1 to 120 characters", ErrInvalid)
	case !validKind(c.Kind):
		return fmt.Errorf("%w: kind is one of %s", ErrInvalid, strings.Join(Kinds, ", "))
	case c.LimitMin == nil && c.LimitMax == nil:
		return fmt.Errorf("%w: a critical limit (limit_min, limit_max or both)", ErrInvalid)
	case !finite(c.LimitMin) || !finite(c.LimitMax):
		return fmt.Errorf("%w: limits are numbers", ErrInvalid)
	case c.LimitMin != nil && c.LimitMax != nil && *c.LimitMin > *c.LimitMax:
		return fmt.Errorf("%w: limit_min above limit_max", ErrInvalid)
	case c.IntervalMinutes < 1 || c.IntervalMinutes > 10080:
		return fmt.Errorf("%w: interval_minutes is 1 to 10080", ErrInvalid)
	case c.DeviationDelayS < 0 || c.DeviationDelayS > 86400:
		return fmt.Errorf("%w: deviation_delay_s is 0 to 86400", ErrInvalid)
	}
	return nil
}

// checkTag: a point's tag belongs to the organization.
func (s *Store) checkTag(ctx context.Context, org int, c *CCP) error {
	var ok bool
	if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM tags t JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id JOIN sites si ON si.id = a.site_id WHERE t.id = $1 AND si.org_id = $2)`, *c.TagID, org).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: the tag must belong to the organization", ErrInvalid)
	}
	return nil
}

// DeleteCCP removes a point; its records stay (they are the log).
func (s *Store) DeleteCCP(ctx context.Context, org, id int) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM haccp_ccps WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- monitoring records ----------------------------------------------------

// Record is a monitoring record: a reading against the limits of the time.
type Record struct {
	ID         int64     `json:"id"`
	CCPID      int       `json:"ccp_id"`
	CCPName    string    `json:"ccp_name,omitempty"`
	At         time.Time `json:"at"`
	Value      float64   `json:"value"`
	LimitMin   *float64  `json:"limit_min,omitempty"`
	LimitMax   *float64  `json:"limit_max,omitempty"`
	Within     bool      `json:"within"`
	Source     string    `json:"source"`
	RecordedBy string    `json:"recorded_by"`
	Note       string    `json:"note,omitempty"`
}

func (s *Store) insertRecord(ctx context.Context, c *CCP, at time.Time, v float64, source, by, note string) (*Record, error) {
	r := &Record{CCPID: c.ID, CCPName: c.Name, At: at, Value: v, LimitMin: c.LimitMin, LimitMax: c.LimitMax,
		Within: Evaluate(c, v) == Within, Source: source, RecordedBy: by, Note: note}
	err := s.DB.QueryRowContext(ctx, `INSERT INTO haccp_records (org_id, ccp_id, at, value, limit_min, limit_max, within, source, recorded_by, note)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`, c.OrgID, c.ID, at, v, c.LimitMin, c.LimitMax, r.Within, source, by, note).Scan(&r.ID)
	return r, err
}

// RecordFilter narrows the records read.
type RecordFilter struct {
	CCPID    int
	From, To time.Time
	Limit    int
}

// Records reads an organization's monitoring records, newest first.
func (s *Store) Records(ctx context.Context, org int, f *RecordFilter) ([]Record, error) {
	where := []string{"r.org_id = $1"}
	args := []interface{}{org}
	if f.CCPID > 0 {
		args = append(args, f.CCPID)
		where = append(where, "r.ccp_id = $"+strconv.Itoa(len(args)))
	}
	if !f.From.IsZero() {
		args = append(args, f.From)
		where = append(where, "r.at >= $"+strconv.Itoa(len(args)))
	}
	if !f.To.IsZero() {
		args = append(args, f.To)
		where = append(where, "r.at < $"+strconv.Itoa(len(args)))
	}
	limit := f.Limit
	if limit <= 0 || limit > 5000 {
		limit = 500
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT r.id, r.ccp_id, COALESCE(c.name, '#' || r.ccp_id), r.at, r.value, r.limit_min, r.limit_max,
		r.within, r.source, r.recorded_by, r.note FROM haccp_records r LEFT JOIN haccp_ccps c ON c.id = r.ccp_id
		WHERE `+strings.Join(where, " AND ")+` ORDER BY r.at DESC, r.id DESC LIMIT `+strconv.Itoa(limit), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Record{}
	for rows.Next() {
		var r Record
		var lmin, lmax sql.NullFloat64
		if err := rows.Scan(&r.ID, &r.CCPID, &r.CCPName, &r.At, &r.Value, &lmin, &lmax, &r.Within, &r.Source, &r.RecordedBy, &r.Note); err != nil {
			return nil, err
		}
		if lmin.Valid {
			v := lmin.Float64
			r.LimitMin = &v
		}
		if lmax.Valid {
			v := lmax.Float64
			r.LimitMax = &v
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ManualReading records a reading taken by hand (a probe, a thermometer):
// for a point without a tag, or a check of one with a tag. A reading out
// of the limits opens a deviation at once; one within them ends it.
func (s *Store) ManualReading(ctx context.Context, org, ccpID int, v float64, by, note string) (*Record, *Deviation, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil, nil, fmt.Errorf("%w: the value is a number", ErrInvalid)
	}
	if len(note) > 1000 {
		return nil, nil, fmt.Errorf("%w: the note is at most 1000 characters", ErrInvalid)
	}
	c, err := s.GetCCP(ctx, org, ccpID)
	if err != nil {
		return nil, nil, err
	}
	now := s.now()
	r, err := s.insertRecord(ctx, c, now, v, "manual", by, note)
	if err != nil {
		return nil, nil, err
	}
	dev, err := s.apply(ctx, c, v, now, true, "manual")
	return r, dev, err
}

// ---- deviations ------------------------------------------------------------

// Deviation is an excursion beyond a critical limit.
type Deviation struct {
	ID           int64              `json:"id"`
	CCPID        int                `json:"ccp_id"`
	CCPName      string             `json:"ccp_name,omitempty"`
	StartedAt    time.Time          `json:"started_at"`
	EndedAt      *time.Time         `json:"ended_at,omitempty"`
	FirstValue   float64            `json:"first_value"`
	PeakValue    float64            `json:"peak_value"`
	LimitMin     *float64           `json:"limit_min,omitempty"`
	LimitMax     *float64           `json:"limit_max,omitempty"`
	Source       string             `json:"source"`
	AlarmEventID *int               `json:"alarm_event_id,omitempty"`
	Status       string             `json:"status"`
	ClosedAt     *time.Time         `json:"closed_at,omitempty"`
	Actions      []CorrectiveAction `json:"corrective_actions,omitempty"`
}

// ActionRequired reports that no corrective action was recorded yet.
func (d *Deviation) ActionRequired() bool { return d.Status == "open" }

const deviationColumns = `d.id, d.ccp_id, COALESCE(c.name, '#' || d.ccp_id), d.started_at, d.ended_at, d.first_value, d.peak_value,
	d.limit_min, d.limit_max, d.source, d.alarm_event_id, d.status, d.closed_at`

func scanDeviation(sc interface{ Scan(...interface{}) error }) (Deviation, error) {
	var d Deviation
	var ended, closed sql.NullTime
	var lmin, lmax sql.NullFloat64
	var alarm sql.NullInt64
	err := sc.Scan(&d.ID, &d.CCPID, &d.CCPName, &d.StartedAt, &ended, &d.FirstValue, &d.PeakValue, &lmin, &lmax, &d.Source, &alarm, &d.Status, &closed)
	if ended.Valid {
		t := ended.Time
		d.EndedAt = &t
	}
	if closed.Valid {
		t := closed.Time
		d.ClosedAt = &t
	}
	if lmin.Valid {
		v := lmin.Float64
		d.LimitMin = &v
	}
	if lmax.Valid {
		v := lmax.Float64
		d.LimitMax = &v
	}
	if alarm.Valid {
		v := int(alarm.Int64)
		d.AlarmEventID = &v
	}
	return d, err
}

// DeviationFilter narrows the deviations read.
type DeviationFilter struct {
	CCPID    int
	Status   string // open, action_recorded, closed; "pending": open
	From, To time.Time
	Limit    int
}

// Deviations reads an organization's deviations, newest first.
func (s *Store) Deviations(ctx context.Context, org int, f *DeviationFilter) ([]Deviation, error) {
	where := []string{"d.org_id = $1"}
	args := []interface{}{org}
	if f.CCPID > 0 {
		args = append(args, f.CCPID)
		where = append(where, "d.ccp_id = $"+strconv.Itoa(len(args)))
	}
	if f.Status != "" {
		if f.Status == "pending" {
			f.Status = "open"
		}
		args = append(args, f.Status)
		where = append(where, "d.status = $"+strconv.Itoa(len(args)))
	}
	if !f.From.IsZero() {
		args = append(args, f.From)
		where = append(where, "COALESCE(d.ended_at, 'infinity') >= $"+strconv.Itoa(len(args)))
	}
	if !f.To.IsZero() {
		args = append(args, f.To)
		where = append(where, "d.started_at < $"+strconv.Itoa(len(args)))
	}
	limit := f.Limit
	if limit <= 0 || limit > 2000 {
		limit = 200
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+deviationColumns+` FROM haccp_deviations d LEFT JOIN haccp_ccps c ON c.id = d.ccp_id
		WHERE `+strings.Join(where, " AND ")+` ORDER BY d.started_at DESC, d.id DESC LIMIT `+strconv.Itoa(limit), args...)
	if err != nil {
		return nil, err
	}
	var out []Deviation
	for rows.Next() {
		d, serr := scanDeviation(rows)
		if serr != nil {
			_ = rows.Close()
			return nil, serr
		}
		out = append(out, d)
	}
	cerr := rows.Err()
	_ = rows.Close()
	if cerr != nil {
		return nil, cerr
	}
	if out == nil {
		out = []Deviation{}
	}
	for i := range out {
		if out[i].Actions, err = s.actions(ctx, org, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// GetDeviation reads one deviation with its corrective actions.
func (s *Store) GetDeviation(ctx context.Context, org int, id int64) (*Deviation, error) {
	d, err := scanDeviation(s.DB.QueryRowContext(ctx, `SELECT `+deviationColumns+` FROM haccp_deviations d
		LEFT JOIN haccp_ccps c ON c.id = d.ccp_id WHERE d.id = $1 AND d.org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	d.Actions, err = s.actions(ctx, org, d.ID)
	return &d, err
}

// openDeviation is a point's deviation still in progress.
func (s *Store) openDeviation(ctx context.Context, c *CCP) (*Deviation, error) {
	d, err := scanDeviation(s.DB.QueryRowContext(ctx, `SELECT `+deviationColumns+` FROM haccp_deviations d
		LEFT JOIN haccp_ccps c ON c.id = d.ccp_id WHERE d.ccp_id = $1 AND d.org_id = $2 AND d.ended_at IS NULL
		ORDER BY d.started_at DESC LIMIT 1`, c.ID, c.OrgID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &d, err
}

func worse(c *CCP, peak, v float64) float64 {
	if c.LimitMax != nil && v > *c.LimitMax {
		return math.Max(peak, v)
	}
	if c.LimitMin != nil && v < *c.LimitMin {
		return math.Min(peak, v)
	}
	return peak
}

// apply moves a point's state with a value seen at now: an excursion
// starts (out_since), becomes a deviation once it lasted the point's delay
// (at once when immediate: a manual reading), and ends when the value is
// back within the limits. It returns the deviation opened, if any.
func (s *Store) apply(ctx context.Context, c *CCP, v float64, now time.Time, immediate bool, source string) (*Deviation, error) {
	open, err := s.openDeviation(ctx, c)
	if err != nil {
		return nil, err
	}
	if Evaluate(c, v) == Within {
		if c.OutSince != nil {
			_, _ = s.DB.ExecContext(ctx, `UPDATE haccp_ccps SET out_since = NULL WHERE id = $1`, c.ID)
			c.OutSince = nil
		}
		if open != nil {
			if _, err := s.DB.ExecContext(ctx, `UPDATE haccp_deviations SET ended_at = $2,
				status = CASE WHEN status = 'action_recorded' THEN 'closed' ELSE status END,
				closed_at = CASE WHEN status = 'action_recorded' THEN $2 ELSE closed_at END WHERE id = $1`, open.ID, now); err != nil {
				return nil, err
			}
			if open.AlarmEventID != nil && s.Hooks.Clear != nil {
				s.Hooks.Clear(ctx, c, *open.AlarmEventID, v)
			}
		}
		return nil, nil
	}
	if open != nil {
		if p := worse(c, open.PeakValue, v); p != open.PeakValue {
			_, _ = s.DB.ExecContext(ctx, `UPDATE haccp_deviations SET peak_value = $2 WHERE id = $1`, open.ID, p)
		}
		return nil, nil
	}
	if c.OutSince == nil {
		t := now
		c.OutSince = &t
		_, _ = s.DB.ExecContext(ctx, `UPDATE haccp_ccps SET out_since = $2 WHERE id = $1`, c.ID, now)
	}
	if !immediate && !DeviationStarts(c, *c.OutSince, now) {
		return nil, nil
	}
	d := &Deviation{CCPID: c.ID, CCPName: c.Name, StartedAt: *c.OutSince, FirstValue: v, PeakValue: v,
		LimitMin: c.LimitMin, LimitMax: c.LimitMax, Source: source, Status: "open"}
	if err := s.DB.QueryRowContext(ctx, `INSERT INTO haccp_deviations (org_id, ccp_id, started_at, first_value, peak_value, limit_min, limit_max, source)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id`, c.OrgID, c.ID, d.StartedAt, v, v, c.LimitMin, c.LimitMax, source).Scan(&d.ID); err != nil {
		return nil, err
	}
	if c.TagID != nil && s.Hooks.Raise != nil {
		id, err := s.Hooks.Raise(ctx, c, d, v)
		if err == nil {
			d.AlarmEventID = &id
			_, _ = s.DB.ExecContext(ctx, `UPDATE haccp_deviations SET alarm_event_id = $2 WHERE id = $1`, d.ID, id)
		}
	}
	return d, nil
}

// ---- corrective actions ----------------------------------------------------

// CorrectiveAction is what was done about a deviation.
type CorrectiveAction struct {
	ID                 int64     `json:"id"`
	DeviationID        int64     `json:"deviation_id"`
	ActionTaken        string    `json:"action_taken"`
	ProductDisposition string    `json:"product_disposition"`
	DispositionNote    string    `json:"disposition_note,omitempty"`
	PerformedBy        string    `json:"performed_by"`
	PerformedByName    string    `json:"performed_by_name,omitempty"`
	PerformedAt        time.Time `json:"performed_at"`
	SignatureID        *int64    `json:"signature_id,omitempty"`
}

func (s *Store) actions(ctx context.Context, org int, devID int64) ([]CorrectiveAction, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, deviation_id, action_taken, product_disposition, disposition_note, performed_by,
		performed_by_name, performed_at, signature_id FROM haccp_corrective_actions WHERE deviation_id = $1 AND org_id = $2 ORDER BY performed_at, id`, devID, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []CorrectiveAction{}
	for rows.Next() {
		var a CorrectiveAction
		var sig sql.NullInt64
		if err := rows.Scan(&a.ID, &a.DeviationID, &a.ActionTaken, &a.ProductDisposition, &a.DispositionNote, &a.PerformedBy,
			&a.PerformedByName, &a.PerformedAt, &sig); err != nil {
			return nil, err
		}
		if sig.Valid {
			v := sig.Int64
			a.SignatureID = &v
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ActionInput is a corrective action as entered.
type ActionInput struct {
	ActionTaken        string `json:"action_taken"`
	ProductDisposition string `json:"product_disposition"`
	DispositionNote    string `json:"disposition_note"`
}

// Validate checks a corrective action before it is signed.
func (in *ActionInput) Validate() error {
	in.ActionTaken = strings.TrimSpace(in.ActionTaken)
	switch {
	case in.ActionTaken == "" || len(in.ActionTaken) > 2000:
		return fmt.Errorf("%w: what was done (action_taken), up to 2000 characters", ErrInvalid)
	case len(in.DispositionNote) > 1000:
		return fmt.Errorf("%w: disposition_note is at most 1000 characters", ErrInvalid)
	}
	for _, d := range Dispositions {
		if d == in.ProductDisposition {
			return nil
		}
	}
	return fmt.Errorf("%w: product_disposition is one of %s", ErrInvalid, strings.Join(Dispositions, ", "))
}

// ActionContent is a corrective action as signed: the deviation and what
// was done about it.
func ActionContent(d *Deviation, in *ActionInput) interface{} {
	return struct {
		DeviationID        int64    `json:"deviation_id"`
		CCPID              int      `json:"ccp_id"`
		StartedAt          string   `json:"started_at"`
		PeakValue          float64  `json:"peak_value"`
		LimitMin           *float64 `json:"limit_min"`
		LimitMax           *float64 `json:"limit_max"`
		ActionTaken        string   `json:"action_taken"`
		ProductDisposition string   `json:"product_disposition"`
		DispositionNote    string   `json:"disposition_note"`
	}{d.ID, d.CCPID, d.StartedAt.UTC().Format(time.RFC3339Nano), d.PeakValue, d.LimitMin, d.LimitMax,
		in.ActionTaken, in.ProductDisposition, in.DispositionNote}
}

// RecordAction stores a corrective action: the deviation is then closed
// when it has ended, or waits for its end.
func (s *Store) RecordAction(ctx context.Context, org int, d *Deviation, in *ActionInput, by, byName string, signatureID *int64) (*CorrectiveAction, error) {
	if d.Status == "closed" {
		return nil, fmt.Errorf("%w: the deviation is closed", ErrConflict)
	}
	a := &CorrectiveAction{DeviationID: d.ID, ActionTaken: in.ActionTaken, ProductDisposition: in.ProductDisposition,
		DispositionNote: in.DispositionNote, PerformedBy: by, PerformedByName: byName, SignatureID: signatureID}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := tx.QueryRowContext(ctx, `INSERT INTO haccp_corrective_actions (org_id, deviation_id, action_taken, product_disposition,
		disposition_note, performed_by, performed_by_name, signature_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id, performed_at`,
		org, d.ID, a.ActionTaken, a.ProductDisposition, a.DispositionNote, by, byName, signatureID).Scan(&a.ID, &a.PerformedAt); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE haccp_deviations SET status = CASE WHEN ended_at IS NULL THEN 'action_recorded' ELSE 'closed' END,
		closed_at = CASE WHEN ended_at IS NULL THEN NULL ELSE NOW() END WHERE id = $1 AND org_id = $2`, d.ID, org); err != nil {
		return nil, err
	}
	return a, tx.Commit()
}

// ---- verifications ---------------------------------------------------------

// Verification is a verification activity on a point (record review,
// thermometer calibration, observation).
type Verification struct {
	ID         int64     `json:"id"`
	CCPID      int       `json:"ccp_id"`
	CCPName    string    `json:"ccp_name,omitempty"`
	Kind       string    `json:"kind"`
	Result     string    `json:"result"`
	Note       string    `json:"note,omitempty"`
	VerifiedBy string    `json:"verified_by"`
	VerifiedAt time.Time `json:"verified_at"`
}

// AddVerification records a verification.
func (s *Store) AddVerification(ctx context.Context, org int, v *Verification) error {
	switch v.Kind {
	case "record_review", "calibration", "observation", "other":
	default:
		return fmt.Errorf("%w: kind is record_review, calibration, observation or other", ErrInvalid)
	}
	if v.Result != "ok" && v.Result != "not_ok" {
		return fmt.Errorf("%w: result is ok or not_ok", ErrInvalid)
	}
	if len(v.Note) > 2000 {
		return fmt.Errorf("%w: the note is at most 2000 characters", ErrInvalid)
	}
	if _, err := s.GetCCP(ctx, org, v.CCPID); err != nil {
		return err
	}
	return s.DB.QueryRowContext(ctx, `INSERT INTO haccp_verifications (org_id, ccp_id, kind, result, note, verified_by)
		VALUES ($1,$2,$3,$4,$5,$6) RETURNING id, verified_at`, org, v.CCPID, v.Kind, v.Result, v.Note, v.VerifiedBy).Scan(&v.ID, &v.VerifiedAt)
}

// Verifications reads an organization's verifications, newest first.
func (s *Store) Verifications(ctx context.Context, org, ccpID int, from, to time.Time) ([]Verification, error) {
	args := []interface{}{org}
	where := "v.org_id = $1"
	if ccpID > 0 {
		args = append(args, ccpID)
		where += " AND v.ccp_id = $" + strconv.Itoa(len(args))
	}
	if !from.IsZero() {
		args = append(args, from)
		where += " AND v.verified_at >= $" + strconv.Itoa(len(args))
	}
	if !to.IsZero() {
		args = append(args, to)
		where += " AND v.verified_at < $" + strconv.Itoa(len(args))
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT v.id, v.ccp_id, COALESCE(c.name, '#' || v.ccp_id), v.kind, v.result, v.note, v.verified_by, v.verified_at
		FROM haccp_verifications v LEFT JOIN haccp_ccps c ON c.id = v.ccp_id WHERE `+where+` ORDER BY v.verified_at DESC LIMIT 1000`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Verification{}
	for rows.Next() {
		var v Verification
		if err := rows.Scan(&v.ID, &v.CCPID, &v.CCPName, &v.Kind, &v.Result, &v.Note, &v.VerifiedBy, &v.VerifiedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// ---- status ------------------------------------------------------------------

// PointStatus is a point now: its last record, whether a record is due,
// and its deviations waiting for a corrective action.
type PointStatus struct {
	CCP             CCP        `json:"ccp"`
	LastRecord      *Record    `json:"last_record,omitempty"`
	Due             bool       `json:"due"`
	NextDue         *time.Time `json:"next_due,omitempty"`
	State           string     `json:"state"` // within, out, deviation, no_data
	OpenDeviations  int        `json:"open_deviations"`
	ActionsRequired int        `json:"actions_required"`
}

// Status reads every point of an organization now.
func (s *Store) Status(ctx context.Context, org int) ([]PointStatus, error) {
	ccps, err := s.CCPs(ctx, org)
	if err != nil {
		return nil, err
	}
	out := make([]PointStatus, 0, len(ccps))
	now := s.now()
	for i := range ccps {
		c := ccps[i]
		ps := PointStatus{CCP: c, State: "no_data"}
		recs, err := s.Records(ctx, org, &RecordFilter{CCPID: c.ID, Limit: 1})
		if err != nil {
			return nil, err
		}
		var last *time.Time
		if len(recs) > 0 {
			ps.LastRecord = &recs[0]
			last = &recs[0].At
			ps.State = map[bool]string{true: "within", false: "out"}[recs[0].Within]
			next := recs[0].At.Add(time.Duration(c.IntervalMinutes) * time.Minute)
			ps.NextDue = &next
		}
		ps.Due = c.Enabled && Due(&c, last, now)
		_ = s.DB.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE ended_at IS NULL), count(*) FILTER (WHERE status = 'open')
			FROM haccp_deviations WHERE ccp_id = $1 AND org_id = $2`, c.ID, org).Scan(&ps.OpenDeviations, &ps.ActionsRequired)
		if ps.OpenDeviations > 0 {
			ps.State = "deviation"
		}
		out = append(out, ps)
	}
	return out, nil
}

// ---- the monitor ---------------------------------------------------------------

// Tick monitors every enabled point with a tag of the organizations not
// in skip: a record when one is due or when the value leaves the limits,
// deviations opened and ended.
func (s *Store) Tick(ctx context.Context, skip map[int]bool) error {
	if s.Hooks.Current == nil {
		return nil
	}
	ccps, err := s.CCPs(ctx, 0)
	if err != nil {
		return err
	}
	now := s.now()
	for i := range ccps {
		c := &ccps[i]
		if !c.Enabled || c.TagID == nil || skip[c.OrgID] {
			continue
		}
		v, _, ok := s.Hooks.Current(*c.TagID)
		if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		var last sql.NullTime
		_ = s.DB.QueryRowContext(ctx, `SELECT max(at) FROM haccp_records WHERE ccp_id = $1 AND source = 'auto'`, c.ID).Scan(&last)
		var lastp *time.Time
		if last.Valid {
			lastp = &last.Time
		}
		wasOut := c.OutSince != nil
		isOut := Evaluate(c, v) != Within
		// A record when due, and when the value crosses a limit either way:
		// the log shows when the excursion began and ended.
		if Due(c, lastp, now) || wasOut != isOut {
			if _, err := s.insertRecord(ctx, c, now, v, "auto", "system", ""); err != nil {
				return err
			}
		}
		if _, err := s.apply(ctx, c, v, now, false, "auto"); err != nil {
			return err
		}
	}
	return nil
}
