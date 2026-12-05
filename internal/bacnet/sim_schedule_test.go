package bacnet

import (
	"context"
	"testing"
)

// Schedules and calendars read and written against BACpypes3.
func TestSchedulesAgainstBACpypes(t *testing.T) {
	s := startSim(t, 1001, 0)
	c := newTestClient(t)
	ctx := context.Background()
	sch := ObjectID{ObjectSchedule, 1}

	raw, err := c.ReadPropertyRaw(ctx, s.addr, sch, PropWeeklySchedule)
	if err != nil {
		t.Fatal(err)
	}
	week, err := DecodeWeeklySchedule(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(week[0]) != 2 || week[0][0].Value != float32(21) || len(week[5]) != 0 {
		t.Errorf("week %+v", week)
	}
	raw, err = c.ReadPropertyRaw(ctx, s.addr, sch, PropExceptionSchedule)
	if err != nil {
		t.Fatal(err)
	}
	exc, err := DecodeExceptionSchedule(raw)
	if err != nil || len(exc) != 1 || exc[0].Calendar == nil || exc[0].Calendar.Instance != 1 {
		t.Fatalf("exceptions %+v %v", exc, err)
	}
	def, _ := c.ReadProperty(ctx, s.addr, sch, PropScheduleDefault, nil)
	doc := ScheduleDocOf(1, "AHU01'Sched", nil, def, &week, exc)
	if doc.ValueType != "real" {
		t.Fatalf("value type %q", doc.ValueType)
	}

	simWriteSchedule(t, c, s, &doc)
	simCalendar(t, c, s)
}

// simWriteSchedule: Saturday morning on, and a dated exception, written and
// read back.
func simWriteSchedule(t *testing.T, c *Client, s *sim, doc *ScheduleDoc) {
	ctx := context.Background()
	sch := ObjectID{ObjectSchedule, 1}
	// Saturday morning on, and a dated exception.
	w := *doc.Weekly
	w[5] = []DocTimeValue{{Time: "08:00", Value: 19.5}, {Time: "12:00", Value: nil}}
	doc.Weekly = &w
	doc.Exceptions = append(doc.Exceptions, DocSpecialEvent{DocDateEntry: DocDateEntry{Date: "2026-12-31"},
		Values: []DocTimeValue{{Time: "00:00", Value: 16.0}}, Priority: 12})
	nw, ne, err := ScheduleOf(doc, doc.ValueType)
	if err != nil {
		t.Fatal(err)
	}
	wb, _ := EncodeWeeklySchedule(&nw)
	eb, _ := EncodeExceptionSchedule(ne)
	if werr := c.WritePropertyRaw(ctx, s.addr, sch, PropWeeklySchedule, wb); werr != nil {
		t.Fatalf("write weekly: %v", werr)
	}
	if werr := c.WritePropertyRaw(ctx, s.addr, sch, PropExceptionSchedule, eb); werr != nil {
		t.Fatalf("write exceptions: %v", werr)
	}
	raw, _ := c.ReadPropertyRaw(ctx, s.addr, sch, PropWeeklySchedule)
	week, _ := DecodeWeeklySchedule(raw)
	if len(week[5]) != 2 || week[5][0].Value != float32(19.5) || week[5][1].Value != nil {
		t.Errorf("Saturday after the write %+v", week[5])
	}
	raw, _ = c.ReadPropertyRaw(ctx, s.addr, sch, PropExceptionSchedule)
	if exc, _ := DecodeExceptionSchedule(raw); len(exc) != 2 || exc[1].Entry == nil || FormatDate(exc[1].Entry.Date) != "2026-12-31" {
		t.Errorf("exceptions after the write %+v", exc)
	}

}

// simCalendar: a calendar's dates read, one added, read back.
func simCalendar(t *testing.T, c *Client, s *sim) {
	ctx := context.Background()
	cal := ObjectID{ObjectCalendar, 1}
	raw, err := c.ReadPropertyRaw(ctx, s.addr, cal, PropDateList)
	if err != nil {
		t.Fatal(err)
	}
	dates, err := DecodeDateList(raw)
	if err != nil || len(dates) != 2 || FormatDate(dates[0].Date) != "2026-12-25" || dates[1].Kind != 1 {
		t.Fatalf("calendar %+v %v", dates, err)
	}
	cdoc := CalendarDocOf(1, "Festivita", false, dates)
	cdoc.Dates = append(cdoc.Dates, DocDateEntry{Date: "2027-01-06"})
	nd, err := DatesOf(&cdoc)
	if err != nil {
		t.Fatal(err)
	}
	db, _ := EncodeDateList(nd)
	if err := c.WritePropertyRaw(ctx, s.addr, cal, PropDateList, db); err != nil {
		t.Fatalf("write dates: %v", err)
	}
	raw, _ = c.ReadPropertyRaw(ctx, s.addr, cal, PropDateList)
	if dates, _ = DecodeDateList(raw); len(dates) != 3 || FormatDate(dates[2].Date) != "2027-01-06" {
		t.Errorf("calendar after the write %+v", dates)
	}
}
