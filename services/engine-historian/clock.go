package main

import (
	"log"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// The time of a reading that cannot be used, or not as it is.

// clocks is what is known of the devices' clocks.
type clocks struct {
	mu sync.Mutex
	// said is when each gateway was last said to have a wrong clock.
	said map[int]time.Time
	// paces has the tags that send times from before what the history keeps.
	paces map[int]*pace
}

// pace tells the two devices apart that send a time from before what the
// history keeps: a clock that is wrong goes on as fast as ours, a log that is
// being emptied goes through days in seconds.
type pace struct {
	arrived, taken int64 // epoch ms, of the reading it is measured from
	log            bool
}

const (
	// What a clock may gain on ours: a message can be late by some seconds,
	// and the crystal of a cheap device goes wrong by seconds a day.
	paceSlack = 5_000
	paceDrift = 20 // one part in
	// A log that has gone as fast as ours for so long is over.
	paceSettle = 10_000
)

// next takes the next reading. goesOn says that it is later than the last one
// there is of the tag, as in a log, where one from before that is of a clock
// that lost its date.
func (p *pace) next(arrived, taken int64, goesOn bool) (isLog bool) {
	gone, passed := taken-p.taken, arrived-p.arrived
	slack := paceSlack + passed/paceDrift
	switch {
	case p.arrived == 0 || gone < passed-slack: // the first one, or another date
		*p = pace{arrived, taken, goesOn}
	case gone > passed+slack:
		*p = pace{arrived, taken, true}
	case passed >= paceSettle:
		*p = pace{arrived, taken, false}
	}
	return p.log
}

// sampleTime is the first of a reading's times that can be true, or else when
// it arrived (own is false).
func (s *HistorianService) sampleTime(arrived int64, times ...int64) (at int64, own bool) {
	_, kept := s.storing()
	return uns.ReadingTime(time.UnixMilli(arrived), kept, times...)
}

// takenAt is the instant a reading was taken: its own time, or when it arrived
// where that cannot be true. False for one that is to be left out: from a log
// that goes back further than the history. Given the time they arrive at, the
// readings of weeks ago would be the ones of this minute.
func (s *HistorianService) takenAt(t *TagInfo, arrived int64, times ...int64) (int64, bool) {
	at, own := s.sampleTime(arrived, times...)
	said := firstOf(times)
	if said == 0 {
		return at, true
	}
	taken, plausible := uns.ReadingTime(time.UnixMilli(arrived), 0, said)
	if own && taken == at {
		return at, true
	}
	if plausible && s.fromALog(t.ID, arrived, taken) {
		s.history.health.expired.Add(1)
		s.valueLog.printf("[HISTORIAN] tag %d (%s) sends a reading of %s, from before what the history keeps: left out",
			t.ID, t.Alias, time.UnixMilli(taken).UTC().Format(time.RFC3339))
		return 0, false
	}
	if !own {
		s.wrongClock(t, said)
	}
	return at, true
}

func firstOf(times []int64) int64 {
	for _, t := range times {
		if t != 0 {
			return t
		}
	}
	return 0
}

// wrongClock counts a reading whose time cannot be true, and says so once an
// hour for each gateway.
func (s *HistorianService) wrongClock(t *TagInfo, said int64) {
	s.history.health.redated.Add(1)
	s.clocks.mu.Lock()
	defer s.clocks.mu.Unlock()
	now := time.Now()
	if now.Sub(s.clocks.said[t.GatewayID]) < time.Hour {
		return
	}
	if s.clocks.said == nil {
		s.clocks.said = map[int]time.Time{}
	}
	s.clocks.said[t.GatewayID] = now
	log.Printf("[HISTORIAN] gateway %d: tag %d (%s) says a reading was taken at %d, which cannot be: it is stored at the time it arrived. The clock of the device, or its time zone here, is wrong",
		t.GatewayID, t.ID, t.Alias, said)
}

// fromALog says whether a reading from before what the history keeps is one of
// a log, and not of a device whose clock is wrong.
func (s *HistorianService) fromALog(tag int, arrived, taken int64) bool {
	last := s.base.get(tag, s.cacheOrRedis())
	s.clocks.mu.Lock()
	defer s.clocks.mu.Unlock()
	if s.clocks.paces == nil {
		s.clocks.paces = map[int]*pace{}
	}
	p := s.clocks.paces[tag]
	if p == nil {
		p = &pace{}
		s.clocks.paces[tag] = p
	}
	return p.next(arrived, taken, last.known && taken > last.at)
}
