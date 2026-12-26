package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
	"github.com/ralph/industrial-edge-middleware/internal/shifts"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// What the Unified Namespace says about machines and areas beyond their
// values (docs/adr/0001-unified-namespace.md, part 2):
//
//	…/{machine}/_state          retained: running, stopped, … (its state tag, or the API)
//	…/{machine}/_events/state   each change of it
//	…/{machine}/_oee            retained: the OEE of its profile (module oee only)
//	…/{site}/{area}/_state      retained: the shift running
//	…/{site}/{area}/_events/shift  each change of shift
//	…/{machine}/_events/recipe  a recipe loaded on the machine's tags
//
// The retained ones are recorded by the namespace sync (uns.Syncer), which
// clears them when the machine or the area is renamed or removed.

// MachineState is the payload of …/{machine}/_state.
type MachineState struct {
	AssetID int    `json:"asset_id"`
	Machine string `json:"machine"`
	// State: running, stopped or unknown from a state tag; from the API, a
	// word of the caller's (idle, setup, fault, maintenance, …).
	State  string      `json:"state"`
	Since  int64       `json:"since"`
	Source string      `json:"source"` // state_tag, api
	TagID  int         `json:"tag_id,omitempty"`
	Value  interface{} `json:"value,omitempty"`
	Reason string      `json:"reason,omitempty"`
	By     string      `json:"by,omitempty"`
	Shift  *ShiftInfo  `json:"shift,omitempty"`
	Ts     int64       `json:"ts"`
}

// ShiftInfo is the shift an area is in.
type ShiftInfo struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Start int64  `json:"start"`
	End   int64  `json:"end"`
}

// AreaState is the payload of …/{site}/{area}/_state.
type AreaState struct {
	Shift *ShiftInfo `json:"shift"`
	Ts    int64      `json:"ts"`
}

// OEEPayload is the payload of …/{machine}/_oee.
type OEEPayload struct {
	ProfileID      int      `json:"profile_id"`
	Profile        string   `json:"profile"`
	OEE            *float64 `json:"oee"` // null: not known, or unplanned
	Availability   *float64 `json:"availability"`
	Performance    *float64 `json:"performance"`
	Quality        *float64 `json:"quality"`
	Missing        []string `json:"missing"` // the factors that are not in the OEE
	WindowMinutes  int      `json:"window_minutes"`
	PlannedMinutes float64  `json:"planned_minutes"`
	RunMinutes     float64  `json:"run_minutes"`
	Coverage       *float64 `json:"coverage"` // of the planned time, known whether it ran, in percent
	Unplanned      bool     `json:"unplanned,omitempty"`
	Target         *float64 `json:"target,omitempty"`
	PiecesProduced *float64 `json:"pieces_produced"`
	PiecesGood     *float64 `json:"pieces_good"`
	// Others are the machine's other profiles, when it has more than one.
	Others []OEEPayload `json:"others,omitempty"`
	Ts     int64        `json:"ts"`
}

// machineEvents keeps the machines' and areas' retained state on the
// namespace. One per core-api; nil until MQTT is connected.
type machineEvents struct {
	db    *sql.DB
	redis *redis.Client
	pub   uns.Publisher
	oee   *handlers.OEEHandler

	mu        sync.Mutex
	stateTags map[int][]int        // state tag id → assets
	orgsWith  map[int]bool         // organizations with a state tag
	assets    map[int]*assetState  // by asset id
	areas     map[string]AreaState // by area topic: last published
	oeeSent   map[string]string    // by _oee topic: last digest
}

type assetState struct {
	orgID, stateTag int
	name            string
	node            *topics.Node
	cur             MachineState
	published       string // the last payload's digest
}

// machineEventsPtr is the running machineEvents (nil until started): values
// reach it from the MQTT workers, which start before it does.
var machineEventsPtr atomic.Pointer[machineEvents]

func machineEventsNow() *machineEvents { return machineEventsPtr.Load() }

