package main

import (
	"bytes"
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
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver/drivertest"
	"github.com/ralph/industrial-edge-middleware/internal/iec104/iec104test"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/telecontrol"
)

func change(ioa int, element []byte) iec104test.Object {
	return iec104test.Object{IOA: ioa, Element: element}
}

func has(typ, ca, ioa int, element []byte) iec104test.Point {
	return iec104test.Point{Type: typ, CA: ca, Object: change(ioa, element)}
}

func connection(s *iec104test.Station, set map[string]interface{}) map[string]interface{} {
	c := map[string]interface{}{"host": "127.0.0.1", "port": s.Port(0)}
	for k, v := range set {
		c[k] = v
	}
	return c
}

func start(t *testing.T, s *iec104test.Station, set map[string]interface{}, tags ...models.Tag) *drivertest.Bench {
	t.Helper()
	return drivertest.Start(t, "IEC_104", newProtocol, connection(s, set), tags...)
}

// plant is a station with a point of each type.
func plant() []iec104test.Point {
	then := time.Now().Add(-time.Hour)
	return []iec104test.Point{
		has(1, 1, 1001, []byte{1}),
		has(31, 1, 1002, iec104test.At([]byte{2}, then, false)),
		has(3, 1, 1003, []byte{3}),
		has(5, 1, 1004, []byte{0x7d, 0}), // -3
		has(7, 1, 1005, []byte{0xef, 0xbe, 0xad, 0xde, 0}),
		has(9, 1, 2001, iec104test.Scaled(-0x4000, 0)),
		has(11, 1, 2002, iec104test.Scaled(-1234, 0)),
		has(36, 1, 2003, iec104test.At(iec104test.Float(230.4, 0), then, false)),
		has(21, 1, 2004, []byte{0, 0x40}),
		has(15, 1, 3001, iec104test.Counter(123456789, 3)),
		has(1, 2, 1001, []byte{0}),
	}
}

func TestValuesOfEveryType(t *testing.T) {
	t.Parallel()
	s := iec104test.New(t, 1, plant()...)
	b := start(t, s, nil,
		drivertest.Tag(1, "1/1001:sp", "BOOL"), drivertest.Tag(2, "1/1002:dp", "BOOL"), drivertest.Tag(3, "1/1002", "INT"),
		drivertest.Tag(4, "1/1004:st", "INT"), drivertest.Tag(5, "1/1005:bo", "UDINT"), drivertest.Tag(6, "1/2001:me_na", "REAL"),
		drivertest.Tag(7, "1/2002:me_nb", "INT"), drivertest.Tag(8, "1/2003:me_nc", "REAL"), drivertest.Tag(9, "1/2004:me_na", "LREAL"),
		drivertest.Tag(10, "1/3001:it", "DINT"), drivertest.Tag(11, "2/1001", "BOOL"), drivertest.Tag(12, "1/3001", "LINT"),
		// What is wrong with a tag is said, and stops nobody else.
		drivertest.Tag(20, "1/9999:sp", "BOOL"), drivertest.Tag(21, "1/1001:me_nc", "REAL"), drivertest.Tag(22, "7/1001:sp", "BOOL"),
		drivertest.Tag(23, "1/2003", "INT"), drivertest.Tag(24, "1001", "BOOL"), drivertest.Tag(25, "1/9998:it", "DINT"),
		drivertest.Tag(26, "1/5001:sc", "BOOL"), drivertest.Tag(27, "1/1003:dp", "BOOL"))
	for tag, v := range map[int]interface{}{1: true, 2: true, 3: 2, 4: -3, 5: 0xdeadbeef, 6: -0.5, 7: -1234, 8: 230.4, 9: 0.5, 10: 123456789, 11: false, 12: 123456789} {
		b.Want(tag, v)
	}
	b.WantState("online")
	for tag, reason := range map[int]string{20: models.ReasonConfig, 21: models.ReasonConfig, 22: models.ReasonConfig, 23: models.ReasonConfig,
		24: models.ReasonConfig, 25: models.ReasonConfig, 26: models.ReasonNoData, 27: models.ReasonDevice} {
		b.WantBad(tag, nil, reason)
	}
	for _, want := range []string{"tag 20: the station answers an interrogation without 1/9999", "write 1/1001:sp", "no common address 7",
		"1/2003:me_nc is a short float: its tag is REAL or LREAL, not INT", `"1001": an address is common address/object address`, "without 1/9998",
		"indeterminate"} {
		if got := b.Problems(); !strings.Contains(got, want) {
			t.Errorf("the diagnostics do not say %q: %s", want, got)
		}
	}
	// A value the station sends when it is asked is the value of now, whatever
	// time it carries: only a change has the station's.
	if v, _ := b.Last(8); v.SourceUs != 0 || time.Since(time.UnixMilli(v.Timestamp)) > time.Minute {
		t.Errorf("an interrogated value has the time %d, %d", v.Timestamp, v.SourceUs)
	}
}

