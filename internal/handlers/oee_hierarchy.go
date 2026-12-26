package handlers

import (
	"context"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
)

// OEEHierarchyNode is a site, an area or a profile, its OEE and what is
// under it.
type OEEHierarchyNode struct {
	NodeType string             `json:"node_type"` // "site" | "area" | "profile"
	ID       int                `json:"id"`
	Name     string             `json:"name"`
	Snapshot OEESnapshot        `json:"snapshot"`
	Children []OEEHierarchyNode `json:"children,omitempty"`

	lines linesNow
}

// add puts a node, and the lines under it, under this one.
func (n *OEEHierarchyNode) add(child *OEEHierarchyNode, profiles []OEEProfile, measures []oeeMeasure) {
	n.Children = append(n.Children, *child)
	n.lines.profiles = append(n.lines.profiles, profiles...)
	n.lines.measures = append(n.lines.measures, measures...)
}

// sum works out the node's OEE from the lines under it, however deep.
func (n *OEEHierarchyNode) sum() { n.Snapshot = n.lines.together() }

type areaPlace struct {
	name, site string
	siteID     int
}

// places reads where some areas are.
func (h *OEEHandler) places(ctx context.Context, areas []int) (map[int]areaPlace, error) {
	rows, err := h.db.QueryContext(ctx, `
		SELECT a.id, a.name, s.id, s.name
		FROM areas a JOIN sites s ON s.id = a.site_id
		WHERE a.id = ANY($1)`, pq.Array(areas))
	if err != nil {
		return nil, fmt.Errorf("reading the areas: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[int]areaPlace{}
	for rows.Next() {
		var id int
		var p areaPlace
		if err := rows.Scan(&id, &p.name, &p.siteID, &p.site); err != nil {
			return nil, fmt.Errorf("reading the areas: %w", err)
		}
		out[id] = p
	}
	return out, rows.Err()
}

// Hierarchy GET /api/oee/hierarchy — the lines by site and area, each with
// the OEE of all the lines under it. Those of no area are apart.
func (h *OEEHandler) Hierarchy(c *gin.Context) {
	now, err := h.linesFor(c.Request.Context(), oeeOrg(c), plantscope.From(c))
	if err != nil {
		oeeFailed(c, "OEE", err)
		return
	}
	var areas []int
	for i := range now.profiles {
		if a := now.profiles[i].AreaID; a != nil {
			areas = append(areas, *a)
		}
	}
	where, err := h.places(c.Request.Context(), areas)
	if err != nil {
		oeeFailed(c, "OEE", err)
		return
	}
	sites, unassigned := oeeTree(now, where)
	c.JSON(http.StatusOK, gin.H{"sites": sites, "unassigned": unassigned})
}

// oeeTree puts the lines under their area and site, in the order of the
// profiles.
func oeeTree(now *linesNow, where map[int]areaPlace) (sites []OEEHierarchyNode, unassigned *OEEHierarchyNode) {
	byArea := map[int]*OEEHierarchyNode{}
	var order []int
	for i := range now.profiles {
		p := &now.profiles[i]
		cfg := p.config()
		line := OEEHierarchyNode{NodeType: "profile", ID: p.ID, Name: p.Name, Snapshot: cfg.live(&now.measures[i])}
		place, ok := areaPlace{}, false
		if p.AreaID != nil {
			place, ok = where[*p.AreaID]
		}
		if !ok {
			if unassigned == nil {
				unassigned = &OEEHierarchyNode{NodeType: "area"}
			}
			unassigned.add(&line, now.profiles[i:i+1], now.measures[i:i+1])
			continue
		}
		area := byArea[*p.AreaID]
		if area == nil {
			area = &OEEHierarchyNode{NodeType: "area", ID: *p.AreaID, Name: place.name}
			byArea[*p.AreaID] = area
			order = append(order, *p.AreaID)
		}
		area.add(&line, now.profiles[i:i+1], now.measures[i:i+1])
	}
	if unassigned != nil {
		unassigned.sum()
	}
	sites = []OEEHierarchyNode{}
	index := map[int]int{}
	for _, id := range order {
		place := where[id]
		i, ok := index[place.siteID]
		if !ok {
			i = len(sites)
			index[place.siteID] = i
			sites = append(sites, OEEHierarchyNode{NodeType: "site", ID: place.siteID, Name: place.site})
		}
		area := byArea[id]
		area.sum()
		sites[i].add(area, area.lines.profiles, area.lines.measures)
	}
	for i := range sites {
		sites[i].sum()
	}
	return sites, unassigned
}
