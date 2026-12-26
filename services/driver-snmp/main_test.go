package main

import (
	"database/sql"
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver/drivertest"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/snmp/snmptest"
)

const (
	battery    = "1.3.6.1.2.1.33.1.2.5.0*0.1"
	lowBattery = "1.3.6.1.2.1.33.1.9.7.0"
	sysName    = "1.3.6.1.2.1.1.5.0"
	location   = "1.3.6.1.2.1.1.6.0"
)

type settings = map[string]interface{}

// run starts the driver, with a database if there is one.
func run(t *testing.T, db *sql.DB, connection settings, tags ...models.Tag) (*drivertest.Bench, *protocol) {
	t.Helper()
	var p *protocol
	b := drivertest.Start(t, "snmp", func(r *fielddriver.Runtime) fielddriver.Protocol {
		if db != nil {
			r.DB = dbtest.AsDriver(t, db)
		}
		p = newProtocol(r).(*protocol)
		return p
	}, connection, tags...)
	return b, p
}

func TestDriver(t *testing.T) {
	for name, user := range map[string]settings{"v1": {"version": "1"}, "v2c": {}, "v3": snmptest.User()} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			agent := snmptest.Start(t)
			agent.Set(location, "21.5")
			b, _ := run(t, nil, agent.Connection(user),
				drivertest.Tag(1, battery, "REAL"), drivertest.Tag(2, "1.3.6.1.2.1.2.2.1.10.1", "UDINT"), drivertest.Tag(3, "1.3.6.1.2.1.31.1.1.1.6.1", "ULINT"),
				drivertest.Tag(4, "1.3.6.1.2.1.2.2.1.8.1", "BOOL"), drivertest.Tag(5, "1.3.6.1.2.1.2.2.1.8.2", "BOOL"), drivertest.Tag(6, sysName, "STRING"),
				drivertest.Tag(7, "1.3.6.1.2.1.1.2.0", "STRING"), drivertest.Tag(8, location, "REAL"), drivertest.Tag(9, "1.3.6.1.2.1.33.1.2.1.0", "INT"),
				drivertest.Tag(10, "1.3.6.1.2.1.33.1.2.6.0*0.1", "REAL"), drivertest.Tag(11, sysName, "REAL"), drivertest.Tag(12, "1.3.6.1.2.1.2.2.1.10", "UDINT"),
				drivertest.Tag(13, "trap:linkDown/2", "BOOL"))
			b.WantState("online")
			good := func() {
				t.Helper()
				for tag, v := range map[int]interface{}{1: 272.4, 2: 123456789, 4: true, 5: false, 6: "UPS-QE1", 7: "1.3.6.1.4.1.99999.1.1", 8: 21.5, 9: 2} {
					b.Want(tag, v)
				}
				if name != "v1" { // which has no counters of 64 bits
					b.Want(3, int64(9007199254740993))
				}
			}
			good()
			for tag := 10; tag <= 13; tag++ {
				b.WantBad(tag, nil, models.ReasonConfig)
			}
			for _, why := range []string{"no such object", "column of a table", "trap_port is not set"} {
				if s := b.Problems(); !strings.Contains(s, why) {
					t.Errorf("the diagnostics do not say %q:\n%s", why, s)
				}
			}
			agent.Set("1.3.6.1.2.1.33.1.2.5.0", 2731)
			b.Want(1, 273.1)

			ids, err := b.Identify()
			if err != nil || len(ids) != 1 || ids[0].Name != "UPS-QE1" || ids[0].Location != "21.5" || !strings.HasPrefix(ids[0].Description, "OpenUPS 3000") {
				t.Errorf("the agent says it is %+v, %v", ids, err)
			}

			agent.Stop()
			b.WantBad(1, 273.1, models.ReasonComm)
			b.WantState("error")
			// The same card after a power cut, and another one in its place.
			for _, engine := range []string{snmptest.EngineID, "80004fb8056e65772063617264"} {
				agent.Run(engine)
				agent.Set(location, "21.5")
				b.WantState("online")
				good()
				agent.Stop()
				b.WantState("error")
			}
		})
	}
}

