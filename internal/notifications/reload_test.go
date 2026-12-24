package notifications

import (
	"database/sql"
	"testing"
	"time"

	_ "github.com/lib/pq" // the driver
)

// "The database is down" is sent on channels whose settings are in the
// database: not being able to read them must not switch them off.
func TestChannelsSurviveADatabaseThatIsDown(t *testing.T) {
	db, err := sql.Open("postgres", "postgres://x:x@127.0.0.1:1/x?sslmode=disable&connect_timeout=2")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	d := &Dispatcher{db: db, rateLimit: newRateLimiter(100, time.Minute), minSeverity: 1, notifyOnCleared: true,
		channels: []Channel{newSlackChannel(map[string]string{"notif_slack_enabled": "true", "notif_slack_webhook_url": "http://127.0.0.1/hook"})}}
	if !d.channels[0].Enabled() {
		t.Fatal("the channel of this test is not configured")
	}
	d.reload()
	if len(d.channels) != 1 || !d.channels[0].Enabled() || !d.notifyOnCleared {
		t.Fatalf("the database is down and nobody can be told: %+v", d.channels)
	}
}
