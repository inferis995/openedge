package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/dnp3"
	"github.com/ralph/industrial-edge-middleware/internal/dnp3/dnp3test"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver/drivertest"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/telecontrol"
)

const online = 1

func object(group, variation, index int, data []byte) dnp3test.Object {
	return dnp3test.Object{Group: group, Variation: variation, Index: index, Data: data}
}

// analog is the present value of an analog input, and event a change of it.
func analog(index int, v float32) dnp3test.Object {
	return object(30, 5, index, dnp3test.Float(online, v))
}

func event(index int, v float32, at time.Time) dnp3test.Object {
	return object(32, 7, index, dnp3test.At(dnp3test.Float(online, v), at))
}

func start(t *testing.T, o *dnp3test.Outstation, set map[string]interface{}, tags ...models.Tag) *drivertest.Bench {
	t.Helper()
	c := map[string]interface{}{"host": "127.0.0.1", "port": o.Port()}
	for k, v := range set {
		c[k] = v
	}
	return drivertest.Start(t, "DNP3", newProtocol, c, tags...)
}

func TestValuesOfEveryType(t *testing.T) {
	t.Parallel()
	then := time.Now().Add(-time.Hour)
	o := dnp3test.New(t,
		object(1, 2, 0, dnp3test.Flags(0x81)), object(1, 2, 1, dnp3test.Flags(0x01)), object(3, 2, 0, dnp3test.Flags(0x81)), object(3, 2, 1, dnp3test.Flags(0xc1)),
		object(10, 2, 4, dnp3test.Flags(0x81)), object(20, 1, 0, dnp3test.Int32(online, 4000000000)), object(20, 6, 1, []byte{0x39, 0x30}),
		object(21, 5, 0, dnp3test.At(dnp3test.Int32(online, 77), then)), object(30, 1, 0, dnp3test.Int32(online, -100000)), object(30, 4, 1, []byte{0xf6, 0xff}),
		analog(2, 230.4), object(30, 6, 3, append([]byte{online}, 0, 0, 0, 0, 0, 0, 0xf8, 0x3f)), object(40, 3, 1, dnp3test.Float(online, 12.5)),
		object(110, 5, 0, []byte("PUMP1")), object(30, 9, 7, []byte{1, 2, 3}), // the last cannot be read, nor what comes after it
	)
	// Of these the integrity poll says nothing: they are read by themselves.
	o.Behave(func(b *dnp3test.Behavior) {
		b.Outside, b.PerFragment = map[int]bool{21: true, 110: true}, 4
	})
	b := start(t, o, nil,
		drivertest.Tag(1, "1/0", "BOOL"), drivertest.Tag(2, "1/1", "BOOL"), drivertest.Tag(3, "3/0", "BOOL"), drivertest.Tag(4, "3/0", "INT"),
		drivertest.Tag(5, "10/4", "BOOL"), drivertest.Tag(6, "20/0", "UDINT"), drivertest.Tag(7, "20/1", "LINT"), drivertest.Tag(8, "21/0", "UDINT"),
		drivertest.Tag(9, "30/0", "DINT"), drivertest.Tag(10, "30/1", "INT"), drivertest.Tag(11, "30/2", "REAL"), drivertest.Tag(12, "30/3", "LREAL"),
		drivertest.Tag(13, "40/1", "REAL"), drivertest.Tag(14, "110/0", "STRING"),
		// What is wrong with a tag is said, and stops nobody else.
		drivertest.Tag(20, "30/99", "REAL"), drivertest.Tag(21, "20/0", "DINT"), drivertest.Tag(22, "2/0", "BOOL"), drivertest.Tag(23, "3/1", "BOOL"),
		drivertest.Tag(24, "12/4", "BOOL"))
	for tag, v := range map[int]interface{}{1: true, 2: false, 3: true, 4: 2, 5: true, 6: 4000000000, 7: 12345, 8: 77, 9: -100000, 10: -10, 11: 230.4, 12: 1.5, 13: 12.5, 14: "PUMP1"} {
		b.Want(tag, v)
	}
	b.WantState("online")
	for tag, reason := range map[int]string{20: models.ReasonConfig, 21: models.ReasonConfig, 22: models.ReasonConfig, 23: models.ReasonDevice, 24: models.ReasonNoData} {
		b.WantBad(tag, nil, reason)
	}
	for _, want := range []string{"the outstation has no analog input 99", "20/0 is a counter: its tag is UDINT", `"2/0": the group`, "indeterminate"} {
		if got := b.Problems(); !strings.Contains(got, want) {
			t.Errorf("the diagnostics do not say %q: %s", want, got)
		}
	}
	// A value read is the value of now, whatever time it carries: only a change
	// has the outstation's.
	if v, _ := b.Last(8); v.SourceUs != 0 || time.Since(time.UnixMilli(v.Timestamp)) > time.Minute {
		t.Errorf("a value read has the time %d, %d", v.Timestamp, v.SourceUs)
	}
	if got := strings.Join(o.History(), ", "); !strings.HasPrefix(got, "connected, disable, integrity, read 21, read 30, read 110, enable") {
		t.Errorf("the outstation was asked: %s", got)
	}
}

