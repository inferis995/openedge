package main

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/otident"
)

const (
	// discoveryLimit bounds the scan of a network, scannedAtOnce how many of
	// its devices are read together.
	discoveryLimit = 15 * time.Minute
	scannedAtOnce  = 8
	// maxObjects bounds what one device puts in the catalog.
	maxObjects = 20000
	// maxIdentified bounds how many devices one identification reads.
	maxIdentified = 200
)

// discoverRequest is what core-api asks on sys/bacnet/discover/{gateway}.
type discoverRequest struct {
	Low     *int64   `json:"low"`
	High    *int64   `json:"high"`
	Targets []string `json:"targets"`
	WaitS   int      `json:"wait_s"`
}

// onDiscover scans the network while the readings go on: who is there and what
// points each device has. It goes to bacnet_devices and bacnet_objects, from
// where core-api makes the tags; bacnet_discovery says how the scan is going.
func (p *protocol) onDiscover(_ string, payload []byte) {
	var req discoverRequest
	if json.Unmarshal(payload, &req) != nil {
		return
	}
	n := p.network()
	if n == nil {
		saveDiscovery(p.r.DB, p.r.GatewayID, "error", 0, 0, errOff)
		return
	}
	if !n.discovering.CompareAndSwap(false, true) {
		return // the one that runs answers for this too
	}
	n.spawn("the scan of the network", func() {
		defer n.discovering.Store(false)
		saveDiscovery(n.r.DB, n.r.GatewayID, "running", 0, 0, nil)
		devices, objects, err := n.discover(&req)
		status := "done"
		if err != nil {
			status = "error"
		}
		log.Printf("scan of the network: %s, %d devices, %d objects", status, devices, objects)
		saveDiscovery(n.r.DB, n.r.GatewayID, status, devices, objects, err)
	})
}

func (n *network) discover(req *discoverRequest) (devices, objects int, err error) {
	c, err := n.open()
	if err != nil {
		return 0, 0, err
	}
	ctx, cancel := context.WithTimeout(n.ctx, discoveryLimit)
	defer cancel()
	low, high := int64(-1), int64(-1)
	if req.Low != nil && req.High != nil && *req.Low >= 0 && *req.High >= *req.Low && *req.High < bacnet.MaxInstance {
		low, high = *req.Low, *req.High
	}
	targets := slices.Clone(n.cfg.Targets)
	for _, t := range req.Targets {
		a, err := bacnet.ParseAddress(t)
		if err != nil {
			return 0, 0, err
		}
		targets = append(targets, a)
	}
	wait := n.cfg.DiscoverWait
	if req.WaitS > 0 && req.WaitS <= 120 {
		wait = time.Duration(req.WaitS) * time.Second
	}
	found, err := c.WhoIs(ctx, low, high, targets, wait)
	if err != nil {
		return 0, 0, err
	}
	slices.SortFunc(found, func(a, b bacnet.Device) int { return cmp.Compare(a.Instance, b.Instance) })
	var mu sync.Mutex
	var scans sync.WaitGroup
	turns := make(chan struct{}, scannedAtOnce)
	for i := range found {
		dev := found[i]
		n.mu.Lock()
		if d := n.device(dev.Instance); !d.up && !d.fixed {
			d.dev = dev
		}
		n.mu.Unlock()
		turns <- struct{}{}
		scans.Go(func() {
			defer func() { <-turns }()
			count, err := n.scanDevice(ctx, c, dev)
			if err != nil {
				log.Printf("scan of device %d at %s: %v", dev.Instance, dev.Addr, err)
			}
			mu.Lock()
			objects += count
			mu.Unlock()
		})
	}
	scans.Wait()
	return len(found), objects, ctx.Err()
}

// identity is what a device says of itself, by property.
type identity map[uint32]string

