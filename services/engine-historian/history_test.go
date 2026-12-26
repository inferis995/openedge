package main

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// The rows in the database.

// rowsOfTag is what a tag's history has, as "second:value(quality,source)".
func rowsOfTag(t *testing.T, db *sql.DB, tag int, from time.Time) string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), `SELECT time, COALESCE(value::text, text_value, '-'), quality, source FROM tag_history WHERE tag_id = $1 ORDER BY time, id`, tag)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var at time.Time
		var v, source string
		var q int
		if err := rows.Scan(&at, &v, &q, &source); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%g:%s(%d,%s)", at.Sub(from).Seconds(), v, q, source))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(out, " ")
}

func TestWhatIsWritten(t *testing.T) {
	d := historytest.New(t)
	w := testWriter(d.DB, nil)
	w.start()
	day := time.Now().Add(-10 * 24 * time.Hour).Truncate(24 * time.Hour).Add(8 * time.Hour)
	num := func(v float64) sql.NullFloat64 { return sql.NullFloat64{Float64: v, Valid: true} }
	row := func(tag int, second int, v sql.NullFloat64, q int) *historyRow {
		return &historyRow{at: day.Add(time.Duration(second) * time.Second), tagID: tag, value: v, quality: q, source: "mqtt"}
	}
	put := func(rows ...*historyRow) {
		t.Helper()
		var done = make(chan error, len(rows))
		for _, r := range rows {
			r.done = func(err error) { done <- err }
			w.add(r)
		}
		for range rows {
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("not written")
			}
		}
	}
	replacing := func(r *historyRow) *historyRow { r.replace = true; return r }
	recipe := row(5, 0, sql.NullFloat64{}, 0)
	recipe.text = sql.NullString{String: `ciclo "A", 2`, Valid: true}
	put(row(1, 0, num(1), 0), row(1, 1, num(2), 1), row(1, 2, sql.NullFloat64{}, 2), recipe)
	want := func(what, rows string) {
		t.Helper()
		if got := rowsOfTag(t, d.DB, 1, day); got != rows {
			t.Errorf("%s:\n%s\nwanted\n%s", what, got, rows)
		}
	}
	want("as they came", "0:1(0,mqtt) 1:2(1,mqtt) 2:-(2,mqtt)")
	if got := rowsOfTag(t, d.DB, 5, day); got != `0:ciclo "A", 2(0,mqtt)` {
		t.Errorf("a text: %s", got)
	}

	// The same again is nothing; a correction takes its place, and in one
	// batch the last one does; the end of a value takes no reading's place.
	mark := row(1, 0, sql.NullFloat64{}, 2)
	mark.source = sourceOffline
	put(row(1, 0, num(1), 0), replacing(row(1, 0, num(5), 0)), replacing(row(1, 0, num(6), 0)), mark, replacing(row(1, 2, num(9), 0)))
	want("corrected", "0:6(0,mqtt) 1:2(1,mqtt) 2:9(0,mqtt)")

	if d.Timescale { // and when the day has been compressed
		d.Exec(`ALTER TABLE tag_history SET (timescaledb.compress, timescaledb.compress_segmentby = 'tag_id', timescaledb.compress_orderby = 'time DESC')`)
		d.Exec(`SELECT compress_chunk(c) FROM show_chunks('tag_history') c`)
	}
	put(replacing(row(1, 0, num(7), 0)), replacing(row(1, 1, num(2), 1)), replacing(row(1, 3, num(3), 0)))
	want("corrected later", "0:7(0,mqtt) 1:2(1,mqtt) 2:9(0,mqtt) 3:3(0,mqtt)")
	w.close()
}

// What a gateway's link does to its tags, from its messages to the rows.
func TestTheLinkOfAGateway(t *testing.T) {
	d := historytest.New(t)
	d.Exec(`CREATE TABLE system_events (time TIMESTAMPTZ NOT NULL, gateway_id INT, status TEXT, message TEXT)`)
	d.Exec(`UPDATE tags SET historize = false WHERE id = 2`)
	from := time.Now().Add(-time.Hour).Truncate(time.Second)
	start := func(cache valueCache) *HistorianService {
		s := historian(t, nil)
		s.cache, s.db, s.uns, s.shutdown = cache, d.DB, uns.NewDirectory(d.DB), make(chan struct{})
		s.history = testWriter(d.DB, nil)
		s.history.start()
		return s
	}
	store := &memStore{m: map[string]string{}}
	s := start(store)
	health := func(topic, status string, second int) {
		t.Helper()
		rows, err := s.gatewayEvent(message{Topic: topic, Payload: []byte(status), At: from.Add(time.Duration(second) * time.Second).UnixMilli()})
		if err != nil {
			t.Fatal(err)
		}
		s.addAll(rows)
	}
	for id := 1; id <= 3; id++ {
		tag := &TagInfo{ID: id, Historize: id != 2, DataType: "REAL"}
		s.addAll(s.offer(tag, MQTTPayload{V: 5.0, Ts: from.UnixMilli(), Q: 0}, "mqtt", &message{At: from.UnixMilli()}))
	}
	health("sys/health/1/1", "online", 1)
	health("sys/health/1/1", "offline", 10)
	health("sys/health/1/1", "offline", 20)
	health("sys/health/1/1", "error", 25)
	health("sys/health/2/1", "online", 26) // of an organization that is not the gateway's
	health("sys/health/1/1", "online", 30)
	rows, err := s.resumeValues(linkKey{1, 1}, from.Add(30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	s.addAll(rows)
	health("sys/health/1/1", "online", 90)
	s.history.close()
	if err := s.base.save(store); err != nil {
		t.Fatal(err)
	}

	want := "0:5(0,mqtt) 10:-(2,offline) 30:5(1,held)"
	for id, want := range map[int]string{1: want, 2: "", 3: want} {
		if got := rowsOfTag(t, d.DB, id, from); got != want {
			t.Errorf("tag %d: %s, wanted %s", id, got, want)
		}
	}
	events := `SELECT string_agg(status, ' ' ORDER BY time) FROM system_events`
	var got string
	if err := d.QueryRowContext(context.Background(), events).Scan(&got); err != nil || got != "online offline error online" {
		t.Errorf("events: %s %v", got, err)
	}

	// The next process is told the state by the broker: not an event. And
	// the gateway went away while there was no process.
	s = start(store)
	health("sys/health/1/1", "online", 100)
	health("sys/health/1/1", "offline", 110)
	s.history.close()
	if err := d.QueryRowContext(context.Background(), events).Scan(&got); err != nil || got != "online offline error online offline" {
		t.Errorf("events: %s %v", got, err)
	}
	if got := rowsOfTag(t, d.DB, 1, from); got != want+" 110:-(2,offline)" {
		t.Errorf("after the restart: %s", got)
	}
}
