package history

import (
	"database/sql"
	"time"
)

// NewAt makes a Store for which the present is what clock says: nothing is
// known after it. For whoever works out a past instant as it looked then, and
// for tests.
func NewAt(db *sql.DB, clock func() time.Time) *Store { return &Store{db: db, now: clock} }

// Now is the instant after which this Store knows nothing.
func (s *Store) Now() time.Time { return s.now() }

// Together is what a tag did in several stretches of time taken as one, in
// time order: the night hours of a month. It begins with the value of the
// first and ends with that of the last.
func Together(parts []Bucket) Bucket {
	if len(parts) == 0 {
		return newBucket(0, 0)
	}
	b := parts[0]
	for i := range parts[1:] {
		b.merge(&parts[i+1])
	}
	return b
}
