package batch

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/mes"
)

// ErrNotFound is a record of another organization, or of none.
var ErrNotFound = errors.New("not found")

// InvalidError is a request the store refuses (400): Code says which rule,
// Problems lists every problem of a procedure.
type InvalidError struct {
	Msg      string
	Code     string
	Problems []string
}

func (e *InvalidError) Error() string { return e.Msg }

func invalid(format string, a ...interface{}) error {
	return &InvalidError{Msg: fmt.Sprintf(format, a...)}
}

func invalidCode(code, format string, a ...interface{}) error {
	return &InvalidError{Msg: fmt.Sprintf(format, a...), Code: code}
}

// ConflictError is a request the state of things refuses (409).
type ConflictError struct {
	Msg  string
	Code string
}

func (e *ConflictError) Error() string { return e.Msg }

func conflict(code, format string, a ...interface{}) error {
	return &ConflictError{Msg: fmt.Sprintf(format, a...), Code: code}
}

// Actor is who acts: a person through the API, or the engine.
type Actor struct {
	ID   int
	Name string
}

// System is the engine acting on its own.
var System = Actor{Name: "system"}

func (a Actor) id() interface{} {
	if a.ID <= 0 {
		return nil
	}
	return a.ID
}

// TagWrite is a value to write to a tag (engineering units, as the API
// speaks them).
type TagWrite struct {
	TagID int    `json:"tag_id"`
	Value string `json:"value"`
}

// WriteResult is what became of a write: the driver's acknowledgement, or
// why it failed.
type WriteResult struct {
	TagID int    `json:"tag_id"`
	Alias string `json:"alias,omitempty"`
	Value string `json:"value"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// Hooks are what the store asks of, and tells, the rest of core-api. Every
// hook may be nil: without Write a phase's parameters are not downloaded
// (its download fails), without Value no tag condition holds.
type Hooks struct {
	// Write downloads values to the PLCs through the platform's write path
	// and answers each one's result.
	Write func(ctx context.Context, org int, writes []TagWrite) []WriteResult
	// Value is a tag's current value (core-api's real-time cache).
	Value func(tagID int) (float64, bool)
	// Changed: a batch or one of its phases changed (the namespace
	// publishes it); event is the record's kind ("state", "phase", …).
	Changed func(org int, b *Batch, event string, ph *PhaseRun, previous string)
	// Kick wakes the engine.
	Kick func()
}

// Store reads and writes the batch tables. Every method is scoped to one
// organization: an id of another organization is not found.
type Store struct {
	DB *sql.DB
	// MES holds the orders and the lots a batch is linked to.
	MES   *mes.Store
	Hooks Hooks
	// Now is the clock (tests); time.Now when nil.
	Now func() time.Time
	// DownloadStale is how long a download claimed by a core-api may take
	// before it is given up as failed (a server that stopped mid-way).
	DownloadStale time.Duration

	mu sync.Mutex
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC().Truncate(time.Microsecond)
	}
	return time.Now().UTC().Truncate(time.Microsecond)
}

func (s *Store) kick() {
	if s.Hooks.Kick != nil {
		s.Hooks.Kick()
	}
}

func (s *Store) staleAfter() time.Duration {
	if s.DownloadStale > 0 {
		return s.DownloadStale
	}
	return time.Minute
}

func pqUnique(err error) bool {
	var pe *pq.Error
	return errors.As(err, &pe) && pe.Code == "23505"
}

// tagsOfOrg reports the tags, of those given, that are not the
// organization's.
func tagsOfOrg(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...interface{}) (*sql.Rows, error)
}, org int, ids []int) ([]int, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := q.QueryContext(ctx, `SELECT t.id FROM tags t JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE t.id = ANY($1) AND s.org_id = $2`, pq.Array(ids), org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	ok := map[int]bool{}
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ok[id] = true
	}
	var bad []int
	for _, id := range ids {
		if !ok[id] {
			bad = append(bad, id)
		}
	}
	return bad, rows.Err()
}

func trimmed(s string, max int, what string) (string, error) {
	s = strings.TrimSpace(s)
	if len(s) > max {
		return "", invalid("%s: at most %d characters", what, max)
	}
	return s, nil
}

func pqInts(ids []int) interface{} { return pq.Array(ids) }
