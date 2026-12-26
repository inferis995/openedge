package main

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

// shouldStoreValue decides whether a reading from a plant is written down or
// thrown away. It is the most consequential piece of pure logic in this
// service, and it had no tests at all.
//
// What makes it worth this many: when it is wrong it does not produce an error.
// It produces an ABSENCE — a gap in the historian, which on a chart reads as a
// quiet process rather than as a fault. Nobody goes looking for data that was
// never written.

// fakeCache stands in for the Redis keys the decision depends on.
type fakeCache struct{ values map[string]string }

func (f *fakeCache) Get(key string) (string, error) {
	v, ok := f.values[key]
	if !ok {
		return "", fmt.Errorf("not found")
	}
	return v, nil
}

// historian builds a service whose only live part is the cache.
func historian(t *testing.T, entries map[string]string) *HistorianService {
	t.Helper()
	if entries == nil {
		entries = map[string]string{}
	}
	return &HistorianService{cache: &fakeCache{values: entries}}
}

// previously records a tag's last stored value and quality, as
// storePreviousValue writes them.
func previously(tagID int, value interface{}, quality int) (string, string) {
	b, _ := json.Marshal(PreviousValue{Value: value, Quality: quality})
	return fmt.Sprintf("prev_value:%d", tagID), string(b)
}

func lastStored(tagID int, ago time.Duration) (string, string) {
	return fmt.Sprintf("last_store:%d", tagID),
		fmt.Sprintf("%d", time.Now().Add(-ago).UnixMilli())
}

func tag(deadband float64) *TagInfo {
	return &TagInfo{ID: 42, HistorizeDeadband: deadband}
}

// ---------------------------------------------------------------------------
// The first sample, and quality
// ---------------------------------------------------------------------------

// A tag nobody has heard from has nothing to compare against. Dropping its
// first reading would leave a tag that looks dead until it happens to change.
func TestTheFirstReadingOfATagIsAlwaysKept(t *testing.T) {
	s := historian(t, nil) // nothing cached at all
	if !s.shouldStoreValue(tag(5), 20.0, 0) {
		t.Fatal("the first reading of a tag was thrown away")
	}
}

// A bad reading is kept so a chart shows a gap rather than a straight line
// across a period when nothing was known. The first one: a device that is off
// says so at every poll, and one empty row says as much as a thousand.
// Every other rule is inert here: the value is unchanged, the tag has no
// deadband and its last write was a second ago.
func TestTheFirstBadReadingIsKept(t *testing.T) {
	for _, c := range []struct {
		before, now int
		kept        bool
	}{
		{0, 2, true}, {1, 2, true}, {2, 2, false}, // bad
		{0, 1, true}, {2, 1, true}, {1, 1, false}, // uncertain: a value like any other
	} {
		k, v := previously(42, 20.0, c.before)
		last, lv := lastStored(42, time.Second)
		s := historian(t, map[string]string{k: v, last: lv})
		if got := s.shouldStoreValue(tag(0), 20.0, c.now); got != c.kept {
			t.Errorf("a reading of quality %d after one of quality %d: kept %v, want %v", c.now, c.before, got, c.kept)
		}
	}
	// However long it lasts: the thirty-second floor is for values.
	k, v := previously(42, nil, 2)
	last, lv := lastStored(42, time.Hour)
	if s := historian(t, map[string]string{k: v, last: lv}); s.shouldStoreValue(tag(0), nil, 2) {
		t.Error("an hour into the gap another empty row was written")
	}
}

// The moment a tag recovers is the most interesting sample it will produce all
// day, and it is the one the deadband would discard: the value has not moved,
// only its trustworthiness has.
func TestARecoveryIsKeptEvenWhenTheValueHasNotMoved(t *testing.T) {
	k, v := previously(42, 20.0, 2) // was bad
	last, lv := lastStored(42, time.Second)
	s := historian(t, map[string]string{k: v, last: lv})

	if !s.shouldStoreValue(tag(5), 20.0, 0) { // same value, now good
		t.Fatal("a tag coming back to good quality was thrown away because its value " +
			"had not changed")
	}
}

// ---------------------------------------------------------------------------
// On-change storage, with no deadband configured
// ---------------------------------------------------------------------------

func TestWithNoDeadbandAnUnchangedValueIsDropped(t *testing.T) {
	k, v := previously(42, 20.0, 0)
	last, lv := lastStored(42, time.Second)
	s := historian(t, map[string]string{k: v, last: lv})

	if s.shouldStoreValue(tag(0), 20.0, 0) {
		t.Fatal("an unchanged value was written; report-by-exception does nothing")
	}
}

