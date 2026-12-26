package history

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
)

// Window is a stretch of time something is worked out for: a shift, a
// billing period, a production order.
type Window struct{ From, To time.Time }

// Band is a range of values, both ends included.
type Band struct{ Low, High float64 }

// bandRows is how many readings are gone through to measure the time inside a
// band, which a rollup can only guess at.
const bandRows = 1_000_000

// Windows works out what each tag did in each of the windows, which may leave
// gaps between them or overlap: [i][j] is the i-th tag in the j-th window. The
// figures come out of a Bucket with a Function (Average.Of, Increase.Of,
// Integral.Of...), which gives NaN when nothing is known; how long something is
// known is in GoodMs and BadMs, and nothing is known after now.
//
// in, for the tags it names, asks for the time spent inside a band, in
// Bucket.InMs: of a BOOL tag, Band{1, 1} is the time it was on.
func (s *Store) Windows(ctx context.Context, tags []*Tag, windows []Window, in map[int]Band) ([][]Bucket, error) {
	out := make([][]Bucket, len(tags))
	if len(windows) == 0 {
		return out, nil
	}
	bounds := make([]int64, 0, 2*len(windows))
	for _, w := range windows {
		if w.To.UnixMilli() <= w.From.UnixMilli() {
			return nil, errors.New("the end of a window must be after its start")
		}
		bounds = append(bounds, w.From.UnixMilli(), w.To.UnixMilli())
	}
	slices.Sort(bounds)
	bounds = slices.Compact(bounds)
	if len(bounds) > MaxIntervals {
		return nil, ErrTooManyIntervals
	}
	err := Each(ctx, tags, func(ctx context.Context, i int, t *Tag) error {
		budget := int64(calculationRows)
		band, measured := in[t.ID]
		if measured {
			budget = bandRows
		}
		w, err := s.walk(ctx, t, bounds, budget, func(w *walker) {
			if measured {
				w.band = &band
			}
		})
		if err != nil {
			return fmt.Errorf("reading the history of %q: %w", t.Name, err)
		}
		out[i] = make([]Bucket, len(windows))
		for j, win := range windows {
			first, _ := slices.BinarySearch(bounds, win.From.UnixMilli())
			last, _ := slices.BinarySearch(bounds, win.To.UnixMilli())
			b := w.buckets[first]
			for k := first + 1; k < last; k++ {
				b.merge(&w.buckets[k])
			}
			out[i][j] = b
		}
		return nil
	})
	return out, err
}

// inside is the part of a stretch of time, 0 to 1, in which a value going
// straight from p to q is in the band.
func (b *Band) inside(p, q float64) float64 {
	if p == q {
		if p >= b.Low && p <= b.High {
			return 1
		}
		return 0
	}
	lo, hi := (b.Low-p)/(q-p), (b.High-p)/(q-p)
	if lo > hi {
		lo, hi = hi, lo
	}
	return max(0, min(hi, 1)-max(lo, 0))
}
