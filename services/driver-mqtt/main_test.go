package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"

	"github.com/ralph/industrial-edge-middleware/internal/connconfig/certtest"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver/drivertest"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

var tag = drivertest.Tag

func TestValues(t *testing.T) {
	src := newBroker(t)
	b := start(t, src.gateway(nil),
		tag(1, "plain/real", "REAL"),
		tag(2, "plain/bool", "BOOL"),
		tag(3, "plain/text", "STRING"),
		tag(4, "plain/object", "REAL"), // the field is one of the usual names
		tag(10, "line/1", "REAL", at("temp")),
		tag(11, "line/1", "ULINT", at("meter.total")),
		tag(12, "line/1", "INT", at("probes[1].v")),
		tag(13, "line/1", "STRING", at("state")),
		tag(14, "line/1", "BOOL", at("running")),
		tag(15, "line/1", "DINT", at(`a\.b`)),
		tag(16, "line/1", "STRING", at("serial")),
		tag(20, "line/1", "REAL", at("empty")),   // null
		tag(21, "line/1", "REAL", at("missing")), // not in the message
		tag(22, "line/1", "REAL", at("state")),   // text
		tag(23, "line/1", "INT", at("big")),      // more than an INT holds
		tag(24, "line/1", "REAL", at("probes")),  // an array
		tag(25, "line/1", "REAL"),                // which field?
		tag(26, "plain/text", "REAL", at("x")),   // not JSON
		tag(27, "plain/nan", "REAL"),
		tag(28, "plain/empty", "REAL"),
		tag(30, "line/+", "REAL"),
		tag(31, "line/1", "REAL", at("a[")),
		tag(40, "silent", "REAL"),
	)
	b.WantBad(30, nil, models.ReasonConfig)
	b.WantBad(31, nil, models.ReasonConfig)
	src.send("plain/real", " 21.5\n")
	src.send("plain/bool", "ON")
	src.send("plain/text", "running, è 21 °C")
	src.send("plain/object", `{"value": -3.5, "unit": "bar"}`)
	src.send("plain/nan", "NaN")
	src.send("plain/empty", "")
	src.send("line/1", `{"temp": 72.25, "meter": {"total": 18446744073709551615}, "probes": [{"v": 1}, {"v": 2}], "state": "fermo",
		"running": 1, "a.b": -70000, "serial": 9007199254740993, "empty": null, "big": 40000}`)
	b.Want(1, 21.5)
	b.Want(2, true)
	b.Want(3, "running, è 21 °C")
	b.Want(4, -3.5)
	b.Want(10, 72.25)
	b.Want(11, uint64(18446744073709551615))
	b.Want(12, 2)
	b.Want(13, "fermo")
	b.Want(14, true)
	b.Want(15, -70000)
	b.Want(16, "9007199254740993")
	b.WantBad(20, nil, models.ReasonDevice)
	for _, id := range []int{21, 22, 23, 24, 25, 26} {
		b.WantBad(id, nil, models.ReasonConfig)
	}
	b.WantBad(27, nil, models.ReasonSensor)
	b.WantBad(28, nil, models.ReasonDevice)
	for id, want := range map[int]string{20: "null", 21: "running", 22: "fermo", 23: "40000", 24: "an array of 2", 25: "json_path", 26: "not JSON", 28: "empty"} {
		if !strings.Contains(problem(b, id), want) {
			t.Errorf("tag %d: %q does not say %q", id, problem(b, id), want)
		}
	}

	// A value that comes back is good, one that goes away keeps the last.
	src.send("line/1", `{"temp": null, "empty": 5, "state": "in marcia"}`)
	b.Want(20, 5)
	b.WantBad(10, 72.25, models.ReasonDevice)
	b.Want(13, "in marcia")

	// Nobody wrote a value for the silent one, and nobody invented it.
	if s := b.Samples(40); len(s) != 0 {
		t.Errorf("a topic without messages gave %+v", s)
	}
}

func problem(b *drivertest.Bench, tag int) string {
	for _, p := range b.Runtime.Status().Problems {
		if p.Tag == tag {
			return p.Message
		}
	}
	return ""
}

