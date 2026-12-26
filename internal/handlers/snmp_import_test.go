package handlers

import (
	"database/sql"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestSNMPImport(t *testing.T) {
	db, sent, call := importBench(t, "SNMP", func(db *sql.DB, sent *reloads) gin.HandlerFunc { return NewSNMPHandler(db, sent).Import })
	if _, err := db.ExecContext(t.Context(), `
		INSERT INTO tags (gateway_id, code, alias, data_type) VALUES
			(71, '1.3.6.1.2.1.33.1.2.5.0', 'Batteria', 'DINT'), (71, '1.3.6.1.9.1.0', 'upsbatterystatus', 'REAL');
		INSERT INTO snmp_objects (gateway_id, oid, preset, type, value) VALUES
			(71, '1.3.6.1.2.1.33.1.2.1.0', 'ups', 'INTEGER', '2'), (71, '1.3.6.1.2.1.33.1.2.5.0', 'ups', 'INTEGER', '2724'),
			(71, '1.3.6.1.2.1.33.1.1.2.0', 'ups', 'OCTET STRING', 'OpenUPS'), (71, '1.3.6.1.2.1.33.1.3.3.1.2.1', 'ups', 'INTEGER', '500'),
			(71, '1.3.6.1.2.1.31.1.1.1.6.3', 'interfaces', 'Counter64', '18446744073709551615'), (71, '1.3.6.1.2.1.2.2.1.2.3', 'interfaces', 'OCTET STRING', 'eth3'),
			(71, '1.3.6.1.4.1.9.1.0', 'custom', 'Counter64', '7'), (71, '1.3.6.1.4.1.9.2.0', 'custom', 'INTEGER', '-7'), (71, '1.3.6.1.4.1.9.3.0', 'custom', 'OCTET STRING', 'on')`); err != nil {
		t.Fatal(err)
	}
	// The battery voltage is a tag already, with another factor.
	r := call(`{"presets": ["ups", "entity_sensor"], "points": [
		{"oid": "1.3.6.1.2.1.31.1.1.1.6.3"}, {"oid": ".1.3.6.1.4.1.9.1.0"}, {"oid": "1.3.6.1.4.1.9.2.0"},
		{"oid": "1.3.6.1.4.1.9.3.0", "name": "Stato", "unit": "x"}, {"oid": "1.3.6.1.4.1.9.4.0", "factor": 0.1, "data_type": "LREAL"},
		{"oid": "1.3.6.1.2.1.33.1.2.5"}, {"oid": "1.3.6.1.4.1.9.5.0", "factor": 0}, {"oid": "1.3.6.1.4.1.9.5.0", "data_type": "BOOL", "factor": 2}, {"oid": "9.9"}]}`)
	if r.Created != 7 || r.Skipped != 1 || len(r.Errors) != 5 {
		t.Errorf("%+v", r)
	}
	want := `Batteria|1.3.6.1.2.1.33.1.2.5.0|DINT|
upsbatterystatus|1.3.6.1.9.1.0|REAL|
upsBatteryStatus 1.3.6.1.2.1.33.1.2.1.0|1.3.6.1.2.1.33.1.2.1.0|INT|
upsInputFrequency.1|1.3.6.1.2.1.33.1.3.3.1.2.1*0.1|REAL|Hz
eth3 ifHCInOctets|1.3.6.1.2.1.31.1.1.1.6.3|ULINT|B
1.3.6.1.4.1.9.1.0|1.3.6.1.4.1.9.1.0|ULINT|
1.3.6.1.4.1.9.2.0|1.3.6.1.4.1.9.2.0|DINT|
Stato|1.3.6.1.4.1.9.3.0|STRING|x
1.3.6.1.4.1.9.4.0|1.3.6.1.4.1.9.4.0*0.1|LREAL|`
	if got := tagsOf(t, db); got != want {
		t.Errorf("the tags are\n%s\nwant\n%s", got, want)
	}
	var state string
	if err := db.QueryRowContext(t.Context(), `SELECT value_labels->>'2' FROM tags WHERE code = '1.3.6.1.2.1.33.1.2.1.0'`).Scan(&state); err != nil || state != "normal" {
		t.Errorf("state 2 of the battery is %q: %v", state, err)
	}
	if len(*sent) != 1 {
		t.Errorf("%d messages to the driver, want one reload", len(*sent))
	}
}
