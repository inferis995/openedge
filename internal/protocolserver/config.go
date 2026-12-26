// Package protocolserver is the configuration of OpenEdge's protocol
// servers (docs/modules/PROTOCOL_SERVERS.md): which tags an organization
// exposes to other supervisors, as which BACnet object and under which OPC
// UA path, read-only or writable; the servers' settings; the OPC UA
// endpoint's users. core-api edits it, services/protocol-server serves it.
//
// Tenancy: each organization has its own BACnet device (its own instance and
// UDP port) and its own OPC UA endpoint (its own TCP port, certificate,
// users and trust list). Nothing is shared between two organizations'
// servers, so one never sees another's points.
package protocolserver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Settings are an organization's servers.
type Settings struct {
	OrgID                int       `json:"org_id"`
	BACnetEnabled        bool      `json:"bacnet_enabled"`
	BACnetWrites         bool      `json:"bacnet_writes"`
	BACnetPort           int       `json:"bacnet_port"`
	BACnetDeviceInstance int       `json:"bacnet_device_instance"`
	BACnetDeviceName     string    `json:"bacnet_device_name"`
	BACnetLocation       string    `json:"bacnet_location"`
	OPCUAEnabled         bool      `json:"opcua_enabled"`
	OPCUAWrites          bool      `json:"opcua_writes"`
	OPCUAPort            int       `json:"opcua_port"`
	OPCUAAllowNone       bool      `json:"opcua_allow_none"`
	OPCUAAllowAnonymous  bool      `json:"opcua_allow_anonymous"`
	OPCUAHostnames       []string  `json:"opcua_hostnames"`
	UpdatedAt            time.Time `json:"updated_at"`
	UpdatedBy            string    `json:"updated_by"`
}

// DefaultSettings are an organization's settings before anyone touched
// them: both servers off, writes off. The device instance is made from the
// organization so two organizations do not start with the same one.
func DefaultSettings(orgID int) Settings {
	return Settings{OrgID: orgID, BACnetPort: bacnet.DefaultPort, BACnetDeviceInstance: 260000 + orgID%100000,
		BACnetDeviceName: fmt.Sprintf("OpenEdge-%d", orgID), OPCUAPort: 4840}
}

// Point is one exposed tag.
type Point struct {
	ID             int     `json:"id"`
	TagID          int     `json:"tag_id"`
	BACnetEnabled  bool    `json:"bacnet_enabled"`
	BACnetType     string  `json:"bacnet_type"`
	BACnetInstance int     `json:"bacnet_instance"`
	BACnetName     string  `json:"bacnet_name"`
	OPCUAEnabled   bool    `json:"opcua_enabled"`
	OPCUAPath      string  `json:"opcua_path"`
	Writable       bool    `json:"writable"`
	Units          string  `json:"units"`
	COVIncrement   float64 `json:"cov_increment"`
	Description    string  `json:"description"`

	// From the tag, for display and serving (not stored here).
	Alias       string            `json:"alias,omitempty"`
	DataType    string            `json:"data_type,omitempty"`
	ValueLabels map[string]string `json:"value_labels,omitempty"`
}

// User is a user of the OPC UA endpoint.
type User struct {
	ID        int       `json:"id"`
	Username  string    `json:"username"`
	CanWrite  bool      `json:"can_write"`
	CreatedAt time.Time `json:"created_at"`
}

// ErrNotFound: no such row in the organization.
var ErrNotFound = errors.New("not found")

// BACnet object types a point may be, by short name.
var objectTypes = map[string]uint16{
	"AI": bacnet.ObjectAnalogInput, "AO": bacnet.ObjectAnalogOutput, "AV": bacnet.ObjectAnalogValue,
	"BI": bacnet.ObjectBinaryInput, "BO": bacnet.ObjectBinaryOutput, "BV": bacnet.ObjectBinaryValue,
	"MSI": bacnet.ObjectMultiStateInput, "MSO": bacnet.ObjectMultiStateOutput, "MSV": bacnet.ObjectMultiStateValue,
}

// ObjectType is the BACnet object type of a short name.
func ObjectType(short string) (uint16, bool) {
	t, ok := objectTypes[strings.ToUpper(short)]
	return t, ok
}

var hostnameRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