// The word a device uses for a switch means the same alone or in an object, and
// a word nobody knows is not "off".
func TestSwitches(t *testing.T) {
	path := "v"
	alone := &source{}
	inside := &source{path: []string{path}}
	inside.tag.JsonPath = &path
	for word, want := range map[string]interface{}{"true": true, "ON": true, "yes": true, "1": true, "2": true, "false": false, "off": false, "0": false, "0.0": false,
		"OPEN": nil, "-": nil, `{"a":1}`: nil, "[1,2]": nil, "null": nil} {
		for _, form := range []struct {
			payload string
			s       *source
		}{{word, alone}, {`{"v":` + quoted(word) + `}`, inside}} {
			doc := parse([]byte(form.payload))
			got, err := doc.value(form.s)
			if err == nil {
				got, err = models.Coerce(got, models.DataType{Kind: models.KindBool})
			}
			if err != nil {
				got = nil
			}
			if got != want {
				t.Errorf("%s is %v, want %v", form.payload, got, want)
			}
		}
	}
}

func quoted(word string) string {
	if json.Valid([]byte(word)) {
		return word
	}
	return `"` + word + `"`
}

// What the broker kept from before is the last value known: it is shown, as
// uncertain, and is not a measurement at every restart of the driver.
func TestRetained(t *testing.T) {
	src := newBroker(t)
	src.keep("tank/level", "4.5")
	src.keep("tank/dated", fmt.Sprintf(`{"v": 7, "t": %q}`, time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)))
	tags := []models.Tag{tag(1, "tank/level", "REAL"), tag(2, "tank/dated", "REAL", at("v"))}
	connection := src.gateway(options{"time_path": "t"})
	t.Run("first", func(t *testing.T) {
		b := start(t, connection, tags...)
		wantStale(b, 1, 4.5)
		// This one says when it was measured.
		b.Want(2, 7)
		if _, when := good(b, 2); time.Since(when[0]) < 59*time.Minute {
			t.Errorf("a value of an hour ago is dated %s", when[0])
		}
		src.keep("tank/level", "4.5")
		b.Want(1, 4.5)
		// A tag that is new on a topic already read has the value now, and the
		// one that was there does not go back to it.
		b.Change(func(_ *models.Gateway, tags *[]models.Tag) { *tags = append(*tags, tag(3, "tank/level", "REAL")) })
		wantStale(b, 3, 4.5)
		b.Want(1, 4.5)
		if n := src.connections(); n != 1 {
			t.Errorf("%d connections for a tag added", n)
		}
	})
	t.Run("again", func(t *testing.T) {
		b := start(t, connection, tags...)
		wantStale(b, 1, 4.5)
		if v, _ := good(b, 1); len(v) != 0 {
			t.Errorf("a restart measured %v", v)
		}
	})
}

// What is published while the driver is away is read when it is back.
func TestSessionAcrossARestart(t *testing.T) {
	src := newBroker(t, "allow_anonymous true", "log_type all")
	tags := []models.Tag{tag(1, "meter/a", "DINT"), tag(2, "meter/b", "DINT")}
	t.Run("before", func(t *testing.T) {
		b := start(t, src.gateway(nil), tags...)
		src.send("meter/a", "1")
		src.send("meter/b", "1")
		b.Want(1, 1)
		b.Want(2, 1)
	})
	for _, v := range []string{"2", "3", "4"} {
		src.send("meter/a", v)
		src.send("meter/b", v)
	}
	t.Run("after", func(t *testing.T) {
		b := start(t, src.gateway(nil), tags[0]) // the other tag was taken away
		b.Want(1, 4)
		if v, _ := good(b, 1); fmt.Sprint(v) != "[2 3 4]" {
			t.Errorf("read %v, want 2, 3 and 4", v)
		}
		// The session still had the topic of the other one.
		if !drivertest.Eventually(func() bool { return src.logged("Received UNSUBSCRIBE from openedge-mqtt-src-1") > 0 }) {
			t.Error("the topic nobody reads is still asked for")
		}
	})
}

