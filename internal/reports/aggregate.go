package reports

import (
	"math"
	"sort"
	"time"
)

// Bucket is a tag's samples in one stretch of time [Start, Start+Width): the
// shape of the historian's continuous aggregates (tag_history_1m, _1h).
type Bucket struct {
	Start time.Time
	Avg   float64
	Min   float64
	Max   float64
	Last  float64
	Count int64
}

// Series is one tag's buckets over a report period, in time order, at one
// width, with the last reading before the period (for counters).
type Series struct {
	Width    time.Duration
	Buckets  []Bucket
	Baseline *float64

	inc []float64 // counter growth in each bucket, computed once
}

// increments works out how much a counter grew in each bucket: the bucket's
// last reading minus the reading before it. The reading before the first
// bucket is the baseline (the last one before the period); without one the
// lowest reading of the first bucket stands in for it. A counter that goes
// down was reset or rolled over, and what it shows after is what it counted
// since: that is the bucket's growth.
func (s *Series) increments() []float64 {
	if s.inc != nil || len(s.Buckets) == 0 {
		return s.inc
	}
	s.inc = make([]float64, len(s.Buckets))
	var prev float64
	if s.Baseline != nil {
		prev = *s.Baseline
	} else {
		prev = s.Buckets[0].Min
	}
	for i, b := range s.Buckets {
		d := b.Last - prev
		if d < 0 {
			d = b.Last
			if d < 0 {
				d = 0
			}
		}
		s.inc[i] = d
		prev = b.Last
	}
	return s.inc
}

// Agg computes an aggregate over the buckets that start inside the given
// intervals (only those of band when band is not empty). ok is false when no
// bucket falls in them: the report shows a dash, not a zero.
func (s *Series) Agg(agg string, intervals []Interval, band string) (float64, bool) {
	if s == nil || len(s.Buckets) == 0 {
		return 0, false
	}
	inc := s.increments()
	var (
		n             int
		count         int64
		sum, integral float64
		minV, maxV    = math.Inf(1), math.Inf(-1)
		last, growth  float64
		hours         = s.Width.Hours()
	)
	for _, iv := range intervals {
		if band != "" && iv.Band != band {
			continue
		}
		// Buckets are sorted: find the first one starting at or after iv.From.
		i := sort.Search(len(s.Buckets), func(k int) bool { return !s.Buckets[k].Start.Before(iv.From) })
		for ; i < len(s.Buckets) && s.Buckets[i].Start.Before(iv.To); i++ {
			b := s.Buckets[i]
			n++
			count += b.Count
			sum += b.Avg * float64(b.Count)
			integral += b.Avg * hours
			if b.Min < minV {
				minV = b.Min
			}
			if b.Max > maxV {
				maxV = b.Max
			}
			last = b.Last
			growth += inc[i]
		}
	}
	if n == 0 {
		return 0, false
	}
	switch agg {
	case AggAvg:
		if count == 0 {
			return 0, false
		}
		return sum / float64(count), true
	case AggMin:
		return minV, true
	case AggMax:
		return maxV, true
	case AggLast:
		return last, true
	case AggSum:
		return sum, true
	case AggCount:
		return float64(count), true
	case AggDelta:
		return growth, true
	case AggIntegral:
		return integral, true
	}
	return 0, false
}

// Resolution is the bucket width a report needs: an hour when every cut
// point (period edges, band edges, chart groups) falls on a whole hour, a
// minute otherwise — a zone half an hour off UTC, a band that starts at
// 07:30. Buckets never straddle a cut point, so a band gets exactly its own
// readings.
func Resolution(cuts []time.Time) time.Duration {
	for _, t := range cuts {
		if t.Unix()%3600 != 0 {
			return time.Minute
		}
	}
	return time.Hour
}
