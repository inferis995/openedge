package sparkplug

import (
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// fakeBroker is the edge node's side of a broker: every connection it was
// dialed with, what each published, and its subscriptions.
type fakeBroker struct {
	mu    sync.Mutex
	conns []*fakeConn
	node  *EdgeNode
}

type sent struct {
	topic    string
	payload  []byte
	qos      byte
	retained bool
}

type fakeConn struct {
	b      *fakeBroker
	will   Will
	lost   func(error)
	mu     sync.Mutex
	out    []sent
	subs   map[string]mqtt.RetainedHandler
	closed bool
}

func (c *fakeConn) PublishWithQoS(topic string, payload interface{}, qos byte, retained bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var b []byte
	switch v := payload.(type) {
	case []byte:
		b = v
	case string:
		b = []byte(v)
	}
	c.out = append(c.out, sent{topic, b, qos, retained})
	return nil
}

func (c *fakeConn) SubscribeRetained(topic string, h mqtt.RetainedHandler) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.subs[topic] = h
	return nil
}

func (c *fakeConn) Disconnect(int) {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
}

func (c *fakeConn) messages() []sent {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]sent(nil), c.out...)
}

func (b *fakeBroker) dial(will Will, lost func(error)) (Conn, error) {
	c := &fakeConn{b: b, will: will, lost: lost, subs: map[string]mqtt.RetainedHandler{}}
	b.mu.Lock()
	b.conns = append(b.conns, c)
	b.mu.Unlock()
	return c, nil
}

func (b *fakeBroker) conn(t *testing.T, i int) *fakeConn {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		b.mu.Lock()
		if len(b.conns) > i {
			c := b.conns[i]
			b.mu.Unlock()
			// wait for the birth
			for time.Now().Before(deadline) {
				if len(c.messages()) > 0 && (b.node == nil || b.node.isBorn()) {
					return c
				}
				time.Sleep(5 * time.Millisecond)
			}
			return c
		}
		b.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no connection %d", i)
	return nil
}

// isBorn says whether the births are out: they go out one message at a time,
// all of them under the node's lock.
func (e *EdgeNode) isBorn() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.born
}

func decode(t *testing.T, m sent) *Payload {
	t.Helper()
	p, err := DecodePayloadProtobuf(m.payload)
	if err != nil {
		t.Fatalf("%s: %v", m.topic, err)
	}
	return p
}

func metric(p *Payload, name string) *Metric {
	for i := range p.Metrics {
		if p.Metrics[i].Name == name {
			return &p.Metrics[i]
		}
	}
	return nil
}

func prop(m *Metric, key string) interface{} {
	for _, p := range m.Properties {
		if p.Key == key {
			return p.Value
		}
	}
	return nil
}

// plant: gateway 7 "PLC Linea 1" of organization 3 reads a press's two tags
// and one tag of no machine.
func plant() []uns.Tag {
	press := topics.Node{OrgID: 3, Site: "plant", Area: "assembly", Line: "linea-a", Machine: "pressa-1"}
	own := topics.Node{OrgID: 3, Site: "plant", Area: "assembly", Line: topics.LineUnassigned, Machine: "plc-linea-1"}
	tags := []uns.Tag{
		{ID: 11, OrgID: 3, GatewayID: 7, AssetID: 5, Alias: "Pressure", DataType: "REAL", Unit: "bar", Node: press, Measure: "pressure"},
		{ID: 12, OrgID: 3, GatewayID: 7, AssetID: 5, Alias: "Cycles", DataType: "DINT", Node: press, Measure: "cycles",
			ScalingEnabled: true, EuMin: 0, EuMax: 1000},
		{ID: 13, OrgID: 3, GatewayID: 7, Alias: "Running", DataType: "BOOL", Node: own, Measure: "running"},
	}
	uns.Place(tags)
	return tags
}

