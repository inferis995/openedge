package main

import (
	"database/sql"
	"encoding/json"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Which readings go into the history. Every one that arrives comes through
// offer; docs/modules/HISTORIAN.md says the same for who uses the product.
//
// What the history needs is not every reading but enough of them to say what
// the value was at any instant: a value holds until the next one (or goes to
// it in a straight line, for a measured quantity), and ends where a bad one
// says it is no longer known. So a tag that sends one message every eight
// hours has its three rows a day, and nothing here may invent, drop or date
// one of them otherwise.

// Why a period without values began, and what a row is when it is not a
// reading: tag_history.source.
const (
	sourceOffline = "offline" // the gateway's link was lost
	sourceOff     = "off"     // the tag's history was switched off
	sourceManual  = "manual"  // a person put it in the place of the device's
	sourceHeld    = "held"    // the value from before, taken up again without having been read again
)

// Quality, as the drivers send it.
const (
	good      = 0
	uncertain = 1
	bad       = 2
)

// maxNumber: nothing measured is larger (a REAL stops at 3.4e38), and the
// square of a larger one, which the rollups add up, is not a number any more:
// one such reading stopped the rollups of every organization.
const maxNumber = 1e100

// maxText is how much of a STRING tag's value is kept.
const maxText = 1000

// reading is one value of a tag as the history knows it: a float64, a string
// for a STRING tag, nil when it is bad.
type reading struct {
	at      int64 // epoch ms
	value   interface{}
	quality int
	source  string
}

func (r reading) row(tagID int) historyRow {
	h := historyRow{at: time.UnixMilli(r.at), tagID: tagID, quality: r.quality, source: r.source}
	switch v := r.value.(type) {
	case float64:
		h.value = sql.NullFloat64{Float64: v, Valid: true}
	case string:
		h.text = sql.NullString{String: v, Valid: true}
	}
	return h
}

// usable is what of a value the history can keep. What it cannot (nothing,
// text where a number is expected, NaN, a number no instrument gives) is a
// bad reading, whatever quality came with it: there is no value, and the last
// one is not the value any more.
func usable(v interface{}, quality int, dataType string) (interface{}, int) {
	switch {
	case quality >= bad:
		return nil, bad
	case quality < good:
		quality = good
	}
	if dataType == "STRING" {
		if s, ok := textOf(v); ok {
			return s, quality
		}
		return nil, bad
	}
	f, ok := historianFloat(v)
	if s, isText := v.(string); isText && !ok && dataType != "REAL" {
		f, ok = truthOf(s)
	}
	if !ok || math.Abs(f) > maxNumber {
		return nil, bad
	}
	return f, quality
}

// truthOf reads the words devices and gateways send for a boolean.
func truthOf(s string) (float64, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true", "on", "yes":
		return 1, true
	case "false", "off", "no":
		return 0, true
	}
	return 0, false
}

func textOf(v interface{}) (string, bool) {
	var s string
	switch t := v.(type) {
	case nil:
		return "", false
	case string:
		s = t
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return "", false
		}
		s = string(b)
	}
	// PostgreSQL takes neither of these in a text.
	s = strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "")
	if utf8.RuneCountInString(s) > maxText {
		s = string([]rune(s)[:maxText])
	}
	return s, true
}

// moved reports a change worth storing: any without a deadband, one as large
// as the deadband with it.
func moved(from, to interface{}, deadband float64) bool {
	a, isNumber := from.(float64)
	b, both := to.(float64)
	if isNumber && both && deadband > 0 {
		return math.Abs(b-a) >= deadband
	}
	return from != to
}

// offer decides on a reading that has just arrived, moves the tag's state and
// returns the rows to store: none, one, or more when others have to go in as
// well. now is when it arrived, on this service's clock, and longest the
// installation's longest interval between two rows.
func (b *baselines) offer(t *TagInfo, cache valueCache, r reading, now time.Time, longest time.Duration) []historyRow {
	b.get(t.ID, cache) // in memory from here on, when Redis answers
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.offerLocked(t, r, now, longest)
}

