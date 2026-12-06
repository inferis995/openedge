package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// The namespace explorer: an organization's tree (site → area → line →
// machine → measure), one level at a time, with each measure's current value
// and metadata, a machine's state, OEE and alarms. The web UI's explorer, the
// CLI's `openedge uns tree` and the MCP tool browse_uns read it.
//
//	GET /api/uns/tree?path=site/area/line/machine   the children of a node
//	GET /api/uns/tree?q=pressure                    measures matching a search
//	GET /api/uns/node?path=site/area/line/machine[/measure]  a node's details
//
// Everything comes from the organization's placed tags (uns.Directory, in
// memory) and Redis: no query per tag.

// unsNode is one child in the tree.
type unsNode struct {
	Name  string `json:"name"`  // the topic level
	Label string `json:"label"` // what people call it
	Path  string `json:"path"`  // under uns/{org}/
	Topic string `json:"topic"`
	Kind  string `json:"kind"`  // site, area, line, machine, measure
	Count int    `json:"count"` // measures below
	// A machine's.
	Type    string `json:"type,omitempty"`
	AssetID int    `json:"asset_id,omitempty"`
	// A measure's.
	TagID    int         `json:"tag_id,omitempty"`
	Unit     string      `json:"unit,omitempty"`
	DataType string      `json:"data_type,omitempty"`
	Value    interface{} `json:"value,omitempty"`
	Quality  *int        `json:"quality,omitempty"`
	Ts       int64       `json:"ts,omitempty"`
}

// unsTree is the answer of /api/uns/tree.
type unsTree struct {
	OrgID    int       `json:"org_id"`
	Root     string    `json:"root"` // uns/{org}/
	Path     string    `json:"path"`
	Query    string    `json:"q,omitempty"`
	Children []unsNode `json:"children"`
	// Truncated: more matched than were returned.
	Truncated bool `json:"truncated,omitempty"`
}

const (
	unsKindSite    = "site"
	unsKindArea    = "area"
	unsKindLine    = "line"
	unsKindMachine = "machine"
	unsKindMeasure = "measure"
	unsSearchMax   = 200
	unsChildrenMax = 2000
)

var unsLevels = []string{unsKindSite, unsKindArea, unsKindLine, unsKindMachine, unsKindMeasure}

// levels is a tag's path, one entry per level.
func levels(t *uns.Tag) []string {
	return []string{t.Node.Site, t.Node.Area, t.Node.Line, t.Node.Machine, t.Measure}
}

func unsOrg(c *gin.Context) (int, bool) {
	org, ok := middleware.GetOrganizationID(c)
	if !ok || org <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "select an organization first"})
		return 0, false
	}
	if owners == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "the namespace is not available (no MQTT connection)"})
		return 0, false
	}
	return org, true
}

func splitPath(p string) []string {
	p = strings.Trim(strings.TrimSpace(p), "/")
	if p == "" {
		return nil
	}
	return strings.Split(p, "/")
}

// getUNSTree answers GET /api/uns/tree.
func getUNSTree(rc *redis.Client) gin.HandlerFunc {
	return func(c *gin.Context) {
		org, ok := unsOrg(c)
		if !ok {
			return
		}
		tags := owners.Org(org)
		out := unsTree{OrgID: org, Root: topics.OrgPrefix(org), Children: []unsNode{}}
		if q := strings.ToLower(strings.TrimSpace(c.Query("q"))); q != "" {
			out.Query = q
			for i := range tags {
				t := &tags[i]
				rel := t.Path()
				if !strings.Contains(strings.ToLower(rel), q) && !strings.Contains(strings.ToLower(t.Alias), q) &&
					!strings.Contains(strings.ToLower(t.MachineName()), q) {
					continue
				}
				if len(out.Children) == unsSearchMax {
					out.Truncated = true
					break
				}
				out.Children = append(out.Children, measureNode(t))
			}
			fillValues(rc, out.Children)
			c.JSON(http.StatusOK, out)
			return
		}
		path := splitPath(c.Query("path"))
		if len(path) > 4 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "a path has at most site/area/line/machine"})
			return
		}
		out.Path = strings.Join(path, "/")
		depth := len(path)
		children := map[string]*unsNode{}
		for i := range tags {
			t := &tags[i]
			lv := levels(t)
			if !prefixed(lv, path) {
				continue
			}
			if depth == 4 {
				out.Children = append(out.Children, measureNode(t))
				continue
			}
			name := lv[depth]
			n := children[name]
			if n == nil {
				p := strings.Join(append(append([]string{}, path...), name), "/")
				n = &unsNode{Name: name, Label: name, Path: p, Topic: topics.OrgPrefix(org) + p, Kind: unsLevels[depth]}
				if depth == 3 {
					n.Label, n.Type, n.AssetID = t.MachineName(), t.MachineType(), t.AssetID
				}
				children[name] = n
			}
			n.Count++
		}
		for _, n := range children {
			out.Children = append(out.Children, *n)
		}
		sort.Slice(out.Children, func(i, j int) bool { return out.Children[i].Name < out.Children[j].Name })
		if len(out.Children) > unsChildrenMax {
			out.Children, out.Truncated = out.Children[:unsChildrenMax], true
		}
		if depth == 4 {
			fillValues(rc, out.Children)
		}
		c.JSON(http.StatusOK, out)
	}
}

