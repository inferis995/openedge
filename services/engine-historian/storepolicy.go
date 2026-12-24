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
// returns the rows to store: none, one, or two when the one before it has to
// go in as well. now is when it arrived, on this service's clock, and longest
// the installation's longest interval between two rows.
func (b *baselines) offer(t *TagInfo, cache valueCache, r reading, now time.Time, longest time.Duration) []historyRow {
	b.get(t.ID, cache) // in memory from here on, when Redis answers
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.offerLocked(t, r, now, longest)
}

func (b *baselines) offerLocked(t *TagInfo, r reading, now time.Time, longest time.Duration) []historyRow {
	last := b.m[t.ID]
	last.heard = now.UnixMilli()
	if r.quality == bad && last.known && last.quality != bad && r.at == last.newest() {
		// Bad with the time of the last good reading: a source that repeats
		// the value it had, to say it has no other. It was good then, and is
		// known not to be from now.
		last.lateAt, last.lateBad = r.at, true
		r.at = max(now.UnixMilli(), r.at+1)
	}

	if last.known && r.at <= last.at {
		return b.lateLocked(t.ID, &last, r)
	}

	store, before := t.wants(&last, r, longest)
	if !store {
		if r.quality == bad {
			// Known to be bad already. It is the source that says so now: a
			// link that comes back does not bring the old value with it.
			last.ended, last.held, last.waiting, last.due = "", nil, nil, 0
			b.setLocked(t.ID, &last)
			b.storedLocked(t.ID, &last)
			return nil
		}
		b.waitLocked(t, &last, r, now)
		return nil
	}
	w := last.waiting
	var rows []historyRow
	if before && w != nil && w.at < r.at {
		rows = append(rows, w.row(t.ID))
	}
	rows = append(rows, b.storeLocked(t.ID, &last, r))
	if w != nil && w.at > r.at {
		// It came out of order, and the newer one was left out for being
		// like the last stored: it may not be like this one.
		rows = append(rows, b.offerLocked(t, *w, now, longest)...)
	}
	return rows
}

// lateLocked takes a reading that is not newer than the last one stored.
func (b *baselines) lateLocked(tagID int, last *baseline, r reading) []historyRow {
	if r.at == last.at {
		// The same instant: the same reading again, or a correction of it.
		if last.value == r.value && last.quality == r.quality {
			b.setLocked(tagID, last)
			return nil
		}
		row := b.storeLocked(tagID, last, r)
		row.replace = true
		return []historyRow{row}
	}
	// From before the last one stored (a device that sends its log, a link that
	// was down): history nobody has. It is stored whatever the value, the state
	// being about a later moment; if it is there already, it is left as it is or
	// corrected. Of a bad period, one row here too.
	again := r.quality == bad && last.lateBad && r.at >= last.lateAt
	last.lateAt, last.lateBad = r.at, r.quality == bad
	b.setLocked(tagID, last)
	if again {
		return nil
	}
	row := r.row(tagID)
	row.replace = r.quality != bad
	return []historyRow{row}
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
		return elapsed >= least, false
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

// waitLocked remembers a reading that was not stored: as the one before the
// next, and, when it was left out only because it came too soon, to be stored
// if it turns out to be the last (due). Without that a tag that goes to 80
// half a second after a row, and is then silent for eight hours, would be 40
// for eight hours.
func (b *baselines) waitLocked(t *TagInfo, last *baseline, r reading, now time.Time) {
	if last.waiting != nil && r.at < last.waiting.at {
		return
	}
	last.waiting, last.due = &r, 0
	sampled := t.Mode == models.HistorizeAll || t.Mode == models.HistorizeInterval
	if last.value != r.value && (sampled || moved(last.value, r.value, t.HistorizeDeadband)) {
		last.due = now.UnixMilli() + int64(t.MinIntervalMs)
	}
	b.setLocked(t.ID, last)
}

// storeLocked makes a reading the tag's last one stored, and its row.
func (b *baselines) storeLocked(tagID int, last *baseline, r reading) historyRow {
	next := baseline{value: r.value, quality: r.quality, at: r.at, known: true, heard: last.heard, lateAt: last.lateAt, lateBad: last.lateBad}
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
// none (every one that waits, for all).
func (b *baselines) due(now time.Time, all bool) []historyRow {
	b.mu.Lock()
	defer b.mu.Unlock()
	var rows []historyRow
	for id := range b.pending {
		last := b.m[id]
		if last.due != 0 && !all && last.due > now.UnixMilli() {
			continue
		}
		if last.due != 0 {
			rows = append(rows, b.storeLocked(id, &last, *last.waiting))
		}
		delete(b.pending, id)
	}
	return rows
}

// end says a tag's value is not known from a moment on, because its gateway's
// link was lost or its history was switched off. Nothing for a tag that has
// none, or whose value was not known already.
func (b *baselines) end(tagID int, cache valueCache, at time.Time, why string) []historyRow {
	b.get(tagID, cache)
	b.mu.Lock()
	defer b.mu.Unlock()
	last := b.m[tagID]
	ms := at.UnixMilli()
	if !last.known || last.quality == bad && !last.suspect {
		if last.known && why == sourceOff && last.ended != sourceOff {
			last.ended, last.held = sourceOff, nil
			b.setLocked(tagID, &last)
			b.storedLocked(tagID, &last)
		}
		return nil
	}
	mark := reading{at: ms, quality: bad, source: why}
	if last.heard > ms && last.at > ms {
		// Read since (the event waited for the database, and the link is
		// back): there was a gap, and it is over.
		return []historyRow{mark.row(tagID)}
	}
	var rows []historyRow
	if w := last.waiting; w != nil && w.at > last.at {
		rows = append(rows, w.row(tagID))
		last.value, last.quality, last.at = w.value, w.quality, w.at
	}
	// A device's clock may be a little ahead of this one.
	mark.at = max(ms, last.at+1)
	next := baseline{quality: bad, at: mark.at, known: true, heard: last.heard, lateAt: last.lateAt, lateBad: last.lateBad, ended: why}
	if why == sourceOffline {
		next.held = last.value
	}
	b.setLocked(tagID, &next)
	return append(rows, b.rowLocked(tagID, &next, mark))
}

// resume takes up again, from a moment on, the value a tag had when its
// gateway's link was lost, if nothing was read since: a tag that is read
// every eight hours would otherwise have no value for hours after an
// interruption of ten seconds. It is marked uncertain, for nobody read it
// again; the next reading is stored whatever it says.
func (b *baselines) resume(tagID int, cache valueCache, at time.Time) []historyRow {
	b.get(tagID, cache)
	b.mu.Lock()
	defer b.mu.Unlock()
	last := b.m[tagID]
	if last.quality != bad || last.ended != sourceOffline || last.held == nil {
		return nil
	}
	return []historyRow{b.storeLocked(tagID, &last, reading{at: max(at.UnixMilli(), last.at+1), value: last.held, quality: uncertain, source: sourceHeld})}
}

// begin stores the value a tag has at the moment its history is switched on:
// it may be hours before the next one. held is its live value.
func (b *baselines) begin(tagID int, cache valueCache, held reading, now time.Time) []historyRow {
	b.get(tagID, cache)
	b.mu.Lock()
	defer b.mu.Unlock()
	last := b.m[tagID]
	if last.known && last.ended != sourceOff || held.quality == bad {
		return nil
	}
	if last.known && held.at <= last.at {
		held.at, held.source = max(now.UnixMilli(), last.at+1), sourceHeld
	}
	return []historyRow{b.storeLocked(tagID, &last, held)}
}
