package nis2

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/assessment"
)

// ---- evidence ----------------------------------------------------------------

// MaxEvidenceBytes is the largest evidence file.
const MaxEvidenceBytes = 50 << 20

// Evidence is a file attached to an incident: a screenshot, a log, a
// packet capture, a report from a supplier.
type Evidence struct {
	ID          int64     `json:"id"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"content_type"`
	Size        int       `json:"size"`
	SHA256      string    `json:"sha256"`
	Note        string    `json:"note"`
	ClientID    string    `json:"client_id,omitempty"`
	UploadedBy  string    `json:"uploaded_by"`
	UploadedAt  time.Time `json:"uploaded_at"`
}

// rawTypes are forensic files kept as opaque bytes and served as a
// download (never rendered): captures, logs, event logs, exports.
var rawTypes = map[string]bool{".pcap": true, ".pcapng": true, ".evtx": true, ".log": true, ".json": true, ".txt": true, ".csv": true, ".xml": true}

// EvidenceType decides how a file is stored and served: the assessment's
// accepted documents and photos, and forensic files as opaque downloads.
// HTML, SVG, scripts and executables are refused.
func EvidenceType(filename string, data []byte) (string, bool) {
	if ct, ok := assessment.EvidenceType(filename, data); ok {
		return ct, true
	}
	ext := strings.ToLower(path.Ext(filename))
	if rawTypes[ext] {
		return "application/octet-stream", true
	}
	return "", false
}

func cleanName(n string) string {
	n = path.Base(strings.ReplaceAll(n, "\\", "/"))
	n = strings.Map(func(r rune) rune {
		if r < 32 || r == '"' || r == '/' {
			return '_'
		}
		return r
	}, n)
	if len(n) > 200 {
		n = n[len(n)-200:]
	}
	if n == "." || n == "" {
		n = "file"
	}
	return n
}

// AddEvidence stores a file (any member). A retried upload with the same
// client id is stored once.
func (s *Store) AddEvidence(ctx context.Context, org int, id int64, filename string, data []byte, note, clientID string, a *Actor) (*Evidence, error) {
	if _, err := s.Get(ctx, org, id, a); err != nil {
		return nil, err
	}
	if len(data) > MaxEvidenceBytes {
		return nil, ErrTooLarge
	}
	if len(data) == 0 {
		return nil, invalid("empty file")
	}
	ct, ok := EvidenceType(filename, data)
	if !ok {
		return nil, invalid("this kind of file is not accepted (photos, PDF, Office documents, zip, text, CSV, logs, JSON, pcap, evtx)")
	}
	sum := sha256.Sum256(data)
	var cid interface{}
	if clientID = strings.TrimSpace(clientID); clientID != "" {
		if len(clientID) > 100 {
			return nil, invalid("client_id: at most 100 characters")
		}
		cid = clientID
	}
	var eid int64
	err := s.DB.QueryRowContext(ctx, `INSERT INTO incident_evidence (incident_id, org_id, filename, content_type, size, sha256, data, note, client_id, uploaded_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) ON CONFLICT (incident_id, client_id) DO NOTHING RETURNING id`,
		id, org, cleanName(filename), ct, len(data), hex.EncodeToString(sum[:]), data, strings.TrimSpace(note), cid, a.Username).Scan(&eid)
	switch {
	case errors.Is(err, sql.ErrNoRows) && cid != nil:
		if err = s.DB.QueryRowContext(ctx, `SELECT id FROM incident_evidence WHERE incident_id = $1 AND client_id = $2`, id, clientID).Scan(&eid); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	default:
		_ = s.addTimeline(ctx, s.DB, org, id, s.now(), "evidence", cleanName(filename),
			map[string]interface{}{"evidence_id": eid, "sha256": hex.EncodeToString(sum[:])}, a)
	}
	list, err := s.ListEvidence(ctx, org, id, a)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == eid {
			return &list[i], nil
		}
	}
	return nil, ErrNotFound
}

