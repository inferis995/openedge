// Package uns places every tag of the platform in the Unified Namespace and
// keeps the namespace's retained state true: the value of every measure, its
// metadata, the metadata of every machine, and nothing that no longer exists.
//
// The shape of the topics is internal/topics'; this package decides which
// topic each tag gets — from the database — and publishes. The drivers ask
// it for their gateway's topics, core-api and the historian use it to check
// that a value arrived on its tag's own topic, and core-api's Syncer keeps
// the retained metadata in step with the configuration.
//
// docs/adr/0001-unified-namespace.md explains the design.
package uns

import (
	"context"
	"database/sql"
	"fmt"
	"sort"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

// Tag is one tag, placed.
type Tag struct {
	ID        int
	OrgID     int
	SiteID    int
	AreaID    int
	GatewayID int
	// AssetID is the machine the tag belongs to, 0 for none.
	AssetID int

	// Where the tag's gateway is, by name (the Sparkplug identity of a tag
	// is made of these).
	OrgName, SiteName, AreaName, GatewayName string

	Alias     string
	Code      string
	DataType  string
	Unit      string
	Protocol  string // the gateway's driver type
	Historize bool
	// Historizing is how its readings are stored, when they are.
	Historizing models.Historizing
	// ScanMs is how often its driver reads it, 0 as the gateway; and
	// PublishDeadband how far it must go, in its unit, for its driver to send
	// it, 0 for the platform's percent.
	ScanMs          int64
	PublishDeadband float64
	// TrendLine and Labeled say how its value goes from one reading to the
	// next (history.LineOf).
	TrendLine string
	Labeled   bool

	ScalingEnabled bool
	EuMin, EuMax   float64
	Decimals       int

	Node    topics.Node
	Measure string
	// Topic is the tag's retained value topic.
	Topic string
	// Pinned: the topic came from the central platform (a box) rather than
	// being computed here.
	Pinned bool

	// For the machine metadata.
	machineName, machineType, machineDescription string
}

// Path is the tag's topic under its organization: site/area/line/machine/
// measure, what a forward publishes under its own prefix.
func (t *Tag) Path() string { return topics.Relative(t.Topic) }

// resolveQuery reads every tag of an organization with what places it.
//
// The machine is the lowest-numbered asset the tag belongs to (a tag may be
// in several; one has to win, and the same one every time). Its site and area
// are the machine's own when it has them; a machine with none yet is placed
// at the tag's gateway (Syncer pins the area on first sight, so this lasts
// one pass).
const resolveQuery = `
	SELECT t.id, s.org_id, s.id, a.id, g.id, o.name, s.name, a.name, g.name, g.driver_type,
	       t.alias, t.code, t.data_type, COALESCE(t.eu_unit, ''), COALESCE(t.historize, false),
	       COALESCE(t.historize_mode, 'change'), COALESCE(t.historize_deadband, 0),
	       COALESCE(t.historize_min_interval_ms, 0), COALESCE(t.historize_max_interval_s, -1),
	       COALESCE(t.scan_rate_ms, 0), COALESCE(t.publish_deadband, 0),
	       COALESCE(t.trend_line, 'auto'), COALESCE(t.value_labels, '{}'::jsonb) NOT IN ('{}'::jsonb, 'null'::jsonb),
	       COALESCE(t.scaling_enabled, false),
	       COALESCE(t.scaling_eu_min, 0), COALESCE(t.scaling_eu_max, 0), COALESCE(t.eu_decimals, 0),
	       COALESCE(eq.id, 0), COALESCE(eq.name, ''), COALESCE(eq.line, ''), COALESCE(eq.equipment_type, ''),
	       COALESCE(eq.description, ''), COALESCE(es.name, s.name), COALESCE(ea.name, a.name),
	       COALESCE(pin.topic, '')
	FROM tags t
	JOIN gateways g ON g.id = t.gateway_id
	JOIN areas a ON a.id = g.area_id
	JOIN sites s ON s.id = a.site_id
	JOIN organizations o ON o.id = s.org_id
	LEFT JOIN LATERAL (
		SELECT x.id, x.name, x.line, x.equipment_type, x.description, x.area_id
		FROM asset_tags at JOIN assets x ON x.id = at.asset_id
		WHERE at.tag_id = t.id AND x.org_id = s.org_id
		ORDER BY x.id LIMIT 1
	) eq ON true
	LEFT JOIN areas ea ON ea.id = eq.area_id
	LEFT JOIN sites es ON es.id = ea.site_id AND es.org_id = s.org_id
	LEFT JOIN uns_topic_pins pin ON pin.tag_id = t.id
	WHERE s.org_id = $1
	ORDER BY t.id`

// ResolveOrg places every tag of an organization.
func ResolveOrg(ctx context.Context, db *sql.DB, orgID int) ([]Tag, error) {
	rows, err := db.QueryContext(ctx, resolveQuery, orgID)
	if err != nil {
		return nil, fmt.Errorf("uns: reading the tags of organization %d: %w", orgID, err)
	}
	defer func() { _ = rows.Close() }()
	var out []Tag
	for rows.Next() {
		var t Tag
		var eqName, eqLine, eqSite, eqArea, pin string
		if err := rows.Scan(&t.ID, &t.OrgID, &t.SiteID, &t.AreaID, &t.GatewayID, &t.OrgName, &t.SiteName, &t.AreaName,
			&t.GatewayName, &t.Protocol,
			&t.Alias, &t.Code, &t.DataType, &t.Unit, &t.Historize,
			&t.Historizing.Mode, &t.Historizing.Deadband, &t.Historizing.MinIntervalMs, &t.Historizing.MaxIntervalS,
			&t.ScanMs, &t.PublishDeadband,
			&t.TrendLine, &t.Labeled, &t.ScalingEnabled,
			&t.EuMin, &t.EuMax, &t.Decimals,
			&t.AssetID, &eqName, &eqLine, &t.machineType, &t.machineDescription, &eqSite, &eqArea, &pin); err != nil {
			return nil, fmt.Errorf("uns: reading a tag: %w", err)
		}
		p := topics.Placement{OrgID: t.OrgID, Site: t.SiteName, Area: t.AreaName, Gateway: t.GatewayName}
		if t.AssetID > 0 {
			p.Equipment = &topics.Equipment{Site: eqSite, Area: eqArea, Line: eqLine, Name: eqName}
			t.machineName = eqName
		} else {
			t.machineName = t.GatewayName
		}
		t.Node = p.Node()
		t.Measure = topics.Segment(t.Alias)
		if pin != "" {
			if a, ok := topics.ParseUNS(pin); ok && a.Kind == topics.KindValue && a.Node.OrgID == t.OrgID {
				t.Node, t.Measure, t.Pinned = a.Node, a.Measure, true
			}
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("uns: reading the tags of organization %d: %w", orgID, err)
	}
	Place(out)
	return out, nil
}

// Place gives each tag its measure name and topic. Two tags of one machine
// whose names reduce to the same level would share a topic, and each would
// overwrite the other's retained value: the first by id keeps the name, the
// others get their id after it (topics.DedupMeasure). Pinned tags keep what
// the platform computed — it already did this with the whole organization in
// view, which a box does not have.
func Place(tags []Tag) {
	sort.SliceStable(tags, func(i, j int) bool { return tags[i].ID < tags[j].ID })
	taken := make(map[string]bool, len(tags))
	for i := range tags {
		if tags[i].Pinned {
			taken[tags[i].Node.Measure(tags[i].Measure)] = true
		}
	}
	for i := range tags {
		t := &tags[i]
		if !t.Pinned {
			if taken[t.Node.Measure(t.Measure)] {
				t.Measure = topics.DedupMeasure(t.Measure, t.ID)
			}
			taken[t.Node.Measure(t.Measure)] = true
		}
		t.Topic = t.Node.Measure(t.Measure)
	}
}

// GatewayTopics is the value topic of every tag of one gateway, by tag id:
// what a driver publishes on.
func GatewayTopics(ctx context.Context, db *sql.DB, gatewayID int) (map[int]string, error) {
	tags, err := GatewayTags(ctx, db, gatewayID)
	if err != nil {
		return nil, err
	}
	return Topics(tags), nil
}

// Topics is the value topic of each tag, by tag id.
func Topics(tags []Tag) map[int]string {
	out := make(map[int]string, len(tags))
	for i := range tags {
		out[tags[i].ID] = tags[i].Topic
	}
	return out
}

// GatewayTags is every tag of one gateway, placed: its topics, and what its
// Sparkplug births say about each measure.
func GatewayTags(ctx context.Context, db *sql.DB, gatewayID int) ([]Tag, error) {
	var org int
	err := db.QueryRowContext(ctx, `
		SELECT s.org_id FROM gateways g JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE g.id = $1`, gatewayID).Scan(&org)
	if err != nil {
		return nil, fmt.Errorf("uns: the organization of gateway %d: %w", gatewayID, err)
	}
	tags, err := ResolveOrg(ctx, db, org)
	if err != nil {
		return nil, err
	}
	out := make([]Tag, 0, 64)
	for i := range tags {
		if tags[i].GatewayID == gatewayID {
			out = append(out, tags[i])
		}
	}
	return out, nil
}

// MachineName is the name of the tag's machine (its gateway's, for a tag of
// no machine).
func (t *Tag) MachineName() string { return t.machineName }

// MachineType is the machine's equipment type: "gateway" for the
// placeholder machine of the tags of no machine, "machine" when none is set.
func (t *Tag) MachineType() string {
	switch {
	case t.AssetID == 0:
		return "gateway"
	case t.machineType == "":
		return "machine"
	}
	return t.machineType
}

// MachineDescription is the machine's description.
func (t *Tag) MachineDescription() string { return t.machineDescription }

// OrgTopics is the value topic of every tag of an organization, by tag id.
func OrgTopics(ctx context.Context, db *sql.DB, orgID int) (map[int]string, error) {
	tags, err := ResolveOrg(ctx, db, orgID)
	if err != nil {
		return nil, err
	}
	out := make(map[int]string, len(tags))
	for i := range tags {
		out[tags[i].ID] = tags[i].Topic
	}
	return out, nil
}
