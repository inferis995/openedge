package lorawan

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// The messages in testdata were written by the network servers' own code: the
// MQTT frontend of The Things Stack 3.37 and the message definitions of
// ChirpStack 4.20 and 3.12.

const application4 = "17c82e96-be03-4f38-aef3-f83d48582d97"

//nolint:gocyclo // a table, and what is true of each of its rows
func TestParse(t *testing.T) {
	chirpStack, tts := &Config{Server: ChirpStack}, &Config{Server: TheThingsStack}
	at := time.Date(2026, 3, 2, 8, 15, 30, 482913000, time.UTC)
	for _, c := range []struct {
		server             *Config
		file, kind, device string
		alive              bool
		problem            string
		values             map[string]interface{} // nil: the event does not say
	}{
		{chirpStack, "chirpstack4-up", "up", "Cold room 1", true, "", map[string]interface{}{
			"temperature": 21.7, "battery": int64(99), "door": "closed", "alarm": false, "probe.t": 4.2, "history[1].t": 21.6, "co2": nil,
			"@rssi": -57.0, "@snr": 10.2, "@gateways": 2, "@f_cnt": uint32(142), "@f_port": 85, "@payload": "0175630367d900"}},
		{chirpStack, "chirpstack4-status", "status", "Cold room 1", true, "", map[string]interface{}{"@battery": 75.59055, "@margin": 10}},
		{chirpStack, "chirpstack4-join", "join", "Cold room 1", true, "", nil},
		{chirpStack, "chirpstack4-ack", "ack", "Cold room 1", true, "", nil},
		{chirpStack, "chirpstack4-log", "log", "Cold room 1", false, "UPLINK_CODEC: TypeError: cannot read property 'length' of undefined", nil},
		{chirpStack, "chirpstack3-up", "up", "garden-sensor", true, "", map[string]interface{}{
			"temperatureSensor.1": 25.5, "@rssi": -48.0, "@snr": 9.0, "@gateways": 1, "@f_cnt": uint32(10)}},
		{chirpStack, "chirpstack3-status", "status", "garden-sensor", true, "", map[string]interface{}{"@battery": 75.0, "@margin": 6}},
		{chirpStack, "chirpstack3-error", "error", "garden-sensor", false, "UPLINK_CODEC: codec: invalid length", nil},
		{tts, "tts-up", "up", "em300-01", true, "", map[string]interface{}{
			"temperature": 21.1, "probe.t": 4.2, "history[0].t": 21.5, "status": "ok", "co2": nil,
			"@rssi": -57.0, "@snr": 10.2, "@gateways": 2, "@f_cnt": uint32(11), "@battery": 98.4252}},
		{tts, "tts-join", "join", "em300-01", true, "", nil},
		{tts, "tts-ack", "ack", "em300-01", true, "", nil},
		{tts, "tts-failed", "failed", "em300-01", false, "a downlink was not sent: application downlink payload is too long", nil},
	} {
		payload, err := os.ReadFile("testdata/" + c.file + ".json")
		if err != nil {
			t.Fatal(err)
		}
		topic := "v3/plant-sensors/devices/em300-01/" + c.kind
		if c.server == chirpStack {
			topic = "application/" + application4 + "/device/24e124136b502217/event/" + c.kind
		}
		e, err := c.server.Parse(topic, payload)
		if err != nil {
			t.Errorf("%s: %v", c.file, err)
			continue
		}
		if e.Device != c.device || e.EUI != "24e124136b502217" || e.Alive != c.alive || e.Problem != c.problem || (e.Uplink != nil) != (c.kind == "up") {
			t.Errorf("%s: %+v", c.file, e)
		}
		if c.server == chirpStack && !e.At.Equal(at) || e.At.IsZero() {
			t.Errorf("%s: at %s", c.file, e.At)
		}
		for field, want := range c.values {
			if got, ok := e.Value(field); !ok || !reflect.DeepEqual(got, want) {
				t.Errorf("%s: %s is %v (%T), %v; want %v (%T)", c.file, field, got, got, ok, want, want)
			}
		}
		for _, field := range []string{"nothing", "probe.x", "history[7].t", "temperature.x", "@margins"} {
			if v, ok := e.Value(field); ok {
				t.Errorf("%s: %s is %v", c.file, field, v)
			}
		}
		// Every field in the list can be used as an address, with the type
		// suggested for it.
		for field, v := range e.Fields() {
			dt, _ := models.ParseDataType(Suggest(field, v))
			if err := CheckAddress("x/"+field, dt); err != nil {
				t.Errorf("%s: %s: %v", c.file, field, err)
			}
			if got, ok := e.Value(field); !ok || !reflect.DeepEqual(got, v) {
				t.Errorf("%s: the field %s of the list is %v, not %v", c.file, field, got, v)
			}
		}
	}

	for topic, payload := range map[string]string{
		"application/12/device/24e124136b502217/event/up": `{"devAddr`,
		"application/12/up": `{"devAddr":"00189440"}`,
	} {
		if e, err := chirpStack.Parse(topic, []byte(payload)); err == nil {
			t.Errorf("%s %s: %+v", topic, payload, e)
		}
	}
	if e, err := chirpStack.Parse("application/12/device/24e124136b502217/event/txack", []byte(`{}`)); e != nil || err != nil {
		t.Errorf("%+v, %v", e, err)
	}
}

