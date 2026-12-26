package otassets

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"sort"
	"strings"
	"time"
)

// Zones and conduits (IEC 62443-3-2): a zone groups assets with the same
// security requirements and has a target security level (SL-T); a conduit
// connects two zones and says what may cross it — protocols and ports, the
// direction, the device that enforces it. Conformance compares the flows
// seen in the Zeek logs with the conduits: a flow between two zones with
// no conduit, against a conduit's direction, or with a protocol or port no
// rule of the conduit allows, is a finding.

// Layout is a zone's box on the diagram.
type Layout struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// AssessmentLink is an assessment's zone that refers to an inventory zone.
type AssessmentLink struct {
	AssessmentID     int64  `json:"assessment_id"`
	AssessmentNumber string `json:"assessment_number"`
	AssessmentTitle  string `json:"assessment_title"`
	Status           string `json:"status"`
	ZoneID           int64  `json:"zone_id"`
	ZoneName         string `json:"zone_name"`
	SLTarget         int    `json:"sl_target"`
}

// Zone is a security zone.
type Zone struct {
	ID          int64            `json:"id"`
	Name        string           `json:"name"`
	Description string           `json:"description"`
	SLTarget    int              `json:"sl_target"`
	SiteID      *int             `json:"site_id"`
	SiteName    string           `json:"site_name"`
	AreaID      *int             `json:"area_id"`
	AreaName    string           `json:"area_name"`
	Color       string           `json:"color"`
	Layout      *Layout          `json:"layout"`
	Assets      int              `json:"assets"`
	Vulns       int              `json:"vulnerabilities"`
	KEV         int              `json:"kev"`
	MaxExposure float64          `json:"max_exposure"`
	Findings    int              `json:"findings"`
	Assessments []AssessmentLink `json:"assessments"`
	CreatedBy   string           `json:"created_by"`
	CreatedAt   time.Time        `json:"created_at"`
}

// Rule is what a conduit lets through: a service (modbus, s7comm, https…),
// a port and a transport; an empty part is any.
type Rule struct {
	Service   string `json:"service"`
	Port      int    `json:"port"`
	Transport string `json:"transport"`
}

// Conduit connects two zones.
type Conduit struct {
	ID             int64     `json:"id"`
	Name           string    `json:"name"`
	ZoneA          int64     `json:"zone_a"`
	ZoneAName      string    `json:"zone_a_name"`
	ZoneB          int64     `json:"zone_b"`
	ZoneBName      string    `json:"zone_b_name"`
	Direction      string    `json:"direction"`
	Rules          []Rule    `json:"rules"`
	EnforcedBy     *int64    `json:"enforced_by_asset_id"`
	EnforcedByName string    `json:"enforced_by_name"`
	SLTarget       *int      `json:"sl_target"`
	Description    string    `json:"description"`
	Findings       int       `json:"findings"`
	CreatedAt      time.Time `json:"created_at"`
}

// Allows reports whether a rule lets a flow through.
func (r *Rule) Allows(f *Flow) bool {
	if r.Service != "" && !strings.EqualFold(r.Service, f.Service) {
		return false
	}
	if r.Port != 0 && r.Port != f.Port {
		return false
	}
	return r.Transport == "" || strings.EqualFold(r.Transport, f.Transport)
}

// Finding is a flow the conduits do not allow.
type Finding struct {
	Kind        string    `json:"kind"` // no_conduit | direction | protocol_not_allowed
	FlowID      int64     `json:"flow_id"`
	SrcIP       string    `json:"src_ip"`
	DstIP       string    `json:"dst_ip"`
	Port        int       `json:"port"`
	Transport   string    `json:"transport"`
	Service     string    `json:"service"`
	SrcAssetID  *int64    `json:"src_asset_id"`
	SrcName     string    `json:"src_name"`
	DstAssetID  *int64    `json:"dst_asset_id"`
	DstName     string    `json:"dst_name"`
	SrcZoneID   int64     `json:"src_zone_id"`
	SrcZone     string    `json:"src_zone"`
	DstZoneID   int64     `json:"dst_zone_id"`
	DstZone     string    `json:"dst_zone"`
	ConduitID   *int64    `json:"conduit_id"`
	Conduit     string    `json:"conduit"`
	Connections int64     `json:"connections"`
	LastSeen    time.Time `json:"last_seen"`
}

