package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/naming"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
	"github.com/ralph/industrial-edge-middleware/internal/utility"
)

// The Utility pack's core-api side: when each tag's value arrived (for the
// remote sites view), and the water districts' minimum night flow with its
// alarm.

// arrivals remembers when each tag's last value reached core-api, and the
// time the value carried.
var arrivals = &utility.ArrivalTracker{}

// goodArrivals remembers the same of the trustworthy values only: the sign of
// life the comm_loss rules wait for.
var goodArrivals = &utility.ArrivalTracker{}

func noteArrival(v *models.TagPayload, retained bool) {
	note := (*utility.ArrivalTracker).Observe
	if retained {
		note = (*utility.ArrivalTracker).Kept
	}
	note(arrivals, v.TagID, v.Timestamp)
	if v.Quality == 0 && v.Value != nil {
		note(goodArrivals, v.TagID, v.Timestamp)
	}
}

// nightFlowNode is the HA node: only the active server evaluates nights.
var nightFlowNode *cluster.Node

// mnfAlarmType is the alarm_type of a night flow alarm.
const mnfAlarmType = "mnf_leak"

// redisCurrent reads a tag's live value's quality and time from Redis.
func redisCurrent(rc *redis.Client) func(int) (int, int64, bool) {
	return func(id int) (int, int64, bool) {
		if rc == nil {
			return 0, 0, false
		}
		raw, err := rc.Get(fmt.Sprintf("realtime:%d", id))
		if err != nil || raw == "" {
			return 0, 0, false
		}
		var v struct {
			Q  int   `json:"q"`
			Ts int64 `json:"ts"`
		}
		if json.Unmarshal([]byte(raw), &v) != nil {
			return 0, 0, false
		}
		return v.Q, v.Ts, true
	}
}

// evaluateNight computes a district's night, stores it, and raises the
// night flow alarm when it is over the threshold (clears it when it is
// back under): an alarm_events row on the district's net inflow tag, in
// the ISA-18.2 workflow like every alarm, fanned out (notifications,
// webhooks, the namespace).
func evaluateNight(ctx context.Context, db *sql.DB, d *utility.District, night time.Time) (handlers.MNFResult, error) {
	res := handlers.MNFResult{Night: night.Format("2006-01-02"), Action: "none"}
	nf, ok, err := d.Night(ctx, db, night)
	if err != nil {
		return res, err
	}
	if !ok {
		return res, handlers.ErrNoNightData
	}
	res.Flow = &nf
	res.Over = d.Threshold != nil && nf.MNF > *d.Threshold
	if _, err := db.ExecContext(ctx, `
		INSERT INTO water_mnf (district_id, night, mnf_m3h, mnf_at, avg_m3h, buckets, over, computed_at)
		VALUES ($1, $2::date, $3, $4, $5, $6, $7, now())
		ON CONFLICT (district_id, night) DO UPDATE SET mnf_m3h = EXCLUDED.mnf_m3h, mnf_at = EXCLUDED.mnf_at,
			avg_m3h = EXCLUDED.avg_m3h, buckets = EXCLUDED.buckets, over = EXCLUDED.over, computed_at = now()`,
		d.ID, res.Night, nf.MNF, nf.At, nf.Avg, nf.Buckets, res.Over); err != nil {
		return res, fmt.Errorf("storing the night: %w", err)
	}
	if d.NetTagID == nil || d.Threshold == nil {
		return res, nil
	}
	// The open alarm, if the workflow has not closed it meanwhile.
	var open *int
	if d.AlarmOpenID != nil {
		var cleared sql.NullTime
		if db.QueryRowContext(ctx, `SELECT clear_time FROM alarm_events WHERE id = $1`, *d.AlarmOpenID).Scan(&cleared) == nil && !cleared.Valid {
			open = d.AlarmOpenID
		}
	}
	now := time.Now()
	status := ""
	switch {
	case res.Over && open == nil:
		msg := fmt.Sprintf("%s: portata minima notturna %s m³/h, soglia %s m³/h (notte del %s), possibile perdita",
			d.Name, reports.FormatNumber(nf.MNF, 2, "it"), reports.FormatNumber(*d.Threshold, 2, "it"), night.Format("02/01/2006"))
		id, oerr := alarms.OpenEvent(ctx, db, *d.NetTagID, mnfAlarmType, "warning", msg, nf.MNF, now)
		if oerr != nil {
			return res, oerr
		}
		_, _ = db.ExecContext(ctx, `UPDATE water_districts SET alarm_event_id = $2 WHERE id = $1`, d.ID, id)
		res.AlarmID, res.Action, status = &id, "raised", "ACTIVE"
		fanOutUtilityAlarm(ctx, db, id, *d.NetTagID, status, msg, nf.MNF, now)
	case res.Over:
		res.AlarmID, res.Action = open, "kept"
	case open != nil:
		if cerr := alarms.ClearEvent(ctx, db, *open, now); cerr != nil {
			return res, cerr
		}
		_, _ = db.ExecContext(ctx, `UPDATE water_districts SET alarm_event_id = NULL WHERE id = $1`, d.ID)
		res.AlarmID, res.Action, status = open, "cleared", "CLEARED"
		fanOutUtilityAlarm(ctx, db, *open, *d.NetTagID, status, d.Name+": portata notturna di nuovo sotto la soglia", nf.MNF, now)
	}
	return res, nil
}

