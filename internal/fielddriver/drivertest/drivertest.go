// Package drivertest runs the protocol of a driver against a device, or a
// simulator of one, without a database and a broker, and looks at what the
// driver publishes: the values with their quality, the state of the gateway,
// the results of the writes.
package drivertest

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/otident"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

// Patience is how long a check waits for what it expects.
const Patience = 15 * time.Second

// Bench is a gateway that runs.
type Bench struct {
	T       testing.TB
	Runtime *fielddriver.Runtime

	mu      sync.Mutex
	gateway models.Gateway
	tags    []models.Tag
	sent    map[string][]string
	writes  int
	held    chan struct{} // see Hold
}

// Start runs a gateway until the test ends.
func Start(t testing.TB, name string, newProtocol func(*fielddriver.Runtime) fielddriver.Protocol, connection map[string]interface{}, tags ...models.Tag) *Bench {
	t.Helper()
	b := &Bench{T: t, sent: map[string][]string{}, tags: tags,
		gateway: models.Gateway{ID: 1, Name: "Gateway", DriverType: name, Enabled: true, ScanRateMs: 200, ConnectionConfig: connection}}
	b.Runtime = fielddriver.Detached(name, newProtocol, func() (models.Gateway, []models.Tag) {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.gateway, append([]models.Tag(nil), b.tags...)
	}, func(topic string, payload []byte) {
		b.mu.Lock()
		held := b.held
		b.mu.Unlock()
		if held != nil && strings.HasPrefix(topic, "value/") {
			<-held
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		b.sent[topic] = append(b.sent[topic], string(payload))
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { b.Runtime.Run(ctx); close(done) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(Patience):
			t.Error("the driver does not stop")
		}
	})
	return b
}

// Tag is a tag of the gateway, as the platform makes one: alias "tag<id>".
func Tag(id int, address, dataType string, set ...func(*models.Tag)) models.Tag {
	t := models.NewTag(1, address, fmt.Sprintf("tag%d", id), dataType)
	t.ID, t.Rev = id, 1
	for _, f := range set {
		f(&t)
	}
	return t
}

// Change changes the gateway and its tags, as somebody would in the web
// interface.
func (b *Bench) Change(fn func(g *models.Gateway, tags *[]models.Tag)) {
	b.mu.Lock()
	// The runtime compares the old configuration with the new one.
	c := make(models.ConnectionConfig, len(b.gateway.ConnectionConfig))
	for k, v := range b.gateway.ConnectionConfig {
		c[k] = v
	}
	b.gateway.ConnectionConfig = c
	fn(&b.gateway, &b.tags)
	for i := range b.tags {
		b.tags[i].Rev++
	}
	b.mu.Unlock()
	b.Runtime.Reload()
}

// Hold has the values wait, as when the broker does not answer, until release is
// called: before the test ends.
func (b *Bench) Hold() (release func()) {
	held := make(chan struct{})
	b.mu.Lock()
	b.held = held
	b.mu.Unlock()
	return sync.OnceFunc(func() {
		b.mu.Lock()
		b.held = nil
		b.mu.Unlock()
		close(held)
	})
}

// Samples are all the values published of a tag, the oldest first.
func (b *Bench) Samples(tag int) []models.TagPayload {
	b.T.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	raw := b.sent[fielddriver.ValueTopic(tag)]
	out := make([]models.TagPayload, len(raw))
	for i, p := range raw {
		// A 64-bit number keeps every digit; the others are as a screen
		// gets them.
		d := json.NewDecoder(strings.NewReader(p))
		d.UseNumber()
		err := d.Decode(&out[i])
		if n, ok := out[i].Value.(json.Number); ok {
			f, _ := n.Float64()
			out[i].Value = f
			if exact, ierr := n.Int64(); ierr == nil && int64(f) != exact {
				out[i].Value = exact
			}
		}
		if err != nil {
			b.T.Fatalf("tag %d: %q: %v", tag, p, err)
		}
	}
	return out
}

// Last is the value of a tag now, false if nothing was published.
func (b *Bench) Last(tag int) (models.TagPayload, bool) {
	b.T.Helper()
	s := b.Samples(tag)
	if len(s) == 0 {
		return models.TagPayload{}, false
	}
	return s[len(s)-1], true
}

// Want waits until a tag is good with a value. Numbers are compared as such,
// with a tolerance of a millionth: 21.5 and float32(21.5) are the same.
func (b *Bench) Want(tag int, value interface{}) {
	b.T.Helper()
	b.want(tag, fmt.Sprintf("%v, good", value), func(v models.TagPayload) bool {
		return v.Quality == 0 && Same(v.Value, value)
	})
}

// WantBad waits until a tag is bad for a reason. It keeps the last value it
// had: value, or nil if it never had one.
func (b *Bench) WantBad(tag int, value interface{}, reason string) {
	b.T.Helper()
	b.want(tag, fmt.Sprintf("bad for %s with the value %v", reason, value), func(v models.TagPayload) bool {
		return v.Quality == 2 && v.Reason == reason && Same(v.Value, value)
	})
}

func (b *Bench) want(tag int, what string, ok func(models.TagPayload) bool) {
	b.T.Helper()
	if !Eventually(func() bool { v, has := b.Last(tag); return has && ok(v) }) {
		v, has := b.Last(tag)
		if !has {
			b.T.Errorf("tag %d was never published; want %s; %s", tag, what, b.Problems())
			return
		}
		b.T.Errorf("tag %d is %v, quality %d %q; want %s; %s", tag, v.Value, v.Quality, v.Reason, what, b.Problems())
	}
}

// WantState waits until the gateway is "online", "error" or "offline".
func (b *Bench) WantState(state string) {
	b.T.Helper()
	last := func() string {
		b.mu.Lock()
		defer b.mu.Unlock()
		if s := b.sent[topics.Health(1, 1)]; len(s) > 0 {
			return s[len(s)-1]
		}
		return ""
	}
	if !Eventually(func() bool { return last() == state }) {
		b.T.Errorf("the gateway is %q, want %q; %s", last(), state, b.Problems())
	}
}

// Problems is what the diagnostics of the gateway say is wrong.
func (b *Bench) Problems() string {
	st := b.Runtime.Status()
	s := "the gateway is " + st.State
	if st.Error != "" {
		s += " (" + st.Error + ")"
	}
	var out strings.Builder
	for _, p := range st.Problems {
		fmt.Fprintf(&out, "; tag %d: %s", p.Tag, p.Message)
	}
	return s + out.String()
}

// Write writes a value, in the device's units as the platform sends it, and
// waits for the result.
func (b *Bench) Write(tag int, value interface{}) models.WriteResult {
	b.T.Helper()
	cmd := models.NewWriteCommand(tag, "", value, "")
	return b.Command(cmd)
}

// Command is Write for a command that has more than a value.
func (b *Bench) Command(cmd models.WriteCommand) models.WriteResult { //nolint:gocritic // hugeParam: a literal for each call
	b.T.Helper()
	b.mu.Lock()
	b.writes++
	cmd.ID = fmt.Sprintf("w%d", b.writes)
	b.mu.Unlock()
	b.Runtime.Command(cmd)
	var res models.WriteResult
	find := func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		for _, p := range b.sent["cmd/write/result/1"] {
			var r models.WriteResult
			if json.Unmarshal([]byte(p), &r) == nil && r.ID == cmd.ID {
				res = r
				return true
			}
		}
		return false
	}
	if !Eventually(find) {
		b.T.Fatalf("the write of tag %d had no result; %s", cmd.TagID, b.Problems())
	}
	return res
}

