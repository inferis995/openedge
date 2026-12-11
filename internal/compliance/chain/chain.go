// Package chain verifies the tamper-evident audit trail (docs/modules/COMPLIANCE.md).
//
// Every audit_logs row carries its organization's sequence number, the hash
// of the record before it and its own hash, sha256(prev_hash || canonical),
// computed by the database when the row is written (internal/db,
// MigrateCompliance). This package recomputes the same canonical form from
// the stored values, in Go, and walks a chain: the first record whose hash,
// link or sequence number does not hold is the first broken link.
//
// The canonical form is a list of name=value lines, each value prefixed by
// its length in bytes (name=-  for a NULL), so no value can be made to look
// like a field boundary:
//
//	openedge-audit-v1
//	org=1:2
//	seq=2:17
//	…
//	details=14:{"org_id": 2}
//
// time is the stored timestamp as YYYY-MM-DDTHH:MM:SS.ffffff, details the
// JSON as PostgreSQL prints a jsonb (keys ordered, one space after ':' and
// ','), which is what both sides read.
package chain

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
)

// Format names the canonical form; it is its first line.
const Format = "openedge-audit-v1"

// GenesisHash is the prev_hash of the first record of a chain.
const GenesisHash = "0000000000000000000000000000000000000000000000000000000000000000"

// Record is one audit record as stored, its values as text (nil for NULL).
type Record struct {
	ID          int64
	Org         int // 0: no organization (the platform's own chain)
	Seq         int64
	Time        *string
	UserID      *string
	Username    *string
	Action      *string
	IP          *string
	UserAgent   *string
	Success     *string // "true", "false" or nil
	PreExisting bool
	Details     *string
	PrevHash    string
	Hash        string
}

func field(b *strings.Builder, name string, v *string) {
	b.WriteString(name)
	b.WriteByte('=')
	if v == nil {
		b.WriteString("-\n")
		return
	}
	b.WriteString(strconv.Itoa(len(*v)))
	b.WriteByte(':')
	b.WriteString(*v)
	b.WriteByte('\n')
}

func str(s string) *string { return &s }

// Canonical is the record's canonical form, the bytes its hash covers after
// the previous hash.
func Canonical(r *Record) []byte {
	var b strings.Builder
	b.WriteString(Format)
	b.WriteByte('\n')
	field(&b, "org", str(strconv.Itoa(r.Org)))
	field(&b, "seq", str(strconv.FormatInt(r.Seq, 10)))
	field(&b, "id", str(strconv.FormatInt(r.ID, 10)))
	field(&b, "time", r.Time)
	field(&b, "user_id", r.UserID)
	field(&b, "username", r.Username)
	field(&b, "action", r.Action)
	field(&b, "ip", r.IP)
	field(&b, "user_agent", r.UserAgent)
	field(&b, "success", r.Success)
	pre := "false"
	if r.PreExisting {
		pre = "true"
	}
	field(&b, "pre_existing", &pre)
	field(&b, "details", r.Details)
	return []byte(b.String())
}

// Hash is sha256(prev || canonical(r)) in hex.
func Hash(prev string, r *Record) string {
	h := sha256.New()
	h.Write([]byte(prev))
	h.Write(Canonical(r))
	return hex.EncodeToString(h.Sum(nil))
}

// Problem kinds of a broken link.
const (
	BrokenHash     = "hash_mismatch"   // the record's content does not give its stored hash: it was changed
	BrokenLink     = "link_mismatch"   // its prev_hash is not the previous record's hash: a record was removed or replaced
	BrokenSequence = "sequence_gap"    // a sequence number is missing or repeated
	BrokenHead     = "head_mismatch"   // the chain ends before the head the database recorded: records at the end were removed
	BrokenAnchor   = "anchor_mismatch" // a signed anchor names a hash the chain no longer has
)

// Break is the first broken link of a chain.
type Break struct {
	Seq      int64  `json:"seq"`
	ID       int64  `json:"id"`
	Kind     string `json:"kind"`
	Expected string `json:"expected,omitempty"`
	Found    string `json:"found,omitempty"`
}

// Walker checks a chain record by record, in sequence order.
type Walker struct {
	prevHash string
	prevSeq  int64
	Checked  int64
	Broken   *Break
}

// NewWalker starts a walk after the record (seq, hash): (0, GenesisHash) for
// a whole chain, the purge anchor for one whose beginning was archived.
func NewWalker(afterSeq int64, afterHash string) *Walker {
	return &Walker{prevSeq: afterSeq, prevHash: afterHash}
}

// Next checks the next record. It returns false once a link is broken:
// what follows a broken link proves nothing.
func (w *Walker) Next(r *Record) bool {
	if w.Broken != nil {
		return false
	}
	w.Checked++
	switch {
	case r.Seq != w.prevSeq+1:
		w.Broken = &Break{Seq: r.Seq, ID: r.ID, Kind: BrokenSequence,
			Expected: strconv.FormatInt(w.prevSeq+1, 10), Found: strconv.FormatInt(r.Seq, 10)}
	case r.PrevHash != w.prevHash:
		w.Broken = &Break{Seq: r.Seq, ID: r.ID, Kind: BrokenLink, Expected: w.prevHash, Found: r.PrevHash}
	default:
		if got := Hash(r.PrevHash, r); got != r.Hash {
			w.Broken = &Break{Seq: r.Seq, ID: r.ID, Kind: BrokenHash, Expected: got, Found: r.Hash}
		}
	}
	if w.Broken != nil {
		return false
	}
	w.prevSeq, w.prevHash = r.Seq, r.Hash
	return true
}

// Last is the last record checked: its sequence number and hash.
func (w *Walker) Last() (int64, string) { return w.prevSeq, w.prevHash }

// Finish compares the end of the walk with the head the database recorded.
func (w *Walker) Finish(headSeq int64, headHash string) {
	if w.Broken != nil {
		return
	}
	if w.prevSeq != headSeq || w.prevHash != headHash {
		w.Broken = &Break{Seq: w.prevSeq + 1, Kind: BrokenHead,
			Expected: strconv.FormatInt(headSeq, 10) + ":" + headHash, Found: strconv.FormatInt(w.prevSeq, 10) + ":" + w.prevHash}
	}
}

// Verify walks a whole slice: a convenience for tests and small chains.
func Verify(afterSeq int64, afterHash string, records []Record) (int64, *Break) {
	w := NewWalker(afterSeq, afterHash)
	for i := range records {
		if !w.Next(&records[i]) {
			break
		}
	}
	return w.Checked, w.Broken
}
