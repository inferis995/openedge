package main

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"

	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver/drivertest"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/opcua/opcuasim"
)

// tag is a tag on a node of the simulator, whatever number its namespace has.
func tag(id int, name, dataType string, set ...func(*models.Tag)) models.Tag {
	return drivertest.Tag(id, "nsu=http://openedge.test/plc;s="+name, dataType, set...)
}

func hourly(t *models.Tag) { ms := 3600000; t.ScanRateMs = &ms }

func start(t *testing.T, connection map[string]interface{}, tags ...models.Tag) (*drivertest.Bench, *protocol) {
	t.Helper()
	var p *protocol
	b := drivertest.Start(t, "opcua", func(r *fielddriver.Runtime) fielddriver.Protocol {
		p = &protocol{r: r}
		return p
	}, connection, tags...)
	return b, p
}

func at(s *opcuasim.Server) map[string]interface{} {
	return map[string]interface{}{"endpoint": s.Endpoint(), "security_mode": "None", "auth_mode": "Anonymous", "timeout_ms": 1000}
}

func retryAfter(t *testing.T, d time.Duration) {
	before := retryEvery
	retryEvery = d
	t.Cleanup(func() { retryEvery = before })
}

// watching waits until the server watches n nodes, in one subscription.
func watching(t *testing.T, s *opcuasim.Server, n int) {
	t.Helper()
	var subs []interface{}
	if !drivertest.Eventually(func() bool {
		subs = s.Do("subscriptions").([]interface{})
		return len(subs) == 1 && subs[0].([]interface{})[1] == float64(n)
	}) {
		t.Errorf("the subscriptions are %v, want one with %d nodes", subs, n)
	}
}

// Values of every type, and points that have none beside them.
func TestValues(t *testing.T) {
	s := opcuasim.Start(t)
	b, _ := start(t, at(s),
		tag(1, "Bool", "BOOL"), tag(2, "SByte", "INT"), tag(3, "Byte", "UINT"), tag(4, "Int16", "INT"), tag(5, "UInt16", "UINT"),
		tag(6, "Int32", "DINT"), tag(7, "UInt32", "UDINT"), tag(8, "Int64", "LINT"), tag(9, "UInt64", "ULINT"), tag(10, "Float", "REAL"),
		tag(11, "Double", "LREAL"), tag(12, "String", "STRING"), tag(13, "LocalizedText", "STRING"), tag(14, "DateTime", "STRING"),
		tag(15, "Guid", "STRING"), tag(16, "Enum", "INT"), tag(17, "Array[1]", "INT"), tag(18, `"DB1"."Levels"[1]`, "REAL"), tag(19, `"DB1"."Levels"[2]`, "REAL"),
		drivertest.Tag(20, "i=2259", "INT"), // the state of the server, 0 when it runs

		tag(31, "NoSuchNode", "INT"), tag(32, "Array", "INT"), tag(33, "Range", "REAL"), tag(34, "Matrix", "INT"), tag(35, "Array[9]", "INT"),
		tag(36, "NotReadable", "INT"), tag(37, "Huge", "INT"), drivertest.Tag(38, "Line1.Speed", "INT"), drivertest.Tag(39, "nsu=http://nobody.has/this;s=Speed", "INT"),
	)
	b.WantState("online")
	for id, want := range map[int]interface{}{1: true, 2: -5, 3: 200, 4: -1234, 5: 65000, 6: -100000, 7: uint32(4000000000), 8: int64(-9007199254740993),
		9: uint64(18446744073709551615), 10: 21.5, 11: 0.1, 12: "ciao", 13: "Marcia", 14: "2026-01-02T03:04:05Z", 15: "09087E75-8E5E-499B-954F-F2A9603DB28A",
		16: 0, 17: 20, 18: 22, 19: 3, 20: 0} {
		b.Want(id, want)
	}
	for id := 31; id <= 39; id++ {
		if id == 36 { // the server does not want to say it: nothing is wrong here
			b.WantBad(id, nil, models.ReasonDevice)
			continue
		}
		b.WantBad(id, nil, models.ReasonConfig)
	}
	for _, why := range []string{"BadNodeIdUnknown", "array of 3 elements", "structure", "BadIndexRangeNoData", "BadNotReadable",
		"is not an OPC UA node", "no namespace http://nobody.has/this"} {
		if !strings.Contains(b.Problems(), why) {
			t.Errorf("the diagnostics do not say %q: %s", why, b.Problems())
		}
	}
	watching(t, s, 20)
}

