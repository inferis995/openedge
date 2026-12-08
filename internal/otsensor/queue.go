package otsensor

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/otwire"
)

// Queue keeps the batches on disk until core-api has them: one gzip JSON
// file per batch, named by time so the oldest goes first. Beyond its size
// the oldest batches are dropped (and counted): a sensor cut off for days
// keeps the latest traffic rather than filling its disk.
type Queue struct {
	Dir      string
	MaxBytes int64
	mu       sync.Mutex
	lost     atomic.Int64
}

// NewQueue opens (makes) the queue's directory.
func NewQueue(dir string, maxBytes int64) (*Queue, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	if maxBytes <= 0 {
		maxBytes = 512 << 20
	}
	return &Queue{Dir: dir, MaxBytes: maxBytes}, nil
}

// Put writes a batch (the queue's state goes in its stats).
func (q *Queue) Put(b *otwire.Batch) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	files, size := q.scan()
	b.Stats.QueueFiles, b.Stats.QueueBytes, b.Stats.QueueLost = len(files), size, q.lost.Load()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if err := json.NewEncoder(zw).Encode(b); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	for len(files) > 0 && size+int64(buf.Len()) > q.MaxBytes {
		if st, err := os.Stat(files[0]); err == nil {
			size -= st.Size()
		}
		_ = os.Remove(files[0])
		files = files[1:]
		q.lost.Add(1)
	}
	name := filepath.Join(q.Dir, fmt.Sprintf("%020d-%s.json.gz", time.Now().UnixNano(), b.BatchID))
	tmp := name + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, name)
}

// scan lists the batches, oldest first, and their size.
func (q *Queue) scan() ([]string, int64) {
	ents, err := os.ReadDir(q.Dir)
	if err != nil {
		return nil, 0
	}
	var out []string
	var size int64
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json.gz") {
			continue
		}
		out = append(out, filepath.Join(q.Dir, e.Name()))
		if st, err := e.Info(); err == nil {
			size += st.Size()
		}
	}
	sort.Strings(out)
	return out, size
}

// Oldest answers the oldest batch's file ("" when empty).
func (q *Queue) Oldest() string {
	q.mu.Lock()
	defer q.mu.Unlock()
	files, _ := q.scan()
	if len(files) == 0 {
		return ""
	}
	return files[0]
}

// Len answers how many batches wait.
func (q *Queue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	files, _ := q.scan()
	return len(files)
}

// Done removes a batch core-api has.
func (q *Queue) Done(file string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	_ = os.Remove(file)
}

// Reject moves a batch core-api refused for good aside (the last 20 kept
// for a person to look at).
func (q *Queue) Reject(file string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	dir := filepath.Join(q.Dir, "rejected")
	_ = os.MkdirAll(dir, 0o750)
	_ = os.Rename(file, filepath.Join(dir, filepath.Base(file)))
	ents, _ := os.ReadDir(dir)
	names := []string{}
	for _, e := range ents {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for len(names) > 20 {
		_ = os.Remove(filepath.Join(dir, names[0]))
		names = names[1:]
	}
}
