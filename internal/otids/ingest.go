package otids

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/otassets"
	"github.com/ralph/industrial-edge-middleware/internal/otwire"
)

// IngestResult says what a batch did.
type IngestResult struct {
	Duplicate  bool `json:"duplicate,omitempty"`
	Flows      int  `json:"flows"`
	Devices    int  `json:"devices"`
	Learned    int  `json:"learned"`
	Detections int  `json:"detections"`
	New        int  `json:"new"`
	Learning   bool `json:"learning"`
}

// rolesOfServer: what a host answering the protocol most likely is.
var rolesOfServer = map[string]string{"s7comm": "plc", "modbus": "", "dnp3": "rtu", "iec104": "rtu", "enip": "", "opcua": "", "fins": "plc",
	"melsec": "plc", "ge-srtp": "plc"}

// Ingest applies a sensor's batch: once (a batch sent again changes
// nothing), compared with the baseline, the hosts merged into the
// inventory, the flows added to the inventory's flows.
//
//nolint:gocyclo // the steps of an ingestion, one after the other
func (s *Store) Ingest(ctx context.Context, sn *SensorAuth, b *otwire.Batch, remote string) (*IngestResult, error) {
	if err := b.Validate(); err != nil {
		return nil, invalid("%v", err)
	}
	org := sn.OrgID
	res := &IngestResult{Flows: len(b.Flows), Devices: len(b.Devices)}
	r, err := s.DB.ExecContext(ctx, `INSERT INTO ot_ids_batches (sensor_id, batch_id, flows, devices) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`,
		sn.ID, b.BatchID, len(b.Flows), len(b.Devices))
	if err != nil {
		return nil, err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		res.Duplicate = true
		return res, nil
	}
	stats, _ := json.Marshal(b.Stats)
	if _, err = s.DB.ExecContext(ctx, `UPDATE ot_ids_sensors SET last_seen_at = $2, last_batch_to = $3, last_ip = $4, version = $5, stats = $6,
		batches = batches + 1 WHERE id = $1`, sn.ID, s.now(), b.To, remote, truncate(b.SensorVersion, 40), stats); err != nil {
		return nil, err
	}
	// A sensor that reports again is not offline any more.
	if err = s.closeOffline(ctx, org, sn.ID); err != nil {
		log.Printf("[OT-IDS] sensor %d back online: %v", sn.ID, err)
	}

	st, err := s.Settings(ctx, org)
	if err != nil {
		return nil, err
	}
	zones, err := s.ZoneLearning(ctx, org)
	if err != nil {
		return nil, err
	}
	res.Learning = st.Learning
	env := &Env{Loc: s.location(ctx, org), OffHours: st.OffHours, ScanTargets: st.ScanTargets, ScanHosts: st.ScanHosts,
		Assets: map[string]AssetRef{}, Known: map[string]Known{}}
	env.Learning = func(zs ...*int64) bool {
		if st.Learning {
			return true
		}
		for _, z := range zs {
			if z != nil {
				if _, ok := zones[*z]; ok {
					return true
				}
			}
		}
		return false
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT ON (ip) ip, id, zone_id, name FROM ot_assets WHERE org_id = $1 AND ip <> ''
		ORDER BY ip, lifecycle = 'decommissioned', id`, org)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var ip, name string
		var id int64
		var zone sql.NullInt64
		if err = rows.Scan(&ip, &id, &zone, &name); err != nil {
			_ = rows.Close()
			return nil, err
		}
		a := AssetRef{ID: id, Name: name}
		if zone.Valid {
			z := zone.Int64
			a.ZoneID = &z
		}
		env.Assets[ip] = a
	}
	_ = rows.Close()
	if env.Conduits, err = s.assets().Conduits(ctx, org); err != nil {
		return nil, err
	}
	if err := s.loadKnown(ctx, org, b, env); err != nil {
		return nil, err
	}

	learn, cands := Evaluate(b, env)
	if err := s.saveLearned(ctx, org, learn); err != nil {
		return nil, err
	}
	res.Learned = len(learn)
	for i := range cands {
		d, created, err := s.upsertDetection(ctx, org, &sn.ID, &cands[i])
		if err != nil {
			return nil, err
		}
		res.Detections++
		if created {
			res.New++
			s.raise(ctx, org, d, st)
		}
	}
	if err := s.hosts(ctx, org, sn.ID, b); err != nil {
		// The detections are made: the inventory catches up next time.
		log.Printf("[OT-IDS] org %d hosts: %v", org, err)
	}
	return res, nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// location is the organization's time zone (the reports' setting), for
// the hours a pair talks in.
func (s *Store) location(ctx context.Context, org int) *time.Location {
	var tz sql.NullString
	_ = s.DB.QueryRowContext(ctx, `SELECT timezone FROM report_settings WHERE org_id = $1`, org).Scan(&tz)
	if tz.Valid && tz.String != "" {
		if loc, err := time.LoadLocation(tz.String); err == nil {
			return loc
		}
	}
	return time.UTC
}

// loadKnown reads the baseline entries a batch can touch.
func (s *Store) loadKnown(ctx context.Context, org int, b *otwire.Batch, env *Env) error {
	keys := map[string]bool{}
	for fi := range b.Flows {
		f := &b.Flows[fi]
		keys[PairKey(f.SrcIP, f.DstIP)] = true
		keys[ProtocolKey(f.SrcIP, f.DstIP, f.Protocol, f.Transport, f.DstPort)] = true
		keys[f.SrcIP] = true
		svc := f.Protocol
		keys[CrossKey(f.SrcIP, f.DstIP, svc, f.Transport, f.DstPort)] = true
		keys[CrossKey(f.SrcIP, f.DstIP, "", f.Transport, f.DstPort)] = true
		for _, op := range f.Ops {
			keys[OpKey(f.SrcIP, f.DstIP, f.Protocol, op.Code)] = true
		}
		for _, ip := range []string{f.SrcIP, f.DstIP} {
			keys["ip:"+ip] = true
		}
	}
	for di := range b.Devices {
		d := &b.Devices[di]
		for _, k := range DeviceKeys(d.MAC, d.IP) {
			keys[k] = true
		}
	}
	for _, e := range b.Events {
		keys[e.IP] = true
	}
	list := make([]string, 0, len(keys))
	for k := range keys {
		list = append(list, k)
	}
	for start := 0; start < len(list); start += 5000 {
		end := start + 5000
		if end > len(list) {
			end = len(list)
		}
		rows, err := s.DB.QueryContext(ctx, `SELECT kind, key, hours, count FROM ot_ids_baseline WHERE org_id = $1 AND key = ANY($2)`,
			org, pq.Array(list[start:end]))
		if err != nil {
			return err
		}
		for rows.Next() {
			var kind, key string
			var k Known
			if err := rows.Scan(&kind, &key, &k.Hours, &k.Count); err != nil {
				_ = rows.Close()
				return err
			}
			env.Known[Bkey(kind, key)] = k
		}
		_ = rows.Close()
	}
	return nil
}

type learnRow struct {
	Kind      string    `json:"kind"`
	Key       string    `json:"key"`
	ZoneID    *int64    `json:"zone_id"`
	Src       string    `json:"src_ip"`
	Dst       string    `json:"dst_ip"`
	Protocol  string    `json:"protocol"`
	Port      int       `json:"port"`
	Transport string    `json:"transport"`
	Code      string    `json:"code"`
	Name      string    `json:"name"`
	Category  string    `json:"category"`
	Hours     int       `json:"hours"`
	Count     int64     `json:"count"`
	First     time.Time `json:"first_seen"`
	Last      time.Time `json:"last_seen"`
}

// saveLearned adds the batch's entries to the baseline in one statement.
func (s *Store) saveLearned(ctx context.Context, org int, learn []Learn) error {
	if len(learn) == 0 {
		return nil
	}
	now := s.now()
	rows := make([]learnRow, len(learn))
	for i := range learn {
		l := &learn[i]
		first, last := l.First, l.Last
		if first.IsZero() {
			first = now
		}
		if last.IsZero() {
			last = first
		}
		rows[i] = learnRow{Kind: l.Kind, Key: l.Key, ZoneID: l.ZoneID, Src: l.Src, Dst: l.Dst, Protocol: l.Protocol, Port: l.Port,
			Transport: l.Transport, Code: l.Code, Name: truncate(l.Name, 200), Category: l.Category, Hours: l.Hour, Count: l.Count, First: first, Last: last}
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO ot_ids_baseline (org_id, kind, key, zone_id, src_ip, dst_ip, protocol, port, transport, code, name,
			category, hours, count, first_seen, last_seen)
		SELECT $1, x.kind, x.key, z.id, x.src_ip, x.dst_ip, x.protocol, x.port, x.transport, x.code, x.name, x.category, x.hours, x.count,
			x.first_seen, x.last_seen
		FROM json_to_recordset($2::json) AS x(kind text, key text, zone_id bigint, src_ip text, dst_ip text, protocol text, port int, transport text,
			code text, name text, category text, hours int, count bigint, first_seen timestamptz, last_seen timestamptz)
		LEFT JOIN ot_zones z ON z.id = x.zone_id AND z.org_id = $1
		ON CONFLICT (org_id, kind, key) DO UPDATE SET hours = ot_ids_baseline.hours | EXCLUDED.hours, count = ot_ids_baseline.count + EXCLUDED.count,
			last_seen = GREATEST(ot_ids_baseline.last_seen, EXCLUDED.last_seen), zone_id = COALESCE(ot_ids_baseline.zone_id, EXCLUDED.zone_id),
			name = CASE WHEN EXCLUDED.name <> '' THEN EXCLUDED.name ELSE ot_ids_baseline.name END`, org, string(jsonOf(rows)))
	return err
}

