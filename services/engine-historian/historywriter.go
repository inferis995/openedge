package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/lib/pq"
)

// historyWriter writes tag_history in batches: rows gather for at most
// maxDelay or up to maxBatch, then go in with one INSERT. One INSERT per
// value was a round trip and a commit each, and a plant publishing a few
// thousand values a second spent its time waiting on them.
//
// What a row's caller did after its own INSERT (advance the deadband
// baseline, only for a value that reached the database) it now does in
// done, called once the batch holding the row is committed or has failed.
type historyWriter struct {
	db       *sql.DB
	in       chan historyRow
	maxBatch int
	maxDelay time.Duration
	wg       sync.WaitGroup
}

type historyRow struct {
	at     time.Time
	tagID  int
	value  sql.NullFloat64 // invalid: the NULL that draws a gap (bad quality)
	source string
	done   func(error)
}

func newHistoryWriter(db *sql.DB) *historyWriter {
	return &historyWriter{db: db, in: make(chan historyRow, 100000), maxBatch: 5000, maxDelay: 200 * time.Millisecond}
}

func (w *historyWriter) start() {
	w.wg.Add(1)
	go w.run()
}

// add queues a row. A full queue makes the caller wait: the broker then
// holds the messages, which is better than dropping them.
func (w *historyWriter) add(r historyRow) { w.in <- r }

// close writes what is queued and stops.
func (w *historyWriter) close() {
	close(w.in)
	w.wg.Wait()
}

func (w *historyWriter) run() {
	defer w.wg.Done()
	batch := make([]historyRow, 0, w.maxBatch)
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	flush := func() {
		if len(batch) > 0 {
			w.write(batch)
			batch = batch[:0]
		}
	}
	for {
		select {
		case r, ok := <-w.in:
			if !ok {
				flush()
				return
			}
			if len(batch) == 0 {
				timer.Reset(w.maxDelay)
			}
			batch = append(batch, r)
			if len(batch) >= w.maxBatch {
				timer.Stop()
				flush()
			}
		case <-timer.C:
			flush()
		}
	}
}

// write inserts a batch and tells each row's caller how it went.
//
// A batch refused for a row (a tag deleted while its values were on their
// way: a foreign key) is split until the rows that can go in have gone in:
// one bad row must not cost the other 4,999. A database that does not
// answer (a restart, a failover) is tried again for about fifteen seconds,
// while the queue holds what arrives.
func (w *historyWriter) write(batch []historyRow) {
	err := w.insertRetrying(batch)
	if err != nil && isRowError(err) && len(batch) > 1 {
		half := len(batch) / 2
		w.write(batch[:half])
		w.write(batch[half:])
		return
	}
	if err != nil {
		log.Printf("[HISTORIAN] ERROR writing %d rows to PostgreSQL: %v", len(batch), err)
	}
	for i := range batch {
		if batch[i].done != nil {
			batch[i].done(err)
		}
	}
}

// isRowError: the database refused the data (integrity, a bad value), not
// the connection.
func isRowError(err error) bool {
	var pqErr *pq.Error
	if errors.As(err, &pqErr) {
		class := string(pqErr.Code)[:2]
		return class == "23" || class == "22"
	}
	return false
}

func (w *historyWriter) insertRetrying(batch []historyRow) error {
	var err error
	for attempt, pause := 0, time.Second; attempt < 5; attempt, pause = attempt+1, pause*2 {
		if err = w.insert(batch); err == nil || isRowError(err) {
			return err
		}
		if attempt < 4 {
			time.Sleep(pause)
		}
	}
	return err
}

func (w *historyWriter) insert(batch []historyRow) error {
	times := make([]time.Time, len(batch))
	tags := make([]int64, len(batch))
	values := make([]sql.NullFloat64, len(batch))
	sources := make([]string, len(batch))
	for i := range batch {
		times[i], tags[i], values[i], sources[i] = batch[i].at, int64(batch[i].tagID), batch[i].value, batch[i].source
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := w.db.ExecContext(ctx, `
		INSERT INTO tag_history (time, tag_id, value, source)
		SELECT * FROM unnest($1::timestamptz[], $2::int[], $3::float8[], $4::text[])`,
		pq.Array(times), pq.Array(tags), pq.Array(values), pq.Array(sources))
	return err
}