func TestQuality(t *testing.T) {
	t.Parallel()
	o := dnp3test.New(t, analog(0, 5), object(20, 1, 0, dnp3test.Int32(online, 7)), object(3, 2, 0, dnp3test.Flags(0x41)), object(1, 2, 0, dnp3test.Flags(0x81)))
	b := start(t, o, nil, drivertest.Tag(1, "30/0", "REAL"), drivertest.Tag(2, "20/0", "UDINT"), drivertest.Tag(3, "3/0", "INT"), drivertest.Tag(4, "1/0", "BOOL"))
	for tag, v := range map[int]interface{}{1: 5, 2: 7, 3: 1, 4: true} {
		b.Want(tag, v)
	}
	for i, c := range []struct {
		tag     int
		event   dnp3test.Object
		value   interface{}
		quality int
		reason  string
	}{
		{1, object(32, 5, 0, dnp3test.Float(0, 6)), 5, 2, models.ReasonDevice}, // off line: the last good value stays
		{1, object(32, 5, 0, dnp3test.Float(0x05, 6)), 5, 2, models.ReasonComm},
		{1, object(32, 5, 0, dnp3test.Float(0x02, 0)), 5, 2, models.ReasonNoData},
		{1, object(32, 5, 0, dnp3test.Float(0x03, 7)), 7, 1, models.ReasonStale},
		{1, object(32, 5, 0, dnp3test.Float(0x09, 8)), 8, 1, models.ReasonManual},
		{1, object(32, 5, 0, dnp3test.Float(0x11, 9)), 9, 1, models.ReasonManual},
		{1, object(32, 5, 0, dnp3test.Float(0x21, 10)), 10, 1, models.ReasonRange},
		{1, object(32, 5, 0, dnp3test.Float(0x41, 11)), 11, 1, models.ReasonSensor},
		{1, object(32, 5, 0, dnp3test.Float(online, float32(math.NaN()))), 11, 2, models.ReasonSensor},
		{1, object(32, 5, 0, dnp3test.Float(online, 12)), 12, 0, ""},
		{2, object(22, 1, 0, dnp3test.Int32(0x21, 1)), 1, 1, models.ReasonRange},
		{2, object(22, 1, 0, dnp3test.Int32(0x41, 2)), 2, 1, models.ReasonDevice},
		{3, object(4, 1, 0, dnp3test.Flags(0x01)), 0, 1, models.ReasonDevice},
		{3, object(4, 1, 0, dnp3test.Flags(0x81)), 2, 0, ""},
		{3, object(4, 1, 0, dnp3test.Flags(0xc1)), 3, 1, models.ReasonDevice},
		{4, object(2, 1, 0, dnp3test.Flags(0x21)), false, 1, models.ReasonDevice},
	} {
		before := len(b.Samples(c.tag))
		o.Happen(c.event)
		if !drivertest.Eventually(func() bool { return len(b.Samples(c.tag)) > before }) {
			t.Fatalf("change %d was not published", i)
		}
		if v, _ := b.Last(c.tag); !drivertest.Same(v.Value, c.value) || v.Quality != c.quality || v.Reason != c.reason {
			t.Errorf("change %d: %v, quality %d %q; want %v, %d %q", i, v.Value, v.Quality, v.Reason, c.value, c.quality, c.reason)
		}
	}
}

// Every change of a burst arrives, in order and with the outstation's time:
// also several of one point in one message, at the same millisecond, in many
// fragments, sent by the outstation or asked for.
func TestSequenceOfEvents(t *testing.T) {
	t.Parallel()
	for name, set := range map[string]map[string]interface{}{
		"sent by itself": {"event_poll_s": 0},
		"asked for":      {"event_poll_s": 1, "unsolicited": false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o := dnp3test.New(t, object(1, 2, 0, dnp3test.Flags(0x01)), object(1, 2, 1, dnp3test.Flags(0x01)))
			b := start(t, o, set, drivertest.Tag(1, "1/0", "BOOL"), drivertest.Tag(2, "1/1", "BOOL"))
			b.Want(1, false)
			b.Want(2, false)
			begin := time.Now().Truncate(time.Millisecond).Add(100 * time.Millisecond) // the outstation's clock is a little ahead
			const n = 400
			events := make([]dnp3test.Object, n)
			for i := range events {
				events[i] = object(2, 2, 0, dnp3test.At(dnp3test.Flags(byte(online|(i+1)%2<<7)), begin.Add(time.Duration(i/2)*time.Millisecond)))
			}
			o.Happen(append(events, object(2, 1, 1, dnp3test.Flags(0x81)), object(2, 1, 1, dnp3test.Flags(0x01)), object(2, 1, 1, dnp3test.Flags(0x81)))...) // no time at all
			if !drivertest.Eventually(func() bool { return len(b.Samples(1)) == 1+n && len(b.Samples(2)) == 4 }) {
				t.Fatalf("%d and %d samples were published", len(b.Samples(1)), len(b.Samples(2)))
			}
			for i, v := range b.Samples(1)[1:] {
				at := begin.Add(time.Duration(i/2) * time.Millisecond)
				if v.Value != (i%2 == 0) || v.Timestamp != at.UnixMilli() || v.SourceUs != at.UnixMicro()+int64(i%2) || v.Past {
					t.Fatalf("event %d is %+v, want the time %d", i, v, at.UnixMicro())
				}
			}
			last := int64(0)
			for i, v := range b.Samples(2)[1:] {
				if v.Value != (i%2 == 0) || v.SourceUs != 0 || v.Timestamp <= last {
					t.Errorf("event %d without a time is %+v, after %d", i, v, last)
				}
				last = v.Timestamp
			}
			if n := o.Waiting(); !drivertest.Eventually(func() bool { return o.Waiting() == 0 }) {
				t.Errorf("%d events were never confirmed", n)
			}
		})
	}
}

