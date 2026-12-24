package workflow

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
)

// AckResult is what became of one alarm of an acknowledgement.
type AckResult struct {
	ID    int    `json:"id"`
	OK    bool   `json:"ok"`
	State string `json:"state,omitempty"`
	Code  string `json:"code,omitempty"`
	Error string `json:"error,omitempty"`
}

// Acked is an occurrence an acknowledgement went through for: the caller
// forwards it (a BACnet device's alarm to its device, the webhooks).
type Acked struct {
	EventID int
	OrgID   int
	TagID   int
	Alias   string
	By      string
	Comment string
}

const maxText = 2000

// MaxAckComment bounds an acknowledgement's comment (the mobile form's too).
const MaxAckComment = 500

// Ack acknowledges alarms of the organization, each on its own: a comment
// where the settings or the definition ask for one, nothing for an alarm
// that has nothing to acknowledge. The results come in the order asked.
func (s *Service) Ack(ctx context.Context, org int, ids []int, by, comment string) ([]AckResult, []Acked, error) {
	comment = strings.TrimSpace(comment)
	if utf8.RuneCountInString(comment) > MaxAckComment {
		return nil, nil, coded("invalid", fmt.Errorf("a comment is at most %d characters", MaxAckComment))
	}
	if len(ids) == 0 || len(ids) > 500 {
		return nil, nil, coded("invalid", fmt.Errorf("acknowledge 1 to 500 alarms at once"))
	}
	st, err := s.Settings(ctx, org)
	if err != nil {
		return nil, nil, err
	}
	out := make([]AckResult, 0, len(ids))
	var done []Acked
	for _, id := range ids {
		r, a := s.ackOne(ctx, org, id, by, comment, &st)
		out = append(out, r)
		if a != nil {
			done = append(done, *a)
		}
	}
	return out, done, nil
}

