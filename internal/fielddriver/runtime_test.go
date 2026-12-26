package fielddriver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// broker keeps what a driver publishes.
type broker struct {
	mu       sync.Mutex
	payloads map[string][]string
	held     chan struct{} // when set, nothing passes until it is closed
}

func (b *broker) hold(held chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.held = held
}

func (b *broker) publish(topic string, payload []byte) {
	b.mu.Lock()
	held := b.held
	b.mu.Unlock()
	if held != nil {
		<-held
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.payloads[topic] = append(b.payloads[topic], string(payload))
}

func (b *broker) last(topic string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if p := b.payloads[topic]; len(p) > 0 {
		return p[len(p)-1]
	}
	return ""
}

// device is a protocol whose device is a map.
type device struct {
	r       *Runtime
	mu      sync.Mutex
	values  map[int]interface{}
	refuse  map[int]error
	down    error
	broken  bool
	scans   map[time.Duration]int
	slow    time.Duration
	cfgErr  error
	changed []bool
	closed  int
	ignore  bool          // takes a write and does nothing of it
	reading time.Duration // between taking a value from the device and giving it
}

func (d *device) Configure(_ context.Context, cfg *Config) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.changed = append(d.changed, cfg.ConnectionChanged)
	for i := range cfg.Tags {
		if err := d.refuse[cfg.Tags[i].ID]; err != nil {
			cfg.Reject(cfg.Tags[i].ID, err)
		}
	}
	return d.cfgErr
}

func (d *device) Close() { d.closed++ }

func (d *device) Scan(_ context.Context, g *Group) error {
	d.mu.Lock()
	slow := d.slow
	d.mu.Unlock()
	time.Sleep(slow)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.scans[g.Every]++
	if d.broken {
		panic("index out of range")
	}
	if d.down != nil {
		return d.down
	}
	values := maps.Clone(d.values)
	if d.reading > 0 {
		d.mu.Unlock()
		time.Sleep(d.reading)
		d.mu.Lock()
	}
	for _, t := range g.Tags {
		v := values[t.ID]
		if err, ok := v.(error); ok {
			d.r.Report(Reading{Tag: t.ID, Err: err})
			continue
		}
		d.r.Report(Reading{Tag: t.ID, Value: v})
	}
	return nil
}

func (d *device) Write(_ context.Context, w *Write) (Written, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.down != nil {
		return Written{}, d.down
	}
	if !d.ignore {
		d.values[w.Tag.ID] = w.Value
	}
	return Written{Read: d.values[w.Tag.ID]}, nil
}

func (d *device) set(tag int, v interface{}) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.values[tag] = v
}

func (d *device) with(fn func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	fn()
}

func (d *device) history() (s string) {
	d.with(func() { s = fmt.Sprint(d.changed) })
	return s
}

func (d *device) scanned(every time.Duration) (n int) {
	d.with(func() { n = d.scans[every] })
	return n
}

// bench runs a gateway on a fake device, a fake broker and a fake clock.
type bench struct {
	t      *testing.T
	r      *Runtime
	dev    *device
	broker *broker
	alarms []string

	gateway models.Gateway
	tags    []models.Tag
}

func newBench(t *testing.T, tags ...models.Tag) *bench {
	b := &bench{t: t, broker: &broker{payloads: map[string][]string{}},
		gateway: models.Gateway{ID: 1, Name: "PLC", Enabled: true, ScanRateMs: 1000, ConnectionConfig: models.ConnectionConfig{"host": "10.0.0.1"}}, tags: tags}
	b.r = Detached("test", func(r *Runtime) Protocol {
		b.dev = &device{r: r, values: map[int]interface{}{}, refuse: map[int]error{}, scans: map[time.Duration]int{}}
		return b.dev
	}, func() (models.Gateway, []models.Tag) { return b.gateway, b.tags }, b.broker.publish)
	b.r.gate.alarm = func(tag *models.Tag, v interface{}, _ time.Time, live bool) {
		b.alarms = append(b.alarms, fmt.Sprint(tag.ID, v, live))
	}
	return b
}

func (b *bench) reload() { b.r.Reload() }

// run runs the gateway while fn looks at it.
func (b *bench) run(fn func()) {
	ctx, cancel := context.WithCancel(b.t.Context())
	done := make(chan struct{})
	go func() { b.r.Run(ctx); close(done) }()
	b.wait(100 * time.Millisecond)
	fn()
	cancel()
	<-done
}

