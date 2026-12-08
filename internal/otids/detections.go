package otids

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
)

// Detection is a departure from the expected behaviour.
type Detection struct {
	ID             int64                  `json:"id"`
	SensorID       *int64                 `json:"sensor_id"`
	SensorName     string                 `json:"sensor_name"`
	Kind           string                 `json:"kind"`
	Severity       string                 `json:"severity"`
	Status         string                 `json:"status"`
	Title          string                 `json:"title"`
	SrcIP          string                 `json:"src_ip"`
	DstIP          string                 `json:"dst_ip"`
	SrcAssetID     *int64                 `json:"src_asset_id"`
	SrcAssetName   string                 `json:"src_asset_name"`
	DstAssetID     *int64                 `json:"dst_asset_id"`
	DstAssetName   string                 `json:"dst_asset_name"`
	SrcZoneID      *int64                 `json:"src_zone_id"`
	SrcZoneName    string                 `json:"src_zone_name"`
	DstZoneID      *int64                 `json:"dst_zone_id"`
	DstZoneName    string                 `json:"dst_zone_name"`
	Protocol       string                 `json:"protocol"`
	Port           int                    `json:"port"`
	Transport      string                 `json:"transport"`
	Code           string                 `json:"code"`
	Evidence       map[string]interface{} `json:"evidence"`
	Occurrences    int64                  `json:"occurrences"`
	FirstSeen      time.Time              `json:"first_seen"`
	LastSeen       time.Time              `json:"last_seen"`
	AlarmEventID   *int                   `json:"alarm_event_id"`
	IncidentID     *int64                 `json:"incident_id"`
	AcknowledgedBy string                 `json:"acknowledged_by"`
	AcknowledgedAt *time.Time             `json:"acknowledged_at"`
	ResolvedBy     string                 `json:"resolved_by"`
	ResolvedAt     *time.Time             `json:"resolved_at"`
	Note           string                 `json:"note"`
	DedupeKey      string                 `json:"-"`
}

const detCols = `d.id, d.sensor_id, COALESCE(sn.name, ''), d.kind, d.severity, d.status, d.title, d.src_ip, d.dst_ip, d.src_asset_id, COALESCE(sa.name, ''),
	d.dst_asset_id, COALESCE(da.name, ''), d.src_zone_id, COALESCE(sz.name, ''), d.dst_zone_id, COALESCE(dz.name, ''), d.protocol, d.port, d.transport,
	d.code, d.evidence, d.occurrences, d.first_seen, d.last_seen, d.alarm_event_id, d.incident_id, d.acknowledged_by, d.acknowledged_at, d.resolved_by,
	d.resolved_at, d.note, d.dedupe_key`

const detFrom = ` FROM ot_ids_detections d LEFT JOIN ot_ids_sensors sn ON sn.id = d.sensor_id
	LEFT JOIN ot_assets sa ON sa.id = d.src_asset_id LEFT JOIN ot_assets da ON da.id = d.dst_asset_id
	LEFT JOIN ot_zones sz ON sz.id = d.src_zone_id LEFT JOIN ot_zones dz ON dz.id = d.dst_zone_id `

func n64p(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	x := v.Int64
	return &x
}

func scanDetection(r scanner) (*Detection, error) {
	var d Detection
	var sensor, sa, da, sz, dz, inc sql.NullInt64
	var alarm sql.NullInt64
	var ack, res sql.NullTime
	var ev []byte
	if err := r.Scan(&d.ID, &sensor, &d.SensorName, &d.Kind, &d.Severity, &d.Status, &d.Title, &d.SrcIP, &d.DstIP, &sa, &d.SrcAssetName, &da,
		&d.DstAssetName, &sz, &d.SrcZoneName, &dz, &d.DstZoneName, &d.Protocol, &d.Port, &d.Transport, &d.Code, &ev, &d.Occurrences, &d.FirstSeen,
		&d.LastSeen, &alarm, &inc, &d.AcknowledgedBy, &ack, &d.ResolvedBy, &res, &d.Note, &d.DedupeKey); err != nil {
		return nil, err
	}
	d.SensorID, d.SrcAssetID, d.DstAssetID, d.SrcZoneID, d.DstZoneID, d.IncidentID = n64p(sensor), n64p(sa), n64p(da), n64p(sz), n64p(dz), n64p(inc)
	if alarm.Valid {
		v := int(alarm.Int64)
		d.AlarmEventID = &v
	}
	if ack.Valid {
		d.AcknowledgedAt = &ack.Time
	}
	if res.Valid {
		d.ResolvedAt = &res.Time
	}
	_ = json.Unmarshal(ev, &d.Evidence)
	if d.Evidence == nil {
		d.Evidence = map[string]interface{}{}
	}
	return &d, nil
}

