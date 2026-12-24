// Package spool is a queue of lines on disk, for data that has to outlive the
// thing it is waiting for: the drivers keep there what the broker cannot take
// (internal/mqtt), the historian what the database cannot (services/
// engine-historian).
//
// # Format
//
// A directory of numbered segment files, one record per line. Written at the
// end of the last segment, read from the start of the first; a segment read to
// its end is deleted. No index and no cursor file: after a crash the first
// segment is read again from its start, so a record may come out twice and
// never not at all. Whoever reads must be able to receive a record twice.
//
// # Bounds
//
// Above MaxBytes the oldest segment is deleted, whole, and what it held is
// counted: the newest data is worth more, and a declared hole is worth more
// than a full disk. Deleting a file costs the same whatever its size. The
// first version of the driver's spool was one file, rewritten in memory for
// every message once it was full; at its cap that was 64 MB read and written
// per message, in a container allowed 64 MB.
//
// # Durability
//
// With Sync, Append returns once the disk has the records. Without it they are
// in the page cache: they survive the death of the process and of the
// container, not a power cut.
package spool

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultMaxBytes is the size limit when none is given.
const DefaultMaxBytes int64 = 64 << 20

const (
	segmentExt   = ".seg"
	maxSegment   = 8 << 20
	maxBatchSize = 1 << 20 // bytes one Peek reads, whatever the number of records
)

// ErrTooLarge: the record alone is larger than a segment may be.
var ErrTooLarge = errors.New("record larger than the spool allows")

// Options bound a spool.
type Options struct {
	MaxBytes int64         // DefaultMaxBytes when 0
	MaxAge   time.Duration // 0: kept until it is read or pushed out by newer data
	Sync     bool          // Append returns once the records are on disk
}

// Stats is what a spool holds and what it had to give up.
type Stats struct {
	Bytes   int64
	Records int64
	// Records deleted before they were read, because the spool was full and
	// because they were older than MaxAge.
	DroppedFull, DroppedAge int64
}

// Spool is safe for concurrent use, with one reader (Peek, then Commit).
type Spool struct {
	dir string
	opt Options

	mu   sync.Mutex
	segs []*segment // oldest first
	next uint64     // the number of the next segment
	f    *os.File   // the last segment, open for appending; nil until needed

	// out is the batch the reader has: Peek handed it over, Commit has not
	// come back yet.
	out struct {
		seq     uint64
		records int64
		// Its segment was deleted meanwhile. Whether its records are lost is
		// known when the reader says how many arrived.
		orphan bool
	}

	droppedFull, droppedAge int64
}

type segment struct {
	seq     uint64
	size    int64
	records int64
	// How far the reader got.
	readOff, readRecords int64
	last                 time.Time // the last write
}

// Open opens the spool in dir, making it if it is not there. What a previous
// process left is kept: that is what it is for.
func Open(dir string, opt Options) (*Spool, error) {
	if opt.MaxBytes <= 0 {
		opt.MaxBytes = DefaultMaxBytes
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("creating the spool directory: %w", err)
	}
	// From 1: number 0 is free for a file taken over from elsewhere.
	s := &Spool{dir: dir, opt: opt, next: 1}
	// Asked now rather than at the first outage: a directory this process
	// cannot write to is a deployment error, and it should show at start-up.
	probe := filepath.Join(dir, ".probe")
	if err := os.WriteFile(probe, nil, 0o600); err != nil {
		return nil, fmt.Errorf("the spool directory is not writable: %w", err)
	}
	_ = os.Remove(probe)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("reading the spool directory: %w", err)
	}
	for _, e := range entries {
		seq, perr := strconv.ParseUint(strings.TrimSuffix(e.Name(), segmentExt), 10, 64)
		if perr != nil || !strings.HasSuffix(e.Name(), segmentExt) {
			continue
		}
		seg, serr := s.scan(seq)
		if serr != nil {
			return nil, serr
		}
		if seg.records == 0 {
			_ = os.Remove(s.path(seq))
			continue
		}
		s.segs = append(s.segs, seg)
	}
	sort.Slice(s.segs, func(i, j int) bool { return s.segs[i].seq < s.segs[j].seq })
	if n := len(s.segs); n > 0 {
		s.next = s.segs[n-1].seq + 1
	}
	return s, nil
}

