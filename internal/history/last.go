package history

import (
	"context"
	"time"
)

// SinceLast is the instant from which a tag has its last n readings of
// [start, end), and whether there are others in it before them: for who wants
// the newest readings first, a page at a time.
func (s *Store) SinceLast(ctx context.Context, tag *Tag, start, end time.Time, n int) (from time.Time, more bool, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT time FROM tag_history WHERE tag_id = $1 AND time >= $2 AND time < $3
		ORDER BY time DESC OFFSET $4 LIMIT 2`, tag.ID, start, end, max(n, 1)-1)
	if err != nil {
		return start, false, err
	}
	defer func() { _ = rows.Close() }()
	from = start
	for i := 0; rows.Next(); i++ {
		var t time.Time
		if err := rows.Scan(&t); err != nil {
			return start, false, err
		}
		if i == 0 {
			from = t.Truncate(time.Millisecond)
		} else {
			more = true
		}
	}
	if !more {
		from = start
	}
	return from, more, rows.Err()
}
