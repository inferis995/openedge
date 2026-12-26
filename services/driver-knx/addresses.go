package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/knx"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// addresses is what is known of the group addresses. The protocol's mutex
// guards it.
type addresses struct {
	points map[int]*point // by tag
	read   map[knx.GroupAddress]*address
	// heard is the last value sent to every address, with a tag or not, since
	// the bus is reached; lost what was known when it stopped being, for the
	// addresses not heard again.
	heard, lost map[knx.GroupAddress]knx.Payload
	wake        chan struct{} // somebody has something to ask
}

// point is a tag.
type point struct {
	tag int
	ref knx.PointRef
	dt  string // the tag's type: the runtime wants the value again when it changes
	// every is the tag's own rate, at which its value is asked for; 0: it has
	// none, and its value is asked for once.
	every time.Duration
}

// address is a group address that tags read.
type address struct {
	ga     knx.GroupAddress
	points []*point
	every  time.Duration // the shortest of its points', 0 if none has one
	due    time.Time     // when to ask for its value; zero: do not
	until  time.Time     // the end of the wait for an answer; zero: none is awaited
	missed int           // reads without an answer, one after the other
}

func newPoint(t *models.Tag) (*point, error) {
	ref, err := knx.ParsePointRef(t.Code)
	if err != nil {
		return nil, err
	}
	pt := &point{tag: t.ID, ref: ref, dt: t.DataType}
	if t.ScanRateMs != nil {
		pt.every = time.Duration(*t.ScanRateMs) * time.Millisecond
	}
	dt, _ := models.ParseDataType(t.DataType) // the runtime has refused an unknown one
	return pt, ref.DPT.Check(dt)
}

// take changes the tags. A new one whose address was heard has its value at
// once; only the others are asked for.
func (p *protocol) take(cfg *fielddriver.Config) {
	p.mu.Lock()
	defer p.mu.Unlock()
	old, before := p.points, p.read
	p.points, p.read = make(map[int]*point, len(cfg.Tags)), make(map[knx.GroupAddress]*address, len(cfg.Tags))
	for i := range cfg.Tags {
		pt, err := newPoint(&cfg.Tags[i])
		if err != nil {
			cfg.Reject(cfg.Tags[i].ID, err)
			continue
		}
		p.points[pt.tag] = pt
		a := p.read[pt.ref.Status]
		if a == nil {
			a = &address{ga: pt.ref.Status}
			if b := before[a.ga]; b != nil {
				a.due, a.until, a.missed = b.due, b.until, b.missed
			}
			p.read[a.ga] = a
		}
		a.points = append(a.points, pt)
		if pt.every > 0 && (a.every == 0 || pt.every < a.every) {
			a.every = pt.every
		}
		q := old[pt.tag]
		if q != nil && *q == *pt {
			continue
		}
		v, known := p.heard[a.ga]
		switch {
		case known:
			p.report(pt, v, false)
		case q != nil && q.ref.Status != a.ga:
			// The value people see is of another address.
			p.r.Report(fielddriver.Reading{Tag: pt.tag, Err: fielddriver.Fault{Reason: models.ReasonNoData,
				Err: fmt.Errorf("nothing was sent to %s yet", a.ga)}})
		}
		if pt.every > 0 || (!known && p.cfg.ReadOnStart) {
			a.due = time.Now()
		}
	}
	perSecond := 0.0
	for _, a := range p.read {
		if a.every > 0 {
			perSecond += 2 / a.every.Seconds() // the read and its answer
		}
	}
	if perSecond > p.cfg.Telegrams {
		log.Printf("the tags with a reading time of their own ask for %.0f telegrams a second, and telegrams_per_s is %.0f: they are read less often than that",
			perSecond, p.cfg.Telegrams)
	}
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// connected has every address asked for its value.
func (p *protocol) connected(client *knx.Client) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.client = client
	now := time.Now()
	for ga, a := range p.read {
		a.until, a.missed, a.due = time.Time{}, 0, time.Time{}
		_, known := p.heard[ga]
		switch {
		case a.every > 0, !known && p.cfg.ReadOnStart:
			a.due = now
		case !known:
			p.unanswered(a)
		}
	}
}

