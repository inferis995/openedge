package uns

// Pace tells apart two devices whose readings have a time long gone: a clock
// that is wrong goes on as fast as ours, a log that is being emptied goes
// through days in seconds.
type Pace struct {
	arrived, taken int64 // epoch ms, of the reading it is measured from
	log, sure      bool
}

const (
	// What a clock may gain on ours: a message can be late by some seconds,
	// and the crystal of a cheap device goes wrong by seconds a day.
	paceSlack = 5_000
	paceDrift = 20 // one part in
	// A log that has gone as fast as ours for so long is over.
	paceSettle = 10_000
)

// Next takes the next reading, epoch ms. likelyLog is what to think of the
// first one, which says nothing by itself; sure is false until another has
// told.
func (p *Pace) Next(arrived, taken int64, likelyLog bool) (isLog, sure bool) {
	gone, passed := taken-p.taken, arrived-p.arrived
	slack := paceSlack + passed/paceDrift
	switch {
	case p.arrived == 0 || gone < passed-slack: // the first one, or another date
		*p = Pace{arrived, taken, likelyLog, false}
	case gone > passed+slack:
		*p = Pace{arrived, taken, true, true}
	case passed >= paceSettle:
		*p = Pace{arrived, taken, false, true}
	}
	return p.log, p.sure
}
