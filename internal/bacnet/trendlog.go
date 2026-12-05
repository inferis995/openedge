package bacnet

import (
	"context"
	"fmt"
	"time"
)

// Trend logs: the history a controller keeps of its own points. A Desigo PX
// or any BACnet controller records a point every few minutes in a Trend Log
// object (log-buffer), whether a supervisor is listening or not. After an
// outage the records of the missing hours are still there, and ReadRange
// reads them back.

// Trend log object and properties.
const (
	ObjectTrendLog = 20

	PropBufferSize                    = 126
	PropLogBuffer                     = 131
	PropLogDeviceObjectProperty       = 132
	PropEnable                        = 133
	PropLogInterval                   = 134
	PropRecordCount                   = 141
	PropTotalRecordCount              = 145
	serviceReadRange                  = 26
	readRangeFlagFirstItem            = 0
	readRangeFlagLastItem             = 1
	readRangeFlagMoreItems            = 2
	logDatumStatus                    = 0
	logDatumBoolean                   = 1
	logDatumReal                      = 2
	logDatumEnumerated                = 3
	logDatumUnsigned                  = 4
	logDatumSigned                    = 5
	logDatumBitString                 = 6
	logDatumNull                      = 7
	logDatumFailure                   = 8
	logDatumTimeChange                = 9
	logDatumAny                       = 10
	maxReadRangeCount           int32 = 1000
)

// LogRecord is one record of a trend log.
type LogRecord struct {
	Date Date
	Time Time
	// Kind of datum: real, boolean, enumerated, unsigned, signed, bitstring,
	// null, failure, status (the log's own state: disabled, purged,
	// interrupted), time-change or any.
	Kind  string
	Value interface{} // float32, bool, Enumerated, uint64, int64, BitString or nil
	// Status of the log for a status record; the error class and code of a
	// failure record.
	Status       BitString
	ErrorClass   uint32
	ErrorCode    uint32
	StatusFlags  BitString // the point's in-alarm, fault, overridden, out-of-service
	HasFlags     bool
	SequenceHint uint32 // sequence number, when the answer gave the first one
}

// At is the record's time stamp as a time.Time in loc (the device's
// clock), or the zero time when the stamp is not a full date and time.
func (r *LogRecord) At(loc *time.Location) time.Time {
	ts := TimeStamp{Kind: 2, Date: r.Date, Time: r.Time}
	return ts.Go(loc)
}

// IsValue reports whether the record carries a reading of the point (and
// not the log's status, a failure, a clock change or a null).
func (r *LogRecord) IsValue() bool {
	switch r.Kind {
	case "real", "boolean", "enumerated", "unsigned", "signed":
		return true
	}
	return false
}

// RangeResult is one ReadRange answer.
type RangeResult struct {
	FirstItem, LastItem, MoreItems bool
	Records                        []LogRecord
	// FirstSequence is the sequence number of the first record, when the
	// device gave it (it must for a read by time or by sequence number).
	FirstSequence    uint32
	HasFirstSequence bool
}

// ReadRangeByTime reads up to count records stamped after from (before it,
// with a negative count). The device's clock is in loc.
func (c *Client) ReadRangeByTime(ctx context.Context, dst Address, obj ObjectID, from time.Time, count int32, loc *time.Location) (*RangeResult, error) {
	return c.readRange(ctx, dst, obj, rangeByTime(from, count, loc))
}

func rangeByTime(from time.Time, count int32, loc *time.Location) []byte {
	t := from.In(loc)
	e := &encoder{}
	e.opening(7)
	wd := int(t.Weekday())
	if wd == 0 {
		wd = 7
	}
	e.tag(TagDate, false, 4)
	e.bytes(byte(t.Year()-1900), byte(t.Month()), byte(t.Day()), byte(wd))
	e.tag(TagTime, false, 4)
	e.bytes(byte(t.Hour()), byte(t.Minute()), byte(t.Second()), byte(t.Nanosecond()/int(10*time.Millisecond)))
	_ = e.appValue(int64(clampCount(count)))
	e.closing(7)
	return e.b
}

// ReadRangeBySequence reads up to count records from sequence number seq.
func (c *Client) ReadRangeBySequence(ctx context.Context, dst Address, obj ObjectID, seq uint32, count int32) (*RangeResult, error) {
	e := &encoder{}
	e.opening(6)
	e.appUnsigned(seq)
	_ = e.appValue(int64(clampCount(count)))
	e.closing(6)
	return c.readRange(ctx, dst, obj, e.b)
}

