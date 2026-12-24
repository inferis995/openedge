package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
)

const commLossEvery = 5 * time.Minute

// startCommLossSweep judges the comm_loss rules from what core-api hears. A
// silence it opens is notified by the watch over missed alarms
// (alarm_attend.go), the end of one here.
func startCommLossSweep(db *sql.DB, rc *redis.Client) {
	sweep := &alarms.CommLossSweep{
		DB: db,
		Heard: func(tagID int) (time.Time, bool) {
			at := lastHeard(rc, []int64{int64(tagID)}, time.Now())
			return at, !at.IsZero()
		},
		Listening: plant.from,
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