func start(t *testing.T) (*EdgeNode, *fakeBroker) {
	t.Helper()
	b := &fakeBroker{}
	e := NewEdgeNode(EdgeOptions{OrgID: 3, GatewayID: 7, GatewayName: "PLC Linea 1", Protocol: "MODBUS_TCP",
		Dial: b.dial, Retry: 10 * time.Millisecond})
	b.node = e
	e.Start(plant())
	t.Cleanup(e.Close)
	return e, b
}

func TestTheIdentityComesFromTheNamespace(t *testing.T) {
	e, _ := start(t)
	if e.Group() != "org-3" || e.ID() != "plc-linea-1_7" {
		t.Fatalf("group/node = %s/%s", e.Group(), e.ID())
	}
	if org, ok := ParseGroupID("org-3"); !ok || org != 3 {
		t.Fatal("ParseGroupID")
	}
	if gw, ok := ParseEdgeNodeID("plc-linea-1_7"); !ok || gw != 7 {
		t.Fatal("ParseEdgeNodeID")
	}
	for _, bad := range []string{"org-", "org-03", "acme-plant", "org-x"} {
		if _, ok := ParseGroupID(bad); ok {
			t.Errorf("ParseGroupID(%q) accepted", bad)
		}
	}
	if _, ok := ParseEdgeNodeID("plc-linea-1"); ok {
		t.Error("an edge node without a gateway id accepted")
	}
}

func TestBirthsDeclareEveryMeasureWithAliasTypeAndUnit(t *testing.T) {
	_, b := start(t)
	c := b.conn(t, 0)
	if c.will.Topic != "spBv1.0/org-3/NDEATH/plc-linea-1_7" {
		t.Fatalf("will on %s", c.will.Topic)
	}
	will, _ := DecodePayloadProtobuf(c.will.Payload)
	if m := metric(will, "bdSeq"); m == nil || toInt64(m.Value) != 0 {
		t.Fatalf("will bdSeq: %+v", will)
	}
	msgs := c.messages()
	if len(msgs) != 3 {
		t.Fatalf("%d messages, want NBIRTH and two DBIRTH: %v", len(msgs), msgs)
	}
	if msgs[0].topic != "spBv1.0/org-3/NBIRTH/plc-linea-1_7" || msgs[0].retained {
		t.Fatalf("NBIRTH: %+v", msgs[0])
	}
	nb := decode(t, msgs[0])
	if nb.Seq != 0 || metric(nb, "bdSeq") == nil || metric(nb, MetricRebirth) == nil {
		t.Fatalf("NBIRTH: %+v", nb)
	}
}

func TestADeviceBirthDeclaresUnitsRangesAndTopics(t *testing.T) {
	_, b := start(t)
	msgs := b.conn(t, 0).messages()
	if len(msgs) != 3 {
		t.Fatalf("%d messages", len(msgs))
	}
	// Devices: the press first (machine id 5 after the gateway's own, 0).
	if msgs[1].topic != "spBv1.0/org-3/DBIRTH/plc-linea-1_7/plc-linea-1" ||
		msgs[2].topic != "spBv1.0/org-3/DBIRTH/plc-linea-1_7/pressa-1" {
		t.Fatalf("DBIRTH topics: %s %s", msgs[1].topic, msgs[2].topic)
	}
	db := decode(t, msgs[2])
	if db.Seq != 2 {
		t.Fatalf("DBIRTH seq %d", db.Seq)
	}
	p := metric(db, "pressure")
	if p == nil || p.Alias != 11 || p.DataType != DataTypeDouble || !p.IsNull {
		t.Fatalf("pressure: %+v", p)
	}
	if prop(p, "engUnit") != "bar" || prop(p, "tagId") != int64(11) ||
		prop(p, "unsTopic") != "uns/3/plant/assembly/linea-a/pressa-1/pressure" {
		t.Fatalf("pressure properties: %+v", p.Properties)
	}
	cy := metric(db, "cycles")
	if cy == nil || cy.DataType != DataTypeDouble || prop(cy, "engHigh") != float64(1000) {
		t.Fatalf("a scaled DINT is a double with its range: %+v", cy)
	}
	if info := metric(db, "Device Info/Namespace"); info == nil || info.Value != "uns/3/plant/assembly/linea-a/pressa-1" {
		t.Fatalf("device namespace: %+v", info)
	}
}

