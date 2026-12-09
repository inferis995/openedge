package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/ralph/industrial-edge-middleware/internal/otident"
)

// identify is the identify step of the OT asset inventory
// (docs/modules/OT_ASSETS.md): the CPU's system status lists 0x0011 and 0x001C,
// read on the connection the driver already holds. Read-only.
func (d *Driver) identify(_ context.Context) ([]otident.Identity, error) {
	d.configMu.RLock()
	client := d.s7Client
	var addr string
	if d.config != nil {
		addr = fmt.Sprint(firstOf(d.config.Gateway.ConnectionConfig, "ip", "ip_address"))
	}
	d.configMu.RUnlock()
	if client == nil || !client.IsConnected() {
		return nil, errors.New("PLC not connected")
	}
	m, err := client.Identify()
	if err != nil {
		return nil, err
	}
	id := otident.Identity{Protocol: "s7comm", Address: addr, Vendor: "Siemens", OrderNumber: m.OrderNumber, Firmware: m.Firmware,
		Hardware: m.Hardware, Serial: m.Serial, Name: m.StationName, Description: m.ModuleName, Location: m.Location,
		Model: m.ModuleType, Raw: map[string]string{"order_number": m.OrderNumber, "module_name": m.ModuleName, "module_type": m.ModuleType,
			"station": m.StationName, "plant": m.Plant, "copyright": m.Copyright}}
	if id.Model == "" {
		id.Model = m.ModuleName
	}
	return []otident.Identity{id}, nil
}

func firstOf(m map[string]interface{}, keys ...string) interface{} {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != "" {
			return v
		}
	}
	return ""
}
