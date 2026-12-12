package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/energy"
	"github.com/ralph/industrial-edge-middleware/internal/naming"
)

// The Energia pack (internal/energy, docs/modules/ENERGY.md): its jobs run here, on
// the active server — the energy_daily aggregation, the quarter-hour peak
// forecast with its alarm, the …/_energy summaries on the namespace.

// newEnergyService builds the pack's service. The peak alarm goes through
// the platform's alarm path: an alarm_events row, then the fan-out every
// alarm gets (notifications, webhooks, the screens, the namespace event).
func newEnergyService(db *sql.DB, node *cluster.Node) *energy.Service {
	svc := energy.NewService(db)
	svc.Node = node
	if s, err := strconv.Atoi(os.Getenv("OPENEDGE_ENERGY_PEAK_TICK_SECONDS")); err == nil && s > 0 {
		svc.PeakEvery = time.Duration(s) * time.Second
	}
	if m, err := strconv.Atoi(os.Getenv("OPENEDGE_ENERGY_DAILY_MINUTES")); err == nil && m > 0 {
		svc.DailyEvery = time.Duration(m) * time.Minute
	}
	svc.Alarms = energy.AlarmHooks{
		Open: func(ctx context.Context, org, tagID int, severity, message string, value float64, at time.Time) (int, error) {
			id, err := alarms.OpenEvent(ctx, db, tagID, "energy_peak", severity, message, value, at)
			if err != nil {
				return 0, err
			}
			alarmFanout(ctx, db, "energy_peak", org, tagID, id, "ACTIVE", severity, message, value, at)
			return id, nil
		},
		Clear: func(ctx context.Context, org, tagID, eventID int, severity, message string, value float64, at time.Time) error {
			if err := alarms.ClearEvent(ctx, db, eventID, at); err != nil {
				return err
			}
			alarmFanout(ctx, db, "energy_peak", org, tagID, eventID, "CLEARED", severity, message, value, at)
			return nil
		},
	}
	return svc
}

// alarmFanout hands an alarm, already written (the energy peak, an
// interlock's, a sequence's), to the path every alarm takes (as a rule's
// alarm does).
func alarmFanout(ctx context.Context, db *sql.DB, alarmType string, org, tagID, eventID int, status, severity, message string, value float64, at time.Time) {
	var alias, site, area, gw string
	var tagOrg int
	if err := db.QueryRowContext(ctx, `
		SELECT t.alias, s.name, ar.name, g.name, s.org_id FROM tags t JOIN gateways g ON g.id = t.gateway_id
		JOIN areas ar ON ar.id = g.area_id JOIN sites s ON s.id = ar.site_id WHERE t.id = $1`, tagID).
		Scan(&alias, &site, &area, &gw, &tagOrg); err != nil || tagOrg != org {
		return
	}
	payload, _ := json.Marshal(map[string]interface{}{
		"event_id": eventID, "tag_id": tagID, "status": status, "alarm_type": alarmType, "severity": severity,
		"message": message, "value_at_trigger": value, "tag_alias": alias, "timestamp": at.UnixMilli(),
	})
	topic := fmt.Sprintf("sys/alarms/%d/%s/%s/%s/%s", org, naming.Slug(site), naming.Slug(area), naming.Slug(gw), naming.Slug(alias))
	handleAlarmEvent(topic, payload, db)
}
