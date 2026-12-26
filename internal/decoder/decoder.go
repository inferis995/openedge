// Package decoder runs a gateway's payload decoder: a JavaScript function that
// turns a device's own message format — binary, base64, hex, a vendor JSON —
// into tag values, each with the time the device took it.
//
// Devices that speak MQTT do not all speak JSON. A meter that packs a day of
// readings into a base64 frame every few hours needed a separate program in
// front of OpenEdge to be read at all. The vendor usually ships the decoding
// logic as JavaScript (it is what LoRaWAN network servers run), so that is
// what a decoder is: the vendor's function, pasted, plus a few lines that say
// which value is which.
//
// The script is untrusted input. Each message runs in a fresh JavaScript
// runtime with no file, network or module access, under a time limit, and
// its output is checked before anything reaches a tag.
//
// Contract:
//
//	function decode(msg) {
//	  // msg.text  — the payload as text (e.g. the base64 string)
//	  // msg.bytes — the payload as a Uint8Array
//	  // msg.topic — the MQTT topic it arrived on
//	  return [ { ts: 1774861200000, values: { AN1: 4.2, batteria: 3.66 } }, ... ];
//	}
//
// decode may also return a single { ts, values } object, or a plain object of
// values (taken at arrival time). ts is epoch milliseconds, epoch seconds
// (anything below 1e11), a Date or an ISO-8601 string; without it the sample
// is stamped with the arrival time. Values may be nested; a tag picks its
// value with a Path ("in7.valore", "stato.batteria_bassa").
package decoder

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dop251/goja"
)

// Limits on one run. A decoder handles one message; anything near these is a
// loop, not a decoder.
const (
	DefaultTimeout = 500 * time.Millisecond
	MaxPayload     = 1 << 20 // 1 MiB
	MaxSamples     = 10000
	MaxScriptSize  = 256 << 10
	maxLogLines    = 50
)

// Sample is one set of values the device took at one moment.
type Sample struct {
	Time time.Time
	// Timed is false when the device gave no time: Time is that of the arrival.
	Timed  bool
	Values map[string]interface{}
}

// Decoder is a compiled decode script. It is safe for concurrent use: every
// Decode builds its own runtime.
type Decoder struct {
	prog    *goja.Program
	Timeout time.Duration
}

// Compile parses a decoder script. It does not run any of it: see Check.
func Compile(src string) (*Decoder, error) {
	if strings.TrimSpace(src) == "" {
		return nil, errors.New("the decoder script is empty")
	}
	if len(src) > MaxScriptSize {
		return nil, fmt.Errorf("the decoder script is larger than %d KB", MaxScriptSize>>10)
	}
	prog, err := goja.Compile("decoder.js", src, false)
	if err != nil {
		return nil, fmt.Errorf("the decoder script does not compile: %w", err)
	}
	return &Decoder{prog: prog, Timeout: DefaultTimeout}, nil
}

// Check loads the script, which runs what is outside its functions, and says
// whether it defines decode().
func (d *Decoder) Check() error {
	_, _, err := d.load(nil)
	return err
}

func (d *Decoder) load(logs *[]string) (*goja.Runtime, goja.Callable, error) {
	rt, err := d.runtime(logs)
	if err != nil {
		return nil, nil, err
	}
	decode, ok := goja.AssertFunction(rt.Get("decode"))
	if !ok {
		return nil, nil, errors.New("the decoder script must define a function decode(msg)")
	}
	return rt, decode, nil
}

// Result is what a run produced, logs included (for the test page).
type Result struct {
	Samples []Sample
	Logs    []string
}