// Detection answers one detection.
func (s *Store) Detection(ctx context.Context, org int, id int64) (*Detection, error) {
	d, err := scanDetection(s.DB.QueryRowContext(ctx, `SELECT `+detCols+detFrom+` WHERE d.org_id = $1 AND d.id = $2`, org, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return d, err
}

// DetectionFilter narrows the list.
type DetectionFilter struct {
	Status   string // comma-separated; "active" = open,acknowledged
	Kind     string
	Severity string // at least
	SensorID int64
	ZoneID   int64
	AssetID  int64
	Q        string
	Since    *time.Time
	Limit    int
	Offset   int
}

// Detections lists detections, latest first, and how many match.
func (s *Store) Detections(ctx context.Context, org int, f *DetectionFilter) ([]Detection, int, error) {
	where := []string{"d.org_id = $1"}
	args := []interface{}{org}
	add := func(cond string, v interface{}) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", fmt.Sprintf("$%d", len(args))))
	}
	if f.Status != "" {
		st := strings.ReplaceAll(f.Status, "active", "open,acknowledged")
		add("d.status = ANY(string_to_array(?, ','))", st)
	}
	if f.Kind != "" {
		add("d.kind = ANY(string_to_array(?, ','))", f.Kind)
	}
	if f.Severity != "" {
		var sev []string
		for i := SeverityRank(f.Severity); i < len(Severities); i++ {
			sev = append(sev, Severities[i])
		}
		add("d.severity = ANY(string_to_array(?, ','))", strings.Join(sev, ","))
	}
	if f.SensorID > 0 {
		add("d.sensor_id = ?", f.SensorID)
	}
	if f.ZoneID > 0 {
		add("(d.src_zone_id = ? OR d.dst_zone_id = ?)", f.ZoneID)
	}
	if f.AssetID > 0 {
		add("(d.src_asset_id = ? OR d.dst_asset_id = ?)", f.AssetID)
	}
	if q := strings.TrimSpace(f.Q); q != "" {
		add("(d.title ILIKE ? OR d.src_ip ILIKE ? OR d.dst_ip ILIKE ?)", "%"+q+"%")
	}
	if f.Since != nil {
		add("d.last_seen >= ?", *f.Since)
	}
	w := " WHERE " + strings.Join(where, " AND ")
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM ot_ids_detections d`+w, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := f.Limit
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	args = append(args, limit, f.Offset)
	rows, err := s.DB.QueryContext(ctx, `SELECT `+detCols+detFrom+w+fmt.Sprintf(` ORDER BY d.status IN ('open','acknowledged') DESC, d.last_seen DESC, d.id DESC
		LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	out := []Detection{}
	for rows.Next() {
		d, err := scanDetection(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *d)
	}
	return out, total, rows.Err()
}

// Actions on a detection.
const (
	ActAcknowledge = "acknowledge"
	ActWhitelist   = "whitelist"
	ActClose       = "close"
	ActReopen      = "reopen"
)

// Act acknowledges, accepts as expected behaviour ("aggiungi al
// comportamento atteso"), closes or reopens a detection.
//
//nolint:gocyclo // one case per action
func (s *Store) Act(ctx context.Context, org int, id int64, action, note string, a *Actor) (*Detection, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	d, err := s.Detection(ctx, org, id)
	if err != nil {
		return nil, err
	}
	note = strings.TrimSpace(note)
	active := d.Status == "open" || d.Status == "acknowledged"
	switch action {
	case ActAcknowledge:
		if d.Status != "open" {
			return nil, invalid("only an open detection is acknowledged")
		}
		if _, err := s.DB.ExecContext(ctx, `UPDATE ot_ids_detections SET status = 'acknowledged', acknowledged_by = $3, acknowledged_at = NOW(),
			note = CASE WHEN $4 <> '' THEN $4 ELSE note END WHERE org_id = $1 AND id = $2`, org, id, a.Username, note); err != nil {
			return nil, err
		}
		if d.AlarmEventID != nil && s.Alarms != nil {
			if err := s.Alarms.Ack(ctx, *d.AlarmEventID, a.Username, note); err != nil {
				log.Printf("[OT-IDS] detection %d alarm ack: %v", id, err)
			}
		}
	case ActWhitelist, ActClose:
		if !active {
			return nil, invalid("the detection is not open")
		}
		status := "closed"
		if action == ActWhitelist {
			if d.Kind == KindOffline {
				return nil, invalid("a sensor that stopped reporting is not an expected behaviour: close it")
			}
			if err := s.accept(ctx, org, d, note, a); err != nil {
				return nil, err
			}
			status = "whitelisted"
		}
		if _, err := s.DB.ExecContext(ctx, `UPDATE ot_ids_detections SET status = $3, resolved_by = $4, resolved_at = NOW(),
			note = CASE WHEN $5 <> '' THEN $5 ELSE note END WHERE org_id = $1 AND id = $2`, org, id, status, a.Username, note); err != nil {
			return nil, err
		}
		s.clearAlarm(ctx, d, a.Username)
	case ActReopen:
		if active {
			return nil, invalid("the detection is open")
		}
		var busy bool
		if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM ot_ids_detections WHERE org_id = $1 AND dedupe_key = $2 AND status IN ('open','acknowledged'))`,
			org, d.DedupeKey).Scan(&busy); err != nil {
			return nil, err
		}
		if busy {
			return nil, invalid("the same cause has an open detection already")
		}
		if _, err := s.DB.ExecContext(ctx, `UPDATE ot_ids_detections SET status = 'open', resolved_by = '', resolved_at = NULL WHERE org_id = $1 AND id = $2`,
			org, id); err != nil {
			return nil, err
		}
	default:
		return nil, invalid("action: acknowledge, whitelist, close or reopen")
	}
	return s.Detection(ctx, org, id)
}

func (s *Store) clearAlarm(ctx context.Context, d *Detection, by string) {
	if d.AlarmEventID == nil || s.Alarms == nil {
		return
	}
	if err := s.Alarms.Clear(ctx, *d.AlarmEventID, "IDS: "+d.Title+" — chiuso da "+by); err != nil {
		log.Printf("[OT-IDS] detection %d alarm clear: %v", d.ID, err)
	}
}

// accept adds what a detection saw to the expected behaviour.
func (s *Store) accept(ctx context.Context, org int, d *Detection, note string, a *Actor) error {
	zone := d.SrcZoneID
	if zone == nil {
		zone = d.DstZoneID
	}
	type entry struct{ kind, key, code, name, category string }
	var es []entry
	str := func(k string) string {
		if v, ok := d.Evidence[k].(string); ok {
			return v
		}
		return ""
	}
	proto := d.Protocol
	if proto == "unknown" {
		proto = ""
	}
	switch d.Kind {
	case KindNewDevice:
		for _, k := range DeviceKeys(str("mac"), d.SrcIP) {
			es = append(es, entry{kind: BDevice, key: k})
		}
	case KindNewPair:
		es = append(es, entry{kind: BPair, key: PairKey(d.SrcIP, d.DstIP)},
			entry{kind: BProtocol, key: ProtocolKey(d.SrcIP, d.DstIP, proto, d.Transport, d.Port)})
	case KindNewProtocol:
		es = append(es, entry{kind: BProtocol, key: ProtocolKey(d.SrcIP, d.DstIP, proto, d.Transport, d.Port)})
	case KindDangerousOp:
		es = append(es, entry{kind: BOp, key: OpKey(d.SrcIP, d.DstIP, d.Protocol, d.Code), code: d.Code, name: str("function"), category: str("category")})
	case KindOffHours:
		h, _ := d.Evidence["hour"].(float64)
		if _, err := s.DB.ExecContext(ctx, `UPDATE ot_ids_baseline SET hours = hours | $4, origin = 'accepted', note = $5 WHERE org_id = $1 AND kind = $2 AND key = $3`,
			org, BPair, PairKey(d.SrcIP, d.DstIP), 1<<int(h), note); err != nil {
			return err
		}
		return nil
	case KindCrossZone:
		svc := proto
		es = append(es, entry{kind: BCrossZone, key: CrossKey(d.SrcIP, d.DstIP, svc, d.Transport, d.Port)})
	case KindScan:
		es = append(es, entry{kind: BScanner, key: d.SrcIP})
	case KindIPConflict:
		es = append(es, entry{kind: BIPConflict, key: d.SrcIP})
	}
	for _, e := range es {
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO ot_ids_baseline (org_id, kind, key, zone_id, src_ip, dst_ip, protocol, port, transport, code, name, category,
				count, origin, note, created_by, first_seen, last_seen)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, 'accepted', $14, $15, $16, $17)
			ON CONFLICT (org_id, kind, key) DO UPDATE SET origin = 'accepted', note = EXCLUDED.note, created_by = EXCLUDED.created_by`,
			org, e.kind, e.key, nullInt64(zone), d.SrcIP, endpoint(d.DstIP), d.Protocol, d.Port, d.Transport, e.code, e.name, e.category,
			d.Occurrences, note, a.Username, d.FirstSeen, d.LastSeen); err != nil {
			return err
		}
	}
	return nil
}

