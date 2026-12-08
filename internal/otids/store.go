package otids

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/otassets"
)

// Errors.
var (
	ErrNotFound  = errors.New("not found")
	ErrForbidden = errors.New("forbidden")
	// ErrNoIncidents: no NIS2 incident module is wired.
	ErrNoIncidents = errors.New("no incident module")
)

// ValidationError is a request that cannot be done as asked.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(f string, a ...interface{}) error { return &ValidationError{Msg: fmt.Sprintf(f, a...)} }

// IsValidation reports a validation error.
func IsValidation(err error) bool {
	var v *ValidationError
	return errors.As(err, &v)
}

// Actor is who calls (otassets.Actor: Writer for an administrator or an
// assessor of the organization).
type Actor = otassets.Actor

// AlarmSink files the alarms of detections through the path every alarm
// takes (core-api wires it: alarm_events, notifications, escalation).
type AlarmSink interface {
	Open(ctx context.Context, tagID int, severity, message string, value float64, at time.Time) (int, error)
	Ack(ctx context.Context, eventID int, by, comment string) error
	Clear(ctx context.Context, eventID int, message string) error
}

// IncidentOpener opens an incident of the NIS2 incident module for a
// detection and answers its id. Nil until such a module registers one:
// the IDS does not depend on it.
type IncidentOpener func(ctx context.Context, org int, d *Detection) (int64, error)

var incidentOpener atomic.Pointer[IncidentOpener]

// SetIncidentOpener wires (nil: unwires) the incident module.
func SetIncidentOpener(f IncidentOpener) {
	if f == nil {
		incidentOpener.Store(nil)
		return
	}
	incidentOpener.Store(&f)
}

// IncidentsAvailable reports whether an incident module is wired.
func IncidentsAvailable() bool { return incidentOpener.Load() != nil }

// Store is the IDS's data.
type Store struct {
	DB     *sql.DB
	Assets *otassets.Store
	Alarms AlarmSink
	Now    func() time.Time
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Store) assets() *otassets.Store {
	if s.Assets != nil {
		return s.Assets
	}
	return &otassets.Store{DB: s.DB, Now: s.Now}
}

type scanner interface{ Scan(...interface{}) error }

func jsonOf(v interface{}) []byte {
	b, _ := json.Marshal(v)
	return b
}

// ---- sensors -----------------------------------------------------------------

// Sensor is a passive sensor of an organization.
type Sensor struct {
	ID          int64                  `json:"id"`
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	AreaID      *int                   `json:"area_id"`
	AreaName    string                 `json:"area_name"`
	ZoneID      *int64                 `json:"zone_id"`
	ZoneName    string                 `json:"zone_name"`
	TokenHint   string                 `json:"token_hint"`
	CertSHA256  string                 `json:"cert_sha256"`
	Enabled     bool                   `json:"enabled"`
	AlarmTagID  *int                   `json:"alarm_tag_id"`
	LastSeenAt  *time.Time             `json:"last_seen_at"`
	LastBatchTo *time.Time             `json:"last_batch_to"`
	LastIP      string                 `json:"last_ip"`
	Version     string                 `json:"version"`
	Stats       map[string]interface{} `json:"stats"`
	Batches     int64                  `json:"batches"`
	Health      string                 `json:"health"` // online | stale | offline | never | disabled
	CreatedBy   string                 `json:"created_by"`
	CreatedAt   time.Time              `json:"created_at"`
	// Token is answered once, when made or rotated.
	Token string `json:"token,omitempty"`
}

const sensorCols = `x.id, x.name, x.description, x.area_id, COALESCE(ar.name, ''), x.zone_id, COALESCE(z.name, ''), x.token_hint, x.cert_sha256,
	x.enabled, x.alarm_tag_id, x.last_seen_at, x.last_batch_to, x.last_ip, x.version, x.stats, x.batches, x.created_by, x.created_at`

const sensorFrom = ` FROM ot_ids_sensors x LEFT JOIN areas ar ON ar.id = x.area_id LEFT JOIN ot_zones z ON z.id = x.zone_id `