func TestQuality(t *testing.T) {
	t.Parallel()
	s := iec104test.New(t, 1, has(13, 1, 1, iec104test.Float(5, 0)), has(15, 1, 2, iec104test.Counter(7, 0)), has(3, 1, 3, []byte{1}))
	b := start(t, s, nil, drivertest.Tag(1, "1/1:me_nc", "REAL"), drivertest.Tag(2, "1/2:it", "DINT"), drivertest.Tag(3, "1/3:dp", "INT"))
	b.Want(1, 5)
	b.Want(2, 7)
	b.Want(3, 1)
	for i, c := range []struct {
		tag, typ int
		element  []byte
		value    interface{}
		quality  int
		reason   string
	}{
		{1, 13, iec104test.Float(6, 0x80), 5, 2, models.ReasonDevice}, // invalid: the last good value stays
		{1, 13, iec104test.Float(7, 0x40), 7, 1, models.ReasonStale},
		{1, 13, iec104test.Float(8, 0x20), 8, 1, models.ReasonManual},
		{1, 13, iec104test.Float(9, 0x10), 9, 1, models.ReasonStale},
		{1, 13, iec104test.Float(10, 0x01), 10, 1, models.ReasonRange},
		{1, 13, iec104test.Float(float32(math.NaN()), 0), 10, 2, models.ReasonSensor},
		{1, 13, iec104test.Float(11, 0), 11, 0, ""},
		{2, 15, iec104test.Counter(8, 0x80), 7, 2, models.ReasonDevice},
		{2, 15, iec104test.Counter(9, 0x40), 9, 1, models.ReasonDevice},
		{2, 15, iec104test.Counter(10, 0x21), 10, 1, models.ReasonRange},
		{3, 3, []byte{0}, 0, 1, models.ReasonDevice},
		{3, 3, []byte{2}, 2, 0, ""},
		{3, 3, []byte{3}, 3, 1, models.ReasonDevice},
	} {
		before := len(b.Samples(c.tag))
		s.Send(c.typ, 3, 1, change(c.tag, c.element))
		if !drivertest.Eventually(func() bool { return len(b.Samples(c.tag)) > before }) {
			t.Fatalf("change %d was not published", i)
		}
		if v, _ := b.Last(c.tag); !drivertest.Same(v.Value, c.value) || v.Quality != c.quality || v.Reason != c.reason {
			t.Errorf("change %d: %v, quality %d %q; want %v, %d %q", i, v.Value, v.Quality, v.Reason, c.value, c.quality, c.reason)
		}
	}
}

// Every change of a burst arrives, in order and with the station's time: also
// several of one point in one message, and at the same millisecond.
func TestSequenceOfEvents(t *testing.T) {
	t.Parallel()
	s := iec104test.New(t, 1, has(1, 1, 1, []byte{0}), has(1, 1, 2, []byte{0}))
	b := start(t, s, map[string]interface{}{"t2_s": 1}, drivertest.Tag(1, "1/1:sp", "BOOL"), drivertest.Tag(2, "1/2:sp", "BOOL"))
	b.Want(1, false)
	b.Want(2, false)
	begin := time.Now().Truncate(time.Millisecond).Add(100 * time.Millisecond) // the station's clock is a little ahead
	const messages, each = 40, 10
	for m := range messages {
		objects := make([]iec104test.Object, each)
		for i := range objects {
			n := m*each + i
			objects[i] = change(1, iec104test.At([]byte{byte(n+1) % 2}, begin.Add(time.Duration(n/2)*time.Millisecond), false))
		}
		s.Send(30, 3, 1, objects...)
	}
	s.Send(1, 3, 1, change(2, []byte{1}), change(2, []byte{0}), change(2, []byte{1})) // no time at all
	if !drivertest.Eventually(func() bool { return len(b.Samples(1)) == 1+messages*each && len(b.Samples(2)) == 4 }) {
		t.Fatalf("%d and %d samples were published", len(b.Samples(1)), len(b.Samples(2)))
	}
	for n, v := range b.Samples(1)[1:] {
		at := begin.Add(time.Duration(n/2) * time.Millisecond)
		if v.Value != (n%2 == 0) || v.Timestamp != at.UnixMilli() || v.SourceUs != at.UnixMicro()+int64(n%2) || v.Past {
			t.Fatalf("event %d is %+v, want the time %d", n, v, at.UnixMicro())
		}
	}
	last := int64(0)
	for n, v := range b.Samples(2)[1:] {
		if v.Value != (n%2 == 0) || v.SourceUs != 0 || v.Timestamp <= last {
			t.Errorf("event %d without a time is %+v, after %d", n, v, last)
		}
		last = v.Timestamp
	}
	if n := s.Waiting(); !drivertest.Eventually(func() bool { return s.Waiting() == 0 }) {
		t.Errorf("%d messages were never acknowledged", n)
	}
}