func TestDataIsReportedByExceptionWithTheAliasAlone(t *testing.T) {
	e, b := start(t)
	c := b.conn(t, 0)
	e.Publish(11, 4.5, 0, 1000)
	e.Publish(11, 4.5, 0, 2000) // unchanged
	e.Publish(11, 4.5, 2, 3000) // quality changed
	e.Publish(99, 1.0, 0, 3000) // not this gateway's
	msgs := c.messages()[3:]
	if len(msgs) != 2 {
		t.Fatalf("%d DDATA, want 2: %+v", len(msgs), msgs)
	}
	d := decode(t, msgs[0])
	if msgs[0].topic != "spBv1.0/org-3/DDATA/plc-linea-1_7/pressa-1" || d.Seq != 3 {
		t.Fatalf("DDATA %s seq %d", msgs[0].topic, d.Seq)
	}
	m := d.Metrics[0]
	if m.Name != "" || m.Alias != 11 || m.Value != 4.5 || m.Timestamp != 1000 {
		t.Fatalf("DDATA metric: %+v", m)
	}
	if q := decode(t, msgs[1]).Metrics[0].Quality; q != QualityBad {
		t.Fatalf("bad quality sent as %d", q)
	}
}

func TestDevicesDieAndAreBornAgainWithTheLink(t *testing.T) {
	e, b := start(t)
	c := b.conn(t, 0)
	e.Publish(13, true, 0, 1000)
	e.SetOnline(false)
	e.Publish(13, false, 0, 2000) // offline: kept for the next birth
	e.SetOnline(true)
	var kinds []string
	for _, m := range c.messages()[3:] {
		kinds = append(kinds, strings.Split(m.topic, "/")[2])
	}
	if got := strings.Join(kinds, " "); got != "DDATA DDEATH DDEATH DBIRTH DBIRTH" {
		t.Fatalf("got %s", got)
	}
	last := c.messages()
	db := decode(t, last[len(last)-2])
	if r := metric(db, "running"); r == nil || r.Value != false {
		t.Fatalf("the birth carries the value read while dead: %+v", r)
	}
}

func TestTheGatewayHealthDrivesTheDevices(t *testing.T) {
	_, b := start(t)
	c := b.conn(t, 0)
	h := c.subs[topics.Health(3, 7)]
	if h == nil {
		t.Fatal("not subscribed to its gateway's health")
	}
	h(topics.Health(3, 7), []byte("offline"), true) // a previous run's: ignored
	h(topics.Health(3, 7), []byte("error"), false)
	waitFor(t, func() bool { return len(c.messages()) == 5 })
	if !strings.Contains(c.messages()[4].topic, "/DDEATH/") {
		t.Fatalf("%+v", c.messages())
	}
}

// The gateway's health is applied in the order it came: a link that drops
// and comes back ends with its devices born, however fast the messages
// follow each other. One goroutine per message applied them in any order,
// and an "offline" that ran last left the devices dead on a live link.
func TestTheLastHealthStatusWins(t *testing.T) {
	for i := 0; i < 200; i++ {
		e, b := start(t)
		c := b.conn(t, 0)
		h := c.subs[topics.Health(3, 7)]
		for j := 0; j < 5; j++ {
			h(topics.Health(3, 7), []byte("offline"), false)
			h(topics.Health(3, 7), []byte("online"), false)
		}
		settled := func() bool {
			e.mu.Lock()
			online := e.online
			e.mu.Unlock()
			last := ""
			for _, m := range c.messages()[3:] {
				last = strings.Split(m.topic, "/")[2]
			}
			return online && len(e.health) == 0 && (last == "" || last == "DBIRTH")
		}
		waitFor(t, settled)
		time.Sleep(5 * time.Millisecond) // nothing older comes after it
		if !settled() {
			var kinds []string
			for _, m := range c.messages() {
				kinds = append(kinds, strings.Split(m.topic, "/")[2])
			}
			t.Fatalf("run %d: the link is up and its devices died after: %v", i, kinds)
		}
		e.Close()
	}
}

