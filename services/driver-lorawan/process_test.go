package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver/drivertest"
)

const asDriver = "LORAWAN_TEST_AS_DRIVER"

// TestMain lets the tests start this program as the driver itself.
func TestMain(m *testing.M) {
	if os.Getenv(asDriver) != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

// TestProcess is the driver as driver-manager starts it, between two brokers
// that both want a login: the platform's and the network server's.
//
//nolint:gocyclo // one life of the driver, from its start to its stop
func TestProcess(t *testing.T) {
	db := dbtest.Open(t)
	platform, network := newBroker(t), newBroker(t)
	// The password is stored encrypted, and the driver has the key of its own
	// gateway only.
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	key := crypto.GatewayKey(71)
	sealed, err := crypto.SealWith(key, password)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENCRYPTION_KEY", "")
	if _, err := db.ExecContext(t.Context(), fmt.Sprintf(`INSERT INTO organizations (id, name) VALUES (71, 'Org');
		INSERT INTO sites (id, org_id, name) VALUES (71, 71, 'Site');
		INSERT INTO areas (id, site_id, name) VALUES (71, 71, 'Area');
		INSERT INTO gateways (id, area_id, name, driver_type, connection_config) VALUES (71, 71, 'Sensors', 'LORAWAN',
			'{"server_type": "chirpstack", "host": "127.0.0.1", "port": %d, "tls": false, "username": "%s", "password": "%s", "application_id": "%s"}');
		INSERT INTO tags (id, gateway_id, code, alias, data_type) VALUES (81, 71, 'Cold room 1/temperature', 'Temperature', 'REAL');
		INSERT INTO alarm_definitions (tag_id, alarm_type, threshold, severity, message) VALUES (81, 'high', 25, 'critical', 'Too warm')`,
		network.relayPort, user, sealed, application)); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(os.Args[0]) //nolint:noctx // stopped below, as the supervisor does
	cmd.Env = append(os.Environ(), asDriver+"=1", "GATEWAY_ID=71", "MQTT_HOST=127.0.0.1", fmt.Sprintf("MQTT_PORT=%d", platform.port),
		"MQTT_USERNAME="+user, "MQTT_PASSWORD="+password, "SPOOL_DIR="+t.TempDir(), "GATEWAY_KEY="+key)
	cmd.Env = append(cmd.Env, dbtest.DriverEnv(t, db)...)
	var output strings.Builder
	cmd.Stdout, cmd.Stderr = &output, &output
	messages := platform.listen("#")
	received := map[string][]string{}
	// got reads until a message has want in it.
	got := func(topic, want string) {
		t.Helper()
		timeout := time.After(drivertest.Patience)
		for {
			for _, m := range received[topic] {
				if strings.Contains(m, want) {
					received[topic] = nil
					return
				}
			}
			select {
			case m := <-messages:
				on, message, _ := strings.Cut(m, " ")
				received[on] = append(received[on], message)
			case <-timeout:
				t.Fatalf("%s: %q did not come, but %q", topic, want, received)
			}
		}
	}
	downlinks := network.listen("application/+/device/+/command/down")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		if t.Failed() {
			t.Log(output.String())
		}
	})

	got("sys/health/71/71", "online")
	at := time.Now().Truncate(time.Millisecond)
	network.uplink(1, at)
	got("uns/71/site/area/_unassigned/sensors/temperature", fmt.Sprintf(`"v":21.7,"ts":%d,"q":0`, at.UnixMilli()))
	network.uplink(2, at.Add(time.Second), change{"object", object{"temperature": 31.5, "door": "open"}}, change{"fPort", 86})
	got("uns/71/site/area/_unassigned/sensors/temperature", `"v":31.5`)
	if !drivertest.Eventually(func() bool {
		var n int
		err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM alarm_events WHERE tag_id = 81 AND status LIKE 'ACTIVE%'`).Scan(&n)
		return err == nil && n == 1
	}) {
		t.Error("31.5 with a limit of 25 is not an alarm")
	}

	// The list of the devices heard: the fields of the uplinks and of the
	// status add up.
	network.publish(chirpStackDevice+"status", message(t, "chirpstack4-status"))
	var eui, temperature, door, battery string
	var port, uplinks int
	var fields []string
	if !drivertest.Eventually(func() bool {
		err := db.QueryRowContext(t.Context(), `SELECT dev_eui, last_f_port, uplink_count, available_fields->>'temperature',
				available_fields->>'door', available_fields->>'@battery', ARRAY(SELECT jsonb_object_keys(available_fields))
			FROM lorawan_devices WHERE gateway_id = 71 AND device_id = 'Cold room 1' AND available_fields ? '@battery'`).
			Scan(&eui, &port, &uplinks, &temperature, &door, &battery, pq.Array(&fields))
		return err == nil
	}) {
		t.Fatal("the device is not in the list")
	}
	if eui != "24e124136b502217" || port != 86 || uplinks != 2 || temperature != "31.5" || door != "open" || battery != "75.59055" ||
		!strings.Contains(strings.Join(fields, " "), "probe.t") {
		t.Error(eui, port, uplinks, temperature, door, battery, fields)
	}

	// core-api asks for a downlink on the platform's broker.
	platform.publish("sys/lorawan/down/71", `{"device_id":"Cold room 1","dev_eui":"24e124136b502217","f_port":10,"payload_hex":"01ff","confirmed":true}`)
	select {
	case m := <-downlinks:
		if !strings.HasSuffix(m, `{"devEui":"24e124136b502217","confirmed":true,"fPort":10,"data":"Af8="}`) {
			t.Error(m)
		}
	case <-time.After(drivertest.Patience):
		t.Error("the downlink did not arrive")
	}

	network.cut()
	got("sys/health/71/71", "error")
	got("uns/71/site/area/_unassigned/sensors/temperature", `"qr":"comm_failure"`)
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	got("sys/health/71/71", "offline")
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(drivertest.Patience):
		t.Error("the driver does not stop")
	}
}
