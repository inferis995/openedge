// Package shiftlog is the shift logbook (giornale di turno, registro
// elettronico di centrale) and its shift handover (docs/modules/SHIFT_LOG.md).
//
// An entry is never changed nor removed: a trigger refuses UPDATE, DELETE and
// TRUNCATE (internal/db, MigrateShiftLogSOE). A correction is a new entry that
// names the one it corrects; the incoming operator's acknowledgement of a
// handover is a new entry that names the handover. Every entry carries its
// organization's sequence number, the hash of the entry before it and its
// own hash, sha256(prev_hash || canonical entry): the first entry whose hash,
// link or number does not hold is the first one changed, removed or inserted
// behind the platform's back. The walk reuses the audit trail's verifier
// vocabulary (internal/compliance/chain), and each entry is also written to
// the audit trail with its hash, so the logbook is anchored in the signed
// anchors of the Compliance pack as well.
package shiftlog

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/chain"
)

// Kinds of entry.
const (
	KindNote       = "note"       // written by an operator
	KindAuto       = "auto"       // written by the platform (an alarm, a bypass, a write)
	KindHandover   = "handover"   // the outgoing operator's handover note
	KindCorrection = "correction" // corrects the entry it names (ref_id)
	KindAck        = "ack"        // the incoming operator acknowledges a handover (ref_id)
)

// Categories an entry is filed under.
var Categories = []string{"manutenzione", "allarme", "evento", "consegna", "sicurezza", "nota"}

// LinkTypes are what an entry may point at.
var LinkTypes = []string{"alarm", "tag", "equipment", "work_order", "nc"}

// Errors of the store.
var (
	ErrNotFound = errors.New("not found")
	ErrInvalid  = errors.New("invalid entry")
	// ErrConflict: the handover is acknowledged already, or the entry
	// cannot take what was asked.
	ErrConflict = errors.New("conflict")
	// ErrSelfAck: the operator who wrote a handover cannot acknowledge it.
	ErrSelfAck = errors.New("the operator who wrote the handover cannot acknowledge it: the incoming operator does")
)

// Format names the canonical form; it is its first line.
const Format = "openedge-shiftlog-v1"

// Link points an entry at something of the plant.
type Link struct {
	Type  string `json:"type"`
	ID    int64  `json:"id"`
	Label string `json:"label,omitempty"`
}

// Entry is one entry of the logbook.
type Entry struct {
	ID         int64      `json:"id"`
	Seq        int64      `json:"seq"`
	Kind       string     `json:"kind"`
	Category   string     `json:"category"`
	SiteID     *int       `json:"site_id,omitempty"`
	ShiftID    *int       `json:"shift_id,omitempty"`
	ShiftName  string     `json:"shift_name"`
	ShiftStart *time.Time `json:"shift_start,omitempty"`
	Text       string     `json:"text"`
	Links      []Link     `json:"links"`
	OpenItems  []string   `json:"open_items"`
	// RefID: the entry corrected (correction) or the handover acknowledged (ack).
	RefID *int64 `json:"ref_id,omitempty"`
	// Source names the event behind an automatic entry ("alarm:12:ack").
	Source string `json:"source,omitempty"`
	// Via: web, mcp, api or system.
	Via        string    `json:"via"`
	AuthorID   *int      `json:"author_id,omitempty"`
	Author     string    `json:"author"`
	OccurredAt time.Time `json:"occurred_at"`
	At         time.Time `json:"at"`
	PrevHash   string    `json:"prev_hash"`
	Hash       string    `json:"hash"`

	// Read side, not hashed: the corrections of this entry and, for a
	// handover, its acknowledgement.
	CorrectedBy []int64  `json:"corrected_by,omitempty"`
	Ack         *AckInfo `json:"ack,omitempty"`
	SiteName    string   `json:"site_name,omitempty"`
}

// AckInfo is a handover's acknowledgement.
type AckInfo struct {
	EntryID int64     `json:"entry_id"`
	By      string    `json:"by"`
	At      time.Time `json:"at"`
	Comment string    `json:"comment,omitempty"`
}

