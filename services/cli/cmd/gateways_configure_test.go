package cmd

import (
	"encoding/json"
	"testing"
)

func TestMergeGatewayConfig(t *testing.T) {
	var cur map[string]interface{}
	// As the server returns it: numbers decode as float64.
	_ = json.Unmarshal([]byte(`{"host":"b","stale_after_s":25200,"port":1883,"x":1}`), &cur)

	next, diff := mergeGatewayConfig(cur, map[string]interface{}{"stale_after_s": 86400, "alarms_on_history": true, "port": nil}, []string{"x", "absent"})
	if len(diff) != 4 {
		t.Fatalf("diff = %v", diff)
	}
	if next["host"] != "b" || next["stale_after_s"] != 86400 || next["alarms_on_history"] != true {
		t.Fatalf("next = %v", next)
	}
	if len(next) != 3 {
		t.Fatalf("x and port should be removed: %v", next)
	}
	if cur["stale_after_s"] != float64(25200) || cur["port"] != float64(1883) {
		t.Fatal("the current config must not be modified")
	}

	// Already as asked: nothing to write.
	if _, diff := mergeGatewayConfig(cur, map[string]interface{}{"stale_after_s": 25200}, nil); len(diff) != 0 {
		t.Fatalf("diff = %v", diff)
	}
}