func (b *bench) wait(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

func (b *bench) sample(tag int) models.TagPayload {
	b.t.Helper()
	var v models.TagPayload
	if err := json.Unmarshal([]byte(b.broker.last(ValueTopic(tag))), &v); err != nil {
		b.t.Fatalf("tag %d: %v", tag, err)
	}
	return v
}

func (b *bench) want(tag int, value interface{}, quality int, reason string) {
	b.t.Helper()
	v := b.sample(tag)
	if v.Value != value || v.Quality != quality || v.Reason != reason {
		b.t.Errorf("tag %d is %v, quality %d %q; want %v, %d %q", tag, v.Value, v.Quality, v.Reason, value, quality, reason)
	}
}

func (b *bench) sent(tag int) int {
	b.broker.mu.Lock()
	defer b.broker.mu.Unlock()
	return len(b.broker.payloads[ValueTopic(tag)])
}

func (b *bench) write(cmd models.WriteCommand) models.WriteResult { //nolint:gocritic // hugeParam: a literal for each call
	b.t.Helper()
	b.r.Command(cmd)
	b.wait(10 * time.Millisecond)
	var res models.WriteResult
	if err := json.Unmarshal([]byte(b.broker.last("cmd/write/result/1")), &res); err != nil {
		b.t.Fatal(err)
	}
	return res
}

func tag(id int, typ string, set ...func(*models.Tag)) models.Tag {
	t := models.NewTag(1, fmt.Sprintf("A%d", id), fmt.Sprintf("tag%d", id), typ)
	t.ID, t.Rev = id, 1
	for _, f := range set {
		f(&t)
	}
	return t
}

func ptr[T any](v T) *T { return &v }

func TestReadsConvertsPublishes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scaled := func(t *models.Tag) {
			t.ScalingEnabled, t.ScalingRawMax, t.ScalingEuMax = true, 27648, 10
		}
		b := newBench(t, tag(1, "INT", scaled), tag(2, "BOOL", func(t *models.Tag) { t.Invert = true }), tag(3, "REAL"), tag(4, "STRING"), tag(5, "INT"))
		b.dev.values = map[int]interface{}{1: int16(13824), 2: false, 3: float32(21.3), 4: "ok", 5: "abc"}
		b.run(func() {
			b.want(1, 5.0, 0, "")
			b.want(2, true, 0, "")
			b.want(3, 21.3, 0, "")
			b.want(4, "ok", 0, "")
			b.want(5, nil, 2, models.ReasonConfig)
			b.wait(10 * time.Second)
			if n := b.sent(1); n != 1 {
				t.Errorf("an unchanged value was published %d times", n)
			}
			if b.dev.scanned(time.Second) < 10 {
				t.Errorf("read %d times in ten seconds", b.dev.scanned(time.Second))
			}
			b.wait(time.Minute)
			if n := b.sent(1); n != 2 {
				t.Errorf("after the heartbeat it was published %d times", n)
			}
			if got := b.broker.last("sys/health/1/1"); got != "online" {
				t.Errorf("the gateway is %q", got)
			}
		})
	})
}

// A device that stops answering leaves every tag bad with its last value,
// and never a zero.
func TestDeviceGoesAndComesBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "REAL"), tag(2, "REAL", func(t *models.Tag) { t.ScanRateMs = ptr(60_000) }))
		b.dev.values = map[int]interface{}{1: 7.5, 2: 8.5}
		b.run(func() {
			b.dev.with(func() { b.dev.down = errors.New("i/o timeout") })
			b.wait(2 * time.Second)
			b.want(1, 7.5, 2, models.ReasonComm)
			b.want(2, 8.5, 2, models.ReasonComm)
			if got := b.broker.last("sys/health/1/1"); got != "error" {
				t.Errorf("the gateway is %q", got)
			}
			before := b.dev.scanned(time.Second)
			b.wait(time.Minute)
			if tries := b.dev.scanned(time.Second) - before; tries < 3 || tries > 10 {
				t.Errorf("tried %d times in a minute", tries)
			}
			if n := b.sent(1); n != 2 {
				t.Errorf("published %d times", n)
			}
			st := b.r.Status()
			if st.State != "error" || st.Error != "i/o timeout" || st.Tags.Bad != 2 || st.Problems[0].Message != "i/o timeout" {
				t.Errorf("the diagnostics say %+v", st)
			}
			b.dev.with(func() { b.dev.down = nil })
			b.wait(maxPause + time.Second)
			b.want(1, 7.5, 0, "")
			b.want(2, 8.5, 0, "")
			if st := b.r.Status(); st.State != "online" || st.Drops != 1 || st.Scans[0].Overruns != 0 {
				t.Errorf("after it came back: %+v %+v", st, st.Scans)
			}
		})
	})
}

func TestQuality(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "REAL"), tag(2, "REAL"), tag(3, "INT", func(t *models.Tag) {
			t.ScalingEnabled, t.ScalingRawMin, t.ScalingRawMax = true, 4000, 20000
			t.RawFaultLow, t.RawFaultHigh = ptr(3600.0), ptr(21000.0)
		}), tag(4, "REAL"), tag(5, "REAL", func(t *models.Tag) { t.Enabled = false }))
		b.dev.values = map[int]interface{}{1: 7.5, 2: 1.0, 3: 12000, 4: nil}
		b.dev.refuse[2] = ConfigFault("no such address")
		b.run(func() {
			b.want(2, nil, 2, models.ReasonConfig)
			b.want(3, 50.0, 0, "")
			b.want(4, nil, 2, models.ReasonNoData)
			b.want(5, nil, 2, models.ReasonDisabled)
			b.dev.set(1, math.NaN())
			b.dev.set(3, 100)
			b.wait(time.Second)
			b.want(1, 7.5, 2, models.ReasonSensor)
			b.want(3, 50.0, 2, models.ReasonSensor)
			b.dev.set(1, errors.New("refused"))
			b.wait(time.Second)
			b.want(1, 7.5, 2, models.ReasonDevice)
			if c := b.r.Status().Tags; c != (TagCounts{Total: 5, Bad: 4, Disabled: 1}) {
				t.Errorf("counts %+v", c)
			}
			// Corrected, the refused tag is read, and the one switched on.
			b.dev.with(func() { delete(b.dev.refuse, 2) })
			b.dev.set(5, 5.5)
			b.tags = []models.Tag{tag(1, "REAL"), tag(2, "REAL"), tag(5, "REAL", func(t *models.Tag) { t.Rev = 2 })}
			b.reload()
			b.wait(time.Second)
			b.want(2, 1.0, 0, "")
			b.want(5, 5.5, 0, "")
		})
	})
}