func (b *baselines) offerLocked(t *TagInfo, r reading, now time.Time, longest time.Duration) []historyRow {
	last := b.m[t.ID]
	if r.quality == bad && last.known && last.quality != bad && r.at == last.newest() {
		// Bad with the time of the last good reading: a source that repeats
		// the value it had, to say it has no other. It was good then, and is
		// known not to be from now.
		last.late = lateRow{at: r.at, bad: true}
		r.at = max(now.UnixMilli(), r.at+1)
	}

	if last.known && r.at <= last.at {
		return b.lateLocked(t, &last, r, now, longest)
	}

	store, before := t.wants(&last, r, longest)
	if !store {
		b.waitLocked(t, &last, r, now)
		return nil
	}
	// What was read after it and left out, for being like the last stored: it
	// may not be like this one, that came out of order.
	left := last.left(r.at)
	var rows []historyRow
	if before {
		if p := t.before(&last, r); p != nil {
			rows = append(rows, p.row(t.ID))
			last.at = p.at
		}
	}
	rows = append(rows, b.storeLocked(t.ID, &last, r))
	return append(rows, b.againLocked(t, left, now, longest)...)
}

// againLocked decides again on readings that were left out.
func (b *baselines) againLocked(t *TagInfo, left []reading, now time.Time, longest time.Duration) []historyRow {
	var rows []historyRow
	for _, r := range left {
		if r.at > b.m[t.ID].at {
			rows = append(rows, b.offerLocked(t, r, now, longest)...)
		}
	}
	return rows
}

// lateLocked takes a reading that is not newer than the last one stored.
func (b *baselines) lateLocked(t *TagInfo, last *baseline, r reading, now time.Time, longest time.Duration) []historyRow {
	if r.at == last.at && (last.ended == "" || r.quality == bad) {
		// The same instant: the same reading again, or a correction of it. The
		// same value with a worse quality corrects nothing: it is what the
		// platform itself says of the last value while its gateway is away.
		if last.value == r.value && r.quality >= last.quality {
			return nil
		}
		return b.correctLocked(t, last, r, now, longest)
	}
	// From before the last one stored (a device that sends its log, a link that
	// was down): history nobody has. It is stored whatever the value, the state
	// being about a later moment; if it is there already, it is left as it is or
	// corrected. Of a bad period, one row here too.
	again := r.quality == bad && last.late.covers(r.at)
	last.tookLate(r, again)
	fix := last.catchUp(r)
	b.changedLocked(t.ID, last)
	var rows []historyRow
	if !again {
		row := r.row(t.ID)
		row.replace = r.quality != bad
		rows = append(rows, row)
	}
	switch {
	case fix == nil:
	case fix.at == last.at:
		rows = append(rows, b.correctLocked(t, last, *fix, now, longest)...)
	default:
		row := fix.row(t.ID)
		row.replace = true
		rows = append(rows, row)
	}
	return rows
}

// correctLocked replaces the last row stored.
func (b *baselines) correctLocked(t *TagInfo, last *baseline, r reading, now time.Time, longest time.Duration) []historyRow {
	left := last.left(r.at)
	row := b.storeLocked(t.ID, last, r)
	row.replace = true
	return append([]historyRow{row}, b.againLocked(t, left, now, longest)...)
}

// catchUp is for the readings a gateway took while its link was lost, that
// come when it is back. The value to take up again is the last of them and not
// the one from before; when it has been taken up already, that row is
// corrected (the reading returned). Otherwise a meter that went from 100 to 130
// in an hour without a link was at 130, at 100 and at 130 again: thirty units
// more, consumed by nobody.
func (l *baseline) catchUp(r reading) *reading {
	if l.ended == sourceOffline && r.at > l.heldAt {
		l.held, l.heldAt = r.value, r.at
	}
	if l.resumedAt == 0 || r.at <= l.resumedFrom || r.at >= l.resumedAt {
		return nil
	}
	l.resumedFrom = r.at
	fix := reading{at: l.resumedAt, value: r.value, quality: max(r.quality, uncertain), source: sourceHeld}
	if l.at == l.resumedAt && l.value == fix.value && l.quality == fix.quality {
		return nil
	}
	return &fix
}