// Conformance checks flows against conduits. Only flows between two
// assets that are in two different zones are checked: inside a zone
// everything may talk (IEC 62443-3-2), and an address without an asset or
// an asset without a zone is not placed yet. Several conduits between the
// same zones: one that allows the flow is enough.
//
//nolint:gocyclo // the three kinds of finding
func Conformance(flows []Flow, conduits []Conduit) []Finding {
	byPair := map[[2]int64][]*Conduit{}
	for i := range conduits {
		c := &conduits[i]
		k := pair(c.ZoneA, c.ZoneB)
		byPair[k] = append(byPair[k], c)
	}
	out := []Finding{}
	for i := range flows {
		f := &flows[i]
		if f.SrcZoneID == nil || f.DstZoneID == nil || *f.SrcZoneID == *f.DstZoneID {
			continue
		}
		src, dst := *f.SrcZoneID, *f.DstZoneID
		cs := byPair[pair(src, dst)]
		finding := Finding{FlowID: f.ID, SrcIP: f.SrcIP, DstIP: f.DstIP, Port: f.Port, Transport: f.Transport, Service: f.Service,
			SrcAssetID: f.SrcAssetID, SrcName: f.SrcName, DstAssetID: f.DstAssetID, DstName: f.DstName, SrcZoneID: src, SrcZone: f.SrcZone,
			DstZoneID: dst, DstZone: f.DstZone, Connections: f.Connections, LastSeen: f.LastSeen}
		if len(cs) == 0 {
			finding.Kind = "no_conduit"
			out = append(out, finding)
			continue
		}
		allowed := false
		directionOK := false
		var near *Conduit
		for _, c := range cs {
			forward := c.ZoneA == src // the flow goes from a to b
			if c.Direction == "both" || (forward && c.Direction == "a_to_b") || (!forward && c.Direction == "b_to_a") {
				directionOK = true
				near = c
				if len(c.Rules) == 0 {
					allowed = true
					break
				}
				for ri := range c.Rules {
					if c.Rules[ri].Allows(f) {
						allowed = true
						break
					}
				}
			} else if near == nil {
				near = c
			}
			if allowed {
				break
			}
		}
		if allowed {
			continue
		}
		finding.ConduitID = &near.ID
		finding.Conduit = near.Name
		if !directionOK {
			finding.Kind = "direction"
		} else {
			finding.Kind = "protocol_not_allowed"
		}
		out = append(out, finding)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Connections > out[j].Connections })
	return out
}

func pair(a, b int64) [2]int64 {
	if a > b {
		a, b = b, a
	}
	return [2]int64{a, b}
}

// ---- exposure ----------------------------------------------------------------

// ExposureEnv is what the exposure score of an asset needs beyond the asset:
// its zone's SL-T and how its zone can be reached.
type ExposureEnv struct {
	SLT   map[int64]int
	Reach map[int64]float64
}

// Reachability factors of a zone: no conduit and no flow from another zone;
// conduits; flows from another zone the conduits do not allow.
const (
	ReachIsolated  = 0.7
	ReachConduit   = 1.0
	ReachViolation = 1.25
)

// Score is the exposure (0–100) of a vulnerability on an asset:
//
//	CVSS × 10 × C × K × Z × R, at most 100
//
// with C = 0.5 + 0.125 × (criticality − 1) (0.5 … 1), K = 1.5 for a known
// exploited vulnerability, Z = 0.85 + 0.1 × the zone's SL-T (0.95 … 1.25;
// 1 without a zone: a zone that needs more protection weighs more), R the
// zone's reachability (0.7 isolated, 1 through conduits, 1.25 with flows
// the conduits do not allow; 1 without a zone). A vulnerability without a
// CVSS score counts as 5.
func (e *ExposureEnv) Score(cvss *float64, kev bool, criticality int, zone *int64) float64 {
	base := 5.0
	if cvss != nil {
		base = *cvss
	}
	if criticality < 1 {
		criticality = 3
	}
	c := 0.5 + 0.125*float64(criticality-1)
	k := 1.0
	if kev {
		k = 1.5
	}
	z, r := 1.0, 1.0
	if zone != nil && e != nil {
		if sl, ok := e.SLT[*zone]; ok {
			z = 0.85 + 0.1*float64(sl)
		}
		if v, ok := e.Reach[*zone]; ok {
			r = v
		}
	}
	return math.Min(100, math.Round(base*10*c*k*z*r*10)/10)
}