// ListEvidence lists the files (no content).
func (s *Store) ListEvidence(ctx context.Context, org int, id int64, a *Actor) ([]Evidence, error) {
	if a != nil && !a.Member {
		return nil, ErrForbidden
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, filename, content_type, size, sha256, note, COALESCE(client_id, ''), uploaded_by, uploaded_at
		FROM incident_evidence WHERE incident_id = $1 AND org_id = $2 ORDER BY id`, id, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Evidence{}
	for rows.Next() {
		var e Evidence
		if err := rows.Scan(&e.ID, &e.Filename, &e.ContentType, &e.Size, &e.SHA256, &e.Note, &e.ClientID, &e.UploadedBy, &e.UploadedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// GetEvidence returns a file with its content.
func (s *Store) GetEvidence(ctx context.Context, org int, id, eid int64, a *Actor) (*Evidence, []byte, error) {
	if !a.Member {
		return nil, nil, ErrForbidden
	}
	var e Evidence
	var data []byte
	err := s.DB.QueryRowContext(ctx, `SELECT id, filename, content_type, size, sha256, note, uploaded_by, uploaded_at, data FROM incident_evidence
		WHERE id = $1 AND incident_id = $2 AND org_id = $3`, eid, id, org).Scan(&e.ID, &e.Filename, &e.ContentType, &e.Size, &e.SHA256, &e.Note,
		&e.UploadedBy, &e.UploadedAt, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	return &e, data, err
}

// DeleteEvidence removes a file (managers) unless a report recorded as
// sent names it.
func (s *Store) DeleteEvidence(ctx context.Context, org int, id, eid int64, a *Actor) error {
	if !a.Manager {
		return ErrForbidden
	}
	var named bool
	if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM incident_reports r, incident_evidence e WHERE r.incident_id = $1
		AND r.org_id = $2 AND e.id = $3 AND e.incident_id = $1 AND position(e.sha256 in r.content) > 0)`, id, org, eid).Scan(&named); err != nil {
		return err
	}
	if named {
		return &StateError{Msg: "a report recorded as sent names this file: it is kept"}
	}
	res, err := s.DB.ExecContext(ctx, `DELETE FROM incident_evidence WHERE id = $1 AND incident_id = $2 AND org_id = $3`, eid, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- actions (remediation_actions, source 'incident') -----------------------

// Phases of a response action.
var Phases = []string{"containment", "eradication", "recovery", "lessons"}

// Action is a containment, eradication, recovery or lessons-learned
// action of an incident: a remediation_actions row with source 'incident'.
type Action struct {
	ID          int64      `json:"id"`
	Phase       string     `json:"phase"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	OwnerID     *int       `json:"owner_id,omitempty"`
	Owner       string     `json:"owner"`
	DueAt       *string    `json:"due_at,omitempty"`
	Status      string     `json:"status"`
	Notes       string     `json:"notes"`
	Overdue     bool       `json:"overdue"`
	CreatedBy   string     `json:"created_by"`
	CreatedAt   time.Time  `json:"created_at"`
	DoneAt      *time.Time `json:"done_at,omitempty"`
}

// ActionInput creates or changes an action.
type ActionInput struct {
	Phase       *string `json:"phase"`
	Title       *string `json:"title"`
	Description *string `json:"description"`
	OwnerID     *int    `json:"owner_id"`
	DueAt       *string `json:"due_at"`
	Status      *string `json:"status"`
	Notes       *string `json:"notes"`
}

// ListActions lists an incident's actions by phase.
func (s *Store) ListActions(ctx context.Context, org int, id int64, a *Actor) ([]Action, error) {
	if a != nil && !a.Member {
		return nil, ErrForbidden
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, phase, title, description, owner_id, owner_name, to_char(due_at, 'YYYY-MM-DD'), status, notes,
		COALESCE(status IN ('open','in_progress') AND due_at < CURRENT_DATE, FALSE), created_by, created_at, done_at
		FROM remediation_actions WHERE org_id = $1 AND incident_id = $2 AND source = 'incident'
		ORDER BY array_position(ARRAY['containment','eradication','recovery','lessons'], phase), id`, org, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Action{}
	for rows.Next() {
		var x Action
		var owner sql.NullInt64
		var due sql.NullString
		if err := rows.Scan(&x.ID, &x.Phase, &x.Title, &x.Description, &owner, &x.Owner, &due, &x.Status, &x.Notes, &x.Overdue,
			&x.CreatedBy, &x.CreatedAt, &x.DoneAt); err != nil {
			return nil, err
		}
		if owner.Valid {
			v := int(owner.Int64)
			x.OwnerID = &v
		}
		if due.Valid {
			x.DueAt = &due.String
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// SaveAction creates (aid 0) or changes an action. Managers do
// everything; the owner of an action moves its status and notes.
//
//nolint:gocyclo // one block per field
func (s *Store) SaveAction(ctx context.Context, org int, id, aid int64, in *ActionInput, a *Actor) (*Action, error) {
	if _, err := s.Get(ctx, org, id, a); err != nil {
		return nil, err
	}
	var cur *Action
	if aid > 0 {
		list, err := s.ListActions(ctx, org, id, nil)
		if err != nil {
			return nil, err
		}
		for i := range list {
			if list[i].ID == aid {
				cur = &list[i]
			}
		}
		if cur == nil {
			return nil, ErrNotFound
		}
		owner := cur.OwnerID != nil && *cur.OwnerID == a.UserID
		if !a.Manager {
			if !owner || in.Phase != nil || in.Title != nil || in.Description != nil || in.OwnerID != nil || in.DueAt != nil {
				return nil, ErrForbidden
			}
		}
	} else {
		if !a.Manager {
			return nil, ErrForbidden
		}
		cur = &Action{Phase: "containment", Status: "open"}
	}
	if in.Phase != nil {
		if !oneOf(*in.Phase, Phases) {
			return nil, invalid("phase: %s", strings.Join(Phases, ", "))
		}
		cur.Phase = *in.Phase
	}
	if in.Title != nil {
		cur.Title = strings.TrimSpace(*in.Title)
	}
	if cur.Title == "" || len(cur.Title) > 300 {
		return nil, invalid("title: 1 to 300 characters")
	}
	if in.Description != nil {
		cur.Description = strings.TrimSpace(*in.Description)
	}
	if in.Notes != nil {
		cur.Notes = strings.TrimSpace(*in.Notes)
	}
	if in.Status != nil {
		if !oneOf(*in.Status, []string{"open", "in_progress", "done", "cancelled"}) {
			return nil, invalid("status: open, in_progress, done or cancelled")
		}
		cur.Status = *in.Status
	}
	if in.OwnerID != nil {
		if *in.OwnerID == 0 {
			cur.OwnerID, cur.Owner = nil, ""
		} else {
			if !s.isPerson(ctx, org, *in.OwnerID) {
				return nil, invalid("owner_id is not a user of the organization")
			}
			cur.OwnerID = in.OwnerID
			_ = s.DB.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(full_name, ''), username) FROM users WHERE id = $1`, *in.OwnerID).Scan(&cur.Owner)
		}
	}
	if in.DueAt != nil {
		if *in.DueAt == "" {
			cur.DueAt = nil
		} else {
			if _, err := time.Parse("2006-01-02", *in.DueAt); err != nil {
				return nil, invalid("due_at: YYYY-MM-DD")
			}
			v := *in.DueAt
			cur.DueAt = &v
		}
	}
	if aid == 0 {
		err := s.DB.QueryRowContext(ctx, `INSERT INTO remediation_actions (org_id, source, incident_id, phase, title, description, owner_id, owner_name,
			due_at, status, notes, created_by, done_at) VALUES ($1, 'incident', $2, $3, $4, $5, $6, $7, $8::date, $9, $10, $11,
			CASE WHEN $9 = 'done' THEN NOW() END) RETURNING id`,
			org, id, cur.Phase, cur.Title, cur.Description, cur.OwnerID, cur.Owner, cur.DueAt, cur.Status, cur.Notes, a.Username).Scan(&aid)
		if err != nil {
			return nil, err
		}
		_ = s.addTimeline(ctx, s.DB, org, id, s.now(), cur.Phase, "Azione: "+cur.Title, map[string]interface{}{"action_id": aid}, a)
	} else if _, err := s.DB.ExecContext(ctx, `UPDATE remediation_actions SET phase = $4, title = $5, description = $6, owner_id = $7, owner_name = $8,
		due_at = $9::date, status = $10, notes = $11, updated_at = NOW(),
		done_at = CASE WHEN $10 = 'done' THEN COALESCE(done_at, NOW()) ELSE NULL END
		WHERE id = $1 AND org_id = $2 AND incident_id = $3 AND source = 'incident'`,
		aid, org, id, cur.Phase, cur.Title, cur.Description, cur.OwnerID, cur.Owner, cur.DueAt, cur.Status, cur.Notes); err != nil {
		return nil, err
	}
	list, err := s.ListActions(ctx, org, id, nil)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == aid {
			return &list[i], nil
		}
	}
	return nil, ErrNotFound
}

// DeleteAction removes an action (managers).
func (s *Store) DeleteAction(ctx context.Context, org int, id, aid int64, a *Actor) error {
	if !a.Manager {
		return ErrForbidden
	}
	res, err := s.DB.ExecContext(ctx, `DELETE FROM remediation_actions WHERE id = $1 AND org_id = $2 AND incident_id = $3 AND source = 'incident'`, aid, org, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- from an alarm ------------------------------------------------------------

// AlarmContext is what an incident opened from an alarm carries.
type AlarmContext struct {
	AlarmEventID int64      `json:"alarm_event_id"`
	DefinitionID *int64     `json:"definition_id,omitempty"`
	TagID        int64      `json:"tag_id"`
	Tag          string     `json:"tag"`
	TagCode      string     `json:"tag_code"`
	Gateway      string     `json:"gateway"`
	Area         string     `json:"area"`
	Site         string     `json:"site"`
	SiteID       int        `json:"site_id"`
	Status       string     `json:"status"`
	Type         string     `json:"alarm_type"`
	Severity     string     `json:"severity"`
	Priority     *int       `json:"priority,omitempty"`
	Message      string     `json:"message"`
	Value        *float64   `json:"value,omitempty"`
	TriggerTime  time.Time  `json:"trigger_time"`
	AckUser      string     `json:"ack_user,omitempty"`
	AckTime      *time.Time `json:"ack_time,omitempty"`
}

// Alarm reads an alarm event of the organization.
func (s *Store) Alarm(ctx context.Context, org int, alarmID int64) (*AlarmContext, error) {
	var x AlarmContext
	var def, prio sql.NullInt64
	var val sql.NullFloat64
	var msg, ack sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT e.id, e.definition_id, e.tag_id, t.alias, t.code, g.name, a.name, s.name, s.id, e.status,
		e.alarm_type, e.severity, e.priority, e.message, e.value_at_trigger, e.trigger_time, e.bg_ack_user, e.ack_time
		FROM alarm_events e JOIN tags t ON t.id = e.tag_id JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id WHERE e.id = $1 AND s.org_id = $2 ORDER BY e.trigger_time DESC LIMIT 1`, alarmID, org).
		Scan(&x.AlarmEventID, &def, &x.TagID, &x.Tag, &x.TagCode, &x.Gateway, &x.Area, &x.Site, &x.SiteID, &x.Status, &x.Type, &x.Severity,
			&prio, &msg, &val, &x.TriggerTime, &ack, &x.AckTime)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if def.Valid {
		x.DefinitionID = &def.Int64
	}
	if prio.Valid {
		v := int(prio.Int64)
		x.Priority = &v
	}
	if val.Valid {
		x.Value = &val.Float64
	}
	x.Message, x.AckUser = msg.String, ack.String
	return &x, nil
}

// FromAlarm opens an incident from an alarm of the ISA-18.2 console,
// carrying its context: detected when the alarm was raised, the tag, the
// machine and the site as affected assets. An alarm opens one incident:
// asking again returns it (created false).
//
//nolint:gocyclo // the alarm's context, field by field
func (s *Store) FromAlarm(ctx context.Context, org int, alarmID int64, in *Input, a *Actor) (*Incident, bool, error) {
	if !a.Member {
		return nil, false, ErrForbidden
	}
	al, err := s.Alarm(ctx, org, alarmID)
	if err != nil {
		return nil, false, err
	}
	var existing int64
	err = s.DB.QueryRowContext(ctx, `SELECT id FROM incidents WHERE org_id = $1 AND alarm_event_id = $2 AND status <> 'dismissed' LIMIT 1`, org, alarmID).Scan(&existing)
	if err == nil {
		x, gerr := s.Get(ctx, org, existing, a)
		return x, false, gerr
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, false, err
	}
	if in == nil {
		in = &Input{}
	}
	if in.Title == nil || strings.TrimSpace(*in.Title) == "" {
		t := "Allarme " + al.Tag
		if al.Message != "" {
			t += ": " + al.Message
		}
		if len(t) > 200 {
			t = t[:200]
		}
		in.Title = &t
	}
	if in.Description == nil {
		d := fmt.Sprintf("Aperto dall'allarme %d (%s, %s) su %s (%s › %s › %s), scattato il %s.", al.AlarmEventID, al.Type, al.Severity,
			al.Tag, al.Site, al.Area, al.Gateway, al.TriggerTime.UTC().Format("2006-01-02 15:04:05 UTC"))
		if al.Value != nil {
			d += fmt.Sprintf(" Valore: %g.", *al.Value)
		}
		in.Description = &d
	}
	if in.DetectedAt == nil {
		t := al.TriggerTime
		in.DetectedAt = &t
	}
	if in.Severity == nil {
		sev := map[string]string{"critical": "high", "high": "high", "warning": "medium", "medium": "medium"}[strings.ToLower(al.Severity)]
		if sev == "" {
			sev = "low"
		}
		in.Severity = &sev
	}
	src := "alarm"
	in.Source = &src
	ref := map[string]interface{}{"alarm_event_id": al.AlarmEventID, "tag_id": al.TagID, "tag": al.Tag, "tag_code": al.TagCode,
		"gateway": al.Gateway, "area": al.Area, "site": al.Site, "site_id": al.SiteID, "alarm_type": al.Type, "severity": al.Severity,
		"status": al.Status, "message": al.Message, "trigger_time": al.TriggerTime}
	if al.Value != nil {
		ref["value"] = *al.Value
	}
	if al.Priority != nil {
		ref["priority"] = *al.Priority
	}
	if al.DefinitionID != nil {
		ref["definition_id"] = *al.DefinitionID
	}
	in.SourceRef = &ref
	if in.Assets == nil {
		site := al.SiteID
		assets := []Asset{{Kind: "site", Label: al.Site, SiteID: &site}, {Kind: "asset", Label: al.Gateway + " › " + al.Tag, Note: al.TagCode}}
		in.Assets = &assets
	}
	x, err := s.Create(ctx, org, in, a)
	if err != nil {
		if IsState(err) {
			// Opened by someone else meanwhile.
			if e2 := s.DB.QueryRowContext(ctx, `SELECT id FROM incidents WHERE org_id = $1 AND alarm_event_id = $2 AND status <> 'dismissed' LIMIT 1`,
				org, alarmID).Scan(&existing); e2 == nil {
				found, gerr := s.Get(ctx, org, existing, a)
				return found, false, gerr
			}
		}
		return nil, false, err
	}
	_ = s.addTimeline(ctx, s.DB, org, x.ID, al.TriggerTime, "alarm", fmt.Sprintf("Allarme %s %s: %s", al.Tag, al.Severity, al.Message),
		map[string]interface{}{"alarm_event_id": al.AlarmEventID}, a)
	return x, true, nil
}

// ---- KPIs ------------------------------------------------------------------

// KPIs are the module's figures over a period. Drills are left out of
// every figure and counted apart.
type KPIs struct {
	From         time.Time               `json:"from"`
	To           time.Time               `json:"to"`
	Total        int                     `json:"total"`
	Open         int                     `json:"open"`
	Significant  int                     `json:"significant"`
	Drills       int                     `json:"drills"`
	ByCategory   map[string]int          `json:"by_category"`
	BySeverity   map[string]int          `json:"by_severity"`
	ByStatus     map[string]int          `json:"by_status"`
	ByRootCause  map[string]int          `json:"by_root_cause"`
	TimeToDetect *Durations              `json:"time_to_detect"`
	TimeToAware  *Durations              `json:"time_to_awareness"`
	TimeToNotify map[string]*Durations   `json:"time_to_notify"`
	Deadlines    map[string]*DeadlineKPI `json:"deadlines"`
}

// Durations summarize a set of durations, in minutes.
type Durations struct {
	N      int     `json:"n"`
	Mean   float64 `json:"mean_minutes"`
	Median float64 `json:"median_minutes"`
	Max    float64 `json:"max_minutes"`
}

// DeadlineKPI counts a stage's deadlines: met on time, late, overdue now.
type DeadlineKPI struct {
	Met     int      `json:"met"`
	Late    int      `json:"late"`
	Overdue int      `json:"overdue"`
	Rate    *float64 `json:"met_rate"`
}

func summarize(mins []float64) *Durations {
	if len(mins) == 0 {
		return nil
	}
	sort.Float64s(mins)
	d := &Durations{N: len(mins), Max: mins[len(mins)-1]}
	sum := 0.0
	for _, m := range mins {
		sum += m
	}
	d.Mean = sum / float64(len(mins))
	if len(mins)%2 == 1 {
		d.Median = mins[len(mins)/2]
	} else {
		d.Median = (mins[len(mins)/2-1] + mins[len(mins)/2]) / 2
	}
	return d
}

// ComputeKPIs works the figures out from incidents (with their
// deadlines): pure, tested without a database.
func ComputeKPIs(list []Incident, from, to time.Time) *KPIs {
	k := &KPIs{From: from, To: to, ByCategory: map[string]int{}, BySeverity: map[string]int{}, ByStatus: map[string]int{},
		ByRootCause: map[string]int{}, TimeToNotify: map[string]*Durations{}, Deadlines: map[string]*DeadlineKPI{}}
	var detect, aware []float64
	notify := map[string][]float64{}
	for _, st := range Stages {
		k.Deadlines[st] = &DeadlineKPI{}
	}
	for i := range list {
		x := &list[i]
		if x.Drill {
			k.Drills++
			continue
		}
		if x.Status == StatusDismissed {
			k.ByStatus[x.Status]++
			continue
		}
		k.Total++
		if x.Open() {
			k.Open++
		}
		if x.Significant != nil && *x.Significant {
			k.Significant++
		}
		cat := x.Category
		if cat == "" {
			cat = "unclassified"
		}
		k.ByCategory[cat]++
		k.BySeverity[x.Severity]++
		k.ByStatus[x.Status]++
		if x.RootCause != "" {
			k.ByRootCause[x.RootCause]++
		}
		if x.OccurredAt != nil {
			detect = append(detect, x.DetectedAt.Sub(*x.OccurredAt).Minutes())
		}
		aware = append(aware, x.AwareAt.Sub(x.DetectedAt).Minutes())
		for _, d := range x.Deadlines {
			kd := k.Deadlines[d.Stage]
			switch d.State {
			case DeadlineMet:
				kd.Met++
			case DeadlineLate:
				kd.Late++
			case DeadlineOverdue:
				kd.Overdue++
			}
			if d.SubmittedAt != nil {
				from := x.AwareAt
				if d.Stage == StageGDPR && x.Impact.PersonalDataAwareAt != nil {
					from = *x.Impact.PersonalDataAwareAt
				}
				notify[d.Stage] = append(notify[d.Stage], d.SubmittedAt.Sub(from).Minutes())
			}
		}
	}
	k.TimeToDetect = summarize(detect)
	k.TimeToAware = summarize(aware)
	for st, v := range notify {
		k.TimeToNotify[st] = summarize(v)
	}
	for _, kd := range k.Deadlines {
		if n := kd.Met + kd.Late + kd.Overdue; n > 0 {
			r := float64(kd.Met) / float64(n) * 100
			kd.Rate = &r
		}
	}
	return k
}

// KPIs are the organization's figures for incidents detected in the
// period.
func (s *Store) KPIs(ctx context.Context, org int, from, to time.Time, a *Actor) (*KPIs, error) {
	if !a.Member {
		return nil, ErrForbidden
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+incidentCols+incidentFrom+` WHERE x.org_id = $1 AND x.detected_at >= $2 AND x.detected_at < $3`, org, from, to)
	if err != nil {
		return nil, err
	}
	list := []Incident{}
	for rows.Next() {
		x, err := scanIncident(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		list = append(list, *x)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	loc := s.Location(ctx, org)
	for i := range list {
		if err := s.complete(ctx, &list[i], loc); err != nil {
			return nil, err
		}
	}
	return ComputeKPIs(list, from, to), nil
}
