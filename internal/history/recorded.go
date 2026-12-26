package history

import (
	"context"
	"fmt"
	"time"

	"github.com/lib/pq"
)

// Recorded is what the history holds of a tag in a period: its good and
// uncertain readings, and when the first and the last of them were taken.
type Recorded struct {
	Count       int64
	First, Last time.Time
}

// aValue is a reading that says something, of a number or of a text.
const aValue = `quality < 2 AND (value IS NOT NULL OR text_value IS NOT NULL)`

const recordedReadings = `
	SELECT tag_id, count(*), min(time), max(time), false FROM tag_history
	WHERE tag_id = ANY($1) AND time >= $2 AND time < $3 AND ` + aValue + ` GROUP BY tag_id`

// recordedHours takes the whole hours, from $4 to $5, from the 1-hour rollup,
// which counts no text, and the two ends of the period, the texts, from the
// readings. The last column says that an hour holds bad readings too: its
// first and last time may be theirs.
const recordedHours = `
	SELECT tag_id, sum(n)::bigint, min(a), max(b), bool_or(mixed) FROM (
		SELECT tag_id, good_count AS n, first_time AS a, last_time AS b, sample_count > good_count AS mixed FROM tag_history_1h
		WHERE tag_id = ANY($1) AND bucket >= $4 AND bucket < $5 AND good_count > 0
		UNION ALL
		SELECT tag_id, count(*), min(time), max(time), false FROM tag_history
		WHERE tag_id = ANY($1) AND (time >= $2 AND time < $4 OR time >= $5 AND time < $3) AND ` + aValue + ` GROUP BY tag_id
		UNION ALL
		SELECT tag_id, count(*), min(time), max(time), false FROM tag_history
		WHERE tag_id IN (SELECT id FROM tags WHERE id = ANY($1) AND data_type = 'STRING') AND time >= $4 AND time < $5 AND ` + aValue + ` GROUP BY tag_id
	) x GROUP BY tag_id`

// Recorded counts the readings of tags in [start, end), those that say that a
// value was lost left out. A tag that has none is not in the answer. It reads
// the rollup where there is one: a year of a hundred tags has more readings
// than can be counted while somebody waits, and lasts longer in the rollup.
func (s *Store) Recorded(ctx context.Context, tagIDs []int, start, end time.Time) (map[int]Recorded, error) {
	out := map[int]Recorded{}
	if len(tagIDs) == 0 || !end.After(start) {
		return out, nil
	}
	k, err := s.keeps(ctx)
	if err != nil {
		return nil, err
	}
	q, args := recordedReadings, []any{pq.Array(tagIDs), start, end}
	lo, hi := start.UnixMilli(), end.UnixMilli()
	from, to := ceil(lo, msPerHour), floor(hi, msPerHour)
	if lo < k.since[raw] { // the readings of the first hour are gone
		from = floor(lo, msPerHour)
	}
	if k.rollups && from < to {
		q, args = recordedHours, append(args, ts(from), ts(to))
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("counting the readings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var mixed []int
	for rows.Next() {
		var id int
		var r Recorded
		var m bool
		if err := rows.Scan(&id, &r.Count, &r.First, &r.Last, &m); err != nil {
			return nil, err
		}
		out[id] = r
		if m {
			mixed = append(mixed, id)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, s.goodEnds(ctx, out, mixed)
}

// goodEnds moves the first and the last time of the tags from a bad reading
// to the good one next to it, in the same hour.
func (s *Store) goodEnds(ctx context.Context, in map[int]Recorded, tagIDs []int) error {
	if len(tagIDs) == 0 {
		return nil
	}
	first, last := make([]time.Time, len(tagIDs)), make([]time.Time, len(tagIDs))
	for i, id := range tagIDs {
		first[i], last[i] = in[id].First, in[id].Last
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT x.tag,
			COALESCE((SELECT min(time) FROM tag_history WHERE tag_id = x.tag AND time >= x.a AND time < x.a + interval '1 hour' AND `+aValue+`), x.a),
			COALESCE((SELECT max(time) FROM tag_history WHERE tag_id = x.tag AND time > x.b - interval '1 hour' AND time <= x.b AND `+aValue+`), x.b)
		FROM unnest($1::int[], $2::timestamptz[], $3::timestamptz[]) x(tag, a, b)`, pq.Array(tagIDs), pq.Array(first), pq.Array(last))
	if err != nil {
		return fmt.Errorf("looking for the first and the last value: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int
		var a, b time.Time
		if err := rows.Scan(&id, &a, &b); err != nil {
			return err
		}
		r := in[id]
		r.First, r.Last = a, b
		in[id] = r
	}
	return rows.Err()
}