func (s *Spool) path(seq uint64) string {
	return filepath.Join(s.dir, fmt.Sprintf("%016d%s", seq, segmentExt))
}

// scan counts a segment's records and cuts off an unfinished last line: the
// write a crash interrupted, which nobody was told had succeeded.
func (s *Spool) scan(seq uint64) (*segment, error) {
	f, err := os.OpenFile(s.path(seq), os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("opening a spool segment: %w", err)
	}
	defer func() { _ = f.Close() }()
	seg := &segment{seq: seq}
	if fi, serr := f.Stat(); serr == nil {
		seg.last = fi.ModTime()
	}
	buf := make([]byte, 256<<10)
	var read int64
	for {
		n, rerr := f.Read(buf)
		for i := bytes.IndexByte(buf[:n], '\n'); i >= 0; {
			seg.records++
			seg.size = read + int64(i) + 1
			next := bytes.IndexByte(buf[i+1:n], '\n')
			if next < 0 {
				break
			}
			i += next + 1
		}
		read += int64(n)
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return nil, fmt.Errorf("reading a spool segment: %w", rerr)
		}
	}
	if read > seg.size {
		if err := f.Truncate(seg.size); err != nil {
			return nil, fmt.Errorf("cutting an unfinished record: %w", err)
		}
	}
	return seg, nil
}

// segmentLimit is the size at which a new segment starts: small enough that
// losing the oldest one loses little of the whole, large enough that a full
// spool is not thousands of files.
func (s *Spool) segmentLimit() int64 { return min(s.opt.MaxBytes/16, maxSegment) }

