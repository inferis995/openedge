package models

import (
	"bytes"
	"encoding/json"
	"strconv"
)

// DecodeValue reads a tag's value from JSON without losing digits: a whole
// number a float64 cannot hold (beyond 2^53, where the energy counters of
// large meters are) is an int64 or a uint64, every other number a float64.
func DecodeValue(raw []byte) (interface{}, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil, nil
	}
	if c := raw[0]; c == '-' || (c >= '0' && c <= '9') {
		s := string(raw)
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			if n > maxExact || n < -maxExact {
				return n, nil
			}
			return float64(n), nil
		}
		if u, err := strconv.ParseUint(s, 10, 64); err == nil {
			return u, nil
		}
	}
	var v interface{}
	err := json.Unmarshal(raw, &v)
	return v, err
}

// maxExact is the largest whole number up to which a float64 holds them all.
const maxExact = 1 << 53

// UnmarshalJSON reads the command with its value whole.
func (c *WriteCommand) UnmarshalJSON(b []byte) error {
	type plain WriteCommand
	aux := struct {
		*plain
		Value json.RawMessage `json:"value"`
	}{plain: (*plain)(c)}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	v, err := DecodeValue(aux.Value)
	c.Value = v
	return err
}

// UnmarshalJSON reads the result with the value read back whole.
func (r *WriteResult) UnmarshalJSON(b []byte) error {
	type plain WriteResult
	aux := struct {
		*plain
		ReadBack json.RawMessage `json:"read_back"`
	}{plain: (*plain)(r)}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	v, err := DecodeValue(aux.ReadBack)
	r.ReadBack = v
	return err
}

// UnmarshalJSON reads the payload with its value whole.
func (p *TagPayload) UnmarshalJSON(b []byte) error {
	type plain TagPayload
	aux := struct {
		*plain
		Value json.RawMessage `json:"v"`
	}{plain: (*plain)(p)}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	v, err := DecodeValue(aux.Value)
	p.Value = v
	return err
}