// What the server says of a value, and when it is of.
func TestQuality(t *testing.T) {
	s := opcuasim.Start(t)
	b, _ := start(t, at(s), tag(1, "Level", "REAL"), tag(2, "Speed", "INT"))
	b.Want(1, 1.5)
	s.Do("status", "Level", "BadSensorFailure")
	b.WantBad(1, 1.5, models.ReasonSensor)
	if !strings.Contains(b.Problems(), "BadSensorFailure") {
		t.Errorf("the diagnostics do not have the server's code: %s", b.Problems())
	}
	s.Do("status", "Level", "BadNoCommunication")
	b.WantBad(1, 1.5, models.ReasonComm)
	s.Do("status", "Level", "UncertainLastUsableValue")
	if !drivertest.Eventually(func() bool {
		v, _ := b.Last(1)
		return v.Quality == models.QualityUncertain && v.Reason == models.ReasonComm
	}) {
		t.Errorf("an uncertain value: %s", b.Problems())
	}
	b.Want(2, 0)
	s.Do("set", "Level", 2.5, 1700000000)
	b.Want(1, 2.5)
	if v, _ := b.Last(1); v.SourceUs != 1700000000e6 {
		t.Errorf("the time of the source is %d", v.SourceUs)
	}
}

// Nobody reads what the server watches, however often it changes, and a slow
// tag has the last value when its turn comes.
func TestSubscription(t *testing.T) {
	s := opcuasim.Start(t)
	b, _ := start(t, at(s), tag(1, "Speed", "INT"), tag(2, "Level", "REAL"), tag(3, "Bool", "BOOL"))
	watching(t, s, 3)
	before := s.Do("counters")
	for i := 1; i <= 10; i++ {
		s.Do("set", "Speed", i)
		b.Want(1, i)
	}
	if after := s.Do("counters"); after != before {
		t.Errorf("the nodes were read %v times, and then %v", before, after)
	}
}

// A node that goes and comes back, as in the download of a program, is watched
// again, once: servers have a limit on what they watch.
func TestNodeGoneAndBack(t *testing.T) {
	retryAfter(t, 200*time.Millisecond)
	s := opcuasim.Start(t)
	b, _ := start(t, at(s), tag(1, "Speed", "INT"), tag(2, "Level", "REAL"))
	watching(t, s, 2)
	for range 3 {
		s.Do("status", "Speed", "BadNodeIdUnknown")
		b.WantBad(1, 0, models.ReasonConfig)
		time.Sleep(2 * retryEvery) // it is asked for in the meantime
		s.Do("status", "Speed", "Good")
		b.Want(1, 0)
		watching(t, s, 2)
	}
	before := s.Do("counters")
	s.Do("set", "Speed", 7)
	b.Want(1, 7)
	if after := s.Do("counters"); after != before {
		t.Errorf("the nodes were read %v times, and then %v", before, after)
	}
}