func readIdentity(ctx context.Context, c *bacnet.Client, dev bacnet.Device, props ...uint32) (identity, error) {
	refs := make([]bacnet.PointRef, len(props))
	for i, p := range props {
		refs[i] = bacnet.PointRef{Object: bacnet.ObjectID{Type: bacnet.ObjectDevice, Instance: dev.Instance}, Property: p}
	}
	res, err := c.Read(ctx, dev, bacnet.NewPlan(dev, refs))
	id := identity{}
	for i := range res {
		id[res[i].Property] = text(res[i].Value)
	}
	return id, err
}

func text(v interface{}) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

// found is a point of a device.
type foundPoint struct {
	bacnet.ObjectID
	name, description string
	unit              *uint32
	states            models.ValueLabels
}

// scanDevice reads what a device is and the points it has, and keeps them.
func (n *network) scanDevice(ctx context.Context, c *bacnet.Client, dev bacnet.Device) (int, error) {
	id, err := readIdentity(ctx, c, dev, bacnet.PropObjectName, bacnet.PropVendorName, bacnet.PropModelName)
	var list []bacnet.ObjectID
	if err == nil {
		list, err = c.ObjectList(ctx, dev)
	}
	var points []*foundPoint
	if err == nil {
		points, err = readPoints(ctx, c, dev, list)
	}
	if err != nil {
		return 0, errors.Join(err, saveDevice(ctx, n.r.DB, n.r.GatewayID, dev, id, 0, err.Error()))
	}
	return len(points), n.saveCatalog(ctx, dev, id, points)
}

// readPoints reads the name, the description and the unit or the texts of the
// objects that have a value.
func readPoints(ctx context.Context, c *bacnet.Client, dev bacnet.Device, list []bacnet.ObjectID) ([]*foundPoint, error) {
	var points []*foundPoint
	var refs []bacnet.PointRef
	for _, o := range list {
		if !bacnet.HasPresentValue(o.Type) || len(points) == maxObjects {
			continue
		}
		points = append(points, &foundPoint{ObjectID: o})
		for _, p := range describedBy(o.Type) {
			refs = append(refs, bacnet.PointRef{Object: o, Property: p})
		}
	}
	res, err := c.Read(ctx, dev, bacnet.NewPlan(dev, refs))
	if err != nil {
		return nil, err
	}
	byObject := make(map[bacnet.ObjectID]*foundPoint, len(points))
	for _, p := range points {
		byObject[p.ObjectID] = p
	}
	for i := range res {
		if res[i].Err == nil {
			byObject[res[i].Object].take(res[i].Property, res[i].Value)
		}
	}
	return points, nil
}

// describedBy is what says the meaning of the values of an object.
func describedBy(t uint16) []uint32 {
	props := []uint32{bacnet.PropObjectName, bacnet.PropDescription}
	switch t {
	case bacnet.ObjectBinaryInput, bacnet.ObjectBinaryOutput, bacnet.ObjectBinaryValue:
		return append(props, bacnet.PropInactiveText, bacnet.PropActiveText)
	case bacnet.ObjectMultiStateInput, bacnet.ObjectMultiStateOutput, bacnet.ObjectMultiStateValue:
		return append(props, bacnet.PropStateText)
	case bacnet.ObjectLoop: // its unit is output-units
		return append(props, propOutputUnits)
	case bacnet.ObjectCharacterString, bacnet.ObjectLifeSafetyPoint, bacnet.ObjectLifeSafetyZone:
		return props
	}
	return append(props, bacnet.PropUnits)
}

const propOutputUnits = 82

func (p *foundPoint) take(property uint32, v interface{}) {
	label := func(state int, v interface{}) {
		s := text(v)
		if s = strings.ToValidUTF8(s[:min(len(s), 100)], ""); s != "" { // what a tag takes
			if p.states == nil {
				p.states = models.ValueLabels{}
			}
			p.states[strconv.Itoa(state)] = s
		}
	}
	switch property {
	case bacnet.PropObjectName:
		p.name = text(v)
	case bacnet.PropDescription:
		p.description = text(v)
	case bacnet.PropUnits, propOutputUnits:
		if u, ok := v.(bacnet.Enumerated); ok {
			unit := uint32(u)
			p.unit = &unit
		}
	case bacnet.PropInactiveText:
		label(0, v)
	case bacnet.PropActiveText:
		label(1, v)
	case bacnet.PropStateText:
		list, ok := v.([]interface{})
		if !ok {
			list = []interface{}{v}
		}
		for i, s := range list {
			label(i+1, s)
		}
	}
}

