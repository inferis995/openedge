package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"math"
	"strings"
	"time"
)

// The plant: sites × areas × machines, each machine with a good, a total
// and a scrap counter, a run state and a measure, and two SPC
// characteristics. Ten reactors more (site 5) are the batch units.
const (
	sites         = 5
	areasPerSite  = 4
	machinesPerAr = 10
	machines      = sites * areasPerSite * machinesPerAr
	opsPerOrder   = 5
	reactors      = 10
)

type sizes struct {
	orders, rawLots, consumedPerOrder, stops, samples, ncs, capas, labor, batches, articles int
}

func sizesFor(scale float64) sizes {
	n := func(v int) int { return int(math.Max(1, math.Round(float64(v)*scale))) }
	return sizes{orders: n(50000), rawLots: n(450000), consumedPerOrder: 18, stops: n(200000), samples: n(2000000),
		ncs: n(100000), capas: n(5000), labor: n(500000), batches: n(2000), articles: n(2000)}
}

// seeder runs the steps and reports how long each took.
type seeder struct {
	db  *sql.DB
	ctx context.Context
	org int
	api *client
}

func (s *seeder) exec(step, q string, args ...interface{}) error {
	t := time.Now()
	res, err := s.db.ExecContext(s.ctx, q, args...)
	if err != nil {
		return fmt.Errorf("%s: %w", step, err)
	}
	n, _ := res.RowsAffected()
	log.Printf("  %-34s %9d rows %8.1f s", step, n, time.Since(t).Seconds())
	return nil
}

