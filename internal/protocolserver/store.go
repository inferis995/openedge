package protocolserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/lib/pq"
	"golang.org/x/crypto/bcrypt"
)

func parseLabels(s string) map[string]string {
	if s == "" || s == "null" {
		return nil
	}
	var m map[string]string
	if json.Unmarshal([]byte(s), &m) != nil {
		return nil
	}
	return m
}

// ErrConflict: a port, device instance, object or name is taken.
var ErrConflict = errors.New("conflict")

// conflict turns a unique violation into ErrConflict with what clashed.
func conflict(err error) error {
	var pe *pq.Error
	if errors.As(err, &pe) && pe.Code == "23505" {
		what := pe.Constraint
		switch {
		case strings.Contains(what, "bacnet_port"):
			what = "the BACnet UDP port is used by another organization's server"
		case strings.Contains(what, "bacnet_device"):
			what = "the BACnet device instance is used by another organization's server"
		case strings.Contains(what, "opcua_port"):
			what = "the OPC UA TCP port is used by another organization's server"
		case strings.Contains(what, "points_object"):
			what = "two points have the same BACnet object"
		case strings.Contains(what, "points_name"):
			what = "two points have the same BACnet object name"
		case strings.Contains(what, "points_path"):
			what = "two points have the same OPC UA path"
		}
		return fmt.Errorf("%w: %s", ErrConflict, what)
	}
	return err
}

// SaveSettings stores an organization's settings (validated first).
func SaveSettings(ctx context.Context, db *sql.DB, s *Settings, by string) error {
	if err := s.Validate(); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `
		INSERT INTO protocol_server_settings (org_id, bacnet_enabled, bacnet_writes, bacnet_port, bacnet_device_instance,
			bacnet_device_name, bacnet_location, opcua_enabled, opcua_writes, opcua_port, opcua_allow_none,
			opcua_allow_anonymous, opcua_hostnames, updated_at, updated_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, NOW(), $14)
		ON CONFLICT (org_id) DO UPDATE SET bacnet_enabled = EXCLUDED.bacnet_enabled, bacnet_writes = EXCLUDED.bacnet_writes,
			bacnet_port = EXCLUDED.bacnet_port, bacnet_device_instance = EXCLUDED.bacnet_device_instance,
			bacnet_device_name = EXCLUDED.bacnet_device_name, bacnet_location = EXCLUDED.bacnet_location,
			opcua_enabled = EXCLUDED.opcua_enabled, opcua_writes = EXCLUDED.opcua_writes, opcua_port = EXCLUDED.opcua_port,
			opcua_allow_none = EXCLUDED.opcua_allow_none, opcua_allow_anonymous = EXCLUDED.opcua_allow_anonymous,
			opcua_hostnames = EXCLUDED.opcua_hostnames, updated_at = NOW(), updated_by = EXCLUDED.updated_by`,
		s.OrgID, s.BACnetEnabled, s.BACnetWrites, s.BACnetPort, s.BACnetDeviceInstance, s.BACnetDeviceName,
		s.BACnetLocation, s.OPCUAEnabled, s.OPCUAWrites, s.OPCUAPort, s.OPCUAAllowNone, s.OPCUAAllowAnonymous,
		strings.Join(s.OPCUAHostnames, ","), by)
	return conflict(err)
}

// tagInOrg reports whether the tag is the organization's.
func tagInOrg(ctx context.Context, tx *sql.Tx, orgID, tagID int) (bool, error) {
	var ok bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM tags t JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE t.id = $1 AND s.org_id = $2)`,
		tagID, orgID).Scan(&ok)
	return ok, err
}

// SavePoints adds or replaces points (by tag) in one transaction: all or
// none. Each is validated and its tag must be the organization's.
func SavePoints(ctx context.Context, db *sql.DB, orgID int, points []Point) error {
	for i := range points {
		if err := points[i].Validate(); err != nil {
			return fmt.Errorf("tag %d: %w", points[i].TagID, err)
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for i := range points {
		p := &points[i]
		ok, terr := tagInOrg(ctx, tx, orgID, p.TagID)
		if terr != nil {
			return terr
		}
		if !ok {
			return fmt.Errorf("tag %d: %w", p.TagID, ErrNotFound)
		}
		// Rows of the batch may swap names or objects: clear this tag's row
		// first so a uniqueness check sees the batch, not half of it.
		if _, err := tx.ExecContext(ctx, `DELETE FROM protocol_server_points WHERE org_id = $1 AND tag_id = $2`, orgID, p.TagID); err != nil {
			return err
		}
	}
	for i := range points {
		p := &points[i]
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO protocol_server_points (org_id, tag_id, bacnet_enabled, bacnet_type, bacnet_instance, bacnet_name,
				opcua_enabled, opcua_path, writable, units, cov_increment, description, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, NOW())`,
			orgID, p.TagID, p.BACnetEnabled, p.BACnetType, p.BACnetInstance, p.BACnetName, p.OPCUAEnabled,
			p.OPCUAPath, p.Writable, p.Units, p.COVIncrement, p.Description); err != nil {
			return conflict(err)
		}
	}
	return tx.Commit()
}