// The outstation's times are believed only when it has the time, and those of
// the past do not stop the values.
func TestClock(t *testing.T) {
	t.Parallel()
	o := dnp3test.New(t, analog(0, 1), analog(1, 1))
	o.Indicate(dnp3test.Restart | dnp3test.NeedTime)
	then := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	o.Happen(event(0, 1.5, then)) // before anybody told it the time
	b := start(t, o, nil, drivertest.Tag(1, "30/0", "REAL"), drivertest.Tag(2, "30/1", "REAL"))
	b.Want(1, 1)
	if v := b.Samples(1)[0]; v.Value != 1.5 || v.SourceUs != 0 || time.Since(time.UnixMilli(v.Timestamp)) > time.Minute {
		t.Errorf("an event of before the clock was set is %+v", v)
	}
	if !drivertest.Eventually(func() bool { return o.Count("enable") == 1 }) || o.Count("clock lan") != 1 || o.Count("restart cleared") != 1 || o.Count("integrity") != 1 {
		t.Errorf("the outstation was told: %v", o.History())
	}
	// It asks for the time again, as it does every so often: its clock is good
	// all the same.
	o.Indicate(dnp3test.NeedTime)
	now := time.Now().Truncate(time.Millisecond)
	o.Happen(event(0, 2, now))
	b.Want(1, 2)
	if v, _ := b.Last(1); v.SourceUs != now.UnixMicro() || v.Timestamp != now.UnixMilli() {
		t.Errorf("an event at %d is %+v", now.UnixMilli(), v)
	}
	// What was recorded an hour ago is history, and the outstation is asked for
	// what it has now.
	o.Set(analog(0, 6))
	o.Happen(event(0, 5, then), event(1, 3, time.Now().Add(2*time.Hour)))
	b.Want(2, 3)
	if v, _ := b.Last(2); v.SourceUs != 0 {
		t.Errorf("a time two hours ahead was believed: %+v", v)
	}
	b.Want(1, 6)
	all := b.Samples(1)
	if v := all[len(all)-2]; v.Value != 5.0 || !v.Past || v.SourceUs != then.UnixMicro() || v.Timestamp != then.UnixMilli() {
		t.Errorf("the late event is %+v", v)
	}
	if o.Count("integrity") != 2 {
		t.Errorf("%d integrity polls", o.Count("integrity"))
	}

	nonlan := dnp3test.New(t, analog(0, 1))
	nonlan.Indicate(dnp3test.NeedTime)
	start(t, nonlan, map[string]interface{}{"time_sync": "nonlan"}, drivertest.Tag(1, "30/0", "REAL"))
	if !drivertest.Eventually(func() bool { return nonlan.Count("clock nonlan") == 1 }) {
		t.Error("the clock was not set by measuring the delay")
	}
	never := dnp3test.New(t, analog(0, 1))
	never.Indicate(dnp3test.NeedTime)
	b = start(t, never, map[string]interface{}{"time_sync": "none"}, drivertest.Tag(1, "30/0", "REAL"))
	b.Want(1, 1)
	never.Happen(event(0, 2, then))
	b.Want(1, 2)
	if v, _ := b.Last(1); v.SourceUs != 0 || v.Past || slices.ContainsFunc(never.History(), func(s string) bool { return strings.HasPrefix(s, "clock") }) {
		t.Errorf("without a clock: %+v, %v", v, never.History())
	}
}

func TestOutstationLostAndBack(t *testing.T) {
	t.Parallel()
	o := dnp3test.New(t, analog(0, 1), object(30, 5, 1, dnp3test.Float(0, 1)))
	b := start(t, o, nil, drivertest.Tag(1, "30/0", "REAL"), drivertest.Tag(2, "30/1", "REAL"), drivertest.Tag(3, "12/3", "BOOL"))
	b.Want(1, 1)
	b.WantBad(2, nil, models.ReasonDevice)
	b.WantBad(3, nil, models.ReasonNoData)
	o.Down()
	b.WantBad(1, 1, models.ReasonComm)
	b.WantState("error")
	at := time.Now().Truncate(time.Millisecond)
	o.Set(analog(0, 2))
	o.Happen(event(0, 1.5, at), event(0, 2, at.Add(time.Millisecond))) // while nobody listens
	o.Up()
	b.Want(1, 2)
	b.WantState("online")
	if !slices.ContainsFunc(b.Samples(1), func(v models.TagPayload) bool { return v.Value == 1.5 && v.SourceUs == at.UnixMicro() }) {
		t.Error("what happened while the link was down is not in the history")
	}
	// It restarts without dropping the connection: it is asked for everything
	// again, and allowed to send its events again.
	o.Set(analog(0, 3))
	enabled := o.Count("enable")
	o.Indicate(dnp3test.Restart)
	b.Want(1, 3)
	if !drivertest.Eventually(func() bool { return o.Count("enable") == enabled+1 }) || o.Count("restart cleared") != 1 {
		t.Errorf("after the restart: %v", o.History())
	}
}

// An outstation that has lost events says so: the present values are read
// again, once.
func TestEventsLost(t *testing.T) {
	t.Parallel()
	o := dnp3test.New(t, analog(0, 1))
	b := start(t, o, map[string]interface{}{"event_poll_s": 1}, drivertest.Tag(1, "30/0", "REAL"))
	b.Want(1, 1)
	o.Set(analog(0, 2))
	o.Indicate(dnp3test.Overflow)
	if !drivertest.Eventually(func() bool { return o.Count("integrity") == 2 }) {
		t.Fatal("nothing was read again")
	}
	b.Want(1, 2)
	polls := o.Count("events")
	if !drivertest.Eventually(func() bool { return o.Count("events") > polls+1 }) || o.Count("integrity") != 2 {
		t.Errorf("%d integrity polls", o.Count("integrity"))
	}
}

