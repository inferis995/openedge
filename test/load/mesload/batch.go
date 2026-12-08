package main

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/batch"
)

const procedure = `{"formula": [
  {"key": "temp", "name": "Temperatura", "unit": "°C", "type": "number", "default": "60", "min": 40, "max": 80},
  {"key": "mant_s", "name": "Mantenimento", "unit": "s", "type": "number", "default": "4", "min": 1, "max": 600}],
 "materials": [
  {"key": "latte", "name": "Latte", "article": "ART-00001", "direction": "input", "quantity": 100, "uom": "kg", "phase": "carico", "tolerance_pct": 5},
  {"key": "yogurt", "name": "Yogurt", "article": "ART-00002", "direction": "output", "quantity": 95, "uom": "kg"}],
 "unit_procedures": [{"key": "reattore", "name": "Fermentazione", "equipment_class_id": CLASS, "operations": [
  {"key": "prep", "name": "Preparazione", "phases": [
    {"key": "carico", "name": "Carico latte", "complete": {"mode": "confirm", "prompt": "Carica il latte e misura il pH"},
     "record": [{"key": "ph", "name": "pH", "min": 6, "max": 8, "required": true}]},
    {"key": "riscaldo", "name": "Riscaldamento", "parameters": [{"tag": "sp", "value": "=temp"}, {"tag": "cmd", "value": "1"}],
     "complete": {"mode": "tag", "condition": {"tag": "done", "op": "==", "value": "1"}}, "timeout_s": 120}]},
  {"key": "mant", "name": "Mantenimento", "phases": [
    {"key": "mantenimento", "name": "Mantenimento in temperatura", "condition": {"tag": "pv", "op": ">=", "value": "=temp"},
     "complete": {"mode": "timer", "seconds_param": "mant_s"}},
    {"key": "scarico", "name": "Scarico", "parameters": [{"tag": "cmd", "value": "0"}],
     "complete": {"mode": "confirm", "prompt": "Scarica nel serbatoio"}}]}]}]}`

