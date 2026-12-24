package uns

import "time"

// ClockAhead is how far in the future a reading may say it was taken: two
// clocks are never quite the same, and one that is wrong is wrong by hours or
// years.
const ClockAhead = 5 * time.Minute

// firstReading: no plant had a historian before, and a device that lost its
// clock begins again from some date in the last century.
var firstReading = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// ReadingTime is the instant a reading was taken, epoch ms: the first of the
// times it came with that can be true, in order of preference, or else when
// it arrived.
//
// A time can be true when it is not in the future and not before what the
// history keeps (kept, 0: for ever). One in the future put every right
// reading after it in the past, where it could not replace the live value,
// and the trends drew a line to next year; one from before is deleted the day
// it is stored. Seconds, microseconds and nanoseconds are read as such: what
// they would say in milliseconds is a date in 1970 or in the year 50,000.
//
// own is false when the reading had a time and it was not used.
func ReadingTime(arrived time.Time, kept time.Duration, times ...int64) (ms int64, own bool) {
	oldest := firstReading
	if kept > 0 && arrived.Add(-kept).After(oldest) {
		oldest = arrived.Add(-kept)
	}
	own = true
	for _, t := range times {
		if t == 0 {
			continue // none
		}
		ms := inMilliseconds(t)
		if ms >= oldest.UnixMilli() && ms <= arrived.Add(ClockAhead).UnixMilli() {
			return ms, true
		}
		own = false
	}
	return arrived.UnixMilli(), own
}

func inMilliseconds(t int64) int64 {
	switch {
	case t < 1e11:
		return t * 1000
	case t < 1e14:
		return t
	case t < 1e17:
		return t / 1000
	}
	return t / 1e6
}