// Asset is an asset's exposure: its highest CVSS among the vulnerabilities
// not dismissed, KEV when any of them is (0 without one).
func (e *ExposureEnv) Asset(a *Asset) float64 {
	if a.Vulns+a.Suggested == 0 {
		return 0
	}
	return e.Score(a.MaxCVSS, a.KEV, a.Criticality, a.ZoneID)
}

func (s *Store) exposureEnv(ctx context.Context, org int) (*ExposureEnv, error) {
	e := &ExposureEnv{SLT: map[int64]int{}, Reach: map[int64]float64{}}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, sl_target FROM ot_zones WHERE org_id = $1`, org)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var sl int
		if err = rows.Scan(&id, &sl); err != nil {
			_ = rows.Close()
			return nil, err
		}
		e.SLT[id] = sl
		e.Reach[id] = ReachIsolated
	}
	_ = rows.Close()
	if len(e.SLT) == 0 {
		return e, nil
	}
	conduits, err := s.Conduits(ctx, org)
	if err != nil {
		return nil, err
	}
	for iC := range conduits {
		c := &conduits[iC]
		e.Reach[c.ZoneA] = math.Max(e.Reach[c.ZoneA], ReachConduit)
		e.Reach[c.ZoneB] = math.Max(e.Reach[c.ZoneB], ReachConduit)
	}
	flows, err := s.Flows(ctx, org, FlowFilter{Limit: 20000})
	if err != nil {
		return nil, err
	}
	fList := Conformance(flows, conduits)
	for iF := range fList {
		f := &fList[iF]
		e.Reach[f.DstZoneID] = ReachViolation
	}
	return e, nil
}

// ---- store -------------------------------------------------------------------

// Zones lists the organization's zones with their figures.
func (s *Store) Zones(ctx context.Context, org int) ([]Zone, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT z.id, z.name, z.description, z.sl_target, z.site_id, COALESCE(si.name, ''), z.area_id,
		COALESCE(ar.name, ''), z.color, z.layout, z.created_by, z.created_at,
		(SELECT count(*) FROM ot_assets a WHERE a.zone_id = z.id AND a.lifecycle <> 'decommissioned')
		FROM ot_zones z LEFT JOIN sites si ON si.id = z.site_id LEFT JOIN areas ar ON ar.id = z.area_id
		WHERE z.org_id = $1 ORDER BY z.name`, org)
	if err != nil {
		return nil, err
	}
	out := []Zone{}
	idx := map[int64]int{}
	for rows.Next() {
		var z Zone
		var site, area sql.NullInt64
		var layout []byte
		if err = rows.Scan(&z.ID, &z.Name, &z.Description, &z.SLTarget, &site, &z.SiteName, &area, &z.AreaName, &z.Color, &layout,
			&z.CreatedBy, &z.CreatedAt, &z.Assets); err != nil {
			_ = rows.Close()
			return nil, err
		}
		z.SiteID, z.AreaID = nint(site), nint(area)
		var l Layout
		decodeJSON(layout, &l)
		if l.W > 0 && l.H > 0 {
			z.Layout = &l
		}
		z.Assessments = []AssessmentLink{}
		idx[z.ID] = len(out)
		out = append(out, z)
	}
	_ = rows.Close()
	if len(out) == 0 {
		return out, nil
	}
	links, err := s.assessmentLinks(ctx, org)
	if err != nil {
		return nil, err
	}
	for zid, l := range links {
		if i, ok := idx[zid]; ok {
			out[i].Assessments = l
		}
	}
	assets, _, err := s.List(ctx, org, &ListFilter{Limit: 5000})
	if err != nil {
		return nil, err
	}
	for i := range assets {
		a := &assets[i]
		if a.ZoneID == nil || a.Lifecycle == Decommissioned {
			continue
		}
		if j, ok := idx[*a.ZoneID]; ok {
			out[j].Vulns += a.Vulns + a.Suggested
			if a.KEV {
				out[j].KEV++
			}
			out[j].MaxExposure = math.Max(out[j].MaxExposure, a.Exposure)
		}
	}
	findings, err := s.Findings(ctx, org)
	if err != nil {
		return nil, err
	}
	for iF := range findings {
		f := &findings[iF]
		for _, z := range []int64{f.SrcZoneID, f.DstZoneID} {
			if j, ok := idx[z]; ok {
				out[j].Findings++
			}
		}
	}
	return out, nil
}

