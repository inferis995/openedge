package iec104

import (
	"fmt"
	"time"
)

// CP56Time2a is the seven-byte time tag of IEC 60870-5-101/104 (7.2.6.18):
//
//	byte 0-1  milliseconds within the minute, 0-59999, little endian
//	byte 2    minutes 0-59 (bits 0-5), IV invalid (bit 7)
//	byte 3    hours 0-23 (bits 0-4), SU summer time (bit 7)
//	byte 4    day of month 1-31 (bits 0-4), day of week 1-7 (bits 5-7, 0 unused)
//	byte 5    month 1-12 (bits 0-3)
//	byte 6    year 0-99 (bits 0-6), meaning 2000-2099
//
// The time carries no zone: it is the station's local time, or UTC, as the
// station is set up. loc says which (the gateway's time_zone).
const cp56Size = 7

// DecodeCP56 reads a CP56Time2a. invalid is the IV bit: the station says
// its clock is not to be trusted (not synchronized).
func DecodeCP56(b []byte, loc *time.Location) (t time.Time, invalid bool, err error) {
	if len(b) < cp56Size {
		return time.Time{}, false, fmt.Errorf("CP56Time2a: %d bytes, want 7", len(b))
	}
	if loc == nil {
		loc = time.UTC
	}
	ms := int(b[0]) | int(b[1])<<8
	minute := int(b[2] & 0x3f)
	invalid = b[2]&0x80 != 0
	hour := int(b[3] & 0x1f)
	day := int(b[4] & 0x1f)
	month := int(b[5] & 0x0f)
	year := 2000 + int(b[6]&0x7f)
	if ms > 59999 || minute > 59 || hour > 23 || day < 1 || day > 31 || month < 1 || month > 12 {
		return time.Time{}, invalid, fmt.Errorf("CP56Time2a out of range: %02d-%02d %02d:%02d %dms", month, day, hour, minute, ms)
	}
	t = time.Date(year, time.Month(month), day, hour, minute, ms/1000, (ms%1000)*int(time.Millisecond), loc)
	if t.Day() != day {
		return time.Time{}, invalid, fmt.Errorf("CP56Time2a: there is no %d-%02d-%02d", year, month, day)
	}
	// When summer time ends one hour of the clock comes twice, and the summer
	// bit says which of the two it is.
	if summer := b[3]&0x80 != 0; summer != t.IsDST() {
		for _, other := range []time.Time{t.Add(-time.Hour), t.Add(time.Hour)} {
			if other.Hour() == hour && other.IsDST() == summer {
				return other, invalid, nil
			}
		}
	}
	return t, invalid, nil
}

// EncodeCP56 writes t as a CP56Time2a in loc.
func EncodeCP56(t time.Time, loc *time.Location) []byte {
	if loc == nil {
		loc = time.UTC
	}
	t = t.In(loc)
	ms := t.Second()*1000 + t.Nanosecond()/int(time.Millisecond)
	b := make([]byte, cp56Size)
	b[0], b[1] = byte(ms), byte(ms>>8)
	b[2] = byte(t.Minute())
	b[3] = byte(t.Hour())
	if t.IsDST() {
		b[3] |= 0x80
	}
	wd := int(t.Weekday())
	if wd == 0 {
		wd = 7 // Sunday is 7 in IEC 60870-5
	}
	b[4] = byte(t.Day()) | byte(wd)<<5
	b[5] = byte(t.Month())
	b[6] = byte(t.Year() % 100)
	return b
}
