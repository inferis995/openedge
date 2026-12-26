package cmd

import (
	"fmt"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// gatewayFields are the settings of a gateway given at its creation and
// changed later.
var gatewayFields = []field{
	{name: "name", kind: "string", help: "Name of the gateway"},
	{name: "area_id", opt: "area", kind: "integer", limit: []float64{1}, help: "The area it is in"},
	{name: "driver_type", opt: "driver", kind: "string", enum: models.DriverTypes(), help: "Protocol of the device"},
	{name: "scan_rate_ms", kind: "integer", limit: []float64{100}, help: "How often its tags are read, in ms (1000 if not given)"},
	{name: "zero_based", kind: "boolean", help: "Modbus: the first address of each table is 0, not 1"},
	{name: "edge_agent_id", kind: "integer", limit: []float64{0}, help: "The edge box that reads it; 0: the server"},
	{name: "enabled", kind: "boolean", help: "The gateway is read; false stops it and keeps everything"},
	{name: "latitude", kind: "number", limit: []float64{-90, 90}, help: "Position on the map, with longitude"},
	{name: "longitude", kind: "number", limit: []float64{-180, 180}, help: "Position on the map, with latitude"},
}

// connectionFields are the settings of the connection every driver has, or
// most; the others are given with --config.
var connectionFields = []field{
	{name: "host", kind: "string", help: "Address of the device or of its converter"},
	{name: "port", kind: "integer", limit: []float64{1, 65535}, help: "Port, when it is not the protocol's own"},
	{name: "stale_after_s", kind: "integer", null: true, limit: []float64{0, 2592000}, help: "Seconds of silence after which its tags are not good; 0: no check"},
	{name: "simulation", kind: "boolean", help: "Generate the values, without a device"},
	{name: "backup", kind: "object", null: true, help: `What differs on the second device of a redundant pair, as {"host":"10.0.0.2"}`},
}

// connectionExamples is a connection_config for each driver.
var connectionExamples = map[string]string{
	"S7":          `{"host":"192.168.1.20","rack":0,"slot":1}`,
	"MODBUS_TCP":  `{"host":"192.168.1.10","port":502,"slave_id":1}`,
	"OPC_UA":      `{"endpoint":"opc.tcp://192.168.1.30:4840","security_mode":"SignAndEncrypt","security_policy":"Basic256Sha256","auth_mode":"Username","username":"u","password":"p"}`,
	"ETHERNET_IP": `{"host":"192.168.1.50","path":"1,0"}`,
	"MQTT":        `{"host":"broker.example.com","port":1883,"username":"u","password":"p"}`,
	"REDIS":       `{"host":"192.168.1.60","port":6379,"db":0}`,
	"LORAWAN":     `{"server_type":"chirpstack","host":"192.168.1.70","port":1883,"application_id":"12"}`,
	"BACNET_IP":   `{"cov_enabled":true}`,
	"KNX_IP":      `{"host":"192.168.1.90"}`,
	"MBUS":        `{"host":"192.168.1.35","port":10001}`,
	"WMBUS":       `{"device":"/dev/ttyUSB0","mode":"T1","stale_after_s":900}`,
	"SNMP":        `{"host":"192.168.1.40","version":"2c","community":"public"}`,
	"IEC_104":     `{"host":"192.168.1.80","common_address":1}`,
	"DNP3":        `{"host":"192.168.1.81","master_address":1,"outstation_address":10}`,
}

// addressExamples is how a tag's address is written for each driver.
var addressExamples = map[string]string{
	"S7":          "DB10.DBD4, DB10.DBX0.3, DB10.STRING20.30, M10.0, IW64",
	"MODBUS_TCP":  "40001, 30001, 10001, 00001, 40010.3 (a bit), 40100.20 (a text), 3/40001 (unit 3)",
	"OPC_UA":      "ns=2;s=Line1.Temp, ns=3;i=1001",
	"ETHERNET_IP": "Motor_Speed, Program:Main.Recipe.Steps[3].Temp, @1/1/7:INT",
	"MQTT":        "plant/line1/data (and json_path when the payload is JSON)",
	"REDIS":       "line1:temp, line1#temp (a field of a hash)",
	"LORAWAN":     "sensor-01/temperature, sensor-01/@rssi",
	"BACNET_IP":   "1001/AI:3",
	"KNX_IP":      "1/2/3:9.001, 1/2/1:1.001>1/2/0 (the second is for commands)",
	"MBUS":        "5/0413, 12345678/0413 (meter and header of the record), 5/0 (its place in the answer)",
	"WMBUS":       "12345678/0C13",
	"SNMP":        "1.3.6.1.2.1.33.1.2.5.0*0.1 (times a factor)",
	"IEC_104":     "1/1001:sp, 1/1001:sp>5002 (the second is for commands)",
	"DNP3":        "30/5, 1/0>12/0 (the second is for commands)",
}

// driverTable is the drivers with an example for each, one per line.
func driverTable(examples map[string]string) string {
	var b strings.Builder
	for _, d := range models.DriverTypes() {
		_, _ = fmt.Fprintf(&b, "  %-12s %s\n", d, examples[d])
	}
	return b.String()
}