// fanOutUtilityAlarm sends an alarm the row of which is written through the
// path every alarm takes (handleAlarmEvent): notifications, webhooks, the
// namespace event, the workflow.
func fanOutUtilityAlarm(ctx context.Context, db *sql.DB, eventID, tagID int, status, message string, value float64, at time.Time) {
	fanOutTagAlarm(ctx, db, eventID, tagID, mnfAlarmType, "warning", status, message, value, at)
}

// fanOutTagAlarm sends an alarm a job wrote on a tag (alarms.OpenEvent:
// the water night flow, a HACCP deviation) through handleAlarmEvent.
func fanOutTagAlarm(ctx context.Context, db *sql.DB, eventID, tagID int, alarmType, severity, status, message string, value float64, at time.Time) {
	var alias, site, area, gw string
	var org int
	if err := db.QueryRowContext(ctx, `
		SELECT COALESCE(t.alias, t.code), s.name, ar.name, g.name, s.org_id FROM tags t JOIN gateways g ON g.id = t.gateway_id
		JOIN areas ar ON ar.id = g.area_id JOIN sites s ON s.id = ar.site_id WHERE t.id = $1`, tagID).
		Scan(&alias, &site, &area, &gw, &org); err != nil {
		log.Printf("[ALARM] %s alarm %d: %v", alarmType, eventID, err)
		return
	}
	payload, _ := json.Marshal(map[string]interface{}{
		"event_id": eventID, "tag_id": tagID, "status": status, "alarm_type": alarmType, "severity": severity,
		"message": message, "value_at_trigger": value, "tag_alias": alias, "timestamp": at.UnixMilli(),
	})
	topic := fmt.Sprintf("sys/alarms/%d/%s/%s/%s/%s", org, naming.Slug(site), naming.Slug(area), naming.Slug(gw), naming.Slug(alias))
	handleAlarmEvent(topic, payload, db)
}

// runNightFlowJob evaluates, every ten minutes, each district whose night
// window ended today (in its zone) and has no result yet, skipping the
// organizations that switched the water module off. Only the active
// server runs it.
func runNightFlowJob(db *sql.DB, node *cluster.Node) {
	tick := time.NewTicker(10 * time.Minute)
	defer tick.Stop()
	for range tick.C {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		if node != nil {
			if role, err := node.Observe(ctx); err != nil || role == cluster.Standby {
				cancel()
				continue
			}
		}
		off := modules.OrgsWithout(ctx, db, modules.Water)
		list, err := utility.Districts(ctx, db, 0)
		if err != nil {
			log.Printf("[WATER] districts: %v", err)
		}
		for i := range list {
			d := &list[i]
			if off[d.OrgID] {
				continue
			}
			now := time.Now().In(d.Location())
			_, end := d.NightWindow(now)
			if now.Before(end) {
				continue
			}
			var done bool
			_ = db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM water_mnf WHERE district_id = $1 AND night = $2::date)`,
				d.ID, now.Format("2006-01-02")).Scan(&done)
			if done {
				continue
			}
			if res, err := evaluateNight(ctx, db, d, now); err != nil {
				log.Printf("[WATER] district %s: %v", d.Name, err)
			} else if res.Action != "none" {
				log.Printf("[WATER] district %s: night flow %.2f m³/h, alarm %s", d.Name, res.Flow.MNF, res.Action)
			}
		}
		cancel()
	}
}