//nolint:gocyclo,funlen // the plant, the structure through the API, the volume
func seed(db *sql.DB, c *config) error {
	ctx := context.Background()
	z := sizesFor(c.scale)
	api, err := login(c.api, c.user, c.pass)
	if err != nil {
		return err
	}
	var org int
	if err = db.QueryRowContext(ctx, `SELECT id FROM organizations WHERE name = 'Carico'`).Scan(&org); err == nil {
		return fmt.Errorf("the organization Carico (%d) exists already: seed an empty database", org)
	}
	var made struct {
		ID int `json:"id"`
	}
	if _, err = api.do("POST", "/api/organizations", map[string]string{"name": "Carico"}, &made); err != nil {
		return err
	}
	org = made.ID
	api.org = org
	s := &seeder{db: db, ctx: ctx, org: org, api: api}
	log.Printf("organization Carico = %d; sizes %+v", org, z)
	start := time.Now()

	// ---- the plant ------------------------------------------------------
	log.Print("plant")
	if err = s.exec("sites", `INSERT INTO sites (org_id, name, timezone) SELECT $1, 'Stabilimento ' || i, 'Europe/Rome' FROM generate_series(1, $2) i`, org, sites); err != nil {
		return err
	}
	if err = s.exec("areas", `INSERT INTO areas (site_id, name) SELECT s.id, 'Reparto ' || a FROM sites s, generate_series(1, $2) a WHERE s.org_id = $1 ORDER BY s.id, a`,
		org, areasPerSite); err != nil {
		return err
	}
	if err = s.exec("gateways", `INSERT INTO gateways (area_id, name, driver_type, connection_config, scan_rate_ms, enabled)
		SELECT a.id, 'PLC ' || a.id, 'MQTT', '{}', 1000, false FROM areas a JOIN sites s ON s.id = a.site_id WHERE s.org_id = $1 ORDER BY a.id`, org); err != nil {
		return err
	}
	// Machines m = 0…199 in area m/10 (in id order), named after their number.
	if err = s.exec("machines", `
		WITH ar AS (SELECT a.id, row_number() OVER (ORDER BY a.id) - 1 AS k FROM areas a JOIN sites s ON s.id = a.site_id WHERE s.org_id = $1)
		INSERT INTO assets (org_id, name, area_id, line, equipment_type)
		SELECT $1, 'Macchina ' || lpad((m + 1)::text, 3, '0'), ar.id, 'Linea ' || (m / 5 + 1), 'press'
		FROM generate_series(0, $2 - 1) m JOIN ar ON ar.k = m / $3 ORDER BY m`, org, machines, machinesPerAr); err != nil {
		return err
	}
	if err = s.exec("reactors", `
		INSERT INTO assets (org_id, name, area_id, line, equipment_type)
		SELECT $1, 'Reattore ' || lpad(r::text, 2, '0'), (SELECT a.id FROM areas a JOIN sites s ON s.id = a.site_id WHERE s.org_id = $1 ORDER BY a.id DESC LIMIT 1),
			'Linea Batch', 'reactor' FROM generate_series(1, $2) r`, org, reactors); err != nil {
		return err
	}
	// Tags: per machine good, total, scrap, run, diameter, on its area's gateway.
	if err = s.exec("tags", `
		INSERT INTO tags (gateway_id, code, alias, data_type, historize, sort_order)
		SELECT g.id, a.id || '.' || t.code, lower(replace(a.name, ' ', '_')) || '_' || t.code, t.dt, t.code = 'diametro', a.id * 10 + t.n
		FROM assets a JOIN gateways g ON g.area_id = a.area_id
		CROSS JOIN (VALUES (1, 'buoni', 'DINT'), (2, 'totale', 'DINT'), (3, 'scarti', 'DINT'), (4, 'marcia', 'BOOL'), (5, 'diametro', 'REAL'),
			(6, 'sp', 'REAL'), (7, 'cmd', 'INT'), (8, 'pv', 'REAL'), (9, 'done', 'INT')) t(n, code, dt)
		WHERE a.org_id = $1 AND (t.n <= 5 OR a.equipment_type = 'reactor') AND (t.n >= 6 OR a.equipment_type <> 'reactor' OR t.n = 4)
		ORDER BY a.id, t.n`, org); err != nil {
		return err
	}
	if err = s.exec("asset tags", `INSERT INTO asset_tags (asset_id, tag_id)
		SELECT a.id, t.id FROM assets a JOIN tags t ON t.code LIKE a.id || '.%' JOIN gateways g ON g.id = t.gateway_id AND g.area_id = a.area_id
		WHERE a.org_id = $1`, org); err != nil {
		return err
	}
	if err = s.exec("shifts", `INSERT INTO shifts (org_id, name, start_time, end_time, weekdays)
		VALUES ($1, 'Mattino', '06:00', '14:00', '{1,2,3,4,5}'), ($1, 'Pomeriggio', '14:00', '22:00', '{1,2,3,4,5}'),
			($1, 'Notte', '22:00', '06:00', '{1,2,3,4,5}')`, org); err != nil {
		return err
	}
	if err = s.exec("articles", `INSERT INTO articles (org_id, code, name, uom, custom)
		SELECT $1, 'ART-' || lpad(i::text, 5, '0'), 'Articolo ' || i, 'pz', jsonb_build_object('famiglia', 'F' || (i % 12))
		FROM generate_series(1, $2) i`, org, z.articles); err != nil {
		return err
	}
	if err = s.exec("OEE profiles", `INSERT INTO oee_profiles (org_id, name, area_id, run_time_tag_id, produced_tag_id, good_tag_id, target_pieces_per_hour)
		SELECT $1, a.line, min(a.area_id), min(t.id) FILTER (WHERE t.code LIKE '%.marcia'), min(t.id) FILTER (WHERE t.code LIKE '%.totale'),
			min(t.id) FILTER (WHERE t.code LIKE '%.buoni'), 600
		FROM assets a JOIN asset_tags at ON at.asset_id = a.id JOIN tags t ON t.id = at.tag_id
		WHERE a.org_id = $1 AND a.equipment_type = 'press' GROUP BY a.line`, org); err != nil {
		return err
	}

	// ---- through the API: what has rules ---------------------------------
	log.Print("structure through the API")
	for _, p := range []struct {
		path string
		body interface{}
	}{
		{"/api/downtime/reasons/seed", nil},
		{"/api/nc/defects/seed", nil},
		{"/api/custom-fields/definitions", map[string]interface{}{"entity": "production_order", "key": "commessa", "label": "Commessa", "type": "text", "section": "Cliente"}},
		{"/api/custom-fields/definitions", map[string]interface{}{"entity": "production_order", "key": "cliente", "label": "Cliente", "type": "choice",
			"options": choiceOptions("cliente", 20)}},
		{"/api/custom-fields/definitions", map[string]interface{}{"entity": "production_order", "key": "stampo", "label": "Stampo", "type": "text"}},
		{"/api/custom-fields/definitions", map[string]interface{}{"entity": "production_order", "key": "cavita", "label": "Cavità", "type": "number"}},
		{"/api/custom-fields/definitions", map[string]interface{}{"entity": "production_order", "key": "consegna", "label": "Consegna", "type": "date"}},
		{"/api/custom-fields/definitions", map[string]interface{}{"entity": "order_operation", "key": "attrezzo", "label": "Attrezzo", "type": "text"}},
		{"/api/custom-fields/definitions", map[string]interface{}{"entity": "lot", "key": "scadenza", "label": "Scadenza", "type": "date"}},
	} {
		if _, err = api.do("POST", p.path, p.body, nil); err != nil {
			return err
		}
	}
	if _, err = api.do("GET", "/api/labor/activities", nil, nil); err != nil {
		return err
	}
	var runTags []struct{ asset, tag int }
	rows, err := db.QueryContext(ctx, `SELECT a.id, t.id FROM assets a JOIN tags t ON t.code = a.id || '.marcia' WHERE a.org_id = $1 ORDER BY a.id`, org)
	if err != nil {
		return err
	}
	for rows.Next() {
		var x struct{ asset, tag int }
		if err = rows.Scan(&x.asset, &x.tag); err != nil {
			_ = rows.Close()
			return err
		}
		runTags = append(runTags, x)
	}
	_ = rows.Close()
	for _, x := range runTags {
		if _, err = api.do("PUT", "/api/downtime/detectors", map[string]interface{}{"asset_id": x.asset, "source": "run_tag", "run_tag_id": x.tag, "min_seconds": 30}, nil); err != nil {
			return err
		}
	}
	if _, err = api.do("POST", "/api/erp/connectors", map[string]interface{}{"name": "Gestionale", "kind": "csv", "config": map[string]string{"delimiter": ";"},
		"mapping": map[string]interface{}{"orders": map[string]string{"code": "OdP", "item": "Articolo", "quantity": "Qta", "machine": "Macchina"},
			"confirmations": map[string]string{"code": "OdP", "good": "Buoni", "scrap": "Scarti", "labor_hours": "Ore"}}}, nil); err != nil {
		return err
	}

	// ---- the volume -------------------------------------------------------
	log.Print("volume")
	if err = s.volume(&z); err != nil {
		return err
	}
	if err = s.batches(&z); err != nil {
		return err
	}
	t := time.Now()
	if _, err = db.ExecContext(ctx, `ANALYZE`); err != nil {
		return err
	}
	log.Printf("  %-34s %18.1f s", "ANALYZE", time.Since(t).Seconds())
	var size string
	_ = db.QueryRowContext(ctx, `SELECT pg_size_pretty(pg_database_size(current_database()))`).Scan(&size)
	log.Printf("seeded in %s; database %s", time.Since(start).Round(time.Second), size)
	return nil
}

