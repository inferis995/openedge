package bacnet

import (
	"encoding/hex"
	"testing"
)

// Encoded by BACpypes3.
const (
	vecWeekly     = "0eb4070000004441ac0000b4121e0000000f0e0f0e0f0e0f0e0f0e0f0e0f"
	vecExceptions = "0e0c7e0c19ff0f2eb40000000044418000002f39101c018000012e2f390a0e1ea47e0801ffa47e081fff1f0f2eb40800000044419000002f390c"
	vecDateList   = "0c7e0101ff2b0cff071ea47e0c18ffa47e0c1aff1f"
)

func TestWeeklyScheduleMatchesBACpypes(t *testing.T) {
	week, err := DecodeWeeklySchedule(unhex(t, vecWeekly))
	if err != nil {
		t.Fatal(err)
	}
	mon := week[0]
	if len(mon) != 2 || FormatTime(mon[0].Time) != "07:00" || mon[0].Value != float32(21.5) ||
		FormatTime(mon[1].Time) != "18:30" || mon[1].Value != nil {
		t.Errorf("Monday %+v", mon)
	}
	for i := 1; i < 7; i++ {
		if len(week[i]) != 0 {
			t.Errorf("day %d %+v", i+1, week[i])
		}
	}
	back, err := EncodeWeeklySchedule(&week)
	if err != nil || hex.EncodeToString(back) != vecWeekly {
		t.Errorf("re-encoded %x %v", back, err)
	}
	if _, err := DecodeWeeklySchedule(unhex(t, vecWeekly[:20])); err == nil {
		t.Error("truncated week decoded")
	}
}

func TestExceptionScheduleMatchesBACpypes(t *testing.T) {
	evs, err := DecodeExceptionSchedule(unhex(t, vecExceptions))
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 3 {
		t.Fatalf("%d events", len(evs))
	}
	if evs[0].Entry == nil || FormatDate(evs[0].Entry.Date) != "2026-12-25" || evs[0].Priority != 16 || evs[0].Values[0].Value != float32(16) {
		t.Errorf("Christmas %+v", evs[0])
	}
	if evs[1].Calendar == nil || *evs[1].Calendar != (ObjectID{ObjectCalendar, 1}) || len(evs[1].Values) != 0 || evs[1].Priority != 10 {
		t.Errorf("calendar reference %+v", evs[1])
	}
	if e := evs[2].Entry; e == nil || e.Kind != 1 || FormatDate(e.From) != "2026-08-01" || FormatDate(e.To) != "2026-08-31" {
		t.Errorf("August %+v", evs[2])
	}
	back, err := EncodeExceptionSchedule(evs)
	if err != nil || hex.EncodeToString(back) != vecExceptions {
		t.Errorf("re-encoded %x %v", back, err)
	}
	bad := evs[:1]
	bad[0].Priority = 0
	if _, err := EncodeExceptionSchedule(bad); err == nil {
		t.Error("priority 0 accepted")
	}
}

func TestDateListMatchesBACpypes(t *testing.T) {
	list, err := DecodeDateList(unhex(t, vecDateList))
	if err != nil || len(list) != 3 {
		t.Fatalf("%+v %v", list, err)
	}
	if FormatDate(list[0].Date) != "2026-01-01" || list[1].Kind != 2 || list[1].Month != 12 || list[1].Week != 255 || list[1].Day != 7 ||
		FormatDate(list[2].From) != "2026-12-24" || FormatDate(list[2].To) != "2026-12-26" {
		t.Errorf("%+v", list)
	}
	back, err := EncodeDateList(list)
	if err != nil || hex.EncodeToString(back) != vecDateList {
		t.Errorf("re-encoded %x %v", back, err)
	}
}

func TestTimeAndDateText(t *testing.T) {
	for _, s := range []string{"07:00", "23:59:59", "00:00"} {
		v, err := ParseTime(s)
		if err != nil || FormatTime(v) != s {
			t.Errorf("%s: %v %v", s, FormatTime(v), err)
		}
	}
	for _, s := range []string{"24:00", "7", "12:60", "a:b"} {
		if _, err := ParseTime(s); err == nil {
			t.Errorf("%s accepted", s)
		}
	}
	for _, s := range []string{"2026-12-25", "*-12-25", "*-*-* Sun", "2026-*-32"} {
		v, err := ParseDate(s)
		if err != nil || FormatDate(v) != s {
			t.Errorf("%s: %q %v", s, FormatDate(v), err)
		}
	}
	for _, s := range []string{"2026-13-40", "25/12/2026", "*-*-* Xyz"} {
		if _, err := ParseDate(s); err == nil {
			t.Errorf("%s accepted", s)
		}
	}
}

// A schedule goes to JSON and back to the same frames.
func TestScheduleDocRoundTrip(t *testing.T) {
	week, _ := DecodeWeeklySchedule(unhex(t, vecWeekly))
	exc, _ := DecodeExceptionSchedule(unhex(t, vecExceptions))
	doc := ScheduleDocOf(1, "AHU01'Sched", float32(21.5), float32(15), &week, exc)
	if doc.ValueType != "real" || doc.Default != 15.0 || doc.Weekly[0][0].Time != "07:00" || doc.Weekly[0][0].Value != 21.5 ||
		doc.Weekly[0][1].Value != nil || *doc.Exceptions[1].Calendar != 1 || doc.Exceptions[0].Date != "2026-12-25" {
		t.Fatalf("doc %+v", doc)
	}
	w2, e2, err := ScheduleOf(&doc, doc.ValueType)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := EncodeWeeklySchedule(&w2); hex.EncodeToString(b) != vecWeekly {
		t.Errorf("weekly back %x", b)
	}
	if b, _ := EncodeExceptionSchedule(e2); hex.EncodeToString(b) != vecExceptions {
		t.Errorf("exceptions back %x", b)
	}
	// Mistakes are refused with a reason.
	bad := doc
	bw := *doc.Weekly
	bw[0] = []DocTimeValue{{Time: "18:00", Value: 1.0}, {Time: "07:00", Value: 2.0}}
	bad.Weekly = &bw
	if _, _, err := ScheduleOf(&bad, "real"); err == nil {
		t.Error("times out of order accepted")
	}
	for _, c := range []struct {
		typ string
		v   interface{}
	}{{"unsigned", -1.0}, {"enumerated", 1.5}, {"real", "x"}} {
		if _, err := ConvertValue(c.typ, c.v); err == nil {
			t.Errorf("%s %v accepted", c.typ, c.v)
		}
	}
	if v, _ := ConvertValue("boolean", 1.0); v != true {
		t.Error("boolean from 1")
	}
}
