package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/spool"
)

// historyWriter writes tag_history, and is where a value stops being the
// broker's responsibility and becomes ours.
//
// # Where a value is, at any moment
//
// The broker keeps a message until it is acknowledged, and a message is
// acknowledged (the row's done) only when its row is committed in PostgreSQL
// or on this machine's disk. So a value is always in at least one of three
// places that survive a crash: the broker's queue, the spool, the database.
//
//   - PostgreSQL answers: rows gather for at most maxDelay or up to maxBatch
//     and go in with one INSERT. One INSERT per value was a round trip and a
//     commit each, and a plant publishing a few thousand values a second spent
//     its time waiting on them.
//   - It does not: the batch goes to the spool, an fsync instead of a commit,
//     and so does every batch after it until the spool is empty again, so the
//     rows reach the database in the order they came. A second goroutine
//     (replay) empties it as soon as the database is back.
//   - The spool cannot be written either (no volume, a full disk): the batch
//     stays here and nothing is acknowledged. The broker's queue fills
//     instead, to its own limit.
//
// # Twice is as good as once
//
// Each of these steps can happen again after a crash: the broker delivers
// again what was not acknowledged, the spool is read again from the last
// segment, a commit whose answer was lost is repeated. The INSERT therefore
// leaves out what tag_history already has for the same tag and time. That is
// an index lookup per row (measured: no difference on live batches), where a
// unique index would have to be built over years of compressed history, and
// would fail on the duplicates it holds.
type historyWriter struct {
	db       *sql.DB
	in       chan historyRow
	maxBatch int
	maxDelay time.Duration
	wg       sync.WaitGroup

	disk *spool.Spool // nil: none
	// resolve turns a message kept for lack of a database into its rows. An
	// error means there is still none.
	resolve func(message) ([]historyRow, error)
	health  *health

	// ctx ends with the time a stop allows; replaying ends when it begins.
	ctx, replaying        context.Context
	giveUp, stopReplaying context.CancelFunc
	kick                  chan struct{}

	// chunk is how many rows one INSERT takes: maxBatch, less while the
	// database is too slow for that many. Rows for a compressed chunk cost
	// milliseconds each, and a batch that times out would time out forever.
	chunk atomic.Int64

	insertTimeout time.Duration
}

// stopGrace is what close allows for writing what is still in memory. The
// compose files give the container more (stop_grace_period).
const stopGrace = 15 * time.Second

type historyRow struct {
	at      time.Time
	tagID   int
	value   sql.NullFloat64 // NULL with a bad quality (a gap begins), and for a STRING tag
	text    sql.NullString  // a STRING tag's value
	quality int
	source  string
	// replace: if there is a row at this instant this one takes its place (a
	// source that sends a reading again, corrected). The others leave it.
	replace bool

	// msg is set instead of the rest for a message whose rows need the
	// database to be known, and rows are those rows once they are: deciding
	// on them moves the tags' states, so it is done once however many times
	// the writing is tried.
	msg   *message
	rows  []historyRow
	known bool

	// done is called once: with nil when the row is safe, with the error when
	// the database refused it for good.
	done func(error)
	err  error
}

// message is what came from the broker, kept to be handled later.
type message struct {
	Topic   string `json:"t"`
	Payload []byte `json:"p"`
	At      int64  `json:"a"` // when it arrived (epoch ms)
	// Names are the metrics it names by alias only (aliases.go).
	Names map[uint64]string `json:"n,omitempty"`
}

func newHistoryWriter(db *sql.DB) *historyWriter {
	w := &historyWriter{db: db, in: make(chan historyRow, 100000), maxBatch: 5000, maxDelay: 200 * time.Millisecond,
		insertTimeout: 30 * time.Second, kick: make(chan struct{}, 1), health: newHealth()}
	w.ctx, w.giveUp = context.WithCancel(context.Background())
	w.replaying, w.stopReplaying = context.WithCancel(w.ctx)
	return w
}

func (w *historyWriter) start() {
	w.chunk.Store(int64(w.maxBatch))
	w.wg.Add(1)
	go w.run()
	if w.disk != nil {
		w.wg.Add(1)
		go w.replay()
	}
}

