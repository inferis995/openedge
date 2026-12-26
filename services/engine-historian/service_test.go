package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
	"github.com/ralph/industrial-edge-middleware/internal/livevalue"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
	"github.com/ralph/industrial-edge-middleware/internal/redistest"
	"github.com/ralph/industrial-edge-middleware/internal/sparkplug"
	"github.com/ralph/industrial-edge-middleware/internal/spool"
)

// The whole service on a database and a Redis: messages in, rows out.

// plant is a service and what its broker would do.
type plant struct {
	t     *testing.T
	d     *historytest.DB
	r     *redis.Client
	disk  *spool.Spool
	s     *HistorianService
	stop  func()
	sent  int64
	acked atomic.Int64
	from  time.Time // the instant rows are told from
}

func newPlant(t *testing.T) *plant {
	d := historytest.New(t)
	d.Exec(`CREATE TABLE system_events (time TIMESTAMPTZ NOT NULL, gateway_id INT, status TEXT, message TEXT)`)
	p := &plant{t: t, d: d, r: redistest.Start(t).Client(), from: time.Now().Add(-time.Hour).Truncate(time.Second)}
	p.start()
	return p
}

// start begins a process.
func (p *plant) start() {
	p.s = newService(mqtt.NewClient(mqtt.Config{}), p.r, p.d.DB, p.disk)
	p.s.history.maxDelay = 5 * time.Millisecond
	p.s.history.health.ping(true)
	ctx, cancel := context.WithCancel(context.Background())
	var over atomic.Bool
	p.stop = func() {
		if !over.Swap(true) {
			p.s.stop()
			cancel()
		}
	}
	p.t.Cleanup(p.stop)
	p.s.start(ctx)
}

func (p *plant) again() {
	p.stop()
	p.start()
}

func (p *plant) at(second float64) time.Time {
	return p.from.Add(time.Duration(second * float64(time.Second)))
}

// say delivers a message as the broker does.
func (p *plant) say(topic string, payload []byte, retained bool) *plant {
	d := mqtt.NewDelivery(topic, payload, func() { p.acked.Add(1) })
	d.Retained = retained
	p.sent++
	switch {
	case strings.HasPrefix(topic, "sys/health/"):
		p.s.handleHealthMessage(d)
	case strings.HasPrefix(topic, "spBv1.0/"):
		p.s.handleSparkplugMessage(d)
	default:
		p.s.dispatchDataMessage(d)
	}
	return p
}

// value is a reading of a tag of gateway 1, on the topic it has.
func (p *plant) value(tag int, name string, v any, second float64, q int) *plant {
	b, err := json.Marshal(map[string]any{"tag_id": tag, "v": v, "ts": p.at(second).UnixMilli(), "q": q})
	if err != nil {
		p.t.Fatal(err)
	}
	return p.say("uns/1/plant/line/_default/plc/"+name, b, false)
}

// settled waits until everything sent has been dealt with.
func (p *plant) settled() *plant {
	p.t.Helper()
	eventually(p.t, "every message acknowledged", func() bool { return p.acked.Load() == p.sent })
	done := make(chan struct{})
	p.s.later(func() { close(done) })
	<-done
	_ = p.s.live.Flush(context.Background()) // Redis may be away
	return p
}

func (p *plant) rows(what string, tag int, want string) {
	p.t.Helper()
	var got string
	for range 100 {
		if got = rowsOfTag(p.t, p.d.DB, tag, p.from); got == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	p.t.Errorf("%s: tag %d has %q, wanted %q", what, tag, got, want)
}

// live is a tag's value in Redis: "value quality reason".
func (p *plant) live(tag int) string {
	raw, err := p.r.Get(livevalue.Key(tag))
	if err != nil {
		return ""
	}
	var v struct {
		V  any
		Q  int
		Qr string
	}
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		p.t.Fatal(err)
	}
	return strings.TrimSpace(fmt.Sprintf("%v %d %s", v.V, v.Q, v.Qr))
}

// The live value of the namespace is core-api's to store.
func (p *plant) setLive(tag int, v float64, second float64) {
	if err := p.r.Set(livevalue.Key(tag), fmt.Sprintf(`{"v":%g,"ts":%d,"q":0,"tag_id":%d}`, v, p.at(second).UnixMilli(), tag), 0); err != nil {
		p.t.Fatal(err)
	}
}