// Append adds records, which must not contain a newline, all of them or none.
func (s *Spool) Append(records ...[]byte) error {
	if len(records) == 0 {
		return nil
	}
	var buf []byte
	for _, r := range records {
		if int64(len(r)) >= s.opt.MaxBytes/2 {
			return fmt.Errorf("%w: %d bytes", ErrTooLarge, len(r))
		}
		buf = append(append(buf, r...), '\n')
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(time.Now())

	// Room first: the disk never holds more than MaxBytes.
	for s.sizeLocked()+int64(len(buf)) > s.opt.MaxBytes && len(s.segs) > 0 {
		s.droppedFull += s.dropFirstLocked()
	}
	if err := s.activeLocked(); err != nil {
		return err
	}
	seg := s.segs[len(s.segs)-1]
	_, err := s.f.Write(buf)
	if err == nil && s.opt.Sync {
		err = s.f.Sync()
	}
	if err != nil {
		// All or none: the caller keeps these records and will hand them
		// over again.
		_ = s.f.Truncate(seg.size)
		s.closeActiveLocked()
		if seg.records == 0 {
			_ = os.Remove(s.path(seg.seq))
			s.segs = s.segs[:len(s.segs)-1]
		}
		return fmt.Errorf("writing to the spool: %w", err)
	}
	seg.size += int64(len(buf))
	seg.records += int64(len(records))
	seg.last = time.Now()
	return nil
}

// activeLocked leaves the last segment open, with room in it.
func (s *Spool) activeLocked() error {
	if n := len(s.segs); s.f != nil && n > 0 && s.segs[n-1].size < s.segmentLimit() {
		return nil
	}
	s.closeActiveLocked()
	// Always a new file, never the tail of a previous process's: its age and
	// its reader's position are then its own.
	f, err := os.OpenFile(s.path(s.next), os.O_APPEND|os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("opening a spool segment: %w", err)
	}
	s.f = f
	s.segs = append(s.segs, &segment{seq: s.next, last: time.Now()})
	s.next++
	if s.opt.Sync {
		// The file's name has to be on disk too.
		if d, derr := os.Open(s.dir); derr == nil {
			_ = d.Sync()
			_ = d.Close()
		}
	}
	return nil
}

func (s *Spool) closeActiveLocked() {
	if s.f != nil {
		_ = s.f.Close()
		s.f = nil
	}
}

// dropFirstLocked deletes the oldest segment and returns how many of its
// records are lost by it.
func (s *Spool) dropFirstLocked() int64 {
	seg := s.segs[0]
	if len(s.segs) == 1 {
		s.closeActiveLocked()
	}
	_ = os.Remove(s.path(seg.seq))
	s.segs = s.segs[1:]
	lost := seg.records - seg.readRecords
	if s.out.records > 0 && s.out.seq == seg.seq {
		s.out.orphan = true
		lost -= s.out.records
	}
	return lost
}

// returnLocked settles the batch the reader had: n of its records arrived.
func (s *Spool) returnLocked(n int64) {
	if s.out.orphan {
		s.droppedFull += s.out.records - n
	}
	s.out.records, s.out.orphan = 0, false
}

func (s *Spool) expireLocked(now time.Time) {
	for s.opt.MaxAge > 0 && len(s.segs) > 0 && now.Sub(s.segs[0].last) > s.opt.MaxAge {
		s.droppedAge += s.dropFirstLocked()
	}
}

func (s *Spool) sizeLocked() (n int64) {
	for _, g := range s.segs {
		n += g.size
	}
	return n
}

// Batch is what Peek read, to be handed back to Commit.
type Batch struct {
	Records [][]byte

	seq  uint64
	ends []int64 // the offset after each record
}

// Peek reads up to n of the oldest records and leaves them where they are.
// An empty batch means an empty spool.
func (s *Spool) Peek(n int) (Batch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.returnLocked(0)
	s.expireLocked(time.Now())
	if len(s.segs) == 0 {
		return Batch{}, nil
	}
	seg := s.segs[0]
	f, err := os.Open(s.path(seg.seq))
	if err != nil {
		if os.IsNotExist(err) {
			// Deleted by hand. The rest is still there.
			s.droppedFull += s.dropFirstLocked()
		}
		return Batch{}, fmt.Errorf("opening a spool segment: %w", err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Seek(seg.readOff, io.SeekStart); err != nil {
		return Batch{}, fmt.Errorf("reading the spool: %w", err)
	}
	b := Batch{seq: seg.seq}
	r := bufio.NewReaderSize(io.LimitReader(f, seg.size-seg.readOff), 64<<10)
	off := seg.readOff
	for len(b.Records) < n && off-seg.readOff < maxBatchSize {
		line, rerr := r.ReadBytes('\n')
		if rerr != nil {
			break
		}
		off += int64(len(line))
		b.Records = append(b.Records, line[:len(line)-1])
		b.ends = append(b.ends, off)
	}
	if len(b.Records) == 0 {
		// Shorter than what was written: the disk lost it. Going on is the
		// only way to get at the rest.
		lost := s.dropFirstLocked()
		s.droppedFull += lost
		return Batch{}, fmt.Errorf("a spool segment lost %d records", lost)
	}
	s.out.seq, s.out.records = b.seq, int64(len(b.Records))
	return b, nil
}

// Commit removes the first n records of the batch last read: they are where
// they were going. The others will be read again.
func (s *Spool) Commit(b Batch, n int) {
	n = min(n, len(b.ends))
	s.mu.Lock()
	defer s.mu.Unlock()
	s.returnLocked(int64(n))
	if n <= 0 || len(s.segs) == 0 || s.segs[0].seq != b.seq {
		return // nothing arrived, or its segment is gone already
	}
	seg := s.segs[0]
	seg.readOff = b.ends[n-1]
	seg.readRecords += int64(n)
	if seg.readRecords >= seg.records {
		s.dropFirstLocked()
	}
}

// Empty says whether everything has been read and committed.
func (s *Spool) Empty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.segs) == 0
}

// Stats says what is waiting and what was given up.
func (s *Spool) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := Stats{DroppedFull: s.droppedFull, DroppedAge: s.droppedAge}
	for _, g := range s.segs {
		st.Bytes += g.size - g.readOff
		st.Records += g.records - g.readRecords
	}
	return st
}

// MaxBytes is the size limit in force.
func (s *Spool) MaxBytes() int64 { return s.opt.MaxBytes }

// Close closes the file being written. The records stay.
func (s *Spool) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeActiveLocked()
}