// apiState is an accepted state word: lower case, a few letters, no spaces.
var apiState = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,31}$`)

func startMachineEvents(db *sql.DB, pub uns.Publisher, rc *redis.Client, oee *handlers.OEEHandler) {
	m := &machineEvents{db: db, redis: rc, pub: pub, oee: oee, areas: map[string]AreaState{}, oeeSent: map[string]string{}}
	machineEventsPtr.Store(m)
	handlers.OnRecipeRun = m.recipeLoaded
	bg.Loop(context.Background(), "machine events", m.run)
}

func (m *machineEvents) run(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	n := 0
	for {
		m.refresh(ctx)
		m.publishShifts(ctx)
		if n%2 == 0 {
			m.publishOEE(ctx)
		}
		n++
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// assetRow is one machine as refresh reads it.
type assetRow struct {
	id, org, tag            int
	name, state, reason, by string
	at                      sql.NullTime
}

// refresh reloads the machines, their state tags and the states set through
// the API, places each machine in the tree, and publishes what changed.
func (m *machineEvents) refresh(ctx context.Context) {
	list, err := m.readAssets(ctx)
	if err != nil {
		log.Printf("[UNS] machine states: %v", err)
		return
	}
	nodes := machineNodes(list)
	m.mu.Lock()
	defer m.mu.Unlock()
	old := m.assets
	m.assets = map[int]*assetState{}
	m.stateTags = map[int][]int{}
	m.orgsWith = map[int]bool{}
	for i := range list {
		r := &list[i]
		a := &assetState{orgID: r.org, stateTag: r.tag, name: r.name}
		if o, ok := old[r.id]; ok {
			a.cur, a.published = o.cur, o.published
		}
		if n, ok := nodes[r.org][r.id]; ok {
			n := n
			a.node = &n
		}
		a.cur.AssetID, a.cur.Machine = r.id, r.name
		m.applyRow(a, r)
		m.assets[r.id] = a
		m.publishLocked(a)
	}
}

// applyRow sets a machine's state from its row: its state tag's value, the
// state the API set, or none.
func (m *machineEvents) applyRow(a *assetState, r *assetRow) {
	switch {
	case r.tag > 0:
		m.stateTags[r.tag] = append(m.stateTags[r.tag], r.id)
		m.orgsWith[r.org] = true
		if a.cur.Source != "state_tag" || a.cur.TagID != r.tag {
			v, q, ts := m.lastValue(r.tag)
			m.applyTag(a, r.tag, v, q, ts)
		}
	case r.state != "":
		at := time.Now().UnixMilli()
		if r.at.Valid {
			at = r.at.Time.UnixMilli()
		}
		if a.cur.Source != "api" || a.cur.State != r.state || a.cur.Reason != r.reason {
			a.cur = MachineState{AssetID: r.id, Machine: r.name, State: r.state, Since: at, Source: "api",
				Reason: r.reason, By: r.by}
		}
	default:
		a.cur = MachineState{AssetID: r.id, Machine: r.name, State: "unknown", Source: "none"}
	}
}

// machineNodes places each machine: the node of its first tag, by
// organization and machine id.
func machineNodes(list []assetRow) map[int]map[int]topics.Node {
	nodes := map[int]map[int]topics.Node{}
	if owners == nil {
		return nodes
	}
	for i := range list {
		org := list[i].org
		if _, ok := nodes[org]; ok {
			continue
		}
		byAsset := map[int]topics.Node{}
		placed := owners.Org(org)
		for j := range placed {
			t := &placed[j]
			if _, seen := byAsset[t.AssetID]; t.AssetID > 0 && !seen {
				byAsset[t.AssetID] = t.Node
			}
		}
		nodes[org] = byAsset
	}
	return nodes
}

// readAssets reads every machine with its state tag and API state.
func (m *machineEvents) readAssets(ctx context.Context) ([]assetRow, error) {
	rows, err := m.db.QueryContext(ctx, `
		SELECT a.id, a.org_id, a.name, COALESCE(a.state_tag_id, 0),
		       COALESCE(s.state, ''), COALESCE(s.reason, ''), COALESCE(s.set_by, ''), s.updated_at
		FROM assets a LEFT JOIN uns_machine_states s ON s.asset_id = a.id AND s.org_id = a.org_id
		ORDER BY a.id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var list []assetRow
	for rows.Next() {
		var r assetRow
		if err := rows.Scan(&r.id, &r.org, &r.name, &r.tag, &r.state, &r.reason, &r.by, &r.at); err == nil {
			list = append(list, r)
		}
	}
	return list, rows.Err()
}