// A station whose clock is wrong does not stop the values.
func TestTimesThatAreNotBelieved(t *testing.T) {
	t.Parallel()
	s := iec104test.New(t, 1, has(13, 1, 1, iec104test.Float(1, 0)))
	b := start(t, s, nil, drivertest.Tag(1, "1/1:me_nc", "REAL"))
	b.Want(1, 1)
	now := time.Now()
	for i, at := range [][]byte{
		iec104test.At(iec104test.Float(2, 0), now.Add(-time.Hour), true),   // it says so itself
		iec104test.At(iec104test.Float(3, 0), now.Add(2*time.Hour), false), // local time taken for UTC
		append(iec104test.Float(4, 0), 0xff, 0xff, 99, 99, 0, 0, 0),        // no date at all
	} {
		s.Send(36, 3, 1, change(1, at))
		b.Want(1, 2+i)
		if v, _ := b.Last(1); v.SourceUs != 0 || time.Since(time.UnixMilli(v.Timestamp)) > time.Minute {
			t.Errorf("time %d was believed: %+v", i, v)
		}
	}
	// One behind: what it sends may be old, so it goes to the history, and the
	// station is asked for what it has now.
	s.Set(13, 1, 1, iec104test.Float(6, 0))
	interrogated, late := s.Count("GI 1"), now.Add(-time.Hour).Truncate(time.Millisecond)
	s.Send(36, 3, 1, change(1, iec104test.At(iec104test.Float(5, 0), late, false)))
	b.Want(1, 6)
	if s.Count("GI 1") != interrogated+1 {
		t.Errorf("%d interrogations", s.Count("GI 1")-interrogated)
	}
	all := b.Samples(1)
	if v := all[len(all)-2]; v.Value != 5.0 || !v.Past || v.SourceUs != late.UnixMicro() || v.Timestamp != late.UnixMilli() {
		t.Errorf("the late event is %+v", v)
	}
}

func TestStationLostAndBack(t *testing.T) {
	t.Parallel()
	s := iec104test.New(t, 1, has(13, 1, 1, iec104test.Float(1, 0)), has(13, 1, 2, iec104test.Float(1, 0x80)))
	b := start(t, s, nil, drivertest.Tag(1, "1/1:me_nc", "REAL"), drivertest.Tag(2, "1/2:me_nc", "REAL"), drivertest.Tag(3, "1/3:sc", "BOOL"))
	b.Want(1, 1)
	b.WantBad(2, nil, models.ReasonDevice)
	b.WantBad(3, nil, models.ReasonNoData)
	s.Down(0)
	b.WantBad(1, 1, models.ReasonComm)
	b.WantState("error")
	s.Set(13, 1, 1, iec104test.Float(2, 0))
	s.Send(36, 3, 1, change(1, iec104test.At(iec104test.Float(1.5, 0), time.Now(), false))) // while nobody listens
	s.Up(0)
	b.Want(1, 2)
	b.WantState("online")
	found := false
	for _, v := range b.Samples(1) {
		found = found || v.Value == 1.5 && v.SourceUs != 0
	}
	if !found {
		t.Error("what happened while the link was down is not in the history")
	}
	// The station restarts without dropping the connection: it says so, and is
	// asked for everything again.
	s.Set(13, 1, 1, iec104test.Float(3, 0))
	s.Send(70, 4, 1, change(0, []byte{0}))
	b.Want(1, 3)
}

func TestReconfiguration(t *testing.T) {
	t.Parallel()
	points := []iec104test.Point{has(13, 1, 1, iec104test.Float(1, 0)), has(13, 1, 2, iec104test.Float(2, 0))}
	s, other := iec104test.New(t, 1, points...), iec104test.New(t, 1, has(13, 1, 2, iec104test.Float(20, 0)))
	b := start(t, s, nil, drivertest.Tag(1, "1/1:me_nc", "REAL"))
	b.Want(1, 1)
	b.Change(func(_ *models.Gateway, tags *[]models.Tag) {
		(*tags)[0].Code = "1/2:me_nc"
		*tags = append(*tags, drivertest.Tag(2, "1/1", "REAL"))
	})
	b.Want(1, 2)
	b.Want(2, 1)
	b.Change(func(_ *models.Gateway, tags *[]models.Tag) { (*tags)[1].Code = "1/2:sp" })
	b.WantBad(2, 1, models.ReasonConfig)
	asked := s.Count("GI 1")
	b.Change(func(_ *models.Gateway, tags *[]models.Tag) { (*tags)[1].Alias = "another name" })
	if !drivertest.Eventually(func() bool { return s.Count("GI 1") > asked && strings.Contains(b.Problems(), "write 1/2:me_nc") }) {
		t.Errorf("a tag that is still wrong does not say so: %s", b.Problems())
	}
	if n := s.Count("started 0"); n != 1 {
		t.Errorf("a changed tag cost %d connections", n)
	}
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["port"] = other.Port(0) })
	b.Want(1, 20)
	if s.Count("stopped 0") != 1 {
		t.Error("data transfer was not stopped before leaving the station")
	}
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["k"] = "many" })
	b.WantBad(1, 20, models.ReasonConfig)
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { delete(g.ConnectionConfig, "k") })
	b.Want(1, 20)
}