// Subscriptions the server refuses, ends or forgets: the values go on.
func TestWithoutSubscription(t *testing.T) {
	changes := func(t *testing.T, s *opcuasim.Server, b *drivertest.Bench) {
		t.Helper()
		for i := 1; i <= 3; i++ {
			s.Do("set", "Speed", i)
			b.Want(1, i)
		}
	}
	t.Run("by choice", func(t *testing.T) {
		s := opcuasim.Start(t)
		c := at(s)
		c["mode"] = "poll"
		b, _ := start(t, c, tag(1, "Speed", "INT"), tag(2, "NoSuchNode", "INT"))
		changes(t, s, b)
		b.WantBad(2, nil, models.ReasonConfig)
		if n := s.Do("subscriptions").([]interface{}); len(n) != 0 {
			t.Errorf("there are subscriptions: %v", n)
		}
	})
	t.Run("refused", func(t *testing.T) {
		retryAfter(t, 2*time.Second)
		s := opcuasim.Start(t)
		s.Do("refuse_subscriptions", true)
		b, _ := start(t, at(s), tag(1, "Speed", "INT"), tag(2, "Level", "REAL"))
		changes(t, s, b)
		s.Do("refuse_subscriptions", false)
		watching(t, s, 2)
		changes(t, s, b)
	})
	t.Run("not for one node", func(t *testing.T) {
		s := opcuasim.Start(t)
		s.Do("refuse_to_monitor", "Speed")
		b, _ := start(t, at(s), tag(1, "Speed", "INT"), tag(2, "Level", "REAL"))
		watching(t, s, 1)
		changes(t, s, b)
		s.Do("set", "Level", 7.5)
		b.Want(2, 7.5)
	})
	for _, how := range []string{"silence", "drop_subscriptions", "end_subscriptions"} {
		t.Run(how, func(t *testing.T) {
			retryAfter(t, 2*time.Second)
			s := opcuasim.Start(t)
			b, p := start(t, at(s), tag(1, "Speed", "INT"))
			watching(t, s, 1)
			c, _ := p.session()
			if how == "silence" {
				s.Do(how, true)
			} else {
				s.Do(how)
			}
			changes(t, s, b)
			if how == "silence" {
				s.Do(how, false)
			}
			watching(t, s, 1)
			if now, _ := p.session(); now != c {
				t.Error("the session was opened again")
			}
			for _, v := range b.Samples(1) {
				if v.Quality != 0 {
					t.Errorf("the tag was bad: %+v", v)
				}
			}
		})
	}
}

// The server is switched off, and is not the same when it comes back.
func TestServerLostAndBack(t *testing.T) {
	s := opcuasim.Start(t)
	b, _ := start(t, at(s), tag(1, "Speed", "INT"), tag(2, "Level", "REAL", hourly), drivertest.Tag(3, "ns=2;s=Speed", "INT"))
	s.Do("set", "Speed", 5)
	s.Do("set", "Level", 9.5)
	b.Want(1, 5)
	b.Want(3, 5)
	s.Stop()
	b.WantBad(1, 5, models.ReasonComm)
	b.WantBad(3, 5, models.ReasonComm)
	if v, _ := b.Last(2); v.Quality != models.QualityBad {
		t.Errorf("a slow tag is %+v", v)
	}
	b.WantState("error")

	s.Run("--first-namespace")
	b.Want(1, 0)
	b.Want(2, 1.5) // without waiting for its hour
	b.WantBad(3, 5, models.ReasonConfig)
	b.WantState("online")
	s.Do("set", "Speed", 6)
	b.Want(1, 6)
}

// The cable is cut: nobody closes the connection, and nothing arrives.
func TestSilentServer(t *testing.T) {
	s := opcuasim.Start(t)
	relay := startRelay(t, s.Port)
	c := at(s)
	c["endpoint"] = relay.endpoint()
	b, _ := start(t, c, tag(1, "Speed", "INT", hourly))
	b.Want(1, 0)
	repair := relay.cut()
	b.WantBad(1, 0, models.ReasonComm)
	repair()
	b.Want(1, 0)
}

