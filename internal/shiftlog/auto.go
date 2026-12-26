package shiftlog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// The automatic entries. Nothing in the platform calls the logbook: it
// follows what is recorded anyway, on the active server, every few seconds.
//
//   - The audit trail (audit_logs, in its organization's chain order): manual
//     tag writes (a person's, not a rule's), interlock bypasses and resets,
//     sequence starts and aborts, schedule overrides.
//   - The alarms (alarm_events): critical alarms raised, interlock trips, and
//     acknowledgements, from whichever screen or API they came.
//
// Where it got to is kept per organization (shift_log_settings): a restart
// carries on, and an organization that switches the logbook on starts from
// that moment, without back-filling its past. Each automatic entry names its
// event (source), so an event is written once whichever server saw it.

// auditActions maps the audit actions followed to the setting that turns
// them on and the category of the entry.
var auditActions = map[string]struct{ setting, category, it string }{
	"tag.write":                           {"writes", "evento", "Scrittura manuale"},
	"interlock.bypass":                    {"interlocks", "sicurezza", "Bypass interblocco"},
	"interlock.bypass_end":                {"interlocks", "sicurezza", "Fine bypass interblocco"},
	"interlock.reset":                     {"interlocks", "sicurezza", "Reset interblocco"},
	"sequence.start":                      {"sequences", "evento", "Avvio sequenza"},
	"sequence.abort":                      {"sequences", "evento", "Interruzione sequenza"},
	"automation.schedule.override":        {"schedules", "evento", "Forzatura programma orario"},
	"automation.schedule.override_cancel": {"schedules", "evento", "Fine forzatura programma orario"},
	"automation.scene.activate":           {"schedules", "evento", "Scenario attivato"},
	"automation.scene.deactivate":         {"schedules", "evento", "Scenario disattivato"},
	"bacnet.schedule.write":               {"schedules", "evento", "Programma orario BACnet scritto"},
	"recipe.load":                         {"writes", "evento", "Ricetta caricata"},
}

func (st *Settings) on(setting string) bool {
	switch setting {
	case "writes":
		return st.AutoWrites
	case "interlocks":
		return st.AutoInterlocks
	case "sequences":
		return st.AutoSequences
	case "schedules":
		return st.AutoSchedules
	}
	return false
}

// AuditRecord is one audit record the follower reads.
type AuditRecord struct {
	Seq      int64
	At       time.Time
	UserID   *int
	Username string
	Action   string
	Details  map[string]interface{}
}

// auditWords says an audit record's details as a person would write them in
// the logbook: what was touched by its name, then the value, the reason.
func auditWords(d map[string]interface{}) []string {
	get := func(k string) string {
		if v, ok := d[k]; ok && v != nil {
			return strings.TrimSpace(fmt.Sprint(v))
		}
		return ""
	}
	var parts []string
	what := get("name")
	for _, k := range []string{"alias", "code"} {
		if what == "" {
			what = get(k)
		}
	}
	if what == "" {
		for _, t := range namedThings {
			if id := get(t.key); id != "" {
				what = "n. " + id
				break
			}
		}
	}
	if what != "" {
		parts = append(parts, what)
	}
	switch v := get("value"); v {
	case "":
	case "true":
		parts = append(parts, "valore vero")
	case "false":
		parts = append(parts, "valore falso")
	default:
		if _, number := d["value"].(float64); number {
			v = strings.Replace(v, ".", ",", 1)
		}
		parts = append(parts, "valore "+v)
	}
	for _, x := range []struct{ key, before, after string }{
		{"command", "comando ", ""}, {"minutes", "per ", " min"}, {"reason", "motivo: ", ""}, {"error", "errore: ", ""},
	} {
		if v := get(x.key); v != "" {
			parts = append(parts, x.before+v+x.after)
		}
	}
	return parts
}

