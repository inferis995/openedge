package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

// ids are the records the users open, read from the database.
type ids struct {
	org                                         int
	orders, running, lots, finished, ncs, capas []int64
	batches                                     []int64
	machines, chars, operators                  []int
	connector, profile                          int
}

func loadIDs(ctx context.Context, db *sql.DB) (*ids, error) {
	x := &ids{}
	if err := db.QueryRowContext(ctx, `SELECT id FROM organizations WHERE name = 'Carico'`).Scan(&x.org); err != nil {
		return nil, fmt.Errorf("no organization Carico: seed first (%w)", err)
	}
	q64 := func(dst *[]int64, q string) error {
		return db.QueryRowContext(ctx, `SELECT array_agg(id) FROM (`+q+`) s`, x.org).Scan(pq.Array(dst))
	}
	q32 := func(dst *[]int, q string) error {
		var v []int64
		if err := db.QueryRowContext(ctx, `SELECT array_agg(id) FROM (`+q+`) s`, x.org).Scan(pq.Array(&v)); err != nil {
			return err
		}
		for _, i := range v {
			*dst = append(*dst, int(i))
		}
		return nil
	}
	for _, f := range []func() error{
		func() error {
			return q64(&x.orders, `SELECT id FROM production_orders WHERE org_id = $1 ORDER BY random() LIMIT 2000`)
		},
		func() error {
			return q64(&x.running, `SELECT id FROM production_orders WHERE org_id = $1 AND status IN ('running','paused')`)
		},
		func() error {
			return q64(&x.lots, `SELECT id FROM lots WHERE org_id = $1 AND kind = 'raw' ORDER BY random() LIMIT 2000`)
		},
		func() error {
			return q64(&x.finished, `SELECT id FROM lots WHERE org_id = $1 AND kind = 'finished' ORDER BY random() LIMIT 2000`)
		},
		func() error {
			return q64(&x.ncs, `SELECT id FROM quality_nc WHERE org_id = $1 ORDER BY random() LIMIT 2000`)
		},
		func() error {
			return q64(&x.capas, `SELECT id FROM quality_capa WHERE org_id = $1 ORDER BY random() LIMIT 500`)
		},
		func() error {
			return q64(&x.batches, `SELECT id FROM batches WHERE org_id = $1 ORDER BY random() LIMIT 500`)
		},
		func() error {
			return q32(&x.machines, `SELECT id FROM assets WHERE org_id = $1 AND equipment_type = 'press'`)
		},
		func() error {
			return q32(&x.chars, `SELECT id FROM quality_characteristics WHERE org_id = $1`)
		},
		func() error {
			return q32(&x.operators, `SELECT id FROM labor_operators WHERE org_id = $1`)
		},
		func() error {
			return db.QueryRowContext(ctx, `SELECT id FROM erp_connectors WHERE org_id = $1 LIMIT 1`, x.org).Scan(&x.connector)
		},
		func() error {
			return db.QueryRowContext(ctx, `SELECT id FROM oee_profiles WHERE org_id = $1 ORDER BY id LIMIT 1`, x.org).Scan(&x.profile)
		},
	} {
		if err := f(); err != nil {
			return nil, err
		}
	}
	return x, nil
}

// endpoint is one thing a user does: a GET (or a POST of a body) whose
// path is made from the ids.
type endpoint struct {
	name   string
	group  string // list, detail, dashboard, report, panel, export
	weight int
	method string
	path   func(r *rand.Rand, x *ids) string
	body   func(r *rand.Rand, x *ids) interface{}
}

func pick64(r *rand.Rand, v []int64) int64 { return v[r.Intn(len(v))] }
func pick(r *rand.Rand, v []int) int       { return v[r.Intn(len(v))] }

func get(name, group string, weight int, path func(r *rand.Rand, x *ids) string) endpoint {
	return endpoint{name: name, group: group, weight: weight, method: "GET", path: path}
}

