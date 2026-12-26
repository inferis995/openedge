package tagstore

import (
	"context"
	"fmt"
	"strings"

	"github.com/lib/pq"
)

// Use is one thing that stops working, or loses its data, without the tag.
type Use struct {
	// Kind is what it is ("synoptic", "alarm", "oee"…), for the interface to
	// name; Name says which one, when it has a name.
	Kind string `json:"kind"`
	ID   int64  `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

// referrers are the places that name a tag: queries that take the ids of the
// tags and return (tag, id, name), each once. The tables with a foreign key to
// tags are found by themselves (foreignUses); these are the ones the database
// does not know about, and the ones worth naming one by one.
var referrers = []struct{ kind, query string }{
	{"synoptic", `SELECT DISTINCT m[1]::int, x.id, x.name FROM synoptics x,
		regexp_matches(x.layout::text, '"(?:tagId|tag_id)": *"?(\d{1,9})"?[,}\]]', 'g') m WHERE m[1]::int = ANY($1)`},
	{"trend_view", `SELECT DISTINCT m[1]::int, x.id, x.name FROM trend_views x,
		regexp_matches(x.query, '(?:pens=|,|%2C)(\d{1,9})(?=:|%3A|,|%2C|&|$)', 'gi') m WHERE m[1]::int = ANY($1)`},
	{"calculated_tag", `SELECT DISTINCT i, c.tag_id, t.alias FROM calculated_tags c JOIN tags t ON t.id = c.tag_id, unnest(c.inputs) i WHERE i = ANY($1)`},
	{"rule", `SELECT i, x.id, x.name FROM automation_rules x, unnest(x.inputs) i WHERE i = ANY($1)
		UNION SELECT m[1]::int, x.id, x.name FROM automation_rules x, ` + tagIDsIn("x.actions") + ` WHERE m[1]::int = ANY($1)`},
	{"schedule", `SELECT DISTINCT i, x.id, x.name FROM automation_schedules x, unnest(x.tag_ids) i WHERE i = ANY($1)`},
	{"scene", `SELECT DISTINCT m[1]::int, x.id, x.name FROM automation_scenes x, ` + tagIDsIn("x.steps") + ` WHERE m[1]::int = ANY($1)`},
	{"interlock", `SELECT x.target_tag_id, x.id, x.name FROM interlocks x WHERE x.target_tag_id = ANY($1)
		UNION SELECT m[1]::int, x.id, x.name FROM interlocks x, ` + tagIDsIn("x.definition") + ` WHERE m[1]::int = ANY($1)`},
	{"sequence", `SELECT DISTINCT m[1]::int, x.id, x.name FROM sequences x, ` + tagIDsIn("x.definition") + ` WHERE m[1]::int = ANY($1)`},
	{"recipe", `SELECT DISTINCT v.tag_id, r.id, r.name FROM recipe_values v JOIN recipes r ON r.id = v.recipe_id WHERE v.tag_id = ANY($1)`},
	{"kpi", `SELECT tag_id, id, name FROM custom_kpis WHERE tag_id = ANY($1)`},
	{"alarm", `SELECT tag_id, id, alarm_type FROM alarm_definitions WHERE tag_id = ANY($1)`},
	{"report", `SELECT DISTINCT p.tag, x.id, x.name FROM report_templates x, ` + numbersAt("x.definition", "$.sections[*].tags[*]", "$.sections[*].tiles[*].tag_id") + ` WHERE p.tag = ANY($1)`},
	{"diagnosis", `SELECT DISTINCT p.tag, x.id, x.name FROM fdd_equipment x, ` + numbersAt("x.roles", "$.*") + ` WHERE p.tag = ANY($1)`},
	{"space", `SELECT DISTINCT p.tag, x.id, x.name FROM occupancy_spaces x, ` + numbersAt("x.sources", "$[*].tag_id") + ` WHERE p.tag = ANY($1)`},
	{"batch_unit", `SELECT DISTINCT p.tag, a.id, c.name || ' · ' || a.name FROM batch_equipment_units u JOIN batch_equipment_classes c ON c.id = u.class_id
		JOIN assets a ON a.id = u.asset_id, ` + numbersAt("u.tags", "$.*") + ` WHERE p.tag = ANY($1)`},
	{"batch_recipe", `SELECT DISTINCT m[1]::int, r.id, r.name || ' v' || v.version FROM batch_recipe_versions v JOIN batch_recipes r ON r.id = v.recipe_id,
		` + tagIDsIn("v.procedure") + ` WHERE v.status <> 'obsolete' AND m[1]::int = ANY($1)`},
	{"signature", `SELECT DISTINCT p.tag, 0, x.action FROM esign_action_settings x, ` + numbersAt("x.scope", "$.tag_ids[*]") + ` WHERE p.tag = ANY($1)`},
	{"legal_hold", `SELECT DISTINCT i, x.id, x.name FROM legal_holds x, unnest(x.tag_ids) i WHERE x.released_at IS NULL AND i = ANY($1)`},
	{"retention", `SELECT DISTINCT i, x.id, x.name FROM compliance_tag_groups x, unnest(x.tag_ids) i WHERE i = ANY($1)`},
	{"machine", `SELECT DISTINCT x.tag_id, a.id, a.name FROM asset_tags x JOIN assets a ON a.id = x.asset_id WHERE x.tag_id = ANY($1)`},
}

// tagIDsIn finds every "tag_id": N of a JSON column, wherever it is, as m[1].
func tagIDsIn(column string) string {
	return `regexp_matches(` + column + `::text, '"tag_id": *(\d{1,9})[,}]', 'g') m`
}

// numbersAt is the whole numbers at some places of a JSON column, as p.tag.
func numbersAt(column string, paths ...string) string {
	var at []string
	for _, path := range paths {
		at = append(at, `SELECT v FROM jsonb_path_query(`+column+`, '`+path+`') v`)
	}
	return `LATERAL (SELECT CASE WHEN v #>> '{}' ~ '^\d{1,9}$' THEN (v #>> '{}')::int END AS tag FROM (` + strings.Join(at, " UNION ALL ") + `) q) p`
}

// named are the tables with a foreign key that referrers already covers, or
// that hold the tag's own data: they go with it and nobody else misses them.
var named = map[string]bool{
	"calculated_tags": true, "interlocks": true, "recipe_values": true, "custom_kpis": true,
	"alarm_definitions": true, "asset_tags": true,

	"tag_history": true, "alarm_events": true, "tag_bands": true, "calc_status": true,
	"user_favorites": true, "eng_points": true, "forecast_status": true, "tag_forecasts": true, "tag_shadow": true,
}

// Usage lists what uses a tag. A tag used to be deleted without a word, and
// with it its alarms and the counters of the OEE of its line; the synoptic
// that showed it went on with an empty field.
func Usage(ctx context.Context, db DB, tagID int) ([]Use, error) {
	uses, err := UsageOf(ctx, db, []int{tagID})
	if err != nil {
		return nil, err
	}
	if uses[tagID] == nil {
		return []Use{}, nil
	}
	return uses[tagID], nil
}

// UsageOf is Usage for many tags; one that nothing uses is not in it.
func UsageOf(ctx context.Context, db DB, tagIDs []int) (map[int][]Use, error) {
	out := map[int][]Use{}
	for _, r := range referrers {
		if err := collect(ctx, db, out, r.kind, r.query+" ORDER BY 1, 3, 2", tagIDs); err != nil {
			return nil, fmt.Errorf("%s: %w", r.kind, err)
		}
	}
	return out, foreignUses(ctx, db, out, tagIDs)
}

func collect(ctx context.Context, db DB, out map[int][]Use, kind, query string, tagIDs []int) error {
	rows, err := db.QueryContext(ctx, query, pq.Array(tagIDs))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		u := Use{Kind: kind}
		var tag int
		if err := rows.Scan(&tag, &u.ID, &u.Name); err != nil {
			return err
		}
		out[tag] = append(out[tag], u)
	}
	return rows.Err()
}