// namedThings are the things an audit record names by number, and where their
// name is. Fixed names, never input.
var namedThings = []struct{ key, query string }{
	{"interlock_id", `SELECT name FROM interlocks WHERE id = $1`},
	{"sequence_id", `SELECT name FROM sequences WHERE id = $1`},
	{"schedule_id", `SELECT name FROM automation_schedules WHERE id = $1`},
	{"scene_id", `SELECT name FROM automation_scenes WHERE id = $1`},
	{"recipe_id", `SELECT name FROM recipes WHERE id = $1`},
	{"tag_id", `SELECT alias FROM tags WHERE id = $1`},
}

// nameIt adds to an audit record the name of what it is about, while it still
// has one: a record keeps only the number, which says nothing to a reader.
func (f *Follower) nameIt(ctx context.Context, d map[string]interface{}) {
	if d == nil || d["name"] != nil {
		return
	}
	for _, t := range namedThings {
		id, ok := d[t.key].(float64)
		if !ok {
			continue
		}
		var name string
		if f.Store.DB.QueryRowContext(ctx, t.query, int64(id)).Scan(&name) == nil && name != "" {
			d["name"] = name
		}
		return
	}
}

// AutoFromAudit turns an audit record into an automatic entry; nil when the
// settings leave it out or it is not one a person should read in the log.
func AutoFromAudit(st *Settings, r *AuditRecord) *NewEntry {
	a, ok := auditActions[r.Action]
	if !ok || !st.on(a.setting) {
		return nil
	}
	// A write is manual when a person made it (rules, sequences, schedules
	// audit under their own source, without a user).
	if (r.Action == "tag.write" || r.Action == "recipe.load") && r.UserID == nil {
		return nil
	}
	text := a.it
	if parts := auditWords(r.Details); len(parts) > 0 {
		text += ": " + strings.Join(parts, ", ")
	}
	if r.Username != "" {
		text += " (" + r.Username + ")"
	}
	in := &NewEntry{Kind: KindAuto, Category: a.category, Text: text, Source: fmt.Sprintf("audit:%d", r.Seq),
		Via: "system", Author: "system", OccurredAt: r.At}
	if id, ok := r.Details["tag_id"].(float64); ok && id > 0 {
		in.Links = []Link{{Type: "tag", ID: int64(id)}}
	}
	return in
}

// AlarmRecord is one alarm transition the follower reads.
type AlarmRecord struct {
	ID         int64
	TagID      int64
	Alias      string
	Type       string
	Severity   string
	Message    string
	Transition string // raise or ack
	At         time.Time
	By         string
	Comment    string
}

// AutoFromAlarm turns an alarm transition into an automatic entry; nil when
// the settings leave it out.
func AutoFromAlarm(st *Settings, r *AlarmRecord) *NewEntry {
	var text, category string
	switch r.Transition {
	case "raise":
		switch {
		case r.Type == "interlock" && st.AutoInterlocks:
			text, category = "Scatto interblocco", "sicurezza"
		case strings.EqualFold(r.Severity, "critical") && st.AutoCritical:
			text, category = "Allarme critico", "allarme"
		default:
			return nil
		}
	case "ack":
		if !st.AutoAlarmAck {
			return nil
		}
		text, category = "Allarme confermato", "allarme"
	default:
		return nil
	}
	text += ": " + r.Alias
	if r.Message != "" {
		text += ", " + r.Message
	}
	if r.By != "" {
		text += " (" + r.By + ")"
	}
	if r.Comment != "" {
		text += ": " + r.Comment
	}
	return &NewEntry{Kind: KindAuto, Category: category, Text: text, Source: fmt.Sprintf("alarm:%d:%s", r.ID, r.Transition),
		Via: "system", Author: "system", OccurredAt: r.At,
		Links: []Link{{Type: "alarm", ID: r.ID}, {Type: "tag", ID: r.TagID}}}
}