//nolint:gocyclo // one command after the other, then the ones that are refused
func TestCommands(t *testing.T) {
	t.Parallel()
	s := iec104test.New(t, 1, has(3, 1, 1, []byte{1}), has(13, 1, 2, iec104test.Float(1, 0)))
	s.Behave(func(b *iec104test.Behavior) {
		b.Return = func(c iec104test.Command) {
			if c.Type == 46 {
				s.Reply(31, 11, 1, change(1, iec104test.At(c.Element, time.Now(), false)))
			}
		}
	})
	b := start(t, s, map[string]interface{}{"writes_enabled": true, "originator": 9, "command_timeout_s": 1},
		drivertest.Tag(1, "1/1:dp>5001", "BOOL"), drivertest.Tag(2, "1/2:me_nc", "REAL"), drivertest.Tag(3, "1/5003:sc", "BOOL"),
		drivertest.Tag(4, "1/5004:rc", "INT"), drivertest.Tag(5, "1/5005:se_nb", "INT"), drivertest.Tag(6, "1/5006:se_na", "REAL"),
		drivertest.Tag(7, "1/5007:bc", "UDINT"), drivertest.Tag(8, "1/3001:it", "DINT"), drivertest.Tag(9, "9/1:sc", "BOOL"))
	b.Want(1, false)
	b.Want(2, 1)
	const well = "selected, executed, confirmed and terminated by the station"
	if r := b.Write(1, true); !r.Success || r.Message != well {
		t.Errorf("the double command: %+v", r)
	}
	b.Want(1, true) // as the station returned it
	for tag, c := range map[int]struct {
		value   interface{}
		typ     int
		element []byte
	}{2: {12.5, 50, iec104test.Float(12.5, 0)}, 3: {true, 45, []byte{1}}, 4: {2, 47, []byte{2}}, 5: {-300, 49, iec104test.Scaled(-300, 0)},
		6: {-0.5, 48, iec104test.Scaled(-0x4000, 0)}, 7: {0xdeadbeef, 51, []byte{0xef, 0xbe, 0xad, 0xde}}} {
		before := len(s.Commands())
		if r := b.Write(tag, c.value); !r.Success {
			t.Errorf("tag %d: %+v", tag, r)
			continue
		}
		got := s.Commands()[before:]
		if tag == 7 { // a bitstring has no select
			got = append(got, got...)
		}
		if len(got) != 2 || got[1].Type != c.typ || got[1].Originator != 9 || !bytes.Equal(got[1].Element, c.element) || (tag != 7 && got[0].Element[len(c.element)-1] != c.element[len(c.element)-1]|0x80) {
			t.Errorf("tag %d sent %v, want a select and %x", tag, got, c.element)
		}
		if tag > 2 { // nobody sends it: it is what was commanded
			b.Want(tag, c.value)
		}
	}
	refused := func(tag int, value interface{}, want string) {
		t.Helper()
		if r := b.Write(tag, value); r.Success || !strings.Contains(r.Message, want) {
			t.Errorf("writing %v to tag %d: %+v, want a refusal that says %q", value, tag, r, want)
		}
	}
	refused(4, 3, "1 (off, lower) or 2 (on, higher)")
	refused(5, 40000, "INT")
	refused(6, 1, "less than 1")
	refused(8, 1, "takes no command")
	refused(9, true, "unknown common address")
	s.Behave(func(b *iec104test.Behavior) { b.FailCommand = true })
	refused(3, false, "did not carry it out")
	s.Behave(func(b *iec104test.Behavior) { b.FailCommand, b.Refuse = false, map[int]int{45: 7} })
	refused(3, false, "nothing was executed")
	s.Behave(func(b *iec104test.Behavior) { b.Refuse, b.Mute = nil, map[int]bool{45: true} })
	refused(3, false, "the station does not confirm")
	s.Behave(func(b *iec104test.Behavior) { b.Mute, b.NoTermination = nil, true })
	if r := b.Write(3, false); !r.Success || !strings.Contains(r.Message, "did not say when it ended") {
		t.Errorf("without a termination: %+v", r)
	}
	b.Want(3, false)
	s.Behave(func(b *iec104test.Behavior) { b.NoTermination, b.Direct = false, true })
	refused(3, true, "select_before_operate off")
	set := func(key string, value interface{}) {
		t.Helper()
		n := s.Count("started 0")
		b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig[key] = value })
		if !drivertest.Eventually(func() bool { return s.Count("started 0") > n }) {
			t.Fatalf("no new connection with %s", key)
		}
	}
	set("select_before_operate", false)
	if r := b.Write(3, true); !r.Success || r.Message != "executed, confirmed and terminated by the station" {
		t.Errorf("a direct command: %+v", r)
	}
	set("writes_enabled", false)
	refused(3, true, "writes_enabled")
	n := len(s.Commands())
	s.Down(0)
	b.WantState("error")
	refused(3, true, "")
	if len(s.Commands()) != n {
		t.Error("a refused command was sent")
	}
}

