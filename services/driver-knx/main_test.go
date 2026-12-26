package main

import (
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/fielddriver/drivertest"
	"github.com/ralph/industrial-edge-middleware/internal/knx/knxtest"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

type object = map[string]interface{}

func start(t *testing.T, s *knxtest.Interface, tags ...models.Tag) *drivertest.Bench {
	t.Helper()
	return drivertest.Start(t, "knx", newProtocol, object{"host": s.Host, "port": s.Port, "telegrams_per_s": 50, "writes_enabled": true}, tags...)
}

func every(ms int) func(*models.Tag) { return func(t *models.Tag) { t.ScanRateMs = &ms } }

// Every type of value, asked for on connecting, with the points that cannot be
// read beside them.
func TestValues(t *testing.T) {
	t.Parallel()
	points := knxtest.Points{
		"1/0/1": {"1.001", true}, "1/0/2": {"3.007", object{"control": true, "step_code": 1}}, "1/0/3": {"5.001", 50}, "1/0/4": {"5.003", 90},
		"1/0/5": {"5.010", 200}, "1/0/6": {"6.010", -100}, "1/0/7": {"7.001", 60000}, "1/0/8": {"8.001", -30000}, "1/0/9": {"9.001", -5.2},
		"1/0/10": {"10.001", object{"day": "monday", "hour": 8, "minutes": 30, "seconds": 15}}, "1/0/11": {"11.001", object{"year": 2026, "month": 12, "day": 24}},
		"1/0/12": {"12.001", 4000000000}, "1/0/13": {"13.010", -5}, "1/0/14": {"14.056", 1234.5}, "1/0/16": {"16.001", "Caffè"}, "1/0/17": {"17.001", 7},
		"1/0/18": {"18.001", object{"scene_number": 5, "learn": true}},
		"1/0/19": {"19.001", object{"year": 2026, "month": 12, "day": 24, "hour": 8, "minutes": 30, "seconds": 15}},
		"1/0/20": {"20.102", "comfort"}, "1/0/29": {"29.010", 123456789012}, "1/0/232": {"232.600", object{"red": 255, "green": 128, "blue": 0}},
		"1/1/1": {"9.001", 21.5}, "1/1/2": {"9.001", 21.5}, "1/1/3": {"9.001", 21.5},
	}
	s := knxtest.Start(t, points, nil)
	s.Mute("1/1/2")
	b := start(t, s,
		drivertest.Tag(1, "1/0/1:1.001", "BOOL"), drivertest.Tag(2, "1/0/2:3.007", "INT"), drivertest.Tag(3, "1/0/3:5.001", "REAL"),
		drivertest.Tag(4, "1/0/4:5.003", "REAL"), drivertest.Tag(5, "1/0/5:5.010", "INT"), drivertest.Tag(6, "1/0/6:6.010", "INT"),
		drivertest.Tag(7, "1/0/7:7.001", "UINT"), drivertest.Tag(8, "1/0/8:8.001", "INT"), drivertest.Tag(9, "1/0/9:9.001", "REAL"),
		drivertest.Tag(10, "1/0/10:10.001", "STRING"), drivertest.Tag(11, "1/0/11:11.001", "STRING"), drivertest.Tag(12, "1/0/12:12.001", "UDINT"),
		drivertest.Tag(13, "1/0/13:13.010", "DINT"), drivertest.Tag(14, "1/0/14:14.056", "REAL"), drivertest.Tag(16, "1/0/16:16.001", "STRING"),
		drivertest.Tag(17, "1/0/17:17.001", "INT"), drivertest.Tag(18, "1/0/18:18.001", "INT"), drivertest.Tag(19, "1/0/19:19.001", "STRING"),
		drivertest.Tag(20, "1/0/20:20.102", "INT"), drivertest.Tag(29, "1/0/29:29.010", "LINT"), drivertest.Tag(232, "1/0/232:232.600", "DINT"),
		drivertest.Tag(101, "1/1/1:9.x", "REAL"), drivertest.Tag(102, "1/1/1:9.001", "BOOL"), drivertest.Tag(103, "1/1/1:1.001", "BOOL"),
		drivertest.Tag(104, "1/1/2:9.001", "REAL"), drivertest.Tag(105, "1/1/3:9.001", "REAL"))
	for tag, want := range map[int]interface{}{1: true, 2: 9, 3: 50, 4: 90, 5: 200, 6: -100, 7: 60000, 8: -30000, 9: -5.2,
		10: "Mon 08:30:15", 11: "2026-12-24", 12: 4000000000, 13: -5, 14: 1234.5, 16: "Caffè", 17: 7, 18: 133, 19: "2026-12-24 08:30:15",
		20: 1, 29: 123456789012, 232: 0xFF8000, 105: 21.5} {
		b.Want(tag, want)
	}
	b.WantBad(101, nil, models.ReasonConfig)
	b.WantBad(102, nil, models.ReasonConfig)
	b.WantBad(103, nil, models.ReasonConfig) // a temperature in a tag of on and off
	// The code of a sensor that has no value is not 670760.96 °C.
	s.Send("1/1/3", "7fff")
	b.WantBad(105, 21.5, models.ReasonSensor)
	b.WantState("online")
	// A group object that answers no read is not an error: it speaks when it
	// has something to say.
	if !drivertest.Eventually(func() bool { return s.State().Reads["1/1/2"] == 1 }) {
		t.Error("the silent address was not asked")
	}
	time.Sleep(answerWait + time.Second)
	if v := b.Samples(104); len(v) > 0 {
		t.Errorf("an address of which nothing is known was published: %+v", v)
	}
	s.Set("1/1/2", 19.5)
	b.Want(104, 19.5)
	if n := s.State().Reads["1/1/2"]; n != 1 {
		t.Errorf("the silent address was asked %d times", n)
	}
}

// The bus speaks by itself, and is lost and found again.
func TestBusLost(t *testing.T) {
	t.Parallel()
	s := knxtest.Start(t, knxtest.Points{"1/1/1": {"9.001", 21.5}, "1/1/2": {"9.001", 30}, "1/2/1": {"1.001", false}}, nil)
	b := start(t, s, drivertest.Tag(1, "1/1/1:9.001", "REAL"), drivertest.Tag(2, "1/1/2:9.001", "REAL"), drivertest.Tag(3, "1/2/1:1.001", "BOOL", every(1000)))
	b.Want(1, 21.5)
	b.Want(2, 30)
	s.Set("1/1/1", 22.5)
	b.Want(1, 22.5)

	// The interface closes the tunnel, as when it restarts. What a device
	// repeats when it is asked is good again, what another does not is only
	// what was true.
	s.Mute("1/1/2")
	s.CloseTunnel()
	b.WantBad(1, 22.5, models.ReasonComm)
	b.Want(1, 22.5)
	if !drivertest.Eventually(func() bool {
		v, _ := b.Last(2)
		return v.Quality == models.QualityUncertain && v.Reason == models.ReasonStale && drivertest.Same(v.Value, 30)
	}) {
		v, _ := b.Last(2)
		t.Errorf("an address that answers no more reads: %+v", v)
	}
	s.Set("1/1/2", 31)
	b.Want(2, 31)

	// It loses its power.
	s.Off()
	b.WantBad(1, 22.5, models.ReasonComm)
	b.WantState("error")
	s.On()
	// A request that nobody answered is waited for 10 s before the next one.
	drivertest.Eventually(func() bool { return b.Runtime.Status().State == "online" })
	b.Want(1, 21.5)
	b.WantState("online")
}

func TestReconfiguration(t *testing.T) {
	t.Parallel()
	points := knxtest.Points{"1/1/1": {"9.001", 21.5}, "1/1/2": {"9.001", 22.5}, "1/1/3": {"9.001", 23.5}, "1/1/4": {"9.001", 24.5}, "1/1/5": {"9.001", 0}}
	s := knxtest.Start(t, points, nil)
	s.Mute("1/1/3")
	s.Mute("1/1/5")
	b := start(t, s, drivertest.Tag(1, "1/1/1:9.001", "REAL"), drivertest.Tag(2, "1/1/1:9.001", "REAL"), drivertest.Tag(5, "1/1/5:9.001", "REAL"))
	b.Want(1, 21.5)
	b.Want(2, 21.5)
	if !drivertest.Eventually(func() bool { return s.State().Reads["1/1/5"] == 1 }) {
		t.Error("an address was not asked")
	}
	time.Sleep(answerWait) // it does not answer, and is not asked again
	s.Set("1/1/4", 25.5)   // nobody reads it yet

	// The tunnel stays, and only what is not known is asked for.
	b.Change(func(_ *models.Gateway, tags *[]models.Tag) {
		(*tags)[1].Code = "1/1/3:9.001"
		*tags = append(*tags, drivertest.Tag(3, "1/1/2:9.001", "REAL"), drivertest.Tag(4, "1/1/4:9.001", "REAL"))
	})
	b.Want(3, 22.5)
	b.Want(4, 25.5)
	b.Want(1, 21.5)
	// What tag 2 had was of another address, that no longer counts.
	b.WantBad(2, 21.5, models.ReasonNoData)
	s.Set("1/1/3", 23)
	b.Want(2, 23)
	if st := s.State(); st.Tunnels != 1 || st.Reads["1/1/1"] != 1 || st.Reads["1/1/2"] != 1 || st.Reads["1/1/4"] != 0 || st.Reads["1/1/5"] != 1 {
		t.Errorf("%d tunnels, read %v", st.Tunnels, st.Reads)
	}
	// Another type of the tag: the value of the address is taken again.
	n := len(b.Samples(1))
	b.Change(func(_ *models.Gateway, tags *[]models.Tag) { (*tags)[0].DataType = "LREAL" })
	if !drivertest.Eventually(func() bool { return len(b.Samples(1)) > n }) {
		t.Error("the tag has no value in its new type")
	}
	b.Want(1, 21.5)

	// Another interface: the tunnel of the first is given back.
	other := knxtest.Start(t, knxtest.Points{"1/1/1": {"9.001", 11.5}}, nil)
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["port"] = other.Port })
	b.Want(1, 11.5)
	if s.State().Connected {
		t.Error("the first interface still has the tunnel")
	}
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["mode"] = "usb" })
	b.WantState("error")
	if !strings.Contains(b.Problems(), "mode must be tunnel") {
		t.Error(b.Problems())
	}
}

