package soe

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

func at(us int) time.Time { return t0.Add(time.Duration(us) * time.Microsecond) }

func TestSortUsesSourceTimeOverArrival(t *testing.T) {
	list := []Event{
		// Arrived first, but the device stamped it later.
		{ID: 1, Kind: KindState, Tag: "CB2", Ts: at(5_000), TsSource: true, Received: at(40_000)},
		// Arrived last over a slow link, happened first.
		{ID: 2, Kind: KindState, Tag: "CB1", Ts: at(1_250), TsSource: true, Received: at(90_000)},
		// No device time: timed on arrival.
		{ID: 3, Kind: KindState, Tag: "PUMP", Ts: at(60_000), Received: at(60_000)},
		// Same instant as CB2: the one received first comes first.
		{ID: 4, Kind: KindState, Tag: "CB3", Ts: at(5_000), TsSource: true, Received: at(30_000)},
		// An alarm at the same instant as the change that raised it comes after it.
		{ID: 5, Kind: KindAlarm, Tag: "PUMP", Ts: at(60_000), Received: at(60_000)},
	}
	Sort(list)
	want := []int64{2, 4, 1, 3, 5}
	for i, id := range want {
		if list[i].ID != id {
			t.Fatalf("order at %d: got %d, want %v (%+v)", i, list[i].ID, want, list)
		}
	}
}

func TestMarkFirstOut(t *testing.T) {
	list := []Event{
		{ID: 1, Ts: at(0)},       // burst 1, first-out
		{ID: 2, Ts: at(400)},     // 0.4 ms later
		{ID: 3, Ts: at(900_000)}, // 0.9 s after #2: same burst with a 1 s window
		{ID: 4, Ts: at(2_500_000)},
		{ID: 5, Ts: at(2_500_000)},
	}
	Mark(list, time.Second)
	wantFirst := []bool{true, false, false, true, false}
	wantBurst := []int{1, 1, 1, 2, 2}
	wantDelta := []int64{0, 400, 900_000, 0, 0}
	for i := range list {
		if list[i].FirstOut != wantFirst[i] || list[i].Burst != wantBurst[i] || list[i].DeltaUs != wantDelta[i] {
			t.Fatalf("event %d: first %v burst %d delta %d", list[i].ID, list[i].FirstOut, list[i].Burst, list[i].DeltaUs)
		}
	}
	// A narrow window splits the first burst.
	Mark(list, 100*time.Millisecond)
	if !list[2].FirstOut || list[2].Burst != 2 {
		t.Fatalf("narrow window: %+v", list[2])
	}
	// No window: every event is its own burst.
	Mark(list, 0)
	for i := range list {
		if !list[i].FirstOut || list[i].Burst != i+1 {
			t.Fatalf("no window: %+v", list[i])
		}
	}
}

func TestParsePayloadBackwardCompatible(t *testing.T) {
	rx := t0.Add(time.Minute)
	// An old driver: no sts. Timed by ts (ms), flagged as not the device's.
	s, ok := ParsePayload([]byte(`{"tag_id":7,"org_id":1,"v":true,"ts":1797069600123,"q":0}`), rx)
	if !ok || s.TsSource || s.Ts.UnixMilli() != 1797069600123 || s.Value != "1" || s.TagID != 7 {
		t.Fatalf("old payload: %+v", s)
	}
	// A payload in seconds still reads.
	if s, _ = ParsePayload([]byte(`{"tag_id":7,"v":0,"ts":1797069600}`), rx); s.Ts.Unix() != 1797069600 || s.Value != "0" {
		t.Fatalf("seconds: %+v", s)
	}
	// No time at all: the time it was received.
	if s, _ = ParsePayload([]byte(`{"tag_id":7,"v":2}`), rx); !s.Ts.Equal(rx) || s.TsSource {
		t.Fatalf("no ts: %+v", s)
	}
	// A new driver: sts in µs wins over ts.
	s, ok = ParsePayload([]byte(`{"tag_id":7,"v":false,"ts":1797069600999,"q":0,"sts":1797069600123456}`), rx)
	if !ok || !s.TsSource || s.Ts.UnixMicro() != 1797069600123456 || s.Value != "0" {
		t.Fatalf("sts: %+v", s)
	}
	if _, ok = ParsePayload([]byte(`{"v":1}`), rx); ok {
		t.Fatal("a payload without a tag")
	}
}

func TestRecorderKeepsChangesOnly(t *testing.T) {
	r := NewRecorder(nil)
	r.tags = map[int]int{7: 1}
	obs := func(raw string, retained bool) bool {
		s, _ := ParsePayload([]byte(raw), t0)
		_, keep := r.decide(s, retained)
		return keep
	}
	if obs(`{"tag_id":8,"v":1,"sts":1}`, false) {
		t.Fatal("a tag not flagged soe")
	}
	if obs(`{"tag_id":7,"v":1,"ts":1797069600000}`, true) {
		t.Fatal("a retained value is the state, not a change")
	}
	if obs(`{"tag_id":7,"v":1,"ts":1797069600100}`, false) {
		t.Fatal("the same value again")
	}
	if !obs(`{"tag_id":7,"v":0,"ts":1797069600200}`, false) {
		t.Fatal("a change")
	}
	r2 := NewRecorder(nil)
	r2.tags = map[int]int{7: 1}
	s, _ := ParsePayload([]byte(`{"tag_id":7,"v":1,"ts":1}`), t0)
	if _, keep := r2.decide(s, false); keep {
		t.Fatal("a first value without device time is the state")
	}
	s, _ = ParsePayload([]byte(`{"tag_id":7,"v":0,"sts":1797069600123456}`), t0)
	if rw, keep := r2.decide(s, false); !keep || rw.prev == nil || *rw.prev != "1" {
		t.Fatalf("device-stamped change: %v %+v", keep, rw)
	}
	// What a device recorded while nobody listened is a fact of its own: the
	// next change is still compared with the state of now.
	s, _ = ParsePayload([]byte(`{"tag_id":7,"v":1,"sts":1797069600000001,"past":true}`), t0)
	if rw, keep := r2.decide(s, false); !keep || rw.prev != nil {
		t.Fatalf("a change of before: %v %+v", keep, rw)
	}
	s, _ = ParsePayload([]byte(`{"tag_id":7,"v":0,"sts":1797069600200000}`), t0)
	if _, keep := r2.decide(s, false); keep {
		t.Fatal("the state of now, repeated")
	}
	s, _ = ParsePayload([]byte(`{"tag_id":7,"v":1,"sts":1797069600300000}`), t0)
	if rw, keep := r2.decide(s, false); !keep || *rw.prev != "0" {
		t.Fatalf("a change after one of before: %v %+v", keep, rw)
	}
}