// The database is away: what is asked of it fails, and is asked again.
func (p *plant) database(there bool) {
	from, to := "tag_history", "away_history"
	events, awayEvents := "system_events", "away_events"
	if there {
		from, to, events, awayEvents = to, from, awayEvents, events
	}
	p.d.Exec(`ALTER TABLE ` + from + ` RENAME TO ` + to)
	p.d.Exec(`ALTER TABLE ` + events + ` RENAME TO ` + awayEvents)
}

// The gateway is lost while there is no database: the gap is dated when it was
// lost, not when the database came back, and what was read after stays.
func TestAGatewayLostWithoutADatabase(t *testing.T) {
	p := newPlant(t)
	p.disk = testSpool(t, t.TempDir())
	p.again()
	p.value(1, "level", 5, 0, 0).value(1, "level", 6, 10, 0).settled()
	p.setLive(1, 6, 10)
	p.database(false)
	before := time.Now()
	p.say("sys/health/1/1", []byte("offline"), false).settled()
	after := time.Now()
	if got := p.live(1); got != "6 2 comm_failure" {
		t.Errorf("the live value of a tag that is lost: %s", got)
	}
	p.database(true)
	eventually(t, "the event and the rows", func() bool {
		return count(t, p.d.DB, `SELECT count(*) FROM system_events WHERE status = 'offline'`) == 1 && count(t, p.d.DB, `SELECT count(*) FROM tag_history WHERE tag_id = 1`) == 3
	})
	var gap time.Time
	if err := p.d.QueryRowContext(context.Background(), `SELECT time FROM tag_history WHERE tag_id = 1 AND value IS NULL`).Scan(&gap); err != nil {
		t.Fatal(err)
	}
	if gap.Before(before.Truncate(time.Millisecond)) || gap.After(after) {
		t.Errorf("lost at %v, the gap is at %v", before, gap)
	}
}