// Follower writes the automatic entries.
type Follower struct {
	Store *Store
	// Active says whether this server is the one that works (HA); nil: always.
	Active func(ctx context.Context) bool
}

// Run follows every few seconds until ctx ends.
func (f *Follower) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if f.Active != nil && !f.Active(ctx) {
			continue
		}
		if err := f.RunOnce(ctx); err != nil {
			log.Printf("[SHIFTLOG] automatic entries: %v", err)
		}
	}
}

// RunOnce follows every organization with the logbook on.
func (f *Follower) RunOnce(ctx context.Context) error {
	rows, err := f.Store.DB.QueryContext(ctx, `SELECT id FROM organizations ORDER BY id`)
	if err != nil {
		return err
	}
	var orgs []int
	for rows.Next() {
		var id int
		if serr := rows.Scan(&id); serr != nil {
			_ = rows.Close()
			return serr
		}
		orgs = append(orgs, id)
	}
	_ = rows.Close()
	for _, org := range orgs {
		if !modules.Enabled(ctx, f.Store.DB, org, modules.ShiftLog) {
			continue
		}
		if err := f.Follow(ctx, org); err != nil {
			log.Printf("[SHIFTLOG] org %d: %v", org, err)
		}
	}
	return nil
}

// settle is how far behind now the follower reads the alarms: a row written
// in a transaction that commits a moment later is still read next time.
const settle = 2 * time.Second

// Follow writes one organization's automatic entries since its cursors.
func (f *Follower) Follow(ctx context.Context, org int) error {
	db := f.Store.DB
	st, err := f.Store.GetSettings(ctx, org)
	if err != nil {
		return err
	}
	var auditCur sql.NullInt64
	var alarmCur sql.NullTime
	err = db.QueryRowContext(ctx, `SELECT audit_cursor, alarm_cursor FROM shift_log_settings WHERE org_id = $1`, org).Scan(&auditCur, &alarmCur)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	now := f.Store.now()
	if !auditCur.Valid || !alarmCur.Valid {
		// First time: start from here.
		var head int64
		_ = db.QueryRowContext(ctx, `SELECT COALESCE(MAX(chain_seq), 0) FROM audit_logs WHERE COALESCE(org_id, 0) = $1`, org).Scan(&head)
		_, err = db.ExecContext(ctx, `INSERT INTO shift_log_settings (org_id, audit_cursor, alarm_cursor) VALUES ($1, $2, $3)
			ON CONFLICT (org_id) DO UPDATE SET audit_cursor = COALESCE(shift_log_settings.audit_cursor, EXCLUDED.audit_cursor),
				alarm_cursor = COALESCE(shift_log_settings.alarm_cursor, EXCLUDED.alarm_cursor)`, org, head, now)
		return err
	}
	if !st.Any() {
		// Nothing to write: move the cursors so switching on does not back-fill.
		var head int64
		_ = db.QueryRowContext(ctx, `SELECT COALESCE(MAX(chain_seq), 0) FROM audit_logs WHERE COALESCE(org_id, 0) = $1`, org).Scan(&head)
		_, err = db.ExecContext(ctx, `UPDATE shift_log_settings SET audit_cursor = $2, alarm_cursor = $3 WHERE org_id = $1`, org, head, now.Add(-settle))
		return err
	}
	lastSeq, err := f.followAudit(ctx, org, &st, auditCur.Int64)
	if err != nil {
		return err
	}
	until, err := f.followAlarms(ctx, org, &st, alarmCur.Time, now.Add(-settle))
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `UPDATE shift_log_settings SET audit_cursor = $2, alarm_cursor = $3 WHERE org_id = $1`, org, lastSeq, until)
	return err
}

