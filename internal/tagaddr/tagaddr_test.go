package tagaddr

import (
	"errors"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

type options = map[string]interface{}

// What a driver would refuse in its log is refused when the gateway is saved.
func TestCheckConnection(t *testing.T) {
	good := map[string]options{
		"S7": {"host": "10.0.0.1"}, "MODBUS_TCP": {"host": "10.0.0.1"}, "OPC_UA": {"endpoint": "opc.tcp://10.0.0.1:4840"},
		"MQTT": {"host": "plant"}, "REDIS": {"host": "plant"}, "LORAWAN": {"host": "eu1.cloud.thethings.network", "application_id": "my-app"}, "BACNET_IP": {}, "KNX_IP": {"host": "10.0.0.5"},
		"MBUS": {"host": "10.0.0.9"}, "WMBUS": {"device": "/dev/ttyUSB0", "mode": "C1"}, "SNMP": {"host": "10.0.0.5", "trap_port": 1162.0},
		"ETHERNET_IP": {"host": "10.0.0.7", "path": ""}, "IEC_104": {"host": "10.0.0.5", "common_address": 3.0},
		"DNP3": {"host": "10.0.0.6", "outstation_address": 10.0},
	}
	for _, driver := range models.DriverTypes() {
		if good[driver] == nil {
			t.Errorf("%s has no connection in this test", driver)
		}
		if err := CheckConnection(driver, good[driver]); err != nil {
			t.Errorf("%s %v: %v", driver, good[driver], err)
		}
	}

	for _, c := range []struct {
		want, driver string // what the message must name
		connection   options
	}{
		{"host", "S7", options{}},
		{"rack", "S7", options{"host": "10.0.0.1", "rack": "first"}},
		{"host", "MODBUS_TCP", options{"port": 502.0}},
		{"endpoint", "OPC_UA", options{}},
		{"username", "MQTT", options{"host": "plant", "password": "p"}},
		{"db", "REDIS", options{"host": "plant", "db": "first"}},
		{"priority", "BACNET_IP", options{"writes_enabled": true, "write_priority": 3.0}},
		{"host", "KNX_IP", options{"mode": "tunnel"}},
		{"host", "MBUS", options{}},
		{"device", "WMBUS", options{"mode": "T1"}},
		{"host", "SNMP", options{}},
		{"user", "SNMP", options{"host": "10.0.0.5", "version": "3"}},
		{"host", "ETHERNET_IP", options{"path": "1,0"}},
		{"host", "IEC_104", options{"common_address": 3.0}},
		{"address", "DNP3", options{"host": "h", "master_address": 1.0, "outstation_address": 1.0}},

		{"no setting ip, rak", "S7", options{"host": "10.0.0.1", "ip": "10.0.0.1", "rak": 1.0}},
		{"no setting unit_id", "MODBUS_TCP", options{"host": "10.0.0.1", "unit_id": 1.0, "simulation": true}},
		{"backup: S7 has no setting ip", "S7", options{"host": "10.0.0.1", "backup": options{"ip": "10.0.0.2"}}},
		{"stale_after_s", "S7", options{"host": "10.0.0.1", "stale_after_s": "often"}},
		{"stale_after_s", "S7", options{"host": "10.0.0.1", "stale_after_s": -1.0}},
		{"simulation", "S7", options{"host": "10.0.0.1", "simulation": "yes"}},
		{"backup", "S7", options{"host": "10.0.0.1", "backup": "10.0.0.2"}},
		{"backup: rack", "S7", options{"host": "10.0.0.1", "backup": options{"host": "10.0.0.2", "rack": "first"}}},
	} {
		if err := CheckConnection(c.driver, c.connection); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s %v: %v; the message must name %q", c.driver, c.connection, err, c.want)
		}
	}

	for _, c := range []options{
		{"simulation": true},
		{"host": "10.0.0.1", "stale_after_s": 30.0, "backup": options{"host": "10.0.0.2"}},
	} {
		if err := CheckConnection("S7", c); err != nil {
			t.Errorf("%v: %v", c, err)
		}
	}
}