// DeletePoints removes points by tag (all of them for none given).
func DeletePoints(ctx context.Context, db *sql.DB, orgID int, tagIDs []int) (int64, error) {
	var res sql.Result
	var err error
	if len(tagIDs) == 0 {
		res, err = db.ExecContext(ctx, `DELETE FROM protocol_server_points WHERE org_id = $1`, orgID)
	} else {
		res, err = db.ExecContext(ctx, `DELETE FROM protocol_server_points WHERE org_id = $1 AND tag_id = ANY($2)`,
			orgID, pq.Array(tagIDs))
	}
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// minPasswordLength is the shortest password of an endpoint user: a BMS
// account is typed once and kept in a configuration, so it can be long.
const minPasswordLength = 12

func usernameRune(r rune) bool {
	return r == '.' || r == '-' || r == '_' || r == '@' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
}

func usernameOK(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !usernameRune(r) {
			return false
		}
	}
	return true
}

// SaveUser creates a user or changes one's password and permission (an
// empty password keeps the current one).
func SaveUser(ctx context.Context, db *sql.DB, orgID int, username, password string, canWrite bool) error {
	username = strings.TrimSpace(username)
	if !usernameOK(username) {
		return errors.New("user name: 1-64 letters, digits and . - _ @")
	}
	if password == "" {
		res, err := db.ExecContext(ctx, `UPDATE protocol_server_users SET can_write = $3 WHERE org_id = $1 AND username = $2`,
			orgID, username, canWrite)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errors.New("a new user needs a password")
		}
		return nil
	}
	if len(password) < minPasswordLength || len(password) > 72 {
		return fmt.Errorf("the password must be %d to 72 characters", minPasswordLength)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `
		INSERT INTO protocol_server_users (org_id, username, password_hash, can_write) VALUES ($1, $2, $3, $4)
		ON CONFLICT (org_id, username) DO UPDATE SET password_hash = EXCLUDED.password_hash, can_write = EXCLUDED.can_write`,
		orgID, username, string(hash), canWrite)
	return err
}

// DeleteUser removes a user.
func DeleteUser(ctx context.Context, db *sql.DB, orgID, id int) error {
	res, err := db.ExecContext(ctx, `DELETE FROM protocol_server_users WHERE org_id = $1 AND id = $2`, orgID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

var (
	dummyOnce sync.Once
	dummyHash []byte
)

// CheckUser verifies a user's password: whether the user may write.
func CheckUser(ctx context.Context, db *sql.DB, orgID int, username, password string) (bool, error) {
	hash, canWrite, err := UserHash(ctx, db, orgID, username)
	if err != nil {
		// The same work whether or not the user exists.
		dummyOnce.Do(func() { dummyHash, _ = bcrypt.GenerateFromPassword([]byte("no such user"), bcrypt.DefaultCost) })
		_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(password))
		return false, errors.New("bad credentials")
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return false, errors.New("bad credentials")
	}
	return canWrite, nil
}

// ClientCert is a certificate a client presented to the OPC UA endpoint.
type ClientCert struct {
	Thumbprint string `json:"thumbprint"`
	Subject    string `json:"subject"`
	Status     string `json:"status"`
	FirstSeen  string `json:"first_seen"`
	LastSeen   string `json:"last_seen"`
	DecidedBy  string `json:"decided_by"`
}

// ListClientCerts lists the trust list and the certificates awaiting a
// decision.
func ListClientCerts(ctx context.Context, db *sql.DB, orgID int) ([]ClientCert, error) {
	rows, err := db.QueryContext(ctx, `SELECT thumbprint, subject, status, first_seen::text, last_seen::text, decided_by
		FROM opcua_server_client_certs WHERE org_id = $1 ORDER BY last_seen DESC LIMIT 500`, orgID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []ClientCert{}
	for rows.Next() {
		var c ClientCert
		if err := rows.Scan(&c.Thumbprint, &c.Subject, &c.Status, &c.FirstSeen, &c.LastSeen, &c.DecidedBy); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DecideClientCert trusts or rejects a certificate (status "trusted" or
// "rejected"), or forgets it ("").
func DecideClientCert(ctx context.Context, db *sql.DB, orgID int, thumbprint, status, by string) error {
	var res sql.Result
	var err error
	switch status {
	case "":
		res, err = db.ExecContext(ctx, `DELETE FROM opcua_server_client_certs WHERE org_id = $1 AND thumbprint = $2`, orgID, thumbprint)
	case "trusted", "rejected":
		res, err = db.ExecContext(ctx, `UPDATE opcua_server_client_certs SET status = $3, decided_by = $4
			WHERE org_id = $1 AND thumbprint = $2`, orgID, thumbprint, status, by)
	default:
		return errors.New("status is trusted or rejected")
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