func (p *protocol) disconnected() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.client = nil
	for ga, v := range p.heard {
		p.lost[ga] = v
	}
	clear(p.heard)
}

// value takes the value of an address: the last one sent to it.
func (p *protocol) value(ga knx.GroupAddress, v knx.Payload) {
	p.heard[ga] = v
	delete(p.lost, ga)
	if a := p.read[ga]; a != nil {
		a.missed, a.until = 0, time.Time{}
		if a.every == 0 {
			a.due = time.Time{} // it has said it: nothing to ask
		}
		for _, pt := range a.points {
			p.report(pt, v, false)
		}
	}
}

// report gives a tag the value of its address. An old one is what the address
// was worth before the bus was lost: it may have changed since.
func (p *protocol) report(pt *point, v knx.Payload, old bool) {
	value, err := pt.ref.DPT.Decode(v)
	r := fielddriver.Reading{Tag: pt.tag, Value: value, Err: fault(err)}
	if old {
		r.Quality, r.Reason = models.QualityUncertain, models.ReasonStale
		r.Message = "the value is from before the bus was lost: nothing was sent to " + pt.ref.Status.String() + " since"
	}
	p.r.Report(r)
}

// ask reads the addresses that are due, one after the other at the pace of the
// client, until the connection is over.
func (p *protocol) ask(ctx context.Context, client *knx.Client) {
	for client.Err() == nil && ctx.Err() == nil {
		ga, wait := p.next()
		if wait > 0 {
			select {
			case <-ctx.Done():
			case <-client.Done():
			case <-p.wake:
			case <-time.After(wait):
			}
			continue
		}
		err := client.Send(ctx, &knx.Telegram{Dst: ga, APCI: knx.APCIRead})
		p.asked(ga, err)
	}
}

// next is the address to ask now, or how long there is none.
func (p *protocol) next() (knx.GroupAddress, time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	wait := time.Minute
	var first *address
	for _, a := range p.read {
		if !a.until.IsZero() {
			if left := a.until.Sub(now); left > 0 {
				wait = min(wait, left)
				continue
			}
			p.unanswered(a)
		}
		if !a.due.IsZero() && (first == nil || a.due.Before(first.due)) {
			first = a
		}
	}
	if first == nil {
		return 0, wait
	}
	if left := first.due.Sub(now); left > 0 {
		return 0, min(wait, left)
	}
	if first.every == 0 {
		first.due = time.Time{}
	} else if first.due = first.due.Add(first.every); first.due.Before(now) {
		first.due = now.Add(first.every)
	}
	first.until = now.Add(time.Minute) // asked shortens it, once the read is out
	return first.ga, 0
}

// asked starts the wait for the answer, if it has not come already.
func (p *protocol) asked(ga knx.GroupAddress, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	a := p.read[ga]
	switch {
	case a == nil || a.until.IsZero():
	case err != nil:
		p.unanswered(a)
	default:
		a.until = time.Now().Add(answerWait)
	}
}

// unanswered takes note of a read without an answer. Most group objects do not
// answer by design (their read flag is off), so it is an error only of the
// tags that ask to be read at a rate, and at the second one.
func (p *protocol) unanswered(a *address) {
	a.until = time.Time{}
	a.missed++
	old, known := p.lost[a.ga]
	for _, pt := range a.points {
		switch {
		case pt.every > 0 && a.missed > 1:
			p.r.Report(fielddriver.Reading{Tag: pt.tag, Err: fielddriver.CommFault(fmt.Errorf(
				"%s did not answer two reads in a row: its device is off, or the read flag of its group object is", a.ga))})
		case pt.every == 0 && known:
			p.report(pt, old, true)
		}
	}
	delete(p.lost, a.ga)
}
