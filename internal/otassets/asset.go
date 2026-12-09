// Package otassets is the OT asset inventory of the Sicurezza OT pack, with
// its vulnerabilities and the IEC 62443-3-2 zones and conduits
// (docs/modules/OT_ASSETS.md).
//
// An asset is found by several sources — what OpenEdge already knows of its
// gateways and their devices, the identity a driver reads from a device on
// request, a CSV/XLSX file, Zeek/ICSNPP logs — and kept as one record. Each
// source is an Observation; Merge applies one to an asset with the rules of
// the package: a field a person set is locked and never overwritten (a
// different value waits as pending, for a person to accept), an empty
// value overwrites nothing, a more trusted source wins over a less trusted
// one, and protocols and ports add up.
//
// Nothing here scans a network or talks to a device: discovery reads what
// other parts of the platform recorded, and the files a person uploads.
package otassets

import (
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"
)

// ErrNotFound is a record that is not the organization's.
var ErrNotFound = errors.New("not found")

// ErrForbidden is a write by somebody who only reads.
var ErrForbidden = errors.New("forbidden")

// ValidationError is input the store refuses.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...interface{}) error {
	return &ValidationError{Msg: fmt.Sprintf(format, a...)}
}

// IsValidation reports whether err is input the store refused.
func IsValidation(err error) bool {
	var v *ValidationError
	return errors.As(err, &v)
}

// Roles of an asset.
var Roles = []string{"plc", "hmi", "rtu", "ied", "scada_server", "historian", "engineering_workstation", "gateway",
	"switch", "router", "firewall", "wireless", "drive", "robot", "safety_controller", "controller", "sensor", "meter",
	"ups", "server", "workstation", "printer", "camera", "other", "unknown"}

// Lifecycle states.
const (
	InService      = "in_service"
	Spare          = "spare"
	Decommissioned = "decommissioned"
)

// Sources, from the most trusted. A person's own edit (manual) locks the
// field; the others merge by confidence.
const (
	SourceManual       = "manual"
	SourceIdentify     = "identify"
	SourceCSV          = "csv"
	SourceOpenEdge     = "openedge"
	SourceZeekIdentity = "zeek_identity"
	SourceZeek         = "zeek"
)

// Confidence is how far a source is trusted by default (0–100): what a
// person typed above what the device says of itself above a file a person
// filled in above the platform's configuration above what passive logs
// suggest.
var Confidence = map[string]int{
	SourceManual:       100,
	SourceIdentify:     90,
	SourceCSV:          80,
	SourceOpenEdge:     70,
	SourceZeekIdentity: 60,
	SourceZeek:         40,
}

// MergeFields are the fields discovery may fill. The others (criticality,
// zone, owner, lifecycle, notes, links) are a person's only.
var MergeFields = []string{"name", "vendor", "model", "product_family", "order_number", "firmware_version", "hardware_version",
	"serial", "cpe", "ip", "mac", "hostname", "role", "line"}

func isMergeField(f string) bool {
	for _, x := range MergeFields {
		if x == f {
			return true
		}
	}
	return false
}

// Port is a port an asset listens on.
type Port struct {
	Port      int    `json:"port"`
	Transport string `json:"transport"`
	Service   string `json:"service,omitempty"`
}

// FieldSource says where a field's value came from.
type FieldSource struct {
	Source     string    `json:"source"`
	Confidence int       `json:"confidence"`
	At         time.Time `json:"at"`
}

// Pending is a value a source found for a locked field.
type Pending struct {
	Source string    `json:"source"`
	Value  string    `json:"value"`
	At     time.Time `json:"at"`
}

// Asset is one OT asset.
type Asset struct {
	ID              int64                  `json:"id"`
	Name            string                 `json:"name"`
	Vendor          string                 `json:"vendor"`
	Model           string                 `json:"model"`
	ProductFamily   string                 `json:"product_family"`
	OrderNumber     string                 `json:"order_number"`
	FirmwareVersion string                 `json:"firmware_version"`
	HardwareVersion string                 `json:"hardware_version"`
	Serial          string                 `json:"serial"`
	CPE             string                 `json:"cpe"`
	IP              string                 `json:"ip"`
	MAC             string                 `json:"mac"`
	Hostname        string                 `json:"hostname"`
	Protocols       []string               `json:"protocols"`
	Ports           []Port                 `json:"ports"`
	Role            string                 `json:"role"`
	Criticality     int                    `json:"criticality"`
	SiteID          *int                   `json:"site_id"`
	SiteName        string                 `json:"site_name,omitempty"`
	AreaID          *int                   `json:"area_id"`
	AreaName        string                 `json:"area_name,omitempty"`
	Line            string                 `json:"line"`
	OwnerID         *int                   `json:"owner_id"`
	OwnerName       string                 `json:"owner_name"`
	ZoneID          *int64                 `json:"zone_id"`
	ZoneName        string                 `json:"zone_name,omitempty"`
	Lifecycle       string                 `json:"lifecycle"`
	EndOfSupport    *string                `json:"end_of_support"`
	Notes           string                 `json:"notes"`
	GatewayID       *int                   `json:"gateway_id"`
	GatewayName     string                 `json:"gateway_name,omitempty"`
	DeviceKey       string                 `json:"device_key"`
	CMMSAssetID     *int                   `json:"cmms_asset_id"`
	CMMSAssetName   string                 `json:"cmms_asset_name,omitempty"`
	MachineID       *int                   `json:"machine_id"`
	MachineName     string                 `json:"machine_name,omitempty"`
	FieldSources    map[string]FieldSource `json:"field_sources"`
	Locked          []string               `json:"locked"`
	Pending         map[string][]Pending   `json:"pending"`
	Custom          map[string]interface{} `json:"custom"`
	Confidence      int                    `json:"confidence"`
	FirstSeen       *time.Time             `json:"first_seen"`
	LastSeen        *time.Time             `json:"last_seen"`
	CreatedBy       string                 `json:"created_by"`
	CreatedAt       time.Time              `json:"created_at"`
	UpdatedAt       time.Time              `json:"updated_at"`
	// Read-only figures of the list and the detail.
	SourceNames []string `json:"sources"`
	Vulns       int      `json:"vulnerabilities"`
	Suggested   int      `json:"suggested_vulnerabilities"`
	KEV         bool     `json:"kev"`
	MaxCVSS     *float64 `json:"max_cvss"`
	Exposure    float64  `json:"exposure"`
}

