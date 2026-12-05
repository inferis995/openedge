package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// discoverRequest is what core-api asks on sys/bacnet/discover/{gateway}.
type discoverRequest struct {
	Low     *int64   `json:"low"`
	High    *int64   `json:"high"`
	Targets []string `json:"targets"`
	WaitS   int      `json:"wait_s"`
}

// maxObjectsPerDevice bounds what one device can put in the catalog.
const maxObjectsPerDevice = 20000

type foundObject struct {
	obj         bacnet.ObjectID
	name, descr string
	units       *uint32
	states      map[string]string // value -> state text
}

// discover scans the network: who is there, what each device holds. The
// result goes to bacnet_devices and bacnet_objects, where core-api shows it
// and imports tags from it; bacnet_discovery says how the scan is going.
func (d *Driver) discover(req discoverRequest) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	d.setDiscovery(ctx, "running", 0, 0, "")
	devices, objects, err := d.runDiscovery(ctx, req)
	if err != nil {
		log.Printf("%s discovery: %v", logPrefix, err)
		d.setDiscovery(ctx, "error", devices, objects, err.Error())
		return
	}
	log.Printf("%s discovery: %d devices, %d objects", logPrefix, devices, objects)
	d.setDiscovery(ctx, "done", devices, objects, "")
}

func (d *Driver) runDiscovery(ctx context.Context, req discoverRequest) (int, int, error) {
	if err := d.net.ensureClient(); err != nil {
		return 0, 0, err
	}
	c, cfg := d.net.currentClient()
	if c == nil {
		return 0, 0, fmt.Errorf("the BACnet client is not running")
	}
	low, high := int64(-1), int64(-1)
	if req.Low != nil && req.High != nil && *req.Low >= 0 && *req.High >= *req.Low && *req.High < bacnet.MaxInstance {
		low, high = *req.Low, *req.High
	}
	targets := append([]bacnet.Address(nil), cfg.Targets...)
	for _, t := range req.Targets {
		a, err := bacnet.ParseAddress(t)
		if err != nil {
			return 0, 0, err
		}
		targets = append(targets, a)
	}
	wait := cfg.DiscoverWait
	if req.WaitS > 0 && req.WaitS <= 120 {
		wait = time.Duration(req.WaitS) * time.Second
	}
	devs, err := c.WhoIs(ctx, low, high, targets, wait)
	if err != nil {
		return 0, 0, err
	}
	sort.Slice(devs, func(i, j int) bool { return devs[i].Instance < devs[j].Instance })

	var mu sync.Mutex
	total := 0
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, dev := range devs {
		d.net.learn(dev)
		wg.Add(1)
		sem <- struct{}{}
		go func(dev bacnet.Device) {
			defer wg.Done()
			defer func() { <-sem }()
			n, err := d.scanDevice(ctx, c, dev)
			if err != nil {
				log.Printf("%s discovery: device %d at %s: %v", logPrefix, dev.Instance, dev.Addr, err)
			}
			mu.Lock()
			total += n
			mu.Unlock()
		}(dev)
	}
	wg.Wait()
	return len(devs), total, nil
}

func text(v interface{}) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

// scanDevice reads a device's identity and the points it holds.
func (d *Driver) scanDevice(ctx context.Context, c *bacnet.Client, dev bacnet.Device) (int, error) {
	name, vendor, model, rpm := deviceIdentity(ctx, c, dev)
	list, err := c.ObjectList(ctx, dev)
	if err != nil {
		d.saveDevice(ctx, dev, name, vendor, model, 0, err.Error())
		return 0, err
	}
	reqs := pointRequests(list)
	res, _, err := c.ReadMany(ctx, dev, reqs, rpm)
	if err != nil && len(res) == 0 && len(reqs) > 0 {
		d.saveDevice(ctx, dev, name, vendor, model, 0, err.Error())
		return 0, err
	}
	objs := describePoints(reqs, res)
	if err := d.saveObjects(ctx, dev, name, vendor, model, objs); err != nil {
		return 0, err
	}
	return len(objs), nil
}