func prefixed(lv, path []string) bool {
	for i, p := range path {
		if lv[i] != p {
			return false
		}
	}
	return true
}

func measureNode(t *uns.Tag) unsNode {
	return unsNode{Name: t.Measure, Label: t.Alias, Path: t.Path(), Topic: t.Topic, Kind: unsKindMeasure, Count: 1,
		TagID: t.ID, Unit: t.Unit, DataType: t.DataType}
}

// fillValues adds each measure's current value from Redis.
func fillValues(rc *redis.Client, nodes []unsNode) {
	if rc == nil {
		return
	}
	for i := range nodes {
		if nodes[i].TagID <= 0 {
			continue
		}
		raw, err := rc.Get(fmt.Sprintf("realtime:%d", nodes[i].TagID))
		if err != nil || raw == "" {
			continue
		}
		var p models.TagPayload
		if json.Unmarshal([]byte(raw), &p) != nil {
			continue
		}
		q := p.Quality
		nodes[i].Value, nodes[i].Quality, nodes[i].Ts = p.Value, &q, p.Timestamp
	}
}

// unsAlarm is one alarm of a node, in its details.
type unsAlarm struct {
	ID        int        `json:"id"`
	TagID     int        `json:"tag_id"`
	Measure   string     `json:"measure"`
	Status    string     `json:"status"`
	AlarmType string     `json:"alarm_type"`
	Severity  string     `json:"severity"`
	Message   string     `json:"message,omitempty"`
	Value     *float64   `json:"value,omitempty"`
	Triggered time.Time  `json:"triggered_at"`
	Cleared   *time.Time `json:"cleared_at,omitempty"`
	AckBy     string     `json:"ack_by,omitempty"`
}

// unsDetails is the answer of /api/uns/node.
type unsDetails struct {
	Kind  string `json:"kind"`
	Path  string `json:"path"`
	Topic string `json:"topic"`
	// A measure's metadata (its _meta) and current value.
	Meta  *uns.MeasureMeta `json:"meta,omitempty"`
	Value *unsNode         `json:"value,omitempty"`
	// A machine's metadata (its _meta), state and OEE.
	Machine *uns.MachineMeta `json:"machine,omitempty"`
	State   *MachineState    `json:"state,omitempty"`
	// The topics the node has beside its value: _meta, _set, _events/…, _state, _oee.
	Topics map[string]string `json:"topics"`
	Alarms []unsAlarm        `json:"alarms"`
}