// Get answers a mergeable field's value.
func (a *Asset) Get(f string) string {
	switch f {
	case "name":
		return a.Name
	case "vendor":
		return a.Vendor
	case "model":
		return a.Model
	case "product_family":
		return a.ProductFamily
	case "order_number":
		return a.OrderNumber
	case "firmware_version":
		return a.FirmwareVersion
	case "hardware_version":
		return a.HardwareVersion
	case "serial":
		return a.Serial
	case "cpe":
		return a.CPE
	case "ip":
		return a.IP
	case "mac":
		return a.MAC
	case "hostname":
		return a.Hostname
	case "role":
		return a.Role
	case "line":
		return a.Line
	}
	return ""
}

// Set changes a mergeable field.
func (a *Asset) Set(f, v string) {
	switch f {
	case "name":
		a.Name = v
	case "vendor":
		a.Vendor = v
	case "model":
		a.Model = v
	case "product_family":
		a.ProductFamily = v
	case "order_number":
		a.OrderNumber = v
	case "firmware_version":
		a.FirmwareVersion = v
	case "hardware_version":
		a.HardwareVersion = v
	case "serial":
		a.Serial = v
	case "cpe":
		a.CPE = v
	case "ip":
		a.IP = v
	case "mac":
		a.MAC = v
	case "hostname":
		a.Hostname = v
	case "role":
		a.Role = v
	case "line":
		a.Line = v
	}
}

// IsLocked reports whether a person set the field.
func (a *Asset) IsLocked(f string) bool {
	for _, x := range a.Locked {
		if x == f {
			return true
		}
	}
	return false
}

// Lock marks fields a person set.
func (a *Asset) Lock(fields ...string) {
	for _, f := range fields {
		if !a.IsLocked(f) {
			a.Locked = append(a.Locked, f)
		}
	}
	sort.Strings(a.Locked)
}

// Unlock lets discovery change the field again.
func (a *Asset) Unlock(f string) {
	out := a.Locked[:0]
	for _, x := range a.Locked {
		if x != f {
			out = append(out, x)
		}
	}
	a.Locked = out
}

// NormalizeMAC writes a MAC address as aa:bb:cc:dd:ee:ff ("" when it is not one).
func NormalizeMAC(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	hw, err := net.ParseMAC(s)
	if err != nil {
		clean := strings.Map(func(r rune) rune {
			if strings.ContainsRune("0123456789abcdefABCDEF", r) {
				return r
			}
			return -1
		}, s)
		if len(clean) != 12 {
			return ""
		}
		hw, err = net.ParseMAC(clean[0:2] + ":" + clean[2:4] + ":" + clean[4:6] + ":" + clean[6:8] + ":" + clean[8:10] + ":" + clean[10:12])
		if err != nil {
			return ""
		}
	}
	return strings.ToLower(hw.String())
}

// NormalizeIP writes an IP address in its canonical form ("" when it is not one).
func NormalizeIP(s string) string {
	ip := net.ParseIP(strings.TrimSpace(s))
	if ip == nil {
		return ""
	}
	return ip.String()
}

// NormalizeRole maps the words a file or a log uses for a role to a role
// of the list ("" when it is none of them).
func NormalizeRole(s string) string {
	k := strings.ToLower(strings.TrimSpace(s))
	k = strings.NewReplacer("-", "_", " ", "_", "/", "_").Replace(k)
	for _, r := range Roles {
		if r == k {
			return r
		}
	}
	switch k {
	case "plc_cpu", "cpu", "controllore", "plc_controller", "pac":
		return "plc"
	case "panel", "operator_panel", "pannello", "pannello_operatore", "touch_panel":
		return "hmi"
	case "scada", "server_scada":
		return "scada_server"
	case "ews", "engineering_station", "stazione_di_ingegneria", "workstation_di_ingegneria":
		return "engineering_workstation"
	case "inverter", "vfd", "azionamento", "variable_frequency_drive":
		return "drive"
	case "fw", "firewall_ot":
		return "firewall"
	case "l2_switch", "l3_switch", "managed_switch":
		return "switch"
	case "relay", "protection_relay", "relè":
		return "ied"
	case "edge", "edge_gateway", "protocol_gateway":
		return "gateway"
	case "access_point", "ap":
		return "wireless"
	}
	return ""
}

// AssetLabel names an asset in a message.
func AssetLabel(a *Asset) string {
	if a.IP != "" && a.IP != a.Name {
		return a.Name + " (" + a.IP + ")"
	}
	return a.Name
}
