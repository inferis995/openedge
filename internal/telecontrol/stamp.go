package telecontrol

import "time"

// The clock of a station is believed within these limits: one that was never
// set, or is set wrong, would hide the values that come after.
const (
	aheadLimit = time.Minute
	ageLimit   = 366 * 24 * time.Hour
)

// Stamps gives the events of one point their times, so that no two of them are
// taken for the same one: they can come many in one message, with the time of
// the same millisecond or with none.
type Stamps struct {
	source  time.Time // the station's time of the last event that had one
	same    int64     // how many events came with it
	arrived time.Time // the time given to the last one without
}

// Of is the time of an event that has just arrived. source is the station's
// own, zero when there is none to believe: sourceUs is 0 then, and the time is
// the arrival's.
func (s *Stamps) Of(source, now time.Time) (at time.Time, sourceUs int64) {
	if early := now.Sub(source); !source.IsZero() && early >= -aheadLimit && early <= ageLimit {
		if source.Equal(s.source) {
			s.same++
		} else {
			s.source, s.same = source, 0
		}
		return source, source.UnixMicro() + s.same
	}
	if next := s.arrived.Add(time.Millisecond); now.Before(next) {
		now = next
	}
	s.arrived = now
	return now, 0
}
