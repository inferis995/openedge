package spool

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func open(t *testing.T, dir string, opt Options) *Spool {
	t.Helper()
	s, err := Open(dir, opt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func add(t *testing.T, s *Spool, from, to int) {
	t.Helper()
	for i := from; i < to; i++ {
		if err := s.Append([]byte(fmt.Sprintf("record-%06d", i))); err != nil {
			t.Fatalf("Append(%d): %v", i, err)
		}
	}
}

// drain reads everything, n at a time.
func drain(t *testing.T, s *Spool, n int) []string {
	t.Helper()
	var out []string
	for {
		b, err := s.Peek(n)
		if err != nil {
			t.Fatal(err)
		}
		if len(b.Records) == 0 {
			return out
		}
		for _, r := range b.Records {
			out = append(out, string(r))
		}
		s.Commit(b, len(b.Records))
	}
}

func TestRecordsComeOutInOrderAcrossSegmentsAndARestart(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir, Options{MaxBytes: 32 << 10}) // 2 KB a segment
	add(t, s, 0, 500)
	s = open(t, dir, Options{MaxBytes: 32 << 10}) // no Close: the process died
	add(t, s, 500, 1000)
	if st := s.Stats(); st.Records != 1000 {
		t.Fatalf("%d records waiting, want 1000", st.Records)
	}
	got := drain(t, s, 7)
	if len(got) != 1000 {
		t.Fatalf("%d records came out, want 1000", len(got))
	}
	for i, r := range got {
		if r != fmt.Sprintf("record-%06d", i) {
			t.Fatalf("record %d is %q", i, r)
		}
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 0 || !s.Empty() {
		t.Errorf("an empty spool leaves files: %v", files)
	}
}

func TestWhatIsNotCommittedStays(t *testing.T) {
	s := open(t, t.TempDir(), Options{})
	add(t, s, 0, 10)
	b, _ := s.Peek(10)
	s.Commit(b, 4)
	if got := drain(t, s, 100); len(got) != 6 || got[0] != "record-000004" {
		t.Fatalf("after committing 4 of 10: %v", got)
	}
}

// Every record is accounted for: read, or counted as dropped.
func TestAFullSpoolGivesUpTheOldestAndCountsThem(t *testing.T) {
	dir := t.TempDir()
	const limit = 32 << 10
	s := open(t, dir, Options{MaxBytes: limit})
	add(t, s, 0, 10000)
	var onDisk int64
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, f := range files {
		fi, _ := os.Stat(f)
		onDisk += fi.Size()
	}
	if onDisk > limit {
		t.Errorf("%d bytes on disk, above the limit of %d", onDisk, limit)
	}
	st := s.Stats()
	got := drain(t, s, 100)
	if st.DroppedFull == 0 || int(st.DroppedFull)+len(got) != 10000 {
		t.Errorf("%d read and %d counted as dropped, of 10000", len(got), st.DroppedFull)
	}
	if got[len(got)-1] != "record-009999" || len(got) < 1000 {
		t.Errorf("kept %d records up to %q: the newest must stay, and nearly the whole limit be used", len(got), got[len(got)-1])
	}
}

// The segment being sent is the oldest, so it is the one a full spool gives
// up: what was sent of it is not a loss.
func TestARecordSentWhileItsSegmentGoesIsNotCountedAsLost(t *testing.T) {
	s := open(t, t.TempDir(), Options{MaxBytes: 32 << 10})
	add(t, s, 0, 100)
	b, _ := s.Peek(50)
	add(t, s, 100, 10000) // pushes the first segment out
	before := s.Stats().DroppedFull
	s.Commit(b, 30)
	st := s.Stats()
	if st.DroppedFull < before {
		t.Error("the count of dropped records went down: a counter may only grow")
	}
	if got := len(drain(t, s, 100)); int(st.DroppedFull)+got+30 != 10000 {
		t.Errorf("30 sent, %d read, %d counted as dropped, of 10000", got, st.DroppedFull)
	}
}

func TestOldRecordsExpire(t *testing.T) {
	s := open(t, t.TempDir(), Options{MaxAge: 30 * time.Millisecond})
	add(t, s, 0, 5)
	time.Sleep(50 * time.Millisecond)
	add(t, s, 5, 7)
	if st := s.Stats(); st.DroppedAge != 5 || st.Records != 2 {
		t.Errorf("%+v, want 5 expired and 2 waiting", st)
	}
}

// A crash in the middle of a write leaves half a line. Nobody was told it was
// kept; it must not reach the reader, nor stick to the next record.
func TestAnUnfinishedRecordIsCutOff(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir, Options{})
	add(t, s, 0, 3)
	files, _ := filepath.Glob(filepath.Join(dir, "*.seg"))
	f, err := os.OpenFile(files[0], os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("record-00")
	_ = f.Close()
	s = open(t, dir, Options{})
	add(t, s, 3, 5)
	if got := strings.Join(drain(t, s, 10), " "); got != "record-000000 record-000001 record-000002 record-000003 record-000004" {
		t.Errorf("came out: %s", got)
	}
}

func TestARecordThatCanNeverFitIsRefused(t *testing.T) {
	s := open(t, t.TempDir(), Options{MaxBytes: 1024})
	add(t, s, 0, 3)
	if err := s.Append(make([]byte, 2000)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("err = %v", err)
	}
	if n := len(drain(t, s, 10)); n != 3 {
		t.Errorf("refusing one record cost %d others", 3-n)
	}
}

func TestADirectoryThatCannotBeWrittenIsAnErrorAtOnce(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(filepath.Join(file, "spool"), Options{}); err == nil {
		t.Error("no error for a directory that cannot be made")
	}
}

// The driver runs with 64 MB of memory. Going past the limit used to read and
// rewrite the whole spool for every record.
func TestAFullSpoolCostsNoMemory(t *testing.T) {
	s := open(t, t.TempDir(), Options{MaxBytes: 8 << 20})
	rec := []byte(strings.Repeat("x", 140))
	for s.Stats().DroppedFull == 0 {
		if err := s.Append(rec); err != nil {
			t.Fatal(err)
		}
	}
	const n = 20000
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	t0 := time.Now()
	for i := 0; i < n; i++ {
		if err := s.Append(rec); err != nil {
			t.Fatal(err)
		}
	}
	took := time.Since(t0)
	runtime.ReadMemStats(&b)
	if per := (b.TotalAlloc - a.TotalAlloc) / n; per > 4096 {
		t.Errorf("%d bytes allocated per record on a full spool", per)
	}
	if took > 10*time.Second {
		t.Errorf("%d records took %v on a full spool", n, took)
	}
	t.Logf("full spool: %v per record", took/n)
}
