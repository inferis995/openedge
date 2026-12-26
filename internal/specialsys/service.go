package specialsys

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"
)

// Kind names for the alarms' messages.
var kindIt = map[string]string{KindFire: "Rivelazione incendi", KindIntrusion: "Antintrusione", KindAccess: "Controllo accessi",
	KindCCTV: "TVCC", KindElevator: "Ascensori", KindEmergencyLighting: "Illuminazione di emergenza",
	KindOther: "Altro impianto"}

var stateIt = map[string]string{StateNormal: "normale", StateAlarm: "ALLARME", StateFault: "GUASTO", StateDisabled: "escluso",
	StateTest: "in prova", StateIsolated: "isolato", StateUnknown: "sconosciuto"}

// AlarmType is the alarm_type of a system kind's alarms.
func AlarmType(kind string) string { return "special_" + kind }

// Apply records a point's new state: the event, the point's state and its
// alarm (opened, cleared or replaced by the one of the new state). A state
// equal to the current one only refreshes the raw value.
func (st *Store) Apply(ctx context.Context, sys *System, p *Point, state, text, raw, source string, at time.Time) (*Event, error) {
	if !ValidState(state) && state != StateUnknown {
		return nil, invalid("unknown state %q", state)
	}
	if state == p.State {
		_, err := st.DB.ExecContext(ctx, `UPDATE special_points SET last_value = $2, state_text = $3 WHERE id = $1`, p.ID, raw, text)
		return nil, err
	}
	e := &Event{OrgID: sys.OrgID, SystemID: sys.ID, System: sys.Name, Kind: sys.Kind, PointID: p.ID, Point: p.Name, Code: p.Code,
		State: state, Prev: p.State, Text: text, At: at, Source: source, Severity: Severity(sys.Kind, state)}
	alarm := p.AlarmEventID
	switch AlarmAction(sys.Kind, p.State, state, alarm != nil) {
	case ActOpen:
		alarm = st.openAlarm(ctx, sys, p, state, text, at)
		e.AlarmEventID = alarm
	case ActReplace:
		st.clearAlarm(ctx, p, *alarm, "→ "+stateIt[state], at)
		alarm = st.openAlarm(ctx, sys, p, state, text, at)
		e.AlarmEventID = alarm
	case ActClear:
		st.clearAlarm(ctx, p, *alarm, stateIt[state], at)
		alarm = nil
	}
	if _, err := st.DB.ExecContext(ctx, `UPDATE special_points SET state = $2, state_text = $3, since = $4, alarm_event_id = $5, last_value = $6
		WHERE id = $1`, p.ID, state, text, at, nullInt(alarm), raw); err != nil {
		return nil, err
	}
	if err := st.DB.QueryRowContext(ctx, `INSERT INTO special_events (org_id, system_id, point_id, state, prev, text, at, source, severity, alarm_event_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`, sys.OrgID, sys.ID, p.ID, state, p.State, text, at, source, e.Severity,
		nullInt(e.AlarmEventID)).Scan(&e.ID); err != nil {
		return nil, err
	}
	p.State, p.StateText, p.AlarmEventID = state, text, alarm
	return e, nil
}

func (st *Store) openAlarm(ctx context.Context, sys *System, p *Point, state, text string, at time.Time) *int {
	if st.Alarms == nil {
		return nil
	}
	tag := 0
	if p.TagID != nil {
		tag = *p.TagID
	} else {
		var err error
		if tag, err = st.alarmTag(ctx, sys); err != nil || tag == 0 {
			log.Printf("[SPECIAL] system %d: no tag to file the alarm under: %v", sys.ID, err)
			return nil
		}
	}
	msg := fmt.Sprintf("%s · %s · %s: %s", kindIt[sys.Kind], sys.Name, p.Name, stateIt[state])
	if text != "" && !strings.EqualFold(text, state) {
		msg += " (" + text + ")"
	}
	id, err := st.Alarms.Open(ctx, tag, AlarmType(sys.Kind), Severity(sys.Kind, state), msg, at)
	if err != nil {
		log.Printf("[SPECIAL] point %d alarm: %v", p.ID, err)
		return nil
	}
	return &id
}

func (st *Store) clearAlarm(ctx context.Context, p *Point, id int, why string, at time.Time) {
	if st.Alarms != nil {
		if err := st.Alarms.Clear(ctx, id, p.Name+": "+why, at); err != nil {
			log.Printf("[SPECIAL] point %d alarm %d: %v", p.ID, id, err)
		}
	}
}