func TestARebirthRequestRepeatsTheBirths(t *testing.T) {
	_, b := start(t)
	c := b.conn(t, 0)
	cmd, _ := EncodePayload(&Payload{Timestamp: 1, Metrics: []Metric{{Name: MetricRebirth, DataType: DataTypeBoolean, Value: true, Quality: QualityGood}}})
	c.subs["spBv1.0/org-3/NCMD/plc-linea-1_7"]("x", cmd, false)
	waitFor(t, func() bool { return len(c.messages()) == 6 })
	nb := decode(t, c.messages()[3])
	if nb.Seq != 0 || toInt64(metric(nb, "bdSeq").Value) != 0 {
		t.Fatalf("rebirth NBIRTH: %+v", nb)
	}
}

func TestAReconnectionIsANewSessionWithTheNextBdSeq(t *testing.T) {
	_, b := start(t)
	c := b.conn(t, 0)
	c.lost(nil)
	c2 := b.conn(t, 1)
	will, _ := DecodePayloadProtobuf(c2.will.Payload)
	if toInt64(metric(will, "bdSeq").Value) != 1 {
		t.Fatalf("second will: %+v", will)
	}
	if nb := decode(t, c2.messages()[0]); toInt64(metric(nb, "bdSeq").Value) != 1 || nb.Seq != 0 {
		t.Fatalf("second NBIRTH: %+v", nb)
	}
}

func TestCloseAnnouncesTheDeathOfTheSession(t *testing.T) {
	e, b := start(t)
	c := b.conn(t, 0)
	e.Close()
	msgs := c.messages()
	last := msgs[len(msgs)-1]
	if last.topic != "spBv1.0/org-3/NDEATH/plc-linea-1_7" || last.qos != 1 {
		t.Fatalf("last: %+v", last)
	}
	if p := decode(t, last); toInt64(metric(p, "bdSeq").Value) != 0 {
		t.Fatalf("NDEATH: %+v", p)
	}
	if !c.closed {
		t.Fatal("not disconnected")
	}
}

func TestAChangedConfigurationIsANewBirth(t *testing.T) {
	e, b := start(t)
	c := b.conn(t, 0)
	e.Reload(plant()) // the same: nothing
	if n := len(c.messages()); n != 3 {
		t.Fatalf("%d messages after an unchanged reload", n)
	}
	tags := plant()
	tags[0].Unit = "kPa"
	e.Reload(tags)
	if n := len(c.messages()); n != 6 {
		t.Fatalf("%d messages after a changed reload, want a new NBIRTH and its DBIRTHs", n)
	}
}

func TestTwoMachinesOfOneNameAreTwoDevices(t *testing.T) {
	a := topics.Node{OrgID: 3, Site: "s", Area: "a1", Line: "l", Machine: "pump"}
	b := topics.Node{OrgID: 3, Site: "s", Area: "a2", Line: "l", Machine: "pump"}
	tags := []uns.Tag{
		{ID: 1, AssetID: 9, Node: b, Measure: "x"},
		{ID: 2, AssetID: 4, Node: a, Measure: "x"},
	}
	uns.Place(tags)
	d := Devices(tags)
	if len(d) != 2 || d[0].ID != "pump" || d[1].ID != "pump_9" {
		t.Fatalf("%+v", d)
	}
}