// OpenIncident opens the NIS2 incident of a detection by hand.
func (s *Store) OpenIncident(ctx context.Context, org int, id int64, a *Actor) (*Detection, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	d, err := s.Detection(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if d.IncidentID != nil {
		return d, nil
	}
	if _, err := s.openIncident(ctx, org, d); err != nil {
		return nil, err
	}
	return s.Detection(ctx, org, id)
}

// ---- sensors that stop reporting, retention -----------------------------------

// closeOffline closes a sensor's "stopped reporting" detection.
func (s *Store) closeOffline(ctx context.Context, org int, sensor int64) error {
	rows, err := s.DB.QueryContext(ctx, `UPDATE ot_ids_detections SET status = 'closed', resolved_by = 'system', resolved_at = NOW()
		WHERE org_id = $1 AND dedupe_key = $2 AND status IN ('open','acknowledged') RETURNING alarm_event_id, title`, org, fmt.Sprintf("%s|%d", KindOffline, sensor))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var alarm sql.NullInt64
		var title string
		if err := rows.Scan(&alarm, &title); err != nil {
			return err
		}
		if alarm.Valid && s.Alarms != nil {
			_ = s.Alarms.Clear(ctx, int(alarm.Int64), "IDS: "+title+" — il sensore trasmette di nuovo")
		}
	}
	return rows.Err()
}