// The message that clears the restart is lost: it is sent again, and what the
// outstation wants after a restart is done again, because it may have restarted
// once more meanwhile.
func TestRestartNotCleared(t *testing.T) {
	t.Parallel()
	o := dnp3test.New(t, analog(0, 1))
	b := start(t, o, map[string]interface{}{"response_timeout_s": 1, "event_poll_s": 0}, drivertest.Tag(1, "30/0", "REAL"))
	b.Want(1, 1)
	if !drivertest.Eventually(func() bool { return o.Count("enable") == 1 }) {
		t.Fatal("not enabled")
	}
	o.Behave(func(b *dnp3test.Behavior) { b.Silent = map[byte]bool{2: true} })
	o.Indicate(dnp3test.Restart)
	if !drivertest.Eventually(func() bool { return o.Count("silent 2") == 1 && o.Count("enable") == 2 }) {
		t.Fatalf("after the restart: %v", o.History())
	}
	o.Set(analog(0, 4))
	o.Behave(func(b *dnp3test.Behavior) { b.Silent = nil })
	cleared := func() bool { return o.Count("restart cleared") == 1 }
	_ = drivertest.Eventually(cleared) // againAfter takes most of its patience
	if !drivertest.Eventually(cleared) {
		t.Fatalf("the restart was not cleared: %v", o.History())
	}
	b.Want(1, 4)
	if !drivertest.Eventually(func() bool { return o.Count("enable") == 3 }) {
		t.Errorf("after the restart was cleared: %v", o.History())
	}
}

// One that never answers is told again less and less often, and one that
// refuses is left alone.
func TestClearingARestart(t *testing.T) {
	a := newAgenda(&dnp3.GatewayConfig{Unsolicited: true})
	outcome := func(err error) (again time.Duration, everything bool) {
		a.enable, a.image.due = false, time.Time{}
		a.cleared(err, true)
		if a.enable != !a.image.due.IsZero() {
			t.Errorf("after %v: enable %v, image %v", err, a.enable, a.image.due)
		}
		if a.restart.due.IsZero() {
			return 0, a.enable
		}
		return a.restart.due.Sub(a.restart.last), a.enable
	}
	silent, refused := fmt.Errorf("%w within 5s", dnp3.ErrSilent), dnp3.IINNoFuncSupport.Refused()
	for i, c := range []struct {
		err        error
		again      time.Duration
		everything bool
	}{
		{nil, 0, true}, {refused, 0, true}, {silent, againAfter, true}, {silent, 2 * againAfter, false}, {silent, 4 * againAfter, false},
		{nil, 0, true}, {silent, againAfter, true}, {refused, 0, false}, {silent, againAfter, true},
	} {
		if again, everything := outcome(c.err); again != c.again || everything != c.everything {
			t.Errorf("%d, %v: again after %s, everything %v; want %s, %v", i, c.err, again, everything, c.again, c.everything)
		}
	}
}

// An event that the outstation sends by itself during an integrity poll can be
// of after the values that the poll has read: they are read once more.
func TestEventDuringAnIntegrityPoll(t *testing.T) {
	t.Parallel()
	o := dnp3test.New(t, analog(0, 1), analog(1, 1), object(21, 1, 0, dnp3test.Int32(online, 5)))
	o.Behave(func(b *dnp3test.Behavior) { b.Outside = map[int]bool{21: true} })
	b := start(t, o, map[string]interface{}{"event_poll_s": 0}, drivertest.Tag(1, "30/0", "REAL"), drivertest.Tag(2, "21/0", "UDINT"))
	b.Want(1, 1)
	b.Want(2, 5)
	if !drivertest.Eventually(func() bool { return o.Count("enable") == 1 }) {
		t.Fatal("not enabled")
	}
	happened := false
	o.Behave(func(b *dnp3test.Behavior) {
		b.Asked = func(group byte) { // the poll ends with the counters, that are not in class 0
			if group == 21 && !happened {
				happened = true
				o.Change(analog(0, 2), event(0, 2, time.Now().Add(-time.Second))) // by its clock, that is behind
			}
		}
	})
	b.Change(func(_ *models.Gateway, tags *[]models.Tag) { *tags = append(*tags, drivertest.Tag(3, "30/1", "REAL")) })
	b.Want(3, 1)
	if !drivertest.Eventually(func() bool { v, _ := b.Last(1); return drivertest.Same(v.Value, 2) && !v.Past }) {
		v, _ := b.Last(1)
		t.Errorf("the present value is %+v, want 2", v)
	}
	if n := o.Count("integrity"); n != 3 {
		t.Errorf("%d integrity polls", n)
	}
}

// After an object that is not known the rest of a response cannot be read, and
// the outstation forgets the events that were there: the present values are
// read.
func TestEventsAfterAnUnknownObject(t *testing.T) {
	t.Parallel()
	o := dnp3test.New(t, object(1, 2, 0, dnp3test.Flags(0x01)), object(1, 2, 1, dnp3test.Flags(0x01)))
	b := start(t, o, map[string]interface{}{"event_poll_s": 0}, drivertest.Tag(1, "1/0", "BOOL"), drivertest.Tag(2, "1/1", "BOOL"))
	b.Want(1, false)
	b.Want(2, false)
	if !drivertest.Eventually(func() bool { return o.Count("enable") == 1 }) {
		t.Fatal("not enabled")
	}
	on := dnp3test.Flags(0x81)
	o.Set(object(1, 2, 0, on))
	o.Set(object(1, 2, 1, on))
	o.Happen(object(2, 1, 0, on), object(99, 1, 0, []byte{1}), object(2, 1, 1, on))
	b.Want(1, true)
	b.Want(2, true)
}