// wants says whether a reading newer than the last one stored goes in, and
// whether the one received just before it does too.
//
// The one before matters where the line is straight: a level that stays at 40
// for an hour (nothing stored) and jumps to 80 would be drawn climbing for an
// hour. PI calls it the previous value of an exception report.
func (t *TagInfo) wants(last *baseline, r reading, longest time.Duration) (store, before bool) {
	switch {
	case !last.known || last.suspect:
		// Never stored, or by a process that did not stop cleanly: what it
		// stored last is not known for sure.
		return true, false
	case r.quality == bad:
		// One row for a whole bad period, however many readings repeat it.
		return last.quality != bad, t.Linear || last.due != 0
	case last.quality != r.quality:
		return true, t.Linear || last.due != 0
	}
	elapsed := r.at - last.at
	least := int64(t.MinIntervalMs)
	switch t.Mode {
	case models.HistorizeAll:
		return elapsed >= least, t.Linear && last.due == 0 && t.jumps(last, r)
	case models.HistorizeInterval:
		// The first of each interval of the clock, so that a reading that is
		// a little early does not push the next one a whole interval away.
		return least <= 0 || r.at/least != last.at/least, false
	}
	if moved(last.value, r.value, t.HistorizeDeadband) {
		return elapsed >= least, t.Linear && last.due == 0
	}
	if t.MaxIntervalS >= 0 {
		longest = time.Duration(t.MaxIntervalS) * time.Second
	}
	return longest > 0 && elapsed >= max(longest.Milliseconds(), least), false
}

// silence is after how long a source that sends only changes has said, by
// saying nothing, that there were none: well more than the time between two of
// its readings.
const silence = 10 * time.Second

// before is what to store ahead of a reading, nil for nothing: the one
// received just before it, or, from a source that sends only what changes, the
// value it had until the reading before this one, which it did not send.
func (t *TagInfo) before(last *baseline, r reading) *reading {
	p := last.waiting
	if p != nil && (p.quality == bad || p.at >= r.at) {
		p = nil
	}
	if last.due != 0 || r.quality == bad || !t.quietUntil(last, r) || p == nil && !t.jumps(last, r) {
		return p
	}
	held := reading{at: r.at - max(t.ScanMs, 1), value: last.value, quality: last.quality, source: sourceHeld}
	if p != nil {
		held.value, held.quality = p.value, p.quality
	}
	return &held
}

// quietUntil: the source said nothing for long before this reading, and with
// that that its value was the same.
func (t *TagInfo) quietUntil(last *baseline, r reading) bool {
	return t.Linear && t.ByException && last.live && last.quality != bad &&
		r.at-last.newest() > max(silence.Milliseconds(), 10*t.ScanMs)
}

// jumps: too far from the last value to have gone there slowly. A source that
// sends only changes sends a slow one step by step, each as large as what it
// takes for a change.
func (t *TagInfo) jumps(last *baseline, r reading) bool {
	a, isNumber := last.value.(float64)
	b, both := r.value.(float64)
	step := t.PublishDeadband
	if step == 0 {
		step = t.SourceBand / 100 * math.Abs(a)
	}
	return isNumber && both && t.quietUntil(last, r) && math.Abs(b-a) > 2*max(t.HistorizeDeadband, step)
}