// add queues a row. A full queue makes the caller wait: the broker then
// holds the messages, which is better than dropping them.
func (w *historyWriter) add(r *historyRow) {
	r.at = r.at.Truncate(time.Millisecond) // what a payload's timestamp has, and the spool keeps
	w.in <- *r
}

// close writes what is queued, to the database or to the spool, and stops.
// What can go to neither within stopGrace is left unacknowledged: the broker
// delivers it again to the next process.
func (w *historyWriter) close() {
	w.stopReplaying()
	t := time.AfterFunc(stopGrace, w.giveUp)
	defer t.Stop()
	close(w.in)
	w.wg.Wait()
	w.giveUp()
	if w.disk != nil {
		w.disk.Close()
	}
}

// idleFlush and idleRows: a batch is written before maxDelay when it has some
// rows and nothing more is coming. It matters behind a broker that hands out
// few messages at a time (Mosquitto's own default is 20) and waits for their
// acknowledgement: 20 rows every maxDelay would be a hundred values a second.
const (
	idleFlush = 5 * time.Millisecond
	idleRows  = 16
)

func (w *historyWriter) run() {
	defer w.wg.Done()
	batch := make([]historyRow, 0, w.maxBatch)
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	var due time.Time
	for {
		select {
		case r, ok := <-w.in:
			if !ok {
				w.flush(batch)
				return
			}
			if len(batch) == 0 {
				due = time.Now().Add(w.maxDelay)
				timer.Reset(w.maxDelay)
			}
			batch = append(batch, r)
			if len(batch) < w.maxBatch {
				if len(batch) >= idleRows && len(w.in) == 0 {
					timer.Reset(min(idleFlush, time.Until(due)))
				}
				continue
			}
			timer.Stop()
		case <-timer.C:
			if len(w.in) > 0 && time.Now().Before(due) {
				timer.Reset(time.Until(due)) // more came meanwhile
				continue
			}
		}
		w.flush(batch)
		batch = batch[:0]
	}
}

// flush makes a batch safe, and tells each row's caller.
func (w *historyWriter) flush(batch []historyRow) {
	if len(batch) == 0 {
		return
	}
	for pause := 100 * time.Millisecond; ; pause = min(2*pause, 5*time.Second) {
		if w.disk == nil || w.disk.Empty() {
			err := w.store(w.ctx, batch)
			if err == nil {
				w.finish(batch)
				return
			}
			w.failed(err)
		}
		if w.disk != nil {
			err := w.disk.Append(encodeRows(batch)...)
			if err == nil {
				w.finish(batch)
				w.wake()
				return
			}
			w.health.spoolLog.printf("[HISTORIAN] ERROR writing to the spool: %v. Values are held in memory and in the broker's queue", err)
		}
		select {
		case <-w.ctx.Done():
			log.Printf("[HISTORIAN] stopping with %d values written neither to PostgreSQL nor to disk: the broker keeps them and delivers them again", len(batch))
			return
		case <-time.After(pause):
		}
	}
}

func (w *historyWriter) finish(batch []historyRow) {
	for i := range batch {
		r := &batch[i]
		if r.err != nil {
			w.health.rejected.Add(1)
			w.health.refusedLog.printf("[HISTORIAN] PostgreSQL refused a value of tag %d: %v", r.tagID, r.err)
		}
		if r.done != nil {
			r.done(r.err)
		}
		w.finish(r.rows)
	}
}

func (w *historyWriter) failed(err error) {
	if w.ctx.Err() == nil {
		w.health.writeFailed(err)
	}
}

func (w *historyWriter) wake() {
	select {
	case w.kick <- struct{}{}:
	default:
	}
}