// CheckOffline raises a detection for each enabled sensor that reported
// once and has been silent longer than its organization allows.
func (s *Store) CheckOffline(ctx context.Context, enabled func(org int) bool) error {
	rows, err := s.DB.QueryContext(ctx, `SELECT x.org_id, x.id, x.name, x.last_seen_at, COALESCE(st.offline_minutes, 10) FROM ot_ids_sensors x
		LEFT JOIN ot_ids_settings st ON st.org_id = x.org_id
		WHERE x.enabled AND x.last_seen_at IS NOT NULL AND x.last_seen_at < $1::timestamptz - make_interval(mins => COALESCE(st.offline_minutes, 10))`, s.now())
	if err != nil {
		return err
	}
	type off struct {
		org  int
		id   int64
		name string
		last time.Time
		mins int
	}
	var list []off
	for rows.Next() {
		var o off
		if err := rows.Scan(&o.org, &o.id, &o.name, &o.last, &o.mins); err != nil {
			_ = rows.Close()
			return err
		}
		list = append(list, o)
	}
	_ = rows.Close()
	for _, o := range list {
		if enabled != nil && !enabled(o.org) {
			continue
		}
		st, err := s.Settings(ctx, o.org)
		if err != nil {
			return err
		}
		id := o.id
		c := Candidate{Kind: KindOffline, Severity: "warning", Key: fmt.Sprintf("%s|%d", KindOffline, o.id),
			Title: fmt.Sprintf("Il sensore %s non trasmette da %s", o.name, s.now().Sub(o.last).Round(time.Minute)),
			First: o.last, Last: s.now(), Count: 1, Evidence: map[string]interface{}{"last_seen_at": o.last, "offline_minutes": o.mins}}
		d, created, err := s.upsertDetection(ctx, o.org, &id, &c)
		if err != nil {
			return err
		}
		if created {
			s.raise(ctx, o.org, d, st)
		}
	}
	return nil
}

