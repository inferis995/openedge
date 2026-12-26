package main

import (
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

func TestBACnetDriversRunOnTheHostNetwork(t *testing.T) {
	for _, c := range []struct {
		driver string
		mode   interface{}
		host   bool
	}{
		{"BACNET_IP", nil, true},
		{"BACNET_IP", "host", true},
		{"BACNET_IP", " Bridge ", false},
		{"KNX_IP", nil, true},
		{"KNX_IP", "bridge", false},
		{"MODBUS_TCP", "host", false},
		{"OPC_UA", nil, false},
		{"SNMP", nil, false},
	} {
		g := models.Gateway{DriverType: c.driver, ConnectionConfig: models.ConnectionConfig{}}
		if c.mode != nil {
			g.ConnectionConfig["network_mode"] = c.mode
		}
		if got := usesHostNetwork(&g); got != c.host {
			t.Errorf("%s %v: host network %v", c.driver, c.mode, got)
		}
	}
	// SNMP: on the host network only to receive traps.
	traps := models.Gateway{DriverType: "SNMP", ConnectionConfig: models.ConnectionConfig{"host": "10.0.0.5", "trap_port": 1162.0}}
	if !usesHostNetwork(&traps) {
		t.Error("an SNMP gateway receiving traps is not on the host network")
	}
	traps.ConnectionConfig["network_mode"] = "bridge"
	if usesHostNetwork(&traps) {
		t.Error("network_mode bridge ignored")
	}
	t.Setenv("HOST_NET_DB_PORT", "15432")
	if h, p, mh, mp := hostNetworkEndpoints(); h != "127.0.0.1" || p != "15432" || mh != "127.0.0.1" || mp != "18830" {
		t.Errorf("endpoints %s:%s %s:%s", h, p, mh, mp)
	}
}

func TestStrayDriverName(t *testing.T) {
	for name, want := range map[string]bool{"/driver-bacnet-12": true, "driver-knx-3": true, "/driver-manager": false,
		"/driver-bacnet-12-old": false, "/openedge-core-api-1": false} {
		if strayDriverName.MatchString(name) != want {
			t.Errorf("%s: %v", name, !want)
		}
	}
}

func TestSerialDevice(t *testing.T) {
	for _, c := range []struct {
		driver string
		cfg    models.ConnectionConfig
		want   string
	}{
		{"MBUS", models.ConnectionConfig{"transport": "serial", "device": "/dev/ttyUSB0"}, "/dev/ttyUSB0"},
		{"MBUS", models.ConnectionConfig{"host": "10.0.0.9"}, ""},
		{"MBUS", models.ConnectionConfig{"transport": "serial", "device": "/dev/../etc/passwd"}, ""},
		{"MODBUS_TCP", models.ConnectionConfig{"transport": "serial", "device": "/dev/ttyUSB0"}, ""},
		{"MODBUS_TCP", models.ConnectionConfig{"transport": "rtu", "device": "/dev/ttyUSB0"}, "/dev/ttyUSB0"},
		{"MODBUS_TCP", models.ConnectionConfig{"transport": " RTU ", "device": " /dev/serial/by-id/usb-FTDI-port0 "}, "/dev/serial/by-id/usb-FTDI-port0"},
		{"MODBUS_TCP", models.ConnectionConfig{"transport": "rtu", "device": "/dev/../etc/passwd"}, ""},
		{"MODBUS_TCP", models.ConnectionConfig{"transport": "rtuovertcp", "host": "10.0.0.4", "device": "/dev/ttyUSB0"}, ""},
		{"MODBUS_TCP", models.ConnectionConfig{"host": "10.0.0.4"}, ""},
		{"WMBUS", models.ConnectionConfig{"device": "/dev/ttyUSB1"}, "/dev/ttyUSB1"},
		{"WMBUS", models.ConnectionConfig{"transport": "tcp", "host": "10.0.0.4", "port": 4001.0}, ""},
	} {
		g := models.Gateway{DriverType: c.driver, ConnectionConfig: c.cfg}
		if got := serialDevice(&g); got != c.want {
			t.Errorf("%s %v: %q, want %q", c.driver, c.cfg, got, c.want)
		}
	}
}
