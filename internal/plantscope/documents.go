package plantscope

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/lib/pq"
)

// Documents are the queries that read as JSON the stored objects a request
// may act through. Some requests name nothing of the plant themselves but
// something that does: a recipe writes to its tags, a sequence commands its
// machine, an acknowledgement closes the alarm of a tag. The references of the
// document are then looked at like those of a request (refs.go). They also
// tell which rows of a list are somebody else's when the rows say no more than
// a name.
//
// Each takes the ids and answers an id and its document. The things of the
// plant themselves (tags, gateways, areas, sites) need none: they are the
// reference. Exported for the test that runs each on the whole schema
// (internal/db).
var Documents = map[string]string{
	"alarm_definitions": `SELECT id, jsonb_build_object('tag_id', tag_id) FROM alarm_definitions WHERE id = ANY($1)`,
	"alarm_events":      `SELECT id, jsonb_build_object('tag_id', tag_id) FROM alarm_events WHERE id = ANY($1)`,
	"alarm_shelves":     `SELECT id, jsonb_build_object('tag_id', tag_id) FROM alarm_shelves WHERE id = ANY($1)`,
	"assets":            `SELECT id, jsonb_build_object('area_id', area_id, 'state_tag_id', state_tag_id) FROM assets WHERE id = ANY($1)`,
	"cmms_assets": `SELECT x.id, to_jsonb(x) || jsonb_build_object('area_id', a.area_id, 'state_tag_id', a.state_tag_id)
		FROM cmms_assets x LEFT JOIN assets a ON a.id = x.machine_id WHERE x.id = ANY($1)`,
	"oee_profiles":    `SELECT id, to_jsonb(x) FROM oee_profiles x WHERE id = ANY($1)`,
	"oee_alert_rules": `SELECT r.id, to_jsonb(p) FROM oee_alert_rules r JOIN oee_profiles p ON p.id = r.profile_id WHERE r.id = ANY($1)`,
	"custom_kpis":     `SELECT id, to_jsonb(x) FROM custom_kpis x WHERE id = ANY($1)`,
	"downtime_detectors": `SELECT d.id, jsonb_build_object('run_tag_id', d.run_tag_id, 'state_tag_id', a.state_tag_id, 'area_id', a.area_id)
		FROM downtime_detectors d JOIN assets a ON a.id = d.asset_id WHERE d.id = ANY($1)`,
	"downtime_events": `SELECT e.id, jsonb_build_object('area_id', a.area_id) FROM downtime_events e
		JOIN assets a ON a.id = e.asset_id WHERE e.id = ANY($1)`,
	"recipes":           `SELECT recipe_id, jsonb_agg(to_jsonb(x)) FROM recipe_values x WHERE recipe_id = ANY($1) GROUP BY 1`,
	"sequences":         `SELECT id, definition FROM sequences WHERE id = ANY($1)`,
	"sequence_runs":     `SELECT r.id, s.definition FROM sequence_runs r JOIN sequences s ON s.id = r.sequence_id WHERE r.id = ANY($1)`,
	"interlocks":        `SELECT id, to_jsonb(x) FROM interlocks x WHERE id = ANY($1)`,
	"automation_scenes": `SELECT id, to_jsonb(x) FROM automation_scenes x WHERE id = ANY($1)`,
	"automation_schedules": `SELECT x.id, jsonb_build_object('schedule', to_jsonb(x), 'scene', to_jsonb(s))
		FROM automation_schedules x LEFT JOIN automation_scenes s ON s.id = x.scene_id WHERE x.id = ANY($1)`,
	"batches": `SELECT id, jsonb_build_object('recipe', control_recipe, 'units', units) FROM batches WHERE id = ANY($1)`,
	"batch_equipment_classes": `SELECT u.class_id, jsonb_agg(jsonb_build_object('area_id', a.area_id, 'tags', u.tags))
		FROM batch_equipment_units u JOIN assets a ON a.id = u.asset_id WHERE u.class_id = ANY($1) GROUP BY 1`,
	"batch_recipes":    `SELECT recipe_id, jsonb_agg(v.procedure) FROM batch_recipe_versions v WHERE v.recipe_id = ANY($1) GROUP BY 1`,
	"synoptics":        `SELECT id, to_jsonb(x) FROM synoptics x WHERE id = ANY($1)`,
	"trend_notes":      `SELECT id, jsonb_build_object('tag_id', tag_id) FROM trend_notes WHERE id = ANY($1)`,
	"energy_meters":    `SELECT id, to_jsonb(x) FROM energy_meters x WHERE id = ANY($1)`,
	"energy_variables": `SELECT id, to_jsonb(x) FROM energy_variables x WHERE id = ANY($1)`,
	"forecast_questions": `SELECT q.id, jsonb_build_object('tag_id', q.tag_id, 'meter', to_jsonb(m))
		FROM forecast_questions q LEFT JOIN energy_meters m ON m.id = q.meter_id WHERE q.id = ANY($1)`,
	"fdd_equipment": `SELECT x.id, jsonb_build_object('site_id', x.site_id, 'area_id', a.area_id, 'tags', x.roles)
		FROM fdd_equipment x LEFT JOIN assets a ON a.id = x.asset_id WHERE x.id = ANY($1)`,
	"occupancy_spaces": `SELECT id, to_jsonb(x) FROM occupancy_spaces x WHERE id = ANY($1)`,
	"resources": `SELECT x.id, to_jsonb(x) || jsonb_build_object('point_tag_ids', ARRAY(SELECT unnest(ARRAY[p.run_tag_id, p.power_tag_id])
		FROM resource_service_points p WHERE p.resource_id = x.id)) FROM resources x WHERE x.id = ANY($1)`,
	"special_systems": `SELECT x.id, to_jsonb(x) || jsonb_build_object('point_tag_ids',
		ARRAY(SELECT tag_id FROM special_points p WHERE p.system_id = x.id AND p.tag_id IS NOT NULL)) FROM special_systems x WHERE x.id = ANY($1)`,
	"quality_characteristic": `SELECT x.id, to_jsonb(x) || jsonb_build_object('area_id', a.area_id)
		FROM quality_characteristics x LEFT JOIN assets a ON a.id = x.asset_id WHERE x.id = ANY($1)`,
	"production_orders": `SELECT id, to_jsonb(x) - 'custom' FROM production_orders x WHERE id = ANY($1)`,
	"shift_log_entries": `SELECT id, jsonb_build_object('site_id', site_id) FROM shift_log_entries WHERE id = ANY($1)`,
	"labor_entries":     `SELECT id, jsonb_build_object('area_id', area_id) FROM labor_entries WHERE id = ANY($1)`,
	"labor_operators":   `SELECT id, jsonb_build_object('area_id', area_id) FROM labor_operators WHERE id = ANY($1)`,
	"ot_assets":         `SELECT id, jsonb_build_object('site_id', site_id, 'area_id', area_id, 'gateway_id', gateway_id) FROM ot_assets WHERE id = ANY($1)`,
	"ot_zones":          `SELECT id, jsonb_build_object('site_id', site_id, 'area_id', area_id) FROM ot_zones WHERE id = ANY($1)`,
	"ot_vuln_matches": `SELECT m.id, jsonb_build_object('site_id', a.site_id, 'area_id', a.area_id, 'gateway_id', a.gateway_id)
		FROM ot_vuln_matches m JOIN ot_assets a ON a.id = m.asset_id WHERE m.id = ANY($1)`,
	"ot_conduits": `SELECT x.id, jsonb_build_object('from', jsonb_build_object('site_id', a.site_id, 'area_id', a.area_id),
		'to', jsonb_build_object('site_id', b.site_id, 'area_id', b.area_id)) FROM ot_conduits x
		LEFT JOIN ot_zones a ON a.id = x.zone_a LEFT JOIN ot_zones b ON b.id = x.zone_b WHERE x.id = ANY($1)`,
	"ot_ids_detections": `SELECT d.id, jsonb_build_object('area_id', s.area_id, 'alarm_tag_id', s.alarm_tag_id)
		FROM ot_ids_detections d JOIN ot_ids_sensors s ON s.id = d.sensor_id WHERE d.id = ANY($1)`,
	"ot_ids_sensors":   `SELECT id, jsonb_build_object('area_id', area_id, 'alarm_tag_id', alarm_tag_id) FROM ot_ids_sensors WHERE id = ANY($1)`,
	"haccp_ccps":       `SELECT id, to_jsonb(x) FROM haccp_ccps x WHERE id = ANY($1)`,
	"haccp_deviations": `SELECT d.id, to_jsonb(x) FROM haccp_deviations d JOIN haccp_ccps x ON x.id = d.ccp_id WHERE d.id = ANY($1)`,
}

