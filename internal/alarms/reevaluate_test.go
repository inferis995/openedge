package alarms

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

func highRule(id, tag int, threshold float64, delay int) models.AlarmDefinition {
	return models.AlarmDefinition{ID: id, TagID: tag, AlarmType: "high", Threshold: &threshold, DelaySeconds: delay, Severity: "critical", Enabled: true}
}

// watch collects the state changes a manager announces.
func watch(m *Manager) *[]string {
	var got []string
	m.OnAlarmEvent = func(_, _ int, _ string, _ models.AlarmDefinition, _ float64, status string) {
		got = append(got, status)
	}
	return &got
}

// A rule saved after the last reading is judged on it, also when the tag had
// no rule at all when the reading came.
func TestANewRuleIsJudgedOnTheLastReading(t *testing.T) {
	m := NewTestManager()
	got := watch(m)
	m.EvaluateTagAt(7, "oil", 95.0, 192, at(0))
	m.EvaluateTagSeries(8, "level", series(10, 20, 95), 192)

	for tag := range map[int]bool{7: true, 8: true} {
		m.SetDefinitions(tag, []models.AlarmDefinition{highRule(tag, tag, 80, 0)})
	}
	m.Reevaluate(context.Background())
	if m.ActiveCount(7) != 1 || m.ActiveCount(8) != 1 || len(*got) != 2 {
		t.Fatalf("%d and %d alarms, events %v: want one each", m.ActiveCount(7), m.ActiveCount(8), *got)
	}
	m.Reevaluate(context.Background())
	if len(*got) != 2 {
		t.Errorf("judging the same reading twice told it twice: %v", *got)
	}
}

// What came last counts: a reading that is bad, or no number, is not one.
func TestTheLastGoodReadingIsKept(t *testing.T) {
	m := NewTestManager()
	m.EvaluateTagAt(7, "oil", 95.0, 192, at(0))
	m.EvaluateTagAt(7, "oil", 10.0, 0, at(1))
	m.EvaluateTagAt(7, "oil", math.NaN(), 192, at(2))
	m.EvaluateTagAt(7, "oil", math.Inf(-1), 192, at(3))
	m.EvaluateTagAt(7, "oil", "text", 192, at(4))
	m.EvaluateTagSeries(7, "oil", series(10, 10), 0)
	m.SetDefinitions(7, []models.AlarmDefinition{highRule(1, 7, 80, 0)})
	m.Reevaluate(context.Background())
	if m.ActiveCount(7) != 1 {
		t.Errorf("%d alarms, want one from the last good reading", m.ActiveCount(7))
	}
}

// The reading is judged again, but the device was not heard again.
func TestJudgingAgainIsNoSignOfLife(t *testing.T) {
	m := NewTestManager()
	m.SetDefinitions(7, []models.AlarmDefinition{
		highRule(1, 7, 80, 0), {ID: 2, TagID: 7, AlarmType: AlarmCommLoss, DelaySeconds: 60, Enabled: true}})
	m.EvaluateTagAt(7, "oil", 10.0, 192, at(0))
	m.BackdateHealth(7, 2*time.Minute)
	m.Reevaluate(context.Background())
	m.TickDelays()
	if m.ActiveCount(7) != 1 {
		t.Errorf("%d alarms: the silence of the tag was not noticed", m.ActiveCount(7))
	}
}

// A rule with a delay fires after the reading it was judged on; when the rule
// is changed and that reading ends the alarm, it does not end before it began.
func TestAnAlarmDoesNotEndBeforeItBegan(t *testing.T) {
	m := NewTestManager()
	store := m.UseFakeStore()
	m.SetDefinitions(7, []models.AlarmDefinition{highRule(1, 7, 80, 300)})
	m.EvaluateTagAt(7, "oil", 95.0, 192, at(0))
	m.TickDelays()
	m.SetDefinitions(7, []models.AlarmDefinition{highRule(1, 7, 100, 300)})
	m.Reevaluate(context.Background())
	ev := store.EventLog()
	if len(ev) != 1 || ev[0].Clear.IsZero() || ev[0].Clear.Before(ev[0].Trigger) {
		t.Errorf("rows %+v, want one alarm that ends after its beginning", ev)
	}
}

// alarmDB is the history of historytest with the tables of the alarms, a
// high rule at 80 on tags 1 to 3 and gateway 1's manager.
func alarmDB(t *testing.T) (*historytest.DB, func() *Manager) {
	t.Helper()
	d := historytest.New(t)
	d.Exec(`CREATE TABLE alarm_definitions (id SERIAL PRIMARY KEY, tag_id INT, alarm_type TEXT, threshold FLOAT8, deadband FLOAT8 DEFAULT 0,
		delay_seconds INT DEFAULT 0, severity TEXT DEFAULT 'critical', message TEXT DEFAULT '', enabled BOOL DEFAULT true)`)
	d.Exec(`CREATE TABLE alarm_events (id SERIAL, tag_id INT NOT NULL, definition_id INT, status TEXT NOT NULL, alarm_type TEXT, severity TEXT,
		message TEXT, value_at_trigger FLOAT8, trigger_time TIMESTAMPTZ NOT NULL DEFAULT NOW(), clear_time TIMESTAMPTZ)`)
	d.Exec(`INSERT INTO alarm_definitions (tag_id, alarm_type, threshold) VALUES (1, 'high', 80), (2, 'high', 80), (3, 'high', 80)`)
	return d, func() *Manager { return NewManager(d.DB, nil, 1) }
}

