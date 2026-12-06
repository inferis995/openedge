package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/calc"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/gatewayhealth"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/naming"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// The calculated tags and the rules (internal/calc, docs/CALCULATED_TAGS.md).
//
// The historian sees every value of the platform, so the engine lives here:
// each value is handed to it (one map lookup for a tag nothing reads), what a
// calculated tag computes is published on its own namespace topic, retained,
// as a driver would — and comes back here to be stored like any value.
//
// The gateways that hold calculated tags (driver type CALCULATED) have no
// driver: their link state and their tags' alarm rules are this service's.
// Only the active server of a pair does any of it.

// calcPublishers is how many goroutines publish the engine's values, so a
// slow broker round trip does not hold up the evaluation.
const calcPublishers = 4

type calcService struct {
	s      *HistorianService
	engine *calc.Engine
	mq     *mqtt.Client
	pub    chan calcPub

	published, failed, dropped atomic.Int64

	alarmMu  sync.Mutex
	alarms   map[int]*alarms.Manager // per CALCULATED gateway
	alarmCtx context.Context
}

type calcPub struct {
	topic   string
	payload []byte
	retain  bool
}

// startCalc starts the engine and what goes with it.
func (s *HistorianService) startCalc(ctx context.Context, mq *mqtt.Client) *calcService {
	cs := &calcService{s: s, mq: mq, pub: make(chan calcPub, 20000), alarms: map[int]*alarms.Manager{}, alarmCtx: ctx}
	for i := 0; i < calcPublishers; i++ {
		go cs.publisher()
	}
	cs.engine = &calc.Engine{Store: &calc.DBStore{DB: s.db}, Out: cs}

	// Only the active server evaluates. A single server is always active.
	node := cluster.FromEnv(s.db)
	if !node.Enabled() {
		cs.engine.SetActive(true)
	}
	cs.engine.Start(ctx)
	if node.Enabled() {
		// Observed, never taken: driver-manager holds the role of this
		// server (shared mode's lock), the historian follows it.
		go node.WatchObserved(ctx, 5*time.Second, func(role string, err error) {
			active := role == cluster.Active || role == cluster.Single
			log.Printf("[CALC] this server is %s: calculated tags and rules %s", role, map[bool]string{true: "evaluated here", false: "left to the active server"}[active])
			cs.engine.SetActive(active)
		})
	}

	if err := mq.Subscribe(calc.ReloadTopic, func(string, []byte) { cs.engine.Reload() }); err != nil {
		log.Printf("[CALC] subscribe %s: %v", calc.ReloadTopic, err)
	}
	// An alarm rule of a calculated tag changed (core-api asks the gateway's
	// "driver" to reload, which is us).
	if err := mq.Subscribe("sys/command/reload/+", cs.handleGatewayReload); err != nil {
		log.Printf("[CALC] subscribe sys/command/reload/+: %v", err)
	}
	go cs.heartbeat(ctx)
	go cs.report(ctx)
	return cs
}

// observe hands the engine a value from the namespace.
func (cs *calcService) observe(tagID int, v interface{}, ts int64, q int) {
	if cs != nil {
		cs.engine.Observe(tagID, v, ts, q)
	}
}

func (cs *calcService) stop() {
	if cs != nil {
		cs.engine.Stop()
	}
}

// PublishValue publishes a calculated tag's value on its topic, retained, as
// a driver does; the tag's alarm rules are judged on it.
func (cs *calcService) PublishValue(orgID, tagID int, smp calc.Sample) error {
	t, ok := cs.s.uns.Tag(orgID, tagID)
	if !ok {
		return fmt.Errorf("tag %d has no namespace topic yet", tagID)
	}
	b, err := json.Marshal(models.TagPayload{TagID: tagID, OrgID: orgID, Value: smp.V, Timestamp: smp.Ts,
		Quality: smp.Q, EUScaled: true})
	if err != nil {
		return err
	}
	if !cs.enqueue(calcPub{topic: t.Topic, payload: b, retain: true}) {
		return fmt.Errorf("the broker is not keeping up: value dropped")
	}
	cs.evaluateAlarms(t, smp)
	return nil
}

// enqueue hands a message to the publishers, waiting at most two seconds
// when they are behind. The wait is bounded because the MQTT client that
// publishes is the one that delivers the values: blocked for good, the
// historian would stop reading the broker it is waiting on.
func (cs *calcService) enqueue(p calcPub) bool {
	select {
	case cs.pub <- p:
		return true
	default:
	}
	t := time.NewTimer(2 * time.Second)
	defer t.Stop()
	select {
	case cs.pub <- p:
		return true
	case <-t.C:
		if cs.dropped.Add(1)%1000 == 1 {
			log.Printf("[CALC] the publishers are behind: %d messages dropped so far", cs.dropped.Load())
		}
		return false
	}
}

// RuleEvent tells core-api a rule moved: it reads the event from the
// database and carries out the actions.
func (cs *calcService) RuleEvent(ev *calc.RuleEvent) {
	b, _ := json.Marshal(calc.RuleEventMessage{EventID: ev.EventID, RuleID: ev.RuleID})
	// Dropped, core-api's sweep still finds the transition in rule_events.
	cs.enqueue(calcPub{topic: calc.RuleEventTopic(ev.OrgID), payload: b})
}