func (s *Store) scanSensor(r scanner, offline time.Duration) (*Sensor, error) {
	var x Sensor
	var area, tag sql.NullInt64
	var zone sql.NullInt64
	var last, batchTo sql.NullTime
	var stats []byte
	if err := r.Scan(&x.ID, &x.Name, &x.Description, &area, &x.AreaName, &zone, &x.ZoneName, &x.TokenHint, &x.CertSHA256, &x.Enabled, &tag,
		&last, &batchTo, &x.LastIP, &x.Version, &stats, &x.Batches, &x.CreatedBy, &x.CreatedAt); err != nil {
		return nil, err
	}
	if area.Valid {
		v := int(area.Int64)
		x.AreaID = &v
	}
	if tag.Valid {
		v := int(tag.Int64)
		x.AlarmTagID = &v
	}
	if zone.Valid {
		v := zone.Int64
		x.ZoneID = &v
	}
	if last.Valid {
		x.LastSeenAt = &last.Time
	}
	if batchTo.Valid {
		x.LastBatchTo = &batchTo.Time
	}
	_ = json.Unmarshal(stats, &x.Stats)
	if x.Stats == nil {
		x.Stats = map[string]interface{}{}
	}
	switch {
	case !x.Enabled:
		x.Health = "disabled"
	case x.LastSeenAt == nil:
		x.Health = "never"
	case s.now().Sub(*x.LastSeenAt) <= offline:
		x.Health = "online"
	case s.now().Sub(*x.LastSeenAt) <= 6*offline:
		x.Health = "stale"
	default:
		x.Health = "offline"
	}
	return &x, nil
}

// Sensors lists the organization's sensors.
func (s *Store) Sensors(ctx context.Context, org int) ([]Sensor, error) {
	st, err := s.Settings(ctx, org)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+sensorCols+sensorFrom+` WHERE x.org_id = $1 ORDER BY x.name, x.id`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Sensor{}
	for rows.Next() {
		x, err := s.scanSensor(rows, time.Duration(st.OfflineMinutes)*time.Minute)
		if err != nil {
			return nil, err
		}
		out = append(out, *x)
	}
	return out, rows.Err()
}

// Sensor answers one sensor.
func (s *Store) Sensor(ctx context.Context, org int, id int64) (*Sensor, error) {
	st, err := s.Settings(ctx, org)
	if err != nil {
		return nil, err
	}
	x, err := s.scanSensor(s.DB.QueryRowContext(ctx, `SELECT `+sensorCols+sensorFrom+` WHERE x.org_id = $1 AND x.id = $2`, org, id),
		time.Duration(st.OfflineMinutes)*time.Minute)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return x, err
}

// SensorInput is a sensor's settings.
type SensorInput struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	AreaID      *int    `json:"area_id"`
	ZoneID      *int64  `json:"zone_id"`
	Enabled     *bool   `json:"enabled"`
	CertSHA256  *string `json:"cert_sha256"`
}

func newToken() (string, string, string) {
	var b [24]byte
	_, _ = rand.Read(b[:])
	tok := "oes_" + base64.RawURLEncoding.EncodeToString(b[:])
	return tok, HashToken(tok), tok[:8] + "…" + tok[len(tok)-4:]
}

// HashToken is how a token is kept.
func HashToken(tok string) string {
	h := sha256.Sum256([]byte(strings.TrimSpace(tok)))
	return hex.EncodeToString(h[:])
}

func normCert(s string) (string, error) {
	s = strings.ToLower(strings.NewReplacer(":", "", " ", "").Replace(strings.TrimSpace(s)))
	if s == "" {
		return "", nil
	}
	if len(s) != 64 {
		return "", invalid("cert_sha256: the SHA-256 fingerprint of the client certificate (64 hex digits)")
	}
	if _, err := hex.DecodeString(s); err != nil {
		return "", invalid("cert_sha256: hex digits")
	}
	return s, nil
}

func (s *Store) checkRefs(ctx context.Context, org int, area *int, zone *int64) error {
	if area != nil && *area > 0 {
		var ok bool
		if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM areas a JOIN sites si ON si.id = a.site_id WHERE a.id = $1 AND si.org_id = $2)`,
			*area, org).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return invalid("area_id: not an area of this organization")
		}
	}
	if zone != nil && *zone > 0 {
		var ok bool
		if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM ot_zones WHERE id = $1 AND org_id = $2)`, *zone, org).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return invalid("zone_id: not a zone of this organization")
		}
	}
	return nil
}

func nullInt(p *int) interface{} {
	if p == nil || *p <= 0 {
		return nil
	}
	return *p
}

func nullInt64(p *int64) interface{} {
	if p == nil || *p <= 0 {
		return nil
	}
	return *p
}