// Decode runs the script on one message. now stamps the samples without a time.
// Whether a device's time can be believed is the driver runtime's to judge.
func (d *Decoder) Decode(payload []byte, topic string, now time.Time) (Result, error) {
	var res Result
	if len(payload) > MaxPayload {
		return res, fmt.Errorf("payload of %d bytes is larger than the %d-byte limit", len(payload), MaxPayload)
	}
	rt, decode, err := d.load(&res.Logs)
	if err != nil {
		return res, err
	}
	msg := rt.NewObject()
	_ = msg.Set("text", string(payload))
	_ = msg.Set("topic", topic)
	u8, err := rt.New(rt.Get("Uint8Array"), rt.ToValue(rt.NewArrayBuffer(append([]byte(nil), payload...))))
	if err != nil {
		return res, fmt.Errorf("decoder: %w", err)
	}
	_ = msg.Set("bytes", u8)

	timer := time.AfterFunc(d.timeout(), func() { rt.Interrupt("time limit exceeded") })
	defer timer.Stop()
	out, err := decode(goja.Undefined(), msg)
	if err != nil {
		return res, scriptError(err)
	}
	// Reading what it gave runs the script again, if an object of it has a
	// getter.
	if ex := attempt(rt, func() { res.Samples, err = normalize(out, now) }); ex != nil {
		return res, scriptError(ex)
	}
	return res, err
}

// attempt runs f, and gives back what the script throws in it.
func attempt(rt *goja.Runtime, f func()) (err error) {
	defer func() {
		switch x := recover().(type) {
		case nil:
		case *goja.InterruptedError:
			err = x
		default:
			panic(x)
		}
	}()
	if ex := rt.Try(f); ex != nil {
		return ex
	}
	return nil
}

func (d *Decoder) timeout() time.Duration {
	if d.Timeout > 0 {
		return d.Timeout
	}
	return DefaultTimeout
}

// runtime builds a fresh sandbox with the script loaded. Nothing outside the
// language itself is exposed: no require, no file system, no network, no
// timers. atob/btoa and the hex helpers are what vendor decoders use.
func (d *Decoder) runtime(logs *[]string) (*goja.Runtime, error) {
	rt := goja.New()
	rt.SetFieldNameMapper(goja.UncapFieldNameMapper())
	_ = rt.Set("atob", func(s string) (string, error) {
		b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
		if err != nil {
			return "", fmt.Errorf("atob: not base64: %w", err)
		}
		// Like the browser: one character per byte, codes 0..255.
		r := make([]rune, len(b))
		for i, c := range b {
			r[i] = rune(c)
		}
		return string(r), nil
	})
	_ = rt.Set("btoa", func(s string) (string, error) {
		b := make([]byte, 0, len(s))
		for _, c := range s {
			if c > 255 {
				return "", errors.New("btoa: character outside Latin-1")
			}
			b = append(b, byte(c))
		}
		return base64.StdEncoding.EncodeToString(b), nil
	})
	_ = rt.Set("hexToBytes", func(s string) (goja.Value, error) {
		b, err := hex.DecodeString(strings.ReplaceAll(strings.TrimSpace(s), " ", ""))
		if err != nil {
			return nil, fmt.Errorf("hexToBytes: %w", err)
		}
		return rt.New(rt.Get("Uint8Array"), rt.ToValue(rt.NewArrayBuffer(b)))
	})
	console := rt.NewObject()
	logf := func(call goja.FunctionCall) goja.Value {
		if logs != nil && len(*logs) < maxLogLines {
			parts := make([]string, len(call.Arguments))
			for i, a := range call.Arguments {
				parts[i] = a.String()
			}
			*logs = append(*logs, strings.Join(parts, " "))
		}
		return goja.Undefined()
	}
	_ = console.Set("log", logf)
	_ = console.Set("warn", logf)
	_ = console.Set("error", logf)
	_ = rt.Set("console", console)

	timer := time.AfterFunc(d.timeout(), func() { rt.Interrupt("time limit exceeded while loading the script") })
	defer timer.Stop()
	if _, err := rt.RunProgram(d.prog); err != nil {
		return nil, scriptError(err)
	}
	return rt, nil
}

func scriptError(err error) error {
	var ie *goja.InterruptedError
	if errors.As(err, &ie) {
		return fmt.Errorf("decoder stopped: %v", ie.Value())
	}
	var ex *goja.Exception
	if errors.As(err, &ex) {
		return fmt.Errorf("decoder error: %s", ex.Error())
	}
	return fmt.Errorf("decoder error: %w", err)
}

