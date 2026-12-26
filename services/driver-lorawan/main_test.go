package main

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver/drivertest"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt/mqtttest"
)

// broker is mosquitto as a network server uses it, with a login. The driver
// goes through a relay that can be cut: the broker stays up, and keeps what
// arrives in the meantime.
type broker struct {
	t         testing.TB
	port      int
	mu        sync.Mutex
	relay     net.Listener
	conns     []net.Conn
	relayPort int
	accepted  int
}

const (
	user     = "plant"
	password = "secret"
)

// newBroker starts a broker; conf is added to its configuration.
func newBroker(t testing.TB, conf ...string) *broker {
	t.Helper()
	if _, err := exec.LookPath("mosquitto"); err != nil {
		t.Skip("mosquitto is not installed")
	}
	dir := t.TempDir()
	passwords := filepath.Join(dir, "passwords")
	if out, err := exec.CommandContext(t.Context(), "mosquitto_passwd", "-b", "-c", passwords, user, password).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	b := &broker{t: t, port: freePort(t)}
	text := fmt.Sprintf("user root\nlistener %d 127.0.0.1\nallow_anonymous false\npassword_file %s\n%s\n", b.port, passwords, strings.Join(conf, "\n"))
	file := filepath.Join(dir, "mosquitto.conf")
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("mosquitto", "-c", file) //nolint:noctx // it lives as long as the test, its driver included
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	if !drivertest.Eventually(func() bool {
		c, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", b.port)) //nolint:noctx // local
		if err == nil {
			_ = c.Close()
		}
		return err == nil
	}) {
		t.Fatal("mosquitto does not start")
	}
	b.restore()
	t.Cleanup(b.cut)
	return b
}

func freePort(t testing.TB) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // local
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port
}

// restore opens the relay.
func (b *broker) restore() {
	b.t.Helper()
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", b.relayPort)) //nolint:noctx // local
	if err != nil {
		b.t.Fatal(err)
	}
	b.mu.Lock()
	b.relay, b.relayPort = l, l.Addr().(*net.TCPAddr).Port
	b.mu.Unlock()
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", b.port)) //nolint:noctx // local
			if err != nil {
				_ = in.Close()
				continue
			}
			b.mu.Lock()
			b.conns = append(b.conns, in, out)
			b.accepted++
			b.mu.Unlock()
			go func() { _, _ = io.Copy(out, in); _ = out.Close() }()
			go func() { _, _ = io.Copy(in, out); _ = in.Close() }()
		}
	}()
}

// cut closes the relay and the connections through it.
func (b *broker) cut() {
	b.mu.Lock()
	defer b.mu.Unlock()
	_ = b.relay.Close()
	for _, c := range b.conns {
		_ = c.Close()
	}
	b.conns = nil
}

func (b *broker) connections() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.accepted
}

func (b *broker) publish(topic, message string, options ...string) {
	b.t.Helper()
	cmd := exec.CommandContext(b.t.Context(), "mosquitto_pub", append([]string{"-h", "127.0.0.1", "-p", fmt.Sprint(b.port), "-u", user, "-P", password,
		"-q", "1", "-t", topic, "-s"}, options...)...)
	cmd.Stdin = strings.NewReader(message)
	if out, err := cmd.CombinedOutput(); err != nil {
		b.t.Fatalf("mosquitto_pub: %s: %v", out, err)
	}
}

// listen gives the messages of a topic, as "topic message".
func (b *broker) listen(topic string) <-chan string {
	b.t.Helper()
	b.publish("ready", "yes", "-r")
	cmd := exec.CommandContext(b.t.Context(), "mosquitto_sub", "-h", "127.0.0.1", "-p", fmt.Sprint(b.port), "-u", user, "-P", password,
		"-q", "1", "-t", topic, "-t", "ready", "-v")
	out, err := cmd.StdoutPipe()
	if err != nil {
		b.t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() { _ = cmd.Wait() })
	messages := make(chan string, 100)
	go func() {
		for lines := bufio.NewScanner(out); lines.Scan(); {
			messages <- lines.Text()
		}
	}()
	if m := <-messages; m != "ready yes" {
		b.t.Fatal(m)
	}
	return messages
}