// upsertDetection opens a detection, or counts a repeat of an open one.
func (s *Store) upsertDetection(ctx context.Context, org int, sensor *int64, c *Candidate) (*Detection, bool, error) {
	ev := c.Evidence
	if ev == nil {
		ev = map[string]interface{}{}
	}
	first, last := c.First, c.Last
	if first.IsZero() {
		first = s.now()
	}
	if last.IsZero() {
		last = first
	}
	var id int64
	var created bool
	var sid interface{}
	if sensor != nil {
		sid = *sensor
	}
	err := s.DB.QueryRowContext(ctx, `INSERT INTO ot_ids_detections (org_id, sensor_id, kind, severity, dedupe_key, title, src_ip, dst_ip, src_asset_id,
			dst_asset_id, src_zone_id, dst_zone_id, protocol, port, transport, code, evidence, occurrences, first_seen, last_seen)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20)
		ON CONFLICT (org_id, dedupe_key) WHERE status IN ('open','acknowledged') DO UPDATE SET
			occurrences = ot_ids_detections.occurrences + EXCLUDED.occurrences,
			last_seen = GREATEST(ot_ids_detections.last_seen, EXCLUDED.last_seen),
			evidence = ot_ids_detections.evidence || jsonb_build_object('latest', EXCLUDED.evidence)
		RETURNING id, (xmax = 0)`, org, sid, c.Kind, c.Severity, truncate(c.Key, 500), truncate(c.Title, 500), c.SrcIP, c.DstIP, nullInt64(c.SrcAsset),
		nullInt64(c.DstAsset), nullInt64(c.SrcZone), nullInt64(c.DstZone), c.Protocol, c.Port, c.Transport, c.Code, jsonOf(ev), maxI(c.Count, 1),
		first, last).Scan(&id, &created)
	if err != nil {
		return nil, false, err
	}
	d, err := s.Detection(ctx, org, id)
	return d, created, err
}