// deviceIdentity reads a device's name, vendor and model, and whether it
// answers ReadPropertyMultiple.
func deviceIdentity(ctx context.Context, c *bacnet.Client, dev bacnet.Device) (name, vendor, model string, rpm bool) {
	devObj := bacnet.ObjectID{Type: bacnet.ObjectDevice, Instance: dev.Instance}
	ident, rpm, _ := c.ReadMany(ctx, dev, []bacnet.ReadRequest{{Object: devObj, Properties: []bacnet.PropertyRef{
		{Property: bacnet.PropObjectName}, {Property: bacnet.PropVendorName}, {Property: bacnet.PropModelName},
	}}}, true)
	for i := range ident {
		switch ident[i].Property {
		case bacnet.PropObjectName:
			name = text(ident[i].Value)
		case bacnet.PropVendorName:
			vendor = text(ident[i].Value)
		case bacnet.PropModelName:
			model = text(ident[i].Value)
		}
	}
	return name, vendor, model, rpm
}

// pointRequests asks, of every object that carries a value, its name,
// description and (analog) unit.
func pointRequests(list []bacnet.ObjectID) []bacnet.ReadRequest {
	var reqs []bacnet.ReadRequest
	for _, o := range list {
		if !bacnet.HasPresentValue(o.Type) {
			continue
		}
		props := []bacnet.PropertyRef{{Property: bacnet.PropObjectName}, {Property: bacnet.PropDescription}}
		switch bacnet.DataTypeFor(o.Type) {
		case "REAL":
			props = append(props, bacnet.PropertyRef{Property: bacnet.PropUnits})
		case "BOOL":
			props = append(props, bacnet.PropertyRef{Property: bacnet.PropInactiveText}, bacnet.PropertyRef{Property: bacnet.PropActiveText})
		case "DINT":
			if isMultiState(o.Type) {
				props = append(props, bacnet.PropertyRef{Property: bacnet.PropStateText})
			}
		}
		reqs = append(reqs, bacnet.ReadRequest{Object: o, Properties: props})
		if len(reqs) == maxObjectsPerDevice {
			break
		}
	}
	return reqs
}

// describePoints puts the answers together per object, in the device's order.
func describePoints(reqs []bacnet.ReadRequest, res []bacnet.PropertyResult) []*foundObject {
	found := make(map[bacnet.ObjectID]*foundObject, len(reqs))
	objs := make([]*foundObject, 0, len(reqs))
	for i := range reqs {
		f := &foundObject{obj: reqs[i].Object}
		found[f.obj] = f
		objs = append(objs, f)
	}
	for i := range res {
		r := &res[i]
		f := found[r.Object]
		if f == nil || r.Err != nil {
			continue
		}
		switch r.Property {
		case bacnet.PropObjectName:
			f.name = text(r.Value)
		case bacnet.PropDescription:
			f.descr = text(r.Value)
		case bacnet.PropUnits:
			if u, ok := r.Value.(bacnet.Enumerated); ok {
				v := uint32(u)
				f.units = &v
			}
		case bacnet.PropInactiveText, bacnet.PropActiveText:
			if s := text(r.Value); s != "" {
				if f.states == nil {
					f.states = map[string]string{}
				}
				key := "0"
				if r.Property == bacnet.PropActiveText {
					key = "1"
				}
				f.states[key] = s
			}
		case bacnet.PropStateText:
			f.states = stateTexts(r.Value)
		}
	}
	return objs
}

func isMultiState(t uint16) bool {
	return t == bacnet.ObjectMultiStateInput || t == bacnet.ObjectMultiStateOutput || t == bacnet.ObjectMultiStateValue
}

