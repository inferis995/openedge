package main

import (
	"testing"
)

// The transitions of one rule are acted on in their order: an alarm opened
// and cleared while nobody was here is not left open.
func TestTheTransitionsOfARuleKeepTheirOrder(t *testing.T) {
	conn, _ := writePlant(t)
	for _, q := range []string{
		`INSERT INTO automation_rules (id, org_id, name, condition, actions)
			SELECT i, 101, 'rule ' || i, 'x', '[{"type":"alarm","tag_id":201}]' FROM generate_series(1, 5) i`,
		`INSERT INTO rule_state (rule_id) SELECT generate_series(1, 5)`,
		`INSERT INTO rule_events (rule_id, org_id, from_state, to_state, fired, at, created_at)
			SELECT r, 101, '', CASE WHEN n % 2 = 1 THEN 'active' ELSE 'cleared' END, true, now(), now() - interval '10 seconds'
			FROM generate_series(1, 6) n, generate_series(1, 5) r ORDER BY n, r`,
	} {
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	sweepRuleEvents(conn, nil)
	var made, open, out int
	if err := conn.QueryRowContext(t.Context(), `SELECT count(*), count(*) FILTER (WHERE clear_time IS NULL),
		(SELECT count(*) FROM rule_events WHERE outcome::text LIKE '%no alarm open%') FROM alarm_events`).Scan(&made, &open, &out); err != nil {
		t.Fatal(err)
	}
	if made != 15 || open != 0 || out != 0 {
		t.Errorf("%d alarms, %d left open, %d cleared before they were opened: want 15, 0, 0", made, open, out)
	}
}
