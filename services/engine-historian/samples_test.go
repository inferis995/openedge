package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
	"github.com/ralph/industrial-edge-middleware/internal/sparkplug"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
	"google.golang.org/protobuf/encoding/protowire"
)

// What the history has of a sample that is not a plain good value: one nobody
// could read, one the device doubts, one from a clock that is wrong, one of a
// Sparkplug device of somebody else.

// feed is a tag and the rows its samples made.
type feed struct {
	s    *HistorianService
	tag  *TagInfo
	rows []historyRow
}

func newFeed(s *HistorianService, deadband float64) *feed {
	return &feed{s: s, tag: &TagInfo{ID: 42, GatewayID: 7, Alias: "level", Historize: true, HistorizeDeadband: deadband}}
}

func (f *feed) sample(v interface{}, ts int64, q int) {
	f.rows = append(f.rows, f.s.offer(f.tag, MQTTPayload{V: v, Ts: ts, Q: q}, "mqtt", &message{At: ts})...)
}

// got is the rows as "value source", "-" for a gap and ~ after a value that is
// uncertain.
func (f *feed) got() []string { return described(f.rows) }

func described(rows []historyRow) []string {
	out := []string{}
	for i := range rows {
		r, v := &rows[i], "-"
		if r.value.Valid {
			v = strconv.FormatFloat(r.value.Float64, 'g', -1, 64)
		}
		if r.quality == uncertain {
			v += "~"
		}
		out = append(out, v+" "+r.source)
	}
	return out
}

func wantRows(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !reflect.DeepEqual(got, append([]string{}, want...)) {
		t.Errorf("%s: %q, want %q", what, got, want)
	}
}

// A driver that cannot read says so with no value at all, at every poll. The
// chart needs to know once.
func TestATagThatCannotBeReadIsOneGap(t *testing.T) {
	now := time.Now().UnixMilli()
	for name, nothing := range map[string]interface{}{"null": nil, "the last value": 20.0, "text": "timeout"} {
		f := newFeed(historian(t, nil), 5)
		f.sample(20.0, now, 0)
		for i := int64(1); i <= 100; i++ {
			f.sample(nothing, now+i*1000, 2)
		}
		f.sample(20.0, now+200_000, 0)
		wantRows(t, "bad with "+name, f.got(), "20 mqtt", "- mqtt", "20 mqtt")
	}
}

// A transmitter in fault sends NaN and calls it good.
func TestANumberThatIsNotOneIsAGap(t *testing.T) {
	now := time.Now().UnixMilli()
	f := newFeed(historian(t, nil), 0)
	f.sample(20.0, now, 0)
	f.sample(math.NaN(), now+1000, 0)
	f.sample(math.Inf(1), now+2000, 0)
	f.sample("NaN", now+3000, 0)
	f.sample(21.0, now+4000, 0)
	wantRows(t, "NaN", f.got(), "20 mqtt", "- mqtt", "21 mqtt")
}

// Some drivers send the last value again, with the time it was read at.
func TestAGapAtTheTimeOfTheLastValueIsNotTakenForIt(t *testing.T) {
	now := time.Now().UnixMilli()
	f := newFeed(historian(t, nil), 0)
	f.sample(20.0, now, 0)
	f.sample(20.0, now, 2)
	f.sample(20.0, now, 2)
	wantRows(t, "bad at the same time", f.got(), "20 mqtt", "- mqtt")
	if len(f.rows) == 2 && !f.rows[1].at.After(f.rows[0].at) {
		t.Error("the gap has the time of the value: the INSERT would leave it out as the same sample")
	}
}

// UNCERTAIN is a value, and it follows the deadband like one.
func TestAnUncertainValueIsKeptAndSaysSo(t *testing.T) {
	now := time.Now().UnixMilli()
	f := newFeed(historian(t, nil), 1)
	f.sample(20.0, now, 0)
	f.sample(20.1, now+1000, 1) // the quality changed
	f.sample(20.2, now+2000, 1) // within the deadband
	f.sample(23.0, now+3000, 1)
	f.sample(23.0, now+4000, 0)
	wantRows(t, "uncertain", f.got(), "20 mqtt", "20.1~ mqtt", "23~ mqtt", "23 mqtt")
}