// calcDriverType is the driver of the gateway of calculated tags: no
// driver polls it, so a tag there is an anchor for alarms.
const calcDriverType = "CALCULATED"

// alarmTag is the tag the alarms of a system's points without a tag are
// filed under: a tag of the calculated gateway of the system's site, made
// the first time.
func (st *Store) alarmTag(ctx context.Context, sys *System) (int, error) {
	if sys.AlarmTagID != nil && st.exists(ctx, `SELECT EXISTS (SELECT 1 FROM tags WHERE id = $1)`, *sys.AlarmTagID) {
		return *sys.AlarmTagID, nil
	}
	var area int
	if err := st.DB.QueryRowContext(ctx, `SELECT a.id FROM areas a WHERE a.site_id = $1 ORDER BY a.id LIMIT 1`, sys.SiteID).Scan(&area); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, fmt.Errorf("the site has no area")
		}
		return 0, err
	}
	tx, err := st.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('calc-gateway'), $1)`, area); err != nil {
		return 0, err
	}
	var gw int
	err = tx.QueryRowContext(ctx, `SELECT id FROM gateways WHERE area_id = $1 AND driver_type = $2 ORDER BY id LIMIT 1`, area, calcDriverType).Scan(&gw)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, `INSERT INTO gateways (area_id, name, driver_type, connection_config, scan_rate_ms, enabled)
			VALUES ($1, 'calculated', $2, '{}', 1000, true) RETURNING id`, area, calcDriverType).Scan(&gw)
	}
	if err != nil {
		return 0, err
	}
	alias := sys.Name
	if len(alias) > 80 {
		alias = alias[:80]
	}
	var id int
	if err = tx.QueryRowContext(ctx, `INSERT INTO tags (gateway_id, code, alias, data_type, historize) VALUES ($1, $2, $3, 'BOOL', false) RETURNING id`,
		gw, fmt.Sprintf("special-systems/%d", sys.ID), fmt.Sprintf("%s %s #%d", kindIt[sys.Kind], alias, sys.ID)).Scan(&id); err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE special_systems SET alarm_tag_id = $2 WHERE id = $1`, sys.ID, id); err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	sys.AlarmTagID = &id
	return id, nil
}

// Watch reads every tag point's value and applies its state (current is a
// tag's last good value). Systems of organizations in off are skipped.
func (st *Store) Watch(ctx context.Context, current func(tagID int) (interface{}, bool), off map[int]bool, now time.Time) {
	points, err := st.TagPoints(ctx)
	if err != nil {
		log.Printf("[SPECIAL] points: %v", err)
		return
	}
	systems := map[int]*System{}
	for i := range points {
		p := &points[i]
		if off[p.OrgID] {
			continue
		}
		v, ok := current(*p.TagID)
		if !ok {
			continue
		}
		sys := systems[p.SystemID]
		if sys == nil {
			if sys, err = st.GetSystem(ctx, p.OrgID, p.SystemID); err != nil {
				continue
			}
			systems[p.SystemID] = sys
		}
		raw := ValueText(v)
		if raw == p.LastValue && p.State != StateUnknown {
			continue
		}
		state, text := Normalize(v, p.StateMap, sys.Mapping.StateMap)
		if _, err := st.Apply(ctx, sys, p, state, text, raw, "tag", now); err != nil {
			log.Printf("[SPECIAL] point %d: %v", p.ID, err)
		}
	}
}

// IngestResult says what a pushed document did.
type IngestResult struct {
	Events    int      `json:"events"`
	Unchanged int      `json:"unchanged"`
	Created   int      `json:"created"`
	Unknown   []string `json:"unknown"`
}