func TestBrokerLostAndBack(t *testing.T) {
	src := newBroker(t)
	b := start(t, src.gateway(nil), tag(1, "a", "REAL"), tag(2, "b", "REAL"), tag(3, "c", "REAL"))
	src.send("a", "1.5")
	src.keep("b", "2.5")
	src.send("c", "x")
	b.Want(1, 1.5)
	b.Want(2, 2.5)
	b.WantBad(3, nil, models.ReasonConfig)

	src.stop()
	b.WantBad(1, 1.5, models.ReasonComm)
	b.WantBad(2, 2.5, models.ReasonComm)
	b.WantState("error")
	if res := b.Write(1, 9); res.Success || !strings.Contains(res.Message, "not connected") {
		t.Errorf("a write without a broker: %+v", res)
	}

	// The broker kept the session: nothing was missed, and the values are good
	// without waiting for the devices to speak again.
	src.start()
	b.WantState("online")
	b.Want(1, 1.5)
	b.Want(2, 2.5)
	b.WantBad(3, nil, models.ReasonConfig)
	src.send("a", "1.75")
	b.Want(1, 1.75)
}

// A broker that comes back without the session may have lost messages: only a
// new one says how things are.
func TestBrokerBackWithoutTheSession(t *testing.T) {
	src := newBroker(t)
	b := start(t, src.gateway(nil), tag(1, "a", "REAL"), tag(2, "b", "REAL"))
	src.send("a", "1.5")
	src.keep("b", "2.5")
	b.Want(1, 1.5)
	b.Want(2, 2.5)
	_ = src.cmd.Process.Kill() // it saves nothing
	_ = src.cmd.Wait()
	src.pub = nil
	b.WantBad(1, 1.5, models.ReasonComm)
	src.start()
	b.WantState("online")
	src.keep("b", "2.5")
	b.Want(2, 2.5)
	b.WantBad(1, 1.5, models.ReasonComm)
	src.send("a", "1.5")
	b.Want(1, 1.5)
}

// A broker that has the connection and does not answer.
func TestFrozenBroker(t *testing.T) {
	src := newBroker(t)
	b := start(t, src.gateway(nil), tag(1, "a", "REAL"))
	src.send("a", "1")
	b.Want(1, 1)
	_ = src.cmd.Process.Signal(syscall.SIGSTOP)
	defer func() { _ = src.cmd.Process.Signal(syscall.SIGCONT) }()
	if res := b.Write(1, 2); res.Success || !strings.Contains(res.Message, "did not confirm") {
		t.Errorf("a write the broker did not confirm: %+v", res)
	}
	fresh := drivertest.Start(t, "mqtt", newProtocol, src.gateway(options{"client_id": "other"}), tag(1, "a", "REAL"))
	fresh.WantState("error")
}

func TestChanges(t *testing.T) {
	src, other := newBroker(t), newBroker(t)
	b := start(t, src.gateway(nil), tag(1, "a", "REAL", at("x")), tag(2, "a", "REAL", at("y")))
	src.keep("a", `{"x": 1, "y": 2, "z": 3}`)
	src.keep("b", `{"z": 3.5}`)
	b.Want(1, 1)
	b.Want(2, 2)
	b.Change(func(_ *models.Gateway, tags *[]models.Tag) {
		(*tags)[1].JsonPath = new(string)
		*(*tags)[1].JsonPath = "z"
	})
	wantStale(b, 2, 3)
	b.Change(func(_ *models.Gateway, tags *[]models.Tag) { (*tags)[1].Code = "b" })
	wantStale(b, 2, 3.5)
	src.send("b", `{"z": 4}`)
	b.Want(2, 4)
	src.send("a", `{"x": 5}`)
	b.Want(1, 5)
	if n := src.connections(); n != 1 {
		t.Errorf("%d connections: a change of the tags made a new one", n)
	}

	other.keep("a", `{"x": 10}`)
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["port"] = other.port })
	wantStale(b, 1, 10)
	src.send("a", `{"x": 6}`)
	other.send("a", `{"x": 11}`)
	b.Want(1, 11)
	if n := other.connections(); n != 1 {
		t.Errorf("%d connections to the new broker", n)
	}
}