// CreateSensor registers a sensor and answers its token (shown once). The
// first sensor of an organization starts its learning period.
func (s *Store) CreateSensor(ctx context.Context, org int, in *SensorInput, a *Actor) (*Sensor, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	if in.Name == nil || strings.TrimSpace(*in.Name) == "" || len(*in.Name) > 120 {
		return nil, invalid("name: 1 to 120 characters")
	}
	if err := s.checkRefs(ctx, org, in.AreaID, in.ZoneID); err != nil {
		return nil, err
	}
	cert := ""
	if in.CertSHA256 != nil {
		var err error
		if cert, err = normCert(*in.CertSHA256); err != nil {
			return nil, err
		}
	}
	desc := ""
	if in.Description != nil {
		desc = *in.Description
	}
	tok, hash, hint := newToken()
	var id int64
	if err := s.DB.QueryRowContext(ctx, `INSERT INTO ot_ids_sensors (org_id, name, description, area_id, zone_id, token_hash, token_hint, cert_sha256, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`, org, strings.TrimSpace(*in.Name), desc, nullInt(in.AreaID), nullInt64(in.ZoneID),
		hash, hint, cert, a.Username).Scan(&id); err != nil {
		return nil, err
	}
	st, err := s.Settings(ctx, org)
	if err != nil {
		return nil, err
	}
	if st.LearningStartedAt == nil && st.LearningDays > 0 {
		now := s.now()
		if _, err = s.DB.ExecContext(ctx, `UPDATE ot_ids_settings SET learning_started_at = $2, learning_until = $3 WHERE org_id = $1`,
			org, now, now.Add(time.Duration(st.LearningDays)*24*time.Hour)); err != nil {
			return nil, err
		}
	}
	x, err := s.Sensor(ctx, org, id)
	if err != nil {
		return nil, err
	}
	x.Token = tok
	return x, nil
}