func TestCheckWrite(t *testing.T) {
	for _, c := range []struct{ driver, address, want string }{
		{"S7", "DB1.DBD4", ""}, {"S7", "IW2", "inputs"}, {"S7", "T5", "timers"},
		{"MODBUS_TCP", "HR1", ""}, {"MODBUS_TCP", "IR1", "read-only"},
		{"OPC_UA", "ns=2;s=A", ""}, {"MQTT", "plant/a", ""}, {"REDIS", "plant:a", ""},
		{"BACNET_IP", "1001/AV:1", ""}, {"BACNET_IP", "1001/BO:3", ""}, {"BACNET_IP", "1001/MSV:2", ""},
		{"BACNET_IP", "1001/AI:1", "analog-input points are not commanded"},
		{"BACNET_IP", "1001/LSZ:4", "life-safety-zone points are not commanded"},
		{"BACNET_IP", "1001/AV:1/high-limit", "only a present value"},
		{"BACNET_IP", "1001/AV:1/priority-array[8]", "only a present value"},
		{"BACNET_IP", "garbage", "BACnet point"},
		{"KNX_IP", "1/1/2:9.001", ""}, {"KNX_IP", "1/1/2", "type"},
		{"SNMP", "1.3.6.1.2.1.33.1.9.7.0", ""}, {"SNMP", "trap:linkDown/2", "trap"},
		{"ETHERNET_IP", "Program:Main.Counter", ""},
		{"IEC_104", "1/5001:sc", ""}, {"IEC_104", "1/1001:dp>5002", ""}, {"IEC_104", "1/3001:it", "integrated total"},
		{"DNP3", "10/0", ""}, {"DNP3", "40/1:float", ""}, {"DNP3", "1/0>12/0", ""}, {"DNP3", "30/0", "give it an output"},
		{"LORAWAN", "a/b", "downlink"}, {"MBUS", "12345678/0C13", "meters"}, {"WMBUS", "12345678/0C13", "meters"},
		{models.CalculatedDriver, "calc-1", "expression"},
	} {
		g := Gateway{Driver: c.driver}
		err := g.CheckWrite(c.address, options{"writes_enabled": true})
		if c.want == "" && err != nil || c.want != "" && (!errors.Is(err, ErrNotWritten) || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s %s: %v; want %q", c.driver, c.address, err, c.want)
		}
	}

	// Where a command moves equipment that others command too, somebody
	// switches it on first.
	for driver, address := range map[string]string{"BACNET_IP": "1001/AV:1", "KNX_IP": "1/1/2:9.001", "SNMP": "1.3.6.1.2.1.33.1.9.7.0",
		"ETHERNET_IP": "Counter", "IEC_104": "1/5001:sc", "DNP3": "10/0"} {
		if err := (Gateway{Driver: driver}).CheckWrite(address, options{}); err == nil || !strings.Contains(err.Error(), "writes_enabled") {
			t.Errorf("%s with commands off: %v", driver, err)
		}
	}
	if err := (Gateway{Driver: "S7"}).CheckWrite("DB1.DBD4", nil); err != nil {
		t.Error(err)
	}
}

// Nobody is offered to write a tag whose address takes no writes.
func TestFitMakesReadOnly(t *testing.T) {
	for _, c := range []struct{ driver, address, dataType, want string }{
		{"S7", "DB1.DBD4", "REAL", models.WriteAccessOperate}, {"S7", "IW2", "INT", models.WriteAccessNone},
		{"MODBUS_TCP", "HR1", "INT", models.WriteAccessOperate}, {"MODBUS_TCP", "IR1", "INT", models.WriteAccessNone},
		{"BACNET_IP", "1001/AI:1", "REAL", models.WriteAccessNone}, {"WMBUS", "12345678/0C13", "LREAL", models.WriteAccessNone},
	} {
		tag := models.Tag{Code: c.address, DataType: c.dataType, WriteAccess: models.WriteAccessOperate}
		if err := (Gateway{Driver: c.driver}).Fit(&tag); err != nil || tag.WriteAccess != c.want {
			t.Errorf("%s %s: %s, %v; want %s", c.driver, c.address, tag.WriteAccess, err, c.want)
		}
	}
}
