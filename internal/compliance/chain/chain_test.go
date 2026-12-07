package chain

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	// The signing key is derived from it (internal/compliance/signer).
	if os.Getenv("JWT_SECRET") == "" {
		_ = os.Setenv("JWT_SECRET", "test-secret-key-minimum-32-characters-long")
	}
	os.Exit(m.Run())
}

func s(v string) *string { return &v }

func record(seq int64, action string) Record {
	return Record{ID: seq + 100, Org: 2, Seq: seq, Time: s("2026-12-07T10:00:00.123456"), UserID: s("4"), Username: s("alice"),
		Action: s(action), IP: s("10.0.0.1"), UserAgent: s("ua"), Success: s("true"), Details: s(`{"org_id": 2, "tag_id": 7}`)}
}

func chainOf(n int) []Record {
	prev := GenesisHash
	out := make([]Record, n)
	for i := range out {
		r := record(int64(i+1), "tag.write")
		r.PrevHash = prev
		r.Hash = Hash(prev, &r)
		prev = r.Hash
		out[i] = r
	}
	return out
}

// The canonical form: every field length-prefixed, NULL distinct from
// empty, the format line first.
func TestCanonicalForm(t *testing.T) {
	r := record(17, "tag.write")
	r.UserAgent = nil
	r.IP = s("")
	got := string(Canonical(&r))
	want := "openedge-audit-v1\norg=1:2\nseq=2:17\nid=3:117\ntime=26:2026-12-07T10:00:00.123456\nuser_id=1:4\n" +
		"username=5:alice\naction=9:tag.write\nip=0:\nuser_agent=-\nsuccess=4:true\npre_existing=5:false\n" +
		"details=26:{\"org_id\": 2, \"tag_id\": 7}\n"
	if got != want {
		t.Fatalf("canonical form:\n%q\nwant\n%q", got, want)
	}
	// Lengths are bytes: an accented name is longer than it looks.
	r.Username = s("élise")
	if !strings.Contains(string(Canonical(&r)), "username=6:élise\n") {
		t.Error("length must count bytes")
	}
}

// A value cannot be made to look like a field boundary: moving text from
// one field to the next changes the canonical form.
func TestCanonicalIsUnambiguous(t *testing.T) {
	a, b := record(1, "x"), record(1, "x")
	a.Username, a.Action = s("al"), s("ice\naction=1:x")
	b.Username, b.Action = s("al\naction=1:x"), s("ice")
	if bytes.Equal(Canonical(&a), Canonical(&b)) {
		t.Fatal("two different records with the same canonical form")
	}
	n, e := record(1, "x"), record(1, "x")
	n.Details, e.Details = nil, s("")
	if Hash(GenesisHash, &n) == Hash(GenesisHash, &e) {
		t.Fatal("NULL and empty must differ")
	}
}

func TestWalkerAcceptsAnIntactChain(t *testing.T) {
	c := chainOf(50)
	checked, broken := Verify(0, GenesisHash, c)
	if broken != nil || checked != 50 {
		t.Fatalf("intact chain: checked %d, broken %+v", checked, broken)
	}
	w := NewWalker(0, GenesisHash)
	for i := range c {
		w.Next(&c[i])
	}
	w.Finish(50, c[49].Hash)
	if w.Broken != nil {
		t.Fatalf("head: %+v", w.Broken)
	}
}

// Each kind of tampering is found at the record where it happened.
func TestWalkerPinpointsTheFirstBrokenLink(t *testing.T) { //nolint:gocyclo // one case per kind of tampering
	t.Run("a changed record", func(t *testing.T) {
		c := chainOf(20)
		c[11].Details = s(`{"org_id": 2, "tag_id": 8}`)
		_, b := Verify(0, GenesisHash, c)
		if b == nil || b.Seq != 12 || b.Kind != BrokenHash || b.ID != 112 {
			t.Fatalf("got %+v", b)
		}
	})
	t.Run("a changed record with its hash recomputed", func(t *testing.T) {
		c := chainOf(20)
		c[11].Success = s("false")
		c[11].Hash = Hash(c[11].PrevHash, &c[11])
		_, b := Verify(0, GenesisHash, c)
		if b == nil || b.Seq != 13 || b.Kind != BrokenLink {
			t.Fatalf("got %+v", b)
		}
	})
	t.Run("a removed record", func(t *testing.T) {
		c := chainOf(20)
		c = append(c[:5], c[6:]...)
		_, b := Verify(0, GenesisHash, c)
		if b == nil || b.Seq != 7 || b.Kind != BrokenSequence {
			t.Fatalf("got %+v", b)
		}
	})
	t.Run("two records swapped", func(t *testing.T) {
		c := chainOf(20)
		c[3], c[4] = c[4], c[3]
		_, b := Verify(0, GenesisHash, c)
		if b == nil || b.Seq != 5 || b.Kind != BrokenSequence {
			t.Fatalf("got %+v", b)
		}
	})
	t.Run("records removed at the end", func(t *testing.T) {
		c := chainOf(20)
		w := NewWalker(0, GenesisHash)
		for i := range c[:17] {
			w.Next(&c[i])
		}
		w.Finish(20, c[19].Hash)
		if w.Broken == nil || w.Broken.Kind != BrokenHead || w.Broken.Seq != 18 {
			t.Fatalf("got %+v", w.Broken)
		}
	})
	t.Run("a chain resumed after a purge", func(t *testing.T) {
		c := chainOf(20)
		if _, b := Verify(9, c[8].Hash, c[9:]); b != nil {
			t.Fatalf("purged prefix: %+v", b)
		}
		if _, b := Verify(9, GenesisHash, c[9:]); b == nil || b.Kind != BrokenLink {
			t.Fatalf("a purged chain without its anchor must break: %+v", b)
		}
	})
}