func TestReconfigured(t *testing.T) {
	agent, other := snmptest.Start(t), snmptest.Start(t)
	other.Set(sysName, "UPS-QE2")
	b, p := run(t, nil, agent.Connection(), drivertest.Tag(1, battery, "REAL"), drivertest.Tag(2, sysName, "STRING"))
	b.Want(1, 272.4)
	b.Want(2, "UPS-QE1")
	client := p.client
	b.Change(func(_ *models.Gateway, tags *[]models.Tag) { (*tags)[0].Code = "1.3.6.1.2.1.33.1.2.4.0" })
	b.Want(1, 100)
	if p.client != client {
		t.Error("another address of a tag made another connection")
	}
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig = other.Connection() })
	b.Want(2, "UPS-QE2")
	b.Change(func(g *models.Gateway, _ *[]models.Tag) {
		g.ConnectionConfig = other.Connection(settings{"version": "4"})
	})
	b.WantBad(2, "UPS-QE2", models.ReasonConfig)
	b.WantState("error")
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig = agent.Connection() })
	b.Want(2, "UPS-QE1")
}

// A wrong user or password is said as such, and not as an agent that is off.
func TestRefused(t *testing.T) {
	agent := snmptest.Start(t)
	b, _ := run(t, nil, agent.Connection(snmptest.User(), settings{"auth_passphrase": "another-one"}), drivertest.Tag(1, battery, "REAL"))
	says := func(why string) {
		t.Helper()
		if !drivertest.Eventually(func() bool { return strings.Contains(b.Runtime.Status().Error, why) }) {
			t.Errorf("the gateway says %q, want %q", b.Runtime.Status().Error, why)
		}
	}
	says("auth_passphrase is wrong")
	b.Change(func(g *models.Gateway, _ *[]models.Tag) {
		g.ConnectionConfig = agent.Connection(snmptest.User(), settings{"username": "nobody"})
	})
	says(`does not know user "nobody"`)
	b.Change(func(g *models.Gateway, _ *[]models.Tag) {
		g.ConnectionConfig = agent.Connection(settings{"community": "another"})
	})
	says("does not take the community")
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig = agent.Connection(snmptest.User()) })
	b.Want(1, 272.4)
}

func TestWrite(t *testing.T) {
	agent := snmptest.Start(t)
	tags := []models.Tag{
		drivertest.Tag(1, lowBattery, "DINT"), drivertest.Tag(2, sysName, "STRING"), drivertest.Tag(3, battery, "REAL"), drivertest.Tag(4, "1.3.6.1.4.1.1.0", "REAL"),
		drivertest.Tag(5, lowBattery, "LINT"), drivertest.Tag(6, lowBattery+"*0.5", "REAL"), drivertest.Tag(7, "trap:linkDown/2", "BOOL"),
	}
	b, _ := run(t, plant(t), agent.Connection(snmptest.User(), settings{"writes_enabled": true, "trap_port": float64(snmptest.FreePort(t))}), tags...)
	b.WantState("online")
	b.MustWrite(1, 8)
	b.MustWrite(6, 3.5)
	b.Want(1, 7)
	b.MustWrite(2, "Città 1")
	refused := func(tag int, v interface{}, why string) {
		t.Helper()
		if !drivertest.Eventually(func() bool { r := b.Write(tag, v); return !r.Success && strings.Contains(r.Message, why) }) {
			t.Errorf("tag %d = %v: %+v, want %q", tag, v, b.Write(tag, v), why)
		}
	}
	refused(3, 12.0, "is read-only")
	refused(4, 1.0, "no such object")
	refused(5, int64(1)<<40, "does not fit")
	refused(6, 3.3, "whole numbers")
	refused(7, true, "the device raises it")
	b.Want(1, 7)

	// Two communities, one that reads and one that writes.
	b.Change(func(g *models.Gateway, _ *[]models.Tag) {
		g.ConnectionConfig = agent.Connection(settings{"write_community": "private", "writes_enabled": true})
	})
	if !drivertest.Eventually(func() bool { return b.Write(1, 9).Success }) {
		t.Errorf("a write with write_community: %+v", b.Write(1, 9))
	}
	b.Want(1, 9)
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["write_community"] = "public" })
	refused(1, 9, "does not let us write")
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["write_community"] = "nobody" })
	refused(1, 9, "does not take write_community")
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { delete(g.ConnectionConfig, "writes_enabled") })
	refused(1, 9, "writes_enabled")
	b.Want(1, 9)
}

// plant is a database with gateway 1.
func plant(t *testing.T) *sql.DB {
	t.Helper()
	db := dbtest.Open(t)
	if _, err := db.ExecContext(t.Context(), `
		WITH o AS (INSERT INTO organizations (name) VALUES ('Prova') RETURNING id),
			s AS (INSERT INTO sites (org_id, name) SELECT id, 'Sede' FROM o RETURNING id),
			a AS (INSERT INTO areas (site_id, name) SELECT id, 'Area' FROM s RETURNING id)
		INSERT INTO gateways (id, area_id, name, driver_type, connection_config) SELECT 1, id, 'UPS', 'SNMP', '{}' FROM a`); err != nil {
		t.Fatal(err)
	}
	return db
}

