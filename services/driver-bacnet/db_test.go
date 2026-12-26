package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver/drivertest"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagstore"
)

// ahu is the air handling unit of the acceptance run, with alarms, a trend log
// and a schedule.
type ahu struct {
	*sim
	control int
}

func startAHU(t *testing.T, recipient string) *ahu {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	control := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return &ahu{control: control, sim: simulator(t, "../../test/acceptance/bacnetsim.py", 1001, "--control", fmt.Sprint(control), "--recipient", recipient)}
}

func (a *ahu) get(path string) string {
	a.t.Helper()
	res, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d%s", a.control, path))
	if err != nil {
		a.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != http.StatusOK {
		a.t.Fatalf("%s: %s %v", path, body, err)
	}
	return string(body)
}

func (a *ahu) field(kind string, instance int, value interface{}) {
	a.t.Helper()
	a.get(fmt.Sprintf("/set?type=%s&instance=%d&value=%v", kind, instance, value))
}

// plant is a database with gateway 1 and its tags.
func plant(t *testing.T, tags ...models.Tag) *sql.DB {
	t.Helper()
	db := dbtest.Open(t)
	if _, err := db.ExecContext(t.Context(), `
		WITH o AS (INSERT INTO organizations (name) VALUES ('Prova') RETURNING id),
			s AS (INSERT INTO sites (org_id, name) SELECT id, 'Sede' FROM o RETURNING id),
			a AS (INSERT INTO areas (site_id, name) SELECT id, 'Area' FROM s RETURNING id)
		INSERT INTO gateways (id, area_id, name, driver_type, connection_config) SELECT 1, id, 'BMS', 'BACNET_IP', '{}' FROM a`); err != nil {
		t.Fatal(err)
	}
	for i := range tags {
		tag := tags[i]
		if err := tagstore.Insert(t.Context(), db, &tag); err != nil || tag.ID != tags[i].ID {
			t.Fatalf("tag %d: %v", tag.ID, err)
		}
	}
	return db
}

// run starts the driver with a database.
func run(t *testing.T, db *sql.DB, connection map[string]interface{}, tags ...models.Tag) (*drivertest.Bench, *protocol) {
	t.Helper()
	var p *protocol
	b := drivertest.Start(t, "bacnet", func(r *fielddriver.Runtime) fielddriver.Protocol {
		r.DB = dbtest.AsDriver(t, db)
		p = newProtocol(r).(*protocol)
		return p
	}, connection, tags...)
	return b, p
}

// want waits until a query answers what it should.
func want(t *testing.T, db *sql.DB, expected, query string) {
	t.Helper()
	var got string
	var err error
	if !drivertest.Eventually(func() bool {
		err = db.QueryRowContext(t.Context(), query).Scan(&got)
		return err == nil && got == expected
	}) {
		t.Errorf("%s\ngives %q (%v), want %q", query, got, err, expected)
	}
}

func historized(t *models.Tag) { t.Historize = true }

const alarmState = `SELECT concat_ws(' ', e.status, e.alarm_type, e.severity, t.alias, b.acked_in_device, e.bg_ack_user)
	FROM alarm_events e JOIN bacnet_alarms b ON b.alarm_event_id = e.id JOIN tags t ON t.id = e.tag_id ORDER BY e.id DESC LIMIT 1`

// An alarm of the device, notified or found by asking, is one here: with a tag
// made for it when no tag reads the point, acknowledged in the device by who
// does it here, and over when the device says so.
func TestAlarms(t *testing.T) {
	for name, notified := range map[string]bool{"notified": true, "asked": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tag := drivertest.Tag(1, "1001/AI:1", "REAL")
			db := plant(t, tag)
			c := connection(t, map[string]interface{}{"alarm_poll_s": 5})
			recipient := ""
			if notified {
				c["alarm_poll_s"], recipient = 0, fmt.Sprintf("127.0.0.1:%d", c["local_port"])
			}
			d := startAHU(t, recipient)
			c["device_addresses"] = "1001=" + d.addr.String()
			b, p := run(t, db, c, tag)
			b.Want(1, 18.5)
			if _, err := db.ExecContext(t.Context(), `INSERT INTO bacnet_objects (gateway_id, device_instance, object_type, object_instance, name)
				VALUES (1, 1001, 0, 3, 'Tag1')`); err != nil { // the name tag 1 has already
				t.Fatal(err)
			}

			d.field("analog-input", 3, 35)
			want(t, db, "ACTIVE BACNET_HIGH_LIMIT warning 1001/AI:3 f", alarmState)
			want(t, db, "1001/AI:3 REAL true driver-bacnet:1 driver", `SELECT concat_ws(' ', t.code, t.data_type, t.historize::text, r.username, r.source)
				FROM tags t JOIN tag_revisions r ON r.tag_id = t.id WHERE t.id <> 1`)
			// At the time the device's clock had, which is of another zone.
			want(t, db, "true", `SELECT now() - trigger_time BETWEEN '-1 s' AND '1 min' FROM alarm_events`)

			p.onAcknowledge("", []byte(`{"alarm_event_id": 1, "user": "mario"}`))
			want(t, db, "ACTIVE BACNET_HIGH_LIMIT warning 1001/AI:3 t", alarmState)
			if state := d.get("/state"); !strings.Contains(state, `"source": "OpenEdge: mario"`) {
				t.Error(state)
			}
			d.field("analog-input", 3, 22)
			want(t, db, "CLEARED BACNET_HIGH_LIMIT warning 1001/AI:3 t", alarmState)
			d.field("analog-input", 3, 2)
			want(t, db, "ACTIVE BACNET_LOW_LIMIT warning 1001/AI:3 f", alarmState)
			want(t, db, "2 2", `SELECT (SELECT count(*) FROM alarm_events) || ' ' || (SELECT count(*) FROM tags)`)
		})
	}
}

