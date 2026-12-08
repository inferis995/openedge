package otassets

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/assessment"
	"github.com/ralph/industrial-edge-middleware/internal/customfields"
)

// EntityAsset is the custom fields entity of the OT assets.
const EntityAsset = "ot_asset"

func init() {
	customfields.Register(&customfields.Entity{Key: EntityAsset, Table: "ot_assets", Module: "ot_assets", LabelColumn: "name",
		TimeColumn: "created_at", Path: "/ot/assets",
		Name: customfields.Name{It: "Asset OT", En: "OT assets"},
		Description: customfields.Name{It: "L'inventario degli asset OT: scheda dell'asset, elenco, import CSV.",
			En: "The OT asset inventory: the asset's card, the list, the CSV import."}})
}

// Actor is who calls: Writer for an administrator or an assessor of the
// organization (assessment.Store.Access decides it).
type Actor struct {
	UserID   int
	Username string
	Name     string
	Role     string
	Writer   bool
}

// Store holds the inventory, the vulnerabilities and the zones.
type Store struct {
	DB *sql.DB
	// CF is the custom fields service (customfields.For when nil).
	CF *customfields.Service
	// Now is the clock (tests).
	Now func() time.Time
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Store) fields() *customfields.Service {
	if s.CF == nil {
		s.CF = customfields.For(s.DB)
	}
	return s.CF
}

type scanner interface{ Scan(...interface{}) error }

const assetCols = `x.id, x.name, x.vendor, x.model, x.product_family, x.order_number, x.firmware_version, x.hardware_version, x.serial, x.cpe,
	x.ip, x.mac, x.hostname, x.protocols, x.ports, x.role, x.criticality, x.site_id, COALESCE(si.name, ''), x.area_id, COALESCE(ar.name, ''),
	x.line, x.owner_id, x.owner_name, x.zone_id, COALESCE(z.name, ''), x.lifecycle, to_char(x.end_of_support, 'YYYY-MM-DD'), x.notes,
	x.gateway_id, COALESCE(g.name, ''), x.device_key, x.cmms_asset_id, COALESCE(ca.name, ''), x.machine_id, COALESCE(m.name, ''),
	x.field_sources, x.locked, x.pending, x.custom, x.confidence, x.first_seen, x.last_seen, x.created_by, x.created_at, x.updated_at,
	COALESCE((SELECT json_agg(DISTINCT so.source) FROM ot_asset_sources so WHERE so.asset_id = x.id), '[]'),
	COALESCE(vs.confirmed, 0), COALESCE(vs.suggested, 0), COALESCE(vs.kev, FALSE), vs.max_cvss`

const assetFrom = ` FROM ot_assets x
	LEFT JOIN sites si ON si.id = x.site_id AND si.org_id = x.org_id
	LEFT JOIN areas ar ON ar.id = x.area_id
	LEFT JOIN ot_zones z ON z.id = x.zone_id AND z.org_id = x.org_id
	LEFT JOIN gateways g ON g.id = x.gateway_id
	LEFT JOIN cmms_assets ca ON ca.id = x.cmms_asset_id AND ca.org_id = x.org_id
	LEFT JOIN assets m ON m.id = x.machine_id AND m.org_id = x.org_id
	LEFT JOIN LATERAL (SELECT count(*) FILTER (WHERE vm.status = 'confirmed') AS confirmed,
		count(*) FILTER (WHERE vm.status = 'suggested') AS suggested,
		bool_or(v.kev OR k.cve IS NOT NULL) AS kev, max(COALESCE(v.cvss4, v.cvss3)) AS max_cvss
		FROM ot_vuln_matches vm JOIN ot_advisory_vulns v ON v.id = vm.vuln_id
		LEFT JOIN ot_kev k ON k.org_id = vm.org_id AND k.cve = v.cve
		WHERE vm.asset_id = x.id AND vm.status <> 'dismissed') vs ON TRUE `

func scanAsset(r scanner) (*Asset, error) {
	var a Asset
	var protocols, ports, fs, locked, pending, custom, sources []byte
	var site, area, owner, gw, cmms, machine sql.NullInt64
	var zone sql.NullInt64
	var eos sql.NullString
	var maxCVSS sql.NullFloat64
	if err := r.Scan(&a.ID, &a.Name, &a.Vendor, &a.Model, &a.ProductFamily, &a.OrderNumber, &a.FirmwareVersion, &a.HardwareVersion,
		&a.Serial, &a.CPE, &a.IP, &a.MAC, &a.Hostname, &protocols, &ports, &a.Role, &a.Criticality, &site, &a.SiteName, &area,
		&a.AreaName, &a.Line, &owner, &a.OwnerName, &zone, &a.ZoneName, &a.Lifecycle, &eos, &a.Notes, &gw, &a.GatewayName,
		&a.DeviceKey, &cmms, &a.CMMSAssetName, &machine, &a.MachineName, &fs, &locked, &pending, &custom, &a.Confidence,
		&a.FirstSeen, &a.LastSeen, &a.CreatedBy, &a.CreatedAt, &a.UpdatedAt, &sources, &a.Vulns, &a.Suggested, &a.KEV, &maxCVSS); err != nil {
		return nil, err
	}
	a.SiteID, a.AreaID, a.OwnerID, a.GatewayID, a.CMMSAssetID, a.MachineID = nint(site), nint(area), nint(owner), nint(gw), nint(cmms), nint(machine)
	if zone.Valid {
		a.ZoneID = &zone.Int64
	}
	if eos.Valid {
		a.EndOfSupport = &eos.String
	}
	if maxCVSS.Valid {
		a.MaxCVSS = &maxCVSS.Float64
	}
	decodeJSON(protocols, &a.Protocols)
	decodeJSON(ports, &a.Ports)
	decodeJSON(fs, &a.FieldSources)
	decodeJSON(locked, &a.Locked)
	decodeJSON(pending, &a.Pending)
	decodeJSON(sources, &a.SourceNames)
	a.Custom = customfields.Decode(custom)
	a.fill()
	return &a, nil
}