// replay writes what is in the spool, oldest first, whenever there is
// something and the database takes it.
func (w *historyWriter) replay() {
	defer w.wg.Done()
	w.wake() // what the previous process left
	for {
		select {
		case <-w.replaying.Done():
			return
		case <-w.kick:
		}
		var rows int
		began := time.Now()
		var b spool.Batch
		var batch []historyRow // not written yet, kept from one try to the next
		for pause := 500 * time.Millisecond; ; {
			var err error
			if batch == nil {
				if b, err = w.disk.Peek(w.maxBatch); err == nil && len(b.Records) == 0 {
					break
				}
				if err == nil {
					batch = w.decodeRows(b.Records)
				} else {
					log.Printf("[HISTORIAN] reading the spool: %v", err)
				}
			}
			if err == nil {
				if err = w.store(w.replaying, batch); err != nil && w.replaying.Err() == nil {
					w.failed(err)
				}
			}
			if err == nil {
				w.finish(batch)
				w.disk.Commit(b, len(b.Records))
				rows, pause, batch = rows+len(batch), 500*time.Millisecond, nil
				continue
			}
			select {
			case <-w.replaying.Done():
				return
			case <-time.After(pause):
			}
			pause = min(2*pause, 10*time.Second)
		}
		if rows > 0 {
			log.Printf("[HISTORIAN] the backlog on disk is written: %d values, %v after it began", rows, time.Since(began).Round(time.Second))
		}
	}
}

// ── What goes to the database ────────────────────────────────────────────────

// store writes a batch. An error means the database could not be used and
// everything is to be tried again (what did go in is not written twice); a
// row it refused has its err set instead, for one bad row must not cost the
// other 4,999.
func (w *historyWriter) store(ctx context.Context, batch []historyRow) error {
	rows := make([]*historyRow, 0, len(batch))
	for i := range batch {
		r := &batch[i]
		r.err = nil
		if r.msg == nil {
			rows = append(rows, r)
			continue
		}
		if !r.known {
			late, err := w.resolve(*r.msg)
			if err != nil {
				return err
			}
			r.rows, r.known = late, true
		}
		for j := range r.rows {
			r.rows[j].at, r.rows[j].err = r.rows[j].at.Truncate(time.Millisecond), nil
			rows = append(rows, &r.rows[j])
		}
	}
	for len(rows) > 0 {
		n := sameHour(rows)
		if err := w.insertAll(ctx, rows[:n]); err != nil {
			return err
		}
		rows = rows[n:]
	}
	w.health.writeWorked()
	return nil
}

// sameHour is how many rows, from the first, are within an hour of each other.
// They share a transaction; others do not. The aggregates behind the charts
// are recomputed over everything between the oldest and the newest row of a
// transaction, so one late value committed with the live ones would have all
// the time in between computed again.
func sameHour(rows []*historyRow) int {
	oldest, newest := rows[0].at, rows[0].at
	for i, r := range rows {
		if r.at.Before(oldest) {
			oldest = r.at
		}
		if r.at.After(newest) {
			newest = r.at
		}
		if newest.Sub(oldest) > time.Hour {
			return i
		}
	}
	return len(rows)
}

func (w *historyWriter) insertAll(ctx context.Context, rows []*historyRow) error {
	for len(rows) > 0 {
		n := min(len(rows), int(max(1, w.chunk.Load())))
		err := w.insert(ctx, rows[:n])
		if refused(err) {
			err = w.insertGood(ctx, rows[:n], err)
		}
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || isCanceled(err) {
				w.chunk.Store(int64(max(1, n/4)))
			}
			return err
		}
		w.chunk.Store(int64(min(w.maxBatch, 2*max(n, int(w.chunk.Load())))))
		rows = rows[n:]
	}
	return nil
}