// ReadRangeByPosition reads up to count records from position index (1 the
// oldest in the buffer); a negative count reads backwards from it.
func (c *Client) ReadRangeByPosition(ctx context.Context, dst Address, obj ObjectID, index uint32, count int32) (*RangeResult, error) {
	e := &encoder{}
	e.opening(3)
	e.appUnsigned(index)
	_ = e.appValue(int64(clampCount(count)))
	e.closing(3)
	return c.readRange(ctx, dst, obj, e.b)
}

func clampCount(n int32) int32 {
	switch {
	case n > maxReadRangeCount:
		return maxReadRangeCount
	case n < -maxReadRangeCount:
		return -maxReadRangeCount
	case n == 0:
		return 1
	}
	return n
}

func (c *Client) readRange(ctx context.Context, dst Address, obj ObjectID, rng []byte) (*RangeResult, error) {
	data, err := c.request(ctx, dst, serviceReadRange, readRangeRequest(obj, rng))
	if err != nil {
		return nil, err
	}
	return DecodeReadRangeACK(data)
}

// EncodeReadRangeByTime is the service request of a read by time.
func EncodeReadRangeByTime(obj ObjectID, from time.Time, count int32, loc *time.Location) []byte {
	return readRangeRequest(obj, rangeByTime(from, count, loc))
}

func readRangeRequest(obj ObjectID, rng []byte) []byte {
	e := &encoder{}
	e.ctxObjectID(0, obj)
	e.ctxUnsigned(1, PropLogBuffer)
	e.bytes(rng...)
	return e.b
}

// DecodeReadRangeACK reads the service data of a ReadRange answer.
func DecodeReadRangeACK(data []byte) (*RangeResult, error) {
	d := &decoder{b: data}
	if _, err := d.expectContext(0); err != nil {
		return nil, err
	}
	if _, err := d.expectContext(1); err != nil {
		return nil, err
	}
	if d.isContext(2, false, false) {
		if _, err := d.expectContext(2); err != nil {
			return nil, err
		}
	}
	p, err := d.expectContext(3)
	if err != nil {
		return nil, err
	}
	flags, err := decodeBitString(p)
	if err != nil {
		return nil, err
	}
	bit := func(i int) bool { return i < len(flags) && flags[i] }
	res := &RangeResult{FirstItem: bit(readRangeFlagFirstItem), LastItem: bit(readRangeFlagLastItem),
		MoreItems: bit(readRangeFlagMoreItems)}
	p, err = d.expectContext(4)
	if err != nil {
		return nil, err
	}
	count := beUint(p)
	if err := d.expectOpening(5); err != nil {
		return nil, err
	}
	for !d.isContext(5, false, true) {
		r, rerr := d.logRecord()
		if rerr != nil {
			return nil, fmt.Errorf("log record %d: %w", len(res.Records)+1, rerr)
		}
		res.Records = append(res.Records, r)
	}
	if err := d.expectClosing(5); err != nil {
		return nil, err
	}
	if uint32(len(res.Records)) != count {
		return nil, fmt.Errorf("%w: item count %d, %d records", ErrMalformed, count, len(res.Records))
	}
	if d.isContext(6, false, false) {
		p, err := d.expectContext(6)
		if err != nil {
			return nil, err
		}
		res.FirstSequence, res.HasFirstSequence = beUint(p), true
		for i := range res.Records {
			res.Records[i].SequenceHint = res.FirstSequence + uint32(i)
		}
	}
	return res, nil
}

// logRecord reads one BACnetLogRecord.
func (d *decoder) logRecord() (LogRecord, error) {
	var r LogRecord
	if err := d.expectOpening(0); err != nil {
		return r, err
	}
	dv, err1 := d.appValue()
	tv, err2 := d.appValue()
	date, ok1 := dv.(Date)
	tod, ok2 := tv.(Time)
	if err1 != nil || err2 != nil || !ok1 || !ok2 {
		return r, fmt.Errorf("%w: record time stamp", ErrMalformed)
	}
	r.Date, r.Time = date, tod
	if err := d.expectClosing(0); err != nil {
		return r, err
	}
	if err := d.expectOpening(1); err != nil {
		return r, err
	}
	if err := d.logDatum(&r); err != nil {
		return r, err
	}
	if err := d.expectClosing(1); err != nil {
		return r, err
	}
	if d.isContext(2, false, false) {
		p, err := d.expectContext(2)
		if err != nil {
			return r, err
		}
		if r.StatusFlags, err = decodeBitString(p); err != nil {
			return r, err
		}
		r.HasFlags = true
	}
	return r, nil
}

