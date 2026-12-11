package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/otident"
)

// maxIdentifyDevices bounds one identify step: the devices of a large
// building are read over several (the step runs at most once a minute).
const maxIdentifyDevices = 200

// identify is the identify step of the OT asset inventory
// (docs/modules/OT_ASSETS.md): of every device this gateway reads or has found,
// the device object's vendor-name, model-name, firmware-revision,
// application-software-version, description, location and serial-number
// (property 372, where the device has it). Read-only: ReadPropertyMultiple,
// or one ReadProperty at a time for a device without it.
//
//nolint:gocyclo // one case per property of the device object
func (d *Driver) identify(ctx context.Context) ([]otident.Identity, error) {
	if err := d.net.ensureClient(); err != nil {
		return nil, err
	}
	c, _ := d.net.currentClient()
	if c == nil {
		return nil, errors.New("no BACnet client")
	}
	devs := map[uint32]bacnet.Device{}
	d.net.mu.Lock()
	for inst, st := range d.net.devices {
		if st.known {
			devs[inst] = st.dev
		}
	}
	d.net.mu.Unlock()
	for inst, dev := range d.knownAddresses() {
		if _, ok := devs[inst]; !ok {
			devs[inst] = dev
		}
	}
	if len(devs) == 0 {
		return nil, errors.New("no BACnet device found yet: run a discovery first")
	}
	var out []otident.Identity
	for _, inst := range sortedInstances(devs) {
		if len(out) >= maxIdentifyDevices || ctx.Err() != nil {
			break
		}
		dev := devs[inst]
		obj := bacnet.ObjectID{Type: bacnet.ObjectDevice, Instance: inst}
		props := []uint32{bacnet.PropObjectName, bacnet.PropVendorName, bacnet.PropModelName, bacnet.PropFirmwareRevision,
			bacnet.PropApplicationSoftware, bacnet.PropDescription, 58 /* location */, 372 /* serial-number */}
		refs := make([]bacnet.PropertyRef, len(props))
		for i, p := range props {
			refs[i] = bacnet.PropertyRef{Property: p}
		}
		id := otident.Identity{DeviceKey: "bacnet:" + strconv.FormatUint(uint64(inst), 10), Protocol: "bacnet", Address: dev.Addr.String(),
			Raw: map[string]string{"device_instance": strconv.FormatUint(uint64(inst), 10)}}
		res, _, err := c.ReadMany(ctx, dev, []bacnet.ReadRequest{{Object: obj, Properties: refs}}, true)
		if err != nil {
			id.Err = err.Error()
			out = append(out, id)
			continue
		}
		for _, r := range res {
			if r.Err != nil {
				continue
			}
			v := text(r.Value)
			switch r.Property {
			case bacnet.PropObjectName:
				id.Name = v
			case bacnet.PropVendorName:
				id.Vendor = v
			case bacnet.PropModelName:
				id.Model = v
			case bacnet.PropFirmwareRevision:
				id.Firmware = v
			case bacnet.PropApplicationSoftware:
				id.Raw["application_software_version"] = v
			case bacnet.PropDescription:
				id.Description = v
			case 58:
				id.Location = v
			case 372:
				id.Serial = v
			}
		}
		if id.Firmware == "" {
			id.Firmware = id.Raw["application_software_version"]
		}
		if id.Empty() {
			id.Err = fmt.Sprintf("device %d gave no identity", inst)
		}
		out = append(out, id)
	}
	return out, nil //nolint:nilerr // a device that fails is recorded with its error; the others stand
}

func sortedInstances(m map[uint32]bacnet.Device) []uint32 {
	out := make([]uint32, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