const application = "17c82e96-be03-4f38-aef3-f83d48582d97"

// connection is the gateway's configuration for ChirpStack.
func (b *broker) connection() map[string]interface{} {
	return map[string]interface{}{"server_type": "chirpstack", "host": "127.0.0.1", "port": b.relayPort, "application_id": application,
		"username": user, "password": password}
}

// change is a change to a recorded message: the path of a field, by its keys,
// and its value; nil takes the field away.
type change struct {
	path  string
	value interface{}
}

func message(t testing.TB, file string, changes ...change) string {
	t.Helper()
	raw, err := os.ReadFile("../../internal/lorawan/testdata/" + file + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err = json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, c := range changes {
		at, keys := m, strings.Split(c.path, ".")
		for _, k := range keys[:len(keys)-1] {
			at = at[k].(map[string]interface{})
		}
		if last := keys[len(keys)-1]; c.value == nil {
			delete(at, last)
		} else {
			at[last] = c.value
		}
	}
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

const chirpStackDevice = "application/" + application + "/device/24e124136b502217/event/"

// uplink publishes an uplink of "Cold room 1" as ChirpStack 4 does.
func (b *broker) uplink(counter int, at time.Time, changes ...change) {
	b.t.Helper()
	b.publish(chirpStackDevice+"up", message(b.t, "chirpstack4-up",
		append([]change{{"fCnt", counter}, {"time", at.UTC().Format(time.RFC3339Nano)}}, changes...)...))
}

type object = map[string]interface{}

func scaled(t *models.Tag) { t.ScalingEnabled, t.ScalingRawMax, t.ScalingEuMax = true, 100, 212 }

func TestChirpStack(t *testing.T) {
	b := newBroker(t)
	d := drivertest.Start(t, "lorawan", newProtocol, b.connection(),
		drivertest.Tag(1, "Cold room 1/temperature", "REAL"),
		drivertest.Tag(2, "24E124136B502217/humidity", "INT"),
		drivertest.Tag(3, "cold room 1/alarm", "BOOL"),
		drivertest.Tag(4, "Cold room 1/door", "STRING"),
		drivertest.Tag(5, "Cold room 1/energy", "LINT"),
		drivertest.Tag(6, "Cold room 1/total", "ULINT"),
		drivertest.Tag(7, "Cold room 1/history[1].t", "LREAL"),
		drivertest.Tag(8, "Cold room 1/probe.t", "REAL", scaled),
		drivertest.Tag(9, "Cold room 1/@rssi", "INT"),
		drivertest.Tag(10, "Cold room 1/@snr", "REAL"),
		drivertest.Tag(11, "Cold room 1/@f_cnt", "UDINT"),
		drivertest.Tag(12, "Cold room 1/@payload", "STRING"),
		drivertest.Tag(13, "*/temperature", "REAL"),
		drivertest.Tag(14, "Cold room 1/@battery", "REAL"),
		drivertest.Tag(20, "Cold room 1/co2", "REAL"),        // the codec says null
		drivertest.Tag(21, "Cold room 1/door", "REAL"),       // a text
		drivertest.Tag(22, "Cold room 1/probe", "REAL"),      // a group
		drivertest.Tag(23, "Cold room 1/temprature", "REAL"), // misspelled
		drivertest.Tag(24, "temperature", "REAL"),            // of which device?
		drivertest.Tag(25, "Cold room 1/@f_cnt", "INT"),      // too small
		drivertest.Tag(26, "Cold room 2/temperature", "REAL"),
	)
	d.WantState("online")
	at := time.Now().Add(-10 * time.Minute).Truncate(time.Millisecond)
	values := object{"temperature": 21.7, "humidity": 48, "alarm": true, "door": "closed", "co2": nil,
		"probe": object{"t": 4.2, "ok": true}, "history": []object{{"t": 21.5}, {"t": 21.6}},
		"energy": json.Number("9007199254740993"), "total": json.Number("18446744073709551615")}
	b.uplink(1, at, change{"object", values})
	d.Want(1, 21.7)
	d.Want(2, 48)
	d.Want(3, true)
	d.Want(4, "closed")
	d.Want(7, 21.6)
	d.Want(8, 4.2*2.12)
	d.Want(9, -57)
	d.Want(10, 10.2)
	d.Want(11, 1)
	d.Want(12, "0175630367d900")
	d.Want(13, 21.7)
	d.WantBad(20, nil, models.ReasonDevice)
	d.WantBad(21, nil, models.ReasonConfig)
	d.WantBad(22, nil, models.ReasonConfig)
	d.WantBad(23, nil, models.ReasonNoData)
	d.WantBad(24, nil, models.ReasonConfig)
	d.WantBad(25, nil, models.ReasonConfig)
	if s := d.Samples(26); len(s) != 0 {
		t.Errorf("the device that never spoke has %v", s)
	}
	d.Want(5, int64(9007199254740993))
	d.Want(6, uint64(18446744073709551615))
	if p := d.Problems(); !strings.Contains(p, "has no field temprature: it has alarm, co2, door") || !strings.Contains(p, "as probe.ok") {
		t.Error(p)
	}
	v, _ := d.Last(1)
	if v.Timestamp != at.UnixMilli() || v.SourceUs != at.UnixMicro() {
		t.Errorf("the value is of %d, %d; the uplink of %d", v.Timestamp, v.SourceUs, at.UnixMilli())
	}

	// The same uplink again: the broker did not know it had arrived.
	b.uplink(1, at, change{"object", object{"temperature": 99.0}})
	// One that waited in a gateway goes to the history only.
	b.uplink(0, at.Add(-time.Hour), change{"object", object{"temperature": 5.5}})
	// And one of now.
	b.uplink(2, at.Add(time.Minute), change{"object", object{"temperature": 22.5}})
	d.Want(1, 22.5)
	samples := d.Samples(1)
	if len(samples) != 3 || samples[1].Value != 5.5 || !samples[1].Past || samples[1].Timestamp != at.Add(-time.Hour).UnixMilli() || samples[2].Past {
		t.Errorf("the samples are %+v", samples)
	}
	// What was not in it is what it was.
	if v, _ := d.Last(2); v.Quality != 0 || v.Value != 48.0 {
		t.Errorf("the humidity is %+v", v)
	}

	// The network server cannot decode: the value measured is not known. On
	// another port the codec has nothing to say, and the value stays.
	b.uplink(3, at.Add(2*time.Minute), change{"object", nil}, change{"fPort", 5})
	b.uplink(4, at.Add(3*time.Minute), change{"object", nil})
	d.WantBad(1, 22.5, models.ReasonDevice)
	if n := len(d.Samples(1)); n != 4 {
		t.Errorf("%d samples, want 4", n)
	}

	// The device status.
	b.publish(chirpStackDevice+"status", message(t, "chirpstack4-status", change{"time", time.Now().UTC().Format(time.RFC3339Nano)}))
	d.Want(14, 75.59055)
	b.publish(chirpStackDevice+"status", message(t, "chirpstack4-status", change{"time", time.Now().UTC().Format(time.RFC3339Nano)},
		change{"batteryLevel", nil}, change{"batteryLevelUnavailable", true}))
	d.WantBad(14, 75.59055, models.ReasonDevice)

	// ChirpStack 3, in the same application: another device, by its name.
	b.publish("application/"+application+"/device/0303030303030303/event/up", message(t, "chirpstack3-up",
		change{"publishedAt", time.Now().UTC().Format(time.RFC3339Nano)}, change{"deviceName", "Cold room 2"}, change{"objectJSON", `{"temperature":-18.5}`}))
	d.Want(26, -18.5)
	d.Want(13, -18.5)

	if r := d.Write(1, 5); r.Success {
		t.Error("a sensor was written")
	}
}

func TestReconfiguration(t *testing.T) {
	b, other := newBroker(t), newBroker(t)
	d := drivertest.Start(t, "lorawan", newProtocol, b.connection(), drivertest.Tag(1, "Cold room 1/temperature", "REAL"))
	d.WantState("online")
	b.uplink(1, time.Now())
	d.Want(1, 21.7)
	b.publish(chirpStackDevice+"status", message(t, "chirpstack4-status", change{"time", time.Now().UTC().Format(time.RFC3339Nano)}))

	// A tag more: the connection stays, and what the device said last is its
	// value without waiting for the next uplink.
	d.Change(func(_ *models.Gateway, tags *[]models.Tag) {
		*tags = append(*tags, drivertest.Tag(2, "Cold room 1/humidity", "REAL"), drivertest.Tag(3, "Cold room 1/@margin", "INT"))
	})
	d.Want(2, 48.5)
	d.Want(3, 10)
	d.Change(func(_ *models.Gateway, tags *[]models.Tag) { (*tags)[1].Code = "Cold room 1/probe.t" })
	d.Want(2, 4.2)
	// A type that is corrected too: a device can be silent for hours.
	d.Change(func(_ *models.Gateway, tags *[]models.Tag) { (*tags)[1].DataType = "BOOL" })
	d.Want(2, true)
	d.Change(func(_ *models.Gateway, tags *[]models.Tag) { (*tags)[1].DataType = "REAL" })
	d.Want(2, 4.2)
	if n := b.connections(); n != 1 {
		t.Errorf("%d connections, want 1", n)
	}

	// Another network server.
	d.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["port"] = other.relayPort })
	if !drivertest.Eventually(func() bool { return other.connections() == 1 && d.Runtime.Status().State == "online" }) {
		t.Fatal(d.Problems())
	}
	b.uplink(2, time.Now(), change{"object", object{"temperature": 1.0}})
	other.uplink(1, time.Now(), change{"object", object{"temperature": 30.5}})
	d.Want(1, 30.5)

	d.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["application_id"] = "Plant" })
	d.WantBad(1, 30.5, models.ReasonConfig)
	if p := d.Problems(); !strings.Contains(p, "not its name") {
		t.Error(p)
	}
}

