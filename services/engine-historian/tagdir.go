package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/naming"
)

// tagDirectory finds the tag a message is for, in memory: a gateway's tags
// are loaded in one query the first time one of its messages arrives, kept
// for ttl, then reloaded in the background while the old map keeps serving.
//
// It replaces one query per tag, every minute, that compared slugged names
// with no index to help: the whole tags table was read for each lookup, so
// a plant of 100,000 tags cost 100,000 table scans a minute and the history
// fell behind at a few hundred values a second.
type tagDirectory struct {
	db  *sql.DB
	ttl time.Duration
	// missRetry is how soon an unknown alias may reload its gateway: a tag
	// just created is found within this, a stray topic costs a query at
	// most this often.
	missRetry time.Duration

	mu    sync.Mutex
	byKey map[string]*gatewayTags
}

type gatewayTags struct {
	mu         sync.Mutex
	loaded     time.Time
	refreshing bool
	bySlug     map[string]TagInfo // naming.Slug(alias)
	byLower    map[string]TagInfo // strings.ToLower(alias): Sparkplug metric names
	byID       map[int]TagInfo    // tag id: an OpenEdge edge node's metric alias
	err        error
}

// tagMaps are a gateway's tags, by each key a message may name them with.
type tagMaps struct {
	bySlug, byLower map[string]TagInfo
	byID            map[int]TagInfo
}

func newTagDirectory(db *sql.DB) *tagDirectory {
	return &tagDirectory{db: db, ttl: time.Minute, missRetry: 2 * time.Second, byKey: map[string]*gatewayTags{}}
}

// byNode finds a tag from a Sparkplug metric: the group is the slugged
// organization and site, the edge node the slugged area and gateway.
func (d *tagDirectory) byNode(alias, group, node string) (*TagInfo, error) {
	want := strings.ToLower(strings.TrimSpace(alias))
	return d.ofNode(group, node, want, func(g *gatewayTags) (TagInfo, bool) { info, ok := g.byLower[want]; return info, ok })
}

// knowsNode says whether an edge node is a gateway of the platform, with tags.
func (d *tagDirectory) knowsNode(group, node string) bool {
	_, err := d.ofNode(group, node, "", func(g *gatewayTags) (TagInfo, bool) { return TagInfo{}, len(g.byID) > 0 })
	return err == nil
}

// allOf is every tag of an edge node's gateway, none for a node that is no
// gateway here.
func (d *tagDirectory) allOf(group, node string) ([]TagInfo, error) {
	var out []TagInfo
	_, err := d.ofNode(group, node, "", func(g *gatewayTags) (TagInfo, bool) {
		out = out[:0]
		for id := range g.byID {
			out = append(out, g.byID[id])
		}
		return TagInfo{}, len(out) > 0
	})
	if errors.Is(err, errUnavailable) {
		return nil, err
	}
	return out, nil
}

func (d *tagDirectory) ofNode(group, node, want string, find func(*gatewayTags) (TagInfo, bool)) (*TagInfo, error) {
	key := "s\x00" + group + "\x00" + node
	return d.lookup(key, want, find, func(ctx context.Context) ([]int, error) {
		slug := naming.SQL("%s")
		return d.gatewayIDs(ctx, fmt.Sprintf(`
			SELECT g.id FROM gateways g JOIN areas a ON g.area_id = a.id JOIN sites s ON a.site_id = s.id
			JOIN organizations o ON s.org_id = o.id
			WHERE `+slug+` || '-' || `+slug+` = $1 AND `+slug+` || '-' || `+slug+` = $2 ORDER BY g.id`,
			"o.name", "s.name", "a.name", "g.name"), group, node)
	})
}

// byGateway finds a tag from an OpenEdge edge node's metric: the gateway is
// read off the edge node id, the organization off the group, and the metric's
// alias is the tag id. A gateway that is not the organization's has no tags.
func (d *tagDirectory) byGateway(orgID, gatewayID, tagID int) (*TagInfo, error) {
	key := fmt.Sprintf("g\x00%d\x00%d", orgID, gatewayID)
	find := func(g *gatewayTags) (TagInfo, bool) { info, ok := g.byID[tagID]; return info, ok }
	return d.lookup(key, fmt.Sprintf("#%d", tagID), find, func(ctx context.Context) ([]int, error) {
		return d.gatewayIDs(ctx, `SELECT g.id FROM gateways g JOIN areas a ON a.id = g.area_id
			JOIN sites s ON s.id = a.site_id WHERE g.id = $1 AND s.org_id = $2`, gatewayID, orgID)
	})
}