// lastValue is a tag's current value from core-api's Redis.
func (m *machineEvents) lastValue(tagID int) (interface{}, int, int64) {
	if m.redis == nil {
		return nil, 2, 0
	}
	raw, err := m.redis.Get(fmt.Sprintf("realtime:%d", tagID))
	if err != nil || raw == "" {
		return nil, 2, 0
	}
	var p models.TagPayload
	if json.Unmarshal([]byte(raw), &p) != nil {
		return nil, 2, 0
	}
	return p.Value, p.Quality, p.Timestamp
}

// applyTag sets a machine's state from its state tag's value.
func (m *machineEvents) applyTag(a *assetState, tagID int, v interface{}, q int, ts int64) {
	state := "unknown"
	if q == 0 && v != nil {
		if truthy(v) {
			state = "running"
		} else {
			state = "stopped"
		}
	}
	if ts <= 0 {
		ts = time.Now().UnixMilli()
	}
	since := a.cur.Since
	if a.cur.State != state || a.cur.Source != "state_tag" {
		since = ts
	}
	a.cur = MachineState{AssetID: a.cur.AssetID, Machine: a.cur.Machine, State: state, Since: since,
		Source: "state_tag", TagID: tagID, Value: v}
}

func truthy(v interface{}) bool {
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		return s != "" && s != "0" && s != "false" && s != "off"
	}
	return false
}

// publishLocked publishes a machine's state when it changed (retained), and
// the change as an event.
func (m *machineEvents) publishLocked(a *assetState) {
	if a.node == nil || m.pub == nil {
		return
	}
	digest := fmt.Sprintf("%s|%s|%d|%v|%s|%s", a.cur.State, a.cur.Source, a.cur.TagID, a.cur.Value, a.cur.Reason, a.cur.By)
	if digest == a.published {
		return
	}
	previous := ""
	if a.published != "" {
		previous, _, _ = strings.Cut(a.published, "|")
	}
	a.cur.Ts = time.Now().UnixMilli()
	a.cur.Shift = m.areaShift(a.node)
	doc, err := json.Marshal(a.cur)
	if err != nil {
		return
	}
	if err := uns.PublishRetained(m.pub, a.node.State(), doc); err != nil {
		log.Printf("[UNS] state of machine %d: %v", a.cur.AssetID, err)
		return
	}
	a.published = digest
	if previous != "" && previous != a.cur.State {
		_ = uns.PublishEvent(m.pub, a.node.Event("state"), map[string]interface{}{
			"asset_id": a.cur.AssetID, "state": a.cur.State, "previous": previous, "source": a.cur.Source,
			"reason": a.cur.Reason, "by": a.cur.By, "ts": a.cur.Ts,
		})
	}
}

func (m *machineEvents) areaShift(n *topics.Node) *ShiftInfo {
	if s, ok := m.areas[topics.AreaState(n.OrgID, n.Site, n.Area)]; ok {
		return s.Shift
	}
	return nil
}

// onValue follows the state tags: called for every value on the namespace,
// it costs a map lookup for the organizations that have none.
func (m *machineEvents) onValue(topic string, payload []byte) {
	if m == nil {
		return
	}
	org, ok := topics.OrgOf(topic)
	if !ok {
		return
	}
	m.mu.Lock()
	has := m.orgsWith[org]
	m.mu.Unlock()
	if !has {
		return
	}
	var p models.TagPayload
	if json.Unmarshal(payload, &p) != nil || p.TagID <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range m.stateTags[p.TagID] {
		a := m.assets[id]
		if a == nil || a.orgID != org {
			continue
		}
		m.applyTag(a, p.TagID, p.Value, p.Quality, p.Timestamp)
		m.publishLocked(a)
	}
}

