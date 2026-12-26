package opcua_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/opcua"
	"github.com/ralph/industrial-edge-middleware/internal/opcua/opcuasim"
)

func connect(t *testing.T, s *opcuasim.Server, set ...func(*opcua.Config)) *opcua.Client {
	t.Helper()
	cfg := opcua.Config{Endpoint: s.Endpoint(), Timeout: 2 * time.Second}
	for _, f := range set {
		f(&cfg)
	}
	c, err := opcua.Connect(t.Context(), &cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

// read reads addresses, each as in the simulator's namespace.
func read(t *testing.T, c *opcua.Client, names ...string) []opcua.Value {
	t.Helper()
	v, err := c.Read(t.Context(), resolve(t, c, names...), 0)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func resolve(t *testing.T, c *opcua.Client, names ...string) []opcua.Point {
	t.Helper()
	addresses := make([]opcua.Address, len(names))
	for i, n := range names {
		a, err := opcua.ParseAddress("nsu=http://openedge.test/plc;s=" + n)
		if err != nil {
			t.Fatal(err)
		}
		addresses[i] = a
	}
	points, err := c.Resolve(t.Context(), addresses)
	if err != nil {
		t.Fatal(err)
	}
	return points
}

func TestRead(t *testing.T) {
	c := connect(t, opcuasim.Start(t))
	for _, x := range []struct {
		name string
		want interface{}
	}{
		{"Bool", true}, {"SByte", int8(-5)}, {"Byte", uint8(200)}, {"Int16", int16(-1234)}, {"UInt16", uint16(65000)},
		{"Int32", int32(-100000)}, {"UInt32", uint32(4000000000)}, {"Int64", int64(-9007199254740993)},
		{"UInt64", uint64(18446744073709551615)}, {"Float", float32(21.5)}, {"Double", 0.1}, {"String", "ciao"},
		{"LocalizedText", "Marcia"}, {"DateTime", "2026-01-02T03:04:05Z"}, {"Guid", "09087E75-8E5E-499B-954F-F2A9603DB28A"},
		{"ByteString", "01ab"}, {"Enum", int32(0)}, {"Array[0]", int16(10)}, {"Array[2]", int16(30)}, {"Bytes[1]", uint8(2)},
		// The first is a node of its own, the others elements of the array.
		{`"DB1"."Levels"[1]`, float32(22)}, {`"DB1"."Levels"[0]`, float32(1)}, {`"DB1"."Levels"[2]`, float32(3)},
	} {
		if v := read(t, c, x.name)[0]; v.Err != nil || v.Quality != models.QualityGood || v.Value != x.want {
			t.Errorf("%s: %v (%T) %v, want %v (%T)", x.name, v.Value, v.Value, v.Err, x.want, x.want)
		}
	}
	for name, why := range map[string]string{
		"Array":       "array of 3 elements: write the one to read after its address, as ns=2;s=Array[0]",
		"Array[3]":    "BadIndexRangeNoData",
		"Speed[0]":    "", // the server's own words
		"Matrix":      "array",
		"Matrix[0]":   "",
		"Range":       "structure",
		"NoSuchNode":  "BadNodeIdUnknown",
		"NotReadable": "BadNotReadable",
	} {
		if v := read(t, c, name)[0]; v.Err == nil || !v.Refused || !strings.Contains(v.Err.Error(), why) {
			t.Errorf("%s: %v %v, want an error with %q", name, v.Value, v.Err, why)
		}
	}
	a, _ := opcua.ParseAddress("nsu=http://nobody.has/this;s=Speed")
	points, err := c.Resolve(t.Context(), []opcua.Address{a})
	if err != nil {
		t.Fatal(err)
	}
	if v, err := c.Read(t.Context(), points, 0); err != nil || v[0].Err == nil || !strings.Contains(v[0].Err.Error(), "no namespace http://nobody.has/this") {
		t.Errorf("an unknown namespace: %+v %v", v, err)
	}
	if info, err := c.BuildInfo(t.Context()); err != nil || info["ManufacturerName"] != "Test & Sons" || info["SoftwareVersion"] != "1.2.3" {
		t.Errorf("BuildInfo: %v %v", info, err)
	}
}

// Points that cannot be decoded, and servers that do little at a time.
func TestReadManyAtOnce(t *testing.T) {
	s := opcuasim.Start(t)
	names := []string{"Huge"}
	for i := range 40 {
		names = append(names, fmt.Sprintf("N%d", i))
	}
	check := func(c *opcua.Client, requests float64) {
		t.Helper()
		points := resolve(t, c, names...)
		before := s.Do("counters").(float64)
		values, err := c.Read(t.Context(), points[1:], 0)
		if err != nil {
			t.Fatal(err)
		}
		if n := s.Do("counters").(float64) - before; n > requests {
			t.Errorf("40 points took %v requests, want at most %v", n, requests)
		}
		for i, v := range values {
			if v.Value != int32(i) { //nolint:gosec // 40 of them
				t.Errorf("point %d: %v %v", i, v.Value, v.Err)
			}
		}
	}
	check(connect(t, s), 1)

	// More elements than the library decodes: they cost the others nothing.
	c := connect(t, s)
	values := read(t, c, names...)
	if values[0].Err == nil || !values[0].Refused {
		t.Errorf("the array of 70000: %v", values[0].Err)
	}
	for i, v := range values[1:] {
		if v.Value != int32(i) { //nolint:gosec // 40 of them
			t.Errorf("beside an array too long, point %d: %v %v", i, v.Value, v.Err)
		}
	}

	s.Do("limit", "MaxNodesPerRead", 10)
	s.Do("enforce", 10)
	check(connect(t, s), 4)
	// A server that says one thing and does another.
	s.Do("enforce", 6)
	c = connect(t, s)
	check(c, 9)
	check(c, 8) // it is not asked for ten again
}

func TestStatusCodes(t *testing.T) {
	s := opcuasim.Start(t)
	c := connect(t, s)
	for _, x := range []struct {
		code    string
		quality int
		reason  string
	}{
		{"BadSensorFailure", 2, models.ReasonSensor}, {"BadNoCommunication", 2, models.ReasonComm}, {"BadNotConnected", 2, models.ReasonComm},
		{"BadWaitingForInitialData", 2, models.ReasonNoData}, {"BadDeviceFailure", 2, models.ReasonDevice}, {"BadOutOfService", 2, models.ReasonDevice},
		{"BadConfigurationError", 2, models.ReasonConfig}, {"UncertainLastUsableValue", 1, models.ReasonComm},
		{"UncertainEngineeringUnitsExceeded", 1, models.ReasonRange}, {"UncertainSensorNotAccurate", 1, models.ReasonSensor},
		{"UncertainSubstituteValue", 1, models.ReasonDevice}, {"GoodLocalOverride", 0, ""}, {"Good", 0, ""},
	} {
		s.Do("status", "Level", x.code)
		v := read(t, c, "Level")[0]
		if v.Quality != x.quality || v.Reason != x.reason || v.Refused || (x.quality == 2) != (v.Err != nil) || (x.quality < 2) != (v.Value == 1.5) {
			t.Errorf("%s: %+v, want quality %d %q", x.code, v, x.quality, x.reason)
		}
		if v.Err != nil && !strings.HasPrefix(v.Err.Error(), x.code) {
			t.Errorf("%s: the message is %q", x.code, v.Err)
		}
	}
	s.Do("set", "Level", 2.5, 1700000000)
	if v := read(t, c, "Level")[0]; v.SourceUs != 1700000000e6 {
		t.Errorf("the source's time is %d", v.SourceUs)
	}
}

func TestWrite(t *testing.T) {
	s := opcuasim.Start(t)
	c := connect(t, s)
	at := func(name string) opcua.Point { return resolve(t, c, name)[0] }
	for _, x := range []struct {
		name  string
		value interface{}
		holds interface{} // on the server, after JSON
	}{
		{"Bool", false, false}, {"SByte", int64(-128), -128.0}, {"Byte", int64(255), 255.0}, {"Int16", int64(-32768), -32768.0},
		{"UInt16", int64(65535), 65535.0}, {"Int32", 7.0, 7.0}, {"UInt32", int64(4294967295), 4294967295.0}, {"Int64", int64(-5), -5.0},
		{"UInt64", uint64(5), 5.0}, {"Float", 1.5, 1.5}, {"Double", 0.3, 0.3}, {"String", "così", "così"},
		{"LocalizedText", "Ferma", ""}, {"DateTime", "2026-05-06T07:08:09.5Z", "2026-05-06 07:08:09.500000+00:00"},
		{"Guid", "00000000-0000-0000-0000-0000000000ff", "00000000-0000-0000-0000-0000000000ff"}, {"ByteString", "ff00", ""},
		{"Enum", int64(3), 3.0}, {"Bool", int64(1), true},
	} {
		back, err := c.Write(t.Context(), at(x.name), x.value)
		if err != nil || back.Err != nil || back.Value != x.value {
			t.Errorf("writing %v to %s: %+v %v", x.value, x.name, back, err)
		}
		if got := s.Do("get", x.name); x.holds != "" && got != x.holds {
			t.Errorf("%s holds %v (%T), want %v", x.name, got, got, x.holds)
		}
	}

	// One element, and the others stay.
	if back, err := c.Write(t.Context(), at("Array[1]"), int64(99)); err != nil || back.Value != int64(99) {
		t.Errorf("an element: %+v %v", back, err)
	}
	if got := s.Do("get", "Array"); !reflect.DeepEqual(got, []interface{}{10.0, 99.0, 30.0}) {
		t.Errorf("the array is %v", got)
	}

	for _, x := range []struct {
		name  string
		value interface{}
		why   string
	}{
		{"SByte", int64(128), "does not fit"}, {"Byte", int64(-1), "does not fit"}, {"UInt16", int64(65536), "does not fit"},
		{"Int32", 1.5, "whole numbers"}, {"Float", 1e300, "does not fit"}, {"Bool", int64(2), "neither true nor false"},
		{"DateTime", "ieri", "2026-01-31T08:30:00Z"}, {"Guid", "x", "Guid"}, {"ByteString", "xyz", "hexadecimal"},
		{"Range", 1.0, "structure"}, {"Array", int64(1), "array of 3 elements"}, {"Speed[1]", int64(1), ""},
		{"ReadOnly", int64(1), "BadNotWritable"}, {"NoSuchNode", int64(1), "BadNodeIdUnknown"},
	} {
		if back, err := c.Write(t.Context(), at(x.name), x.value); err == nil || !strings.Contains(err.Error(), x.why) {
			t.Errorf("writing %v to %s: %+v %v, want an error with %q", x.value, x.name, back, err, x.why)
		}
	}
	if got := s.Do("get", "ReadOnly"); got != 5.0 {
		t.Errorf("a read-only node is %v", got)
	}

	// A device that keeps the value within its limits.
	if back, err := c.Write(t.Context(), at("Clamped"), int64(500)); err != nil || back.Value != int32(100) {
		t.Errorf("a clamped value: %+v %v", back, err)
	}
	if c.Err() != nil {
		t.Errorf("a refusal ended the session: %v", c.Err())
	}
}

func TestBrowse(t *testing.T) {
	s := opcuasim.Start(t)
	c := connect(t, s)
	root, err := c.Browse(t.Context(), "i=84")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, n := range root {
		names = append(names, n.BrowseName)
	}
	if got := strings.Join(names, ","); got != "Objects,Types,Views" {
		t.Errorf("under the root: %s", got)
	}

	// A folder larger than what a server gives in one answer.
	many, err := c.Browse(t.Context(), "nsu=http://openedge.test/plc;s=Many")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, n := range many {
		seen[n.NodeID] = true
	}
	if len(many) != 2501 || len(seen) != 2501 {
		t.Errorf("%d nodes, %d different, want 2501", len(many), len(seen))
	}

	plc, err := c.Browse(t.Context(), "ns=2;s=PLC")
	if err != nil {
		t.Fatal(err)
	}
	types := map[string]string{}
	for _, n := range plc {
		types[n.BrowseName] = n.DataType
		if n.BrowseName == "PLC" {
			t.Error("a folder is under itself")
		}
		if n.BrowseName == "Many" && (n.NodeClass != "Object" || n.ChildrenCount != 100) {
			t.Errorf("the folder of many: %+v", n)
		}
	}
	for name, want := range map[string]string{"Bool": "Boolean", "Byte": "Byte", "UInt16": "UInt16", "Enum": "Int32", "Float": "Float", "Array": "Int16[3]",
		"DateTime": "DateTime", "Guid": "Guid", "Range": "Structure", "LocalizedText": "LocalizedText", "NotReadable": "Int32"} {
		if types[name] != want {
			t.Errorf("the type of %s is %q, want %q", name, types[name], want)
		}
	}
	if _, err := c.Browse(t.Context(), "ns=2;s=Nothing"); err == nil || !strings.Contains(err.Error(), "BadNodeIdUnknown") {
		t.Errorf("a folder that is not there: %v", err)
	}
}

// watched are the values a subscription brought, by handle.
type watched struct {
	sync.Mutex
	values map[int][]opcua.Value
	ended  error
}

func (w *watched) take(h int, v opcua.Value) {
	w.Lock()
	defer w.Unlock()
	w.values[h] = append(w.values[h], v)
}

func (w *watched) end(err error) {
	w.Lock()
	defer w.Unlock()
	w.ended = err
}

func (w *watched) last(h int) interface{} {
	w.Lock()
	defer w.Unlock()
	if l := w.values[h]; len(l) > 0 {
		return l[len(l)-1].Value
	}
	return nil
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not within 15 s: %s", what)
		}
	}
}

func subscribe(t *testing.T, c *opcua.Client, names ...string) *watched {
	t.Helper()
	w := &watched{values: map[int][]opcua.Value{}}
	s, err := c.Subscribe(t.Context(), 100*time.Millisecond, w.take, w.end)
	if err != nil {
		t.Fatal(err)
	}
	handles := make([]int, len(names))
	for i := range names {
		handles[i] = i
	}
	refused, err := s.Monitor(t.Context(), handles, resolve(t, c, names...))
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range refused {
		if want := names[i] == "Refused"; (r != nil) != want {
			t.Errorf("%s: %v", names[i], r)
		}
	}
	return w
}

func TestSubscription(t *testing.T) {
	s := opcuasim.Start(t)
	s.Do("add", "Refused", 1)
	s.Do("refuse_to_monitor", "Refused")
	c := connect(t, s)
	// More than one request, more than one notification, and an element of an
	// array, which asyncua gives with the whole array.
	names := []string{"Speed", "Refused", "Array[1]"}
	for i := range 2400 {
		names = append(names, fmt.Sprintf("N%d", i))
	}
	w := subscribe(t, c, names...)
	eventually(t, "the first values", func() bool { return w.last(2402) == int32(2399) && w.last(2) == int16(20) })
	for i := 1; i <= 20; i++ {
		s.Do("set", "Speed", i)
		eventually(t, "a change", func() bool { return w.last(0) == int32(i) }) //nolint:gosec // twenty
	}
	s.Do("status", "Speed", "BadSensorFailure")
	eventually(t, "a bad status", func() bool {
		w.Lock()
		defer w.Unlock()
		l := w.values[0]
		return l[len(l)-1].Reason == models.ReasonSensor
	})

	// It says nothing for longer than the sign of life, and nothing is wrong.
	time.Sleep(5 * time.Second)
	if w.ended != nil || c.Err() != nil {
		t.Fatalf("a quiet subscription ended: %v %v", w.ended, c.Err())
	}
	c.Unsubscribe(t.Context())
	if n := s.Do("subscriptions").([]interface{}); len(n) != 0 {
		t.Errorf("the server still has %v", n)
	}
	again := subscribe(t, c, "Speed")
	eventually(t, "a subscription after the others", func() bool { again.Lock(); defer again.Unlock(); return len(again.values[0]) > 0 })
}

func TestSubscriptionThatEnds(t *testing.T) {
	for _, how := range []string{"silence", "drop_subscriptions", "end_subscriptions"} {
		t.Run(how, func(t *testing.T) {
			s := opcuasim.Start(t)
			c := connect(t, s)
			w := subscribe(t, c, "Speed")
			eventually(t, "the first value", func() bool { return w.last(0) != nil })
			if how == "silence" {
				s.Do(how, true)
			} else {
				s.Do(how)
			}
			eventually(t, "the end", func() bool { w.Lock(); defer w.Unlock(); return w.ended != nil })
			t.Log(w.ended)
			if c.Err() != nil {
				t.Errorf("the session ended with it: %v", c.Err())
			}
		})
	}
}

// The security token is renewed while a request for notifications waits at the
// server.
func TestTokenRenewal(t *testing.T) {
	s := opcuasim.Start(t, "--lifetime", "3000")
	c := connect(t, s)
	w := subscribe(t, c, "Speed")
	for i := 1; i <= 30; i++ {
		s.Do("set", "Speed", i)
		eventually(t, "a change", func() bool { return w.last(0) == int32(i) }) //nolint:gosec // thirty
		time.Sleep(300 * time.Millisecond)
	}
	if c.Err() != nil {
		t.Error(c.Err())
	}
}

func TestSessionLost(t *testing.T) {
	s := opcuasim.Start(t)
	c := connect(t, s)
	s.Stop()
	select {
	case <-c.Lost():
	case <-time.After(5 * time.Second):
		t.Fatal("the end of the server was not noticed")
	}
	if _, err := c.Read(context.Background(), make([]opcua.Point, 0), 0); err != nil {
		t.Errorf("nothing to read, and %v", err)
	}
	if err := c.Ping(context.Background()); err == nil || errors.Is(err, opcua.ErrClosed) {
		t.Errorf("a request on a lost session: %v", err)
	}
}

func TestSecurity(t *testing.T) {
	dir := t.TempDir()
	save := func(name string, pem []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, pem, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	identity := func(uri string) *opcua.Identity {
		id, err := opcua.GenerateIdentity(uri, []string{"127.0.0.1", "localhost"})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	server, client := identity("urn:test"), identity(opcua.ApplicationURI("test"))
	s := opcuasim.Start(t, "--cert", save("server.pem", server.CertPEM()), "--key", save("server-key.pem", server.KeyPEM()), "--no-anonymous")
	secured := func(mode, policy string) func(*opcua.Config) {
		return func(c *opcua.Config) {
			c.SecurityMode, c.SecurityPolicy, c.AuthMode, c.Username, c.Password = mode, policy, "Username", "operator", " secret "
			c.Identity, c.ApplicationURI = client, opcua.ApplicationURI("test")
		}
	}
	t.Run("a certificate of the settings", func(t *testing.T) {
		c := connect(t, s, func(c *opcua.Config) {
			secured("SignAndEncrypt", "Auto")(c)
			c.Identity, c.ApplicationURI = nil, ""
			c.Cert, c.Key = string(client.CertPEM()), string(client.KeyPEM())
		})
		if v := read(t, c, "Speed")[0]; v.Err != nil {
			t.Error(v.Err)
		}
	})
	for _, x := range [][2]string{{"None", "Auto"}, {"Sign", "Basic256Sha256"}, {"SignAndEncrypt", "Basic256Sha256"},
		{"SignAndEncrypt", "Aes128_Sha256_RsaOaep"}, {"SignAndEncrypt", "Aes256_Sha256_RsaPss"}, {"Auto", "Auto"}} {
		t.Run(x[0]+" "+x[1], func(t *testing.T) {
			c := connect(t, s, secured(x[0], x[1]))
			if v := read(t, c, "Speed")[0]; v.Err != nil {
				t.Error(v.Err)
			}
			if back, err := c.Write(t.Context(), resolve(t, c, "Speed")[0], int64(4)); err != nil || back.Err != nil {
				t.Error(back, err)
			}
		})
	}
	refused := func(why string, set func(*opcua.Config)) {
		t.Helper()
		cfg := opcua.Config{Endpoint: s.Endpoint(), Timeout: 2 * time.Second}
		set(&cfg)
		if c, err := opcua.Connect(t.Context(), &cfg); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%v, want an error with %q", err, why)
			if err == nil {
				c.Close()
			}
		}
	}
	refused("refuses the user \"operator\"", func(c *opcua.Config) { secured("Sign", "Auto")(c); c.Password = "secret" })
	refused("anonymous", func(c *opcua.Config) { c.AuthMode = "Anonymous" })
}