func TestNetworkServerLostAndBack(t *testing.T) {
	b := newBroker(t)
	d := drivertest.Start(t, "lorawan", newProtocol, b.connection(),
		drivertest.Tag(1, "Cold room 1/temperature", "REAL"), drivertest.Tag(2, "Cold room 1/humidity", "REAL"))
	d.WantState("online")
	at := time.Now().Truncate(time.Millisecond)
	b.uplink(1, at)
	d.Want(1, 21.7)

	b.cut()
	d.WantState("error")
	d.WantBad(1, 21.7, models.ReasonComm)
	if p := d.Problems(); !strings.Contains(p, "the network server at tcp://127.0.0.1") {
		t.Error(p)
	}
	// The broker keeps what comes in the meantime.
	b.uplink(2, at.Add(100*time.Millisecond), change{"object", object{"temperature": 23.5}})
	b.uplink(3, at.Add(200*time.Millisecond), change{"object", object{"temperature": 24.5}})
	b.restore()
	d.WantState("online")
	d.Want(1, 24.5)
	d.Want(2, 48.5) // nothing was missed, so it is what it was
	var got []string
	for _, s := range d.Samples(1) {
		if s.Quality == 0 && s.Timestamp > at.UnixMilli() {
			got = append(got, fmt.Sprintf("%v at %d", s.Value, s.Timestamp-at.UnixMilli()))
		}
	}
	if len(got) != 2 || got[0] != "23.5 at 100" || got[1] != "24.5 at 200" {
		t.Errorf("the uplinks sent in the meantime are %v", got)
	}
}

