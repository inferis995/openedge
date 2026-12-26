package plantscope

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Documents are the queries that read as JSON the stored objects a request
// may act through. Some requests name nothing of the plant themselves but
// something that does: a recipe writes to its tags, a sequence commands its
// machine, an acknowledgement closes the alarm of a tag. The references of the
// document are then looked at like those of a request (refs.go).
//
// The things of the plant themselves (tags, gateways, areas, sites) need no
// document: they are the reference. Exported for the test that runs each one
// on the whole schema (internal/db).
var Documents = map[string]string{
	"alarm_events":           `SELECT to_jsonb(x) FROM (SELECT tag_id FROM alarm_events WHERE id = $1) x`,
	"alarm_shelves":          `SELECT to_jsonb(x) FROM (SELECT tag_id FROM alarm_shelves WHERE id = $1) x`,
	"assets":                 `SELECT to_jsonb(x) FROM (SELECT area_id, state_tag_id FROM assets WHERE id = $1) x`,
	"oee_profiles":           `SELECT to_jsonb(x) FROM oee_profiles x WHERE id = $1`,
	"oee_alert_rules":        `SELECT to_jsonb(p) FROM oee_alert_rules r JOIN oee_profiles p ON p.id = r.profile_id WHERE r.id = $1`,
	"downtime_detectors":     `SELECT to_jsonb(x) FROM (SELECT d.run_tag_id, a.state_tag_id, a.area_id FROM downtime_detectors d JOIN assets a ON a.id = d.asset_id WHERE d.id = $1) x`,
	"custom_kpis":            `SELECT to_jsonb(x) FROM custom_kpis x WHERE id = $1`,
	"recipes":                `SELECT jsonb_agg(to_jsonb(x)) FROM recipe_values x WHERE recipe_id = $1`,
	"sequences":              `SELECT definition FROM sequences WHERE id = $1`,
	"sequence_runs":          `SELECT s.definition FROM sequence_runs r JOIN sequences s ON s.id = r.sequence_id WHERE r.id = $1`,
	"interlocks":             `SELECT to_jsonb(x) FROM interlocks x WHERE id = $1`,
	"automation_scenes":      `SELECT to_jsonb(x) FROM automation_scenes x WHERE id = $1`,
	"automation_schedules":   `SELECT jsonb_build_object('schedule', to_jsonb(x), 'scene', to_jsonb(s)) FROM automation_schedules x LEFT JOIN automation_scenes s ON s.id = x.scene_id WHERE x.id = $1`,
	"batches":                `SELECT jsonb_build_object('recipe', control_recipe, 'units', units) FROM batches WHERE id = $1`,
	"batch_recipes":          `SELECT jsonb_agg(v.procedure) FROM batch_recipe_versions v WHERE v.recipe_id = $1`,
	"synoptics":              `SELECT to_jsonb(x) FROM synoptics x WHERE id = $1`,
	"energy_meters":          `SELECT to_jsonb(x) FROM energy_meters x WHERE id = $1`,
	"energy_variables":       `SELECT to_jsonb(x) FROM energy_variables x WHERE id = $1`,
	"fdd_equipment":          `SELECT to_jsonb(x) FROM fdd_equipment x WHERE id = $1`,
	"occupancy_spaces":       `SELECT to_jsonb(x) FROM occupancy_spaces x WHERE id = $1`,
	"special_systems":        `SELECT to_jsonb(x) || jsonb_build_object('point_tag_ids', ARRAY(SELECT tag_id FROM special_points p WHERE p.system_id = x.id AND p.tag_id IS NOT NULL)) FROM special_systems x WHERE id = $1`,
	"quality_characteristic": `SELECT to_jsonb(x) FROM quality_characteristics x WHERE id = $1`,
	"haccp_ccps":             `SELECT to_jsonb(x) FROM haccp_ccps x WHERE id = $1`,
}

// plantTables are the tables whose rows are things of the plant.
var plantTables = map[string]Kind{"tags": Tag, "gateways": Gateway, "areas": Area, "sites": Site}

// addObject adds to r what the row id of table names. A row that does not
// exist names nothing: the handler answers for it.
func (s *Scope) addObject(ctx context.Context, table string, id int, r *refs) error {
	if k, ok := plantTables[table]; ok {
		r.add(k, id)
		return nil
	}
	query, ok := Documents[table]
	if !ok {
		return fmt.Errorf("plantscope: no way to read %q", table)
	}
	var raw sql.NullString
	err := s.db.QueryRowContext(ctx, query, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("plantscope: reading %s %d: %w", table, id, err)
	}
	doc, err := decode(raw.String)
	if err != nil {
		return fmt.Errorf("plantscope: reading %s %d: %w", table, id, err)
	}
	walker{}.collect(doc, nil, r)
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
