// loadgen loads an OpenEdge stack the way a large plant would: N tags on
// one gateway, their values published on the Unified Namespace
// (uns/{org}/{site}/{area}/_unassigned/{gateway}/{tag}, retained, as every
// driver publishes them) at a given rate, and
// measures what the platform keeps up with: rows reaching tag_history per
// second, how far behind the history falls, and how long it takes to catch
// up once publishing stops.
//
//	loadgen -dsn postgres://… -mqtt 127.0.0.1:1883 -tags 100000 -rate 2000 -duration 60s
//
// It creates (or reuses) the organization "Load", site "Site", area "Area",
// gateway "gw" and tags t000001…; -cleanup removes the history it wrote.
//
// With -calc N it also makes N calculated tags (internal/calc) reading the
// first N tags — one in ten an integral over 15 minutes evaluated every
// minute, one in four an average over 5 minutes, the rest a linear
// expression, all on change — and reports what the engine produced, so the
// cost of the calculated tags on the ingestion can be measured.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"
	_ "github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

// node is where the load gateway's tags live in the namespace.
func node(org int) topics.Node {
	return topics.Placement{OrgID: org, Site: "Site", Area: "Area", Gateway: "gw"}.Node()
}

type result struct {
	Tags          int     `json:"tags"`
	CalcTags      int     `json:"calc_tags"`
	CalcStored    int64   `json:"calc_stored"`
	CalcEvals     int64   `json:"calc_evaluations"`
	Rate          int     `json:"rate_per_s"`
	DurationS     float64 `json:"duration_s"`
	Published     int64   `json:"published"`
	PublishedPerS float64 `json:"published_per_s"`
	Stored        int64   `json:"stored"`
	StoredPerS    float64 `json:"stored_per_s_during"`
	MaxLag        int64   `json:"max_backlog_rows"`
	DrainS        float64 `json:"drain_s"`
	Lost          int64   `json:"lost"`
	LatencyP50Ms  float64 `json:"latency_p50_ms"`
	LatencyP95Ms  float64 `json:"latency_p95_ms"`
	LatencyP99Ms  float64 `json:"latency_p99_ms"`
}

