package mes

import "testing"

// What an order still has to be told the ERP, from the messages it had.
func TestPlanMessage(t *testing.T) {
	sent := func(id int64, kind string, good, scrap float64, final bool) erpMessage {
		return erpMessage{ID: id, Seq: int(id), Kind: kind, Good: good, Scrap: scrap, Final: final, Status: MsgSent, ExternalID: "E"}
	}
	with := func(m erpMessage, status string) erpMessage { m.Status = status; return m }
	reversed := sent(1, MsgFinal, 10, 0, true)
	reversed.Reversed = true
	noID := sent(1, MsgFinal, 10, 0, true)
	noID.ExternalID = ""
	storno := erpMessage{ID: 2, Seq: 2, Kind: MsgReversal, Good: -10, Reverses: 1, Status: MsgRefused}
	cases := []struct {
		name     string
		msgs     []erpMessage
		want     erpWant
		reversal bool
		act      string
		kind     string
		good     float64
		scrap    float64
	}{
		{"done, never sent", nil, erpWant{10, 1, true, true}, false, "new", MsgFinal, 10, 1},
		{"done with nothing made is still confirmed", nil, erpWant{0, 0, true, true}, false, "new", MsgFinal, 0, 0},
		{"running, partial", []erpMessage{sent(1, MsgPartial, 4, 0, false)}, erpWant{6, 1, false, true}, false, "new", MsgPartial, 2, 1},
		{"running, nothing new", []erpMessage{sent(1, MsgPartial, 4, 0, false)}, erpWant{4, 0, false, true}, false, "", "", 0, 0},
		{"running, partials off", nil, erpWant{4, 0, false, false}, false, "", "", 0, 0},
		{"the final one closes with the rest", []erpMessage{sent(1, MsgPartial, 4, 0, false)}, erpWant{10, 0, true, true}, false, "new", MsgFinal, 6, 0},
		{"the final one is sent though the partials said it all", []erpMessage{sent(1, MsgPartial, 10, 0, false)}, erpWant{10, 0, true, true}, false, "new", MsgFinal, 0, 0},
		{"confirmed", []erpMessage{sent(1, MsgFinal, 10, 0, true)}, erpWant{10, 0, true, true}, false, "", "", 0, 0},
		{"settled by hand counts", []erpMessage{with(sent(1, MsgFinal, 10, 0, true), MsgHandled)}, erpWant{10, 0, true, true}, false, "", "", 0, 0},
		{"corrected after it, as a difference", []erpMessage{sent(1, MsgFinal, 10, 0, true)}, erpWant{8, 2, true, true}, false, "new", MsgCorrection, -2, 2},
		{"corrected upwards needs no reversal", []erpMessage{sent(1, MsgFinal, 10, 0, true)}, erpWant{12, 0, true, true}, true, "new", MsgCorrection, 2, 0},
		{"corrected downwards: reversed first", []erpMessage{sent(1, MsgFinal, 10, 0, true)}, erpWant{8, 2, true, true}, true, "new", MsgReversal, -10, 0},
		{"then confirmed anew", []erpMessage{reversed, with(storno, MsgSent)}, erpWant{8, 2, true, true}, true, "new", MsgFinal, 8, 2},
		{"no id to reverse: a difference", []erpMessage{noID}, erpWant{8, 2, true, true}, true, "new", MsgCorrection, -2, 2},
		{"unknown: waits", []erpMessage{with(sent(1, MsgFinal, 10, 0, true), MsgUnknown)}, erpWant{12, 0, true, true}, false, "", "", 0, 0},
		{"being sent: waits", []erpMessage{with(sent(1, MsgFinal, 10, 0, true), MsgSending)}, erpWant{12, 0, true, true}, false, "", "", 0, 0},
		{"refused: again, with what is true now", []erpMessage{with(sent(1, MsgFinal, 10, 0, true), MsgRefused)}, erpWant{9, 1, true, true}, false, "again", MsgFinal, 9, 1},
		{"checked and queued: again as it was", []erpMessage{with(sent(1, MsgFinal, 10, 0, true), MsgQueued)}, erpWant{12, 0, true, true}, false, "again", MsgFinal, 10, 0},
		{"a refused reversal: again", []erpMessage{sent(1, MsgFinal, 10, 0, true), storno}, erpWant{8, 0, true, true}, true, "again", MsgReversal, -10, 0},
		{"refused and no longer wanted", []erpMessage{with(sent(1, MsgFinal, 10, 0, true), MsgRefused)}, erpWant{10, 0, false, false}, false, "drop", MsgFinal, 10, 0},
	}
	for _, c := range cases {
		act, m := planMessage(c.msgs, c.want, c.reversal)
		if act != c.act {
			t.Errorf("%s: %q, want %q", c.name, act, c.act)
			continue
		}
		if act == "" {
			continue
		}
		if m.Kind != c.kind || m.Good != c.good || m.Scrap != c.scrap {
			t.Errorf("%s: %s %v/%v, want %s %v/%v", c.name, m.Kind, m.Good, m.Scrap, c.kind, c.good, c.scrap)
		}
		if act == "new" && m.Seq != len(c.msgs)+1 {
			t.Errorf("%s: seq %d", c.name, m.Seq)
		}
	}
}
