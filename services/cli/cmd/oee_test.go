package cmd

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

func TestOEERecompute(t *testing.T) {
	core := newHistoryCore(t)
	core.reply["POST /api/oee/recompute"] = answerJSON(map[string]interface{}{"tz": "Europe/Rome",
		"from": "2026-12-01T00:00:00+01:00", "to": "2026-12-15T00:00:00+01:00", "rows": 420})
	out, err := try(t, newOEERecomputeCmd(), "--from", "2026-12-01", "--to", "2026-12-15")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "From 2026-12-01 00:00:00 to 2026-12-15 00:00:00 (Europe/Rome)", "420")
	if sent := core.sent[len(core.sent)-1]; sent != `{"from":"2026-12-01","to":"2026-12-15"}` {
		t.Errorf("a day is the plant's, so it is sent as it is: %s", sent)
	}
	if _, err := try(t, newOEERecomputeCmd()); err == nil {
		t.Error("no day is accepted")
	}
	var got map[string]interface{}
	askTool(t, "recompute_oee_history", map[string]interface{}{"from": "today-7d"}, &got)
	if got["rows"] != 420.0 {
		t.Errorf("%v", got)
	}
}

// The server goes on with a long one after nobody listens: an agent must not
// begin it again.
func TestAnOEERecomputationThatTakesLong(t *testing.T) {
	core := newHistoryCore(t)
	core.reply["POST /api/oee/recompute"] = func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	was := mcpHistoryTimeout
	mcpHistoryTimeout = 50 * time.Millisecond
	defer func() { mcpHistoryTimeout = was }()
	res := callTool(t, &mcpServer{client: api.New(core.URL, "token", 2)}, "recompute_oee_history", map[string]interface{}{"from": "today-7d"})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "the server goes on") {
		t.Errorf("%+v", res)
	}
}