// waitLocked remembers a reading that was not stored: as the one before the
// next, and, when it was left out only because it came too soon, to be stored
// if it turns out to be the last (due). Without that a tag that goes to 80
// half a second after a row, and is then silent for eight hours, would be 40
// for eight hours. The first one left out is remembered too: a late reading
// may come from before it.
func (b *baselines) waitLocked(t *TagInfo, last *baseline, r reading, now time.Time) {
	last.live, last.linear = true, t.Linear
	if last.first == nil || r.at < last.first.at {
		last.first = &r
	}
	if last.waiting != nil && r.at < last.waiting.at {
		b.setLocked(t.ID, last)
		return
	}
	last.waiting, last.due = &r, 0
	if r.quality == bad {
		// Known to be bad already. It is the source that says so now: a link
		// that comes back does not bring the old value with it.
		if last.ended != "" {
			last.ended, last.held = "", nil
			b.changedLocked(t.ID, last)
			return
		}
		b.setLocked(t.ID, last)
		return
	}
	sampled := t.Mode == models.HistorizeAll || t.Mode == models.HistorizeInterval
	if last.value != r.value && (sampled || moved(last.value, r.value, t.HistorizeDeadband)) {
		last.due = now.UnixMilli() + int64(t.MinIntervalMs)
	}
	b.setLocked(t.ID, last)
}

// storeLocked makes a reading the tag's last one stored, and its row.
func (b *baselines) storeLocked(tagID int, last *baseline, r reading) historyRow {
	next := baseline{known: true, live: true, linear: last.linear, value: r.value, quality: r.quality, at: r.at,
		late: last.late, hole: last.hole.after(last.at, r.at), resumedAt: last.resumedAt, resumedFrom: last.resumedFrom}
	if r.quality != bad {
		next.late.good(r.at)
	}
	if r.at == next.resumedAt && r.source != sourceHeld {
		next.resumedAt = 0 // read at that very moment: nothing was taken up
	}
	b.setLocked(tagID, &next)
	return b.rowLocked(tagID, &next, r)
}

// rowLocked is a reading's row, that tells Redis of the state it leaves once
// it is safe.
func (b *baselines) rowLocked(tagID int, state *baseline, r reading) historyRow {
	row := r.row(tagID)
	row.done = func(err error) {
		if err == nil {
			b.stored(tagID, state)
		}
	}
	return row
}

// due returns the rows of the readings that waited for a newer one and had
// none.
func (b *baselines) due(now time.Time) []historyRow {
	b.mu.Lock()
	defer b.mu.Unlock()
	var rows []historyRow
	for id := range b.pending {
		last := b.m[id]
		if last.due != 0 && last.due > now.UnixMilli() {
			continue
		}
		if last.due != 0 {
			rows = append(rows, b.storeLocked(id, &last, *last.waiting))
		}
		delete(b.pending, id)
	}
	return rows
}

// all returns the rows of the readings that a stop would lose: those that
// wait, and the last one of a value that has been steady for long where the
// line is straight. The next process may begin with a jump.
func (b *baselines) all() []historyRow {
	b.mu.Lock()
	defer b.mu.Unlock()
	var rows []historyRow
	for id := range b.m {
		last := b.m[id]
		w := last.waiting
		if w == nil || last.due == 0 && (!last.linear || w.quality == bad || w.at-last.at <= models.DefaultHistorizeMaxIntervalS*1000) {
			continue
		}
		rows = append(rows, b.storeLocked(id, &last, *w))
	}
	return rows
}

