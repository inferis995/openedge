package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

// -exact answers one question: did every value published reach the history,
// once? It is what test/load/outage.sh runs while it stops Postgres and kills
// the historian and the broker.
//
// The values are published as drivers publish them, through internal/mqtt with
// its store-and-forward spool, and each one is remembered by tag and time
// stamp. Once the history has caught up the two sets are compared: a count
// alone would let one lost value hide behind one stored twice.

type exactResult struct {
	Tags       int     `json:"tags"`
	Rate       int     `json:"rate_per_s"`
	DurationS  float64 `json:"duration_s"`
	Published  int     `json:"published"`
	Stored     int     `json:"stored"`
	Lost       int     `json:"lost"`
	Duplicates int     `json:"duplicates"`
	CaughtUpS  float64 `json:"caught_up_s"`
	// When the first and the last lost value were published, in seconds from
	// the start: which of the failures cost them.
	LostFromS float64 `json:"lost_from_s,omitempty"`
	LostToS   float64 `json:"lost_to_s,omitempty"`
}

type sample struct {
	tag int
	ts  int64
}

func runExact(ctx context.Context, db *sql.DB, gw, org int, broker, user, pass, spoolDir string, nTags, rate, drivers int,
	duration, drainMax time.Duration) exactResult {
	ids, err := tagIDs(ctx, db, gw, nTags)
	if err != nil {
		log.Fatal(err)
	}
	host, portS, _ := strings.Cut(broker, ":")
	port, _ := strconv.Atoi(portS)

	start := time.Now()
	stop := start.Add(duration)
	sent := make([][]sample, drivers)
	var wg sync.WaitGroup
	for d := 0; d < drivers; d++ {
		c := mqtt.NewClient(mqtt.Config{Host: host, Port: port, Username: user, Password: pass, CleanSession: true,
			KeepAlive: 10 * time.Second, ClientID: fmt.Sprintf("loadgen-exact-%d-%d", os.Getpid(), d),
			SpoolPath: filepath.Join(spoolDir, fmt.Sprintf("driver-%d.jsonl", d))})
		if err := c.Connect(); err != nil {
			log.Fatalf("MQTT: %v", err)
		}
		wg.Add(1)
		go func(d int, c *mqtt.Client) {
			defer wg.Done()
			sent[d] = publishAsDriver(c, ids, org, d, drivers, float64(rate)/float64(drivers), stop)
			for c.SpoolPending() > 0 && time.Since(stop) < drainMax {
				time.Sleep(100 * time.Millisecond)
			}
			c.Disconnect(250)
		}(d, c)
	}
	wg.Wait()
	elapsed := time.Since(start)

	want := map[sample]bool{}
	for _, s := range sent {
		for _, x := range s {
			want[x] = true
		}
	}
	log.Printf("published %d values, waiting for the history", len(want))
	r := exactResult{Tags: nTags, Rate: rate, DurationS: elapsed.Seconds(), Published: len(want)}
	r.CaughtUpS = waitForAll(ctx, db, ids, start, len(want), drainMax).Seconds()

	have, rows, err := storedSamples(ctx, db, ids, start)
	if err != nil {
		log.Fatalf("reading the history back: %v", err)
	}
	var first, last int64
	for s := range want {
		if have[s] {
			r.Stored++
			continue
		}
		r.Lost++
		if first == 0 || s.ts < first {
			first = s.ts
		}
		last = max(last, s.ts)
	}
	r.Duplicates = rows - len(have)
	if r.Lost > 0 {
		r.LostFromS = float64(first-start.UnixMilli()) / 1000
		r.LostToS = float64(last-start.UnixMilli()) / 1000
	}
	return r
}

// publishAsDriver publishes one driver's share of the tags at rate values a
// second until stop, each publish waiting for its acknowledgement as a
// driver's does, and returns what it handed over.
func publishAsDriver(c *mqtt.Client, ids []int, org, d, drivers int, rate float64, stop time.Time) []sample {
	var out []sample
	interval := time.Duration(float64(time.Second) / rate)
	last := map[int]int64{}
	next := time.Now()
	for n, k := 0, d; time.Now().Before(stop); n, k = n+1, k+drivers {
		i := k % len(ids)
		ts := time.Now().UnixMilli()
		if ts <= last[i] {
			ts = last[i] + 1 // a tag never has two values at one time stamp
		}
		last[i] = ts
		// Far from the tag's previous value: no deadband drops it.
		v := 1000 * (n / max(1, len(ids)/drivers) % 50)
		topic := node(org).Measure(topics.Segment(fmt.Sprintf("t%06d", i+1)))
		payload := fmt.Sprintf(`{"tag_id":%d,"org_id":%d,"v":%d,"ts":%d,"q":0}`, ids[i], org, v, ts)
		if err := c.PublishQuiet(topic, payload, 1, true); err != nil {
			log.Printf("driver %d: %v", d, err)
			continue // neither published nor kept: the driver was told
		}
		out = append(out, sample{ids[i], ts})
		next = next.Add(interval)
		if w := time.Until(next); w > 0 {
			time.Sleep(w)
		}
	}
	return out
}

func tagIDs(ctx context.Context, db *sql.DB, gw, n int) ([]int, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT id FROM tags WHERE gateway_id = $1 AND alias <> 'probe' ORDER BY sort_order LIMIT $2`, gw, n)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// waitForAll waits until want values are in the history, or none has come for
// thirty seconds.
func waitForAll(ctx context.Context, db *sql.DB, ids []int, start time.Time, want int, drainMax time.Duration) time.Duration {
	t0, progress, last := time.Now(), time.Now(), -1
	for time.Since(t0) < drainMax && time.Since(progress) < 30*time.Second {
		var n int
		if err := db.QueryRowContext(ctx, `SELECT count(DISTINCT (tag_id, time)) FROM tag_history
			WHERE time >= $1 AND tag_id = ANY($2)`, start.Truncate(time.Millisecond), pq.Array(ids)).Scan(&n); err == nil && n != last {
			last, progress = n, time.Now()
		}
		if last >= want {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	return progress.Sub(t0)
}

func storedSamples(ctx context.Context, db *sql.DB, ids []int, start time.Time) (have map[sample]bool, n int, err error) {
	rows, err := db.QueryContext(ctx, `SELECT tag_id, (extract(epoch FROM time) * 1000)::bigint FROM tag_history
		WHERE time >= $1 AND tag_id = ANY($2) AND value IS NOT NULL`, start.Truncate(time.Millisecond), pq.Array(ids))
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	have = map[sample]bool{}
	for rows.Next() {
		var s sample
		if err := rows.Scan(&s.tag, &s.ts); err != nil {
			return nil, 0, err
		}
		have[s] = true
		n++
	}
	return have, n, rows.Err()
}

func printJSON(v interface{}) {
	out, _ := json.MarshalIndent(v, "", "  ")
	fmt.Println(string(out))
}
