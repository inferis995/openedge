package main

import (
	"context"
	"errors"
	"strconv"

	"github.com/ralph/industrial-edge-middleware/internal/otident"
)

// identify is the identify step of the OT asset inventory
// (docs/modules/OT_ASSETS.md): the CIP identity object (class 1, instance 1) —
// vendor, product name, revision, serial number. Read-only.
func (d *Driver) identify(ctx context.Context) ([]otident.Identity, error) {
	d.plcMu.Lock()
	defer d.plcMu.Unlock()
	if d.client == nil {
		return nil, errors.New("no connection configured")
	}
	id, err := d.client.ReadIdentity(ctx)
	if err != nil {
		d.client.Close()
		return nil, err
	}
	vendor := id.VendorName
	if vendor == "" && id.Vendor != 0 {
		vendor = "vendor " + strconv.Itoa(int(id.Vendor))
	}
	addr := ""
	if cfg := d.cfg(); cfg != nil {
		addr = cfg.ENIP.Address()
	}
	return []otident.Identity{{Protocol: "enip", Address: addr, Vendor: vendor, Model: id.ProductName, Firmware: id.Revision,
		Serial: id.Serial, Raw: map[string]string{"vendor_id": strconv.Itoa(int(id.Vendor)), "product_name": id.ProductName,
			"revision": id.Revision, "serial": id.Serial}}}, nil
}
