package history

import (
	"bytes"
	"encoding/json"
	"math"
)

// The answers can be read back into the types they were written from, which
// the command line does: null is a missing value there too, not a zero.

// UnmarshalJSON reads null as a missing value.
func (n *Number) UnmarshalJSON(b []byte) error {
	if bytes.Equal(b, []byte("null")) {
		*n = None
		return nil
	}
	return json.Unmarshal(b, (*float64)(n))
}

// UnmarshalJSON reads null as a missing value.
func (c *Column) UnmarshalJSON(b []byte) error {
	var values []*float64
	if err := json.Unmarshal(b, &values); err != nil {
		return err
	}
	*c = make(Column, len(values))
	for i, v := range values {
		if (*c)[i] = math.NaN(); v != nil {
			(*c)[i] = *v
		}
	}
	return nil
}

// Known reports a value that is there.
func (n Number) Known() bool { return !math.IsNaN(float64(n)) }