// reseedBatches makes the batch plant again in a seeded organization (its
// batches, recipes and classes removed first).
func reseedBatches(db *sql.DB, c *config) error {
	ctx := context.Background()
	api, err := login(c.api, c.user, c.pass)
	if err != nil {
		return err
	}
	s := &seeder{db: db, ctx: ctx, api: api}
	if err = db.QueryRowContext(ctx, `SELECT id FROM organizations WHERE name = 'Carico'`).Scan(&s.org); err != nil {
		return err
	}
	api.org = s.org
	// The record is append-only (a trigger): a load database's is removed
	// with the triggers off for this transaction.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range []string{`SET LOCAL session_replication_role = replica`, `DELETE FROM batch_events WHERE org_id = $1`,
		`DELETE FROM batch_materials WHERE org_id = $1`, `DELETE FROM batch_deviations WHERE org_id = $1`,
		`DELETE FROM batch_parameters WHERE batch_id IN (SELECT id FROM batches WHERE org_id = $1)`,
		`DELETE FROM batch_phases WHERE org_id = $1`, `DELETE FROM batches WHERE org_id = $1`,
		`DELETE FROM batch_recipe_history WHERE version_id IN (SELECT id FROM batch_recipe_versions WHERE org_id = $1)`,
		`DELETE FROM batch_recipe_versions WHERE org_id = $1`, `DELETE FROM batch_recipes WHERE org_id = $1`,
		`DELETE FROM batch_equipment_units WHERE org_id = $1`, `DELETE FROM batch_equipment_classes WHERE org_id = $1`,
		`DELETE FROM production_orders WHERE org_id = $1 AND code LIKE 'B-%'`} {
		var args []interface{}
		if strings.Contains(q, "$1") {
			args = append(args, s.org)
		}
		if _, err = tx.ExecContext(ctx, q, args...); err != nil {
			return fmt.Errorf("%s: %w", q, err)
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	z := sizesFor(c.scale)
	if err = s.batches(&z); err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `ANALYZE`)
	return err
}

func choiceOptions(prefix string, n int) []map[string]string {
	out := make([]map[string]string, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, map[string]string{"value": fmt.Sprintf("%s_%02d", prefix, i), "label": fmt.Sprintf("Cliente %02d", i)})
	}
	return out
}