// end says a tag's value is not known from a moment on, because its gateway's
// link was lost or its history was switched off. Nothing for a tag that has
// none, or whose value was not known already.
func (b *baselines) end(t *TagInfo, cache valueCache, at time.Time, why string, longest time.Duration) []historyRow {
	b.get(t.ID, cache)
	b.mu.Lock()
	defer b.mu.Unlock()
	last := b.m[t.ID]
	if !last.known {
		return nil
	}
	if last.quality == bad && (!last.suspect || last.ended == sourceOff) {
		if why == sourceOff && last.ended != sourceOff {
			last.ended, last.held = sourceOff, nil
			b.changedLocked(t.ID, &last)
		}
		return nil
	}
	ms := at.UnixMilli()
	mark := reading{at: ms, quality: bad, source: why}
	if last.quality != bad && b.heard[t.ID].at > ms {
		// Read since, for this event had to wait: there was a gap, and it is
		// over.
		if last.at > ms {
			return []historyRow{mark.row(t.ID)}
		}
		if since := last.left(ms); len(since) > 0 && since[0].at > last.at+1 {
			mark.at = max(ms, last.at+1)
			b.setLocked(t.ID, &baseline{known: true, live: true, quality: bad, at: mark.at, late: last.late, hole: last.hole})
			return append([]historyRow{mark.row(t.ID)}, b.againLocked(t, since, at, longest)...)
		}
	}
	next := baseline{known: true, live: true, quality: bad, ended: why, late: last.late, hole: last.hole, resumedAt: last.resumedAt, resumedFrom: last.resumedFrom}
	var rows []historyRow
	if w := last.waiting; w != nil && w.quality != bad {
		rows = append(rows, w.row(t.ID))
		last.value, last.quality, last.at = w.value, w.quality, w.at
	}
	// A device's clock may be a little ahead of this one.
	mark.at = max(ms, last.at+1)
	next.at = mark.at
	switch {
	case why != sourceOffline:
	case last.quality == bad: // and doubted: the row may be missing, not the value it had
		if last.ended == sourceOffline {
			next.held, next.heldAt = last.held, last.heldAt
		}
	default:
		next.held, next.heldAt = last.value, last.at
		if last.at == last.resumedAt {
			next.heldAt = last.resumedFrom
		}
	}
	b.setLocked(t.ID, &next)
	return append(rows, b.rowLocked(t.ID, &next, mark))
}

// resume takes up again, from a moment on, the value a tag had when its
// gateway's link was lost, if nothing was read since: a tag that is read
// every eight hours would otherwise have no value for hours after an
// interruption of ten seconds. It is marked uncertain, for nobody read it
// again; the next reading is stored whatever it says.
func (b *baselines) resume(t *TagInfo, cache valueCache, at time.Time) []historyRow {
	b.get(t.ID, cache)
	b.mu.Lock()
	defer b.mu.Unlock()
	last := b.m[t.ID]
	if last.quality != bad || last.ended != sourceOffline || last.held == nil || last.suspect {
		return nil
	}
	r := reading{at: max(at.UnixMilli(), last.at+1), value: last.held, quality: uncertain, source: sourceHeld}
	last.resumedAt, last.resumedFrom = r.at, last.heldAt
	return []historyRow{b.storeLocked(t.ID, &last, r)}
}

// begin stores the value a tag has at the moment its history is switched on:
// it may be hours before the next one. held is its live value.
func (b *baselines) begin(t *TagInfo, cache valueCache, held reading, now time.Time) []historyRow {
	b.get(t.ID, cache)
	b.mu.Lock()
	defer b.mu.Unlock()
	last := b.m[t.ID]
	if last.known && last.ended != sourceOff || held.quality == bad {
		return nil
	}
	if last.known && held.at <= last.at {
		held.at, held.source = max(now.UnixMilli(), last.at+1), sourceHeld
	}
	return []historyRow{b.storeLocked(t.ID, &last, held)}
}

// known says what is known of a value the broker had kept, that comes again
// without a time that can be used: when it was read, if it is the last one
// (own), or that it is not the value any more (gone). Neither: it is news.
func (b *baselines) known(t *TagInfo, cache valueCache, value interface{}) (at int64, own, gone bool) {
	last := b.get(t.ID, cache)
	switch {
	case !last.known || value == nil:
		return 0, false, false
	case last.waiting != nil && last.waiting.value == value:
		return last.waiting.at, true, false
	case last.quality == bad:
		return 0, false, last.ended == sourceOffline && last.held == value
	case last.value != value:
		return 0, false, false
	case last.at == last.resumedAt:
		return last.resumedFrom, true, false
	}
	return last.at, true, false
}