func (s *Store) assessmentLinks(ctx context.Context, org int) (map[int64][]AssessmentLink, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT z.zone_ref, a.id, a.number, a.title, a.status, z.id, z.name, z.sl_target
		FROM assessment_zones z JOIN assessments a ON a.id = z.assessment_id AND a.org_id = z.org_id
		WHERE z.org_id = $1 AND z.zone_ref IS NOT NULL ORDER BY a.created_at DESC, z.position`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int64][]AssessmentLink{}
	for rows.Next() {
		var ref int64
		var l AssessmentLink
		if err := rows.Scan(&ref, &l.AssessmentID, &l.AssessmentNumber, &l.AssessmentTitle, &l.Status, &l.ZoneID, &l.ZoneName, &l.SLTarget); err != nil {
			return nil, err
		}
		out[ref] = append(out[ref], l)
	}
	return out, rows.Err()
}

// ZoneInput creates or changes a zone.
type ZoneInput struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	SLTarget    *int    `json:"sl_target"`
	SiteID      *int    `json:"site_id"`
	AreaID      *int    `json:"area_id"`
	Color       *string `json:"color"`
	Layout      *Layout `json:"layout"`
}

// SaveZone creates (id 0) or changes a zone.
//
//nolint:gocyclo // one block per field
func (s *Store) SaveZone(ctx context.Context, org int, id int64, in *ZoneInput, a *Actor) (*Zone, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if n == "" || len(n) > 120 {
			return nil, invalid("name: 1 to 120 characters")
		}
		in.Name = &n
	}
	if in.SLTarget != nil && (*in.SLTarget < 1 || *in.SLTarget > 4) {
		return nil, invalid("sl_target: 1 to 4")
	}
	if in.SiteID != nil && *in.SiteID > 0 {
		var ok bool
		if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sites WHERE id = $1 AND org_id = $2)`, *in.SiteID, org).Scan(&ok); err != nil {
			return nil, err
		}
		if !ok {
			return nil, invalid("site %d is not of this organization", *in.SiteID)
		}
	}
	if in.AreaID != nil && *in.AreaID > 0 {
		var ok bool
		if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM areas a JOIN sites s ON s.id = a.site_id WHERE a.id = $1 AND s.org_id = $2)`,
			*in.AreaID, org).Scan(&ok); err != nil {
			return nil, err
		}
		if !ok {
			return nil, invalid("area %d is not of this organization", *in.AreaID)
		}
	}
	zeroNil := func(p *int) interface{} {
		if p == nil || *p == 0 {
			return nil
		}
		return *p
	}
	var layout interface{}
	if in.Layout != nil {
		layout = encodeJSON(in.Layout)
	}
	if id == 0 {
		if in.Name == nil {
			return nil, invalid("name required")
		}
		sl := 2
		if in.SLTarget != nil {
			sl = *in.SLTarget
		}
		desc, color := "", ""
		if in.Description != nil {
			desc = *in.Description
		}
		if in.Color != nil {
			color = *in.Color
		}
		if layout == nil {
			layout = []byte("{}")
		}
		if err := s.DB.QueryRowContext(ctx, `INSERT INTO ot_zones (org_id, name, description, sl_target, site_id, area_id, color, layout, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`, org, *in.Name, desc, sl, zeroNil(in.SiteID), zeroNil(in.AreaID), color,
			layout, a.Username).Scan(&id); err != nil {
			if strings.Contains(err.Error(), "duplicate key") {
				return nil, invalid("a zone with this name exists")
			}
			return nil, err
		}
	} else {
		sets := []string{}
		args := []interface{}{id, org}
		add := func(col string, v interface{}) {
			args = append(args, v)
			sets = append(sets, col+" = $"+itoa(len(args)))
		}
		if in.Name != nil {
			add("name", *in.Name)
		}
		if in.Description != nil {
			add("description", *in.Description)
		}
		if in.SLTarget != nil {
			add("sl_target", *in.SLTarget)
		}
		if in.SiteID != nil {
			add("site_id", zeroNil(in.SiteID))
		}
		if in.AreaID != nil {
			add("area_id", zeroNil(in.AreaID))
		}
		if in.Color != nil {
			add("color", *in.Color)
		}
		if layout != nil {
			add("layout", layout)
		}
		if len(sets) > 0 {
			res, err := s.DB.ExecContext(ctx, `UPDATE ot_zones SET `+strings.Join(sets, ", ")+`, updated_at = NOW() WHERE id = $1 AND org_id = $2`, args...)
			if err != nil {
				if strings.Contains(err.Error(), "duplicate key") {
					return nil, invalid("a zone with this name exists")
				}
				return nil, err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return nil, ErrNotFound
			}
		}
	}
	return s.Zone(ctx, org, id)
}

func itoa(n int) string {
	const digits = "0123456789"
	if n < 10 {
		return digits[n : n+1]
	}
	return itoa(n/10) + digits[n%10:n%10+1]
}

// Zone answers one zone.
func (s *Store) Zone(ctx context.Context, org int, id int64) (*Zone, error) {
	list, err := s.Zones(ctx, org)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i], nil
		}
	}
	return nil, ErrNotFound
}

// DeleteZone removes a zone: its assets have no zone any more, its
// conduits go, the assessments in progress that referred to it keep their
// own zone without the reference (a signed-off one keeps it as it was).
func (s *Store) DeleteZone(ctx context.Context, org int, id int64, a *Actor) error {
	if !a.Writer {
		return ErrForbidden
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `UPDATE assessment_zones z SET zone_ref = NULL FROM assessments a
		WHERE a.id = z.assessment_id AND a.status <> 'frozen' AND z.zone_ref = $1 AND z.org_id = $2`, id, org); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM ot_zones WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// SaveLayout keeps the boxes of the diagram.
func (s *Store) SaveLayout(ctx context.Context, org int, boxes map[int64]Layout, a *Actor) error {
	if !a.Writer {
		return ErrForbidden
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for id, l := range boxes {
		if l.W <= 0 || l.H <= 0 || l.W > 10000 || l.H > 10000 {
			return invalid("zone %d: a box of positive size", id)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE ot_zones SET layout = $3 WHERE id = $1 AND org_id = $2`, id, org, encodeJSON(l)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MoveAssets puts assets in a zone (0: out of any zone).
func (s *Store) MoveAssets(ctx context.Context, org int, ids []int64, zone int64, a *Actor) (int, error) {
	if !a.Writer {
		return 0, ErrForbidden
	}
	if zone > 0 {
		var ok bool
		if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM ot_zones WHERE id = $1 AND org_id = $2)`, zone, org).Scan(&ok); err != nil {
			return 0, err
		}
		if !ok {
			return 0, invalid("zone %d is not a zone of this organization", zone)
		}
	}
	var z interface{}
	if zone > 0 {
		z = zone
	}
	// A zone a person gave is theirs: a file's zone does not move the asset back.
	res, err := s.DB.ExecContext(ctx, `UPDATE ot_assets SET zone_id = $3, updated_at = NOW(), pending = pending - 'zone',
		locked = CASE WHEN locked ? 'zone' THEN locked ELSE locked || '["zone"]'::jsonb END,
		field_sources = field_sources || jsonb_build_object('zone', jsonb_build_object('source', 'manual', 'confidence', 100, 'at', NOW()))
		WHERE org_id = $1 AND id = ANY($2::bigint[])`, org, int64Array(ids), z)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// Conduits lists the organization's conduits.
func (s *Store) Conduits(ctx context.Context, org int) ([]Conduit, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT c.id, c.name, c.zone_a, za.name, c.zone_b, zb.name, c.direction, c.rules, c.enforced_by_asset_id,
		COALESCE(e.name, ''), c.sl_target, c.description, c.created_at
		FROM ot_conduits c JOIN ot_zones za ON za.id = c.zone_a JOIN ot_zones zb ON zb.id = c.zone_b
		LEFT JOIN ot_assets e ON e.id = c.enforced_by_asset_id WHERE c.org_id = $1 ORDER BY za.name, zb.name, c.id`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Conduit{}
	for rows.Next() {
		var c Conduit
		var rules []byte
		var enf, sl sql.NullInt64
		if err := rows.Scan(&c.ID, &c.Name, &c.ZoneA, &c.ZoneAName, &c.ZoneB, &c.ZoneBName, &c.Direction, &rules, &enf, &c.EnforcedByName, &sl,
			&c.Description, &c.CreatedAt); err != nil {
			return nil, err
		}
		decodeJSON(rules, &c.Rules)
		if c.Rules == nil {
			c.Rules = []Rule{}
		}
		c.EnforcedBy = n64(enf)
		c.SLTarget = nint(sl)
		out = append(out, c)
	}
	return out, rows.Err()
}

// ConduitInput creates or changes a conduit.
type ConduitInput struct {
	Name        *string `json:"name"`
	ZoneA       *int64  `json:"zone_a"`
	ZoneB       *int64  `json:"zone_b"`
	Direction   *string `json:"direction"`
	Rules       *[]Rule `json:"rules"`
	EnforcedBy  *int64  `json:"enforced_by_asset_id"`
	SLTarget    *int    `json:"sl_target"`
	Description *string `json:"description"`
}

// SaveConduit creates (id 0) or changes a conduit.
//
//nolint:gocyclo // one block per field
func (s *Store) SaveConduit(ctx context.Context, org int, id int64, in *ConduitInput, a *Actor) (*Conduit, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	var cur Conduit
	if id > 0 {
		list, err := s.Conduits(ctx, org)
		if err != nil {
			return nil, err
		}
		found := false
		for i := range list {
			if list[i].ID == id {
				cur, found = list[i], true
			}
		}
		if !found {
			return nil, ErrNotFound
		}
	} else {
		cur = Conduit{Direction: "both", Rules: []Rule{}}
	}
	if in.Name != nil {
		cur.Name = strings.TrimSpace(*in.Name)
	}
	if in.ZoneA != nil {
		cur.ZoneA = *in.ZoneA
	}
	if in.ZoneB != nil {
		cur.ZoneB = *in.ZoneB
	}
	if cur.ZoneA == 0 || cur.ZoneB == 0 || cur.ZoneA == cur.ZoneB {
		return nil, invalid("a conduit connects two different zones (zone_a, zone_b)")
	}
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM ot_zones WHERE org_id = $1 AND id IN ($2, $3)`, org, cur.ZoneA, cur.ZoneB).Scan(&n); err != nil {
		return nil, err
	}
	if n != 2 {
		return nil, invalid("both zones must be zones of this organization")
	}
	if in.Direction != nil {
		switch *in.Direction {
		case "a_to_b", "b_to_a", "both":
			cur.Direction = *in.Direction
		default:
			return nil, invalid("direction: a_to_b, b_to_a or both")
		}
	}
	if in.Rules != nil {
		cur.Rules = []Rule{}
		for _, r := range *in.Rules {
			r.Service = strings.ToLower(strings.TrimSpace(r.Service))
			r.Transport = strings.ToLower(strings.TrimSpace(r.Transport))
			if r.Port < 0 || r.Port > 65535 || (r.Transport != "" && r.Transport != "tcp" && r.Transport != "udp") {
				return nil, invalid("rules: port 0-65535 (0 any), transport tcp, udp or empty")
			}
			if r.Service == "" && r.Port == 0 && r.Transport == "" {
				continue
			}
			cur.Rules = append(cur.Rules, r)
		}
	}
	if in.EnforcedBy != nil {
		if *in.EnforcedBy == 0 {
			cur.EnforcedBy = nil
		} else {
			var ok bool
			if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM ot_assets WHERE id = $1 AND org_id = $2)`, *in.EnforcedBy, org).Scan(&ok); err != nil {
				return nil, err
			}
			if !ok {
				return nil, invalid("asset %d is not of this organization", *in.EnforcedBy)
			}
			v := *in.EnforcedBy
			cur.EnforcedBy = &v
		}
	}
	if in.SLTarget != nil {
		switch v := *in.SLTarget; {
		case v == 0:
			cur.SLTarget = nil
		case v < 1 || v > 4:
			return nil, invalid("sl_target: 1 to 4")
		default:
			cur.SLTarget = &v
		}
	}
	if in.Description != nil {
		cur.Description = *in.Description
	}
	if id == 0 {
		if err := s.DB.QueryRowContext(ctx, `INSERT INTO ot_conduits (org_id, name, zone_a, zone_b, direction, rules, enforced_by_asset_id, sl_target,
			description, created_by) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`, org, cur.Name, cur.ZoneA, cur.ZoneB,
			cur.Direction, encodeJSON(cur.Rules), cur.EnforcedBy, cur.SLTarget, cur.Description, a.Username).Scan(&id); err != nil {
			return nil, err
		}
	} else if _, err := s.DB.ExecContext(ctx, `UPDATE ot_conduits SET name = $3, zone_a = $4, zone_b = $5, direction = $6, rules = $7,
		enforced_by_asset_id = $8, sl_target = $9, description = $10, updated_at = NOW() WHERE id = $1 AND org_id = $2`, id, org, cur.Name,
		cur.ZoneA, cur.ZoneB, cur.Direction, encodeJSON(cur.Rules), cur.EnforcedBy, cur.SLTarget, cur.Description); err != nil {
		return nil, err
	}
	list, err := s.Conduits(ctx, org)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i], nil
		}
	}
	return nil, ErrNotFound
}

