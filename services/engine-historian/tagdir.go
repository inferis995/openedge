package main

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"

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
	bySlug     map[string]TagInfo // naming.Slug(alias): the legacy data/ topics
	byLower    map[string]TagInfo // strings.ToLower(alias): Sparkplug metric names
	err        error
}

func newTagDirectory(db *sql.DB) *tagDirectory {
	return &tagDirectory{db: db, ttl: time.Minute, missRetry: 2 * time.Second, byKey: map[string]*gatewayTags{}}
}

// byPath finds a tag from a data/{org}/{site}/{area}/{gateway}/{alias} topic.
func (d *tagDirectory) byPath(org, site, area, gateway, alias string) (*TagInfo, error) {
	key := "p\x00" + naming.Slug(org) + "\x00" + naming.Slug(site) + "\x00" + naming.Slug(area) + "\x00" + naming.Slug(gateway)
	return d.lookup(key, naming.Slug(alias), false, func(ctx context.Context) ([]int, error) {
		return d.gatewayIDs(ctx, `
			SELECT g.id FROM gateways g JOIN areas a ON g.area_id = a.id JOIN sites s ON a.site_id = s.id
			JOIN organizations o ON s.org_id = o.id
			WHERE `+naming.SQL("o.name")+` = $1 AND `+naming.SQL("s.name")+` = $2
			  AND `+naming.SQL("a.name")+` = $3 AND `+naming.SQL("g.name")+` = $4 ORDER BY g.id`,
			naming.Slug(org), naming.Slug(site), naming.Slug(area), naming.Slug(gateway))
	})
}

// byNode finds a tag from a Sparkplug metric: the group is the slugged
// organization and site, the edge node the slugged area and gateway.
func (d *tagDirectory) byNode(alias, group, node string) (*TagInfo, error) {
	key := "s\x00" + group + "\x00" + node
	return d.lookup(key, strings.ToLower(strings.TrimSpace(alias)), true, func(ctx context.Context) ([]int, error) {
		slug := naming.SQL("%s")
		return d.gatewayIDs(ctx, fmt.Sprintf(`
			SELECT g.id FROM gateways g JOIN areas a ON g.area_id = a.id JOIN sites s ON a.site_id = s.id
			JOIN organizations o ON s.org_id = o.id
			WHERE `+slug+` || '-' || `+slug+` = $1 AND `+slug+` || '-' || `+slug+` = $2 ORDER BY g.id`,
			"o.name", "s.name", "a.name", "g.name"), group, node)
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

func (d *tagDirectory) lookup(key, alias string, lower bool, gateways func(context.Context) ([]int, error)) (*TagInfo, error) {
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
			bySlug, byLower, err := d.load(gateways)
			g.mu.Lock()
			defer g.mu.Unlock()
			g.apply(bySlug, byLower, err)
			g.refreshing = false
		}()
	}
	info, ok := g.find(alias, lower)
	if !ok && now.Sub(g.loaded) > d.missRetry && !g.refreshing {
		// A tag created since the load: reload once, now.
		d.loadLocked(g, gateways)
		info, ok = g.find(alias, lower)
	}
	if !ok {
		if g.err != nil {
			return nil, g.err
		}
		return nil, fmt.Errorf("no tag %q on this gateway", alias)
	}
	return &info, nil
}

func (g *gatewayTags) find(alias string, lower bool) (TagInfo, bool) {
	if lower {
		info, ok := g.byLower[alias]
		return info, ok
	}
	info, ok := g.bySlug[alias]
	return info, ok
}

// loadLocked loads the gateway's tags with g.mu held: the lookups of this
// gateway wait for it.
func (d *tagDirectory) loadLocked(g *gatewayTags, gateways func(context.Context) ([]int, error)) {
	bySlug, byLower, err := d.load(gateways)
	g.apply(bySlug, byLower, err)
}

// apply installs a load; a failed one keeps the maps it had.
func (g *gatewayTags) apply(bySlug, byLower map[string]TagInfo, err error) {
	g.loaded = time.Now()
	g.err = err
	if err == nil {
		g.bySlug, g.byLower = bySlug, byLower
	}
}

// load reads every tag of the gateways.
func (d *tagDirectory) load(gateways func(context.Context) ([]int, error)) (bySlug, byLower map[string]TagInfo, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ids, err := gateways(ctx)
	if err != nil {
		return nil, nil, err
	}
	bySlug, byLower = map[string]TagInfo{}, map[string]TagInfo{}
	if len(ids) == 0 {
		return bySlug, byLower, nil
	}
	rows, err := d.db.QueryContext(ctx, `
		SELECT t.id, s.org_id, t.alias, t.historize, t.historize_deadband, s.id, a.id, gw.id, s.name, a.name, gw.name,
		       COALESCE(t.eu_unit, '')
		FROM tags t JOIN gateways gw ON gw.id = t.gateway_id JOIN areas a ON a.id = gw.area_id
		JOIN sites s ON s.id = a.site_id
		WHERE t.gateway_id = ANY($1) ORDER BY t.id`, pq.Array(ids))
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var info TagInfo
		var alias, site, area, gw string
		if err := rows.Scan(&info.ID, &info.OrganizationID, &alias, &info.Historize, &info.HistorizeDeadband,
			&info.SiteID, &info.AreaID, &info.GatewayID, &site, &area, &gw, &info.Unit); err != nil {
			return nil, nil, err
		}
		info.Alias = alias
		info.Path = naming.Slug(site) + "/" + naming.Slug(area) + "/" + naming.Slug(gw) + "/" + naming.Slug(alias)
		// The first by id wins, as the query it replaces did.
		if k := naming.Slug(alias); bySlug[k] == (TagInfo{}) {
			bySlug[k] = info
		}
		if k := strings.ToLower(strings.TrimSpace(alias)); byLower[k] == (TagInfo{}) {
			byLower[k] = info
		}
	}
	return bySlug, byLower, rows.Err()
}