// An alarm that is open when the driver starts is not raised again.
func TestOpenAlarmAfterRestart(t *testing.T) {
	tag := drivertest.Tag(1, "1001/AI:3", "REAL")
	db := plant(t, tag)
	d := startAHU(t, "")
	c := connection(t, map[string]interface{}{"alarm_poll_s": 5}, d.sim)
	t.Run("first", func(t *testing.T) {
		run(t, db, c, tag)
		d.field("analog-input", 3, 35)
		want(t, db, "ACTIVE", `SELECT status FROM alarm_events`)
	})
	d.field("analog-input", 3, 22) // nobody is listening
	run(t, db, c, tag)
	want(t, db, "CLEARED 1", `SELECT max(status) || ' ' || count(*) FROM alarm_events`)
}

// What nobody read while the driver was away comes from the device's trend
// log, once, at the time of the device's clock.
func TestTrendRecovery(t *testing.T) {
	tag := drivertest.Tag(1, "1001/AI:1", "REAL", historized, func(t *models.Tag) {
		t.ScalingEnabled, t.ScalingRawMax, t.ScalingEuMax = true, 100, 10
	})
	other := drivertest.Tag(2, "1001/AI:2", "REAL", historized)
	db := plant(t, tag, other)
	d := startAHU(t, "")
	c := connection(t, nil, d.sim)
	recovered := func() (n int) {
		t.Helper()
		if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM tag_history WHERE source = 'bacnet_trendlog'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	start := time.Now()
	time.Sleep(3 * time.Second)
	var p *protocol
	t.Run("the first time", func(t *testing.T) {
		b, first := run(t, db, c, tag, other)
		p = first
		b.Want(1, 1.85)
		want(t, db, "AHU01'TSu'TL|AI:1/present-value|1|1|t|", `SELECT concat_ws('|', name, logged, tag_id, log_interval_s, recovered >= 3, COALESCE(error, '')) FROM bacnet_trendlogs`)
		// Again over the same hole: nothing is stored twice.
		before, n := recovered(), p.network()
		dev := n.devices[1001]
		if _, err := n.recoverTrends(dev, time.Now()); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(t.Context(), `DELETE FROM tag_history WHERE time > $1`, start.Add(2*time.Second)); err != nil {
			t.Fatal(err)
		}
		if stored, err := n.recoverTrends(dev, time.Now()); err != nil || stored == 0 || recovered() < before {
			t.Errorf("%d stored again, %d in all, %v", stored, recovered(), err)
		}
	})
	if _, err := db.ExecContext(t.Context(), `INSERT INTO tag_history (time, tag_id, value) VALUES (now(), 1, 1.85)`); err != nil {
		t.Fatal(err)
	}
	away := time.Now()
	d.field("analog-input", 1, 30.5)
	time.Sleep(2 * time.Second)
	run(t, db, c, tag, other)
	want(t, db, "true", `SELECT count(*) >= 1 FROM tag_history WHERE value = 3.05 AND source = 'bacnet_trendlog'`)
	var first time.Time
	if err := db.QueryRowContext(t.Context(), `SELECT min(time) FROM tag_history WHERE value = 3.05`).Scan(&first); err != nil || first.Before(away.Add(-time.Second)) || first.After(away.Add(3*time.Second)) {
		t.Errorf("the change is at %s, it was at %s (%v)", first, away, err)
	}
	want(t, db, "0 0", `SELECT (count(*) - count(DISTINCT time)) || ' ' || count(*) FILTER (WHERE tag_id = 2) FROM tag_history`)
}

func TestDiscovery(t *testing.T) {
	db := plant(t)
	first, second := controller(t, 1001, "--max-apdu", "128", "--no-rpm"), startAHU(t, "")
	second.stop()
	second.args[slices.Index(second.args, "--instance")+1], second.number = "1002", 1002
	second.start()
	c := connection(t, map[string]interface{}{"device_addresses": nil, "discovery_targets": first.addr.String(), "discovery_wait_s": 1, "writes_enabled": true})
	b, p := run(t, db, c)
	b.WantState("online")
	p.onDiscover("", fmt.Appendf(nil, `{"targets": [%q]}`, second.addr.String()))
	want(t, db, "done 2 21", `SELECT concat_ws(' ', status, devices, objects, error) FROM bacnet_discovery`)
	want(t, db, "1001 OpenEdge Test device 14 / 1002 OpenEdge acceptance AHU simulator 7",
		`SELECT string_agg(concat_ws(' ', device_instance, vendor_name, model_name, object_count, error), ' / ' ORDER BY device_instance) FROM bacnet_devices`)
	want(t, db, `analog-input 1 62 / binary-input 1 {"0": "Stopped", "1": "Running"} / multi-state-value 1 {"1": "Off", "2": "Comfort", "3": "Economy"}`,
		`SELECT string_agg(concat_ws(' ', name, units, state_texts), ' / ' ORDER BY object_type) FROM bacnet_objects WHERE device_instance = 1001 AND object_type IN (0, 3, 19)`)

	ids, err := b.Identify()
	if err != nil || len(ids) != 2 || ids[0].DeviceKey != "bacnet:1001" || ids[0].Firmware != "1.2" || ids[0].Serial != "SN-7" || ids[1].Name != "AHU-01" {
		t.Errorf("%+v %v", ids, err)
	}

	// A device no tag reads has its schedules read and changed all the same.
	p.onSchedule("", []byte(`{"op": "refresh", "device": 1002}`))
	want(t, db, "2", `SELECT count(*) FROM bacnet_schedules WHERE doc IS NOT NULL AND error IS NULL`)
	var raw []byte
	if err := db.QueryRowContext(t.Context(), `SELECT doc FROM bacnet_schedules WHERE object_type = 17`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var doc bacnet.ScheduleDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	doc.Weekly[5] = []bacnet.DocTimeValue{{Time: "08:00", Value: 19.5}}
	req, err := json.Marshal(scheduleRequest{Op: "write", Device: 1002, Kind: "schedule", Instance: 1, Doc: &doc, User: "mario"})
	if err != nil {
		t.Fatal(err)
	}
	p.onSchedule("", req)
	want(t, db, "written mario 19.5", `SELECT concat_ws(' ', write_status, written_by, doc #>> '{weekly,5,0,value}', write_error) FROM bacnet_schedules WHERE object_type = 17`)
	want(t, db, "driver-bacnet:1 mario true", `SELECT concat_ws(' ', username, details->>'user', success::text) FROM audit_logs WHERE action = 'bacnet.schedule'`)

	second.signal(syscall.SIGSTOP)
	p.onSchedule("", req)
	want(t, db, "failed true", `SELECT write_status || ' ' || (write_error LIKE '%no answer%' OR write_error LIKE '%does not answer%')::text FROM bacnet_schedules WHERE object_type = 17`)
	second.signal(syscall.SIGCONT)
}

// A device found once is spoken to at the address it had, also after a restart
// with nobody answering the search.
func TestRememberedAddress(t *testing.T) {
	tag := drivertest.Tag(1, "1001/AV:1", "REAL")
	db := plant(t, tag)
	d := controller(t, 1001)
	if _, err := db.ExecContext(t.Context(), `INSERT INTO bacnet_devices (gateway_id, device_instance, address) VALUES (1, 1001, $1)`, d.addr.String()); err != nil {
		t.Fatal(err)
	}
	b, _ := run(t, db, connection(t, map[string]interface{}{"device_addresses": nil}), tag)
	b.Want(1, 19)
}