// Validate checks settings before they are stored.
func (s *Settings) Validate() error {
	if s.BACnetPort < 1 || s.BACnetPort > 65535 || s.OPCUAPort < 1 || s.OPCUAPort > 65535 {
		return errors.New("ports must be between 1 and 65535")
	}
	if s.BACnetDeviceInstance < 0 || s.BACnetDeviceInstance >= bacnet.MaxInstance {
		return fmt.Errorf("the BACnet device instance must be between 0 and %d", bacnet.MaxInstance-1)
	}
	s.BACnetDeviceName = strings.TrimSpace(s.BACnetDeviceName)
	if s.BACnetDeviceName == "" || len(s.BACnetDeviceName) > 64 {
		return errors.New("the BACnet device name is required (64 characters at most)")
	}
	if len(s.BACnetLocation) > 128 {
		return errors.New("the BACnet location is 128 characters at most")
	}
	if len(s.OPCUAHostnames) > 8 {
		return errors.New("eight OPC UA host names at most")
	}
	for i, h := range s.OPCUAHostnames {
		h = strings.TrimSpace(h)
		if net.ParseIP(h) == nil && !hostnameRe.MatchString(h) {
			return fmt.Errorf("%q is not a host name or an IP address", h)
		}
		s.OPCUAHostnames[i] = h
	}
	if !s.BACnetEnabled {
		s.BACnetWrites = false
	}
	if !s.OPCUAEnabled {
		s.OPCUAWrites = false
	}
	return nil
}

var pathSegmentRe = regexp.MustCompile(`^[^/\x00-\x1f]{1,128}$`)

// Validate checks a point before it is stored.
func (p *Point) Validate() error {
	t, ok := ObjectType(p.BACnetType)
	if !ok {
		return fmt.Errorf("BACnet object type %q is not one of AI, AO, AV, BI, BO, BV, MSI, MSO, MSV", p.BACnetType)
	}
	p.BACnetType = strings.ToUpper(p.BACnetType)
	if p.BACnetInstance < 0 || p.BACnetInstance >= bacnet.MaxInstance {
		return fmt.Errorf("BACnet instance %d out of range", p.BACnetInstance)
	}
	p.BACnetName = strings.TrimSpace(p.BACnetName)
	if p.BACnetName == "" || len(p.BACnetName) > 255 {
		return errors.New("the BACnet object name is required (255 characters at most)")
	}
	segs := strings.Split(strings.Trim(p.OPCUAPath, "/"), "/")
	if len(segs) == 0 || len(p.OPCUAPath) > 1000 {
		return errors.New("the OPC UA path is required")
	}
	for _, seg := range segs {
		if !pathSegmentRe.MatchString(seg) {
			return fmt.Errorf("OPC UA path %q: empty or invalid segment", p.OPCUAPath)
		}
	}
	p.OPCUAPath = strings.Join(segs, "/")
	if p.Writable && !bacnet.IsCommandable(t) {
		return fmt.Errorf("%s is an input type: a writable point is AO, AV, BO, BV, MSO or MSV", p.BACnetType)
	}
	if p.COVIncrement < 0 {
		return errors.New("the COV increment cannot be negative")
	}
	if len(p.Description) > 255 || len(p.Units) > 32 {
		return errors.New("description 255 characters, units 32 at most")
	}
	return nil
}

// ---------------------------------------------------------------------------
// Reading
// ---------------------------------------------------------------------------

const settingsColumns = `org_id, bacnet_enabled, bacnet_writes, bacnet_port, bacnet_device_instance, bacnet_device_name,
	bacnet_location, opcua_enabled, opcua_writes, opcua_port, opcua_allow_none, opcua_allow_anonymous,
	opcua_hostnames, updated_at, updated_by`

func scanSettings(row interface{ Scan(...any) error }) (Settings, error) {
	var s Settings
	var hosts string
	err := row.Scan(&s.OrgID, &s.BACnetEnabled, &s.BACnetWrites, &s.BACnetPort, &s.BACnetDeviceInstance,
		&s.BACnetDeviceName, &s.BACnetLocation, &s.OPCUAEnabled, &s.OPCUAWrites, &s.OPCUAPort, &s.OPCUAAllowNone,
		&s.OPCUAAllowAnonymous, &hosts, &s.UpdatedAt, &s.UpdatedBy)
	s.OPCUAHostnames = splitHosts(hosts)
	return s, err
}