// Flush returns when what was reported is with the broker, and gives up with
// its context or with the driver.
func TestFlush(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "REAL"), tag(2, "REAL"))
		b.dev.values = map[int]interface{}{1: 1.0, 2: 1.0}
		b.run(func() {
			if !b.r.Flush(t.Context()) {
				t.Error("nothing waits, and it says that something was not kept")
			}
			held, kept := make(chan struct{}), make(chan bool, 1)
			b.broker.hold(held)
			b.r.Report(Reading{Tag: 1, Value: 5.0, Event: true})
			go func() { kept <- b.r.Flush(t.Context()) }()
			b.wait(5 * time.Second)
			if len(kept) != 0 {
				t.Error("it did not wait for the broker")
			}
			short, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			if b.r.Flush(short) {
				t.Error("a value that waits is kept")
			}
			b.broker.hold(nil)
			close(held)
			if !<-kept {
				t.Error("a value that was published is not kept")
			}
			b.broker.mu.Lock() // the scan goes on publishing
			published := fmt.Sprint(b.broker.payloads[ValueTopic(1)])
			b.broker.mu.Unlock()
			if !strings.Contains(published, ":5,") {
				t.Errorf("published: %v", published)
			}
		})
		if b.r.Flush(t.Context()) {
			t.Error("a driver that has ended keeps nothing")
		}
	})
}

func TestDeadbandAndFilter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "REAL", func(t *models.Tag) { t.PublishDeadband = 1 }),
			tag(2, "REAL", func(t *models.Tag) { t.FilterS = 5 }))
		b.dev.values = map[int]interface{}{1: 10.0, 2: 0.0}
		b.run(func() {
			for _, v := range []float64{10.4, 10.8, 10.9} {
				b.dev.set(1, v)
				b.wait(time.Second)
			}
			b.want(1, 10.0, 0, "")
			b.dev.set(1, 11.0) // the drift has added up
			b.dev.set(2, 100.0)
			b.wait(time.Second)
			b.want(1, 11.0, 0, "")
			b.wait(4 * time.Second)
			if v := b.sample(2).Value.(float64); v < 60 || v > 66 { // 1-1/e after one time constant
				t.Errorf("the filter gives %v after five seconds", v)
			}
		})
	})
}

// A change of the conversion shows at once, without waiting for the value to
// change; a new address does not keep the old address's value as good.
func TestConfigurationChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "INT"), tag(2, "INT"))
		b.dev.values = map[int]interface{}{1: 50, 2: 60}
		b.run(func() {
			b.tags = []models.Tag{tag(1, "INT", func(t *models.Tag) { t.Rev, t.ScalingEnabled, t.ScalingRawMax, t.ScalingEuMax = 2, true, 100, 10 }),
				tag(2, "INT", func(t *models.Tag) { t.Rev, t.Code = 2, "B2" })}
			b.dev.set(2, ConfigFault("no such address"))
			b.reload()
			b.wait(50 * time.Millisecond)
			b.want(1, 5.0, 0, "")
			b.wait(time.Second)
			b.want(2, 60.0, 2, models.ReasonConfig)
			b.tags = slices.Clone(b.tags)
			b.tags[1].Rev = 3 // saved again, and the new address never answered
			b.reload()
			b.wait(time.Second)
			b.want(2, 60.0, 2, models.ReasonConfig)
			if got := b.dev.history(); got != "[true false false]" {
				t.Errorf("the connection changed: %s", got)
			}
			b.gateway.ConnectionConfig = models.ConnectionConfig{"host": "10.0.0.2"}
			b.dev.with(func() { b.dev.cfgErr = errors.New("no address") })
			b.reload()
			b.wait(time.Second)
			b.want(1, 5.0, 2, models.ReasonConfig)
			if st := b.r.Status(); st.State != "error" || st.Error != "no address" {
				t.Errorf("%+v", st)
			}
			b.gateway.Enabled = false
			b.reload()
			b.wait(time.Second)
			b.want(1, 5.0, 2, models.ReasonDisabled)
			if got := b.broker.last("sys/health/1/1"); got != "offline" || b.dev.closed != 1 {
				t.Errorf("switched off: %q, closed %d times", got, b.dev.closed)
			}
		})
	})
}