// Ingest applies a document a system pushed (decoded JSON), read with its
// mapping.
func (st *Store) Ingest(ctx context.Context, sys *System, doc interface{}, source string, now time.Time) (*IngestResult, error) {
	if !sys.Enabled {
		return nil, invalid("the system is disabled")
	}
	items, err := sys.Mapping.Read(doc, now)
	if err != nil {
		return nil, err
	}
	points, err := st.ListPoints(ctx, sys.OrgID, sys.ID)
	if err != nil {
		return nil, err
	}
	byCode := map[string]*Point{}
	for i := range points {
		if points[i].Code != "" {
			byCode[points[i].Code] = &points[i]
		}
	}
	res := &IngestResult{Unknown: []string{}}
	sort.SliceStable(items, func(i, j int) bool { return items[i].At.Before(items[j].At) })
	for _, in := range items {
		p := byCode[in.Code]
		if p == nil {
			if !sys.AutoCreate {
				res.Unknown = append(res.Unknown, in.Code)
				continue
			}
			np, err := st.SavePoint(ctx, sys.OrgID, &Point{SystemID: sys.ID, Kind: "zone", Code: in.Code, Name: in.Code})
			if err != nil {
				return nil, err
			}
			p = np
			byCode[in.Code] = p
			res.Created++
		}
		state, text := Normalize(in.Value, p.StateMap, sys.Mapping.StateMap)
		if in.Text != "" {
			text = in.Text
		}
		e, err := st.Apply(ctx, sys, p, state, text, ValueText(in.Value), source, in.At)
		if err != nil {
			return nil, err
		}
		if e == nil {
			res.Unchanged++
		} else {
			res.Events++
		}
	}
	return res, nil
}

// SystemSummary is a system on the dashboard.
type SystemSummary struct {
	System
	Worst string `json:"worst"`
}

// Dashboard is a site's special systems at a glance.
type Dashboard struct {
	Systems []SystemSummary `json:"systems"`
	// Active are the points in alarm or fault, the most urgent first.
	Active []PointView `json:"active"`
	// Excluded are the points disabled, isolated or in test.
	Excluded []PointView    `json:"excluded"`
	Recent   []Event        `json:"recent"`
	Counts   map[string]int `json:"counts"`
}

// PointView is a point with its system and camera, for the dashboard.
type PointView struct {
	Point
	System   string  `json:"system"`
	Kind     string  `json:"system_kind"`
	Severity string  `json:"severity"`
	Camera   *Camera `json:"camera,omitempty"`
}

// Dashboard builds a site's dashboard (site 0: every site).
func (st *Store) Dashboard(ctx context.Context, org, site int) (*Dashboard, error) {
	systems, err := st.ListSystems(ctx, org, site)
	if err != nil {
		return nil, err
	}
	cams, err := st.ListCameras(ctx, org, 0)
	if err != nil {
		return nil, err
	}
	camByID := map[int]*Camera{}
	for i := range cams {
		camByID[cams[i].ID] = &cams[i]
	}
	d := &Dashboard{Systems: []SystemSummary{}, Active: []PointView{}, Excluded: []PointView{}, Counts: map[string]int{}}
	bySys := map[int]*System{}
	for i := range systems {
		bySys[systems[i].ID] = &systems[i]
	}
	points, err := st.ListPoints(ctx, org, 0)
	if err != nil {
		return nil, err
	}
	worst := map[int]string{}
	for i := range points {
		p := &points[i]
		sys := bySys[p.SystemID]
		if sys == nil {
			continue
		}
		d.Counts[p.State]++
		if Rank(p.State) > Rank(worst[sys.ID]) {
			worst[sys.ID] = p.State
		}
		v := PointView{Point: *p, System: sys.Name, Kind: sys.Kind, Severity: Severity(sys.Kind, p.State)}
		if p.CameraID != nil {
			v.Camera = camByID[*p.CameraID]
		}
		switch p.State {
		case StateAlarm, StateFault:
			d.Active = append(d.Active, v)
		case StateDisabled, StateIsolated, StateTest:
			d.Excluded = append(d.Excluded, v)
		}
	}
	for i := range systems {
		w := worst[systems[i].ID]
		if w == "" {
			w = StateUnknown
		}
		d.Systems = append(d.Systems, SystemSummary{System: systems[i], Worst: w})
	}
	sort.SliceStable(d.Systems, func(i, j int) bool { return KindRank(d.Systems[i].Kind) > KindRank(d.Systems[j].Kind) })
	sevRank := map[string]int{"critical": 4, "high": 3, "medium": 2, "low": 1}
	sort.SliceStable(d.Active, func(i, j int) bool {
		a, b := d.Active[i], d.Active[j]
		if sevRank[a.Severity] != sevRank[b.Severity] {
			return sevRank[a.Severity] > sevRank[b.Severity]
		}
		return a.Since != nil && b.Since != nil && a.Since.After(*b.Since)
	})
	if d.Recent, err = st.Events(ctx, org, &EventFilter{SiteID: site, Limit: 50}); err != nil {
		return nil, err
	}
	return d, nil
}
