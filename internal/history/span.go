package history

import (
	"context"
	"database/sql"
	"time"

	"github.com/lib/pq"
)

// Span is the period over which a tag has readings.
type Span struct {
	TagID int      `json:"tag_id"`
	First *int64   `json:"first"` // epoch ms
	Last  *Reading `json:"last"`
	Text  string   `json:"text,omitempty"` // the last value of a STRING tag
}

// Spans says since when and until when each tag has readings. A reading with
// a time in the future (a clock that is wrong) is not the last one.
func (s *Store) Spans(ctx context.Context, tags []*Tag) ([]*Span, error) {
	out := make([]*Span, len(tags))
	err := Each(ctx, tags, func(ctx context.Context, i int, t *Tag) error {
		sp := &Span{TagID: t.ID}
		out[i] = sp
		k, err := s.keeps(ctx)
		if err != nil {
			return err
		}
		var first sql.NullTime
		if err := s.db.QueryRowContext(ctx, `SELECT min(time) FROM tag_history WHERE tag_id = $1`, t.ID).Scan(&first); err != nil {
			return err
		}
		if k.rollups {
			// The rollups last longer than the readings.
			var old sql.NullTime
			if err := s.db.QueryRowContext(ctx, `SELECT min(first_time) FROM tag_history_1d WHERE tag_id = $1`, t.ID).Scan(&old); err != nil {
				return err
			}
			if old.Valid && (!first.Valid || old.Time.Before(first.Time)) {
				first = old
			}
		}
		if first.Valid {
			ms := first.Time.UnixMilli()
			sp.First = &ms
		}
		var x texts
		g, err := s.before(ctx, t, s.now().Add(time.Minute).UnixMilli(), &x)
		if err != nil {
			return err
		}
		if sp.Last = asReading(g); sp.Last != nil && t.Text() && sp.Last.Quality != Bad {
			sp.Text = t.label(float64(sp.Last.Value), x.names)
		}
		return nil
	})
	return out, err
}

// Activity counts what was stored of some tags since an instant.
func (s *Store) Activity(ctx context.Context, tagIDs []int, since time.Time) (map[int]int64, error) {
	k, err := s.keeps(ctx)
	if err != nil {
		return nil, err
	}
	q := `SELECT tag_id, count(*) FROM tag_history WHERE tag_id = ANY($1) AND time >= $2 GROUP BY tag_id`
	if k.rollups {
		q = `SELECT tag_id, sum(sample_count)::bigint FROM tag_history_1h WHERE tag_id = ANY($1) AND bucket >= $2 GROUP BY tag_id`
	}
	rows, err := s.db.QueryContext(ctx, q, pq.Array(tagIDs), since)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int]int64{}
	for rows.Next() {
		var id int
		var n int64
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}