// publishShifts publishes the shift each area of each organization is in.
func (m *machineEvents) publishShifts(ctx context.Context) {
	if owners == nil || m.pub == nil {
		return
	}
	orgs, err := m.orgIDs(ctx)
	if err != nil {
		return
	}
	now := time.Now()
	for _, org := range orgs {
		list, err := shifts.Load(ctx, m.db, shifts.Scope{OrgID: org})
		if err != nil {
			continue
		}
		var cur *ShiftInfo
		loc := orgzone.Load(ctx, m.db, org).Location(0, time.Local)
		if sh, start, end := shifts.ActiveAtIn(list, now, loc); sh != nil {
			cur = &ShiftInfo{ID: sh.ID, Name: sh.Name, Start: start.UnixMilli(), End: end.UnixMilli()}
		}
		seen := map[string]bool{}
		placed := owners.Org(org)
		for i := range placed {
			t := &placed[i]
			topic := topics.AreaState(org, t.Node.Site, t.Node.Area)
			if seen[topic] {
				continue
			}
			seen[topic] = true
			m.mu.Lock()
			prev, had := m.areas[topic]
			m.mu.Unlock()
			if had && sameShift(prev.Shift, cur) {
				continue
			}
			st := AreaState{Shift: cur, Ts: now.UnixMilli()}
			doc, _ := json.Marshal(st)
			if err := uns.PublishRetained(m.pub, topic, doc); err != nil {
				continue
			}
			if had {
				_ = uns.PublishEvent(m.pub, topics.AreaEvent(org, t.Node.Site, t.Node.Area, "shift"),
					map[string]interface{}{"shift": cur, "previous": prev.Shift, "ts": st.Ts})
			}
			m.mu.Lock()
			m.areas[topic] = st
			m.mu.Unlock()
		}
	}
}

func sameShift(a, b *ShiftInfo) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.ID == b.ID && a.Start == b.Start
}