// getUNSNode answers GET /api/uns/node.
func getUNSNode(db *sql.DB, rc *redis.Client) gin.HandlerFunc {
	return func(c *gin.Context) {
		org, ok := unsOrg(c)
		if !ok {
			return
		}
		path := splitPath(c.Query("path"))
		if len(path) != 4 && len(path) != 5 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "path: site/area/line/machine or site/area/line/machine/measure"})
			return
		}
		tags := owners.Org(org)
		var members []uns.Tag
		for i := range tags {
			if prefixed(levels(&tags[i]), path) {
				members = append(members, tags[i])
			}
		}
		if len(members) == 0 {
			c.JSON(http.StatusNotFound, gin.H{"error": "nothing lives there"})
			return
		}
		node := members[0].Node
		out := unsDetails{Path: strings.Join(path, "/"), Alarms: []unsAlarm{}}
		ids := make([]int, 0, len(members))
		for i := range members {
			ids = append(ids, members[i].ID)
		}
		if len(path) == 5 {
			t := &members[0]
			limits, _ := tagLimits(c, db, t.ID)
			meta := t.Meta(limits)
			vals := []unsNode{measureNode(t)}
			fillValues(rc, vals)
			out.Kind, out.Topic, out.Meta, out.Value = unsKindMeasure, t.Topic, &meta, &vals[0]
			out.Topics = map[string]string{"value": t.Topic, "meta": node.MeasureMeta(t.Measure),
				"set": node.MeasureSet(t.Measure), "machine": node.String()}
		} else {
			ms := uns.Machines(members)
			out.Kind, out.Topic = unsKindMachine, node.String()
			if len(ms) > 0 {
				out.Machine = &ms[0].Meta
				if aid := ms[0].Meta.AssetID; aid > 0 {
					if s, found := machineEventsNow().current(aid); found {
						out.State = &s
					}
				}
			}
			out.Topics = map[string]string{"meta": node.Meta(), "state": node.State(), "oee": node.OEE(),
				"alarm_events": node.Event(topics.EventAlarm), "events": node.String() + "/" + topics.LeafEvents + "/#",
				"area_state": topics.AreaState(org, node.Site, node.Area)}
		}
		out.Alarms = nodeAlarms(c, db, org, ids, members)
		c.JSON(http.StatusOK, out)
	}
}

// tagLimits are a tag's enabled alarm rules, as its _meta shows them.
func tagLimits(c *gin.Context, db *sql.DB, tagID int) ([]uns.Limit, error) {
	rows, err := db.QueryContext(c.Request.Context(), `
		SELECT alarm_type, threshold, COALESCE(severity, '') FROM alarm_definitions
		WHERE tag_id = $1 AND COALESCE(enabled, true) ORDER BY id`, tagID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []uns.Limit
	for rows.Next() {
		var l uns.Limit
		var th sql.NullFloat64
		if rows.Scan(&l.Type, &th, &l.Severity) == nil {
			if th.Valid {
				v := th.Float64
				l.Threshold = &v
			}
			out = append(out, l)
		}
	}
	return out, rows.Err()
}

// nodeAlarms are the node's alarms: the active ones, then the latest.
func nodeAlarms(c *gin.Context, db *sql.DB, org int, ids []int, members []uns.Tag) []unsAlarm {
	measure := map[int]string{}
	for i := range members {
		measure[members[i].ID] = members[i].Measure
	}
	rows, err := db.QueryContext(c.Request.Context(), `
		SELECT e.id, e.tag_id, e.status, e.alarm_type, e.severity, COALESCE(e.message, ''), e.value_at_trigger,
		       e.trigger_time, e.clear_time, COALESCE(e.bg_ack_user, '')
		FROM alarm_events e JOIN tags t ON t.id = e.tag_id JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE s.org_id = $1 AND e.tag_id = ANY($2)
		ORDER BY (e.status = 'ACTIVE') DESC, e.trigger_time DESC LIMIT 20`, org, intArray(ids))
	out := []unsAlarm{}
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var a unsAlarm
		var v sql.NullFloat64
		var cleared sql.NullTime
		if rows.Scan(&a.ID, &a.TagID, &a.Status, &a.AlarmType, &a.Severity, &a.Message, &v, &a.Triggered, &cleared, &a.AckBy) != nil {
			continue
		}
		if v.Valid {
			f := v.Float64
			a.Value = &f
		}
		if cleared.Valid {
			t := cleared.Time
			a.Cleared = &t
		}
		a.Measure = measure[a.TagID]
		out = append(out, a)
	}
	return out
}

// intArray is a Postgres int[] literal.
func intArray(ids []int) string {
	var b strings.Builder
	b.WriteByte('{')
	for i, id := range ids {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%d", id)
	}
	b.WriteByte('}')
	return b.String()
}