// The outstation forgets an event when the broker has it: until then it keeps
// it, for a driver that is stopped.
func TestConfirmedWhenKept(t *testing.T) {
	t.Parallel()
	o := dnp3test.New(t, analog(0, 1))
	b := start(t, o, map[string]interface{}{"event_poll_s": 0}, drivertest.Tag(1, "30/0", "REAL"))
	b.Want(1, 1)
	if !drivertest.Eventually(func() bool { return o.Count("enable") == 1 }) {
		t.Fatal("not enabled")
	}
	release := b.Hold()
	defer release()
	published, at := b.Runtime.Status().Published, time.Now().Truncate(time.Millisecond)
	o.Set(analog(0, 2))
	o.Happen(event(0, 2, at))
	if !drivertest.Eventually(func() bool { return b.Runtime.Status().Published > published }) {
		t.Fatal("the event did not arrive")
	}
	time.Sleep(300 * time.Millisecond) // a confirmation that does not wait for the broker is there by now
	if o.Waiting() != 1 {
		t.Error("an event that the broker does not have was confirmed")
	}
	// A new connection does not wait for the broker.
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["pulse_ms"] = 2000 })
	if !drivertest.Eventually(func() bool { return o.Count("connected") == 2 }) {
		t.Fatal("the connection was not changed")
	}
	if o.Waiting() != 1 {
		t.Error("the event is not left for the new connection")
	}
	release()
	b.Want(1, 2)
	if !drivertest.Eventually(func() bool { return o.Waiting() == 0 }) {
		t.Error("an event that the broker has is never confirmed")
	}
	if !slices.ContainsFunc(b.Samples(1), func(v models.TagPayload) bool { return v.SourceUs == at.UnixMicro() }) {
		t.Error("the event is not published")
	}
}

func TestReconfiguration(t *testing.T) {
	t.Parallel()
	o, other := dnp3test.New(t, analog(0, 1), analog(1, 2)), dnp3test.New(t, analog(1, 20))
	b := start(t, o, nil, drivertest.Tag(1, "30/0", "REAL"))
	b.Want(1, 1)
	b.Change(func(_ *models.Gateway, tags *[]models.Tag) {
		(*tags)[0].Code = "30/1"
		*tags = append(*tags, drivertest.Tag(2, "30/0", "REAL"))
	})
	b.Want(1, 2)
	b.Want(2, 1)
	b.Change(func(_ *models.Gateway, tags *[]models.Tag) { (*tags)[1].Code = "20/5" })
	b.WantBad(2, 1, models.ReasonConfig)
	b.Change(func(_ *models.Gateway, tags *[]models.Tag) { (*tags)[1].Code, (*tags)[1].DataType = "20/5", "UDINT" })
	b.WantBad(2, nil, models.ReasonConfig)
	polls := o.Count("integrity")
	b.Change(func(_ *models.Gateway, tags *[]models.Tag) { (*tags)[1].Alias = "another name" })
	if !drivertest.Eventually(func() bool {
		return o.Count("integrity") > polls && strings.Contains(b.Problems(), "has no counter 5")
	}) {
		t.Errorf("a tag that is still wrong does not say so: %s", b.Problems())
	}
	if n := o.Count("connected"); n != 1 {
		t.Errorf("a changed tag cost %d connections", n)
	}
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["port"] = other.Port() })
	b.Want(1, 20)
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["time_sync"] = "gps" })
	b.WantBad(1, 20, models.ReasonConfig)
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { delete(g.ConnectionConfig, "time_sync") })
	b.Want(1, 20)
}

func TestBackup(t *testing.T) {
	t.Parallel()
	o, second := dnp3test.New(t, analog(0, 1)), dnp3test.New(t, analog(0, 2))
	b := start(t, o, map[string]interface{}{"backup": map[string]interface{}{"port": second.Port()}}, drivertest.Tag(1, "30/0", "REAL"))
	b.Want(1, 1)
	o.Down()
	b.WantBad(1, 1, models.ReasonComm)
	if !drivertest.Eventually(func() bool { return second.Count("integrity") > 0 }) {
		t.Fatal("the backup was not used")
	}
	b.Want(1, 2)
}