// Prune drops the batches' record after a week and the detections no
// longer open after the organization's retention.
func (s *Store) Prune(ctx context.Context) error {
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM ot_ids_batches WHERE received_at < $1`, s.now().Add(-7*24*time.Hour)); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `DELETE FROM ot_ids_detections d USING ot_ids_settings st WHERE st.org_id = d.org_id
		AND d.status IN ('closed','whitelisted') AND d.last_seen < $1::timestamptz - make_interval(days => st.retention_days)`, s.now())
	return err
}

// ---- baseline ------------------------------------------------------------------

// BaselineEntry is an expected behaviour.
type BaselineEntry struct {
	ID        int64     `json:"id"`
	Kind      string    `json:"kind"`
	Key       string    `json:"key"`
	ZoneID    *int64    `json:"zone_id"`
	ZoneName  string    `json:"zone_name"`
	SrcIP     string    `json:"src_ip"`
	SrcName   string    `json:"src_name"`
	DstIP     string    `json:"dst_ip"`
	DstName   string    `json:"dst_name"`
	Protocol  string    `json:"protocol"`
	Port      int       `json:"port"`
	Transport string    `json:"transport"`
	Code      string    `json:"code"`
	Name      string    `json:"name"`
	Category  string    `json:"category"`
	Hours     []int     `json:"hours"`
	Count     int64     `json:"count"`
	Origin    string    `json:"origin"`
	Note      string    `json:"note"`
	CreatedBy string    `json:"created_by"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
}

// BaselineFilter narrows the baseline.
type BaselineFilter struct {
	Kind   string
	ZoneID int64
	Origin string
	Q      string
	Limit  int
	Offset int
}

// Baseline lists the expected behaviour.
func (s *Store) Baseline(ctx context.Context, org int, f *BaselineFilter) ([]BaselineEntry, int, error) {
	limit := f.Limit
	if limit <= 0 || limit > 5000 {
		limit = 500
	}
	q := "%" + strings.TrimSpace(f.Q) + "%"
	w := ` WHERE b.org_id = $1 AND ($2 = '' OR b.kind = $2) AND ($3 = 0 OR b.zone_id = $3) AND ($4 = '' OR b.origin = $4)
		AND ($5 = '%%' OR b.key ILIKE $5 OR b.name ILIKE $5 OR COALESCE(sa.name, '') ILIKE $5 OR COALESCE(da.name, '') ILIKE $5)`
	from := ` FROM ot_ids_baseline b LEFT JOIN ot_zones z ON z.id = b.zone_id
		LEFT JOIN LATERAL (SELECT name FROM ot_assets WHERE org_id = b.org_id AND ip = b.src_ip AND b.src_ip <> '' ORDER BY id LIMIT 1) sa ON TRUE
		LEFT JOIN LATERAL (SELECT name FROM ot_assets WHERE org_id = b.org_id AND ip = b.dst_ip AND b.dst_ip <> '' ORDER BY id LIMIT 1) da ON TRUE`
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT count(*)`+from+w, org, f.Kind, f.ZoneID, f.Origin, q).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT b.id, b.kind, b.key, b.zone_id, COALESCE(z.name, ''), b.src_ip, COALESCE(sa.name, ''), b.dst_ip,
		COALESCE(da.name, ''), b.protocol, b.port, b.transport, b.code, b.name, b.category, b.hours, b.count, b.origin, b.note, b.created_by,
		b.first_seen, b.last_seen`+from+w+` ORDER BY b.kind, b.last_seen DESC, b.id LIMIT $6 OFFSET $7`, org, f.Kind, f.ZoneID, f.Origin, q, limit, f.Offset)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	out := []BaselineEntry{}
	for rows.Next() {
		var e BaselineEntry
		var z sql.NullInt64
		var hours int
		if err := rows.Scan(&e.ID, &e.Kind, &e.Key, &z, &e.ZoneName, &e.SrcIP, &e.SrcName, &e.DstIP, &e.DstName, &e.Protocol, &e.Port, &e.Transport,
			&e.Code, &e.Name, &e.Category, &hours, &e.Count, &e.Origin, &e.Note, &e.CreatedBy, &e.FirstSeen, &e.LastSeen); err != nil {
			return nil, 0, err
		}
		e.ZoneID, e.Hours = n64p(z), hoursList(hours)
		out = append(out, e)
	}
	return out, total, rows.Err()
}