// plantTables are the tables whose rows are things of the plant.
var plantTables = map[string]Kind{"tags": Tag, "gateways": Gateway, "areas": Area, "sites": Site}

// read answers what each of the rows ids of a table names. A row that does
// not exist is not in the answer: the handler answers for it.
func (s *Scope) read(ctx context.Context, table string, ids []int64) (map[int]*refs, error) {
	named := make(map[int]*refs, len(ids))
	if k, ok := plantTables[table]; ok {
		for _, id := range ids {
			r := newRefs()
			r.add(k, int(id))
			named[int(id)] = r
		}
		return named, nil
	}
	query, ok := Documents[table]
	if !ok {
		return nil, fmt.Errorf("plantscope: no way to read %q", table)
	}
	fail := func(err error) (map[int]*refs, error) {
		return nil, fmt.Errorf("plantscope: reading %s: %w", table, err)
	}
	rows, err := s.db.QueryContext(ctx, query, pq.Array(ids))
	if err != nil {
		return fail(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int
		var raw sql.NullString
		if err = rows.Scan(&id, &raw); err != nil {
			return fail(err)
		}
		doc, derr := decode(raw.String)
		if derr != nil {
			return fail(derr)
		}
		r := newRefs()
		walker{}.collect(doc, "", r)
		named[id] = r
	}
	if err = rows.Err(); err != nil {
		return fail(err)
	}
	return named, nil
}

// addObject adds to r what the row id of table names.
func (s *Scope) addObject(ctx context.Context, table string, id int, r *refs) error {
	named, err := s.read(ctx, table, []int64{int64(id)})
	if err != nil {
		return err
	}
	if of := named[id]; of != nil {
		r.merge(of)
	}
	return nil
}

func decode(raw string) (any, error) {
	if raw == "" {
		return nil, nil
	}
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	var v any
	err := d.Decode(&v)
	return v, err
}
