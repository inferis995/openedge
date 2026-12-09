package otassets

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"
)

// Import is a file imported into the inventory.
type Import struct {
	ID        int64                  `json:"id"`
	Kind      string                 `json:"kind"`
	Status    string                 `json:"status"`
	Filename  string                 `json:"filename"`
	SHA256    string                 `json:"sha256"`
	Stats     map[string]interface{} `json:"stats"`
	CreatedBy string                 `json:"created_by"`
	CreatedAt time.Time              `json:"created_at"`
}

// MaxImportBytes bounds a CSV/XLSX file.
const MaxImportBytes = 20 << 20

// Preview is a CSV/XLSX file read, waiting for its mapping.
type Preview struct {
	ImportID int64             `json:"import_id"`
	Kind     string            `json:"kind"`
	Filename string            `json:"filename"`
	Headers  []string          `json:"headers"`
	Rows     [][]string        `json:"rows"`
	Total    int               `json:"total"`
	Mapping  map[string]string `json:"mapping"`
	Targets  []Target          `json:"targets"`
}

// PreviewImport reads a CSV/XLSX file, keeps it until it is committed, and
// answers its first rows with a suggested mapping.
func (s *Store) PreviewImport(ctx context.Context, org int, filename string, data []byte, a *Actor) (*Preview, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	if len(data) > MaxImportBytes {
		return nil, ErrTooLarge
	}
	t, kind, err := ReadTable(filename, data)
	if err != nil {
		return nil, err
	}
	if len(t.Rows) == 0 {
		return nil, invalid("the file has a header but no row")
	}
	sum := sha256.Sum256(data)
	p := &Preview{Kind: kind, Filename: cleanName(filename), Headers: t.Headers, Total: len(t.Rows), Mapping: SuggestMapping(t.Headers), Targets: Targets}
	p.Rows = t.Rows
	if len(p.Rows) > 20 {
		p.Rows = p.Rows[:20]
	}
	// Previews nobody committed go after a day.
	_, _ = s.DB.ExecContext(ctx, `DELETE FROM ot_imports WHERE org_id = $1 AND status = 'preview' AND created_at < NOW() - INTERVAL '1 day'`, org)
	if err := s.DB.QueryRowContext(ctx, `INSERT INTO ot_imports (org_id, kind, status, filename, sha256, data, stats, created_by)
		VALUES ($1, $2, 'preview', $3, $4, $5, $6, $7) RETURNING id`, org, kind, p.Filename, hex.EncodeToString(sum[:]), data,
		encodeJSON(map[string]interface{}{"rows": len(t.Rows)}), a.Username).Scan(&p.ImportID); err != nil {
		return nil, err
	}
	return p, nil
}

// CommitInput says how to read a previewed file.
type CommitInput struct {
	// Mapping: column index → field ("" or missing: the column is left out).
	Mapping map[string]string `json:"mapping"`
	// OverwriteLocked replaces the values set by hand (and keeps them as
	// set by hand); off, a different value waits as pending.
	OverwriteLocked bool `json:"overwrite_locked"`
}

