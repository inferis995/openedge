package workflow

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
)

// ShelfInfo is the shelf (or removal from service) over an alarm's point.
type ShelfInfo struct {
	ID     int        `json:"id"`
	Kind   string     `json:"kind"`
	Reason string     `json:"reason"`
	By     string     `json:"by"`
	Since  time.Time  `json:"since"`
	Until  *time.Time `json:"until,omitempty"`
}

// EscalationInfo is where an alarm's escalation stands.
type EscalationInfo struct {
	PolicyID   *int       `json:"policy_id,omitempty"`
	Policy     string     `json:"policy,omitempty"`
	Level      int        `json:"level"`
	Cycle      int        `json:"cycle"`
	NextAt     *time.Time `json:"next_at,omitempty"`
	StoppedAt  *time.Time `json:"stopped_at,omitempty"`
	StopReason string     `json:"stop_reason,omitempty"`
}

// ConsoleRow is an alarm on the console.
type ConsoleRow struct {
	ID               int             `json:"id"`
	TagID            int             `json:"tag_id"`
	DefinitionID     *int            `json:"definition_id,omitempty"`
	Point            string          `json:"point"`
	Tag              string          `json:"tag"`
	SiteID           int             `json:"site_id"`
	Site             string          `json:"site"`
	AreaID           int             `json:"area_id"`
	Area             string          `json:"area"`
	AssetID          *int            `json:"asset_id,omitempty"`
	Machine          string          `json:"machine,omitempty"`
	AlarmType        string          `json:"alarm_type"`
	Severity         string          `json:"severity"`
	Message          string          `json:"message"`
	Priority         int             `json:"priority"`
	State            string          `json:"state"`
	CoreState        string          `json:"core_state"`
	Status           string          `json:"status"`
	Value            *float64        `json:"value,omitempty"`
	RaisedAt         time.Time       `json:"raised_at"`
	ClearedAt        *time.Time      `json:"cleared_at,omitempty"`
	AckedAt          *time.Time      `json:"acked_at,omitempty"`
	AckedBy          string          `json:"acked_by,omitempty"`
	AckComment       string          `json:"ack_comment,omitempty"`
	ClearedBy        string          `json:"cleared_by,omitempty"`
	ClearNote        string          `json:"clear_note,omitempty"`
	ResponseTargetS  int             `json:"response_target_s"`
	Overdue          bool            `json:"overdue"`
	CommentRequired  bool            `json:"comment_required"`
	SuppressedReason string          `json:"suppressed_reason,omitempty"`
	Shelf            *ShelfInfo      `json:"shelf,omitempty"`
	Escalation       *EscalationInfo `json:"escalation,omitempty"`
	Cause            string          `json:"cause,omitempty"`
	Consequence      string          `json:"consequence,omitempty"`
	CorrectiveAction string          `json:"corrective_action,omitempty"`
}

// Filter narrows the console.
type Filter struct {
	States        []string
	Priorities    []int
	SiteID        int
	AreaID        int
	AssetID       int
	TagID         int
	Query         string
	IncludeHidden bool // shelved, suppressed and out-of-service alarms too
	Limit         int
	// Plant keeps the list to the areas of a limited account.
	Plant *plantscope.Scope
}