// A backlog older than what is stored already: its outage is one gap too.
func TestTheGapOfABacklogIsOne(t *testing.T) {
	now := time.Now().UnixMilli()
	f := newFeed(historian(t, nil), 0)
	f.sample(30.0, now, 0)
	old := now - 3600_000
	f.sample(20.0, old, 0)
	f.sample(nil, old+1000, 2)
	f.sample(nil, old+2000, 2)
	f.sample(nil, old+3000, 2)
	f.sample(21.0, old+4000, 0)
	f.sample(nil, old+5000, 2)
	wantRows(t, "backlog", f.got(), "30 mqtt", "20 mqtt", "- mqtt", "21 mqtt", "- mqtt")
}

// The historian is restarted while a device is off: no second marker. After
// a crash nobody knows, and one more does no harm.
func TestAGapGoesOnAcrossARestart(t *testing.T) {
	store := &memStore{m: map[string]string{}}
	now := time.Now().UnixMilli()
	service := func() *HistorianService { s := historian(t, nil); s.cache = store; return s }
	f := newFeed(service(), 0)
	f.sample(20.0, now, 0)
	f.sample(nil, now+1000, 2)
	for _, r := range f.rows {
		r.done(nil)
	}
	if err := f.s.base.save(store); err != nil {
		t.Fatal(err)
	}
	next := newFeed(service(), 0)
	next.sample(nil, now+2000, 2)
	wantRows(t, "after a clean stop", next.got())
	killed := newFeed(service(), 0)
	killed.s.base.suspect = true
	killed.sample(nil, now+2000, 2)
	killed.sample(nil, now+3000, 2)
	wantRows(t, "after a crash", killed.got(), "- mqtt")
}

// A clock years ahead: the value is kept at the time it arrived, counted, and
// what comes after it is not "older".
func TestASampleFromTheFuture(t *testing.T) {
	s := historian(t, nil)
	s.history = testWriter(nil, nil)
	f := newFeed(s, 0)
	arrived := time.Now().UnixMilli()
	for _, c := range []struct {
		name      string
		ts, want  int64
		isCounted int64
	}{
		{"in the past", arrived - 5000, arrived - 5000, 0},
		{"thirty seconds ahead", arrived + 30_000, arrived + 30_000, 0},
		{"two hours ahead", arrived + 7200_000, arrived, 1},
		{"in 1980", 330_000_000_000, arrived, 1},
		{"years ahead", arrived + 10*365*86400_000, arrived, 1},
		{"no time", 0, arrived, 0},
	} {
		before := s.history.health.redated.Load()
		if got, _ := s.takenAt(f.tag, arrived, c.ts); got != c.want {
			t.Errorf("%s: stored at %+d ms from its arrival, want %+d", c.name, got-arrived, c.want-arrived)
		}
		if n := s.history.health.redated.Load() - before; n != c.isCounted {
			t.Errorf("%s: counted %d times", c.name, n)
		}
	}

	redated, _ := s.takenAt(f.tag, arrived, arrived+7200_000)
	f.sample(20.0, redated, 0)
	f.sample(20.0, arrived+1000, 0) // unchanged, not a late one to keep whatever it says
	f.sample(21.0, arrived+2000, 0)
	wantRows(t, "after a wrong clock", f.got(), "20 mqtt", "21 mqtt")
}

