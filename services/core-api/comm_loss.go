package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/livevalue"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
)

// The comm_loss rules, judged from what core-api hears.

const commLossEvery = 5 * time.Minute

// startCommLossSweep judges the comm_loss rules from what core-api hears. A
// silence it opens is notified by the watch over missed alarms
// (alarm_attend.go), the end of one here.
func startCommLossSweep(db *sql.DB, rc *redis.Client) {
	sweep := &alarms.CommLossSweep{
		DB: db,
		Heard: func(tagID int) (time.Time, bool) {
			at := lastHeard(rc, tagID)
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

// lastHeard is when the last good reading of a tag came: when it arrived, or,
// from before this process and in the modes in which only the historian sees
// the values, the time the live value carries. Zero when nobody knows.
func lastHeard(rc *redis.Client, tag int) time.Time {
	a, _ := goodArrivals.Get(tag)
	if rc == nil {
		return a.At
	}
	v, ok := livevalue.One(rc, tag)
	if at := time.UnixMilli(v.Timestamp); ok && v.Timestamp > 0 && v.Quality == models.QualityGood && v.Reason != models.ReasonManual && at.After(a.At) {
		return at
	}
	return a.At
}