func (a *Asset) fill() {
	if a.Protocols == nil {
		a.Protocols = []string{}
	}
	if a.Ports == nil {
		a.Ports = []Port{}
	}
	if a.FieldSources == nil {
		a.FieldSources = map[string]FieldSource{}
	}
	if a.Locked == nil {
		a.Locked = []string{}
	}
	if a.Pending == nil {
		a.Pending = map[string][]Pending{}
	}
	if a.Custom == nil {
		a.Custom = map[string]interface{}{}
	}
	if a.SourceNames == nil {
		a.SourceNames = []string{}
	}
}

func nint(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	n := int(v.Int64)
	return &n
}

func decodeJSON(raw []byte, v interface{}) {
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, v)
	}
}

func encodeJSON(v interface{}) []byte {
	b, _ := json.Marshal(v)
	return b
}

// ListFilter narrows the inventory.
type ListFilter struct {
	Q           string
	Role        string
	ZoneID      int64
	NoZone      bool
	Lifecycle   string
	Source      string
	SiteID      int
	MinCritical int
	Vulnerable  bool
	Pending     bool
	Limit       int
	Offset      int
}

// List answers the organization's assets and how many there are in all.
func (s *Store) List(ctx context.Context, org int, f *ListFilter) ([]Asset, int, error) {
	where := ` WHERE x.org_id = $1
		AND ($2 = '' OR x.name ILIKE '%' || $2 || '%' OR x.ip ILIKE $2 || '%' OR x.mac ILIKE '%' || $2 || '%' OR x.vendor ILIKE '%' || $2 || '%'
			OR x.model ILIKE '%' || $2 || '%' OR x.serial ILIKE '%' || $2 || '%' OR x.hostname ILIKE '%' || $2 || '%' OR x.order_number ILIKE '%' || $2 || '%')
		AND ($3 = '' OR x.role = $3) AND ($4 = 0 OR x.zone_id = $4) AND (NOT $5 OR x.zone_id IS NULL)
		AND ($6 = '' OR x.lifecycle = $6) AND ($7 = '' OR EXISTS (SELECT 1 FROM ot_asset_sources so WHERE so.asset_id = x.id AND so.source = $7))
		AND ($8 = 0 OR x.site_id = $8) AND x.criticality >= $9
		AND (NOT $10 OR EXISTS (SELECT 1 FROM ot_vuln_matches vm WHERE vm.asset_id = x.id AND vm.status <> 'dismissed'))
		AND (NOT $11 OR x.pending <> '{}'::jsonb)`
	args := []interface{}{org, strings.TrimSpace(f.Q), f.Role, f.ZoneID, f.NoZone, f.Lifecycle, f.Source, f.SiteID, f.MinCritical, f.Vulnerable, f.Pending}
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM ot_assets x`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := f.Limit
	if limit <= 0 || limit > 5000 {
		limit = 500
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+assetCols+assetFrom+where+` ORDER BY x.lifecycle = 'decommissioned', x.criticality DESC, x.name, x.id
		LIMIT `+strconv.Itoa(limit)+` OFFSET `+strconv.Itoa(max(f.Offset, 0)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	out := []Asset{}
	for rows.Next() {
		a, serr := scanAsset(rows)
		if serr != nil {
			return nil, 0, serr
		}
		out = append(out, *a)
	}
	if err = rows.Err(); err != nil {
		return nil, 0, err
	}
	ex, err := s.exposureEnv(ctx, org)
	if err != nil {
		return nil, 0, err
	}
	for i := range out {
		out[i].Exposure = ex.Asset(&out[i])
	}
	return out, total, nil
}

// Get answers one asset.
func (s *Store) Get(ctx context.Context, org int, id int64) (*Asset, error) {
	a, err := scanAsset(s.DB.QueryRowContext(ctx, `SELECT `+assetCols+assetFrom+` WHERE x.id = $1 AND x.org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	ex, err := s.exposureEnv(ctx, org)
	if err != nil {
		return nil, err
	}
	a.Exposure = ex.Asset(a)
	return a, nil
}

// SourceRecord is one source's view of an asset.
type SourceRecord struct {
	Source     string                 `json:"source"`
	SourceRef  string                 `json:"source_ref"`
	Confidence int                    `json:"confidence"`
	Data       map[string]interface{} `json:"data"`
	FirstSeen  time.Time              `json:"first_seen"`
	LastSeen   time.Time              `json:"last_seen"`
}