const consoleSelect = `
	SELECT e.id, e.tag_id, e.definition_id, e.status, e.alarm_type, e.severity, COALESCE(e.message, ''), e.value_at_trigger,
	       e.trigger_time, e.clear_time, e.ack_time, COALESCE(e.bg_ack_user, ''), COALESCE(e.ack_comment, ''),
	       COALESCE(e.cleared_by, ''), COALESCE(e.clear_note, ''), COALESCE(e.priority, 4), e.ack_required, e.hidden_by,
	       t.alias, s.id, s.name, a.id, a.name, m.id, COALESCE(m.name, ''),
	       COALESCE(d.ack_comment_required, FALSE), d.response_time_s, COALESCE(d.cause, ''), COALESCE(d.consequence, ''),
	       COALESCE(d.corrective_action, ''), COALESCE(su.reason, ''),
	       sh.id, sh.kind, sh.reason, sh.created_by, sh.created_at, sh.until,
	       es.policy_id, p.name, es.level, es.cycle, es.next_at, es.stopped_at, es.stop_reason
	FROM alarm_events e` + orgJoin + `
	LEFT JOIN alarm_definitions d ON d.id = e.definition_id
	LEFT JOIN alarm_suppressions su ON su.definition_id = e.definition_id
	LEFT JOIN LATERAL (SELECT x.id, x.name FROM asset_tags at JOIN assets x ON x.id = at.asset_id AND x.org_id = s.org_id
		WHERE at.tag_id = e.tag_id ORDER BY at.asset_id LIMIT 1) m ON TRUE
	LEFT JOIN LATERAL (SELECT sh.id, sh.kind, sh.reason, sh.created_by, sh.created_at, sh.until FROM alarm_shelves sh
		WHERE sh.ended_at IS NULL AND sh.tag_id = e.tag_id AND COALESCE(sh.definition_id, 0) = COALESCE(e.definition_id, 0)
		  AND (e.definition_id IS NOT NULL OR sh.alarm_type = e.alarm_type)
		ORDER BY sh.kind = 'out_of_service' DESC LIMIT 1) sh ON TRUE
	LEFT JOIN alarm_escalations es ON es.event_id = e.id
	LEFT JOIN alarm_escalation_policies p ON p.id = es.policy_id`

func (s *Service) scanConsole(rows *sql.Rows, st *alarms.Settings, now time.Time) (*ConsoleRow, error) {
	var r ConsoleRow
	var def, asset, resp, shID, polID, level, cycle sql.NullInt64
	var val sql.NullFloat64
	var cleared, acked, shSince, shUntil, nextAt, stoppedAt sql.NullTime
	var ackRequired, defComment bool
	var hidden string
	var shKind, shReason, shBy, polName, stopReason sql.NullString
	if err := rows.Scan(&r.ID, &r.TagID, &def, &r.Status, &r.AlarmType, &r.Severity, &r.Message, &val,
		&r.RaisedAt, &cleared, &acked, &r.AckedBy, &r.AckComment, &r.ClearedBy, &r.ClearNote, &r.Priority, &ackRequired, &hidden,
		&r.Tag, &r.SiteID, &r.Site, &r.AreaID, &r.Area, &asset, &r.Machine,
		&defComment, &resp, &r.Cause, &r.Consequence, &r.CorrectiveAction, &r.SuppressedReason,
		&shID, &shKind, &shReason, &shBy, &shSince, &shUntil,
		&polID, &polName, &level, &cycle, &nextAt, &stoppedAt, &stopReason); err != nil {
		return nil, err
	}
	ip := func(n sql.NullInt64) *int {
		if !n.Valid {
			return nil
		}
		v := int(n.Int64)
		return &v
	}
	tp := func(n sql.NullTime) *time.Time {
		if !n.Valid {
			return nil
		}
		v := n.Time
		return &v
	}
	r.DefinitionID, r.AssetID = ip(def), ip(asset)
	if val.Valid {
		r.Value = &val.Float64
	}
	r.ClearedAt, r.AckedAt = tp(cleared), tp(acked)
	o := alarms.Occurrence{Active: !cleared.Valid, Acked: acked.Valid, AckRequired: ackRequired, Hidden: hidden}
	r.State, r.CoreState = o.State(), o.CoreState()
	r.Point = alarms.PointKey(r.TagID, r.DefinitionID, r.AlarmType)
	target := st.ResponseTarget(r.Priority, ip(resp))
	r.ResponseTargetS = int(target.Seconds())
	r.Overdue = target > 0 && !acked.Valid && now.Sub(r.RaisedAt) > target
	r.CommentRequired = st.CommentRequired(r.Priority, defComment)
	if shID.Valid {
		r.Shelf = &ShelfInfo{ID: int(shID.Int64), Kind: shKind.String, Reason: shReason.String, By: shBy.String, Since: shSince.Time, Until: tp(shUntil)}
	}
	if level.Valid {
		r.Escalation = &EscalationInfo{PolicyID: ip(polID), Policy: polName.String, Level: int(level.Int64), Cycle: int(cycle.Int64),
			NextAt: tp(nextAt), StoppedAt: tp(stoppedAt), StopReason: stopReason.String}
	}
	return &r, nil
}