// stateTexts turns a state-text array into labels: state 1 is the first.
func stateTexts(v interface{}) map[string]string {
	var list []interface{}
	switch x := v.(type) {
	case []interface{}:
		list = x
	case string:
		list = []interface{}{x}
	}
	out := map[string]string{}
	for i, e := range list {
		if s := text(e); s != "" {
			out[strconv.Itoa(i+1)] = s
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ---------------------------------------------------------------------------
// The catalog in the database
// ---------------------------------------------------------------------------

func (d *Driver) setDiscovery(ctx context.Context, status string, devices, objects int, errText string) {
	_, err := d.database.ExecContext(ctx, `
		INSERT INTO bacnet_discovery (gateway_id, status, started_at, finished_at, devices, objects, error)
		VALUES ($1, $2, now(), CASE WHEN $2 = 'running' THEN NULL ELSE now() END, $3, $4, NULLIF($5, ''))
		ON CONFLICT (gateway_id) DO UPDATE SET
			status = EXCLUDED.status,
			started_at = CASE WHEN EXCLUDED.status = 'running' THEN now() ELSE bacnet_discovery.started_at END,
			finished_at = EXCLUDED.finished_at,
			devices = EXCLUDED.devices, objects = EXCLUDED.objects, error = EXCLUDED.error`,
		d.gatewayID, status, devices, objects, errText)
	if err != nil {
		log.Printf("%s discovery status: %v", logPrefix, err)
	}
}

func (d *Driver) saveDevice(ctx context.Context, dev bacnet.Device, name, vendor, model string, objects int, errText string) {
	if err := upsertDevice(ctx, d.database, d.gatewayID, dev, name, vendor, model, objects, errText); err != nil {
		log.Printf("%s saving device %d: %v", logPrefix, dev.Instance, err)
	}
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error)
}

func upsertDevice(ctx context.Context, db execer, gw int, dev bacnet.Device, name, vendor, model string, objects int, errText string) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO bacnet_devices (gateway_id, device_instance, address, name, vendor_name, model_name,
		                            vendor_id, max_apdu, segmentation, object_count, error, last_seen)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, NULLIF($11, ''), now())
		ON CONFLICT (gateway_id, device_instance) DO UPDATE SET
			address = EXCLUDED.address, name = EXCLUDED.name, vendor_name = EXCLUDED.vendor_name,
			model_name = EXCLUDED.model_name, vendor_id = EXCLUDED.vendor_id, max_apdu = EXCLUDED.max_apdu,
			segmentation = EXCLUDED.segmentation, object_count = EXCLUDED.object_count,
			error = EXCLUDED.error, last_seen = now()`,
		gw, int64(dev.Instance), dev.Addr.String(), name, vendor, model,
		int64(dev.VendorID), int64(dev.MaxAPDU), int64(dev.Segmentation), objects, errText)
	return err
}

// saveObjects replaces a device's catalog in one transaction.
func (d *Driver) saveObjects(ctx context.Context, dev bacnet.Device, name, vendor, model string, objs []*foundObject) error {
	tx, err := d.database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = upsertDevice(ctx, tx, d.gatewayID, dev, name, vendor, model, len(objs), ""); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM bacnet_objects WHERE gateway_id = $1 AND device_instance = $2`,
		d.gatewayID, int64(dev.Instance)); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO bacnet_objects (gateway_id, device_instance, object_type, object_instance, name, description, units, state_texts, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now())`)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, o := range objs {
		var units interface{}
		if o.units != nil {
			units = int64(*o.units)
		}
		if _, err := stmt.ExecContext(ctx, d.gatewayID, int64(dev.Instance), int(o.obj.Type), int64(o.obj.Instance),
			o.name, o.descr, units, models.ValueLabels(o.states)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// rememberDevice stores an address found by a Who-Is, so a restarted driver
// does not have to ask again.
func (d *Driver) rememberDevice(dev bacnet.Device) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := d.database.ExecContext(ctx, `
		INSERT INTO bacnet_devices (gateway_id, device_instance, address, vendor_id, max_apdu, segmentation, last_seen)
		VALUES ($1, $2, $3, $4, $5, $6, now())
		ON CONFLICT (gateway_id, device_instance) DO UPDATE SET
			address = EXCLUDED.address, vendor_id = EXCLUDED.vendor_id, max_apdu = EXCLUDED.max_apdu,
			segmentation = EXCLUDED.segmentation, last_seen = now()`,
		d.gatewayID, int64(dev.Instance), dev.Addr.String(), int64(dev.VendorID), int64(dev.MaxAPDU), int64(dev.Segmentation)); err != nil {
		log.Printf("%s remembering device %d: %v", logPrefix, dev.Instance, err)
	}
}

// knownAddresses are the devices this gateway found before.
func (d *Driver) knownAddresses() map[uint32]bacnet.Device {
	out := map[uint32]bacnet.Device{}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rows, err := d.database.QueryContext(ctx, `
		SELECT device_instance, address, COALESCE(vendor_id, 0), COALESCE(max_apdu, 0), COALESCE(segmentation, 3)
		FROM bacnet_devices WHERE gateway_id = $1`, d.gatewayID)
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var inst, vendor, maxAPDU, seg int64
		var addr string
		if rows.Scan(&inst, &addr, &vendor, &maxAPDU, &seg) != nil {
			continue
		}
		a, err := bacnet.ParseAddress(addr)
		if err != nil {
			continue
		}
		out[uint32(inst)] = bacnet.Device{Instance: uint32(inst), Addr: a, VendorID: uint32(vendor),
			MaxAPDU: uint32(maxAPDU), Segmentation: uint32(seg)}
	}
	return out
}