// The history can be behind the readings: a tag stored once in ten minutes
// has 40 as its last row while the alarm is on because of 95. The sweep
// neither ends that alarm nor raises it again, before and after a restart.
func TestAnAlarmIsNotJudgedOnAnOlderRow(t *testing.T) {
	d, start := alarmDB(t)
	now := time.Now().Truncate(time.Millisecond)
	d.Put(1, now.Add(-10*time.Minute), 40)

	m := start()
	got := watch(m)
	m.EvaluateTagAt(1, "level", 95.0, 192, now.Add(-5*time.Minute))
	for range 3 {
		m.Reevaluate(context.Background())
	}
	if len(*got) != 1 || m.ActiveCount(1) != 1 {
		t.Fatalf("events %v, %d active: want the one alarm, still on", *got, m.ActiveCount(1))
	}

	// The process starts again and the tag has not spoken since.
	m = start()
	got = watch(m)
	m.Reevaluate(context.Background())
	if len(*got) != 0 || m.ActiveCount(1) != 1 {
		t.Errorf("after a restart: events %v, %d active: want nothing new", *got, m.ActiveCount(1))
	}

	// The same the other way round: 95 is stored, 40 ended the alarm.
	d.Put(2, now.Add(-10*time.Minute), 95)
	d.Exec(`INSERT INTO alarm_events (tag_id, definition_id, status, trigger_time, clear_time) VALUES (2, 2, 'CLEARED', $1, $2)`,
		now.Add(-10*time.Minute), now.Add(-5*time.Minute))
	m.Reevaluate(context.Background())
	if m.ActiveCount(2) != 0 {
		t.Errorf("an alarm that had ended was raised again from an older row")
	}
}

// With nothing better, the history is judged: it ends an alarm that is over
// and raises one that nobody saw, with the time of the reading.
func TestATagNotHeardIsJudgedOnTheHistory(t *testing.T) {
	d, start := alarmDB(t)
	now := time.Now().Truncate(time.Millisecond)
	d.Exec(`INSERT INTO alarm_events (tag_id, definition_id, status, trigger_time) VALUES (1, 1, 'ACTIVE', $1)`, now.Add(-time.Hour))
	d.Put(1, now.Add(-10*time.Minute), 40)
	d.Put(2, now.Add(-20*time.Minute), 95)
	d.Put(3, now.Add(-20*time.Minute), 95)
	d.Bad(2, now.Add(-10*time.Minute))
	// An excursion that ended with the very reading that is stored last does
	// not hide it from a rule changed since.
	d.Exec(`INSERT INTO alarm_events (tag_id, definition_id, status, trigger_time, clear_time) VALUES (3, 3, 'CLEARED', $1, $2)`,
		now.Add(-time.Hour), now.Add(-20*time.Minute+300*time.Microsecond))

	start().Reevaluate(context.Background())

	var cleared, raised time.Time
	var other int
	if err := d.QueryRowContext(context.Background(), `SELECT
		(SELECT clear_time FROM alarm_events WHERE tag_id = 1),
		(SELECT trigger_time FROM alarm_events WHERE tag_id = 2 AND status = 'ACTIVE'),
		(SELECT count(*) FROM alarm_events WHERE tag_id = 3 AND status = 'ACTIVE')`).Scan(&cleared, &raised, &other); err != nil {
		t.Fatal(err)
	}
	if !cleared.Equal(now.Add(-10*time.Minute)) || !raised.Equal(now.Add(-20*time.Minute)) || other != 1 {
		t.Errorf("ended %s, raised %s, %d on tag 3", cleared, raised, other)
	}
}

// A value a person forced is what is judged until it is lifted; one of before
// the last, that came late, is judged once. The device was not heard in either.
func TestAValueThatIsNotTheDevices(t *testing.T) {
	m := NewTestManager()
	got := watch(m)
	m.SetDefinitions(7, []models.AlarmDefinition{
		highRule(1, 7, 80, 0), {ID: 2, TagID: 7, AlarmType: AlarmCommLoss, DelaySeconds: 60, Enabled: true}})
	m.EvaluateTagAt(7, "oil", 10.0, 192, at(10))
	m.BackdateHealth(7, 2*time.Minute)
	m.EvaluateThresholdsAt(7, "oil", 95.0, 192, at(5))
	m.Reevaluate(context.Background())
	if len(*got) != 2 || (*got)[1] != "CLEARED" {
		t.Fatalf("%v: want an alarm for the late value, ended by the last one", *got)
	}
	m.EvaluateThresholdsAt(7, "oil", 90.0, 192, at(20))
	m.Reevaluate(context.Background())
	if len(*got) != 3 || m.ActiveCount(7) != 1 {
		t.Errorf("%v: want the alarm of the forced value to stay", *got)
	}
	if m.TickDelays(); m.ActiveCount(7) != 2 {
		t.Error("the silence of the device was not noticed")
	}
}