var stateOrder = map[string]int{alarms.StateUnacked: 0, alarms.StateRTNUnacked: 1, alarms.StateAcked: 2, alarms.StateShelved: 3,
	alarms.StateSuppressed: 4, alarms.StateOutOfService: 5, alarms.StateNormal: 6}

// where is the filter's SQL, for the organization.
func (f *Filter) where(org int) (where []string, args []interface{}) {
	where = []string{"s.org_id = $1", openCond, f.Plant.Areas("a.id")}
	args = []interface{}{org}
	arg := func(v interface{}) string { args = append(args, v); return fmt.Sprintf("$%d", len(args)) }
	if len(f.Priorities) > 0 {
		where = append(where, "COALESCE(e.priority, 4) = ANY("+arg(pq.Array(f.Priorities))+")")
	}
	for _, c := range []struct {
		col string
		v   int
	}{{"s.id", f.SiteID}, {"a.id", f.AreaID}, {"m.id", f.AssetID}, {"e.tag_id", f.TagID}} {
		if c.v > 0 {
			where = append(where, c.col+" = "+arg(c.v))
		}
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		like := arg("%" + strings.ToLower(q) + "%")
		where = append(where, "(lower(t.alias) LIKE "+like+" OR lower(COALESCE(e.message, '')) LIKE "+like+")")
	}
	return where, args
}

func (f *Filter) limit() int {
	if f.Limit <= 0 || f.Limit > 2000 {
		return 1000
	}
	return f.Limit
}

// keeps says whether an alarm in state st passes the filter's states: the
// ones asked, or, none asked, what is on the screen (the hidden ones too
// with IncludeHidden).
func (f *Filter) keeps(st string) bool {
	if len(f.States) > 0 {
		for _, x := range f.States {
			if x == st {
				return true
			}
		}
		return false
	}
	hidden := st == alarms.StateShelved || st == alarms.StateSuppressed || st == alarms.StateOutOfService
	return !hidden || f.IncludeHidden
}