// DeleteBaseline removes an expected behaviour: seen again, it is a
// detection (outside a learning period).
func (s *Store) DeleteBaseline(ctx context.Context, org int, id int64, a *Actor) error {
	if !a.Writer {
		return ErrForbidden
	}
	res, err := s.DB.ExecContext(ctx, `DELETE FROM ot_ids_baseline WHERE org_id = $1 AND id = $2`, org, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- summary and coverage ----------------------------------------------------

// Summary is the IDS at a glance.
type Summary struct {
	Settings   *Settings        `json:"settings"`
	Sensors    []Sensor         `json:"sensors"`
	Open       int              `json:"open"`
	BySeverity map[string]int   `json:"by_severity"`
	ByKind     map[string]int   `json:"by_kind"`
	Baseline   map[string]int   `json:"baseline"`
	Hosts      int              `json:"hosts"`
	Coverage   []ZoneCoverage   `json:"coverage"`
	Zones      map[string]int64 `json:"zones_learning_until,omitempty"`
}

// Summary answers the counts of the active detections, the sensors, the
// baseline and the coverage of the zones.
func (s *Store) Summary(ctx context.Context, org int) (*Summary, error) {
	st, err := s.Settings(ctx, org)
	if err != nil {
		return nil, err
	}
	sns, err := s.Sensors(ctx, org)
	if err != nil {
		return nil, err
	}
	out := &Summary{Settings: st, Sensors: sns, BySeverity: map[string]int{}, ByKind: map[string]int{}, Baseline: map[string]int{}}
	rows, err := s.DB.QueryContext(ctx, `SELECT severity, kind, count(*) FROM ot_ids_detections WHERE org_id = $1 AND status IN ('open','acknowledged')
		GROUP BY 1, 2`, org)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var sev, kind string
		var n int
		if err := rows.Scan(&sev, &kind, &n); err != nil {
			_ = rows.Close()
			return nil, err
		}
		out.BySeverity[sev] += n
		out.ByKind[kind] += n
		out.Open += n
	}
	_ = rows.Close()
	rows, err = s.DB.QueryContext(ctx, `SELECT kind, count(*) FROM ot_ids_baseline WHERE org_id = $1 GROUP BY 1`, org)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			_ = rows.Close()
			return nil, err
		}
		out.Baseline[k] = n
	}
	_ = rows.Close()
	if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM ot_ids_hosts WHERE org_id = $1`, org).Scan(&out.Hosts); err != nil {
		return nil, err
	}
	if out.Coverage, err = Coverage(ctx, s.DB, org, s.now()); err != nil {
		return nil, err
	}
	zl, err := s.ZoneLearning(ctx, org)
	if err != nil {
		return nil, err
	}
	if len(zl) > 0 {
		out.Zones = map[string]int64{}
		for z, t := range zl {
			out.Zones[fmt.Sprint(z)] = t.Unix()
		}
	}
	return out, nil
}

// ZoneCoverage says whether a sensor sees a zone's traffic.
type ZoneCoverage struct {
	ZoneID   int64      `json:"zone_id"`
	ZoneName string     `json:"zone_name"`
	Assets   int        `json:"assets"`
	Seen     int        `json:"seen"`
	LastSeen *time.Time `json:"last_seen"`
	Covered  bool       `json:"covered"`
}

// Coverage answers, per zone of the inventory, how many of its assets a
// sensor of the organization saw in the last 24 hours: a zone is covered
// when at least one was (the risk assessment's countermeasure "IDS").
func Coverage(ctx context.Context, db *sql.DB, org int, now time.Time) ([]ZoneCoverage, error) {
	rows, err := db.QueryContext(ctx, `SELECT z.id, z.name, count(DISTINCT a.id),
			count(DISTINCT a.id) FILTER (WHERE h.seen_at > $2), max(h.seen_at)
		FROM ot_zones z LEFT JOIN ot_assets a ON a.zone_id = z.id AND a.lifecycle <> 'decommissioned'
		LEFT JOIN ot_ids_hosts h ON h.org_id = z.org_id AND h.ip <> '' AND h.ip = a.ip
		WHERE z.org_id = $1 GROUP BY z.id, z.name ORDER BY z.name, z.id`, org, now.Add(-24*time.Hour))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []ZoneCoverage{}
	for rows.Next() {
		var c ZoneCoverage
		var last sql.NullTime
		if err := rows.Scan(&c.ZoneID, &c.ZoneName, &c.Assets, &c.Seen, &last); err != nil {
			return nil, err
		}
		if last.Valid {
			c.LastSeen = &last.Time
		}
		c.Covered = c.Seen > 0
		out = append(out, c)
	}
	return out, rows.Err()
}
