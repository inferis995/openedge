package history

import (
	"context"
	"testing"
	"time"
)

// The same answer from the rollup and from the readings: whole hours with bad
// readings at their ends, a text, a period that begins and ends within an hour.
func TestRecorded(t *testing.T) {
	f := testStore(t)
	d := testNow.Add(-72 * time.Hour).Truncate(24 * time.Hour)
	at := func(h, m int) time.Time { return d.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute) }
	for m := 10; m < 300; m += 10 { // 0:10 to 4:50
		f.h.Put(1, at(0, m), 5)
	}
	f.h.Bad(1, at(1, 1))
	f.h.Bad(1, at(3, 59))
	f.h.Bad(2, at(2, 0))
	f.h.Put(6, at(2, 5), 1)
	for _, h := range []int{0, 2, 9} {
		f.h.Exec(`INSERT INTO tag_history (time, tag_id, text_value) VALUES ($1, 5, 'BLUE')`, at(h, 30))
	}
	f.h.Refresh()

	is := func(name string, start, end time.Time, want map[int]Recorded) {
		t.Helper()
		got, err := f.Recorded(context.Background(), []int{1, 2, 3, 5, 99}, start, end)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(want) {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
		for id, w := range want {
			if g := got[id]; g.Count != w.Count || !g.First.Equal(w.First) || !g.Last.Equal(w.Last) {
				t.Errorf("%s, tag %d: %+v, want %+v", name, id, g, w)
			}
		}
	}
	is("a day", at(0, 0), at(24, 0), map[int]Recorded{1: {29, at(0, 10), at(4, 50)}, 5: {3, at(0, 30), at(9, 30)}})
	is("whole hours", at(1, 0), at(4, 0), map[int]Recorded{1: {18, at(1, 0), at(3, 50)}, 5: {1, at(2, 30), at(2, 30)}})
	is("from within an hour to within another", at(1, 1), at(4, 15), map[int]Recorded{1: {19, at(1, 10), at(4, 10)}, 5: {1, at(2, 30), at(2, 30)}})
	is("minutes", at(2, 5), at(2, 25), map[int]Recorded{1: {2, at(2, 10), at(2, 20)}})
	is("nothing", at(6, 0), at(8, 0), nil)
	is("backwards", at(6, 0), at(5, 0), nil)

	if !f.h.Timescale {
		return
	}
	// The readings are gone, what the rollup counted of them is not. The text
	// is.
	f.h.Exec(`DELETE FROM tag_history`)
	is("past the readings", at(0, 0), at(24, 0), map[int]Recorded{1: {29, at(0, 10), at(4, 50)}})
}
