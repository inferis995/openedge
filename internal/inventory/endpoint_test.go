package inventory_test

import (
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/inventory"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

type options = map[string]interface{}

func TestEndpoint(t *testing.T) {
	for _, c := range []struct {
		driver     string
		connection options
		want       string
	}{
		{"MODBUS_TCP", options{"host": "192.168.1.50", "slave_id": 3.0}, "192.168.1.50:502, slave 3"},
		{"MODBUS_TCP", options{"transport": "rtu", "device": "/dev/ttyUSB0", "baud_rate": 9600.0, "parity": "even", "slave_id": 7.0},
			"/dev/ttyUSB0 (9600 baud, parità E), slave 7"},
		// A line behind a converter opens like plain TCP and never answers it:
		// whoever looks for the fault reads the difference here.
		{"MODBUS_TCP", options{"transport": "rtuovertcp", "host": "10.0.0.5", "port": 4001.0}, "10.0.0.5:4001 (RTU over TCP), slave 1"},
		{"S7", options{"host": "192.168.0.1", "slot": 2.0}, "192.168.0.1:102, rack 0 slot 2"},
		{"S7", options{"host": "192.168.0.1", "backup": options{"host": "192.168.0.2"}},
			"192.168.0.1:102, rack 0 slot 1; riserva: 192.168.0.2:102, rack 0 slot 1"},
		{"S7", options{}, "collegamento non configurato"},
		{"S7", options{"simulation": true}, "simulato, nessun dispositivo"},
		{"OPC_UA", options{"endpoint": "opc.tcp://10.1.1.7:4840/UA/Server"}, "opc.tcp://10.1.1.7:4840"},
		{"MQTT", options{}, "broker interno OpenEdge"},
		{"MQTT", options{"host": "broker.example.com"}, "mqtt://broker.example.com:1883"},
		{"MQTT", options{"host": "broker.example.com", "tls": true}, "mqtts://broker.example.com:8883"},
		{"SNMP", options{"host": "10.0.0.5"}, "10.0.0.5:161"},
		{"BACNET_IP", options{}, "tutta la rete"},
		{"SOMETHING_NEW", options{"host": "1.2.3.4"}, "–"},
	} {
		if got := inventory.Endpoint(c.driver, c.connection); got != c.want {
			t.Errorf("%s %v: %q, want %q", c.driver, c.connection, got, c.want)
		}
	}
}

// The inventory is exported and handed to somebody outside the company, and a
// connection holds passwords: none is in the line, whatever its name.
func TestNoCredentialReachesTheInventory(t *testing.T) {
	const canary = "SuperSegreta123!"
	for _, driver := range models.DriverTypes() {
		config := options{"host": "10.0.0.1", "endpoint": "opc.tcp://u:" + canary + "@10.0.0.1:4840", "username": "operatore",
			"application_id": "my-app", "outstation_address": 10.0}
		for _, k := range []string{"password", "secret", "token", "private_key", "key", "client_secret", "api_key", "community",
			"passphrase", "auth_password", "a_setting_nobody_has_added_yet"} {
			config[k] = canary
		}
		config["backup"] = options{"host": "10.0.0.2", "password": canary}
		if got := inventory.Endpoint(driver, config); strings.Contains(got, canary) {
			t.Errorf("%s: %q", driver, got)
		}
	}
}