//nolint:gocyclo // one command after the other, then the ones that are refused
func TestCommands(t *testing.T) {
	t.Parallel()
	o := dnp3test.New(t, object(1, 2, 0, dnp3test.Flags(0x01)), object(40, 3, 1, dnp3test.Float(online, 0)), object(10, 2, 4, dnp3test.Flags(0x01)), analog(0, 1))
	o.Behave(func(b *dnp3test.Behavior) {
		b.Execute = func(c dnp3test.Command) {
			switch {
			case c.Group == 41 && c.Index == 1:
				o.Change(object(40, 3, 1, append([]byte{online}, c.Data[:4]...)))
			case c.Group == 12 && c.Index == 4:
				o.Change(object(10, 2, 4, dnp3test.Flags(online|c.Data[0]&1<<7))) // 3 is on, 4 is off
			case c.Group == 12 && c.Index == 0: // the breaker moves, and says when
				state := dnp3test.Flags(online | c.Data[0]&0x40<<1)
				o.Change(object(1, 2, 0, state), object(2, 2, 0, dnp3test.At(state, time.Now())))
			}
		}
	})
	b := start(t, o, map[string]interface{}{"writes_enabled": true, "pulse_ms": 500, "response_timeout_s": 1, "event_poll_s": 1},
		drivertest.Tag(1, "1/0:trip_close>0", "BOOL"), drivertest.Tag(2, "40/1", "REAL"), drivertest.Tag(3, "10/4", "BOOL"), drivertest.Tag(4, "12/7:pulse", "BOOL"),
		drivertest.Tag(5, "41/9:int16", "INT"), drivertest.Tag(6, "30/0", "REAL"), drivertest.Tag(7, "41/10", "LREAL"))
	b.Want(1, false)
	b.Want(2, 0)
	b.Want(3, false)
	b.Want(6, 1)
	const well = "selected and operated, status SUCCESS"
	for _, c := range []struct {
		tag       int
		value     interface{}
		index     int
		group     int
		variation int
		data      []byte
	}{
		{1, true, 0, 12, 1, []byte{0x41, 1, 0xf4, 1, 0, 0, 0, 0, 0, 0, 0}},
		{1, false, 0, 12, 1, []byte{0x81, 1, 0xf4, 1, 0, 0, 0, 0, 0, 0, 0}},
		{3, true, 4, 12, 1, []byte{3, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0}},
		{4, true, 7, 12, 1, []byte{1, 1, 0xf4, 1, 0, 0, 0, 0, 0, 0, 0}},
		{2, 12.5, 1, 41, 3, append(dnp3test.Float(0, 12.5)[1:], 0)},
		{5, -300, 9, 41, 2, []byte{0xd4, 0xfe, 0}},
		{7, 1.5, 10, 41, 4, []byte{0, 0, 0, 0, 0, 0, 0xf8, 0x3f, 0}},
	} {
		before := len(o.Commands())
		if r := b.Write(c.tag, c.value); !r.Success || r.Message != well {
			t.Errorf("tag %d: %+v", c.tag, r)
			continue
		}
		got := o.Commands()[before:]
		want := object(c.group, c.variation, c.index, c.data)
		if len(got) != 2 || got[0].Function != "select" || got[1].Function != "operate" || fmt.Sprint(got[0].Object) != fmt.Sprint(want) || fmt.Sprint(got[1].Object) != fmt.Sprint(want) {
			t.Errorf("tag %d sent %v, want %v", c.tag, got, want)
		}
		b.Want(c.tag, c.value) // as the outstation has it, or what was commanded where nobody reads it
	}
	refused := func(tag int, value interface{}, want string) {
		t.Helper()
		if r := b.Write(tag, value); r.Success || !strings.Contains(r.Message, want) {
			t.Errorf("writing %v to tag %d: %+v, want a refusal that says %q", value, tag, r, want)
		}
	}
	refused(6, 1, "takes no command")
	refused(5, 40000, "INT")
	o.Behave(func(b *dnp3test.Behavior) { b.Status = 7 })
	refused(3, false, "nothing was operated: the outstation refuses the command: its selector is on local (LOCAL)")
	o.Behave(func(b *dnp3test.Behavior) { b.Status, b.Silent = 0, map[byte]bool{3: true} })
	refused(3, false, "nothing was operated: the outstation does not answer within 1s")
	o.Behave(func(b *dnp3test.Behavior) { b.Silent = map[byte]bool{4: true} })
	n := len(o.Commands())
	refused(3, false, "may have been carried out")
	if got := o.Commands()[n:]; len(got) != 1 {
		t.Errorf("a command without an answer was repeated: %v", got)
	}
	o.Behave(func(b *dnp3test.Behavior) { b.Silent = nil })
	change := func(key string, value interface{}) {
		t.Helper()
		enabled := o.Count("enable")
		b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig[key] = value })
		if !drivertest.Eventually(func() bool { return o.Count("enable") > enabled }) {
			t.Fatalf("no new connection with %s", key)
		}
	}
	change("select_before_operate", false)
	n = len(o.Commands())
	if r := b.Write(3, false); !r.Success || r.Message != "operated, status SUCCESS" {
		t.Errorf("a direct command: %+v", r)
	}
	b.Want(3, false)
	if got := o.Commands()[n:]; len(got) != 1 || got[0].Function != "direct" {
		t.Errorf("a direct command was sent as %v", got)
	}
	o.Behave(func(b *dnp3test.Behavior) { b.Status = 2 })
	refused(3, true, "select_before_operate on")
	change("writes_enabled", false)
	n = len(o.Commands())
	refused(3, true, "writes_enabled")
	o.Down()
	b.WantState("error")
	refused(3, true, "")
	if len(o.Commands()) != n {
		t.Error("a refused command was sent")
	}
}

// An output that takes its new state a moment after the command, and makes no
// event of it, is read again.
func TestOutputThatFollowsItsCommand(t *testing.T) {
	t.Parallel()
	o := dnp3test.New(t, object(10, 2, 4, dnp3test.Flags(0x01)))
	b := start(t, o, map[string]interface{}{"writes_enabled": true, "event_poll_s": 0}, drivertest.Tag(1, "10/4", "BOOL"))
	b.Want(1, false)
	if r := b.Write(1, true); !r.Success {
		t.Fatalf("%+v", r)
	}
	if !drivertest.Eventually(func() bool { return o.Count("read 10/4") > 0 }) {
		t.Fatal("the output was not read")
	}
	o.Set(object(10, 2, 4, dnp3test.Flags(0x81)))
	b.Want(1, true)
}

func TestLooks(t *testing.T) {
	ref, err := dnp3.ParsePointRef("10/4:pulse")
	if err != nil {
		t.Fatal(err)
	}
	p := &protocol{conf: dnp3.GatewayConfig{PulseMs: 60000}}
	if looks := p.looksAt(&point{ref: ref}); time.Until(looks[len(looks)-1].at) < time.Minute {
		t.Errorf("nobody looks at the end of the pulse: %v", looks)
	}
	var w wants
	for i := range uint16(maxLooks + 5) {
		one := dnp3.One(dnp3.BinaryOutput, i)
		w.looks = append(w.looks, look{one, time.Now()}, look{one, time.Now()}, look{one, time.Now().Add(time.Hour)})
	}
	var a agenda
	a.add(&w)
	for _, want := range []int{maxLooks, 5, 0} {
		if n := len(a.look()); n != want {
			t.Errorf("%d points are read, want %d", n, want)
		}
	}
	if len(a.looks) != maxLooks+5 {
		t.Errorf("%d are left for later", len(a.looks))
	}
}