func TestThePublisherFollowsThePublishMode(t *testing.T) {
	b := &fakeBroker{}
	ns := &fakeConn{subs: map[string]mqtt.RetainedHandler{}}
	mode := models.PublishModeDual
	p := NewPublisher(ns, &Setup{Dial: b.dial, Mode: func() models.PublishMode { return mode }})
	p.Define(Gateway{OrgID: 3, ID: 7, Name: "PLC Linea 1", Protocol: "MODBUS_TCP"}, plant())
	defer p.Close()
	c := b.conn(t, 0)
	_ = p.Publish(11, 1.5, 0, 1)
	mode = models.PublishModeLegacyOnly
	_ = p.Publish(11, 2.5, 0, 2)
	mode = models.PublishModeSparkplugOnly
	_ = p.Publish(11, 3.5, 0, 3)
	if n := len(ns.messages()); n != 2 {
		t.Fatalf("namespace got %d values, want 2 (dual, legacy only)", n)
	}
	if ns.messages()[0].topic != "uns/3/plant/assembly/linea-a/pressa-1/pressure" || !ns.messages()[0].retained {
		t.Fatalf("%+v", ns.messages()[0])
	}
	if n := len(c.messages()) - 3; n != 2 {
		t.Fatalf("edge node got %d DDATA, want 2 (dual, sparkplug only)", n)
	}
	// A renamed gateway is another edge node; the old one dies.
	p.Define(Gateway{OrgID: 3, ID: 7, Name: "PLC Linea Uno"}, plant())
	c2 := b.conn(t, 1)
	if !strings.HasSuffix(c2.will.Topic, "/plc-linea-uno_7") {
		t.Fatalf("%s", c2.will.Topic)
	}
	if last := c.messages()[len(c.messages())-1]; !strings.Contains(last.topic, "/NDEATH/plc-linea-1_7") {
		t.Fatalf("the old node did not die: %s", last.topic)
	}
	// Sparkplug alone, and its session lost: the value goes to the history by
	// the driver's own connection, which keeps it while the broker is away. It
	// is not the current value of the namespace, which nobody keeps there.
	c2.lost(errors.New("EOF"))
	_ = p.Publish(11, 4.5, 0, 4)
	if out := ns.messages(); len(out) != 3 || out[2].retained || !strings.Contains(string(out[2].payload), `"past":true`) ||
		!strings.Contains(string(out[2].payload), `4.5`) {
		t.Fatalf("a value while Sparkplug has no session: %+v", out)
	}
}

// A transmitter in fault leaves a NaN or an infinity in its register: a value
// that is lost, not the last good one still standing.
func TestANumberThatIsNotFiniteIsALostValue(t *testing.T) {
	b := &fakeBroker{}
	ns := &fakeConn{subs: map[string]mqtt.RetainedHandler{}}
	mode := models.PublishModeDual
	p := NewPublisher(ns, &Setup{Dial: b.dial, Mode: func() models.PublishMode { return mode }})
	p.Define(Gateway{OrgID: 3, ID: 7, Name: "PLC Linea 1", Protocol: "MODBUS_TCP"}, plant())
	defer p.Close()
	c := b.conn(t, 0)
	for _, mode = range []models.PublishMode{models.PublishModeDual, models.PublishModeLegacyOnly, models.PublishModeSparkplugOnly} {
		for _, v := range []any{math.NaN(), float32(math.NaN()), math.Inf(1), float32(math.Inf(-1))} {
			_ = p.Publish(11, float32(4.5), 0, 1000)
			values, metrics := len(ns.messages()), len(c.messages())
			if err := p.Publish(11, v, 0, 2000); err != nil {
				t.Errorf("%s, %v: %v", mode, v, err)
			}
			if mode != models.PublishModeSparkplugOnly {
				got := ns.messages()[values:]
				if len(got) != 1 || string(got[0].payload) != `{"tag_id":11,"org_id":3,"v":null,"ts":2000,"q":2,"qr":"sensor_failure"}` {
					t.Errorf("%s, %v: %+v", mode, v, got)
				}
			}
			if mode != models.PublishModeLegacyOnly {
				got := c.messages()[metrics:]
				if len(got) != 1 {
					t.Fatalf("%s, %v: %d metrics", mode, v, len(got))
				}
				if m := decode(t, got[0]).Metrics[0]; !m.IsNull || m.Value != nil || m.Quality != QualityBad {
					t.Errorf("%s, %v: %+v", mode, v, m)
				}
			}
		}
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 300; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out")
}

// toInt64 reads a decoded integer whatever its width.
func toInt64(v interface{}) int64 {
	n, _ := models.Number(v)
	return int64(n)
}
