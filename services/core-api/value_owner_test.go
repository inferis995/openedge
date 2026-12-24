package main

import (
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// A value is used only when it names the tag that lives on its topic.
func TestValueOfItsTag(t *testing.T) {
	const topic = "uns/1/plant/hall/line-1/oven/temperature"
	was := owners
	t.Cleanup(func() { owners = was })
	owners = uns.NewDirectory(nil) // knows no tag
	for _, payload := range []string{`{"tag_id":5,"value":1}`, `{"value":1}`, `{"tag_id":-1}`, `[1]`, `x`} {
		if valueOfItsTag(topic, []byte(payload)) {
			t.Errorf("accepted: %s", payload)
		}
	}
	before := rejectedLive.Load()
	live := newRealtimeShards("test", 1, 8)
	handleUNSMessage(topic, []byte(`{"tag_id":5,"value":1}`), false, live, live, nil, nil, nil)
	done := make(chan struct{})
	live.run(topic, func() { close(done) })
	<-done
	if got := rejectedLive.Load() - before; got != 1 {
		t.Errorf("%d values refused, not 1", got)
	}
}