func TestLink(t *testing.T) {
	t.Parallel()
	quick := map[string]interface{}{"response_timeout_s": 1, "event_poll_s": 0}
	tag := drivertest.Tag(1, "30/0", "REAL")
	t.Run("a quiet outstation is asked whether it is there, and lost when it is not", func(t *testing.T) {
		t.Parallel()
		o := dnp3test.New(t, analog(0, 1))
		b := start(t, o, quick, tag)
		b.Want(1, 1)
		if !drivertest.Eventually(func() bool { return o.Count("link status") >= 2 }) || o.Count("connected") != 1 {
			t.Fatalf("%v", o.History())
		}
		o.Behave(func(b *dnp3test.Behavior) { b.NoLinkStatus = true })
		b.WantBad(1, 1, models.ReasonComm)
		if got := b.Problems(); !strings.Contains(got, "does not answer any more") {
			t.Error(got)
		}
	})
	t.Run("one that does not answer is asked once more, then tried again", func(t *testing.T) {
		t.Parallel()
		o := dnp3test.New(t, analog(0, 1))
		b := start(t, o, map[string]interface{}{"response_timeout_s": 1, "event_poll_s": 1}, tag)
		b.Want(1, 1)
		o.Behave(func(b *dnp3test.Behavior) { b.Silent = map[byte]bool{1: true} })
		b.WantBad(1, 1, models.ReasonComm)
		if n := o.Count("silent 1"); n != 2 {
			t.Errorf("it was asked %d times", n)
		}
		o.Behave(func(b *dnp3test.Behavior) { b.Silent = nil })
		b.Want(1, 1)
	})
	t.Run("another link address", func(t *testing.T) {
		t.Parallel()
		o := dnp3test.New(t, analog(0, 1))
		o.Behave(func(b *dnp3test.Behavior) { b.Address = 4 })
		b := start(t, o, quick, tag)
		if !drivertest.Eventually(func() bool { return strings.Contains(b.Problems(), "outstation_address is 10 and master_address 1") }) {
			t.Error(b.Problems())
		}
		o.Raw(dnp3test.Frame(0x49, 1, 4, nil)) // it asks whether we are there
		if !drivertest.Eventually(func() bool {
			o.Raw(dnp3test.Frame(0x49, 1, 4, nil))
			return strings.Contains(b.Problems(), "from link address 4, and outstation_address is 10")
		}) {
			t.Error(b.Problems())
		}
	})
	t.Run("a confirmation that is lost, and bytes that are no frame", func(t *testing.T) {
		t.Parallel()
		o := dnp3test.New(t, analog(0, 1))
		b := start(t, o, quick, tag)
		b.Want(1, 1)
		if !drivertest.Eventually(func() bool { return o.Count("enable") == 1 }) {
			t.Fatal("not enabled")
		}
		o.Behave(func(b *dnp3test.Behavior) { b.LoseConfirms = 2 })
		spoilt := dnp3test.Frame(0x44, 1, 10, []byte{0xc0, 1, 2, 3})
		spoilt[12]++
		o.Raw(append([]byte{0x05, 0, 0x64}, spoilt...))
		o.Raw(dnp3test.Frame(0x44, 1, 10, []byte{0xc0, 0xc0}))                   // half a response
		o.Raw(dnp3test.Frame(0x44, 1, 10, []byte{0xc0, 0xc7, 129, 0, 0, 30, 5})) // one that was not asked for
		o.Raw(dnp3test.Frame(0x49, 1, 10, nil))
		o.Happen(object(32, 5, 0, dnp3test.Float(online, 2)))
		if !drivertest.Eventually(func() bool { return o.Waiting() == 0 && o.Count("master there") == 1 }) {
			t.Fatalf("%d events wait, %v", o.Waiting(), o.History())
		}
		o.Happen(object(32, 5, 0, dnp3test.Float(online, 3)))
		b.Want(1, 3)
		if n := len(b.Samples(1)); n != 3 || o.Count("connected") != 1 {
			t.Errorf("%d samples, %d connections", n, o.Count("connected"))
		}
	})
	t.Run("an answer that comes after its time", func(t *testing.T) {
		t.Parallel()
		o := dnp3test.New(t, analog(0, 1))
		b := start(t, o, map[string]interface{}{"response_timeout_s": 1, "event_poll_s": 1, "unsolicited": false}, tag)
		b.Want(1, 1)
		o.Behave(func(b *dnp3test.Behavior) { b.Late = true })
		o.Happen(object(32, 5, 0, dnp3test.Float(online, 2)))
		b.WantBad(1, 1, models.ReasonComm)
		if o.Waiting() != 1 {
			t.Error("an event that was not taken was confirmed")
		}
		o.Behave(func(b *dnp3test.Behavior) { b.Late = false })
		if !drivertest.Eventually(func() bool { return o.Waiting() == 0 }) {
			t.Error("the event was never read")
		}
	})
	t.Run("one that cannot send its events by itself is asked for them", func(t *testing.T) {
		t.Parallel()
		o := dnp3test.New(t, analog(0, 1))
		o.Behave(func(b *dnp3test.Behavior) { b.NoUnsolicited = true })
		b := start(t, o, quick, tag)
		b.Want(1, 1)
		o.Happen(object(32, 5, 0, dnp3test.Float(online, 2)))
		b.Want(1, 2)
	})
}