func splitHosts(s string) []string {
	out := []string{}
	for _, h := range strings.Split(s, ",") {
		if h = strings.TrimSpace(h); h != "" {
			out = append(out, h)
		}
	}
	return out
}

// LoadSettings reads an organization's settings, the defaults when it has
// none stored.
func LoadSettings(ctx context.Context, db *sql.DB, orgID int) (Settings, error) {
	s, err := scanSettings(db.QueryRowContext(ctx, `SELECT `+settingsColumns+` FROM protocol_server_settings WHERE org_id = $1`, orgID))
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultSettings(orgID), nil
	}
	return s, err
}

// EnabledSettings reads the settings of every organization with a server
// on.
func EnabledSettings(ctx context.Context, db *sql.DB) ([]Settings, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+settingsColumns+` FROM protocol_server_settings
		WHERE bacnet_enabled OR opcua_enabled ORDER BY org_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Settings
	for rows.Next() {
		s, serr := scanSettings(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// LoadPoints reads an organization's exposed points with their tags' alias,
// data type and value names. Only tags of the organization are joined: a
// point can never name another organization's tag.
func LoadPoints(ctx context.Context, db *sql.DB, orgID int) ([]Point, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT p.id, p.tag_id, p.bacnet_enabled, p.bacnet_type, p.bacnet_instance, p.bacnet_name,
		       p.opcua_enabled, p.opcua_path, p.writable, p.units, p.cov_increment, p.description,
		       t.alias, `+models.ShownTypeSQL+`, COALESCE(t.value_labels::text, '')
		FROM protocol_server_points p
		JOIN tags t ON t.id = p.tag_id
		JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id
		WHERE p.org_id = $1 AND s.org_id = $1
		ORDER BY p.bacnet_type, p.bacnet_instance`, orgID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Point
	for rows.Next() {
		var p Point
		var labels string
		if err := rows.Scan(&p.ID, &p.TagID, &p.BACnetEnabled, &p.BACnetType, &p.BACnetInstance, &p.BACnetName,
			&p.OPCUAEnabled, &p.OPCUAPath, &p.Writable, &p.Units, &p.COVIncrement, &p.Description,
			&p.Alias, &p.DataType, &labels); err != nil {
			return nil, err
		}
		p.ValueLabels = parseLabels(labels)
		out = append(out, p)
	}
	return out, rows.Err()
}

// States are a point's state texts for BACnet: a multi-state object's from
// state 1, a binary object's inactive and active texts; nil when the tag
// names no values.
func (p *Point) States() []string {
	if len(p.ValueLabels) == 0 {
		return nil
	}
	t, _ := ObjectType(p.BACnetType)
	switch t {
	case bacnet.ObjectBinaryInput, bacnet.ObjectBinaryOutput, bacnet.ObjectBinaryValue:
		off, on := p.ValueLabels["0"], p.ValueLabels["1"]
		if off == "" || on == "" {
			return nil
		}
		return []string{off, on}
	case bacnet.ObjectMultiStateInput, bacnet.ObjectMultiStateOutput, bacnet.ObjectMultiStateValue:
		var out []string
		for i := 1; ; i++ {
			s, ok := p.ValueLabels[strconv.Itoa(i)]
			if !ok {
				break
			}
			out = append(out, s)
		}
		return out
	}
	return nil
}

// ---------------------------------------------------------------------------
// Users
// ---------------------------------------------------------------------------

// ListUsers lists the endpoint's users.
func ListUsers(ctx context.Context, db *sql.DB, orgID int) ([]User, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, username, can_write, created_at FROM protocol_server_users
		WHERE org_id = $1 ORDER BY username`, orgID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []User{}
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Username, &u.CanWrite, &u.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// UserHash is a user's password hash and write permission, for the server.
func UserHash(ctx context.Context, db *sql.DB, orgID int, username string) (hash string, canWrite bool, err error) {
	err = db.QueryRowContext(ctx, `SELECT password_hash, can_write FROM protocol_server_users
		WHERE org_id = $1 AND username = $2`, orgID, username).Scan(&hash, &canWrite)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return hash, canWrite, err
}