// foreignUses adds the tables whose rows point to a tag by a foreign key and
// that nobody listed above: whatever a module added since. A row that has a
// name says it, the others the column that points to the tag.
func foreignUses(ctx context.Context, db DB, out map[int][]Use, tagIDs []int) error {
	rows, err := db.QueryContext(ctx, `
		SELECT c.relname, a.attname, (SELECT count(*) = 2 FROM pg_attribute n WHERE n.attrelid = c.oid AND NOT n.attisdropped
			AND (n.attname = 'id' AND n.atttypid IN ('int4'::regtype, 'int8'::regtype) OR n.attname = 'name'))
		FROM pg_constraint k
		JOIN pg_class c ON c.oid = k.conrelid
		JOIN pg_attribute a ON a.attrelid = k.conrelid AND a.attnum = k.conkey[1]
		WHERE k.contype = 'f' AND k.confrelid = 'tags'::regclass
		  AND c.relnamespace = (SELECT relnamespace FROM pg_class WHERE oid = 'tags'::regclass)
		  AND array_length(k.conkey, 1) = 1
		ORDER BY 1, 2`)
	if err != nil {
		return err
	}
	type ref struct {
		table, column string
		named         bool
	}
	var refs []ref
	for rows.Next() {
		var r ref
		if err := rows.Scan(&r.table, &r.column, &r.named); err != nil {
			_ = rows.Close()
			return err
		}
		if !named[r.table] {
			refs = append(refs, r)
		}
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range refs {
		what := "0, " + pq.QuoteLiteral(r.column)
		if r.named {
			what = "id, COALESCE(name::text, '')"
		}
		column := pq.QuoteIdentifier(r.column)
		// #nosec G201 -- the names come from the catalog, quoted.
		q := fmt.Sprintf(`SELECT DISTINCT %s, %s FROM %s WHERE %s = ANY($1) ORDER BY 1, 3, 2`, column, what, pq.QuoteIdentifier(r.table), column)
		if err := collect(ctx, db, out, r.table, q, tagIDs); err != nil {
			return fmt.Errorf("%s: %w", r.table, err)
		}
	}
	return nil
}