// The search for the points of the outstation reads the ones nobody has a tag
// for, and the ones that are not in class 0.
func TestDiscovery(t *testing.T) {
	t.Parallel()
	o := dnp3test.New(t, analog(0, 1), object(1, 2, 3, dnp3test.Flags(0x81)), object(21, 1, 0, dnp3test.Int32(online, 5)))
	o.Behave(func(b *dnp3test.Behavior) { b.Outside = map[int]bool{21: true} })
	var p *protocol
	b := drivertest.Start(t, "DNP3", func(r *fielddriver.Runtime) fielddriver.Protocol {
		p = newProtocol(r).(*protocol)
		return p
	}, map[string]interface{}{"host": "127.0.0.1", "port": o.Port()}, drivertest.Tag(1, "30/0", "REAL"))
	b.Want(1, 1)
	db := dbtest.Open(t)
	var id int
	if err := db.QueryRowContext(t.Context(), `WITH o AS (INSERT INTO organizations (name) VALUES ('Org') RETURNING id),
		s AS (INSERT INTO sites (org_id, name) SELECT id, 'Site' FROM o RETURNING id),
		a AS (INSERT INTO areas (site_id, name) SELECT id, 'Area' FROM s RETURNING id)
		INSERT INTO gateways (area_id, name, driver_type, connection_config) SELECT id, 'RTU', 'DNP3', '{}' FROM a RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	p.monitor = telecontrol.NewMonitor(dbtest.AsDriver(t, db), id, "DNP3", func() int64 { return 0 })
	p.mu.Unlock()
	p.discover()
	var points []telecontrol.Point
	if !drivertest.Eventually(func() bool {
		var err error
		points, err = telecontrol.LoadPoints(t.Context(), db, id)
		return err == nil && len(points) == 3
	}) {
		t.Fatalf("%+v", points)
	}
	var got []string
	for _, p := range points {
		got = append(got, fmt.Sprintf("%s %s %s %s %v", p.Address, p.Kind, p.TypeName, p.DataType, p.Value))
	}
	slices.Sort(got)
	if want := "1/3 bi g1v2 BOOL 1, 21/0 frozen_counter g21v1 UDINT 5, 30/0 ai g30v5 REAL 1"; strings.Join(got, ", ") != want {
		t.Errorf("the points are %q", got)
	}
	o.Down()
	b.WantState("error")
	p.discover()
	if !drivertest.Eventually(func() bool {
		l, _, err := telecontrol.LoadLink(t.Context(), db, id)
		return err == nil && l.Discovery == "error" && strings.Contains(l.DiscoveryEr, "not connected")
	}) {
		t.Error("a search without a connection does not say so")
	}
}

// The outstation of dnp3py, which shares nothing with this driver. It runs where
// OPENEDGE_BACNET_PYTHON names a Python that has it.
func TestAgainstDnp3py(t *testing.T) {
	t.Parallel()
	py := os.Getenv("OPENEDGE_BACNET_PYTHON")
	if py == "" || exec.CommandContext(t.Context(), py, "-I", "-c", "import dnp3.outstation").Run() != nil {
		t.Skip("OPENEDGE_BACNET_PYTHON does not name a Python with dnp3py")
	}
	port, control := freePort(t), freePort(t)
	cmd := exec.CommandContext(t.Context(), py, "-I", "../../test/acceptance/dnp3sim.py", "--port", strconv.Itoa(port), "--control", strconv.Itoa(control))
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	ask := func(path string, out interface{}) {
		t.Helper()
		var res *http.Response
		if !drivertest.Eventually(func() bool {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d%s", control, path), http.NoBody)
			if err == nil {
				res, err = http.DefaultClient.Do(req)
			}
			return err == nil
		}) {
			t.Fatal("the simulator does not answer")
		}
		defer func() { _ = res.Body.Close() }()
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
	var state struct {
		AO, BO   map[string]interface{}
		Commands []struct{ Kind string }
	}
	ask("/state", &state)

	b := drivertest.Start(t, "DNP3", newProtocol, map[string]interface{}{"host": "127.0.0.1", "port": port, "writes_enabled": true, "event_poll_s": 0, "integrity_interval_s": 0, "response_timeout_s": 1},
		drivertest.Tag(1, "1/0", "BOOL"), drivertest.Tag(2, "1/1>12/0", "BOOL"), drivertest.Tag(3, "10/0", "BOOL"), drivertest.Tag(4, "30/0", "REAL"),
		drivertest.Tag(5, "30/1", "DINT"), drivertest.Tag(6, "30/2", "REAL"), drivertest.Tag(7, "20/0", "UDINT"), drivertest.Tag(8, "40/0", "REAL"),
		drivertest.Tag(9, "30/7", "REAL"), drivertest.Tag(10, "12/3", "BOOL"))
	for tag, v := range map[int]interface{}{1: true, 2: false, 3: true, 4: 425, 5: 38, 7: 100000, 8: 0} {
		b.Want(tag, v)
	}
	b.WantBad(6, nil, models.ReasonComm)
	b.WantBad(9, nil, models.ReasonConfig)
	at := time.Now()
	var sent map[string]interface{}
	if !drivertest.Eventually(func() bool { // once its clock is set and it may send events by itself
		at = time.Now()
		ask(fmt.Sprintf("/event?kind=counter&index=0&value=%d&ts=%d", 100250+at.UnixMilli()%1000, at.UnixMilli()), &sent)
		time.Sleep(500 * time.Millisecond)
		v, _ := b.Last(7)
		return v.SourceUs == at.UnixMilli()*1000 && v.Timestamp == at.UnixMilli()
	}) {
		v, _ := b.Last(7)
		t.Errorf("the event is %+v; want %d", v, at.UnixMilli())
	}
	ask("/event?kind=ai&index=0&value=512", &sent)
	b.Want(4, 512)
	for _, c := range []struct {
		tag         int
		value, back interface{}
	}{{3, false, false}, {8, 37.5, 37}} { // it sends the state of its analog outputs in whole numbers
		if r := b.Write(c.tag, c.value); !r.Success || r.Message != "selected and operated, status SUCCESS" {
			t.Errorf("tag %d: %+v", c.tag, r)
		}
		b.Want(c.tag, c.back)
	}
	b.Want(1, false) // the relay moves the breaker
	ask("/state", &state)
	if state.BO["0"] != false || state.AO["0"] != 37.5 || len(state.Commands) != 4 {
		t.Errorf("the outstation has %+v", state)
	}
	if r := b.Write(10, true); r.Success || !strings.Contains(r.Message, "NOT_SUPPORTED") {
		t.Errorf("an output that is not there: %+v", r)
	}
	// Nothing happens for a while: the link is tested, and stays.
	time.Sleep(8 * time.Second)
	b.WantState("online")
	ask("/event?kind=ai&index=0&value=513", &sent)
	b.Want(4, 513)
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port
}