// normalize turns what decode() returned into samples, sorted by time.
func normalize(v goja.Value, now time.Time) ([]Sample, error) {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return nil, nil // nothing in this message for us (e.g. an announce frame)
	}
	var items []interface{}
	switch x := v.Export().(type) {
	case []interface{}:
		items = x
	case map[string]interface{}:
		items = []interface{}{x}
	default:
		return nil, fmt.Errorf("decode() must return an array of {ts, values} or an object, not %T", x)
	}
	if len(items) > MaxSamples {
		return nil, fmt.Errorf("decode() returned %d samples, more than the %d allowed", len(items), MaxSamples)
	}
	out := make([]Sample, 0, len(items))
	for i, it := range items {
		m, ok := it.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("sample %d is not an object", i)
		}
		s := Sample{Time: now}
		_, hasValues := m["values"]
		if hasValues {
			vals, ok := m["values"].(map[string]interface{})
			if !ok {
				return nil, fmt.Errorf("sample %d: values must be an object", i)
			}
			s.Values = vals
		} else {
			// A plain object of values; a "ts" key in it is the time.
			s.Values = make(map[string]interface{}, len(m))
			for k, val := range m {
				if k != "ts" {
					s.Values[k] = val
				}
			}
		}
		if ts, ok := m["ts"]; ok && ts != nil {
			t, err := ParseTime(ts)
			if err != nil {
				return nil, fmt.Errorf("sample %d: ts: %w", i, err)
			}
			s.Time, s.Timed = t, true
		}
		out = append(out, s)
	}
	// Oldest first: a backlog is written in the order it was taken, so the
	// last value applied is the newest.
	sort.SliceStable(out, func(a, b int) bool { return out[a].Time.Before(out[b].Time) })
	return out, nil
}

// clocks are the ways ISO 8601 has to write the time of the day, with and
// without the seconds and the zone. Go takes fractions of a second by itself.
var clocks = []string{"15:04:05Z07:00", "15:04:05Z0700", "15:04:05Z07", "15:04:05", "15:04Z07:00", "15:04Z0700", "15:04Z07", "15:04"}

// ParseTime reads a time as devices write it: ISO 8601 (UTC when it names no
// zone), or the seconds, milliseconds, microseconds or nanoseconds since 1970,
// as a number or as text. Zero is 1970: a clock nobody has set.
func ParseTime(v interface{}) (time.Time, error) {
	switch t := v.(type) {
	case time.Time:
		return t, nil
	case int64:
		return fromEpoch(float64(t))
	case float64:
		return fromEpoch(t)
	case json.Number:
		return ParseTime(string(t))
	case string:
		if f, err := strconv.ParseFloat(t, 64); err == nil {
			return fromEpoch(f)
		}
		// "2026-03-30 13:07:00 +0200" is the same as "2026-03-30T13:07:00+0200".
		iso := strings.ReplaceAll(strings.Replace(strings.TrimSpace(t), " ", "T", 1), " ", "")
		for _, layout := range clocks {
			if p, err := time.Parse("2006-01-02T"+layout, iso); err == nil {
				return p, nil
			}
		}
		return time.Time{}, fmt.Errorf("%q is not a time, as 2026-03-30T13:07:00Z or the seconds or milliseconds since 1970", t)
	}
	return time.Time{}, fmt.Errorf("a %T is not a time", v)
}

// fromEpoch tells the unit by the size: the milliseconds of 1973 are the
// seconds of the year 5138, and so on up.
func fromEpoch(f float64) (time.Time, error) {
	unit := 1e6
	switch {
	case math.IsNaN(f) || f < 0 || f >= 1e19:
		return time.Time{}, fmt.Errorf("%v is not a time", f)
	case f >= 1e17:
		unit = 1e-3
	case f >= 1e14:
		unit = 1
	case f >= 1e11:
		unit = 1e3
	}
	return time.UnixMicro(int64(f * unit)), nil
}
