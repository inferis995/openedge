package energy

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history"
)

// Readings that arrive late: a gateway that was cut off sends what it kept, a
// file of a meter's readings is imported. The days they fall in, and those a
// counter's straight line to them crosses, are computed again.
//
// The history does not say when a reading was written, so the job remembers
// how many readings each day held and what they added up to (history.DayMark),
// and looks again every hour. What came while the server was off it cannot
// know: the first time it computes all the last LateDays.

// seenHistory is an organization's history as it was when its days were
// computed.
type seenHistory struct {
	at    time.Time
	marks map[int]map[time.Time]history.DayMark
}

// late computes again the days before yesterday that late readings changed.
func (s *Service) late(ctx context.Context, org int, oc *orgContext, yesterday string) error {
	before := s.seen[org]
	if s.LateDays <= 0 || before != nil && s.now().Sub(before.at) < s.LateEvery {
		return nil
	}
	loc := oc.zones.of(0)
	since := s.now().AddDate(0, 0, -s.LateDays)
	kept, err := s.Aggregator.readingsSince(ctx)
	if err != nil {
		return err
	}
	since = later(since, kept)
	marks, err := s.dayMarks(ctx, org, oc, since)
	if err != nil {
		return err
	}
	first := since.In(loc).AddDate(0, 0, 1).Format("2006-01-02") // whole days only
	spans := []Period{{From: first, To: yesterday}}
	if before != nil {
		spans = changedDays(before.marks, marks, first, yesterday)
	}
	for _, p := range spans {
		if p.To <= p.From {
			continue
		}
		days := p.Days()
		if _, err := s.Aggregator.Compute(ctx, org, days[0], days[len(days)-1]); err != nil {
			return err
		}
		if err := s.recordPeaks(ctx, org, oc, p); err != nil {
			return err
		}
	}
	s.seen[org] = &seenHistory{at: s.now(), marks: marks}
	return nil
}

func (s *Service) dayMarks(ctx context.Context, org int, oc *orgContext, since time.Time) (map[int]map[time.Time]history.DayMark, error) {
	var ids []int
	for i := range oc.meters {
		ids = append(ids, *oc.meters[i].TagID)
		if p := oc.meters[i].PowerTagID; p != nil {
			ids = append(ids, *p)
		}
	}
	vars, err := s.Store.ListVariables(ctx, org)
	if err != nil {
		return nil, err
	}
	for i := range vars {
		if vars[i].Source != VarManual && vars[i].TagID != nil {
			ids = append(ids, *vars[i].TagID)
		}
	}
	marks, err := s.Aggregator.hist.DayMarks(ctx, uniq(ids), since)
	if err != nil {
		return nil, err
	}
	out := map[int]map[time.Time]history.DayMark{}
	for id, days := range marks {
		out[id] = map[time.Time]history.DayMark{}
		for _, d := range days {
			out[id][d.Day] = d
		}
	}
	return out, nil
}

// changedDays are the days [from, to) that have to be computed again, given
// the marks they were computed with and those there are now. A new reading
// moves the straight line that reached over it: from the day of the reading
// before it to the day of the one after. The marks are of UTC days, and a
// plant's day has hours of two of them.
func changedDays(was, is map[int]map[time.Time]history.DayMark, from, to string) []Period {
	first, _ := time.Parse("2006-01-02", from)
	again := map[string]bool{}
	for id, days := range is {
		dates := make([]time.Time, 0, len(days))
		for d := range days {
			dates = append(dates, d)
		}
		slices.SortFunc(dates, time.Time.Compare)
		for i, d := range dates {
			if sameMark(was[id][d], days[d]) {
				continue
			}
			lo, hi := first, d
			if i > 0 {
				lo = dates[i-1]
			}
			if i+1 < len(dates) {
				hi = dates[i+1]
			}
			for x := lo.AddDate(0, 0, -1); !x.After(hi.AddDate(0, 0, 1)); x = x.AddDate(0, 0, 1) {
				again[x.Format("2006-01-02")] = true
			}
		}
	}
	var out []Period
	for _, d := range (Period{From: from, To: to}).Days() {
		if !again[d] {
			continue
		}
		t, _ := time.Parse("2006-01-02", d)
		next := t.AddDate(0, 0, 1).Format("2006-01-02")
		if n := len(out); n > 0 && out[n-1].To == d {
			out[n-1].To = next
		} else {
			out = append(out, Period{From: d, To: next})
		}
	}
	return out
}

// sameMark compares two marks; a sum of many readings is not always added up
// in the same order.
func sameMark(a, b history.DayMark) bool {
	return a.Readings == b.Readings && math.Abs(a.Sum-b.Sum) <= 1e-9*max(math.Abs(a.Sum), 1)
}

// recordPeaks works out again the quarter hours of some days, of the meters
// the peak forecast watches.
func (s *Service) recordPeaks(ctx context.Context, org int, oc *orgContext, p Period) error {
	if !oc.settings.PeakEnabled {
		return nil
	}
	pms, err := s.peakMeters(ctx, org)
	if err != nil {
		return err
	}
	for i := range pms {
		loc := oc.zones.of(pms[i].SiteID)
		from, _, err1 := DayBounds(p.From, loc)
		to, _, err2 := DayBounds(p.To, loc)
		if err1 != nil || err2 != nil {
			continue
		}
		if _, err := s.recordQuarters(ctx, org, &pms[i], from, to, nil); err != nil {
			return err
		}
	}
	return nil
}
