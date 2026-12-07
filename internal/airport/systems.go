package airport

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"

	"github.com/lib/pq"
)

// AGL (airfield ground lighting) circuits and BHS (baggage handling) lines,
// read only: a state tag each, the states that are a fault, the texts of
// the states. A fault state is an ISA-18.2 alarm (type agl or bhs) filed
// under the state tag, cleared when the state leaves the fault set; the
// synoptic draws the state with the agl and bhs symbols. Nothing is ever
// commanded.

// System kinds.
const (
	SystemAGL = "agl"
	SystemBHS = "bhs"
)

// System is an AGL circuit or a BHS line.
type System struct {
	ID           int               `json:"id"`
	OrgID        int               `json:"org_id"`
	Kind         string            `json:"kind"`
	Name         string            `json:"name"`
	StateTagID   int               `json:"state_tag_id"`
	FaultValues  []float64         `json:"fault_values"`
	StateTexts   map[string]string `json:"state_texts"`
	Severity     string            `json:"severity"`
	AlarmEventID *int              `json:"alarm_event_id,omitempty"`
	// State and StateText are the live state (filled by the API).
	State     *float64 `json:"state,omitempty"`
	StateText string   `json:"state_text,omitempty"`
	Fault     bool     `json:"fault"`
}

// IsFault says whether a state value is one of the fault states.
func (s *System) IsFault(v float64) bool {
	for _, f := range s.FaultValues {
		if math.Abs(f-v) < 1e-9 {
			return true
		}
	}
	return false
}

// Text is a state's text.
func (s *System) Text(v float64) string {
	k := strconv.FormatFloat(v, 'f', -1, 64)
	if t, ok := s.StateTexts[k]; ok {
		return t
	}
	return k
}

const systemCols = `id, org_id, kind, name, state_tag_id, fault_values, state_texts, severity, alarm_event_id`

func scanSystem(sc interface{ Scan(...interface{}) error }) (System, error) {
	var s System
	var texts []byte
	var alarm sql.NullInt64
	var faults pq.Float64Array
	if err := sc.Scan(&s.ID, &s.OrgID, &s.Kind, &s.Name, &s.StateTagID, &faults, &texts, &s.Severity, &alarm); err != nil {
		return s, err
	}
	s.FaultValues = []float64(faults)
	if s.FaultValues == nil {
		s.FaultValues = []float64{}
	}
	_ = json.Unmarshal(texts, &s.StateTexts)
	if s.StateTexts == nil {
		s.StateTexts = map[string]string{}
	}
	s.AlarmEventID = intPtr(alarm)
	return s, nil
}

// ListSystems lists an organization's systems (org 0: every
// organization's, for the watcher).
func (st *Store) ListSystems(ctx context.Context, org int) ([]System, error) {
	q := `SELECT ` + systemCols + ` FROM airport_systems`
	args := []interface{}{}
	if org > 0 {
		q += ` WHERE org_id = $1`
		args = append(args, org)
	}
	rows, err := st.DB.QueryContext(ctx, q+` ORDER BY kind, name`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []System{}
	for rows.Next() {
		s, err := scanSystem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// SaveSystem creates (id 0) or replaces a system.
func (st *Store) SaveSystem(ctx context.Context, org, id int, s *System) (*System, error) {
	s.Name = strings.TrimSpace(s.Name)
	if s.Kind != SystemAGL && s.Kind != SystemBHS {
		return nil, invalid("kind is agl or bhs")
	}
	if s.Name == "" || len(s.Name) > 120 {
		return nil, invalid("a system needs a name of 1 to 120 characters")
	}
	if s.Severity == "" {
		s.Severity = "warning"
	}
	switch s.Severity {
	case "info", "warning", "critical", "low", "medium", "high":
	default:
		return nil, invalid("unknown severity %q", s.Severity)
	}
	if len(s.FaultValues) > 32 || len(s.StateTexts) > 64 {
		return nil, invalid("at most 32 fault states and 64 state texts")
	}
	tag := s.StateTagID
	if err := st.checkTags(ctx, org, &tag); err != nil || tag <= 0 {
		return nil, invalid("the state tag is not a tag of this organization")
	}
	texts, _ := json.Marshal(s.StateTexts)
	faults := pq.Float64Array(s.FaultValues)
	var err error
	if id == 0 {
		err = st.DB.QueryRowContext(ctx, `INSERT INTO airport_systems (org_id, kind, name, state_tag_id, fault_values, state_texts, severity)
			VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`, org, s.Kind, s.Name, tag, faults, texts, s.Severity).Scan(&id)
	} else {
		var res sql.Result
		res, err = st.DB.ExecContext(ctx, `UPDATE airport_systems SET kind = $3, name = $4, state_tag_id = $5, fault_values = $6,
			state_texts = $7, severity = $8 WHERE id = $1 AND org_id = $2`, id, org, s.Kind, s.Name, tag, faults, texts, s.Severity)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return nil, ErrNotFound
			}
		}
	}
	if err != nil {
		if pe, ok := err.(*pq.Error); ok && pe.Code == "23505" {
			return nil, invalid("a %s named %q exists already", s.Kind, s.Name)
		}
		return nil, err
	}
	out, err := scanSystem(st.DB.QueryRowContext(ctx, `SELECT `+systemCols+` FROM airport_systems WHERE id = $1 AND org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &out, err
}

// DeleteSystem deletes a system, answering the alarm it held open.
func (st *Store) DeleteSystem(ctx context.Context, org, id int) (*int, error) {
	var alarm sql.NullInt64
	err := st.DB.QueryRowContext(ctx, `DELETE FROM airport_systems WHERE id = $1 AND org_id = $2 RETURNING alarm_event_id`, id, org).Scan(&alarm)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return intPtr(alarm), err
}

// SetSystemAlarm records the alarm a system holds open (nil: none).
func (st *Store) SetSystemAlarm(ctx context.Context, id int, alarm *int) error {
	_, err := st.DB.ExecContext(ctx, `UPDATE airport_systems SET alarm_event_id = $2 WHERE id = $1`, id, nullInt(alarm))
	return err
}