// What a command is told is what the station said of that command, not of one
// before it, and as far as it said it.
func TestCommandsThatOverlap(t *testing.T) {
	t.Parallel()
	const confirmed, ended, negative = 7, 10, 0x40
	on, off := change(5001, []byte{1}), change(5001, []byte{0})
	s := iec104test.New(t, 1, has(1, 1, 1, []byte{0}))
	s.Behave(func(b *iec104test.Behavior) { b.Mute = map[int]bool{45: true} })
	b := start(t, s, map[string]interface{}{"writes_enabled": true, "select_before_operate": false, "w": 1}, drivertest.Tag(1, "1/5001:sc", "BOOL"))
	b.WantState("online")
	write := func(answers func()) models.WriteResult {
		t.Helper()
		n, result := len(s.Commands()), make(chan models.WriteResult, 1)
		go func() { result <- b.Write(1, false) }()
		if !drivertest.Eventually(func() bool { return len(s.Commands()) == n+1 }) {
			t.Fatal("the command was not sent")
		}
		answers()
		return <-result
	}
	// The answers to the one that switched it on come now, late.
	if r := write(func() {
		s.Send(45, confirmed, 1, on)
		s.Send(45, ended, 1, on)
		s.Send(45, confirmed|negative, 1, off)
	}); r.Success || !strings.Contains(r.Message, "negative confirmation") {
		t.Errorf("a command that was refused: %+v", r)
	}
	if r := write(func() {
		s.Send(45, confirmed, 1, off)
		s.Send(45, ended, 1, on)
		s.Send(45, ended|negative, 1, off)
	}); r.Success || !strings.Contains(r.Message, "did not carry it out") {
		t.Errorf("a command that was not carried out: %+v", r)
	}
	if r := write(func() {
		s.Send(45, confirmed, 1, off)
		if !drivertest.Eventually(func() bool { return s.Waiting() == 0 }) {
			t.Error("the confirmation was not taken")
		}
		s.Down(0)
	}); !r.Success || r.Message != "executed and confirmed by the station; the connection was lost before it said that it ended" {
		t.Errorf("a command that was confirmed before the connection was lost: %+v", r)
	}
}

// The two addresses of a redundancy group: both connected, one in use, and
// nothing lost or turned bad when it goes to the other.
func TestRedundancyGroup(t *testing.T) {
	t.Parallel()
	s := iec104test.New(t, 2, has(1, 1, 1, []byte{0}))
	b := start(t, s, map[string]interface{}{"backup_host": "127.0.0.1", "backup_port": s.Port(1), "t3_s": 1, "w": 1}, drivertest.Tag(1, "1/1:sp", "BOOL"))
	b.Want(1, false)
	if !drivertest.Eventually(func() bool { return s.Count("connected 1") > 0 && s.Count("test 1") > 1 }) {
		t.Fatal("the other connection is not open and tested")
	}
	if s.Count("started 0") != 1 || s.Count("started 1") != 0 {
		t.Fatalf("started %d and %d times", s.Count("started 0"), s.Count("started 1"))
	}
	s.Down(0)
	at := time.Now()
	for i := range 5 {
		s.Send(30, 3, 1, change(1, iec104test.At([]byte{byte(i+1) % 2}, at.Add(time.Duration(i)*time.Millisecond), false)))
	}
	s.Set(1, 1, 1, []byte{1})
	if !drivertest.Eventually(func() bool { return s.Count("started 1") == 1 && s.Waiting() == 0 }) {
		t.Fatal("data transfer did not go to the other connection")
	}
	b.Want(1, true)
	seen := map[int64]bool{}
	for _, v := range b.Samples(1) {
		if v.Quality != 0 {
			t.Errorf("the change of connection was published: %+v", v)
		}
		if v.SourceUs != 0 {
			seen[v.SourceUs] = true
		}
	}
	if len(seen) != 5 {
		t.Errorf("%d events of 5 arrived", len(seen))
	}
	s.Up(0) // it is the spare now
	if !drivertest.Eventually(func() bool { return s.Count("connected 0") == 2 }) || s.Count("started 0") != 1 {
		t.Error("the first address did not come back as the spare")
	}
	s.Down(1)
	if !drivertest.Eventually(func() bool { return s.Count("started 0") == 2 }) {
		t.Error("the first address was not used again")
	}
	s.Down(0)
	b.WantBad(1, true, models.ReasonComm)
}

