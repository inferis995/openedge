package handlers

import "testing"

func TestParseGatewayConnConfig(t *testing.T) {
	for _, tc := range []struct {
		driver, cfg, host string
		port              int
		tls               bool
	}{
		{"S7", `{"host": "10.10.1.10", "rack": 0, "slot": 1}`, "10.10.1.10", 102, false},
		{"MODBUS_TCP", `{"host": "10.10.1.20", "port": 1502}`, "10.10.1.20", 1502, false},
		{"OPC_UA", `{"endpoint": "opc.tcp://10.1.2.3:4843", "security_mode": "SignAndEncrypt"}`, "10.1.2.3", 4843, true},
		{"OPC_UA", `{"endpoint": "opc.tcp://10.1.2.3:4843", "security_mode": "Sign"}`, "10.1.2.3", 4843, false},
		{"LORAWAN", `{"host": "eu1.example.org", "application_id": "my-app", "tls": true}`, "eu1.example.org", 8883, true},
		{"MQTT", `{"host": "broker.example.org"}`, "broker.example.org", 1883, false},
		{"CALCULATED", `{}`, "", 0, false},
		{"S7", ``, "", 0, false},
	} {
		e := GatewayInfraEntry{DriverType: tc.driver}
		parseGatewayConnConfig([]byte(tc.cfg), &e)
		if e.Host != tc.host || e.Port != tc.port || e.TLSEnabled != tc.tls {
			t.Errorf("%s %s: got %q %d tls=%v", tc.driver, tc.cfg, e.Host, e.Port, e.TLSEnabled)
		}
	}
	s := computeInfraSummary([]GatewayInfraEntry{{DriverType: "CALCULATED"}, {DriverType: "S7"}})
	if s.TLSMissing != 1 {
		t.Errorf("a gateway of calculated tags has no link to encrypt: TLSMissing = %d", s.TLSMissing)
	}
}