func TestWrites(t *testing.T) {
	src := newBroker(t)
	tags := []models.Tag{
		tag(1, "drive/speed", "REAL"), tag(2, "drive/run", "BOOL"), tag(3, "drive/recipe", "STRING"), tag(4, "drive/count", "ULINT"),
		tag(5, "drive/json", "REAL", at("out.speed")), tag(6, "drive/array", "REAL", at("out[0]")),
	}
	b := start(t, src.gateway(nil), tags...)
	got := src.listen("drive/+/set")
	want := func(topic, payload string, retained bool) {
		t.Helper()
		select {
		case m := <-got:
			if m.Topic() != topic || string(m.Payload()) != payload || m.Qos() != 1 {
				t.Errorf("%s got %s with QoS %d, want %s on %s", m.Topic(), m.Payload(), m.Qos(), payload, topic)
			}
		case <-time.After(drivertest.Patience):
			t.Errorf("nothing on %s", topic)
		}
		kept := make(chan paho.Message, 1)
		late := paho.NewClient(paho.NewClientOptions().AddBroker(fmt.Sprintf("tcp://127.0.0.1:%d", src.port)).SetClientID("late"))
		src.do(late.Connect())
		defer late.Disconnect(0)
		src.do(late.Subscribe(topic, 0, func(_ paho.Client, m paho.Message) { kept <- m }))
		select {
		case <-kept:
			if !retained {
				t.Errorf("the command on %s stays on the broker", topic)
			}
		case <-time.After(300 * time.Millisecond):
			if retained {
				t.Errorf("the command on %s does not stay on the broker", topic)
			}
		}
	}
	write := func(tag int, value interface{}, topic, payload string, retained bool) {
		t.Helper()
		if res := b.Write(tag, value); !res.Success || !strings.Contains(res.Message, topic) {
			t.Errorf("writing %v: %+v", value, res)
		}
		want(topic, payload, retained)
	}
	write(1, 1e6, "drive/speed/set", "1000000", false)
	write(1, 0.1, "drive/speed/set", "0.1", false)
	write(2, true, "drive/run/set", "true", false)
	write(3, "A \"12\"", "drive/recipe/set", "A \"12\"", false)
	write(4, 9007199254740991, "drive/count/set", "9007199254740991", false)
	write(5, 1.5e7, "drive/json/set", `{"out":{"speed":15000000}}`, false)
	if res := b.Write(6, 1); res.Success || !strings.Contains(res.Message, "array") {
		t.Errorf("writing an element of an array: %+v", res)
	}
	if res := b.Write(1, "fast"); res.Success {
		t.Errorf("writing a word to a REAL: %+v", res)
	}
	if s := b.Samples(1); len(s) != 0 {
		t.Errorf("a command became a reading: %+v", s)
	}

	// Written on the tag's own topic, the command is also its next message.
	src.keep("drive/speed", "32")
	b.Want(1, 32)
	b.Change(func(g *models.Gateway, _ *[]models.Tag) {
		g.ConnectionConfig["write_topic_suffix"], g.ConnectionConfig["write_retained"] = "", true
	})
	wantStale(b, 1, 32)
	got = src.listen("drive/speed")
	<-got // the 32 it keeps
	b.MustWrite(1, 33)
	want("drive/speed", "33", true)
}