// want waits until a query answers what it should.
func want(t *testing.T, db *sql.DB, expected, query string) {
	t.Helper()
	var got sql.NullString
	var err error
	if !drivertest.Eventually(func() bool {
		err = db.QueryRowContext(t.Context(), query).Scan(&got)
		return err == nil && got.String == expected
	}) {
		t.Errorf("%s\ngives %q (%v), want %q", query, got.String, err, expected)
	}
}

const (
	lastTrap = `SELECT concat_ws(' ', count(*) OVER (), version, trap_name, alarm_key, action) FROM snmp_traps ORDER BY id DESC LIMIT 1`
	alarms   = `SELECT string_agg(concat_ws(' ', e.status, t.code, t.data_type, t.alias, e.severity, e.ack_required), E'\n' ORDER BY e.id)
		FROM alarm_events e JOIN tags t ON t.id = e.tag_id`
)

func TestTraps(t *testing.T) {
	agent, db, port := snmptest.Start(t), plant(t), snmptest.FreePort(t)
	b, _ := run(t, db, agent.Connection(settings{"trap_port": float64(port)}), drivertest.Tag(100, battery, "REAL"), drivertest.Tag(101, "trap:nothing", "BOOL"))
	b.WantState("online")
	b.WantBad(101, nil, models.ReasonConfig)
	// The tag of an alarm is made when it is raised, and core-api gives it to
	// the driver, as this does.
	show := func(code string) (id int) {
		t.Helper()
		if err := db.QueryRowContext(t.Context(), `SELECT id FROM tags WHERE code = $1`, code).Scan(&id); err != nil {
			t.Fatal(err)
		}
		b.Change(func(_ *models.Gateway, tags *[]models.Tag) { *tags = append(*tags, drivertest.Tag(id, code, "BOOL")) })
		return id
	}

	agent.Trap(port, "kind=linkup&version=2c")
	want(t, db, "1 2c linkUp linkDown/2 clear", lastTrap)
	want(t, db, "0", `SELECT count(*) FROM tags`)

	agent.Trap(port, "kind=linkdown&version=1")
	want(t, db, "2 1 linkDown linkDown/2 raise", lastTrap)
	want(t, db, "ACTIVE trap:linkDown/2 BOOL Link down: 2 warning t", alarms)
	link := show("trap:linkDown/2")
	b.Want(link, true)
	agent.Trap(port, "kind=linkdown&version=2c") // it is raised already
	want(t, db, "3 2c linkDown linkDown/2 raise", lastTrap)
	agent.Trap(port, "kind=linkup&version=2c")
	b.Want(link, false)
	want(t, db, "CLEARED trap:linkDown/2 BOOL Link down: 2 warning t", alarms)

	// An event is over when it is told: nobody has to acknowledge it.
	agent.Trap(port, "kind=coldstart&version=2c")
	want(t, db, "5 2c coldStart coldStart event", lastTrap)
	start := show("trap:coldStart")
	b.Want(start, false)
	agent.Trap(port, "kind=coldstart&version=1")
	if !drivertest.Eventually(func() bool {
		v := b.Samples(start)
		return len(v) >= 3 && v[len(v)-2].Value == true && v[len(v)-1].Value == false
	}) {
		t.Errorf("a cold start is not seen on its tag: %+v", b.Samples(start))
	}
	want(t, db, "CLEARED trap:coldStart f, CLEARED trap:coldStart f", `SELECT string_agg(concat_ws(' ', e.status, t.code, e.ack_required), ', ')
		FROM alarm_events e JOIN tags t ON t.id = e.tag_id WHERE t.code = 'trap:coldStart'`)

	if !agent.Trap(port, "kind=alarm_add&version=2c&inform=1") {
		t.Error("an inform was not confirmed")
	}
	want(t, db, "7 2c upsTrapAlarmEntryAdded upsAlarm/upsAlarmLowBattery raise", lastTrap)
	want(t, db, "ACTIVE critical", `SELECT status || ' ' || severity FROM alarm_events ORDER BY id DESC LIMIT 1`)
	ups := show("trap:upsAlarm/upsAlarmLowBattery")
	b.Want(ups, true)
	// The raised alarms are still raised for a driver that starts again.
	b.Change(func(g *models.Gateway, _ *[]models.Tag) {
		g.ConnectionConfig = agent.Connection(settings{"trap_port": float64(port), "community": "private", "trap_community": "public"})
	})
	agent.Trap(port, "kind=alarm_remove&version=2c")
	b.Want(ups, false)
	want(t, db, "driver-snmp:1 driver", `SELECT DISTINCT username || ' ' || source FROM tag_revisions`)

	if agent.Trap(port, "kind=linkdown&version=2c&inform=1&community=another") {
		t.Error("an inform of another community was confirmed")
	}
	want(t, db, "8", `SELECT count(*) FROM snmp_traps`)
}

