package pagecursor

import (
	"testing"
	"time"
)

func TestRoundTrip(t *testing.T) {
	at := time.Date(2026, 3, 4, 5, 6, 7, 123456000, time.UTC)
	got, id, ok := Decode(Encode(at, 42))
	if !ok || !got.Equal(at) || id != 42 {
		t.Fatalf("round trip: %v %d %v", got, id, ok)
	}
	for _, bad := range []string{"", "x", "1.2.3", "a.1", "1.b", "1.0", "1.-3"} {
		if _, _, ok := Decode(bad); ok {
			t.Errorf("%q decoded", bad)
		}
	}
}