var logDatumKinds = map[uint8]string{
	logDatumStatus: "status", logDatumBoolean: "boolean", logDatumReal: "real",
	logDatumEnumerated: "enumerated", logDatumUnsigned: "unsigned", logDatumSigned: "signed",
	logDatumBitString: "bitstring", logDatumNull: "null", logDatumFailure: "failure",
	logDatumTimeChange: "time-change", logDatumAny: "any",
}

// logDatumTags is the application tag each primitive datum is encoded as.
var logDatumTags = map[uint8]uint8{
	logDatumStatus: TagBitString, logDatumReal: TagReal, logDatumEnumerated: TagEnumerated,
	logDatumUnsigned: TagUnsigned, logDatumSigned: TagSigned, logDatumBitString: TagBitString,
	logDatumTimeChange: TagReal,
}

// logDatum reads the choice inside [1] of a log record.
func (d *decoder) logDatum(r *LogRecord) error {
	h, err := d.peek()
	if err != nil {
		return err
	}
	kind, ok := logDatumKinds[h.Number]
	if !h.Context || !ok {
		return fmt.Errorf("%w: log datum", ErrMalformed)
	}
	r.Kind = kind
	switch h.Number {
	case logDatumFailure, logDatumAny:
		return d.constructedDatum(r, h.Number)
	case logDatumNull:
		_, err = d.expectContext(logDatumNull)
		return err
	case logDatumBoolean:
		p, berr := d.expectContext(logDatumBoolean)
		if berr != nil || len(p) != 1 {
			return fmt.Errorf("%w: boolean record", ErrMalformed)
		}
		r.Value = p[0] != 0
		return nil
	}
	p, err := d.expectContext(h.Number)
	if err != nil {
		return err
	}
	v, err := decodeApp(logDatumTags[h.Number], p)
	if err != nil {
		return err
	}
	if h.Number == logDatumStatus {
		r.Status, _ = v.(BitString)
		return nil
	}
	r.Value = v
	return nil
}

// constructedDatum reads a failure (error class and code) or an any-value
// datum (skipped: it is no reading of the point).
func (d *decoder) constructedDatum(r *LogRecord, num uint8) error {
	if err := d.expectOpening(num); err != nil {
		return err
	}
	if num == logDatumFailure {
		cls, err1 := d.appValue()
		code, err2 := d.appValue()
		c1, ok1 := cls.(Enumerated)
		c2, ok2 := code.(Enumerated)
		if err1 != nil || err2 != nil || !ok1 || !ok2 {
			return fmt.Errorf("%w: failure record", ErrMalformed)
		}
		r.ErrorClass, r.ErrorCode = uint32(c1), uint32(c2)
		return d.expectClosing(num)
	}
	for !d.isContext(num, false, true) {
		if _, err := d.skipElement(); err != nil {
			return err
		}
	}
	return d.expectClosing(num)
}

// LogReference is what a trend log records: a property of an object, in
// this device or (Device set) another one.
type LogReference struct {
	Object   ObjectID
	Property uint32
	Index    *uint32
	Device   *ObjectID
}

// DecodeLogReference reads a log-device-object-property value.
func DecodeLogReference(b []byte) (LogReference, error) {
	var ref LogReference
	d := &decoder{b: b}
	p, err := d.expectContext(0)
	if err != nil || len(p) != 4 {
		return ref, fmt.Errorf("%w: object of the log reference", ErrMalformed)
	}
	ref.Object = decodeObjectID(beUint(p))
	if p, err = d.expectContext(1); err != nil {
		return ref, err
	}
	ref.Property = beUint(p)
	if d.isContext(2, false, false) {
		if p, err = d.expectContext(2); err != nil {
			return ref, err
		}
		i := beUint(p)
		ref.Index = &i
	}
	if d.isContext(3, false, false) {
		if p, err = d.expectContext(3); err != nil || len(p) != 4 {
			return ref, fmt.Errorf("%w: device of the log reference", ErrMalformed)
		}
		dev := decodeObjectID(beUint(p))
		ref.Device = &dev
	}
	return ref, nil
}