func (cs *calcService) publisher() {
	for p := range cs.pub {
		if err := cs.mq.PublishQuiet(p.topic, p.payload, uns.ValueQoS, p.retain); err != nil {
			if cs.failed.Add(1)%1000 == 1 {
				log.Printf("[CALC] publishing on %s: %v", p.topic, err)
			}
			continue
		}
		cs.published.Add(1)
	}
}

// report logs what the engine did, once a minute when it did something.
func (cs *calcService) report(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	var last calc.Stats
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		st := cs.engine.Stats()
		if st.Evaluations != last.Evaluations {
			log.Printf("[CALC] %d calculated tags, %d rules over %d tags: %d evaluations (%d failed), %d values published in the last minute",
				st.Calcs, st.Rules, st.Inputs, st.Evaluations-last.Evaluations, st.Failures-last.Failures, st.Published-last.Published)
		}
		last = st
	}
}

// calcGateways reads the gateways that hold calculated tags.
func calcGateways(ctx context.Context, db *sql.DB) (map[int]int, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT g.id, s.org_id FROM gateways g JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE g.driver_type = $1`, calc.DriverType)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int]int{}
	for rows.Next() {
		var gw, org int
		if err := rows.Scan(&gw, &org); err != nil {
			return nil, err
		}
		out[gw] = org
	}
	return out, rows.Err()
}

// heartbeat says the calculated gateways are online while this server
// evaluates them, as a driver says its own every few seconds: the platform
// shows them alive, and an evaluator that stops is seen to.
func (cs *calcService) heartbeat(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		if cs.engine.Active() {
			qctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			gws, err := calcGateways(qctx, cs.s.db)
			cancel()
			if err == nil {
				for gw, org := range gws {
					cs.enqueue(calcPub{topic: topics.Health(org, gw), payload: []byte(gatewayhealth.StatusOnline), retain: true})
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// ---- alarm rules of calculated tags --------------------------------------------

// evaluateAlarms judges a calculated tag's alarm rules (the same
// internal/alarms a driver runs for its own tags).
func (cs *calcService) evaluateAlarms(t *uns.Tag, smp calc.Sample) {
	m := cs.alarmManager(t.GatewayID)
	if m == nil {
		return
	}
	m.EvaluateTagAt(t.ID, t.Alias, smp.V, smp.Q, time.UnixMilli(smp.Ts))
}

func (cs *calcService) alarmManager(gatewayID int) *alarms.Manager {
	cs.alarmMu.Lock()
	defer cs.alarmMu.Unlock()
	if m, ok := cs.alarms[gatewayID]; ok {
		return m
	}
	m := alarms.NewManager(cs.s.db, cs.mq, gatewayID)
	gw := gatewayID
	m.OnAlarmEvent = func(eventID int, tagID int, alias string, def models.AlarmDefinition, val float64, status string) {
		cs.publishAlarm(gw, eventID, tagID, alias, &def, val, status)
	}
	go m.StartTicker(cs.alarmCtx)
	cs.alarms[gatewayID] = m
	return m
}

func (cs *calcService) handleGatewayReload(topic string, _ []byte) {
	parts := strings.Split(topic, "/")
	if len(parts) != 4 {
		return
	}
	var gw int
	if _, err := fmt.Sscanf(parts[3], "%d", &gw); err != nil {
		return
	}
	cs.alarmMu.Lock()
	m := cs.alarms[gw]
	cs.alarmMu.Unlock()
	if m != nil {
		m.LoadDefinitions()
	}
}

// publishAlarm sends an alarm transition where a driver sends it:
// sys/alarms/{org}/{site}/{area}/{gateway}/{tag}, with the event row the
// manager wrote, for core-api's notifications, webhooks and namespace event.
func (cs *calcService) publishAlarm(gatewayID, eventID, tagID int, alias string, def *models.AlarmDefinition, val float64, status string) {
	var org int
	var site, area, gw string
	err := cs.s.db.QueryRowContext(context.Background(), `
		SELECT s.org_id, s.name, a.name, g.name FROM gateways g JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id WHERE g.id = $1`, gatewayID).Scan(&org, &site, &area, &gw)
	if err != nil {
		log.Printf("[CALC] alarm of tag %d: %v", tagID, err)
		return
	}
	var threshold float64
	if def.Threshold != nil {
		threshold = *def.Threshold
	}
	b, _ := json.Marshal(map[string]interface{}{
		"event_id": eventID, "tag_id": tagID, "definition_id": def.ID, "status": status,
		"alarm_type": def.AlarmType, "severity": def.Severity, "message": def.Message,
		"value_at_trigger": val, "threshold": threshold, "tag_alias": alias, "timestamp": time.Now().UnixMilli(),
	})
	topic := fmt.Sprintf("sys/alarms/%d/%s/%s/%s/%s", org, naming.Slug(site), naming.Slug(area), naming.Slug(gw), naming.Slug(alias))
	if err := cs.mq.PublishWithQoS(topic, string(b), 1, false); err != nil {
		log.Printf("[CALC] alarm of tag %d on %s: %v", tagID, topic, err)
	}
}