// saveDiscovery says how a scan is going. The last word is written even when
// the gateway is being switched off: a scan that runs for ever cannot be
// started again.
func saveDiscovery(db *sql.DB, gateway int, status string, devices, objects int, failure error) {
	ctx, cancel := context.WithTimeout(context.Background(), dbLimit)
	defer cancel()
	reason := ""
	if failure != nil {
		reason = failure.Error()
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO bacnet_discovery AS d (gateway_id, status, started_at, finished_at, devices, objects, error)
		VALUES ($1, $2, now(), CASE WHEN $2 <> 'running' THEN now() END, $3, $4, NULLIF($5, ''))
		ON CONFLICT (gateway_id) DO UPDATE SET status = EXCLUDED.status,
			started_at = CASE WHEN EXCLUDED.status = 'running' THEN now() ELSE d.started_at END,
			finished_at = EXCLUDED.finished_at, devices = EXCLUDED.devices, objects = EXCLUDED.objects, error = EXCLUDED.error`,
		gateway, status, devices, objects, reason); err != nil {
		log.Printf("the state of the scan: %v", err)
	}
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error)
}

func saveDevice(ctx context.Context, db execer, gateway int, dev bacnet.Device, id identity, objects int, failure string) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO bacnet_devices (gateway_id, device_instance, address, name, vendor_name, model_name,
		                            vendor_id, max_apdu, segmentation, object_count, error, last_seen)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, NULLIF($11, ''), now())
		ON CONFLICT (gateway_id, device_instance) DO UPDATE SET
			address = EXCLUDED.address, name = EXCLUDED.name, vendor_name = EXCLUDED.vendor_name,
			model_name = EXCLUDED.model_name, vendor_id = EXCLUDED.vendor_id, max_apdu = EXCLUDED.max_apdu,
			segmentation = EXCLUDED.segmentation, object_count = EXCLUDED.object_count, error = EXCLUDED.error, last_seen = now()`,
		gateway, dev.Instance, dev.Addr.String(), id[bacnet.PropObjectName], id[bacnet.PropVendorName], id[bacnet.PropModelName],
		dev.VendorID, dev.MaxAPDU, dev.Segmentation, objects, failure)
	return err
}

