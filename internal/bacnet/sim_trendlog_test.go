package bacnet

import (
	"context"
	"testing"
	"time"
)

// A trend log read back with ReadRange from BACpypes3: by time, then on by
// sequence number, the records of a value set on the device.
func TestTrendLogAgainstBACpypes(t *testing.T) {
	s := startSim(t, 1001, 0)
	c := newTestClient(t)
	ctx := context.Background()
	tl := ObjectID{ObjectTrendLog, 1}

	raw, err := c.ReadPropertyRaw(ctx, s.addr, tl, PropLogDeviceObjectProperty)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := DecodeLogReference(raw)
	if err != nil || ref.Object != (ObjectID{ObjectAnalogInput, 1}) || ref.Property != PropPresentValue || ref.Device != nil {
		t.Fatalf("reference %+v %v", ref, err)
	}

	start := time.Now().Add(-time.Second)
	s.set(t, "analog-input", 1, "27.5")
	time.Sleep(3500 * time.Millisecond)

	res, err := c.ReadRangeByTime(ctx, s.addr, tl, start, 2, time.Local)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Records) != 2 || !res.MoreItems || !res.HasFirstSequence {
		t.Fatalf("first page: %d records, more %v, sequence %v", len(res.Records), res.MoreItems, res.HasFirstSequence)
	}
	if at := res.Records[0].At(time.Local); !at.After(start) {
		t.Errorf("record at %v, asked after %v", at, start)
	}
	next, err := c.ReadRangeBySequence(ctx, s.addr, tl, res.FirstSequence+2, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(next.Records) == 0 || next.FirstSequence != res.FirstSequence+2 || !next.LastItem {
		t.Fatalf("next page: %d records from %d, last %v", len(next.Records), next.FirstSequence, next.LastItem)
	}
	if !hasReal(append(res.Records, next.Records...), 27.5) {
		t.Error("the value set is not in the log")
	}
	back, err := c.ReadRangeByPosition(ctx, s.addr, tl, 1, 1)
	if err != nil || len(back.Records) != 1 || !back.FirstItem {
		t.Errorf("by position: %+v %v", back, err)
	}
}

func hasReal(recs []LogRecord, v float32) bool {
	for i := range recs {
		if recs[i].Kind == "real" && recs[i].Value == v {
			return true
		}
	}
	return false
}