func maxI(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// raise files the alarm and, when asked and possible, the incident of a
// new detection. Failures are logged: the detection stands.
func (s *Store) raise(ctx context.Context, org int, d *Detection, st *Settings) {
	if s.Alarms != nil && st.AlarmMinSeverity != "none" && SeverityRank(d.Severity) >= SeverityRank(st.AlarmMinSeverity) && d.SensorID != nil {
		tag, err := s.alarmTag(ctx, org, *d.SensorID)
		switch {
		case err != nil:
			log.Printf("[OT-IDS] detection %d alarm tag: %v", d.ID, err)
		case tag > 0:
			id, err := s.Alarms.Open(ctx, tag, d.Severity, "IDS: "+d.Title, float64(d.Occurrences), d.LastSeen)
			if err != nil {
				log.Printf("[OT-IDS] detection %d alarm: %v", d.ID, err)
				break
			}
			d.AlarmEventID = &id
			_, _ = s.DB.ExecContext(ctx, `UPDATE ot_ids_detections SET alarm_event_id = $3 WHERE org_id = $1 AND id = $2`, org, d.ID, id)
		}
	}
	if st.IncidentMinSeverity != "none" && SeverityRank(d.Severity) >= SeverityRank(st.IncidentMinSeverity) && st.IncidentsAvailable {
		if _, err := s.openIncident(ctx, org, d); err != nil {
			log.Printf("[OT-IDS] detection %d incident: %v", d.ID, err)
		}
	}
}

func (s *Store) openIncident(ctx context.Context, org int, d *Detection) (int64, error) {
	f := incidentOpener.Load()
	if f == nil {
		return 0, ErrNoIncidents
	}
	id, err := (*f)(ctx, org, d)
	if err != nil {
		return 0, err
	}
	d.IncidentID = &id
	_, err = s.DB.ExecContext(ctx, `UPDATE ot_ids_detections SET incident_id = $3 WHERE org_id = $1 AND id = $2`, org, d.ID, id)
	return id, err
}

// calcDriverType is internal/calc.DriverType: the gateways that hold tags
// no driver polls.
const calcDriverType = "CALCULATED"

// alarmTag is the tag a sensor's alarms are filed under: a tag of the
// area's gateway of calculated tags, made the first time, in the sensor's
// area or the organization's first. 0 when the organization has no area.
func (s *Store) alarmTag(ctx context.Context, org int, sensor int64) (int, error) {
	var tag sql.NullInt64
	var area sql.NullInt64
	var name string
	if err := s.DB.QueryRowContext(ctx, `SELECT x.alarm_tag_id, x.area_id, x.name FROM ot_ids_sensors x
		WHERE x.org_id = $1 AND x.id = $2 AND (x.alarm_tag_id IS NULL OR EXISTS (SELECT 1 FROM tags t WHERE t.id = x.alarm_tag_id))`, org, sensor).
		Scan(&tag, &area, &name); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// The tag was deleted: make another.
			if err = s.DB.QueryRowContext(ctx, `UPDATE ot_ids_sensors SET alarm_tag_id = NULL WHERE org_id = $1 AND id = $2 RETURNING area_id, name`,
				org, sensor).Scan(&area, &name); err != nil {
				return 0, err
			}
		} else {
			return 0, err
		}
	}
	if tag.Valid {
		return int(tag.Int64), nil
	}
	if !area.Valid {
		if err := s.DB.QueryRowContext(ctx, `SELECT a.id FROM areas a JOIN sites si ON si.id = a.site_id WHERE si.org_id = $1 ORDER BY si.id, a.id LIMIT 1`,
			org).Scan(&area); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return 0, nil
			}
			return 0, err
		}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('calc-gateway'), $1)`, area.Int64); err != nil {
		return 0, err
	}
	var gw int
	err = tx.QueryRowContext(ctx, `SELECT id FROM gateways WHERE area_id = $1 AND driver_type = $2 ORDER BY id LIMIT 1`, area.Int64, calcDriverType).Scan(&gw)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, `INSERT INTO gateways (area_id, name, driver_type, connection_config, scan_rate_ms, enabled)
			VALUES ($1, 'calculated', $2, '{}', 1000, true) RETURNING id`, area.Int64, calcDriverType).Scan(&gw)
	}
	if err != nil {
		return 0, err
	}
	alias := truncate("IDS "+name, 90) + fmt.Sprintf(" #%d", sensor)
	var id int
	if err := tx.QueryRowContext(ctx, `INSERT INTO tags (gateway_id, code, alias, data_type, historize) VALUES ($1, $2, $3, 'BOOL', false) RETURNING id`,
		gw, fmt.Sprintf("ot-ids/sensor-%d", sensor), alias).Scan(&id); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE ot_ids_sensors SET alarm_tag_id = $3 WHERE org_id = $1 AND id = $2`, org, sensor, id); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// ---- hosts and the inventory -------------------------------------------------

