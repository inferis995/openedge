package edgesync

import (
	"slices"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagstore"
)

// What a tag is on the platform it is on the box, every property of it: the
// box's drivers convert, filter, judge and refuse as the platform's would.
//
//nolint:gocyclo // one scenario against Postgres, step by step
func TestTheBoxHasTheWholeTag(t *testing.T) {
	conn := dbtest.Open(t)
	tag := func(id int, alias, code, more string) models.Tag {
		tg := models.NewTag(7, code, alias, "REAL")
		if _, err := tagstore.Merge(&tg, []byte(more)); err != nil {
			t.Fatal(err)
		}
		tg.ID = id
		return tg
	}
	threshold := 9.0
	cfg := &Config{
		OrgID: 4, OrgName: "Acme", Sites: []Site{{ID: 5, OrgID: 4, Name: "Plant"}}, Areas: []Area{{ID: 6, SiteID: 5, Name: "Line"}},
		Gateways: []models.Gateway{{ID: 7, AreaID: 6, Name: "PLC", DriverType: "S7", ConnectionConfig: models.ConnectionConfig{"host": "10.0.0.1"}, ScanRateMs: 1000, Enabled: true}},
		Tags: []models.Tag{
			tag(70, "pressure", "DB1.DBD0", `{"description":"supply","scan_rate_ms":250,"byte_order":"","filter_s":2.5,"scaling_enabled":true,"scaling_mode":"table",
				"scaling_table":[[0,0],[100,10],[200,15]],"write_access":"admin","write_min":1,"write_max":8,"eu_unit":"bar","value_labels":{"0":"off"}}`),
			tag(71, "level", "DB1.DBD4", `{"historize":true}`),
		},
		Alarms:   []models.AlarmDefinition{{ID: 700, TagID: 70, AlarmType: "high", Threshold: &threshold, Severity: "critical", Enabled: true}},
		Settings: map[string]string{"publish_mode": "sparkplug", "rbe_heartbeat_seconds": "30", "smtp_password": "x"},
	}
	ch, err := ApplyAndReport(t.Context(), conn, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !ch.Settings {
		t.Error("the settings changed and nobody is told")
	}
	check := func() {
		t.Helper()
		for i := range cfg.Tags {
			got, gerr := tagstore.Get(t.Context(), conn, cfg.Tags[i].ID)
			if gerr != nil {
				t.Fatal(gerr)
			}
			if diff := tagstore.Changed(got, &cfg.Tags[i]); len(diff) > 0 {
				t.Errorf("tag %d on the box differs in %v", got.ID, diff)
			}
		}
	}
	check()
	revisions := func() (n int) {
		t.Helper()
		if err = conn.QueryRowContext(t.Context(), `SELECT count(*) FROM tag_revisions`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	was := revisions()
	if ch, err = ApplyAndReport(t.Context(), conn, cfg); err != nil || ch.Settings {
		t.Errorf("the same configuration again: %+v, %v", ch, err)
	}
	if n := revisions(); n != was {
		t.Errorf("the same configuration left %d revisions, then %d", was, n)
	}

	// Two tags swap their names, one goes, one comes.
	cfg.Tags[0].Alias, cfg.Tags[1].Alias = cfg.Tags[1].Alias, cfg.Tags[0].Alias
	cfg.Tags = append(cfg.Tags, tag(72, "flow", "DB1.DBD8", `{}`))
	if err = Apply(t.Context(), conn, cfg); err != nil {
		t.Fatal(err)
	}
	check()
	cfg.Tags, cfg.Alarms = cfg.Tags[1:], nil
	if err = Apply(t.Context(), conn, cfg); err != nil {
		t.Fatal(err)
	}
	left, err := tagstore.List(t.Context(), conn, `ORDER BY t.id`)
	if err != nil || len(left) != 2 || left[0].ID != 71 {
		t.Errorf("the box has %+v, %v", left, err)
	}

	var keys []string
	rows, err := conn.QueryContext(t.Context(), `SELECT key FROM global_settings WHERE key IN ('publish_mode', 'smtp_password') AND value IN ('sparkplug', 'x')`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k)
	}
	if err := rows.Err(); err != nil || !slices.Equal(keys, []string{"publish_mode"}) {
		t.Errorf("settings written: %v, %v", keys, err)
	}
}

// A box with a key of its own encrypts the passwords it is sent, and the same
// configuration again does not change a letter: its drivers watch it.
func TestTheBoxEncryptsThePasswords(t *testing.T) {
	conn := dbtest.Open(t)
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	cfg := &Config{
		OrgID: 4, OrgName: "Acme", Sites: []Site{{ID: 5, OrgID: 4, Name: "Plant"}}, Areas: []Area{{ID: 6, SiteID: 5, Name: "Line"}},
		Gateways: []models.Gateway{{ID: 7, AreaID: 6, Name: "UA", DriverType: "OPC_UA", ScanRateMs: 1000, Enabled: true,
			ConnectionConfig: models.ConnectionConfig{"endpoint": "opc.tcp://a:4840", "password": "s3cret"}}},
	}
	stored := func() (c models.ConnectionConfig) {
		t.Helper()
		if err := Apply(t.Context(), conn, cfg); err != nil {
			t.Fatal(err)
		}
		if err := conn.QueryRowContext(t.Context(), `SELECT connection_config FROM gateways WHERE id = 7`).Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	first := stored()
	if opened, lost := first.Open(crypto.GatewayKey(7)); first.HasPlainSecrets() || len(lost) > 0 || opened["password"] != "s3cret" {
		t.Errorf("the box has %v", first)
	}
	if again := stored(); again["password"] != first["password"] {
		t.Error("the same password became another text")
	}
}