// CommitImport imports a previewed file with its mapping.
func (s *Store) CommitImport(ctx context.Context, org int, id int64, in *CommitInput, a *Actor) (*ApplyStats, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	var filename string
	var data []byte
	err := s.DB.QueryRowContext(ctx, `SELECT filename, data FROM ot_imports WHERE id = $1 AND org_id = $2 AND status = 'preview'`, id, org).
		Scan(&filename, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	for col, f := range in.Mapping {
		if f == "" {
			continue
		}
		if _, err = strconv.Atoi(col); err != nil {
			return nil, invalid("mapping: column %q is not a column index", col)
		}
		known := false
		for _, t := range Targets {
			known = known || t.Key == f
		}
		if !known {
			return nil, invalid("mapping: %q is not a field of the inventory", f)
		}
	}
	t, _, err := ReadTable(filename, data)
	if err != nil {
		return nil, err
	}
	rows, errs := MapRows(t, in.Mapping, fmt.Sprintf("import:%d", id), s.now())
	inputs := make([]ApplyInput, 0, len(rows))
	for i := range rows {
		rows[i].Obs.OverwriteLocked = in.OverwriteLocked
		inputs = append(inputs, ApplyInput{Obs: rows[i].Obs, Extra: rows[i].Extra, Row: rows[i].Row})
	}
	st, err := s.Apply(ctx, org, inputs, a.Username)
	if err != nil {
		return nil, err
	}
	st.Errors = append(errs, st.Errors...)
	stats := map[string]interface{}{"rows": len(t.Rows), "created": st.Created, "updated": st.Updated, "unchanged": st.Unchanged,
		"conflicts": st.Conflicts, "zones_created": st.ZonesCreated, "errors": len(st.Errors), "mapping": in.Mapping,
		"overwrite_locked": in.OverwriteLocked}
	if _, err := s.DB.ExecContext(ctx, `UPDATE ot_imports SET status = 'done', data = NULL, stats = $3 WHERE id = $1 AND org_id = $2`,
		id, org, encodeJSON(stats)); err != nil {
		return nil, err
	}
	return st, nil
}

// ZeekFile is one uploaded log.
type ZeekFile struct {
	Name string
	R    io.Reader
}

// ZeekStats says what a Zeek import did.
type ZeekStats struct {
	ApplyStats
	ImportID int64          `json:"import_id"`
	Hosts    int            `json:"hosts"`
	Flows    int            `json:"flows"`
	Files    []ZeekFileStat `json:"files"`
}

// ImportZeek reads Zeek/ICSNPP logs into the inventory: the hosts, merged
// by MAC then IP, and the flows between them (kept per source, destination,
// port, transport and service, with their counts and first and last time).
func (s *Store) ImportZeek(ctx context.Context, org int, files []ZeekFile, includePublic bool, a *Actor) (*ZeekStats, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	if len(files) == 0 {
		return nil, invalid("no file")
	}
	z := NewZeekResult(includePublic)
	h := sha256.New()
	names := ""
	for _, f := range files {
		z.Add(f.Name, io.TeeReader(f.R, h))
		if names != "" {
			names += ", "
		}
		names += cleanName(f.Name)
	}
	used := 0
	for _, f := range z.Files {
		used += f.Used
	}
	if used == 0 {
		return nil, invalid("no record of these files was understood: Zeek logs (conn, known_*, dhcp, software, ICSNPP protocol logs) as TSV or JSON")
	}
	if len(names) > 500 {
		names = names[:497] + "…"
	}
	var importID int64
	if err := s.DB.QueryRowContext(ctx, `INSERT INTO ot_imports (org_id, kind, status, filename, sha256, created_by) VALUES ($1, 'zeek', 'done', $2, $3, $4)
		RETURNING id`, org, names, hex.EncodeToString(h.Sum(nil)), a.Username).Scan(&importID); err != nil {
		return nil, err
	}
	obs := z.Observations(fmt.Sprintf("import:%d", importID), s.now())
	inputs := make([]ApplyInput, len(obs))
	for i := range obs {
		inputs[i] = ApplyInput{Obs: obs[i]}
	}
	st, err := s.Apply(ctx, org, inputs, a.Username)
	if err != nil {
		return nil, err
	}
	n, err := s.saveFlows(ctx, org, &importID, z.SortedFlows())
	if err != nil {
		return nil, err
	}
	out := &ZeekStats{ApplyStats: *st, ImportID: importID, Hosts: len(z.Hosts), Flows: n, Files: z.Files}
	stats := map[string]interface{}{"hosts": len(z.Hosts), "flows": n, "created": st.Created, "updated": st.Updated,
		"unchanged": st.Unchanged, "conflicts": st.Conflicts, "files": z.Files}
	_, _ = s.DB.ExecContext(ctx, `UPDATE ot_imports SET stats = $3 WHERE id = $1 AND org_id = $2`, importID, org, encodeJSON(stats))
	return out, nil
}

// saveFlows upserts the flows and links them to the assets with their
// addresses (importID nil: flows a passive sensor saw, docs/modules/OT_IDS.md).
func (s *Store) saveFlows(ctx context.Context, org int, importID *int64, flows []*ZeekFlow) (int, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	byIP := map[string]int64{}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT ON (ip) ip, id FROM ot_assets WHERE org_id = $1 AND ip <> '' ORDER BY ip, lifecycle = 'decommissioned', id`, org)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var ip string
		var id int64
		if err := rows.Scan(&ip, &id); err != nil {
			_ = rows.Close()
			return 0, err
		}
		byIP[ip] = id
	}
	_ = rows.Close()
	now := s.now()
	for _, f := range flows {
		first, last := f.First, f.Last
		if first.IsZero() {
			first = now
		}
		if last.IsZero() {
			last = first
		}
		var src, dst interface{}
		if id, ok := byIP[f.Src]; ok {
			src = id
		}
		if id, ok := byIP[f.Dst]; ok {
			dst = id
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO ot_flows (org_id, src_ip, dst_ip, dst_port, transport, service, src_asset_id, dst_asset_id,
			connections, bytes, first_seen, last_seen, import_id) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
			ON CONFLICT (org_id, src_ip, dst_ip, dst_port, transport, service) DO UPDATE SET
				src_asset_id = COALESCE(EXCLUDED.src_asset_id, ot_flows.src_asset_id), dst_asset_id = COALESCE(EXCLUDED.dst_asset_id, ot_flows.dst_asset_id),
				connections = ot_flows.connections + EXCLUDED.connections, bytes = ot_flows.bytes + EXCLUDED.bytes,
				first_seen = LEAST(ot_flows.first_seen, EXCLUDED.first_seen), last_seen = GREATEST(ot_flows.last_seen, EXCLUDED.last_seen),
				import_id = COALESCE(EXCLUDED.import_id, ot_flows.import_id)`,
			org, f.Src, f.Dst, f.Port, f.Transport, f.Service, src, dst, f.Connections, f.Bytes, first, last, importID); err != nil {
			return 0, err
		}
	}
	return len(flows), tx.Commit()
}

