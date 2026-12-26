package models

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
)

// ValueLabels name a tag's values: {"1": "Off", "2": "Comfort"} for a
// multi-state point, {"0": "Stopped", "1": "Running"} for a binary one. A
// display shows the name where it would show the number. Read from the
// device where it has them (BACnet state-text, active-text, inactive-text),
// or set by hand.
type ValueLabels map[string]string

// Value stores the labels as JSONB; none is NULL.
func (v ValueLabels) Value() (driver.Value, error) {
	if len(v) == 0 {
		return nil, nil
	}
	return json.Marshal(v)
}

// Scan reads a JSONB column, NULL as no labels.
func (v *ValueLabels) Scan(src interface{}) error {
	*v = nil // json.Unmarshal adds to a map that is already there
	switch s := src.(type) {
	case nil:
		return nil
	case []byte:
		if len(s) == 0 {
			return nil
		}
		return json.Unmarshal(s, v)
	case string:
		return json.Unmarshal([]byte(s), v)
	}
	return fmt.Errorf("value_labels: cannot scan %T", src)
}

// Validate refuses labels a display could not use: keys must be numbers
// (the values they name), and the set must stay small.
func (v ValueLabels) Validate() error {
	if len(v) > 256 {
		return BadField("value_labels", FieldInvalid, "value_labels: at most 256 labels")
	}
	for k, label := range v {
		n := json.Number(k)
		if _, err := n.Float64(); err != nil {
			return BadField("value_labels", FieldInvalid, "value_labels: key %q is not a number", k)
		}
		if len([]rune(label)) > 100 {
			return tooLong("value_labels", 100, "value_labels: the label for "+k)
		}
	}
	return nil
}
