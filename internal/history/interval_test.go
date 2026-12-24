package history

import (
	"testing"
	"time"
	_ "time/tzdata"
)

func at(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func bounds(t *testing.T, iv, start, end, zone string) []string {
	t.Helper()
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	i, err := ParseInterval(iv)
	if err != nil {
		t.Fatal(err)
	}
	b, err := i.Bounds(at(t, start), at(t, end), loc)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(b))
	for k, ms := range b {
		out[k] = time.UnixMilli(ms).In(loc).Format("01-02 15:04 -07")
	}
	return out
}

func same(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestBoundsAreReadableInstants(t *testing.T) {
	same(t, bounds(t, "15m", "2026-12-24T08:07:00Z", "2026-12-24T08:50:00Z", "Europe/Rome"),
		"12-24 09:07 +01", "12-24 09:15 +01", "12-24 09:30 +01", "12-24 09:45 +01", "12-24 09:50 +01")
	// Days begin at the plant's midnight, not at Greenwich's.
	same(t, bounds(t, "1d", "2026-12-22T23:00:00Z", "2026-12-24T23:00:00Z", "Europe/Rome"),
		"12-23 00:00 +01", "12-24 00:00 +01", "12-25 00:00 +01")
	same(t, bounds(t, "1h", "2026-12-24T00:10:00Z", "2026-12-24T02:00:00Z", "Asia/Kolkata"),
		"12-24 05:40 +05", "12-24 06:00 +05", "12-24 07:00 +05", "12-24 07:30 +05")
	same(t, bounds(t, "1w", "2026-12-24T00:00:00Z", "2027-01-05T00:00:00Z", "UTC"),
		"12-24 00:00 +00", "12-28 00:00 +00", "01-04 00:00 +00", "01-05 00:00 +00")
	same(t, bounds(t, "1mo", "2026-10-31T23:00:00Z", "2027-01-31T23:00:00Z", "Europe/Rome"),
		"11-01 00:00 +01", "12-01 00:00 +01", "01-01 00:00 +01", "02-01 00:00 +01")
}

// The day the clocks change has 23 or 25 hours, and still begins at midnight.
func TestBoundsWhenTheClocksChange(t *testing.T) {
	same(t, bounds(t, "1d", "2026-03-27T23:00:00Z", "2026-03-30T22:00:00Z", "Europe/Rome"),
		"03-28 00:00 +01", "03-29 00:00 +01", "03-30 00:00 +02", "03-31 00:00 +02")
	same(t, bounds(t, "6h", "2026-10-24T22:00:00Z", "2026-10-25T23:00:00Z", "Europe/Rome"),
		"10-25 00:00 +02", "10-25 05:00 +01", "10-25 11:00 +01", "10-25 17:00 +01", "10-25 23:00 +01", "10-26 00:00 +01")
}

func TestIntervals(t *testing.T) {
	for in, want := range map[string]string{"60s": "1m", "90m": "90m", "24h": "1d", "7d": "7d", "1M": "1mo", "250ms": "250ms", "120m": "2h"} {
		iv, err := ParseInterval(in)
		if err != nil || iv.String() != want {
			t.Errorf("%s: %s (%v), want %s", in, iv, err, want)
		}
	}
	for _, in := range []string{"", "h", "0m", "-5m", "5x", "1.5h", "5 m", "999999999d"} {
		if iv, err := ParseInterval(in); err == nil {
			t.Errorf("%q accepted as %s", in, iv)
		}
	}
	iv, _ := ParseInterval("1s")
	if _, err := iv.Bounds(at(t, "2026-01-01T00:00:00Z"), at(t, "2026-02-01T00:00:00Z"), time.UTC); err == nil {
		t.Error("2.6 million intervals accepted")
	}
	start := at(t, "2026-01-01T00:00:00Z")
	for _, c := range []struct {
		span time.Duration
		want string
	}{{24 * time.Hour, "2m"}, {365 * day, "12h"}, {time.Minute, "100ms"}, {30 * day, "1h"}, {5 * time.Second, "100ms"}} {
		if got := Nice(start, start.Add(c.span), 1000).String(); got != c.want {
			t.Errorf("%v: %s, want %s", c.span, got, c.want)
		}
	}
}