// A password nobody can read any more is not tried: the device would shut the
// account out. Entered again, the gateway starts.
func TestAPasswordThatIsLost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "INT"))
		b.dev.values = map[int]interface{}{1: 50}
		load, lost := b.r.load, []string(nil)
		b.r.load = func(ctx context.Context) (*Config, map[int]string, error) {
			c, places, err := load(ctx)
			c.lost = lost
			return c, places, err
		}
		b.run(func() {
			b.want(1, 50.0, 0, "")
			lost = []string{"password"}
			b.reload()
			b.wait(time.Second)
			b.want(1, 50.0, 2, models.ReasonConfig)
			if st := b.r.Status(); st.State != "error" || !strings.Contains(st.Error, "password") || b.dev.closed != 1 {
				t.Errorf("%+v, closed %d times", st, b.dev.closed)
			}
			lost = nil
			b.reload()
			b.wait(time.Second)
			b.want(1, 50.0, 0, "")
			if got := b.dev.history(); got != "[true true]" {
				t.Errorf("the connection changed: %s", got)
			}
		})
	})
}

func TestForcedValue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "REAL"))
		b.dev.values = map[int]interface{}{1: 7.5}
		b.run(func() {
			b.tags = []models.Tag{tag(1, "REAL", func(t *models.Tag) {
				t.Rev, t.ForcedValue, t.ForcedUntil = 2, ptr("42"), ptr(time.Now().Add(10*time.Second))
			})}
			b.reload()
			b.wait(time.Second)
			b.want(1, 42.0, 0, models.ReasonManual)
			b.dev.set(1, 9.5)
			b.wait(5 * time.Second)
			b.want(1, 42.0, 0, models.ReasonManual)
			if c := b.r.Status().Tags; c.Forced != 1 {
				t.Errorf("counts %+v", c)
			}
			b.wait(6 * time.Second) // it ends by itself
			b.want(1, 9.5, 0, "")
		})
	})
}

func TestStaleSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "REAL", func(t *models.Tag) { t.StaleAfterS = ptr(30) }), tag(2, "REAL"))
		b.r.proto = struct{ Protocol }{b.dev} // it is not scanned
		b.run(func() {
			b.r.SetConnected(true, nil)
			b.r.Report(Reading{Tag: 1, Value: 3.0})
			b.r.Report(Reading{Tag: 2, Value: 4.0})
			b.wait(20 * time.Second)
			b.r.Heard(1)
			b.wait(20 * time.Second)
			b.want(1, 3.0, 0, "")
			b.wait(20 * time.Second)
			b.want(1, 3.0, 2, models.ReasonStale)
			b.want(2, 4.0, 0, "")
			b.r.Heard(1)
			b.wait(0)
			b.want(1, 3.0, 0, "")
			// Events are published even when nothing changed: they happened.
			n := b.sent(2)
			at := time.Now().Add(-time.Hour)
			b.r.Report(Reading{Tag: 2, Value: 4.0, Event: true, At: at, SourceUs: at.UnixMicro()})
			b.wait(0)
			if v := b.sample(2); b.sent(2) != n+1 || v.Timestamp != at.UnixMilli() || v.SourceUs != at.UnixMicro() {
				t.Errorf("the event was published as %+v", v)
			}
		})
	})
}

func TestWrites(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "INT"), tag(2, "INT", func(t *models.Tag) { t.WriteAccess = models.WriteAccessNone }))
		b.dev.values = map[int]interface{}{1: 5, 2: 6}
		b.run(func() {
			cmd := func(tag int, v interface{}) models.WriteCommand {
				c := models.NewWriteCommand(tag, fmt.Sprintf("A%d", tag), v, "INT")
				c.ID = "c1"
				return c
			}
			if res := b.write(cmd(1, 77)); !res.Success || res.ReadBack != 77.0 || res.ID != "c1" {
				t.Errorf("%+v", res)
			}
			b.want(1, 77.0, 0, "") // at once
			for name, c := range map[string]models.WriteCommand{
				"out of range":       cmd(1, 40000),
				"read-only":          cmd(2, 1),
				"another gateway's":  cmd(9, 1),
				"without a time":     {TagID: 1, Value: 1},
				"from two hours ago": {TagID: 1, Value: 1, IssuedAt: time.Now().Add(-2 * time.Hour).UnixMilli()},
			} {
				if res := b.write(c); res.Success || res.Message == "" {
					t.Errorf("%s: %+v", name, res)
				}
			}
			b.dev.with(func() { b.dev.ignore = true })
			if res := b.write(cmd(1, 78)); res.Success || res.ReadBack != 77.0 {
				t.Errorf("a write the device ignored: %+v", res)
			}
			b.dev.with(func() { b.dev.down = errors.New("i/o timeout") })
			if res := b.write(cmd(1, 78)); res.Success || res.Message != "i/o timeout" {
				t.Errorf("a write to a device that is down: %+v", res)
			}
			var v interface{}
			b.dev.with(func() { v = b.dev.values[1] })
			if v != 77.0 {
				t.Errorf("the device holds %v", v)
			}
			if st := b.r.Status(); st.WritesOK != 1 || st.WritesFailed != 7 {
				t.Errorf("%d writes done, %d refused", st.WritesOK, st.WritesFailed)
			}
		})
	})
}