// TestDropWithoutSession: The Things Stack does not keep a session.
func TestDropWithoutSession(t *testing.T) {
	defer func(d time.Duration) { shortDrop = d }(shortDrop)
	for _, short := range []bool{true, false} {
		if !short {
			shortDrop = 0
		}
		t.Run(fmt.Sprintf("short %v", short), func(t *testing.T) {
			b := mqtttest.New(t)
			b.Start()
			d := drivertest.Start(t, "lorawan", newProtocol, map[string]interface{}{"host": b.Host, "port": b.Port, "application_id": "plant-sensors"},
				drivertest.Tag(1, "em300-01/temperature", "REAL"))
			d.WantState("online")
			uplink := func(counter int) {
				b.Publish("v3/plant-sensors/devices/em300-01/up", message(t, "tts-up", change{"uplink_message.f_cnt", counter},
					change{"uplink_message.received_at", time.Now().UTC().Format(time.RFC3339Nano)}), false)
			}
			uplink(1)
			d.Want(1, 21.1)
			b.Stop()
			d.WantBad(1, 21.1, models.ReasonComm)
			b.Start()
			d.WantState("online")
			if !short {
				time.Sleep(settled + time.Second)
				d.WantBad(1, 21.1, models.ReasonComm)
				uplink(2)
			}
			d.Want(1, 21.1)
		})
	}
}