// batches makes the batch plant: an equipment class with the ten reactors,
// an approved master recipe, one batch through the API (the engine's own
// structure) and its copies, each with a complete electronic batch record
// whose chain verifies.
func (s *seeder) batches(z *sizes) error {
	org := s.org
	var class int
	if err := s.db.QueryRowContext(s.ctx, `INSERT INTO batch_equipment_classes (org_id, name, tag_keys) VALUES ($1, 'Reattore', '["sp","cmd","pv","done"]')
		RETURNING id`, org).Scan(&class); err != nil {
		return err
	}
	if err := s.exec("batch units", `INSERT INTO batch_equipment_units (class_id, asset_id, org_id, tags)
		SELECT $2, a.id, $1, jsonb_object_agg(split_part(t.code, '.', 2), t.id) FROM assets a JOIN tags t ON t.code LIKE a.id || '.%'
		WHERE a.org_id = $1 AND a.equipment_type = 'reactor' AND split_part(t.code, '.', 2) IN ('sp','cmd','pv','done') GROUP BY a.id`, org, class); err != nil {
		return err
	}
	var recipe int
	var version int64
	if err := s.db.QueryRowContext(s.ctx, `INSERT INTO batch_recipes (org_id, code, name, product, created_by) VALUES ($1, 'YOG-01', 'Yogurt intero', 'ART-00002', 'admin')
		RETURNING id`, org).Scan(&recipe); err != nil {
		return err
	}
	proc := strings.Replace(procedure, "CLASS", fmt.Sprint(class), 1)
	if err := s.db.QueryRowContext(s.ctx, `INSERT INTO batch_recipe_versions (org_id, recipe_id, version, status, procedure, batch_size, uom, content_hash,
		created_by, submitted_by, submitted_at, approved_by, approved_at) VALUES ($1, $2, 1, 'approved', $3::jsonb, 100, 'kg', md5($3::text), 'admin', 'admin', now(), 'qa', now())
		RETURNING id`, org, recipe, proc).Scan(&version); err != nil {
		return err
	}
	api := s.api
	var reactor int
	if err := s.db.QueryRowContext(s.ctx, `SELECT min(id) FROM assets WHERE org_id = $1 AND equipment_type = 'reactor'`, org).Scan(&reactor); err != nil {
		return err
	}
	var first struct {
		ID int64 `json:"id"`
	}
	if _, err := api.do("POST", "/api/batches", map[string]interface{}{"recipe_id": recipe, "code": "B-000001", "size": 100,
		"units": map[string]int{"reattore": reactor}}, &first); err != nil {
		return err
	}
	// The copies: the same control recipe and phases on the ten reactors in
	// turn, a batch every few hours over the year.
	if err := s.exec("batches", `
		INSERT INTO batches (org_id, code, recipe_id, version_id, status, size, uom, control_recipe, units, planned_start, created_by, created_at,
			started_by, started_at, ended_at, released_by, released_at)
		SELECT b.org_id, 'B-' || lpad(i::text, 6, '0'), b.recipe_id, b.version_id, CASE WHEN i > $3 - 10 THEN 'held' ELSE 'complete' END,
			b.size, b.uom, b.control_recipe, jsonb_build_object('reattore', (SELECT array_agg(id ORDER BY id) FROM assets WHERE org_id = b.org_id AND equipment_type = 'reactor')[1 + i % 10]),
			st, 'admin', st, 'operatore', st, CASE WHEN i <= $3 - 10 THEN st + interval '3 hours' END,
			CASE WHEN i <= $3 - 50 THEN 'qa' ELSE '' END, CASE WHEN i <= $3 - 50 THEN st + interval '1 day' END
		FROM batches b, generate_series(2, $3) i
		CROSS JOIN LATERAL (SELECT now() - interval '365 days' + i * (interval '365 days' / $3::int) AS st) t
		WHERE b.id = $2 AND b.org_id = $1 ORDER BY i`, org, first.ID, z.batches); err != nil {
		return err
	}
	if err := s.exec("batch phases", `
		INSERT INTO batch_phases (org_id, batch_id, key, name, up_key, up_name, op_key, op_name, seq, asset_id, predecessors, definition, state, download,
			started_at, ended_at, run_seconds)
		SELECT p.org_id, b.id, p.key, p.name, p.up_key, p.up_name, p.op_key, p.op_name, p.seq, (b.units->>'reattore')::int, p.predecessors, p.definition,
			CASE WHEN b.status = 'complete' OR p.seq < 3 THEN 'complete' WHEN p.seq = 3 THEN 'held' ELSE 'idle' END,
			CASE WHEN p.definition ? 'parameters' AND (b.status = 'complete' OR p.seq <= 3) THEN 'done' ELSE 'none' END,
			b.started_at + (p.seq - 1) * interval '40 minutes', CASE WHEN b.status = 'complete' OR p.seq < 3 THEN b.started_at + p.seq * interval '40 minutes' END,
			2400
		FROM batches b JOIN batch_phases p ON p.batch_id = $2 WHERE b.org_id = $1 AND b.id <> $2`, org, first.ID); err != nil {
		return err
	}
	if err := s.exec("batch parameters", `
		INSERT INTO batch_parameters (batch_id, key, name, unit, type, value, default_value, min_value, max_value)
		SELECT b.id, p.key, p.name, p.unit, p.type, p.value, p.default_value, p.min_value, p.max_value
		FROM batches b JOIN batch_parameters p ON p.batch_id = $2 WHERE b.org_id = $1 AND b.id <> $2`, org, first.ID); err != nil {
		return err
	}
	return s.batchRecords(first.ID)
}

