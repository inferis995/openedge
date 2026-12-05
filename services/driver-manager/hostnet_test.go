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
	} {
		g := models.Gateway{DriverType: c.driver, ConnectionConfig: models.ConnectionConfig{}}
		if c.mode != nil {
			g.ConnectionConfig["network_mode"] = c.mode
		}
		if got := usesHostNetwork(&g); got != c.host {
			t.Errorf("%s %v: host network %v", c.driver, c.mode, got)
		}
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