// The broker's copy of a value without a time is not a reading of the moment
// it is sent again.
func TestTheBrokersCopyIsNotNews(t *testing.T) {
	p := newPlant(t)
	level := []byte(`{"tag_id":1,"v":5,"q":0}`)
	p.say("uns/1/plant/line/_default/plc/level", level, true).settled() // never heard of: it is
	if n := count(t, p.d.DB, `SELECT count(*) FROM tag_history WHERE tag_id = 1`); n != 1 {
		t.Fatalf("%d rows of 1", n)
	}
	p.d.Exec(`UPDATE tags SET historize_max_interval_s = 1`) // were it read again, it would be stored
	time.Sleep(1100 * time.Millisecond)
	p.again()
	p.say("uns/1/plant/line/_default/plc/level", level, true).settled()
	p.say("sys/health/1/1", []byte("offline"), false).settled()
	p.say("uns/1/plant/line/_default/plc/level", level, true).settled()
	var got string
	if err := p.d.QueryRowContext(context.Background(), `SELECT string_agg(COALESCE(value::text, '-') || source, ' ' ORDER BY time) FROM tag_history WHERE tag_id = 1`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "5mqtt -offline" {
		t.Errorf("the rows are %q", got)
	}
}

// spb is a Sparkplug message of the device "d" of the edge node of gateway 1.
func (p *plant) spb(kind string, second float64, metrics ...sparkplug.Metric) *plant {
	p.t.Helper()
	b, err := sparkplug.EncodePayload(&sparkplug.Payload{Timestamp: p.at(second).UnixMilli(), Metrics: metrics})
	if err != nil {
		p.t.Fatal(err)
	}
	topic := "spBv1.0/acme-plant/" + kind + "/line-plc"
	if kind[0] == 'D' {
		topic += "/d"
	}
	return p.say(topic, b, false)
}

func bdSeq(n int64) sparkplug.Metric {
	return sparkplug.Metric{Name: "bdSeq", DataType: sparkplug.DataTypeInt64, Value: n, Quality: sparkplug.QualityGood}
}

// A node that reconnects dies and is born again within milliseconds, and the
// broker may publish the death of the connection before after the new birth.
func TestANodeThatReconnects(t *testing.T) {
	p := newPlant(t)
	level := func(v, second float64) sparkplug.Metric {
		return metric("level", 7, v, p.at(second).UnixMilli())
	}
	p.spb("NBIRTH", 0, bdSeq(1)).spb("DBIRTH", 0, level(5, 0)).settled()
	kinds := func() (got string) {
		if err := p.d.QueryRowContext(context.Background(), `SELECT string_agg(COALESCE(value::text, '-'), ' ' ORDER BY time) FROM tag_history WHERE tag_id = 1`).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	for range 20 {
		p.spb("NDEATH", 1, bdSeq(1)).spb("NBIRTH", 1, bdSeq(1)).spb("DBIRTH", 1, level(5, 0))
	}
	p.settled()
	if got, want := kinds(), "5"+strings.Repeat(" - 5", 20); got != want {
		t.Errorf("dead and born again twenty times: %s", got)
	}
	if got := p.live(1); got != "5 0" {
		t.Errorf("the live value after the last birth: %s", got)
	}
	was := kinds()
	p.spb("NBIRTH", 2, bdSeq(2)).spb("DBIRTH", 2, level(5, 0)).spb("NDEATH", 1, bdSeq(1)).settled()
	if got := kinds(); got != was {
		t.Errorf("the will of a session that was over ended the values of the new one: %s", strings.TrimPrefix(got, was))
	}
	p.spb("NDEATH", 3, bdSeq(2)).settled()
	if got := kinds(); got != was+" -" || p.live(1) != "5 2 comm_failure" {
		t.Errorf("the death of the session that is on: %s, live %s", strings.TrimPrefix(got, was), p.live(1))
	}
	for i := range 10 { // a value and its loss, before the value was in Redis
		p.spb("NBIRTH", 4, bdSeq(3)).spb("DBIRTH", 4, level(float64(6+i), 4)).spb("NDEATH", 4, bdSeq(3)).settled()
		if got, want := p.live(1), fmt.Sprintf("%d 2 comm_failure", 6+i); got != want {
			t.Fatalf("lost right after its value: %s, wanted %s", got, want)
		}
	}
}

// The tags a node has not sent since this process started are its own too.
func TestTheQuietTagsOfANodeThatDies(t *testing.T) {
	p := newPlant(t)
	p.d.Put(2, p.at(0), 7) // lab: read once a day
	p.d.Put(6, p.at(0), 7) // of another organization
	p.spb("DDATA", 10, metric("level", 0, 5.0, p.at(10).UnixMilli())).settled()
	p.spb("NDEATH", 20).settled()
	for tag, want := range map[int]int{1: 1, 2: 1, 3: 0, 6: 0} {
		if n := count(t, p.d.DB, `SELECT count(*) FROM tag_history WHERE value IS NULL AND text_value IS NULL AND tag_id = `+strconv.Itoa(tag)); n != want {
			t.Errorf("tag %d: %d ends of %d", tag, n, want)
		}
	}
}

// Redis was emptied while the service was stopped: what the tag had is in the
// history, and the loss of its gateway ends that.
func TestATagRedisDoesNotKnow(t *testing.T) {
	p := newPlant(t)
	p.value(1, "level", 5, 0, 0).settled()
	p.stop()
	p.start()
	p.say("sys/health/1/1", []byte("offline"), false).settled()
	if n := count(t, p.d.DB, `SELECT count(*) FROM tag_history WHERE tag_id = 1 AND value IS NULL`); n != 1 {
		t.Errorf("%d ends of 1", n)
	}
	// And a gateway already known to be lost is not lost again.
	p.again()
	p.say("sys/health/1/1", []byte("offline"), true).settled()
	if n := count(t, p.d.DB, `SELECT count(*) FROM tag_history WHERE tag_id = 1`); n != 2 {
		t.Errorf("%d rows of 2 after another start", n)
	}
}

// The standby of a pair hears that the gateways are offline on its broker, and
// does nothing about it until it is the active one.
func TestTheStandbyKeepsItsHandsOff(t *testing.T) {
	p := newPlant(t)
	p.value(1, "level", 5, 0, 0).settled()
	p.s.setStandby(true, true)
	p.say("sys/health/1/1", []byte("offline"), true).settled()
	if n := count(t, p.d.DB, `SELECT count(*) FROM tag_history WHERE value IS NULL`) + count(t, p.d.DB, `SELECT count(*) FROM system_events`); n != 0 {
		t.Fatalf("the standby stored %d ends and events", n)
	}
	// The other server stored this meanwhile.
	p.d.Put(1, p.at(100), 8)
	began := time.Now()
	p.s.setStandby(false, true)
	p.settled()
	eventually(t, "the event", func() bool { return count(t, p.d.DB, `SELECT count(*) FROM system_events`) == 1 })
	var gap sql.NullTime
	if err := p.d.QueryRowContext(context.Background(), `SELECT max(time) FROM tag_history WHERE tag_id = 1 AND value IS NULL`).Scan(&gap); err != nil {
		t.Fatal(err)
	}
	if !gap.Valid || gap.Time.Before(began.Truncate(time.Millisecond)) {
		t.Errorf("active now, and the gateway is offline here: the gap is at %v", gap)
	}
}

// A tag switched off while no process was there ends at the next start, and
// one switched on begins with the value it has.
func TestSwitchedWhileStopped(t *testing.T) {
	p := newPlant(t)
	p.d.Exec(`UPDATE tags SET historize = false WHERE id = 2`)
	p.s.handleTagsChanged("", []byte("1"))
	p.value(1, "level", 5, 0, 0).value(2, "lab", 7, 0, 0).settled()
	p.setLive(1, 5, 0)
	p.setLive(2, 7, 0)
	p.rows("before", 1, "0:5(0,mqtt)")
	p.rows("before", 2, "")
	p.stop()
	p.d.Exec(`UPDATE tags SET historize = id <> 1 WHERE id < 3`)
	p.start()
	eventually(t, "both to change", func() bool {
		return count(t, p.d.DB, `SELECT count(*) FROM tag_history WHERE (tag_id, COALESCE(value, -1)) IN ((1, -1), (2, 7))`) == 2
	})
	p.again() // nothing left to do
	time.Sleep(500 * time.Millisecond)
	if n := count(t, p.d.DB, `SELECT count(*) FROM tag_history`); n != 3 {
		t.Errorf("%d rows of 3", n)
	}
}

// A stop while the tags are gone through: what was decided is stored.
func TestAStopDuringAChange(t *testing.T) {
	p := newPlant(t)
	p.d.Exec(`INSERT INTO tags (gateway_id, code, alias, data_type) SELECT 1, 'x' || i, 'x' || i, 'REAL' FROM generate_series(1, 3000) i`)
	p.d.Exec(`INSERT INTO tag_history (time, tag_id, value, source) SELECT $1, id, 5, 'mqtt' FROM tags WHERE alias LIKE 'x%'`, p.at(0))
	p.again()
	p.say("sys/health/1/1", []byte("offline"), false) // everything ends: they are known now
	p.settled()
	ends := func() int { return count(t, p.d.DB, `SELECT count(*) FROM tag_history WHERE value IS NULL`) }
	if n := ends(); n != 3000 {
		t.Fatalf("%d ends of 3000", n)
	}
	p.d.Exec(`UPDATE tags SET historize = false`)
	p.s.handleTagsChanged("", []byte("1"))
	time.Sleep(320 * time.Millisecond) // it is at it
	p.stop()
	// Ended already: switching them off adds nothing, stopped half way or not.
	if n := ends(); n != 3000 {
		t.Errorf("%d ends of 3000", n)
	}
}

// A value that arrives while its mark is being written is not marked: the
// change is asked again about that one.
func TestAMarkDoesNotCoverANewValue(t *testing.T) {
	p := newPlant(t)
	p.setLive(1, 5, 0)
	asked := 0
	p.s.markLive([]int{1}, func(v *models.TagPayload) bool {
		if asked++; asked == 1 {
			p.setLive(1, 6, 10)
		}
		if fmt.Sprint(v.Value) != "5" {
			return false
		}
		v.Quality, v.Reason, v.Lost = bad, models.ReasonComm, true
		return true
	})
	if got := p.live(1); got != "6 0" || asked != 2 {
		t.Errorf("the live value is %q, asked %d times", got, asked)
	}
}

// The tags of a gateway that is away are lost again when core-api, started
// again, takes the broker's copies for news.
func TestWhatIsLostStaysLost(t *testing.T) {
	p := newPlant(t)
	p.value(1, "level", 5, 0, 0).settled()
	p.setLive(1, 5, 0)
	p.say("sys/health/1/1", []byte("offline"), false).settled()
	p.setLive(1, 5, 0)
	p.s.later(p.s.markLost)
	p.settled()
	if got := p.live(1); got != "5 2 comm_failure" {
		t.Errorf("the live value is %q", got)
	}
	if n := count(t, p.d.DB, `SELECT count(*) FROM tag_history WHERE tag_id = 1`); n != 2 {
		t.Errorf("%d rows of 2", n)
	}
	// It is back, and says nothing for a while: the value is as old as it is.
	rows, err := p.s.resumeValues(linkKey{1, 1}, time.Now())
	if err != nil || len(rows) != 1 || rows[0].source != sourceHeld {
		t.Fatalf("taken up again: %+v %v", rows, err)
	}
	if got := p.live(1); got != "5 1 stale" {
		t.Errorf("the live value is %q", got)
	}
}

// A value its device had already lost is not the gateway's to give back: the
// gateway that returns says nothing about the device.
func TestAValueLostByItsDeviceStaysLost(t *testing.T) {
	p := newPlant(t)
	p.value(1, "level", 5, 0, 0).value(1, "level", 5, 10, 2).settled()
	own := fmt.Sprintf(`{"v":5,"ts":%d,"q":2,"qr":"comm_failure","tag_id":1}`, p.at(10).UnixMilli())
	if err := p.r.Set(livevalue.Key(1), own, 0); err != nil {
		t.Fatal(err)
	}
	p.say("sys/health/1/1", []byte("offline"), false).settled()
	if _, err := p.s.resumeValues(linkKey{1, 1}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got, err := p.r.Get(livevalue.Key(1)); err != nil || got != own {
		t.Errorf("the live value is %s (%v)", got, err)
	}
}

// What a device recorded by itself and sends late goes in the history at its
// own time, and is not what the plant does now.
func TestWhatADeviceRecordedByItself(t *testing.T) {
	p := newPlant(t)
	p.value(1, "level", 5, 100, 0).settled()
	was := p.s.base.lastHeard(1)
	late := fmt.Sprintf(`{"tag_id":1,"v":3,"ts":%d,"q":0,"past":true}`, p.at(50).UnixMilli())
	p.say("uns/1/plant/line/_default/plc/level", []byte(late), false).settled()
	p.rows("a past change", 1, "50:3(0,mqtt) 100:5(0,mqtt)")
	if now := p.s.base.lastHeard(1); now != was {
		t.Errorf("last heard %+v, was %+v", now, was)
	}
}

// Corrections and repeats in a day that has been compressed for long, for more
// readings than a statement may decompress by default (100,000).
func TestADayThatIsCompressed(t *testing.T) {
	d := historytest.New(t)
	if !d.Timescale {
		t.Skip("without TimescaleDB nothing is compressed")
	}
	day := time.Now().Add(-20 * 24 * time.Hour).Truncate(24 * time.Hour)
	d.Exec(`INSERT INTO tags (gateway_id, code, alias, data_type) SELECT 1, 'x' || i, 'x' || i, 'REAL' FROM generate_series(1, 101) i`)
	d.Exec(`INSERT INTO tag_history (time, tag_id, value, source) SELECT $1::timestamptz + n * INTERVAL '1 minute', id, n, 'mqtt'
		FROM tags, generate_series(0, 999) n WHERE alias LIKE 'x%'`, day)
	d.Exec(`ALTER TABLE tag_history SET (timescaledb.compress, timescaledb.compress_segmentby = 'tag_id', timescaledb.compress_orderby = 'time DESC')`)
	d.Exec(`SELECT compress_chunk(c) FROM show_chunks('tag_history') c`)
	first := count(t, d.DB, `SELECT min(id) FROM tags WHERE alias LIKE 'x%'`)
	w := testWriter(d.DB, nil)
	w.start()
	var stored sync.WaitGroup
	put := func(r *historyRow) {
		stored.Add(1)
		r.done = func(error) { stored.Done() }
		w.add(r)
	}
	for i := range 101 {
		for n, v := range []float64{0, 1, 99} { // two repeats, and a correction
			put(&historyRow{at: day.Add(time.Duration(n) * time.Minute), tagID: first + i, value: sql.NullFloat64{Float64: v, Valid: true}, source: "mqtt", replace: true})
		}
		put(&historyRow{at: day.Add(90 * time.Second), tagID: first + i, value: sql.NullFloat64{Float64: 7, Valid: true}, source: "mqtt"})
	}
	stored.Wait()
	w.close()
	if n, wrong := count(t, d.DB, `SELECT count(*) FROM tag_history`), w.health.rejected.Load(); n != 101*1001 || wrong != 0 {
		t.Errorf("%d rows of %d, %d refused", n, 101*1001, wrong)
	}
	if n := count(t, d.DB, `SELECT count(*) FROM tag_history WHERE value = 99 AND time = '`+day.Add(2*time.Minute).Format(time.RFC3339)+`'`); n != 101 {
		t.Errorf("%d corrections of 101", n)
	}
}