// relinkFlows links the flows whose addresses have no asset yet to the
// asset that has the address now (an asset made or given an address after
// the logs were imported).
func (s *Store) relinkFlows(ctx context.Context, org int) error {
	for _, side := range []string{"src", "dst"} {
		if _, err := s.DB.ExecContext(ctx, `UPDATE ot_flows f SET `+side+`_asset_id = (SELECT a.id FROM ot_assets a WHERE a.org_id = f.org_id
			AND a.ip = f.`+side+`_ip ORDER BY a.lifecycle = 'decommissioned', a.id LIMIT 1)
			WHERE f.org_id = $1 AND f.`+side+`_asset_id IS NULL AND EXISTS (SELECT 1 FROM ot_assets a WHERE a.org_id = f.org_id AND a.ip = f.`+side+`_ip)`,
			org); err != nil {
			return err
		}
	}
	return nil
}

// Imports lists the organization's imports, latest first.
func (s *Store) Imports(ctx context.Context, org int, limit int) ([]Import, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, kind, status, filename, sha256, stats, created_by, created_at FROM ot_imports
		WHERE org_id = $1 ORDER BY created_at DESC, id DESC LIMIT $2`, org, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Import{}
	for rows.Next() {
		var x Import
		var stats []byte
		if err := rows.Scan(&x.ID, &x.Kind, &x.Status, &x.Filename, &x.SHA256, &stats, &x.CreatedBy, &x.CreatedAt); err != nil {
			return nil, err
		}
		decodeJSON(stats, &x.Stats)
		out = append(out, x)
	}
	return out, rows.Err()
}

// Flow is a flow between two addresses, with the assets that have them.
type Flow struct {
	ID          int64     `json:"id"`
	SrcIP       string    `json:"src_ip"`
	DstIP       string    `json:"dst_ip"`
	Port        int       `json:"port"`
	Transport   string    `json:"transport"`
	Service     string    `json:"service"`
	SrcAssetID  *int64    `json:"src_asset_id"`
	SrcName     string    `json:"src_name"`
	SrcZoneID   *int64    `json:"src_zone_id"`
	SrcZone     string    `json:"src_zone"`
	DstAssetID  *int64    `json:"dst_asset_id"`
	DstName     string    `json:"dst_name"`
	DstZoneID   *int64    `json:"dst_zone_id"`
	DstZone     string    `json:"dst_zone"`
	Connections int64     `json:"connections"`
	Bytes       int64     `json:"bytes"`
	FirstSeen   time.Time `json:"first_seen"`
	LastSeen    time.Time `json:"last_seen"`
}

// FlowFilter narrows the flows.
type FlowFilter struct {
	AssetID int64
	ZoneID  int64
	Service string
	Limit   int
}

// Flows lists the flows, busiest first.
func (s *Store) Flows(ctx context.Context, org int, f FlowFilter) ([]Flow, error) {
	limit := f.Limit
	if limit <= 0 || limit > 20000 {
		limit = 1000
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT f.id, f.src_ip, f.dst_ip, f.dst_port, f.transport, f.service, f.src_asset_id, COALESCE(sa.name, ''),
		sa.zone_id, COALESCE(sz.name, ''), f.dst_asset_id, COALESCE(da.name, ''), da.zone_id, COALESCE(dz.name, ''), f.connections, f.bytes,
		f.first_seen, f.last_seen
		FROM ot_flows f LEFT JOIN ot_assets sa ON sa.id = f.src_asset_id LEFT JOIN ot_zones sz ON sz.id = sa.zone_id
		LEFT JOIN ot_assets da ON da.id = f.dst_asset_id LEFT JOIN ot_zones dz ON dz.id = da.zone_id
		WHERE f.org_id = $1 AND ($2 = 0 OR f.src_asset_id = $2 OR f.dst_asset_id = $2)
		AND ($3 = 0 OR sa.zone_id = $3 OR da.zone_id = $3) AND ($4 = '' OR f.service = $4)
		ORDER BY f.connections DESC, f.id LIMIT $5`, org, f.AssetID, f.ZoneID, f.Service, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Flow{}
	for rows.Next() {
		var x Flow
		var sid, did, sz, dz sql.NullInt64
		if err := rows.Scan(&x.ID, &x.SrcIP, &x.DstIP, &x.Port, &x.Transport, &x.Service, &sid, &x.SrcName, &sz, &x.SrcZone, &did, &x.DstName,
			&dz, &x.DstZone, &x.Connections, &x.Bytes, &x.FirstSeen, &x.LastSeen); err != nil {
			return nil, err
		}
		x.SrcAssetID, x.DstAssetID, x.SrcZoneID, x.DstZoneID = n64(sid), n64(did), n64(sz), n64(dz)
		out = append(out, x)
	}
	return out, rows.Err()
}

func n64(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	x := v.Int64
	return &x
}

// ReadAllLimited reads at most n bytes, failing beyond.
func ReadAllLimited(r io.Reader, n int64) ([]byte, error) {
	var b bytes.Buffer
	m, err := io.Copy(&b, io.LimitReader(r, n+1))
	if err != nil {
		return nil, err
	}
	if m > n {
		return nil, ErrTooLarge
	}
	return b.Bytes(), nil
}