// batchRecords writes each copied batch's record: created, started, each
// phase running and complete (the downloads, the pH recorded), completed,
// released; chained exactly as the engine chains it.
//
//nolint:gocyclo,funlen // the record's events, one after the other
func (s *seeder) batchRecords(first int64) error {
	t := time.Now()
	type b struct {
		id              int64
		status          string
		started         time.Time
		released, ended *time.Time
	}
	rows, err := s.db.QueryContext(s.ctx, `SELECT id, status, started_at, ended_at, released_at FROM batches WHERE org_id = $1 AND id <> $2 ORDER BY id`, s.org, first)
	if err != nil {
		return err
	}
	var list []b
	for rows.Next() {
		var x b
		if err = rows.Scan(&x.id, &x.status, &x.started, &x.ended, &x.released); err != nil {
			_ = rows.Close()
			return err
		}
		list = append(list, x)
	}
	_ = rows.Close()
	tx, err := s.db.BeginTx(s.ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(s.ctx, `COPY batch_events (org_id, batch_id, seq, kind, phase_key, by_user, at, data, prev_hash, hash) FROM STDIN`)
	if err != nil {
		return err
	}
	heads := map[int64][2]interface{}{}
	n := 0
	for _, x := range list {
		prev, seq := batch.GenesisHash, 0
		at := x.started.UTC().Truncate(time.Microsecond)
		add := func(kind, phase, by string, when time.Time, data map[string]interface{}) error {
			seq++
			raw, _ := json.Marshal(data)
			var tree interface{}
			_ = json.Unmarshal(raw, &tree)
			canon, _ := json.Marshal(tree)
			when = when.UTC().Truncate(time.Microsecond)
			h := batch.EventHash(prev, x.id, seq, kind, phase, by, when, canon)
			if _, xerr := stmt.ExecContext(s.ctx, s.org, x.id, seq, kind, phase, by, when, string(canon), prev, h); xerr != nil {
				return xerr
			}
			prev = h
			n++
			return nil
		}
		steps := []struct {
			kind, phase string
			off         time.Duration
			data        map[string]interface{}
		}{
			{"created", "", -time.Hour, map[string]interface{}{"recipe": "YOG-01", "version": 1, "size": 100}},
			{"command", "", 0, map[string]interface{}{"command": "start"}},
			{"state", "", 0, map[string]interface{}{"from": "idle", "to": "running"}},
		}
		phases := []string{"carico", "riscaldo", "mantenimento", "scarico"}
		for i, p := range phases {
			if x.status != "complete" && i > 2 {
				break
			}
			off := time.Duration(i) * 40 * time.Minute
			steps = append(steps, struct {
				kind, phase string
				off         time.Duration
				data        map[string]interface{}
			}{"phase", p, off, map[string]interface{}{"from": "idle", "to": "running"}})
			if p == "riscaldo" || p == "scarico" {
				steps = append(steps, struct {
					kind, phase string
					off         time.Duration
					data        map[string]interface{}
				}{"download", p, off + time.Second, map[string]interface{}{"values": []interface{}{map[string]interface{}{"tag": "sp", "value": "60", "ok": true}}}})
			}
			if p == "carico" {
				steps = append(steps, struct {
					kind, phase string
					off         time.Duration
					data        map[string]interface{}
				}{"confirm", p, off + 30*time.Minute, map[string]interface{}{"values": map[string]interface{}{"ph": 6.8}}})
			}
			if x.status == "complete" || i < 2 {
				steps = append(steps, struct {
					kind, phase string
					off         time.Duration
					data        map[string]interface{}
				}{"phase", p, off + 40*time.Minute, map[string]interface{}{"from": "running", "to": "complete"}})
			}
		}
		if x.status == "complete" {
			steps = append(steps, struct {
				kind, phase string
				off         time.Duration
				data        map[string]interface{}
			}{"state", "", 3 * time.Hour, map[string]interface{}{"from": "running", "to": "complete"}})
		}
		for _, st := range steps {
			if err = add(st.kind, st.phase, "operatore", at.Add(st.off), st.data); err != nil {
				return err
			}
		}
		if x.released != nil {
			if err = add("release", "", "qa", *x.released, map[string]interface{}{"comment": "conforme"}); err != nil {
				return err
			}
		}
		heads[x.id] = [2]interface{}{seq, prev}
	}
	if _, err = stmt.ExecContext(s.ctx); err != nil {
		return err
	}
	_ = stmt.Close()
	for id, h := range heads {
		if _, err = tx.ExecContext(s.ctx, `UPDATE batches SET ebr_seq = $2, ebr_hash = $3 WHERE id = $1`, id, h[0], h[1]); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	log.Printf("  %-34s %9d rows %8.1f s", "batch records", n, time.Since(t).Seconds())
	return nil
}