// A device with a clock and a judgement of its own.
func TestTimeAndQualityInTheMessage(t *testing.T) {
	src := newBroker(t)
	b := start(t, src.gateway(options{"time_path": "ts", "quality_path": "q", "quality_good": 192}),
		tag(1, "a", "REAL", at("v")), tag(2, "b", "REAL", at("v")), tag(3, "c", "REAL"))
	when := time.Now().Add(-10 * time.Minute).Truncate(time.Millisecond)
	src.send("a", fmt.Sprintf(`{"ts": %d, "q": 192, "v": 1}`, when.UnixMilli()))
	b.Want(1, 1)
	last, _ := b.Last(1)
	if last.Timestamp != when.UnixMilli() || last.SourceUs != when.UnixMicro() {
		t.Errorf("a value of %d is dated %d, %d", when.UnixMilli(), last.Timestamp, last.SourceUs)
	}
	// One of before it, arriving after, goes to the history.
	src.send("a", fmt.Sprintf(`{"ts": %d, "q": 192, "v": 0.5}`, when.Add(-time.Minute).UnixMilli()))
	if !drivertest.Eventually(func() bool { v, _ := b.Last(1); return v.Past && drivertest.Same(v.Value, 0.5) }) {
		t.Errorf("the older value: %+v", b.Samples(1))
	}
	src.send("a", fmt.Sprintf(`{"ts": %d, "q": 0, "v": 2}`, when.Add(time.Minute).UnixMilli()))
	b.WantBad(1, 1, models.ReasonDevice)
	src.send("b", `{"ts": "yesterday", "v": 3}`)
	b.WantBad(2, nil, models.ReasonConfig)
	src.send("b", `{"ts": null, "v": 3}`)
	b.Want(2, 3)
	src.send("c", "4") // not JSON: it has neither
	b.Want(3, 4)
}

// A data logger sends the records of a while together. Each has its own time.
func TestDecoder(t *testing.T) {
	src := newBroker(t)
	script := `function decode(msg) {
		return msg.text.split(";").map(function (r) {
			var f = r.split(","), v = {level: Number(f[1])};
			if (f[2]) { v.battery = f[2] === "-" ? null : Number(f[2]); }
			return {ts: Number(f[0]), values: v};
		});
	}`
	b := start(t, src.gateway(options{"decoder_script": script}),
		tag(1, "logger", "REAL", at("level")), tag(2, "logger", "REAL", at("battery")), tag(3, "logger", "REAL", at("batery")),
		tag(4, "logger", "REAL", func(t *models.Tag) { t.Alias = "level" }))
	t0 := time.Now().Add(-time.Hour).Truncate(time.Second)
	record := func(minutes, level int, more string) string {
		return fmt.Sprintf("%d,%d%s", t0.Add(time.Duration(minutes)*time.Minute).Unix(), level, more)
	}
	src.send("logger", record(30, 3, "")+";"+record(0, 1, ",3.6")+";"+record(15, 1, ""))
	b.Want(1, 3)
	b.Want(4, 3)
	b.Want(2, 3.6)
	b.WantBad(3, nil, models.ReasonNoData)
	if !strings.Contains(problem(b, 3), "battery") {
		t.Errorf("a name that is wrong: %q", problem(b, 3))
	}
	values, times := good(b, 1)
	if fmt.Sprint(values) != "[1 1 3]" {
		t.Fatalf("read %v, want every record, the oldest first", values)
	}
	for i, at := range times {
		if !at.Equal(t0.Add(time.Duration(i) * 15 * time.Minute)) {
			t.Errorf("record %d is of %s", i, at)
		}
	}
	src.send("logger", record(45, 4, ",-"))
	b.Want(1, 4)
	b.WantBad(2, 3.6, models.ReasonDevice)
	src.send("logger", record(50, 5, "")) // nothing about the battery
	b.Want(1, 5)
	b.WantBad(2, 3.6, models.ReasonDevice)
	src.send("logger", "@,1") // a frame that is not one
	b.WantBad(1, 5, models.ReasonDevice)
}

func TestThousandsOfTopics(t *testing.T) {
	const n = 5000
	src := newBroker(t, "allow_anonymous true", "max_queued_messages 0")
	tags := make([]models.Tag, 0, 2*n)
	for i := range n {
		topic := fmt.Sprintf("plant/%d", i)
		tags = append(tags, tag(2*i+1, topic, "DINT", at("a")), tag(2*i+2, topic, "DINT", at("b")))
	}
	begin := time.Now()
	b := start(t, src.gateway(nil), tags...)
	asked := time.Since(begin)
	device := src.device()
	tokens := make([]paho.Token, n)
	begin = time.Now()
	for i := range n {
		tokens[i] = device.Publish(fmt.Sprintf("plant/%d", i), 1, false, fmt.Sprintf(`{"a": %d, "b": %d}`, i, -i))
	}
	for _, sent := range tokens {
		src.do(sent)
	}
	b.Want(2*n, -(n - 1))
	for i := range n {
		if v, _ := b.Last(2*i + 1); !drivertest.Same(v.Value, i) || v.Quality != 0 {
			t.Fatalf("topic %d: %+v", i, v)
		}
	}
	t.Logf("%d topics asked for in %s, %d values read in %s", n, asked, 2*n, time.Since(begin))
	if src.connections() != 1 {
		t.Errorf("%d connections", src.connections())
	}
}

