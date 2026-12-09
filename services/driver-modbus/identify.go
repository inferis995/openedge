package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/otident"
)

// identify is the identify step of the OT asset inventory
// (docs/modules/OT_ASSETS.md): Read Device Identification (function 43 / MEI 14)
// on a short connection of its own, to the unit the gateway reads.
// Read-only; a device without the function answers "illegal function",
// which is recorded as such. Modbus RTU on a serial line is not asked:
// the line belongs to the polling.
func (d *Driver) identify(ctx context.Context) ([]otident.Identity, error) {
	d.configMu.RLock()
	var cc map[string]interface{}
	if d.config != nil {
		cc = d.config.Gateway.ConnectionConfig
	}
	d.configMu.RUnlock()
	if cc == nil {
		return nil, errors.New("no configuration loaded")
	}
	str := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := cc[k]; ok {
				if s := strings.TrimSpace(fmt.Sprint(v)); s != "" && s != "<nil>" {
					return s
				}
			}
		}
		return ""
	}
	if t := strings.ToLower(str("transport", "mode")); t == "rtu" {
		return nil, errors.New("modbus RTU on a serial line: not asked")
	}
	host := str("ip", "ip_address", "host")
	if host == "" {
		return nil, errors.New("no address configured")
	}
	port := str("port")
	if port == "" {
		port = "502"
	}
	if strings.Contains(port, ".") {
		port = strings.SplitN(port, ".", 2)[0]
	}
	unit := byte(1)
	if u := str("slave_id", "unit_id"); u != "" {
		var n int
		if _, err := fmt.Sscan(strings.SplitN(u, ".", 2)[0], &n); err == nil && n >= 0 && n <= 255 {
			unit = byte(n)
		}
	}
	addr := net.JoinHostPort(host, port)
	id, err := otident.ModbusDeviceID(ctx, addr, unit)
	if err != nil {
		return nil, err
	}
	id.Address = addr
	return []otident.Identity{*id}, nil
}
