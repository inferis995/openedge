package protocolserver

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// Candidate is a tag as the generator sees it: placed in the Unified
// Namespace, with what bulk engineering knows of it.
type Candidate struct {
	Tag         uns.Tag
	Writable    bool // engineering says the point is commanded (eng_points.writable)
	Description string
	ValueLabels map[string]string
}

// LoadCandidates reads an organization's tags with their place in the
// namespace and their engineering metadata.
func LoadCandidates(ctx context.Context, db *sql.DB, orgID int) ([]Candidate, error) {
	tags, err := uns.ResolveOrg(ctx, db, orgID)
	if err != nil {
		return nil, err
	}
	type extra struct {
		writable bool
		desc     string
		labels   string
	}
	ex := map[int]extra{}
	rows, err := db.QueryContext(ctx, `
		SELECT t.id, COALESCE(e.writable, false), COALESCE(e.description, ''), COALESCE(t.value_labels::text, '')
		FROM tags t
		JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		LEFT JOIN eng_points e ON e.tag_id = t.id AND e.org_id = s.org_id
		WHERE s.org_id = $1`, orgID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int
		var e extra
		if err := rows.Scan(&id, &e.writable, &e.desc, &e.labels); err != nil {
			return nil, err
		}
		ex[id] = e
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]Candidate, 0, len(tags))
	for i := range tags {
		e := ex[tags[i].ID]
		out = append(out, Candidate{Tag: tags[i], Writable: e.writable, Description: e.desc, ValueLabels: parseLabels(e.labels)})
	}
	return out, nil
}

// multiState reports whether value names make a multi-state point: states
// 1..n, n ≥ 2, nothing else.
func multiState(labels map[string]string) bool {
	if len(labels) < 2 {
		return false
	}
	for i := 1; i <= len(labels); i++ {
		if _, ok := labels[strconv.Itoa(i)]; !ok {
			return false
		}
	}
	return true
}

// objectTypeFor is the BACnet object type a tag gets: binary for BOOL,
// multi-state when its values are named 1..n, analog otherwise; a value
// object when written, an input when only read.
func objectTypeFor(c *Candidate, writable bool) string {
	kind := "A"
	switch {
	case strings.EqualFold(c.Tag.DataType, "BOOL"):
		kind = "B"
	case multiState(c.ValueLabels):
		kind = "MS"
	}
	if writable {
		return kind + "V"
	}
	return kind + "I"
}

// Generate proposes points for candidates: the BACnet object type by data
// type and writable flag, instances numbered per type after those already
// used, the object name and the OPC UA path from the namespace
// (site/area/line/machine/measure), units, a COV increment from the
// decimals shown. writable says whether a tag may be exposed writable (the
// engineering flag and a gateway that takes writes); exposure starts
// read-only otherwise. Existing points are left as they are and keep their
// objects and names.
func Generate(cands []Candidate, existing []Point, writable func(tagID int) bool) []Point {
	usedObj := map[string]bool{}
	usedName := map[string]bool{}
	usedPath := map[string]bool{}
	have := map[int]bool{}
	next := map[string]int{}
	for i := range existing {
		p := &existing[i]
		usedObj[fmt.Sprintf("%s:%d", p.BACnetType, p.BACnetInstance)] = true
		usedName[p.BACnetName] = true
		usedPath[p.OPCUAPath] = true
		have[p.TagID] = true
		if p.BACnetInstance >= next[p.BACnetType] {
			next[p.BACnetType] = p.BACnetInstance + 1
		}
	}
	var out []Point
	for i := range cands {
		c := &cands[i]
		if have[c.Tag.ID] {
			continue
		}
		w := c.Writable && writable != nil && writable(c.Tag.ID)
		typ := objectTypeFor(c, w)
		inst := next[typ]
		if inst == 0 {
			inst = 1
		}
		for usedObj[fmt.Sprintf("%s:%d", typ, inst)] {
			inst++
		}
		next[typ] = inst + 1
		usedObj[fmt.Sprintf("%s:%d", typ, inst)] = true

		path := c.Tag.Path()
		if path == "" {
			path = c.Tag.SiteName + "/" + c.Tag.Alias
		}
		name := path
		if len(name) > 240 {
			name = name[len(name)-240:]
		}
		if usedName[name] {
			name = fmt.Sprintf("%s#%d", name, c.Tag.ID)
		}
		usedName[name] = true
		if usedPath[path] {
			path = fmt.Sprintf("%s-%d", path, c.Tag.ID)
		}
		usedPath[path] = true

		p := Point{TagID: c.Tag.ID, BACnetEnabled: !strings.EqualFold(c.Tag.DataType, "STRING"), BACnetType: typ,
			BACnetInstance: inst, BACnetName: name, OPCUAEnabled: true, OPCUAPath: path, Writable: w,
			Units: c.Tag.Unit, Description: c.Description, Alias: c.Tag.Alias, DataType: c.Tag.DataType,
			ValueLabels: c.ValueLabels}
		if strings.HasPrefix(typ, "A") && c.Tag.Decimals > 0 && c.Tag.Decimals <= 6 {
			p.COVIncrement = math.Pow10(-c.Tag.Decimals)
		}
		if len(p.Description) > 255 {
			p.Description = p.Description[:255]
		}
		out = append(out, p)
	}
	return out
}