func (s *Service) ackOne(ctx context.Context, org, id int, by, comment string, st *alarms.Settings) (AckResult, *Acked) {
	fail := func(err error) (AckResult, *Acked) {
		return AckResult{ID: id, Code: CodeOf(err), Error: err.Error()}, nil
	}
	e, err := loadEvent(ctx, s.DB, org, id)
	if err != nil {
		return fail(err)
	}
	if st.CommentRequired(e.Priority, e.DefComment) && comment == "" {
		return fail(alarms.ErrCommentMissing)
	}
	prev := e.occ().State()
	if _, aerr := alarms.Apply(e.occ(), alarms.ActAck); aerr != nil {
		return fail(aerr)
	}
	now := s.now()
	res, err := s.DB.ExecContext(ctx, `
		UPDATE alarm_events SET ack_time = $2, bg_ack_user = $3, ack_comment = $4,
			status = CASE WHEN clear_time IS NULL THEN 'ACKNOWLEDGED' ELSE status END
		WHERE id = $1 AND ack_time IS NULL`, id, now, by, comment)
	if err != nil {
		return fail(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fail(alarms.ErrNothingToAck)
	}
	s.stopEscalation(ctx, id, "acknowledged")
	e.Acked = &now
	if e.Cleared == nil {
		e.Status = "ACKNOWLEDGED"
	}
	t := e.transition(alarms.ActAck, prev, by, comment, now)
	s.publish(&t)
	return AckResult{ID: id, OK: true, State: t.State}, &Acked{EventID: id, OrgID: e.OrgID, TagID: e.TagID, Alias: e.Alias, By: by, Comment: comment}
}

// Close ends an occurrence the process will not clear (its rule was
// deleted, its device is gone, a test): back to normal and acknowledged,
// with a note saying why.
func (s *Service) Close(ctx context.Context, org, id int, by, note string) (string, error) {
	note = strings.TrimSpace(note)
	if note == "" {
		return "", coded("note_required", errors.New("say why the alarm is closed"))
	}
	if len(note) > maxText {
		return "", coded("invalid", fmt.Errorf("a note is at most %d characters", maxText))
	}
	e, err := loadEvent(ctx, s.DB, org, id)
	if err != nil {
		return "", err
	}
	prev := e.occ().State()
	if _, err := alarms.Apply(e.occ(), alarms.ActClose); err != nil {
		return "", err
	}
	now := s.now()
	if _, err := s.DB.ExecContext(ctx, `
		UPDATE alarm_events SET clear_time = COALESCE(clear_time, $2), ack_time = COALESCE(ack_time, $2),
			bg_ack_user = COALESCE(bg_ack_user, $3), ack_comment = CASE WHEN COALESCE(ack_comment, '') = '' THEN $4 ELSE ack_comment END,
			cleared_by = $3, clear_note = $4, status = 'CLEARED', hidden_by = ''
		WHERE id = $1 AND (clear_time IS NULL OR ack_time IS NULL)`, id, now, by, note); err != nil {
		return "", err
	}
	s.stopEscalation(ctx, id, "closed")
	e.Status, e.Hidden = "CLEARED", ""
	if e.Cleared == nil {
		e.Cleared = &now
	}
	if e.Acked == nil {
		e.Acked = &now
	}
	t := e.transition(alarms.ActClose, prev, by, note, now)
	s.publish(&t)
	return e.occ().State(), nil
}

// Note adds a note to an alarm's log.
func (s *Service) Note(ctx context.Context, org, id int, by, note string) error {
	note = strings.TrimSpace(note)
	if note == "" || len(note) > maxText {
		return coded("invalid", fmt.Errorf("a note is 1 to %d characters", maxText))
	}
	e, err := loadEvent(ctx, s.DB, org, id)
	if err != nil {
		return err
	}
	st := e.occ().State()
	record(ctx, s.DB, &Transition{OrgID: e.OrgID, EventID: id, TagID: e.TagID, DefinitionID: e.DefinitionID, AlarmType: e.AlarmType,
		Action: alarms.ActNote, Previous: st, State: st, By: by, Comment: note, At: s.now()}, nil)
	return nil
}

// Raised is what the workflow made of an alarm raised or cleared.
type Raised struct {
	OrgID       int
	State       string
	Previous    string
	Hidden      string // why it is not on the screen; "" when it is
	Priority    int
	Annunciated bool // an operator was shown it
}

// OnRaised is told of every alarm raised (core-api's alarm pipeline, after
// the row is written): whether its point is shelved, out of service or
// suppressed, and, when the operator sees it, its escalation starts.
func (s *Service) OnRaised(ctx context.Context, eventID int) (Raised, error) {
	e, err := loadEvent(ctx, s.DB, 0, eventID)
	if err != nil {
		return Raised{}, err
	}
	if e.DefinitionID != nil {
		s.judgeSuppression(ctx, []int{*e.DefinitionID})
	}
	s.refreshOverlay(ctx, "e.id = $1", []interface{}{eventID}, raisedHidden, "system", false)
	e, err = loadEvent(ctx, s.DB, 0, eventID)
	if err != nil {
		return Raised{}, err
	}
	if e.Hidden != "" {
		_, _ = s.DB.ExecContext(ctx, `UPDATE alarm_events SET annunciated = FALSE WHERE id = $1`, eventID)
		e.Annunciated = false
	} else if e.Cleared == nil && e.Acked == nil {
		s.startEscalation(ctx, e)
	}
	return Raised{OrgID: e.OrgID, State: e.occ().State(), Previous: alarms.StateNormal, Hidden: e.Hidden, Priority: e.Priority,
		Annunciated: e.Annunciated}, nil
}

// OnCleared is told of every alarm back to normal: its escalation stops
// when its policy says so (and always once nothing is left to acknowledge).
func (s *Service) OnCleared(ctx context.Context, eventID int) (Raised, error) {
	e, err := loadEvent(ctx, s.DB, 0, eventID)
	if err != nil {
		return Raised{}, err
	}
	prev := alarms.StateUnacked
	if e.Acked != nil {
		prev = alarms.StateAcked
	}
	stop := true
	var pol sql.NullBool
	if s.DB.QueryRowContext(ctx, `SELECT p.stop_on_clear FROM alarm_escalations es
		JOIN alarm_escalation_policies p ON p.id = es.policy_id WHERE es.event_id = $1`, eventID).Scan(&pol) == nil && pol.Valid {
		stop = pol.Bool
	}
	if stop || !e.occ().Open() {
		s.stopEscalation(ctx, eventID, "cleared")
	}
	hidden := e.Hidden
	if !e.occ().Open() && e.Hidden != "" {
		_, _ = s.DB.ExecContext(ctx, `UPDATE alarm_events SET hidden_by = '' WHERE id = $1`, eventID)
		e.Hidden = ""
	}
	return Raised{OrgID: e.OrgID, State: e.occ().State(), Previous: prev, Hidden: hidden, Priority: e.Priority,
		Annunciated: e.Annunciated}, nil
}

// hideAction is the transition of an overlay coming or going.
func hideAction(old, now string) string {
	rank := map[string]int{"": 0, alarms.HiddenDesign: 1, alarms.HiddenShelved: 2, alarms.HiddenOutOfService: 3}
	on := map[string]string{alarms.HiddenDesign: alarms.ActSuppress, alarms.HiddenShelved: alarms.ActShelve, alarms.HiddenOutOfService: alarms.ActOutOfService}
	off := map[string]string{alarms.HiddenDesign: alarms.ActUnsuppress, alarms.HiddenShelved: alarms.ActUnshelve, alarms.HiddenOutOfService: alarms.ActReturnToService}
	if rank[now] > rank[old] {
		return on[now]
	}
	return off[old]
}

// refreshOverlay brings hidden_by of the open occurrences matching where
// up to date with the shelves and the suppressions, records and publishes
// each change, stops the escalation of what is hidden and announces (and
// escalates) what comes back on the screen still active.
func (s *Service) refreshOverlay(ctx context.Context, where string, args []interface{}, why, by string, announce bool) {
	match := `sh.ended_at IS NULL AND sh.tag_id = e.tag_id AND COALESCE(sh.definition_id, 0) = COALESCE(e.definition_id, 0)
		AND (e.definition_id IS NOT NULL OR sh.alarm_type = e.alarm_type)`
	// #nosec G202 -- where is a fixed fragment of this package; values are bind parameters.
	rows, err := s.DB.QueryContext(ctx, `
		WITH c AS (
			SELECT e.id, e.hidden_by AS old,
				CASE WHEN EXISTS (SELECT 1 FROM alarm_shelves sh WHERE sh.kind = 'out_of_service' AND `+match+`) THEN 'out_of_service'
				     WHEN EXISTS (SELECT 1 FROM alarm_shelves sh WHERE sh.kind = 'shelved' AND `+match+`) THEN 'shelved'
				     WHEN EXISTS (SELECT 1 FROM alarm_suppressions su WHERE su.definition_id = e.definition_id) THEN 'design'
				     ELSE '' END AS new
			FROM alarm_events e
			WHERE `+openCond+` AND `+where+`
		)
		UPDATE alarm_events e SET hidden_by = c.new FROM c WHERE e.id = c.id AND c.old <> c.new
		RETURNING e.id, c.old, c.new`, args...)
	if err != nil {
		log.Printf("[ALARM-WF] overlay: %v", err)
		return
	}
	type change struct {
		id       int
		old, new string
	}
	var changes []change
	for rows.Next() {
		var c change
		if rows.Scan(&c.id, &c.old, &c.new) == nil {
			changes = append(changes, c)
		}
	}
	if err := rows.Err(); err != nil {
		log.Printf("[ALARM-WF] overlay: %v", err)
	}
	_ = rows.Close()
	now := s.now()
	for _, c := range changes {
		e, err := loadEvent(ctx, s.DB, 0, c.id)
		if err != nil {
			continue
		}
		prevOcc := e.occ()
		prevOcc.Hidden = c.old
		t := e.transition(hideAction(c.old, c.new), prevOcc.State(), by, s.overlayWhy(ctx, e, c.new, why), now)
		record(ctx, s.DB, &t, nil)
		s.publish(&t)
		switch {
		case c.new != "":
			s.stopEscalation(ctx, e.ID, c.new)
		case announce && e.Cleared == nil && e.Acked == nil:
			_, _ = s.DB.ExecContext(ctx, `UPDATE alarm_events SET annunciated = TRUE WHERE id = $1`, e.ID)
			if s.Announce != nil {
				var v float64
				if e.Value != nil {
					v = *e.Value
				}
				s.Announce(Announcement{OrgID: e.OrgID, EventID: e.ID, DefinitionID: e.DefinitionID, TagAlias: e.Alias,
					Severity: e.Severity, Message: e.Message, Value: v, At: now})
			}
			s.startEscalation(ctx, e)
		}
	}
}

// overlayWhy is the reason recorded with an overlay change: for an alarm
// raised hidden, why its point is hidden (the suppression's reason: "machine
// setup", "rule x active"; the shelf's), else the caller's.
func (s *Service) overlayWhy(ctx context.Context, e *event, hidden, why string) string {
	var reason string
	switch {
	case hidden == alarms.HiddenDesign && e.DefinitionID != nil:
		_ = s.DB.QueryRowContext(ctx, `SELECT reason FROM alarm_suppressions WHERE definition_id = $1`, *e.DefinitionID).Scan(&reason)
	case hidden != "" && why == raisedHidden:
		_ = s.DB.QueryRowContext(ctx, `SELECT reason FROM alarm_shelves sh WHERE sh.ended_at IS NULL AND sh.kind = $1
			AND sh.tag_id = $2 AND COALESCE(sh.definition_id, 0) = $3 AND (sh.definition_id IS NOT NULL OR sh.alarm_type = $4)`,
			hidden, e.TagID, defOrZero(e.DefinitionID), e.AlarmType).Scan(&reason)
	}
	if reason == "" {
		return why
	}
	return reason
}

// raisedHidden is the reason given for an alarm raised on a hidden point.
const raisedHidden = "raised while hidden"

// Target names an alarm point: by one of its occurrences, or by its tag
// and definition (or alarm type, for an alarm no definition describes).
type Target struct {
	EventID      int    `json:"event_id,omitempty"`
	TagID        int    `json:"tag_id,omitempty"`
	DefinitionID *int   `json:"definition_id,omitempty"`
	AlarmType    string `json:"alarm_type,omitempty"`
}

// point is a resolved Target.
type point struct {
	org, tag  int
	def       *int
	alarmType string
	priority  int
	severity  string
	message   string
}

func (p *point) key() string { return alarms.PointKey(p.tag, p.def, p.alarmType) }

func (p *point) where() (string, []interface{}) {
	if p.def != nil {
		return "e.definition_id = $1", []interface{}{*p.def}
	}
	return "e.tag_id = $1 AND e.definition_id IS NULL AND e.alarm_type = $2", []interface{}{p.tag, p.alarmType}
}

func (s *Service) resolve(ctx context.Context, org int, t Target) (*point, error) {
	if t.EventID > 0 {
		e, err := loadEvent(ctx, s.DB, org, t.EventID)
		if err != nil {
			return nil, err
		}
		return &point{org: e.OrgID, tag: e.TagID, def: e.DefinitionID, alarmType: e.AlarmType, priority: e.Priority,
			severity: e.Severity, message: e.Message}, nil
	}
	if t.TagID <= 0 || tagOrg(ctx, s.DB, t.TagID) != org {
		return nil, ErrNotFound
	}
	p := &point{org: org, tag: t.TagID, alarmType: strings.TrimSpace(t.AlarmType)}
	if t.DefinitionID != nil && *t.DefinitionID > 0 {
		var prio sql.NullInt64
		err := s.DB.QueryRowContext(ctx, `SELECT alarm_type, priority, severity, COALESCE(message, '') FROM alarm_definitions
			WHERE id = $1 AND tag_id = $2`, *t.DefinitionID, t.TagID).Scan(&p.alarmType, &prio, &p.severity, &p.message)
		if err != nil {
			return nil, ErrNotFound
		}
		d := *t.DefinitionID
		p.def = &d
		p.priority = alarms.PriorityFromSeverity(p.severity)
		if prio.Valid {
			p.priority = int(prio.Int64)
		}
		return p, nil
	}
	if p.alarmType == "" {
		return nil, coded("invalid", errors.New("name the alarm: event_id, definition_id or alarm_type"))
	}
	p.priority = alarms.PriorityLow
	_ = s.DB.QueryRowContext(ctx, `SELECT COALESCE(MIN(priority), 4) FROM alarm_events WHERE tag_id = $1 AND definition_id IS NULL
		AND alarm_type = $2`, p.tag, p.alarmType).Scan(&p.priority)
	return p, nil
}

// ShelfResult is what became of one point of a shelve or a removal.
type ShelfResult struct {
	Point   string     `json:"point"`
	EventID int        `json:"event_id,omitempty"`
	ShelfID int        `json:"shelf_id,omitempty"`
	Until   *time.Time `json:"until,omitempty"`
	OK      bool       `json:"ok"`
	Code    string     `json:"code,omitempty"`
	Error   string     `json:"error,omitempty"`
}

// Shelve puts alarm points aside for d with a reason (kind shelved, an
// operator's), or takes them out of service until until (kind
// out_of_service, an administrator's; nil until: until returned).
func (s *Service) Shelve(ctx context.Context, org int, targets []Target, kind string, d time.Duration, until *time.Time, reason, by string) ([]ShelfResult, error) {
	reason = strings.TrimSpace(reason)
	if len(reason) > maxText {
		return nil, coded("invalid", fmt.Errorf("a reason is at most %d characters", maxText))
	}
	if len(targets) == 0 || len(targets) > 200 {
		return nil, coded("invalid", errors.New("name 1 to 200 alarms"))
	}
	st, err := s.Settings(ctx, org)
	if err != nil {
		return nil, err
	}
	now := s.now()
	var out []ShelfResult
	for _, t := range targets {
		r := ShelfResult{EventID: t.EventID}
		p, err := s.resolve(ctx, org, t)
		if err == nil {
			r.Point = p.key()
			err = s.shelvePoint(ctx, p, kind, d, until, reason, by, now, &st, &r)
		}
		if err != nil {
			r.Code, r.Error = CodeOf(err), err.Error()
		} else {
			r.OK = true
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *Service) shelvePoint(ctx context.Context, p *point, kind string, d time.Duration, until *time.Time, reason, by string,
	now time.Time, st *alarms.Settings, r *ShelfResult) error {
	var end *time.Time
	switch kind {
	case alarms.HiddenShelved:
		if err := st.CheckShelve(p.priority, d, reason); err != nil {
			return err
		}
		var oos bool
		_ = s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM alarm_shelves WHERE ended_at IS NULL AND kind = 'out_of_service'
			AND tag_id = $1 AND COALESCE(definition_id, 0) = $2 AND alarm_type = $3)`, p.tag, defOrZero(p.def), p.alarmType).Scan(&oos)
		if oos {
			return alarms.ErrOutOfService
		}
		x := now.Add(d)
		end = &x
	case alarms.HiddenOutOfService:
		if reason == "" {
			return alarms.ErrReasonMissing
		}
		if until != nil {
			if !until.After(now) {
				return coded("invalid", errors.New("until is in the past"))
			}
			end = until
		}
	default:
		return coded("invalid", fmt.Errorf("unknown kind %q", kind))
	}
	err := s.DB.QueryRowContext(ctx, `
		INSERT INTO alarm_shelves (org_id, tag_id, definition_id, alarm_type, kind, reason, created_by, created_at, until)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (kind, tag_id, COALESCE(definition_id, 0), alarm_type) WHERE ended_at IS NULL
		DO UPDATE SET reason = EXCLUDED.reason, created_by = EXCLUDED.created_by, created_at = EXCLUDED.created_at, until = EXCLUDED.until
		RETURNING id`, p.org, p.tag, p.def, p.alarmType, kind, reason, by, now, end).Scan(&r.ShelfID)
	if err != nil {
		return err
	}
	r.Until = end
	s.afterPointChange(ctx, p, kind, true, by, reason, end, now)
	return nil
}

func defOrZero(d *int) int {
	if d == nil {
		return 0
	}
	return *d
}

// afterPointChange brings the point's open occurrences up to date and, when
// it has none, publishes and records the change of the point itself.
func (s *Service) afterPointChange(ctx context.Context, p *point, kind string, on bool, by, reason string, until *time.Time, now time.Time) {
	where, args := p.where()
	var open int
	// #nosec G202 -- where is a fixed fragment; values are bind parameters.
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM alarm_events e WHERE `+openCond+` AND `+where, args...).Scan(&open)
	s.refreshOverlay(ctx, where, args, reason, by, true)
	if open > 0 {
		return
	}
	state, prev, action := alarms.StateNormal, alarms.StateNormal, ""
	hidden := map[string]string{alarms.HiddenShelved: alarms.StateShelved, alarms.HiddenOutOfService: alarms.StateOutOfService}
	acts := map[bool]map[string]string{
		true:  {alarms.HiddenShelved: alarms.ActShelve, alarms.HiddenOutOfService: alarms.ActOutOfService},
		false: {alarms.HiddenShelved: alarms.ActUnshelve, alarms.HiddenOutOfService: alarms.ActReturnToService},
	}
	action = acts[on][kind]
	if on {
		state = hidden[kind]
	} else {
		prev = hidden[kind]
	}
	t := &Transition{OrgID: p.org, TagID: p.tag, DefinitionID: p.def, AlarmType: p.alarmType, Action: action, State: state,
		Previous: prev, Status: "NORMAL", Severity: p.severity, Message: p.message, Priority: p.priority, By: by, Comment: reason,
		Until: until, At: now}
	record(ctx, s.DB, t, nil)
	s.publish(t)
}

// Unshelve ends shelves (kind shelved) or returns points to service (kind
// out_of_service), by shelf id or by target.
func (s *Service) Unshelve(ctx context.Context, org int, shelfIDs []int, targets []Target, kind, by, reason string) ([]ShelfResult, error) {
	var out []ShelfResult
	for _, t := range targets {
		r := ShelfResult{EventID: t.EventID}
		p, err := s.resolve(ctx, org, t)
		if err == nil {
			r.Point = p.key()
			err = s.DB.QueryRowContext(ctx, `SELECT id FROM alarm_shelves WHERE org_id = $1 AND ended_at IS NULL AND kind = $2
				AND tag_id = $3 AND COALESCE(definition_id, 0) = $4 AND alarm_type = $5`,
				org, kind, p.tag, defOrZero(p.def), p.alarmType).Scan(&r.ShelfID)
			if errors.Is(err, sql.ErrNoRows) {
				err = coded("not_shelved", fmt.Errorf("the alarm is not %s", strings.ReplaceAll(kind, "_", " ")))
			}
		}
		if err != nil {
			r.Code, r.Error = CodeOf(err), err.Error()
			out = append(out, r)
			continue
		}
		shelfIDs = append(shelfIDs, r.ShelfID)
	}
	if len(shelfIDs) == 0 {
		return out, nil
	}
	ended, err := s.endShelves(ctx, `org_id = $1 AND kind = $2 AND id = ANY($3)`, []interface{}{org, kind, pq.Array(shelfIDs)}, by, reason)
	if err != nil {
		return nil, err
	}
	got := map[int]bool{}
	for _, id := range ended {
		got[id] = true
	}
	for _, id := range shelfIDs {
		found := false
		for i := range out {
			if out[i].ShelfID == id {
				out[i].OK, found = got[id], true
			}
		}
		if !found {
			r := ShelfResult{ShelfID: id, OK: got[id]}
			if !got[id] {
				r.Code, r.Error = "not_found", "no such shelf open"
			}
			out = append(out, r)
		}
	}
	return out, nil
}

// endShelves closes the open shelves matching where and updates their
// points; the ids closed come back.
func (s *Service) endShelves(ctx context.Context, where string, args []interface{}, by, reason string) ([]int, error) {
	now := s.now()
	n := len(args)
	args = append(args, now, by, reason)
	// #nosec G202 -- where is a fixed fragment; values are bind parameters.
	rows, err := s.DB.QueryContext(ctx, fmt.Sprintf(`UPDATE alarm_shelves SET ended_at = $%d, ended_by = $%d, end_reason = $%d
		WHERE ended_at IS NULL AND %s
		RETURNING id, org_id, tag_id, definition_id, alarm_type, kind`, n+1, n+2, n+3, where), args...)
	if err != nil {
		return nil, err
	}
	type ended struct {
		id   int
		p    point
		kind string
	}
	var list []ended
	for rows.Next() {
		var x ended
		var def sql.NullInt64
		if rows.Scan(&x.id, &x.p.org, &x.p.tag, &def, &x.p.alarmType, &x.kind) == nil {
			if def.Valid {
				d := int(def.Int64)
				x.p.def = &d
			}
			list = append(list, x)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	_ = rows.Close()
	var ids []int
	for i := range list {
		x := &list[i]
		ids = append(ids, x.id)
		x.p.priority = alarms.PriorityLow
		if x.p.def != nil {
			var prio sql.NullInt64
			_ = s.DB.QueryRowContext(ctx, `SELECT priority, severity, COALESCE(message, '') FROM alarm_definitions WHERE id = $1`, *x.p.def).
				Scan(&prio, &x.p.severity, &x.p.message)
			x.p.priority = alarms.PriorityFromSeverity(x.p.severity)
			if prio.Valid {
				x.p.priority = int(prio.Int64)
			}
		}
		s.afterPointChange(ctx, &x.p, x.kind, false, by, reason, nil, now)
	}
	return ids, nil
}

// expireShelves ends the shelves whose time is up.
func (s *Service) expireShelves(ctx context.Context) {
	if _, err := s.endShelves(ctx, `until IS NOT NULL AND until <= $1`, []interface{}{s.now()}, "system", "expired"); err != nil {
		log.Printf("[ALARM-WF] expiring shelves: %v", err)
	}
}