// UpdateSensor changes a sensor.
func (s *Store) UpdateSensor(ctx context.Context, org int, id int64, in *SensorInput, a *Actor) (*Sensor, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	cur, err := s.Sensor(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if err = s.checkRefs(ctx, org, in.AreaID, in.ZoneID); err != nil {
		return nil, err
	}
	name, desc, enabled, cert := cur.Name, cur.Description, cur.Enabled, cur.CertSHA256
	area, zone := nullInt(cur.AreaID), nullInt64(cur.ZoneID)
	if in.Name != nil {
		if strings.TrimSpace(*in.Name) == "" || len(*in.Name) > 120 {
			return nil, invalid("name: 1 to 120 characters")
		}
		name = strings.TrimSpace(*in.Name)
	}
	if in.Description != nil {
		desc = *in.Description
	}
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	if in.CertSHA256 != nil {
		if cert, err = normCert(*in.CertSHA256); err != nil {
			return nil, err
		}
	}
	if in.AreaID != nil {
		area = nullInt(in.AreaID)
	}
	if in.ZoneID != nil {
		zone = nullInt64(in.ZoneID)
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE ot_ids_sensors SET name = $3, description = $4, area_id = $5, zone_id = $6, enabled = $7, cert_sha256 = $8,
		updated_at = NOW(), alarm_tag_id = CASE WHEN area_id IS DISTINCT FROM $5 THEN NULL ELSE alarm_tag_id END WHERE org_id = $1 AND id = $2`,
		org, id, name, desc, area, zone, enabled, cert); err != nil {
		return nil, err
	}
	return s.Sensor(ctx, org, id)
}

// RotateToken gives a sensor a new token (the old one stops working).
func (s *Store) RotateToken(ctx context.Context, org int, id int64, a *Actor) (*Sensor, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	tok, hash, hint := newToken()
	res, err := s.DB.ExecContext(ctx, `UPDATE ot_ids_sensors SET token_hash = $3, token_hint = $4, updated_at = NOW() WHERE org_id = $1 AND id = $2`,
		org, id, hash, hint)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	x, err := s.Sensor(ctx, org, id)
	if err != nil {
		return nil, err
	}
	x.Token = tok
	return x, nil
}

// DeleteSensor removes a sensor (its detections stay).
func (s *Store) DeleteSensor(ctx context.Context, org int, id int64, a *Actor) error {
	if !a.Writer {
		return ErrForbidden
	}
	res, err := s.DB.ExecContext(ctx, `DELETE FROM ot_ids_sensors WHERE org_id = $1 AND id = $2`, org, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SensorAuth is a sensor authenticated by its token.
type SensorAuth struct {
	ID         int64
	OrgID      int
	Name       string
	Enabled    bool
	CertSHA256 string
}

// Authenticate finds the sensor of a token.
func (s *Store) Authenticate(ctx context.Context, token string) (*SensorAuth, error) {
	token = strings.TrimSpace(token)
	if !strings.HasPrefix(token, "oes_") {
		return nil, ErrNotFound
	}
	var x SensorAuth
	err := s.DB.QueryRowContext(ctx, `SELECT id, org_id, name, enabled, cert_sha256 FROM ot_ids_sensors WHERE token_hash = $1`, HashToken(token)).
		Scan(&x.ID, &x.OrgID, &x.Name, &x.Enabled, &x.CertSHA256)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &x, nil
}

// ---- settings -----------------------------------------------------------------

// Settings are the IDS's settings of an organization.
type Settings struct {
	LearningDays        int        `json:"learning_days"`
	LearningStartedAt   *time.Time `json:"learning_started_at"`
	LearningUntil       *time.Time `json:"learning_until"`
	Learning            bool       `json:"learning"`
	OffHours            bool       `json:"off_hours"`
	ScanTargets         int        `json:"scan_targets"`
	ScanHosts           int        `json:"scan_hosts"`
	AlarmMinSeverity    string     `json:"alarm_min_severity"`
	IncidentMinSeverity string     `json:"incident_min_severity"`
	OfflineMinutes      int        `json:"offline_minutes"`
	RetentionDays       int        `json:"retention_days"`
	IncidentsAvailable  bool       `json:"incidents_available"`
	UpdatedBy           string     `json:"updated_by"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

// Settings answers the organization's settings (made with the defaults).
func (s *Store) Settings(ctx context.Context, org int) (*Settings, error) {
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO ot_ids_settings (org_id) VALUES ($1) ON CONFLICT DO NOTHING`, org); err != nil {
		return nil, err
	}
	var x Settings
	var started, until sql.NullTime
	if err := s.DB.QueryRowContext(ctx, `SELECT learning_days, learning_started_at, learning_until, off_hours, scan_targets, scan_hosts, alarm_min_severity,
		incident_min_severity, offline_minutes, retention_days, updated_by, updated_at FROM ot_ids_settings WHERE org_id = $1`, org).
		Scan(&x.LearningDays, &started, &until, &x.OffHours, &x.ScanTargets, &x.ScanHosts, &x.AlarmMinSeverity, &x.IncidentMinSeverity,
			&x.OfflineMinutes, &x.RetentionDays, &x.UpdatedBy, &x.UpdatedAt); err != nil {
		return nil, err
	}
	if started.Valid {
		x.LearningStartedAt = &started.Time
	}
	if until.Valid {
		x.LearningUntil = &until.Time
		x.Learning = until.Time.After(s.now())
	}
	x.IncidentsAvailable = IncidentsAvailable() && modules.Enabled(ctx, s.DB, org, modules.NIS2Incidents)
	return &x, nil
}

// SettingsInput changes the settings.
type SettingsInput struct {
	LearningDays        *int    `json:"learning_days"`
	OffHours            *bool   `json:"off_hours"`
	ScanTargets         *int    `json:"scan_targets"`
	ScanHosts           *int    `json:"scan_hosts"`
	AlarmMinSeverity    *string `json:"alarm_min_severity"`
	IncidentMinSeverity *string `json:"incident_min_severity"`
	OfflineMinutes      *int    `json:"offline_minutes"`
	RetentionDays       *int    `json:"retention_days"`
}

func validSeverity(s string) bool { return s == "none" || SeverityRank(s) < len(Severities) }

// SaveSettings changes the settings.
//
//nolint:gocyclo // one check per field
func (s *Store) SaveSettings(ctx context.Context, org int, in *SettingsInput, a *Actor) (*Settings, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	cur, err := s.Settings(ctx, org)
	if err != nil {
		return nil, err
	}
	x := *cur
	if in.LearningDays != nil {
		if *in.LearningDays < 0 || *in.LearningDays > 90 {
			return nil, invalid("learning_days: 0 to 90")
		}
		x.LearningDays = *in.LearningDays
	}
	if in.OffHours != nil {
		x.OffHours = *in.OffHours
	}
	if in.ScanTargets != nil {
		if *in.ScanTargets < 3 || *in.ScanTargets > 10000 {
			return nil, invalid("scan_targets: 3 to 10000")
		}
		x.ScanTargets = *in.ScanTargets
	}
	if in.ScanHosts != nil {
		if *in.ScanHosts < 3 || *in.ScanHosts > 10000 {
			return nil, invalid("scan_hosts: 3 to 10000")
		}
		x.ScanHosts = *in.ScanHosts
	}
	if in.AlarmMinSeverity != nil {
		if !validSeverity(*in.AlarmMinSeverity) {
			return nil, invalid("alarm_min_severity: info, warning, high, critical or none")
		}
		x.AlarmMinSeverity = *in.AlarmMinSeverity
	}
	if in.IncidentMinSeverity != nil {
		if !validSeverity(*in.IncidentMinSeverity) {
			return nil, invalid("incident_min_severity: info, warning, high, critical or none")
		}
		x.IncidentMinSeverity = *in.IncidentMinSeverity
	}
	if in.OfflineMinutes != nil {
		if *in.OfflineMinutes < 2 || *in.OfflineMinutes > 1440 {
			return nil, invalid("offline_minutes: 2 to 1440")
		}
		x.OfflineMinutes = *in.OfflineMinutes
	}
	if in.RetentionDays != nil {
		if *in.RetentionDays < 30 || *in.RetentionDays > 3650 {
			return nil, invalid("retention_days: 30 to 3650")
		}
		x.RetentionDays = *in.RetentionDays
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE ot_ids_settings SET learning_days = $2, off_hours = $3, scan_targets = $4, scan_hosts = $5,
		alarm_min_severity = $6, incident_min_severity = $7, offline_minutes = $8, retention_days = $9, updated_by = $10, updated_at = NOW()
		WHERE org_id = $1`, org, x.LearningDays, x.OffHours, x.ScanTargets, x.ScanHosts, x.AlarmMinSeverity, x.IncidentMinSeverity,
		x.OfflineMinutes, x.RetentionDays, a.Username); err != nil {
		return nil, err
	}
	return s.Settings(ctx, org)
}

// Learn starts (days > 0) or ends (days 0) a learning period, of the
// organization or of one zone. forget drops what was learned of it before
// (the entries a person accepted stay).
func (s *Store) Learn(ctx context.Context, org int, zone int64, days int, forget bool, a *Actor) (*Settings, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	if days < 0 || days > 90 {
		return nil, invalid("days: 0 to 90")
	}
	if _, err := s.Settings(ctx, org); err != nil {
		return nil, err
	}
	now := s.now()
	until := now.Add(time.Duration(days) * 24 * time.Hour)
	if zone > 0 {
		if err := s.checkRefs(ctx, org, nil, &zone); err != nil {
			return nil, err
		}
		if days == 0 {
			if _, err := s.DB.ExecContext(ctx, `DELETE FROM ot_ids_zone_learning WHERE org_id = $1 AND zone_id = $2`, org, zone); err != nil {
				return nil, err
			}
		} else if _, err := s.DB.ExecContext(ctx, `INSERT INTO ot_ids_zone_learning (org_id, zone_id, until) VALUES ($1, $2, $3)
			ON CONFLICT (org_id, zone_id) DO UPDATE SET until = EXCLUDED.until`, org, zone, until); err != nil {
			return nil, err
		}
		if forget && days > 0 {
			if _, err := s.DB.ExecContext(ctx, `DELETE FROM ot_ids_baseline WHERE org_id = $1 AND zone_id = $2 AND origin = 'learned'`, org, zone); err != nil {
				return nil, err
			}
		}
		return s.Settings(ctx, org)
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE ot_ids_settings SET learning_started_at = CASE WHEN $2 > 0 THEN $3 ELSE learning_started_at END,
		learning_until = $4, updated_by = $5, updated_at = NOW() WHERE org_id = $1`, org, days, now, until, a.Username); err != nil {
		return nil, err
	}
	if forget && days > 0 {
		if _, err := s.DB.ExecContext(ctx, `DELETE FROM ot_ids_baseline WHERE org_id = $1 AND origin = 'learned'`, org); err != nil {
			return nil, err
		}
	}
	return s.Settings(ctx, org)
}

// ZoneLearning lists the zones in a learning period of their own.
func (s *Store) ZoneLearning(ctx context.Context, org int) (map[int64]time.Time, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT zone_id, until FROM ot_ids_zone_learning WHERE org_id = $1 AND until > $2`, org, s.now())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int64]time.Time{}
	for rows.Next() {
		var z int64
		var t time.Time
		if err := rows.Scan(&z, &t); err != nil {
			return nil, err
		}
		out[z] = t
	}
	return out, rows.Err()
}
