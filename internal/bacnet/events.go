package bacnet

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// Alarms and events (clause 13): notifications a device sends, the active
// events it lists (GetEventInformation), and acknowledging them.

const (
	serviceAcknowledgeAlarm             = 0
	serviceConfirmedEventNotification   = 2
	serviceGetEventInformation          = 29
	serviceUnconfirmedEventNotification = 3
)

// Event states.
const (
	EventStateNormal          = 0
	EventStateFault           = 1
	EventStateOffnormal       = 2
	EventStateHighLimit       = 3
	EventStateLowLimit        = 4
	EventStateLifeSafetyAlarm = 5
)

// Notify types.
const (
	NotifyAlarm           = 0
	NotifyEvent           = 1
	NotifyAckNotification = 2
)

// EventStateName is the standard name of an event state.
func EventStateName(s uint32) string {
	switch s {
	case EventStateNormal:
		return "normal"
	case EventStateFault:
		return "fault"
	case EventStateOffnormal:
		return "offnormal"
	case EventStateHighLimit:
		return "high-limit"
	case EventStateLowLimit:
		return "low-limit"
	case EventStateLifeSafetyAlarm:
		return "life-safety-alarm"
	}
	return fmt.Sprintf("state-%d", s)
}

// TransitionOf is the transition a state is reached by: 0 to-offnormal,
// 1 to-fault, 2 to-normal. The order of acked-transitions, event-time-stamps
// and event-priorities.
func TransitionOf(state uint32) int {
	switch state {
	case EventStateNormal:
		return 2
	case EventStateFault:
		return 1
	}
	return 0
}

// TimeStamp is a BACnetTimeStamp: a time of day, a sequence number or a date
// and time. Raw is its encoding, which an acknowledgement must give back as
// the device sent it.
type TimeStamp struct {
	Kind     int // 0 time, 1 sequence number, 2 date and time
	Date     Date
	Time     Time
	Sequence uint32
	Raw      []byte
}

// Go is the time stamp as a time.Time in loc, when it carries a full date
// and time; the zero time otherwise.
func (t *TimeStamp) Go(loc *time.Location) time.Time {
	if t.Kind != 2 || t.Date.Year == 255 || t.Date.Month > 12 || t.Date.Day > 31 || t.Time.Hour > 23 {
		return time.Time{}
	}
	h := t.Time.Hundredths
	if h > 99 {
		h = 0
	}
	return time.Date(t.Date.Year, time.Month(t.Date.Month), t.Date.Day, t.Time.Hour, t.Time.Minute, t.Time.Second, h*int(10*time.Millisecond), loc)
}

// decodeTimeStamp reads the choice of a BACnetTimeStamp at the decoder.
func (d *decoder) timeStamp() (TimeStamp, error) {
	start := d.pos
	h, err := d.header()
	if err != nil {
		return TimeStamp{}, err
	}
	ts := TimeStamp{}
	switch {
	case h.Context && h.Number == 0 && !h.Opening:
		p, err := d.take(h.Length)
		if err != nil || len(p) != 4 {
			return ts, ErrMalformed
		}
		ts.Time = Time{Hour: int(p[0]), Minute: int(p[1]), Second: int(p[2]), Hundredths: int(p[3])}
	case h.Context && h.Number == 1 && !h.Opening:
		p, err := d.take(h.Length)
		if err != nil {
			return ts, err
		}
		ts.Kind, ts.Sequence = 1, beUint(p)
	case h.Opening && h.Number == 2:
		dv, err1 := d.appValue()
		tv, err2 := d.appValue()
		date, ok1 := dv.(Date)
		tod, ok2 := tv.(Time)
		if err1 != nil || err2 != nil || !ok1 || !ok2 {
			return ts, fmt.Errorf("%w: date-time", ErrMalformed)
		}
		if err := d.expectClosing(2); err != nil {
			return ts, err
		}
		ts.Kind, ts.Date, ts.Time = 2, date, tod
	default:
		return ts, fmt.Errorf("%w: time stamp", ErrMalformed)
	}
	ts.Raw = append([]byte(nil), d.b[start:d.pos]...)
	return ts, nil
}