// saveCatalog puts a device and its points in the place of what was known of
// it.
func (n *network) saveCatalog(ctx context.Context, dev bacnet.Device, id identity, points []*foundPoint) error {
	tx, err := n.r.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := saveDevice(ctx, tx, n.r.GatewayID, dev, id, len(points), ""); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM bacnet_objects WHERE gateway_id = $1 AND device_instance = $2`, n.r.GatewayID, dev.Instance); err != nil {
		return err
	}
	insert, err := tx.PrepareContext(ctx, `
		INSERT INTO bacnet_objects (gateway_id, device_instance, object_type, object_instance, name, description, units, state_texts, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now())
		ON CONFLICT DO NOTHING`)
	if err != nil {
		return err
	}
	defer func() { _ = insert.Close() }()
	for _, p := range points {
		var unit interface{}
		if p.unit != nil {
			unit = *p.unit
		}
		if _, err := insert.ExecContext(ctx, n.r.GatewayID, dev.Instance, p.Type, p.Instance, p.name, p.description, unit, p.states); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// remember keeps where a device was found: a driver that starts again asks it
// there first.
func (n *network) remember(dev *bacnet.Device) {
	if n.r.DB == nil {
		return
	}
	ctx, cancel := context.WithTimeout(n.ctx, dbLimit)
	defer cancel()
	if _, err := n.r.DB.ExecContext(ctx, `
		INSERT INTO bacnet_devices (gateway_id, device_instance, address, vendor_id, max_apdu, segmentation, last_seen)
		VALUES ($1, $2, $3, $4, $5, $6, now())
		ON CONFLICT (gateway_id, device_instance) DO UPDATE SET address = EXCLUDED.address, vendor_id = EXCLUDED.vendor_id,
			max_apdu = EXCLUDED.max_apdu, segmentation = EXCLUDED.segmentation, last_seen = now()`,
		n.r.GatewayID, dev.Instance, dev.Addr.String(), dev.VendorID, dev.MaxAPDU, dev.Segmentation); err != nil {
		log.Printf("device %d: %v", dev.Instance, err)
	}
}

// knownDevices are those found before.
func (n *network) knownDevices() map[uint32]bacnet.Device {
	out := map[uint32]bacnet.Device{}
	if n.r.DB == nil {
		return out
	}
	ctx, cancel := context.WithTimeout(n.ctx, dbLimit)
	defer cancel()
	rows, err := n.r.DB.QueryContext(ctx, `SELECT device_instance, address, COALESCE(vendor_id, 0), COALESCE(max_apdu, 0), COALESCE(segmentation, 3)
		FROM bacnet_devices WHERE gateway_id = $1`, n.r.GatewayID)
	if err != nil {
		log.Printf("the devices found before: %v", err)
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var d bacnet.Device
		var addr string
		if err = rows.Scan(&d.Instance, &addr, &d.VendorID, &d.MaxAPDU, &d.Segmentation); err != nil {
			break
		}
		if d.Addr, err = bacnet.ParseAddress(addr); err == nil {
			out[d.Instance] = d
		}
	}
	if err := errors.Join(err, rows.Err()); err != nil {
		log.Printf("the devices found before: %v", err)
	}
	return out
}

// identify reads, for the inventory of the plant's equipment, what each known
// device says it is.
func (n *network) identify(ctx context.Context) ([]otident.Identity, error) {
	c, err := n.open()
	if err != nil {
		return nil, err
	}
	n.mu.Lock()
	var devs []bacnet.Device
	for _, d := range n.devices {
		if d.dev.Addr.IP != nil {
			devs = append(devs, d.dev)
		}
	}
	n.mu.Unlock()
	if len(devs) == 0 {
		return nil, errors.New("no BACnet device found yet: run a discovery first")
	}
	slices.SortFunc(devs, func(a, b bacnet.Device) int { return cmp.Compare(a.Instance, b.Instance) })
	out := make([]otident.Identity, min(len(devs), maxIdentified))
	var reads sync.WaitGroup
	for i := range out {
		reads.Go(func() { out[i] = identityOf(ctx, c, devs[i]) })
	}
	reads.Wait()
	return out, nil
}

func identityOf(ctx context.Context, c *bacnet.Client, dev bacnet.Device) otident.Identity {
	number := strconv.FormatUint(uint64(dev.Instance), 10)
	id := otident.Identity{DeviceKey: "bacnet:" + number, Protocol: "bacnet", Address: dev.Addr.String(),
		Raw: map[string]string{"device_instance": number}}
	p, err := readIdentity(ctx, c, dev, bacnet.PropObjectName, bacnet.PropVendorName, bacnet.PropModelName, bacnet.PropFirmwareRevision,
		bacnet.PropApplicationSoftware, bacnet.PropDescription, bacnet.PropLocation, bacnet.PropSerialNumber)
	if err != nil {
		id.Err = err.Error()
		return id
	}
	id.Name, id.Vendor, id.Model = p[bacnet.PropObjectName], p[bacnet.PropVendorName], p[bacnet.PropModelName]
	id.Description, id.Location, id.Serial = p[bacnet.PropDescription], p[bacnet.PropLocation], p[bacnet.PropSerialNumber]
	if software := p[bacnet.PropApplicationSoftware]; software != "" {
		id.Raw["application_software_version"] = software
	}
	id.Firmware = cmp.Or(p[bacnet.PropFirmwareRevision], p[bacnet.PropApplicationSoftware])
	if id.Empty() {
		id.Err = fmt.Sprintf("device %d says nothing of what it is", dev.Instance)
	}
	return id
}
