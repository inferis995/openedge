package otassets

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/otident"
)

// What OpenEdge already knows (docs/modules/OT_ASSETS.md, "Discovery"): every
// gateway is a connection to a device — its address and protocol are in
// the gateway's configuration — and some drivers have already asked their
// devices who they are (the BACnet devices found by a Who-Is, the
// EtherNet/IP identity of an upload, the SNMP system group of a walk).
// The identity reads of the drivers' identify step (ot_identity_reads)
// come in the same way. Sync turns all of it into observations; a gateway
// keeps one asset per device (gateway id + device key), linked, not
// copied.

// driverInfo is what a driver type says of the device it talks to.
type driverInfo struct {
	protocol  string
	transport string
	port      int
	role      string
	vendor    string
}

var drivers = map[string]driverInfo{
	"S7":          {"s7comm", "tcp", 102, "plc", "Siemens"},
	"MODBUS_TCP":  {"modbus", "tcp", 502, "", ""},
	"OPC_UA":      {"opcua", "tcp", 4840, "", ""},
	"ETHERNET_IP": {"enip", "tcp", 44818, "", ""},
	"BACNET_IP":   {"bacnet", "udp", 47808, "controller", ""},
	"SNMP":        {"snmp", "udp", 161, "", ""},
	"IEC_104":     {"iec104", "tcp", 2404, "rtu", ""},
	"DNP3":        {"dnp3", "tcp", 20000, "rtu", ""},
	"MBUS":        {"mbus", "tcp", 10001, "gateway", ""},
	"KNX_IP":      {"knx", "udp", 3671, "gateway", ""},
}

// IdentifySupported lists the driver types that have an identify step.
var IdentifySupported = map[string]bool{"S7": true, "MODBUS_TCP": true, "OPC_UA": true, "ETHERNET_IP": true, "BACNET_IP": true, "SNMP": true}

func cfgString(m map[string]interface{}, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			switch x := v.(type) {
			case string:
				if strings.TrimSpace(x) != "" {
					return strings.TrimSpace(x)
				}
			case float64:
				return strconv.FormatFloat(x, 'f', -1, 64)
			}
		}
	}
	return ""
}

// GatewayEndpoint answers the device address and port of a gateway's
// configuration (never its credentials).
func GatewayEndpoint(driverType string, cfg map[string]interface{}) (host string, port int) {
	info := drivers[driverType]
	port = info.port
	if ep := cfgString(cfg, "endpoint"); ep != "" && driverType == "OPC_UA" {
		if u, err := url.Parse(ep); err == nil {
			host = u.Hostname()
			if p, err := strconv.Atoi(u.Port()); err == nil {
				port = p
			}
		}
		return host, port
	}
	if driverType == "MODBUS_TCP" {
		if t := strings.ToLower(cfgString(cfg, "transport", "mode")); t == "rtu" {
			return "", 0
		}
	}
	host = cfgString(cfg, "host", "ip", "ip_address", "address")
	if h, p, err := net.SplitHostPort(host); err == nil {
		host = h
		if n, err := strconv.Atoi(p); err == nil {
			port = n
		}
	}
	if p := cfgString(cfg, "port"); p != "" {
		if n, err := strconv.Atoi(p); err == nil && n > 0 {
			port = n
		}
	}
	return host, port
}

func addrIP(host string) string {
	if ip := NormalizeIP(host); ip != "" {
		return ip
	}
	return ""
}

// snmpVendors names the vendors of the SNMP enterprise numbers one meets on
// a plant network (sysObjectID 1.3.6.1.4.1.<n>…).
var snmpVendors = map[string]string{"9": "Cisco", "4329": "Siemens", "248": "Hirschmann", "8691": "Moxa", "11": "HP",
	"2636": "Juniper", "318": "APC", "534": "Eaton", "1916": "Extreme Networks", "2011": "Huawei", "6527": "Nokia",
	"25506": "H3C", "674": "Dell", "41112": "Ubiquiti", "14988": "MikroTik", "12356": "Fortinet", "25461": "Palo Alto Networks",
	"3375": "F5", "14823": "Aruba", "1588": "Brocade", "4526": "Netgear", "11863": "TP-Link", "171": "D-Link", "8072": "Net-SNMP",
	"311": "Microsoft", "2620": "Check Point", "30065": "Arista", "4458": "Phoenix Contact", "13576": "WAGO", "1916.2": "Extreme Networks",
	"6889": "Avaya", "3076": "Cisco", "5624": "Enterasys", "21839": "Belden", "15004": "Westermo", "16177": "Westermo", "1588.2": "Brocade",
	"28507": "Ruggedcom", "15497": "Ruggedcom", "17713": "Cambium", "47196": "Schneider Electric", "3833": "Schneider Electric"}