// Data transfer goes to a connection that does not start it: that the other is
// open again does not hide that nothing arrives.
func TestRedundancyGroupThatDoesNotStart(t *testing.T) {
	t.Parallel()
	s := iec104test.New(t, 2, has(1, 1, 1, []byte{0}))
	// With this t1 nothing below is because a time has passed.
	b := start(t, s, map[string]interface{}{"backup_host": "127.0.0.1", "backup_port": s.Port(1), "t1_s": 200}, drivertest.Tag(1, "1/1:sp", "BOOL"))
	b.Want(1, false)
	if !drivertest.Eventually(func() bool { return s.Count("connected 1") == 1 }) {
		t.Fatal("the other connection is not open")
	}
	s.Behave(func(b *iec104test.Behavior) { b.NoStart = true })
	s.Down(0)
	s.Up(0)
	if !drivertest.Eventually(func() bool { return s.Count("connected 0") == 2 }) {
		t.Fatal("the first address did not come back")
	}
	if v, _ := b.Last(1); v.Quality != 0 {
		t.Errorf("the change of connection was published: %+v", v)
	}
	s.Down(1)
	b.WantBad(1, false, models.ReasonComm)
	b.WantState("error")
	s.Behave(func(b *iec104test.Behavior) { b.NoStart = false })
	s.Down(0)
	s.Up(0)
	b.Want(1, false)
}

// The station is told that a message arrived when the broker has its values:
// until then it keeps it, for a driver that is stopped.
func TestAcknowledgedWhenKept(t *testing.T) {
	t.Parallel()
	s := iec104test.New(t, 1, has(1, 1, 1, []byte{0}))
	b := start(t, s, map[string]interface{}{"w": 1, "writes_enabled": true}, drivertest.Tag(1, "1/1:sp", "BOOL"), drivertest.Tag(2, "1/5001:sc", "BOOL"))
	b.Want(1, false)
	if !drivertest.Eventually(func() bool { return s.Waiting() == 0 }) {
		t.Fatal("the interrogation is not acknowledged")
	}
	release := b.Hold()
	defer release()
	at := time.Now().Truncate(time.Millisecond)
	const events = 3
	for i := range events {
		s.Send(30, 3, 1, change(1, iec104test.At([]byte{byte(i+1) % 2}, at.Add(time.Duration(i)*time.Millisecond), false)))
	}
	// A command goes on meanwhile, and does not acknowledge them either.
	if r := b.Write(2, true); !r.Success {
		t.Errorf("a command while the broker does not answer: %+v", r)
	}
	if n := s.Waiting(); n < events {
		t.Errorf("%d messages wait for their acknowledgement, and the broker has none of %d", n, events)
	}
	// Nor does a new connection wait for the broker.
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["k"] = 11 })
	if !drivertest.Eventually(func() bool { return s.Count("started 0") == 2 }) {
		t.Fatal("the connection was not changed")
	}
	if n := s.Waiting(); n < events {
		t.Errorf("%d messages are left for the new connection, want %d", n, events)
	}
	release()
	if !drivertest.Eventually(func() bool { return s.Waiting() == 0 }) {
		t.Error("what the broker has is never acknowledged")
	}
	for i := range events {
		want := at.Add(time.Duration(i) * time.Millisecond).UnixMicro()
		if !slices.ContainsFunc(b.Samples(1), func(v models.TagPayload) bool { return v.SourceUs == want }) {
			t.Errorf("event %d is not published", i)
		}
	}
}

func TestTimersAndWindows(t *testing.T) {
	t.Parallel()
	quick := map[string]interface{}{"t1_s": 2, "t2_s": 1, "t3_s": 1}
	t.Run("an idle connection is tested, and lost when nobody answers", func(t *testing.T) {
		t.Parallel()
		s := iec104test.New(t, 1, has(1, 1, 1, []byte{1}))
		b := start(t, s, quick, drivertest.Tag(1, "1/1:sp", "BOOL"))
		b.Want(1, true)
		if !drivertest.Eventually(func() bool { return s.Count("test 0") >= 2 }) {
			t.Fatal("no test frame")
		}
		s.Behave(func(b *iec104test.Behavior) { b.NoTest = true })
		b.WantBad(1, true, models.ReasonComm)
		if got := b.Problems(); !strings.Contains(got, "TESTFR act within t1") {
			t.Error(got)
		}
	})
	t.Run("one that does not acknowledge is closed", func(t *testing.T) {
		t.Parallel()
		s := iec104test.New(t, 1, has(1, 1, 1, []byte{1}))
		s.Behave(func(b *iec104test.Behavior) { b.NoAck, b.Mute = true, map[int]bool{100: true, 101: true} })
		b := start(t, s, quick, drivertest.Tag(1, "1/1:sp", "BOOL"))
		if !drivertest.Eventually(func() bool { return strings.Contains(b.Problems(), "did not acknowledge") }) {
			t.Error(b.Problems())
		}
	})
	t.Run("one that does not start is closed", func(t *testing.T) {
		t.Parallel()
		s := iec104test.New(t, 1)
		s.Behave(func(b *iec104test.Behavior) { b.NoStart = true })
		b := start(t, s, quick, drivertest.Tag(1, "1/1:sp", "BOOL"))
		if !drivertest.Eventually(func() bool { return strings.Contains(b.Problems(), "STARTDT act within t1") }) {
			t.Error(b.Problems())
		}
	})
	t.Run("one that sends data before it starts is closed", func(t *testing.T) {
		t.Parallel()
		s := iec104test.New(t, 1, has(1, 1, 1, []byte{1}))
		s.Behave(func(b *iec104test.Behavior) { b.Early = true })
		b := start(t, s, quick, drivertest.Tag(1, "1/1:sp", "BOOL"))
		if !drivertest.Eventually(func() bool { return strings.Contains(b.Problems(), "sends data before it confirms") }) {
			t.Error(b.Problems())
		}
		s.Behave(func(b *iec104test.Behavior) { b.Early = false })
		b.Want(1, true)
	})
	t.Run("what arrives is acknowledged after w frames or t2", func(t *testing.T) {
		t.Parallel()
		s := iec104test.New(t, 1, has(11, 1, 1, iec104test.Scaled(0, 0)))
		s.Behave(func(b *iec104test.Behavior) { b.K = 3 }) // it stops after three
		b := start(t, s, map[string]interface{}{"t1_s": 5, "t2_s": 1, "k": 3}, drivertest.Tag(1, "1/1:me_nb", "INT"))
		b.Want(1, 0)
		for i := range 31 {
			s.Send(11, 3, 1, change(1, iec104test.Scaled(int16(i+1), 0)))
		}
		b.Want(1, 31)
		if !drivertest.Eventually(func() bool { return s.Waiting() == 0 }) {
			t.Error("the last frame is not acknowledged")
		}
		if n := len(b.Samples(1)); n != 32 {
			t.Errorf("%d samples", n)
		}
	})
}

