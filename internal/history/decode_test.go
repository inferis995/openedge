package history

import (
	"bytes"
	"encoding/json"
	"math"
	"reflect"
	"testing"
)

// What is read back is what was written, the missing values included.
func TestAnswersAreReadBack(t *testing.T) {
	in := &Series{
		Tag: &Tag{ID: 7, Name: "portata", DataType: "REAL", Unit: "m³/h", Line: Linear}, Mode: Raw, Source: "raw",
		Times: []int64{1000, 2000, 3000}, Columns: map[string]Column{"value": {1.5, math.NaN(), -2e-9}}, Quality: []int{Good, Bad, Uncertain},
		Before: &Reading{Time: 500, Value: None, Quality: Bad}, Truncated: true, Next: 4000,
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out Series
	if err = json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	v := out.Columns["value"]
	if len(v) != 3 || v[0] != 1.5 || !math.IsNaN(v[1]) || v[2] != -2e-9 {
		t.Errorf("values %v", v)
	}
	if out.Before == nil || out.Before.Value.Known() || out.Before.Quality != Bad {
		t.Errorf("before %+v", out.Before)
	}
	if !reflect.DeepEqual(out.Tag, in.Tag) || !reflect.DeepEqual(out.Quality, in.Quality) || out.Next != 4000 {
		t.Errorf("got %+v", out)
	}
	again, err := json.Marshal(&out)
	if err != nil || !bytes.Equal(again, b) {
		t.Errorf("written again it is another:\n%s\n%s (%v)", b, again, err)
	}
}

func TestReadBackRefusesOtherThings(t *testing.T) {
	var n Number
	if err := json.Unmarshal([]byte(`"x"`), &n); err == nil {
		t.Error("a text was read as a number")
	}
	var c Column
	if err := json.Unmarshal([]byte(`[1,"x"]`), &c); err == nil {
		t.Error("a text was read as a value")
	}
}