func TestGroupsKeepTheirRhythm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "INT", func(t *models.Tag) { t.ScanRateMs = ptr(200) }), tag(2, "INT"),
			tag(3, "INT", func(t *models.Tag) { t.ScanRateMs = ptr(10_000) }))
		b.dev.slow = 50 * time.Millisecond
		b.run(func() {
			b.wait(20 * time.Second)
			for every, want := range map[time.Duration]int{200 * time.Millisecond: 100, time.Second: 20, 10 * time.Second: 2} {
				if got := b.dev.scanned(every); got < want || got > want+2 {
					t.Errorf("every %s: %d times in 20 s", every, got)
				}
			}
			b.dev.with(func() { b.dev.slow = 500 * time.Millisecond })
			b.wait(10 * time.Second)
			if st := b.r.Status(); st.Scans[0].Overruns < 10 {
				t.Errorf("a reading of 500 ms every 200 ms: %+v", st.Scans)
			}
		})
	})
}

// A defect of a protocol shows on the gateway; it does not leave the last
// values there as if they were being read.
func TestPanicOfAProtocol(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "INT"))
		b.dev.values = map[int]interface{}{1: 5}
		b.run(func() {
			b.dev.with(func() { b.dev.broken = true })
			b.wait(2 * time.Second)
			b.want(1, 5.0, 2, models.ReasonComm)
		})
	})
}

func TestSimulation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "REAL"), tag(2, "BOOL"))
		b.gateway.ConnectionConfig = models.ConnectionConfig{"simulation": true}
		b.run(func() {
			b.wait(5 * time.Second)
			if v := b.sample(1); v.Quality != 1 || v.Reason != models.ReasonSimulated || v.Value == nil {
				t.Errorf("%+v", v)
			}
			if b.sent(1) < 5 || len(b.dev.changed) != 0 || len(b.alarms) != 0 {
				t.Errorf("published %d times, configured %v, alarms %v", b.sent(1), b.dev.changed, b.alarms)
			}
			if res := b.write(models.NewWriteCommand(1, "", 12.5, "")); !res.Success {
				t.Errorf("%+v", res)
			}
			b.wait(time.Second)
			b.want(1, 12.5, 1, models.ReasonSimulated)
			if st := b.r.Status(); st.State != "simulated" || len(st.Problems) != 0 {
				t.Errorf("%+v", st)
			}
		})
	})
}

// An event the device kept while nobody listened goes to the history at its
// own time, and does not take the place of the current value.
func TestLateEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "BOOL"))
		b.r.proto = struct{ Protocol }{b.dev}
		b.run(func() {
			now := time.Now()
			if !b.r.Report(Reading{Tag: 1, Value: true}) {
				t.Error("a value read now is the current one")
			}
			if b.r.Report(Reading{Tag: 1, Value: false, Event: true, At: now.Add(-10 * time.Minute), SourceUs: 5}) {
				t.Error("an event of ten minutes ago is not")
			}
			b.wait(0)
			if v := b.sample(1); !v.Past || v.Value != false || v.Timestamp != now.Add(-10*time.Minute).UnixMilli() || v.SourceUs != 5 {
				t.Errorf("%+v", v)
			}
			if got := fmt.Sprint(b.alarms); got != "[1 true true 1 false false]" {
				t.Errorf("the alarm rules saw %s", got)
			}
			// A clock that was never set.
			for _, at := range []time.Time{time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC), now.Add(2 * time.Hour)} {
				if !b.r.Report(Reading{Tag: 1, Value: false, Event: true, At: at, SourceUs: at.UnixMicro()}) {
					t.Errorf("a change with the clock at %s is the current value", at)
				}
				b.wait(0)
				if v := b.sample(1); v.Past || v.SourceUs != 0 || v.Timestamp != time.Now().UnixMilli() {
					t.Errorf("%+v", v)
				}
			}
		})
	})
}

func TestShortDrop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "REAL"), tag(2, "REAL"), tag(3, "REAL"))
		b.gateway.ConnectionConfig = models.ConnectionConfig{"stale_after_s": 60}
		b.r.proto = struct{ Protocol }{b.dev}
		b.run(func() {
			b.r.SetConnected(true, nil)
			b.r.Report(Reading{Tag: 1, Value: 3.0})
			b.r.Report(Reading{Tag: 2, Value: 4.0})
			b.r.Report(Reading{Tag: 2, Err: SensorFault("broken wire")})
			b.r.SetConnected(false, errors.New("connection refused"))
			b.wait(time.Second)
			b.want(1, 3.0, 2, models.ReasonComm)
			b.r.SetConnected(true, nil)
			b.r.Resume()
			b.wait(0)
			b.want(1, 3.0, 0, "")
			if v := b.sample(1); v.Timestamp != time.Now().UnixMilli() {
				t.Error("the value that is good again is of now: at its old time it would be older than its loss")
			}
			b.want(2, 4.0, 2, models.ReasonComm) // it was bad on its own
			b.wait(time.Minute)
			b.want(1, 3.0, 2, models.ReasonStale) // the gateway's own limit
			b.want(3, nil, 2, models.ReasonComm)
		})
	})
}

