package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/decoder"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqttsource"
)

// document is a message that is a plain value or JSON.
type document struct {
	text string
	json bool
	root interface{} // of a JSON one; its numbers are json.Number
}

func parse(payload []byte) document {
	d := document{text: strings.TrimSpace(string(payload))}
	in := json.NewDecoder(bytes.NewReader(payload))
	in.UseNumber()
	if in.Decode(&d.root) == nil {
		_, err := in.Token()
		d.json = err == io.EOF
	}
	if !d.json {
		d.root = nil
	}
	return d
}

// value is what a tag reads in the message.
func (d *document) value(s *source) (interface{}, error) {
	object, isObject := d.root.(map[string]interface{})
	switch {
	case d.text == "":
		return nil, errors.New("the message is empty")
	case len(s.path) > 0 && !d.json:
		return nil, fielddriver.ConfigFault("the tag has a json_path and the message is not JSON: %s", short(d.text))
	case len(s.path) > 0:
		v, ok := s.path.Lookup(d.root)
		if !ok {
			return nil, fielddriver.ConfigFault("the message has nothing at %s: it has %s", *s.tag.JsonPath, fields(d.root))
		}
		return scalar(v, s.text)
	case isObject:
		for _, name := range []string{"value", "v", "val"} {
			if v, ok := object[name]; ok {
				return scalar(v, s.text)
			}
		}
		if !s.text {
			return nil, fielddriver.ConfigFault("the message is a JSON object: write in json_path which field to read, of %s", fields(object))
		}
	case d.json && !s.text, d.json && d.root == nil:
		return scalar(d.root, false)
	}
	if text, ok := d.root.(string); ok {
		return text, nil
	}
	return d.text, nil
}

// scalar takes a value out of JSON, or out of what a decoder returned, without
// losing digits: a counter beyond 2^53 is not a float64.
func scalar(v interface{}, text bool) (interface{}, error) {
	switch x := v.(type) {
	case nil:
		return nil, errors.New("the device sent null: it has no value")
	case map[string]interface{}, []interface{}:
		return nil, fielddriver.ConfigFault("json_path names an object or an array, not one value: it has %s", fields(v))
	case *big.Int:
		return x.String(), nil
	case json.Number:
		if text {
			return x.String(), nil
		}
		if n, err := strconv.ParseInt(x.String(), 10, 64); err == nil {
			return n, nil
		}
		if n, err := strconv.ParseUint(x.String(), 10, 64); err == nil {
			return n, nil
		}
		return x.Float64()
	}
	return v, nil
}

// common is what is true of every value of a JSON message: its time, and
// whether the device calls it good.
func common(c *mqttsource.Config, m *message, root interface{}) fielddriver.Reading {
	when, quality := pick(c.TimePath, root), pick(c.QualityPath, root)
	var at time.Time
	if when != nil {
		var err error
		if at, err = decoder.ParseTime(when); err != nil {
			return fielddriver.Reading{Err: fielddriver.ConfigFault("time_path: %w", err)}
		}
	}
	r := timed(m, at, when != nil)
	if quality != nil && !strings.EqualFold(fmt.Sprint(quality), c.QualityGood) {
		r.Err = fmt.Errorf("the device gives the value a quality of %v; good is %s", quality, c.QualityGood)
	}
	return r
}

// pick is what is at a path, nil when there is nothing or no path.
func pick(path decoder.Path, root interface{}) interface{} {
	if len(path) == 0 {
		return nil
	}
	v, _ := path.Lookup(root)
	return v
}

// timed is a reading with the device's own time, if it gave one.
//
// A retained message without a time is the last value known, of nobody knows
// when: it is shown as such, and is not a new measurement. Neither is one with
// a time that cannot be true.
func timed(m *message, at time.Time, known bool) fielddriver.Reading {
	if known && m.retained {
		age := time.Since(at)
		known = age > -time.Minute && age < 365*24*time.Hour
	}
	switch {
	case known:
		return fielddriver.Reading{At: at, SourceUs: at.UnixMicro(), Event: true}
	case m.retained:
		return fielddriver.Reading{Quality: models.QualityUncertain, Reason: models.ReasonStale}
	}
	return fielddriver.Reading{}
}

// command is the message that writes a value: the value alone, or a JSON
// object with it where the tag reads it.
func command(value interface{}, jsonPath *string, path decoder.Path) (string, error) {
	text := fmt.Sprint(value)
	if f, ok := value.(float64); ok {
		// 1000000, not 1e+06, which few devices read.
		text = strconv.FormatFloat(f, 'f', -1, 64)
		value = json.Number(text)
	}
	if jsonPath == nil || strings.TrimSpace(*jsonPath) == "" {
		return text, nil
	}
	doc, err := path.Wrap(value)
	if err != nil {
		return "", err
	}
	out, err := json.Marshal(doc)
	return string(out), err
}

// fields says what is in a document, for whoever is looking for the right
// name.
func fields(v interface{}) string {
	switch x := v.(type) {
	case map[string]interface{}:
		names := make([]string, 0, len(x))
		for name := range x {
			names = append(names, name)
		}
		sort.Strings(names)
		return short(strings.Join(names, ", "))
	case []interface{}:
		return fmt.Sprintf("an array of %d", len(x))
	}
	return "one value"
}

func short(s string) string {
	if r := []rune(s); len(r) > 200 {
		return string(r[:200]) + "…"
	}
	return s
}