func main() {
	dsn := flag.String("dsn", "", "Postgres DSN of the stack's database")
	broker := flag.String("mqtt", "127.0.0.1:1883", "MQTT broker host:port")
	user := flag.String("mqtt-user", "", "MQTT username")
	pass := flag.String("mqtt-pass", "", "MQTT password")
	tags := flag.Int("tags", 50000, "number of tags")
	rate := flag.Int("rate", 1000, "values published per second, across all tags")
	duration := flag.Duration("duration", time.Minute, "how long to publish")
	conns := flag.Int("conns", 4, "MQTT connections publishing in parallel")
	drainMax := flag.Duration("drain", 5*time.Minute, "how long to wait for the history to catch up")
	setup := flag.Bool("setup-only", false, "create the tags and exit")
	calcN := flag.Int("calc", 0, "calculated tags reading the first N tags")
	syncOnly := flag.Bool("sync", false, "time the first namespace sync of the tags (see sync.go) and exit")
	unbatched := flag.Bool("unbatched", false, "with -sync: publish one message at a time, as before batching")
	exact := flag.Bool("exact", false, "publish as drivers do and compare every value with the history (see exact.go)")
	spoolDir := flag.String("spool", "", "with -exact: directory of the drivers' store-and-forward spools")
	flag.Parse()
	if *dsn == "" {
		log.Fatal("-dsn is required")
	}
	db, err := sql.Open("postgres", *dsn)
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	org, gw, err := ensureTags(ctx, db, *tags)
	if err != nil {
		_ = db.Close()
		log.Fatal(err)
	}
	log.Printf("org %d, gateway %d, %d tags ready", org, gw, *tags)
	calcGW, err := ensureCalc(ctx, db, gw, *calcN, *broker, *user, *pass)
	if err != nil {
		_ = db.Close()
		log.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if *setup {
		return
	}
	if *syncOnly {
		printSync(runSync(ctx, db, org, *tags, *broker, *user, *pass, !*unbatched))
		return
	}
	if *exact {
		printJSON(runExact(ctx, db, gw, org, *broker, *user, *pass, *spoolDir, *tags, *rate, *conns, *duration, *drainMax))
		return
	}
	res := run(ctx, db, gw, org, *broker, *user, *pass, *tags, *rate, *conns, *duration, *drainMax)
	res.CalcTags = *calcN
	if calcGW > 0 {
		_ = db.QueryRowContext(ctx, `SELECT count(*) FROM tag_history h JOIN tags t ON t.id = h.tag_id
			WHERE t.gateway_id = $1 AND h.time > now() - $2::interval`, calcGW,
			fmt.Sprintf("%d seconds", int((*duration+*drainMax).Seconds()))).Scan(&res.CalcStored)
		_ = db.QueryRowContext(ctx, `SELECT COALESCE(sum(evaluations), 0) FROM calc_status s JOIN tags t ON t.id = s.tag_id
			WHERE t.gateway_id = $1`, calcGW).Scan(&res.CalcEvals)
	}
	out, _ := json.MarshalIndent(res, "", "  ")
	fmt.Println(string(out))
}

// ensureTags creates the organization, site, area, gateway and n tags (in
// bulk), or reuses them.
func ensureTags(ctx context.Context, db *sql.DB, n int) (org, gw int, err error) {
	if err = db.QueryRowContext(ctx, `SELECT id FROM organizations WHERE name = 'Load'`).Scan(&org); err == sql.ErrNoRows {
		err = db.QueryRowContext(ctx, `INSERT INTO organizations (name) VALUES ('Load') RETURNING id`).Scan(&org)
	}
	if err != nil {
		return 0, 0, fmt.Errorf("organization: %w", err)
	}
	var site, area int
	if err = db.QueryRowContext(ctx, `SELECT id FROM sites WHERE org_id = $1 AND name = 'Site'`, org).Scan(&site); err == sql.ErrNoRows {
		err = db.QueryRowContext(ctx, `INSERT INTO sites (org_id, name) VALUES ($1, 'Site') RETURNING id`, org).Scan(&site)
	}
	if err != nil {
		return 0, 0, fmt.Errorf("site: %w", err)
	}
	if err = db.QueryRowContext(ctx, `SELECT id FROM areas WHERE site_id = $1 AND name = 'Area'`, site).Scan(&area); err == sql.ErrNoRows {
		err = db.QueryRowContext(ctx, `INSERT INTO areas (site_id, name) VALUES ($1, 'Area') RETURNING id`, site).Scan(&area)
	}
	if err != nil {
		return 0, 0, fmt.Errorf("area: %w", err)
	}
	if err = db.QueryRowContext(ctx, `SELECT id FROM gateways WHERE area_id = $1 AND name = 'gw'`, area).Scan(&gw); err == sql.ErrNoRows {
		// An MQTT gateway, disabled: no driver runs for it; loadgen is its
		// driver.
		err = db.QueryRowContext(ctx, `INSERT INTO gateways (area_id, name, driver_type, connection_config, scan_rate_ms, enabled)
			VALUES ($1, 'gw', 'MQTT', '{}', 1000, false) RETURNING id`, area).Scan(&gw)
	}
	if err != nil {
		return 0, 0, fmt.Errorf("gateway: %w", err)
	}
	// The latency probe's tag, made with the others: the historian loads a
	// gateway's tags once, and one made during the run would be seen late.
	if _, err = db.ExecContext(ctx, `INSERT INTO tags (gateway_id, code, alias, data_type, historize, sort_order)
		SELECT $1, 'probe', 'probe', 'REAL', true, 0 WHERE NOT EXISTS (SELECT 1 FROM tags WHERE gateway_id = $1 AND alias = 'probe')`, gw); err != nil {
		return 0, 0, fmt.Errorf("probe tag: %w", err)
	}
	var have int
	_ = db.QueryRowContext(ctx, `SELECT count(*) FROM tags WHERE gateway_id = $1 AND alias <> 'probe'`, gw).Scan(&have)
	if have < n {
		if _, err = db.ExecContext(ctx, `
			INSERT INTO tags (gateway_id, code, alias, data_type, historize, sort_order)
			SELECT $1, 'c' || lpad(i::text, 6, '0'), 't' || lpad(i::text, 6, '0'), 'REAL', true, i
			FROM generate_series($2::int + 1, $3::int) AS i`, gw, have, n); err != nil {
			return 0, 0, fmt.Errorf("tags: %w", err)
		}
	}
	return org, gw, nil
}

// ensureCalc makes (or keeps, or removes) the calculated tags: exactly n of
// them, on the area's gateway of calculated tags, reading the first n tags.
// The engine is asked to reload. It answers the calculated gateway (0 for
// none).
func ensureCalc(ctx context.Context, db *sql.DB, gw, n int, broker, user, pass string) (int, error) {
	var area, org int
	if err := db.QueryRowContext(ctx, `SELECT g.area_id, s.org_id FROM gateways g JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id WHERE g.id = $1`, gw).Scan(&area, &org); err != nil {
		return 0, err
	}
	var cgw int
	err := db.QueryRowContext(ctx, `SELECT id FROM gateways WHERE area_id = $1 AND driver_type = 'CALCULATED'`, area).Scan(&cgw)
	if err == sql.ErrNoRows {
		if n == 0 {
			return 0, nil
		}
		err = db.QueryRowContext(ctx, `INSERT INTO gateways (area_id, name, driver_type, connection_config, scan_rate_ms, enabled)
			VALUES ($1, 'calculated', 'CALCULATED', '{}', 1000, true) RETURNING id`, area).Scan(&cgw)
	}
	if err != nil {
		return 0, fmt.Errorf("calculated gateway: %w", err)
	}
	var have int
	_ = db.QueryRowContext(ctx, `SELECT count(*) FROM tags WHERE gateway_id = $1`, cgw).Scan(&have)
	if have != n {
		if _, err := db.ExecContext(ctx, `DELETE FROM tags WHERE gateway_id = $1`, cgw); err != nil {
			return 0, err
		}
		if n > 0 {
			if _, err := db.ExecContext(ctx, `
				WITH src AS (
					SELECT id, row_number() OVER (ORDER BY sort_order) AS i FROM tags
					WHERE gateway_id = $1 AND alias <> 'probe' ORDER BY sort_order LIMIT $3),
				made AS (
					INSERT INTO tags (gateway_id, code, alias, data_type, historize, eu_decimals, sort_order)
					SELECT $2, 'calc', 'calc_' || lpad(src.i::text, 6, '0'), 'REAL', true, 2, src.i FROM src
					RETURNING id, sort_order)
				INSERT INTO calculated_tags (tag_id, org_id, expression, inputs, bindings, trigger, period_ms)
				SELECT made.id, $4,
					CASE WHEN src.i % 10 = 0 THEN 'integral(t' || src.id || ', "15m")'
					     WHEN src.i % 4 = 0 THEN 'avg(t' || src.id || ', "5m")'
					     ELSE 't' || src.id || ' * 2 + 1' END,
					ARRAY[src.id], jsonb_build_object('t' || src.id, src.id),
					CASE WHEN src.i % 10 = 0 THEN 'periodic' ELSE 'on_change' END,
					CASE WHEN src.i % 10 = 0 THEN 60000 ELSE 0 END
				FROM made JOIN src ON src.i = made.sort_order`, gw, cgw, n, org); err != nil {
				return 0, fmt.Errorf("calculated tags: %w", err)
			}
		}
	}
	if n == 0 {
		_, _ = db.ExecContext(ctx, `DELETE FROM gateways WHERE id = $1`, cgw)
		cgw = 0
	}
	// The engine reloads every minute anyway; ask now.
	o := paho.NewClientOptions().AddBroker("tcp://" + broker).SetClientID(fmt.Sprintf("loadgen-calc-%d", os.Getpid())).
		SetUsername(user).SetPassword(pass)
	c := paho.NewClient(o)
	if t := c.Connect(); t.Wait() && t.Error() == nil {
		c.Publish("sys/command/calc-reload", 1, false, "reload").Wait()
		c.Disconnect(250)
	}
	log.Printf("%d calculated tags ready", n)
	return cgw, nil
}

func run(ctx context.Context, db *sql.DB, gw, org int, broker, user, pass string, nTags, rate, conns int,
	duration, drainMax time.Duration) result {
	ids := make([]int, nTags)
	rows, err := db.QueryContext(ctx, `SELECT id FROM tags WHERE gateway_id = $1 AND alias <> 'probe' ORDER BY sort_order LIMIT $2`, gw, nTags)
	if err != nil {
		log.Fatal(err)
	}
	for i := 0; rows.Next() && i < nTags; i++ {
		_ = rows.Scan(&ids[i])
	}
	_ = rows.Close()

	clients := make([]paho.Client, conns)
	for i := range clients {
		o := paho.NewClientOptions().AddBroker("tcp://" + broker).SetClientID(fmt.Sprintf("loadgen-%d-%d", os.Getpid(), i)).
			SetUsername(user).SetPassword(pass).SetCleanSession(true).SetMaxReconnectInterval(time.Second)
		c := paho.NewClient(o)
		if t := c.Connect(); t.Wait() && t.Error() != nil {
			log.Fatalf("MQTT: %v", t.Error())
		}
		clients[i] = c
	}
	var published int64
	// Samples carry millisecond time stamps: count from the millisecond
	// before, or those of the first one are missed.
	start := time.Now().Truncate(time.Millisecond).Add(-time.Millisecond)
	stop := time.Now().Add(duration)
	perConn := float64(rate) / float64(conns)
	var wg sync.WaitGroup
	for ci, c := range clients {
		wg.Add(1)
		go func(ci int, c paho.Client) {
			defer wg.Done()
			// Each connection walks its share of the tags; values change on
			// every publish so no deadband drops them.
			interval := time.Duration(float64(time.Second) / perConn)
			next := time.Now()
			k := ci
			for time.Now().Before(stop) {
				id := ids[k%nTags]
				alias := fmt.Sprintf("t%06d", k%nTags+1)
				k += conns
				// Each pass over the tags moves every value by 2% (wrapping
				// every 50 passes): above any default deadband, so every
				// value published is one the history must keep.
				v := 100 + 2*float64((k/nTags)%50)
				payload := fmt.Sprintf(`{"tag_id":%d,"org_id":%d,"v":%v,"ts":%d,"q":0}`, id, org, v, time.Now().UnixMilli())
				// QoS 1, as the drivers publish values.
				c.Publish(node(org).Measure(topics.Segment(alias)), 1, true, payload)
				atomic.AddInt64(&published, 1)
				next = next.Add(interval)
				if d := time.Until(next); d > 0 {
					time.Sleep(d)
				}
			}
		}(ci, c)
	}
	var probeID int
	if err := db.QueryRowContext(ctx, `SELECT id FROM tags WHERE gateway_id = $1 AND alias = 'probe'`, gw).Scan(&probeID); err != nil {
		log.Fatalf("probe tag: %v", err)
	}
	probeStop, probeOut := make(chan struct{}), make(chan []float64, 1)
	go func() { probeOut <- probe(ctx, db, clients[0], org, probeID, probeStop) }()
	// Sample the history's growth while publishing.
	var maxLag int64
	var storedDuring int64
	sampleDone := make(chan struct{})
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-sampleDone:
				return
			case <-t.C:
				var n int64
				_ = db.QueryRowContext(ctx, `SELECT count(*) FROM tag_history WHERE time > $1 AND tag_id = ANY(SELECT id FROM tags WHERE gateway_id = $2 AND alias <> 'probe')`,
					start, gw).Scan(&n)
				lag := atomic.LoadInt64(&published) - n
				if lag > maxLag {
					maxLag = lag
				}
				storedDuring = n
				log.Printf("published %d, stored %d, backlog %d", atomic.LoadInt64(&published), n, lag)
			}
		}
	}()
	wg.Wait()
	elapsed := time.Since(start)
	close(sampleDone)
	stored, drain := waitDrain(ctx, db, gw, start, published, drainMax)
	for _, c := range clients {
		c.Disconnect(250)
	}
	close(probeStop)
	lat := <-probeOut
	res := result{Tags: nTags, Rate: rate, DurationS: elapsed.Seconds(), Published: published,
		PublishedPerS: float64(published) / elapsed.Seconds(), Stored: stored,
		StoredPerS: float64(storedDuring) / elapsed.Seconds(), MaxLag: maxLag, DrainS: drain.Seconds(),
		Lost: published - stored}
	if len(lat) > 0 {
		res.LatencyP50Ms, res.LatencyP95Ms, res.LatencyP99Ms = pct(lat, 50), pct(lat, 95), pct(lat, 99)
	}
	return res
}