func TestSilence(t *testing.T) {
	b := newBroker(t)
	connection := b.connection()
	connection["stale_after_s"] = 2
	d := drivertest.Start(t, "lorawan", newProtocol, connection,
		drivertest.Tag(1, "Cold room 1/temperature", "REAL"), drivertest.Tag(2, "Cold room 2/temperature", "REAL"))
	d.WantState("online")
	b.uplink(1, time.Now())
	d.Want(1, 21.7)
	d.WantBad(1, 21.7, models.ReasonStale)
	d.WantBad(2, nil, models.ReasonStale) // it never spoke
	// Somebody else's frame is not a sign of life, a join is.
	b.publish(chirpStackDevice+"log", message(t, "chirpstack4-log"))
	b.publish(chirpStackDevice+"join", message(t, "chirpstack4-join"))
	d.Want(1, 21.7)
	if v, _ := d.Last(2); v.Quality == 0 {
		t.Errorf("the device that never spoke is %+v", v)
	}
}

func TestTheThingsStack(t *testing.T) {
	b := newBroker(t)
	connection := map[string]interface{}{"host": "127.0.0.1", "port": b.relayPort, "application_id": "plant-sensors",
		"username": user, "password": password}
	d := drivertest.Start(t, "lorawan", newProtocol, connection,
		drivertest.Tag(1, "em300-01/temperature", "REAL"),
		drivertest.Tag(2, "24E124136B502217/@battery", "REAL"),
		drivertest.Tag(3, "em300-01/@gateways", "INT"),
		drivertest.Tag(4, "em300-01/co2", "REAL"))
	d.WantState("online")
	const device = "v3/plant-sensors/devices/em300-01/"
	at := func(d time.Duration) string { return time.Now().Add(d).UTC().Format(time.RFC3339Nano) }
	b.publish(device+"up", message(t, "tts-up", change{"uplink_message.received_at", at(-time.Minute)}))
	d.Want(1, 21.1)
	d.Want(2, 98.4252)
	d.Want(3, 2)
	d.WantBad(4, nil, models.ReasonDevice)
	b.publish(device+"join", message(t, "tts-join"))
	b.publish(device+"down/failed", message(t, "tts-failed"))
	// Sent from the console, to try.
	for _, v := range []float64{50, 60} {
		b.publish(device+"up", message(t, "tts-up", change{"simulated", true}, change{"uplink_message.f_cnt", nil},
			change{"uplink_message.received_at", at(0)}, change{"uplink_message.decoded_payload", object{"temperature": v}}))
	}
	if !drivertest.Eventually(func() bool { v, _ := d.Last(1); return v.Value == 60.0 }) {
		t.Fatal(d.Problems())
	}
	if v, _ := d.Last(1); v.Quality != models.QualityUncertain || v.Reason != models.ReasonSimulated {
		t.Errorf("a simulated uplink is %+v", v)
	}
}

func TestRefused(t *testing.T) {
	b := newBroker(t)
	connection := b.connection()
	connection["password"] = "wrong"
	d := drivertest.Start(t, "lorawan", newProtocol, connection, drivertest.Tag(1, "Cold room 1/temperature", "REAL"))
	d.WantBad(1, nil, models.ReasonComm)
	if p := d.Problems(); !strings.Contains(p, "not Authorized") {
		t.Error(p)
	}
	d.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["password"] = password })
	d.WantState("online")

	// The login is good, the application is not its own.
	no := mqtttest.New(t)
	no.Start()
	no.Refuse("application/"+application+"/device/+/event/+", true)
	connection["port"] = no.Port
	d = drivertest.Start(t, "lorawan", newProtocol, connection, drivertest.Tag(1, "Cold room 1/temperature", "REAL"))
	d.WantBad(1, nil, models.ReasonComm)
	if p := d.Problems(); !strings.Contains(p, "refuses application/"+application) {
		t.Error(p)
	}
}