// insertGood writes the rows of a refused batch that can go in, and marks the
// others. Nearly always the reason is a tag deleted while its values were on
// their way: those are found with one query, anything else by halves.
func (w *historyWriter) insertGood(ctx context.Context, rows []*historyRow, why error) error {
	if len(rows) == 1 {
		rows[0].err = why
		return nil
	}
	var pqErr *pq.Error
	if errors.As(why, &pqErr) && pqErr.Code == "23503" {
		kept, err := w.dropUnknownTags(ctx, rows, why)
		if err != nil {
			return err
		}
		if len(kept) == 0 {
			return nil
		}
		if len(kept) < len(rows) {
			if err = w.insert(ctx, kept); refused(err) {
				err = w.insertGood(ctx, kept, err)
			}
			return err
		}
	}
	for _, half := range [][]*historyRow{rows[:len(rows)/2], rows[len(rows)/2:]} {
		err := w.insert(ctx, half)
		if refused(err) {
			err = w.insertGood(ctx, half, err)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (w *historyWriter) dropUnknownTags(ctx context.Context, rows []*historyRow, why error) ([]*historyRow, error) {
	ids := make([]int64, len(rows))
	for i, r := range rows {
		ids[i] = int64(r.tagID)
	}
	ctx, cancel := context.WithTimeout(ctx, w.insertTimeout)
	defer cancel()
	res, err := w.db.QueryContext(ctx, `SELECT id FROM tags WHERE id = ANY($1::int[])`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Close() }()
	known := map[int]bool{}
	for res.Next() {
		var id int
		if err := res.Scan(&id); err != nil {
			return nil, err
		}
		known[id] = true
	}
	if err := res.Err(); err != nil {
		return nil, err
	}
	kept := make([]*historyRow, 0, len(rows))
	for _, r := range rows {
		if known[r.tagID] {
			kept = append(kept, r)
		} else {
			r.err = why
		}
	}
	return kept, nil
}

// insert writes rows in one statement, except those tag_history has: the
// bounds on time keep that check to the chunks and the stretch of index the
// batch is about.
func (w *historyWriter) insert(ctx context.Context, rows []*historyRow) error {
	type key struct {
		tag int
		ms  int64
	}
	var (
		index     = make(map[key]int, len(rows))
		times     = make([]time.Time, 0, len(rows))
		tags      = make([]int64, 0, len(rows))
		values    = make([]sql.NullFloat64, 0, len(rows))
		texts     = make([]sql.NullString, 0, len(rows))
		qualities = make([]int64, 0, len(rows))
		sources   = make([]string, 0, len(rows))
		oldest    = rows[0].at
		newest    = rows[0].at
		replace   bool
	)
	for _, r := range rows {
		k := key{r.tagID, r.at.UnixMilli()}
		i, twice := index[k]
		if twice && !r.replace {
			continue
		}
		replace = replace || r.replace
		if twice {
			values[i], texts[i], qualities[i], sources[i] = r.value, r.text, int64(r.quality), r.source
			continue
		}
		index[k] = len(times)
		if r.at.Before(oldest) {
			oldest = r.at
		}
		if r.at.After(newest) {
			newest = r.at
		}
		times, tags = append(times, r.at), append(tags, int64(r.tagID))
		values, texts = append(values, r.value), append(texts, r.text)
		qualities, sources = append(qualities, int64(r.quality)), append(sources, r.source)
	}
	args := []interface{}{pq.Array(times), pq.Array(tags), pq.Array(values), pq.Array(texts), pq.Array(qualities), pq.Array(sources), oldest, newest}
	ctx, cancel := context.WithTimeout(ctx, w.insertTimeout)
	defer cancel()
	const batch = `unnest($1::timestamptz[], $2::int[], $3::float8[], $4::text[], $5::smallint[], $6::text[])
			AS n(time, tag_id, value, text_value, quality, source)`
	run := func(q string) (sql.Result, error) {
		res, err := w.db.ExecContext(ctx, q, args...)
		if err != nil && ctx.Err() == context.DeadlineExceeded {
			err = fmt.Errorf("writing %d values took more than %v: %w", len(rows), w.insertTimeout, context.DeadlineExceeded)
		}
		return res, err
	}
	if replace {
		// Rows that were there and say something else. Not in every batch:
		// readings newer than the tag's last have nothing to replace.
		if _, err := run(`
			UPDATE tag_history h SET value = n.value, text_value = n.text_value, quality = n.quality, source = n.source
			FROM ` + batch + `
			WHERE h.tag_id = n.tag_id AND h.time = n.time AND h.time >= $7 AND h.time <= $8
			  AND (h.value, h.text_value, h.quality) IS DISTINCT FROM (n.value, n.text_value, n.quality)`); err != nil {
			return err
		}
	}
	res, err := run(`
		INSERT INTO tag_history (time, tag_id, value, text_value, quality, source)
		SELECT n.time, n.tag_id, n.value, n.text_value, n.quality, n.source
		FROM ` + batch + `
		WHERE NOT EXISTS (SELECT 1 FROM tag_history h
			WHERE h.tag_id = n.tag_id AND h.time = n.time AND h.time >= $7 AND h.time <= $8)`)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil {
		w.health.written.Add(n)
	}
	return nil
}

// refused: the database does not want this data, now or later: a constraint
// (class 23, a deleted tag), a bad value (22), a chunk that takes no more
// writes (0A), a trigger's exception (P0). Anything else, a missing table
// and a full disk included, is about the database and not about the data:
// that is waited for.
func refused(err error) bool {
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && len(pqErr.Code) >= 2 {
		switch pqErr.Code[:2] {
		case "22", "23", "0A", "P0":
			return true
		}
	}
	return false
}

// isCanceled: the server's own word for a statement that took too long.
func isCanceled(err error) bool {
	var pqErr *pq.Error
	return errors.As(err, &pqErr) && pqErr.Code == "57014"
}

// ── What goes to disk ────────────────────────────────────────────────────────

// A row on disk is "ms,tag,value,quality,source", with nothing for a NULL
// value, and for a STRING tag its value after that, quoted; a message is a
// JSON object. Some forty bytes a row: a gigabyte is seven hours of a
// thousand values a second.
func encodeRows(batch []historyRow) [][]byte {
	out := make([][]byte, 0, len(batch))
	for i := range batch {
		r := &batch[i]
		if r.known {
			out = append(out, encodeRows(r.rows)...)
			continue
		}
		if r.msg != nil {
			b, _ := json.Marshal(r.msg)
			out = append(out, b)
			continue
		}
		b := make([]byte, 0, 48)
		b = strconv.AppendInt(b, r.at.UnixMilli(), 10)
		b = append(b, ',')
		b = strconv.AppendInt(b, int64(r.tagID), 10)
		b = append(b, ',')
		if r.value.Valid {
			b = strconv.AppendFloat(b, r.value.Float64, 'g', -1, 64)
		}
		b = append(b, ',')
		b = strconv.AppendInt(b, int64(r.quality), 10)
		b = append(append(b, ','), r.source...)
		if r.text.Valid {
			b = strconv.AppendQuote(append(b, ','), r.text.String)
		}
		out = append(out, b)
	}
	return out
}

func (w *historyWriter) decodeRows(lines [][]byte) []historyRow {
	out := make([]historyRow, 0, len(lines))
	for _, l := range lines {
		r, err := decodeRow(l)
		if err != nil {
			log.Printf("[HISTORIAN] a line of the spool cannot be read: %v", err)
			w.health.corrupt.Add(1)
			continue
		}
		out = append(out, r)
	}
	return out
}

func decodeRow(l []byte) (historyRow, error) {
	if bytes.HasPrefix(l, []byte("{")) {
		var m message
		if err := json.Unmarshal(l, &m); err != nil {
			return historyRow{}, err
		}
		return historyRow{msg: &m}, nil
	}
	f := bytes.SplitN(l, []byte(","), 6)
	if len(f) < 5 {
		return historyRow{}, fmt.Errorf("%d fields", len(f))
	}
	ms, err := strconv.ParseInt(string(f[0]), 10, 64)
	if err != nil {
		return historyRow{}, err
	}
	tag, err := strconv.ParseInt(string(f[1]), 10, 32)
	if err != nil {
		return historyRow{}, err
	}
	quality, err := strconv.ParseUint(string(f[3]), 10, 8)
	if err != nil {
		return historyRow{}, err
	}
	// Whether it was to replace a row is not on disk; one that says the same
	// changes nothing, and a gap's mark takes no reading's place.
	r := historyRow{at: time.UnixMilli(ms), tagID: int(tag), quality: int(quality), source: string(f[4])}
	r.replace = r.source != sourceOffline && r.source != sourceOff
	if len(f[2]) > 0 {
		v, err := strconv.ParseFloat(string(f[2]), 64)
		if err != nil || math.IsNaN(v) {
			return historyRow{}, fmt.Errorf("value %q", f[2])
		}
		r.value = sql.NullFloat64{Float64: v, Valid: true}
	}
	if len(f) > 5 {
		text, err := strconv.Unquote(string(f[5]))
		if err != nil {
			return historyRow{}, fmt.Errorf("text %.40q: %w", f[5], err)
		}
		r.text = sql.NullString{String: text, Valid: true}
	}
	return r, nil
}