// waitDrain waits until everything published is stored, or nothing more
// arrives for ten seconds (the rest is lost); it returns what was stored and
// how long catching up took.
func waitDrain(ctx context.Context, db *sql.DB, gw int, start time.Time, published int64, drainMax time.Duration) (int64, time.Duration) {
	drainStart := time.Now()
	var stored, last int64
	lastProgress := time.Now()
	for time.Since(drainStart) < drainMax {
		_ = db.QueryRowContext(ctx, `SELECT count(*) FROM tag_history WHERE time > $1 AND tag_id = ANY(SELECT id FROM tags WHERE gateway_id = $2 AND alias <> 'probe')`,
			start, gw).Scan(&stored)
		if stored >= published {
			lastProgress = time.Now()
			break
		}
		if stored > last {
			last, lastProgress = stored, time.Now()
		} else if time.Since(lastProgress) > 10*time.Second {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	return stored, lastProgress.Sub(drainStart)
}

// probe measures publish-to-history latency: every two seconds a unique
// value to a tag of its own, then the history polled until it is there.
func probe(ctx context.Context, db *sql.DB, c paho.Client, org, tagID int, stop <-chan struct{}) []float64 {
	var out []float64
	seq := 0
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			sort.Float64s(out)
			return out
		case <-t.C:
		}
		seq++
		sent := time.Now()
		// Unique across runs: a value an earlier run left would be found at once.
		v := float64(sent.UnixMilli()%1e9) + float64(seq)/1000
		c.Publish(node(org).Measure("probe"), 1, true,
			fmt.Sprintf(`{"tag_id":%d,"org_id":%d,"v":%v,"ts":%d,"q":0}`, tagID, org, v, sent.UnixMilli()))
		for time.Since(sent) < 60*time.Second {
			var n int
			_ = db.QueryRowContext(ctx, `SELECT count(*) FROM tag_history WHERE tag_id = $1 AND value = $2`, tagID, v).Scan(&n)
			if n > 0 {
				out = append(out, float64(time.Since(sent).Microseconds())/1000)
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

func pct(s []float64, p float64) float64 {
	i := int(math.Ceil(p/100*float64(len(s)))) - 1
	if i < 0 {
		i = 0
	}
	return s[i]
}