func TestValuesAsTheyAreWritten(t *testing.T) {
	e, err := (&Config{Server: ChirpStack}).Parse("application/12/device/24e124136b502217/event/up", []byte(
		`{"object":{"energy":9007199254740993,"total":18446744073709551615,"small":1e-3,"a.b":{"c[0]":7},"huge":1e999}}`))
	if err != nil {
		t.Fatal(err)
	}
	for field, want := range map[string]interface{}{"energy": int64(9007199254740993), "total": uint64(18446744073709551615), "small": 0.001,
		`a\.b.c\[0]`: int64(7)} {
		if got, ok := e.Value(field); !ok || got != want {
			t.Errorf("%s is %v (%T), want %v", field, got, got, want)
		}
	}
	if v, _ := e.Value("huge"); v == nil {
		t.Error("huge has no value")
	} else if _, isError := v.(error); !isError {
		t.Errorf("huge is %v", v)
	}
	if _, ok := e.Fields()[`a\.b.c\[0]`]; !ok {
		t.Errorf("the fields are %v", e.Fields())
	}
}

func TestBatteryNotKnown(t *testing.T) {
	for _, m := range []string{`{"margin":-3,"batteryLevelUnavailable":true}`, `{"margin":7,"externalPowerSource":true,"batteryLevel":0}`} {
		e, err := (&Config{Server: ChirpStack}).Parse("application/12/device/24e124136b502217/event/status", []byte(m))
		if err != nil {
			t.Fatal(err)
		}
		v, _ := e.Value("@battery")
		if _, isError := v.(error); !isError {
			t.Errorf("%s: the battery is %v", m, v)
		}
		if _, listed := e.Fields()["@battery"]; listed {
			t.Errorf("%s: the battery is offered as a field", m)
		}
	}
}

func TestField(t *testing.T) {
	e := &Event{Device: "Hall 1/Sensor", EUI: "24e124136b502217"}
	for address, want := range map[string]string{
		"hall 1/sensor/temperature": "temperature", "24E124136B502217/probe.t": "probe.t", "*/@rssi": "@rssi",
		"Hall 1/temperature": "", "Hall 1/Sensor": "", "24e124136b502218/probe.t": "",
	} {
		if got, ok := e.Field(address); got != want || ok != (want != "") {
			t.Errorf("%s: %q, %v", address, got, ok)
		}
	}
}

func TestCheckAddress(t *testing.T) {
	for _, c := range []struct{ address, dataType, want string }{
		{"sensor-01/temperature", "REAL", ""}, {"24e124136b502217/probe.t", "LREAL", ""}, {"*/door", "BOOL", ""},
		{"a/history[0].t", "REAL", ""}, {"Hall 1/Sensor/@snr", "REAL", ""}, {"a/@f_cnt", "UDINT", ""}, {"a/@payload", "STRING", ""},
		{"a/@battery", "INT", ""},
		{"temperature", "REAL", "device/field"}, {"/temperature", "REAL", "device/field"}, {"a/", "REAL", "device/field"},
		{"a / temperature", "REAL", "space"}, {"a/history[x].t", "REAL", "is not a field"}, {"a/probe..t", "REAL", "is not a field"},
		{"a/@rsi", "REAL", "@rssi"}, {"a/@f_cnt", "INT", "UDINT"}, {"a/@rssi", "UINT", "REAL"}, {"a/@rssi", "BOOL", "REAL"},
		{"a/@payload", "REAL", "STRING"}, {"a/@rssi", "STRING", "REAL"},
	} {
		dt, _ := models.ParseDataType(c.dataType)
		err := CheckAddress(c.address, dt)
		if (err == nil) != (c.want == "") || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s %s: %v", c.address, c.dataType, err)
		}
	}
}