// Sources lists what each source saw of an asset, latest first.
func (s *Store) Sources(ctx context.Context, org int, id int64) ([]SourceRecord, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT source, source_ref, confidence, data, first_seen, last_seen FROM ot_asset_sources
		WHERE asset_id = $1 AND org_id = $2 ORDER BY last_seen DESC`, id, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []SourceRecord{}
	for rows.Next() {
		var r SourceRecord
		var data []byte
		if err := rows.Scan(&r.Source, &r.SourceRef, &r.Confidence, &data, &r.FirstSeen, &r.LastSeen); err != nil {
			return nil, err
		}
		decodeJSON(data, &r.Data)
		out = append(out, r)
	}
	return out, rows.Err()
}

// AssetInput creates or changes an asset by hand. Nil fields are left as
// they are; a mergeable field given here is locked (discovery will not
// change it).
type AssetInput struct {
	Name            *string                `json:"name"`
	Vendor          *string                `json:"vendor"`
	Model           *string                `json:"model"`
	ProductFamily   *string                `json:"product_family"`
	OrderNumber     *string                `json:"order_number"`
	FirmwareVersion *string                `json:"firmware_version"`
	HardwareVersion *string                `json:"hardware_version"`
	Serial          *string                `json:"serial"`
	CPE             *string                `json:"cpe"`
	IP              *string                `json:"ip"`
	MAC             *string                `json:"mac"`
	Hostname        *string                `json:"hostname"`
	Role            *string                `json:"role"`
	Line            *string                `json:"line"`
	Protocols       *[]string              `json:"protocols"`
	Ports           *[]Port                `json:"ports"`
	Criticality     *int                   `json:"criticality"`
	SiteID          *int                   `json:"site_id"`
	AreaID          *int                   `json:"area_id"`
	OwnerID         *int                   `json:"owner_id"`
	ZoneID          *int64                 `json:"zone_id"`
	Lifecycle       *string                `json:"lifecycle"`
	EndOfSupport    *string                `json:"end_of_support"`
	Notes           *string                `json:"notes"`
	CMMSAssetID     *int                   `json:"cmms_asset_id"`
	MachineID       *int                   `json:"machine_id"`
	GatewayID       *int                   `json:"gateway_id"`
	Custom          map[string]interface{} `json:"custom"`
}

func (in *AssetInput) mergeFields() map[string]*string {
	return map[string]*string{"name": in.Name, "vendor": in.Vendor, "model": in.Model, "product_family": in.ProductFamily,
		"order_number": in.OrderNumber, "firmware_version": in.FirmwareVersion, "hardware_version": in.HardwareVersion,
		"serial": in.Serial, "cpe": in.CPE, "ip": in.IP, "mac": in.MAC, "hostname": in.Hostname, "role": in.Role, "line": in.Line}
}

// apply writes the input on the asset (checked against the organization).
//
//nolint:gocyclo // one block per field
func (s *Store) apply(ctx context.Context, org int, a *Asset, in *AssetInput, by string) error {
	now := s.now()
	for f, p := range in.mergeFields() {
		if p == nil {
			continue
		}
		v := strings.TrimSpace(*p)
		switch f {
		case "ip":
			if v != "" {
				if v = NormalizeIP(v); v == "" {
					return invalid("ip: not an IP address")
				}
			}
		case "mac":
			if v != "" {
				if v = NormalizeMAC(v); v == "" {
					return invalid("mac: not a MAC address")
				}
			}
		case "role":
			if v == "" {
				v = "unknown"
			} else if v = NormalizeRole(v); v == "" {
				return invalid("role: one of %s", strings.Join(Roles, ", "))
			}
		case "name":
			if v == "" || len(v) > 200 {
				return invalid("name: 1 to 200 characters")
			}
		}
		if len(v) > 500 {
			return invalid("%s: at most 500 characters", f)
		}
		a.Set(f, v)
		a.Lock(f)
		a.FieldSources[f] = FieldSource{Source: SourceManual, Confidence: Confidence[SourceManual], At: now}
		dropPending(a, f, "")
	}
	if in.Protocols != nil {
		a.Protocols = []string{}
		for _, p := range *in.Protocols {
			if p = strings.ToLower(strings.TrimSpace(p)); p != "" && !contains(a.Protocols, p) {
				a.Protocols = append(a.Protocols, p)
			}
		}
	}
	if in.Ports != nil {
		a.Ports = []Port{}
		for _, p := range *in.Ports {
			if p.Transport == "" {
				p.Transport = "tcp"
			}
			if p.Port <= 0 || p.Port > 65535 || (p.Transport != "tcp" && p.Transport != "udp") {
				return invalid("ports: 1-65535, tcp or udp")
			}
			if !hasPort(a.Ports, p) {
				a.Ports = append(a.Ports, p)
			}
		}
	}
	if in.Criticality != nil {
		if *in.Criticality < 1 || *in.Criticality > 5 {
			return invalid("criticality: 1 to 5")
		}
		a.Criticality = *in.Criticality
		a.mine("criticality", now)
	}
	if in.Lifecycle != nil {
		switch *in.Lifecycle {
		case InService, Spare, Decommissioned:
			a.Lifecycle = *in.Lifecycle
		default:
			return invalid("lifecycle: in_service, spare or decommissioned")
		}
		a.mine("lifecycle", now)
	}
	if in.EndOfSupport != nil {
		if *in.EndOfSupport == "" {
			a.EndOfSupport = nil
		} else {
			d, ok := ParseDate(*in.EndOfSupport)
			if !ok {
				return invalid("end_of_support: YYYY-MM-DD")
			}
			a.EndOfSupport = &d
		}
		a.mine("end_of_support", now)
	}
	if in.Notes != nil {
		a.Notes = *in.Notes
		a.mine("notes", now)
	}
	ref := func(what string, id *int, q string) (*int, error) {
		if id == nil || *id == 0 {
			return nil, nil
		}
		var ok bool
		if err := s.DB.QueryRowContext(ctx, q, *id, org).Scan(&ok); err != nil {
			return nil, err
		}
		if !ok {
			return nil, invalid("%s %d is not of this organization", what, *id)
		}
		v := *id
		return &v, nil
	}
	var err error
	if in.SiteID != nil {
		if a.SiteID, err = ref("site", in.SiteID, `SELECT EXISTS (SELECT 1 FROM sites WHERE id = $1 AND org_id = $2)`); err != nil {
			return err
		}
	}
	if in.AreaID != nil {
		if a.AreaID, err = ref("area", in.AreaID, `SELECT EXISTS (SELECT 1 FROM areas a JOIN sites s ON s.id = a.site_id WHERE a.id = $1 AND s.org_id = $2)`); err != nil {
			return err
		}
	}
	if in.GatewayID != nil {
		if a.GatewayID, err = ref("gateway", in.GatewayID, `SELECT EXISTS (SELECT 1 FROM gateways g JOIN areas a ON a.id = g.area_id
			JOIN sites s ON s.id = a.site_id WHERE g.id = $1 AND s.org_id = $2)`); err != nil {
			return err
		}
		if a.GatewayID == nil {
			a.DeviceKey = ""
		}
	}
	if in.CMMSAssetID != nil {
		if a.CMMSAssetID, err = ref("maintenance asset", in.CMMSAssetID, `SELECT EXISTS (SELECT 1 FROM cmms_assets WHERE id = $1 AND org_id = $2)`); err != nil {
			return err
		}
	}
	if in.MachineID != nil {
		if a.MachineID, err = ref("machine", in.MachineID, `SELECT EXISTS (SELECT 1 FROM assets WHERE id = $1 AND org_id = $2)`); err != nil {
			return err
		}
	}
	if in.OwnerID != nil {
		if *in.OwnerID == 0 {
			a.OwnerID, a.OwnerName = nil, ""
		} else {
			var name string
			err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(full_name, ''), username) FROM users WHERE id = $1
				AND (org_id = $2 OR id IN (SELECT user_id FROM assessment_assignments WHERE org_id = $2))`, *in.OwnerID, org).Scan(&name)
			if errors.Is(err, sql.ErrNoRows) {
				return invalid("user %d is not a user of this organization", *in.OwnerID)
			}
			if err != nil {
				return err
			}
			v := *in.OwnerID
			a.OwnerID, a.OwnerName = &v, name
		}
	}
	if in.ZoneID != nil {
		if *in.ZoneID == 0 {
			a.ZoneID = nil
		} else {
			var ok bool
			if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM ot_zones WHERE id = $1 AND org_id = $2)`, *in.ZoneID, org).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return invalid("zone %d is not a zone of this organization", *in.ZoneID)
			}
			v := *in.ZoneID
			a.ZoneID = &v
		}
		a.mine("zone", now)
	}
	_ = by
	return nil
}

// Create adds an asset by hand.
func (s *Store) Create(ctx context.Context, org int, in *AssetInput, a *Actor) (*Asset, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	if in.Name == nil || strings.TrimSpace(*in.Name) == "" {
		return nil, invalid("name required")
	}
	x := &Asset{Role: "unknown", Criticality: 3, Lifecycle: InService, CreatedBy: a.Username}
	x.fill()
	if err := s.apply(ctx, org, x, in, a.Username); err != nil {
		return nil, err
	}
	custom, err := s.fields().Check(ctx, org, EntityAsset, customfields.Write{Actor: customfields.SystemActor, Creating: true, Input: in.Custom})
	if err != nil {
		return nil, err
	}
	x.Custom = custom
	now := s.now()
	x.FirstSeen, x.LastSeen = &now, &now
	x.Confidence = Confidence[SourceManual]
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := saveAsset(ctx, tx, org, x); err != nil {
		return nil, err
	}
	if err := upsertSource(ctx, tx, org, x.ID, &Observation{Source: SourceManual, SourceRef: "user:" + a.Username, At: now,
		Data: map[string]interface{}{"by": a.Name}}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if err := s.relinkFlows(ctx, org); err != nil {
		return nil, err
	}
	return s.Get(ctx, org, x.ID)
}

// Update changes an asset by hand.
func (s *Store) Update(ctx context.Context, org int, id int64, in *AssetInput, a *Actor) (*Asset, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	x, err := s.Get(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if err = s.apply(ctx, org, x, in, a.Username); err != nil {
		return nil, err
	}
	if in.Custom != nil {
		custom, cerr := s.fields().Check(ctx, org, EntityAsset, customfields.Write{Actor: customfields.SystemActor, Current: x.Custom, Input: in.Custom})
		if cerr != nil {
			return nil, cerr
		}
		x.Custom = custom
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := saveAsset(ctx, tx, org, x); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if in.IP != nil {
		if err := s.relinkFlows(ctx, org); err != nil {
			return nil, err
		}
	}
	return s.Get(ctx, org, id)
}

// Delete removes an asset (its sources, files and matches go with it).
func (s *Store) Delete(ctx context.Context, org int, id int64, a *Actor) error {
	if !a.Writer {
		return ErrForbidden
	}
	res, err := s.DB.ExecContext(ctx, `DELETE FROM ot_assets WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Resolve accepts or dismisses a value a source found for a locked field.
// Accepting sets the value (the field stays a person's); unlock instead
// gives the field back to discovery.
//
//nolint:gocyclo // one case per kind of field
func (s *Store) Resolve(ctx context.Context, org int, id int64, field, source, action string, a *Actor) (*Asset, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	x, err := s.Get(ctx, org, id)
	if err != nil {
		return nil, err
	}
	switch action {
	case "accept":
		var val *Pending
		for i := range x.Pending[field] {
			if source == "" || x.Pending[field][i].Source == source {
				val = &x.Pending[field][i]
				break
			}
		}
		if val == nil {
			return nil, invalid("no value of %s waits for %s", source, field)
		}
		in := &AssetInput{}
		v := val.Value
		switch field {
		case "criticality":
			n, ok := ParseCriticality(v)
			if !ok {
				return nil, invalid("criticality %q", v)
			}
			in.Criticality = &n
		case "lifecycle":
			l, ok := ParseLifecycle(v)
			if !ok {
				return nil, invalid("lifecycle %q", v)
			}
			in.Lifecycle = &l
		case "end_of_support":
			in.EndOfSupport = &v
		case "notes":
			in.Notes = &v
		case "zone":
			zid, zerr := s.zoneByName(ctx, org, v, false, a.Username)
			if zerr != nil {
				return nil, zerr
			}
			in.ZoneID = &zid
		default:
			if !isMergeField(field) {
				return nil, invalid("field %q", field)
			}
			mf := in.mergeFields()
			if p := mf[field]; p == nil {
				setInputField(in, field, v)
			}
		}
		if err = s.apply(ctx, org, x, in, a.Username); err != nil {
			return nil, err
		}
		if isMergeField(field) {
			x.FieldSources[field] = FieldSource{Source: val.Source, Confidence: Confidence[SourceManual], At: s.now()}
		}
		dropPending(x, field, "")
	case "dismiss":
		if source == "" {
			dropPending(x, field, "")
		} else {
			dropPending(x, field, source)
		}
	case "unlock":
		x.Unlock(field)
	default:
		return nil, invalid("action: accept, dismiss or unlock")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := saveAsset(ctx, tx, org, x); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Get(ctx, org, id)
}

// mine marks a field a person set: locked, with its source, nothing pending.
func (a *Asset) mine(f string, at time.Time) {
	a.Lock(f)
	a.FieldSources[f] = FieldSource{Source: SourceManual, Confidence: Confidence[SourceManual], At: at}
	dropPending(a, f, "")
}

func setInputField(in *AssetInput, f, v string) {
	p := &v
	switch f {
	case "name":
		in.Name = p
	case "vendor":
		in.Vendor = p
	case "model":
		in.Model = p
	case "product_family":
		in.ProductFamily = p
	case "order_number":
		in.OrderNumber = p
	case "firmware_version":
		in.FirmwareVersion = p
	case "hardware_version":
		in.HardwareVersion = p
	case "serial":
		in.Serial = p
	case "cpe":
		in.CPE = p
	case "ip":
		in.IP = p
	case "mac":
		in.MAC = p
	case "hostname":
		in.Hostname = p
	case "role":
		in.Role = p
	case "line":
		in.Line = p
	}
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row
}

// saveAsset inserts (ID 0) or updates an asset.
func saveAsset(ctx context.Context, tx execer, org int, a *Asset) error {
	a.fill()
	if a.Name == "" {
		a.Name = defaultName(a)
	}
	if len(a.Name) > 200 {
		a.Name = a.Name[:200]
	}
	args := []interface{}{org, a.Name, a.Vendor, a.Model, a.ProductFamily, a.OrderNumber, a.FirmwareVersion, a.HardwareVersion, a.Serial,
		a.CPE, a.IP, a.MAC, a.Hostname, encodeJSON(a.Protocols), encodeJSON(a.Ports), a.Role, a.Criticality, a.SiteID, a.AreaID, a.Line,
		a.OwnerID, a.OwnerName, a.ZoneID, a.Lifecycle, a.EndOfSupport, a.Notes, a.GatewayID, a.DeviceKey, a.CMMSAssetID, a.MachineID,
		encodeJSON(a.FieldSources), encodeJSON(a.Locked), encodeJSON(a.Pending), customfields.Encode(a.Custom), a.Confidence,
		a.FirstSeen, a.LastSeen, a.CreatedBy}
	if a.ID == 0 {
		return tx.QueryRowContext(ctx, `INSERT INTO ot_assets (org_id, name, vendor, model, product_family, order_number, firmware_version,
			hardware_version, serial, cpe, ip, mac, hostname, protocols, ports, role, criticality, site_id, area_id, line, owner_id, owner_name,
			zone_id, lifecycle, end_of_support, notes, gateway_id, device_key, cmms_asset_id, machine_id, field_sources, locked, pending,
			custom, confidence, first_seen, last_seen, created_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30,$31,$32,$33,$34,$35,$36,$37,$38)
			RETURNING id`, args...).Scan(&a.ID)
	}
	args = append(args, a.ID)
	res, err := tx.ExecContext(ctx, `UPDATE ot_assets SET name=$2, vendor=$3, model=$4, product_family=$5, order_number=$6, firmware_version=$7,
		hardware_version=$8, serial=$9, cpe=$10, ip=$11, mac=$12, hostname=$13, protocols=$14, ports=$15, role=$16, criticality=$17, site_id=$18,
		area_id=$19, line=$20, owner_id=$21, owner_name=$22, zone_id=$23, lifecycle=$24, end_of_support=$25, notes=$26, gateway_id=$27,
		device_key=$28, cmms_asset_id=$29, machine_id=$30, field_sources=$31, locked=$32, pending=$33, custom=$34, confidence=$35,
		first_seen=$36, last_seen=$37, updated_at=NOW() WHERE id = $39 AND org_id = $1 AND $38::text IS NOT NULL`, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func upsertSource(ctx context.Context, tx execer, org int, assetID int64, o *Observation) error {
	at := o.At
	if at.IsZero() {
		at = time.Now()
	}
	data := o.Data
	if data == nil {
		data = map[string]interface{}{}
	}
	if len(o.Fields) > 0 {
		seen := map[string]string{}
		for k, v := range o.Fields {
			if v != "" {
				seen[k] = v
			}
		}
		data["fields"] = seen
	}
	if len(o.Protocols) > 0 {
		data["protocols"] = o.Protocols
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO ot_asset_sources (org_id, asset_id, source, source_ref, confidence, data, first_seen, last_seen)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7)
		ON CONFLICT (asset_id, source, source_ref) DO UPDATE SET confidence = EXCLUDED.confidence, data = EXCLUDED.data,
			first_seen = LEAST(ot_asset_sources.first_seen, EXCLUDED.first_seen), last_seen = GREATEST(ot_asset_sources.last_seen, EXCLUDED.last_seen)`,
		org, assetID, o.Source, o.SourceRef, o.conf(), encodeJSON(data), at)
	return err
}

// loadForMerge reads every asset of the organization, as the merge needs them.
func loadForMerge(ctx context.Context, tx *sql.Tx, org int) ([]*Asset, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, name, vendor, model, product_family, order_number, firmware_version, hardware_version, serial,
		cpe, ip, mac, hostname, protocols, ports, role, criticality, site_id, area_id, line, owner_id, owner_name, zone_id, lifecycle,
		to_char(end_of_support, 'YYYY-MM-DD'), notes, gateway_id, device_key, cmms_asset_id, machine_id, field_sources, locked, pending, custom,
		confidence, first_seen, last_seen, created_by FROM ot_assets WHERE org_id = $1 ORDER BY id`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []*Asset
	for rows.Next() {
		var a Asset
		var protocols, ports, fs, locked, pending, custom []byte
		var site, area, owner, gw, cmms, machine, zone sql.NullInt64
		var eos sql.NullString
		if err := rows.Scan(&a.ID, &a.Name, &a.Vendor, &a.Model, &a.ProductFamily, &a.OrderNumber, &a.FirmwareVersion, &a.HardwareVersion,
			&a.Serial, &a.CPE, &a.IP, &a.MAC, &a.Hostname, &protocols, &ports, &a.Role, &a.Criticality, &site, &area, &a.Line, &owner,
			&a.OwnerName, &zone, &a.Lifecycle, &eos, &a.Notes, &gw, &a.DeviceKey, &cmms, &machine, &fs, &locked, &pending, &custom,
			&a.Confidence, &a.FirstSeen, &a.LastSeen, &a.CreatedBy); err != nil {
			return nil, err
		}
		a.SiteID, a.AreaID, a.OwnerID, a.GatewayID, a.CMMSAssetID, a.MachineID = nint(site), nint(area), nint(owner), nint(gw), nint(cmms), nint(machine)
		if zone.Valid {
			a.ZoneID = &zone.Int64
		}
		if eos.Valid {
			a.EndOfSupport = &eos.String
		}
		decodeJSON(protocols, &a.Protocols)
		decodeJSON(ports, &a.Ports)
		decodeJSON(fs, &a.FieldSources)
		decodeJSON(locked, &a.Locked)
		decodeJSON(pending, &a.Pending)
		a.Custom = customfields.Decode(custom)
		a.fill()
		out = append(out, &a)
	}
	return out, rows.Err()
}

// fingerprint is an asset without the times its sources saw it.
func fingerprint(a *Asset) string {
	x := *a
	x.FirstSeen, x.LastSeen = nil, nil
	fs := make(map[string]string, len(a.FieldSources))
	for k, v := range a.FieldSources {
		fs[k] = v.Source
	}
	x.FieldSources = nil
	pend := map[string][]string{}
	for k, list := range a.Pending {
		for _, p := range list {
			pend[k] = append(pend[k], p.Source+"="+p.Value)
		}
	}
	x.Pending = nil
	return string(encodeJSON([]interface{}{x, fs, pend}))
}

// ApplyInput is an observation with the values of a person's fields a
// file gave (criticality, zone, site, area, lifecycle, end of support,
// notes).
type ApplyInput struct {
	Obs   Observation
	Extra map[string]string
	Row   int
}

// ApplyStats says what an import or a sync did.
type ApplyStats struct {
	Seen         int        `json:"seen"`
	Created      int        `json:"created"`
	Updated      int        `json:"updated"`
	Unchanged    int        `json:"unchanged"`
	Conflicts    int        `json:"conflicts"`
	ZonesCreated int        `json:"zones_created,omitempty"`
	Errors       []RowError `json:"errors,omitempty"`
	AssetIDs     []int64    `json:"-"`
}

// Apply merges observations into the inventory in one transaction, under
// a lock of the organization's inventory (two imports at once would make
// the same asset twice).
//
//nolint:gocyclo // the merge, the person's fields, the sources
func (s *Store) Apply(ctx context.Context, org int, in []ApplyInput, by string) (*ApplyStats, error) {
	st := &ApplyStats{}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('ot_assets'), $1)`, org); err != nil {
		return nil, err
	}
	cands, err := loadForMerge(ctx, tx, org)
	if err != nil {
		return nil, err
	}
	zones := map[string]int64{}
	zrows, err := tx.QueryContext(ctx, `SELECT id, lower(name) FROM ot_zones WHERE org_id = $1`, org)
	if err != nil {
		return nil, err
	}
	for zrows.Next() {
		var id int64
		var n string
		if err := zrows.Scan(&id, &n); err != nil {
			_ = zrows.Close()
			return nil, err
		}
		zones[n] = id
	}
	_ = zrows.Close()
	for i := range in {
		x := &in[i]
		st.Seen++
		a := FindAsset(cands, &x.Obs)
		created := false
		if a == nil {
			if x.Obs.NoCreate {
				continue
			}
			a = &Asset{Role: "unknown", Criticality: 3, Lifecycle: InService, CreatedBy: by}
			a.fill()
			created = true
		}
		before, beforeSeen := fingerprint(a), string(encodeJSON([]interface{}{a.FirstSeen, a.LastSeen, a.FieldSources}))
		res := Merge(a, &x.Obs)
		if len(x.Extra) > 0 {
			if err := s.applyExtra(ctx, tx, org, a, x, zones, st, created, by); err != nil {
				return nil, err
			}
		}
		if res.Conflict {
			st.Conflicts++
		}
		// A change of what the asset is counts; a source seeing it again
		// only moves its last seen, which is kept all the same.
		changed := created || fingerprint(a) != before
		if changed || string(encodeJSON([]interface{}{a.FirstSeen, a.LastSeen, a.FieldSources})) != beforeSeen {
			if err := saveAsset(ctx, tx, org, a); err != nil {
				return nil, err
			}
		}
		switch {
		case created:
			st.Created++
			cands = append(cands, a)
		case changed:
			st.Updated++
		default:
			st.Unchanged++
		}
		if err := upsertSource(ctx, tx, org, a.ID, &x.Obs); err != nil {
			return nil, err
		}
		st.AssetIDs = append(st.AssetIDs, a.ID)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if err := s.relinkFlows(ctx, org); err != nil {
		return nil, err
	}
	return st, nil
}

// applyExtra writes the values of a person's fields a file gave: on a new
// asset, on a field nobody set by hand, or everywhere when the import was
// told to overwrite; otherwise a different value waits as pending.
//
//nolint:gocyclo // one case per field
func (s *Store) applyExtra(ctx context.Context, tx *sql.Tx, org int, a *Asset, x *ApplyInput, zones map[string]int64, st *ApplyStats,
	created bool, by string) error {
	at := x.Obs.At
	if at.IsZero() {
		at = s.now()
	}
	settable := func(f string) bool { return created || x.Obs.OverwriteLocked || !a.IsLocked(f) }
	set := func(f string) {
		a.FieldSources[f] = FieldSource{Source: x.Obs.Source, Confidence: x.Obs.conf(), At: at}
		if x.Obs.OverwriteLocked {
			a.Lock(f)
		}
		dropPending(a, f, "")
	}
	bad := func(f, v string) {
		st.Errors = append(st.Errors, RowError{Row: x.Row, Error: fmt.Sprintf("%s %q not understood: left out", f, v)})
	}
	for f, v := range x.Extra {
		switch f {
		case "criticality":
			n, ok := ParseCriticality(v)
			if !ok {
				bad(f, v)
				continue
			}
			if n == a.Criticality {
				continue
			}
			if !settable(f) {
				addPending(a, f, Pending{Source: x.Obs.Source, Value: strconv.Itoa(n), At: at})
				continue
			}
			a.Criticality = n
			set(f)
		case "lifecycle":
			l, ok := ParseLifecycle(v)
			if !ok {
				bad(f, v)
				continue
			}
			if l == a.Lifecycle {
				continue
			}
			if !settable(f) {
				addPending(a, f, Pending{Source: x.Obs.Source, Value: l, At: at})
				continue
			}
			a.Lifecycle = l
			set(f)
		case "end_of_support":
			d, ok := ParseDate(v)
			if !ok {
				bad(f, v)
				continue
			}
			if a.EndOfSupport != nil && *a.EndOfSupport == d {
				continue
			}
			if !settable(f) {
				addPending(a, f, Pending{Source: x.Obs.Source, Value: d, At: at})
				continue
			}
			a.EndOfSupport = &d
			set(f)
		case "notes":
			if a.Notes == v {
				continue
			}
			if !settable(f) || (!created && a.Notes != "" && !x.Obs.OverwriteLocked) {
				addPending(a, f, Pending{Source: x.Obs.Source, Value: v, At: at})
				continue
			}
			a.Notes = v
			set(f)
		case "zone":
			zid, ok := zones[strings.ToLower(v)]
			if !ok {
				if err := tx.QueryRowContext(ctx, `INSERT INTO ot_zones (org_id, name, created_by) VALUES ($1, $2, $3) RETURNING id`,
					org, v, by).Scan(&zid); err != nil {
					return err
				}
				zones[strings.ToLower(v)] = zid
				st.ZonesCreated++
			}
			if a.ZoneID != nil && *a.ZoneID == zid {
				continue
			}
			if a.ZoneID != nil && !settable(f) {
				addPending(a, f, Pending{Source: x.Obs.Source, Value: v, At: at})
				continue
			}
			a.ZoneID = &zid
			set(f)
		case "site":
			var id int
			err := tx.QueryRowContext(ctx, `SELECT id FROM sites WHERE org_id = $1 AND lower(name) = lower($2) ORDER BY id LIMIT 1`, org, v).Scan(&id)
			if errors.Is(err, sql.ErrNoRows) {
				bad(f, v)
				continue
			}
			if err != nil {
				return err
			}
			if a.SiteID == nil || settable(f) {
				a.SiteID = &id
			}
		case "area":
			var id int
			err := tx.QueryRowContext(ctx, `SELECT a.id FROM areas a JOIN sites s ON s.id = a.site_id WHERE s.org_id = $1 AND lower(a.name) = lower($2)
				AND ($3::int IS NULL OR s.id = $3) ORDER BY a.id LIMIT 1`, org, v, a.SiteID).Scan(&id)
			if errors.Is(err, sql.ErrNoRows) {
				bad(f, v)
				continue
			}
			if err != nil {
				return err
			}
			if a.AreaID == nil || settable(f) {
				a.AreaID = &id
			}
		}
	}
	return nil
}

func (s *Store) zoneByName(ctx context.Context, org int, name string, create bool, by string) (int64, error) {
	var id int64
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM ot_zones WHERE org_id = $1 AND lower(name) = lower($2)`, org, name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		if !create {
			return 0, invalid("zone %q does not exist", name)
		}
		err = s.DB.QueryRowContext(ctx, `INSERT INTO ot_zones (org_id, name, created_by) VALUES ($1, $2, $3) RETURNING id`, org, name, by).Scan(&id)
	}
	return id, err
}

// ---- files ------------------------------------------------------------------

// File is a photo or a document of an asset.
type File struct {
	ID          int64     `json:"id"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"content_type"`
	Size        int       `json:"size"`
	SHA256      string    `json:"sha256"`
	Note        string    `json:"note"`
	UploadedBy  string    `json:"uploaded_by"`
	UploadedAt  time.Time `json:"uploaded_at"`
}

// MaxFileBytes bounds a photo or a document.
const MaxFileBytes = 25 << 20

// ErrTooLarge is a file over MaxFileBytes.
var ErrTooLarge = errors.New("file too large")

// AddFile keeps a photo or a document of an asset (the types the
// assessment's evidence accepts: photos, PDF, text, CSV, Office, zip).
func (s *Store) AddFile(ctx context.Context, org int, id int64, filename, note string, data []byte, a *Actor) (*File, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	if len(data) > MaxFileBytes {
		return nil, ErrTooLarge
	}
	if len(data) == 0 {
		return nil, invalid("empty file")
	}
	ct, ok := assessment.EvidenceType(filename, data)
	if !ok {
		return nil, invalid("file type not accepted: photos, PDF, text, CSV, Office documents or zip")
	}
	var exists bool
	if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM ot_assets WHERE id = $1 AND org_id = $2)`, id, org).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}
	sum := sha256.Sum256(data)
	f := &File{Filename: cleanName(filename), ContentType: ct, Size: len(data), SHA256: hex.EncodeToString(sum[:]), Note: note, UploadedBy: a.Username}
	if err := s.DB.QueryRowContext(ctx, `INSERT INTO ot_asset_files (org_id, asset_id, filename, content_type, size, sha256, data, note, uploaded_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id, uploaded_at`, org, id, f.Filename, ct, f.Size, f.SHA256, data, note, a.Username).
		Scan(&f.ID, &f.UploadedAt); err != nil {
		return nil, err
	}
	return f, nil
}

func cleanName(n string) string {
	n = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(n, "\\", "/"), "\x00", ""))
	if i := strings.LastIndexByte(n, '/'); i >= 0 {
		n = n[i+1:]
	}
	if len(n) > 200 {
		n = n[len(n)-200:]
	}
	if n == "" {
		n = "file"
	}
	return n
}

// Files lists an asset's files.
func (s *Store) Files(ctx context.Context, org int, id int64) ([]File, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, filename, content_type, size, sha256, note, uploaded_by, uploaded_at FROM ot_asset_files
		WHERE asset_id = $1 AND org_id = $2 ORDER BY uploaded_at DESC`, id, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []File{}
	for rows.Next() {
		var f File
		if err := rows.Scan(&f.ID, &f.Filename, &f.ContentType, &f.Size, &f.SHA256, &f.Note, &f.UploadedBy, &f.UploadedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// GetFile answers a file and its bytes.
func (s *Store) GetFile(ctx context.Context, org int, id, fid int64) (*File, []byte, error) {
	var f File
	var data []byte
	err := s.DB.QueryRowContext(ctx, `SELECT id, filename, content_type, size, sha256, note, uploaded_by, uploaded_at, data FROM ot_asset_files
		WHERE id = $1 AND asset_id = $2 AND org_id = $3`, fid, id, org).
		Scan(&f.ID, &f.Filename, &f.ContentType, &f.Size, &f.SHA256, &f.Note, &f.UploadedBy, &f.UploadedAt, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	return &f, data, err
}

// DeleteFile removes a file.
func (s *Store) DeleteFile(ctx context.Context, org int, id, fid int64, a *Actor) error {
	if !a.Writer {
		return ErrForbidden
	}
	res, err := s.DB.ExecContext(ctx, `DELETE FROM ot_asset_files WHERE id = $1 AND asset_id = $2 AND org_id = $3`, fid, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
