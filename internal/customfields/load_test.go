package customfields_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
)

// TestLoadOrders measures the lists of docs/modules/CUSTOM_FIELDS.md ("Performance"):
// 100,000 orders of one organization (and 20,000 of another) with 20 custom
// fields each, then filters, sorts and searches as the orders page does
// (LIMIT 200). Run it by hand:
//
//	OPENEDGE_TEST_DSN=… OPENEDGE_CF_LOAD=1 go test -run TestLoadOrders -v -timeout 30m ./internal/customfields/
//
// OPENEDGE_CF_LOAD_ROWS changes the number of orders.
func TestLoadOrders(t *testing.T) {
	if os.Getenv("OPENEDGE_CF_LOAD") == "" {
		t.Skip("OPENEDGE_CF_LOAD not set: a load test, run by hand")
	}
	rows := 100000
	if v := os.Getenv("OPENEDGE_CF_LOAD_ROWS"); v != "" {
		_, _ = fmt.Sscan(v, &rows)
	}
	conn := testDB(t)
	ctx := context.Background()
	s := customfields.New(conn)
	opts := func(vals ...string) []customfields.Option {
		out := make([]customfields.Option, len(vals))
		for i, v := range vals {
			out[i] = customfields.Option{Value: v, Label: strings.ToUpper(v[:1]) + v[1:]}
		}
		return out
	}
	defs := []customfields.Definition{
		{Key: "colore", Type: customfields.TypeChoice, Options: opts("rosso", "verde", "blu", "nero", "bianco", "giallo", "grigio", "naturale")},
		{Key: "priorita", Type: customfields.TypeChoice, Options: opts("alta", "media", "bassa")},
		{Key: "reparto", Type: customfields.TypeChoice, Options: opts("stampaggio", "montaggio", "verniciatura", "collaudo", "imballo")},
		{Key: "turno", Type: customfields.TypeChoice, Options: opts("primo", "secondo", "terzo")},
		{Key: "materiale", Type: customfields.TypeChoice, Options: opts("pp", "abs", "pa6", "pc", "pom", "pbt")},
		{Key: "peso", Type: customfields.TypeNumber},
		{Key: "spessore", Type: customfields.TypeNumber},
		{Key: "temperatura", Type: customfields.TypeNumber},
		{Key: "pressione", Type: customfields.TypeNumber},
		{Key: "costo", Type: customfields.TypeNumber},
		{Key: "cliente", Type: customfields.TypeText},
		{Key: "commessa", Type: customfields.TypeText},
		{Key: "disegno", Type: customfields.TypeText},
		{Key: "note", Type: customfields.TypeText},
		{Key: "consegna", Type: customfields.TypeDate},
		{Key: "collaudo", Type: customfields.TypeDate},
		{Key: "urgente", Type: customfields.TypeBoolean},
		{Key: "campionatura", Type: customfields.TypeBoolean},
		{Key: "cavita", Type: customfields.TypeInteger},
		{Key: "finiture", Type: customfields.TypeMultiChoice, Options: opts("lucida", "satinata", "goffrata", "verniciata")},
	}
	for _, d := range defs {
		d.Entity, d.Label = customfields.ProductionOrder, d.Key
		create(t, s, 1, d)
	}
	gen := func(org, n int) time.Duration {
		start := time.Now()
		mustExec(t, conn, `INSERT INTO production_orders (org_id, code, item, status, created_at, custom)
			SELECT $1::int, 'OP-' || $1::text || '-' || g, 'ART-' || (g % 500),
				(ARRAY['planned','released','running','completed','closed'])[1 + g % 5], NOW() - make_interval(mins => g),
				jsonb_build_object(
					'colore', (ARRAY['rosso','verde','blu','nero','bianco','giallo','grigio','naturale'])[1 + g % 8],
					'priorita', (ARRAY['alta','media','bassa'])[1 + g % 3],
					'reparto', (ARRAY['stampaggio','montaggio','verniciatura','collaudo','imballo'])[1 + g % 5],
					'turno', (ARRAY['primo','secondo','terzo'])[1 + g % 3],
					'materiale', (ARRAY['pp','abs','pa6','pc','pom','pbt'])[1 + g % 6],
					'peso', round((g % 10000) / 10.0, 1), 'spessore', (g % 37) / 10.0, 'temperatura', 180 + g % 90,
					'pressione', 50 + (g * 7) % 300, 'costo', round(((g * 13) % 100000) / 100.0, 2),
					'cliente', 'Cliente ' || (g % 2000), 'commessa', 'C-' || (2026000 + g), 'disegno', 'DIS-' || (g % 3000) || '-R' || (g % 7),
					'note', 'Ordine ' || g || ' per il lotto ' || (g % 977),
					'consegna', to_char(DATE '2026-01-01' + (g % 365), 'YYYY-MM-DD'),
					'collaudo', to_char(DATE '2026-01-01' + (g % 400), 'YYYY-MM-DD'),
					'urgente', g % 10 = 0, 'campionatura', g % 4 = 0, 'cavita', 1 + g % 16,
					'finiture', CASE WHEN g % 3 = 0 THEN '["lucida","goffrata"]'::jsonb ELSE '["satinata"]'::jsonb END)
			FROM generate_series(1, $2) g`, org, n)
		return time.Since(start)
	}
	took := gen(1, rows)
	gen(2, rows/5)
	mustExec(t, conn, `ANALYZE production_orders`)
	mustExec(t, conn, `ANALYZE custom_field_values`)
	var values int
	_ = conn.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM custom_field_values`).Scan(&values)
	var tableSize, valuesSize string
	_ = conn.QueryRowContext(context.Background(), `SELECT pg_size_pretty(pg_total_relation_size('production_orders')), pg_size_pretty(pg_total_relation_size('custom_field_values'))`).
		Scan(&tableSize, &valuesSize)
	t.Logf("%d orders with 20 fields written in %s (%.0f orders/s, the trigger included); %d typed values; orders %s, values %s",
		rows, took.Round(time.Millisecond), float64(rows)/took.Seconds(), values, tableSize, valuesSize)

	all, _ := s.Definitions(ctx, 1, customfields.ProductionOrder, false)
	type result struct {
		name   string
		median time.Duration
		max    time.Duration
		n      int
	}
	var results []result
	run := func(name string, v url.Values, q string) {
		cl, err := customfields.Build(all, customfields.RoleAdmin, customfields.ProductionOrder, "o", "$1", 3, customfields.ParseQuery(v, q))
		if err != nil {
			t.Fatal(err)
		}
		search := `$2 = '' OR o.code ILIKE '%' || $2 || '%' OR o.item ILIKE '%' || $2 || '%'`
		if cl.Search != "" {
			search += " OR " + cl.Search
		}
		order := `CASE o.status WHEN 'running' THEN 0 WHEN 'released' THEN 2 WHEN 'planned' THEN 3 ELSE 4 END, o.created_at DESC, o.id DESC`
		if cl.Order != "" {
			order = cl.Order + ", o.id DESC"
		}
		query := `SELECT o.id, o.code, o.custom FROM production_orders o WHERE o.org_id = $1 AND (` + search + `)` + cl.Where +
			` ORDER BY ` + order + ` LIMIT 200`
		args := append([]interface{}{1, q}, cl.Args...)
		var times []time.Duration
		n := 0
		for i := 0; i < 7; i++ {
			start := time.Now()
			r, err := conn.QueryContext(context.Background(), query, args...)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			n = 0
			for r.Next() {
				n++
			}
			_ = r.Close()
			times = append(times, time.Since(start))
		}
		times = times[1:] // the first warms the cache
		sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
		results = append(results, result{name, times[len(times)/2], times[len(times)-1], n})
	}
	run("no filter (the page as it opens)", url.Values{}, "")
	run("choice = rosso", url.Values{"cf.colore": {"rosso"}}, "")
	run("choice = rosso | blu, boolean urgent", url.Values{"cf.colore": {"rosso|blu"}, "cf.urgente": {"true"}}, "")
	run("number between 100 and 120", url.Values{"cf.peso.min": {"100"}, "cf.peso.max": {"120"}}, "")
	run("date in March", url.Values{"cf.consegna.min": {"2026-03-01"}, "cf.consegna.max": {"2026-03-31"}}, "")
	run("text contains 'DIS-1234'", url.Values{"cf.disegno": {"DIS-1234"}}, "")
	run("search 'cliente 1234'", url.Values{}, "cliente 1234")
	run("sort by a number", url.Values{"sort": {"cf.peso"}}, "")
	run("sort by a number, descending", url.Values{"sort": {"-cf.costo"}}, "")
	run("sort by a text", url.Values{"sort": {"cf.cliente"}}, "")
	run("sort by a choice", url.Values{"sort": {"cf.priorita"}}, "")
	run("choice filter + number sort", url.Values{"cf.reparto": {"collaudo"}, "sort": {"-cf.peso"}}, "")
	run("multiple choice contains", url.Values{"cf.finiture": {"goffrata"}}, "")
	var b strings.Builder
	b.WriteString("\n| Query | Rows | Median | Slowest |\n|---|---:|---:|---:|\n")
	for _, r := range results {
		fmt.Fprintf(&b, "| %s | %d | %.1f ms | %.1f ms |\n", r.name, r.n, float64(r.median.Microseconds())/1000, float64(r.max.Microseconds())/1000)
	}
	t.Log(b.String())
	for _, r := range results {
		if r.median > 2*time.Second {
			t.Errorf("%s: %s", r.name, r.median)
		}
	}
}