func snmpVendor(oid string) string {
	oid = strings.TrimPrefix(strings.TrimSpace(oid), ".")
	const ent = "1.3.6.1.4.1."
	if !strings.HasPrefix(oid, ent) {
		return ""
	}
	n := strings.SplitN(oid[len(ent):], ".", 2)[0]
	return snmpVendors[n]
}

// GatewayObservations reads what OpenEdge knows of the organization's
// gateways and their devices.
//
//nolint:gocyclo // one block per kind of knowledge
func (s *Store) GatewayObservations(ctx context.Context, org int) ([]ApplyInput, error) {
	now := s.now()
	rows, err := s.DB.QueryContext(ctx, `SELECT g.id, g.name, g.driver_type, g.connection_config, a.id, s.id
		FROM gateways g JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE s.org_id = $1 ORDER BY g.id`, org)
	if err != nil {
		return nil, err
	}
	type gw struct {
		id, area, site int
		name, driver   string
		cfg            map[string]interface{}
	}
	var gws []gw
	for rows.Next() {
		var g gw
		var raw []byte
		if err = rows.Scan(&g.id, &g.name, &g.driver, &raw, &g.area, &g.site); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = json.Unmarshal(raw, &g.cfg)
		gws = append(gws, g)
	}
	_ = rows.Close()
	var out []ApplyInput
	byGW := map[int]*gw{}
	for i := range gws {
		g := &gws[i]
		byGW[g.id] = g
		info, ok := drivers[g.driver]
		if !ok || g.driver == "BACNET_IP" {
			continue // BACnet: the devices below, not the gateway's own socket
		}
		host, port := GatewayEndpoint(g.driver, g.cfg)
		gid, site, area := g.id, g.site, g.area
		o := Observation{Source: SourceOpenEdge, SourceRef: fmt.Sprintf("gateway:%d", g.id), At: now, GatewayID: &gid,
			SiteID: &site, AreaID: &area, Protocols: []string{info.protocol},
			Fields: map[string]string{"name": g.name, "ip": addrIP(host), "role": info.role, "vendor": info.vendor},
			Data:   map[string]interface{}{"gateway": g.name, "driver": g.driver, "host": host}}
		if g.driver == "MODBUS_TCP" && host == "" {
			o.Protocols = []string{"modbus-rtu"}
			o.Data["serial"] = cfgString(g.cfg, "device", "serial_port")
		}
		if o.Fields["ip"] == "" && host != "" {
			o.Fields["hostname"] = host
		}
		if port > 0 && host != "" {
			o.Ports = []Port{{Port: port, Transport: info.transport, Service: info.protocol}}
		}
		out = append(out, ApplyInput{Obs: o})
	}
	gwIP := func(g *gw) string {
		if g == nil {
			return ""
		}
		h, _ := GatewayEndpoint(g.driver, g.cfg)
		return addrIP(h)
	}
	// BACnet devices found by a Who-Is, with what the device object said.
	brows, err := s.DB.QueryContext(ctx, `SELECT b.gateway_id, b.device_instance, b.address, b.name, b.vendor_name, b.model_name, b.last_seen
		FROM bacnet_devices b JOIN gateways g ON g.id = b.gateway_id JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE s.org_id = $1 ORDER BY b.gateway_id, b.device_instance`, org)
	if err != nil {
		return nil, err
	}
	for brows.Next() {
		var gid int
		var inst int64
		var addr, name, vendor, model string
		var seen time.Time
		if err = brows.Scan(&gid, &inst, &addr, &name, &vendor, &model, &seen); err != nil {
			_ = brows.Close()
			return nil, err
		}
		g := byGW[gid]
		host, port := addr, 47808
		if h, p, perr := net.SplitHostPort(addr); perr == nil {
			host = h
			port, _ = strconv.Atoi(p)
		}
		id := gid
		site, area := g.site, g.area
		if name == "" {
			name = fmt.Sprintf("BACnet %d", inst)
		}
		o := Observation{Source: SourceOpenEdge, SourceRef: fmt.Sprintf("bacnet:%d/%d", gid, inst), Confidence: 85, At: seen,
			GatewayID: &id, DeviceKey: fmt.Sprintf("bacnet:%d", inst), SiteID: &site, AreaID: &area, Protocols: []string{"bacnet"},
			Fields: map[string]string{"name": name, "ip": addrIP(host), "vendor": vendor, "model": model, "role": "controller"},
			Data:   map[string]interface{}{"gateway": g.name, "device_instance": inst, "address": addr}}
		if port > 0 && addrIP(host) != "" {
			o.Ports = []Port{{Port: port, Transport: "udp", Service: "bacnet"}}
		}
		out = append(out, ApplyInput{Obs: o})
	}
	_ = brows.Close()
	// The EtherNet/IP identity an upload read.
	erows, err := s.DB.QueryContext(ctx, `SELECT d.gateway_id, COALESCE(d.product_name, ''), COALESCE(d.vendor, ''), COALESCE(d.revision, ''),
		COALESCE(d.serial, ''), COALESCE(d.finished_at, d.started_at, NOW()) FROM enip_discovery d WHERE d.gateway_id = ANY($1::int[]) AND d.product_name IS NOT NULL`,
		intArray(gws, func(g gw) int { return g.id }))
	if err != nil {
		return nil, err
	}
	for erows.Next() {
		var gid int
		var product, vendor, rev, serial string
		var at time.Time
		if err = erows.Scan(&gid, &product, &vendor, &rev, &serial, &at); err != nil {
			_ = erows.Close()
			return nil, err
		}
		id := gid
		out = append(out, ApplyInput{Obs: Observation{Source: SourceOpenEdge, SourceRef: fmt.Sprintf("enip:%d", gid), Confidence: 85, At: at,
			GatewayID: &id, NoCreate: true, Fields: map[string]string{"vendor": vendor, "model": product, "firmware_version": rev, "serial": serial, "ip": gwIP(byGW[gid])}}})
	}
	_ = erows.Close()
	// The SNMP system group a walk read.
	srows, err := s.DB.QueryContext(ctx, `SELECT o.gateway_id, o.oid, o.value, COALESCE(o.walked_at, NOW()) FROM snmp_objects o
		WHERE o.gateway_id = ANY($1::int[]) AND o.oid IN ('1.3.6.1.2.1.1.1.0','1.3.6.1.2.1.1.2.0','1.3.6.1.2.1.1.5.0','1.3.6.1.2.1.1.6.0',
		'.1.3.6.1.2.1.1.1.0','.1.3.6.1.2.1.1.2.0','.1.3.6.1.2.1.1.5.0','.1.3.6.1.2.1.1.6.0')`, intArray(gws, func(g gw) int { return g.id }))
	if err != nil {
		return nil, err
	}
	snmp := map[int]*Observation{}
	for srows.Next() {
		var gid int
		var oid, val string
		var at time.Time
		if err = srows.Scan(&gid, &oid, &val, &at); err != nil {
			_ = srows.Close()
			return nil, err
		}
		o := snmp[gid]
		if o == nil {
			id := gid
			o = &Observation{Source: SourceOpenEdge, SourceRef: fmt.Sprintf("snmp:%d", gid), Confidence: 85, At: at, GatewayID: &id, NoCreate: true,
				Fields: map[string]string{"ip": gwIP(byGW[gid])}, Data: map[string]interface{}{}}
			snmp[gid] = o
		}
		switch strings.TrimPrefix(oid, ".") {
		case "1.3.6.1.2.1.1.1.0":
			o.Data["sysDescr"] = val
		case "1.3.6.1.2.1.1.2.0":
			o.Fields["vendor"] = snmpVendor(val)
			o.Data["sysObjectID"] = val
		case "1.3.6.1.2.1.1.5.0":
			o.Fields["hostname"] = val
		case "1.3.6.1.2.1.1.6.0":
			o.Data["sysLocation"] = val
		}
	}
	_ = srows.Close()
	for _, o := range snmp {
		out = append(out, ApplyInput{Obs: *o})
	}
	ids, err := s.IdentityObservations(ctx, org, byGWSites(byGW, func(g *gw) (int, int) { return g.site, g.area }))
	if err != nil {
		return nil, err
	}
	return append(out, ids...), nil
}