// Console lists the organization's alarms that ask for something (active,
// or back to normal waiting for an acknowledgement): unacknowledged first,
// then by priority, newest first.
func (s *Service) Console(ctx context.Context, org int, f *Filter) ([]ConsoleRow, error) {
	st, err := s.Settings(ctx, org)
	if err != nil {
		return nil, err
	}
	where, args := f.where(org)
	// #nosec G202 -- the WHERE list is made of fixed fragments; every value is a bind parameter.
	rows, err := s.DB.QueryContext(ctx, consoleSelect+` WHERE `+strings.Join(where, " AND ")+
		` ORDER BY COALESCE(e.priority, 4), e.trigger_time DESC`+fmt.Sprintf(" LIMIT %d", f.limit()), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	now := s.now()
	out := []ConsoleRow{}
	for rows.Next() {
		r, serr := s.scanConsole(rows, &st, now)
		if serr != nil {
			return nil, serr
		}
		if f.keeps(r.State) {
			out = append(out, *r)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Stable: unacknowledged first, then the rest in the query's order.
	sortByState(out)
	return out, nil
}

func sortByState(list []ConsoleRow) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && stateOrder[list[j].State] < stateOrder[list[j-1].State]; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}

// TransitionRow is an entry of an alarm's log.
type TransitionRow struct {
	ID      int64           `json:"id"`
	Action  string          `json:"action"`
	From    string          `json:"from"`
	To      string          `json:"to"`
	By      string          `json:"by"`
	Comment string          `json:"comment,omitempty"`
	Detail  json.RawMessage `json:"detail,omitempty"`
	At      time.Time       `json:"at"`
}

// Detail is an alarm with its log.
type Detail struct {
	ConsoleRow
	Transitions []TransitionRow `json:"transitions"`
	// The fields of the mobile alarm page (docs/modules/MOBILE.md), under the names
	// GET /api/alarms/{id} has always answered with.
	OrgID          int        `json:"org_id"`
	ValueAtTrigger *float64   `json:"value_at_trigger,omitempty"`
	TriggerTime    time.Time  `json:"trigger_time"`
	ClearTime      *time.Time `json:"clear_time,omitempty"`
	AckUser        *string    `json:"bg_ack_user,omitempty"`
	AckTime        *time.Time `json:"ack_time,omitempty"`
	TagName        string     `json:"tag_name"`
	TagCode        string     `json:"tag_code"`
	Unit           string     `json:"unit"`
	GatewayID      int        `json:"gateway_id"`
	GatewayName    string     `json:"gateway_name"`
	AreaName       string     `json:"area_name"`
	SiteName       string     `json:"site_name"`
}

// Get reads one alarm of the organization (org 0: of any organization, for
// a global administrator), whatever its state, with every transition it
// went through.
func (s *Service) Get(ctx context.Context, org, id int) (*Detail, error) {
	if org == 0 {
		var owner int
		if err := s.DB.QueryRowContext(ctx, `SELECT s.org_id FROM alarm_events e`+orgJoin+` WHERE e.id = $1`, id).Scan(&owner); err != nil {
			return nil, ErrNotFound
		}
		org = owner
	}
	st, err := s.Settings(ctx, org)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, consoleSelect+` WHERE s.org_id = $1 AND e.id = $2`, org, id)
	if err != nil {
		return nil, err
	}
	var d *Detail
	if rows.Next() {
		r, serr := s.scanConsole(rows, &st, s.now())
		if serr != nil {
			_ = rows.Close()
			return nil, serr
		}
		d = &Detail{ConsoleRow: *r}
	}
	_ = rows.Close()
	if d == nil {
		return nil, ErrNotFound
	}
	d.OrgID, d.ValueAtTrigger, d.TriggerTime, d.ClearTime, d.AckTime = org, d.Value, d.RaisedAt, d.ClearedAt, d.AckedAt
	if d.AckedBy != "" {
		u := d.AckedBy
		d.AckUser = &u
	}
	d.TagName, d.AreaName, d.SiteName = d.Tag, d.Area, d.Site
	if serr := s.DB.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(t.alias, ''), t.code, ''), COALESCE(t.code, ''), COALESCE(t.eu_unit, ''), g.id, g.name
		FROM alarm_events e JOIN tags t ON t.id = e.tag_id JOIN gateways g ON g.id = t.gateway_id WHERE e.id = $1`, id).
		Scan(&d.TagName, &d.TagCode, &d.Unit, &d.GatewayID, &d.GatewayName); serr != nil {
		return nil, serr
	}
	d.Transitions, err = s.transitions(ctx, org, "event_id = $2", id)
	return d, err
}

func (s *Service) transitions(ctx context.Context, org int, where string, arg interface{}) ([]TransitionRow, error) {
	// #nosec G202 -- where is a fixed fragment of this package.
	rows, err := s.DB.QueryContext(ctx, `SELECT id, action, from_state, to_state, by, comment, detail, at FROM alarm_transitions
		WHERE org_id = $1 AND `+where+` ORDER BY at, id LIMIT 500`, org, arg)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []TransitionRow{}
	for rows.Next() {
		var t TransitionRow
		var detail []byte
		if err := rows.Scan(&t.ID, &t.Action, &t.From, &t.To, &t.By, &t.Comment, &detail, &t.At); err != nil {
			return nil, err
		}
		if len(detail) > 0 {
			t.Detail = detail
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ShelfRow is an open shelf or removal from service, with its point.
type ShelfRow struct {
	ShelfInfo
	Point        string `json:"point"`
	TagID        int    `json:"tag_id"`
	Tag          string `json:"tag"`
	DefinitionID *int   `json:"definition_id,omitempty"`
	AlarmType    string `json:"alarm_type"`
	Message      string `json:"message,omitempty"`
}

// Shelves lists the organization's open shelves and removals from service.
func (s *Service) Shelves(ctx context.Context, org int) ([]ShelfRow, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT sh.id, sh.kind, sh.reason, sh.created_by, sh.created_at, sh.until, sh.tag_id, t.alias,
		sh.definition_id, sh.alarm_type, COALESCE(d.message, '')
		FROM alarm_shelves sh JOIN tags t ON t.id = sh.tag_id LEFT JOIN alarm_definitions d ON d.id = sh.definition_id
		WHERE sh.org_id = $1 AND sh.ended_at IS NULL ORDER BY sh.created_at DESC`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []ShelfRow{}
	for rows.Next() {
		var r ShelfRow
		var def sql.NullInt64
		var until sql.NullTime
		if err := rows.Scan(&r.ID, &r.Kind, &r.Reason, &r.By, &r.Since, &until, &r.TagID, &r.Tag, &def, &r.AlarmType, &r.Message); err != nil {
			return nil, err
		}
		if until.Valid {
			r.Until = &until.Time
		}
		if def.Valid {
			v := int(def.Int64)
			r.DefinitionID = &v
		}
		r.Point = alarms.PointKey(r.TagID, r.DefinitionID, r.AlarmType)
		out = append(out, r)
	}
	return out, rows.Err()
}