// DeleteConduit removes a conduit.
func (s *Store) DeleteConduit(ctx context.Context, org int, id int64, a *Actor) error {
	if !a.Writer {
		return ErrForbidden
	}
	res, err := s.DB.ExecContext(ctx, `DELETE FROM ot_conduits WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Findings checks the organization's flows against its conduits.
func (s *Store) Findings(ctx context.Context, org int) ([]Finding, error) {
	conduits, err := s.Conduits(ctx, org)
	if err != nil {
		return nil, err
	}
	flows, err := s.Flows(ctx, org, FlowFilter{Limit: 20000})
	if err != nil {
		return nil, err
	}
	return Conformance(flows, conduits), nil
}

// DiagramAsset is an asset as the diagram draws it.
type DiagramAsset struct {
	ID       int64   `json:"id"`
	SiteID   *int    `json:"site_id"`
	AreaID   *int    `json:"area_id"`
	Name     string  `json:"name"`
	Role     string  `json:"role"`
	IP       string  `json:"ip"`
	ZoneID   *int64  `json:"zone_id"`
	Vulns    int     `json:"vulnerabilities"`
	KEV      bool    `json:"kev"`
	Exposure float64 `json:"exposure"`
}

// DiagramEdge is the findings between two zones, by kind.
type DiagramEdge struct {
	SrcZoneID int64          `json:"src_zone_id"`
	DstZoneID int64          `json:"dst_zone_id"`
	Kinds     map[string]int `json:"kinds"`
	Services  []string       `json:"services"`
	Count     int            `json:"count"`
}

// Diagram is what the zone and conduit diagram draws.
type Diagram struct {
	Zones    []Zone         `json:"zones"`
	Conduits []Conduit      `json:"conduits"`
	Assets   []DiagramAsset `json:"assets"`
	Findings []DiagramEdge  `json:"findings"`
}

// Diagram answers the zones, conduits, assets in service or spare, and the
// findings grouped by the pair of zones they cross.
func (s *Store) Diagram(ctx context.Context, org int) (*Diagram, error) {
	zones, err := s.Zones(ctx, org)
	if err != nil {
		return nil, err
	}
	conduits, err := s.Conduits(ctx, org)
	if err != nil {
		return nil, err
	}
	assets, _, err := s.List(ctx, org, &ListFilter{Limit: 5000})
	if err != nil {
		return nil, err
	}
	d := &Diagram{Zones: zones, Conduits: conduits, Assets: []DiagramAsset{}, Findings: []DiagramEdge{}}
	for i := range assets {
		a := &assets[i]
		if a.Lifecycle == Decommissioned {
			continue
		}
		d.Assets = append(d.Assets, DiagramAsset{ID: a.ID, SiteID: a.SiteID, AreaID: a.AreaID, Name: a.Name, Role: a.Role, IP: a.IP, ZoneID: a.ZoneID, Vulns: a.Vulns + a.Suggested,
			KEV: a.KEV, Exposure: a.Exposure})
	}
	findings, err := s.Findings(ctx, org)
	if err != nil {
		return nil, err
	}
	edges := map[[2]int64]*DiagramEdge{}
	var order [][2]int64
	for iF := range findings {
		f := &findings[iF]
		k := [2]int64{f.SrcZoneID, f.DstZoneID}
		e := edges[k]
		if e == nil {
			e = &DiagramEdge{SrcZoneID: f.SrcZoneID, DstZoneID: f.DstZoneID, Kinds: map[string]int{}, Services: []string{}}
			edges[k] = e
			order = append(order, k)
		}
		e.Kinds[f.Kind]++
		e.Count++
		svc := f.Service
		if svc == "" {
			svc = f.Transport + "/" + itoa(f.Port)
		}
		if !contains(e.Services, svc) {
			e.Services = append(e.Services, svc)
		}
		for iC := range conduits {
			c := &conduits[iC]
			if f.ConduitID != nil && c.ID == *f.ConduitID {
				for ci := range d.Conduits {
					if d.Conduits[ci].ID == c.ID {
						d.Conduits[ci].Findings++
					}
				}
			}
		}
	}
	for _, k := range order {
		d.Findings = append(d.Findings, *edges[k])
	}
	return d, nil
}

// LinkAssessmentZone makes an assessment's zone refer to an inventory zone
// (0: no reference). The assessment must not be signed off.
func (s *Store) LinkAssessmentZone(ctx context.Context, org int, assessmentZone, zone int64, a *Actor) error {
	if !a.Writer {
		return ErrForbidden
	}
	var ref interface{}
	if zone > 0 {
		if _, err := s.Zone(ctx, org, zone); err != nil {
			return err
		}
		ref = zone
	}
	return s.updateAssessmentZone(ctx, org, assessmentZone, `zone_ref = $3`, ref)
}

func (s *Store) updateAssessmentZone(ctx context.Context, org int, assessmentZone int64, set string, v interface{}) error {
	var status string
	err := s.DB.QueryRowContext(ctx, `SELECT a.status FROM assessment_zones z JOIN assessments a ON a.id = z.assessment_id
		WHERE z.id = $1 AND z.org_id = $2`, assessmentZone, org).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if status == "frozen" {
		return invalid("the assessment is signed off: its zones do not change")
	}
	_, err = s.DB.ExecContext(ctx, `UPDATE assessment_zones SET `+set+` WHERE id = $1 AND org_id = $2`, assessmentZone, org, v)
	return err
}

// SyncSL copies a target security level between an inventory zone and an
// assessment's zone that refers to it, in the direction asked:
// "to_assessment" (the inventory's SL-T into the assessment, not when it
// is signed off) or "from_assessment" (the assessment's into the
// inventory's zone). Nothing is copied unless asked.
func (s *Store) SyncSL(ctx context.Context, org int, zone, assessmentZone int64, direction string, a *Actor) (*Zone, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	z, err := s.Zone(ctx, org, zone)
	if err != nil {
		return nil, err
	}
	var link *AssessmentLink
	for i := range z.Assessments {
		if z.Assessments[i].ZoneID == assessmentZone {
			link = &z.Assessments[i]
		}
	}
	if link == nil {
		return nil, invalid("the assessment's zone %d does not refer to this zone", assessmentZone)
	}
	switch direction {
	case "to_assessment":
		if err := s.updateAssessmentZone(ctx, org, assessmentZone, `sl_target = $3`, z.SLTarget); err != nil {
			return nil, err
		}
	case "from_assessment":
		sl := link.SLTarget
		if _, err := s.SaveZone(ctx, org, zone, &ZoneInput{SLTarget: &sl}, a); err != nil {
			return nil, err
		}
	default:
		return nil, invalid("direction: to_assessment or from_assessment")
	}
	return s.Zone(ctx, org, zone)
}