func TestParseConfig(t *testing.T) {
	c, err := ParseConfig(map[string]interface{}{"server_type": "ttn_v3", "host": "eu1.cloud.thethings.network", "port": 1883.0,
		"tls": false, "username": "plant@ttn", "password": " x ", "application_id": "plant"})
	if err != nil {
		t.Fatal(err)
	}
	if c.URL() != "tcp://eu1.cloud.thethings.network:1883" || c.Password != " x " || c.Topics()[0] != "v3/plant@ttn/devices/+/up" {
		t.Errorf("%+v, %s, %v", c, c.URL(), c.Topics())
	}
	c, err = ParseConfig(map[string]interface{}{"server_type": "chirpstack", "host": "10.0.0.5", "tls": true,
		"application_id": 12.0, "username": nil})
	if err != nil {
		t.Fatal(err)
	}
	if c.URL() != "ssl://10.0.0.5:8883" || !reflect.DeepEqual(c.Topics(), []string{"application/12/device/+/event/+"}) {
		t.Errorf("%s, %v", c.URL(), c.Topics())
	}

	for want, m := range map[string]map[string]interface{}{
		"address is missing":    {"application_id": "plant"},
		"host is only the name": {"host": "mqtt://10.0.0.5"},
		"the port goes in port": {"host": "10.0.0.5:1883"},
		"server_type must be":   {"host": "a", "server_type": "loriot"},
		"The Things Stack, as":  {"host": "a"},
		"not its name":          {"host": "a", "server_type": "chirpstack", "application_id": "Plant"},
		"port must be":          {"host": "a", "application_id": "plant", "port": "mqtt"},
		"tls must be":           {"host": "a", "application_id": "plant", "tls": "yes"},
		"tls is not":            {"host": "a", "application_id": "plant", "tls_ca": "x"},
		"tls_ca is not":         {"host": "a", "application_id": "plant", "tls": true, "tls_ca": "x"},
		"go together":           {"host": "a", "application_id": "plant", "tls": true, "tls_cert": "x"},
	} {
		if _, err := ParseConfig(m); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v, want %q", m, err, want)
		}
	}
}

func TestDownlink(t *testing.T) {
	d := Downlink{Device: "valve-1", EUI: "24E124136B502217", Port: 10, PayloadHex: "01 ff", Confirmed: true}
	for server, want := range map[string]string{
		ChirpStack:     `application/12/device/24e124136b502217/command/down {"devEui":"24e124136b502217","confirmed":true,"fPort":10,"data":"Af8="}`,
		TheThingsStack: `v3/12/devices/valve-1/down/push {"downlinks":[{"f_port":10,"frm_payload":"Af8=","confirmed":true,"priority":"NORMAL"}]}`,
	} {
		topic, message, err := (&Config{Server: server, Application: "12"}).Downlink(&d)
		if err != nil || topic+" "+string(message) != want {
			t.Errorf("%s: %s %s, %v", server, topic, message, err)
		}
	}
	for _, bad := range []Downlink{
		{Device: "a", EUI: "24e124136b502217", Port: 0, PayloadHex: "01"}, {Device: "a", EUI: "24e124136b502217", Port: 224, PayloadHex: "01"},
		{Device: "a", EUI: "24e124136b502217", Port: 1, PayloadHex: "0"}, {Device: "a", EUI: "24e124136b502217", Port: 1},
		{Device: "a", EUI: "24e124136b502217", Port: 1, PayloadHex: strings.Repeat("00", 243)},
		{Device: "a/+", EUI: "x", Port: 1, PayloadHex: "01"},
	} {
		for _, server := range []string{ChirpStack, TheThingsStack} {
			if topic, _, err := (&Config{Server: server, Application: "12"}).Downlink(&bad); err == nil {
				b, _ := json.Marshal(bad)
				t.Errorf("%s: %s was sent to %s", server, b, topic)
			}
		}
	}
}
