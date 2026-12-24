package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"sync/atomic"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
)

const commLossEvery = 5 * time.Minute

// startCommLossSweep judges the comm_loss rules from what core-api hears. A
// silence it opens is notified by the watch over missed alarms
// (alarm_attend.go), the end of one here.
func startCommLossSweep(db *sql.DB, c *mqtt.Client) {
	var connected atomic.Int64
	c.OnConnected(func() { connected.Store(time.Now().UnixMilli()) })
	sweep := &alarms.CommLossSweep{
		DB: db,
		Heard: func(tagID int) (time.Time, bool) {
			a, ok := goodArrivals.Get(tagID)
			return a.At, ok
		},
		Listening: func() time.Time {
			if ms := connected.Load(); ms > 0 && c.IsConnected() {
				return time.UnixMilli(ms)
			}
			return time.Time{}
		},
		Cleared: func(ev alarms.ClearedEvent) {
			body, err := json.Marshal(map[string]interface{}{"event_id": ev.ID, "tag_id": ev.TagID, "definition_id": ev.DefinitionID,
				"status": "CLEARED", "alarm_type": alarms.AlarmCommLoss, "severity": ev.Severity, "message": ev.Message,
				"tag_alias": ev.TagAlias, "timestamp": ev.At.UnixMilli()})
			if err != nil {
				log.Printf("[ALARM] end of alarm %d: %v", ev.ID, err)
				return
			}
			handleAlarmEvent(fmt.Sprintf("sys/alarms/%d", ev.OrgID), body, db)
		},
	}
	sweep.Start(context.Background(), commLossEvery)
}