// A message that waited while the connection was down is older than the loss,
// and still the last word of its source.
func TestEventOfBeforeTheLoss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "REAL"))
		b.r.proto = struct{ Protocol }{b.dev}
		b.run(func() {
			b.r.SetConnected(true, nil)
			b.r.Report(Reading{Tag: 1, Value: 3.0, Event: true, At: time.Now()})
			b.wait(time.Minute)
			b.r.SetConnected(false, errors.New("connection refused"))
			b.wait(time.Minute)
			b.r.SetConnected(true, nil)
			at := time.Now().Add(-90 * time.Second)
			b.alarms = nil
			if !b.r.Report(Reading{Tag: 1, Value: 4.0, Event: true, At: at, SourceUs: at.UnixMicro()}) {
				t.Error("nothing newer is known")
			}
			b.wait(0)
			b.want(1, 4.0, 0, "")
			if v := b.sample(1); v.Past || v.Timestamp != time.Now().UnixMilli() || v.SourceUs != 0 {
				t.Errorf("the value of now: %+v", v)
			}
			var v models.TagPayload
			all := b.broker.payloads[ValueTopic(1)]
			if err := json.Unmarshal([]byte(all[len(all)-2]), &v); err != nil || !v.Past || v.Value != 4.0 || v.SourceUs != at.UnixMicro() {
				t.Errorf("the entry of the history: %+v, %v", v, err)
			}
			if got := fmt.Sprint(b.alarms); got != "[1 4 true]" {
				t.Errorf("the alarm rules saw %s", got)
			}
			b.r.Report(Reading{Tag: 1, Value: 5.0, Event: true, At: at.Add(time.Second), NoAlarms: true})
			b.wait(0)
			b.want(1, 5.0, 0, "")
			if len(b.alarms) != 1 {
				t.Errorf("a record of a logger was judged: %v", b.alarms)
			}
		})
	})
}

// What a broker kept from before the start is shown, and is no sign of life.
func TestAKeptValueIsNoSignOfLife(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "REAL"), tag(2, "REAL", func(t *models.Tag) { t.Enabled = false }))
		b.gateway.ConnectionConfig = models.ConnectionConfig{"stale_after_s": 60}
		b.r.proto = struct{ Protocol }{b.dev}
		b.run(func() {
			b.r.SetConnected(true, nil)
			b.wait(50 * time.Second)
			b.r.Report(Reading{Tag: 1, Value: 3.0, Quality: models.QualityUncertain, Reason: models.ReasonStale, Message: "kept by the broker"})
			b.wait(0)
			b.want(1, 3.0, 1, models.ReasonStale)
			if st := b.r.Status(); st.State != "online" || len(st.Problems) != 1 || st.Problems[0].Message != "kept by the broker" {
				t.Errorf("%+v", st)
			}
			if got := fmt.Sprint(b.alarms); got != "[1 3 false]" {
				t.Errorf("the alarm rules saw %s", got)
			}
			b.wait(10 * time.Second)
			b.want(1, 3.0, 2, models.ReasonStale)
			// The broker answers and nobody speaks: that is not "online".
			if st := b.r.Status(); st.State != "error" || st.Error == "" {
				t.Errorf("%+v", st)
			}
			b.wait(healthEvery)
			if got := b.broker.last("sys/health/1/1"); got != "error" {
				t.Errorf("the gateway is %q", got)
			}
			b.r.Report(Reading{Tag: 1, Value: 3.5})
			if st := b.r.Status(); st.State != "online" {
				t.Errorf("%+v", st)
			}
		})
	})
}

func TestReadNow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "REAL", func(t *models.Tag) { t.ScanRateMs = ptr(3600000) }))
		b.dev.values = map[int]interface{}{1: 1.0}
		b.run(func() {
			b.dev.set(1, 2.0)
			b.wait(time.Minute)
			b.want(1, 1.0, 0, "")
			b.r.ReadNow()
			b.wait(time.Millisecond)
			b.want(1, 2.0, 0, "")
		})
	})
}

// A 64-bit number has more digits than a float64.
func TestWriteOfALongNumber(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "LINT"))
		b.run(func() {
			b.r.onWrite("", fmt.Appendf(nil, `{"id": "a", "tag_id": 1, "value": 9007199254740993, "issued_at": %d}`, time.Now().UnixMilli()))
			b.wait(10 * time.Millisecond)
			var v interface{}
			b.dev.with(func() { v = b.dev.values[1] })
			if fmt.Sprint(v) != "9007199254740993" {
				t.Errorf("the device was given %v", v)
			}
		})
	})
}