// TestCertificates is ChirpStack's way to let an application in: a client
// certificate.
func TestCertificates(t *testing.T) {
	dir := t.TempDir()
	ca, caKey := certificate(t, "ca", nil, nil)
	write := func(name, text string) string {
		f := filepath.Join(dir, name)
		if err := os.WriteFile(f, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return f
	}
	server, serverKey := certificate(t, "localhost", ca, caKey)
	client, clientKey := certificate(t, application, ca, caKey)
	secure := freePort(t)
	b := newBroker(t, "per_listener_settings false", fmt.Sprintf("listener %d 127.0.0.1", secure), "require_certificate true", "use_identity_as_username true",
		"cafile "+write("ca.pem", pemOf("CERTIFICATE", ca.Raw)), "certfile "+write("cert.pem", pemOf("CERTIFICATE", server.Raw)),
		"keyfile "+write("key.pem", keyPEM(t, serverKey)))
	connection := map[string]interface{}{"server_type": "chirpstack", "host": "localhost", "port": secure, "application_id": application, "tls": true,
		"tls_ca": pemOf("CERTIFICATE", ca.Raw), "tls_cert": pemOf("CERTIFICATE", client.Raw), "tls_private_key": keyPEM(t, clientKey)}
	d := drivertest.Start(t, "lorawan", newProtocol, connection, drivertest.Tag(1, "Cold room 1/temperature", "REAL"))
	d.WantState("online")
	b.uplink(1, time.Now())
	d.Want(1, 21.7)
	// A server whose certificate nobody vouches for.
	d.Change(func(g *models.Gateway, _ *[]models.Tag) { delete(g.ConnectionConfig, "tls_ca") })
	d.WantState("error")
	if p := d.Problems(); !strings.Contains(p, "certificate") {
		t.Error(p)
	}
}

func certificate(t *testing.T, name string, parent *x509.Certificate, parentKey *ecdsa.PrivateKey) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), BasicConstraintsValid: true}
	if parent == nil {
		c.IsCA, c.KeyUsage, parent, parentKey = true, x509.KeyUsageCertSign, c, key
	}
	raw, err := x509.CreateCertificate(rand.Reader, c, parent, &key.PublicKey, parentKey)
	if err != nil {
		t.Fatal(err)
	}
	if c, err = x509.ParseCertificate(raw); err != nil {
		t.Fatal(err)
	}
	return c, key
}

func pemOf(kind string, der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}))
}

func keyPEM(t *testing.T, key *ecdsa.PrivateKey) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pemOf("PRIVATE KEY", der)
}

func TestDownlink(t *testing.T) {
	b := newBroker(t)
	var p *protocol
	d := drivertest.Start(t, "lorawan", func(r *fielddriver.Runtime) fielddriver.Protocol {
		p = newProtocol(r).(*protocol)
		return p
	}, b.connection())
	d.WantState("online")
	messages := b.listen("application/+/device/+/command/down")
	p.downlink("", []byte(`{"device_id":"Cold room 1","dev_eui":"24E124136B502217","f_port":10,"payload_hex":"zz"}`))
	p.downlink("", []byte(`{"device_id":"Cold room 1","dev_eui":"24E124136B502217","f_port":10,"payload_hex":"01 FF"}`))
	select {
	case m := <-messages:
		if want := "application/" + application + `/device/24e124136b502217/command/down {"devEui":"24e124136b502217","confirmed":false,"fPort":10,"data":"Af8="}`; m != want {
			t.Errorf("%s, want %s", m, want)
		}
	case <-time.After(drivertest.Patience):
		t.Fatal("the downlink did not arrive")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	select {
	case m := <-messages:
		t.Errorf("and also %s", m)
	case <-ctx.Done():
	}
}