// Interrogations when they are due, counters apart, and the station's clock.
func TestInterrogationsAndClock(t *testing.T) {
	t.Parallel()
	s := iec104test.New(t, 1, append(plant(), has(1, 3, 1, []byte{1}))...)
	s.Behave(func(b *iec104test.Behavior) { b.Refuse = map[int]int{101: 44} })
	b := start(t, s, map[string]interface{}{"clock_sync": true}, drivertest.Tag(1, "1/1001:sp", "BOOL"), drivertest.Tag(2, "2/1001:sp", "BOOL"),
		drivertest.Tag(3, "1/3001:it", "DINT"), drivertest.Tag(4, "1/1001:sp", "BOOL"))
	b.Want(1, true)
	b.Want(4, true) // two tags of one point
	b.Want(2, false)
	b.WantBad(3, nil, models.ReasonNoData) // this station does not know counter interrogations
	for what, n := range map[string]int{"GI 1": 1, "GI 2": 1, "GI 3": 0, "clock 1": 1, "clock 2": 1} {
		if s.Count(what) != n {
			t.Errorf("%s: %d times, want %d", what, s.Count(what), n)
		}
	}
	s.Send(15, 3, 1, change(3001, iec104test.Counter(55, 0))) // but sends them
	b.Want(3, 55)
	s.Raw([]byte{200, 1, 3, 0, 1, 0, 1, 0, 0, 1}) // a type of its own
	s.Raw([]byte{1, 5, 3, 0, 1, 0, 1, 0, 0, 1})   // five objects, of which one is there
	s.Send(1, 3|0x80, 1, change(1001, []byte{0})) // somebody tries the station
	s.Send(1, 3, 2, change(1001, []byte{1}))
	b.Want(2, true)
	if v, _ := b.Last(1); v.Value != true {
		t.Errorf("a test message changed the value: %+v", v)
	}
	if n := s.Count("started 0"); n != 1 {
		t.Errorf("what cannot be read cost %d connections", n-1)
	}
}

// A station that restarts while it is being interrogated has its clock set,
// however many other reasons there are to interrogate it again.
func TestRestartDuringAnInterrogation(t *testing.T) {
	t.Parallel()
	s := iec104test.New(t, 1, has(13, 1, 1, iec104test.Float(1, 0)))
	b := start(t, s, map[string]interface{}{"clock_sync": true, "command_timeout_s": 3, "t2_s": 1, "ci_interval_s": 0}, drivertest.Tag(1, "1/1:me_nc", "REAL"))
	b.Want(1, 1)
	restarted := change(0, []byte{0})
	s.Behave(func(b *iec104test.Behavior) { b.Mute = map[int]bool{100: true} })
	s.Send(70, 4, 1, restarted)
	if !drivertest.Eventually(func() bool { return s.Count("muted 100") == 1 }) || s.Count("clock 1") != 2 {
		t.Fatalf("after the first restart the clock was set %d times", s.Count("clock 1"))
	}
	late := time.Now().Add(-time.Hour)
	for i := range 20 { // each is a reason to ask for the present values
		s.Send(36, 3, 1, change(1, iec104test.At(iec104test.Float(5, 0), late.Add(time.Duration(i)*time.Second), false)))
	}
	s.Send(70, 4, 1, restarted)
	if !drivertest.Eventually(func() bool { return s.Count("clock 1") == 3 }) {
		t.Errorf("the clock was set %d times, want 3", s.Count("clock 1"))
	}
}