func TestRedundantPair(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "REAL"))
		b.gateway.ConnectionConfig = models.ConnectionConfig{"host": "a", "slot": 1, "backup": map[string]interface{}{"host": "b"}}
		b.dev.values = map[int]interface{}{1: 7.5}
		b.run(func() {
			b.want(1, 7.5, 0, "")
			host := func() interface{} { return b.r.Config().Connection()["host"] }
			if st := b.r.Status(); st.Device != "primary" || host() != "a" {
				t.Errorf("%s, %v", st.Device, host())
			}
			b.dev.with(func() { b.dev.down = errors.New("i/o timeout") })
			b.wait(12 * time.Second)
			b.dev.with(func() { b.dev.down = nil })
			b.wait(maxPause)
			if st := b.r.Status(); st.Device != "backup" || st.State != "online" || fmt.Sprint(b.r.Config().Connection()) != "map[host:b slot:1]" {
				t.Errorf("%+v, %v", st, b.r.Config().Connection())
			}
			b.want(1, 7.5, 0, "")
			b.wait(time.Hour)
			b.reload()
			b.wait(time.Second)
			if host() != "b" || b.dev.history() != "[true true false]" {
				t.Errorf("the one that answers is not kept: %v %s", host(), b.dev.history())
			}
		})
	})
}

// all is what was published of a tag, in order.
func (b *bench) all(tag int) (list []models.TagPayload) {
	b.t.Helper()
	b.broker.mu.Lock()
	defer b.broker.mu.Unlock()
	for _, p := range b.broker.payloads[ValueTopic(tag)] {
		var v models.TagPayload
		if err := json.Unmarshal([]byte(p), &v); err != nil {
			b.t.Fatal(err)
		}
		list = append(list, v)
	}
	return list
}

func (b *bench) values(tag int) (s string) {
	list := b.all(tag)
	out := make([]string, len(list))
	for i := range list {
		out[i] = fmt.Sprint(list[i].Value, list[i].Reason)
	}
	return fmt.Sprint(out)
}

// A command says which point it was checked for: when the driver knows
// another one, it reads its configuration again and does not write.
func TestACommandForAnotherAddress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "INT"))
		b.dev.values = map[int]interface{}{1: 5}
		b.run(func() {
			b.tags = []models.Tag{tag(1, "INT", func(t *models.Tag) { t.Rev, t.Code = 2, "B7" })}
			cmd := models.NewWriteCommand(1, "B7", 9, "INT")
			if res := b.write(cmd); res.Success || !strings.Contains(res.Message, "write it again") {
				t.Errorf("%+v", res)
			}
			b.want(1, 5.0, 0, "")
			if res := b.write(cmd); !res.Success {
				t.Errorf("once the driver has read its configuration: %+v", res)
			}
			b.want(1, 9.0, 0, "")
		})
	})
}

// A scan that had asked for the old value when the command was given does not
// show it after the new one.
func TestAScanOvertakenByACommand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "INT", func(t *models.Tag) { t.ScanRateMs = ptr(10_000) }), tag(2, "INT", func(t *models.Tag) { t.ScanRateMs = ptr(10_000) }))
		b.dev.values = map[int]interface{}{1: 5, 2: 6}
		b.dev.reading = 500 * time.Millisecond
		b.run(func() {
			b.wait(time.Second)
			b.wait(9 * time.Second) // in the middle of the second scan
			b.dev.set(2, 7)
			if res := b.write(models.NewWriteCommand(1, "A1", 77, "INT")); !res.Success {
				t.Fatalf("%+v", res)
			}
			scans := b.dev.scanned(10 * time.Second)
			b.wait(2 * time.Second)
			if got := b.values(1); got != "[5 77]" {
				t.Errorf("published %s", got)
			}
			if n := b.dev.scanned(10 * time.Second); n != scans+1 {
				t.Errorf("read %d times after the command", n-scans)
			}
			b.want(2, 7.0, 0, "")
			b.wait(10 * time.Second)
			if n := b.dev.scanned(10 * time.Second); n != scans+2 {
				t.Errorf("the rhythm is lost: %d", n-scans)
			}
		})
	})
}

// What is read once an hour does not stay bad for an hour after a drop.
func TestSlowTagsAfterADrop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "INT"), tag(2, "INT", func(t *models.Tag) { t.ScanRateMs = ptr(3_600_000) }))
		b.dev.values = map[int]interface{}{1: 5, 2: 6}
		b.run(func() {
			b.wait(5 * time.Second)
			b.dev.with(func() { b.dev.down = errors.New("i/o timeout") })
			b.wait(2 * time.Second)
			b.want(2, 6.0, 2, models.ReasonComm)
			b.dev.with(func() { b.dev.down = nil })
			b.wait(maxPause + time.Second)
			b.want(1, 5.0, 0, "")
			b.want(2, 6.0, 0, "")
			if n := b.dev.scanned(time.Hour); n < 2 || n > 4 {
				t.Errorf("the slow tag was read %d times", n)
			}
		})
	})
}

