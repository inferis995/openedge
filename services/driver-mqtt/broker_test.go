package main

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"

	"github.com/ralph/industrial-edge-middleware/internal/fielddriver/drivertest"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

type options = map[string]interface{}

// broker is a Mosquitto that keeps its sessions on disk, as a plant's does.
type broker struct {
	t    *testing.T
	dir  string
	port int
	cmd  *exec.Cmd
	pub  paho.Client
}

func newBroker(t *testing.T, conf ...string) *broker {
	t.Helper()
	if _, err := exec.LookPath("mosquitto"); err != nil {
		t.Skip("mosquitto is not installed")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // local
	if err != nil {
		t.Fatal(err)
	}
	b := &broker{t: t, dir: t.TempDir(), port: l.Addr().(*net.TCPAddr).Port}
	_ = l.Close()
	if len(conf) == 0 {
		conf = []string{"allow_anonymous true"}
	}
	text := fmt.Sprintf("listener %d 127.0.0.1\nuser root\npersistence true\npersistence_location %s/\nlog_dest file %s\n%s\n",
		b.port, b.dir, b.log(), strings.Join(conf, "\n"))
	if err := os.WriteFile(b.conf(), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	b.start()
	t.Cleanup(func() {
		_ = b.cmd.Process.Kill()
		_ = b.cmd.Wait()
	})
	return b
}

func (b *broker) conf() string { return filepath.Join(b.dir, "mosquitto.conf") }
func (b *broker) log() string  { return filepath.Join(b.dir, "mosquitto.log") }

func (b *broker) start() {
	b.t.Helper()
	b.cmd = exec.Command("mosquitto", "-c", b.conf()) //nolint:gosec,noctx // it lives as long as the test, its driver included
	if err := b.cmd.Start(); err != nil {
		b.t.Fatal(err)
	}
	if !drivertest.Eventually(func() bool {
		c, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", b.port)) //nolint:noctx // local
		if err == nil {
			_ = c.Close()
		}
		return err == nil
	}) {
		b.t.Fatal("mosquitto does not start")
	}
}

// stop has the broker save its sessions and leave.
func (b *broker) stop() {
	b.pub = nil
	_ = b.cmd.Process.Signal(syscall.SIGTERM)
	_ = b.cmd.Wait()
}

// device is a client that plays the devices of the plant.
func (b *broker) device() paho.Client {
	b.t.Helper()
	if b.pub == nil {
		b.pub = paho.NewClient(paho.NewClientOptions().AddBroker(fmt.Sprintf("tcp://127.0.0.1:%d", b.port)).
			SetClientID("device").SetAutoReconnect(false).SetOrderMatters(false))
		b.do(b.pub.Connect())
		b.t.Cleanup(func() { b.disconnect() })
	}
	return b.pub
}

func (b *broker) disconnect() {
	if b.pub != nil {
		b.pub.Disconnect(0)
		b.pub = nil
	}
}

func (b *broker) do(t paho.Token) {
	b.t.Helper()
	if !t.WaitTimeout(drivertest.Patience) || t.Error() != nil {
		b.t.Fatalf("the device: %v", t.Error())
	}
}

func (b *broker) send(topic, payload string) {
	b.t.Helper()
	b.do(b.device().Publish(topic, 1, false, payload))
}

func (b *broker) keep(topic, payload string) {
	b.t.Helper()
	b.do(b.device().Publish(topic, 1, true, payload))
}

// listen receives what is published on a topic.
func (b *broker) listen(topic string) <-chan paho.Message {
	b.t.Helper()
	got := make(chan paho.Message, 16)
	b.do(b.device().Subscribe(topic, 1, func(_ paho.Client, m paho.Message) { got <- m }))
	return got
}

// connections is how many times the driver has connected.
func (b *broker) connections() int { return b.logged(" as openedge-mqtt-src-1 (") }

func (b *broker) logged(text string) int {
	raw, err := os.ReadFile(b.log())
	if err != nil {
		b.t.Fatal(err)
	}
	return strings.Count(string(raw), text)
}

func (b *broker) gateway(more options) options {
	c := options{"host": "127.0.0.1", "port": b.port}
	for k, v := range more {
		c[k] = v
	}
	return c
}

// at is the json_path of a tag.
func at(path string) func(*models.Tag) { return func(t *models.Tag) { t.JsonPath = &path } }

func start(t *testing.T, connection options, tags ...models.Tag) *drivertest.Bench {
	t.Helper()
	b := drivertest.Start(t, "mqtt", newProtocol, connection, tags...)
	b.WantState("online")
	return b
}

// wantStale waits until a tag shows a value nobody knows the age of.
func wantStale(b *drivertest.Bench, tag int, value interface{}) {
	b.T.Helper()
	if !drivertest.Eventually(func() bool {
		v, ok := b.Last(tag)
		return ok && v.Quality == models.QualityUncertain && v.Reason == models.ReasonStale && drivertest.Same(v.Value, value)
	}) {
		v, _ := b.Last(tag)
		b.T.Errorf("tag %d is %+v, want %v, uncertain: %s", tag, v, value, b.Problems())
	}
}

// good are the values of a tag published as good, with their times.
func good(b *drivertest.Bench, tag int) (values []interface{}, times []time.Time) {
	for _, s := range b.Samples(tag) {
		if s.Quality == models.QualityGood {
			values, times = append(values, s.Value), append(times, time.UnixMilli(s.Timestamp))
		}
	}
	return values, times
}
