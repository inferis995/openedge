package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/ralph/industrial-edge-middleware/internal/otident"
)

// identify is the identify step of the OT asset inventory
// (docs/modules/OT_ASSETS.md): the server's BuildInfo (Server_ServerStatus_BuildInfo,
// nodes i=2261…2266) — product, manufacturer, software version, build —
// read on the session the driver holds. Read-only.
func (d *Driver) identify(_ context.Context) ([]otident.Identity, error) {
	d.configMu.RLock()
	client := d.opcuaClient
	endpoint := ""
	if d.config != nil {
		endpoint, _ = d.config.Gateway.ConnectionConfig["endpoint"].(string)
	}
	d.configMu.RUnlock()
	if client == nil || !client.IsConnected() {
		return nil, errors.New("server not connected")
	}
	nodes := map[string]string{"i=2261": "ProductName", "i=2262": "ProductUri", "i=2263": "ManufacturerName",
		"i=2264": "SoftwareVersion", "i=2265": "BuildNumber", "i=2266": "BuildDate"}
	raw := map[string]string{}
	var firstErr error
	for node, name := range nodes {
		v, _, err := client.ReadValue(node)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if v != nil {
			raw[name] = fmt.Sprint(v)
		}
	}
	if len(raw) == 0 {
		if firstErr == nil {
			firstErr = errors.New("the server has no BuildInfo")
		}
		return nil, firstErr
	}
	id := otident.Identity{Protocol: "opcua", Address: endpoint, Vendor: raw["ManufacturerName"], Model: raw["ProductName"],
		Firmware: raw["SoftwareVersion"], Raw: raw}
	if b := raw["BuildNumber"]; b != "" && id.Firmware != "" && b != id.Firmware {
		id.Hardware = ""
		id.Raw["build"] = b
	}
	return []otident.Identity{id}, nil
}