func static(p string) func(*rand.Rand, *ids) string {
	return func(*rand.Rand, *ids) string { return p }
}

func period(days int) string {
	to := time.Now().UTC()
	return "from=" + to.Add(-time.Duration(days)*24*time.Hour).Format(time.RFC3339) + "&to=" + to.Format(time.RFC3339)
}

//nolint:funlen // the list of what the pages call
func endpoints() []endpoint {
	mesReport := func(kind string, offset int, sections ...string) func(*rand.Rand, *ids) interface{} {
		return func(*rand.Rand, *ids) interface{} {
			var secs []map[string]string
			for _, s := range sections {
				secs = append(secs, map[string]string{"type": s, "title": s})
			}
			return map[string]interface{}{"period": map[string]interface{}{"kind": kind, "offset": offset},
				"definition": map[string]interface{}{"title": "Carico", "sections": secs}}
		}
	}
	return []endpoint{
		// Production orders.
		get("orders list", "list", 6, static("/api/production-orders")),
		get("orders list running", "list", 3, static("/api/production-orders?status=running,paused")),
		get("orders list search", "list", 2, func(r *rand.Rand, _ *ids) string {
			return fmt.Sprintf("/api/production-orders?q=OP-0%d", 1000+r.Intn(8000))
		}),
		get("orders list custom filter", "list", 2, func(r *rand.Rand, _ *ids) string {
			return fmt.Sprintf("/api/production-orders?cf.cliente=cliente_%02d", 1+r.Intn(20))
		}),
		get("orders list custom sort", "list", 1, static("/api/production-orders?sort=-cf.cavita")),
		get("order detail", "detail", 6, func(r *rand.Rand, x *ids) string {
			return fmt.Sprintf("/api/production-orders/%d", pick64(r, x.orders))
		}),
		get("order operations", "detail", 3, func(r *rand.Rand, x *ids) string {
			return fmt.Sprintf("/api/production-orders/%d/operations", pick64(r, x.orders))
		}),
		get("order events", "detail", 2, func(r *rand.Rand, x *ids) string {
			return fmt.Sprintf("/api/production-orders/%d/events", pick64(r, x.orders))
		}),
		get("articles list", "list", 1, static("/api/articles")),
		get("machines", "list", 2, static("/api/uns/machines")),
		// Operator panel (the tablet at the machine, every few seconds).
		get("panel current order", "panel", 6, func(r *rand.Rand, x *ids) string {
			return fmt.Sprintf("/api/production-orders/current?asset_id=%d", pick(r, x.machines))
		}),
		get("panel current operation", "panel", 6, func(r *rand.Rand, x *ids) string {
			return fmt.Sprintf("/api/production-orders/current-operation?asset_id=%d", pick(r, x.machines))
		}),
		get("panel stops to justify", "panel", 4, func(r *rand.Rand, x *ids) string {
			return fmt.Sprintf("/api/downtime/events?asset_id=%d&unjustified=true", pick(r, x.machines))
		}),
		get("panel samples due", "panel", 4, func(r *rand.Rand, x *ids) string {
			return fmt.Sprintf("/api/quality/due?asset_id=%d", pick(r, x.machines))
		}),
		get("panel crew", "panel", 4, func(r *rand.Rand, x *ids) string {
			return fmt.Sprintf("/api/labor/current?asset_id=%d", pick(r, x.machines))
		}),
		get("panel machine queue", "panel", 3, func(r *rand.Rand, x *ids) string {
			return fmt.Sprintf("/api/scheduling/machines/%d/queue", pick(r, x.machines))
		}),
		get("panel reasons", "panel", 2, static("/api/downtime/reasons")),
		// Downtime.
		get("downtime list", "list", 4, static("/api/downtime/events")),
		get("downtime list machine", "list", 2, func(r *rand.Rand, x *ids) string {
			return fmt.Sprintf("/api/downtime/events?asset_id=%d", pick(r, x.machines))
		}),
		get("downtime detail", "detail", 1, func(r *rand.Rand, x *ids) string {
			return fmt.Sprintf("/api/downtime/events?limit=1&asset_id=%d", pick(r, x.machines))
		}),
		get("downtime pareto 7d", "dashboard", 3, func(*rand.Rand, *ids) string { return "/api/downtime/pareto?group_by=reason&" + period(7) }),
		get("downtime pareto 30d machine", "dashboard", 2, func(*rand.Rand, *ids) string {
			return "/api/downtime/pareto?group_by=machine&" + period(30)
		}),
		get("downtime pareto 365d", "dashboard", 1, func(*rand.Rand, *ids) string { return "/api/downtime/pareto?group_by=reason&" + period(365) }),
		get("downtime reliability 30d", "dashboard", 2, func(*rand.Rand, *ids) string { return "/api/downtime/reliability?" + period(30) }),
		// SPC.
		get("spc characteristics", "list", 2, static("/api/quality/characteristics")),
		get("spc chart", "detail", 4, func(r *rand.Rand, x *ids) string {
			return fmt.Sprintf("/api/quality/characteristics/%d/chart", pick(r, x.chars))
		}),
		get("spc chart 365d", "detail", 1, func(r *rand.Rand, x *ids) string {
			return fmt.Sprintf("/api/quality/characteristics/%d/chart?%s", pick(r, x.chars), period(365))
		}),
		// Traceability.
		get("lots list", "list", 3, static("/api/traceability/lots")),
		get("lots search", "list", 2, func(r *rand.Rand, _ *ids) string {
			return fmt.Sprintf("/api/traceability/lots?q=MP-00%d", 10000+r.Intn(80000))
		}),
		get("lot detail", "detail", 3, func(r *rand.Rand, x *ids) string {
			return fmt.Sprintf("/api/traceability/lots/%d", pick64(r, x.lots))
		}),
		get("lot trace forward", "detail", 2, func(r *rand.Rand, x *ids) string {
			return fmt.Sprintf("/api/traceability/lots/%d/trace?direction=forward", pick64(r, x.lots))
		}),
		get("lot trace backward", "detail", 2, func(r *rand.Rand, x *ids) string {
			return fmt.Sprintf("/api/traceability/lots/%d/trace?direction=backward", pick64(r, x.finished))
		}),
		// Non-conformities and CAPA.
		get("nc list", "list", 4, static("/api/nc")),
		get("nc list open", "list", 2, static("/api/nc?status=open,investigating,disposition,approved")),
		get("nc detail", "detail", 3, func(r *rand.Rand, x *ids) string { return fmt.Sprintf("/api/nc/%d", pick64(r, x.ncs)) }),
		get("nc kpis", "dashboard", 2, static("/api/nc/kpis")),
		get("nc pareto defect", "dashboard", 2, static("/api/nc/pareto?group_by=defect")),
		get("capa list", "list", 2, static("/api/capa")),
		get("capa detail", "detail", 1, func(r *rand.Rand, x *ids) string { return fmt.Sprintf("/api/capa/%d", pick64(r, x.capas)) }),
		// Labor.
		get("labor entries", "list", 3, static("/api/labor/entries")),
		get("labor entries operator", "list", 1, func(r *rand.Rand, x *ids) string {
			return fmt.Sprintf("/api/labor/entries?operator_id=%d", pick(r, x.operators))
		}),
		get("labor summary", "dashboard", 2, static("/api/labor/summary")),
		get("labor efficiency order", "detail", 2, func(r *rand.Rand, x *ids) string {
			return fmt.Sprintf("/api/labor/efficiency?order_id=%d", pick64(r, x.orders))
		}),
		// Batches.
		get("batches list", "list", 2, static("/api/batches")),
		get("batch detail", "detail", 2, func(r *rand.Rand, x *ids) string { return fmt.Sprintf("/api/batches/%d", pick64(r, x.batches)) }),
		get("batch record", "detail", 1, func(r *rand.Rand, x *ids) string {
			return fmt.Sprintf("/api/batches/%d/record", pick64(r, x.batches))
		}),
		// Scheduling.
		get("scheduling status", "dashboard", 2, static("/api/scheduling/status")),
		get("scheduling plans", "list", 1, static("/api/scheduling/plans")),
		// OEE and ERP.
		get("oee snapshot", "dashboard", 2, static("/api/oee")),
		get("oee loss tree", "dashboard", 1, func(_ *rand.Rand, x *ids) string {
			return fmt.Sprintf("/api/oee/loss-tree?profile_id=%d&%s", x.profile, period(30))
		}),
		get("erp connectors", "list", 1, static("/api/erp/connectors")),
		get("erp runs", "list", 1, func(_ *rand.Rand, x *ids) string { return fmt.Sprintf("/api/erp/connectors/%d/runs", x.connector) }),
		// Exports and reports (rare, heavy).
		get("csv orders export", "export", 1, static("/api/custom-fields/export/production_order")),
		get("csv labor export", "export", 1, static("/api/labor/entries.csv")),
		get("erp export csv", "export", 1, func(_ *rand.Rand, x *ids) string {
			return fmt.Sprintf("/api/erp/connectors/%d/export.csv", x.connector)
		}),
		{name: "report shift (pdf)", group: "report", weight: 1, method: "POST", path: static("/api/reports/preview"),
			body: mesReport("day", -1, "mes_orders", "mes_downtime", "mes_spc", "mes_oee")},
		{name: "report month (pdf)", group: "report", weight: 1, method: "POST", path: static("/api/reports/preview"),
			body: mesReport("month", -1, "mes_orders", "mes_downtime")},
		get("8D pdf", "report", 1, func(r *rand.Rand, x *ids) string { return fmt.Sprintf("/api/capa/%d/8d.pdf", pick64(r, x.capas)) }),
		get("batch record pdf", "report", 1, func(r *rand.Rand, x *ids) string {
			return fmt.Sprintf("/api/batches/%d/report.pdf", pick64(r, x.batches))
		}),
	}
}