func TestWithNoDeadbandAChangedValueIsKept(t *testing.T) {
	k, v := previously(42, 20.0, 0)
	last, lv := lastStored(42, time.Second)
	s := historian(t, map[string]string{k: v, last: lv})

	if !s.shouldStoreValue(tag(0), 20.1, 0) {
		t.Fatal("a changed value was thrown away")
	}
}

// ---------------------------------------------------------------------------
// The configured deadband
// ---------------------------------------------------------------------------

func TestAMovementInsideTheDeadbandIsDropped(t *testing.T) {
	k, v := previously(42, 20.0, 0)
	last, lv := lastStored(42, time.Second)
	s := historian(t, map[string]string{k: v, last: lv})

	if s.shouldStoreValue(tag(5), 22.0, 0) {
		t.Fatal("a movement of 2.0 was written despite a deadband of 5.0")
	}
}

func TestAMovementBeyondTheDeadbandIsKept(t *testing.T) {
	k, v := previously(42, 20.0, 0)
	last, lv := lastStored(42, time.Second)
	s := historian(t, map[string]string{k: v, last: lv})

	if !s.shouldStoreValue(tag(5), 26.0, 0) {
		t.Fatal("a movement of 6.0 was dropped despite a deadband of 5.0")
	}
}

// ---------------------------------------------------------------------------
// The thirty-second floor
// ---------------------------------------------------------------------------

// Every historised tag is written at least this often, whatever the deadband
// says. It is deliberate — the code calls it a production fix — and it is
// pinned here because it is also what makes historize_deadband weaker than an
// operator reading that field would expect: a motionless tag still produces
// 2,880 rows a day.
func TestEveryTagIsWrittenAtLeastEveryThirtySeconds(t *testing.T) {
	k, v := previously(42, 20.0, 0)
	last, lv := lastStored(42, 31*time.Second)
	s := historian(t, map[string]string{k: v, last: lv})

	if !s.shouldStoreValue(tag(5), 20.0, 0) {
		t.Error("with a deadband: an unchanged tag was not written after 31 seconds")
	}
	if !s.shouldStoreValue(tag(0), 20.0, 0) {
		t.Error("with no deadband: an unchanged tag was not written after 31 seconds")
	}
}

// And a tag written a moment ago is not written again, or the floor would
// become a ceiling and every sample would be stored.
func TestATagWrittenAMomentAgoIsNotWrittenAgain(t *testing.T) {
	k, v := previously(42, 20.0, 0)
	last, lv := lastStored(42, 2*time.Second)
	s := historian(t, map[string]string{k: v, last: lv})

	if s.shouldStoreValue(tag(5), 20.0, 0) {
		t.Fatal("an unchanged tag written two seconds ago was written again")
	}
}

// A tag with a previous value but no record of when it was last written is in
// an unknown state, and the safe answer is to write: losing a sample is worse
// than writing one too many.
func TestWithNoRecordOfTheLastWriteTheSampleIsKept(t *testing.T) {
	k, v := previously(42, 20.0, 0)
	s := historian(t, map[string]string{k: v}) // no last_store key

	if !s.shouldStoreValue(tag(5), 20.0, 0) {
		t.Fatal("a tag with no record of its last write was skipped")
	}
}

// Cached rubbish must not silently discard a plant's data.
func TestAnUnreadableCacheEntryDoesNotCostASample(t *testing.T) {
	s := historian(t, map[string]string{"prev_value:42": "{not json"})
	if !s.shouldStoreValue(tag(5), 20.0, 0) {
		t.Fatal("a corrupt cache entry caused the reading to be thrown away")
	}
}

// A meter delivers four hours of quarter-hourly readings in one message. They
// arrive within the same second; they were taken fifteen minutes apart. The
// thirty-second floor is measured between the samples, so an unchanged
// reading every quarter of an hour is still written.
func TestABatchOfPastReadingsIsWrittenAtTheirOwnTimes(t *testing.T) {
	base := time.Now().Add(-4 * time.Hour).UnixMilli()
	k, v := previously(42, 20.0, 0)
	last := fmt.Sprintf("last_store:%d", 42)
	s := historian(t, map[string]string{k: v, last: fmt.Sprintf("%d", base)})

	if !s.shouldStoreValueAt(tag(5), 20.0, 0, base+15*60*1000) {
		t.Fatal("an unchanged reading taken 15 minutes after the last one was dropped")
	}
	if s.shouldStoreValueAt(tag(5), 20.0, 0, base+10*1000) {
		t.Error("an unchanged reading 10 seconds after the last one was written")
	}
	// Older than the last one written: history nobody has, kept.
	if !s.shouldStoreValueAt(tag(5), 20.0, 0, base-60*60*1000) {
		t.Error("a reading older than the last one written was dropped")
	}
}