// DefinitionRow is an alarm definition with its rationalization: a row of
// the master alarm database.
type DefinitionRow struct {
	ID                     int      `json:"id"`
	TagID                  int      `json:"tag_id"`
	Tag                    string   `json:"tag"`
	Area                   string   `json:"area"`
	Machine                string   `json:"machine,omitempty"`
	AlarmType              string   `json:"alarm_type"`
	Threshold              *float64 `json:"threshold,omitempty"`
	Severity               string   `json:"severity"`
	Priority               int      `json:"priority"`
	PrioritySet            bool     `json:"priority_set"`
	Message                string   `json:"message"`
	Enabled                bool     `json:"enabled"`
	Cause                  string   `json:"cause"`
	Consequence            string   `json:"consequence"`
	CorrectiveAction       string   `json:"corrective_action"`
	ResponseTimeS          int      `json:"response_time_s"`
	AckCommentRequired     bool     `json:"ack_comment_required"`
	EscalationPolicyID     *int     `json:"escalation_policy_id,omitempty"`
	SuppressWhenNotRunning bool     `json:"suppress_when_not_running"`
	SuppressRuleID         *int     `json:"suppress_rule_id,omitempty"`
	Rationalized           bool     `json:"rationalized"`
}

// Definitions is the organization's master alarm database.
func (s *Service) Definitions(ctx context.Context, org int) ([]DefinitionRow, error) {
	st, err := s.Settings(ctx, org)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT d.id, d.tag_id, t.alias, a.name, COALESCE(m.name, ''), d.alarm_type, d.threshold,
		COALESCE(d.severity, ''), d.priority, COALESCE(d.message, ''), COALESCE(d.enabled, TRUE), d.cause, d.consequence, d.corrective_action,
		d.response_time_s, d.ack_comment_required, d.escalation_policy_id, d.suppress_when_not_running, d.suppress_rule_id
		FROM alarm_definitions d JOIN tags t ON t.id = d.tag_id JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		LEFT JOIN LATERAL (SELECT x.name FROM asset_tags at JOIN assets x ON x.id = at.asset_id AND x.org_id = s.org_id
			WHERE at.tag_id = d.tag_id ORDER BY at.asset_id LIMIT 1) m ON TRUE
		WHERE s.org_id = $1 ORDER BY t.alias, d.id`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []DefinitionRow{}
	for rows.Next() {
		var r DefinitionRow
		var prio, resp, pol, rule sql.NullInt64
		var thr sql.NullFloat64
		if err := rows.Scan(&r.ID, &r.TagID, &r.Tag, &r.Area, &r.Machine, &r.AlarmType, &thr, &r.Severity, &prio, &r.Message, &r.Enabled,
			&r.Cause, &r.Consequence, &r.CorrectiveAction, &resp, &r.AckCommentRequired, &pol, &r.SuppressWhenNotRunning, &rule); err != nil {
			return nil, err
		}
		if thr.Valid {
			r.Threshold = &thr.Float64
		}
		r.Priority, r.PrioritySet = alarms.PriorityFromSeverity(r.Severity), prio.Valid
		if prio.Valid {
			r.Priority = int(prio.Int64)
		}
		var own *int
		if resp.Valid {
			v := int(resp.Int64)
			own = &v
		}
		r.ResponseTimeS = int(st.ResponseTarget(r.Priority, own).Seconds())
		if pol.Valid {
			v := int(pol.Int64)
			r.EscalationPolicyID = &v
		}
		if rule.Valid {
			v := int(rule.Int64)
			r.SuppressRuleID = &v
		}
		r.Rationalized = r.PrioritySet && r.Cause != "" && r.Consequence != "" && r.CorrectiveAction != ""
		out = append(out, r)
	}
	return out, rows.Err()
}

// KPIFilter narrows the figures to a site or an area.
type KPIFilter struct {
	SiteID int
	AreaID int
	// Plant keeps the figures to the areas of a limited account.
	Plant *plantscope.Scope
}

// KPI works out the organization's alarm-system figures over [from, to).
func (s *Service) KPI(ctx context.Context, org int, from, to time.Time, f KPIFilter) (*alarms.KPIReport, error) {
	st, err := s.Settings(ctx, org)
	if err != nil {
		return nil, err
	}
	scope, args := "s.org_id = $1 AND "+f.Plant.Areas("a.id"), []interface{}{org}
	if f.SiteID > 0 {
		args = append(args, f.SiteID)
		scope += fmt.Sprintf(" AND s.id = $%d", len(args))
	}
	if f.AreaID > 0 {
		args = append(args, f.AreaID)
		scope += fmt.Sprintf(" AND a.id = $%d", len(args))
	}
	load := func(cond string, extra ...interface{}) ([]alarms.KPIOccurrence, error) {
		a := append(append([]interface{}{}, args...), extra...)
		// #nosec G202 -- scope and cond are fixed fragments; values are bind parameters.
		rows, qerr := s.DB.QueryContext(ctx, `SELECT e.id, e.tag_id, e.definition_id, e.alarm_type, t.alias, COALESCE(e.message, ''),
			COALESCE(e.priority, 4), e.trigger_time, e.clear_time, e.ack_time, e.annunciated, d.response_time_s
			FROM alarm_events e`+orgJoin+` LEFT JOIN alarm_definitions d ON d.id = e.definition_id
			WHERE `+scope+` AND `+cond+` ORDER BY e.trigger_time LIMIT 500000`, a...)
		if qerr != nil {
			return nil, qerr
		}
		defer func() { _ = rows.Close() }()
		var out []alarms.KPIOccurrence
		for rows.Next() {
			var o alarms.KPIOccurrence
			var def, resp sql.NullInt64
			var typ string
			var cleared, acked sql.NullTime
			if serr := rows.Scan(&o.EventID, &o.TagID, &def, &typ, &o.Tag, &o.Message, &o.Priority, &o.Raised, &cleared, &acked,
				&o.Annunciated, &resp); serr != nil {
				return nil, serr
			}
			var dp, own *int
			if def.Valid {
				v := int(def.Int64)
				dp = &v
			}
			if resp.Valid {
				v := int(resp.Int64)
				own = &v
			}
			o.Point = alarms.PointKey(o.TagID, dp, typ)
			if cleared.Valid {
				o.Cleared = &cleared.Time
			}
			if acked.Valid {
				o.Acked = &acked.Time
			}
			o.Target = st.ResponseTarget(o.Priority, own)
			out = append(out, o)
		}
		return out, rows.Err()
	}
	n := len(args)
	occ, err := load(fmt.Sprintf("e.trigger_time >= $%d AND e.trigger_time < $%d", n+1, n+2), from, to)
	if err != nil {
		return nil, err
	}
	open, err := load("e.clear_time IS NULL AND e.hidden_by = ''")
	if err != nil {
		return nil, err
	}
	r := alarms.ComputeKPI(occ, open, from, to, s.now(), &st)
	// What is off the screen now.
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FILTER (WHERE kind = 'shelved'), COUNT(*) FILTER (WHERE kind = 'out_of_service')
		FROM alarm_shelves WHERE org_id = $1 AND ended_at IS NULL AND `+f.Plant.Tags("tag_id"), org).Scan(&r.ShelvedCount, &r.OutOfServiceCount)
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM alarm_suppressions s JOIN alarm_definitions d ON d.id = s.definition_id
		WHERE s.org_id = $1 AND `+f.Plant.Tags("d.tag_id"), org).Scan(&r.SuppressedCount)
	return &r, nil
}