// Readings from before what the history keeps: of a log that is emptied they
// are left out, for they are not of this minute; a device that is weeks behind
// is heard now, whatever it says.
func TestReadingsOlderThanTheHistory(t *testing.T) {
	const day = 86400_000
	now := time.Now().UnixMilli()
	for _, c := range []struct {
		name          string
		known         bool // the tag has a row of 50 days ago
		n             int64
		every, behind func(i int64) int64
		want          []string
		left, redated int64
	}{
		{name: "a log that goes on from the last row", known: true, n: 46,
			every: func(i int64) int64 { return i * 10 }, behind: func(i int64) int64 { return (45 - i) * day },
			want: numbers(15, 45), left: 15},
		{name: "a clock 45 days behind", n: 40,
			every: func(i int64) int64 { return i * 10_000 }, behind: func(int64) int64 { return 45 * day },
			want: numbers(0, 39), redated: 40},
		{name: "a clock 45 days behind, of a tag that had a good one", known: true, n: 40,
			every: func(i int64) int64 { return i * 10_000 }, behind: func(i int64) int64 { return 60*day - i%3*200 },
			want: numbers(0, 39), redated: 40},
		{name: "a clock behind that runs a little fast, a reading every eight hours", n: 40,
			every: func(i int64) int64 { return i * day / 3 }, behind: func(i int64) int64 { return 60*day - i*3000 },
			want: numbers(0, 39), redated: 40},
		{name: "a log a long time after the clock was wrong", known: true, n: 60,
			every: func(i int64) int64 {
				if i == 0 {
					return -100 * day
				}
				return i * 10
			},
			behind: func(i int64) int64 {
				if i == 0 {
					return 40 * day
				}
				return (60-i)*day/3 + 30*day
			},
			want: numbers(0, 0), left: 59, redated: 1},
		{name: "a clock that was set back", n: 20,
			every: func(i int64) int64 { return i * 10_000 }, behind: func(i int64) int64 { return (45 + i/10*300) * day },
			want: numbers(0, 19), redated: 20},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFeed(keepingAMonth(t, map[bool]int64{true: now - 50*day}[c.known]), 0)
			s := f.s
			for i := range c.n {
				arrived := now + c.every(i)
				if at, ok := s.takenAt(f.tag, arrived, arrived-c.behind(i)); ok {
					f.rows = append(f.rows, s.offer(f.tag, MQTTPayload{V: float64(i), Ts: at}, "mqtt", &message{At: arrived})...)
				}
			}
			wantRows(t, "stored", f.got(), c.want...)
			if h := s.history.health; h.expired.Load() != c.left || h.redated.Load() != c.redated {
				t.Errorf("%d left out and %d redated, want %d and %d", h.expired.Load(), h.redated.Load(), c.left, c.redated)
			}
		})
	}
}

// keepingAMonth is a service that keeps thirty days, and has a row of the tag
// taken at last (0: none).
func keepingAMonth(t *testing.T, last int64) *HistorianService {
	redis := map[string]string{}
	if last != 0 {
		saved, _ := json.Marshal(savedBaseline{V: -1.0, Ts: last})
		redis[lastRowKey(42)] = string(saved)
	}
	s := historian(t, redis)
	s.history = testWriter(nil, nil)
	s.kept = 30 * 24 * time.Hour
	return s
}

func numbers(from, to int) (rows []string) {
	for ; from <= to; from++ {
		rows = append(rows, strconv.Itoa(from)+" mqtt")
	}
	return rows
}

// A Sparkplug metric of a log says when it was read, and its message when it
// was sent, which is no time for the reading.
func TestALogInSparkplugMessages(t *testing.T) {
	const day = 86400_000
	now := time.Now().UnixMilli()
	s := keepingAMonth(t, now-50*day)
	f, data := newFeed(s, 0), &sparkplug.TopicInfo{MessageType: sparkplug.MessageTypeDDATA}
	for i := range int64(3) {
		m := &sparkplug.Metric{Value: 2.0, Timestamp: now - 45*day + i*day}
		if p, ok := s.metricSample(f.tag, data, m, now, now+i); ok {
			t.Errorf("a reading of 45 days ago is one of %s", time.UnixMilli(p.Ts))
		}
	}
}

// An installation that already has a last value from the future, in Redis,
// goes on from the present.
func TestALastValueFromTheFutureIsForgotten(t *testing.T) {
	now := time.Now().UnixMilli()
	next, _ := json.Marshal(savedBaseline{V: 20.0, Ts: now + 365*86400_000})
	f := newFeed(historian(t, map[string]string{lastRowKey(42): string(next)}), 0)
	f.sample(20.0, now, 0)
	f.sample(20.0, now+1000, 0)
	f.sample(20.0, now+2000, 0)
	wantRows(t, "unchanged values", f.got(), "20 mqtt")
}

// offline is a service that can mark tags offline, with a Redis that does not
// answer: the history does not depend on it.
func offline(t *testing.T) *HistorianService {
	s := historian(t, nil)
	s.redisClient = redis.NewClient(redis.Config{Host: "127.0.0.1", Port: 1})
	return s
}

// The gateway goes away: a gap for each tag that had none, whatever the live
// value says.
func TestAGatewayThatGoesAwayIsOneGapPerTag(t *testing.T) {
	s := offline(t)
	now := time.Now().UnixMilli()
	reading, dead := newFeed(s, 0), newFeed(s, 0)
	dead.tag.ID = 43
	reading.sample(20.0, now, 0)
	dead.sample(nil, now, 2)
	lost := func(at int64) []historyRow {
		return s.endValues([]TagInfo{{ID: 42, Historize: true}, {ID: 43, Historize: true}}, time.UnixMilli(at))
	}
	rows := lost(now + 1000)
	if len(rows) != 1 || rows[0].tagID != 42 || rows[0].value.Valid || rows[0].source != "offline" {
		t.Errorf("one marker for the tag that was reading: %+v", rows)
	}
	if again := lost(now + 11_000); len(again) != 0 {
		t.Errorf("and none at the next heartbeat: %+v", again)
	}
}

