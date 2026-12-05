package bacnet

import (
	"encoding/hex"
	"testing"
	"time"
)

// Vectors encoded by BACpypes3 (an independent implementation).

func TestEncodeReadRangeByTime(t *testing.T) {
	from := time.Date(2026, 12, 5, 14, 30, 0, 0, time.UTC) // a Saturday
	got := hex.EncodeToString(EncodeReadRangeByTime(ObjectID{Type: ObjectTrendLog, Instance: 1}, from, 100, time.UTC))
	if want := "0c0500000119837ea47e0c0506b40e1e000031647f"; got != want {
		t.Fatalf("request\n got %s\nwant %s", got, want)
	}
}

func TestDecodeReadRangeACK(t *testing.T) {
	raw, _ := hex.DecodeString("0c0500000119833a05a049085e0ea47e0c0506b40e1e0a000f1e2c41ac00001f2a04000ea47e0c0506b40e1e14000f1e19011f2a04000ea47e0c0506b40e1e1e000f1e39031f2a04000ea47e0c0506b40e1e28000f1e49071f2a04000ea47e0c0506b40e1e32000f1e59fc1f2a04000ea47e0c0506b40e1f00000f1e0a05201f0ea47e0c0506b40e1f0a000f1e8e910091008f1f2a04000ea47e0c0506b40e1f14000f1e781f2a04005f6929")
	res, err := DecodeReadRangeACK(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !res.FirstItem || res.LastItem || !res.MoreItems {
		t.Errorf("flags first=%v last=%v more=%v", res.FirstItem, res.LastItem, res.MoreItems)
	}
	if !res.HasFirstSequence || res.FirstSequence != 41 {
		t.Errorf("first sequence %d (%v)", res.FirstSequence, res.HasFirstSequence)
	}
	want := []wantRecord{
		{"real", float32(21.5)}, {"boolean", true}, {"enumerated", Enumerated(3)}, {"unsigned", uint64(7)},
		{"signed", int64(-4)}, {"status", nil}, {"failure", nil}, {"null", nil},
	}
	if len(res.Records) != len(want) {
		t.Fatalf("%d records", len(res.Records))
	}
	checkRecordValues(t, res.Records, want)
	checkRecordDetails(t, res.Records)
}

type wantRecord struct {
	kind  string
	value interface{}
}

func checkRecordValues(t *testing.T, recs []LogRecord, want []wantRecord) {
	t.Helper()
	for i, w := range want {
		r := recs[i]
		if r.Kind != w.kind || r.Value != w.value {
			t.Errorf("record %d: %s %v (%T), want %s %v", i, r.Kind, r.Value, r.Value, w.kind, w.value)
		}
		if r.SequenceHint != 41+uint32(i) {
			t.Errorf("record %d: sequence %d", i, r.SequenceHint)
		}
	}
}

func checkRecordDetails(t *testing.T, recs []LogRecord) {
	t.Helper()
	first := recs[0]
	if at := first.At(time.UTC); !at.Equal(time.Date(2026, 12, 5, 14, 30, 10, 0, time.UTC)) {
		t.Errorf("first at %v", at)
	}
	if !first.HasFlags || len(first.StatusFlags) != 4 || !first.IsValue() {
		t.Errorf("first flags %v %v", first.HasFlags, first.StatusFlags)
	}
	if st := recs[5].Status; len(st) < 3 || !st[2] || st[0] || st[1] {
		t.Errorf("log status %v, want interrupted", st)
	}
	if f := recs[6]; f.ErrorClass != 0 || f.ErrorCode != 0 || f.IsValue() {
		t.Errorf("failure %d/%d", f.ErrorClass, f.ErrorCode)
	}
}

func TestDecodeReadRangeACKCountMismatch(t *testing.T) {
	// The real record of the vector above, with an item count of 2.
	raw, _ := hex.DecodeString("0c0500000119833a05a049025e0ea47e0c0506b40e1e0a000f1e2c41ac00001f2a04005f")
	if _, err := DecodeReadRangeACK(raw); err == nil {
		t.Fatal("a count that does not match the records is malformed")
	}
}

func TestDecodeLogReference(t *testing.T) {
	raw, _ := hex.DecodeString("0c0000000119553c020003e9")
	ref, err := DecodeLogReference(raw)
	if err != nil {
		t.Fatal(err)
	}
	if ref.Object != (ObjectID{Type: 0, Instance: 1}) || ref.Property != PropPresentValue || ref.Index != nil {
		t.Errorf("reference %+v", ref)
	}
	if ref.Device == nil || *ref.Device != (ObjectID{Type: 8, Instance: 1001}) {
		t.Errorf("device %v", ref.Device)
	}
}
