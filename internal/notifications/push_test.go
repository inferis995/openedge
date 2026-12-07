package notifications

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/push"
)

// fakePush records what the push channel hands to internal/push.
type fakePush struct {
	mu      sync.Mutex
	enabled bool
	alerts  []push.Alert
	report  push.Report
	err     error
}

func (f *fakePush) Enabled() bool { return f.enabled }
func (f *fakePush) Deliver(_ context.Context, a *push.Alert) (push.Report, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.alerts = append(f.alerts, *a)
	return f.report, f.err
}

func TestPushChannelEnabled(t *testing.T) {
	on := &fakePush{enabled: true}
	if !newPushChannel(on, map[string]string{}).Enabled() {
		t.Error("push is on by default when the server has its keys")
	}
	if newPushChannel(on, map[string]string{"notif_push_enabled": "false"}).Enabled() {
		t.Error("notif_push_enabled=false must switch it off")
	}
	if newPushChannel(&fakePush{}, map[string]string{}).Enabled() {
		t.Error("without keys (no ENCRYPTION_KEY) push is off")
	}
	if newPushChannel(nil, map[string]string{}).Enabled() {
		t.Error("without a service push is off")
	}
}

func TestPushChannelSend(t *testing.T) {
	f := &fakePush{enabled: true, report: push.Report{Recipients: 2, Sent: 2}}
	ch := newPushChannel(f, nil)
	if ch.Name() != "push" {
		t.Fatal(ch.Name())
	}
	if err := ch.Send(context.Background(), testEvent); err != nil {
		t.Fatal(err)
	}
	a := f.alerts[0]
	if a.AlarmID != 42 || a.OrgID != 1 || a.TagAlias != "reactor_temp" || a.Severity != "critical" || a.Value != 102.3 {
		t.Fatalf("alert %+v", a)
	}
	f.report = push.Report{Recipients: 1, Failed: 1}
	if err := ch.Send(context.Background(), testEvent); err == nil {
		t.Error("every device failing is an error for the log")
	}
	f.err = errors.New("boom")
	if err := ch.Send(context.Background(), testEvent); err == nil {
		t.Error("a delivery error is returned")
	}
}

// The dispatcher sends to push like to every channel, and a rule that asks
// for Slack only leaves push out.
func TestDispatchReachesPush(t *testing.T) {
	f := &fakePush{enabled: true, report: push.Report{Recipients: 1, Sent: 1}}
	d := &Dispatcher{rateLimit: newRateLimiter(100, time.Minute), channels: []Channel{newPushChannel(f, nil)}, minSeverity: 1}
	d.Dispatch(Event{AlarmID: 5, Severity: "warning", Status: "ACTIVE", TagAlias: "t"})
	d.Dispatch(Event{AlarmID: 6, Severity: "warning", Status: "ACTIVE", TagAlias: "t", Channels: []string{"slack"}})
	d.Dispatch(Event{AlarmID: 7, Severity: "info", Status: "ACTIVE", TagAlias: "t"}) // under the platform's minimum
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		n := len(f.alerts)
		f.mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.alerts) != 1 || f.alerts[0].AlarmID != 5 {
		t.Fatalf("push got %+v", f.alerts)
	}
}
