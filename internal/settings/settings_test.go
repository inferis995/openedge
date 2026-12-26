package settings

import (
	"database/sql"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

func TestTheSettingsTheDriversRead(t *testing.T) {
	defaults := models.GlobalSettings{PublishMode: models.PublishModeDual, RBEHeartbeatSeconds: 60}
	for _, c := range []struct {
		values map[string]string
		want   models.GlobalSettings
	}{
		{nil, defaults},
		{map[string]string{"publish_mode": "DUAL", "rbe_heartbeat_seconds": "a minute", "rbe_deadband_percent": "", "write_command_max_age_seconds": "1.5"}, defaults},
		{map[string]string{"publish_mode": "sparkplug_only", "rbe_heartbeat_seconds": "-1", "rbe_deadband_percent": "0.5", "write_command_max_age_seconds": "30"},
			models.GlobalSettings{PublishMode: models.PublishModeSparkplugOnly, RBEHeartbeatSeconds: -1, RBEDeadbandPercent: 0.5, WriteCommandMaxAgeSeconds: 30}},
	} {
		if got := parse(c.values); got != c.want {
			t.Errorf("%v: %+v, want %+v", c.values, got, c.want)
		}
	}
}

// A driver starts without its database, with the defaults.
func TestWithoutADatabaseTheDefaults(t *testing.T) {
	db, err := sql.Open("postgres", "host=127.0.0.1 port=1 dbname=x sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if got := NewManager(db).Get(); *got != parse(nil) {
		t.Errorf("%+v", got)
	}
}