// A trap that the database did not take is written later, before those that came
// after it.
func TestTrapsWaitForTheDatabase(t *testing.T) {
	agent, db, port := snmptest.Start(t), plant(t), snmptest.FreePort(t)
	b, _ := run(t, db, agent.Connection(settings{"trap_port": float64(port)}), drivertest.Tag(1, battery, "REAL"))
	b.WantState("online")
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(t.Context(), `LOCK TABLE snmp_traps`); err != nil {
		t.Fatal(err)
	}
	const waiting = `FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`
	agent.Trap(port, "kind=linkdown&version=2c")
	want(t, db, "1", `SELECT count(*) `+waiting)
	agent.Trap(port, "kind=linkup&version=2c")
	if _, err := db.ExecContext(t.Context(), `SELECT pg_terminate_backend(pid) `+waiting); err != nil {
		t.Fatal(err)
	}
	_ = tx.Rollback()
	want(t, db, "raise clear", `SELECT string_agg(action, ' ' ORDER BY id) FROM snmp_traps`)
	want(t, db, "CLEARED trap:linkDown/2 BOOL Link down: 2 warning t", alarms)
}

// The port of the traps is taken: the tags say so, and the reading goes on.
func TestTrapPortTaken(t *testing.T) {
	agent, db := snmptest.Start(t), plant(t)
	taken, err := net.ListenPacket("udp4", ":0") //nolint:noctx // a test
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	port := taken.LocalAddr().(*net.UDPAddr).Port
	b, _ := run(t, db, agent.Connection(settings{"trap_port": float64(port)}), drivertest.Tag(1, battery, "REAL"), drivertest.Tag(2, "trap:linkDown/2", "BOOL"))
	b.Want(1, 272.4)
	b.WantBad(2, nil, models.ReasonComm)
	if s := b.Problems(); !strings.Contains(s, "the traps are not received") {
		t.Errorf("the diagnostics do not say it: %s", s)
	}
	_ = taken.Close()
	b.Want(2, false)
}

func TestWalk(t *testing.T) {
	agent, db := snmptest.Start(t), plant(t)
	b, p := run(t, db, agent.Connection(), drivertest.Tag(1, battery, "REAL"))
	b.WantState("online")
	walk := func(request, state string) {
		t.Helper()
		p.onDiscover("", []byte(request))
		if !drivertest.Eventually(func() bool { return !p.walking.Load() }) {
			t.Fatal("the walk does not end")
		}
		want(t, db, state, `SELECT concat_ws('|', status, objects, COALESCE(error, ''), sys_name, sys_object_id) FROM snmp_discovery`)
	}
	walk(`{"presets": ["system", "entity_sensor"], "roots": ["1.3.6.1.2.1.33.1.2"]}`, "done|22||UPS-QE1|1.3.6.1.4.1.99999.1.1")
	want(t, db, "custom 6, entity_sensor 10, system 6", `SELECT string_agg(preset || ' ' || n, ', ' ORDER BY preset) FROM (SELECT preset, count(*) n FROM snmp_objects GROUP BY 1) x`)
	want(t, db, "INTEGER 2724", `SELECT type || ' ' || value FROM snmp_objects WHERE oid = '1.3.6.1.2.1.33.1.2.5.0'`)
	// What an earlier walk found is still the best there is.
	b.Change(func(g *models.Gateway, _ *[]models.Tag) {
		g.ConnectionConfig = agent.Connection(settings{"community": "another", "retries": 0.0})
	})
	if !drivertest.Eventually(func() bool { return b.Runtime.Status().Error != "" }) {
		t.Fatal("the agent takes any community")
	}
	walk(`{"presets": ["system"]}`, fmt.Sprintf("error|0|1.3.6.1.2.1.1: the agent at 127.0.0.1:%d does not answer: it is off, not on this port, or does not take the community|UPS-QE1|1.3.6.1.4.1.99999.1.1", agent.Port))
	want(t, db, "22", `SELECT count(*) FROM snmp_objects`)
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig = agent.Connection() })
	b.WantState("online")
	walk(`{"roots": ["1.3.6.1.2.1.33.1.2"]}`, "done|6||UPS-QE1|1.3.6.1.4.1.99999.1.1")
	want(t, db, "22", `SELECT count(*) FROM snmp_objects`)
}