// Without an address the broker is the platform's own.
func TestPlatformBroker(t *testing.T) {
	src := newBroker(t)
	t.Setenv("MQTT_HOST", "127.0.0.1")
	t.Setenv("MQTT_PORT", fmt.Sprint(src.port))
	b := start(t, options{}, tag(1, "any", "REAL"))
	src.send("any", "1")
	b.Want(1, 1)
}

func TestTLS(t *testing.T) {
	certs := certtest.New(t)
	src := newBroker(t, "allow_anonymous true", "require_certificate true", "cafile "+certs.Path("ca.pem"),
		"certfile "+certs.Path("server.pem"), "keyfile "+certs.Path("server.key"))
	secure := src.gateway(options{"tls": true, "tls_ca": certs.Text("ca.pem"), "tls_cert": certs.Text("client.pem"), "tls_private_key": certs.Text("client.key"),
		"write_topic_suffix": ""})
	b := start(t, secure, tag(1, "a", "REAL"))
	b.MustWrite(1, 5)

	delete(secure, "tls_ca")
	b = drivertest.Start(t, "mqtt", newProtocol, secure, tag(1, "a", "REAL"))
	b.WantState("error")
	if p := b.Problems(); !strings.Contains(p, "tls_ca") {
		t.Errorf("an unknown authority: %s", p)
	}
}

// A broker that wants a login, and does not let this one read everything.
func TestLogin(t *testing.T) {
	plugin, _ := filepath.Glob("/usr/lib/*/mosquitto_dynamic_security.so")
	if len(plugin) == 0 {
		t.Skip("mosquitto is without its access control plugin")
	}
	rights := filepath.Join(t.TempDir(), "rights.json")
	if out, err := exec.Command("mosquitto_ctrl", "dynsec", "init", rights, "driver", "openedge").CombinedOutput(); err != nil { //nolint:noctx // a tool of the test
		t.Fatalf("%v: %s", err, out)
	}
	raw, err := os.ReadFile(rights)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rights, bytes.ReplaceAll(raw, []byte(`"#"`), []byte(`"allowed"`)), 0o600); err != nil {
		t.Fatal(err)
	}
	src := newBroker(t, "allow_anonymous false", "plugin "+plugin[0], "plugin_opt_config_file "+rights)
	b := start(t, src.gateway(options{"username": "driver", "password": "openedge"}), tag(1, "allowed", "REAL"), tag(2, "refused", "REAL"))
	b.WantBad(2, nil, models.ReasonDevice)
	if !strings.Contains(problem(b, 2), "does not allow") {
		t.Errorf("a topic that is refused: %q", problem(b, 2))
	}
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["password"] = "wrong" })
	b.WantState("error")
	t.Log(b.Problems())
}

// The limit on the silence of a source is on the messages it sends, not on
// what the broker kept; without one a tag waits.
func TestSilence(t *testing.T) {
	src := newBroker(t)
	src.keep("b", "2")
	b := start(t, src.gateway(options{"stale_after_s": 2}), tag(1, "a", "REAL"), tag(2, "b", "REAL"),
		tag(3, "a", "REAL", func(t *models.Tag) { t.StaleAfterS = new(int) }))
	src.send("a", "1")
	b.Want(1, 1)
	b.WantBad(1, 1, models.ReasonStale)
	b.WantBad(2, 2, models.ReasonStale)
	b.Want(3, 1)
	for id := 1; id <= 3; id++ {
		for _, s := range b.Samples(id) {
			if drivertest.Same(s.Value, 0) {
				t.Errorf("tag %d: a zero nobody sent: %+v", id, s)
			}
		}
	}
}
