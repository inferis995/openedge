package history

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// TimeInBand is Windows for many tags at once, when how long each was inside
// its band matters more than to the second: of a tag that has more than rows
// readings over the windows, the averages of the minutes (or of the hours,
// where they fit into the windows) are compared with the band in their place.
func (s *Store) TimeInBand(ctx context.Context, tags []*Tag, windows []Window, in map[int]Band, rows int64) ([][]Bucket, error) {
	out := make([][]Bucket, len(tags))
	edges := make([]int64, 0, 2*len(windows))
	for _, w := range windows {
		if !w.To.After(w.From) {
			return nil, errors.New("the end of a window must be after its start")
		}
		edges = append(edges, w.From.UnixMilli(), w.To.UnixMilli())
	}
	slices.Sort(edges)
	if edges = slices.Compact(edges); len(edges) > MaxIntervals {
		return nil, ErrTooManyIntervals
	}
	if len(edges) == 0 {
		return out, nil
	}
	err := Each(ctx, tags, func(ctx context.Context, i int, t *Tag) error {
		w, err := s.walk(ctx, t, edges, rows, func(w *walker) {
			if band, ok := in[t.ID]; ok {
				w.band = &band
			}
		})
		if err != nil {
			return fmt.Errorf("reading the history of %q: %w", t.Name, err)
		}
		for _, win := range windows {
			first, _ := slices.BinarySearch(edges, win.From.UnixMilli())
			last, _ := slices.BinarySearch(edges, win.To.UnixMilli())
			b := w.buckets[first]
			for k := first + 1; k < last; k++ {
				b.merge(&w.buckets[k])
			}
			out[i] = append(out[i], b)
		}
		return nil
	})
	return out, err
}
