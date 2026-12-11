package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/gosnmp/gosnmp"

	"github.com/ralph/industrial-edge-middleware/internal/otident"
)

// The identify step of the OT asset inventory (docs/modules/OT_ASSETS.md): the
// system group (sysDescr, sysObjectID, sysName, sysLocation) and, where the
// agent has it, the ENTITY-MIB row of entity 1 (manufacturer, model,
// serial number, hardware, firmware and software revisions). GETs only.

var identOIDs = map[string]string{
	".1.3.6.1.2.1.1.1.0": "sysDescr", ".1.3.6.1.2.1.1.2.0": "sysObjectID", ".1.3.6.1.2.1.1.5.0": "sysName", ".1.3.6.1.2.1.1.6.0": "sysLocation",
}

var entityOIDs = map[string]string{
	".1.3.6.1.2.1.47.1.1.1.1.2.1": "entPhysicalDescr", ".1.3.6.1.2.1.47.1.1.1.1.8.1": "entPhysicalHardwareRev",
	".1.3.6.1.2.1.47.1.1.1.1.9.1": "entPhysicalFirmwareRev", ".1.3.6.1.2.1.47.1.1.1.1.10.1": "entPhysicalSoftwareRev",
	".1.3.6.1.2.1.47.1.1.1.1.11.1": "entPhysicalSerialNum", ".1.3.6.1.2.1.47.1.1.1.1.12.1": "entPhysicalMfgName",
	".1.3.6.1.2.1.47.1.1.1.1.13.1": "entPhysicalModelName",
}

func pduText(p gosnmp.SnmpPDU) string {
	switch p.Type {
	case gosnmp.NoSuchObject, gosnmp.NoSuchInstance, gosnmp.EndOfMibView, gosnmp.Null:
		return ""
	}
	switch v := p.Value.(type) {
	case []byte:
		return string(v)
	case string:
		return v
	case nil:
		return ""
	}
	return fmt.Sprint(p.Value)
}

func (d *Driver) identify(ctx context.Context) ([]otident.Identity, error) {
	keys := func(m map[string]string) []string {
		out := make([]string, 0, len(m))
		for k := range m {
			out = append(out, k)
		}
		return out
	}
	sys, err := d.get(ctx, keys(identOIDs))
	if err != nil {
		return nil, err
	}
	raw := map[string]string{}
	for oid, name := range identOIDs {
		if v, ok := sys[oid]; ok {
			if t := pduText(v); t != "" {
				raw[name] = t
			}
		}
	}
	if ent, err := d.get(ctx, keys(entityOIDs)); err == nil {
		for oid, name := range entityOIDs {
			if v, ok := ent[oid]; ok {
				if t := pduText(v); t != "" {
					raw[name] = t
				}
			}
		}
	}
	addr := ""
	if cfg := d.cfg(); cfg != nil {
		addr = cfg.SNMP.Host
	}
	id := otident.Identity{Protocol: "snmp", Address: addr, Vendor: raw["entPhysicalMfgName"], Model: raw["entPhysicalModelName"],
		Serial: raw["entPhysicalSerialNum"], Hardware: raw["entPhysicalHardwareRev"], Firmware: raw["entPhysicalFirmwareRev"],
		Name: raw["sysName"], Description: raw["sysDescr"], Location: raw["sysLocation"], Raw: raw}
	if id.Firmware == "" {
		id.Firmware = raw["entPhysicalSoftwareRev"]
	}
	if id.Model == "" && raw["entPhysicalDescr"] != "" && !strings.Contains(raw["entPhysicalDescr"], "\n") {
		id.ProductFamily = raw["entPhysicalDescr"]
	}
	return []otident.Identity{id}, nil
}