func byGWSites[T any](m map[int]*T, f func(*T) (int, int)) map[int][2]int {
	out := map[int][2]int{}
	for k, v := range m {
		s, a := f(v)
		out[k] = [2]int{s, a}
	}
	return out
}

func intArray[T any](list []T, f func(T) int) string {
	parts := make([]string, 0, len(list))
	for _, x := range list {
		parts = append(parts, strconv.Itoa(f(x)))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// IdentityObservations reads the identity reads of the drivers' identify
// step (source identify, the most trusted after a person).
func (s *Store) IdentityObservations(ctx context.Context, org int, places map[int][2]int) ([]ApplyInput, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT r.gateway_id, r.device_key, r.protocol, r.address, r.identity, r.read_at
		FROM ot_identity_reads r JOIN gateways g ON g.id = r.gateway_id JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE s.org_id = $1 AND r.identity <> '{}'::jsonb ORDER BY r.gateway_id, r.device_key`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ApplyInput
	for rows.Next() {
		var gid int
		var key, proto, addr string
		var raw []byte
		var at time.Time
		if err := rows.Scan(&gid, &key, &proto, &addr, &raw, &at); err != nil {
			return nil, err
		}
		var id otident.Identity
		if json.Unmarshal(raw, &id) != nil || id.Empty() {
			continue
		}
		g := gid
		o := Observation{Source: SourceIdentify, SourceRef: fmt.Sprintf("identify:%d/%s", gid, key), At: at, GatewayID: &g, DeviceKey: key,
			Fields: map[string]string{"vendor": id.Vendor, "model": id.Model, "product_family": id.ProductFamily, "order_number": id.OrderNumber,
				"firmware_version": id.Firmware, "hardware_version": id.Hardware, "serial": id.Serial},
			Data: map[string]interface{}{"protocol": proto, "raw": id.Raw, "name": id.Name, "description": id.Description, "location": id.Location}}
		// The device's address (host, host:port or an endpoint URL): what
		// finds the asset when another gateway at the same address made it.
		host := addr
		if u, err := url.Parse(addr); err == nil && u.Host != "" {
			host = u.Hostname()
		} else if h, _, err := net.SplitHostPort(addr); err == nil {
			host = h
		}
		o.Fields["ip"] = addrIP(host)
		if key == "" {
			// The gateway's own device exists already (made from the gateway).
			o.NoCreate = true
		} else {
			if pl, ok := places[gid]; ok {
				site, area := pl[0], pl[1]
				o.SiteID, o.AreaID = &site, &area
			}
			o.Fields["name"] = id.Name
		}
		out = append(out, ApplyInput{Obs: o})
	}
	return out, rows.Err()
}

// Sync merges what OpenEdge knows into the inventory.
func (s *Store) Sync(ctx context.Context, org int, by string) (*ApplyStats, error) {
	in, err := s.GatewayObservations(ctx, org)
	if err != nil {
		return nil, err
	}
	return s.Apply(ctx, org, in, by)
}

// ---- identify settings --------------------------------------------------------

// IdentifyGateway is a gateway and its identify settings.
type IdentifyGateway struct {
	GatewayID     int        `json:"gateway_id"`
	Name          string     `json:"name"`
	DriverType    string     `json:"driver_type"`
	Supported     bool       `json:"supported"`
	Enabled       bool       `json:"enabled"`
	IntervalHours int        `json:"interval_hours"`
	LastRequested *time.Time `json:"last_requested_at"`
	LastRead      *time.Time `json:"last_read_at"`
	LastError     string     `json:"last_error"`
	DevicesRead   int        `json:"devices_read"`
	Site          string     `json:"site"`
	Area          string     `json:"area"`
}

// IdentifyGateways lists the organization's gateways with their identify settings.
func (s *Store) IdentifyGateways(ctx context.Context, org int) ([]IdentifyGateway, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT g.id, g.name, g.driver_type, COALESCE(x.enabled, FALSE), COALESCE(x.interval_hours, 24),
		x.last_requested_at, (SELECT max(read_at) FROM ot_identity_reads r WHERE r.gateway_id = g.id),
		COALESCE((SELECT string_agg(NULLIF(error, ''), '; ') FROM ot_identity_reads r WHERE r.gateway_id = g.id), ''),
		(SELECT count(*) FROM ot_identity_reads r WHERE r.gateway_id = g.id AND r.identity <> '{}'::jsonb), s.name, a.name
		FROM gateways g JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id LEFT JOIN ot_identify_settings x ON x.gateway_id = g.id
		WHERE s.org_id = $1 ORDER BY s.name, a.name, g.name`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []IdentifyGateway{}
	for rows.Next() {
		var g IdentifyGateway
		if err := rows.Scan(&g.GatewayID, &g.Name, &g.DriverType, &g.Enabled, &g.IntervalHours, &g.LastRequested, &g.LastRead, &g.LastError,
			&g.DevicesRead, &g.Site, &g.Area); err != nil {
			return nil, err
		}
		g.Supported = IdentifySupported[g.DriverType]
		out = append(out, g)
	}
	return out, rows.Err()
}

// gatewayDriver answers a gateway's driver type when it is the organization's.
func (s *Store) gatewayDriver(ctx context.Context, org, gw int) (string, error) {
	var dt string
	err := s.DB.QueryRowContext(ctx, `SELECT g.driver_type FROM gateways g JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE g.id = $1 AND s.org_id = $2`, gw, org).Scan(&dt)
	if err == sql.ErrNoRows {
		return "", ErrNotFound
	}
	return dt, err
}

// SetIdentify switches a gateway's identify step on or off.
func (s *Store) SetIdentify(ctx context.Context, org, gw int, enabled bool, hours int, a *Actor) error {
	if !a.Writer {
		return ErrForbidden
	}
	dt, err := s.gatewayDriver(ctx, org, gw)
	if err != nil {
		return err
	}
	if enabled && !IdentifySupported[dt] {
		return invalid("the %s driver has no identify step", dt)
	}
	if hours == 0 {
		hours = 24
	}
	if hours < 1 || hours > 720 {
		return invalid("interval_hours: 1 to 720")
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO ot_identify_settings (gateway_id, org_id, enabled, interval_hours, updated_by) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (gateway_id) DO UPDATE SET enabled = EXCLUDED.enabled, interval_hours = EXCLUDED.interval_hours,
		updated_by = EXCLUDED.updated_by, updated_at = NOW()`, gw, org, enabled, hours, a.Username)
	return err
}

// ErrTooSoon is an identify request inside the minimum interval.
var ErrTooSoon = fmt.Errorf("asked less than %s ago", otident.MinInterval)

// RequestIdentify records a request for a gateway's identify step; the
// caller publishes it to the driver. It is refused when the step is off
// for the gateway, or was asked less than a minute ago.
func (s *Store) RequestIdentify(ctx context.Context, org, gw int, a *Actor) error {
	if a != nil && !a.Writer {
		return ErrForbidden
	}
	if _, err := s.gatewayDriver(ctx, org, gw); err != nil {
		return err
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE ot_identify_settings SET last_requested_at = NOW()
		WHERE gateway_id = $1 AND org_id = $2 AND enabled
		AND (last_requested_at IS NULL OR last_requested_at < NOW() - make_interval(secs => $3))`, gw, org, otident.MinInterval.Seconds())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var enabled bool
		_ = s.DB.QueryRowContext(ctx, `SELECT enabled FROM ot_identify_settings WHERE gateway_id = $1 AND org_id = $2`, gw, org).Scan(&enabled)
		if !enabled {
			return invalid("the identify step is off for this gateway: switch it on in the inventory's settings first")
		}
		return ErrTooSoon
	}
	return nil
}

// DueIdentify lists the gateways (of every organization) whose identify
// step is on and due by its interval, marking them requested.
func DueIdentify(ctx context.Context, db *sql.DB) ([]int, error) {
	rows, err := db.QueryContext(ctx, `UPDATE ot_identify_settings SET last_requested_at = NOW()
		WHERE enabled AND (last_requested_at IS NULL OR last_requested_at < NOW() - make_interval(hours => interval_hours))
		RETURNING gateway_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