func TestReconfiguration(t *testing.T) {
	retryAfter(t, 2*time.Second)
	s := opcuasim.Start(t)
	b, p := start(t, at(s), tag(1, "Speed", "INT"), tag(2, "Later", "INT"))
	b.Want(1, 0)
	b.WantBad(2, nil, models.ReasonConfig)
	first, _ := p.session()

	// The node is made, and found.
	s.Do("add", "Later", 8)
	b.Want(2, 8)

	// A tag gets another address, and the connection stays.
	b.Change(func(_ *models.Gateway, tags *[]models.Tag) { (*tags)[0].Code = "nsu=http://openedge.test/plc;s=Int16" })
	b.Want(1, -1234)
	watching(t, s, 2)
	if now, _ := p.session(); now != first {
		t.Error("the session was opened again")
	}

	// The gateway gets another server; the first loses the subscription.
	other := opcuasim.Start(t)
	other.Do("set", "Int16", 77)
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["endpoint"] = other.Endpoint() })
	b.Want(1, 77)
	b.WantBad(2, 8, models.ReasonConfig)
	if n := s.Do("subscriptions").([]interface{}); len(n) != 0 {
		t.Errorf("the first server still has %v", n)
	}
}

// An address that takes the connection and never answers, corrected: the right
// one is tried at once.
func TestWrongServerCorrected(t *testing.T) {
	s := opcuasim.Start(t)
	relay := startRelay(t, s.Port)
	defer relay.cut()()
	c := at(s)
	c["endpoint"], c["timeout_ms"] = relay.endpoint(), 60000
	b, _ := start(t, c, tag(1, "Speed", "INT"))
	b.WantState("error")
	b.WantBad(1, nil, models.ReasonComm)
	begun := time.Now()
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["endpoint"] = s.Endpoint() })
	b.Want(1, 0)
	if d := time.Since(begun); d > 5*time.Second {
		t.Errorf("the right address was used after %s", d)
	}
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["endpoint"] = "192.168.1.10" })
	b.WantBad(1, 0, models.ReasonConfig)
	if !strings.Contains(b.Problems(), "opc.tcp://192.168.1.10:4840") {
		t.Errorf("the message is no help: %s", b.Problems())
	}
}

// The second of a redundant pair takes over.
func TestBackup(t *testing.T) {
	s, second := opcuasim.Start(t), opcuasim.Start(t)
	second.Do("set", "Speed", 2)
	c := at(s)
	c["backup"] = map[string]interface{}{"endpoint": second.Endpoint()}
	b, _ := start(t, c, tag(1, "Speed", "INT"))
	b.Want(1, 0)
	s.Stop()
	b.WantBad(1, 0, models.ReasonComm)
	// The change takes ten seconds, of the fifteen a check waits.
	drivertest.Eventually(func() bool { v, _ := b.Last(1); return v.Quality == models.QualityGood })
	b.Want(1, 2)
	b.WantState("online")
}

func TestWrites(t *testing.T) {
	s := opcuasim.Start(t)
	b, _ := start(t, at(s), tag(1, "Bool", "BOOL"), tag(2, "Byte", "UINT"), tag(3, "UInt16", "UINT"), tag(4, "Int32", "DINT"), tag(5, "Float", "REAL"),
		tag(6, "Double", "LREAL"), tag(7, "String", "STRING"), tag(8, "Array[1]", "INT"), tag(9, "Int64", "LINT"),
		tag(10, "Speed", "REAL"), // the tag says REAL and the node is an Int32
		tag(11, "Clamped", "INT"), tag(12, "ReadOnly", "INT"), tag(13, "NoSuchNode", "INT"), tag(14, "SByte", "INT"), tag(15, "Array", "INT"))
	b.Want(14, -5)
	watching(t, s, 13)
	for id, v := range map[int]interface{}{1: false, 2: 7, 3: 65535, 4: -7, 5: 2.25, 6: 0.3, 7: "fermo", 8: 99, 9: int64(-5), 10: 42} {
		b.MustWrite(id, v)
	}
	if got := fmt.Sprint(s.Do("get", "Array")); got != "[10 99 30]" {
		t.Errorf("the array is %s", got)
	}
	if res := b.Write(11, 500); res.Success || !drivertest.Same(res.ReadBack, 100) {
		t.Errorf("a device that keeps the value within its limits: %+v", res)
	}
	b.Want(11, 100)
	for _, x := range []struct {
		id    int
		value interface{}
		why   string
	}{{10, 1.5, "whole numbers"}, {12, 1, "BadNotWritable"}, {13, 1, "BadNodeIdUnknown"}, {14, 200, "does not fit"}, {15, 1, "array of 3 elements"}} {
		if res := b.Write(x.id, x.value); res.Success || !strings.Contains(res.Message, x.why) {
			t.Errorf("writing %v to tag %d: %+v, want a refusal with %q", x.value, x.id, res, x.why)
		}
	}
	b.Want(12, 5)
	b.WantState("online")
	s.Stop()
	b.WantState("error")
	if res := b.Write(4, 1); res.Success {
		t.Errorf("a write without a server: %+v", res)
	}
}