// A tag with a reading time of its own is asked for at that time.
func TestPeriodicReads(t *testing.T) {
	t.Parallel()
	s := knxtest.Start(t, knxtest.Points{"1/1/1": {"9.001", 21.5}, "1/1/2": {"9.001", 22.5}}, nil)
	b := start(t, s, drivertest.Tag(1, "1/1/1:9.001", "REAL", every(300)), drivertest.Tag(2, "1/1/2:9.001", "REAL"))
	b.Want(1, 21.5)
	b.Want(2, 22.5)
	if !drivertest.Eventually(func() bool { return s.State().Reads["1/1/1"] >= 4 }) {
		t.Error("it is not asked for again")
	}
	s.Mute("1/1/1")
	b.WantBad(1, 21.5, models.ReasonComm)
	if p := b.Problems(); !strings.Contains(p, "1/1/1 did not answer two reads in a row") {
		t.Error(p)
	}
	b.Want(2, 22.5)
	b.WantState("online")
	s.Set("1/1/1", 23.5)
	b.Want(1, 23.5)
	if n := s.State().Reads["1/1/2"]; n != 1 {
		t.Errorf("the other was read %d times", n)
	}
}

func TestWrites(t *testing.T) {
	t.Parallel()
	s := knxtest.Start(t, knxtest.Points{"1/1/2": {"9.001", 21}, "1/1/3": {"9.001", 21}, "1/2/0": {"1.001", false}, "1/2/1": {"1.001", false},
		"1/3/0": {"5.001", 0}, "1/3/1": {"5.001", 20}, "1/4/0": {"1.001", false}, "1/4/1": {"1.001", false}, "1/5/0": {"17.001", 1}},
		map[string]string{"1/2/0": "1/2/1"})
	s.Mute("1/5/0")
	b := start(t, s, drivertest.Tag(1, "1/2/1:1.001>1/2/0", "BOOL"), drivertest.Tag(2, "1/1/2:9.001", "REAL"), drivertest.Tag(3, "1/3/1:5.001>1/3/0", "REAL"),
		drivertest.Tag(4, "1/4/1:1.001>1/4/0", "BOOL"), drivertest.Tag(5, "1/5/0:17.001", "INT"), drivertest.Tag(6, "1/2/0:1.001", "BOOL"))
	for tag, v := range map[int]interface{}{1: false, 2: 21, 3: 20, 4: false, 6: false} {
		b.Want(tag, v)
	}
	write := func(tag int, value interface{}, ok bool, message string) {
		t.Helper()
		if res := b.Write(tag, value); res.Success != ok || !strings.Contains(res.Message, message) {
			t.Errorf("writing %v to tag %d: %v %q, want %v %q", value, tag, res.Success, res.Message, ok, message)
		}
	}
	// The actuator says what it did, and who reads the command's address sees it.
	write(1, true, true, "written to 1/2/0 and confirmed by 1/2/1")
	b.Want(1, true)
	b.Want(6, true)
	// The bus carries 21.54 for 21.53: it is what was asked, as far as it goes.
	write(2, 21.53, true, "written to 1/1/2 and read back")
	b.Want(2, 21.54)
	if v := s.State().Values["1/1/2"]; v != 21.54 {
		t.Errorf("the thermostat has %v", v)
	}
	// A blind is on its way, and says so later.
	write(3, 80, true, "written to 1/3/0; 1/3/1 still says 20")
	s.Set("1/3/1", 80)
	b.Want(3, 80)
	// A light that does not go on.
	write(4, true, false, "false")
	b.Want(4, false)
	// A scene is only a command: nobody answers.
	write(5, 12, true, "written to 1/5/0; no device answers a read of 1/5/0")

	sent := len(s.State().Writes)
	write(5, 65, false, "17.001 goes from 1 to 64")
	write(3, 101, false, "5.001 goes from 0 to 100")
	release := models.NewWriteCommand(2, "", nil, "")
	release.Release = true
	if res := b.Command(release); res.Success || !strings.Contains(res.Message, "no priority to release") {
		t.Errorf("a release: %+v", res)
	}
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { delete(g.ConnectionConfig, "writes_enabled") })
	if !drivertest.Eventually(func() bool { return s.State().Tunnels == 2 }) {
		t.Fatal("the new configuration is not used")
	}
	write(2, 25, false, "commands are off for this gateway (writes_enabled)")
	if n := len(s.State().Writes); n != sent {
		t.Errorf("%d refused commands went out", n-sent)
	}
	s.Off()
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["writes_enabled"] = true })
	if !drivertest.Eventually(func() bool { return strings.Contains(b.Write(2, 25).Message, "the KNX bus is not reached") }) {
		t.Error("a command without the bus")
	}
}