type hostRow struct {
	key, mac, ip, hostname string
	info                   map[string]string
	sources, protocols     map[string]bool
	ports                  map[string]otassets.Port
	first, last            time.Time
}

func setList(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// hosts keeps the hosts the batch saw and merges into the inventory those
// that are new or changed, or were last merged six hours ago; the flows
// between plant addresses join the inventory's flows.
//
//nolint:gocyclo // hosts from devices and from flows, then the merge
func (s *Store) hosts(ctx context.Context, org int, sensor int64, b *otwire.Batch) error {
	hs := map[string]*hostRow{}
	byIP := map[string][]*hostRow{}
	get := func(mac, ip string, first, last time.Time) *hostRow {
		k := strings.ToLower(mac) + "|" + ip
		h := hs[k]
		if h == nil {
			h = &hostRow{key: k, mac: strings.ToLower(mac), ip: ip, info: map[string]string{}, sources: map[string]bool{}, protocols: map[string]bool{},
				ports: map[string]otassets.Port{}, first: first, last: last}
			hs[k] = h
			if ip != "" {
				byIP[ip] = append(byIP[ip], h)
			}
		}
		if last.After(h.last) {
			h.last = last
		}
		return h
	}
	for di := range b.Devices {
		d := &b.Devices[di]
		if d.IP != "" && !Plant(d.IP) {
			continue
		}
		h := get(d.MAC, d.IP, d.First, d.Last)
		if d.Hostname != "" {
			h.hostname = d.Hostname
		}
		for _, x := range d.Sources {
			h.sources[x] = true
		}
		for k, v := range d.Info {
			h.info[k] = v
		}
	}
	var flows []*otassets.ZeekFlow
	for fi := range b.Flows {
		f := &b.Flows[fi]
		if !Plant(f.SrcIP) || !unicast(f.SrcIP) {
			continue
		}
		if f.Answered() && Plant(f.DstIP) && unicast(f.DstIP) {
			flows = append(flows, &otassets.ZeekFlow{Src: f.SrcIP, Dst: f.DstIP, Port: f.DstPort, Transport: f.Transport, Service: f.Protocol,
				Connections: maxI(f.SYN, 1), Bytes: f.Bytes + f.RevBytes, First: f.First, Last: f.Last})
			if len(byIP[f.DstIP]) == 0 {
				get("", f.DstIP, f.First, f.Last).sources["traffic"] = true
			}
			for _, h := range byIP[f.DstIP] {
				if f.Protocol != "" {
					h.protocols[f.Protocol] = true
				}
				if f.Transport != "icmp" {
					h.ports[fmt.Sprintf("%s/%d", f.Transport, f.DstPort)] = otassets.Port{Port: f.DstPort, Transport: f.Transport, Service: f.Protocol}
				}
			}
		}
		if len(byIP[f.SrcIP]) == 0 {
			get("", f.SrcIP, f.First, f.Last).sources["traffic"] = true
		}
	}
	if len(hs) == 0 && len(flows) == 0 {
		return nil
	}
	keys := make([]string, 0, len(hs))
	for k := range hs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	type prev struct {
		fp     string
		merged *time.Time
		protos []string
		srcs   []string
		name   string
	}
	old := map[string]prev{}
	rows, err := s.DB.QueryContext(ctx, `SELECT key, fingerprint, merged_at, protocols, sources, hostname FROM ot_ids_hosts WHERE org_id = $1 AND key = ANY($2)`,
		org, pq.Array(keys))
	if err != nil {
		return err
	}
	for rows.Next() {
		var k, fp, name string
		var m sql.NullTime
		var pr, sr []byte
		if err := rows.Scan(&k, &fp, &m, &pr, &sr, &name); err != nil {
			_ = rows.Close()
			return err
		}
		p := prev{fp: fp, name: name}
		if m.Valid {
			p.merged = &m.Time
		}
		_ = json.Unmarshal(pr, &p.protos)
		_ = json.Unmarshal(sr, &p.srcs)
		old[k] = p
	}
	_ = rows.Close()
	now := s.now()
	var obs []otassets.Observation
	var merged []string
	for _, k := range keys {
		h := hs[k]
		o := old[k]
		for _, p := range o.protos {
			h.protocols[p] = true
		}
		for _, x := range o.srcs {
			h.sources[x] = true
		}
		if h.hostname == "" {
			h.hostname = o.name
		}
		protos, srcs := setList(h.protocols), setList(h.sources)
		sum := sha256.Sum256([]byte(h.mac + "|" + h.ip + "|" + h.hostname + "|" + strings.Join(protos, ",") + "|" + h.info["lldp_capabilities"]))
		fp := hex.EncodeToString(sum[:8])
		due := o.merged == nil || o.fp != fp || now.Sub(*o.merged) > 6*time.Hour
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO ot_ids_hosts (org_id, key, mac, ip, hostname, info, sources, protocols, sensor_id, first_seen, last_seen, fingerprint)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
			ON CONFLICT (org_id, key) DO UPDATE SET hostname = EXCLUDED.hostname, info = ot_ids_hosts.info || EXCLUDED.info, sources = EXCLUDED.sources,
				protocols = EXCLUDED.protocols, sensor_id = EXCLUDED.sensor_id, last_seen = GREATEST(ot_ids_hosts.last_seen, EXCLUDED.last_seen),
				fingerprint = EXCLUDED.fingerprint, seen_at = NOW()`,
			org, k, h.mac, h.ip, h.hostname, jsonOf(h.info), jsonOf(srcs), jsonOf(protos), sensor, h.first, h.last, fp); err != nil {
			return err
		}
		if !due || (h.ip != "" && !Plant(h.ip)) {
			continue
		}
		role := ""
		for _, p := range protos {
			if r := rolesOfServer[p]; r != "" {
				role = r
			}
		}
		if caps := h.info["lldp_capabilities"]; role == "" && caps != "" {
			switch {
			case strings.Contains(caps, "router"):
				role = "router"
			case strings.Contains(caps, "bridge"):
				role = "switch"
			case strings.Contains(caps, "wlan_ap"):
				role = "wireless"
			}
		}
		ob := otassets.Observation{Source: otassets.SourcePassive, SourceRef: fmt.Sprintf("sensor:%d", sensor), At: h.last,
			Fields: map[string]string{"ip": h.ip, "mac": h.mac, "hostname": h.hostname, "role": role}, Protocols: protos}
		for _, p := range h.ports {
			ob.Ports = append(ob.Ports, p)
		}
		sort.Slice(ob.Ports, func(i, j int) bool { return ob.Ports[i].Port < ob.Ports[j].Port })
		data := map[string]interface{}{"sources": srcs}
		for k, v := range h.info {
			data[k] = v
		}
		ob.Data = data
		obs = append(obs, ob)
		merged = append(merged, k)
	}
	if _, err := s.assets().ApplyPassive(ctx, org, obs, flows, "ot-ids"); err != nil {
		return err
	}
	if len(merged) > 0 {
		if _, err := s.DB.ExecContext(ctx, `UPDATE ot_ids_hosts SET merged_at = $3 WHERE org_id = $1 AND key = ANY($2)`, org, pq.Array(merged), now); err != nil {
			return err
		}
	}
	return nil
}