// MustWrite writes a value that must arrive, and be the value of a tag without
// scaling after.
func (b *Bench) MustWrite(tag int, value interface{}) {
	b.T.Helper()
	if res := b.Write(tag, value); !res.Success {
		b.T.Errorf("writing %v to tag %d: %s", value, tag, res.Message)
		return
	}
	b.Want(tag, value)
}

// Identify asks the devices what they are, as the OT asset inventory does.
func (b *Bench) Identify() ([]otident.Identity, error) { return b.Runtime.Identify(b.T.Context()) }

// Eventually waits until ok, at most Patience.
func Eventually(ok func() bool) bool {
	for end := time.Now().Add(Patience); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return true
		}
	}
	return ok()
}

// Same compares two values as they are after JSON.
func Same(a, b interface{}) bool {
	x, okX := number(a)
	y, okY := number(b)
	if okX && okY {
		return x == y || math.Abs(x-y) <= 1e-6*math.Max(math.Abs(x), math.Abs(y))
	}
	return fmt.Sprint(a) == fmt.Sprint(b)
}

func number(v interface{}) (float64, bool) {
	raw, err := json.Marshal(v)
	if err != nil {
		return 0, false
	}
	var f float64
	if v == nil || json.Unmarshal(raw, &f) != nil {
		return 0, false
	}
	return f, true
}