// ── Gateway events ───────────────────────────────────────────────────────────

// The status of a gateway every ten seconds is not an event every ten seconds.
func TestOnlyAChangeOfStatusIsAnEvent(t *testing.T) {
	db := testSchema(t)
	if _, err := db.ExecContext(context.Background(), `CREATE TABLE system_events
		(id BIGSERIAL, time TIMESTAMPTZ NOT NULL DEFAULT NOW(), gateway_id INT, status VARCHAR(50) NOT NULL, message TEXT)`); err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(-time.Hour).UnixMilli()
	send := func(s *HistorianService, i int, status string) {
		t.Helper()
		if _, err := s.gatewayEvent(message{Topic: "sys/health/1/1", Payload: []byte(status), At: start + int64(i)*10_000}); err != nil {
			t.Fatal(err)
		}
	}
	service := func() *HistorianService { s := offline(t); s.db, s.uns = db, uns.NewDirectory(db); return s }
	s := service()
	for i := range 20 {
		send(s, i, "online")
	}
	s = service() // restarted
	for i := 20; i < 40; i++ {
		send(s, i, "online")
	}
	for i := 40; i < 50; i++ {
		send(s, i, "offline")
	}
	send(s, 50, "online")
	send(s, 51, "online")
	rows, err := db.QueryContext(context.Background(), `SELECT status FROM system_events ORDER BY time`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var status string
		if err := rows.Scan(&status); err != nil {
			t.Fatal(err)
		}
		got = append(got, status)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if want := []string{"online", "offline", "online"}; !reflect.DeepEqual(got, want) {
		t.Errorf("52 heartbeats are the events %q, want %q", got, want)
	}
}

// ── Sparkplug from others ────────────────────────────────────────────────────

// device is a third-party device under the gateway of testSchema.
type device struct {
	t    *testing.T
	s    *HistorianService
	sent []string // what the historian published: topic and metric
}

func newDevice(t *testing.T) *device {
	d := &device{t: t, s: offline(t)}
	db := testSchema(t)
	d.s.db, d.s.tags = db, newTagDirectory(db)
	d.s.history = testWriter(db, nil)
	d.s.events = make(chan func(), 10)
	d.s.send = func(topic string, payload []byte) error {
		p, err := sparkplug.DecodePayloadProtobuf(payload)
		if err != nil || len(p.Metrics) != 1 || p.Metrics[0].Value != true {
			t.Errorf("not a request for a birth: %v %+v", err, p)
			return nil
		}
		d.sent = append(d.sent, topic+" "+p.Metrics[0].Name)
		return nil
	}
	return d
}

func (d *device) says(kind, node string, at int64, metrics ...sparkplug.Metric) []string {
	d.t.Helper()
	b, err := sparkplug.EncodePayload(&sparkplug.Payload{Timestamp: at, Metrics: metrics})
	if err != nil {
		d.t.Fatal(err)
	}
	m := message{Topic: "spBv1.0/acme-spa-plant-1/" + kind + "/" + node + "/plc", Payload: b, At: at}
	info, err := sparkplug.ParseTopic(m.Topic)
	if err != nil {
		d.t.Fatal(err)
	}
	p, err := sparkplug.DecodePayloadProtobuf(b)
	if err != nil {
		d.t.Fatal(err)
	}
	m.Names, m.Types = d.s.nameMetrics(info, node+"/plc", p.Metrics)
	rows, err := d.s.sparkplugRows(m)
	if err != nil {
		d.t.Fatal(err)
	}
	for len(d.s.events) > 0 {
		(<-d.s.events)()
	}
	return described(rows)
}

func metric(name string, alias uint64, v interface{}, at int64) sparkplug.Metric {
	return sparkplug.Metric{Name: name, Alias: alias, DataType: sparkplug.DataTypeDouble, Timestamp: at,
		Quality: sparkplug.QualityGood, Value: v, IsNull: v == nil}
}

const theirs = "line-a-bms-01"

func TestADeviceThatSendsNumbersIsAskedForItsNames(t *testing.T) {
	d := newDevice(t)
	at := time.Now().Add(-time.Minute).UnixMilli()
	wantRows(t, "a number nobody explained", d.says("DDATA", theirs, at, metric("", 5, 20.0, at)))
	d.says("DDATA", theirs, at+1000, metric("", 5, 20.5, at+1000))
	if want := []string{"spBv1.0/acme-spa-plant-1/NCMD/" + theirs + " Node Control/Rebirth"}; !reflect.DeepEqual(d.sent, want) {
		t.Errorf("asked %q, want %q once", d.sent, want)
	}
	if n := d.s.history.health.unnamed.Load(); n != 2 {
		t.Errorf("%d samples counted as lost, 2 were", n)
	}

	wantRows(t, "the values in the birth", d.says("DBIRTH", theirs, at+2000,
		metric("Supply Temp", 5, 21.0, at+1500), metric("pump_on", 6, nil, at+2000)), "21 sparkplug_b")
	wantRows(t, "numbers after it", d.says("DDATA", theirs, at+3000,
		metric("", 5, 22.0, at+3000), metric("", 6, 1.0, at+3000)), "22 sparkplug_b", "1 sparkplug_b")
	if len(d.sent) != 1 {
		t.Errorf("asked again: %q", d.sent)
	}
}

// The broker may be shared: a node that is no gateway here is not told what
// to do, and what it sends is not ours to count.
func TestTheNodeOfAnotherSystemIsLeftAlone(t *testing.T) {
	d := newDevice(t)
	at := time.Now().UnixMilli()
	d.says("DDATA", "somebody-else", at, metric("", 5, 20.0, at))
	if n := d.s.history.health.unnamed.Load(); len(d.sent) != 0 || n != 0 {
		t.Errorf("asked %q, counted %d", d.sent, n)
	}
}

func TestANodeThatDoesNotAnswerIsAskedLessAndLess(t *testing.T) {
	var a aliases
	now := time.Now()
	asked := 0
	for s := range 24 * 3600 {
		if a.may("g/n", now.Add(time.Duration(s)*time.Second)) {
			asked++
		}
	}
	if asked < 24 || asked > 32 {
		t.Errorf("asked %d times in a day", asked)
	}
	if !a.may("g/n", now.Add(72*time.Hour)) || a.may("g/n", now.Add(72*time.Hour+30*time.Second)) || !a.may("g/n", now.Add(72*time.Hour+61*time.Second)) {
		t.Error("after days without a problem the first request waits a minute again")
	}
}

// A device back from the dead births with the value it had, read before it
// went: it is good again from now.
func TestABirthEndsTheGap(t *testing.T) {
	d := newDevice(t)
	at := time.Now().Add(-time.Minute).UnixMilli()
	d.says("DBIRTH", theirs, at, metric("Supply Temp", 5, 20.0, at))
	wantRows(t, "a metric that cannot be read", d.says("DDATA", theirs, at+1000,
		sparkplug.Metric{Alias: 5, DataType: sparkplug.DataTypeDouble, IsNull: true, Timestamp: at + 1000, Quality: sparkplug.QualityBad}), "- sparkplug_b")
	wantRows(t, "its birth", d.says("DBIRTH", theirs, at+9000, metric("Supply Temp", 5, 20.0, at)), "20 sparkplug_b")
	if last := d.s.base.get(1, nil); last.quality != 0 || last.at != at+9000 {
		t.Errorf("the tag is not good again from its birth: %+v", last)
	}
}

// A message that waits for the database on disk takes along the names its
// numbers had: the next process has not heard the birth.
func TestAMessageOnDiskKnowsItsNames(t *testing.T) {
	d := newDevice(t)
	at := time.Now().Add(-time.Minute).UnixMilli()
	b, err := sparkplug.EncodePayload(&sparkplug.Payload{Timestamp: at, Metrics: []sparkplug.Metric{metric("", 5, 20.0, at)}})
	if err != nil {
		t.Fatal(err)
	}
	m := received(mqtt.Delivery{Topic: "spBv1.0/acme-spa-plant-1/DDATA/" + theirs + "/plc", Payload: b})
	m.Names = map[uint64]string{5: "Supply Temp"}
	back, err := decodeRow(encodeRows([]historyRow{{msg: &m}})[0])
	if err != nil {
		t.Fatal(err)
	}
	rows, err := d.s.sparkplugRows(*back.msg)
	if err != nil {
		t.Fatal(err)
	}
	wantRows(t, "from the disk", described(rows), "20 sparkplug_b")
}

// After the birth a device may leave the type out. The wire does not tell a
// negative number from a large one: the type in the birth does.
func TestAValueWithoutItsTypeIsReadAsTheBirthSays(t *testing.T) {
	d := newDevice(t)
	at := time.Now().Add(-time.Minute).UnixMilli()
	whole := func(name string, alias uint64, as sparkplug.MetricDataType, v interface{}, at int64) sparkplug.Metric {
		return sparkplug.Metric{Name: name, Alias: alias, DataType: as, Timestamp: at, Quality: sparkplug.QualityGood, Value: v}
	}
	wantRows(t, "the birth", d.says("DBIRTH", theirs, at, whole("Supply Temp", 5, sparkplug.DataTypeUInt32, 7, at)), "7 sparkplug_b")

	// 4294967295 as an Int32 is -1, and that is what goes on the wire.
	bare := func(name string, alias uint64, at int64) []byte {
		m := protowire.AppendVarint(protowire.AppendTag(nil, 3, protowire.VarintType), uint64(at))
		m = protowire.AppendVarint(protowire.AppendTag(m, 10, protowire.VarintType), math.MaxUint32)
		if name != "" {
			m = protowire.AppendString(protowire.AppendTag(m, 1, protowire.BytesType), name)
		} else {
			m = protowire.AppendVarint(protowire.AppendTag(m, 2, protowire.VarintType), alias)
		}
		return protowire.AppendBytes(protowire.AppendTag(nil, 2, protowire.BytesType), m)
	}
	for i, b := range [][]byte{bare("", 5, at+1000), bare("Supply Temp", 0, at+2000)} {
		m := message{Topic: "spBv1.0/acme-spa-plant-1/DDATA/" + theirs + "/plc", Payload: b, At: at + 9000}
		info, err := sparkplug.ParseTopic(m.Topic)
		if err != nil {
			t.Fatal(err)
		}
		p, err := sparkplug.DecodePayloadProtobuf(b)
		if err != nil {
			t.Fatal(err)
		}
		m.Names, m.Types = d.s.nameMetrics(info, theirs+"/plc", p.Metrics)
		if v := p.Metrics[0].Value; v != int64(math.MaxUint32) {
			t.Errorf("message %d: read as %v (%T)", i, v, v)
		}
		back, err := decodeRow(encodeRows([]historyRow{{msg: &m}})[0])
		if err != nil {
			t.Fatal(err)
		}
		if p, err = sparkplug.DecodePayloadProtobuf(back.msg.Payload); err != nil {
			t.Fatal(err)
		}
		p.Metrics[0].Typed(back.msg.Types["Supply Temp"])
		if v := p.Metrics[0].Value; v != int64(math.MaxUint32) {
			t.Errorf("message %d, from the disk: read as %v (%T)", i, v, v)
		}
	}
}

// Devices that take a new id at every birth do not fill the memory, and do
// not push out the names of another group.
func TestTheNamesOfDevicesAreBounded(t *testing.T) {
	var a aliases
	names := map[uint64]string{1: "temperature", 2: "pressure"}
	a.learn("org-2", "org-2/box/plc", names, nil)
	a.learn("org-1", "org-1/box/plc", names, nil)
	for i := 0; i < 3*maxGroupDevices; i++ {
		a.learn("org-1", fmt.Sprintf("org-1/node%d/dev", i), names, nil)
		if i%100 == 0 && a.of("org-1", "org-1/box/plc") == nil {
			t.Fatalf("a device that keeps talking was forgotten after %d others", i)
		}
	}
	if n := len(a.groups["org-1"]); n != maxGroupDevices {
		t.Errorf("%d devices kept, not %d", n, maxGroupDevices)
	}
	if a.of("org-2", "org-2/box/plc").names[2] != "pressure" {
		t.Error("another group lost its names")
	}
	huge := make(map[uint64]string, maxGroupNames+1)
	for i := uint64(0); i <= maxGroupNames; i++ {
		huge[i] = "x"
	}
	a.learn("org-1", "org-1/huge/dev", huge, nil)
	if a.of("org-1", "org-1/huge/dev") != nil {
		t.Error("a birth larger than all the room was kept")
	}

	now := time.Now()
	for i := 0; i < maxAsked; i++ {
		a.may(fmt.Sprintf("org-1/node%d", i), now)
	}
	if a.may("org-1/other", now) {
		t.Error("asked one more than the limit")
	}
	if !a.may("org-1/other", now.Add(time.Hour)) || len(a.asked) != 1 {
		t.Errorf("the old requests were not forgotten: %d", len(a.asked))
	}
}
