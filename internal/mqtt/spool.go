package mqtt

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync/atomic"
	"unicode/utf8"

	"github.com/ralph/industrial-edge-middleware/internal/spool"
)

// Spool is the disk buffer that keeps samples alive while the broker is not.
//
// # THE DEFECT IT REMOVES
//
// A driver reads the PLC on a fixed tick and publishes over MQTT. When the
// broker was unreachable — network down, container restarted, maintenance —
// that sample went into paho's in-memory queue, which starts from a volatile
// store: on process restart it was gone. What remained in the historian was a
// hole, and a hole in the history is the first thing a shift supervisor
// notices and the one thing there is no excuse for.
//
// # WHY REPLAY WORKS AT ALL, WHICH IS NOT OBVIOUS
//
// The timestamp is not stamped when the row is written to the database. The
// driver stamps it when it READS the PLC and carries it in the payload (`ts`),
// and the historian writes that value into the `time` column. So a sample held
// on disk for twenty minutes and resent afterwards lands in the history at the
// instant it was read, not at the instant it was resent. Without that property
// store-and-forward would draw a wrong curve instead of a gap, which is worse
// than the gap.
//
// # FORMAT
//
// One JSON record per line in the segments of internal/spool, which has the
// rules on size, order and crashes. A line that cannot be parsed is skipped
// and counted, without stopping the rest.
//
// # DURABILITY, STATED RATHER THAN IMPLIED
//
// There is no fsync per line: at a thousand samples a second it would cost
// more than reading the PLC. The file is appended and left to the page cache,
// which survives the death of the process and of the container, and survives a
// clean reboot. It does NOT survive a sudden power loss — there the last
// seconds go. That is the right trade for telemetry, and it belongs in writing.
type Spool struct {
	disk *spool.Spool
	// refused counts records larger than the spool, corrupt the unreadable
	// lines skipped during replay.
	refused, corrupt atomic.Uint64
}

// SpooledMessage is one message waiting to go out.
type SpooledMessage struct {
	Topic    string
	QoS      byte
	Retained bool
	Payload  string
}

// spooledLine is a SpooledMessage on disk. A payload that is not text goes in
// Binary: JSON would replace the bytes it cannot represent.
type spooledLine struct {
	Topic    string `json:"t"`
	QoS      byte   `json:"q"`
	Retained bool   `json:"r"`
	Payload  string `json:"p,omitempty"`
	Binary   []byte `json:"b,omitempty"`
}

// DefaultSpoolMaxBytes is the ceiling past which the oldest records are
// dropped: about 350,000 samples, which is an hour of a gateway that sends a
// hundred values a second.
const DefaultSpoolMaxBytes = spool.DefaultMaxBytes

// NewSpool opens (or creates) the spool. What is there is kept: that is the
// normal case on restart after an outage, and exactly what this is for.
//
// path is the name the spool had when it was a single file; the segments are
// in path + ".d", and a file left by an earlier version is replayed first.
func NewSpool(path string, maxBytes int64) (*Spool, error) {
	dir := path + ".d"
	if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("creating the spool directory: %w", err)
		}
		if err := os.Rename(path, filepath.Join(dir, "0000000000000000.seg")); err != nil {
			return nil, fmt.Errorf("taking over the spool of an earlier version: %w", err)
		}
	}
	d, err := spool.Open(dir, spool.Options{MaxBytes: maxBytes})
	if err != nil {
		return nil, err
	}
	return &Spool{disk: d}, nil
}

// Add queues a message on disk.
//
// When the record does not fit under the ceiling, the oldest are dropped until
// it does. The oldest rather than the newest, because when the link returns the
// first thing anyone needs is the state of the plant NOW; the lost stretch of
// history is recorded in the counter, so the gap is declared instead of silent.
func (s *Spool) Add(m SpooledMessage) error {
	l := spooledLine{Topic: m.Topic, QoS: m.QoS, Retained: m.Retained, Payload: m.Payload}
	if !utf8.ValidString(m.Payload) {
		l.Payload, l.Binary = "", []byte(m.Payload)
	}
	line, err := json.Marshal(l)
	if err != nil {
		return fmt.Errorf("encoding spooled message: %w", err)
	}
	before := s.disk.Stats().DroppedFull
	if err := s.disk.Append(line); err != nil {
		if errors.Is(err, spool.ErrTooLarge) {
			s.refused.Add(1)
		}
		return err
	}
	if before == 0 && s.disk.Stats().DroppedFull > 0 {
		log.Printf("[MQTT] store-and-forward: the spool is full (%d MB): the oldest samples are being dropped, and will be missing from the history. SPOOL_MAX_BYTES sets the limit",
			s.disk.MaxBytes()>>20)
	}
	return nil
}

// Drain resends the messages in the order they were written, one at a time.
//
// send is called for every record. On the first error the replay stops and
// EVERYTHING not yet sent stays on disk: that is the difference between a
// buffer and a hole. Stopping also keeps a broker that has only just come back
// from being hammered into falling over again.
//
// A record leaves the disk only after send has succeeded, so a crash
// mid-replay produces duplicates, not losses: the historian does not write a
// sample it already has, and a missing point nobody can write again.
func (s *Spool) Drain(send func(SpooledMessage) error) error {
	for {
		more, err := s.drainWindow(100, func(msgs []SpooledMessage) (int, error) {
			for i, m := range msgs {
				if err := send(m); err != nil {
					return i, err
				}
			}
			return len(msgs), nil
		})
		if err != nil || !more {
			return err
		}
	}
}

// drainWindow hands the oldest n messages to send, which returns how many of
// them, from the first, have arrived: those leave the disk. more is false once
// the spool is empty. New messages can be added meanwhile.
func (s *Spool) drainWindow(n int, send func([]SpooledMessage) (int, error)) (more bool, err error) {
	b, err := s.disk.Peek(n)
	if err != nil {
		return false, err
	}
	if len(b.Records) == 0 {
		return false, nil
	}
	msgs := make([]SpooledMessage, 0, len(b.Records))
	at := make([]int, 0, len(b.Records)) // where in the batch each message was
	for i, line := range b.Records {
		var l spooledLine
		if json.Unmarshal(line, &l) != nil {
			s.corrupt.Add(1)
			continue
		}
		m := SpooledMessage{Topic: l.Topic, QoS: l.QoS, Retained: l.Retained, Payload: l.Payload}
		if l.Binary != nil {
			m.Payload = string(l.Binary)
		}
		msgs, at = append(msgs, m), append(at, i)
	}
	sent, err := 0, error(nil)
	if len(msgs) > 0 {
		sent, err = send(msgs)
	}
	if sent >= len(msgs) {
		s.disk.Commit(b, len(b.Records))
		return true, err
	}
	s.disk.Commit(b, at[sent])
	return true, err
}

// Empty says whether nothing is waiting.
func (s *Spool) Empty() bool { return s.disk.Empty() }

// Stats reports the spool state: bytes waiting, records dropped for a full
// spool, unreadable lines skipped.
func (s *Spool) Stats() (pendingBytes int64, dropped, corrupt uint64) {
	st := s.disk.Stats()
	return st.Bytes, uint64(max(0, st.DroppedFull)) + s.refused.Load(), s.corrupt.Load()
}