// Without tags the driver still says whether the server is there, and what it
// is.
func TestIdentify(t *testing.T) {
	s := opcuasim.Start(t)
	b, _ := start(t, at(s))
	b.WantState("online")
	ids, err := b.Identify()
	if err != nil || len(ids) != 1 || ids[0].Vendor != "Test & Sons" || ids[0].Model != "Test PLC" || ids[0].Firmware != "1.2.3" || ids[0].Address != s.Endpoint() {
		t.Errorf("%+v, %v", ids, err)
	}
	s.Stop()
	b.WantState("error")
	s.Run()
	b.WantState("online")
}

// Thousands of tags on a server that does little at a time.
func TestManyTags(t *testing.T) {
	s := opcuasim.Start(t)
	s.Do("limit", "MaxNodesPerRead", 100)
	s.Do("limit", "MaxMonitoredItemsPerCall", 100)
	s.Do("enforce", 60)
	tags := make([]models.Tag, 2000)
	for i := range tags {
		tags[i] = tag(i+1, fmt.Sprintf("N%d", i), "DINT")
	}
	b, _ := start(t, at(s), tags...)
	for _, i := range []int{0, 59, 60, 999, 1999} {
		b.Want(i+1, i)
	}
	watching(t, s, 2000)
}

// The library's own server, that needs nothing installed. It is polled: its
// subscriptions race with its own writes.
func TestGoServer(t *testing.T) {
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	s := server.New(server.EnableSecurity("None", ua.MessageSecurityModeNone), server.EnableAuthMode(ua.UserTokenTypeAnonymous), server.EndPoint("127.0.0.1", port))
	ns := server.NewNodeNameSpace(s, "plant")
	node := ns.AddNewVariableStringNode("Setpoint", int32(7))
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	b, _ := start(t, map[string]interface{}{"endpoint": fmt.Sprintf("opc.tcp://127.0.0.1:%d", port), "mode": "poll"},
		drivertest.Tag(1, node.ID().String(), "DINT"), drivertest.Tag(2, "nsu=plant;s=Setpoint", "DINT"), drivertest.Tag(3, "nsu=plant;s=Nothing", "DINT"))
	b.Want(1, 7)
	b.Want(2, 7)
	b.WantBad(3, nil, models.ReasonConfig)
	b.MustWrite(1, 12)
	b.Want(2, 12)
}

// relay is the network between the driver and a server, with a cable that can
// be cut: the connections stay open and carry nothing.
type relay struct {
	net.Listener
	cable sync.RWMutex
}

func startRelay(t *testing.T, port int) *relay {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r := &relay{Listener: l}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			s, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", fmt.Sprintf("127.0.0.1:%d", port))
			if err != nil {
				_ = c.Close()
				continue
			}
			go r.carry(s, c)
			go r.carry(c, s)
		}
	}()
	return r
}

func (r *relay) carry(to, from net.Conn) {
	defer func() { _, _ = to.Close(), from.Close() }()
	buf := make([]byte, 64<<10)
	for {
		n, err := from.Read(buf)
		r.cable.RLock()
		if err == nil {
			_, err = to.Write(buf[:n])
		}
		r.cable.RUnlock()
		if err != nil {
			return
		}
	}
}

// cut cuts the cable until the function it gives is called.
func (r *relay) cut() (repair func()) {
	r.cable.Lock()
	return r.cable.Unlock
}

func (r *relay) endpoint() string { return "opc.tcp://" + r.Addr().String() }