func (d *tagDirectory) gatewayIDs(ctx context.Context, query string, args ...interface{}) ([]int, error) {
	rows, err := d.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// invalidate has every gateway's tags read again, each when one of its
// messages arrives.
func (d *tagDirectory) invalidate() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.byKey = map[string]*gatewayTags{}
}

func (d *tagDirectory) lookup(key, alias string, find func(*gatewayTags) (TagInfo, bool), gateways func(context.Context) ([]int, error)) (*TagInfo, error) {
	d.mu.Lock()
	g := d.byKey[key]
	if g == nil {
		g = &gatewayTags{}
		d.byKey[key] = g
	}
	d.mu.Unlock()

	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	switch {
	case g.loaded.IsZero():
		// First message for this gateway: load now, this message waits.
		d.loadLocked(g, gateways)
	case now.Sub(g.loaded) > d.ttl && !g.refreshing:
		// Stale: reload in the background, the old map serves meanwhile.
		g.refreshing = true
		go func() {
			m, err := d.load(gateways)
			g.mu.Lock()
			defer g.mu.Unlock()
			g.apply(m, err)
			g.refreshing = false
		}()
	}
	info, ok := find(g)
	if !ok && now.Sub(g.loaded) > d.missRetry && !g.refreshing {
		// A tag created since the load: reload once, now.
		d.loadLocked(g, gateways)
		info, ok = find(g)
	}
	if !ok {
		if g.err != nil {
			return nil, fmt.Errorf("%w: %v", errUnavailable, g.err)
		}
		return nil, fmt.Errorf("no tag %q on this gateway", alias)
	}
	return &info, nil
}

// loadLocked loads the gateway's tags with g.mu held: the lookups of this
// gateway wait for it.
func (d *tagDirectory) loadLocked(g *gatewayTags, gateways func(context.Context) ([]int, error)) {
	m, err := d.load(gateways)
	g.apply(m, err)
}

// apply installs a load; a failed one keeps the maps it had.
func (g *gatewayTags) apply(m tagMaps, err error) {
	g.loaded = time.Now()
	g.err = err
	if err == nil {
		g.bySlug, g.byLower, g.byID = m.bySlug, m.byLower, m.byID
	}
}

// load reads every tag of the gateways.
func (d *tagDirectory) load(gateways func(context.Context) ([]int, error)) (tagMaps, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ids, err := gateways(ctx)
	if err != nil {
		return tagMaps{}, err
	}
	m := tagMaps{bySlug: map[string]TagInfo{}, byLower: map[string]TagInfo{}, byID: map[int]TagInfo{}}
	bySlug, byLower := m.bySlug, m.byLower
	if len(ids) == 0 {
		return m, nil
	}
	rows, err := d.db.QueryContext(ctx, `
		SELECT t.id, s.org_id, t.alias, t.historize, s.id, a.id, gw.id, COALESCE(t.eu_unit, ''),
		       COALESCE(t.data_type, ''), COALESCE(t.historize_mode, ''), COALESCE(t.historize_deadband, 0),
		       COALESCE(t.historize_min_interval_ms, 0), COALESCE(t.historize_max_interval_s, -1),
		       COALESCE(t.scan_rate_ms, 0), COALESCE(t.publish_deadband, 0),
		       COALESCE(t.trend_line, 'auto'), COALESCE(t.value_labels, '{}'::jsonb) NOT IN ('{}'::jsonb, 'null'::jsonb)
		FROM tags t JOIN gateways gw ON gw.id = t.gateway_id JOIN areas a ON a.id = gw.area_id
		JOIN sites s ON s.id = a.site_id
		WHERE t.gateway_id = ANY($1) ORDER BY t.id`, pq.Array(ids))
	if err != nil {
		return tagMaps{}, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var info TagInfo
		var alias, dataType, line string
		var h models.Historizing
		var labeled bool
		if err := rows.Scan(&info.ID, &info.OrganizationID, &alias, &info.Historize, &info.SiteID, &info.AreaID, &info.GatewayID, &info.Unit,
			&dataType, &h.Mode, &h.Deadband, &h.MinIntervalMs, &h.MaxIntervalS, &info.OwnScanMs, &info.PublishDeadband, &line, &labeled); err != nil {
			return tagMaps{}, err
		}
		info.Alias = alias
		info.stored(h, dataType, line, labeled)
		m.byID[info.ID] = info
		// The first by id wins, as the query it replaces did.
		if k := naming.Slug(alias); bySlug[k] == (TagInfo{}) {
			bySlug[k] = info
		}
		if k := strings.ToLower(strings.TrimSpace(alias)); byLower[k] == (TagInfo{}) {
			byLower[k] = info
		}
	}
	return m, rows.Err()
}