// The search for the points of the station interrogates it again, and keeps the
// ones nobody has a tag for.
func TestDiscovery(t *testing.T) {
	t.Parallel()
	s := iec104test.New(t, 1, has(13, 1, 1, iec104test.Float(1, 0)), has(1, 1, 7, []byte{1}), has(15, 1, 9, iec104test.Counter(5, 0)))
	var p *protocol
	b := drivertest.Start(t, "IEC_104", func(r *fielddriver.Runtime) fielddriver.Protocol {
		p = newProtocol(r).(*protocol)
		return p
	}, connection(s, map[string]interface{}{"ci_interval_s": 0}), drivertest.Tag(1, "1/1:me_nc", "REAL"))
	b.Want(1, 1)
	db := dbtest.Open(t)
	var id int
	if err := db.QueryRowContext(t.Context(), `WITH o AS (INSERT INTO organizations (name) VALUES ('Org') RETURNING id),
		s AS (INSERT INTO sites (org_id, name) SELECT id, 'Site' FROM o RETURNING id),
		a AS (INSERT INTO areas (site_id, name) SELECT id, 'Area' FROM s RETURNING id)
		INSERT INTO gateways (area_id, name, driver_type, connection_config) SELECT id, 'RTU', 'IEC_104', '{}' FROM a RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	p.monitor = telecontrol.NewMonitor(dbtest.AsDriver(t, db), id, "IEC_104", func() int64 { return 0 })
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
	s.Down(0)
	b.WantState("error")
	p.discover()
	if !drivertest.Eventually(func() bool {
		l, _, err := telecontrol.LoadLink(t.Context(), db, id)
		return err == nil && l.Discovery == "error" && strings.Contains(l.DiscoveryEr, "not connected")
	}) {
		t.Error("a search without a connection does not say so")
	}
}

// The station of lib60870 (c104), which shares nothing with this driver. It
// runs where OPENEDGE_BACNET_PYTHON names a Python that has it.
func TestAgainstLib60870(t *testing.T) {
	t.Parallel()
	py := os.Getenv("OPENEDGE_BACNET_PYTHON")
	if py == "" || exec.CommandContext(t.Context(), py, "-I", "-c", "import c104").Run() != nil {
		t.Skip("OPENEDGE_BACNET_PYTHON does not name a Python with c104")
	}
	port, control := freePort(t), freePort(t)
	cmd := exec.CommandContext(t.Context(), py, "-I", "../../test/acceptance/iec104sim.py", "--port", strconv.Itoa(port), "--control", strconv.Itoa(control))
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
		Points map[string]interface{} `json:"points"`
	}
	ask("/state", &state)

	b := drivertest.Start(t, "IEC_104", newProtocol, map[string]interface{}{"host": "127.0.0.1", "port": port, "writes_enabled": true, "clock_sync": true},
		drivertest.Tag(1, "1/1001:sp>5001", "BOOL"), drivertest.Tag(2, "1/1002:dp>5002", "BOOL"), drivertest.Tag(3, "1/2001:me_nc", "REAL"),
		drivertest.Tag(4, "1/2002:me_nb", "INT"), drivertest.Tag(5, "1/2003:me_na", "REAL"), drivertest.Tag(6, "1/2004:me_nc", "REAL"),
		drivertest.Tag(7, "1/3001:it", "DINT"), drivertest.Tag(8, "1/6101:me_nc>6001", "REAL"), drivertest.Tag(9, "1/2009:me_nc", "REAL"))
	for tag, v := range map[int]interface{}{1: true, 2: false, 3: 42.5, 4: 1234, 5: 0.5, 7: 100000, 8: 0} {
		b.Want(tag, v)
	}
	b.WantBad(6, nil, models.ReasonDevice)
	b.WantBad(9, nil, models.ReasonConfig)
	at := time.Now()
	var sent map[string]interface{}
	ask(fmt.Sprintf("/event?ioa=2001&value=55.25&ts=%d", at.UnixMilli()), &sent)
	b.Want(3, 55.25)
	if v, _ := b.Last(3); v.Timestamp != at.UnixMilli() || v.SourceUs != at.UnixMilli()*1000 {
		t.Errorf("the event is at %d, %d; want %d", v.Timestamp, v.SourceUs, at.UnixMilli())
	}
	for tag, v := range map[int]interface{}{1: false, 2: true, 8: 12.5} {
		if r := b.Write(tag, v); !r.Success || r.Message != "selected, executed, confirmed and terminated by the station" {
			t.Errorf("tag %d: %+v", tag, r)
		}
		b.Want(tag, v)
	}
	ask("/state", &state)
	if state.Points["6101"] != 12.5 || state.Points["1001"] != false {
		t.Errorf("the station has %v", state.Points)
	}
	// This station executes nothing that was not selected.
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["select_before_operate"] = false })
	if !drivertest.Eventually(func() bool { return strings.Contains(b.Write(8, 13).Message, "select_before_operate on") }) {
		t.Error("an execute without its select was accepted")
	}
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