// timeText is a time as the canonical form writes it: UTC, microseconds
// (what PostgreSQL keeps).
func timeText(t time.Time) string {
	return t.UTC().Truncate(time.Microsecond).Format("2006-01-02T15:04:05.000000Z")
}

func field(b *strings.Builder, name, v string, null bool) {
	b.WriteString(name)
	b.WriteByte('=')
	if null {
		b.WriteString("-\n")
		return
	}
	b.WriteString(strconv.Itoa(len(v)))
	b.WriteByte(':')
	b.WriteString(v)
	b.WriteByte('\n')
}

func intText(p *int) (string, bool) {
	if p == nil {
		return "", true
	}
	return strconv.Itoa(*p), false
}

// Canonical is the entry's canonical form: name=length:value lines (as the
// audit trail's), so no value can pass for a field boundary. Links and open
// items are the JSON Go writes of the typed values, not the stored JSONB
// text, so the form does not depend on how the database prints them.
func Canonical(org int, e *Entry) []byte {
	var b strings.Builder
	b.WriteString(Format)
	b.WriteByte('\n')
	field(&b, "org", strconv.Itoa(org), false)
	field(&b, "seq", strconv.FormatInt(e.Seq, 10), false)
	field(&b, "kind", e.Kind, false)
	field(&b, "category", e.Category, false)
	v, null := intText(e.SiteID)
	field(&b, "site", v, null)
	v, null = intText(e.ShiftID)
	field(&b, "shift", v, null)
	field(&b, "shift_name", e.ShiftName, false)
	if e.ShiftStart != nil {
		field(&b, "shift_start", timeText(*e.ShiftStart), false)
	} else {
		field(&b, "shift_start", "", true)
	}
	field(&b, "text", e.Text, false)
	links := e.Links
	if links == nil {
		links = []Link{}
	}
	lj, _ := json.Marshal(links)
	field(&b, "links", string(lj), false)
	items := e.OpenItems
	if items == nil {
		items = []string{}
	}
	ij, _ := json.Marshal(items)
	field(&b, "open_items", string(ij), false)
	if e.RefID != nil {
		field(&b, "ref", strconv.FormatInt(*e.RefID, 10), false)
	} else {
		field(&b, "ref", "", true)
	}
	field(&b, "source", e.Source, false)
	field(&b, "via", e.Via, false)
	v, null = intText(e.AuthorID)
	field(&b, "author_id", v, null)
	field(&b, "author", e.Author, false)
	field(&b, "occurred_at", timeText(e.OccurredAt), false)
	field(&b, "at", timeText(e.At), false)
	return []byte(b.String())
}

// Hash is sha256(prev || canonical) in hex.
func Hash(prev string, org int, e *Entry) string {
	h := sha256.New()
	h.Write([]byte(prev))
	h.Write(Canonical(org, e))
	return hex.EncodeToString(h.Sum(nil))
}

// Verify walks entries in sequence order from the start of the chain: the
// number of entries checked and the first broken link (nil: intact).
func Verify(org int, entries []Entry) (int64, *chain.Break) {
	prevSeq, prevHash := int64(0), chain.GenesisHash
	var n int64
	for i := range entries {
		e := &entries[i]
		n++
		switch {
		case e.Seq != prevSeq+1:
			return n, &chain.Break{Seq: e.Seq, ID: e.ID, Kind: chain.BrokenSequence,
				Expected: strconv.FormatInt(prevSeq+1, 10), Found: strconv.FormatInt(e.Seq, 10)}
		case e.PrevHash != prevHash:
			return n, &chain.Break{Seq: e.Seq, ID: e.ID, Kind: chain.BrokenLink, Expected: prevHash, Found: e.PrevHash}
		}
		if got := Hash(e.PrevHash, org, e); got != e.Hash {
			return n, &chain.Break{Seq: e.Seq, ID: e.ID, Kind: chain.BrokenHash, Expected: got, Found: e.Hash}
		}
		prevSeq, prevHash = e.Seq, e.Hash
	}
	return n, nil
}

func validCategory(c string) bool {
	for _, x := range Categories {
		if x == c {
			return true
		}
	}
	return false
}

func validLinkType(t string) bool {
	for _, x := range LinkTypes {
		if x == t {
			return true
		}
	}
	return false
}
