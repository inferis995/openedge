package models

import (
	"encoding/json"
	"testing"
)

// What a value with nothing to say about itself looks like on the namespace:
// others read it too.
func TestThePayloadOfAGoodValue(t *testing.T) {
	b, err := json.Marshal(TagPayload{TagID: 7, OrgID: 3, Value: 20.5, Timestamp: 1700000000000})
	if want := `{"tag_id":7,"org_id":3,"v":20.5,"ts":1700000000000,"q":0}`; err != nil || string(b) != want {
		t.Fatalf("%s, %v; want %s", b, err, want)
	}
}
