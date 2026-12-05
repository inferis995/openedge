package commands

import (
	"encoding/json"
)

// Commands that reach a driver without passing through core-api — the legacy
// cmd/{org}/{site}/{area}/{gateway}/{tag} topic and Sparkplug DCMD — were
// built with no issue time, and Fresh accepts a command without one, so they
// never expired: a command queued by a bridge across a dropped link ran
// however late it arrived. They now take the publisher's own timestamp, and
// one without a timestamp is refused.

// MissingTimestamp is the result an operator reads for such a command.
const MissingTimestamp = "command refused: it carries no timestamp (issued_at, timestamp or ts), " +
	"so whether it is still current cannot be told — publish it with one"

// Millis reads a Unix timestamp in seconds or milliseconds as milliseconds.
func Millis(ts int64) int64 {
	if ts <= 0 {
		return 0
	}
	if ts < 100_000_000_000 { // before 1973 in ms: this is seconds
		return ts * 1000
	}
	return ts
}

// LegacyIssuedAt is the issue time of a legacy write payload: issued_at,
// timestamp or ts, in seconds or milliseconds; 0 when it has none (a bare
// value has none).
func LegacyIssuedAt(payload []byte) int64 {
	var p struct {
		IssuedAt  int64 `json:"issued_at"`
		Timestamp int64 `json:"timestamp"`
		TS        int64 `json:"ts"`
	}
	if json.Unmarshal(payload, &p) != nil {
		return 0
	}
	for _, ts := range []int64{p.IssuedAt, p.Timestamp, p.TS} {
		if ts > 0 {
			return Millis(ts)
		}
	}
	return 0
}