func (f *Follower) followAudit(ctx context.Context, org int, st *Settings, after int64) (int64, error) {
	actions := make([]string, 0, len(auditActions))
	for k := range auditActions {
		actions = append(actions, "'"+k+"'")
	}
	// The head first: what is written while this reads is read next time.
	var head int64
	if err := f.Store.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(chain_seq), 0) FROM audit_logs WHERE COALESCE(org_id, 0) = $1`, org).Scan(&head); err != nil {
		return after, err
	}
	rows, err := f.Store.DB.QueryContext(ctx, `SELECT chain_seq, created_at, user_id, COALESCE(username, ''), action, details
		FROM audit_logs WHERE COALESCE(org_id, 0) = $1 AND chain_seq > $2 AND chain_seq <= $3 AND success
		AND NOT pre_existing -- sealed by an upgrade, not done now
		AND action IN (`+strings.Join(actions, ",")+`) ORDER BY chain_seq LIMIT 500`, org, after, head)
	if err != nil {
		return after, err
	}
	var recs []AuditRecord
	for rows.Next() {
		var r AuditRecord
		var uid sql.NullInt64
		var det []byte
		if serr := rows.Scan(&r.Seq, &r.At, &uid, &r.Username, &r.Action, &det); serr != nil {
			_ = rows.Close()
			return after, serr
		}
		if uid.Valid {
			v := int(uid.Int64)
			r.UserID = &v
		}
		_ = json.Unmarshal(det, &r.Details)
		recs = append(recs, r)
	}
	_ = rows.Close()
	last := after
	for i := range recs {
		f.nameIt(ctx, recs[i].Details)
		if in := AutoFromAudit(st, &recs[i]); in != nil {
			if _, err := f.Store.Append(ctx, org, in); err != nil {
				return last, err
			}
		}
		last = recs[i].Seq
	}
	if len(recs) < 500 && head > last {
		// Past the actions not followed too, up to the head read before.
		last = head
	}
	return last, nil
}

// alarmBatch is the most alarm transitions read at a time.
const alarmBatch = 1000

// followAlarms writes the alarm entries in (from, until] and answers how far
// it got: until, or the last transition read when there were more.
func (f *Follower) followAlarms(ctx context.Context, org int, st *Settings, from, until time.Time) (time.Time, error) {
	if !until.After(from) {
		return from, nil
	}
	rows, err := f.Store.DB.QueryContext(ctx, `
		SELECT e.id, e.tag_id, COALESCE(t.alias, ''), e.alarm_type, e.severity, COALESCE(e.message, ''), 'raise', e.trigger_time, '', ''
		FROM alarm_events e JOIN tags t ON t.id = e.tag_id JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE s.org_id = $1 AND e.trigger_time > $2 AND e.trigger_time <= $3
		UNION ALL
		SELECT e.id, e.tag_id, COALESCE(t.alias, ''), e.alarm_type, e.severity, COALESCE(e.message, ''), 'ack', e.ack_time,
			COALESCE(e.bg_ack_user, ''), COALESCE(e.ack_comment, '')
		FROM alarm_events e JOIN tags t ON t.id = e.tag_id JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE s.org_id = $1 AND e.trigger_time > $2::timestamptz - INTERVAL '7 days' AND e.ack_time > $2 AND e.ack_time <= $3
		ORDER BY 8 LIMIT `+strconv.Itoa(alarmBatch), org, from, until)
	if err != nil {
		return from, err
	}
	var recs []AlarmRecord
	for rows.Next() {
		var r AlarmRecord
		if serr := rows.Scan(&r.ID, &r.TagID, &r.Alias, &r.Type, &r.Severity, &r.Message, &r.Transition, &r.At, &r.By, &r.Comment); serr != nil {
			_ = rows.Close()
			return from, serr
		}
		recs = append(recs, r)
	}
	_ = rows.Close()
	for i := range recs {
		if in := AutoFromAlarm(st, &recs[i]); in != nil {
			if _, err := f.Store.Append(ctx, org, in); err != nil {
				return from, err
			}
		}
	}
	if len(recs) == alarmBatch {
		return recs[len(recs)-1].At, nil
	}
	return until, nil
}