// dateTimeStamp is the BACnetTimeStamp choice for a date and time.
func dateTimeStamp(t time.Time) []byte {
	e := &encoder{}
	e.opening(2)
	wd := int(t.Weekday())
	if wd == 0 {
		wd = 7 // BACnet: Monday 1 … Sunday 7
	}
	e.tag(TagDate, false, 4)
	e.bytes(byte(t.Year()-1900), byte(t.Month()), byte(t.Day()), byte(wd))
	e.tag(TagTime, false, 4)
	e.bytes(byte(t.Hour()), byte(t.Minute()), byte(t.Second()), byte(t.Nanosecond()/int(10*time.Millisecond)))
	e.closing(2)
	return e.b
}

// EventNotification is an event a device reported.
type EventNotification struct {
	ProcessID         uint32
	Device            uint32
	Object            ObjectID
	TimeStamp         TimeStamp
	NotificationClass uint32
	Priority          uint32
	EventType         uint32
	MessageText       string
	NotifyType        uint32
	AckRequired       bool
	FromState         uint32
	ToState           uint32
}

func decodeEventNotification(b []byte) (EventNotification, error) {
	var n EventNotification
	d := &decoder{b: b}
	ctxUint := func(num uint8) (uint32, error) {
		p, err := d.expectContext(num)
		return beUint(p), err
	}
	var err error
	if n.ProcessID, err = ctxUint(0); err != nil {
		return n, err
	}
	dev, err := ctxUint(1)
	if err != nil {
		return n, err
	}
	n.Device = decodeObjectID(dev).Instance
	obj, err := ctxUint(2)
	if err != nil {
		return n, err
	}
	n.Object = decodeObjectID(obj)
	if err = d.expectOpening(3); err != nil {
		return n, err
	}
	if n.TimeStamp, err = d.timeStamp(); err != nil {
		return n, err
	}
	if err = d.expectClosing(3); err != nil {
		return n, err
	}
	if n.NotificationClass, err = ctxUint(4); err != nil {
		return n, err
	}
	if n.Priority, err = ctxUint(5); err != nil {
		return n, err
	}
	if n.EventType, err = ctxUint(6); err != nil {
		return n, err
	}
	if d.isContext(7, false, false) {
		p, perr := d.expectContext(7)
		if perr != nil {
			return n, perr
		}
		n.MessageText, _ = decodeCharString(p)
	}
	if n.NotifyType, err = ctxUint(8); err != nil {
		return n, err
	}
	if d.isContext(9, false, false) {
		p, perr := d.expectContext(9)
		if perr != nil {
			return n, perr
		}
		n.AckRequired = len(p) == 1 && p[0] != 0
	}
	if d.isContext(10, false, false) {
		if n.FromState, err = ctxUint(10); err != nil {
			return n, err
		}
	}
	n.ToState, err = ctxUint(11)
	return n, err
}

// OnEvent sets the function that receives event notifications. Confirmed
// notifications are acknowledged at the protocol level (SimpleACK) whether
// or not a function is set; that is not an acknowledgement of the alarm.
func (c *Client) OnEvent(f func(*EventNotification, Address)) {
	c.eventMu.Lock()
	c.onEvent = f
	c.eventMu.Unlock()
}

func (c *Client) deliverEvent(b []byte, src Address) {
	n, err := decodeEventNotification(b)
	if err != nil {
		return
	}
	c.eventMu.RLock()
	f := c.onEvent
	c.eventMu.RUnlock()
	if f != nil {
		f(&n, src)
	}
}

// EventSummary is one object a device has in an abnormal or unacknowledged
// event state (GetEventInformation).
type EventSummary struct {
	Object     ObjectID
	State      uint32
	Acked      [3]bool // to-offnormal, to-fault, to-normal
	Stamps     [3]TimeStamp
	NotifyType uint32
	Enable     [3]bool
	Priorities [3]uint32
}

