package cmd

import (
	"reflect"
	"strings"
	"testing"
)

func TestGatewayCommandsSendWhatTheAPIReads(t *testing.T) {
	type m = map[string]interface{}
	for _, c := range []struct {
		args []string
		want call // the last call
	}{
		{[]string{"create", "--area", "3", "--name", "Loggers", "--driver", "MQTT", "--host", "b", "--stale-after-s", "86400",
			"--config", `{"decoder_preset":"mido","alarms_on_history":true}`}, call{"POST", "/api/gateways", m{"area_id": 3.0, "name": "Loggers",
			"driver_type": "MQTT", "connection_config": m{"host": "b", "stale_after_s": 86400.0, "decoder_preset": "mido", "alarms_on_history": true}}}},
		{[]string{"create", "--area", "3", "--name", "Trial", "--driver", "S7", "--simulation", "--edge-agent-id", "2"},
			call{"POST", "/api/gateways", m{"area_id": 3.0, "name": "Trial", "driver_type": "S7", "edge_agent_id": 2.0, "connection_config": m{"simulation": true}}}},
		{[]string{"set", "3", "--name", "PLC 2"}, call{"PUT", "/api/gateways/3", m{"name": "PLC 2"}}},
		{[]string{"set", "3", "--backup", `{"host":"10.0.0.2"}`, "--config", `{"slot":null}`},
			call{"PUT", "/api/gateways/3", m{"connection_config": m{"host": "10.0.0.1", "password": "********", "backup": m{"host": "10.0.0.2"}}}}},
		{[]string{"set", "3", "--area", "5"}, call{"PUT", "/api/gateways/3", m{"area_id": 5.0}}},
		{[]string{"copy", "3", "--name", "Pump 2", "--area", "5", "--set", "host=10.0.0.12", "--set", "slot=2", "--set", "backup=null", "--set", `password="1234"`,
			"--disabled", "--names", "P01=P02", "--addresses", "DB10.=DB11."}, call{"POST", "/api/gateways/3/copy", m{"name": "Pump 2", "area_id": 5.0, "enabled": false,
			"connection_config": m{"host": "10.0.0.12", "slot": 2.0, "backup": nil, "password": "1234"},
			"replace_in_names":  m{"from": "P01", "to": "P02"}, "replace_in_addresses": m{"from": "DB10.", "to": "DB11."}}}},
		{[]string{"disable", "3"}, call{"PUT", "/api/gateways/3", m{"enabled": false}}},
		{[]string{"delete", "3", "--force"}, call{"DELETE", "/api/gateways/3", nil}},
		{[]string{"list", "--area", "2"}, call{"GET", "/api/gateways?area_id=2", nil}},
		{[]string{"diagnostics", "3"}, call{"GET", "/api/gateways/3/diagnostics", nil}},
		{[]string{"test", "3"}, call{"POST", "/api/gateways/3/test", nil}},
		{[]string{"browse", "3", "i=85"}, call{"POST", "/api/gateways/3/browse", m{"node_id": "i=85"}}},
		{[]string{"lorawan", "3"}, call{"GET", "/api/gateways/3/lorawan/devices", nil}},
		{[]string{"lorawan", "import", "3"}, call{"POST", "/api/gateways/3/lorawan/devices/import",
			m{"devices": []interface{}{m{"device_id": "s1", "fields": []interface{}{m{"name": "temperature", "data_type": "REAL", "historize": true}}}}}}},
		{[]string{"lorawan", "downlink", "3", "v2", "0100", "--port", "10"}, call{"POST", "/api/gateways/3/lorawan/downlink",
			m{"device_id": "v2", "dev_eui": "", "payload_hex": "0100", "f_port": 10.0, "confirmed": false}}},
	} {
		srv, calls := plant(t, map[string]string{
			"GET /api/gateways":         `200 [{"id":3,"name":"PLC","driver_type":"S7","enabled":true,"connection_status":"online","state":"simulated","tag_counts":{"total":2,"good":1,"bad":1}}]`,
			"GET /api/gateways/3":       `200 {"id":3,"connection_config":{"host":"10.0.0.1","slot":1,"password":"********"}}`,
			"POST /api/gateways/3/test": `200 {"success":true,"message":"answers"}`,
			"GET /api/gateways/3/diagnostics": `200 {"id":3,"name":"PLC","driver_type":"S7","enabled":true,"connection_status":"error","current":true,"driver":{
				"state":"error","error":"no route to host","tags":{"total":2,"bad":2},"scans":[{"every_ms":1000,"tags":2,"last_ms":12.5}],
				"problems":[{"tag_id":7,"alias":"P","address":"DB1.DBW0","quality":2,"reason":"comm_failure","message":"timeout"}]}}`,
			"GET /api/gateways/3/lorawan/devices": `200 [{"device_id":"s1","last_seen":"2026-12-24T10:00:00Z","available_fields":{"temperature":"21"},"field_types":{"temperature":"REAL"},"existing_tags":[]}]`,
		})
		run(t, append(append([]string{"gateways"}, c.args...), "--url", srv.URL, "--token", "tok")...)
		if got := (*calls)[len(*calls)-1]; !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\ngot  %v\nwant %v", strings.Join(c.args, " "), got, c.want)
		}
	}
}

func TestGatewayState(t *testing.T) {
	for want, c := range map[string]struct {
		enabled                bool
		status, state, problem string
	}{
		"off":                     {false, "offline", "", ""},
		"online":                  {true, "online", "online", ""},
		"simulated":               {true, "online", "simulated", ""},
		"error: no route to host": {true, "error", "error", "no route to host"},
		"offline":                 {true, "offline", "error", "what it said last"},
		"unknown":                 {true, "", "", ""},
	} {
		if got := gatewayState(c.enabled, c.status, c.state, c.problem); got != want {
			t.Errorf("%+v: %q, want %q", c, got, want)
		}
	}
}
