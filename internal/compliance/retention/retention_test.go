package retention

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv("JWT_SECRET") == "" {
		_ = os.Setenv("JWT_SECRET", "test-secret-key-minimum-32-characters-long")
	}
	os.Exit(m.Run())
}

func day(d int) time.Time       { return time.Date(2026, 1, d, 0, 0, 0, 0, time.UTC) }
func tp(t time.Time) *time.Time { return &t }

// What a policy may delete: everything before the cutoff, minus the
// active holds of its class (and, for history, of the tag).
func TestPurgeIntervalsWithLegalHold(t *testing.T) {
	cutoff := day(20)
	holds := []Hold{
		{ID: 1, DataClass: ClassHistory, TagIDs: []int{7}, From: tp(day(5)), To: tp(day(10))},
		{ID: 2, DataClass: ClassHistory, TagIDs: []int{7}, From: tp(day(15))}, // open-ended
		{ID: 3, DataClass: ClassReports, From: tp(day(1)), To: tp(day(2))},
		{ID: 4, DataClass: ClassHistory, TagIDs: []int{8}, ReleasedAt: tp(day(3))}, // released
	}
	got := PurgeIntervals(ClassHistory, 7, cutoff, holds)
	want := []Interval{{To: day(5)}, {From: day(10), To: day(15)}}
	if len(got) != len(want) {
		t.Fatalf("tag 7: %+v", got)
	}
	for i := range want {
		if !got[i].From.Equal(want[i].From) || !got[i].To.Equal(want[i].To) {
			t.Fatalf("tag 7: %+v, want %+v", got, want)
		}
	}
	for _, ts := range []time.Time{day(1), day(4), day(10), day(14)} {
		if !Selectable(ts, got) {
			t.Errorf("%s must go", ts)
		}
	}
	for _, ts := range []time.Time{day(5), day(9), day(15), day(19), day(20), day(25)} {
		if Selectable(ts, got) {
			t.Errorf("%s must stay", ts)
		}
	}
	// Another tag, a released hold: everything before the cutoff.
	if got := PurgeIntervals(ClassHistory, 8, cutoff, holds); len(got) != 1 || !got[0].From.IsZero() || !got[0].To.Equal(cutoff) {
		t.Fatalf("tag 8: %+v", got)
	}
	// A hold on every class holds history too; one without tags holds all tags.
	all := []Hold{{DataClass: ClassAll}}
	if got := PurgeIntervals(ClassHistory, 9, cutoff, all); len(got) != 0 {
		t.Fatalf("held everything: %+v", got)
	}
	if got := PurgeIntervals(ClassAudit, 0, cutoff, holds); len(got) != 1 {
		t.Fatalf("a history hold does not hold the audit trail: %+v", got)
	}
}

// The audit trail is purged as a prefix: it stops at the first record a
// hold covers or that is too recent.
func TestAuditPrefix(t *testing.T) {
	times := []time.Time{day(1), day(2), day(6), day(3), day(25)}
	ivs := PurgeIntervals(ClassAudit, 0, day(20), []Hold{{DataClass: ClassAudit, From: tp(day(5)), To: tp(day(7))}})
	if got := AuditPrefix(11, times, ivs); got != 12 {
		t.Fatalf("through %d, want 12", got)
	}
	if got := AuditPrefix(11, times[4:], ivs); got != 10 {
		t.Fatalf("nothing old enough: %d", got)
	}
}

// An archive verifies on its own; a changed file or manifest does not.
func TestArchiveSignedManifest(t *testing.T) {
	m := &Manifest{OrgID: 1, DataClass: ClassHistory, Cutoff: "2026-01-20T00:00:00Z"}
	data, sha, sig, err := BuildArchive(m, []archiveFile{{name: "tag_history-7.jsonl", data: []byte("{\"value\":1}\n"), rows: 1}})
	if err != nil || len(sha) != 64 || sig == "" {
		t.Fatalf("%v %s", err, sha)
	}
	chk, err := VerifyArchive(data)
	if err != nil || !chk.OK || !chk.SignatureValid || chk.Rows != 1 || chk.Files != 1 {
		t.Fatalf("intact: %+v %v", chk, err)
	}
	tampered := rewrite(t, data, "records/tag_history-7.jsonl", []byte("{\"value\":2}\n"))
	if chk, _ := VerifyArchive(tampered); chk.OK || chk.SignatureValid != true || len(chk.Problems) != 1 {
		t.Fatalf("changed file: %+v", chk)
	}
	tampered = rewrite(t, data, "manifest.json", []byte(`{"format":"openedge-archive-v1","org_id":2,"files":[]}`))
	if chk, _ := VerifyArchive(tampered); chk.OK || chk.SignatureValid {
		t.Fatalf("changed manifest: %+v", chk)
	}
}

func rewrite(t *testing.T, data []byte, name string, content []byte) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range zr.File {
		w, _ := zw.Create(f.Name)
		if f.Name == name {
			_, _ = w.Write(content)
			continue
		}
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		_, _ = w.Write(b)
	}
	_ = zw.Close()
	return buf.Bytes()
}

func TestDayDigest(t *testing.T) {
	a := map[int]TagDay{1: {Rows: 2, Min: 1, Max: 2, First: "f", Last: "l", RowsSHA: "x"}, 2: {Rows: 1}}
	b := map[int]TagDay{2: {Rows: 1}, 1: {Rows: 2, Min: 1, Max: 2, First: "f", Last: "l", RowsSHA: "x"}}
	if DayDigest(a) != DayDigest(b) {
		t.Fatal("order of the map must not matter")
	}
	b[1] = TagDay{Rows: 2, Min: 1, Max: 2, First: "f", Last: "l", RowsSHA: "y"}
	if DayDigest(a) == DayDigest(b) {
		t.Fatal("a changed row must change the digest")
	}
}