type stat struct {
	name, group string
	lat         []time.Duration
	errors      int
	bytes       int64
	lastErr     string
}

type result struct {
	Name   string  `json:"name"`
	Group  string  `json:"group"`
	N      int     `json:"n"`
	Errors int     `json:"errors"`
	P50    float64 `json:"p50_ms"`
	P95    float64 `json:"p95_ms"`
	P99    float64 `json:"p99_ms"`
	Max    float64 `json:"max_ms"`
	KB     float64 `json:"avg_kb"`
}

func pct(v []time.Duration, p float64) float64 {
	if len(v) == 0 {
		return 0
	}
	i := int(float64(len(v)-1) * p)
	return float64(v[i].Microseconds()) / 1000
}

//nolint:gocyclo,funlen // set up, run, report
func bench(db *sql.DB, c *config) error {
	ctx := context.Background()
	x, err := loadIDs(ctx, db)
	if err != nil {
		return err
	}
	api, err := login(c.api, c.user, c.pass)
	if err != nil {
		return err
	}
	api.org = x.org
	log.Printf("organization %d: %d machines, %d running orders", x.org, len(x.machines), len(x.running))

	// The scheduler on the released orders, before the users come.
	sched := timeScheduler(api)

	eps := endpoints()
	if c.only != "" || c.skip != "" {
		var keep []endpoint
		for _, e := range eps {
			if (c.only == "" || strings.Contains(e.name, c.only)) && (c.skip == "" || !strings.Contains(e.name, c.skip)) {
				keep = append(keep, e)
			}
		}
		eps = keep
	}
	stats := make([]*stat, len(eps))
	var wheel []int
	for i, e := range eps {
		stats[i] = &stat{name: e.name, group: e.group}
		for k := 0; k < e.weight; k++ {
			wheel = append(wheel, i)
		}
	}
	var mu sync.Mutex
	stop := make(chan struct{})
	feeder, err := startCounters(ctx, db, c.mqtt, x, stop)
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	var total int64
	start := time.Now()
	for u := 0; u < c.users; u++ {
		wg.Add(1)
		go func(u int) {
			defer wg.Done()
			r := rand.New(rand.NewSource(int64(u) + 1))
			for time.Since(start) < c.duration {
				i := wheel[r.Intn(len(wheel))]
				e := eps[i]
				var body interface{}
				if e.body != nil {
					body = e.body(r, x)
				}
				d, n, err := timed(api, e.method, e.path(r, x), body)
				atomic.AddInt64(&total, 1)
				mu.Lock()
				s := stats[i]
				if err != nil {
					s.errors++
					s.lastErr = err.Error()
				} else {
					s.lat = append(s.lat, d)
					s.bytes += n
				}
				mu.Unlock()
				// Think time: a person reads what they opened.
				time.Sleep(time.Duration(200+r.Intn(800)) * time.Millisecond)
			}
		}(u)
	}
	wg.Wait()
	close(stop)
	elapsed := time.Since(start)
	counted := feeder.wait(ctx, db, x)

	var out []result
	for _, s := range stats {
		sort.Slice(s.lat, func(a, b int) bool { return s.lat[a] < s.lat[b] })
		r := result{Name: s.name, Group: s.group, N: len(s.lat), Errors: s.errors, P50: pct(s.lat, .5), P95: pct(s.lat, .95), P99: pct(s.lat, .99)}
		if len(s.lat) > 0 {
			r.Max = float64(s.lat[len(s.lat)-1].Microseconds()) / 1000
			r.KB = float64(s.bytes) / float64(len(s.lat)) / 1024
		}
		out = append(out, r)
		if s.errors > 0 {
			log.Printf("%s: %d errors, last: %s", s.name, s.errors, s.lastErr)
		}
	}
	fmt.Printf("\n%d users for %s: %d requests (%.1f/s)\n\n", c.users, elapsed.Round(time.Second), total, float64(total)/elapsed.Seconds())
	fmt.Printf("| Endpoint | Kind | n | p50 ms | p95 ms | p99 ms | max ms | KB |\n|---|---|---:|---:|---:|---:|---:|---:|\n")
	for _, r := range out {
		fmt.Printf("| %s | %s | %d | %.0f | %.0f | %.0f | %.0f | %.0f |\n", r.Name, r.Group, r.N, r.P50, r.P95, r.P99, r.Max, r.KB)
	}
	fmt.Printf("\nScheduler: %s\n", sched)
	fmt.Printf("Counters: %s\n", counted)
	if c.jsonOut != "" {
		raw, _ := json.MarshalIndent(map[string]interface{}{"results": out, "scheduler": sched, "counters": counted,
			"users": c.users, "seconds": elapsed.Seconds(), "requests": total}, "", "  ")
		if err := os.WriteFile(c.jsonOut, raw, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func timed(c *client, method, path string, body interface{}) (time.Duration, int64, error) {
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = strings.NewReader(string(raw))
	}
	req, err := http.NewRequestWithContext(context.Background(), method, c.base+path, rd)
	if err != nil {
		return 0, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("X-Organization-ID", strconv.Itoa(c.org))
	req.Header.Set("Content-Type", "application/json")
	t := time.Now()
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, 0, err
	}
	n, _ := io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	d := time.Since(t)
	if resp.StatusCode >= 400 {
		return d, n, fmt.Errorf("%s %s: %d", method, path, resp.StatusCode)
	}
	return d, n, nil
}

// timeScheduler computes a plan of the released orders (earliest due date,
// forward) three times and reports how long each took and its size.
func timeScheduler(api *client) string {
	var parts []string
	for i := 0; i < 3; i++ {
		var plan struct {
			Plan struct {
				ID int64 `json:"id"`
			} `json:"plan"`
			KPI struct {
				Scheduled   int `json:"scheduled"`
				Unscheduled int `json:"unscheduled"`
			} `json:"kpi"`
		}
		t := time.Now()
		_, err := api.do("POST", "/api/scheduling/plans", map[string]string{"name": fmt.Sprintf("Carico %d", i+1), "rule": "edd", "direction": "forward"}, &plan)
		d := time.Since(t)
		if err != nil {
			return "error: " + err.Error()
		}
		t = time.Now()
		_, _ = api.do("GET", fmt.Sprintf("/api/scheduling/plans/%d", plan.Plan.ID), nil, nil)
		g := time.Since(t)
		parts = append(parts, fmt.Sprintf("computed in %d ms (%d operations placed, %d not), read in %d ms", d.Milliseconds(),
			plan.KPI.Scheduled, plan.KPI.Unscheduled, g.Milliseconds()))
		if i == 2 {
			t = time.Now()
			_, err = api.do("POST", fmt.Sprintf("/api/scheduling/plans/%d/publish", plan.Plan.ID), map[string]string{}, nil)
			if err != nil {
				parts = append(parts, "publish: "+err.Error())
			} else {
				parts = append(parts, fmt.Sprintf("published in %d ms", time.Since(t).Milliseconds()))
			}
		}
	}
	return strings.Join(parts, "; ")
}

// counters publishes the machines' counters on the Unified Namespace as
// their drivers would: every second each running order's machine makes one
// to three pieces (one in twenty scrap), and a machine in ten stops for a
// minute once during the run.
type counters struct {
	published int64
	before    float64
	start     time.Time
}

func startCounters(ctx context.Context, db *sql.DB, broker string, x *ids, stop chan struct{}) (*counters, error) {
	type mach struct {
		id                          int
		node                        topics.Node
		good, total, scrap, run     int
		goodA, totalA, scrapA, runA string
	}
	rows, err := db.QueryContext(ctx, `
		SELECT a.id, s.name, ar.name, a.line, a.name, o.good_tag_id, o.total_tag_id, o.scrap_tag_id,
			(SELECT t.id FROM tags t WHERE t.code = a.id || '.marcia'),
			tg.alias, tt.alias, ts.alias, (SELECT t.alias FROM tags t WHERE t.code = a.id || '.marcia')
		FROM production_orders o JOIN assets a ON a.id = o.asset_id JOIN areas ar ON ar.id = a.area_id JOIN sites s ON s.id = ar.site_id
		JOIN tags tg ON tg.id = o.good_tag_id JOIN tags tt ON tt.id = o.total_tag_id JOIN tags ts ON ts.id = o.scrap_tag_id
		WHERE o.org_id = $1 AND o.status = 'running'`, x.org)
	if err != nil {
		return nil, err
	}
	var ms []mach
	for rows.Next() {
		var m mach
		var site, area, line, name string
		if err = rows.Scan(&m.id, &site, &area, &line, &name, &m.good, &m.total, &m.scrap, &m.run, &m.goodA, &m.totalA, &m.scrapA, &m.runA); err != nil {
			_ = rows.Close()
			return nil, err
		}
		m.node = topics.Placement{OrgID: x.org, Equipment: &topics.Equipment{Site: site, Area: area, Line: line, Name: name}}.Node()
		ms = append(ms, m)
	}
	_ = rows.Close()
	f := &counters{start: time.Now()}
	opts := paho.NewClientOptions().AddBroker("tcp://" + broker).SetClientID(fmt.Sprintf("mesload-%d", time.Now().UnixNano()))
	cl := paho.NewClient(opts)
	if t := cl.Connect(); t.Wait() && t.Error() != nil {
		return nil, t.Error()
	}
	good, total, scrap := make([]float64, len(ms)), make([]float64, len(ms)), make([]float64, len(ms))
	base := float64((time.Now().Unix() - 1_700_000_000) * 4)
	for i := range ms {
		good[i], total[i], scrap[i] = base, base, base
	}
	pub := func(m *mach, alias string, tag int, v interface{}) {
		payload := fmt.Sprintf(`{"tag_id":%d,"org_id":%d,"v":%v,"ts":%d,"q":0}`, tag, x.org, v, time.Now().UnixMilli())
		cl.Publish(m.node.Measure(topics.Segment(alias)), 0, true, payload)
	}
	// The starting values; once applied (a counter's first reading is its
	// baseline, a jump from what an earlier run left is counted), what the
	// operations accumulated so far is the reference.
	for i := range ms {
		m := &ms[i]
		pub(m, m.goodA, m.good, good[i])
		pub(m, m.totalA, m.total, total[i])
		pub(m, m.scrapA, m.scrap, scrap[i])
		pub(m, m.runA, m.run, true)
	}
	time.Sleep(10 * time.Second)
	f.before = accumulated(ctx, db, x.org)
	go func() {
		defer cl.Disconnect(250)
		t := time.NewTicker(time.Second)
		defer t.Stop()
		tick := 0
		for {
			select {
			case <-stop:
				return
			case <-t.C:
			}
			tick++
			for i := range ms {
				m := &ms[i]
				stopped := i%10 == 0 && tick >= 30+i%60 && tick < 90+i%60
				pub(m, m.runA, m.run, !stopped)
				if stopped {
					continue
				}
				n := float64(1 + (tick+i)%3)
				total[i] += n
				if (tick+i)%20 == 0 {
					scrap[i]++
					good[i] += n - 1
				} else {
					good[i] += n
				}
				atomic.AddInt64(&f.published, int64(n))
				pub(m, m.goodA, m.good, good[i])
				pub(m, m.totalA, m.total, total[i])
				pub(m, m.scrapA, m.scrap, scrap[i])
			}
		}
	}()
	return f, nil
}

// accumulated is what the running operations' total counters counted.
func accumulated(ctx context.Context, db *sql.DB, org int) float64 {
	var v float64
	_ = db.QueryRowContext(ctx, `SELECT COALESCE(sum(c.accumulated), 0) FROM production_operation_counters c
		JOIN production_order_operations op ON op.id = c.operation_id WHERE op.org_id = $1 AND op.status = 'running' AND c.role = 'total'`,
		org).Scan(&v)
	return v
}

// wait gives the runtime a few seconds to apply the last values and says
// how many of the published pieces the running orders counted.
func (f *counters) wait(ctx context.Context, db *sql.DB, x *ids) string {
	time.Sleep(5 * time.Second)
	after := accumulated(ctx, db, x.org)
	var stops int
	_ = db.QueryRowContext(ctx, `SELECT count(*) FROM downtime_events WHERE org_id = $1 AND start_at >= $2`, x.org, f.start).Scan(&stops)
	pub := atomic.LoadInt64(&f.published)
	return fmt.Sprintf("%d pieces published, %.0f counted on the running operations (%.1f %%), %d stops detected", pub, after-f.before,
		100*(after-f.before)/float64(max(pub, 1)), stops)
}

// explain prints the statements that took the most time, with their mean
// and calls (pg_stat_statements).
func explain(db *sql.DB) error {
	rows, err := db.QueryContext(context.Background(), `SELECT calls, round(mean_exec_time::numeric, 1), round(total_exec_time::numeric), left(regexp_replace(query, '\s+', ' ', 'g'), 220)
		FROM pg_stat_statements WHERE query NOT ILIKE '%pg_stat_statements%' ORDER BY total_exec_time DESC LIMIT 40`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var calls int64
		var mean, total float64
		var q string
		if err := rows.Scan(&calls, &mean, &total, &q); err != nil {
			return err
		}
		fmt.Printf("%8d calls %9.1f ms mean %9.0f ms total  %s\n", calls, mean, total, q)
	}
	return rows.Err()
}