// volume writes the year of production. Time runs from a year ago to now:
// order i (1…N) was planned at t0 + i·step on machine (i mod 200); the last
// 200 before the future ones run now (one per machine), the rest of the
// last 5 % is released or planned in the next two weeks.
//
//nolint:funlen,gocyclo // one statement per table, in dependency order
func (s *seeder) volume(z *sizes) error {
	org := s.org
	// A helper table of the machines by number (0…199) with their tags.
	if err := s.exec("machine map", `
		CREATE TEMP TABLE mm AS SELECT (row_number() OVER (ORDER BY a.id) - 1)::int AS m, a.id, a.line,
			(SELECT t.id FROM tags t WHERE t.code = a.id || '.buoni') AS good, (SELECT t.id FROM tags t WHERE t.code = a.id || '.totale') AS total,
			(SELECT t.id FROM tags t WHERE t.code = a.id || '.scarti') AS scrap
		FROM assets a WHERE a.org_id = $1 AND a.equipment_type = 'press'`, org); err != nil {
		return err
	}
	n := z.orders
	active := machines
	future := n / 20
	firstActive := n - future - active + 1 // orders firstActive … firstActive+199 run now
	params := `WITH p AS (SELECT now() - interval '365 days' AS t0, interval '365 days' / $2::int AS step)`
	if err := s.exec("production orders", params+`
		INSERT INTO production_orders (org_id, code, item, item_description, quantity, uom, asset_id, line, status, good_qty, scrap_qty,
			good_tag_id, total_tag_id, scrap_tag_id, ideal_cycle_s, planned_start, planned_end, started_at, completed_at, closed_at,
			source, connector_id, external_ref, created_by, created_at, updated_at, priority, due_at, release_at, custom)
		SELECT $1, 'OP-' || lpad(i::text, 6, '0'), 'ART-' || lpad((1 + i % 2000)::text, 5, '0'), 'Articolo ' || (1 + i % 2000),
			q, 'pz', mm.id, mm.line, st,
			CASE WHEN st IN ('completed','closed') THEN q - (i % 7) WHEN st IN ('running','paused') THEN q / 3 ELSE 0 END,
			CASE WHEN st IN ('completed','closed','running','paused') THEN i % 7 ELSE 0 END,
			CASE WHEN st = 'running' THEN mm.good END, CASE WHEN st = 'running' THEN mm.total END, CASE WHEN st = 'running' THEN mm.scrap END,
			2.5, ps, ps + interval '20 hours',
			CASE WHEN st IN ('completed','closed','running','paused') THEN ps END,
			CASE WHEN st IN ('completed','closed') THEN ps + interval '18 hours' END,
			CASE WHEN st = 'closed' THEN ps + interval '20 hours' END,
			CASE WHEN i % 5 < 3 THEN 'erp:Gestionale' ELSE 'manual' END,
			CASE WHEN i % 5 < 3 THEN (SELECT id FROM erp_connectors WHERE org_id = $1 LIMIT 1) END,
			CASE WHEN i % 5 < 3 THEN 'SAP-' || (100000000 + i) ELSE '' END,
			'admin', ps - interval '3 days', ps, 1 + i % 9, ps + interval '5 days', ps - interval '1 day',
			jsonb_build_object('commessa', 'C-2026-' || lpad((i % 1000)::text, 3, '0'), 'cliente', 'cliente_' || lpad((1 + i % 20)::text, 2, '0'),
				'stampo', 'ST-' || (i % 300), 'cavita', 1 + i % 8, 'consegna', to_char(ps + interval '5 days', 'YYYY-MM-DD'))
		FROM p, generate_series(1, $2) i
		CROSS JOIN LATERAL (SELECT 500 + (i * 37) % 4500 AS q,
			CASE WHEN i >= $3::int + $4::int AND i % 3 = 0 THEN 'planned' WHEN i >= $3::int + $4::int THEN 'released'
				WHEN i >= $3::int THEN CASE WHEN i % 10 = 0 THEN 'paused' ELSE 'running' END
				WHEN i % 10 = 0 THEN 'completed' ELSE 'closed' END AS st,
			CASE WHEN i >= $3::int + $4::int THEN now() + (i - $3::int - $4::int) * (interval '14 days' / GREATEST($5::int, 1))
				WHEN i >= $3::int THEN now() - interval '6 hours' ELSE p.t0 + i * p.step END AS ps) x
		JOIN mm ON mm.m = i % 200
		ORDER BY i`, org, n, firstActive, active, future); err != nil {
		return err
	}
	var base int64
	if err := s.db.QueryRowContext(s.ctx, `SELECT min(id) FROM production_orders WHERE org_id = $1`, org).Scan(&base); err != nil {
		return err
	}
	// Operations: five per order on five machines of the order's area; the
	// third on the order's machine (where a running order runs it now).
	if err := s.exec("operations", `
		INSERT INTO production_order_operations (org_id, order_id, position, seq, stage, name, work_center, asset_id, setup_time_s, run_time_s,
			quantity, status, good_qty, scrap_qty, started_at, completed_at, planned_start, planned_end, external_ref, custom,
			good_tag_id, total_tag_id, scrap_tag_id)
		SELECT $1, o.id, p, p * 10, p, (ARRAY['Taglio','Piegatura','Stampaggio','Sbavatura','Collaudo'])[p], 'WC' || (m.m / 10) || '-' || p, mo.id,
			600, 2.5, o.quantity, st,
			CASE WHEN st = 'completed' THEN o.good_qty WHEN st IN ('running','paused') THEN o.good_qty ELSE 0 END,
			CASE WHEN st = 'completed' THEN o.scrap_qty ELSE 0 END,
			CASE WHEN st IN ('completed','running','paused') THEN o.started_at + (p - 1) * interval '3 hours' END,
			CASE WHEN st = 'completed' THEN o.started_at + p * interval '3 hours' END,
			o.planned_start + (p - 1) * interval '4 hours', o.planned_start + p * interval '4 hours',
			lpad((p * 10)::text, 4, '0'), jsonb_build_object('attrezzo', 'ATT-' || (o.id % 50)),
			CASE WHEN st = 'running' THEN mo.good END, CASE WHEN st = 'running' THEN mo.total END, CASE WHEN st = 'running' THEN mo.scrap END
		FROM production_orders o
		JOIN mm m ON m.id = o.asset_id
		CROSS JOIN generate_series(1, $2) p
		JOIN mm mo ON mo.m = (m.m / 10) * 10 + (m.m % 10 + p + 7) % 10
		CROSS JOIN LATERAL (SELECT CASE
			WHEN o.status IN ('completed','closed') THEN 'completed'
			WHEN o.status IN ('running','paused') THEN CASE WHEN p < 3 THEN 'completed' WHEN p = 3 THEN o.status ELSE 'pending' END
			WHEN o.status = 'released' THEN CASE WHEN p = 1 THEN 'ready' ELSE 'pending' END
			ELSE 'pending' END AS st) s
		WHERE o.org_id = $1
		ORDER BY o.id, p`, org, opsPerOrder); err != nil {
		return err
	}
	if err := s.exec("order events", `
		INSERT INTO order_events (org_id, order_id, kind, from_status, to_status, source, by_user, at)
		SELECT o.org_id, o.id, 'status', e.f, e.t, 'manual', 'operatore', e.at
		FROM production_orders o CROSS JOIN LATERAL (VALUES
			('planned', 'released', o.planned_start - interval '1 day', true),
			('released', 'running', o.started_at, o.started_at IS NOT NULL),
			('running', 'completed', o.completed_at, o.completed_at IS NOT NULL),
			('completed', 'closed', o.closed_at, o.closed_at IS NOT NULL)) e(f, t, at, ok)
		WHERE o.org_id = $1 AND e.ok AND o.status <> 'planned'
		ORDER BY o.id, e.at`, org); err != nil {
		return err
	}
	if err := s.exec("operation events", `
		INSERT INTO order_events (org_id, order_id, operation_id, kind, from_status, to_status, good_delta, source, by_user, at)
		SELECT x.org_id, x.order_id, x.id, 'operation', 'ready', 'running', 0, 'manual', 'operatore', x.started_at
		FROM production_order_operations x WHERE x.org_id = $1 AND x.started_at IS NOT NULL
		UNION ALL
		SELECT x.org_id, x.order_id, x.id, 'operation', 'running', 'completed', x.good_qty, 'counter', 'operatore', x.completed_at
		FROM production_order_operations x WHERE x.org_id = $1 AND x.completed_at IS NOT NULL`, org); err != nil {
		return err
	}
	// Lots: one finished lot per order, the raw lots, the genealogy (each
	// order consumes 18 raw lots and the finished lot of the order 100
	// before it).
	if err := s.exec("finished lots", `
		INSERT INTO lots (org_id, code, item, kind, quantity, uom, status, created_at, custom)
		SELECT $1, 'L' || o.code, o.item, 'finished', o.good_qty, 'pz', CASE WHEN o.status = 'closed' THEN 'consumed' ELSE 'available' END,
			COALESCE(o.completed_at, o.created_at), jsonb_build_object('scadenza', to_char(o.created_at + interval '2 years', 'YYYY-MM-DD'))
		FROM production_orders o WHERE o.org_id = $1 ORDER BY o.id`, org); err != nil {
		return err
	}
	if err := s.exec("raw lots", `
		INSERT INTO lots (org_id, code, item, kind, quantity, uom, supplier, status, created_at)
		SELECT $1, 'MP-' || lpad(i::text, 7, '0'), 'MP-' || lpad((i % 300)::text, 4, '0'), 'raw', 1000, 'kg', 'Fornitore ' || (i % 40),
			CASE WHEN i % 997 = 0 THEN 'quarantine' WHEN i > $2 - 5000 THEN 'available' ELSE 'consumed' END,
			now() - interval '370 days' + i * (interval '370 days' / $2::int)
		FROM generate_series(1, $2) i ORDER BY i`, org, z.rawLots); err != nil {
		return err
	}
	if err := s.exec("lot links produced", `
		INSERT INTO lot_links (org_id, kind, lot_id, order_id, quantity, uom, by_user, at)
		SELECT $1, 'produced', l.id, o.id, o.good_qty, 'pz', 'operatore', COALESCE(o.completed_at, o.created_at)
		FROM production_orders o JOIN lots l ON l.org_id = $1 AND l.code = 'L' || o.code WHERE o.org_id = $1 AND o.status <> 'planned'`, org); err != nil {
		return err
	}
	var rawBase int64
	if err := s.db.QueryRowContext(s.ctx, `SELECT min(id) FROM lots WHERE org_id = $1 AND kind = 'raw'`, org).Scan(&rawBase); err != nil {
		return err
	}
	if err := s.exec("lot links consumed", `
		INSERT INTO lot_links (org_id, kind, lot_id, order_id, quantity, uom, by_user, at)
		SELECT $1, 'consumed', $2 + ((o.id - $3) * $4 + k) % $5, o.id, 50, 'kg', 'operatore', COALESCE(o.started_at, o.created_at)
		FROM production_orders o CROSS JOIN generate_series(0, $4 - 1) k
		WHERE o.org_id = $1 AND o.status NOT IN ('planned', 'released')
		ORDER BY o.id, k`, org, rawBase, base, z.consumedPerOrder, z.rawLots); err != nil {
		return err
	}
	if err := s.exec("lot links intermediate", `
		INSERT INTO lot_links (org_id, kind, lot_id, order_id, quantity, uom, by_user, at)
		SELECT $1, 'consumed', l.id, o.id, 10, 'pz', 'operatore', COALESCE(o.started_at, o.created_at)
		FROM production_orders o JOIN production_orders prev ON prev.org_id = $1 AND prev.id = o.id - 100
		JOIN lots l ON l.org_id = $1 AND l.code = 'L' || prev.code
		WHERE o.org_id = $1 AND o.status NOT IN ('planned', 'released')`, org); err != nil {
		return err
	}
	// Stops: spread over the year on every machine, 80 % justified with a
	// leaf of the tree, each with the order the machine ran then.
	if err := s.exec("stops", `
		WITH p AS (SELECT now() - interval '365 days' AS t0, interval '365 days' / $2::int AS step),
		leaves AS (SELECT array_agg(r.id ORDER BY r.id) AS ids FROM downtime_reasons r WHERE r.org_id = $1
			AND NOT EXISTS (SELECT 1 FROM downtime_reasons c WHERE c.parent_id = r.id)),
		sh AS (SELECT array_agg(id ORDER BY id) AS ids FROM shifts WHERE org_id = $1)
		INSERT INTO downtime_events (org_id, asset_id, order_id, operation_id, shift_id, start_at, end_at, reason_id, state, comment, justified_by,
			justified_at, source, planned_time, custom)
		SELECT $1, mm.id, $3 + oi - 1, NULL, sh.ids[1 + (j % 3)], st, st + (2 + j % 58) * interval '1 minute',
			CASE WHEN j % 5 <> 0 THEN leaves.ids[1 + (j * 7) % cardinality(leaves.ids)] END,
			'stopped', '', CASE WHEN j % 5 <> 0 THEN 'operatore' ELSE '' END, CASE WHEN j % 5 <> 0 THEN st + interval '30 minutes' END,
			'auto', j % 50 <> 0, '{}'
		FROM p, leaves, sh, generate_series(1, $2) j
		JOIN mm ON mm.m = j % 200
		CROSS JOIN LATERAL (SELECT p.t0 + j * p.step AS st,
			LEAST(GREATEST(((j::bigint * $4) / $2) / 200 * 200 + j % 200, 1), $4) AS oi) x
		WHERE p.t0 + j * p.step < now() - interval '1 hour'
		ORDER BY j`, org, z.stops, base, n); err != nil {
		return err
	}
	if err := s.exec("SPC characteristics", `
		INSERT INTO quality_characteristics (org_id, name, asset_id, chart, subgroup_size, sampling, tag_id, interval_s, lsl, usl, target, unit,
			baseline_from, baseline_to, limits)
		SELECT $1, k.n || ' ' || a.name, a.id, k.chart, k.size, 'manual', t.id, 3600, k.lsl, k.usl, k.tgt, 'mm',
			now() - interval '365 days', now() - interval '335 days', k.limits::jsonb
		FROM assets a JOIN tags t ON t.code = a.id || '.diametro'
		CROSS JOIN (VALUES ('Diametro', 'xbar_r', 5, 9.9, 10.1, 10.0, '{"chart":"xbar_r","n":5,"cl":10,"ucl":10.03,"lcl":9.97,"sigma":0.01,"disp_cl":0.05,"disp_ucl":0.105,"sigma_within":0.0215,"subgroups":100}'),
			('Spessore', 'imr', 1, 1.9, 2.1, 2.0, '{"chart":"imr","n":1,"cl":2,"ucl":2.06,"lcl":1.94,"sigma":0.02,"disp_cl":0.02,"disp_ucl":0.065,"sigma_within":0.0177,"subgroups":100}')) k(n, chart, size, lsl, usl, tgt, limits)
		WHERE a.org_id = $1 AND a.equipment_type = 'press' ORDER BY a.id, k.n`, org); err != nil {
		return err
	}
	if err := s.exec("SPC samples", `
		WITH ch AS (SELECT id, asset_id, subgroup_size AS n, row_number() OVER (ORDER BY id) - 1 AS k, count(*) OVER () AS cnt
			FROM quality_characteristics WHERE org_id = $1),
		p AS (SELECT now() - interval '365 days' AS t0)
		INSERT INTO quality_samples (org_id, characteristic_id, taken_at, vals, sample_size, order_id, source, by_user, violations)
		SELECT $1, ch.id, p.t0 + (j / ch.cnt) * (interval '365 days' / ($2::int / ch.cnt + 1)),
			CASE WHEN ch.n = 1 THEN ARRAY[2 + ((j::bigint * 7919) % 100 - 50) / 2000.0]
				ELSE ARRAY[10 + ((j::bigint * 7919) % 100 - 50) / 2000.0, 10 + ((j::bigint * 104729) % 100 - 50) / 2000.0, 10 + ((j::bigint * 1299709) % 100 - 50) / 2000.0,
					10 + ((j::bigint * 15485863) % 100 - 50) / 2000.0, 10 + ((j::bigint * 179424673) % 100 - 50) / 2000.0] END,
			ch.n, $3 + LEAST(GREATEST((((j / ch.cnt)::bigint * $4) / ($2 / ch.cnt + 1)) / 200 * 200, 0), $4 - 200) + (ch.k / 2) % 200,
			'manual', 'operatore', CASE WHEN j % 50 = 0 THEN '{1}'::int[] ELSE '{}'::int[] END
		FROM p, generate_series(0, $2 - 1) j JOIN ch ON ch.k = j % ch.cnt
		ORDER BY j`, org, z.samples, base, n); err != nil {
		return err
	}
	if err := s.exec("NC", `
		WITH p AS (SELECT now() - interval '365 days' AS t0, interval '365 days' / $2::int AS step),
		ch AS (SELECT array_agg(id ORDER BY id) AS ids FROM quality_characteristics WHERE org_id = $1)
		INSERT INTO quality_nc (org_id, number, title, description, source, severity, status, order_id, lot_id, asset_id, characteristic_id,
			article, supplier, qty_affected, uom, unit_cost, due_at, created_by, created_at, updated_at, closed_at, closed_by, last_occurred_at)
		SELECT $1, 'NC-' || lpad(i::text, 6, '0'), 'Non conformità ' || i, 'Dimensione fuori tolleranza', src,
			(ARRAY['minor','major','critical'])[1 + i % 3], st, $3 + oi - 1, $5 + oi - 1, mm.id,
			CASE WHEN src = 'spc' THEN ch.ids[1 + i % cardinality(ch.ids)] END,
			'ART-' || lpad((1 + oi % 2000)::text, 5, '0'), CASE WHEN src = 'supplier' THEN 'Fornitore ' || (i % 40) ELSE '' END,
			1 + i % 50, 'pz', 2.5, at + interval '14 days', 'operatore', at, at, CASE WHEN st = 'closed' THEN at + interval '10 days' END,
			CASE WHEN st = 'closed' THEN 'qualita' ELSE '' END, at
		FROM p, ch, generate_series(1, $2) i
		JOIN mm ON mm.m = i % 200
		CROSS JOIN LATERAL (SELECT p.t0 + i * p.step AS at,
			(ARRAY['spc','operator','supplier','customer','internal'])[1 + i % 5] AS src,
			CASE WHEN i > $2 - 2000 THEN (ARRAY['open','investigating','disposition','approved'])[1 + i % 4]
				WHEN i % 40 = 0 THEN 'cancelled' ELSE 'closed' END AS st,
			LEAST(GREATEST(((i::bigint * $4) / $2) / 200 * 200 + i % 200, 1), $4) AS oi) x
		ORDER BY i`, org, z.ncs, base, n, base+lotBaseOffset(s, org)); err != nil {
		return err
	}
	if err := s.exec("NC defects", `
		INSERT INTO quality_nc_defects (nc_id, defect_id, qty)
		SELECT nc.id, d.ids[1 + nc.id % cardinality(d.ids)], nc.qty_affected
		FROM quality_nc nc, (SELECT array_agg(id ORDER BY id) AS ids FROM quality_defect_codes WHERE org_id = $1) d WHERE nc.org_id = $1`, org); err != nil {
		return err
	}
	if err := s.exec("NC events", `
		INSERT INTO quality_nc_events (nc_id, org_id, at, by_user, action, from_status, to_status)
		SELECT id, org_id, created_at, 'operatore', 'created', '', 'open' FROM quality_nc WHERE org_id = $1
		UNION ALL SELECT id, org_id, closed_at, 'qualita', 'close', 'approved', 'closed' FROM quality_nc WHERE org_id = $1 AND closed_at IS NOT NULL`, org); err != nil {
		return err
	}
	if err := s.exec("CAPA", `
		INSERT INTO quality_capa (org_id, number, title, kind, status, problem, root_cause, due_at, created_by, created_at, updated_at, closed_at, closed_by)
		SELECT $1, 'CAPA-' || lpad(i::text, 5, '0'), 'Azione correttiva ' || i, 'corrective',
			CASE WHEN i > $2 - 100 THEN (ARRAY['open','analysis','actions','verification'])[1 + i % 4] ELSE 'closed' END,
			'Ricorrenza difetto', 'Usura utensile', now() - (($2 - i) * interval '1 hour') + interval '30 days', 'qualita',
			now() - (($2 - i) * interval '1 hour'), now(), CASE WHEN i <= $2 - 100 THEN now() - (($2 - i) * interval '1 hour') + interval '20 days' END,
			CASE WHEN i <= $2 - 100 THEN 'qualita' ELSE '' END
		FROM generate_series(1, $2) i ORDER BY i`, org, z.capas); err != nil {
		return err
	}
	if err := s.exec("CAPA ↔ NC", `
		INSERT INTO quality_capa_nc (capa_id, nc_id)
		SELECT c.id, nc.id FROM (SELECT id, row_number() OVER (ORDER BY id) AS r FROM quality_capa WHERE org_id = $1) c
		JOIN (SELECT id, row_number() OVER (ORDER BY id) AS r FROM quality_nc WHERE org_id = $1) nc ON nc.r % (SELECT count(*) FROM quality_capa WHERE org_id = $1) = c.r - 1
			AND nc.r % 5 = 0`, org); err != nil {
		return err
	}
	if err := s.exec("labor operators", `
		INSERT INTO labor_operators (org_id, name, badge, hourly_rate, area_id)
		SELECT $1, 'Operatore ' || lpad(i::text, 3, '0'), 'B-' || lpad(i::text, 4, '0'), 28 + i % 10,
			(SELECT a.id FROM areas a JOIN sites s ON s.id = a.site_id WHERE s.org_id = $1 ORDER BY a.id OFFSET i % 20 LIMIT 1)
		FROM generate_series(1, 200) i`, org); err != nil {
		return err
	}
	if err := s.exec("labor entries", `
		WITH p AS (SELECT now() - interval '365 days' AS t0, interval '365 days' / $2::int AS step),
		ops AS (SELECT min(id) AS lo, max(id) AS hi FROM production_order_operations WHERE org_id = $1),
		opr AS (SELECT array_agg(id ORDER BY id) AS ids FROM labor_operators WHERE org_id = $1),
		act AS (SELECT id FROM labor_activities WHERE org_id = $1 AND code = 'production')
		INSERT INTO labor_entries (org_id, operator_id, activity_id, kind, order_id, operation_id, asset_id, start_at, end_at, allocated_s,
			source, created_by, created_at, updated_at)
		SELECT $1, opr.ids[1 + i % 200], act.id, 'direct', x.order_id, x.id, x.asset_id, st, st + interval '2 hours', 7200, 'panel', 'operatore', st, st
		FROM generate_series(1, $2) i CROSS JOIN p CROSS JOIN ops CROSS JOIN opr CROSS JOIN act
		CROSS JOIN LATERAL (SELECT p.t0 + i * p.step AS st) t
		JOIN production_order_operations x ON x.id = ops.lo + ((i::bigint * (ops.hi - ops.lo)) / $2)
		WHERE st < now() - interval '3 hours'
		ORDER BY i`, org, z.labor); err != nil {
		return err
	}
	// The crew of the running operations, clocked in now.
	if err := s.exec("labor open entries", `
		INSERT INTO labor_entries (org_id, operator_id, activity_id, kind, order_id, operation_id, asset_id, start_at, source, created_by)
		SELECT $1, opr.ids[1 + (row_number() OVER (ORDER BY x.id) - 1)::int % 200], (SELECT id FROM labor_activities WHERE org_id = $1 AND code = 'production'),
			'direct', x.order_id, x.id, x.asset_id, now() - interval '2 hours', 'panel', 'operatore'
		FROM production_order_operations x, (SELECT array_agg(id ORDER BY id) AS ids FROM labor_operators WHERE org_id = $1) opr
		WHERE x.org_id = $1 AND x.status = 'running'`, org); err != nil {
		return err
	}
	if err := s.exec("ERP imports", `
		INSERT INTO erp_imports (connector_id, external_ref, org_id, order_id, hash, imported_at)
		SELECT connector_id, external_ref, org_id, id, md5(code), created_at FROM production_orders WHERE org_id = $1 AND connector_id IS NOT NULL`, org); err != nil {
		return err
	}
	if err := s.exec("ERP confirmations", `
		INSERT INTO erp_messages (connector_id, order_id, org_id, kind, final, status, good, scrap, payload, sent_at, external_id)
		SELECT connector_id, id, org_id, 'final', TRUE, 'sent', good_qty, scrap_qty, jsonb_build_object('OdP', code, 'Buoni', good_qty, 'Scarti', scrap_qty), closed_at, 'CONF-' || id
		FROM production_orders WHERE org_id = $1 AND connector_id IS NOT NULL AND status = 'closed'`, org); err != nil {
		return err
	}
	return s.exec("ERP runs", `
		INSERT INTO erp_runs (org_id, connector_id, direction, started_at, created, skipped)
		SELECT $1, (SELECT id FROM erp_connectors WHERE org_id = $1 LIMIT 1), CASE WHEN i % 2 = 0 THEN 'import' ELSE 'export' END,
			now() - i * interval '30 minutes', i % 20, 3 FROM generate_series(1, 5000) i`, org)
}

// lotBaseOffset is the id of the first finished lot less that of the first
// order: order base+k made the finished lot base+k+offset.
func lotBaseOffset(s *seeder, org int) int64 {
	var lot, ord int64
	_ = s.db.QueryRowContext(s.ctx, `SELECT min(id) FROM lots WHERE org_id = $1 AND kind = 'finished'`, org).Scan(&lot)
	_ = s.db.QueryRowContext(s.ctx, `SELECT min(id) FROM production_orders WHERE org_id = $1`, org).Scan(&ord)
	return lot - ord
}