// GetEventInformation lists a device's active and unacknowledged events,
// asking again while the device says there are more.
func (c *Client) GetEventInformation(ctx context.Context, dst Address) ([]EventSummary, error) {
	var out []EventSummary
	var last *ObjectID
	for page := 0; page < 1000; page++ {
		e := &encoder{}
		if last != nil {
			e.ctxObjectID(0, *last)
		}
		data, err := c.request(ctx, dst, serviceGetEventInformation, e.b)
		if err != nil {
			return out, err
		}
		list, more, err := decodeEventInformation(data)
		if err != nil {
			return out, err
		}
		out = append(out, list...)
		if !more || len(list) == 0 {
			return out, nil
		}
		last = &list[len(list)-1].Object
	}
	return out, fmt.Errorf("BACnet: event information did not end")
}

func bits3(p []byte) ([3]bool, error) {
	var out [3]bool
	if len(p) < 2 {
		return out, ErrMalformed
	}
	for i := range out {
		out[i] = p[1]&(0x80>>i) != 0
	}
	return out, nil
}

func decodeEventInformation(b []byte) ([]EventSummary, bool, error) {
	d := &decoder{b: b}
	if err := d.expectOpening(0); err != nil {
		return nil, false, err
	}
	var out []EventSummary
	for !d.isContext(0, false, true) {
		s, err := decodeEventSummary(d)
		if err != nil {
			return nil, false, err
		}
		out = append(out, s)
	}
	_, _ = d.header()
	p, err := d.expectContext(1)
	if err != nil {
		return nil, false, err
	}
	return out, len(p) == 1 && p[0] != 0, nil
}

func decodeEventSummary(d *decoder) (EventSummary, error) {
	var s EventSummary
	p, err := d.expectContext(0)
	if err != nil || len(p) != 4 {
		return s, fmt.Errorf("%w: event summary object", ErrMalformed)
	}
	s.Object = decodeObjectID(beUint(p))
	if p, err = d.expectContext(1); err != nil {
		return s, err
	}
	s.State = beUint(p)
	if p, err = d.expectContext(2); err != nil {
		return s, err
	}
	if s.Acked, err = bits3(p); err != nil {
		return s, err
	}
	if err = d.expectOpening(3); err != nil {
		return s, err
	}
	for i := range s.Stamps {
		if s.Stamps[i], err = d.timeStamp(); err != nil {
			return s, err
		}
	}
	if err = d.expectClosing(3); err != nil {
		return s, err
	}
	if p, err = d.expectContext(4); err != nil {
		return s, err
	}
	s.NotifyType = beUint(p)
	if p, err = d.expectContext(5); err != nil {
		return s, err
	}
	if s.Enable, err = bits3(p); err != nil {
		return s, err
	}
	if err = d.expectOpening(6); err != nil {
		return s, err
	}
	for i := range s.Priorities {
		v, verr := d.appValue()
		u, ok := v.(uint64)
		if verr != nil || !ok {
			return s, fmt.Errorf("%w: event priority", ErrMalformed)
		}
		s.Priorities[i] = uint32(u)
	}
	return s, d.expectClosing(6)
}

// AcknowledgeAlarm acknowledges an object's event in the device: state is the
// state acknowledged, stamp the time stamp the device gave that transition,
// source who acknowledges.
func (c *Client) AcknowledgeAlarm(ctx context.Context, dst Address, processID uint32, obj ObjectID, state uint32, stamp *TimeStamp, source string, at time.Time) error {
	if len(stamp.Raw) == 0 {
		return fmt.Errorf("BACnet: the event's time stamp is unknown")
	}
	_, err := c.request(ctx, dst, serviceAcknowledgeAlarm, ackParams(processID, obj, state, stamp.Raw, source, dateTimeStamp(at)))
	return err
}

func ackParams(processID uint32, obj ObjectID, state uint32, stamp []byte, source string, ackTime []byte) []byte {
	e := &encoder{}
	e.ctxUnsigned(0, processID)
	e.ctxObjectID(1, obj)
	e.ctxUnsigned(2, state)
	e.opening(3)
	e.bytes(stamp...)
	e.closing(3)
	e.tag(4, true, uint32(len(source)+1))
	e.bytes(0)
	e.bytes([]byte(source)...)
	e.opening(5)
	e.bytes(ackTime...)
	e.closing(5)
	return e.b
}

// eventHooks is embedded in Client.
type eventHooks struct {
	eventMu sync.RWMutex
	onEvent func(*EventNotification, Address)
}