// An edited tag keeps the state it had: a name or a limit changed says nothing
// of the device.
func TestAnEditKeepsTheState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "REAL"), tag(2, "REAL"))
		b.r.proto = struct{ Protocol }{b.dev} // it speaks when it wants
		b.run(func() {
			b.r.SetConnected(true, nil)
			b.r.Report(Reading{Tag: 1, Value: 3.0})
			b.r.Report(Reading{Tag: 2, Value: 4.0})
			b.r.Report(Reading{Tag: 1, Err: SensorFault("broken wire")})
			b.wait(0)
			b.want(1, 3.0, 2, models.ReasonSensor)
			b.alarms = nil
			edited := func(id, rev int, set ...func(*models.Tag)) models.Tag {
				return tag(id, "REAL", append(set, func(t *models.Tag) { t.Rev, t.Description = rev, "edited" })...)
			}
			b.tags = []models.Tag{edited(1, 2), edited(2, 2)}
			b.reload()
			b.wait(time.Second)
			b.want(1, 3.0, 2, models.ReasonSensor)
			b.want(2, 4.0, 0, "")
			for _, a := range b.alarms {
				if !strings.HasSuffix(a, "false") {
					t.Errorf("an edit passed for a reading: %v", b.alarms)
				}
			}
			b.r.SetConnected(false, errors.New("connection refused"))
			b.wait(time.Second)
			b.tags = []models.Tag{edited(1, 3), edited(2, 3)}
			b.reload()
			b.wait(time.Second)
			b.want(2, 4.0, 2, models.ReasonComm)

			// Forced, it says so at once and stays so, whatever is edited.
			until := ptr(time.Now().Add(time.Hour))
			forced := func(t *models.Tag) { t.ForcedValue, t.ForcedUntil = ptr("42"), until }
			b.tags = []models.Tag{edited(1, 3), edited(2, 4, forced)}
			b.reload()
			b.wait(time.Second)
			b.want(2, 42.0, 0, models.ReasonManual)
			n := b.sent(2)
			b.tags = []models.Tag{edited(1, 3), edited(2, 5, forced)}
			b.reload()
			b.wait(time.Second)
			b.want(2, 42.0, 0, models.ReasonManual)
			for _, v := range b.all(2)[n:] {
				if v.Reason != models.ReasonManual {
					t.Errorf("between two forced values: %+v", v)
				}
			}
		})
	})
}

// Whoever keeps the last value of a tag drops what is older than it: a state is
// never published at a time before the one it follows.
func TestTimesGoForward(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "REAL"))
		b.r.proto = struct{ Protocol }{b.dev}
		b.run(func() {
			b.r.SetConnected(true, nil)
			ahead := time.Now().Add(30 * time.Second) // the device's clock
			b.r.Report(Reading{Tag: 1, Value: 3.0, Event: true, At: ahead, SourceUs: ahead.UnixMicro()})
			b.wait(time.Second)
			b.r.SetConnected(false, errors.New("connection refused"))
			b.wait(time.Second)
			b.want(1, 3.0, 2, models.ReasonComm)
			b.r.SetConnected(true, nil)
			b.r.Report(Reading{Tag: 1, Value: 5.0})
			b.tags = []models.Tag{tag(1, "REAL", func(t *models.Tag) {
				t.Rev, t.ForcedValue, t.ForcedUntil = 2, ptr("42"), ptr(time.Now().Add(5*time.Second))
			})}
			b.reload()
			b.wait(10 * time.Second)
			b.want(1, 5.0, 0, "")
			last := int64(0)
			for _, v := range b.all(1) {
				if v.Timestamp < last {
					t.Errorf("%+v is before %d", v, last)
				}
				last = v.Timestamp
			}
		})
	})
}

// The backup is used even when the database does not answer: the configuration
// in use is enough.
func TestTheBackupNeedsNoDatabase(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "REAL"))
		b.gateway.ConnectionConfig = models.ConnectionConfig{"host": "a", "backup": map[string]interface{}{"host": "b"}}
		b.dev.values = map[int]interface{}{1: 7.5}
		b.run(func() {
			load := b.r.load
			b.dev.with(func() { b.dev.down = errors.New("i/o timeout") })
			b.r.load = func(context.Context) (*Config, map[int]string, error) {
				return nil, nil, errors.New("connection refused")
			}
			b.reload()
			b.wait(12 * time.Second)
			b.dev.with(func() { b.dev.down = nil })
			b.wait(maxPause)
			if st := b.r.Status(); st.Device != "backup" || st.State != "online" || b.r.Config().Connection()["host"] != "b" {
				t.Errorf("%+v, %v", st, b.r.Config().Connection())
			}
			b.want(1, 7.5, 0, "")
			b.r.load = load
		})
	})
}

// Commands beyond what a gateway can hold are answered, and the goroutine that
// brings them does not wait for the broker.
func TestTooManyCommands(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, tag(1, "INT"))
		b.dev.values = map[int]interface{}{1: 5}
		b.run(func() {
			before := time.Now()
			for i := range 1000 {
				cmd := models.NewWriteCommand(1, "A1", i, "INT")
				cmd.ID = fmt.Sprint(i)
				b.r.Command(cmd)
			}
			if d := time.Since(before); d > 0 {
				t.Errorf("the commands waited %s", d)
			}
			b.wait(10 * time.Second)
			b.broker.mu.Lock()
			defer b.broker.mu.Unlock()
			if n := len(b.broker.payloads["cmd/write/result/1"]); n != 1000 {
				t.Errorf("%d answers", n)
			}
		})
	})
}
