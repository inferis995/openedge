package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
	"github.com/ralph/industrial-edge-middleware/internal/spool"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// Between the broker and the database: what happens to a value while one of
// them, or this process, is not there. test/load/outage.sh does the same with
// the real services and counts every value.

// noDatabase is a PostgreSQL nobody answers for.
func noDatabase(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("postgres", "host=127.0.0.1 port=1 user=x password=x dbname=x sslmode=disable connect_timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func testSpool(t *testing.T, dir string) *spool.Spool {
	t.Helper()
	d, err := spool.Open(dir, spool.Options{Sync: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

func testWriter(db *sql.DB, d *spool.Spool) *historyWriter {
	w := newHistoryWriter(db)
	w.maxBatch, w.maxDelay, w.disk, w.health.disk = 50, 10*time.Millisecond, d, d
	return w
}

// sample is the i-th of a series of values of tag 1.
func sample(i int, done func(error)) *historyRow {
	return &historyRow{at: seriesStart.Add(time.Duration(i) * time.Second), tagID: 1, source: "mqtt",
		value: sql.NullFloat64{Float64: float64(i), Valid: true}, done: done}
}

var seriesStart = time.Now().Add(-time.Hour).Truncate(time.Second)

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never happened: %s", what)
}

func count(t *testing.T, db *sql.DB, query string) (n int) {
	t.Helper()
	if err := db.QueryRowContext(context.Background(), query).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// With PostgreSQL away a value is safe, and acknowledged, on disk; the next
// process writes it, though the one that took it is gone.
func TestWithoutADatabaseValuesGoToDiskAndThenToTheDatabase(t *testing.T) {
	db := testSchema(t)
	dir := t.TempDir()

	w := testWriter(noDatabase(t), testSpool(t, dir))
	w.start()
	var safe atomic.Int64
	for i := range 300 {
		w.add(sample(i, func(err error) {
			if err == nil {
				safe.Add(1)
			}
		}))
	}
	w.close()
	if safe.Load() != 300 {
		t.Fatalf("%d of 300 values safe with a spool and no database", safe.Load())
	}

	w = testWriter(db, testSpool(t, dir))
	if n := w.disk.Stats().Records; n != 300 {
		t.Fatalf("%d of 300 values on disk", n)
	}
	w.start()
	eventually(t, "300 rows in tag_history", func() bool { return count(t, db, `SELECT count(*) FROM tag_history`) == 300 })
	eventually(t, "an empty spool", w.disk.Empty)
	w.close()
	if n := count(t, db, `SELECT count(DISTINCT value) FROM tag_history WHERE EXTRACT(EPOCH FROM time) - value = `+
		fmt.Sprint(seriesStart.Unix())); n != 300 {
		t.Errorf("%d of 300 rows have their own value and time", n)
	}
}

// The database goes away and comes back under a running writer. What arrives
// while the backlog is on disk goes behind it, not past it.
func TestTheBacklogIsWrittenInOrderWhenTheDatabaseIsBack(t *testing.T) {
	db := testSchema(t)
	exec := func(q string) {
		t.Helper()
		if _, err := db.ExecContext(context.Background(), q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`ALTER TABLE tag_history ADD COLUMN written TIMESTAMPTZ DEFAULT now()`)
	w := testWriter(db, testSpool(t, t.TempDir()))
	w.start()
	var safe atomic.Int64
	add := func(from, to int) {
		for i := from; i < to; i++ {
			w.add(sample(i, func(error) { safe.Add(1) }))
		}
		eventually(t, fmt.Sprintf("%d values safe", to), func() bool { return safe.Load() == int64(to) })
	}
	add(0, 100)
	exec(`ALTER TABLE tag_history RENAME TO away`)
	add(100, 200)
	if w.disk.Empty() {
		t.Fatal("nothing on disk without the table")
	}
	exec(`ALTER TABLE away RENAME TO tag_history`)
	add(200, 300)
	eventually(t, "an empty spool", w.disk.Empty)
	add(300, 400) // straight to the database again
	w.close()
	if n := count(t, db, `SELECT count(*) FROM tag_history`); n != 400 {
		t.Errorf("%d rows of 400", n)
	}
	if n := count(t, db, `SELECT count(*) FROM tag_history a WHERE EXISTS (
		SELECT 1 FROM tag_history b WHERE b.written < a.written AND b.time > a.time)`); n != 0 {
		t.Errorf("%d rows written after a later one", n)
	}
}

// The broker delivers again what was not acknowledged and the spool is read
// again after a crash: the row is there once.
func TestAValueThatComesTwiceIsStoredOnce(t *testing.T) {
	db := testSchema(t)
	w := testWriter(db, nil)
	w.start()
	var safe atomic.Int64
	for range 2 { // two deliveries
		for i := range 120 {
			w.add(sample(i, func(error) { safe.Add(1) }))
		}
		w.add(sample(119, func(error) { safe.Add(1) })) // and twice in a batch
	}
	w.close()
	if n := count(t, db, `SELECT count(*) FROM tag_history`); n != 120 || safe.Load() != 242 {
		t.Errorf("%d rows of 120, %d acknowledgements of 242", n, safe.Load())
	}
}

// With neither a database nor a disk nothing is acknowledged: the broker keeps
// it for the next process.
func TestAValueThatIsNowhereIsNotAcknowledged(t *testing.T) {
	w := testWriter(noDatabase(t), nil)
	w.start()
	for i := range 20 {
		w.add(sample(i, func(error) { t.Error("acknowledged a value that is nowhere") }))
	}
	eventually(t, "a failed write", func() bool {
		w.health.mu.Lock()
		defer w.health.mu.Unlock()
		return !w.health.failingSince.IsZero()
	})
	w.giveUp() // the end of the time a stop allows
	w.close()
}

// A message acknowledges itself once, after the last of what came out of it.
func TestAMessageIsAcknowledgedAfterItsLastValue(t *testing.T) {
	acks := 0
	tk := newTicket(mqtt.Delivery{})
	tk.ack = func() { acks++ }
	tk.hold()
	tk.hold()
	tk.release() // the handler
	tk.release() // one value
	if acks != 0 {
		t.Fatal("acknowledged with a value still to be stored")
	}
	tk.release()
	if acks != 1 {
		t.Fatalf("%d acknowledgements", acks)
	}
}

// A message that comes after a stop began is not handled, and so not
// acknowledged.
func TestAStopTakesNoMoreMessages(t *testing.T) {
	var in intake
	handled := 0
	h := in.open(func(mqtt.Delivery) { handled++ })
	h(mqtt.Delivery{})
	in.close()
	h(mqtt.Delivery{})
	if handled != 1 {
		t.Errorf("%d messages handled of 1", handled)
	}
}

func TestARowOnDiskIsTheRow(t *testing.T) {
	at := time.UnixMilli(1790000000123)
	rows := []historyRow{
		{at: at, tagID: 7, source: "mqtt", value: sql.NullFloat64{Float64: 0.1 + 0.2, Valid: true}},
		{at: at, tagID: 8, source: "mqtt", value: sql.NullFloat64{Valid: true}},
		{at: at, tagID: 9, source: "offline"},
		{msg: &message{Topic: "uns/1/a", Payload: []byte("{\"v\":1}\n\x00"), At: 5}},
	}
	for i, line := range encodeRows(rows) {
		if strings.ContainsRune(string(line), '\n') {
			t.Errorf("row %d takes more than a line", i)
		}
		if got, err := decodeRow(line); err != nil || !reflect.DeepEqual(got, rows[i]) {
			t.Errorf("row %d: %+v read back as %+v (%v)", i, rows[i], got, err)
		}
	}
	w := testWriter(nil, nil)
	if got := w.decodeRows([][]byte{[]byte("1,2"), []byte("x,1,2,mqtt"), []byte("1,2,NaN,mqtt"), []byte("{"), []byte("1,2,3,mqtt")}); len(got) != 1 {
		t.Errorf("%d of 1 good line read", len(got))
	}
	if n := w.health.corrupt.Load(); n != 4 {
		t.Errorf("%d of 4 unreadable lines counted", n)
	}
}

// A tag that is not known yet and a database that cannot be asked: the value
// waits on disk as it came, and becomes its row later.
func TestAValueWaitsForItsTagToBeKnown(t *testing.T) {
	db := testSchema(t)
	for _, q := range []string{ // what internal/uns reads besides
		`ALTER TABLE gateways ADD COLUMN driver_type TEXT DEFAULT 'MODBUS_TCP'`,
		`ALTER TABLE tags ADD COLUMN code TEXT DEFAULT '', ADD COLUMN data_type TEXT DEFAULT 'FLOAT', ADD COLUMN scaling_enabled BOOL,
			ADD COLUMN scaling_eu_min FLOAT8, ADD COLUMN scaling_eu_max FLOAT8, ADD COLUMN eu_decimals INT`,
		`CREATE TABLE assets (id SERIAL PRIMARY KEY, org_id INT, area_id INT, name TEXT, line TEXT, equipment_type TEXT, description TEXT)`,
		`CREATE TABLE asset_tags (asset_id INT, tag_id INT)`,
		`CREATE TABLE uns_topic_pins (tag_id INT, topic TEXT)`,
	} {
		if _, err := db.ExecContext(context.Background(), q); err != nil {
			t.Fatal(err)
		}
	}
	placed, err := uns.ResolveOrg(context.Background(), db, 1)
	if err != nil || len(placed) != 2 {
		t.Fatalf("%+v %v", placed, err)
	}
	dir := t.TempDir()
	service := func(tags *sql.DB) *HistorianService {
		s := &HistorianService{cache: &fakeCache{}, uns: uns.NewDirectory(tags)}
		s.history = testWriter(tags, testSpool(t, dir))
		s.history.resolve = s.rowsOf
		s.history.start()
		return s
	}
	at := time.Now().Add(-time.Minute).UnixMilli()

	s := service(noDatabase(t))
	var acks atomic.Int64
	for i, topic := range []string{placed[0].Topic, placed[0].Topic, "uns/1/not/the/topic/of/this-tag"} {
		d := mqtt.Delivery{Topic: topic, Payload: fmt.Appendf(nil, `{"tag_id":1,"v":%d,"ts":%d,"q":0}`, 20+i, at+int64(i))}
		p, ok := decodeUNS(d.Topic, d.Payload)
		if !ok {
			t.Fatalf("not a value of the namespace: %s %s", d.Topic, d.Payload)
		}
		tk := newTicket(d)
		tk.ack = func() { acks.Add(1) }
		s.handleDataMessage(received(d), p, tk)
		tk.release()
	}
	s.history.close()
	if acks.Load() != 3 {
		t.Fatalf("%d of 3 values acknowledged once on disk", acks.Load())
	}

	s = service(db)
	eventually(t, "an empty spool", s.history.disk.Empty)
	s.history.close()
	if n := count(t, db, `SELECT count(*) FROM tag_history WHERE tag_id = 1 AND value IN (20, 21)`); n != 2 {
		t.Errorf("%d of the tag's 2 values stored", n)
	}
	if n := count(t, db, `SELECT count(*) FROM tag_history`); n != 2 {
		t.Errorf("%d rows: the value on another topic is not the tag's", n)
	}
}

// What a message comes to is decided once: deciding moves the tag's last value,
// and the second time nothing would be left to write.
func TestAMessageOnDiskIsNotLostWhenItsFirstWriteFails(t *testing.T) {
	db := testSchema(t)
	exec := func(q string) {
		t.Helper()
		if _, err := db.ExecContext(context.Background(), q); err != nil {
			t.Fatal(err)
		}
	}
	w := testWriter(db, testSpool(t, t.TempDir()))
	var decided atomic.Int64
	w.resolve = func(m message) ([]historyRow, error) {
		if decided.Add(1) > 1 {
			return nil, nil // as when nothing has changed since
		}
		return []historyRow{*sample(int(m.At), nil)}, nil
	}
	if err := w.disk.Append(encodeRows([]historyRow{{msg: &message{Topic: "uns/1/a", At: 3}}})...); err != nil {
		t.Fatal(err)
	}
	exec(`ALTER TABLE tag_history RENAME TO away`)
	w.start()
	eventually(t, "a failed write", func() bool {
		w.health.mu.Lock()
		defer w.health.mu.Unlock()
		return !w.health.failingSince.IsZero()
	})
	exec(`ALTER TABLE away RENAME TO tag_history`)
	eventually(t, "an empty spool", w.disk.Empty)
	w.close()
	if n := count(t, db, `SELECT count(*) FROM tag_history`); n != 1 || decided.Load() != 1 {
		t.Errorf("%d rows of 1, decided on %d times", n, decided.Load())
	}
}

// A gateway whose clock is an hour behind, between the others: its rows are
// not of their transaction, and do not cost one each.
func TestRowsAreWrittenByTheHourTheyAreOf(t *testing.T) {
	var rows []*historyRow
	noon := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	for i := range 1000 {
		at := noon.Add(time.Duration(i) * time.Second)
		if i%2 == 1 {
			at = at.Add(-time.Hour)
		}
		rows = append(rows, &historyRow{at: at, tagID: i % 2})
	}
	parts := byHour(rows)
	if len(parts) != 2 {
		t.Fatalf("%d parts of 2", len(parts))
	}
	for _, p := range parts {
		if len(p) != 500 {
			t.Errorf("%d rows of 500", len(p))
		}
		for i := 1; i < len(p); i++ {
			if !p[i].at.After(p[i-1].at) {
				t.Fatalf("row %d before the one it came after", i)
			}
		}
	}
}

// Gateways say how they are every few seconds. Without a database each of those
// messages is acknowledged, or they would fill the broker's hands and no value
// would come any more; and what is kept is the changes.
func TestWithoutADatabaseGatewaysAreHeardOnce(t *testing.T) {
	dir := t.TempDir()
	s := &HistorianService{db: noDatabase(t), events: make(chan func(), 1000), eventsDone: make(chan struct{}),
		shutdown: make(chan struct{}), unrecorded: map[string]string{}}
	s.history = testWriter(s.db, testSpool(t, dir))
	s.history.resolve = s.rowsOf
	s.history.start()
	go s.runEvents()
	var acks atomic.Int64
	say := func(topic, status string) {
		s.handleHealthMessage(mqtt.NewDelivery(topic, []byte(status), func() { acks.Add(1) }))
	}
	for range 50 {
		say("sys/health/1/1", "online")
		say("sys/health/1/2", "online")
	}
	say("sys/health/1/2", "offline")
	eventually(t, "101 acknowledgements", func() bool { return acks.Load() == 101 })
	close(s.shutdown)
	<-s.eventsDone
	s.history.close()
	if n := testSpool(t, dir).Stats().Records; n != 3 {
		t.Errorf("%d messages on disk of 3", n)
	}
}

// PostgreSQL takes the connection and says nothing, as when its container is
// frozen: the values are on disk before the broker's queue is full.
func TestAPostgreSQLThatSaysNothingIsNoPostgreSQL(t *testing.T) {
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	silent, err := db.Open(fmt.Sprintf("host=127.0.0.1 port=%d user=x password=x dbname=x sslmode=disable", l.Addr().(*net.TCPAddr).Port))
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	w := testWriter(silent, testSpool(t, t.TempDir()))
	w.start()
	began := time.Now()
	var safe atomic.Int64
	for i := range 200 {
		w.add(sample(i, func(error) { safe.Add(1) }))
	}
	eventually(t, "200 values safe", func() bool { return safe.Load() == 200 })
	if took := time.Since(began); took > w.insertTimeout {
		t.Errorf("safe after %v", took)
	}
	w.close()
}

// The last stored value is what the next is compared with from the moment it
// is accepted, not from when its row is committed.
func TestAValueThatReturnsWithinABatchIsKept(t *testing.T) {
	s := historian(t, nil)
	now := time.Now().UnixMilli()
	var kept []float64
	for i, v := range []float64{5, 6, 5, 5} {
		if r, ok := s.row(&s.base, s.cache, &TagInfo{ID: 1, Historize: true}, v, now+int64(i), 0, "mqtt"); ok {
			kept = append(kept, r.value.Float64) // and not stored yet: done is not called
		}
	}
	if !reflect.DeepEqual(kept, []float64{5, 6, 5}) {
		t.Errorf("5, 6, 5, 5 kept as %v", kept)
	}
}

// memStore is a Redis of a map.
type memStore struct {
	mu sync.Mutex
	m  map[string]string
}

func (r *memStore) SetMany(values map[string]string, _ time.Duration) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, v := range values {
		r.m[k] = v
	}
	return nil
}

func (r *memStore) Get(key string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if v, ok := r.m[key]; ok {
		return v, nil
	}
	return "", redis.ErrNotFound
}

// Redis hears of a value after its row is safe, never before; the next process
// goes on from there, and doubts it when the last one was killed.
func TestTheNextProcessGoesOnFromWhatWasStored(t *testing.T) {
	store := &memStore{m: map[string]string{}}
	tag := &TagInfo{ID: 1, Historize: true}
	now := time.Now().UnixMilli()

	first := historian(t, nil)
	r, ok := first.row(&first.base, store, tag, 5.0, now, 0, "mqtt")
	if !ok {
		t.Fatal("the first value was not kept")
	}
	if err := first.base.save(store); err != nil || len(store.m) != 0 {
		t.Fatalf("Redis was told of a value that is not stored: %v %v", store.m, err)
	}
	r.done(nil)
	if err := first.base.save(store); err != nil || len(store.m) != 2 {
		t.Fatalf("Redis was not told of a stored value: %v %v", store.m, err)
	}

	clean := historian(t, nil)
	if _, ok := clean.row(&clean.base, store, tag, 5.0, now+1000, 0, "mqtt"); ok {
		t.Error("an unchanged value kept after a clean stop")
	}
	killed := historian(t, nil)
	killed.base.suspect = true
	if _, ok := killed.row(&killed.base, store, tag, 5.0, now+1000, 0, "mqtt"); !ok {
		t.Error("after a crash the last stored value is not known for sure, and the next one was left out")
	}
	if _, ok := killed.row(&killed.base, store, tag, 5.0, now+2000, 0, "mqtt"); ok {
		t.Error("and the one after it is compared as always")
	}
}

// What the container's health check and the monitoring rely on.
func TestHealthAndMetrics(t *testing.T) {
	h := newHealth()
	connected := true
	h.connected = func() bool { return connected }
	h.queue = func() (int, int) { return 3, 300 }
	h.disk = testSpool(t, t.TempDir())
	if err := h.disk.Append([]byte("1,2,3,mqtt")); err != nil {
		t.Fatal(err)
	}
	ask := func() (int, string, []string) {
		rec := httptest.NewRecorder()
		h.serveHealth(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/health", nil))
		var body struct {
			Status  string
			Reasons []string
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return rec.Code, body.Status, body.Reasons
	}
	if code, status, why := ask(); code != 200 || status != "healthy" || len(why) != 0 {
		t.Errorf("with nothing wrong: %d %s %v", code, status, why)
	}
	h.writeFailed(errors.New("connection refused"))
	if code, _, why := ask(); code != 200 {
		t.Errorf("a failure of a moment is not an alarm: %d %v", code, why)
	}
	h.failingSince = time.Now().Add(-unhealthyAfter - time.Second)
	connected = false
	if code, status, why := ask(); code != 503 || status != "unhealthy" || len(why) != 2 || !strings.Contains(why[1], "connection refused") {
		t.Errorf("no broker and no database for a minute: %d %s %v", code, status, why)
	}
	h.writeWorked()
	connected = true
	h.written.Add(5)
	h.rejected.Add(2)
	if code, _, why := ask(); code != 200 {
		t.Errorf("after it came back: %d %v", code, why)
	}

	h.future.Add(4)
	rec := httptest.NewRecorder()
	promhttp.HandlerFor(h.registry(), promhttp.HandlerOpts{}).ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/metrics", nil))
	text, _ := io.ReadAll(rec.Body)
	for _, line := range []string{
		"openedge_historian_rows_written_total 5",
		`openedge_historian_rows_dropped_total{reason="rejected"} 2`,
		`openedge_historian_rows_dropped_total{reason="spool_full"} 0`,
		`openedge_historian_rows_dropped_total{reason="spool_age"} 0`,
		`openedge_historian_rows_dropped_total{reason="spool_corrupt"} 0`,
		"openedge_historian_queue_length 3",
		"openedge_historian_queue_capacity 300",
		"openedge_historian_last_write_timestamp_seconds 1.",
		"openedge_historian_db_up 1",
		"openedge_historian_mqtt_connected 1",
		"openedge_historian_spool_rows 1",
		`openedge_historian_sample_faults_total{reason="future_timestamp"} 4`,
		`openedge_historian_sample_faults_total{reason="unknown_alias"} 0`,
		"process_resident_memory_bytes ",
	} {
		if !strings.Contains(string(text), "\n"+line) {
			t.Errorf("/metrics has no %q", line)
		}
	}
	// core-api's gauges come with the packages the two share, at 0 here: next
	// to its own they halved every average.
	for _, line := range strings.Split(string(text), "\n") {
		if strings.HasPrefix(line, "openedge_") && !strings.HasPrefix(line, "openedge_historian_") {
			t.Errorf("not this service's: %s", line)
		}
	}
}