func (m *machineEvents) orgIDs(ctx context.Context) ([]int, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT id FROM organizations ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []int
	for rows.Next() {
		var id int
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

// publishOEE publishes each OEE profile's figures under its machine: the
// machine of its first tag (produced, run time, good). Organizations without
// the OEE module publish nothing (handlers.SnapshotsNow).
func (m *machineEvents) publishOEE(ctx context.Context) {
	if m.oee == nil || owners == nil || m.pub == nil {
		return
	}
	byTopic := map[string][]OEEPayload{}
	var order []string
	now := time.Now()
	snaps, err := m.oee.SnapshotsNow(ctx)
	if err != nil {
		log.Printf("[UNS] OEE: %v", err)
		return
	}
	for i := range snaps {
		p := &snaps[i]
		var node *topics.Node
		for _, id := range p.TagIDs {
			if t, ok := owners.Tag(p.OrgID, id); ok {
				n := t.Node
				node = &n
				break
			}
		}
		if node == nil {
			continue
		}
		s := p.Snapshot
		pl := OEEPayload{ProfileID: p.ProfileID, Profile: p.Name, OEE: s.OEE, Availability: s.Availability,
			Performance: s.Performance, Quality: s.Quality, Missing: s.Missing, WindowMinutes: s.WindowMinutes,
			PlannedMinutes: s.PlannedMinutes, RunMinutes: s.RunMinutes, Coverage: s.Coverage, Unplanned: s.Unplanned, Target: s.Target,
			PiecesProduced: s.PiecesProduced, PiecesGood: s.PiecesGood, Ts: now.UnixMilli()}
		topic := node.OEE()
		if _, ok := byTopic[topic]; !ok {
			order = append(order, topic)
		}
		byTopic[topic] = append(byTopic[topic], pl)
	}
	sort.Strings(order)
	for _, topic := range order {
		list := byTopic[topic]
		head := list[0]
		head.Others = list[1:]
		doc, err := json.Marshal(head)
		if err != nil {
			continue
		}
		if err := uns.PublishRetained(m.pub, topic, doc); err != nil {
			log.Printf("[UNS] %s: %v", topic, err)
		}
	}
}

// recipeLoaded publishes a recipe load on every machine it wrote to.
func (m *machineEvents) recipeLoaded(r *handlers.RecipeLoaded) {
	if owners == nil || m.pub == nil {
		return
	}
	var name string
	_ = m.db.QueryRowContext(context.Background(), `SELECT name FROM recipes WHERE id = $1 AND org_id = $2`,
		r.RecipeID, r.OrgID).Scan(&name)
	byNode := map[string][]int{}
	nodes := map[string]topics.Node{}
	for _, id := range r.TagIDs {
		if t, ok := owners.Tag(r.OrgID, id); ok {
			k := t.Node.String()
			byNode[k] = append(byNode[k], id)
			nodes[k] = t.Node
		}
	}
	for k, ids := range byNode {
		n := nodes[k]
		_ = uns.PublishEvent(m.pub, n.Event("recipe"), map[string]interface{}{
			"recipe_id": r.RecipeID, "recipe": name, "run_id": r.RunID, "status": r.Status, "by": r.By,
			"tag_ids": ids, "ts": time.Now().UnixMilli(),
		})
	}
}

// current is a machine's state as last computed, for the explorer.
func (m *machineEvents) current(assetID int) (MachineState, bool) {
	if m == nil {
		return MachineState{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.assets[assetID]
	if !ok {
		return MachineState{}, false
	}
	return a.cur, true
}

// ── The generic state API ────────────────────────────────────────────────

type machineStateRequest struct {
	State  string `json:"state"`
	Reason string `json:"reason"`
}

// getMachineState answers GET /api/uns/machines/:id/state.
func getMachineState(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		org, id, ok := machineOfRequest(c, db)
		if !ok {
			return
		}
		s, found := machineEventsNow().current(id)
		if !found || s.AssetID != id || org <= 0 {
			c.JSON(http.StatusOK, MachineState{AssetID: id, State: "unknown", Source: "none"})
			return
		}
		c.JSON(http.StatusOK, s)
	}
}

// putMachineState PUT /api/uns/machines/:id/state: the state of a machine
// that has no state tag (a MES, an operator's terminal), published retained
// on …/{machine}/_state at once. A machine with a state tag follows its tag:
// 409.
func putMachineState(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		org, id, ok := machineOfRequest(c, db)
		if !ok {
			return
		}
		var req machineStateRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		req.State = strings.ToLower(strings.TrimSpace(req.State))
		req.Reason = strings.TrimSpace(req.Reason)
		if !apiState.MatchString(req.State) || len(req.Reason) > 200 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "state: a word of 2 to 32 letters, digits, - or _ (running, stopped, idle, setup, fault, maintenance, …); reason up to 200 characters"})
			return
		}
		var stateTag sql.NullInt64
		if err := db.QueryRowContext(c.Request.Context(), `SELECT state_tag_id FROM assets WHERE id = $1 AND org_id = $2`,
			id, org).Scan(&stateTag); err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "machine not found"})
			return
		}
		if stateTag.Valid {
			c.JSON(http.StatusConflict, gin.H{"error": "this machine's state comes from its state tag"})
			return
		}
		by, _ := middleware.GetUsername(c)
		if _, err := db.ExecContext(c.Request.Context(), `
			INSERT INTO uns_machine_states (asset_id, org_id, state, reason, set_by, updated_at)
			VALUES ($1, $2, $3, $4, $5, NOW())
			ON CONFLICT (asset_id) DO UPDATE SET state = EXCLUDED.state, reason = EXCLUDED.reason,
				set_by = EXCLUDED.set_by, updated_at = NOW()
			WHERE uns_machine_states.org_id = EXCLUDED.org_id`, id, org, req.State, req.Reason, by); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save the state"})
			return
		}
		audit.Log(c, db, audit.Entry{Action: "machine.state", Success: true,
			Details: map[string]interface{}{"asset_id": id, "state": req.State, "reason": req.Reason}})
		if m := machineEventsNow(); m != nil {
			m.refresh(c.Request.Context())
		}
		s, _ := machineEventsNow().current(id)
		c.JSON(http.StatusOK, s)
	}
}

// machineOfRequest reads the machine id and checks it is the caller's
// organization's.
func machineOfRequest(c *gin.Context, db *sql.DB) (int, int, bool) {
	org, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "select an organization first"})
		return 0, 0, false
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return 0, 0, false
	}
	var one int
	if err := db.QueryRowContext(c.Request.Context(), `SELECT 1 FROM assets WHERE id = $1 AND org_id = $2`, id, org).Scan(&one); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "machine not found"})
		return 0, 0, false
	}
	return org, id, true
}
